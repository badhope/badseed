package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

func newPolicyTestAPI(t *testing.T) (*API, *http.Cookie) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.UpsertUser("policy@example.com")
	if err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: config.Config{Secret: "policy-secret"}, st: st, mux: http.NewServeMux(), metrics: newMetrics()}
	a.routes()
	cookie := &http.Cookie{Name: cookieName, Value: a.signVer(u.Email, 9999999999, a.sessionVer(u.ID))}
	return a, cookie
}

func TestMainPageCSPAndAPINoStore(t *testing.T) {
	a, _ := newPolicyTestAPI(t)
	h := a.Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/site/status", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"script-src 'self'", "object-src 'none'", "frame-ancestors 'none'", "connect-src 'self'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("主站 CSP 缺少 %q: %s", want, csp)
		}
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("API 应禁止缓存：%q", rec.Header().Get("Cache-Control"))
	}
}

func TestCSRFCrossOriginMutationRejected(t *testing.T) {
	a, cookie := newPolicyTestAPI(t)
	h := a.Handler()
	do := func(origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://example.com/api/push/subscribe", strings.NewReader(testPushSubscriptionJSON("https://push.example.test/x", 2)))
		req.Host = "example.com"
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	bad := do("https://evil.example")
	if bad.Code != http.StatusForbidden || !strings.Contains(bad.Body.String(), "跨站请求被拒绝") {
		t.Fatalf("跨站写请求应被拒绝：%d %s", bad.Code, bad.Body.String())
	}
	nullOrigin := do("null")
	if nullOrigin.Code != http.StatusForbidden {
		t.Fatalf("Origin: null 应被拒绝：%d %s", nullOrigin.Code, nullOrigin.Body.String())
	}
	same := do("http://example.com")
	if same.Code == http.StatusForbidden {
		t.Fatalf("同源写请求不应被 CSRF 拦截：%d %s", same.Code, same.Body.String())
	}
	noOrigin := do("")
	if noOrigin.Code == http.StatusForbidden {
		t.Fatalf("无 Origin 的 API 客户端不应被拦截：%d %s", noOrigin.Code, noOrigin.Body.String())
	}
}

func TestWorkspacePreviewDocSandboxLifecycle(t *testing.T) {
	a, cookie := newPolicyTestAPI(t)
	h := a.Handler()
	body, _ := json.Marshal(map[string]string{"html": `<!doctype html><h1>预览</h1><script>window.x=1</script>`})
	req := httptest.NewRequest(http.MethodPost, "http://example.com/api/workspace/preview-doc", strings.NewReader(string(body)))
	req.Host = "example.com"
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("创建预览失败：%d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || !strings.HasPrefix(out.URL, "/api/workspace/preview-doc/") {
		t.Fatalf("预览地址不正确：%v %s", err, rec.Body.String())
	}
	// 预览地址不带 Cookie 也能打开（新窗口/iframe），但响应必须是不透明源沙箱且只能由本站嵌入。
	get := httptest.NewRequest(http.MethodGet, "http://example.com"+out.URL, nil)
	get.Host = "example.com"
	got := httptest.NewRecorder()
	h.ServeHTTP(got, get)
	if got.Code != 200 || !strings.Contains(got.Body.String(), "<h1>预览</h1>") {
		t.Fatalf("读取预览失败：%d %s", got.Code, got.Body.String())
	}
	csp := got.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox allow-scripts") || strings.Contains(csp, "allow-same-origin") {
		t.Fatalf("预览 CSP 必须沙箱且不能给同源权限：%s", csp)
	}
	if got.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("预览应只允许本站嵌入：%q", got.Header().Get("X-Frame-Options"))
	}
	missing := httptest.NewRecorder()
	h.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "http://example.com/api/workspace/preview-doc/not-a-real-token", nil))
	if missing.Code != http.StatusGone || !strings.Contains(missing.Body.String(), "预览已过期") {
		t.Fatalf("失效预览应返回明确页面：%d %s", missing.Code, missing.Body.String())
	}
}
