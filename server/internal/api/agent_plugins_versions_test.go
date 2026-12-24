package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/workspace"
)

func TestWorkspacePluginBlocksAndRuns(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	code := `def tool_before(ctx):
    if ctx.get("tool") == "write" and str((ctx.get("args") or {}).get("path")) == "blocked.txt":
        return {"block": True, "message": "plugin says no"}
    return None

def tool_after(ctx):
    if ctx.get("tool") == "write":
        with open("plugin.log", "a", encoding="utf-8") as f:
            f.write("write:" + str((ctx.get("args") or {}).get("path")) + "\n")
        return {"output": "plugin logged"}
    return None
`
	req := &http.Request{Method: http.MethodPut}
	req.Body = readCloser{strings.NewReader(`{"code":` + mustJSON(t, code) + `}`)}
	req.SetPathValue("name", "guard")
	w := newTestResponse()
	a.handleSavePlugin(w, req, u)
	if w.code != 200 {
		t.Fatalf("save plugin failed: %d %s", w.code, w.buf.String())
	}
	if !strings.Contains(w.buf.String(), "tool.before") || !strings.Contains(w.buf.String(), "tool.after") {
		t.Fatalf("events not detected: %s", w.buf.String())
	}
	// 缺少处理函数的插件应被拒绝
	reqBad := &http.Request{Method: http.MethodPut}
	reqBad.Body = readCloser{strings.NewReader(`{"code":"x = 1"}`)}
	reqBad.SetPathValue("name", "bad")
	wBad := newTestResponse()
	a.handleSavePlugin(wBad, reqBad, u)
	if wBad.code != 400 {
		t.Fatalf("plugin without handler should be rejected: %d", wBad.code)
	}
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "写两个文件", "mock", "Mock", "auto")
	call := 0
	srv := mockModelServer(t, func(_ int, msgs []map[string]any) map[string]any {
		call++
		if call == 1 {
			return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"content": "",
				"tool_calls": []any{
					map[string]any{"id": "w1", "type": "function", "function": map[string]any{"name": "write", "arguments": `{"path":"ok.txt","content":"hello"}`}},
					map[string]any{"id": "w2", "type": "function", "function": map[string]any{"name": "write", "arguments": `{"path":"blocked.txt","content":"no"}`}},
				},
			}}}}
		}
		saw := false
		for _, m := range msgs {
			if m["role"] == "tool" && strings.Contains(toString(m["content"]), "plugin says no") {
				saw = true
			}
		}
		if !saw {
			t.Errorf("model did not receive plugin block message: %+v", msgs)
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
		t.Fatal("plugin should block blocked.txt")
	}
	logRaw, _ := os.ReadFile(filepath.Join(root, "plugin.log"))
	if !strings.Contains(string(logRaw), "write:ok.txt") {
		t.Fatalf("plugin after hook did not run: %q", string(logRaw))
	}
	sawPluginEvent := false
	for _, ev := range got.Events {
		if ev.Name == "plugin" && strings.Contains(ev.Summary, "tool.after") && strings.Contains(ev.Output, "plugin logged") {
			sawPluginEvent = true
		}
	}
	if !sawPluginEvent {
		t.Fatalf("plugin event output missing: %+v", got.Events)
	}
}

func TestEditVersionHistory(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "写两次文件", "mock", "Mock", "auto")
	call := 0
	srv := mockModelServer(t, func(_ int, msgs []map[string]any) map[string]any {
		call++
		switch call {
		case 1:
			return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "", "tool_calls": []any{map[string]any{"id": "w1", "type": "function", "function": map[string]any{"name": "write", "arguments": `{"path":"a.txt","content":"one"}`}}}}}}}
		case 2:
			return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "", "tool_calls": []any{map[string]any{"id": "w2", "type": "function", "function": map[string]any{"name": "write", "arguments": `{"path":"a.txt","content":"two"}`}}}}}}}
		}
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "完成"}}}}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	versions := workspace.ListVersions(root, task.ID)
	if len(versions) != 2 || versions[0].Seq != 1 || versions[1].Seq != 2 {
		t.Fatalf("expected 2 versions, got %+v", versions)
	}
	if versions[0].Label == "" {
		t.Fatal("version label should describe the tool change")
	}
	// API 列表与恢复
	req := &http.Request{Method: http.MethodGet}
	req.SetPathValue("id", task.ID)
	w := newTestResponse()
	a.handleAgentTaskVersions(w, req, u)
	if w.code != 200 || !strings.Contains(w.buf.String(), "任务开始前") || !strings.Contains(w.buf.String(), `"seq":2`) {
		t.Fatalf("versions API unexpected: %d %s", w.code, w.buf.String())
	}
	req2 := &http.Request{Method: http.MethodPost}
	req2.SetPathValue("id", task.ID)
	req2.SetPathValue("seq", "1")
	w2 := newTestResponse()
	a.handleAgentTaskVersionRestore(w2, req2, u)
	if w2.code != 200 {
		t.Fatalf("restore version 1 failed: %d %s", w2.code, w2.buf.String())
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "one" {
		t.Fatalf("version 1 content mismatch: %q", string(b))
	}
	if err := workspace.RestoreVersion(root, task.ID, 2); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "two" {
		t.Fatalf("version 2 content mismatch: %q", string(b))
	}
	// 恢复到任务开始前：任务新增的 a.txt 应被删除
	req3 := &http.Request{Method: http.MethodPost}
	req3.SetPathValue("id", task.ID)
	req3.SetPathValue("seq", "0")
	w3 := newTestResponse()
	a.handleAgentTaskVersionRestore(w3, req3, u)
	if w3.code != 200 {
		t.Fatalf("restore baseline failed: %d %s", w3.code, w3.buf.String())
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("baseline restore should remove a.txt added by task")
	}
}

func mustJSON(t *testing.T, s string) string {
	t.Helper()
	b, _ := json.Marshal(s)
	return string(b)
}
