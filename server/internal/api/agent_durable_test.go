package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func durableCallCheckpoint(prompt, args string, pending []agentCheckpointCall) agentLoopCheckpoint {
	tcs := make([]map[string]any, 0, len(pending))
	for _, c := range pending {
		tcs = append(tcs, map[string]any{
			"id": c.ID, "type": "function",
			"function": map[string]any{"name": c.Name, "arguments": c.Arguments},
		})
	}
	return agentLoopCheckpoint{
		Phase: "tools",
		Messages: []map[string]any{
			{"role": "system", "content": "你是测试助手"},
			{"role": "user", "content": prompt},
			{"role": "assistant", "content": "", "tool_calls": tcs},
		},
		Pending:          pending,
		PendingIndex:     0,
		Rounds:           1,
		TotalPrompt:      100,
		TotalCompletion:  50,
		GotModelResponse: true,
	}
}

func seedInterruptedRun(t *testing.T, a *API, u store.User, taskID string, cp agentLoopCheckpoint) {
	t.Helper()
	if _, ok, err := a.st.ClaimAgentTaskRun(taskID, "dead-worker", 60); err != nil || !ok {
		t.Fatalf("seed claim task %s: ok=%v err=%v", taskID, ok, err)
	}
	raw, err := encodeAgentCheckpoint(cp)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.st.SaveAgentTaskCheckpoint(taskID, "dead-worker", cp.Rounds, raw); err != nil {
		t.Fatal(err)
	}
	if err := a.st.UpdateAgentTaskStatus(taskID, "running", "", "", cp.Rounds); err != nil {
		t.Fatal(err)
	}
	// 模进程被 kill -9 后重启：上一进程的租约还在有效期内，单机启动时统一清理。
	if _, err := a.st.ResetAgentTaskLeasesOnStartup(); err != nil {
		t.Fatal(err)
	}
}

func TestResumeInterruptedMutatingToolDoesNotRewriteOrDoubleBill(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "写 hello.txt", "mock", "Mock", "auto")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	// 初始快照只有 base.txt；中断前已经写了半成品 hello.txt。
	_ = os.WriteFile(filepath.Join(root, "base.txt"), []byte("base"), 0o644)
	snap := workspace.SnapshotDir(root, task.ID)
	if err := workspace.Snapshot(root, snap); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "hello.txt"), []byte("partial-before-kill"), 0o644)

	args := `{"path":"hello.txt","content":"should-not-rewrite"}`
	call := agentCheckpointCall{Key: "1:0:call_1", ID: "call_1", Name: "write", Arguments: args}
	if err := a.st.StartAgentToolCall(task.ID, call.Key, 1, call.Name, args); err != nil {
		t.Fatal(err)
	}
	cp := durableCallCheckpoint("写 hello.txt", args, []agentCheckpointCall{call})
	seedInterruptedRun(t, a, u, task.ID, cp)

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		calls.Add(1)
		sawNotice := false
		for _, m := range in.Messages {
			if m["role"] == "tool" && strings.Contains(toString(m["content"]), "没有自动重试") {
				sawNotice = true
			}
		}
		if !sawNotice {
			t.Errorf("恢复模型请求里应包含未自动重试提示: %+v", in.Messages)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "已检查工作区，任务完成"}}},
			"usage":   map[string]any{"prompt_tokens": 30, "completion_tokens": 10},
		})
	}))
	defer srv.Close()

	// 平台计费口径：恢复后应把断点里累计的 100/50 与本次 30/10 一次性记账，只出一条用量日志。
	a.cfg.UpstreamBase = srv.URL
	a.cfg.UpstreamKey = "test-key"
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: false, BaseURL: srv.URL, Key: "test-key"}
	a.runAgentTask(u, task, am, true)

	if calls.Load() != 1 {
		t.Fatalf("model calls = %d, want 1", calls.Load())
	}
	raw, err := os.ReadFile(filepath.Join(root, "hello.txt"))
	if err != nil || string(raw) != "partial-before-kill" {
		t.Fatalf("中断前文件被二次写入: %q err=%v", string(raw), err)
	}
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "done" || !strings.Contains(got.Result, "已检查工作区") {
		t.Fatalf("task = %+v", got)
	}
	rec, _ := a.st.GetAgentToolCall(task.ID, call.Key)
	if rec.Status != "interrupted" || !strings.Contains(rec.Output, "没有自动重试") {
		t.Fatalf("ledger = %+v", rec)
	}
	run, _ := a.st.GetAgentTaskRun(task.ID)
	if run.Attempts != 2 || run.Status != "done" || run.LeaseOwner != "" {
		t.Fatalf("run = %+v", run)
	}
	logs, err := a.st.ListUsageLogs(10, u.ID)
	if err != nil || len(logs) != 1 {
		t.Fatalf("usage logs = %+v err=%v", logs, err)
	}
	if logs[0].PromptTokens != 130 || logs[0].CompletionTokens != 60 {
		t.Fatalf("恢复后计费应合并断点累计用量且只记一次: %+v", logs[0])
	}
	// 恢复执行不能拿半成品工作区覆盖任务初始快照，否则回滚/diff 基线会丢失 hello.txt。
	changes, err := workspace.DiffSnapshot(root, snap)
	if err != nil || len(changes) == 0 {
		t.Fatalf("snapshot baseline overwritten: changes=%v err=%v", changes, err)
	}
	foundRecover := false
	for _, ev := range got.Events {
		if ev.Type == "recover" && ev.Status == "done" {
			foundRecover = true
			break
		}
	}
	if !foundRecover {
		t.Fatalf("missing recover event: %+v", got.Events)
	}
}

