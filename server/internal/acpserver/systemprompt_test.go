package acpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	sdk "badseed.local/sdk/badseed"
)

func TestACPSystemPromptCapabilityAndAppend(t *testing.T) {
	var mu sync.Mutex
	var created []sdk.CreateTaskInput
	sessionCreates := 0
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"projects": []any{map[string]any{"id": "proj-1", "name": "演示项目"}}})
	})
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sessionCreates++
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"session": map[string]any{"id": "sess-sp-1", "title": "新会话"}})
	})
	mux.HandleFunc("POST /api/agent/tasks", func(w http.ResponseWriter, r *http.Request) {
		var in sdk.CreateTaskInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Errorf("解析任务请求失败：%v", err)
		}
		mu.Lock()
		created = append(created, in)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"task":       map[string]any{"id": "t-acp-sp", "session_id": "sess-sp-1", "status": "running"},
			"session_id": "sess-sp-1",
		})
	})
	mux.HandleFunc("GET /api/agent/tasks/t-acp-sp/events/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		sseWrite(t, w, fl, map[string]any{"id": "t-acp-sp", "session_id": "sess-sp-1", "status": "done", "result": "完成", "live_text": "完成"})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	w := newACPTestWire(t, sdk.New(ts.URL, "test-token"), Options{Project: "演示项目", Model: "model-x", Mode: "auto"})
	initRes := initializeACP(t, w)
	caps, _ := initRes["agentCapabilities"].(map[string]any)
	sessionCaps, _ := caps["sessionCapabilities"].(map[string]any)
	if _, ok := sessionCaps["systemPrompt"].(map[string]any); !ok {
		t.Fatalf("initialize 应声明 sessionCapabilities.systemPrompt：%+v", caps)
	}

	// 非法输入必须在创建任何服务端会话之前拒绝。
	invalid := []map[string]any{
		{"mode": "override", "content": []any{map[string]any{"type": "text", "text": "覆盖"}}},
		{"mode": "append", "content": []any{}},
		{"mode": "append", "content": []any{map[string]any{"type": "image", "data": "AA==", "mimeType": "image/png"}}},
		{"mode": "append", "content": []any{map[string]any{"type": "text", "text": "   "}}},
	}
	for _, sp := range invalid {
		resp := w.call(t, "session/new", map[string]any{"cwd": "/workspace/demo", "mcpServers": []any{}, "systemPrompt": sp})
		if code := errorCodeOf(t, resp); code != -32602 {
			t.Fatalf("非法 systemPrompt %v 应返回 -32602，实际 %d：%+v", sp, code, resp)
		}
	}
	mu.Lock()
	if sessionCreates != 0 {
		t.Fatalf("非法 systemPrompt 不应创建服务端会话，实际创建 %d 次", sessionCreates)
	}
	mu.Unlock()

	newRes := resultOf(t, w.call(t, "session/new", map[string]any{
		"cwd": "/workspace/demo", "mcpServers": []any{},
		"systemPrompt": map[string]any{
			"mode": "append",
			"content": []any{
				map[string]any{"type": "text", "text": " 优先使用中文回答  "},
				map[string]any{"type": "text", "text": "修改前先跑测试"},
			},
		},
	}))
	if newRes["sessionId"] != "sess-sp-1" {
		t.Fatalf("session/new 异常：%+v", newRes)
	}
	promptRes := resultOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "sess-sp-1",
		"prompt":    []any{map[string]any{"type": "text", "text": "你好"}},
	}))
	if promptRes["stopReason"] != "end_turn" {
		t.Fatalf("prompt 异常：%+v", promptRes)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(created) != 1 {
		t.Fatalf("应只创建 1 个任务，实际 %d", len(created))
	}
	got := created[0]
	if got.Message != "你好" {
		t.Fatalf("systemPrompt 不应混入用户消息：%q", got.Message)
	}
	if got.ExtraSystemPrompt != "优先使用中文回答\n\n修改前先跑测试" {
		t.Fatalf("ExtraSystemPrompt 异常：%q", got.ExtraSystemPrompt)
	}
}
