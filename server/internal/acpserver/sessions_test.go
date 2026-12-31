package acpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	sdk "badseed.local/sdk/badseed"
)

func selectOption(t *testing.T, res map[string]any, configID string) (current string, values []string) {
	t.Helper()
	raw, _ := res["configOptions"].([]any)
	for _, item := range raw {
		m, _ := item.(map[string]any)
		if m["id"] != configID {
			continue
		}
		current, _ = m["currentValue"].(string)
		opts, _ := m["options"].([]any)
		for _, o := range opts {
			om, _ := o.(map[string]any)
			values = append(values, asString(om["value"]))
		}
		return current, values
	}
	t.Fatalf("缺少配置项 %s：%+v", configID, res)
	return "", nil
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func TestACPSessionListDeleteResumeAndConfigOptions(t *testing.T) {
	var mu sync.Mutex
	var created []sdk.CreateTaskInput
	deleted := map[string]bool{}
	taskSeq := 0

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/models", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{
			map[string]any{"id": "m1", "name": "Model One", "available": true},
			map[string]any{"id": "m2", "name": "Model Two", "available": true},
		}})
	})
	mux.HandleFunc("GET /api/agent/sessions", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		all := []map[string]any{
			{"session_id": "s-hist", "title": "历史会话", "prompt": "旧任务", "status": "done", "updated_at": 1767200000},
			{"session_id": "s-del", "title": "", "prompt": "待删除的会话标题很长\n第二行", "status": "done", "updated_at": 1767100000},
			{"session_id": "sess-active", "title": "活动会话", "status": "running", "updated_at": 1767300000},
		}
		out := make([]map[string]any, 0, len(all))
		for _, s := range all {
			if !deleted[asString(s["session_id"])] {
				out = append(out, s)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sessions": out})
	})
	mux.HandleFunc("GET /api/sessions/s-hist", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session":  map[string]any{"id": "s-hist", "title": "历史会话", "model_id": "m1", "project_id": "p-hist"},
			"messages": []any{map[string]any{"id": 1, "role": "user", "content": "旧消息"}},
		})
	})
	mux.HandleFunc("GET /api/sessions/missing-resume", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "会话不存在"})
	})
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"session": map[string]any{"id": "sess-active", "title": "新会话"}})
	})
	mux.HandleFunc("DELETE /api/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		deleted[r.PathValue("id")] = true
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/agent/tasks", func(w http.ResponseWriter, r *http.Request) {
		var in sdk.CreateTaskInput
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		created = append(created, in)
		taskSeq++
		id := "t-" + asString(taskSeq)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": id, "session_id": in.SessionID, "status": "running"}})
	})
	mux.HandleFunc("GET /api/agent/tasks/{id}/events/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		sseWrite(t, w, fl, map[string]any{"id": r.PathValue("id"), "session_id": "s-hist", "status": "done", "result": "好的"})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	w := newACPTestWire(t, sdk.New(ts.URL, "tok"), Options{Mode: "auto", Cwd: "/workspace/default"})
	initRes := initializeACP(t, w)
	agentCaps, _ := initRes["agentCapabilities"].(map[string]any)
	sessionCaps, _ := agentCaps["sessionCapabilities"].(map[string]any)
	for _, key := range []string{"list", "delete", "resume", "options", "close"} {
		if sessionCaps[key] == nil {
			t.Fatalf("应声明 sessionCapabilities.%s：%+v", key, initRes)
		}
	}

	// 列表：历史会话回落到适配器启动目录，标题/时间/提示词兜底正确。
	listRes := resultOf(t, w.call(t, "session/list", map[string]any{}))
	sessions, _ := listRes["sessions"].([]any)
	if len(sessions) != 3 {
		t.Fatalf("session/list 应返回 3 个会话：%+v", listRes)
	}
	first, _ := sessions[0].(map[string]any)
	if first["sessionId"] != "s-hist" || first["cwd"] != "/workspace/default" || first["title"] != "历史会话" || first["updatedAt"] != "2025-12-31T16:53:20Z" {
		t.Fatalf("历史会话条目异常：%+v", first)
	}
	second, _ := sessions[1].(map[string]any)
	if second["title"] != "待删除的会话标题很长 第二行" {
		t.Fatalf("无标题会话应以单行提示词兜底：%+v", second)
	}
	if code := errorCodeOf(t, w.call(t, "session/list", map[string]any{"cwd": "relative/path"})); code != -32602 {
		t.Fatalf("相对 cwd 应返回 -32602：%d", code)
	}
	if code := errorCodeOf(t, w.call(t, "session/list", map[string]any{"cursor": "!!!not-base64"})); code != -32602 {
		t.Fatalf("非法 cursor 应返回 -32602：%d", code)
	}

	// 新建会话：应用初始配置项并返回完整配置项集合。
	newRes := resultOf(t, w.call(t, "session/new", map[string]any{
		"cwd": "/workspace/active", "mcpServers": []any{},
		"configOptions": []any{
			map[string]any{"configId": "model", "value": "m2"},
			map[string]any{"configId": "model", "value": "missing-model"},
			map[string]any{"configId": "reasoning", "value": "high"},
			map[string]any{"configId": "unknown", "value": "ignored"},
		},
	}))
	if got, _ := selectOption(t, newRes, "model"); got != "m2" {
		t.Fatalf("初始模型应为 m2：%+v", newRes)
	}
	if got, values := selectOption(t, newRes, "reasoning"); got != "high" || strings.Join(values, ",") != "auto,low,medium,high" {
		t.Fatalf("推理档位配置项异常：current=%s values=%v", got, values)
	}
	_, modelValues := selectOption(t, newRes, "model")
	if strings.Join(modelValues, ",") != "auto,m1,m2" {
		t.Fatalf("模型选项应包含 auto 与可用模型：%v", modelValues)
	}

	// cwd 过滤：活动会话按新建时的 cwd 命中，其它会话仅在其 cwd 下可见。
	activeList := resultOf(t, w.call(t, "session/list", map[string]any{"cwd": "/workspace/active"}))
	activeSessions, _ := activeList["sessions"].([]any)
	if len(activeSessions) != 1 {
		t.Fatalf("按 active cwd 应只返回 1 个活动会话：%+v", activeList)
	}
	if got, _ := activeSessions[0].(map[string]any); got["sessionId"] != "sess-active" {
		t.Fatalf("活动会话条目异常：%+v", got)
	}
	otherList := resultOf(t, w.call(t, "session/list", map[string]any{"cwd": "/workspace/other"}))
	if other, _ := otherList["sessions"].([]any); len(other) != 0 {
		t.Fatalf("无关 cwd 不应返回会话：%+v", otherList)
	}

	// 恢复：重复配置项报 -32602，不存在会话报 -32002，正常恢复不回放消息并应用配置。
	dupResume := map[string]any{
		"sessionId": "s-hist", "cwd": "/workspace/resumed", "mcpServers": []any{},
		"configOptions": []any{
			map[string]any{"configId": "model", "value": "m1"},
			map[string]any{"configId": "model", "value": "m2"},
		},
	}
	if code := errorCodeOf(t, w.call(t, "session/resume", dupResume)); code != -32602 {
		t.Fatalf("重复配置项应返回 -32602：%d", code)
	}
	if code := errorCodeOf(t, w.call(t, "session/resume", map[string]any{
		"sessionId": "missing-resume", "cwd": "/workspace/resumed", "mcpServers": []any{},
	})); code != -32002 {
		t.Fatalf("恢复不存在会话应返回 -32002：%d", code)
	}
	w.drainNotes()
	resumeRes := resultOf(t, w.call(t, "session/resume", map[string]any{
		"sessionId": "s-hist", "cwd": "/workspace/resumed", "mcpServers": []any{},
		"configOptions": []any{
			map[string]any{"configId": "model", "value": "m1"},
			map[string]any{"configId": "reasoning", "value": "medium"},
			map[string]any{"configId": "unknown", "value": "ignored"},
		},
	}))
	if got, _ := selectOption(t, resumeRes, "model"); got != "m1" {
		t.Fatalf("resume 后模型应为 m1：%+v", resumeRes)
	}
	if got, _ := selectOption(t, resumeRes, "reasoning"); got != "medium" {
		t.Fatalf("resume 后推理档位应为 medium：%+v", resumeRes)
	}
	if notes := w.drainNotes(); len(notes) != 0 {
		t.Fatalf("session/resume 不应回放消息：%+v", notes)
	}

	resultOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "s-hist", "prompt": []any{map[string]any{"type": "text", "text": "继续历史"}},
	}))
	mu.Lock()
	if len(created) != 1 {
		mu.Unlock()
		t.Fatalf("应有 1 个任务，实际 %d", len(created))
	}
	firstTask := created[0]
	mu.Unlock()
	if firstTask.SessionID != "s-hist" || firstTask.Model != "m1" || firstTask.Reasoning != "medium" || firstTask.ProjectID != "p-hist" || firstTask.Message != "继续历史" {
		t.Fatalf("resume 后的任务参数异常：%+v", firstTask)
	}

	// 配置项更新：返回完整集合、发送 config_option_update 通知，并对非法值/未知项/未知会话报错。
	setRes := resultOf(t, w.call(t, "session/set_config_option", map[string]any{
		"sessionId": "s-hist", "configId": "model", "value": "m2",
	}))
	if got, _ := selectOption(t, setRes, "model"); got != "m2" {
		t.Fatalf("设置模型后当前值应为 m2：%+v", setRes)
	}
	foundUpdate := false
	for _, note := range w.drainNotes() {
		params, _ := note["params"].(map[string]any)
		u, _ := params["update"].(map[string]any)
		if params["sessionId"] == "s-hist" && u["sessionUpdate"] == "config_option_update" {
			opts, _ := u["configOptions"].([]any)
			for _, o := range opts {
				om, _ := o.(map[string]any)
				if om["id"] == "model" && om["currentValue"] == "m2" {
					foundUpdate = true
				}
			}
		}
	}
	if !foundUpdate {
		t.Fatalf("配置项变更未发送 config_option_update 通知")
	}
	reasonRes := resultOf(t, w.call(t, "session/set_config_option", map[string]any{
		"sessionId": "s-hist", "configId": "reasoning", "value": "high",
	}))
	if got, _ := selectOption(t, reasonRes, "reasoning"); got != "high" {
		t.Fatalf("设置推理档位后当前值应为 high：%+v", reasonRes)
	}
	if code := errorCodeOf(t, w.call(t, "session/set_config_option", map[string]any{
		"sessionId": "s-hist", "configId": "model", "value": "no-such-model",
	})); code != -32602 {
		t.Fatalf("未知模型应返回 -32602：%d", code)
	}
	if code := errorCodeOf(t, w.call(t, "session/set_config_option", map[string]any{
		"sessionId": "s-hist", "configId": "temperature", "value": "0.2",
	})); code != -32602 {
		t.Fatalf("未知配置项应返回 -32602：%d", code)
	}
	if code := errorCodeOf(t, w.call(t, "session/set_config_option", map[string]any{
		"sessionId": "nope", "configId": "model", "value": "m1",
	})); code != -32002 {
		t.Fatalf("未知会话设置配置项应返回 -32002：%d", code)
	}
	w.drainNotes()
	resultOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "s-hist", "prompt": []any{map[string]any{"type": "text", "text": "切换后再问"}},
	}))
	mu.Lock()
	secondTask := created[1]
	mu.Unlock()
	if secondTask.Model != "m2" || secondTask.Reasoning != "high" {
		t.Fatalf("配置项变更未生效到后续任务：%+v", secondTask)
	}
	w.drainNotes()

	// 删除：远端会话与活动会话均被移除。
	resultOf(t, w.call(t, "session/delete", map[string]any{"sessionId": "s-del"}))
	resultOf(t, w.call(t, "session/delete", map[string]any{"sessionId": "sess-active"}))
	mu.Lock()
	if !deleted["s-del"] || !deleted["sess-active"] {
		mu.Unlock()
		t.Fatalf("删除请求未到达后端：%+v", deleted)
	}
	mu.Unlock()
	afterDelete := resultOf(t, w.call(t, "session/list", map[string]any{}))
	if left, _ := afterDelete["sessions"].([]any); len(left) != 1 {
		t.Fatalf("删除后列表应只剩 1 个会话：%+v", afterDelete)
	}
	if code := errorCodeOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "sess-active", "prompt": []any{map[string]any{"type": "text", "text": "还在吗"}},
	})); code != -32002 {
		t.Fatalf("删除后 prompt 应返回 -32002：%d", code)
	}
	if code := errorCodeOf(t, w.call(t, "session/delete", map[string]any{"sessionId": ""})); code != -32602 {
		t.Fatalf("空 sessionId 删除应返回 -32602：%d", code)
	}
}

