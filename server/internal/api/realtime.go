package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/store"

	"github.com/gorilla/websocket"
)

// realtimeCfg 是实时语音对话（OpenAI Realtime 兼容 WebSocket）配置。
type realtimeCfg struct {
	Base  string
	Key   string
	Model string
	Voice string
}

func (a *API) platformRealtime() realtimeCfg {
	c := realtimeCfg{}
	if svc, ok, _ := a.st.GetExternalService("realtime"); ok {
		c.Base = strings.TrimRight(strings.TrimSpace(svc.Values["base"]), "/")
		c.Key = strings.TrimSpace(svc.Values["key"])
		c.Model = strings.TrimSpace(svc.Values["model"])
		c.Voice = strings.TrimSpace(svc.Values["voice"])
	}
	if c.Model == "" {
		c.Model = "gpt-4o-realtime-preview"
	}
	if c.Voice == "" {
		c.Voice = "alloy"
	}
	return c
}

func (a *API) realtimeForUser(u store.User) (realtimeCfg, bool) {
	plat := a.platformRealtime()
	uc, ok := a.userCapValues(u, "realtime")
	if ok && uc["mode"] == "own" && strings.TrimSpace(uc["base"]) != "" && strings.TrimSpace(uc["key"]) != "" {
		c := realtimeCfg{
			Base:  strings.TrimRight(strings.TrimSpace(uc["base"]), "/"),
			Key:   strings.TrimSpace(uc["key"]),
			Model: strings.TrimSpace(uc["model"]),
			Voice: strings.TrimSpace(uc["voice"]),
		}
		if c.Model == "" {
			c.Model = "gpt-4o-realtime-preview"
		}
		if c.Voice == "" {
			c.Voice = "alloy"
		}
		return c, true
	}
	return plat, false
}

// realtimeUpstreamURL 把 OpenAI 兼容的 http(s) 基础地址转换为 Realtime WebSocket 地址。
func realtimeUpstreamURL(cfg realtimeCfg) (string, error) {
	raw := strings.TrimSpace(cfg.Base)
	if raw == "" {
		return "", errors.New("接口地址为空")
	}
	pu, err := url.Parse(raw)
	if err != nil || pu.Host == "" || pu.User != nil {
		return "", errors.New("实时语音接口地址格式不正确")
	}
	switch strings.ToLower(pu.Scheme) {
	case "https":
		pu.Scheme = "wss"
	case "http":
		pu.Scheme = "ws"
	case "wss", "ws":
		pu.Scheme = strings.ToLower(pu.Scheme)
	default:
		return "", errors.New("实时语音接口地址仅支持 http/https")
	}
	p := strings.TrimRight(pu.Path, "/")
	if p == "" {
		p = "/v1/realtime"
	} else if !strings.HasSuffix(p, "/realtime") {
		p += "/realtime"
	}
	pu.Path = p
	q := pu.Query()
	if strings.TrimSpace(cfg.Model) != "" && q.Get("model") == "" {
		q.Set("model", strings.TrimSpace(cfg.Model))
	}
	pu.RawQuery = q.Encode()
	return pu.String(), nil
}

func realtimeOriginAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true // 非浏览器客户端（CLI/SDK）
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// handleVoiceRealtime 把浏览器同源 WebSocket 透明代理到用户/平台配置的 Realtime 上游，
// 不在服务端解析音频内容，也不把用户 Key 暴露给浏览器。
func (a *API) handleVoiceRealtime(w http.ResponseWriter, r *http.Request, u store.User) {
	cfg, own := a.realtimeForUser(u)
	if cfg.Base == "" || cfg.Key == "" {
		writeErr(w, 503, "实时语音尚未开通：可在设置「模型与能力 → 语音」里填写自己的 Realtime 接口与 Key，或继续使用现有语音识别 + 合成的通话模式")
		return
	}
	if !realtimeOriginAllowed(r) {
		writeErr(w, 403, "跨站请求已拒绝")
		return
	}
	if !limiter.allow("realtime:"+fmt.Sprint(u.ID), 12, time.Minute) {
		rateLimited(w, "实时语音连接太频繁，请稍后再试")
		return
	}
	upURL, err := realtimeUpstreamURL(cfg)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: 12 * time.Second,
		Proxy:            nil,
		Subprotocols:     []string{"realtime"},
	}
	if own && !a.allowPrivateModelURL {
		dialer.NetDialContext = safehttp.DialPublic
	}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+cfg.Key)
	upConn, upResp, err := dialer.DialContext(r.Context(), upURL, header)
	if err != nil {
		status := 0
		if upResp != nil {
			status = upResp.StatusCode
			_ = upResp.Body.Close()
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			writeErr(w, 502, "实时语音服务鉴权失败，请检查 API Key")
		} else if status > 0 {
			writeErr(w, 502, fmt.Sprintf("实时语音服务连接失败（HTTP %d），请检查接口地址、模型或网络", status))
		} else {
			writeErr(w, 502, "连不上实时语音服务，请检查接口地址、模型或网络")
		}
		return
	}
	defer upConn.Close()
	upgrader := websocket.Upgrader{
		HandshakeTimeout: 10 * time.Second,
		CheckOrigin:      realtimeOriginAllowed,
	}
	clientConn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer clientConn.Close()
	upConn.SetReadLimit(2 << 20)
	clientConn.SetReadLimit(2 << 20)

	a.audit(u, "voice.realtime_start", "", "realtime")
	defer a.audit(u, "voice.realtime_end", "", "realtime")

	var wg sync.WaitGroup
	relay := func(src, dst *websocket.Conn) {
		defer wg.Done()
		defer func() {
			_ = src.Close()
			_ = dst.Close()
		}()
		for {
			typ, msg, rerr := src.ReadMessage()
			if rerr != nil {
				return
			}
			_ = dst.SetWriteDeadline(time.Now().Add(15 * time.Second))
			if werr := dst.WriteMessage(typ, msg); werr != nil {
				return
			}
		}
	}
	wg.Add(2)
	go relay(upConn, clientConn)
	go relay(clientConn, upConn)
	wg.Wait()
}

// handleSessionVoiceMessages 把实时语音通话产生的文字记录保存到当前会话，刷新后仍能在对话里回看。
func (a *API) handleSessionVoiceMessages(w http.ResponseWriter, r *http.Request, u store.User) {
	sess, err := a.st.GetSession(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "会话不存在")
		return
	}
	var in struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := readJSONChecked(w, r, &in, 256<<10); err != nil {
		writeErr(w, 400, "请求格式错误或内容过大")
		return
	}
	if len(in.Messages) == 0 {
		writeErr(w, 400, "没有可保存的通话内容")
		return
	}
	if len(in.Messages) > 60 {
		in.Messages = in.Messages[:60]
	}
	saved := 0
	firstUser := ""
	for _, m := range in.Messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		if utf8.RuneCountInString(content) > 4000 {
			content = string([]rune(content)[:4000])
		}
		if _, err := a.st.AddMessage(sess.ID, role, content, ""); err != nil {
			writeErr(w, 500, "保存语音通话记录失败")
			return
		}
		saved++
		if role == "user" && firstUser == "" {
			firstUser = content
		}
	}
	if saved == 0 {
		writeErr(w, 400, "没有有效的通话内容")
		return
	}
	if (sess.Title == "" || sess.Title == "新对话") && firstUser != "" {
		t := truncRunes(strings.Join(strings.Fields(firstUser), " "), 18)
		if t != "" {
			_ = a.st.RenameSession(u.ID, sess.ID, t)
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "saved": saved})
}
