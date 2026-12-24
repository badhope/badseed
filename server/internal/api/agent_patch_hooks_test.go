package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/workspace"
)

func TestApplyPatchAndTodoWriteTools(t *testing.T) {
	a := &API{}
	root := t.TempDir()
	patch := "*** Begin Patch\n*** Add File: p.txt\n+one\n*** End Patch"
	out := a.execAgentTool(context.Background(), root, "apply_patch", map[string]any{"patch": patch}, "c1")
	if out.IsError || !strings.Contains(out.Output, "p.txt") {
		t.Fatalf("apply_patch failed: %+v", out)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "p.txt")); string(b) != "one\n" {
		t.Fatalf("unexpected content %q", string(b))
	}
	// 保留目录守卫
	out = a.execAgentTool(context.Background(), root, "write", map[string]any{"path": ".badseed/hooks.json", "content": "x"}, "c2")
	if !out.IsError || !strings.Contains(out.Output, "保留") {
		t.Fatalf("write to .badseed should be rejected: %+v", out)
	}
	out = a.execAgentTool(context.Background(), root, "edit", map[string]any{"path": ".badseed/hooks.json", "old": "x", "new": "y"}, "c3")
	if !out.IsError {
		t.Fatalf("edit to .badseed should be rejected: %+v", out)
	}
	todo := runTodoWrite(map[string]any{"todos": []any{
		map[string]any{"content": "读取文件", "status": "completed"},
		map[string]any{"content": "修改代码", "status": "in_progress"},
		map[string]any{"content": "运行测试", "status": "pending"},
	}})
	if todo.IsError || !strings.Contains(todo.Summary, "1/3") || !strings.Contains(todo.Output, "[x] 读取文件") || !strings.Contains(todo.Output, "[~] 修改代码") {
		t.Fatalf("unexpected todo output: %+v", todo)
	}
	if bad := runTodoWrite(map[string]any{"todos": []any{map[string]any{"content": "x", "status": "bogus"}}}); !bad.IsError {
		t.Fatal("invalid status should error")
	}
	if _, ok := planReadOnlyTools["todowrite"]; !ok {
		t.Fatal("todowrite should be allowed in plan mode")
	}
	if _, ok := planReadOnlyTools["apply_patch"]; ok {
		t.Fatal("apply_patch must not be allowed in plan mode")
	}
}

func TestWorkspaceHooksSaveAndRun(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	// API 校验并保存
	req := &http.Request{Method: http.MethodPut}
	req.Body = readCloser{strings.NewReader(`{"hooks":[{"event":"bad","command":"echo x"}]}`)}
	w := newTestResponse()
	a.handlePutHooks(w, req, u)
	if w.code != 400 {
		t.Fatalf("invalid hook event should be rejected: %d", w.code)
	}
	body := `{"hooks":[
	  {"event":"task.start","command":"echo start >> hook.log"},
	  {"event":"tool.before","match":"write","command":"echo blocked >&2; exit 7"},
	  {"event":"tool.after","match":"read","command":"echo after-$BADSEED_HOOK_TOOL >> hook.log"},
	  {"event":"task.complete","command":"echo complete >> hook.log"}
	]}`
	req = &http.Request{Method: http.MethodPut}
	req.Body = readCloser{strings.NewReader(body)}
	w = newTestResponse()
	a.handlePutHooks(w, req, u)
	if w.code != 200 {
		t.Fatalf("save hooks failed: %d %s", w.code, w.buf.String())
	}
	_ = os.WriteFile(filepath.Join(root, "note.txt"), []byte("hello hook"), 0o644)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "读笔记并尝试写文件", "mock", "Mock", "auto")
	call := 0
	srv := mockModelServer(t, func(_ int, msgs []map[string]any) map[string]any {
		call++
		if call == 1 {
			return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"content": "",
				"tool_calls": []any{
					map[string]any{"id": "c_read", "type": "function", "function": map[string]any{"name": "read", "arguments": `{"path":"note.txt"}`}},
					map[string]any{"id": "c_write", "type": "function", "function": map[string]any{"name": "write", "arguments": `{"path":"blocked.txt","content":"x"}`}},
				},
			}}}}
		}
		sawHook := false
		for _, m := range msgs {
			if m["role"] == "tool" && strings.Contains(toString(m["content"]), "前置钩子阻止") {
				sawHook = true
			}
		}
		if !sawHook {
			t.Errorf("model did not receive hook block message: %+v", msgs)
		}
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "完成"}}}}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "done" {
		t.Fatalf("task not done: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(root, "blocked.txt")); !os.IsNotExist(err) {
		t.Fatal("tool.before hook should block write")
	}
	logRaw, _ := os.ReadFile(filepath.Join(root, "hook.log"))
	log := string(logRaw)
	for _, want := range []string{"start", "after-read", "complete"} {
		if !strings.Contains(log, want) {
			t.Fatalf("hook log missing %q:\n%s", want, log)
		}
	}
	sawHookEvent := false
	for _, ev := range got.Events {
		if ev.Name == "hook" && ev.Status == "error" {
			sawHookEvent = true
		}
	}
	if !sawHookEvent {
		t.Fatalf("blocked hook event should be visible: %+v", got.Events)
	}
}
