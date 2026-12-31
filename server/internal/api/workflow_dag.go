package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/vm"
	"github.com/google/jsonschema-go/jsonschema"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// 工作流 DAG：步骤按 depends_on 组成有向无环图，就绪步骤按 max_parallel 并行执行。
// 条件表达式使用 expr 沙箱（禁用全部内置函数，只开放只读辅助函数）；输入/输出 Schema 使用
// 标准 JSON Schema（google/jsonschema-go），不自行实现表达式解析器或 Schema 校验器。

const (
	workflowMaxSteps        = 12
	workflowMaxParallel     = 8
	workflowMaxInputSchema  = 16 << 10
	workflowMaxOutputSchema = 8 << 10
	workflowMaxWhenLength   = 500
	workflowMaxRetry        = 3
	workflowMaxRetryDelay   = 30
	workflowMaxStepTimeout  = 3600
)

var workflowStepIDRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,31}$`)

func isWorkflowTerminal(status string) bool {
	switch status {
	case "done", "error", "cancelled", "skipped":
		return true
	}
	return false
}

func nextWorkflowStepID(used map[string]bool, pref int) string {
	for n := pref; ; n++ {
		id := fmt.Sprintf("step-%d", n)
		if !used[id] {
			return id
		}
	}
}

// storedWorkflowSteps 只补齐旧版顺序工作流缺少的步骤 ID 与 depends_on，不编译表达式与 Schema；
// 用于读取历史数据，避免旧数据因为展示路径而失败。
func storedWorkflowSteps(steps []WorkflowStep) []WorkflowStep {
	out := make([]WorkflowStep, len(steps))
	used := map[string]bool{}
	for i, st := range steps {
		st.ID = strings.TrimSpace(st.ID)
		if st.ID == "" {
			st.ID = nextWorkflowStepID(used, i+1)
		}
		used[st.ID] = true
		if st.DependsOn == nil {
			if i == 0 {
				st.DependsOn = []string{}
			} else {
				// 旧版 steps 没有 depends_on 字段，保持严格顺序执行。
				st.DependsOn = []string{out[i-1].ID}
			}
		}
		out[i] = st
	}
	return out
}

func cleanWorkflowStepDeps(deps []string) []string {
	out := make([]string, 0, len(deps))
	seen := map[string]bool{}
	for _, d := range deps {
		d = strings.TrimSpace(d)
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

// normalizeWorkflowSteps 校验并规范化用户提交的步骤：ID 稳定且唯一、依赖存在且无环、
// 条件可编译、输出 Schema 合法、重试/超时在范围内。depends_on 省略（nil）时兼容旧版顺序链。
func normalizeWorkflowSteps(steps []WorkflowStep) ([]WorkflowStep, error) {
	if len(steps) == 0 {
		return nil, errors.New("至少添加一个步骤")
	}
	if len(steps) > workflowMaxSteps {
		return nil, fmt.Errorf("一个工作流最多 %d 步", workflowMaxSteps)
	}
	cleaned := make([]WorkflowStep, len(steps))
	used := map[string]bool{}
	for i := range steps {
		st := steps[i]
		st.Name = strings.TrimSpace(st.Name)
		st.Prompt = strings.TrimSpace(st.Prompt)
		if st.Name == "" {
			st.Name = fmt.Sprintf("步骤 %d", i+1)
		}
		if len([]rune(st.Name)) > 40 {
			return nil, fmt.Errorf("第 %d 步名称最多 40 字", i+1)
		}
		if st.Prompt == "" {
			return nil, fmt.Errorf("第 %d 步还没有写任务说明", i+1)
		}
		if len([]rune(st.Prompt)) > 8000 {
			return nil, fmt.Errorf("第 %d 步任务说明最多 8000 字", i+1)
		}
		st.ID = strings.TrimSpace(st.ID)
		if st.ID == "" {
			st.ID = nextWorkflowStepID(used, i+1)
		}
		if !workflowStepIDRe.MatchString(st.ID) {
			return nil, fmt.Errorf("第 %d 步 ID「%s」不合法：需以字母开头，只能包含字母、数字、下划线或连字符，最多 32 个字符", i+1, st.ID)
		}
		if used[st.ID] {
			return nil, fmt.Errorf("第 %d 步 ID「%s」重复", i+1, st.ID)
		}
		used[st.ID] = true
		st.When = strings.TrimSpace(st.When)
		if utf8.RuneCountInString(st.When) > workflowMaxWhenLength {
			return nil, fmt.Errorf("第 %d 步条件表达式最多 %d 字", i+1, workflowMaxWhenLength)
		}
		if st.Retry < 0 || st.Retry > workflowMaxRetry {
			return nil, fmt.Errorf("第 %d 步失败重试次数需在 0–%d 之间", i+1, workflowMaxRetry)
		}
		if st.RetryDelaySeconds < 0 || st.RetryDelaySeconds > workflowMaxRetryDelay {
			return nil, fmt.Errorf("第 %d 步重试间隔需在 0–%d 秒之间", i+1, workflowMaxRetryDelay)
		}
		if st.TimeoutSeconds < 0 || st.TimeoutSeconds > workflowMaxStepTimeout {
			return nil, fmt.Errorf("第 %d 步超时需在 0–%d 秒之间", i+1, workflowMaxStepTimeout)
		}
		st.OutputSchema = strings.TrimSpace(st.OutputSchema)
		if len(st.OutputSchema) > workflowMaxOutputSchema {
			return nil, fmt.Errorf("第 %d 步输出 Schema 最多 %d KB", i+1, workflowMaxOutputSchema/1024)
		}
		if st.OutputSchema != "" {
			if _, err := compileWorkflowSchema(st.OutputSchema); err != nil {
				return nil, fmt.Errorf("第 %d 步输出 Schema 无效：%v", i+1, err)
			}
		}
		cleaned[i] = st
	}
	// 依赖在全部 ID 确定后再解析，允许任意顺序引用；nil 表示旧版未提供该字段，保持顺序链。
	for i := range cleaned {
		st := &cleaned[i]
		if st.DependsOn == nil {
			if i == 0 {
				st.DependsOn = []string{}
			} else {
				st.DependsOn = []string{cleaned[i-1].ID}
			}
			continue
		}
		deps := cleanWorkflowStepDeps(st.DependsOn)
		for _, d := range deps {
			if d == st.ID {
				return nil, fmt.Errorf("第 %d 步「%s」不能依赖自己", i+1, st.Name)
			}
			if !used[d] {
				return nil, fmt.Errorf("第 %d 步「%s」依赖了不存在的步骤「%s」", i+1, st.Name, d)
			}
		}
		st.DependsOn = deps
	}
	if err := validateWorkflowDAG(cleaned); err != nil {
		return nil, err
	}
	sample := workflowConditionSampleEnv(cleaned)
	for i := range cleaned {
		if cleaned[i].When == "" {
			continue
		}
		if _, err := compileWorkflowCondition(cleaned[i].When, sample); err != nil {
			return nil, fmt.Errorf("第 %d 步条件表达式无效：%v", i+1, err)
		}
	}
	return cleaned, nil
}

// validateWorkflowDAG 用 Kahn 拓扑排序检查循环依赖。
func validateWorkflowDAG(steps []WorkflowStep) error {
	byID := make(map[string]WorkflowStep, len(steps))
	for _, st := range steps {
		byID[st.ID] = st
	}
	indeg := make(map[string]int, len(steps))
	next := make(map[string][]string, len(steps))
	for _, st := range steps {
		indeg[st.ID] += 0
		for _, dep := range st.DependsOn {
			if _, ok := byID[dep]; !ok {
				return fmt.Errorf("步骤「%s」依赖了不存在的步骤「%s」", st.Name, dep)
			}
			indeg[st.ID]++
			next[dep] = append(next[dep], st.ID)
		}
	}
	queue := make([]string, 0, len(steps))
	for _, st := range steps {
		if indeg[st.ID] == 0 {
			queue = append(queue, st.ID)
		}
	}
	seen := 0
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		seen++
		for _, nxt := range next[id] {
			indeg[nxt]--
			if indeg[nxt] == 0 {
				queue = append(queue, nxt)
			}
		}
	}
	if seen != len(steps) {
		return errors.New("步骤依赖存在循环，请检查 depends_on")
	}
	return nil
}

// workflowAncestors 返回步骤 idx 的直接与间接上游步骤索引。
func workflowAncestors(steps []WorkflowStep, idx int) map[int]bool {
	byID := make(map[string]int, len(steps))
	for i, st := range steps {
		byID[st.ID] = i
	}
	out := map[int]bool{}
	var walk func(id string)
	walk = func(id string) {
		for _, dep := range steps[byID[id]].DependsOn {
			j, ok := byID[dep]
			if !ok || out[j] {
				continue
			}
			out[j] = true
			walk(dep)
		}
	}
	walk(steps[idx].ID)
	return out
}

// workflowDepsTerminal 判断所有依赖步骤是否都进入终态。
func workflowDepsTerminal(st WorkflowStep, results []WorkflowStepResult) bool {
	byID := make(map[string]WorkflowStepResult, len(results))
	for _, r := range results {
		byID[r.ID] = r
	}
	for _, dep := range st.DependsOn {
		r, ok := byID[dep]
		if !ok || !isWorkflowTerminal(r.Status) {
			return false
		}
	}
	return true
}

// workflowBlockedDependency 在步骤没有显式 when 时，只要任一依赖不是 done 就跳过该步，
// 防止失败分支的下游继续误跑；显式 when 可以自行处理失败依赖（例如兜底/合并分支）。
func workflowBlockedDependency(st WorkflowStep, results []WorkflowStepResult) string {
	byID := make(map[string]WorkflowStepResult, len(results))
	for _, r := range results {
		byID[r.ID] = r
	}
	for _, dep := range st.DependsOn {
		r, ok := byID[dep]
		if !ok {
			return fmt.Sprintf("依赖步骤「%s」不存在", dep)
		}
		if r.Status != "done" {
			label := r.Name
			if label == "" {
				label = dep
			}
			return fmt.Sprintf("依赖步骤「%s」未完成（%s）", label, workflowStepStatusLabel(r.Status))
		}
	}
	return ""
}

func workflowStepStatusLabel(status string) string {
	switch status {
	case "done":
		return "完成"
	case "error":
		return "失败"
	case "cancelled":
		return "已停止"
	case "skipped":
		return "已跳过"
	case "running":
		return "执行中"
	case "approved":
		return "已确认"
	default:
		return "待执行"
	}
}

func workflowConditionSampleEnv(steps []WorkflowStep) map[string]any {
	stepEnv := map[string]any{}
	for _, st := range steps {
		stepEnv[st.ID] = map[string]any{"status": "pending", "output": "", "error": "", "skipped_reason": "", "attempts": 0}
	}
	return map[string]any{"input": "", "inputs": map[string]any{}, "steps": stepEnv}
}

func buildWorkflowConditionEnv(wf store.Workflow, input string, results []WorkflowStepResult) map[string]any {
	var parsed any
	if strings.TrimSpace(input) != "" {
		if err := json.Unmarshal([]byte(input), &parsed); err != nil {
			parsed = nil
		}
	}
	stepEnv := map[string]any{}
	for _, r := range results {
		stepEnv[r.ID] = map[string]any{
			"status": r.Status, "output": r.Result, "error": r.Error,
			"skipped_reason": r.SkippedReason, "attempts": r.Attempts,
		}
	}
	return map[string]any{
		"workflow": map[string]any{"name": wf.Name, "description": wf.Description},
		"input":    input,
		"inputs":   parsed,
		"steps":    stepEnv,
	}
}

func workflowExprString(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

func workflowExprStepField(env map[string]any, id, field string) any {
	steps, _ := env["steps"].(map[string]any)
	if steps == nil {
		return nil
	}
	m, _ := steps[id].(map[string]any)
	if m == nil {
		return nil
	}
	return m[field]
}

func workflowExprOptions(env map[string]any) []expr.Option {
	return []expr.Option{
		expr.Env(env),
		expr.AsBool(),
		expr.DisableAllBuiltins(),
		expr.AllowUndefinedVariables(),
		expr.MaxNodes(200),
		expr.Function("stepStatus", func(p ...any) (any, error) {
			if len(p) == 0 {
				return "", nil
			}
			return workflowExprString(workflowExprStepField(env, workflowExprString(p[0]), "status")), nil
		}),
		expr.Function("stepOutput", func(p ...any) (any, error) {
			if len(p) == 0 {
				return "", nil
			}
			return workflowExprString(workflowExprStepField(env, workflowExprString(p[0]), "output")), nil
		}),
		expr.Function("stepError", func(p ...any) (any, error) {
			if len(p) == 0 {
				return "", nil
			}
			return workflowExprString(workflowExprStepField(env, workflowExprString(p[0]), "error")), nil
		}),
		expr.Function("stepDone", func(p ...any) (any, error) {
			if len(p) == 0 {
				return false, nil
			}
			return workflowExprString(workflowExprStepField(env, workflowExprString(p[0]), "status")) == "done", nil
		}),
		expr.Function("hasPrefix", func(p ...any) (any, error) {
			if len(p) < 2 {
				return false, nil
			}
			return strings.HasPrefix(workflowExprString(p[0]), workflowExprString(p[1])), nil
		}),
		expr.Function("hasSuffix", func(p ...any) (any, error) {
			if len(p) < 2 {
				return false, nil
			}
			return strings.HasSuffix(workflowExprString(p[0]), workflowExprString(p[1])), nil
		}),
		expr.Function("lower", func(p ...any) (any, error) {
			if len(p) == 0 {
				return "", nil
			}
			return strings.ToLower(workflowExprString(p[0])), nil
		}),
		expr.Function("upper", func(p ...any) (any, error) {
			if len(p) == 0 {
				return "", nil
			}
			return strings.ToUpper(workflowExprString(p[0])), nil
		}),
		expr.Function("trim", func(p ...any) (any, error) {
			if len(p) == 0 {
				return "", nil
			}
			return strings.TrimSpace(workflowExprString(p[0])), nil
		}),
		expr.Function("length", func(p ...any) (any, error) {
			if len(p) == 0 || p[0] == nil {
				return 0, nil
			}
			switch v := p[0].(type) {
			case string:
				return utf8.RuneCountInString(v), nil
			case []any:
				return len(v), nil
			case map[string]any:
				return len(v), nil
			default:
				return utf8.RuneCountInString(fmt.Sprint(v)), nil
			}
		}),
		expr.Function("match", func(p ...any) (any, error) {
			if len(p) < 2 {
				return false, nil
			}
			re, err := regexp.Compile(workflowExprString(p[1]))
			if err != nil {
				return false, fmt.Errorf("正则表达式无效：%v", err)
			}
			return re.MatchString(workflowExprString(p[0])), nil
		}),
	}
}

func compileWorkflowCondition(condition string, env map[string]any) (*vm.Program, error) {
	opts := workflowExprOptions(env)
	program, err := expr.Compile(condition, opts...)
	if err != nil {
		return nil, err
	}
	return program, nil
}

func evalWorkflowCondition(condition string, env map[string]any) (bool, error) {
	program, err := compileWorkflowCondition(condition, env)
	if err != nil {
		return false, err
	}
	out, err := expr.Run(program, env)
	if err != nil {
		return false, err
	}
	b, ok := out.(bool)
	if !ok {
		return false, errors.New("条件表达式的结果不是布尔值")
	}
	return b, nil
}

func compileWorkflowSchema(raw string) (*jsonschema.Resolved, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal([]byte(raw), &schema); err != nil {
		return nil, fmt.Errorf("不是合法的 JSON Schema 对象：%v", err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("校验 Schema 失败：%v", err)
	}
	return resolved, nil
}

func validateWorkflowRunInput(rawSchema, input string) error {
	rawSchema = strings.TrimSpace(rawSchema)
	if rawSchema == "" {
		return nil
	}
	resolved, err := compileWorkflowSchema(rawSchema)
	if err != nil {
		return fmt.Errorf("工作流输入 Schema 无效：%v", err)
	}
	var value any
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		// 空输入按空对象处理，方便 schema 使用 type=object 并声明可选字段。
		value = map[string]any{}
	} else if err := json.Unmarshal([]byte(trimmed), &value); err != nil {
		return errors.New("启动输入需要是合法 JSON（工作流配置了输入 Schema）")
	}
	if err := resolved.Validate(value); err != nil {
		return fmt.Errorf("启动输入不符合输入 Schema：%v", err)
	}
	return nil
}

// extractWorkflowJSON 从模型输出中提取 JSON 值：支持纯 JSON、Markdown 代码块以及前后带说明文字的情况。
func extractWorkflowJSON(raw string) (any, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("输出为空")
	}
	try := func(s string) (any, bool) {
		var v any
		if err := json.Unmarshal([]byte(strings.TrimSpace(s)), &v); err == nil {
			return v, true
		}
		return nil, false
	}
	if v, ok := try(trimmed); ok {
		return v, nil
	}
	// 去掉 ```json / ``` 代码块围栏。
	if strings.HasPrefix(trimmed, "```") {
		body := strings.TrimPrefix(trimmed, "```")
		if idx := strings.IndexByte(body, '\n'); idx >= 0 {
			body = body[idx+1:]
		}
		if idx := strings.LastIndex(body, "```"); idx >= 0 {
			body = body[:idx]
		}
		if v, ok := try(body); ok {
			return v, nil
		}
	}
	// 从首个 { 或 [ 到最后一个 } 或 ] 尝试提取，覆盖模型前后附带解释的情况。
	startObj := strings.IndexByte(trimmed, '{')
	startArr := strings.IndexByte(trimmed, '[')
	start := startObj
	if start < 0 || (startArr >= 0 && startArr < start) {
		start = startArr
	}
	if start >= 0 {
		endObj := strings.LastIndexByte(trimmed, '}')
		endArr := strings.LastIndexByte(trimmed, ']')
		end := endObj
		if end < 0 || (endArr >= 0 && endArr > end) {
			end = endArr
		}
		if end > start {
			if v, ok := try(trimmed[start : end+1]); ok {
				return v, nil
			}
		}
	}
	return nil, errors.New("输出不是合法 JSON")
}

