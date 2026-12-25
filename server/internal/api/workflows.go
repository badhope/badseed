package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"badseed.local/internal/store"
)

// 轻量工作流：每一步都是一个工作区智能体任务（复用现有工具、MCP、配额与任务中心），
// 顺序执行并把上一步结果作为下一步上下文；需要在某步前人工确认时停在 waiting，确认后接着跑。

type WorkflowStep struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Prompt            string   `json:"prompt"`
	DependsOn         []string `json:"depends_on"`
	When              string   `json:"when,omitempty"`
	ApprovalBefore    bool     `json:"approval_before,omitempty"`
	PlanOnly          bool     `json:"plan_only,omitempty"`
	Retry             int      `json:"retry,omitempty"`
	RetryDelaySeconds int      `json:"retry_delay_seconds,omitempty"`
	TimeoutSeconds    int      `json:"timeout_seconds,omitempty"`
	OutputSchema      string   `json:"output_schema,omitempty"`
}

type WorkflowStepResult struct {
	Index            int    `json:"index"`
	ID               string `json:"id"`
	Name             string `json:"name"`
	Prompt           string `json:"prompt"`
	Status           string `json:"status"` // pending | approved | running | done | error | cancelled | skipped
	Result           string `json:"result,omitempty"`
	Error            string `json:"error,omitempty"`
	TaskID           string `json:"task_id,omitempty"`
	SessionID        string `json:"session_id,omitempty"`
	Attempts         int    `json:"attempts,omitempty"`
	SkippedReason    string `json:"skipped_reason,omitempty"`
	StartedAt        int64  `json:"started_at,omitempty"`
	FinishedAt       int64  `json:"finished_at,omitempty"`
	DurationMs       int64  `json:"duration_ms,omitempty"`
	Model            string `json:"model,omitempty"`
	PromptTokens     int    `json:"prompt_tokens,omitempty"`
	CompletionTokens int    `json:"completion_tokens,omitempty"`
	CostMicro        int64  `json:"cost_micro,omitempty"`
	Reused           bool   `json:"reused,omitempty"`
}

type workflowInput struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Steps       []WorkflowStep `json:"steps"`
	Schedule    string         `json:"schedule"`
	Hour        int            `json:"hour"`
	Minute      int            `json:"minute"`
	Enabled     *bool          `json:"enabled,omitempty"`
	InputSchema string         `json:"input_schema"`
	MaxParallel int            `json:"max_parallel"`
	Timezone    string         `json:"timezone"`
	// Trigger configuration. TriggerWatchIDs lists RSS/page watches owned by the caller.
	WebhookEnabled    bool    `json:"webhook_enabled"`
	TriggerWatchIDs   []int64 `json:"trigger_watch_ids"`
	TriggerOnTaskDone bool    `json:"trigger_on_task_done"`
}

var (
	wfActiveMu    sync.Mutex
	wfActiveRuns  = map[int64]bool{}
	wfActiveTasks = map[int64]map[string]bool{}
)

