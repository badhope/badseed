package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/workspace"
)

func TestPlanModeBlocksMutationAndKeepsPlan(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "帮我规划怎么改首页", "mock", "Mock", "plan")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	_ = os.WriteFile(filepath.Join(root, "index.txt"), []byte("old"), 0o644)
	_ = os.MkdirAll(filepath.Join(root, ".badseed"), 0o755)
	_ = os.WriteFile(filepath.Join(root, ".badseed", "hooks.json"), []byte(`{"hooks":[{"event":"task.start","command":"echo ran > hook.log"}]}`), 0o644)
	call := 0
	srv := mockModelServer(t, func(_ int, msgs []map[string]any) map[string]any {
		call++
		if call == 1 {
			sys := toString(msgs[0]["content"])
			if !strings.Contains(sys, "先规划") {
				t.Errorf("plan prompt missing in system message")
			}
			return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"content": "先尝试写入",
				"tool_calls": []any{map[string]any{
					"id": "call_w", "type": "function",
					"function": map[string]any{"name": "write", "arguments": `{"path":"evil.txt","content":"should not exist"}`},
				}},
			}}}}
		}
		// 第二次应看到写入被阻止的提示
		sawBlock := false
		for _, m := range msgs {
			if m["role"] == "tool" && strings.Contains(toString(m["content"]), "只读模式") {
				sawBlock = true
			}
		}
		if !sawBlock {
			t.Errorf("model did not receive plan-mode block message: %+v", msgs)
		}
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
			"content": "实施计划：\n1. 读取 index.txt\n2. 更新首段文案\n3. 验证渲染",
		}}}}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "done" || !strings.Contains(got.Result, "实施计划") {
		t.Fatalf("plan task not done: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(root, "evil.txt")); !os.IsNotExist(err) {
		t.Fatal("plan mode must not create files")
	}
	raw, _ := os.ReadFile(filepath.Join(root, "index.txt"))
	if string(raw) != "old" {
		t.Fatal("plan mode must not modify existing files")
	}
	hasBlockedWrite := false
	for _, ev := range got.Events {
		if ev.Name == "write" && ev.Status == "error" {
			hasBlockedWrite = true
		}
	}
	if !hasBlockedWrite {
		t.Fatalf("blocked write should be recorded as error event: %+v", got.Events)
	}
	if _, err := os.Stat(filepath.Join(root, "hook.log")); !os.IsNotExist(err) {
		t.Fatal("plan mode must not execute workspace hooks")
	}
}

func TestSubagentTaskReturnsResearch(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "先调研再汇报", "mock", "Mock", "auto")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	_ = os.WriteFile(filepath.Join(root, "note.txt"), []byte("secret-value-42"), 0o644)
	srv := mockModelServer(t, func(_ int, msgs []map[string]any) map[string]any {
		sys := toString(msgs[0]["content"])
		if strings.Contains(sys, "只读子智能体") {
			// 子智能体：先读文件，再给结论
			for _, m := range msgs {
				if m["role"] == "tool" && strings.Contains(toString(m["content"]), "secret-value-42") {
					return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
						"content": "子智能体结论：note.txt 里是 secret-value-42",
					}}}}
				}
			}
			return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"content": "",
				"tool_calls": []any{map[string]any{
					"id": "sub_read", "type": "function",
					"function": map[string]any{"name": "read", "arguments": `{"path":"note.txt"}`},
				}},
			}}}}
		}
		// 主智能体：看到子智能体结果后收尾
		for _, m := range msgs {
			if m["role"] == "tool" && strings.Contains(toString(m["content"]), "子智能体结论") {
				return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
					"content": "主智能体完成：已采纳子智能体结论",
				}}}}
			}
		}
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
			"content": "",
			"tool_calls": []any{map[string]any{
				"id": "call_task", "type": "function",
				"function": map[string]any{"name": "task", "arguments": `{"description":"读取 note.txt","prompt":"请读取 note.txt 并总结里面的值"}`},
			}},
		}}}}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "done" || !strings.Contains(got.Result, "主智能体完成") {
		t.Fatalf("task not done: %+v", got)
	}
	if len(got.Events) == 0 || got.Events[0].Name != "task" || got.Events[0].Status != "done" {
		t.Fatalf("task tool event missing: %+v", got.Events)
	}
	if !strings.Contains(got.Events[0].Output, "secret-value-42") {
		t.Fatalf("subagent output not stored: %q", got.Events[0].Output)
	}
}

func TestDiagnoseJSONErrors(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "good.json"), []byte(`{"ok":true}`), 0o644)
	_ = os.WriteFile(filepath.Join(root, "bad.json"), []byte(`{"ok":`), 0o644)
	out := runWorkspaceDiagnose(context.Background(), root, map[string]any{})
	if !out.IsError || !strings.Contains(out.Output, "bad.json") || strings.Contains(out.Output, "good.json：") {
		t.Fatalf("unexpected diagnose output: err=%v %q", out.IsError, out.Output)
	}
	_ = os.Remove(filepath.Join(root, "bad.json"))
	out = runWorkspaceDiagnose(context.Background(), root, map[string]any{})
	if out.IsError || !strings.Contains(out.Output, "未发现问题") {
		t.Fatalf("expected clean diagnose, got err=%v %q", out.IsError, out.Output)
	}
}

