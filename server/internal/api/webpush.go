package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/store"
)

// Web Push 订阅与发送：遵循标准 Push API / VAPID（RFC 8030 / RFC 8291），
// 订阅列表存账号偏好 push_subscriptions（JSON），每账号最多 5 台设备。
const maxPushSubscriptions = 5

type pushKeys struct {
	P256dh string `json:"p256dh"`
	Auth   string `json:"auth"`
}

type pushSubscription struct {
	Endpoint  string   `json:"endpoint"`
	Keys      pushKeys `json:"keys"`
	UserAgent string   `json:"ua,omitempty"`
	CreatedAt int64    `json:"created_at,omitempty"`
}

var (
	pushVAPIDMu         sync.Mutex
	pushSubjectWarnOnce sync.Once
	pushSendFn          = webpush.SendNotification
	pushHTTP            = safehttp.NewClient(10 * time.Second)
)

func (a *API) pushSubscriptions(userID int64) []pushSubscription {
	raw := strings.TrimSpace(a.st.GetPref(userID, "push_subscriptions"))
	if raw == "" {
		return nil
	}
	var subs []pushSubscription
	if err := json.Unmarshal([]byte(raw), &subs); err != nil {
		return nil
	}
	return subs
}

func (a *API) savePushSubscriptions(userID int64, subs []pushSubscription) error {
	if subs == nil {
		subs = []pushSubscription{}
	}
	raw, err := json.Marshal(subs)
	if err != nil {
		return err
	}
	return a.st.SetPref(userID, "push_subscriptions", string(raw))
}

// ensurePushVAPID 首次启用时生成并持久化 VAPID 密钥；私钥只留服务端，公钥下发给浏览器。
func (a *API) ensurePushVAPID() (publicKey, privateKey string, err error) {
	pushVAPIDMu.Lock()
	defer pushVAPIDMu.Unlock()
	publicKey = strings.TrimSpace(a.st.GetSiteSetting("vapid_public_key"))
	privateKey = strings.TrimSpace(a.st.GetSiteSetting("vapid_private_key"))
	if publicKey != "" && privateKey != "" {
		return publicKey, privateKey, nil
	}
	privateKey, publicKey, err = webpush.GenerateVAPIDKeys()
	if err != nil {
		return "", "", err
	}
	if err := a.st.SetSiteSetting("vapid_public_key", publicKey); err != nil {
		return "", "", err
	}
	if err := a.st.SetSiteSetting("vapid_private_key", privateKey); err != nil {
		return "", "", err
	}
	return publicKey, privateKey, nil
}

func validPushSubject(raw string) bool {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "mailto:") {
		addr := strings.TrimSpace(strings.TrimPrefix(raw, "mailto:"))
		return strings.Contains(addr, "@") && !strings.HasSuffix(strings.ToLower(addr), ".local")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	// 本地开发允许 localhost 的 http；公网仍必须是 https。
	return u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
}

// pushSubject 优先使用 BS_VAPID_SUBJECT，其次使用 BS_PUBLIC_URL；未配置时回退占位邮箱并返回 false。
func (a *API) pushSubject() (string, bool) {
	if s := strings.TrimSpace(a.cfg.VAPIDSubject); validPushSubject(s) {
		return s, true
	}
	if u := strings.TrimRight(strings.TrimSpace(a.cfg.PublicURL), "/"); validPushSubject(u) {
		return u, true
	}
	return "mailto:admin@badseed.local", false
}

func validPushKey(raw string, wantLen int, firstByte byte) bool {
	raw = strings.TrimRight(strings.TrimSpace(raw), "=")
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(b) != wantLen {
		return false
	}
	if firstByte != 0 && b[0] != firstByte {
		return false
	}
	return true
}

func validPushSubscription(s pushSubscription) error {
	u, err := url.Parse(strings.TrimSpace(s.Endpoint))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("推送订阅地址无效")
	}
	if len(s.Endpoint) > 1500 {
		return fmt.Errorf("推送订阅地址过长")
	}
	if strings.TrimSpace(s.Keys.P256dh) == "" || strings.TrimSpace(s.Keys.Auth) == "" {
		return fmt.Errorf("推送订阅缺少加密密钥")
	}
	if !validPushKey(s.Keys.P256dh, 65, 0x04) {
		return fmt.Errorf("推送订阅 p256dh 密钥格式不正确")
	}
	if !validPushKey(s.Keys.Auth, 16, 0) {
		return fmt.Errorf("推送订阅 auth 密钥格式不正确")
	}
	return nil
}

