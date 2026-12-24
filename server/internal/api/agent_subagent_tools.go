package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"badseed.local/internal/store"
)

// agentSubtaskRuns 跟踪当前进程内正在运行的后台子智能体，用于等待结果与取消；
// 持久化状态在 agent_subtasks 表，进程重启后活跃记录会被标记为中断。
var agentSubtaskRuns sync.Map // subtaskID -> *agentSubtaskRun

type agentSubtaskRun struct {
	cancel       context.CancelFunc
	done         chan struct{}
	parentTaskID string
}

func subtaskTerminal(status string) bool {
	return status == "done" || status == "error" || status == "cancelled"
}

func (a *API) startAgentSubtask(parent context.Context, parentTaskID string, u store.User, root string, am agentModel, desc, prompt, modelID string, writable bool, maxRounds, timeoutSeconds int, onUsage func(prompt, completion int)) (store.AgentSubtask, error) {
	subModel, merr := a.resolveSubagentModel(u, am, modelID)
	if merr != nil {
		return store.AgentSubtask{}, merr
	}
	opts := normalizeSubagentOptions(writable, subagentRunOptions{MaxRounds: maxRounds, Timeout: time.Duration(timeoutSeconds) * time.Second})
	desc = strings.TrimSpace(desc)
	if desc == "" {
		desc = "子任务"
	}
	mode := "read"
	if writable {
		mode = "write"
	}
	modelIDActual := strings.TrimSpace(subModel.ID)
	modelName := strings.TrimSpace(subModel.Name)
	if modelName == "" {
		modelName = modelIDActual
	}
	sub, err := a.st.CreateAgentSubtask(u.ID, parentTaskID, truncRunes(desc, 200), prompt, mode, modelIDActual, modelName, opts.MaxRounds)
	if err != nil {
		return store.AgentSubtask{}, err
	}
	runCtx, cancel := context.WithTimeout(parent, opts.Timeout)
	run := &agentSubtaskRun{cancel: cancel, done: make(chan struct{}), parentTaskID: parentTaskID}
	agentSubtaskRuns.Store(sub.ID, run)
	go func() {
		defer agentSubtaskRuns.Delete(sub.ID)
		defer close(run.done)
		defer func() {
			if rec := recover(); rec != nil {
				_ = a.st.FinishAgentSubtask(sub.ID, "error", "", fmt.Sprintf("子智能体执行异常：%v", rec), 0, 0, 0)
			}
		}()
		_ = a.st.StartAgentSubtask(sub.ID)
		res := a.runSubagentWithOptions(runCtx, u, root, subModel, prompt, "", writable, opts)
		if onUsage != nil {
			onUsage(res.Usage.PromptTokens, res.Usage.CompletionTokens)
		}
		status := "done"
		resultText := ""
		errText := ""
		if res.Outcome.IsError {
			status = "error"
			errText = strings.TrimSpace(res.Outcome.Output)
			if errText == "" {
				errText = "子智能体执行失败"
			}
		}
		if runCtx.Err() != nil {
			if parent.Err() != nil || errors.Is(runCtx.Err(), context.Canceled) {
				status = "cancelled"
				errText = "子智能体已取消"
			} else if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
				status = "error"
				errText = "子智能体运行超时，已中止"
			}
		}
		if status == "done" {
			resultText = truncRunes(res.Outcome.Output, 12000)
		}
		_ = a.st.FinishAgentSubtask(sub.ID, status, resultText, truncRunes(errText, 4000), res.Rounds, res.Usage.PromptTokens, res.Usage.CompletionTokens)
	}()
	return sub, nil
}

func cancelSubtaskRun(id string) bool {
	if v, ok := agentSubtaskRuns.Load(id); ok {
		if run, ok := v.(*agentSubtaskRun); ok {
			run.cancel()
			return true
		}
	}
	return false
}

func (a *API) findSubtaskForParent(u store.User, parentTaskID, id string) (store.AgentSubtask, error) {
	sub, err := a.st.GetAgentSubtask(u.ID, id)
	if err != nil {
		return store.AgentSubtask{}, errors.New("子智能体任务不存在")
	}
	if sub.ParentTaskID != parentTaskID {
		return store.AgentSubtask{}, errors.New("该子智能体不属于当前任务")
	}
	return sub, nil
}

