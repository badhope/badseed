package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func TestBudgetValidationAndModelCompatHelpers(t *testing.T) {
	if msg := budgetValidationError(0, 0, 0, 0); msg != "" {
		t.Fatalf("全 0 应合法: %s", msg)
	}
	for _, c := range []struct {
		tokens int
		cost   int64
		rounds int
		secs   int
	}{
		{50, 0, 0, 0}, {0, 5000, 0, 0}, {0, 0, 61, 0}, {0, 0, 0, 5}, {0, 0, 0, 8000},
	} {
		if budgetValidationError(c.tokens, c.cost, c.rounds, c.secs) == "" {
			t.Fatalf("应校验失败: %+v", c)
		}
	}
	if got := yuanToMicro(1.5); got != 1_500_000 {
		t.Fatalf("yuanToMicro(1.5)=%d", got)
	}
	if yuanToMicro(-1) >= 0 {
		t.Fatal("负金额应非法")
	}
	valid := map[string]bool{"read": true, "write": true}
	if r := validateAgentToolCalls([]nativeToolCall{{Function: nativeToolCall{}.Function}}, valid); r == "" {
		t.Fatal("缺函数名应报错")
	}
	var c1, c2, c3 nativeToolCall
	c1.Function.Name = "read"
	c1.Function.Arguments = `{"path":"a.txt"}`
	if r := validateAgentToolCalls([]nativeToolCall{c1}, valid); r != "" {
		t.Fatalf("合法调用误报: %s", r)
	}
	c2.Function.Name = "nope"
	if r := validateAgentToolCalls([]nativeToolCall{c2}, valid); !strings.Contains(r, "不可用") {
		t.Fatalf("未知工具名应拒绝: %s", r)
	}
	c3.Function.Name = "write"
	c3.Function.Arguments = `[1,2]`
	if r := validateAgentToolCalls([]nativeToolCall{c3}, valid); !strings.Contains(r, "合法 JSON 对象") {
		t.Fatalf("非对象参数应拒绝: %s", r)
	}
}

func TestAgentBudgetTokensStopsBeforeTool(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "budget")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "花费很多 token", "mock", "Mock", "auto")
	_ = a.st.SetAgentTaskBudget(task.ID, 120, 0, 0, 0)
	task.BudgetTokens = 120
	srv := mockModelServer(t, func(call int, msgs []map[string]any) map[string]any {
		return map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{
				"content":    "",
				"tool_calls": []any{map[string]any{"id": "w1", "type": "function", "function": map[string]any{"name": "write", "arguments": `{"path":"over-budget.txt","content":"x"}`}}},
			}}},
			"usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 50},
		}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "error" || !strings.Contains(got.Error, "Token 预算") || !strings.Contains(got.Error, "150 / 上限 120") {
		t.Fatalf("应因 Token 预算停止: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(workspace.Root(a.cfg.DataDir, u.ID), "over-budget.txt")); !os.IsNotExist(err) {
		t.Fatal("超预算后不应再执行工具")
	}
	hasBudget := false
	for _, ev := range got.Events {
		if ev.Name == "budget" && ev.Type == "budget" {
			hasBudget = true
		}
	}
	if !hasBudget {
		t.Fatalf("应记录预算事件: %+v", got.Events)
	}
}

func TestAgentBudgetCostStopsPlatformModel(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	srv := mockModelServer(t, func(call int, msgs []map[string]any) map[string]any {
		return map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "完成"}}},
			"usage":   map[string]any{"prompt_tokens": 100, "completion_tokens": 50},
		}
	})
	_ = a.st.SaveProvider(store.Provider{ID: "pv-budget-test", Name: "mock", BaseURL: srv.URL, Keys: []string{"k"}, Models: []string{"mock-paid"}, Enabled: true})
	_ = a.st.SetPrice("mock-paid", 10_000) // ¥0.01 / 1k tokens
	sess, _ := a.st.CreateSession(u.ID, "budget-cost")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "测试金额预算", "mock-paid", "Mock Paid", "auto")
	_ = a.st.SetAgentTaskBudget(task.ID, 0, 1000, 0, 0) // ¥0.001
	task.BudgetCostMicro = 1000
	am := agentModel{ID: "mock-paid", Name: "Mock Paid", Upstream: "mock-paid", Context: 64000, Own: false}
	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "error" || !strings.Contains(got.Error, "金额预算") {
		t.Fatalf("应因金额预算停止: %+v", got)
	}
}

func TestAgentBudgetRoundsStops(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "budget-rounds")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "多轮任务", "mock", "Mock", "auto")
	_ = a.st.SetAgentTaskBudget(task.ID, 0, 0, 2, 0)
	task.BudgetRounds = 2
	srv := mockModelServer(t, func(call int, msgs []map[string]any) map[string]any {
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
			"content":    "",
			"tool_calls": []any{map[string]any{"id": "w", "type": "function", "function": map[string]any{"name": "write", "arguments": `{"path":"r.txt","content":"x"}`}}},
		}}}}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "error" || !strings.Contains(got.Error, "轮数预算（2 轮）") {
		t.Fatalf("应因轮数预算停止: %+v", got)
	}
}