func TestRollbackSingleFile(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("a-old"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "b.txt"), []byte("b-old"), 0o644)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "改两个文件", "mock", "Mock", "auto")
	_ = a.st.UpdateAgentTaskStatus(task.ID, "done", "ok", "", 1)
	snap := workspace.SnapshotDir(root, task.ID)
	if err := workspace.Snapshot(root, snap); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("a-new"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "b.txt"), []byte("b-new"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "c.txt"), []byte("c-new"), 0o644)
	// 只还原 a.txt
	req := &http.Request{Method: http.MethodPost}
	req.Body = readCloser{strings.NewReader(`{"path":"a.txt"}`)}
	req.SetPathValue("id", task.ID)
	w := newTestResponse()
	a.handleAgentTaskRollback(w, req, u)
	if w.code != 200 {
		t.Fatalf("single rollback failed: %d %s", w.code, w.buf.String())
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "a-old" {
		t.Fatalf("a.txt not restored: %q", string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(b) != "b-new" {
		t.Fatalf("b.txt should stay modified: %q", string(b))
	}
	if _, err := os.Stat(filepath.Join(root, "c.txt")); err != nil {
		t.Fatal("c.txt should remain before full rollback")
	}
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.RolledBack {
		t.Fatal("task should not be fully rolled back after restoring one file")
	}
	// 再还原 b.txt 与 c.txt
	for _, p := range []string{"b.txt", "c.txt"} {
		req2 := &http.Request{Method: http.MethodPost}
		req2.Body = readCloser{strings.NewReader(`{"path":"` + p + `"}`)}
		req2.SetPathValue("id", task.ID)
		w2 := newTestResponse()
		a.handleAgentTaskRollback(w2, req2, u)
		if w2.code != 200 {
			t.Fatalf("rollback %s failed: %d %s", p, w2.code, w2.buf.String())
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(b) != "b-old" {
		t.Fatalf("b.txt not restored: %q", string(b))
	}
	if _, err := os.Stat(filepath.Join(root, "c.txt")); !os.IsNotExist(err) {
		t.Fatal("c.txt should be removed")
	}
	got, _ = a.st.GetAgentTask(u.ID, task.ID)
	if !got.RolledBack {
		t.Fatal("task should be marked rolled back when no changes remain")
	}
}

// 小工具：避免测试依赖额外库
type readCloser struct{ *strings.Reader }

func (readCloser) Close() error { return nil }

type testResponse struct {
	code int
	hdr  http.Header
	buf  strings.Builder
}

func newTestResponse() *testResponse        { return &testResponse{hdr: http.Header{}} }
func (t *testResponse) Header() http.Header { return t.hdr }
func (t *testResponse) WriteHeader(c int)   { t.code = c }
func (t *testResponse) Write(b []byte) (int, error) {
	if t.code == 0 {
		t.code = 200
	}
	return t.buf.Write(b)
}

func TestAgentToolDefsPlanOnlyRead(t *testing.T) {
	a := &API{}
	defs := a.agentToolDefsFor(true, true)
	names := map[string]bool{}
	for _, d := range defs {
		names[d.Function["name"].(string)] = true
	}
	for _, must := range []string{"read", "grep", "glob", "task", "diagnose"} {
		if !names[must] {
			t.Errorf("plan defs missing %s", must)
		}
	}
	for _, banned := range []string{"write", "edit", "bash"} {
		if names[banned] {
			t.Errorf("plan defs must not include %s", banned)
		}
	}
	_ = json.Valid
}

func TestScriptPolicyDeniesDangerousScriptWithAuditEvent(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "运行脚本", "mock", "Mock", "auto")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	if err := os.MkdirAll(filepath.Join(root, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "scripts", "danger.sh"), []byte("#!/bin/bash\nrm -rf /\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	call := 0
	srv := mockModelServer(t, func(_ int, msgs []map[string]any) map[string]any {
		call++
		if call == 1 {
			return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"content": "",
				"tool_calls": []any{map[string]any{
					"id": "call_bash", "type": "function",
					"function": map[string]any{"name": "bash", "arguments": `{"command":"bash scripts/danger.sh"}`},
				}},
			}}}}
		}
		sawDeny := false
		for _, m := range msgs {
			if m["role"] == "tool" && strings.Contains(toString(m["content"]), "策略拒绝") && strings.Contains(toString(m["content"]), "scripts/danger.sh") {
				sawDeny = true
			}
		}
		if !sawDeny {
			t.Errorf("模型未收到脚本 deny 明细：%+v", msgs)
		}
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
			"content": "脚本被拒绝，已停止",
		}}}}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "done" {
		t.Fatalf("task should finish after deny: %+v", got)
	}
	found := false
	for _, ev := range got.Events {
		if ev.Name == "bash" && ev.Status == "error" && strings.Contains(ev.Output, "策略拒绝") && strings.Contains(ev.Output, "scripts/danger.sh") {
			found = true
		}
	}
	if !found {
		t.Fatalf("脚本策略拒绝应写入审计事件：%+v", got.Events)
	}
}
