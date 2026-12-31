package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func cloudRuntimeLabel(target string) string {
	switch target {
	case "worktree":
		return "并行工作树"
	case "remote":
		return "远程 SSH"
	default:
		return "本机"
	}
}

// appendRemoteCloudPrompt 给远程执行环境任务追加运行说明；不改变既有本机任务行为。
func appendRemoteCloudPrompt(msgs []map[string]any, ct store.CloudTask, projName string) {
	if len(msgs) == 0 || ct.Target != "remote" {
		return
	}
	sys, ok := msgs[0]["content"].(string)
	if !ok {
		return
	}
	name := strings.TrimSpace(projName)
	if name == "" {
		name = ct.ProjectID
	}
	var b strings.Builder
	b.WriteString("\n\n【任务云 · 远程执行环境】\n")
	b.WriteString(fmt.Sprintf("项目：%s；远程根目录：%s。\n", name, ct.RemoteRoot))
	b.WriteString("当前本地目录只负责任务控制、快照和结果复核；实际读取、修改、构建与测试必须在远程工作区完成。\n")
	b.WriteString("工作方式：\n")
	b.WriteString("1. 先用 remote 的 status / list / read 了解远程目录和文件；\n")
	b.WriteString("2. 用 remote write 或 remote push 修改远程文件，用 remote exec 运行该项目的真实测试、类型检查或构建命令；\n")
	b.WriteString("3. remote 的 write / exec / pull / push 每一步都会进入人工审批（即使当前是自动模式），请等待用户确认后再继续，绝不绕过审批或把本地结果伪装成远程结果；\n")
	b.WriteString("4. 改动和验证完成后执行 remote pull，把远程改动同步回本地工作区，供任务快照、逐文件差异复核和合并；\n")
	b.WriteString("5. 最终结果里写清执行的测试命令、通过情况和仍需人工确认的项。")
	msgs[0]["content"] = sys + b.String()
}

type taskTestResult struct {
	EventID   int64  `json:"event_id"`
	Kind      string `json:"kind"` // test | build | lint
	Command   string `json:"command"`
	Status    string `json:"status"`
	Passed    bool   `json:"passed"`
	Output    string `json:"output,omitempty"`
	Duration  int64  `json:"duration_ms,omitempty"`
	CreatedAt int64  `json:"created_at"`
}

type taskReportChange struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type taskPendingApproval struct {
	EventID   int64  `json:"event_id"`
	Name      string `json:"name"`
	Summary   string `json:"summary"`
	CreatedAt int64  `json:"created_at"`
}

type taskReport struct {
	TaskID           string                `json:"task_id"`
	Status           string                `json:"status"`
	Runtime          string                `json:"runtime"`
	RuntimeLabel     string                `json:"runtime_label"`
	ProjectID        string                `json:"project_id,omitempty"`
	RemoteRoot       string                `json:"remote_root,omitempty"`
	Worktree         string                `json:"worktree,omitempty"`
	Rounds           int                   `json:"rounds"`
	DurationSeconds  int64                 `json:"duration_seconds"`
	Result           string                `json:"result,omitempty"`
	Error            string                `json:"error,omitempty"`
	Tests            []taskTestResult      `json:"tests"`
	Changes          []taskReportChange    `json:"changes"`
	ChangedFiles     int                   `json:"changed_files"`
	ApprovalsTotal   int                   `json:"approvals_total"`
	ApprovalsAllowed int                   `json:"approvals_allowed"`
	PendingApprovals []taskPendingApproval `json:"pending_approvals"`
	CreatedAt        int64                 `json:"created_at"`
	UpdatedAt        int64                 `json:"updated_at"`
	FinishedAt       int64                 `json:"finished_at,omitempty"`
	PromptTokens     int                   `json:"prompt_tokens,omitempty"`
	CompletionTokens int                   `json:"completion_tokens,omitempty"`
	TokenSource      string                `json:"token_source,omitempty"`
	BudgetCostMicro  int64                 `json:"budget_cost_micro,omitempty"`
}