// waitSubtask 等待某个子智能体进入终态；已结束的直接返回库中结果。
func (a *API) waitSubtask(ctx context.Context, u store.User, parentTaskID, id string) (store.AgentSubtask, error) {
	sub, err := a.findSubtaskForParent(u, parentTaskID, id)
	if err != nil {
		return sub, err
	}
	noRunTicks := 0
	for {
		if subtaskTerminal(sub.Status) {
			return sub, nil
		}
		if ctx.Err() != nil {
			return sub, errors.New("主任务已结束或取消，停止等待子智能体")
		}
		if v, ok := agentSubtaskRuns.Load(id); ok {
			if run, ok := v.(*agentSubtaskRun); ok {
				select {
				case <-run.done:
					noRunTicks = 0
				case <-ctx.Done():
					return sub, errors.New("主任务已结束或取消，停止等待子智能体")
				case <-time.After(300 * time.Millisecond):
				}
			}
		} else {
			// 理论上创建后马上会注册运行记录；若持续找不到且状态仍在运行，说明执行协程已丢失。
			noRunTicks++
			if noRunTicks >= 6 {
				return sub, errors.New("子智能体未在运行（可能已中断），请稍后查看状态")
			}
			select {
			case <-ctx.Done():
				return sub, errors.New("主任务已结束或取消，停止等待子智能体")
			case <-time.After(150 * time.Millisecond):
			}
		}
		next, gerr := a.st.GetAgentSubtask(u.ID, id)
		if gerr != nil {
			return sub, errors.New("读取子智能体状态失败")
		}
		sub = next
	}
}

// cancelSubtask 取消一个子智能体并等待其退出，返回最新状态与提示语。
func (a *API) cancelSubtask(ctx context.Context, u store.User, parentTaskID, id string) (store.AgentSubtask, string, error) {
	sub, err := a.findSubtaskForParent(u, parentTaskID, id)
	if err != nil {
		return sub, "", err
	}
	if subtaskTerminal(sub.Status) {
		return sub, "子智能体已处于终态（" + sub.Status + "），无需取消", nil
	}
	canceled := cancelSubtaskRun(id)
	if canceled {
		deadline := time.NewTimer(2 * time.Second)
		defer deadline.Stop()
		if v, ok := agentSubtaskRuns.Load(id); ok {
			if run, ok := v.(*agentSubtaskRun); ok {
				select {
				case <-run.done:
				case <-deadline.C:
				case <-ctx.Done():
				}
			}
		}
	}
	fresh, gerr := a.st.GetAgentSubtask(u.ID, id)
	if gerr == nil {
		sub = fresh
	}
	if !subtaskTerminal(sub.Status) {
		_ = a.st.FinishAgentSubtask(sub.ID, "cancelled", "", "用户取消", sub.Rounds, sub.PromptTokens, sub.CompletionTokens)
		if fresh, gerr := a.st.GetAgentSubtask(u.ID, id); gerr == nil {
			sub = fresh
		}
		return sub, "子智能体已取消", nil
	}
	if sub.Status == "cancelled" {
		return sub, "子智能体已取消", nil
	}
	if !canceled {
		return sub, "子智能体执行记录已中断，已标记为结束（" + sub.Status + "）", nil
	}
	return sub, "子智能体已结束（" + sub.Status + "）", nil
}

