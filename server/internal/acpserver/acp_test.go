package acpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	acp "github.com/coder/acp-go-sdk"

	sdk "badseed.local/sdk/badseed"
)

type acpTestWire struct {
	t       *testing.T
	ctx     context.Context
	cancel  context.CancelFunc
	inW     *io.PipeWriter
	outR    *io.PipeReader
	outW    *io.PipeWriter
	enc     *json.Encoder
	encMu   sync.Mutex
	mu      sync.Mutex
	nextID  int
	pending map[string]chan map[string]any
	notes   chan map[string]any
	reqs    chan map[string]any
	perm    func(req map[string]any) (map[string]any, bool)

	done      chan struct{}
	serveDone chan struct{}
	serveErr  error
}

func newACPTestWire(t *testing.T, client *sdk.Client, opts Options) *acpTestWire {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	w := &acpTestWire{
		t:         t,
		ctx:       ctx,
		cancel:    cancel,
		inW:       inW,
		outR:      outR,
		outW:      outW,
		enc:       json.NewEncoder(inW),
		pending:   map[string]chan map[string]any{},
		notes:     make(chan map[string]any, 512),
		reqs:      make(chan map[string]any, 16),
		done:      make(chan struct{}),
		serveDone: make(chan struct{}),
	}
	go func() {
		err := Serve(ctx, inR, outW, client, opts)
		w.mu.Lock()
		w.serveErr = err
		w.mu.Unlock()
		_ = outW.Close()
		close(w.serveDone)
	}()
	go w.readLoop()
	t.Cleanup(w.close)
	return w
}

func (w *acpTestWire) readLoop() {
	defer close(w.done)
	sc := bufio.NewScanner(w.outR)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			w.t.Errorf("ACP 输出不是合法 JSON：%q (%v)", sc.Text(), err)
			continue
		}
		method, hasMethod := m["method"].(string)
		id, hasID := m["id"]
		switch {
		case hasMethod && hasID:
			select {
			case w.reqs <- m:
			default:
			}
			w.mu.Lock()
			handler := w.perm
			w.mu.Unlock()
			if handler != nil {
				if result, ok := handler(m); ok {
					w.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
				}
			}
		case hasMethod:
			select {
			case w.notes <- m:
			case <-time.After(2 * time.Second):
				w.t.Errorf("通知队列已满，丢弃 %s", method)
			}
		case hasID:
			key := fmt.Sprintf("%v", id)
			w.mu.Lock()
			ch := w.pending[key]
			w.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		}
	}
}

func (w *acpTestWire) send(v any) {
	w.encMu.Lock()
	defer w.encMu.Unlock()
	_ = w.enc.Encode(v)
}

func (w *acpTestWire) setPermission(handler func(req map[string]any) (map[string]any, bool)) {
	w.mu.Lock()
	w.perm = handler
	w.mu.Unlock()
}

func (w *acpTestWire) request(method string, params any) (map[string]any, error) {
	w.mu.Lock()
	w.nextID++
	id := fmt.Sprintf("c%d", w.nextID)
	ch := make(chan map[string]any, 1)
	w.pending[id] = ch
	w.mu.Unlock()
	w.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	select {
	case resp := <-ch:
		return resp, nil
	case <-time.After(8 * time.Second):
		return nil, fmt.Errorf("等待 %s 响应超时", method)
	}
}

func (w *acpTestWire) call(t *testing.T, method string, params any) map[string]any {
	t.Helper()
	resp, err := w.request(method, params)
	if err != nil {
		t.Fatalf("%s 失败：%v", method, err)
	}
	return resp
}

func (w *acpTestWire) notify(method string, params any) {
	w.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (w *acpTestWire) close() {
	w.cancel()
	_ = w.inW.Close()
	select {
	case <-w.serveDone:
	case <-time.After(3 * time.Second):
		w.t.Errorf("ACP Serve 未退出")
	}
	select {
	case <-w.done:
	case <-time.After(3 * time.Second):
		w.t.Errorf("ACP 客户端读取循环未退出")
	}
}

func resultOf(t *testing.T, resp map[string]any) map[string]any {
	t.Helper()
	if e, ok := resp["error"]; ok && e != nil {
		t.Fatalf("调用返回错误：%+v", e)
	}
	r, _ := resp["result"].(map[string]any)
	if r == nil {
		t.Fatalf("响应缺少 result：%+v", resp)
	}
	return r
}

func errorCodeOf(t *testing.T, resp map[string]any) int {
	t.Helper()
	e, _ := resp["error"].(map[string]any)
	if e == nil {
		t.Fatalf("预期返回 JSON-RPC 错误，实际：%+v", resp)
	}
	code, _ := e["code"].(float64)
	return int(code)
}

func (w *acpTestWire) drainNotes() []map[string]any {
	var out []map[string]any
	for {
		select {
		case m := <-w.notes:
			out = append(out, m)
		default:
			return out
		}
	}
}

func (w *acpTestWire) waitNoteUpdate(pred func(m map[string]any, update map[string]any) bool, timeout time.Duration) map[string]any {
	w.t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case m := <-w.notes:
			params, _ := m["params"].(map[string]any)
			update, _ := params["update"].(map[string]any)
			if pred(m, update) {
				return m
			}
		case <-deadline:
			w.t.Fatalf("等待匹配的 session/update 超时")
			return nil
		}
	}
}

