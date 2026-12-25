package api

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/store"
)

// workflowRunSnapshot keeps the workflow definition used when a run starts, so editing the workflow
// later cannot change a waiting run or a retry of a failed branch.
type workflowRunSnapshot struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Steps       []WorkflowStep `json:"steps"`
	MaxParallel int            `json:"max_parallel"`
}

func workflowSnapshotJSON(wf store.Workflow) string {
	steps, err := parseWorkflowSteps(wf.StepsJSON)
	if err != nil || len(steps) == 0 {
		return ""
	}
	b, err := json.Marshal(workflowRunSnapshot{Name: wf.Name, Description: wf.Description, Steps: steps, MaxParallel: wf.MaxParallel})
	if err != nil {
		return ""
	}
	return string(b)
}

func workflowWithRunSnapshot(wf store.Workflow, run store.WorkflowRun) store.Workflow {
	raw := strings.TrimSpace(run.WorkflowSnapshot)
	if raw == "" {
		return wf
	}
	var snap workflowRunSnapshot
	if json.Unmarshal([]byte(raw), &snap) != nil || len(snap.Steps) == 0 {
		return wf
	}
	if snap.Name != "" {
		wf.Name = snap.Name
	}
	wf.Description = snap.Description
	wf.MaxParallel = snap.MaxParallel
	if b, err := json.Marshal(snap.Steps); err == nil {
		wf.StepsJSON = string(b)
	}
	return wf
}

// workflowTaskEventUsage reads the final token usage event written by the agent task; this also
// covers BYOK models where no platform usage_logs row exists.
func workflowTaskEventUsage(task store.AgentTask) (promptTokens, completionTokens int) {
	for i := len(task.Events) - 1; i >= 0; i-- {
		ev := task.Events[i]
		if ev.Type != "usage" || ev.Status != "done" {
			continue
		}
		var stats struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		}
		if json.Unmarshal([]byte(ev.Output), &stats) == nil {
			return stats.PromptTokens, stats.CompletionTokens
		}
	}
	return 0, 0
}

func (a *API) recordWorkflowLog(userID, workflowID, runID int64, idx int, st WorkflowStep, attempt int, status, model string, promptTokens, completionTokens int, costMicro, startedAt, finishedAt, durationMs int64, errText, reason string) {
	_, _ = a.st.AddWorkflowStepLog(store.WorkflowStepLog{
		RunID: runID, WorkflowID: workflowID, UserID: userID, StepIndex: idx, StepID: st.ID, Attempt: attempt,
		Status: status, Model: model, PromptTokens: promptTokens, CompletionTokens: completionTokens, CostMicro: costMicro,
		StartedAt: startedAt, FinishedAt: finishedAt, DurationMs: durationMs, Error: errText, Reason: reason,
	})
}

