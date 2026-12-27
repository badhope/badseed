package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBalanceLedgerFlowAndConcurrentDebit(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.UpsertUser("ledger@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if after, err := s.ApplyBalance(u.ID, 10_000_000, LedgerKindAdminAdjust, "admin:1", "初始余额"); err != nil || after != 10_000_000 {
		t.Fatalf("apply: after=%d err=%v", after, err)
	}
	if charged, after, err := s.DebitBalance(u.ID, 3_000_000, LedgerKindConsume, "session:s1", "model-a"); err != nil || charged != 3_000_000 || after != 7_000_000 {
		t.Fatalf("debit1: charged=%d after=%d err=%v", charged, after, err)
	}
	if charged, after, err := s.DebitBalance(u.ID, 20_000_000, LedgerKindConsume, "session:s2", "model-b"); err != nil || charged != 7_000_000 || after != 0 {
		t.Fatalf("debit2 cap: charged=%d after=%d err=%v", charged, after, err)
	}
	if charged, after, err := s.DebitBalance(u.ID, 1, LedgerKindConsume, "session:s3", "model-c"); err != nil || charged != 0 || after != 0 {
		t.Fatalf("debit3 zero balance: charged=%d after=%d err=%v", charged, after, err)
	}
	if _, err := s.ApplyBalance(u.ID, -1, LedgerKindAdminAdjust, "admin:1", "超额扣减"); err == nil {
		t.Fatal("negative balance must be rejected")
	}
	entries, total, err := s.ListBalanceLedger(LedgerQuery{UserID: u.ID})
	if err != nil || total != 3 || len(entries) != 3 {
		t.Fatalf("ledger: total=%d len=%d err=%v", total, len(entries), err)
	}
	if entries[0].DeltaMicro != -7_000_000 || entries[0].BalanceAfterMicro != 0 || entries[1].DeltaMicro != -3_000_000 || entries[2].DeltaMicro != 10_000_000 {
		t.Fatalf("ledger order/values unexpected: %+v", entries)
	}
	var sum int64
	for _, e := range entries {
		sum += e.DeltaMicro
	}
	if sum != 0 {
		t.Fatalf("ledger deltas sum=%d, want 0", sum)
	}
	// 并发扣费：每个协程最多扣到 0，流水增量之和必须与余额一致，不能扣成负数。
	if _, err := s.ApplyBalance(u.ID, 1_000, LedgerKindAdminAdjust, "admin:1", "并发测试"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var chargedTotal atomic.Int64
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			charged, _, err := s.DebitBalance(u.ID, 300, LedgerKindConsume, "concurrent", "model-x")
			if err != nil {
				t.Errorf("debit concurrent: %v", err)
				return
			}
			chargedTotal.Add(charged)
		}()
	}
	wg.Wait()
	row, _ := s.GetUserByID(u.ID)
	if row.BalanceMicro < 0 || row.BalanceMicro != 1_000-chargedTotal.Load() || chargedTotal.Load() > 1_000 {
		t.Fatalf("concurrent debit inconsistency: balance=%d charged=%d", row.BalanceMicro, chargedTotal.Load())
	}
	entries, total, _ = s.ListBalanceLedger(LedgerQuery{UserID: u.ID, Kind: LedgerKindConsume, Limit: 100})
	// 早期 debit1/debit2 各写一条；debit3 余额为 0 不写流水。并发扣款余额 1000，只有实际扣到款的 4 次（300+300+300+100）写流水。
	if total != 6 || len(entries) != 6 {
		t.Fatalf("consume ledger total=%d len=%d want 6", total, len(entries))
	}
}