func (w *acpTestWire) waitReq(timeout time.Duration) map[string]any {
	w.t.Helper()
	select {
	case m := <-w.reqs:
		return m
	case <-time.After(timeout):
		w.t.Fatalf("等待客户端请求超时")
		return nil
	}
}

func initializeACP(t *testing.T, w *acpTestWire) map[string]any {
	t.Helper()
	return resultOf(t, w.call(t, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "badseed-test-client", "version": "1.0.0"},
	}))
}

func sseWrite(t *testing.T, w io.Writer, fl http.Flusher, task map[string]any) {
	t.Helper()
	b, err := json.Marshal(task)
	if err != nil {
		t.Fatalf("序列化 SSE 任务失败：%v", err)
	}
	if _, err := fmt.Fprintf(w, "event: task\ndata: %s\n\n", b); err != nil {
		return
	}
	if fl != nil {
		fl.Flush()
	}
}

func TestACPEndToEndPromptApprovalAndContext(t *testing.T) {
	var mu sync.Mutex
	var created sdk.CreateTaskInput
	var approvalDecision string
	approvalCh := make(chan string, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"projects": []any{map[string]any{"id": "proj-1", "name": "演示项目"}}})
	})
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"session": map[string]any{"id": "sess-acp-1", "title": "新会话"}})
	})
	mux.HandleFunc("POST /api/agent/tasks", func(w http.ResponseWriter, r *http.Request) {
		var in sdk.CreateTaskInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Errorf("解析任务请求失败：%v", err)
		}
		mu.Lock()
		created = in
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"task":       map[string]any{"id": "t-acp-1", "session_id": "sess-acp-1", "status": "running"},
			"session_id": "sess-acp-1",
		})
	})
	mux.HandleFunc("GET /api/agent/tasks/t-acp-1/events/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		base := func(status string, extra map[string]any) map[string]any {
			m := map[string]any{"id": "t-acp-1", "session_id": "sess-acp-1", "status": status}
			for k, v := range extra {
				m[k] = v
			}
			return m
		}
		ev1 := map[string]any{"id": 1, "type": "tool", "name": "read", "summary": "读取 README", "status": "running", "input": `{"path":"README.md"}`}
		sseWrite(t, w, fl, base("running", map[string]any{"live_text": "正在", "events": []any{ev1}}))
		ev1Done := map[string]any{"id": 1, "type": "tool", "name": "read", "summary": "读取 README", "status": "done", "input": `{"path":"README.md"}`, "output": "README 内容"}
		sseWrite(t, w, fl, base("running", map[string]any{"live_text": "正在分析", "events": []any{ev1Done}}))
		ev2Wait := map[string]any{"id": 2, "type": "tool", "name": "bash", "summary": "运行测试", "status": "waiting", "input": `{"command":"go test ./..."}`}
		sseWrite(t, w, fl, base("waiting", map[string]any{"live_text": "正在分析", "events": []any{ev1Done, ev2Wait}}))
		var decision string
		select {
		case decision = <-approvalCh:
		case <-r.Context().Done():
			return
		case <-time.After(5 * time.Second):
			t.Errorf("等待审批超时")
			return
		}
		ev2Running := map[string]any{"id": 2, "type": "tool", "name": "bash", "summary": "运行测试", "status": "running", "approval": decision, "input": `{"command":"go test ./..."}`}
		sseWrite(t, w, fl, base("running", map[string]any{"live_text": "正在分析代码", "events": []any{ev1Done, ev2Running}}))
		ev2Done := map[string]any{"id": 2, "type": "tool", "name": "bash", "summary": "运行测试", "status": "done", "approval": decision, "input": `{"command":"go test ./..."}`, "output": "ok"}
		sseWrite(t, w, fl, base("done", map[string]any{"result": "已完成，测试通过。", "live_text": "已完成，测试通过。", "events": []any{ev1Done, ev2Done}}))
	})
	mux.HandleFunc("POST /api/agent/tasks/t-acp-1/events/2/approval", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Decision string `json:"decision"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		approvalDecision = in.Decision
		mu.Unlock()
		approvalCh <- in.Decision
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	w := newACPTestWire(t, sdk.New(ts.URL, "test-token"), Options{
		Project:   "演示项目",
		Model:     "model-x",
		Mode:      "auto",
		Reasoning: "high",
		Goal:      true,
		Offline:   true,
	})
	initRes := initializeACP(t, w)
	if initRes["protocolVersion"] != float64(1) {
		t.Fatalf("protocolVersion 异常：%+v", initRes)
	}
	info, _ := initRes["agentInfo"].(map[string]any)
	if info["name"] != "badseed" {
		t.Fatalf("agentInfo 异常：%+v", info)
	}
	caps, _ := initRes["agentCapabilities"].(map[string]any)
	if caps["loadSession"] != true {
		t.Fatalf("应声明 loadSession：%+v", caps)
	}
	promptCaps, _ := caps["promptCapabilities"].(map[string]any)
	if promptCaps["embeddedContext"] != true {
		t.Fatalf("应声明 embeddedContext：%+v", promptCaps)
	}

	newRes := resultOf(t, w.call(t, "session/new", map[string]any{"cwd": "/workspace/demo", "mcpServers": []any{}}))
	if newRes["sessionId"] != "sess-acp-1" {
		t.Fatalf("session/new 未复用/返回会话 ID：%+v", newRes)
	}
	modes, _ := newRes["modes"].(map[string]any)
	if modes["currentModeId"] != "auto" {
		t.Fatalf("默认模式异常：%+v", modes)
	}
	avail, _ := modes["availableModes"].([]any)
	if len(avail) != 3 {
		t.Fatalf("应提供 3 种权限模式：%+v", avail)
	}

	resultOf(t, w.call(t, "session/set_mode", map[string]any{"sessionId": "sess-acp-1", "modeId": "confirm"}))

	var permissionReq map[string]any
	var permissionMu sync.Mutex
	w.setPermission(func(req map[string]any) (map[string]any, bool) {
		permissionMu.Lock()
		permissionReq = req
		permissionMu.Unlock()
		return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}}, true
	})

	promptRes := resultOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "sess-acp-1",
		"prompt": []any{
			map[string]any{"type": "text", "text": "请检查 README 并修复问题"},
			map[string]any{"type": "resource_link", "name": "README.md", "uri": "file:///workspace/demo/README.md"},
			map[string]any{"type": "resource", "resource": map[string]any{
				"uri": "file:///workspace/demo/main.go", "mimeType": "text/x-go", "text": "package main\nfunc main() {}",
			}},
		},
	}))
	if promptRes["stopReason"] != "end_turn" {
		t.Fatalf("stopReason 应为 end_turn：%+v", promptRes)
	}

	mu.Lock()
	gotCreated := created
	gotDecision := approvalDecision
	mu.Unlock()
	if gotCreated.SessionID != "sess-acp-1" || gotCreated.ProjectID != "proj-1" || gotCreated.Model != "model-x" {
		t.Fatalf("任务会话/项目/模型参数异常：%+v", gotCreated)
	}
	if gotCreated.PermissionMode != "confirm" || gotCreated.Reasoning != "high" || !gotCreated.Goal || !gotCreated.SandboxOffline {
		t.Fatalf("任务模式/推理/目标/断网参数异常：%+v", gotCreated)
	}
	for _, want := range []string{
		"请检查 README 并修复问题",
		"[引用资源] README.md — file:///workspace/demo/README.md",
		"[嵌入资源] file:///workspace/demo/main.go",
		"package main\nfunc main() {}",
	} {
		if !strings.Contains(gotCreated.Message, want) {
			t.Fatalf("任务消息缺少 %q：\n%s", want, gotCreated.Message)
		}
	}
	if n := utf8.RuneCountInString(gotCreated.Message); n > maxTaskRunes {
		t.Fatalf("任务消息超过上限：%d", n)
	}
	if gotDecision != "allow" {
		t.Fatalf("审批决定未传到后端：%q", gotDecision)
	}
	permissionMu.Lock()
	gotPermissionReq := permissionReq
	permissionMu.Unlock()
	if gotPermissionReq == nil || gotPermissionReq["method"] != "session/request_permission" {
		t.Fatalf("客户端未收到权限请求：%+v", gotPermissionReq)
	}
	pparams, _ := gotPermissionReq["params"].(map[string]any)
	if pparams["sessionId"] != "sess-acp-1" {
		t.Fatalf("权限请求 sessionId 异常：%+v", pparams)
	}
	tc, _ := pparams["toolCall"].(map[string]any)
	if tc["toolCallId"] != "t-acp-1-e2" {
		t.Fatalf("权限请求 toolCallId 异常：%+v", tc)
	}
	rawInput, _ := tc["rawInput"].(map[string]any)
	if rawInput["command"] != "go test ./..." {
		t.Fatalf("权限请求未携带原始命令：%+v", tc)
	}
	options, _ := pparams["options"].([]any)
	if len(options) != 2 {
		t.Fatalf("权限请求选项异常：%+v", options)
	}

	notes := w.drainNotes()
	var text strings.Builder
	toolCalls := map[string][]map[string]any{}
	toolUpdates := map[string][]map[string]any{}
	sawMode := false
	for _, n := range notes {
		if n["method"] != "session/update" {
			continue
		}
		params, _ := n["params"].(map[string]any)
		u, _ := params["update"].(map[string]any)
		switch u["sessionUpdate"] {
		case "agent_message_chunk":
			if content, ok := u["content"].(map[string]any); ok {
				if txt, _ := content["text"].(string); txt != "" {
					text.WriteString(txt)
				}
			}
		case "tool_call":
			id, _ := u["toolCallId"].(string)
			toolCalls[id] = append(toolCalls[id], u)
		case "tool_call_update":
			id, _ := u["toolCallId"].(string)
			toolUpdates[id] = append(toolUpdates[id], u)
		case "current_mode_update":
			if u["currentModeId"] == "confirm" {
				sawMode = true
			}
		}
	}
	gotText := text.String()
	if !strings.Contains(gotText, "正在分析代码") || !strings.Contains(gotText, "已完成，测试通过。") {
		t.Fatalf("流式文本不完整：%q", gotText)
	}
	readCalls := toolCalls["t-acp-1-e1"]
	if len(readCalls) == 0 || readCalls[0]["kind"] != "read" || readCalls[0]["status"] != "in_progress" {
		t.Fatalf("read 工具调用未按 ACP 映射：%+v", readCalls)
	}
	locs, _ := readCalls[0]["locations"].([]any)
	if len(locs) != 1 || locs[0].(map[string]any)["path"] != "/workspace/demo/README.md" {
		t.Fatalf("read 工具调用缺少绝对路径定位：%+v", readCalls[0])
	}
	readUpdates := toolUpdates["t-acp-1-e1"]
	if len(readUpdates) == 0 || readUpdates[len(readUpdates)-1]["status"] != "completed" {
		t.Fatalf("read 工具调用未更新为 completed：%+v", readUpdates)
	}
	bashCalls := toolCalls["t-acp-1-e2"]
	if len(bashCalls) == 0 || bashCalls[0]["kind"] != "execute" || bashCalls[0]["status"] != "pending" {
		t.Fatalf("bash 工具调用映射异常：%+v", bashCalls)
	}
	bashUpdates := toolUpdates["t-acp-1-e2"]
	if len(bashUpdates) == 0 || bashUpdates[len(bashUpdates)-1]["status"] != "completed" {
		t.Fatalf("bash 工具调用未在审批后完成：%+v", bashUpdates)
	}
	if !sawMode {
		t.Fatalf("缺少 current_mode_update(confirm) 通知：%+v", notes)
	}
}

func TestACPPermissionDeny(t *testing.T) {
	var mu sync.Mutex
	var decision string
	approvalCh := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"session": map[string]any{"id": "sess-deny"}})
	})
	mux.HandleFunc("POST /api/agent/tasks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": "t-deny", "session_id": "sess-deny", "status": "running"}})
	})
	mux.HandleFunc("GET /api/agent/tasks/t-deny/events/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		ev := map[string]any{"id": 7, "type": "tool", "name": "write", "summary": "写入文件", "status": "waiting", "input": `{"path":"a.txt"}`}
		sseWrite(t, w, fl, map[string]any{"id": "t-deny", "session_id": "sess-deny", "status": "waiting", "events": []any{ev}})
		select {
		case d := <-approvalCh:
			evDone := map[string]any{"id": 7, "type": "tool", "name": "write", "summary": "写入文件", "status": "denied", "approval": d, "input": `{"path":"a.txt"}`}
			sseWrite(t, w, fl, map[string]any{"id": "t-deny", "session_id": "sess-deny", "status": "done", "result": "已按你的要求跳过写入。", "events": []any{evDone}})
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Errorf("等待拒绝审批超时")
		}
	})
	mux.HandleFunc("POST /api/agent/tasks/t-deny/events/7/approval", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Decision string `json:"decision"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		decision = in.Decision
		mu.Unlock()
		approvalCh <- in.Decision
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	w := newACPTestWire(t, sdk.New(ts.URL, "tok"), Options{Mode: "confirm"})
	initializeACP(t, w)
	resultOf(t, w.call(t, "session/new", map[string]any{"cwd": "/workspace/deny", "mcpServers": []any{}}))
	w.setPermission(func(req map[string]any) (map[string]any, bool) {
		return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "deny"}}, true
	})
	res := resultOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "sess-deny",
		"prompt":    []any{map[string]any{"type": "text", "text": "写文件"}},
	}))
	if res["stopReason"] != "end_turn" {
		t.Fatalf("拒绝审批后仍应正常结束：%+v", res)
	}
	mu.Lock()
	got := decision
	mu.Unlock()
	if got != "deny" {
		t.Fatalf("拒绝决定未传到后端：%q", got)
	}
	notes := w.drainNotes()
	var gotText strings.Builder
	deniedStatus := ""
	for _, n := range notes {
		params, _ := n["params"].(map[string]any)
		u, _ := params["update"].(map[string]any)
		if u["sessionUpdate"] == "agent_message_chunk" {
			if content, ok := u["content"].(map[string]any); ok {
				gotText.WriteString(fmt.Sprint(content["text"]))
			}
		}
		if u["sessionUpdate"] == "tool_call_update" && u["toolCallId"] == "t-deny-e7" {
			if st, _ := u["status"].(string); st != "" {
				deniedStatus = st
			}
		}
	}
	if !strings.Contains(gotText.String(), "已按你的要求跳过写入。") {
		t.Fatalf("拒绝后的最终文本缺失：%q", gotText.String())
	}
	if deniedStatus != "failed" {
		t.Fatalf("被拒绝的工具状态应映射为 failed：%q", deniedStatus)
	}
}