var (
	reTestCommand  = regexp.MustCompile(`(?i)(^|[;&|]\s*|\s)(go\s+test|npm\s+(run\s+)?test|pnpm\s+test|yarn\s+test|pytest|python3?\s+-m\s+unittest|python3?\s+-m\s+pytest|cargo\s+test|mvn\s+test|gradlew?\s+test|make\s+test|vitest|jest)\b`)
	reBuildCommand = regexp.MustCompile(`(?i)(^|[;&|]\s*|\s)(npm\s+run\s+build|pnpm\s+build|yarn\s+build|go\s+build|cargo\s+build|mvn\s+package|gradlew?\s+build|make\s+build)\b`)
	reLintCommand  = regexp.MustCompile(`(?i)(^|[;&|]\s*|\s)(go\s+vet|npm\s+run\s+lint|pnpm\s+lint|eslint|golangci-lint|tsc\s+--noEmit|npm\s+run\s+typecheck|go\s+run\s+\./cmd/openapi\s+-check)\b`)
	reTestFailed   = regexp.MustCompile(`(?i)(---\s+FAIL|^FAIL\b|\bFAIL\s+\S+|build failed|exit code [1-9]|exit status [1-9]|测试失败|构建失败)`)
)

func eventInputMap(raw string) map[string]any {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	return m
}

func classifyTaskCommand(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	switch {
	case reTestCommand.MatchString(cmd):
		return "test"
	case reBuildCommand.MatchString(cmd):
		return "build"
	case reLintCommand.MatchString(cmd):
		return "lint"
	}
	return ""
}

func taskEventCommand(ev store.AgentEvent) string {
	m := eventInputMap(ev.Input)
	if m == nil {
		return ""
	}
	if ev.Name == "remote" {
		action := strings.ToLower(strings.TrimSpace(argStr(m, "action")))
		if action != "exec" {
			return ""
		}
	}
	if ev.Name == "bash" || ev.Name == "remote" || ev.Name == "terminal" {
		return strings.TrimSpace(argStr(m, "command"))
	}
	return ""
}

