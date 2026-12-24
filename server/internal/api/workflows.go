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
	"badseed.local/internal/workspace"
)

// 轻量工作流：每一步都是一个工作区智能体任务（复用现有工具、MCP、配额与任务中心），
// 顺序执行并把上一步结果作为下一步上下文；需要在某步前人工确认时停在 waiting，确认后接着跑。

type WorkflowStep struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Prompt         string `json:"prompt"`
	ApprovalBefore bool   `json:"approval_before,omitempty"`
	PlanOnly       bool   `json:"plan_only,omitempty"`
}

type WorkflowStepResult struct {
	Index      int    `json:"index"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	Prompt     string `json:"prompt"`
	Status     string `json:"status"` // pending | approved | running | done | error | cancelled
	Result     string `json:"result,omitempty"`
	Error      string `json:"error,omitempty"`
	TaskID     string `json:"task_id,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	StartedAt  int64  `json:"started_at,omitempty"`
	FinishedAt int64  `json:"finished_at,omitempty"`
}

type workflowInput struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Steps       []WorkflowStep `json:"steps"`
	Schedule    string         `json:"schedule"`
	Hour        int            `json:"hour"`
	Minute      int            `json:"minute"`
	Enabled     *bool          `json:"enabled,omitempty"`
}

var (
	wfActiveMu    sync.Mutex
	wfActiveRuns  = map[int64]bool{}
	wfActiveTasks = map[int64]string{}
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
	if len(in.Steps) == 0 {
		return errors.New("至少添加一个步骤")
	}
	if len(in.Steps) > 12 {
		return errors.New("一个工作流最多 12 步")
	}
	cleaned := make([]WorkflowStep, 0, len(in.Steps))
	for i, st := range in.Steps {
		st.Name = strings.TrimSpace(st.Name)
		st.Prompt = strings.TrimSpace(st.Prompt)
		if st.Name == "" {
			st.Name = fmt.Sprintf("步骤 %d", i+1)
		}
		if len([]rune(st.Name)) > 40 {
			return fmt.Errorf("第 %d 步名称最多 40 字", i+1)
		}
		if st.Prompt == "" {
			return fmt.Errorf("第 %d 步还没有写任务说明", i+1)
		}
		if len([]rune(st.Prompt)) > 8000 {
			return fmt.Errorf("第 %d 步任务说明最多 8000 字", i+1)
		}
		st.ID = fmt.Sprintf("step-%d", i+1)
		cleaned = append(cleaned, st)
	}
	in.Steps = cleaned
	switch in.Schedule {
	case "", "none":
		in.Schedule = "none"
	case "daily", "weekday", "weekly":
	default:
		return errors.New("定时方式只能是 none / daily / weekday / weekly")
	}
	if in.Hour < 0 || in.Hour > 23 || in.Minute < 0 || in.Minute > 59 {
		return errors.New("定时时间的小时需在 0–23、分钟需在 0–59")
	}
	return nil
}

func workflowMap(w store.Workflow) map[string]any {
	steps := []WorkflowStep{}
	_ = json.Unmarshal([]byte(w.StepsJSON), &steps)
	return map[string]any{
		"id": w.ID, "name": w.Name, "description": w.Description, "steps": steps,
		"schedule": w.Schedule, "hour": w.Hour, "minute": w.Minute, "next_at": w.NextAt,
		"enabled": w.Enabled, "created_at": w.CreatedAt, "updated_at": w.UpdatedAt,
	}
}

func workflowRunMap(r store.WorkflowRun) map[string]any {
	steps := []WorkflowStepResult{}
	_ = json.Unmarshal([]byte(r.StepsJSON), &steps)
	if steps == nil {
		steps = []WorkflowStepResult{}
	}
	return map[string]any{
		"id": r.ID, "workflow_id": r.WorkflowID, "workflow_name": r.WorkflowName, "status": r.Status,
		"input": r.Input, "current_step": r.CurrentStep, "waiting_step": r.WaitingStep, "steps": steps,
		"session_id": r.SessionID, "error": r.Error, "created_at": r.CreatedAt,
		"started_at": r.StartedAt, "finished_at": r.FinishedAt,
	}
}

func parseWorkflowSteps(raw string) ([]WorkflowStep, error) {
	steps := []WorkflowStep{}
	if err := json.Unmarshal([]byte(raw), &steps); err != nil {
		return nil, err
	}
	return steps, nil
}