// sendPushToUser 向该账号所有已注册设备发送标准 Web Push；返回成功与失败数量，自动清理 404/410 失效订阅。
func (a *API) sendPushToUser(userID int64, title, body, target string) (sent, failed int) {
	subs := a.pushSubscriptions(userID)
	if len(subs) == 0 {
		return 0, 0
	}
	publicKey, privateKey, err := a.ensurePushVAPID()
	if err != nil {
		log.Printf("[push] generate VAPID failed: %v", err)
		return 0, len(subs)
	}
	payload, _ := json.Marshal(map[string]any{"title": title, "body": body, "url": target})
	subject, subjectOK := a.pushSubject()
	if !subjectOK {
		pushSubjectWarnOnce.Do(func() {
			log.Printf("[push] VAPID 联系地址尚未配置，暂用占位邮箱；请设置 BS_PUBLIC_URL 或 BS_VAPID_SUBJECT")
		})
	}
	opts := &webpush.Options{
		HTTPClient:      pushHTTP,
		Subscriber:      subject,
		TTL:             3600,
		VAPIDPublicKey:  publicKey,
		VAPIDPrivateKey: privateKey,
	}
	kept := make([]pushSubscription, 0, len(subs))
	for _, sub := range subs {
		ws := &webpush.Subscription{Endpoint: sub.Endpoint, Keys: webpush.Keys{P256dh: sub.Keys.P256dh, Auth: sub.Keys.Auth}}
		resp, err := pushSendFn(payload, ws, opts)
		if err != nil {
			failed++
			kept = append(kept, sub)
			log.Printf("[push] notify user %d failed: %v", userID, err)
			continue
		}
		status := 0
		respBody := ""
		if resp != nil {
			status = resp.StatusCode
			rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
			respBody = firstLine(string(rawBody), 160)
			_ = resp.Body.Close()
		}
		// 400（密钥/订阅损坏）、404、410（浏览器已取消）都说明该订阅已不可恢复，直接移除；
		// 401/403 多半是 VAPID 配置问题，429/5xx 是暂时问题，保留订阅等待下次重试。
		if status == http.StatusBadRequest || status == http.StatusNotFound || status == http.StatusGone {
			failed++
			log.Printf("[push] prune user %d subscription status=%d body=%s", userID, status, respBody)
			continue
		}
		if resp != nil && (status < 200 || status >= 300) {
			failed++
			kept = append(kept, sub)
			log.Printf("[push] notify user %d failed status=%d body=%s", userID, status, respBody)
			continue
		}
		sent++
		kept = append(kept, sub)
	}
	if len(kept) != len(subs) {
		if err := a.savePushSubscriptions(userID, kept); err != nil {
			log.Printf("[push] prune subscriptions user %d failed: %v", userID, err)
		}
	}
	return sent, failed
}

func (a *API) handlePushStatus(w http.ResponseWriter, r *http.Request, u store.User) {
	publicKey, _, err := a.ensurePushVAPID()
	if err != nil {
		writeErr(w, 500, "生成推送密钥失败")
		return
	}
	n := len(a.pushSubscriptions(u.ID))
	subject, subjectOK := a.pushSubject()
	writeJSON(w, 200, map[string]any{
		"public_key": publicKey, "count": n, "subscribed": n > 0, "max": maxPushSubscriptions,
		"subject_configured": subjectOK, "subject": subject,
	})
}

// pushAdminView 返回管理员可见的推送配置状态，不包含私钥。
func (a *API) pushAdminView() map[string]any {
	publicKey, _, err := a.ensurePushVAPID()
	subject, subjectOK := a.pushSubject()
	view := map[string]any{
		"ready": err == nil && subjectOK, "public_key": publicKey, "subject": subject,
		"subject_configured": subjectOK, "users": a.st.CountPref("push_subscriptions"),
	}
	if err != nil {
		view["error"] = "生成推送密钥失败"
	}
	return view
}

