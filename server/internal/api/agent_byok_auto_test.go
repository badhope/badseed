package api

import (
	"testing"

	"badseed.local/internal/store"
)

// 纯 BYOK（平台没有内置模型）时，自动模式必须能解析到用户自己的模型，
// 否则改试卷、工作区智能体等复用 resolveAgentModel 的功能会误报「没有可用模型」。
func TestAgentAutoModelFallsBackToUserBYOK(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	um, err := st.AddUserModel(store.UserModel{
		UserID: u.ID, Name: "我的模型", BaseURL: "https://example.com/v1", Key: "sk-test", Model: "my-model", Vision: false, Context: 64000,
	})
	if err != nil {
		t.Fatal(err)
	}
	am, err := a.resolveAgentModel(u, "auto")
	if err != nil {
		t.Fatalf("resolveAgentModel(auto) with BYOK: %v", err)
	}
	if !am.Own || am.ID != um.ID || am.BaseURL != "https://example.com/v1" || am.Key != "sk-test" {
		t.Fatalf("expected user BYOK model, got %+v", am)
	}
	em, err := a.resolveExamModel(u, "")
	if err != nil || em.ID != um.ID || !em.Own {
		t.Fatalf("resolveExamModel(auto) with BYOK: %+v err=%v", em, err)
	}
}