func (a *API) handleWorkflowRunLogs(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "运行编号不正确")
		return
	}
	run, err := a.st.GetWorkflowRun(u.ID, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "运行记录不存在")
		return
	}
	logs, err := a.st.ListWorkflowStepLogs(u.ID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取步骤日志失败")
		return
	}
	if len(logs) == 0 {
		logs = synthesizeWorkflowStepLogs(run)
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

// synthesizeWorkflowStepLogs keeps step logs usable for runs created before workflow_step_logs existed.
func synthesizeWorkflowStepLogs(run store.WorkflowRun) []store.WorkflowStepLog {
	steps := []WorkflowStepResult{}
	_ = json.Unmarshal([]byte(run.StepsJSON), &steps)
	out := []store.WorkflowStepLog{}
	for _, st := range steps {
		switch st.Status {
		case "done", "error", "cancelled", "skipped":
		default:
			continue
		}
		attempt := st.Attempts
		if st.Status == "skipped" {
			attempt = 0
		} else if attempt <= 0 {
			attempt = 1
		}
		durationMs := st.DurationMs
		if durationMs == 0 && st.StartedAt > 0 && st.FinishedAt > 0 {
			durationMs = (st.FinishedAt - st.StartedAt) * 1000
		}
		out = append(out, store.WorkflowStepLog{
			RunID: run.ID, WorkflowID: run.WorkflowID, StepIndex: st.Index, StepID: st.ID, Attempt: attempt, Status: st.Status,
			TaskID: st.TaskID, SessionID: st.SessionID, Model: st.Model, PromptTokens: st.PromptTokens, CompletionTokens: st.CompletionTokens,
			CostMicro: st.CostMicro, StartedAt: st.StartedAt, FinishedAt: st.FinishedAt, DurationMs: durationMs,
			Error: st.Error, Reason: st.SkippedReason, CreatedAt: st.FinishedAt,
		})
	}
	return out
}

// handleWorkflowRunRetry starts a new run from a failed/cancelled run, reusing completed steps and
// only executing failed/cancelled/skipped/pending steps (including downstream steps blocked by them).
func (a *API) handleWorkflowRunRetry(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "运行编号不正确")
		return
	}
	orig, err := a.st.GetWorkflowRun(u.ID, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "运行记录不存在")
		return
	}
	if orig.Status != "error" && orig.Status != "cancelled" {
		writeErr(w, http.StatusBadRequest, "只有失败或已停止的运行可以从失败步骤重跑")
		return
	}
	wf, err := a.st.GetWorkflow(u.ID, orig.WorkflowID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "工作流已被删除")
		return
	}
	retryWf := workflowWithRunSnapshot(wf, orig)
	steps, err := parseWorkflowSteps(retryWf.StepsJSON)
	if err != nil || len(steps) == 0 {
		writeErr(w, http.StatusBadRequest, "工作流步骤损坏，无法重跑")
		return
	}
	oldResults := parseWorkflowResults(orig.StepsJSON, steps)
	next := make([]WorkflowStepResult, len(steps))
	hasWork := false
	for i, st := range steps {
		next[i] = WorkflowStepResult{Index: i, ID: st.ID, Name: st.Name, Prompt: st.Prompt, Status: "pending"}
		if oldResults[i].Status == "done" {
			reused := oldResults[i]
			reused.Index, reused.ID, reused.Name, reused.Prompt = i, st.ID, st.Name, st.Prompt
			reused.Status = "done"
			reused.Error = ""
			reused.SkippedReason = ""
			reused.Reused = true
			next[i] = reused
		} else {
			hasWork = true
		}
	}
	if !hasWork {
		writeErr(w, http.StatusBadRequest, "上次运行没有可重跑的失败或未完成步骤")
		return
	}

	workflowTriggerMu.Lock()
	if a.workflowHasActiveRun(u.ID, wf.ID) {
		workflowTriggerMu.Unlock()
		writeErr(w, http.StatusConflict, "这个工作流已有运行中的实例，请等待它结束或先停止")
		return
	}
	sess, serr := a.sessionFor(u, "")
	if serr != nil {
		workflowTriggerMu.Unlock()
		writeErr(w, http.StatusInternalServerError, "会话创建失败")
		return
	}
	_ = a.st.RenameSession(u.ID, sess.ID, truncRunes("工作流重跑 · "+retryWf.Name, 28))
	label := fmt.Sprintf("原运行 #%d", orig.ID)
	run, cerr := a.st.CreateWorkflowRun(u.ID, wf.ID, orig.Input, sess.ID, "retry", label, orig.ID, workflowSnapshotJSON(retryWf))
	if cerr != nil {
		workflowTriggerMu.Unlock()
		writeErr(w, http.StatusInternalServerError, "创建重跑记录失败")
		return
	}
	_ = a.st.UpdateWorkflowRun(run.ID, "queued", 0, -1, marshalWorkflowResults(next), "", 0, 0)
	if full, gerr := a.st.GetWorkflowRun(u.ID, run.ID); gerr == nil {
		run = full
	}
	run.WorkflowName = retryWf.Name
	workflowTriggerMu.Unlock()

	go a.executeWorkflowDAG(u, retryWf, run.ID)
	writeJSON(w, http.StatusOK, map[string]any{"run": workflowRunMap(run)})
}