// handleAdminPushRotate 轮换 VAPID 密钥并清空所有账号的旧订阅，旧设备需要重新开启推送。
func (a *API) handleAdminPushRotate(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct{ Confirm bool }
	_ = readJSON(r, &in)
	if !in.Confirm {
		writeErr(w, 400, "请确认轮换推送密钥：所有设备都需要重新开启后台推送")
		return
	}
	pushVAPIDMu.Lock()
	privateKey, publicKey, err := webpush.GenerateVAPIDKeys()
	if err == nil {
		err = a.st.SetSiteSetting("vapid_public_key", publicKey)
	}
	if err == nil {
		err = a.st.SetSiteSetting("vapid_private_key", privateKey)
	}
	var cleared int64
	if err == nil {
		cleared, err = a.st.ClearPrefAll("push_subscriptions")
	}
	pushVAPIDMu.Unlock()
	if err != nil {
		log.Printf("[push] rotate VAPID failed: %v", err)
		writeErr(w, 500, "轮换推送密钥失败")
		return
	}
	a.audit(u, "轮换推送密钥", "push:vapid", fmt.Sprintf("cleared_subscriptions=%d", cleared))
	writeJSON(w, 200, map[string]any{"ok": true, "cleared": cleared, "push": a.pushAdminView()})
}

func (a *API) handlePushSubscribe(w http.ResponseWriter, r *http.Request, u store.User) {
	var in pushSubscription
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		writeErr(w, 400, "订阅数据格式不正确")
		return
	}
	in.Endpoint = strings.TrimSpace(in.Endpoint)
	in.Keys.P256dh = strings.TrimSpace(in.Keys.P256dh)
	in.Keys.Auth = strings.TrimSpace(in.Keys.Auth)
	in.UserAgent = firstLine(r.UserAgent(), 180)
	if err := validPushSubscription(in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if _, _, err := a.ensurePushVAPID(); err != nil {
		writeErr(w, 500, "生成推送密钥失败")
		return
	}
	subs := a.pushSubscriptions(u.ID)
	in.CreatedAt = time.Now().Unix()
	replaced := false
	for i := range subs {
		if subs[i].Endpoint == in.Endpoint {
			subs[i] = in
			replaced = true
			break
		}
	}
	if !replaced {
		if len(subs) >= maxPushSubscriptions {
			writeErr(w, 400, fmt.Sprintf("最多支持 %d 台设备接收推送，请先在旧设备关闭", maxPushSubscriptions))
			return
		}
		subs = append(subs, in)
	}
	if err := a.savePushSubscriptions(u.ID, subs); err != nil {
		writeErr(w, 500, "保存推送订阅失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "count": len(subs)})
}

func (a *API) handlePushUnsubscribe(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	endpoint := strings.TrimSpace(in.Endpoint)
	if endpoint == "" {
		writeErr(w, 400, "缺少推送订阅地址")
		return
	}
	subs := a.pushSubscriptions(u.ID)
	kept := make([]pushSubscription, 0, len(subs))
	for _, s := range subs {
		if s.Endpoint != endpoint {
			kept = append(kept, s)
		}
	}
	if err := a.savePushSubscriptions(u.ID, kept); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "count": len(kept)})
}

func (a *API) handlePushTest(w http.ResponseWriter, r *http.Request, u store.User) {
	if !limiter.allow("push-test:"+fmt.Sprint(u.ID), 10, time.Minute) {
		rateLimited(w, "测试太频繁，请稍后再试")
		return
	}
	if len(a.pushSubscriptions(u.ID)) == 0 {
		writeErr(w, 400, "当前设备还没有开启后台推送")
		return
	}
	sent, failed := a.sendPushToUser(u.ID, "Badseed 后台推送测试", "如果你看到这条通知，说明关闭页面后也能收到提醒和任务完成消息了。", "/automation")
	if sent == 0 {
		writeErr(w, 502, "推送发送失败，请重新开启后再试")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "sent": sent, "failed": failed})
}