func validateWorkflowOutput(rawSchema string, resolved *jsonschema.Resolved, result string) error {
	if strings.TrimSpace(rawSchema) == "" {
		return nil
	}
	if resolved == nil {
		var err error
		resolved, err = compileWorkflowSchema(rawSchema)
		if err != nil {
			return fmt.Errorf("输出 Schema 无效：%v", err)
		}
	}
	value, err := extractWorkflowJSON(result)
	if err != nil {
		return fmt.Errorf("输出不符合输出 Schema：%v", err)
	}
	if err := resolved.Validate(value); err != nil {
		return fmt.Errorf("输出不符合输出 Schema：%v", err)
	}
	return nil
}

// ---------- DAG 执行 ----------

type workflowAttemptEvent struct {
	Index            int
	Attempt          int
	Final            bool
	Cancelled        bool
	Task             store.AgentTask
	Err              error
	StartedAt        int64
	FinishedAt       int64
	DurationMs       int64
	Model            string
	PromptTokens     int
	CompletionTokens int
	CostMicro        int64
}

func (a *API) releaseWorkflowActiveRun(runID int64, released *bool) {
	if released == nil || *released {
		return
	}
	wfActiveMu.Lock()
	delete(wfActiveRuns, runID)
	wfActiveMu.Unlock()
	*released = true
}