func formatWorkflowCSVTime(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).Format("2006-01-02 15:04:05")
}

func writeWorkflowRunsCSV(w http.ResponseWriter, runs []store.WorkflowRun) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"badseed-workflow-runs-%s.csv\"", time.Now().Format("20060102-150405")))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF}) // BOM，方便 Excel 正确识别中文
	cw := csv.NewWriter(w)
	defer cw.Flush()
	_ = cw.Write([]string{"运行ID", "工作流", "状态", "触发方式", "触发说明", "重跑自", "启动输入", "创建时间", "开始时间", "结束时间", "用时毫秒", "完成步数", "总步数", "PromptTokens", "CompletionTokens", "费用(元)", "错误"})
	for _, r := range runs {
		steps := []WorkflowStepResult{}
		_ = json.Unmarshal([]byte(r.StepsJSON), &steps)
		done, promptTokens, completionTokens := 0, 0, 0
		var costMicro int64
		for _, st := range steps {
			if st.Status == "done" {
				done++
			}
			if st.Reused {
				continue
			}
			promptTokens += st.PromptTokens
			completionTokens += st.CompletionTokens
			costMicro += st.CostMicro
		}
		durationMs := int64(0)
		if r.StartedAt > 0 && r.FinishedAt > 0 {
			durationMs = (r.FinishedAt - r.StartedAt) * 1000
		}
		retryOf := ""
		if r.RetryOf > 0 {
			retryOf = strconv.FormatInt(r.RetryOf, 10)
		}
		trigger := TRIGGER_TEXT_FOR_CSV[r.TriggerSource]
		if trigger == "" {
			trigger = r.TriggerSource
		}
		_ = cw.Write([]string{
			strconv.FormatInt(r.ID, 10), r.WorkflowName, r.Status, trigger, r.TriggerLabel, retryOf, r.Input,
			formatWorkflowCSVTime(r.CreatedAt), formatWorkflowCSVTime(r.StartedAt), formatWorkflowCSVTime(r.FinishedAt),
			strconv.FormatInt(durationMs, 10), strconv.Itoa(done), strconv.Itoa(len(steps)),
			strconv.Itoa(promptTokens), strconv.Itoa(completionTokens), fmt.Sprintf("%.6f", float64(costMicro)/1e6), r.Error,
		})
	}
}

var TRIGGER_TEXT_FOR_CSV = map[string]string{
	"manual": "手动运行", "schedule": "定时触发", "webhook": "Webhook 入站",
	"watch": "订阅 / 监控", "task": "任务完成", "retry": "失败重跑",
}

func (a *API) handleWorkflowRunsList(w http.ResponseWriter, r *http.Request, u store.User) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	if format == "" {
		format = strings.ToLower(strings.TrimSpace(q.Get("export")))
	}
	csvExport := format == "csv"
	if limit <= 0 {
		if csvExport {
			limit = 5000
		} else {
			limit = 50
		}
	}
	if limit > 5000 {
		limit = 5000
	}
	wfID, _ := strconv.ParseInt(q.Get("workflow_id"), 10, 64)
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	runs, err := a.st.ListWorkflowRunsFiltered(u.ID, store.WorkflowRunFilter{
		WorkflowID: wfID, Status: strings.TrimSpace(q.Get("status")), TriggerSource: strings.TrimSpace(q.Get("trigger_source")),
		Query: strings.TrimSpace(q.Get("q")), From: from, To: to, Limit: limit,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取运行记录失败")
		return
	}
	if csvExport {
		writeWorkflowRunsCSV(w, runs)
		return
	}
	out := make([]map[string]any, 0, len(runs))
	for _, run := range runs {
		out = append(out, workflowRunMap(run))
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": out, "count": len(out)})
}
