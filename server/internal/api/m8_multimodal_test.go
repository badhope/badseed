package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 30, G: 120, B: 220, A: 255})
	img.Set(1, 1, color.RGBA{R: 240, G: 180, B: 40, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeImageProvider 模拟 OpenAI 兼容的 /images/generations 接口；strictFormat=true 时在首轮拒绝 response_format。
func fakeImageProvider(t *testing.T, strictFormat bool) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var calls []map[string]any
	pngB64 := base64.StdEncoding.EncodeToString(tinyPNG(t))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer img-key" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/v1/images/generations" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		mu.Lock()
		calls = append(calls, body)
		mu.Unlock()
		if strictFormat {
			if _, ok := body["response_format"]; ok {
				http.Error(w, `{"error":{"message":"response_format is not supported"}}`, http.StatusBadRequest)
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"b64_json": pngB64, "revised_prompt": "一只在窗边的橘猫，柔和晨光"}},
		})
	}))
	return srv, &calls
}

func TestImageCapabilityGenerateAndChatCommand(t *testing.T) {
	srv, calls := fakeImageProvider(t, true)
	defer srv.Close()
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")

	// 保存 BYOK 图片生成能力
	body := `{"mode":"own","base":"` + srv.URL + `/v1","key":"img-key","model":"img-model"}`
	rec := reqToken(a, http.MethodPut, "/api/capabilities/image", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("保存图片能力失败：%d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodGet, "/api/capabilities", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"configured":true`) || strings.Contains(rec.Body.String(), "img-key") {
		t.Fatalf("能力状态异常（不应回显密钥）：%d %s", rec.Code, rec.Body.String())
	}

	// 直接调用图片生成接口：首次带 response_format 被拒后自动重试无该字段
	rec = reqToken(a, http.MethodPost, "/api/images/generate", tok, strings.NewReader(`{"prompt":"一只橘猫","size":"512x512","n":1}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("图片生成失败：%d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Images []generatedImage `json:"images"`
		Size   string           `json:"size"`
		Model  string           `json:"model"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Images) != 1 || out.Size != "512x512" || out.Model != "img-model" {
		t.Fatalf("图片生成返回异常：%v %s", err, rec.Body.String())
	}
	if len(*calls) < 2 {
		t.Fatalf("应发生 response_format 兼容重试，调用次数=%d", len(*calls))
	}
	img := out.Images[0]
	if img.FileID == "" || !strings.HasPrefix(img.URL, "/api/files/") || img.RevisedPrompt == "" {
		t.Fatalf("生成图片元信息不完整：%+v", img)
	}
	rec = reqToken(a, http.MethodGet, img.URL, tok, nil, "")
	if rec.Code != 200 || !bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG")) {
		t.Fatalf("生成图片未正确保存/读取：%d %s", rec.Code, rec.Body.String())
	}
	files, _ := st.ListFiles(u.ID, 20)
	if len(files) != 1 || files[0].Kind != "image" || files[0].ID != img.FileID {
		t.Fatalf("生成图片未进入资料库：%+v", files)
	}

	// 对话里 /image：不依赖任何聊天模型，走同一套 SSE 并落库用户/助手消息
	rec = reqToken(a, http.MethodPost, "/api/chat", tok, strings.NewReader(`{"message":"/image 雨夜霓虹灯下的城市街道"}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("对话画图失败：%d %s", rec.Code, rec.Body.String())
	}
	stream := rec.Body.String()
	if !strings.Contains(stream, `"type":"meta"`) || !strings.Contains(stream, `"type":"done"`) || !strings.Contains(stream, "![雨夜霓虹灯下的城市街道](") || !strings.Contains(stream, "/api/files/") {
		t.Fatalf("对话画图 SSE 异常：%s", stream)
	}
	var meta struct {
		SessionID string `json:"session_id"`
		Type      string `json:"type"`
	}
	for _, line := range strings.Split(stream, "\n") {
		if strings.HasPrefix(line, "data: ") {
			_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &meta)
			if meta.SessionID != "" {
				break
			}
		}
	}
	if meta.SessionID == "" {
		t.Fatalf("SSE 缺少 session_id：%s", stream)
	}
	sess, err := st.GetSession(u.ID, meta.SessionID)
	if err != nil || sess.Title == "" || sess.Title == "新对话" {
		t.Fatalf("会话未创建/标题未更新：%+v %v", sess, err)
	}
	msgs, _ := st.ListMessages(u.ID, sess.ID)
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[1].Role != "assistant" || !strings.Contains(msgs[1].Content, "![") {
		t.Fatalf("对话画图消息未持久化：%+v", msgs)
	}

	// 未配置图片能力的用户应得到明确引导
	u2, err := st.UpsertUser("other@example.com")
	if err != nil {
		t.Fatal(err)
	}
	tok2 := "bsk_full_testtoken_other_1234567890"
	if _, err := st.CreateAPIToken(u2.ID, "full", "other", hashAPIToken(tok2), "full"); err != nil {
		t.Fatal(err)
	}
	rec = reqToken(a, http.MethodPost, "/api/images/generate", tok2, strings.NewReader(`{"prompt":"一只猫"}`), "application/json")
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "图片生成尚未开通") {
		t.Fatalf("未配置图片能力提示异常：%d %s", rec.Code, rec.Body.String())
	}
}

func TestRealtimeVoiceProxyAndTranscriptSave(t *testing.T) {
	var mu sync.Mutex
	var gotAuth, gotPath, gotModel string
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotModel = r.URL.Query().Get("model")
		mu.Unlock()
		if gotAuth != "Bearer rt-key" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			typ, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(typ, []byte(`{"echo":`+string(msg)+`}`))
		}
	}))
	defer up.Close()

	a, st, u := newV99TestAPI(t)
	a.cfg.DataDir = t.TempDir() // 避免 transcript 写入共享测试目录
	tok := makeToken(t, st, u, "full")
	body := `{"mode":"own","base":"` + up.URL + `/v1","key":"rt-key","model":"rt-model","voice":"alloy"}`
	rec := reqToken(a, http.MethodPut, "/api/capabilities/realtime", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("保存 realtime 能力失败：%d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodGet, "/api/voice/info", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"realtime":true`) {
		t.Fatalf("voice/info 未标明实时语音就绪：%d %s", rec.Code, rec.Body.String())
	}

	apiSrv := httptest.NewServer(a.Handler())
	defer apiSrv.Close()
	wsURL := "ws" + strings.TrimPrefix(apiSrv.URL, "http") + "/api/voice/realtime"
	header := http.Header{"Authorization": []string{"Bearer " + tok}}
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, header)
	if err != nil {
		t.Fatalf("连接实时语音代理失败：%v resp=%v", err, resp)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"session.update"}`)); err != nil {
		t.Fatal(err)
	}
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("读取代理回执失败：%v", err)
	}
	if !strings.Contains(string(msg), `"echo":{"type":"session.update"}`) {
		t.Fatalf("代理未透传消息：%s", string(msg))
	}
	_ = conn.Close()
	mu.Lock()
	if gotAuth != "Bearer rt-key" || gotPath != "/v1/realtime" || gotModel != "rt-model" {
		mu.Unlock()
		t.Fatalf("上游连接参数异常：auth=%q path=%q model=%q", gotAuth, gotPath, gotModel)
	}
	mu.Unlock()

	// 跨站 Origin 必须被拒绝（握手状态 403）
	h2 := http.Header{"Authorization": []string{"Bearer " + tok}, "Origin": []string{"https://evil.example"}}
	if _, resp2, err2 := websocket.DefaultDialer.Dial(wsURL, h2); err2 == nil || resp2 == nil || resp2.StatusCode != 403 {
		t.Fatalf("跨站 WebSocket 应被拒绝：err=%v resp=%v", err2, resp2)
	}

	// 未配置实时语音的用户得到 503 引导
	u2, _ := st.UpsertUser("other@example.com")
	tok2 := "bsk_full_testtoken_other_1234567890"
	if _, err := st.CreateAPIToken(u2.ID, "full", "other", hashAPIToken(tok2), "full"); err != nil {
		t.Fatal(err)
	}
	h3 := http.Header{"Authorization": []string{"Bearer " + tok2}}
	if _, resp3, err3 := websocket.DefaultDialer.Dial(wsURL, h3); err3 == nil || resp3 == nil || resp3.StatusCode != 503 {
		t.Fatalf("未配置用户应得到 503：err=%v resp=%v", err3, resp3)
	}

	// 通话记录保存到会话
	rec = reqToken(a, http.MethodPost, "/api/sessions", tok, strings.NewReader(`{}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建会话失败：%d %s", rec.Code, rec.Body.String())
	}
	var sessOut struct {
		Session struct {
			ID string `json:"id"`
		} `json:"session"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &sessOut)
	if sessOut.Session.ID == "" {
		t.Fatalf("会话 ID 为空：%s", rec.Body.String())
	}
	rec = reqToken(a, http.MethodPost, "/api/sessions/"+sessOut.Session.ID+"/voice-messages", tok,
		strings.NewReader(`{"messages":[{"role":"user","content":"你好，实时语音"},{"role":"assistant","content":"你好，我能听见"},{"role":"bad","content":"x"}]}`), "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"saved":2`) {
		t.Fatalf("保存通话记录失败：%d %s", rec.Code, rec.Body.String())
	}
	msgs, _ := st.ListMessages(u.ID, sessOut.Session.ID)
	if len(msgs) != 2 || msgs[0].Content != "你好，实时语音" || msgs[1].Role != "assistant" {
		t.Fatalf("通话记录未正确保存：%+v", msgs)
	}
	s, _ := st.GetSession(u.ID, sessOut.Session.ID)
	if s.Title != "你好，实时语音" {
		t.Fatalf("会话标题未按首句更新：%q", s.Title)
	}
}
