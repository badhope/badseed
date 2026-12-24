package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

func TestAPITokenAuthAndScopedEndpoints(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.UpsertUser("token@example.com")
	if err != nil {
		t.Fatal(err)
	}
	// 用处理器签发一个令牌
	a := &API{cfg: config.Config{Secret: "test-secret"}, st: st, mux: http.NewServeMux()}
	a.routes()
	// 先给另一个用户造一条令牌，确保令牌行 ID 与用户 ID 不同，能发现误用令牌 ID 查用户的回归。
	other, err := st.UpsertUser("other@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateAPIToken(other.ID, "dummy", "bsk_dummy", hashAPIToken("bsk_dummy"), "full"); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/tokens", strings.NewReader(`{"name":"SDK 测试"}`))
	req.AddCookie(&http.Cookie{Name: cookieName, Value: a.signVer("token@example.com", 9999999999, a.sessionVer(u.ID))})
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("create token: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID    int64  `json:"id"`
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if !strings.HasPrefix(created.Token, "bsk_") || len(created.Token) < 30 {
		t.Fatalf("bad token: %+v", created)
	}
	// 无 cookie，仅 Bearer 访问 /api/me
	req = httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "token@example.com") {
		t.Fatalf("bearer me: %d %s", rec.Code, rec.Body.String())
	}
	// 列表接口不应暴露明文
	req = httptest.NewRequest(http.MethodGet, "/api/tokens", nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), created.Token) || !strings.Contains(rec.Body.String(), "SDK 测试") {
		t.Fatalf("list tokens: %d %s", rec.Code, rec.Body.String())
	}
	// 旧 X-API-Key 头不再作为鉴权入口
	req = httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Header.Set("X-API-Key", created.Token)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("X-API-Key should be rejected: %d", rec.Code)
	}
	// 错误令牌
	req = httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Header.Set("Authorization", "Bearer bsk_not-a-real-token")
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("invalid token should be 401: %d", rec.Code)
	}
	// 删除后立即失效
	del := httptest.NewRequest(http.MethodDelete, "/api/tokens/"+strconv.FormatInt(created.ID, 10), nil)
	del.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, del)
	if rec.Code != 200 {
		t.Fatalf("delete token: %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("deleted token should be 401: %d", rec.Code)
	}
}