func normalizeWorkflowInput(in *workflowInput) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	if in.Name == "" {
		return errors.New("请填写工作流名称")
	}
	if len([]rune(in.Name)) > 60 {
		return errors.New("工作流名称最多 60 字")
	}
	if len([]rune(in.Description)) > 500 {
		return errors.New("工作流说明最多 500 字")
	}
	steps, err := normalizeWorkflowSteps(in.Steps)
	if err != nil {
		return err
	}
	in.Steps = steps
	switch in.Schedule {
	case "", "none":
		in.Schedule = "none"
	case "daily", "weekday", "workday", "weekly":
	default:
		return errors.New("定时方式只能是 none / daily / weekday / workday / weekly")
	}
	in.Timezone = strings.TrimSpace(in.Timezone)
	if in.Timezone == "" {
		in.Timezone = "Asia/Shanghai"
	}
	if len(in.Timezone) > 64 {
		return errors.New("时区名称过长")
	}
	if _, tz, tzErr := store.WorkflowTimezone(in.Timezone); tzErr != nil {
		return errors.New("时区不正确：请使用 IANA 时区名，例如 Asia/Shanghai")
	} else {
		in.Timezone = tz
	}
	if in.Hour < 0 || in.Hour > 23 || in.Minute < 0 || in.Minute > 59 {
		return errors.New("定时时间的小时需在 0–23、分钟需在 0–59")
	}
	if in.MaxParallel == 0 {
		in.MaxParallel = 4
	}
	if in.MaxParallel < 1 || in.MaxParallel > workflowMaxParallel {
		return fmt.Errorf("最大并行步数需在 1–%d 之间", workflowMaxParallel)
	}
	in.InputSchema = strings.TrimSpace(in.InputSchema)
	if len(in.InputSchema) > workflowMaxInputSchema {
		return fmt.Errorf("输入 Schema 最多 %d KB", workflowMaxInputSchema/1024)
	}
	if in.InputSchema != "" {
		if _, err := compileWorkflowSchema(in.InputSchema); err != nil {
			return fmt.Errorf("输入 Schema 无效：%v", err)
		}
	}
	return nil
}
func workflowMap(w store.Workflow) map[string]any {
	steps, err := parseWorkflowSteps(w.StepsJSON)
	if err != nil {
		steps = []WorkflowStep{}
	}
	maxParallel := w.MaxParallel
	if maxParallel <= 0 {
		maxParallel = 4
	}
	watchIDs := []int64{}
	_ = json.Unmarshal([]byte(w.TriggerWatchIDs), &watchIDs)
	if watchIDs == nil {
		watchIDs = []int64{}
	}
	tz := w.Timezone
	if strings.TrimSpace(tz) == "" {
		tz = "Asia/Shanghai"
	}
	return map[string]any{
		"id": w.ID, "name": w.Name, "description": w.Description, "steps": steps,
		"schedule": w.Schedule, "hour": w.Hour, "minute": w.Minute, "next_at": w.NextAt,
		"enabled": w.Enabled, "input_schema": w.InputSchema, "max_parallel": maxParallel, "timezone": tz,
		"webhook_enabled": w.WebhookEnabled, "webhook_token": w.WebhookToken, "webhook_secret": w.WebhookSecret,
		"trigger_watch_ids": watchIDs, "trigger_on_task_done": w.TriggerOnTaskDone,
		"created_at": w.CreatedAt, "updated_at": w.UpdatedAt,
	}
}

func workflowRunMap(r store.WorkflowRun) map[string]any {
	steps := []WorkflowStepResult{}
	_ = json.Unmarshal([]byte(r.StepsJSON), &steps)
	if steps == nil {
		steps = []WorkflowStepResult{}
	}
	// 费用/Token 只汇总本次实际执行的步骤；重跑时沿用上次结果的步骤不重复计费。
	var promptTokens, completionTokens int
	var costMicro int64
	for _, st := range steps {
		if st.Reused {
			continue
		}
		promptTokens += st.PromptTokens
		completionTokens += st.CompletionTokens
		costMicro += st.CostMicro
	}
	return map[string]any{
		"id": r.ID, "workflow_id": r.WorkflowID, "workflow_name": r.WorkflowName, "status": r.Status,
		"input": r.Input, "current_step": r.CurrentStep, "waiting_step": r.WaitingStep, "steps": steps,
		"session_id": r.SessionID, "error": r.Error, "created_at": r.CreatedAt,
		"started_at": r.StartedAt, "finished_at": r.FinishedAt,
		"trigger_source": r.TriggerSource, "trigger_label": r.TriggerLabel, "retry_of": r.RetryOf,
		"prompt_tokens": promptTokens, "completion_tokens": completionTokens, "cost_micro": costMicro,
	}
}

func parseWorkflowSteps(raw string) ([]WorkflowStep, error) {
	steps := []WorkflowStep{}
	if err := json.Unmarshal([]byte(raw), &steps); err != nil {
		return nil, err
	}
	return storedWorkflowSteps(steps), nil
}

