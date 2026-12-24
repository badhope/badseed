package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

func newAuthTestAPI(t *testing.T) (*API, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{
		cfg: config.Config{Secret: "test-secret", DataDir: dir, MaxUploadBytes: 20 << 20, FreeDaily: 0},
		st:  st, mux: http.NewServeMux(), metrics: newMetrics(), mh: newModelHealth(),
	}
	a.routes()
	return a, st
}

func postJSON(a *API, path string, payload any, cookie *http.Cookie) *httptest.ResponseRecorder {
	b, _ := json.Marshal(payload)
	req := httptest.NewRequest("POST", path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	return rec
}

func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == cookieName && c.Value != "" {
			return c
		}
	}
	return nil
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func TestPasswordRegisterLoginChangeReset(t *testing.T) {
	a, st := newAuthTestAPI(t)
	email := "teacher@example.com"

	rec := postJSON(a, "/api/auth/register", map[string]string{"email": email, "password": "Teach2026abc"}, nil)
	if rec.Code != 200 {
		t.Fatalf("register status=%d body=%s", rec.Code, rec.Body.String())
	}
	if sessionCookie(rec) == nil {
		t.Fatal("register should set session cookie")
	}
	row, err := st.GetUserByEmail(email)
	if err != nil || !st.HasPassword(row.ID) {
		t.Fatalf("user should have password: err=%v", err)
	}

	// 重复注册应拒绝
	if rec := postJSON(a, "/api/auth/register", map[string]string{"email": email, "password": "Other2026abc"}, nil); rec.Code != 409 {
		t.Fatalf("duplicate register status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 密码错误 / 正确登录
	if rec := postJSON(a, "/api/auth/login-password", map[string]string{"email": email, "password": "Wrong2026abc"}, nil); rec.Code != 400 {
		t.Fatalf("wrong password status=%d", rec.Code)
	}
	rec = postJSON(a, "/api/auth/login-password", map[string]string{"email": email, "password": "Teach2026abc"}, nil)
	if rec.Code != 200 || sessionCookie(rec) == nil {
		t.Fatalf("password login failed: %d %s", rec.Code, rec.Body.String())
	}
	ck := sessionCookie(rec)

	// 修改密码：当前密码错误应拒绝
	if rec := postJSON(a, "/api/auth/password", map[string]string{"current_password": "bad", "new_password": "NewPass2026x"}, ck); rec.Code != 400 {
		t.Fatalf("wrong current password should fail: %d", rec.Code)
	}
	if rec := postJSON(a, "/api/auth/password", map[string]string{"current_password": "Teach2026abc", "new_password": "NewPass2026x"}, ck); rec.Code != 200 {
		t.Fatalf("change password failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postJSON(a, "/api/auth/login-password", map[string]string{"email": email, "password": "Teach2026abc"}, nil); rec.Code != 400 {
		t.Fatalf("old password should stop working: %d", rec.Code)
	}
	if rec := postJSON(a, "/api/auth/login-password", map[string]string{"email": email, "password": "NewPass2026x"}, nil); rec.Code != 200 {
		t.Fatalf("new password should work: %d", rec.Code)
	}

	// 邮箱验证码重置密码
	if err := st.SaveCode(email, "123456", time.Now().Add(10*time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	if rec := postJSON(a, "/api/auth/reset-password", map[string]string{"email": email, "code": "000000", "new_password": "Reset2026abc"}, nil); rec.Code != 400 {
		t.Fatalf("bad reset code should fail: %d", rec.Code)
	}
	if rec := postJSON(a, "/api/auth/reset-password", map[string]string{"email": email, "code": "123456", "new_password": "Reset2026abc"}, nil); rec.Code != 200 {
		t.Fatalf("reset failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postJSON(a, "/api/auth/login-password", map[string]string{"email": email, "password": "Reset2026abc"}, nil); rec.Code != 200 {
		t.Fatalf("login after reset should work: %d", rec.Code)
	}
}

func TestRegisterClosedAndLegacyAccountLink(t *testing.T) {
	a, st := newAuthTestAPI(t)
	if err := st.SetSiteSetting("open_registration", "0"); err != nil {
		t.Fatal(err)
	}
	if rec := postJSON(a, "/api/auth/register", map[string]string{"email": "new@example.com", "password": "Pass2026abc"}, nil); rec.Code != 403 {
		t.Fatalf("closed registration should reject: %d %s", rec.Code, rec.Body.String())
	}

	// 老账号（验证码创建、无密码）：必须先验证邮箱验证码再设置密码
	legacy, err := st.UpsertUser("legacy@example.com")
	if err != nil {
		t.Fatal(err)
	}
	rec := postJSON(a, "/api/auth/register", map[string]string{"email": "legacy@example.com", "password": "Pass2026abc"}, nil)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "need_code") {
		t.Fatalf("legacy account without code should ask for code: %d %s", rec.Code, rec.Body.String())
	}
	if err := st.SaveCode("legacy@example.com", "654321", time.Now().Add(10*time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	rec = postJSON(a, "/api/auth/register", map[string]string{"email": "legacy@example.com", "password": "Pass2026abc", "code": "654321"}, nil)
	if rec.Code != 200 || sessionCookie(rec) == nil {
		t.Fatalf("legacy link with code failed: %d %s", rec.Code, rec.Body.String())
	}
	if !st.HasPassword(legacy.ID) {
		t.Fatal("legacy account should now have password")
	}
}

func TestPasswordValidation(t *testing.T) {
	if validPassword("short1") == nil {
		t.Fatal("short password should be rejected")
	}
	if validPassword("onlyletters") == nil || validPassword("12345678") == nil {
		t.Fatal("password without digit/letter should be rejected")
	}
	if validPassword("GoodPass2026") != nil {
		t.Fatal("valid password should pass")
	}
	if !verifyPassword("GoodPass2026", hashPassword("GoodPass2026")) {
		t.Fatal("hash verify failed")
	}
	if verifyPassword("OtherPass2026", hashPassword("GoodPass2026")) {
		t.Fatal("wrong password should not verify")
	}
}

func TestOCRUsesOwnVisionModelWithoutQuota(t *testing.T) {
	a, st := newAuthTestAPI(t)
	var gotModel, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		gotModel = ""
		gotAuth = r.Header.Get("Authorization")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if m, ok := body["model"].(string); ok {
			gotModel = m
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "黑板上的文字"}}},
			"usage":   map[string]any{"prompt_tokens": 12, "completion_tokens": 4},
		})
	}))
	defer srv.Close()
	u, _ := st.UpsertUser("ocr@example.com")
	if _, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "我的视觉", BaseURL: srv.URL + "/v1", Key: "own-secret-key", Model: "my-vl", Vision: true}); err != nil {
		t.Fatal(err)
	}
	f, err := a.saveUserFile(u, "page.jpg", "", []byte{0xff, 0xd8, 0xff, 0xd9})
	if err != nil {
		t.Fatal(err)
	}
	rec := postJSON(a, "/api/ocr", map[string]string{"file_id": f.ID}, sessionCookieForUser(t, a, u.Email))
	if rec.Code != 200 {
		t.Fatalf("ocr status=%d body=%s", rec.Code, rec.Body.String())
	}
	out := decodeBody(t, rec)
	if out["text"] != "黑板上的文字" || out["own"] != true {
		t.Fatalf("unexpected ocr response: %v", out)
	}
	if gotModel != "my-vl" || gotAuth != "Bearer own-secret-key" {
		t.Fatalf("own model should be used: model=%q auth=%q", gotModel, gotAuth)
	}
	used, _ := st.UsageToday(u.ID)
	if used != 0 {
		t.Fatalf("own model OCR should not consume platform quota, used=%d", used)
	}
}