func (a *API) runWorkflowStepWorker(u store.User, wf store.Workflow, run store.WorkflowRun, runID int64, idx int, st WorkflowStep, am agentModel, prompt, mode string, outSchema *jsonschema.Resolved, events chan<- workflowAttemptEvent) {
	maxAttempts := 1 + st.Retry
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		started := time.Now().Unix()
		startedMs := time.Now().UnixMilli()
		task, err := a.runWorkflowStepTask(u, am, run, st.Name, prompt, mode, runID, st.TimeoutSeconds)
		finishedMs := time.Now().UnixMilli()
		finished := time.Now().Unix()
		if finishedMs < startedMs {
			finishedMs = startedMs
		}
		durationMs := finishedMs - startedMs
		cancelled := false
		var failure error
		if err != nil {
			failure = err
		}
		if task.Status == "cancelled" || (err != nil && strings.Contains(err.Error(), "运行已停止")) {
			cancelled = true
		}
		if failure == nil && !cancelled {
			if task.Status != "done" {
				msg := strings.TrimSpace(task.Error)
				if msg == "" {
					msg = "步骤没有正常完成"
				}
				failure = errors.New(msg)
			} else if outSchema != nil {
				if verr := validateWorkflowOutput(st.OutputSchema, outSchema, task.Result); verr != nil {
					failure = verr
				}
			}
		}
		final := cancelled || failure == nil || attempt >= maxAttempts
		// 每次尝试记录独立步骤日志：Token 取任务 usage 事件（BYOK 也可见），费用取平台用量账本。
		promptTokens, completionTokens := workflowTaskEventUsage(task)
		ledgerPrompt, ledgerCompletion, costMicro := 0, 0, int64(0)
		if strings.TrimSpace(task.SessionID) != "" {
			ledgerPrompt, ledgerCompletion, costMicro, _ = a.st.SessionUsage(u.ID, task.SessionID)
		}
		if promptTokens == 0 && completionTokens == 0 {
			promptTokens, completionTokens = ledgerPrompt, ledgerCompletion
		}
		modelLabel := strings.TrimSpace(task.ModelName)
		if modelLabel == "" {
			modelLabel = strings.TrimSpace(task.Model)
		}
		if modelLabel == "" {
			modelLabel = strings.TrimSpace(am.Name)
		}
		logStatus := "done"
		logErr := ""
		if cancelled {
			logStatus = "cancelled"
			logErr = "运行已停止"
			if failure != nil {
				logErr = failure.Error()
			}
		} else if failure != nil {
			logStatus = "error"
			logErr = failure.Error()
		}
		_, _ = a.st.AddWorkflowStepLog(store.WorkflowStepLog{
			RunID: runID, WorkflowID: wf.ID, UserID: u.ID, StepIndex: idx, StepID: st.ID, Attempt: attempt,
			Status: logStatus, TaskID: task.ID, SessionID: task.SessionID, Model: modelLabel,
			PromptTokens: promptTokens, CompletionTokens: completionTokens, CostMicro: costMicro,
			StartedAt: started, FinishedAt: finished, DurationMs: durationMs, Error: logErr,
		})
		events <- workflowAttemptEvent{
			Index: idx, Attempt: attempt, Final: final, Cancelled: cancelled,
			Task: task, Err: failure, StartedAt: started, FinishedAt: finished,
			DurationMs: durationMs, Model: modelLabel, PromptTokens: promptTokens, CompletionTokens: completionTokens, CostMicro: costMicro,
		}
		if final || cancelled {
			return
		}
		// 重试前等待，期间响应取消，避免运行停止后还继续发新任务。
		if st.RetryDelaySeconds > 0 {
			deadline := time.Now().Add(time.Duration(st.RetryDelaySeconds) * time.Second)
			for time.Now().Before(deadline) {
				if cur, gerr := a.st.GetWorkflowRun(u.ID, runID); gerr != nil || cur.Status == "cancelled" {
					events <- workflowAttemptEvent{Index: idx, Attempt: attempt, Final: true, Cancelled: true, Task: task, StartedAt: started, FinishedAt: time.Now().Unix(), DurationMs: durationMs, Model: modelLabel, PromptTokens: promptTokens, CompletionTokens: completionTokens, CostMicro: costMicro}
					return
				}
				time.Sleep(200 * time.Millisecond)
			}
		}
		if cur, gerr := a.st.GetWorkflowRun(u.ID, runID); gerr != nil || cur.Status == "cancelled" {
			events <- workflowAttemptEvent{Index: idx, Attempt: attempt, Final: true, Cancelled: true, Task: task, StartedAt: started, FinishedAt: time.Now().Unix(), DurationMs: durationMs, Model: modelLabel, PromptTokens: promptTokens, CompletionTokens: completionTokens, CostMicro: costMicro}
			return
		}
	}
}