func TestAgentBudgetSecondsStops(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "budget-time")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "慢任务", "mock", "Mock", "auto")
	_ = a.st.SetAgentTaskBudget(task.ID, 0, 0, 0, 1)
	task.BudgetSeconds = 1
	srv := mockModelServer(t, func(call int, msgs []map[string]any) map[string]any {
		time.Sleep(1300 * time.Millisecond)
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "太迟了"}}}}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	start := time.Now()
	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "error" || !strings.Contains(got.Error, "时间预算（1 秒）") {
		t.Fatalf("应因时间预算停止: %+v", got)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("时间预算未及时生效: %v", time.Since(start))
	}
}

func TestAgentCompatRetriesInvalidToolCallsThenSucceeds(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "compat")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "测试非法调用重试", "mock", "Mock", "auto")
	srv := mockModelServer(t, func(call int, msgs []map[string]any) map[string]any {
		if call == 1 {
			return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"content":    "",
				"tool_calls": []any{map[string]any{"id": "bad", "type": "function", "function": map[string]any{"name": "write", "arguments": `{"path":`}}},
			}}}}
		}
		if call == 2 {
			// 应看到纠正提示
			foundHint := false
			for _, m := range msgs {
				if m["role"] == "user" {
					if c, _ := m["content"].(string); strings.Contains(c, "工具调用格式不合法") {
						foundHint = true
					}
				}
			}
			if !foundHint {
				t.Errorf("第二次调用缺少纠正提示: %+v", msgs)
			}
		}
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "已用合法回复完成"}}}}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "done" || !strings.Contains(got.Result, "合法回复完成") {
		t.Fatalf("非法调用重试后应完成: %+v", got)
	}
	found := false
	for _, ev := range got.Events {
		if ev.Name == "model_compat" && strings.Contains(ev.Output, "合法 JSON") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应记录模型兼容重试事件: %+v", got.Events)
	}
}

func TestAgentCompatEmptyResponseRetriesThenFails(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "empty")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "测试空响应", "mock", "Mock", "auto")
	srv := mockModelServer(t, func(call int, msgs []map[string]any) map[string]any {
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": ""}}}}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "error" || !strings.Contains(got.Error, "空响应") || !strings.Contains(got.Error, "2 次") {
		t.Fatalf("连续空响应应重试后报错: %+v", got)
	}
}

func TestAgentCompatInvalidToolCallsRepeatedFails(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	sess, _ := a.st.CreateSession(u.ID, "badcalls")
	task, _ := a.st.CreateAgentTask(u.ID, sess.ID, "测试连续非法调用", "mock", "Mock", "auto")
	srv := mockModelServer(t, func(call int, msgs []map[string]any) map[string]any {
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
			"content":    "",
			"tool_calls": []any{map[string]any{"id": "bad", "type": "function", "function": map[string]any{"name": "", "arguments": `{}`}}},
		}}}}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if got.Status != "error" || !strings.Contains(got.Error, "非法工具调用") || !strings.Contains(got.Error, "2 次") {
		t.Fatalf("连续非法调用应重试后报错: %+v", got)
	}
}

func TestModelPresetsAPIAndBudgetValidationAPI(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	full := makeToken(t, st, u, "full")
	tok := makeToken(t, st, u, "tasks")
	rec := reqToken(a, "GET", "/api/model-presets", full, nil, "")
	if rec.Code != 200 {
		t.Fatalf("模型预设接口: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"deepseek", "qwen", "glm", "doubao", "kimi", "minimax", "siliconflow"} {
		if !strings.Contains(body, `"`+want+`"`) {
			t.Fatalf("缺少厂商预设 %s: %s", want, body)
		}
	}
	cases := []string{
		`{"message":"hi","budget_tokens":50}`,
		`{"message":"hi","budget_cost_yuan":0.001}`,
		`{"message":"hi","budget_rounds":99}`,
		`{"message":"hi","budget_seconds":5}`,
	}
	for _, c := range cases {
		if rec := reqToken(a, "POST", "/api/agent/tasks", tok, strings.NewReader(c), "application/json"); rec.Code != 400 {
			t.Fatalf("非法预算应返回 400: %s -> %d %s", c, rec.Code, rec.Body.String())
		}
	}
	task, err := st.CreateAgentTask(u.ID, "", "预算落库", "m", "M", "auto")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetAgentTaskBudget(task.ID, 5000, 1_500_000, 12, 300); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetAgentTask(u.ID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.BudgetTokens != 5000 || got.BudgetCostMicro != 1_500_000 || got.BudgetRounds != 12 || got.BudgetSeconds != 300 {
		t.Fatalf("预算未持久化: %+v", got)
	}
}