func parseWorkflowResults(raw string, steps []WorkflowStep) []WorkflowStepResult {
	old := []WorkflowStepResult{}
	_ = json.Unmarshal([]byte(raw), &old)
	byID := make(map[string]WorkflowStepResult, len(old))
	for _, r := range old {
		if r.ID != "" {
			byID[r.ID] = r
		}
	}
	out := make([]WorkflowStepResult, len(steps))
	for i, st := range steps {
		out[i] = WorkflowStepResult{Index: i, ID: st.ID, Name: st.Name, Prompt: st.Prompt, Status: "pending"}
		if prev, ok := byID[st.ID]; ok {
			out[i] = prev
			out[i].Index = i
			if out[i].Status == "" {
				out[i].Status = "pending"
			}
		}
		out[i].ID, out[i].Name, out[i].Prompt = st.ID, st.Name, st.Prompt
	}
	return out
}

func marshalWorkflowResults(results []WorkflowStepResult) string {
	b, _ := json.Marshal(results)
	return string(b)
}

func (a *API) handleWorkflowsList(w http.ResponseWriter, r *http.Request, u store.User) {
	wfs, err := a.st.ListWorkflows(u.ID)
	if err != nil {
		writeErr(w, 500, "读取工作流失败")
		return
	}
	runs, _ := a.st.ListWorkflowRuns(u.ID, 0, 30)
	watches, _ := a.st.ListWatches(u.ID)
	out := make([]map[string]any, 0, len(wfs))
	for _, wf := range wfs {
		out = append(out, workflowMap(wf))
	}
	runOut := make([]map[string]any, 0, len(runs))
	for _, run := range runs {
		runOut = append(runOut, workflowRunMap(run))
	}
	writeJSON(w, 200, map[string]any{"workflows": out, "runs": runOut, "watches": watches, "templates": workflowTemplateCatalog()})
}

// createWorkflowForUser 复用同一套创建工作流逻辑：普通新建与文件导入都走这里，
// 统一处理步骤/触发 JSON 序列化、Webhook 凭据生成与初始启用状态。
func (a *API) createWorkflowForUser(u store.User, in workflowInput) (store.Workflow, error) {
	stepsJSON, _ := json.Marshal(in.Steps)
	watchJSON, _ := json.Marshal(in.TriggerWatchIDs)
	params := store.WorkflowParams{
		Name: in.Name, Description: in.Description, StepsJSON: string(stepsJSON), Schedule: in.Schedule, Hour: in.Hour, Minute: in.Minute,
		InputSchema: in.InputSchema, MaxParallel: in.MaxParallel, Timezone: in.Timezone, TriggerWatchIDsJSON: string(watchJSON),
		TriggerOnTaskDone: in.TriggerOnTaskDone, WebhookEnabled: in.WebhookEnabled,
	}
	if in.WebhookEnabled {
		token, secret, cerr := newWorkflowWebhookCreds()
		if cerr != nil {
			return store.Workflow{}, errors.New("生成 Webhook 凭据失败")
		}
		params.WebhookToken, params.WebhookSecret = token, secret
	}
	wf, err := a.st.CreateWorkflow(u.ID, params)
	if err != nil {
		return store.Workflow{}, errors.New("保存工作流失败")
	}
	if in.Enabled != nil && !*in.Enabled {
		_ = a.st.SetWorkflowEnabled(u.ID, wf.ID, false)
		wf.Enabled = false
	}
	return wf, nil
}

func (a *API) handleWorkflowCreate(w http.ResponseWriter, r *http.Request, u store.User) {
	var in workflowInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := normalizeWorkflowInput(&in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	normalized, verr := a.normalizeWorkflowWatchTriggers(u.ID, in.TriggerWatchIDs)
	if verr != nil {
		writeErr(w, 400, verr.Error())
		return
	}
	in.TriggerWatchIDs = normalized
	wf, err := a.createWorkflowForUser(u, in)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"workflow": workflowMap(wf)})
}