// buildTaskReport 把任务状态、测试/构建命令、审批与改动快照汇总成可复核报告。
func (a *API) buildTaskReport(u store.User, task store.AgentTask, ct store.CloudTask) taskReport {
	rep := taskReport{
		TaskID: task.ID, Status: task.Status, Runtime: ct.Target,
		RuntimeLabel: cloudRuntimeLabel(ct.Target), ProjectID: ct.ProjectID,
		RemoteRoot: ct.RemoteRoot, Worktree: task.Worktree,
		Rounds: task.Rounds, Result: strings.TrimSpace(task.Result), Error: strings.TrimSpace(task.Error),
		Tests: []taskTestResult{}, Changes: []taskReportChange{}, PendingApprovals: []taskPendingApproval{},
		CreatedAt: task.CreatedAt, UpdatedAt: task.UpdatedAt, FinishedAt: task.FinishedAt,
		BudgetCostMicro: task.BudgetCostMicro,
	}
	if ct.Target == "" {
		rep.Runtime = "local"
		rep.RuntimeLabel = cloudRuntimeLabel("local")
	}
	if ct.Target != "remote" {
		rep.RemoteRoot = ""
	}
	end := task.FinishedAt
	if end <= 0 {
		end = task.UpdatedAt
	}
	if end > task.CreatedAt && task.CreatedAt > 0 {
		rep.DurationSeconds = end - task.CreatedAt
	}
	for _, ev := range task.Events {
		if ev.Type == "usage" {
			if u := eventInputMap(ev.Output); u != nil {
				rep.PromptTokens = int(argInt(u, "prompt_tokens"))
				rep.CompletionTokens = int(argInt(u, "completion_tokens"))
				rep.TokenSource = argStr(u, "token_source")
			}
			continue
		}
		if ev.Approval != "" {
			rep.ApprovalsTotal++
			if ev.Approval == "allow" {
				rep.ApprovalsAllowed++
			}
		}
		if ev.Status == "waiting" && ev.Approval == "" {
			sum := strings.TrimSpace(ev.Summary)
			if sum == "" {
				sum = ev.Name
			}
			rep.PendingApprovals = append(rep.PendingApprovals, taskPendingApproval{EventID: ev.ID, Name: ev.Name, Summary: sum, CreatedAt: ev.CreatedAt})
			continue
		}
		if ev.Type != "tool" && ev.Type != "terminal" {
			continue
		}
		cmd := taskEventCommand(ev)
		kind := classifyTaskCommand(cmd)
		if kind == "" {
			continue
		}
		if ev.Status == "running" || ev.Status == "waiting" || ev.Status == "queued" {
			continue
		}
		out := strings.TrimSpace(ev.Output)
		if len(out) > 1200 {
			out = workspace.ClipUTF8(out, 1200) + "\n…（已截断）"
		}
		passed := ev.Status == "done" && !reTestFailed.MatchString(out)
		dur := int64(0)
		if ev.DoneAt > ev.CreatedAt {
			dur = (ev.DoneAt - ev.CreatedAt) * 1000
		}
		rep.Tests = append(rep.Tests, taskTestResult{
			EventID: ev.ID, Kind: kind, Command: cmd, Status: ev.Status, Passed: passed,
			Output: out, Duration: dur, CreatedAt: ev.CreatedAt,
		})
	}
	root := agentTaskRoot(workspace.Root(a.cfg.DataDir, u.ID), task)
	snap := workspace.SnapshotDir(root, task.ID)
	if _, err := os.Stat(snap); err == nil {
		if changes, err := workspace.DiffSnapshot(root, snap); err == nil {
			for _, c := range changes {
				rep.Changes = append(rep.Changes, taskReportChange{Path: c.Path, Status: c.Status})
			}
		}
	}
	rep.ChangedFiles = len(rep.Changes)
	return rep
}

func (a *API) handleAgentTaskReport(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	task, err := a.st.GetAgentTask(u.ID, id)
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	ct, _ := a.st.GetCloudTask(u.ID, id)
	rep := a.buildTaskReport(u, task, ct)
	writeJSON(w, 200, map[string]any{"report": rep, "generated_at": time.Now().Unix()})
}

// handleAgentTaskReviewAnalyze 对任务改动做确定性的风险分级与逐文件审查预检，不替代人工合并决定。
func (a *API) handleAgentTaskReviewAnalyze(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		TaskID string `json:"task_id"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	taskID := strings.TrimSpace(r.PathValue("id"))
	if taskID == "" {
		taskID = strings.TrimSpace(in.TaskID)
	}
	if taskID == "" {
		writeErr(w, 400, "缺少 task_id")
		return
	}
	task, err := a.st.GetAgentTask(u.ID, taskID)
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	root := agentTaskRoot(workspace.Root(a.cfg.DataDir, u.ID), task)
	snap := workspace.SnapshotDir(root, taskID)
	if _, err := os.Stat(snap); err != nil {
		writeErr(w, 400, "这次任务没有可审查的改动快照")
		return
	}
	changes, err := workspace.DiffSnapshot(root, snap)
	if err != nil {
		writeErr(w, 400, "读取任务改动失败："+err.Error())
		return
	}
	files := make([]reviewDiffInput, 0, len(changes))
	for _, c := range changes {
		status, diff, _, derr := workspace.TaskFileReview(root, snap, c.Path, nil)
		if derr != nil {
			continue
		}
		files = append(files, reviewDiffInput{Path: c.Path, Status: status, Diff: diff})
	}
	writeJSON(w, 200, analyzeReviewDiffs("task", task.ID, files))
}