func parseWorkflowResults(raw string, steps []WorkflowStep) []WorkflowStepResult {
	old := []WorkflowStepResult{}
	_ = json.Unmarshal([]byte(raw), &old)
	out := make([]WorkflowStepResult, len(steps))
	for i, st := range steps {
		out[i] = WorkflowStepResult{Index: i, ID: st.ID, Name: st.Name, Prompt: st.Prompt, Status: "pending"}
		if i < len(old) && old[i].ID == st.ID {
			if old[i].Status != "" {
				out[i] = old[i]
			}
			out[i].Name, out[i].Prompt = st.Name, st.Prompt
		}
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
	out := make([]map[string]any, 0, len(wfs))
	for _, wf := range wfs {
		out = append(out, workflowMap(wf))
	}
	runOut := make([]map[string]any, 0, len(runs))
	for _, run := range runs {
		runOut = append(runOut, workflowRunMap(run))
	}
	writeJSON(w, 200, map[string]any{"workflows": out, "runs": runOut})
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
	stepsJSON, _ := json.Marshal(in.Steps)
	wf, err := a.st.AddWorkflow(u.ID, in.Name, in.Description, string(stepsJSON), in.Schedule, in.Hour, in.Minute)
	if err != nil {
		writeErr(w, 500, "保存工作流失败")
		return
	}
	if in.Enabled != nil && !*in.Enabled {
		_ = a.st.SetWorkflowEnabled(u.ID, wf.ID, false)
		wf.Enabled = false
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
	stepsJSON, _ := json.Marshal(in.Steps)
	if err := a.st.UpdateWorkflow(u.ID, id, in.Name, in.Description, string(stepsJSON), in.Schedule, in.Hour, in.Minute); err != nil {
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
			if results[i].Status == "running" || results[i].Status == "approved" {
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
	taskID := wfActiveTasks[run.ID]
	wfActiveMu.Unlock()
	if taskID != "" {
		_ = a.st.CancelAgentTask(u.ID, taskID)
	}
	run.Status, run.WaitingStep, run.Error, run.FinishedAt, run.StartedAt, run.StepsJSON = "cancelled", -1, reason, now, started, stepsJSON
	return run
}

func (a *API) startWorkflowRun(u store.User, wf store.Workflow, input string) (store.WorkflowRun, error) {
	steps, err := parseWorkflowSteps(wf.StepsJSON)
	if err != nil || len(steps) == 0 {
		return store.WorkflowRun{}, errors.New("工作流没有有效步骤")
	}
	sess, err := a.sessionFor(u, "")
	if err != nil {
		return store.WorkflowRun{}, errors.New("会话创建失败")
	}
	_ = a.st.RenameSession(u.ID, sess.ID, truncRunes("工作流 · "+wf.Name, 28))
	run, err := a.st.CreateWorkflowRun(u.ID, wf.ID, input, sess.ID)
	if err != nil {
		return run, errors.New("创建运行记录失败")
	}
	results := parseWorkflowResults("", steps)
	_ = a.st.UpdateWorkflowRun(run.ID, "queued", 0, -1, marshalWorkflowResults(results), "", 0, 0)
	if full, ferr := a.st.GetWorkflowRun(u.ID, run.ID); ferr == nil {
		run = full
	}
	run.WorkflowName = wf.Name
	go a.executeWorkflow(u, wf, run.ID)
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
	run, err := a.startWorkflowRun(u, wf, in.Input)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	run.WorkflowName = wf.Name
	writeJSON(w, 200, map[string]any{"run": workflowRunMap(run), "session_id": run.SessionID})
}

func (a *API) handleWorkflowRunsList(w http.ResponseWriter, r *http.Request, u store.User) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	wfID, _ := strconv.ParseInt(r.URL.Query().Get("workflow_id"), 10, 64)
	runs, err := a.st.ListWorkflowRuns(u.ID, wfID, limit)
	if err != nil {
		writeErr(w, 500, "读取运行记录失败")
		return
	}
	out := make([]map[string]any, 0, len(runs))
	for _, run := range runs {
		out = append(out, workflowRunMap(run))
	}
	writeJSON(w, 200, map[string]any{"runs": out})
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
	go a.executeWorkflow(u, wf, run.ID)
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

func renderWorkflowText(tpl, input string, results []WorkflowStepResult, upto int) string {
	repl := []string{"{{input}}", input}
	for i := 0; i < upto && i < len(results); i++ {
		if results[i].Status == "done" {
			repl = append(repl, "{{steps."+results[i].ID+".output}}", results[i].Result)
		}
	}
	return strings.NewReplacer(repl...).Replace(tpl)
}

func buildWorkflowPrompt(wf store.Workflow, results []WorkflowStepResult, i int, input string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "你在执行工作流「%s」的第 %d/%d 步：%s。\n", wf.Name, i+1, len(results), results[i].Name)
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
	hasPrev := false
	for j := 0; j < i; j++ {
		if results[j].Status == "done" && strings.TrimSpace(results[j].Result) != "" {
			hasPrev = true
			fmt.Fprintf(&b, "### %s\n%s\n", results[j].Name, strings.TrimSpace(results[j].Result))
		}
	}
	if !hasPrev {
		b.WriteString("（这是第一步，没有前序结果）\n")
	}
	b.WriteString("\n## 本步任务\n")
	b.WriteString(renderWorkflowText(results[i].Prompt, input, results, i))
	b.WriteString("\n\n执行要求：只完成本步骤该做的事，输出要能直接交给下一步使用；需要生成文件就写入工作区；最后用简洁中文总结本步结果。")
	return b.String()
}

func (a *API) runWorkflowStepTask(u store.User, am agentModel, run store.WorkflowRun, stepName, prompt, mode string, runID int64) (store.AgentTask, error) {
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
	if _, err := a.st.AddMessage(run.SessionID, "user", prompt, ""); err != nil {
		return store.AgentTask{}, errors.New("写入会话失败")
	}
	task, err := a.st.CreateAgentTask(u.ID, run.SessionID, prompt, am.ID, am.Name, mode, "general")
	if err != nil {
		return store.AgentTask{}, errors.New("创建步骤任务失败")
	}
	_ = a.st.SetAgentTaskSpecialty(task.ID, fmt.Sprintf("workflow:%d", run.WorkflowID))
	_ = a.st.SetSessionModel(u.ID, run.SessionID, am.ID)
	wfActiveMu.Lock()
	wfActiveTasks[runID] = task.ID
	wfActiveMu.Unlock()
	defer func() {
		wfActiveMu.Lock()
		if wfActiveTasks[runID] == task.ID {
			delete(wfActiveTasks, runID)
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

func (a *API) executeWorkflow(u store.User, wf store.Workflow, runID int64) {
	wfActiveMu.Lock()
	if wfActiveRuns[runID] {
		wfActiveMu.Unlock()
		return
	}
	wfActiveRuns[runID] = true
	wfActiveMu.Unlock()
	defer func() {
		wfActiveMu.Lock()
		delete(wfActiveRuns, runID)
		wfActiveMu.Unlock()
	}()

	run, err := a.st.GetWorkflowRun(u.ID, runID)
	if err != nil || run.Status == "cancelled" || run.Status == "done" {
		return
	}
	steps, err := parseWorkflowSteps(wf.StepsJSON)
	if err != nil || len(steps) == 0 {
		msg := "工作流步骤损坏，请重新编辑保存"
		_ = a.st.UpdateWorkflowRun(runID, "error", 0, -1, run.StepsJSON, msg, time.Now().Unix(), time.Now().Unix())
		a.notifyWorkflowTerminal(u, wf, "error", msg)
		return
	}
	results := parseWorkflowResults(run.StepsJSON, steps)
	startedAt := run.StartedAt
	if startedAt == 0 {
		startedAt = time.Now().Unix()
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	for i := range steps {
		cur, gerr := a.st.GetWorkflowRun(u.ID, runID)
		if gerr != nil || cur.Status == "cancelled" {
			return
		}
		if results[i].Status == "done" {
			continue
		}
		// 人工确认节点：未确认前停在 waiting；确认接口会把该步标记为 approved 再重新进入这里。
		if steps[i].ApprovalBefore && results[i].Status != "approved" {
			results[i].Status = "pending"
			// 先释放“执行中”占位再写 waiting：否则用户看到等待状态立刻点确认时，
			// 新的一次 executeWorkflow 可能因旧协程尚未退出而被判为重复执行，运行会卡在 running。
			wfActiveMu.Lock()
			delete(wfActiveRuns, runID)
			wfActiveMu.Unlock()
			_ = a.st.UpdateWorkflowRun(runID, "waiting", i, i, marshalWorkflowResults(results), "", startedAt, 0)
			a.notifyUserTo(u.ID, fmt.Sprintf("工作流「%s」等待确认：第 %d 步「%s」", firstLine(wf.Name, 40), i+1, steps[i].Name), "/automation?tab=workflows", false)
			return
		}
		now := time.Now().Unix()
		results[i].Status = "running"
		results[i].StartedAt = now
		_ = a.st.UpdateWorkflowRun(runID, "running", i, -1, marshalWorkflowResults(results), "", startedAt, 0)
		am, merr := a.resolveAgentModel(u, "")
		if merr != nil {
			results[i].Status = "error"
			results[i].Error = merr.Error()
			results[i].FinishedAt = time.Now().Unix()
			msg := "第 " + strconv.Itoa(i+1) + " 步失败：" + merr.Error()
			_ = a.st.UpdateWorkflowRun(runID, "error", i, -1, marshalWorkflowResults(results), msg, startedAt, results[i].FinishedAt)
			a.notifyWorkflowTerminal(u, wf, "error", msg)
			return
		}
		mode := "auto"
		if steps[i].PlanOnly {
			mode = "plan"
		}
		prompt := buildWorkflowPrompt(wf, results, i, run.Input)
		task, terr := a.runWorkflowStepTask(u, am, run, steps[i].Name, prompt, mode, runID)
		results[i].FinishedAt = time.Now().Unix()
		cur, _ = a.st.GetWorkflowRun(u.ID, runID)
		if cur.Status == "cancelled" {
			results[i].Status = "cancelled"
			_ = a.st.UpdateWorkflowRun(runID, "cancelled", i, -1, marshalWorkflowResults(results), cur.Error, startedAt, results[i].FinishedAt)
			return
		}
		if terr != nil {
			results[i].Status = "error"
			results[i].Error = terr.Error()
			msg := "第 " + strconv.Itoa(i+1) + " 步失败：" + terr.Error()
			_ = a.st.UpdateWorkflowRun(runID, "error", i, -1, marshalWorkflowResults(results), msg, startedAt, results[i].FinishedAt)
			a.notifyWorkflowTerminal(u, wf, "error", msg)
			return
		}
		results[i].TaskID, results[i].SessionID = task.ID, run.SessionID
		results[i].Result, results[i].Error = task.Result, task.Error
		if task.Status == "cancelled" {
			results[i].Status = "cancelled"
			_ = a.st.UpdateWorkflowRun(runID, "cancelled", i, -1, marshalWorkflowResults(results), "步骤已取消", startedAt, results[i].FinishedAt)
			return
		}
		if task.Status != "done" {
			results[i].Status = "error"
			if results[i].Error == "" {
				results[i].Error = "步骤没有正常完成"
			}
			msg := "第 " + strconv.Itoa(i+1) + " 步失败：" + results[i].Error
			_ = a.st.UpdateWorkflowRun(runID, "error", i, -1, marshalWorkflowResults(results), msg, startedAt, results[i].FinishedAt)
			a.notifyWorkflowTerminal(u, wf, "error", msg)
			return
		}
		results[i].Status = "done"
		_ = a.st.UpdateWorkflowRun(runID, "running", i+1, -1, marshalWorkflowResults(results), "", startedAt, 0)
	}
	finished := time.Now().Unix()
	_ = a.st.UpdateWorkflowRun(runID, "done", len(steps), -1, marshalWorkflowResults(results), "", startedAt, finished)
	a.notifyWorkflowTerminal(u, wf, "done", "")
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
				next := store.NextAIJobRun(wf.Schedule, wf.Hour, wf.Minute, time.Now().Add(time.Minute))
				a.st.AdvanceWorkflow(wf.ID, next)
				u, uerr := a.st.GetUserByID(wf.UserID)
				if uerr != nil {
					continue
				}
				// 上一次定时运行还没结束时跳过，避免同一工作流叠跑。
				recent, _ := a.st.ListWorkflowRuns(wf.UserID, wf.ID, 3)
				busy := false
				for _, rr := range recent {
					if rr.Status == "queued" || rr.Status == "running" || rr.Status == "waiting" {
						busy = true
						break
					}
				}
				if busy {
					continue
				}
				if _, err := a.startWorkflowRun(u.User, wf, ""); err != nil {
					log.Printf("[workflow] 定时启动失败 wf=%d: %v", wf.ID, err)
				}
			}
		}
	}()
}