// drainAgentSubtasks 在主任务结束或取消时统一取消并等待本任务启动的后台子智能体，防止遗留孤儿协程与进程。
func (a *API) drainAgentSubtasks(parentTaskID string) {
	active, err := a.st.ActiveAgentSubtasks(parentTaskID)
	if err != nil || len(active) == 0 {
		return
	}
	for _, sub := range active {
		cancelSubtaskRun(sub.ID)
	}
	deadline := time.Now().Add(5 * time.Second)
	for _, sub := range active {
		if v, ok := agentSubtaskRuns.Load(sub.ID); ok {
			if run, ok := v.(*agentSubtaskRun); ok {
				remain := time.Until(deadline)
				if remain <= 0 {
					break
				}
				timer := time.NewTimer(remain)
				select {
				case <-run.done:
				case <-timer.C:
				}
				timer.Stop()
			}
		}
	}
	left, err := a.st.ActiveAgentSubtasks(parentTaskID)
	if err != nil {
		return
	}
	for _, sub := range left {
		_ = a.st.FinishAgentSubtask(sub.ID, "cancelled", "", "主任务已结束，子智能体已取消", sub.Rounds, sub.PromptTokens, sub.CompletionTokens)
	}
}

func subagentIDsFromArgs(args map[string]any) []string {
	var ids []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		ids = append(ids, s)
	}
	add(argStr(args, "id"))
	switch v := args["ids"].(type) {
	case []any:
		for _, it := range v {
			if s, ok := it.(string); ok {
				add(s)
			}
		}
	case []string:
		for _, s := range v {
			add(s)
		}
	case string:
		for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '，' || r == ' ' || r == '\n' }) {
			add(part)
		}
	}
	return ids
}

func formatSubtaskLine(sub store.AgentSubtask) string {
	desc := sub.Description
	if desc == "" {
		desc = "子任务"
	}
	model := sub.ModelName
	if model == "" {
		model = sub.Model
	}
	if model == "" {
		model = "当前模型"
	}
	roundPart := ""
	if sub.MaxRounds > 0 {
		roundPart = fmt.Sprintf(" · %d/%d 轮", sub.Rounds, sub.MaxRounds)
	} else if sub.Rounds > 0 {
		roundPart = fmt.Sprintf(" · %d 轮", sub.Rounds)
	}
	tokPart := ""
	if sub.PromptTokens > 0 || sub.CompletionTokens > 0 {
		tokPart = fmt.Sprintf(" · tokens %d/%d", sub.PromptTokens, sub.CompletionTokens)
	}
	return fmt.Sprintf("- [%s] %s · ID %s · %s · %s%s%s", sub.Status, truncRunes(desc, 40), sub.ID, sub.Mode, model, roundPart, tokPart)
}

