package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func decodeMockMessages(r *http.Request) []map[string]any {
	var in struct {
		Messages []map[string]any `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	return in.Messages
}

func writeMockMessage(w http.ResponseWriter, content string, toolCalls []any, promptTokens, completionTokens int) {
	msg := map[string]any{"content": content}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{"message": msg}},
		"usage":   map[string]any{"prompt_tokens": promptTokens, "completion_tokens": completionTokens},
	})
}

var subtaskIDPattern = regexp.MustCompile(`ID：([0-9a-f]{24})`)

func extractSubtaskID(t *testing.T, output string) string {
	t.Helper()
	m := subtaskIDPattern.FindStringSubmatch(output)
	if len(m) != 2 {
		t.Fatalf("subtask id not found in output: %s", output)
	}
	return m[1]
}

func TestTaskToolBackgroundParallelJoinStatusAndList(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "并行调研", "mock", "Mock", "auto")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)

	var active, maxActive int32
	bothStarted := make(chan struct{})
	var closeOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msgs := decodeMockMessages(r)
		if len(msgs) < 2 || !strings.Contains(toString(msgs[0]["content"]), "只读子智能体") {
			t.Errorf("unexpected non-subagent request: %+v", msgs)
			http.Error(w, "unexpected", 500)
			return
		}
		cur := atomic.AddInt32(&active, 1)
		for {
			old := atomic.LoadInt32(&maxActive)
			if cur <= old || atomic.CompareAndSwapInt32(&maxActive, old, cur) {
				break
			}
		}
		if cur >= 2 {
			closeOnce.Do(func() { close(bothStarted) })
		}
		select {
		case <-bothStarted:
		case <-time.After(3 * time.Second):
			t.Errorf("background subagents did not run in parallel")
		}
		atomic.AddInt32(&active, -1)
		answer := "调研结果：alpha"
		if strings.Contains(toString(msgs[1]["content"]), "beta") {
			answer = "调研结果：beta"
		}
		writeMockMessage(w, answer, nil, 10, 5)
	}))
	defer srv.Close()
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}

	var bgPrompt, bgCompletion atomic.Int64
	onUsage := func(pt, ct int) {
		bgPrompt.Add(int64(pt))
		bgCompletion.Add(int64(ct))
	}
	outA, usageA := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{
		"description": "调研A", "prompt": "请调研 alpha", "background": true,
	}, onUsage)
	if outA.IsError || usageA.PromptTokens != 0 || !strings.Contains(outA.Output, "已启动后台子智能体") {
		t.Fatalf("start A failed: %+v usage=%+v", outA, usageA)
	}
	idA := extractSubtaskID(t, outA.Output)
	outB, _ := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{
		"description": "调研B", "prompt": "请调研 beta", "background": true,
	}, onUsage)
	if outB.IsError {
		t.Fatalf("start B failed: %+v", outB)
	}
	idB := extractSubtaskID(t, outB.Output)
	if idA == idB {
		t.Fatal("parallel subtasks must have unique ids")
	}

	if out, _ := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{"action": "status", "id": idA}, nil); out.IsError || !strings.Contains(out.Output, "调研A") || !strings.Contains(out.Output, "状态：") {
		t.Fatalf("status output unexpected: %+v", out)
	}
	joined, joinedUsage := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{
		"action": "join", "ids": []any{idA, idB},
	}, nil)
	if joined.IsError || joinedUsage.PromptTokens != 0 {
		t.Fatalf("join should succeed without double-counted usage: %+v usage=%+v", joined, joinedUsage)
	}
	if !strings.Contains(joined.Output, "调研结果：alpha") || !strings.Contains(joined.Output, "调研结果：beta") {
		t.Fatalf("join did not aggregate both results: %s", joined.Output)
	}
	if atomic.LoadInt32(&maxActive) < 2 {
		t.Fatalf("expected 2 parallel subagents, max active=%d", atomic.LoadInt32(&maxActive))
	}
	if bgPrompt.Load() != 20 || bgCompletion.Load() != 10 {
		t.Fatalf("background usage callback mismatch: %d/%d", bgPrompt.Load(), bgCompletion.Load())
	}
	subs, err := a.st.ListAgentSubtasks(task.ID)
	if err != nil || len(subs) != 2 {
		t.Fatalf("expected 2 persisted subtasks: %+v %v", subs, err)
	}
	for _, sub := range subs {
		if sub.Status != "done" || sub.Rounds != 1 || sub.PromptTokens != 10 || sub.CompletionTokens != 5 || sub.Result == "" {
			t.Fatalf("subtask not finalized correctly: %+v", sub)
		}
	}
	listOut, _ := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{"action": "list"}, nil)
	if listOut.IsError || !strings.Contains(listOut.Output, "共 2 个子智能体") || !strings.Contains(listOut.Output, "调研A") || !strings.Contains(listOut.Output, "调研B") {
		t.Fatalf("list output unexpected: %+v", listOut)
	}
	// 不能从另一个主任务查看不属于它的子智能体。
	other, _ := a.st.CreateAgentTask(u.ID, sess.ID, "另一个任务", "mock", "Mock", "auto")
	cross, _ := a.execTaskTool(context.Background(), other.ID, u, root, am, map[string]any{"action": "status", "id": idA}, nil)
	if !cross.IsError || !strings.Contains(cross.Output, "不属于当前任务") {
		t.Fatalf("cross-task access should be rejected: %+v", cross)
	}
}

func TestTaskToolCancelAndParentDrainStopSubtasks(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "可取消的后台任务", "mock", "Mock", "auto")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)

	entered := make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msgs := decodeMockMessages(r)
		if len(msgs) < 2 || !strings.Contains(toString(msgs[0]["content"]), "只读子智能体") {
			http.Error(w, "unexpected", 500)
			return
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer srv.Close()
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}

	start := func(desc, prompt string) string {
		out, _ := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{
			"description": desc, "prompt": prompt, "background": true,
		}, func(int, int) {})
		if out.IsError {
			t.Fatalf("start %s failed: %+v", desc, out)
		}
		return extractSubtaskID(t, out.Output)
	}
	id := start("慢任务", "等待取消")
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("subtask did not start")
	}
	begin := time.Now()
	cancelOut, _ := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{"action": "cancel", "id": id}, nil)
	if cancelOut.IsError || !strings.Contains(cancelOut.Output, "已取消") {
		t.Fatalf("cancel output unexpected: %+v", cancelOut)
	}
	if time.Since(begin) > 2500*time.Millisecond {
		t.Fatalf("cancel took too long: %s", time.Since(begin))
	}
	sub, _ := a.st.GetAgentSubtask(u.ID, id)
	if sub.Status != "cancelled" {
		t.Fatalf("subtask should be cancelled, got %+v", sub)
	}
	if active, _ := a.st.ActiveAgentSubtasks(task.ID); len(active) != 0 {
		t.Fatalf("active subtasks remain after cancel: %+v", active)
	}

	// 主任务结束/取消时 drain 必须取消并等待仍在运行的后台子智能体。
	id2 := start("随主任务结束", "等待 drain")
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("second subtask did not start")
	}
	begin = time.Now()
	a.drainAgentSubtasks(task.ID)
	if time.Since(begin) > 4*time.Second {
		t.Fatalf("drain took too long: %s", time.Since(begin))
	}
	sub2, _ := a.st.GetAgentSubtask(u.ID, id2)
	if sub2.Status != "cancelled" {
		t.Fatalf("subtask should be cancelled by parent drain, got %+v", sub2)
	}
	if active, _ := a.st.ActiveAgentSubtasks(task.ID); len(active) != 0 {
		t.Fatalf("active subtasks remain after drain: %+v", active)
	}
}

func TestTaskToolPerTaskModelAndRoundBudget(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "独立模型预算", "mock", "Mock", "auto")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)

	var hitsB, loopHits int32
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msgs := decodeMockMessages(r)
		atomic.AddInt32(&hitsB, 1)
		if strings.Contains(toString(msgs[1]["content"]), "loop") {
			atomic.AddInt32(&loopHits, 1)
			writeMockMessage(w, "", []any{map[string]any{
				"id": "loop_read", "type": "function",
				"function": map[string]any{"name": "read", "arguments": `{"path":"missing.txt"}`},
			}}, 3, 2)
			return
		}
		writeMockMessage(w, "来自备用模型的结论", nil, 4, 6)
	}))
	defer srvB.Close()
	um, err := a.st.AddUserModel(store.UserModel{UserID: u.ID, Name: "备用模型", BaseURL: srvB.URL, Key: "k", Model: "mock-b", Context: 64000})
	if err != nil {
		t.Fatal(err)
	}
	// 主模型通道不应被调用：子智能体应走独立指定的模型。
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("main model channel should not be called")
		http.Error(w, "unexpected", 500)
	}))
	defer srvA.Close()
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srvA.URL, Key: "test"}

	out, _ := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{
		"description": "切换模型", "prompt": "hello", "model": um.ID, "background": true, "max_rounds": 3,
	}, func(int, int) {})
	if out.IsError {
		t.Fatalf("start with custom model failed: %+v", out)
	}
	id := extractSubtaskID(t, out.Output)
	joined, _ := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{"action": "join", "ids": []any{id}}, nil)
	if joined.IsError || !strings.Contains(joined.Output, "来自备用模型的结论") {
		t.Fatalf("join with custom model failed: %+v", joined)
	}
	sub, _ := a.st.GetAgentSubtask(u.ID, id)
	if sub.Model != um.ID || sub.ModelName != "备用模型" || sub.MaxRounds != 3 || sub.Status != "done" {
		t.Fatalf("subtask model/budget not persisted: %+v", sub)
	}
	if atomic.LoadInt32(&hitsB) != 1 {
		t.Fatalf("custom model server hits = %d, want 1", atomic.LoadInt32(&hitsB))
	}

	out2, _ := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{
		"description": "轮次上限", "prompt": "loop forever", "model": um.ID, "background": true, "max_rounds": 2,
	}, func(int, int) {})
	if out2.IsError {
		t.Fatalf("start loop subtask failed: %+v", out2)
	}
	id2 := extractSubtaskID(t, out2.Output)
	joined2, _ := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{"action": "join", "ids": []any{id2}}, nil)
	if !joined2.IsError || !strings.Contains(joined2.Output, "最大工具轮次（2 轮）") {
		t.Fatalf("round budget should stop subagent with clear error: %+v", joined2)
	}
	sub2, _ := a.st.GetAgentSubtask(u.ID, id2)
	if sub2.Status != "error" || sub2.Rounds != 2 {
		t.Fatalf("loop subtask rounds/status mismatch: %+v", sub2)
	}
	if atomic.LoadInt32(&loopHits) != 2 {
		t.Fatalf("loop subtask model hits = %d, want 2", atomic.LoadInt32(&loopHits))
	}
	if sub2.PromptTokens != 6 || sub2.CompletionTokens != 4 {
		t.Fatalf("usage not aggregated into subtask: %+v", sub2)
	}

	opts := normalizeSubagentOptions(false, subagentRunOptions{MaxRounds: 999, Timeout: 999 * time.Minute})
	if opts.MaxRounds != maxSubagentRounds || opts.Timeout != maxSubagentTimeout {
		t.Fatalf("budget cap mismatch: %+v", opts)
	}
}

func TestRunAgentTaskBackgroundJoinAndUsageStats(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "并行调研并汇总", "mock", "Mock", "auto")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msgs := decodeMockMessages(r)
		sys := toString(msgs[0]["content"])
		if strings.Contains(sys, "只读子智能体") {
			prompt := toString(msgs[1]["content"])
			if strings.Contains(prompt, "beta") {
				writeMockMessage(w, "beta 结论", nil, 10, 5)
			} else {
				writeMockMessage(w, "alpha 结论", nil, 10, 5)
			}
			return
		}
		var toolText strings.Builder
		for _, m := range msgs {
			if m["role"] == "tool" {
				toolText.WriteString(toString(m["content"]))
				toolText.WriteByte('\n')
			}
		}
		text := toolText.String()
		if text == "" {
			argsA, _ := json.Marshal(map[string]any{"description": "并行A", "prompt": "返回 alpha 结论", "background": true})
			argsB, _ := json.Marshal(map[string]any{"description": "并行B", "prompt": "返回 beta 结论", "background": true})
			writeMockMessage(w, "", []any{
				map[string]any{"id": "start_a", "type": "function", "function": map[string]any{"name": "task", "arguments": string(argsA)}},
				map[string]any{"id": "start_b", "type": "function", "function": map[string]any{"name": "task", "arguments": string(argsB)}},
			}, 100, 20)
			return
		}
		if strings.Contains(text, "alpha 结论") && strings.Contains(text, "beta 结论") {
			writeMockMessage(w, "汇总完成：alpha 结论 / beta 结论", nil, 100, 20)
			return
		}
		ids := regexp.MustCompile(`ID：([0-9a-f]{24})`).FindAllStringSubmatch(text, -1)
		if len(ids) != 2 {
			t.Errorf("expected two subtask ids in tool output, got %q", text)
			writeMockMessage(w, "缺少子任务 ID", nil, 100, 20)
			return
		}
		args, _ := json.Marshal(map[string]any{"action": "join", "ids": []any{ids[0][1], ids[1][1]}})
		writeMockMessage(w, "", []any{
			map[string]any{"id": "join_ab", "type": "function", "function": map[string]any{"name": "task", "arguments": string(args)}},
		}, 100, 20)
	}))
	defer srv.Close()
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}

	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "done" || !strings.Contains(got.Result, "alpha 结论") || !strings.Contains(got.Result, "beta 结论") {
		t.Fatalf("main task did not aggregate background results: %+v", got)
	}
	subs, _ := a.st.ListAgentSubtasks(task.ID)
	if len(subs) != 2 {
		t.Fatalf("expected 2 subtasks, got %+v", subs)
	}
	for _, sub := range subs {
		if sub.Status != "done" || sub.PromptTokens != 10 || sub.CompletionTokens != 5 {
			t.Fatalf("unexpected subtask: %+v", sub)
		}
	}
	var usageStats map[string]any
	for _, ev := range got.Events {
		if ev.Name == "usage" {
			_ = json.Unmarshal([]byte(ev.Output), &usageStats)
		}
	}
	if usageStats == nil {
		t.Fatalf("usage stats event missing: %+v", got.Events)
	}
	if int(usageStats["prompt_tokens"].(float64)) != 320 || int(usageStats["completion_tokens"].(float64)) != 70 {
		t.Fatalf("usage stats must include background subtasks before billing: %+v", usageStats)
	}
}

func TestRunAgentTaskCancelsUnfinishedBackgroundSubtaskOnFinish(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "不等后台直接结束", "mock", "Mock", "auto")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)

	subagentEntered := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msgs := decodeMockMessages(r)
		if strings.Contains(toString(msgs[0]["content"]), "只读子智能体") {
			select {
			case subagentEntered <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		}
		var toolText strings.Builder
		for _, m := range msgs {
			if m["role"] == "tool" {
				toolText.WriteString(toString(m["content"]))
			}
		}
		if toolText.Len() == 0 {
			args, _ := json.Marshal(map[string]any{"description": "慢调研", "prompt": "一直等", "background": true})
			writeMockMessage(w, "", []any{
				map[string]any{"id": "start_slow", "type": "function", "function": map[string]any{"name": "task", "arguments": string(args)}},
			}, 50, 10)
			return
		}
		writeMockMessage(w, "主任务先结束", nil, 50, 10)
	}))
	defer srv.Close()
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}

	begin := time.Now()
	a.runAgentTask(u, task, am, false)
	if time.Since(begin) > 4*time.Second {
		t.Fatalf("runAgentTask should cancel background subtask promptly, took %s", time.Since(begin))
	}
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "done" || !strings.Contains(got.Result, "主任务先结束") {
		t.Fatalf("main task should still finish: %+v", got)
	}
	subs, _ := a.st.ListAgentSubtasks(task.ID)
	if len(subs) != 1 || subs[0].Status != "cancelled" {
		t.Fatalf("unfinished background subtask must be cancelled on main finish: %+v", subs)
	}
	if active, _ := a.st.ActiveAgentSubtasks(task.ID); len(active) != 0 {
		t.Fatalf("no active subtask should remain: %+v", active)
	}
	select {
	case <-subagentEntered:
	default:
	}
}

func TestTaskToolThreeParallelOneFailureDoesNotBlockOthers(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "mock")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "三路并行", "mock", "Mock", "auto")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	var active, maxActive int32
	entered := make(chan struct{}, 3)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msgs := decodeMockMessages(r)
		if len(msgs) < 2 || !strings.Contains(toString(msgs[0]["content"]), "只读子智能体") {
			http.Error(w, "unexpected", 500)
			return
		}
		cur := atomic.AddInt32(&active, 1)
		for {
			old := atomic.LoadInt32(&maxActive)
			if cur <= old || atomic.CompareAndSwapInt32(&maxActive, old, cur) {
				break
			}
		}
		entered <- struct{}{}
		select {
		case <-release:
		case <-time.After(3 * time.Second):
		}
		atomic.AddInt32(&active, -1)
		prompt := toString(msgs[1]["content"])
		if strings.Contains(prompt, "boom") {
			http.Error(w, `{"error":"boom"}`, 500)
			return
		}
		writeMockMessage(w, "完成："+prompt, nil, 2, 1)
	}))
	defer srv.Close()
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	var ids []any
	for _, prompt := range []string{"A", "boom", "C"} {
		out, _ := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{
			"description": "任务" + prompt, "prompt": prompt, "background": true,
		}, func(int, int) {})
		if out.IsError {
			t.Fatalf("start %s failed: %+v", prompt, out)
		}
		ids = append(ids, extractSubtaskID(t, out.Output))
	}
	// 等三路都真正进入模拟上游再一起放行，避免 -race/高负载下慢启动把并发度误测成 2。
	for i := 0; i < 3; i++ {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatalf("only %d/3 subagents reached upstream concurrently", i)
		}
	}
	close(release)
	joined, _ := a.execTaskTool(context.Background(), task.ID, u, root, am, map[string]any{"action": "join", "ids": ids}, nil)
	if !joined.IsError || !strings.Contains(joined.Output, "完成：A") || !strings.Contains(joined.Output, "完成：C") {
		t.Fatalf("partial failure join should keep successful results and mark error: %+v", joined)
	}
	if !strings.Contains(joined.Output, "状态：error") && !strings.Contains(joined.Output, "问题：") {
		t.Fatalf("failed subtask details missing: %s", joined.Output)
	}
	if atomic.LoadInt32(&maxActive) < 3 {
		t.Fatalf("expected 3 concurrent subagents, max active=%d", atomic.LoadInt32(&maxActive))
	}
	subs, _ := a.st.ListAgentSubtasks(task.ID)
	doneN, errN := 0, 0
	for _, sub := range subs {
		switch sub.Status {
		case "done":
			doneN++
		case "error":
			errN++
		}
	}
	if len(subs) != 3 || doneN != 2 || errN != 1 {
		t.Fatalf("expected 2 done + 1 error, got %+v", subs)
	}
}