func TestPayOrderCreditClosedRefundAndLedger(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.UpsertUser("pay-ledger@example.com")
	if err != nil {
		t.Fatal(err)
	}
	// 已过期关闭的订单仍可因网关确认支付而补入账（避免用户实际付款却丢钱）。
	closedOrder, err := s.AddPayOrder(PayOrder{ID: "pay-closed-1", UserID: u.ID, AmountMicro: 3_000_000, Title: "3 元", Channel: "alipay"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE pay_orders SET expires_at=created_at-1 WHERE id=?`, closedOrder.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CloseExpiredPayOrders(0); err != nil || n != 1 {
		t.Fatalf("close expired n=%d err=%v", n, err)
	}
	if _, ok, err := s.CreditPayOrder(closedOrder.ID, "trade-closed"); err != nil || !ok {
		t.Fatalf("credit closed order ok=%v err=%v", ok, err)
	}
	if _, ok, _ := s.CreditPayOrder(closedOrder.ID, "trade-closed"); ok {
		t.Fatal("duplicate credit must be no-op")
	}
	row, _ := s.GetUserByID(u.ID)
	if row.BalanceMicro != 3_000_000 {
		t.Fatalf("balance=%d want 3000000", row.BalanceMicro)
	}
	// 退款全额扣回：余额、流水与订单状态同事务变化。
	refunded, bal, err := s.RefundPayOrder(closedOrder.ID, "测试退款", true, 1)
	if err != nil || refunded.Status != "refunded" || bal != 0 {
		t.Fatalf("refund deduct: order=%+v bal=%d err=%v", refunded, bal, err)
	}
	if _, _, err := s.RefundPayOrder(closedOrder.ID, "重复退款", true, 1); err == nil || !strings.Contains(err.Error(), "已经退款") {
		t.Fatalf("repeat refund should fail: %v", err)
	}
	if row, _ := s.GetUserByID(u.ID); row.BalanceMicro != 0 {
		t.Fatalf("balance after refund=%d want 0", row.BalanceMicro)
	}
	entries, total, _ := s.ListBalanceLedger(LedgerQuery{UserID: u.ID})
	if total != 2 || len(entries) != 2 || entries[0].Kind != LedgerKindRefund || entries[0].DeltaMicro != -3_000_000 || entries[0].BalanceAfterMicro != 0 || entries[0].RefID != closedOrder.ID {
		t.Fatalf("refund ledger unexpected: total=%d %+v", total, entries)
	}
	if entries[1].Kind != LedgerKindRecharge || entries[1].DeltaMicro != 3_000_000 || entries[1].BalanceAfterMicro != 3_000_000 {
		t.Fatalf("recharge ledger unexpected: %+v", entries[1])
	}
	// 余额不足时退款并扣回必须整体回滚；仅登记退款（不扣余额）允许，且不写退款流水。
	o2, _ := s.AddPayOrder(PayOrder{ID: "pay-refund-2", UserID: u.ID, AmountMicro: 5_000_000, Title: "5 元", Channel: "wxpay"})
	if _, ok, err := s.CreditPayOrder(o2.ID, "trade-2"); err != nil || !ok {
		t.Fatalf("credit o2 ok=%v err=%v", ok, err)
	}
	if _, _, err := s.DebitBalance(u.ID, 4_000_000, LedgerKindConsume, "session:x", "model"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RefundPayOrder(o2.ID, "余额不足退款", true, 1); err == nil {
		t.Fatal("refund with insufficient balance must fail")
	}
	cur, _ := s.GetPayOrder(u.ID, o2.ID)
	if cur.Status != "paid" {
		t.Fatalf("failed refund must rollback order status, got %s", cur.Status)
	}
	if row, _ := s.GetUserByID(u.ID); row.BalanceMicro != 1_000_000 {
		t.Fatalf("failed refund changed balance: %d", row.BalanceMicro)
	}
	refunded2, bal2, err := s.RefundPayOrder(o2.ID, "仅登记", false, 1)
	if err != nil || refunded2.Status != "refunded" || refunded2.RefundReason != "仅登记" || bal2 != 1_000_000 {
		t.Fatalf("refund no-deduct: order=%+v bal=%d err=%v", refunded2, bal2, err)
	}
	if row, _ := s.GetUserByID(u.ID); row.BalanceMicro != 1_000_000 {
		t.Fatalf("no-deduct refund changed balance: %d", row.BalanceMicro)
	}
}

func TestPayOrderFiltersSummaryAndCancel(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u1, _ := s.UpsertUser("filter1@example.com")
	u2, _ := s.UpsertUser("filter2@example.com")
	o1, _ := s.AddPayOrder(PayOrder{ID: "f-1", UserID: u1.ID, AmountMicro: 1_000_000, Title: "1 元", Channel: "alipay"})
	if ok, _ := s.ClosePayOrder(o1.ID, u2.ID); ok {
		t.Fatal("other user must not close order")
	}
	if ok, _ := s.ClosePayOrder(o1.ID, u1.ID); !ok {
		t.Fatal("owner should close pending order")
	}
	o2, _ := s.AddPayOrder(PayOrder{ID: "f-2", UserID: u2.ID, AmountMicro: 2_000_000, Title: "2 元", Channel: "wxpay"})
	if _, ok, err := s.CreditPayOrder(o2.ID, "t2"); err != nil || !ok {
		t.Fatal(err)
	}
	list, total, err := s.ListPayOrdersFiltered(PayOrderFilter{Status: "paid", Query: "filter2@example.com"})
	if err != nil || total != 1 || len(list) != 1 || list[0].ID != o2.ID {
		t.Fatalf("filter list total=%d list=%+v err=%v", total, list, err)
	}
	sm, err := s.PayOrderSummary()
	if err != nil || sm.Total != 2 || sm.PaidCount != 1 || sm.PaidMicro != 2_000_000 || sm.ClosedCount != 1 || sm.PendingCount != 0 {
		t.Fatalf("summary=%+v err=%v", sm, err)
	}
}

func TestRedeemCodeExpiryDisableAndNote(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, _ := s.UpsertUser("codes@example.com")
	now := time.Now().Unix()
	codes, err := s.CreateCodesWithOptions(1_000_000, 1, now-10, "已过期批次")
	if err != nil || len(codes) != 1 {
		t.Fatalf("create expired code: %v %v", codes, err)
	}
	if _, err := s.Redeem(u.ID, codes[0]); err == nil || !strings.Contains(err.Error(), "已过期") {
		t.Fatalf("expired code must fail: %v", err)
	}
	codes2, _ := s.CreateCodesWithOptions(2_000_000, 1, now+3600, "活动赠送")
	if ok, err := s.SetCodeDisabled(codes2[0], true); err != nil || !ok {
		t.Fatalf("disable code: ok=%v err=%v", ok, err)
	}
	if _, err := s.Redeem(u.ID, codes2[0]); err == nil || !strings.Contains(err.Error(), "已停用") {
		t.Fatalf("disabled code must fail: %v", err)
	}
	if ok, _ := s.SetCodeDisabled(codes2[0], false); !ok {
		t.Fatal("restore code failed")
	}
	bal, err := s.Redeem(u.ID, codes2[0])
	if err != nil || bal != 2_000_000 {
		t.Fatalf("redeem restored code: bal=%d err=%v", bal, err)
	}
	if ok, _ := s.SetCodeDisabled(codes2[0], true); ok {
		t.Fatal("used code must not be disablable")
	}
	rows, err := s.ListCodes()
	if err != nil || len(rows) != 2 {
		t.Fatalf("list codes: %v len=%d", err, len(rows))
	}
	found := false
	for _, c := range rows {
		if c.Code == codes2[0] {
			found = true
			if c.Note != "活动赠送" || c.ExpiresAt != now+3600 || c.UsedBy != u.ID {
				t.Fatalf("code row unexpected: %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("redeemed code missing from list")
	}
	entries, total, _ := s.ListBalanceLedger(LedgerQuery{UserID: u.ID})
	if total != 1 || entries[0].Kind != LedgerKindRedeem || entries[0].RefID != codes2[0] || entries[0].BalanceAfterMicro != 2_000_000 {
		t.Fatalf("redeem ledger unexpected: total=%d %+v", total, entries)
	}
}

func TestBillingMigrationUpgradesLegacyPayOrders(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "badseed.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE pay_orders(id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, amount_micro INTEGER NOT NULL, title TEXT NOT NULL, channel TEXT NOT NULL, status TEXT NOT NULL, trade_no TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, paid_at INTEGER NOT NULL DEFAULT 0);
		INSERT INTO pay_orders(id,user_id,amount_micro,title,channel,status,created_at) VALUES('legacy-1',7,1000000,'旧订单','alipay','pending',1700000000);`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	o, err := s.GetPayOrder(7, "legacy-1")
	if err != nil || o.ExpiresAt != 1700000000+int64(PayOrderTTL().Seconds()) {
		t.Fatalf("legacy backfill unexpected: order=%+v err=%v", o, err)
	}
	if _, err := s.db.Exec(`UPDATE pay_orders SET expires_at=1 WHERE id='legacy-1'`); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CloseExpiredPayOrders(0); err != nil || n != 1 {
		t.Fatalf("close legacy expired: n=%d err=%v", n, err)
	}
	if entries, total, err := s.ListBalanceLedger(LedgerQuery{Limit: 5}); err != nil || total != 0 || entries == nil {
		t.Fatalf("ledger query on migrated db: %v total=%d entries=%v", err, total, entries)
	}
}

func TestPartialRefundsLedgerSummaryAndExport(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, _ := s.UpsertUser("partial@example.com")
	o, _ := s.AddPayOrder(PayOrder{ID: "partial-1", UserID: u.ID, AmountMicro: 10_000_000, Title: "余额充值 ¥10", Channel: "alipay"})
	if _, ok, err := s.CreditPayOrder(o.ID, "trade-partial"); err != nil || !ok {
		t.Fatalf("credit: ok=%v err=%v", ok, err)
	}
	// 第一次部分退款 3 元，扣回余额。
	got, bal, err := s.RefundPayOrderAmount(o.ID, 3_000_000, "部分退款一", true, 9)
	if err != nil || got.Status != "partially_refunded" || got.RefundedMicro != 3_000_000 || bal != 7_000_000 {
		t.Fatalf("partial refund1: order=%+v bal=%d err=%v", got, bal, err)
	}
	// 超过剩余金额拒绝且不改变余额/状态。
	if _, _, err := s.RefundPayOrderAmount(o.ID, 8_000_000, "超额", true, 9); err == nil || !strings.Contains(err.Error(), "超过剩余") {
		t.Fatalf("over refund should fail: %v", err)
	}
	// 第二次部分退款 2 元仅登记、不扣余额。
	got, bal, err = s.RefundPayOrderAmount(o.ID, 2_000_000, "部分退款二", false, 9)
	if err != nil || got.Status != "partially_refunded" || got.RefundedMicro != 5_000_000 || bal != 7_000_000 {
		t.Fatalf("partial refund2: order=%+v bal=%d err=%v", got, bal, err)
	}
	// 余额只有 7 元，再退剩余 5 元扣回成功并转为全额退款。
	got, bal, err = s.RefundPayOrderAmount(o.ID, 0, "退完剩余", true, 9)
	if err != nil || got.Status != "refunded" || got.RefundedMicro != 10_000_000 || bal != 2_000_000 {
		t.Fatalf("final refund: order=%+v bal=%d err=%v", got, bal, err)
	}
	if _, _, err := s.RefundPayOrderAmount(o.ID, 1, "再退", true, 9); err == nil {
		t.Fatal("refund on fully refunded order must fail")
	}
	refunds, err := s.ListPayRefunds(o.ID)
	if err != nil || len(refunds) != 3 {
		t.Fatalf("refunds=%+v err=%v", refunds, err)
	}
	if refunds[0].AmountMicro != 3_000_000 || !refunds[0].Deduct || refunds[1].AmountMicro != 2_000_000 || refunds[1].Deduct || refunds[2].AmountMicro != 5_000_000 || refunds[2].OperatorID != 9 {
		t.Fatalf("refund records unexpected: %+v", refunds)
	}
	entries, total, err := s.ListBalanceLedger(LedgerQuery{UserID: u.ID, Kind: LedgerKindRefund, Export: true})
	if err != nil || total != 2 || len(entries) != 2 {
		t.Fatalf("refund ledger: total=%d entries=%+v err=%v", total, entries, err)
	}
	var sum int64
	for _, e := range entries {
		sum += e.DeltaMicro
	}
	if sum != -8_000_000 {
		t.Fatalf("refund ledger sum=%d want -8000000", sum)
	}
	summary, err := s.BillingSummary(u.ID)
	if err != nil || summary.BalanceMicro != 2_000_000 || summary.TotalCreditMicro != 10_000_000 || summary.TotalRefundMicro != 8_000_000 || summary.LedgerCount != 3 || summary.OrderCount != 1 {
		t.Fatalf("summary=%+v err=%v", summary, err)
	}
	// 导出模式不受分页 100 上限，筛选时间区间有效。
	_, totalAll, _ := s.ListBalanceLedger(LedgerQuery{UserID: u.ID, Export: true})
	if totalAll != 3 {
		t.Fatalf("ledger total=%d", totalAll)
	}
	_, pastTotal, _ := s.ListBalanceLedger(LedgerQuery{UserID: u.ID, To: time.Now().Add(-time.Hour).Unix()})
	if pastTotal != 0 {
		t.Fatalf("ledger past filter total=%d", pastTotal)
	}
	// 订单导出模式与部分退款筛选。
	list, n, err := s.ListPayOrdersFiltered(PayOrderFilter{Status: "partially_refunded", Export: true})
	if err != nil || n != 0 || len(list) != 0 {
		t.Fatalf("no partially_refunded after full refund: n=%d list=%+v err=%v", n, list, err)
	}
}
