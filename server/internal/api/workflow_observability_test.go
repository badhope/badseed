package api

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"badseed.local/internal/store"
)

type workflowDetailResp struct {
	Run struct {
		ID             int64                `json:"id"`
		Status         string               `json:"status"`
		TriggerSource  string               `json:"trigger_source"`
		TriggerLabel   string               `json:"trigger_label"`
		RetryOf        int64                `json:"retry_of"`
		CostMicro      int64                `json:"cost_micro"`
		PromptTokens   int                  `json:"prompt_tokens"`
		CompletionToks int                  `json:"completion_tokens"`
		Steps          []WorkflowStepResult `json:"steps"`
	} `json:"run"`
}

func getWorkflowRunDetail(t *testing.T, a *API, tok string, id int64) workflowDetailResp {
	t.Helper()
	rec := reqToken(a, http.MethodGet, "/api/workflow-runs/"+strconv.FormatInt(id, 10), tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("读取运行详情失败：%d %s", rec.Code, rec.Body.String())
	}
	var out workflowDetailResp
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("解析运行详情失败：%v body=%s", err, rec.Body.String())
	}
	return out
}

func TestWorkflowStepLogsCostAndRunAggregates(t *testing.T) {
	srv, _ := newWorkflowMockServer(t, nil)
	a, st, u, tok := workflowTestAPI(t, srv.URL)
	ums, err := st.ListUserModels(u.ID)
	if err != nil || len(ums) == 0 {
		t.Fatalf("测试模型未创建：%v", err)
	}
	if err := st.SetPrice(ums[0].ID, 1000); err != nil {
		t.Fatal(err)
	}
	wfID := createWorkflowForTest(t, a, tok, `{"name":"观测测试","schedule":"none","steps":[{"id":"a","name":"第一步","prompt":"任务一"},{"id":"b","name":"第二步","prompt":"任务二","depends_on":["a"]}]}`)
	runID := startWorkflowForTest(t, a, tok, wfID, "观测输入")
	waitRun(t, a, st, u.ID, runID, "done")

	detail := getWorkflowRunDetail(t, a, tok, runID)
	if len(detail.Run.Steps) != 2 {
		t.Fatalf("步骤数不对：%+v", detail.Run.Steps)
	}
	for i, step := range detail.Run.Steps {
		if step.Status != "done" || step.Model == "" || step.SessionID == "" || step.TaskID == "" {
			t.Fatalf("第 %d 步缺少模型/会话/任务观测字段：%+v", i+1, step)
		}
		if step.PromptTokens != 6 || step.CompletionTokens != 4 {
			t.Fatalf("第 %d 步 Token 汇总错误：%+v", i+1, step)
		}
		if step.DurationMs <= 0 || step.StartedAt == 0 || step.FinishedAt == 0 {
			t.Fatalf("第 %d 步缺少耗时或起止时间：%+v", i+1, step)
		}
	}
	// 两个步骤各 6 prompt + 4 completion；测试模型是用户自带模型，平台费用为 0。
	if detail.Run.PromptTokens != 12 || detail.Run.CompletionToks != 8 || detail.Run.CostMicro != 0 {
		t.Fatalf("运行级 Token/费用汇总错误：%+v", detail.Run)
	}
	// 平台费用聚合：只统计未复用的实际执行步骤。
	feeRun := store.WorkflowRun{StepsJSON: `[{"index":0,"status":"done","prompt_tokens":6,"completion_tokens":4,"cost_micro":120},{"index":1,"status":"done","prompt_tokens":99,"completion_tokens":88,"cost_micro":999,"reused":true}]`}
	feeMap := workflowRunMap(feeRun)
	if feeMap["cost_micro"] != int64(120) || feeMap["prompt_tokens"] != 6 || feeMap["completion_tokens"] != 4 {
		t.Fatalf("运行费用汇总应排除复用步骤：%+v", feeMap)
	}
	if err := st.AddUsageLog(store.UsageLog{UserID: u.ID, SessionID: "sess-fee", ModelID: "x", PromptTokens: 7, CompletionTokens: 3, CostMicro: 55}); err != nil {
		t.Fatal(err)
	}
	if pt, ct, cost, err := st.SessionUsage(u.ID, "sess-fee"); err != nil || pt != 7 || ct != 3 || cost != 55 {
		t.Fatalf("按会话汇总费用异常：pt=%d ct=%d cost=%d err=%v", pt, ct, cost, err)
	}

	rec := reqToken(a, http.MethodGet, "/api/workflow-runs/"+strconv.FormatInt(runID, 10)+"/logs", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("读取步骤日志失败：%d %s", rec.Code, rec.Body.String())
	}
	var logResp struct {
		Logs []store.WorkflowStepLog `json:"logs"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &logResp)
	if len(logResp.Logs) != 2 {
		t.Fatalf("应有两个步骤的独立日志，实际 %d：%s", len(logResp.Logs), rec.Body.String())
	}
	for _, lg := range logResp.Logs {
		if lg.Attempt != 1 || lg.Status != "done" || lg.TaskID == "" || lg.SessionID == "" || lg.Model == "" {
			t.Fatalf("步骤日志字段不完整：%+v", lg)
		}
		if lg.PromptTokens != 6 || lg.CompletionTokens != 4 {
			t.Fatalf("步骤日志 Token 错误：%+v", lg)
		}
		if lg.StartedAt == 0 || lg.FinishedAt == 0 || lg.DurationMs <= 0 {
			t.Fatalf("步骤日志起止时间/耗时错误：%+v", lg)
		}
	}
	if logResp.Logs[0].StepID != "a" || logResp.Logs[1].StepID != "b" || logResp.Logs[1].StepIndex != 1 {
		t.Fatalf("步骤日志顺序/归属错误：%+v", logResp.Logs)
	}

	// 旧运行没有步骤日志表记录时，接口按步骤结果合成兼容日志。
	oldRun := store.WorkflowRun{ID: 99, WorkflowID: wfID, StepsJSON: `[{"index":0,"id":"a","status":"error","attempts":2,"error":"失败","started_at":10,"finished_at":15,"prompt_tokens":3,"completion_tokens":4,"cost_micro":7}]`}
	synth := synthesizeWorkflowStepLogs(oldRun)
	if len(synth) != 1 || synth[0].Attempt != 2 || synth[0].Status != "error" || synth[0].DurationMs != 5000 || synth[0].CostMicro != 7 {
		t.Fatalf("旧运行步骤日志合成异常：%+v", synth)
	}
}

func TestWorkflowRetryFromFailedStepReusesCompletedBranches(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	srv, mock := newWorkflowMockServer(t, func(prompt string, attempt int, w http.ResponseWriter, r *http.Request) bool {
		mu.Lock()
		taskPart := prompt
		if idx := strings.LastIndex(prompt, "## 本步任务\n"); idx >= 0 {
			taskPart = prompt[idx+len("## 本步任务\n"):]
		}
		for _, marker := range []string{"ONLY_A", "ONLY_B", "ONLY_C", "ONLY_D", "ONLY_E", "ONLY_B_CHANGED"} {
			if strings.HasPrefix(taskPart, marker) {
				counts[marker]++
				if marker == "ONLY_B" {
					content := `{"ok": true}`
					if counts[marker] == 1 {
						content = "不是 JSON，触发输出 Schema 校验失败"
					}
					mu.Unlock()
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{
						"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
						"usage":   map[string]any{"prompt_tokens": 6, "completion_tokens": 4},
					})
					return true
				}
				break
			}
		}
		mu.Unlock()
		return false
	})
	a, st, u, tok := workflowTestAPI(t, srv.URL)
	ums, _ := st.ListUserModels(u.ID)
	_ = st.SetPrice(ums[0].ID, 1000)

	body := `{"name":"失败分支重跑","schedule":"none","max_parallel":4,"steps":[
		{"id":"a","name":"A 分支","prompt":"ONLY_A","depends_on":[]},
		{"id":"b","name":"B 失败分支","prompt":"ONLY_B","depends_on":[],"output_schema":"{\"type\":\"object\",\"properties\":{\"ok\":{\"type\":\"boolean\"}},\"required\":[\"ok\"]}"},
		{"id":"c","name":"C 完成分支","prompt":"ONLY_C","depends_on":[]},
		{"id":"d","name":"D 下游","prompt":"ONLY_D","depends_on":["b"]},
		{"id":"e","name":"E 下游","prompt":"ONLY_E","depends_on":["c"]}
	]}`
	wfID := createWorkflowForTest(t, a, tok, body)
	origID := startWorkflowForTest(t, a, tok, wfID, "重跑输入")
	waitRun(t, a, st, u.ID, origID, "error")
	orig := getWorkflowRunDetail(t, a, tok, origID)
	statuses := map[string]WorkflowStepResult{}
	for _, step := range orig.Run.Steps {
		statuses[step.ID] = step
	}
	if statuses["a"].Status != "done" || statuses["c"].Status != "done" || statuses["e"].Status != "done" {
		t.Fatalf("首轮独立分支应完成：%+v", orig.Run.Steps)
	}
	if statuses["b"].Status != "error" || statuses["d"].Status != "skipped" {
		t.Fatalf("首轮失败与下游跳过状态异常：%+v", orig.Run.Steps)
	}
	if orig.Run.PromptTokens != 24 || orig.Run.CompletionToks != 16 {
		t.Fatalf("首轮应执行 A/B/C/E 四步并记录 Token：%+v", orig.Run)
	}
	mu.Lock()
	firstCounts := map[string]int{}
	for k, v := range counts {
		firstCounts[k] = v
	}
	mu.Unlock()
	if firstCounts["ONLY_A"] != 1 || firstCounts["ONLY_B"] != 1 || firstCounts["ONLY_C"] != 1 || firstCounts["ONLY_D"] != 0 || firstCounts["ONLY_E"] != 1 {
		t.Fatalf("首轮执行次数异常：%+v", firstCounts)
	}

	// 创建后编辑工作流（修改 B 的提示词）：重跑应使用运行快照，仍只重跑原失败分支与其下游。
	changed := strings.Replace(body, "ONLY_B", "ONLY_B_CHANGED", 1)
	changed = strings.Replace(changed, "失败分支重跑", "失败分支重跑（已编辑）", 1)
	rec := reqToken(a, http.MethodPut, "/api/workflows/"+strconv.FormatInt(wfID, 10), tok, strings.NewReader(changed), "application/json")
	if rec.Code != 200 {
		t.Fatalf("编辑工作流失败：%d %s", rec.Code, rec.Body.String())
	}

	rec = reqToken(a, http.MethodPost, "/api/workflow-runs/"+strconv.FormatInt(origID, 10)+"/retry", tok, strings.NewReader(`{}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("重跑失败分支失败：%d %s", rec.Code, rec.Body.String())
	}
	var retried workflowDetailResp
	_ = json.Unmarshal(rec.Body.Bytes(), &retried)
	newID := retried.Run.ID
	if newID == 0 || newID == origID || retried.Run.RetryOf != origID || retried.Run.TriggerSource != "retry" || !strings.Contains(retried.Run.TriggerLabel, "原运行") {
		t.Fatalf("重跑运行关联字段异常：%s", rec.Body.String())
	}
	waitRun(t, a, st, u.ID, newID, "done")
	fresh := getWorkflowRunDetail(t, a, tok, newID)
	byID := map[string]WorkflowStepResult{}
	for _, step := range fresh.Run.Steps {
		byID[step.ID] = step
	}
	for _, id := range []string{"a", "c", "e"} {
		if byID[id].Status != "done" || !byID[id].Reused {
			t.Fatalf("已完成的 %s 步骤应沿用上次结果：%+v", id, byID[id])
		}
	}
	for _, id := range []string{"b", "d"} {
		if byID[id].Status != "done" || byID[id].Reused {
			t.Fatalf("失败分支 %s 应实际重跑并成功：%+v", id, byID[id])
		}
	}
	if !strings.Contains(byID["b"].Result, `"ok": true`) && !strings.Contains(byID["b"].Result, `"ok":true`) {
		t.Fatalf("重跑后的 B 结果应通过 Schema：%s", byID["b"].Result)
	}
	// 重跑只执行 B/D 两步，复用步骤的旧 Token/费用不计入新运行。
	if fresh.Run.PromptTokens != 12 || fresh.Run.CompletionToks != 8 {
		t.Fatalf("重跑 Token 应只统计实际执行的 B/D：%+v", fresh.Run)
	}
	mu.Lock()
	afterCounts := map[string]int{}
	for k, v := range counts {
		afterCounts[k] = v
	}
	mu.Unlock()
	if afterCounts["ONLY_A"] != 1 || afterCounts["ONLY_C"] != 1 || afterCounts["ONLY_E"] != 1 || afterCounts["ONLY_B"] != 2 || afterCounts["ONLY_D"] != 1 || afterCounts["ONLY_B_CHANGED"] != 0 {
		t.Fatalf("重跑不应执行已完成分支或使用编辑后的步骤：%+v", afterCounts)
	}

	// 步骤日志：原运行保留 A/B/C/E 尝试日志 + D 跳过日志；新运行只有 B/D 的尝试日志。
	logsOf := func(runID int64) []store.WorkflowStepLog {
		rec := reqToken(a, http.MethodGet, "/api/workflow-runs/"+strconv.FormatInt(runID, 10)+"/logs", tok, nil, "")
		if rec.Code != 200 {
			t.Fatalf("读取日志失败：%d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Logs []store.WorkflowStepLog `json:"logs"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.Logs
	}
	origLogs := logsOf(origID)
	if len(origLogs) != 5 {
		t.Fatalf("原运行应有 5 条步骤日志（4 次尝试 + 1 次跳过），实际 %d：%+v", len(origLogs), origLogs)
	}
	newLogs := logsOf(newID)
	if len(newLogs) != 2 {
		t.Fatalf("重跑运行应只有 B/D 两条尝试日志，实际 %d：%+v", len(newLogs), newLogs)
	}
	for _, lg := range newLogs {
		if lg.StepID != "b" && lg.StepID != "d" {
			t.Fatalf("重跑运行不应为复用步骤写新尝试日志：%+v", lg)
		}
		if lg.Status != "done" || lg.Attempt != 1 || lg.PromptTokens != 6 || lg.CompletionTokens != 4 {
			t.Fatalf("重跑步骤日志异常：%+v", lg)
		}
	}

	// 已完成的运行不允许再次重跑。
	rec = reqToken(a, http.MethodPost, "/api/workflow-runs/"+strconv.FormatInt(newID, 10)+"/retry", tok, strings.NewReader(`{}`), "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "只有失败或已停止") {
		t.Fatalf("已完成运行不应允许重跑：%d %s", rec.Code, rec.Body.String())
	}
	_ = mock
}

func TestWorkflowRunHistoryFilterAndCSVExport(t *testing.T) {
	srv, _ := newWorkflowMockServer(t, nil)
	a, st, u, tok := workflowTestAPI(t, srv.URL)
	rec := reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(`{"name":"历史筛选主流程","webhook_enabled":true,"steps":[{"id":"a","prompt":"执行"}]}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建工作流失败：%d %s", rec.Code, rec.Body.String())
	}
	wf := decodeWorkflowTriggerResp(t, rec.Body.Bytes())
	otherID := createWorkflowForTest(t, a, tok, `{"name":"另一个流程","schedule":"none","steps":[{"id":"a","prompt":"执行"}]}`)

	manualID := startWorkflowForTest(t, a, tok, wf.Workflow.ID, "手动输入")
	waitRun(t, a, st, u.ID, manualID, "done")
	hookRec := postWorkflowWebhook(a, wf.Workflow.WebhookToken, wf.Workflow.WebhookSecret, time.Now().Unix(), `{"event":"来自 Webhook"}`, "history-delivery-1")
	if hookRec.Code != 200 {
		t.Fatalf("Webhook 触发失败：%d %s", hookRec.Code, hookRec.Body.String())
	}
	var hookRun struct {
		RunID int64 `json:"run_id"`
	}
	_ = json.Unmarshal(hookRec.Body.Bytes(), &hookRun)
	waitRun(t, a, st, u.ID, hookRun.RunID, "done")
	otherRunID := startWorkflowForTest(t, a, tok, otherID, "另一个输入")
	waitRun(t, a, st, u.ID, otherRunID, "done")

	listRuns := func(query string) []map[string]any {
		rec := reqToken(a, http.MethodGet, "/api/workflow-runs?"+query, tok, nil, "")
		if rec.Code != 200 {
			t.Fatalf("筛选运行历史失败：%d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Runs  []map[string]any `json:"runs"`
			Count int              `json:"count"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if out.Count != len(out.Runs) {
			t.Fatalf("count 与 runs 数量不一致：%s", rec.Body.String())
		}
		return out.Runs
	}
	if got := listRuns("trigger_source=webhook"); len(got) != 1 || got[0]["trigger_source"] != "webhook" || int64(got[0]["id"].(float64)) != hookRun.RunID {
		t.Fatalf("按触发来源筛选异常：%+v", got)
	}
	if got := listRuns("status=done&q=" + "另一个"); len(got) != 1 || got[0]["workflow_name"] != "另一个流程" {
		t.Fatalf("按状态+关键词筛选异常：%+v", got)
	}
	if got := listRuns(fmt.Sprintf("workflow_id=%d&trigger_source=manual", wf.Workflow.ID)); len(got) != 1 || int64(got[0]["id"].(float64)) != manualID {
		t.Fatalf("按流程+来源筛选异常：%+v", got)
	}
	if got := listRuns("q=外部回调"); len(got) != 1 || int64(got[0]["id"].(float64)) != hookRun.RunID {
		t.Fatalf("关键词应可匹配触发说明：%+v", got)
	}
	if got := listRuns("from=" + strconv.FormatInt(time.Now().Unix()+3600, 10)); len(got) != 0 {
		t.Fatalf("未来起始时间应无结果：%+v", got)
	}

	csvRec := reqToken(a, http.MethodGet, "/api/workflow-runs?trigger_source=manual&format=csv", tok, nil, "")
	if csvRec.Code != 200 {
		t.Fatalf("导出 CSV 失败：%d %s", csvRec.Code, csvRec.Body.String())
	}
	if ct := csvRec.Header().Get("Content-Type"); !strings.Contains(ct, "text/csv") {
		t.Fatalf("CSV Content-Type 异常：%q", ct)
	}
	if cd := csvRec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".csv") {
		t.Fatalf("CSV Content-Disposition 异常：%q", cd)
	}
	data := csvRec.Body.Bytes()
	if len(data) < 3 || data[0] != 0xEF || data[1] != 0xBB || data[2] != 0xBF {
		t.Fatalf("CSV 应带 UTF-8 BOM")
	}
	rows, err := csv.NewReader(strings.NewReader(string(data[3:]))).ReadAll()
	if err != nil {
		t.Fatalf("CSV 无法解析：%v", err)
	}
	if len(rows) != 3 || rows[0][0] != "运行ID" || !strings.Contains(strings.Join(rows[0], ","), "费用(元)") {
		t.Fatalf("CSV 表头/过滤行数异常：%+v", rows)
	}
	for _, row := range rows[1:] {
		if row[3] != "手动运行" {
			t.Fatalf("CSV 应按筛选条件只导出 manual：%+v", row)
		}
	}
	if !strings.Contains(csvRec.Body.String(), "历史筛选主流程") || !strings.Contains(csvRec.Body.String(), "另一个流程") {
		t.Fatalf("CSV 缺少工作流名称：%s", csvRec.Body.String())
	}
}