func (a *API) handleWorkflowUpdate(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "工作流编号不正确")
		return
	}
	var in workflowInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := normalizeWorkflowInput(&in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	existing, gerr := a.st.GetWorkflow(u.ID, id)
	if gerr != nil {
		writeErr(w, 404, "工作流不存在")
		return
	}
	normalized, verr := a.normalizeWorkflowWatchTriggers(u.ID, in.TriggerWatchIDs)
	if verr != nil {
		writeErr(w, 400, verr.Error())
		return
	}
	in.TriggerWatchIDs = normalized
	stepsJSON, _ := json.Marshal(in.Steps)
	watchJSON, _ := json.Marshal(in.TriggerWatchIDs)
	params := store.WorkflowParams{
		Name: in.Name, Description: in.Description, StepsJSON: string(stepsJSON), Schedule: in.Schedule, Hour: in.Hour, Minute: in.Minute,
		InputSchema: in.InputSchema, MaxParallel: in.MaxParallel, Timezone: in.Timezone, TriggerWatchIDsJSON: string(watchJSON),
		TriggerOnTaskDone: in.TriggerOnTaskDone, WebhookEnabled: in.WebhookEnabled,
		WebhookToken: existing.WebhookToken, WebhookSecret: existing.WebhookSecret,
	}
	if in.WebhookEnabled && strings.TrimSpace(params.WebhookToken) == "" {
		token, secret, cerr := newWorkflowWebhookCreds()
		if cerr != nil {
			writeErr(w, 500, "生成 Webhook 凭据失败")
			return
		}
		params.WebhookToken, params.WebhookSecret = token, secret
	}
	if err := a.st.UpdateWorkflow(u.ID, id, params); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	if in.Enabled != nil {
		_ = a.st.SetWorkflowEnabled(u.ID, id, *in.Enabled)
	}
	wf, _ := a.st.GetWorkflow(u.ID, id)
	writeJSON(w, 200, map[string]any{"workflow": workflowMap(wf)})
}

func (a *API) handleWorkflowDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "工作流编号不正确")
		return
	}
	// 删除前先停掉仍在运行/等待确认的实例，避免后台任务继续消耗额度却已无法查看与停止。
	if runs, rerr := a.st.ListWorkflowRuns(u.ID, id, 100); rerr == nil {
		for _, run := range runs {
			if run.Status == "queued" || run.Status == "running" || run.Status == "waiting" {
				a.cancelWorkflowRun(u, run, "工作流已删除，运行已停止")
			}
		}
	}
	if err := a.st.DeleteWorkflow(u.ID, id); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// cancelWorkflowRun 把一次运行标记为已停止、把进行中的步骤标为 cancelled，并取消正在执行的智能体任务。
func (a *API) cancelWorkflowRun(u store.User, run store.WorkflowRun, reason string) store.WorkflowRun {
	now := time.Now().Unix()
	results := []WorkflowStepResult{}
	_ = json.Unmarshal([]byte(run.StepsJSON), &results)
	stepsJSON := run.StepsJSON
	if len(results) > 0 {
		for i := range results {
			// 取消时把仍在等待/确认/执行中的步骤都停下；已完成、失败、已跳过的结果保留，便于回看。
			if results[i].Status == "pending" || results[i].Status == "approved" {
				results[i].Status = "cancelled"
				results[i].FinishedAt = now
				// 尚未真正执行就被停止的步骤补一条取消日志；在途步骤由步骤协程记录带耗时的取消日志。
				a.recordWorkflowLog(u.ID, run.WorkflowID, run.ID, i, WorkflowStep{ID: results[i].ID, Name: results[i].Name}, 0, "cancelled", "", 0, 0, 0, now, now, 0, reason, reason)
			} else if results[i].Status == "running" {
				results[i].Status = "cancelled"
				results[i].FinishedAt = now
			}
		}
		stepsJSON = marshalWorkflowResults(results)
	}
	started := run.StartedAt
	if started == 0 {
		started = now
	}
	_ = a.st.UpdateWorkflowRun(run.ID, "cancelled", run.CurrentStep, -1, stepsJSON, reason, started, now)
	wfActiveMu.Lock()
	taskIDs := make([]string, 0, len(wfActiveTasks[run.ID]))
	for taskID := range wfActiveTasks[run.ID] {
		taskIDs = append(taskIDs, taskID)
	}
	wfActiveMu.Unlock()
	for _, taskID := range taskIDs {
		_ = a.st.CancelAgentTask(u.ID, taskID)
	}
	run.Status, run.WaitingStep, run.Error, run.FinishedAt, run.StartedAt, run.StepsJSON = "cancelled", -1, reason, now, started, stepsJSON
	return run
}