func TestACPCancelWhileWaitingApproval(t *testing.T) {
	var mu sync.Mutex
	cancelled := false
	cancelSignal := make(chan struct{})
	var cancelOnce sync.Once
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"session": map[string]any{"id": "sess-cancel"}})
	})
	mux.HandleFunc("POST /api/agent/tasks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": "t-cancel", "session_id": "sess-cancel", "status": "running"}})
	})
	mux.HandleFunc("POST /api/agent/tasks/t-cancel/cancel", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cancelled = true
		mu.Unlock()
		cancelOnce.Do(func() { close(cancelSignal) })
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/agent/tasks/t-cancel/events/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		ev := map[string]any{"id": 3, "type": "tool", "name": "bash", "summary": "运行命令", "status": "waiting", "input": `{"command":"sleep 10"}`}
		sseWrite(t, w, fl, map[string]any{"id": "t-cancel", "session_id": "sess-cancel", "status": "waiting", "events": []any{ev}})
		select {
		case <-cancelSignal:
			sseWrite(t, w, fl, map[string]any{"id": "t-cancel", "session_id": "sess-cancel", "status": "cancelled"})
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Errorf("等待取消信号超时")
		}
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	w := newACPTestWire(t, sdk.New(ts.URL, "tok"), Options{Mode: "confirm"})
	initializeACP(t, w)
	resultOf(t, w.call(t, "session/new", map[string]any{"cwd": "/workspace/cancel", "mcpServers": []any{}}))
	w.setPermission(nil) // 不回复权限请求，模拟取消时客户端挂起中被取消

	type respErr struct {
		resp map[string]any
		err  error
	}
	done := make(chan respErr, 1)
	go func() {
		resp, err := w.request("session/prompt", map[string]any{
			"sessionId": "sess-cancel",
			"prompt":    []any{map[string]any{"type": "text", "text": "运行命令"}},
		})
		done <- respErr{resp: resp, err: err}
	}()
	// 先等到权限请求，再发送 session/cancel。
	select {
	case req := <-w.reqs:
		if req["method"] != "session/request_permission" {
			t.Fatalf("预期权限请求，实际：%+v", req)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("未收到权限请求")
	}
	w.notify("session/cancel", map[string]any{"sessionId": "sess-cancel"})
	select {
	case rr := <-done:
		if rr.err != nil {
			t.Fatalf("prompt 请求失败：%v", rr.err)
		}
		res := resultOf(t, rr.resp)
		if res["stopReason"] != "cancelled" {
			t.Fatalf("取消后应返回 cancelled：%+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("取消后 prompt 未及时返回")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		got := cancelled
		mu.Unlock()
		if got {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("取消后未调用后端取消任务")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestACPLoadSessionReplayAndErrors(t *testing.T) {
	var mu sync.Mutex
	var createdInput sdk.CreateTaskInput
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"session": map[string]any{"id": "sess-new"}})
	})
	mux.HandleFunc("GET /api/sessions/sess-history", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session": map[string]any{"id": "sess-history", "title": "历史会话", "model_id": "m-loaded", "project_id": "p-loaded"},
			"messages": []any{
				map[string]any{"id": 1, "role": "user", "content": "你好"},
				map[string]any{"id": 2, "role": "assistant", "content": "历史回复"},
			},
		})
	})
	mux.HandleFunc("GET /api/sessions/missing", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "会话不存在"})
	})
	mux.HandleFunc("POST /api/agent/tasks", func(w http.ResponseWriter, r *http.Request) {
		var in sdk.CreateTaskInput
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		createdInput = in
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": "t-load", "session_id": in.SessionID, "status": "running"}})
	})
	mux.HandleFunc("GET /api/agent/tasks/t-load/events/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		sseWrite(t, w, fl, map[string]any{"id": "t-load", "session_id": "sess-history", "status": "done", "result": "已接续"})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	w := newACPTestWire(t, sdk.New(ts.URL, "tok"), Options{Mode: "auto"})
	initializeACP(t, w)

	loadRes := resultOf(t, w.call(t, "session/load", map[string]any{
		"sessionId": "sess-history", "cwd": "/workspace/history", "mcpServers": []any{},
	}))
	if loadRes["modes"] == nil {
		t.Fatalf("session/load 应返回模式状态：%+v", loadRes)
	}
	notes := w.drainNotes()
	var replayed []string
	for _, n := range notes {
		params, _ := n["params"].(map[string]any)
		if params["sessionId"] != "sess-history" {
			t.Fatalf("回放通知 sessionId 异常：%+v", params)
		}
		u, _ := params["update"].(map[string]any)
		content, _ := u["content"].(map[string]any)
		switch u["sessionUpdate"] {
		case "user_message_chunk":
			replayed = append(replayed, "user:"+fmt.Sprint(content["text"]))
		case "agent_message_chunk":
			replayed = append(replayed, "agent:"+fmt.Sprint(content["text"]))
		}
	}
	if len(replayed) != 2 || replayed[0] != "user:你好" || replayed[1] != "agent:历史回复" {
		t.Fatalf("session/load 历史回放异常：%+v", replayed)
	}

	promptRes := resultOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "sess-history",
		"prompt":    []any{map[string]any{"type": "text", "text": "继续"}},
	}))
	if promptRes["stopReason"] != "end_turn" {
		t.Fatalf("加载会话后 prompt 失败：%+v", promptRes)
	}
	mu.Lock()
	gotIn := createdInput
	mu.Unlock()
	if gotIn.SessionID != "sess-history" || gotIn.ProjectID != "p-loaded" || gotIn.Model != "m-loaded" || gotIn.Message != "继续" {
		t.Fatalf("加载会话后任务参数异常：%+v", gotIn)
	}
	notes = w.drainNotes()
	foundFinal := false
	for _, n := range notes {
		params, _ := n["params"].(map[string]any)
		u, _ := params["update"].(map[string]any)
		if u["sessionUpdate"] == "agent_message_chunk" {
			if content, ok := u["content"].(map[string]any); ok && content["text"] == "已接续" {
				foundFinal = true
			}
		}
	}
	if !foundFinal {
		t.Fatalf("加载会话后的最终回复未发送：%+v", notes)
	}

	// 会话不存在：-32002。
	if code := errorCodeOf(t, w.call(t, "session/load", map[string]any{"sessionId": "missing", "cwd": "/workspace/x", "mcpServers": []any{}})); code != -32002 {
		t.Fatalf("加载不存在会话应返回 -32002：%d", code)
	}
	if code := errorCodeOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "nope", "prompt": []any{map[string]any{"type": "text", "text": "hi"}},
	})); code != -32002 {
		t.Fatalf("未知会话 prompt 应返回 -32002：%d", code)
	}
	if code := errorCodeOf(t, w.call(t, "session/new", map[string]any{
		"cwd": "/workspace/x", "mcpServers": []any{},
		"systemPrompt": map[string]any{"mode": "append", "content": []any{map[string]any{"type": "text", "text": "x"}}},
	})); code != -32602 {
		t.Fatalf("不支持的 systemPrompt 应返回 -32602：%d", code)
	}
	if code := errorCodeOf(t, w.call(t, "session/set_mode", map[string]any{"sessionId": "sess-new", "modeId": "invalid"})); code != -32002 {
		t.Fatalf("未知会话 set_mode 应返回 -32002：%d", code)
	}
	// 新建会话后测非法模式与图片块。
	resultOf(t, w.call(t, "session/new", map[string]any{"cwd": "/workspace/new", "mcpServers": []any{}}))
	if code := errorCodeOf(t, w.call(t, "session/set_mode", map[string]any{"sessionId": "sess-new", "modeId": "invalid"})); code != -32602 {
		t.Fatalf("非法 modeId 应返回 -32602：%d", code)
	}
	if code := errorCodeOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "sess-new",
		"prompt":    []any{map[string]any{"type": "image", "data": "aGVsbG8=", "mimeType": "image/png"}},
	})); code != -32602 {
		t.Fatalf("图片块应返回 -32602：%d", code)
	}
	if code := errorCodeOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "sess-new",
		"prompt":    []any{map[string]any{"type": "text", "text": "   "}},
	})); code != -32602 {
		t.Fatalf("空 prompt 应返回 -32602：%d", code)
	}
	for _, method := range []string{"session/list", "session/delete", "session/resume", "session/set_config_option", "logout"} {
		var params map[string]any = map[string]any{}
		if method == "session/delete" || method == "session/resume" {
			params["sessionId"] = "sess-new"
			params["cwd"] = "/workspace/new"
			params["mcpServers"] = []any{}
		}
		if method == "session/set_config_option" {
			params["sessionId"] = "sess-new"
			params["configId"] = "model"
			params["value"] = "m1"
		}
		if code := errorCodeOf(t, w.call(t, method, params)); code != -32601 {
			t.Fatalf("%s 未声明能力应返回 -32601：%d", method, code)
		}
	}
	resultOf(t, w.call(t, "session/close", map[string]any{"sessionId": "sess-new"}))
	// close 后再 prompt 应是未知会话。
	if code := errorCodeOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "sess-new", "prompt": []any{map[string]any{"type": "text", "text": "hi"}},
	})); code != -32002 {
		t.Fatalf("关闭后 prompt 应返回 -32002：%d", code)
	}
}

