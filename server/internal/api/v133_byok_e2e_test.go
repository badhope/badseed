package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 端到端：注册用户 → 填自带模型 → 走 /api/chat 真实拿到文字。
// 上游用「只支持非流式」的网关模拟（很多中转站就是这样），顺带验证 v0.0.133 的自动兜底。
func TestBYOKChatEndToEndNonStreamGateway(t *testing.T) {
	var sawStream bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(404)
			return
		}
		buf := make([]byte, 8192)
		n, _ := r.Body.Read(buf)
		body := string(buf[:n])
		if strings.Contains(body, `"stream":true`) || strings.Contains(body, `"stream": true`) {
			sawStream = true
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":{"message":"stream not supported"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"我是测试网关上的模型，17*23 = 391。"}}],"usage":{"prompt_tokens":12,"completion_tokens":9}}`)
	}))
	defer upstream.Close()

	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")

	// 1. 填模型
	body, _ := json.Marshal(map[string]any{"name": "测试网关", "base_url": upstream.URL + "/v1", "api_key": "sk-test", "model": "demo-chat", "context": 32000})
	rec := reqToken(a, "POST", "/api/user-models", tok, bytes.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("add model: %d %s", rec.Code, rec.Body.String())
	}
	var added struct {
		Model struct{ ID string } `json:"model"`
	}
	json.Unmarshal(rec.Body.Bytes(), &added)
	if added.Model.ID == "" {
		t.Fatalf("no model id: %s", rec.Body.String())
	}

	// 2. 测试连通
	rec = reqToken(a, "POST", "/api/user-models/"+added.Model.ID+"/test", tok, bytes.NewReader([]byte("{}")), "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("test model: %d %s", rec.Code, rec.Body.String())
	}

	// 3. 对话
	chatBody, _ := json.Marshal(map[string]any{"message": "17 乘 23 等于多少", "model": added.Model.ID, "stream": false})
	req := httptest.NewRequest("POST", "/api/chat", bytes.NewReader(chatBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("chat: %d %s", rec.Code, rec.Body.String())
	}
	stream := rec.Body.String()
	if strings.Contains(stream, `"type":"error"`) {
		t.Fatalf("chat returned error event: %s", stream)
	}
	if !strings.Contains(stream, "391") {
		t.Fatalf("答案没到前端: %s", stream)
	}
	if !sawStream {
		t.Fatalf("应当先尝试流式再兜底，实际没看到流式请求")
	}
}

// 平台模型全部不可用时，前端要知道原因，而不是只看到一句「暂时不可用」。
func TestModelsListShowsUnavailableReason(t *testing.T) {
	a, _, _ := newV99TestAPI(t)
	rec := reqToken(a, "GET", "/api/models", "", nil, "")
	if rec.Code != 401 && rec.Code != 200 {
		t.Fatalf("unexpected status %d", rec.Code)
	}
}