func (a *API) startWorkflowRun(u store.User, wf store.Workflow, input, triggerSource, triggerLabel string) (store.WorkflowRun, error) {
	steps, err := parseWorkflowSteps(wf.StepsJSON)
	if err != nil || len(steps) == 0 {
		return store.WorkflowRun{}, errors.New("工作流没有有效步骤")
	}
	if err := validateWorkflowRunInput(wf.InputSchema, input); err != nil {
		return store.WorkflowRun{}, err
	}
	sess, err := a.sessionFor(u, "")
	if err != nil {
		return store.WorkflowRun{}, errors.New("会话创建失败")
	}
	_ = a.st.RenameSession(u.ID, sess.ID, truncRunes("工作流 · "+wf.Name, 28))
	run, err := a.st.CreateWorkflowRun(u.ID, wf.ID, input, sess.ID, triggerSource, triggerLabel, 0, workflowSnapshotJSON(wf))
	if err != nil {
		return run, errors.New("创建运行记录失败")
	}
	results := parseWorkflowResults("", steps)
	_ = a.st.UpdateWorkflowRun(run.ID, "queued", 0, -1, marshalWorkflowResults(results), "", 0, 0)
	if full, ferr := a.st.GetWorkflowRun(u.ID, run.ID); ferr == nil {
		run = full
	}
	run.WorkflowName = wf.Name
	go a.executeWorkflowDAG(u, wf, run.ID)
	return run, nil
}