func (a *API) executeWorkflowDAG(u store.User, wf store.Workflow, runID int64) {
	wfActiveMu.Lock()
	if wfActiveRuns[runID] {
		wfActiveMu.Unlock()
		return
	}
	wfActiveRuns[runID] = true
	wfActiveMu.Unlock()
	released := false
	defer a.releaseWorkflowActiveRun(runID, &released)

	run, err := a.st.GetWorkflowRun(u.ID, runID)
	if err != nil || run.Status == "cancelled" || run.Status == "done" || run.Status == "error" {
		return
	}
	// 运行时使用本次运行创建时的工作流快照，之后编辑流程不会改变等待确认/重跑中的执行语义。
	wf = workflowWithRunSnapshot(wf, run)
	steps, err := parseWorkflowSteps(wf.StepsJSON)
	if err != nil || len(steps) == 0 {
		msg := "工作流步骤损坏，请重新编辑保存"
		now := time.Now().Unix()
		_ = a.st.UpdateWorkflowRun(runID, "error", 0, -1, run.StepsJSON, msg, now, now)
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

	outSchemas := make([]*jsonschema.Resolved, len(steps))
	for i := range steps {
		if strings.TrimSpace(steps[i].OutputSchema) == "" {
			continue
		}
		resolved, serr := compileWorkflowSchema(steps[i].OutputSchema)
		if serr != nil {
			now := time.Now().Unix()
			results[i].Status = "error"
			results[i].Error = "输出 Schema 无效：" + serr.Error()
			results[i].FinishedAt = now
			a.recordWorkflowLog(u.ID, wf.ID, runID, i, steps[i], 0, "error", "", 0, 0, 0, now, now, 0, results[i].Error, "")
			msg := fmt.Sprintf("第 %d 步「%s」失败：%s", i+1, steps[i].Name, results[i].Error)
			a.releaseWorkflowActiveRun(runID, &released)
			_ = a.st.UpdateWorkflowRun(runID, "error", i, -1, marshalWorkflowResults(results), msg, startedAt, now)
			a.notifyWorkflowTerminal(u, wf, "error", msg)
			return
		}
		outSchemas[i] = resolved
	}

	maxParallel := wf.MaxParallel
	if maxParallel <= 0 {
		maxParallel = 4
	}
	if maxParallel > workflowMaxParallel {
		maxParallel = workflowMaxParallel
	}
	if run.Status == "queued" {
		_ = a.st.UpdateWorkflowRun(runID, "running", run.CurrentStep, -1, marshalWorkflowResults(results), "", startedAt, 0)
	}
	events := make(chan workflowAttemptEvent, len(steps)*4+8)
	inFlight := map[int]bool{}
	awaiting := map[int]bool{}
	active := 0
	lastCurrent := run.CurrentStep

	for {
		cur, gerr := a.st.GetWorkflowRun(u.ID, runID)
		if gerr != nil || cur.Status == "cancelled" || cur.Status == "done" || cur.Status == "error" {
			return
		}
		changed := false
		launchable := make([]int, 0, len(steps))
		for i := range steps {
			if inFlight[i] || awaiting[i] {
				continue
			}
			rs := results[i].Status
			if isWorkflowTerminal(rs) {
				continue
			}
			if !workflowDepsTerminal(steps[i], results) {
				continue
			}
			if rs == "approved" {
				launchable = append(launchable, i)
				continue
			}
			if rs != "pending" {
				continue
			}
			if steps[i].When != "" {
				env := buildWorkflowConditionEnv(wf, run.Input, results)
				ok, evalErr := evalWorkflowCondition(steps[i].When, env)
				if evalErr != nil {
					now := time.Now().Unix()
					results[i].Status = "error"
					results[i].Error = "条件表达式求值失败：" + evalErr.Error()
					results[i].FinishedAt = now
					a.recordWorkflowLog(u.ID, wf.ID, runID, i, steps[i], 0, "error", "", 0, 0, 0, now, now, 0, results[i].Error, "")
					changed = true
					continue
				}
				if !ok {
					now := time.Now().Unix()
					results[i].Status = "skipped"
					results[i].SkippedReason = "运行条件不满足"
					results[i].FinishedAt = now
					a.recordWorkflowLog(u.ID, wf.ID, runID, i, steps[i], 0, "skipped", "", 0, 0, 0, now, now, 0, "", results[i].SkippedReason)
					changed = true
					continue
				}
			} else if reason := workflowBlockedDependency(steps[i], results); reason != "" {
				now := time.Now().Unix()
				results[i].Status = "skipped"
				results[i].SkippedReason = reason
				results[i].FinishedAt = now
				a.recordWorkflowLog(u.ID, wf.ID, runID, i, steps[i], 0, "skipped", "", 0, 0, 0, now, now, 0, "", reason)
				changed = true
				continue
			}
			if steps[i].ApprovalBefore {
				awaiting[i] = true
				changed = true
				continue
			}
			launchable = append(launchable, i)
		}

		for _, i := range launchable {
			if active >= maxParallel {
				break
			}
			if inFlight[i] || isWorkflowTerminal(results[i].Status) || results[i].Status == "running" {
				continue
			}
			am, merr := a.resolveAgentModel(u, "")
			if merr != nil {
				results[i].Status = "error"
				results[i].Error = merr.Error()
				results[i].FinishedAt = time.Now().Unix()
				changed = true
				continue
			}
			mode := "auto"
			if steps[i].PlanOnly {
				mode = "plan"
			}
			prompt := buildWorkflowPrompt(wf, steps, results, i, run.Input)
			if results[i].StartedAt == 0 {
				results[i].StartedAt = time.Now().Unix()
			}
			results[i].Status = "running"
			results[i].Error = ""
			results[i].FinishedAt = 0
			inFlight[i] = true
			active++
			lastCurrent = i
			changed = true
			go a.runWorkflowStepWorker(u, wf, run, runID, i, steps[i], am, prompt, mode, outSchemas[i], events)
		}

		waitIdx := -1
		for i := range steps {
			if awaiting[i] && !isWorkflowTerminal(results[i].Status) {
				waitIdx = i
				break
			}
		}

		if active == 0 {
			if waitIdx >= 0 {
				results[waitIdx].Status = "pending"
				// 先释放执行占位再写 waiting：用户看到等待状态立刻确认时，新协程不会被误判为重复执行。
				a.releaseWorkflowActiveRun(runID, &released)
				_ = a.st.UpdateWorkflowRun(runID, "waiting", waitIdx, waitIdx, marshalWorkflowResults(results), "", startedAt, 0)
				a.notifyUserTo(u.ID, fmt.Sprintf("工作流「%s」等待确认：第 %d 步「%s」", firstLine(wf.Name, 40), waitIdx+1, steps[waitIdx].Name), "/automation?tab=workflows", false)
				return
			}
			finished := time.Now().Unix()
			finalStatus, errText := "done", ""
			firstErr := ""
			cancelled := false
			for i := range results {
				if results[i].Status == "error" && firstErr == "" {
					firstErr = fmt.Sprintf("第 %d 步「%s」失败：%s", i+1, steps[i].Name, results[i].Error)
				}
				if results[i].Status == "cancelled" {
					cancelled = true
				}
			}
			if cancelled {
				finalStatus = "cancelled"
				errText = "步骤已取消"
			} else if firstErr != "" {
				finalStatus = "error"
				errText = firstErr
			}
			a.releaseWorkflowActiveRun(runID, &released)
			_ = a.st.UpdateWorkflowRun(runID, finalStatus, len(steps), -1, marshalWorkflowResults(results), errText, startedAt, finished)
			a.notifyWorkflowTerminal(u, wf, finalStatus, errText)
			return
		}

		if changed {
			_ = a.st.UpdateWorkflowRun(runID, "running", lastCurrent, -1, marshalWorkflowResults(results), "", startedAt, 0)
		}

		ev := <-events
		if ev.Final {
			active--
			delete(inFlight, ev.Index)
		}
		r := &results[ev.Index]
		if ev.StartedAt > 0 && r.StartedAt == 0 {
			r.StartedAt = ev.StartedAt
		}
		newAttempt := ev.Attempt > r.Attempts
		if newAttempt {
			r.Attempts = ev.Attempt
			r.DurationMs += ev.DurationMs
			r.PromptTokens += ev.PromptTokens
			r.CompletionTokens += ev.CompletionTokens
			r.CostMicro += ev.CostMicro
		}
		if ev.Model != "" {
			r.Model = ev.Model
		}
		if ev.Task.ID != "" {
			r.TaskID = ev.Task.ID
		}
		if ev.Task.SessionID != "" {
			r.SessionID = ev.Task.SessionID
		}
		if ev.Task.Result != "" {
			r.Result = ev.Task.Result
		}
		if ev.Final {
			if ev.FinishedAt > 0 {
				r.FinishedAt = ev.FinishedAt
			} else {
				r.FinishedAt = time.Now().Unix()
			}
			if ev.Cancelled {
				r.Status = "cancelled"
				if r.Error == "" && ev.Err != nil {
					r.Error = ev.Err.Error()
				}
			} else if ev.Err != nil {
				r.Status = "error"
				r.Error = ev.Err.Error()
			} else {
				r.Status = "done"
				r.Error = ""
				r.Result = ev.Task.Result
			}
		} else {
			// 还有重试机会：保持执行中，UI 可通过 attempts 看到已尝试次数。
			r.Status = "running"
		}
		_ = a.st.UpdateWorkflowRun(runID, "running", lastCurrent, -1, marshalWorkflowResults(results), "", startedAt, 0)
	}
}
