package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// newAgentDataDir 创建测试数据目录；任务完成后仍有短命的通知/触发器协程可能短暂访问 SQLite，
// 清理时先关库并容忍瞬态非空目录，避免与 t.TempDir 的 RemoveAll 竞态导致偶发失败。
func newAgentDataDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "badseed-agent-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 20; i++ {
			if err := os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Errorf("清理测试数据目录失败: %s", dir)
	})
	return dir
}

func newAgentTestAPI(t *testing.T) (*API, store.User, string) {
	t.Helper()
	dir := newAgentDataDir(t)
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// 先于 t.TempDir 清理关闭 SQLite，释放 WAL/连接，避免并发测试下目录清理竞态。
	t.Cleanup(func() { _ = st.Close() })
	u, err := st.UpsertUser("agent-run-test@example.com")
	if err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: config.Config{DataDir: dir, MemoryAuto: false}, st: st, mh: newModelHealth(), metrics: newMetrics()}
	return a, u, dir
}

func mockModelServer(t *testing.T, firstCall func(call int, msgs []map[string]any) map[string]any) *httptest.Server {
	t.Helper()
	call := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var in struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		call++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(firstCall(call, in.Messages))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRunAgentTaskExecutesToolAndFinishes(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, err := a.st.CreateSession(u.ID, "mock")
	if err != nil {
		t.Fatal(err)
	}
	task, err := a.st.CreateAgentTask(u.ID, sess.ID, "写一个 hello.txt", "mock", "Mock", "auto")
	if err != nil {
		t.Fatal(err)
	}
	srv := mockModelServer(t, func(call int, msgs []map[string]any) map[string]any {
		if call == 1 {
			return map[string]any{
				"choices": []any{map[string]any{"message": map[string]any{
					"content": "",
					"tool_calls": []any{map[string]any{
						"id": "call_1", "type": "function",
						"function": map[string]any{"name": "write", "arguments": `{"path":"hello.txt","content":"hello from agent"}`},
					}},
				}}},
				"usage": map[string]any{"prompt_tokens": 12, "completion_tokens": 8},
			}
		}
		// 第二次调用时模型应能看到工具执行结果
		foundTool := false
		for _, m := range msgs {
			if m["role"] == "tool" {
				foundTool = strings.Contains(toString(m["content"]), "hello.txt")
			}
		}
		if !foundTool {
			t.Errorf("tool result not fed back to model: %+v", msgs)
		}
		return map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "完成：已写入 hello.txt"}}},
			"usage":   map[string]any{"prompt_tokens": 20, "completion_tokens": 9},
		}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	got, err := a.st.GetAgentTask(u.ID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "done" || !strings.Contains(got.Result, "完成") {
		t.Fatalf("task not done: %+v", got)
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	raw, err := os.ReadFile(filepath.Join(root, "hello.txt"))
	if err != nil || string(raw) != "hello from agent" {
		t.Fatalf("written file mismatch: %q err=%v", string(raw), err)
	}
	if len(got.Events) < 1 || got.Events[0].Name != "write" || got.Events[0].Status != "done" {
		t.Fatalf("unexpected tool events: %+v", got.Events)
	}
	if last := got.Events[len(got.Events)-1]; last.Type != "usage" || !strings.Contains(last.Output, "prompt_tokens") {
		t.Fatalf("应记录任务 Token 统计事件：%+v", got.Events)
	}
	// 快照可撤销本次写入
	snap := workspace.SnapshotDir(root, task.ID)
	changes, err := workspace.DiffSnapshot(root, snap)
	if err != nil || len(changes) == 0 {
		t.Fatalf("expected snapshot diff, got %v err=%v", changes, err)
	}
	if err := workspace.RestoreSnapshot(root, snap); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "hello.txt")); !os.IsNotExist(err) {
		t.Fatalf("file should be removed after rollback, err=%v", err)
	}
}

func TestRunAgentTaskWaitsForApproval(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, err := a.st.CreateSession(u.ID, "mock")
	if err != nil {
		t.Fatal(err)
	}
	task, err := a.st.CreateAgentTask(u.ID, sess.ID, "确认后写文件", "mock", "Mock", "confirm")
	if err != nil {
		t.Fatal(err)
	}
	srv := mockModelServer(t, func(call int, msgs []map[string]any) map[string]any {
		if call == 1 {
			return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"content": "",
				"tool_calls": []any{map[string]any{
					"id": "call_1", "type": "function",
					"function": map[string]any{"name": "write", "arguments": `{"path":"approved.txt","content":"ok"}`},
				}},
			}}}}
		}
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "已按确认写入"}}}}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	done := make(chan struct{})
	go func() {
		a.runAgentTask(u, task, am, false)
		close(done)
	}()
	// 轮询等待审批事件，然后批准
	deadline := time.Now().Add(5 * time.Second)
	approved := false
	for time.Now().Before(deadline) {
		cur, err := a.st.GetAgentTask(u.ID, task.ID)
		if err == nil {
			for _, ev := range cur.Events {
				if ev.Status == "waiting" && ev.Name == "write" {
					if err := a.st.SetAgentEventApproval(task.ID, ev.ID, "allow"); err == nil {
						approved = true
					}
					break
				}
			}
		}
		if approved {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !approved {
		t.Fatal("task never entered waiting approval state")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("task did not finish after approval")
	}
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "done" {
		t.Fatalf("task status = %s, err=%s", got.Status, got.Error)
	}
	raw, err := os.ReadFile(filepath.Join(workspace.Root(a.cfg.DataDir, u.ID), "approved.txt"))
	if err != nil || string(raw) != "ok" {
		t.Fatalf("approved file not written: %q err=%v", string(raw), err)
	}
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