func sessionCookieForUser(t *testing.T, a *API, email string) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	a.setSessionCookie(rec, req, email)
	ck := sessionCookie(rec)
	if ck == nil {
		t.Fatal("failed to make session cookie")
	}
	return ck
}

func TestAIJobUsesOwnModelWithoutQuota(t *testing.T) {
	a, st := newAuthTestAPI(t)
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"今日简报\"}}],\"usage\":{\"prompt_tokens\":8,\"completion_tokens\":4}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	u, _ := st.UpsertUser("job@example.com")
	um, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "我的文本", BaseURL: srv.URL + "/v1", Key: "job-secret", Model: "my-chat", Context: 32000})
	if err != nil {
		t.Fatal(err)
	}
	j, err := st.AddAIJob(u.ID, "简报", "说一句早上好", "daily", 8, 0, um.ID)
	if err != nil {
		t.Fatal(err)
	}
	result, errText := a.runAIJob(j, false)
	if errText != "" || !strings.Contains(result, "今日简报") {
		t.Fatalf("job failed: result=%q err=%q", result, errText)
	}
	if gotAuth != "Bearer job-secret" {
		t.Fatalf("own key should be used, got %q", gotAuth)
	}
	used, _ := st.UsageToday(u.ID)
	if used != 0 {
		t.Fatalf("own model job should not use platform quota, used=%d", used)
	}
}