func TestResumeReplaysReadOnlyPendingAndReusesDoneLedger(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "读文件", "mock", "Mock", "auto")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	_ = os.WriteFile(filepath.Join(root, "note.txt"), []byte("read me from workspace"), 0o644)
	_ = workspace.Snapshot(root, workspace.SnapshotDir(root, task.ID))

	prevCall := agentCheckpointCall{Key: "1:0:call_prev", ID: "call_prev", Name: "ls", Arguments: `{}`}
	readCall := agentCheckpointCall{Key: "1:1:call_read", ID: "call_read", Name: "read", Arguments: `{"path":"note.txt"}`}
	writeCall := agentCheckpointCall{Key: "1:2:call_write", ID: "call_write", Name: "write", Arguments: `{"path":"cached.txt","content":"must-not-write"}`}
	if err := a.st.StartAgentToolCall(task.ID, prevCall.Key, 1, prevCall.Name, prevCall.Arguments); err != nil {
		t.Fatal(err)
	}
	if err := a.st.FinishAgentToolCall(task.ID, prevCall.Key, "done", "prev-ledger-output", false); err != nil {
		t.Fatal(err)
	}
	if err := a.st.StartAgentToolCall(task.ID, readCall.Key, 1, readCall.Name, readCall.Arguments); err != nil {
		t.Fatal(err)
	}
	// 第三个调用账本已完成但断点未更新（模拟写完账本后瞬间崩溃）：恢复时必须直接复用结果。
	if err := a.st.StartAgentToolCall(task.ID, writeCall.Key, 1, writeCall.Name, writeCall.Arguments); err != nil {
		t.Fatal(err)
	}
	if err := a.st.FinishAgentToolCall(task.ID, writeCall.Key, "done", "cached-from-ledger", false); err != nil {
		t.Fatal(err)
	}
	cp := durableCallCheckpoint("读文件", "{}", []agentCheckpointCall{prevCall, readCall, writeCall})
	// 模拟同一轮里第一个工具已经回填到消息并落盘，断点 PendingIndex=1；恢复时不能重复执行/重复回填它。
	cp.Messages = append(cp.Messages, map[string]any{"role": "tool", "tool_call_id": prevCall.ID, "content": "previous-tool-result"})
	cp.PendingIndex = 1
	seedInterruptedRun(t, a, u, task.ID, cp)

	var sawRead, sawCached atomic.Bool
	var prevCount atomic.Int32
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		calls.Add(1)
		for _, m := range in.Messages {
			if m["role"] != "tool" {
				continue
			}
			c := toString(m["content"])
			if strings.Contains(c, "previous-tool-result") {
				prevCount.Add(1)
			}
			if strings.Contains(c, "read me from workspace") {
				sawRead.Store(true)
			}
			if strings.Contains(c, "cached-from-ledger") {
				sawCached.Store(true)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "读完了"}}},
		})
	}))
	defer srv.Close()

	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "k"}
	a.runAgentTask(u, task, am, false)

	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "done" || !strings.Contains(got.Result, "读完了") {
		t.Fatalf("task = %+v", got)
	}
	if calls.Load() != 1 || !sawRead.Load() || !sawCached.Load() || prevCount.Load() != 1 {
		t.Fatalf("calls=%d sawRead=%v sawCached=%v prevMsgs=%d", calls.Load(), sawRead.Load(), sawCached.Load(), prevCount.Load())
	}
	recPrev, _ := a.st.GetAgentToolCall(task.ID, prevCall.Key)
	if recPrev.Status != "done" || recPrev.Output != "prev-ledger-output" {
		t.Fatalf("已完成前缀调用被改动: %+v", recPrev)
	}
	recRead, _ := a.st.GetAgentToolCall(task.ID, readCall.Key)
	if recRead.Status != "done" || !strings.Contains(recRead.Output, "read me from workspace") {
		t.Fatalf("read ledger = %+v", recRead)
	}
	recWrite, _ := a.st.GetAgentToolCall(task.ID, writeCall.Key)
	if recWrite.Status != "done" || recWrite.Output != "cached-from-ledger" {
		t.Fatalf("write ledger overwritten = %+v", recWrite)
	}
	if _, err := os.Stat(filepath.Join(root, "cached.txt")); !os.IsNotExist(err) {
		t.Fatalf("已落账工具不应再次执行，cached.txt 不应存在 err=%v", err)
	}
}