func TestACPPromptSSEDisconnectFallback(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"session": map[string]any{"id": "sess-fb"}})
	})
	mux.HandleFunc("POST /api/agent/tasks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": "t-fb", "session_id": "sess-fb", "status": "running"}})
	})
	sseAttempts := 0
	var mu sync.Mutex
	mux.HandleFunc("GET /api/agent/tasks/t-fb/events/stream", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sseAttempts++
		attempt := sseAttempts
		mu.Unlock()
		if attempt > 1 {
			// 第二次重连返回永久错误，让 SDK 结束流式订阅并交回上层轮询。
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "流已失效"})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		sseWrite(t, w, fl, map[string]any{"id": "t-fb", "session_id": "sess-fb", "status": "running", "live_text": "半截"})
		// 直接断开 SSE，模拟网络层提前结束。
	})
	mux.HandleFunc("GET /api/agent/tasks/t-fb", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": "t-fb", "session_id": "sess-fb", "status": "done", "result": "轮询补全"}})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	w := newACPTestWire(t, sdk.New(ts.URL, "tok"), Options{})
	initializeACP(t, w)
	resultOf(t, w.call(t, "session/new", map[string]any{"cwd": "/workspace/fb", "mcpServers": []any{}}))
	res := resultOf(t, w.call(t, "session/prompt", map[string]any{
		"sessionId": "sess-fb",
		"prompt":    []any{map[string]any{"type": "text", "text": "测试断流"}},
	}))
	if res["stopReason"] != "end_turn" {
		t.Fatalf("断流回退后应正常结束：%+v", res)
	}
	var text strings.Builder
	for _, n := range w.drainNotes() {
		params, _ := n["params"].(map[string]any)
		u, _ := params["update"].(map[string]any)
		if u["sessionUpdate"] == "agent_message_chunk" {
			if content, ok := u["content"].(map[string]any); ok {
				text.WriteString(fmt.Sprint(content["text"]))
			}
		}
	}
	if !strings.Contains(text.String(), "半截") || !strings.Contains(text.String(), "轮询补全") {
		t.Fatalf("断流回退后文本不完整：%q", text.String())
	}
}

