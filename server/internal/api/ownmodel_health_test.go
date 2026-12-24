package api

import (
	"fmt"
	"testing"

	"badseed.local/internal/store"
)

// 用户有多个自带模型时：额度耗尽的那个只应被「自动选择」暂时跳过，健康的下一个要能接上；
// 手动显式选它仍按原逻辑处理（由调用方报出明确额度提示）。
func TestAutoSelectionSkipsUnhealthyUserModel(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	old, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "健康视觉", BaseURL: "https://example.com/v1", Key: "k1", Model: "vision-ok", Vision: true, Context: 64000})
	if err != nil {
		t.Fatal(err)
	}
	bad, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "额度耗尽", BaseURL: "https://example.com/v1", Key: "k2", Model: "vision-bad", Vision: true, Context: 64000})
	if err != nil {
		t.Fatal(err)
	}
	// ListUserModels 按 created_at DESC，后添加的 bad 默认排第一。
	a.markOwnModelDown(bad.ID, fmt.Errorf(`upstream 403: {"error":{"type":"insufficient_quota","message":"账户余额或可用额度不足"}}`))

	pick, err := a.pickAutoUserModel(u, true)
	if err != nil || pick.ID != old.ID {
		t.Fatalf("pickAutoUserModel should skip unhealthy %s and pick %s, got %+v err=%v", bad.ID, old.ID, pick, err)
	}
	m, own, err := a.preferredBackgroundModel(u, "", true)
	if err != nil || own == nil || own.ID != old.ID || m.ID != old.ID {
		t.Fatalf("preferredBackgroundModel should pick healthy %s, got %+v own=%+v err=%v", old.ID, m, own, err)
	}
	em, err := a.resolveExamModel(u, "")
	if err != nil || !em.Own || em.ID != old.ID || !em.Vision {
		t.Fatalf("resolveExamModel(auto) should pick healthy own vision %s, got %+v err=%v", old.ID, em, err)
	}
	// 网络抖动/超时不进入冷却。
	bad2, _ := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "偶发超时", BaseURL: "https://example.com/v1", Key: "k3", Model: "vision-slow", Vision: true, Context: 64000})
	a.markOwnModelDown(bad2.ID, fmt.Errorf("context deadline exceeded"))
	if !a.ownModelHealthy(bad2.ID) {
		t.Fatalf("timeout should not mark user model down")
	}
}