func TestAgentTaskHeartbeatRenewsLeaseDuringRun(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	a.agentLease = 2 * time.Second
	a.agentHeartbeat = 100 * time.Millisecond
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "慢请求", "mock", "Mock", "auto")

	var mu sync.Mutex
	var seen store.AgentTaskRun
	var startUnix int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 跨过秒边界再采样：租约/心跳字段以 Unix 秒存储。
		time.Sleep(1200 * time.Millisecond)
		run, _ := a.st.GetAgentTaskRun(task.ID)
		mu.Lock()
		seen = run
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "ok"}}},
		})
	}))
	defer srv.Close()
	startUnix = time.Now().Unix()
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "k"}
	a.runAgentTask(u, task, am, false)
	mu.Lock()
	got := seen
	mu.Unlock()
	if got.CheckpointRound == 0 {
		t.Fatalf("初始断点应已写入: %+v", got)
	}
	if got.HeartbeatAt <= startUnix || got.LeaseUntil <= startUnix+2 {
		t.Fatalf("请求期间租约心跳未续期: heartbeat=%d lease_until=%d start=%d", got.HeartbeatAt, got.LeaseUntil, startUnix)
	}
	run, _ := a.st.GetAgentTaskRun(task.ID)
	if run.Status != "done" || run.LeaseOwner != "" {
		t.Fatalf("run after finish = %+v", run)
	}
	gotTask, _ := a.st.GetAgentTask(u.ID, task.ID)
	if gotTask.Status != "done" {
		t.Fatalf("task = %+v", gotTask)
	}
}

func TestRecoverPersistedAgentTasksLaunchesResumeAndFailsUnsafeRuns(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "自动恢复完成"}}},
		})
	}))
	defer srv.Close()
	um, err := a.st.AddUserModel(store.UserModel{UserID: u.ID, Name: "恢复模型", BaseURL: srv.URL, Key: "k", Model: "mock", Context: 64000})
	if err != nil {
		t.Fatal(err)
	}
	sess, _ := a.st.CreateSession(u.ID, "mock")

	// 1) 可恢复：断点在 ready，启动后自动续跑并完成。
	resumable, _ := a.st.CreateAgentTask(u.ID, sess.ID, "继续任务", um.ID, um.Name, "auto")
	cp := agentLoopCheckpoint{
		Phase: "ready",
		Messages: []map[string]any{
			{"role": "system", "content": "你是测试助手"},
			{"role": "user", "content": "继续任务"},
		},
		Rounds: 1,
	}
	seedInterruptedRun(t, a, u, resumable.ID, cp)

	// 2) 等待确认中重启：不自动续跑，明确失败可续。
	waiting, _ := a.st.CreateAgentTask(u.ID, sess.ID, "等确认", um.ID, um.Name, "confirm")
	_ = a.st.UpdateAgentTaskStatus(waiting.ID, "waiting", "", "", 1)

	// 3) 工作流步骤任务：工作流本身重启会标失败，步骤任务不再脱离工作流续跑。
	wfTask, _ := a.st.CreateAgentTask(u.ID, sess.ID, "工作流步骤", um.ID, um.Name, "auto")
	_ = a.st.SetAgentTaskSpecialty(wfTask.ID, "workflow:7")
	_ = a.st.UpdateAgentTaskStatus(wfTask.ID, "running", "", "", 1)

	// 4) 已连续中断到上限：停止自动恢复，明确失败。
	exhausted, _ := a.st.CreateAgentTask(u.ID, sess.ID, "反复中断", um.ID, um.Name, "auto")
	for i := 0; i < 3; i++ {
		if _, ok, err := a.st.ClaimAgentTaskRun(exhausted.ID, "dead-worker", 60); err != nil || !ok {
			t.Fatalf("claim exhausted %d: ok=%v err=%v", i, ok, err)
		}
		_, _ = a.st.ResetAgentTaskLeasesOnStartup()
	}
	_ = a.st.UpdateAgentTaskStatus(exhausted.ID, "running", "", "", 1)

	n := a.recoverPersistedAgentTasks()
	if n != 1 {
		t.Fatalf("recovered = %d, want 1", n)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := a.st.GetAgentTask(u.ID, resumable.ID)
		if got.Status == "done" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, _ := a.st.GetAgentTask(u.ID, resumable.ID)
	if got.Status != "done" || !strings.Contains(got.Result, "自动恢复完成") {
		t.Fatalf("resumable task = %+v", got)
	}
	run, _ := a.st.GetAgentTaskRun(resumable.ID)
	if run.Attempts != 2 || run.Status != "done" {
		t.Fatalf("resumed run = %+v", run)
	}
	wt, _ := a.st.GetAgentTask(u.ID, waiting.ID)
	if wt.Status != "error" || !strings.Contains(wt.Error, "等待确认") {
		t.Fatalf("waiting task = %+v", wt)
	}
	wft, _ := a.st.GetAgentTask(u.ID, wfTask.ID)
	if wft.Status != "error" || !strings.Contains(wft.Error, "工作流") {
		t.Fatalf("workflow task = %+v", wft)
	}
	ex, _ := a.st.GetAgentTask(u.ID, exhausted.ID)
	if ex.Status != "error" || !strings.Contains(ex.Error, "连续中断") {
		t.Fatalf("exhausted task = %+v", ex)
	}
}
