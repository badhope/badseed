package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/store"
)

var webhookClient = safehttp.NewClient(8 * time.Second)

// webhookPayload 按常见国内群机器人格式生成推送体：飞书、钉钉、企业微信，其余按通用 JSON。
func webhookPayload(target, text string) []byte {
	host := ""
	if u, err := url.Parse(target); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	var body any
	switch {
	case strings.Contains(host, "feishu.cn") || strings.Contains(host, "larksuite.com"):
		body = map[string]any{"msg_type": "text", "content": map[string]any{"text": text}}
	case strings.Contains(host, "dingtalk.com"):
		body = map[string]any{"msgtype": "text", "text": map[string]any{"content": text}}
	case strings.Contains(host, "qyapi.weixin.qq.com"):
		body = map[string]any{"msgtype": "text", "text": map[string]any{"content": text}}
	default:
		body = map[string]any{"text": text, "content": text}
	}
	b, _ := json.Marshal(body)
	return b
}

func pushWebhook(target, text string) error {
	req, err := http.NewRequest("POST", target, bytes.NewReader(webhookPayload(target, text)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := webhookClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errHTTPStatus(resp.StatusCode)
	}
	return nil
}

type errHTTPStatus int

func (e errHTTPStatus) Error() string {
	return "推送地址返回 HTTP " + strconv.Itoa(int(e))
}

func (a *API) webhookURL(userID int64) string {
	return strings.TrimSpace(a.st.GetPref(userID, "webhook_url"))
}

func (a *API) handleGetWebhook(w http.ResponseWriter, r *http.Request, u store.User) {
	writeJSON(w, 200, map[string]any{"url": a.webhookURL(u.ID)})
}

func (a *API) handleSetWebhook(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct{ URL string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	raw := strings.TrimSpace(in.URL)
	if raw != "" {
		if len(raw) > 600 {
			writeErr(w, 400, "地址太长")
			return
		}
		if err := safehttp.ValidPublicURL(raw); err != nil {
			writeErr(w, 400, "推送地址不合法："+err.Error())
			return
		}
	}
	if err := a.st.SetPref(u.ID, "webhook_url", raw); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleTestWebhook(w http.ResponseWriter, r *http.Request, u store.User) {
	target := a.webhookURL(u.ID)
	if target == "" {
		writeErr(w, 400, "先保存一个推送地址")
		return
	}
	if !limiter.allow("webhook-test:"+clientIP(r), 10, time.Minute) {
		rateLimited(w, "测试太频繁，请稍后再试")
		return
	}
	if err := pushWebhook(target, "这是一条来自 Badseed 的测试通知：如果你看到它，说明提醒和 AI 简报可以推送到这里了。"); err != nil {
		writeErr(w, 502, "推送失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