type promptBlockSpec = map[string]any

func decodePromptBlocks(t *testing.T, specs []promptBlockSpec) []acp.ContentBlock {
	t.Helper()
	raw, err := json.Marshal(specs)
	if err != nil {
		t.Fatalf("序列化测试内容块失败：%v", err)
	}
	var out []acp.ContentBlock
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("解析测试内容块失败：%v", err)
	}
	return out
}

func TestBuildPromptContextAndBudget(t *testing.T) {
	cases := []struct {
		name    string
		blocks  []promptBlockSpec
		wantErr string
		check   func(t *testing.T, msg string)
	}{
		{
			name:   "纯文本",
			blocks: []promptBlockSpec{{"type": "text", "text": "你好"}},
			check: func(t *testing.T, msg string) {
				if msg != "你好" {
					t.Fatalf("纯文本异常：%q", msg)
				}
			},
		},
		{
			name: "资源链接与嵌入文本",
			blocks: []promptBlockSpec{
				{"type": "text", "text": "看看这些"},
				{"type": "resource_link", "name": "README.md", "uri": "file:///w/README.md", "description": "项目说明"},
				{"type": "resource", "resource": map[string]any{"uri": "file:///w/a.go", "mimeType": "text/x-go", "text": "package a"}},
				{"type": "resource", "resource": map[string]any{"uri": "file:///w/x.png", "mimeType": "image/png", "blob": "aGVsbG8="}},
			},
			check: func(t *testing.T, msg string) {
				for _, want := range []string{"看看这些", "[引用资源] README.md — file:///w/README.md：项目说明", "[嵌入资源] file:///w/a.go（text/x-go）", "package a", "二进制内容已省略"} {
					if !strings.Contains(msg, want) {
						t.Fatalf("缺少 %q：\n%s", want, msg)
					}
				}
			},
		},
		{
			name:   "仅上下文",
			blocks: []promptBlockSpec{{"type": "resource_link", "name": "a.go", "uri": "file:///w/a.go"}},
			check: func(t *testing.T, msg string) {
				if !strings.Contains(msg, "请阅读以下编辑器上下文") || !strings.Contains(msg, "[引用资源] a.go") {
					t.Fatalf("仅上下文异常：%q", msg)
				}
			},
		},
		{
			name:    "图片不支持",
			blocks:  []promptBlockSpec{{"type": "image", "data": "aGVsbG8=", "mimeType": "image/png"}},
			wantErr: "暂不支持图片",
		},
		{
			name:    "音频不支持",
			blocks:  []promptBlockSpec{{"type": "audio", "data": "aGVsbG8=", "mimeType": "audio/wav"}},
			wantErr: "暂不支持音频",
		},
		{
			name:    "空提示",
			blocks:  []promptBlockSpec{{"type": "text", "text": "   "}},
			wantErr: "不能为空",
		},
		{
			name:    "用户文本超长",
			blocks:  []promptBlockSpec{{"type": "text", "text": strings.Repeat("字", maxTaskRunes+1)}},
			wantErr: "提示词过长",
		},
		{
			name: "大文件截断",
			blocks: []promptBlockSpec{
				{"type": "text", "text": "hi"},
				{"type": "resource", "resource": map[string]any{"uri": "file:///w/big.go", "text": strings.Repeat("x", 40000)}},
			},
			check: func(t *testing.T, msg string) {
				if n := utf8.RuneCountInString(msg); n > maxTaskRunes {
					t.Fatalf("超出 24000 字上限：%d", n)
				}
				if !strings.HasPrefix(msg, "hi") || !strings.Contains(msg, "[嵌入资源] file:///w/big.go") || !strings.Contains(msg, "…") {
					t.Fatalf("大文件截断结果异常：%q", clipRunes(msg, 200))
				}
			},
		},
		{
			name: "多上下文条目预算",
			blocks: []promptBlockSpec{
				{"type": "text", "text": strings.Repeat("问", 5000)},
				{"type": "resource", "resource": map[string]any{"uri": "file:///w/1.go", "text": strings.Repeat("a", 8000)}},
				{"type": "resource", "resource": map[string]any{"uri": "file:///w/2.go", "text": strings.Repeat("b", 8000)}},
				{"type": "resource", "resource": map[string]any{"uri": "file:///w/3.go", "text": strings.Repeat("c", 8000)}},
			},
			check: func(t *testing.T, msg string) {
				if n := utf8.RuneCountInString(msg); n > maxTaskRunes {
					t.Fatalf("多条目总长超限：%d", n)
				}
				if !strings.Contains(msg, "file:///w/1.go") {
					t.Fatalf("首条上下文丢失：%q", clipRunes(msg, 300))
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg, err := buildPrompt(decodePromptBlocks(t, tc.blocks))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("期望错误包含 %q，实际 err=%v msg=%q", tc.wantErr, err, clipRunes(msg, 120))
				}
				return
			}
			if err != nil {
				t.Fatalf("buildPrompt 不应失败：%v", err)
			}
			tc.check(t, msg)
		})
	}
}

