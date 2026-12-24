package api

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webpush "github.com/SherClockHolmes/webpush-go"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

func testPushKey(seed byte, n int, first byte) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed + byte(i)
	}
	if first != 0 {
		b[0] = first
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func testPushSubscriptionJSON(endpoint string, seed byte) string {
	return `{"endpoint":"` + endpoint + `","keys":{"p256dh":"` + testPushKey(seed, 65, 0x04) + `","auth":"` + testPushKey(seed+1, 16, 0) + `"}}`
}

func TestWebPushSubscriptionLifecycle(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.UpsertUser("push@example.com")
	if err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: config.Config{Secret: "push-secret", PublicURL: "https://example.com"}, st: st, mux: http.NewServeMux()}
	a.routes()
	cookie := &http.Cookie{Name: cookieName, Value: a.signVer(u.Email, 9999999999, a.sessionVer(u.ID))}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		a.mux.ServeHTTP(rec, req)
		return rec
	}
	rec := do(http.MethodGet, "/api/push/status", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"public_key"`) {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	if st.GetSiteSetting("vapid_private_key") == "" {
		t.Fatal("应生成并持久化 VAPID 密钥")
	}
	if !strings.Contains(rec.Body.String(), `"subject_configured":true`) {
		t.Fatalf("status 应标明 VAPID 联系地址已配置：%s", rec.Body.String())
	}
	sub := testPushSubscriptionJSON("https://push.example.test/abc", 1)
	rec = do(http.MethodPost, "/api/push/subscribe", sub)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"count":1`) {
		t.Fatalf("subscribe: %d %s", rec.Code, rec.Body.String())
	}
	// 同一 endpoint 再次订阅只更新，不重复占用设备名额
	sub2 := testPushSubscriptionJSON("https://push.example.test/abc", 9)
	rec = do(http.MethodPost, "/api/push/subscribe", sub2)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"count":1`) {
		t.Fatalf("resubscribe: %d %s", rec.Code, rec.Body.String())
	}
	if got := a.pushSubscriptions(u.ID); len(got) != 1 || got[0].Keys.P256dh != testPushKey(9, 65, 0x04) {
		t.Fatalf("订阅应被更新：%+v", got)
	}
	oldSend := pushSendFn
	defer func() { pushSendFn = oldSend }()
	calls := 0
	pushSendFn = func(message []byte, s *webpush.Subscription, opts *webpush.Options) (*http.Response, error) {
		calls++
		if s.Endpoint != "https://push.example.test/abc" || opts.VAPIDPrivateKey == "" || opts.Subscriber != "https://example.com" {
			t.Fatalf("VAPID 或订阅参数不正确：%+v %+v", s, opts)
		}
		var payload map[string]any
		if err := json.Unmarshal(message, &payload); err != nil || payload["body"] == "" {
			t.Fatalf("payload 不正确：%s", message)
		}
		return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	}
	rec = do(http.MethodPost, "/api/push/test", "")
	if rec.Code != 200 || calls != 1 {
		t.Fatalf("test send: %d calls=%d %s", rec.Code, calls, rec.Body.String())
	}
	// 失效订阅返回 410 时自动清理
	pushSendFn = func(message []byte, s *webpush.Subscription, opts *webpush.Options) (*http.Response, error) {
		return &http.Response{StatusCode: 410, Body: io.NopCloser(strings.NewReader("gone"))}, nil
	}
	if sent, failed := a.sendPushToUser(u.ID, "t", "b", "/"); sent != 0 || failed != 1 {
		t.Fatalf("410 应计失败：sent=%d failed=%d", sent, failed)
	}
	if got := a.pushSubscriptions(u.ID); len(got) != 0 {
		t.Fatalf("410 订阅应被清理：%+v", got)
	}
	// 删除接口
	_ = do(http.MethodPost, "/api/push/subscribe", sub)
	rec = do(http.MethodDelete, "/api/push/subscribe", `{"endpoint":"https://push.example.test/abc"}`)
	if rec.Code != 200 || len(a.pushSubscriptions(u.ID)) != 0 {
		t.Fatalf("unsubscribe: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/push/subscribe", `{"endpoint":"http://insecure.test/x","keys":{"p256dh":"a","auth":"b"}}`)
	if rec.Code != 400 {
		t.Fatalf("非 HTTPS endpoint 应拒绝：%d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/push/subscribe", `{"endpoint":"https://push.example.test/bad","keys":{"p256dh":"p256dh-key","auth":"auth-key"}}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "密钥格式不正确") {
		t.Fatalf("损坏密钥应拒绝：%d %s", rec.Code, rec.Body.String())
	}
}

func TestWebPushVAPIDSubjectAndRotation(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.UpsertUser("push-admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SetRole(u.ID, "admin")
	adminUser := store.User{ID: u.ID, Email: u.Email, Tier: u.Tier}
	a := &API{cfg: config.Config{Secret: "push-secret", VAPIDSubject: "mailto:admin@example.com"}, st: st, mux: http.NewServeMux()}
	if sub, ok := a.pushSubject(); !ok || sub != "mailto:admin@example.com" {
		t.Fatalf("优先使用 VAPIDSubject：%q %v", sub, ok)
	}
	// 未配置时回退占位并明确报告未配置
	a.cfg.VAPIDSubject = ""
	a.cfg.PublicURL = ""
	if sub, ok := a.pushSubject(); ok || !strings.Contains(sub, "badseed.local") {
		t.Fatalf("未配置应回退占位并标记未配置：%q %v", sub, ok)
	}
	a.cfg.PublicURL = "https://bs.example.com"
	oldPub, _, _ := a.ensurePushVAPID()
	_ = st.SetPref(u.ID, "push_subscriptions", `[`+testPushSubscriptionJSON("https://push.example.test/abc", 3)+`]`)
	if st.CountPref("push_subscriptions") != 1 {
		t.Fatal("应统计到 1 个已绑定账号")
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/push/rotate", strings.NewReader(`{"confirm":true}`))
	a.handleAdminPushRotate(rec, req, adminUser)
	if rec.Code != 200 || st.CountPref("push_subscriptions") != 0 {
		t.Fatalf("轮换应清理旧订阅：%d %s", rec.Code, rec.Body.String())
	}
	newPub, _, _ := a.ensurePushVAPID()
	if newPub == oldPub {
		t.Fatal("轮换后公钥应变化")
	}
}

func TestUnregisteredAPIRouteJSON404(t *testing.T) {
	a := &API{cfg: config.Config{}, mux: http.NewServeMux()}
	a.routes()
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/extract-key", strings.NewReader(`{}`)))
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"error":"接口不存在"`) {
		t.Fatalf("未知 API 应返回 JSON 404：%d %s", rec.Code, rec.Body.String())
	}
}
