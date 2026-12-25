package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"badseed.local/internal/store"
)

type workflowMockState struct {
	mu          sync.Mutex
	calls       map[string]int
	active      int
	maxActive   int
	prompts     []string
	timeoutSeen bool
}

// newWorkflowMockServer 起一个按提示词标记返回不同结果的假模型服务，并统计并发请求数。
func newWorkflowMockServer(t *testing.T, respond func(prompt string, attempt int, w http.ResponseWriter, r *http.Request) bool) (*httptest.Server, *workflowMockState) {
	t.Helper()
	st := &workflowMockState{calls: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var in struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		prompt := ""
		for _, m := range in.Messages {
			if m["role"] == "user" {
				prompt = toString(m["content"])
			}
		}
		st.mu.Lock()
		st.active++
		if st.active > st.maxActive {
			st.maxActive = st.active
		}
		st.prompts = append(st.prompts, prompt)
		key := prompt
		attempt := st.calls[key] + 1
		st.calls[key] = attempt
		st.mu.Unlock()
		defer func() {
			st.mu.Lock()
			st.active--
			st.mu.Unlock()
		}()
		if respond != nil && respond(prompt, attempt, w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "默认步骤结果：" + prompt}}},
			"usage":   map[string]any{"prompt_tokens": 6, "completion_tokens": 4},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, st
}

func workflowTestAPI(t *testing.T, modelURL string) (*API, *store.Store, store.User, string) {
	t.Helper()
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	if _, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "DAG 测试模型", BaseURL: modelURL, Key: "sk-test", Model: "mock", Context: 32000}); err != nil {
		t.Fatal(err)
	}
	return a, st, u, tok
}

func createWorkflowForTest(t *testing.T, a *API, tok, body string) int64 {
	t.Helper()
	rec := reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建工作流失败：%d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Workflow struct {
			ID int64 `json:"id"`
		} `json:"workflow"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Workflow.ID == 0 {
		t.Fatalf("没有返回工作流 ID：%s", rec.Body.String())
	}
	return created.Workflow.ID
}

func startWorkflowForTest(t *testing.T, a *API, tok string, wfID int64, input string) int64 {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"input": input})
	rec := reqToken(a, http.MethodPost, "/api/workflows/"+strconv.FormatInt(wfID, 10)+"/run", tok, strings.NewReader(string(body)), "application/json")
	if rec.Code != 200 {
		t.Fatalf("启动工作流失败：%d %s", rec.Code, rec.Body.String())
	}
	var started struct {
		Run struct {
			ID int64 `json:"id"`
		} `json:"run"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	if started.Run.ID == 0 {
		t.Fatalf("没有返回运行 ID：%s", rec.Body.String())
	}
	return started.Run.ID
}

