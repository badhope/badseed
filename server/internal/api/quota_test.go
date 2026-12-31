package api

import (
	"strings"
	"testing"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

func newQuotaTestAPI(t *testing.T, freeDaily int) (*API, *store.Store, store.User) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	u, err := st.UpsertUser("quota@test.local")
	if err != nil {
		t.Fatalf("upsert user: %v", err)
	}
	a := &API{cfg: config.Config{FreeDaily: freeDaily}, st: st}
	return a, st, u
}

func TestReservePlatformQuotaConcurrentLimit(t *testing.T) {
	a, _, u := newQuotaTestAPI(t, 2)
	rel1, pay1, msg1 := a.reservePlatformQuota(u, 0)
	rel2, pay2, msg2 := a.reservePlatformQuota(u, 0)
	if rel1 == nil || rel2 == nil || pay1 || pay2 || msg1 != "" || msg2 != "" {
		t.Fatalf("前两个名额应放行：rel=%v/%v pay=%v/%v msg=%q/%q", rel1 != nil, rel2 != nil, pay1, pay2, msg1, msg2)
	}
	rel3, _, msg3 := a.reservePlatformQuota(u, 0)
	if rel3 != nil || !strings.Contains(msg3, "免费额度") {
		t.Fatalf("并发下第 3 个请求应在结算前被拦：rel=%v msg=%q", rel3 != nil, msg3)
	}
	// 释放一个未消费的名额后，应可再次占用
	rel1()
	rel3, _, msg3 = a.reservePlatformQuota(u, 0)
	if rel3 == nil || msg3 != "" {
		t.Fatalf("释放后应重新放行：msg=%q", msg3)
	}
	rel2()
	rel3()
}

func TestReservePlatformQuotaPayingAndInflightCap(t *testing.T) {
	a, st, u := newQuotaTestAPI(t, 1)
	if err := func() error {
		_, err := st.ApplyBalance(u.ID, 10_000_000, store.LedgerKindAdminAdjust, "test", "测试充值")
		return err
	}(); err != nil {
		t.Fatalf("add balance: %v", err)
	}
	rel1, pay1, msg1 := a.reservePlatformQuota(u, 0)
	if rel1 == nil || pay1 || msg1 != "" {
		t.Fatalf("免费名额内不应按余额扣：pay=%v msg=%q", pay1, msg1)
	}
	rel2, pay2, msg2 := a.reservePlatformQuota(u, 0)
	if rel2 == nil || !pay2 || msg2 != "" {
		t.Fatalf("免费名额用完后有余额应进入按量扣费：rel=%v pay=%v msg=%q", rel2 != nil, pay2, msg2)
	}
	// 并发上限测试：把免费额度放大，确保单独验证 inflight 上限
	a.cfg.FreeDaily = 100
	rels := []func(){rel1, rel2}
	for i := 0; i < maxPlatformInflight-2; i++ {
		rel, _, msg := a.reservePlatformQuota(u, 0)
		if rel == nil {
			t.Fatalf("并发名额 %d 应放行：%q", i+3, msg)
		}
		rels = append(rels, rel)
	}
	if rel, _, msg := a.reservePlatformQuota(u, 0); rel != nil || !strings.Contains(msg, "同时进行") {
		t.Fatalf("超过并发上限应被拦：rel=%v msg=%q", rel != nil, msg)
	}
	for _, rel := range rels {
		rel()
	}
	// 全部释放后应恢复
	if rel, _, msg := a.reservePlatformQuota(u, 0); rel == nil || msg != "" {
		t.Fatalf("释放后应恢复：msg=%q", msg)
	} else {
		rel()
	}
}

func TestRecordUsageDeductFlag(t *testing.T) {
	a, st, u := newQuotaTestAPI(t, 2)
	if err := st.SeedPrice("test-model", 1_000_000); err != nil {
		t.Fatalf("seed price: %v", err)
	}
	if err := func() error {
		_, err := st.ApplyBalance(u.ID, 5_000_000, store.LedgerKindAdminAdjust, "test", "测试充值")
		return err
	}(); err != nil {
		t.Fatalf("add balance: %v", err)
	}
	cost := a.recordUsageOnly(u.ID, "", "test-model", "p", "test", 1000, 0)
	if cost != 1_000_000 {
		t.Fatalf("cost 计算异常：%d", cost)
	}
	if row, _ := st.GetUserByID(u.ID); row.BalanceMicro != 5_000_000 {
		t.Fatalf("recordUsageOnly 不应扣余额：%d", row.BalanceMicro)
	}
	a.chargeUsage(u.ID, "", "test-model", "p", "test", 1000, 0)
	if row, _ := st.GetUserByID(u.ID); row.BalanceMicro != 4_000_000 {
		t.Fatalf("chargeUsage 应扣 1 元：%d", row.BalanceMicro)
	}
	// 余额不足时不能扣成负数
	a.chargeUsage(u.ID, "", "test-model", "p", "test", 10_000, 0)
	if row, _ := st.GetUserByID(u.ID); row.BalanceMicro < 0 {
		t.Fatalf("余额不应变成负数：%d", row.BalanceMicro)
	}
}

func TestReservePlatformQuotaBalanceHold(t *testing.T) {
	a, st, u := newQuotaTestAPI(t, 0) // 免费额度为 0：有余额即进入按量付费
	if err := func() error {
		_, err := st.ApplyBalance(u.ID, 1000, store.LedgerKindAdminAdjust, "test", "测试充值")
		return err
	}(); err != nil {
		t.Fatalf("add balance: %v", err)
	}
	rel1, pay1, msg1 := a.reservePlatformQuota(u, 500)
	if rel1 == nil || !pay1 || msg1 != "" {
		t.Fatalf("余额足够时首批预留应成功：pay=%v msg=%q", pay1, msg1)
	}
	// 余额 1000，已冻结 500，再冻结 700 应被拦截（防止多个并发请求同时花掉同一笔余额）
	if rel2, _, msg2 := a.reservePlatformQuota(u, 700); rel2 != nil || !strings.Contains(msg2, "余额不足") {
		t.Fatalf("并发超冻结应被拦：rel=%v msg=%q", rel2 != nil, msg2)
	}
	rel2, pay2, msg2 := a.reservePlatformQuota(u, 500)
	if rel2 == nil || !pay2 || msg2 != "" {
		t.Fatalf("剩余 500 应可继续预留：pay=%v msg=%q", pay2, msg2)
	}
	if r, _, m := a.reservePlatformQuota(u, 1); r != nil || !strings.Contains(m, "余额不足") {
		t.Fatalf("冻结用满后再发起应被拦：msg=%q", m)
	}
	rel1()
	rel2()
	if rel, _, msg := a.reservePlatformQuota(u, 1000); rel == nil || msg != "" {
		t.Fatalf("释放后余额应恢复可用：msg=%q", msg)
	} else {
		rel()
	}
}