func TestToolMappingHelpers(t *testing.T) {
	ev := sdk.Event{ID: 9, Type: "tool", Name: "write", Summary: "写入\n文件", Status: "waiting", Input: `{"path":"sub/a.txt"}`}
	if got := eventTitle(ev); got != "写入 文件" {
		t.Fatalf("标题应压成单行：%q", got)
	}
	if got := toolKindFor(ev); got != "edit" {
		t.Fatalf("write 应映射为 edit：%q", got)
	}
	start := startToolCallUpdate("t-e9", ev, "/workspace/demo")
	if start.ToolCall == nil || start.ToolCall.ToolCallId != "t-e9" || start.ToolCall.Kind != "edit" || start.ToolCall.Status != "pending" {
		t.Fatalf("工具调用起始更新异常：%+v", start.ToolCall)
	}
	if len(start.ToolCall.Locations) != 1 || start.ToolCall.Locations[0].Path != "/workspace/demo/sub/a.txt" {
		t.Fatalf("相对路径未转换为工作区绝对路径：%+v", start.ToolCall.Locations)
	}
	if toolKindFor(sdk.Event{Name: "bash"}) != "execute" || toolKindFor(sdk.Event{Name: "grep"}) != "search" || toolKindFor(sdk.Event{Name: "read"}) != "read" {
		t.Fatalf("工具类型映射异常")
	}
	if toolStatusFor(sdk.Event{Status: "error"}) != "failed" || toolStatusFor(sdk.Event{Status: "done"}) != "completed" || toolStatusFor(sdk.Event{Status: "running"}) != "in_progress" {
		t.Fatalf("工具状态映射异常")
	}
	if got := toolStatusFor(sdk.Event{Status: "waiting", Approval: "deny"}); got != "failed" {
		t.Fatalf("被拒绝审批状态应为 failed：%q", got)
	}
	big := sdk.Event{ID: 1, Name: "write", Input: `{"path":"a.txt","content":"` + strings.Repeat("x", 20000) + `"}`}
	raw, path := toolInput(big)
	if path != "a.txt" || !strings.Contains(string(raw), `"truncated":true`) {
		t.Fatalf("超长输入应压缩并保留 path：path=%q raw=%s", path, clipRunes(string(raw), 160))
	}
	perm := permissionToolCall("t-e1", sdk.Event{ID: 1, Name: "bash", Summary: "运行测试", Status: "waiting", Input: `{"command":"go test"}`}, "/workspace/demo")
	if perm.ToolCallId != "t-e1" {
		t.Fatalf("permission ToolCall 构造异常：%+v", perm)
	}
	if st, ok := perm.Status.Value(); !ok || st != acp.ToolCallStatusPending {
		t.Fatalf("permission ToolCall 状态应为 pending：%+v", perm.Status)
	}
}