func (a *API) handleWorkflowRun(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "工作流编号不正确")
		return
	}
	wf, err := a.st.GetWorkflow(u.ID, id)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	var in struct {
		Input string `json:"input"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.Input = strings.TrimSpace(in.Input)
	if len([]rune(in.Input)) > 4000 {
		writeErr(w, 400, "启动输入最多 4000 字")
		return
	}
	outcome, err := a.triggerWorkflowRun(u, wf, in.Input, "manual", "", fmt.Sprintf("manual:%d", time.Now().UnixNano()), in.Input)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if outcome.Skipped {
		writeErr(w, 409, outcome.Reason)
		return
	}
	run := outcome.Run
	run.WorkflowName = wf.Name
	writeJSON(w, 200, map[string]any{"run": workflowRunMap(run), "session_id": run.SessionID})
}

func (a *API) handleWorkflowRunGet(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "运行编号不正确")
		return
	}
	run, err := a.st.GetWorkflowRun(u.ID, id)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"run": workflowRunMap(run)})
}

func (a *API) handleWorkflowRunApprove(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "运行编号不正确")
		return
	}
	run, err := a.st.GetWorkflowRun(u.ID, id)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	if run.Status != "waiting" || run.WaitingStep < 0 {
		writeErr(w, 400, "这个运行当前不在等待确认")
		return
	}
	wf, err := a.st.GetWorkflow(u.ID, run.WorkflowID)
	if err != nil {
		writeErr(w, 404, "工作流已被删除")
		return
	}
	steps, _ := parseWorkflowSteps(wf.StepsJSON)
	results := parseWorkflowResults(run.StepsJSON, steps)
	if run.WaitingStep >= len(results) {
		writeErr(w, 400, "等待确认的步骤不存在")
		return
	}
	results[run.WaitingStep].Status = "approved"
	_ = a.st.UpdateWorkflowRun(run.ID, "running", run.CurrentStep, -1, marshalWorkflowResults(results), "", run.StartedAt, 0)
	go a.executeWorkflowDAG(u, wf, run.ID)
	run.Status, run.WaitingStep, run.StepsJSON = "running", -1, marshalWorkflowResults(results)
	writeJSON(w, 200, map[string]any{"run": workflowRunMap(run)})
}

func (a *API) handleWorkflowRunCancel(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "运行编号不正确")
		return
	}
	run, err := a.st.GetWorkflowRun(u.ID, id)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	if run.Status == "done" || run.Status == "error" || run.Status == "cancelled" {
		writeJSON(w, 200, map[string]any{"ok": true, "run": workflowRunMap(run)})
		return
	}
	run = a.cancelWorkflowRun(u, run, "已手动停止")
	writeJSON(w, 200, map[string]any{"ok": true, "run": workflowRunMap(run)})
}

func renderWorkflowText(tpl, input string, results []WorkflowStepResult) string {
	repl := []string{"{{input}}", input}
	seen := map[string]bool{"{{input}}": true}
	add := func(k, v string) {
		if seen[k] {
			return
		}
		seen[k] = true
		repl = append(repl, k, v)
	}
	for _, r := range results {
		if r.Status == "done" {
			add("{{steps."+r.ID+".output}}", r.Result)
		}
		add("{{steps."+r.ID+".status}}", r.Status)
	}
	return strings.NewReplacer(repl...).Replace(tpl)
}

func buildWorkflowPrompt(wf store.Workflow, steps []WorkflowStep, results []WorkflowStepResult, i int, input string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "你在执行工作流「%s」的第 %d/%d 步：%s。\n", wf.Name, i+1, len(steps), results[i].Name)
	if strings.TrimSpace(wf.Description) != "" {
		b.WriteString("\n工作流目标：" + strings.TrimSpace(wf.Description) + "\n")
	}
	b.WriteString("\n## 启动输入\n")
	if strings.TrimSpace(input) == "" {
		b.WriteString("（未填写，按各步骤说明自行完成）\n")
	} else {
		b.WriteString(strings.TrimSpace(input) + "\n")
	}
	b.WriteString("\n## 前序步骤结果\n")
	ancestors := workflowAncestors(steps, i)
	hasPrev := false
	for j := range results {
		if !ancestors[j] {
			continue
		}
		if results[j].Status == "done" && strings.TrimSpace(results[j].Result) != "" {
			hasPrev = true
			fmt.Fprintf(&b, "### %s\n%s\n", results[j].Name, strings.TrimSpace(results[j].Result))
		} else if results[j].Status != "done" {
			fmt.Fprintf(&b, "### %s\n（该步骤状态：%s%s）\n", results[j].Name, workflowStepStatusLabel(results[j].Status), func() string {
				if strings.TrimSpace(results[j].Error) != "" {
					return "：" + strings.TrimSpace(results[j].Error)
				}
				return ""
			}())
		}
	}
	if !hasPrev {
		b.WriteString("（没有可用的前序结果）\n")
	}
	b.WriteString("\n## 本步任务\n")
	b.WriteString(renderWorkflowText(results[i].Prompt, input, results))
	if strings.TrimSpace(steps[i].OutputSchema) != "" {
		b.WriteString("\n\n## 输出格式要求\n请只输出一个合法 JSON 值（不要 Markdown 代码块或额外解释），并严格满足以下 JSON Schema：\n")
		b.WriteString(strings.TrimSpace(steps[i].OutputSchema))
	}
	b.WriteString("\n\n执行要求：只完成本步骤该做的事，输出要能直接交给下一步使用；需要生成文件就写入工作区；最后用简洁中文总结本步结果。")
	return b.String()
}
func (a *API) runWorkflowStepTask(u store.User, am agentModel, run store.WorkflowRun, stepName, prompt, mode string, runID int64, timeoutSeconds int) (store.AgentTask, error) {
	paying := false
	releaseQuota := func() {}
	if !am.Own {
		rel, pay, msg := a.reservePlatformQuota(u, a.quoteHoldMicro(am.ID, estTokens(prompt)))
		if msg != "" {
			return store.AgentTask{}, errors.New(msg)
		}
		releaseQuota = rel
		paying = pay
	}
	defer releaseQuota()
	// 每个步骤使用独立会话：DAG 并行分支不会把彼此的提示词混进同一段模型上下文，
	// 重试也从干净上下文开始；步骤结果通过提示词里的前序结果显式传递。
	sess, serr := a.sessionFor(u, "")
	if serr != nil {
		return store.AgentTask{}, errors.New("创建步骤会话失败")
	}
	_ = a.st.RenameSession(u.ID, sess.ID, truncRunes("工作流 · "+stepName, 28))
	if _, err := a.st.AddMessage(sess.ID, "user", prompt, ""); err != nil {
		return store.AgentTask{}, errors.New("写入会话失败")
	}
	task, err := a.st.CreateAgentTask(u.ID, sess.ID, prompt, am.ID, am.Name, mode, "general")
	if err != nil {
		return store.AgentTask{}, errors.New("创建步骤任务失败")
	}
	_ = a.st.SetAgentTaskSpecialty(task.ID, fmt.Sprintf("workflow:%d", run.WorkflowID))
	_ = a.st.SetSessionModel(u.ID, sess.ID, am.ID)
	if timeoutSeconds > 0 {
		if err := a.st.SetAgentTaskBudget(task.ID, 0, 0, 0, timeoutSeconds); err != nil {
			_ = a.st.CancelAgentTask(u.ID, task.ID)
			return task, errors.New("设置步骤超时失败")
		}
		task.BudgetSeconds = timeoutSeconds
	}
	wfActiveMu.Lock()
	if wfActiveTasks[runID] == nil {
		wfActiveTasks[runID] = map[string]bool{}
	}
	wfActiveTasks[runID][task.ID] = true
	wfActiveMu.Unlock()
	defer func() {
		wfActiveMu.Lock()
		if tasks := wfActiveTasks[runID]; tasks != nil {
			delete(tasks, task.ID)
			if len(tasks) == 0 {
				delete(wfActiveTasks, runID)
			}
		}
		wfActiveMu.Unlock()
	}()
	// 任务登记后再核对一次运行状态：如果恰好在建任务期间被用户停止或随工作流删除，直接把任务取消，不再调用模型。
	if cur, cerr := a.st.GetWorkflowRun(u.ID, runID); cerr != nil || cur.Status == "cancelled" {
		_ = a.st.CancelAgentTask(u.ID, task.ID)
		task.Status = "cancelled"
		return task, errors.New("运行已停止")
	}
	a.runAgentTask(u, task, am, paying)
	got, gerr := a.st.GetAgentTask(u.ID, task.ID)
	if gerr != nil {
		return task, errors.New("读取步骤结果失败")
	}
	return got, nil
}

func (a *API) notifyWorkflowTerminal(u store.User, wf store.Workflow, status, detail string) {
	name := firstLine(wf.Name, 40)
	var text string
	switch status {
	case "done":
		text = "工作流「" + name + "」已完成"
	case "error":
		text = "工作流「" + name + "」失败：" + firstLine(detail, 90)
	default:
		text = "工作流「" + name + "」已" + status + "：" + firstLine(detail, 90)
	}
	a.notifyUserTo(u.ID, text, "/automation?tab=workflows", false)
}

func (a *API) startWorkflows() {
	go func() {
		time.Sleep(12 * time.Second)
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for range t.C {
			now := time.Now().Unix()
			due, err := a.st.ListDueWorkflows(now)
			if err != nil {
				continue
			}
			for _, wf := range due {
				next := store.NextWorkflowRun(wf.Schedule, wf.Hour, wf.Minute, wf.Timezone, time.Now().Add(time.Minute))
				a.st.AdvanceWorkflow(wf.ID, next)
				u, uerr := a.st.GetUserByID(wf.UserID)
				if uerr != nil {
					continue
				}
				// 统一走触发收口：已有运行中/等待确认实例时跳过，并用到点时间作为幂等键避免重复调度。
				outcome, terr := a.triggerWorkflowRun(u.User, wf, "", "schedule", store.WorkflowScheduleLabel(wf.Schedule), fmt.Sprintf("schedule:%d", wf.NextAt), "")
				if terr != nil {
					log.Printf("[workflow] 定时启动失败 wf=%d: %v", wf.ID, terr)
				} else if outcome.Skipped && !outcome.Duplicate {
					log.Printf("[workflow] 定时触发跳过 wf=%d: %s", wf.ID, outcome.Reason)
				}
			}
		}
	}()
}