func TestWorkflowDAGValidation(t *testing.T) {
	a, _, _, tok := workflowTestAPI(t, "http://127.0.0.1:1")
	cases := []struct {
		name string
		body string
		want string
	}{
		{"cycle", `{"name":"环","steps":[{"id":"a","prompt":"x","depends_on":["b"]},{"id":"b","prompt":"y","depends_on":["a"]}]}`, "循环"},
		{"unknown-dep", `{"name":"未知依赖","steps":[{"id":"a","prompt":"x","depends_on":["nope"]}]}`, "不存在的步骤"},
		{"self-dep", `{"name":"自依赖","steps":[{"id":"a","prompt":"x","depends_on":["a"]}]}`, "不能依赖自己"},
		{"duplicate-id", `{"name":"重复","steps":[{"id":"a","prompt":"x"},{"id":"a","prompt":"y"}]}`, "重复"},
		{"bad-id", `{"name":"坏 ID","steps":[{"id":"1bad","prompt":"x"}]}`, "不合法"},
		{"bad-when", `{"name":"坏条件","steps":[{"id":"a","prompt":"x","when":"1 +"}]}`, "条件表达式无效"},
		{"when-not-bool", `{"name":"非布尔条件","steps":[{"id":"a","prompt":"x","when":"\"yes\""}]}`, "条件表达式无效"},
		{"bad-input-schema", `{"name":"坏输入","input_schema":"{not-json","steps":[{"id":"a","prompt":"x"}]}`, "输入 Schema 无效"},
		{"bad-output-schema", `{"name":"坏输出","steps":[{"id":"a","prompt":"x","output_schema":"{\"type\":123}"}]}`, "输出 Schema 无效"},
		{"bad-parallel", `{"name":"并行越界","max_parallel":99,"steps":[{"id":"a","prompt":"x"}]}`, "最大并行步数"},
		{"bad-retry", `{"name":"重试越界","steps":[{"id":"a","prompt":"x","retry":9}]}`, "失败重试次数"},
		{"bad-timeout", `{"name":"超时越界","steps":[{"id":"a","prompt":"x","timeout_seconds":99999}]}`, "超时"},
	}
	for _, tc := range cases {
		rec := reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(tc.body), "application/json")
		if rec.Code != 400 {
			t.Fatalf("%s 应返回 400，实际 %d %s", tc.name, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s 错误信息应包含 %q：%s", tc.name, tc.want, rec.Body.String())
		}
	}
	// 显式空 depends_on 是并行根节点；省略 depends_on 则兼容旧版顺序链。
	body := `{"name":"兼容与并行","steps":[{"id":"root","prompt":"p1","depends_on":[]},{"id":"second","prompt":"p2","depends_on":["root"]},{"prompt":"p3"}]}`
	rec := reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("合法 DAG 创建失败：%d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Workflow struct {
			MaxParallel int `json:"max_parallel"`
			Steps       []struct {
				ID        string   `json:"id"`
				DependsOn []string `json:"depends_on"`
			} `json:"steps"`
		} `json:"workflow"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Workflow.MaxParallel != 4 {
		t.Fatalf("max_parallel 默认应为 4：%+v", resp.Workflow)
	}
	if len(resp.Workflow.Steps) != 3 || resp.Workflow.Steps[2].ID != "step-3" || len(resp.Workflow.Steps[2].DependsOn) != 1 || resp.Workflow.Steps[2].DependsOn[0] != "second" {
		t.Fatalf("旧版省略 depends_on 应按前一步顺序补齐：%+v", resp.Workflow.Steps)
	}
}

func TestWorkflowConditionSafetyAndOutputJSON(t *testing.T) {
	env := map[string]any{
		"input":  "Hello 2026",
		"inputs": map[string]any{"count": float64(3), "topic": "周报"},
		"steps": map[string]any{
			"a": map[string]any{"status": "done", "output": "整理完成", "error": "", "attempts": float64(1)},
			"b": map[string]any{"status": "error", "output": "", "error": "模型失败", "attempts": float64(2)},
		},
	}
	checks := map[string]bool{
		`stepStatus("a") == "done"`:                 true,
		`stepDone("b")`:                             false,
		`stepOutput("a") contains "完成"`:             true,
		`hasPrefix(lower(input), "hello")`:          true,
		`length(input) == 10`:                       true,
		`inputs.topic == "周报" && inputs.count >= 3`: true,
		`match(stepError("b"), "失败")`:               true,
		`stepStatus("missing") == "done"`:           false,
	}
	for cond, want := range checks {
		got, err := evalWorkflowCondition(cond, env)
		if err != nil {
			t.Fatalf("表达式 %q 执行失败：%v", cond, err)
		}
		if got != want {
			t.Fatalf("表达式 %q 结果应为 %v，实际 %v", cond, want, got)
		}
	}
	for _, cond := range []string{`os.Getenv("HOME") == "x"`, `len(input) > 1`} {
		if _, err := evalWorkflowCondition(cond, env); err == nil {
			t.Fatalf("未白名单的调用应被沙箱拒绝：%s", cond)
		}
	}
	// 输出 JSON 提取：纯 JSON、代码围栏、前后带说明文字。
	for _, raw := range []string{
		`{"ok":true}`,
		"```json\n{\"ok\":true}\n```",
		"以下是结果：\n{\"ok\":true}\n请查收。",
	} {
		v, err := extractWorkflowJSON(raw)
		if err != nil {
			t.Fatalf("提取 JSON 失败 %q：%v", raw, err)
		}
		if err := validateWorkflowOutput(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`, nil, raw); err != nil {
			t.Fatalf("Schema 校验应通过 %q：%v", raw, err)
		}
		if m, ok := v.(map[string]any); !ok || m["ok"] != true {
			t.Fatalf("提取结果异常：%#v", v)
		}
	}
	if err := validateWorkflowOutput(`{"type":"object","required":["ok"]}`, nil, "纯文字，不是 JSON"); err == nil {
		t.Fatal("非 JSON 输出应校验失败")
	}
	if err := validateWorkflowOutput(`{"type":"object","properties":{"ok":{"type":"integer"}},"required":["ok"]}`, nil, `{"ok":"yes"}`); err == nil {
		t.Fatal("不满足 Schema 的输出应校验失败")
	}
}

func TestWorkflowDAGParallelConditionalRetryAndOutputSchema(t *testing.T) {
	var mu sync.Mutex
	mergePrompt := ""
	srv, mockState := newWorkflowMockServer(t, func(prompt string, attempt int, w http.ResponseWriter, r *http.Request) bool {
		content := ""
		delay := time.Duration(0)
		switch {
		case strings.Contains(prompt, "PLAN-STEP"):
			delay = 180 * time.Millisecond
			content = `{"ok":true,"decision":"yes"}`
		case strings.Contains(prompt, "PARALLEL-A"):
			delay = 180 * time.Millisecond
			content = "分支 A 完成"
		case strings.Contains(prompt, "PARALLEL-B"):
			delay = 180 * time.Millisecond
			content = "分支 B 完成"
		case strings.Contains(prompt, "RETRY-JSON"):
			if attempt == 1 {
				content = "第一次输出不是 JSON"
			} else {
				content = `{"ok":true}`
			}
		case strings.Contains(prompt, "BRANCH-TRUE"):
			content = "走真分支"
		case strings.Contains(prompt, "BRANCH-FALSE"):
			content = "不应执行"
		case strings.Contains(prompt, "TOPIC-BRANCH"):
			content = "主题输入有效"
		case strings.Contains(prompt, "MERGE-STEP"):
			mu.Lock()
			mergePrompt = prompt
			mu.Unlock()
			content = "合并完成"
		default:
			content = "未知步骤"
		}
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return true
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5},
		})
		return true
	})
	a, st, u, tok := workflowTestAPI(t, srv.URL)
	body := `{
		"name":"并行条件重试",
		"max_parallel":3,
		"input_schema":"{\"type\":\"object\",\"required\":[\"topic\"],\"properties\":{\"topic\":{\"type\":\"string\"}}}",
		"schedule":"none",
		"steps":[
			{"id":"plan","name":"计划","prompt":"PLAN-STEP 输入 {{input}}","depends_on":[],"output_schema":"{\"type\":\"object\",\"properties\":{\"ok\":{\"type\":\"boolean\"},\"decision\":{\"type\":\"string\"}},\"required\":[\"ok\",\"decision\"]}"},
			{"id":"branch-a","name":"并行 A","prompt":"PARALLEL-A","depends_on":[]},
			{"id":"branch-b","name":"并行 B","prompt":"PARALLEL-B","depends_on":[]},
			{"id":"retry","name":"重试步骤","prompt":"RETRY-JSON","depends_on":[],"retry":1,"output_schema":"{\"type\":\"object\",\"properties\":{\"ok\":{\"type\":\"boolean\"}},\"required\":[\"ok\"]}"},
			{"id":"true","name":"真分支","prompt":"BRANCH-TRUE","depends_on":["plan"],"when":"stepOutput(\"plan\") contains \"yes\""},
			{"id":"false","name":"假分支","prompt":"BRANCH-FALSE","depends_on":["plan"],"when":"stepOutput(\"plan\") contains \"no\""},
			{"id":"topic","name":"主题分支","prompt":"TOPIC-BRANCH","depends_on":["plan"],"when":"inputs.topic == \"AI\" && stepDone(\"plan\")"},
			{"id":"merge","name":"合并","prompt":"MERGE-STEP 真={{steps.true.output}}","depends_on":["true","false","topic"],"when":"stepDone(\"true\") || stepDone(\"false\") || stepDone(\"topic\")"}
		]
	}`
	// 输入 Schema 校验：非 JSON、缺字段都应在启动前返回 400。
	wfID := createWorkflowForTest(t, a, tok, body)
	for _, bad := range []string{"不是 JSON", "{}"} {
		rec := reqToken(a, http.MethodPost, "/api/workflows/"+strconv.FormatInt(wfID, 10)+"/run", tok, strings.NewReader(`{"input":`+strconv.Quote(bad)+`}`), "application/json")
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "输入 Schema") {
			t.Fatalf("非法输入 %q 应被输入 Schema 拒绝：%d %s", bad, rec.Code, rec.Body.String())
		}
	}
	runID := startWorkflowForTest(t, a, tok, wfID, `{"topic":"AI"}`)
	done := waitRun(t, a, st, u.ID, runID, "done")
	if done.Error != "" {
		t.Fatalf("工作流不应失败：%+v", done)
	}
	var results []WorkflowStepResult
	_ = json.Unmarshal([]byte(done.StepsJSON), &results)
	byID := map[string]WorkflowStepResult{}
	for _, r := range results {
		byID[r.ID] = r
	}
	for _, id := range []string{"plan", "branch-a", "branch-b", "retry", "true", "topic", "merge"} {
		if byID[id].Status != "done" {
			t.Fatalf("步骤 %s 应完成：%+v", id, byID[id])
		}
	}
	if byID["false"].Status != "skipped" || !strings.Contains(byID["false"].SkippedReason, "运行条件不满足") {
		t.Fatalf("假分支应被条件跳过：%+v", byID["false"])
	}
	if byID["retry"].Attempts != 2 || !strings.Contains(byID["retry"].Result, `"ok":true`) {
		t.Fatalf("重试步骤应尝试 2 次并成功：%+v", byID["retry"])
	}
	mockState.mu.Lock()
	maxActive := mockState.maxActive
	gotMergePrompt := mergePrompt
	mockState.mu.Unlock()
	if maxActive < 2 {
		t.Fatalf("并行步骤应同时调用模型，最大并发=%d", maxActive)
	}
	if !strings.Contains(gotMergePrompt, `"decision":"yes"`) || !strings.Contains(gotMergePrompt, "走真分支") {
		t.Fatalf("合并步骤提示词应带前序结果与模板变量：%s", gotMergePrompt)
	}
	if strings.Contains(gotMergePrompt, "不应执行") {
		t.Fatalf("被跳过的分支结果不应进入合并提示词：%s", gotMergePrompt)
	}
}

func TestWorkflowDAGFailureIsolationAndRecovery(t *testing.T) {
	srv, _ := newWorkflowMockServer(t, func(prompt string, attempt int, w http.ResponseWriter, r *http.Request) bool {
		switch {
		case strings.Contains(prompt, "FAIL-A"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(500)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "模拟步骤失败"}})
			return true
		case strings.Contains(prompt, "SLOW-B"):
			select {
			case <-time.After(150 * time.Millisecond):
			case <-r.Context().Done():
				return true
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "B 完成"}}}})
			return true
		case strings.Contains(prompt, "AFTER-B"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "B 下游完成"}}}})
			return true
		case strings.Contains(prompt, "RECOVER"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "已走恢复分支"}}}})
			return true
		}
		return false
	})
	a, st, u, tok := workflowTestAPI(t, srv.URL)
	body := `{
		"name":"失败隔离与恢复","max_parallel":2,"schedule":"none",
		"steps":[
			{"id":"a","name":"会失败","prompt":"FAIL-A","depends_on":[]},
			{"id":"b","name":"并行成功","prompt":"SLOW-B","depends_on":[]},
			{"id":"after-a","name":"失败下游","prompt":"AFTER-A","depends_on":["a"]},
			{"id":"after-b","name":"成功下游","prompt":"AFTER-B","depends_on":["b"]},
			{"id":"recover","name":"失败恢复","prompt":"RECOVER 错误={{steps.a.status}}","depends_on":["a"],"when":"stepStatus(\"a\") == \"error\""}
		]
	}`
	wfID := createWorkflowForTest(t, a, tok, body)
	runID := startWorkflowForTest(t, a, tok, wfID, "")
	done := waitRun(t, a, st, u.ID, runID, "error")
	if !strings.Contains(done.Error, "会失败") {
		t.Fatalf("运行错误应指出失败步骤：%+v", done)
	}
	var results []WorkflowStepResult
	_ = json.Unmarshal([]byte(done.StepsJSON), &results)
	byID := map[string]WorkflowStepResult{}
	for _, r := range results {
		byID[r.ID] = r
	}
	if byID["a"].Status != "error" || byID["b"].Status != "done" || byID["after-b"].Status != "done" {
		t.Fatalf("并行成功分支不应被失败步影响：%+v", byID)
	}
	if byID["after-a"].Status != "skipped" || !strings.Contains(byID["after-a"].SkippedReason, "未完成") {
		t.Fatalf("失败步下游应跳过并说明原因：%+v", byID["after-a"])
	}
	if byID["recover"].Status != "done" || !strings.Contains(byID["recover"].Result, "恢复") {
		t.Fatalf("显式条件应允许失败恢复分支执行：%+v", byID["recover"])
	}
}

func TestWorkflowDAGTimeoutAndCancel(t *testing.T) {
	cancelStarted := make(chan struct{}, 2)
	srv, _ := newWorkflowMockServer(t, func(prompt string, attempt int, w http.ResponseWriter, r *http.Request) bool {
		switch {
		case strings.Contains(prompt, "TIMEOUT-STEP"):
			// 等待任务超时取消上下文，避免测试清理时卡住。
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-r.Context().Done():
			}
			return true
		case strings.Contains(prompt, "CANCEL-A") || strings.Contains(prompt, "CANCEL-B"):
			select {
			case cancelStarted <- struct{}{}:
			default:
			}
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-r.Context().Done():
			}
			return true
		}
		return false
	})
	a, st, u, tok := workflowTestAPI(t, srv.URL)

	// 1) 步骤超时：复用任务时间预算，1 秒内停止并标记失败。
	body := `{"name":"超时验证","schedule":"none","steps":[{"id":"slow","name":"慢步骤","prompt":"TIMEOUT-STEP","timeout_seconds":1,"depends_on":[]}]}`
	wfID := createWorkflowForTest(t, a, tok, body)
	runID := startWorkflowForTest(t, a, tok, wfID, "")
	beg := time.Now()
	timedOut := waitRun(t, a, st, u.ID, runID, "error")
	if time.Since(beg) > 6*time.Second {
		t.Fatalf("1 秒超时步骤耗时过长：%s", time.Since(beg))
	}
	var results []WorkflowStepResult
	_ = json.Unmarshal([]byte(timedOut.StepsJSON), &results)
	if len(results) != 1 || results[0].Status != "error" || !strings.Contains(results[0].Error, "时间预算") {
		t.Fatalf("超时步骤应明确说明时间预算：%+v", results)
	}

	// 2) 并行运行取消：两个在途步骤都要取消，运行保持 cancelled，不被后台协程覆盖。
	body = `{"name":"并行取消","max_parallel":2,"schedule":"none","steps":[{"id":"a","name":"取消 A","prompt":"CANCEL-A","depends_on":[]},{"id":"b","name":"取消 B","prompt":"CANCEL-B","depends_on":[]}]}`
	wfID = createWorkflowForTest(t, a, tok, body)
	runID = startWorkflowForTest(t, a, tok, wfID, "")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(cancelStarted) >= 2 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	rec := reqToken(a, http.MethodPost, "/api/workflow-runs/"+strconv.FormatInt(runID, 10)+"/cancel", tok, strings.NewReader(`{}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("取消失败：%d %s", rec.Code, rec.Body.String())
	}
	time.Sleep(300 * time.Millisecond)
	got, err := st.GetWorkflowRun(u.ID, runID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "cancelled" {
		t.Fatalf("取消后状态应保持 cancelled：%+v", got)
	}
	var cancelResults []WorkflowStepResult
	_ = json.Unmarshal([]byte(got.StepsJSON), &cancelResults)
	for _, r := range cancelResults {
		if r.Status != "cancelled" {
			t.Fatalf("在途步骤应全部标记 cancelled：%+v", cancelResults)
		}
	}
}

func TestWorkflowDAGApprovalWaitsForActiveBranches(t *testing.T) {
	srv, _ := newWorkflowMockServer(t, func(prompt string, attempt int, w http.ResponseWriter, r *http.Request) bool {
		if strings.Contains(prompt, "FAST") {
			select {
			case <-time.After(120 * time.Millisecond):
			case <-r.Context().Done():
				return true
			}
		}
		if strings.Contains(prompt, "GATE") {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "完成 " + prompt[:min(20, len(prompt))]}}}})
		return true
	})
	a, st, u, tok := workflowTestAPI(t, srv.URL)
	body := `{"name":"审批与并行","max_parallel":2,"schedule":"none","steps":[
		{"id":"fast","name":"快速分支","prompt":"FAST-STEP","depends_on":[]},
		{"id":"gate","name":"确认步骤","prompt":"GATE-STEP","depends_on":[],"approval_before":true},
		{"id":"after","name":"确认之后","prompt":"AFTER-GATE","depends_on":["gate"]}
	]}`
	wfID := createWorkflowForTest(t, a, tok, body)
	runID := startWorkflowForTest(t, a, tok, wfID, "")
	waiting := waitRun(t, a, st, u.ID, runID, "waiting")
	if waiting.WaitingStep != 1 {
		t.Fatalf("应等待第 2 步确认：%+v", waiting)
	}
	var results []WorkflowStepResult
	_ = json.Unmarshal([]byte(waiting.StepsJSON), &results)
	if results[0].Status != "done" {
		t.Fatalf("等待确认期间独立分支应已完成：%+v", results)
	}
	if results[1].Status != "pending" || results[2].Status != "pending" {
		t.Fatalf("确认步骤和下游应保持待执行：%+v", results)
	}
	rec := reqToken(a, http.MethodPost, "/api/workflow-runs/"+strconv.FormatInt(runID, 10)+"/approve", tok, strings.NewReader(`{}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("确认失败：%d %s", rec.Code, rec.Body.String())
	}
	done := waitRun(t, a, st, u.ID, runID, "done")
	results = nil
	_ = json.Unmarshal([]byte(done.StepsJSON), &results)
	for _, r := range results {
		if r.Status != "done" {
			t.Fatalf("确认后全部步骤应完成：%+v", results)
		}
	}
}