func formatSubtaskDetail(sub store.AgentSubtask) string {
	var b strings.Builder
	desc := sub.Description
	if desc == "" {
		desc = "子任务"
	}
	fmt.Fprintf(&b, "子智能体任务 %s\n", sub.ID)
	fmt.Fprintf(&b, "状态：%s\n", sub.Status)
	fmt.Fprintf(&b, "描述：%s\n", desc)
	modeLabel := "read（只读调研）"
	if sub.Mode == "write" {
		modeLabel = "write（可写工作区，不能执行 shell/Git 写入）"
	}
	fmt.Fprintf(&b, "模式：%s\n", modeLabel)
	model := sub.ModelName
	if model == "" {
		model = sub.Model
	}
	if model == "" {
		model = "当前模型"
	}
	fmt.Fprintf(&b, "模型：%s\n", model)
	if sub.MaxRounds > 0 {
		fmt.Fprintf(&b, "预算：最多 %d 轮\n", sub.MaxRounds)
	}
	fmt.Fprintf(&b, "已消耗：%d 轮，输入 %d tokens，输出 %d tokens\n", sub.Rounds, sub.PromptTokens, sub.CompletionTokens)
	if sub.Status == "done" && strings.TrimSpace(sub.Result) != "" {
		fmt.Fprintf(&b, "结果：\n%s\n", sub.Result)
	} else if strings.TrimSpace(sub.Error) != "" {
		fmt.Fprintf(&b, "问题：%s\n", sub.Error)
	} else if sub.Status == "queued" || sub.Status == "running" {
		b.WriteString("进度：仍在执行，可用 action=\"status\" 查看，或用 action=\"join\" 等待结果。\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// execTaskTool 统一处理 task 工具的同步执行、后台启动、状态查询、等待、取消与列表。
func (a *API) execTaskTool(ctx context.Context, parentTaskID string, u store.User, root string, am agentModel, args map[string]any, onBackgroundUsage func(prompt, completion int)) (agentToolOutcome, upstreamUsage) {
	action := strings.ToLower(strings.TrimSpace(argStr(args, "action")))
	if action == "" {
		action = "run"
	}
	ids := subagentIDsFromArgs(args)
	switch action {
	case "status", "list":
		if action == "status" && len(ids) > 0 {
			var b strings.Builder
			hadErr := false
			for i, id := range ids {
				sub, err := a.findSubtaskForParent(u, parentTaskID, id)
				if err != nil {
					if len(ids) == 1 {
						return agentToolOutcome{Summary: "子智能体状态", Output: err.Error(), IsError: true}, upstreamUsage{}
					}
					if i > 0 {
						b.WriteString("\n\n")
					}
					fmt.Fprintf(&b, "子智能体 %s：%s", id, err.Error())
					hadErr = true
					continue
				}
				if i > 0 {
					b.WriteString("\n\n")
				}
				b.WriteString(formatSubtaskDetail(sub))
				if sub.Status == "error" || sub.Status == "cancelled" {
					hadErr = true
				}
			}
			return agentToolOutcome{Summary: "子智能体状态", Output: strings.TrimSpace(b.String()), IsError: hadErr}, upstreamUsage{}
		}
		list, err := a.st.ListAgentSubtasks(parentTaskID)
		if err != nil {
			return agentToolOutcome{Summary: "子智能体列表", Output: "读取子智能体列表失败", IsError: true}, upstreamUsage{}
		}
		if len(list) == 0 {
			return agentToolOutcome{Summary: "子智能体列表（0）", Output: "当前任务还没有子智能体（同步或后台）。可用 task 工具启动。"}, upstreamUsage{}
		}
		var b strings.Builder
		fmt.Fprintf(&b, "当前任务共 %d 个子智能体（按创建顺序）：\n", len(list))
		for _, sub := range list {
			b.WriteString(formatSubtaskLine(sub))
			b.WriteByte('\n')
		}
		return agentToolOutcome{Summary: fmt.Sprintf("子智能体列表（%d）", len(list)), Output: strings.TrimRight(b.String(), "\n")}, upstreamUsage{}

	case "join":
		if len(ids) == 0 {
			return agentToolOutcome{Summary: "等待子智能体", Output: "缺少 id 或 ids：请提供要等待的子智能体任务 ID", IsError: true}, upstreamUsage{}
		}
		var b strings.Builder
		hadErr := false
		for i, id := range ids {
			sub, werr := a.waitSubtask(ctx, u, parentTaskID, id)
			if i > 0 {
				b.WriteString("\n\n---\n\n")
			}
			if werr != nil {
				fmt.Fprintf(&b, "子智能体 %s 等待失败：%s", id, werr.Error())
				if sub.ID != "" {
					b.WriteString("\n当前状态：" + sub.Status)
				}
				hadErr = true
				continue
			}
			fmt.Fprintf(&b, "子智能体 %s（%s）状态：%s · %d 轮 · tokens %d/%d\n", sub.ID, truncRunes(sub.Description, 40), sub.Status, sub.Rounds, sub.PromptTokens, sub.CompletionTokens)
			if sub.Status == "done" {
				if strings.TrimSpace(sub.Result) == "" {
					b.WriteString("结果：子智能体没有返回文字结果。")
				} else {
					b.WriteString("结果：\n" + truncRunes(sub.Result, 5000))
				}
			} else {
				if strings.TrimSpace(sub.Error) != "" {
					b.WriteString("问题：" + sub.Error)
				} else {
					b.WriteString("子智能体未成功完成（状态：" + sub.Status + "）")
				}
				hadErr = true
			}
		}
		return agentToolOutcome{Summary: fmt.Sprintf("子智能体结果（%d）", len(ids)), Output: strings.TrimSpace(b.String()), IsError: hadErr}, upstreamUsage{}

	case "cancel":
		if len(ids) == 0 {
			return agentToolOutcome{Summary: "取消子智能体", Output: "缺少 id 或 ids：请提供要取消的子智能体任务 ID", IsError: true}, upstreamUsage{}
		}
		var b strings.Builder
		hadErr := false
		for i, id := range ids {
			sub, msg, cerr := a.cancelSubtask(ctx, u, parentTaskID, id)
			if i > 0 {
				b.WriteByte('\n')
			}
			if cerr != nil {
				fmt.Fprintf(&b, "- %s：%s", id, cerr.Error())
				hadErr = true
				continue
			}
			fmt.Fprintf(&b, "- %s（%s）：%s（当前状态：%s）", sub.ID, truncRunes(sub.Description, 30), msg, sub.Status)
			if sub.Status == "error" {
				hadErr = true
			}
		}
		return agentToolOutcome{Summary: fmt.Sprintf("取消子智能体（%d）", len(ids)), Output: strings.TrimSpace(b.String()), IsError: hadErr}, upstreamUsage{}

	case "run":
		desc := strings.TrimSpace(argStr(args, "description"))
		prompt := strings.TrimSpace(argStr(args, "prompt"))
		if prompt == "" {
			return agentToolOutcome{Summary: "子智能体", Output: "缺少 prompt：请说明要交给子智能体的完整任务", IsError: true}, upstreamUsage{}
		}
		writable := strings.TrimSpace(argStr(args, "mode")) == "write"
		subModelArg := strings.TrimSpace(argStr(args, "model"))
		maxRounds := argInt(args, "max_rounds")
		timeoutSec := argInt(args, "timeout_seconds")
		if desc == "" {
			desc = "子任务"
		}
		if argBool(args, "background") {
			sub, err := a.startAgentSubtask(ctx, parentTaskID, u, root, am, desc, prompt, subModelArg, writable, maxRounds, timeoutSec, onBackgroundUsage)
			if err != nil {
				return agentToolOutcome{Summary: "子智能体 · " + truncRunes(desc, 28) + "（后台）", Output: "启动后台子智能体失败：" + err.Error(), IsError: true}, upstreamUsage{}
			}
			modeLabel := "read 只读调研"
			if writable {
				modeLabel = "write 可写工作区"
			}
			modelLabel := sub.ModelName
			if modelLabel == "" {
				modelLabel = sub.Model
			}
			output := fmt.Sprintf("已启动后台子智能体，主任务可以继续做其他事。\nID：%s\n描述：%s\n模式：%s\n模型：%s\n预算：最多 %d 轮 / 最长 %d 秒\n后续可用：\n- task(action=\"status\", id=\"%s\") 查看进度\n- task(action=\"join\", id=\"%s\") 等待并取回结果\n- task(action=\"cancel\", id=\"%s\") 取消\n- task(action=\"list\") 查看本任务全部子智能体\n提示：可在同一轮并行启动多个后台子智能体；主任务结束前请 join 需要的结果，未完成的子智能体会随主任务结束自动取消。",
				sub.ID, sub.Description, modeLabel, modelLabel, sub.MaxRounds, int(subagentTimeoutForMode(writable, timeoutSec).Seconds()), sub.ID, sub.ID, sub.ID)
			return agentToolOutcome{Summary: "子智能体 · " + truncRunes(desc, 28) + "（后台）", Output: output}, upstreamUsage{}
		}
		res := a.runSubagentWithOptions(ctx, u, root, am, prompt, subModelArg, writable, subagentRunOptions{
			MaxRounds: maxRounds,
			Timeout:   time.Duration(timeoutSec) * time.Second,
		})
		out := res.Outcome
		out.Summary = "子智能体 · " + truncRunes(desc, 28)
		if subModelArg != "" && !out.IsError {
			out.Summary += " · " + truncRunes(subModelArg, 24)
		}
		return out, res.Usage
	default:
		return agentToolOutcome{Summary: "子智能体", Output: "未知 action：" + action + "（支持 run / status / join / cancel / list）", IsError: true}, upstreamUsage{}
	}
}

func subagentTimeoutForMode(writable bool, timeoutSeconds int) time.Duration {
	opts := normalizeSubagentOptions(writable, subagentRunOptions{Timeout: time.Duration(timeoutSeconds) * time.Second})
	return opts.Timeout
}