func TestACPListSessionsPagination(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/models", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
	})
	mux.HandleFunc("GET /api/agent/sessions", func(w http.ResponseWriter, r *http.Request) {
		// 后端每页最多 100 条，按 limit/offset 返回，验证 ACP 会先拉全再按 50 条对外分页。
		limit := 50
		offset := 0
		if v := r.URL.Query().Get("limit"); v != "" {
			_, _ = fmt.Sscanf(v, "%d", &limit)
		}
		if v := r.URL.Query().Get("offset"); v != "" {
			_, _ = fmt.Sscanf(v, "%d", &offset)
		}
		if limit <= 0 || limit > 100 {
			limit = 50
		}
		out := make([]map[string]any, 0, limit)
		for i := offset; i < 105 && len(out) < limit; i++ {
			out = append(out, map[string]any{"session_id": "s-" + pad3(i), "title": "会话", "updated_at": 1767200000 - i})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sessions": out})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	w := newACPTestWire(t, sdk.New(ts.URL, "tok"), Options{Cwd: "/workspace/pages"})
	initializeACP(t, w)
	page1 := resultOf(t, w.call(t, "session/list", map[string]any{}))
	first, _ := page1["sessions"].([]any)
	if len(first) != sessionListPageSize {
		t.Fatalf("第一页应有 %d 条：%d", sessionListPageSize, len(first))
	}
	cursor, _ := page1["nextCursor"].(string)
	if cursor == "" {
		t.Fatalf("55 条会话应返回 nextCursor")
	}
	page2 := resultOf(t, w.call(t, "session/list", map[string]any{"cursor": cursor}))
	second, _ := page2["sessions"].([]any)
	if len(second) != sessionListPageSize {
		t.Fatalf("第二页应有 %d 条：%d", sessionListPageSize, len(second))
	}
	cursor2, _ := page2["nextCursor"].(string)
	if cursor2 == "" {
		t.Fatalf("105 条会话的第二页应返回 nextCursor")
	}
	page3 := resultOf(t, w.call(t, "session/list", map[string]any{"cursor": cursor2}))
	third, _ := page3["sessions"].([]any)
	if len(third) != 5 || page3["nextCursor"] != nil {
		t.Fatalf("第三页应有 5 条且无 nextCursor：%+v", page3)
	}
}

func pad3(i int) string {
	s := asString(i)
	for len(s) < 3 {
		s = "0" + s
	}
	return s
}

func TestACPClientFSReadProxyForResourceLink(t *testing.T) {
	var mu sync.Mutex
	var created []sdk.CreateTaskInput
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/models", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
	})
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"session": map[string]any{"id": "sess-fs"}})
	})
	mux.HandleFunc("POST /api/agent/tasks", func(w http.ResponseWriter, r *http.Request) {
		var in sdk.CreateTaskInput
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		created = append(created, in)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": "t-fs", "session_id": in.SessionID, "status": "running"}})
	})
	mux.HandleFunc("GET /api/agent/tasks/t-fs/events/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		sseWrite(t, w, fl, map[string]any{"id": "t-fs", "session_id": "sess-fs", "status": "done", "result": "已读"})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// 声明 fs.readTextFile 的客户端会被代理读取 file:// 资源链接。
	w := newACPTestWire(t, sdk.New(ts.URL, "tok"), Options{})
	resultOf(t, w.call(t, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs": map[string]any{"readTextFile": true},
		},
		"clientInfo": map[string]any{"name": "fs-client", "version": "1.0.0"},
	}))
	var fsReqs []map[string]any
	w.setPermission(func(req map[string]any) (map[string]any, bool) {
		if req["method"] == "fs/read_text_file" {
			params, _ := req["params"].(map[string]any)
			mu.Lock()
			fsReqs = append(fsReqs, params)
			mu.Unlock()
			return map[string]any{"content": "# 客户端文件\n关键内容 42"}, true
		}
		return nil, false
	})
	resultOf(t, w.call(t, "session/new", map[string]any{"cwd": "/workspace/fs", "mcpServers": []any{}}))
	resultOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "sess-fs",
		"prompt": []any{
			map[string]any{"type": "text", "text": "看看这个文件"},
			map[string]any{"type": "resource_link", "uri": "file:///workspace/readme.md", "name": "readme.md"},
		},
	}))
	mu.Lock()
	got := created[0]
	reqs := append([]map[string]any(nil), fsReqs...)
	mu.Unlock()
	if !strings.Contains(got.Message, "关键内容 42") || !strings.Contains(got.Message, "file:///workspace/readme.md") {
		t.Fatalf("提示词未嵌入客户端读取到的文件内容：%s", got.Message)
	}
	if len(reqs) != 1 || reqs[0]["path"] != "/workspace/readme.md" || reqs[0]["sessionId"] != "sess-fs" {
		t.Fatalf("fs/read_text_file 请求参数异常：%+v", reqs)
	}

	// 未声明能力的客户端仍退回到普通资源链接文本，不发起 fs 请求。
	w2 := newACPTestWire(t, sdk.New(ts.URL, "tok"), Options{})
	initializeACP(t, w2)
	resultOf(t, w2.call(t, "session/new", map[string]any{"cwd": "/workspace/nofs", "mcpServers": []any{}}))
	resultOf(t, w2.call(t, "session/prompt", map[string]any{
		"sessionId": "sess-fs",
		"prompt": []any{
			map[string]any{"type": "resource_link", "uri": "file:///workspace/readme.md", "name": "readme.md"},
		},
	}))
	mu.Lock()
	got2 := created[1]
	mu.Unlock()
	if strings.Contains(got2.Message, "关键内容 42") || !strings.Contains(got2.Message, "[引用资源] readme.md — file:///workspace/readme.md") {
		t.Fatalf("未声明 fs 能力时应保留普通链接：%s", got2.Message)
	}
}
