package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

const subagentSystemPrompt = `你是 Badseed 工作区里的只读子智能体，负责替主智能体做调研。
你只能读取工作区文件、搜索、抓公开网页和运行只读诊断；不能写文件、不能执行 shell 命令、不能再委派子智能体。
请围绕交给你的问题仔细查证，最后用简洁的中文给出结论，列出关键文件路径与依据；不确定的地方要明确说明。`

const writableSubagentSystemPrompt = `你是 Badseed 工作区里的可写子智能体，负责替主智能体完成一个边界清晰的独立任务。
你可以读取和修改工作区文件（write / edit / apply_patch / format），可以搜索、抓公开网页、运行只读诊断、生成代码地图；不能执行 shell 命令、不能做 Git 写入、不能操作后台终端、不能再委派子智能体。
请先理解现有代码再动手，改动要小而准确，不要重写无关文件；完成后用简洁的中文汇报你改了哪些文件、关键改动是什么、还需要主智能体注意什么。`

// runReadOnlySubagent 执行一次只读子智能体调研（最多 8 轮工具调用），返回结论和用量。
func (a *API) runReadOnlySubagent(parent context.Context, u store.User, root string, am agentModel, prompt, modelID string) (agentToolOutcome, upstreamUsage) {
	return a.runSubagent(parent, u, root, am, prompt, modelID, false)
}

// runWritableSubagent 执行一次可写子智能体任务（最多 12 轮工具调用），可修改工作区文件。
func (a *API) runWritableSubagent(parent context.Context, u store.User, root string, am agentModel, prompt, modelID string) (agentToolOutcome, upstreamUsage) {
	return a.runSubagent(parent, u, root, am, prompt, modelID, true)
}

func (a *API) runSubagent(parent context.Context, u store.User, root string, am agentModel, prompt, modelID string, writable bool) (agentToolOutcome, upstreamUsage) {
	var total upstreamUsage
	summaryLabel0 := "子智能体调研"
	if writable {
		summaryLabel0 = "子智能体写入"
	}
	subModel := am
	if id := strings.TrimSpace(modelID); id != "" {
		m, merr := a.resolveAgentModel(u, id)
		if merr != nil {
			return agentToolOutcome{Summary: summaryLabel0, Output: "子智能体模型不可用：" + merr.Error(), IsError: true}, total
		}
		subModel = m
	}
	timeout := 3 * time.Minute
	if writable {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	sys := subagentSystemPrompt
	summaryLabel := "子智能体调研"
	allowed := planReadOnlyTools
	maxRounds := 8
	if writable {
		sys = writableSubagentSystemPrompt
		summaryLabel = "子智能体写入"
		allowed = writableSubagentTools
		maxRounds = 12
	}
	if raw, err := workspace.Read(root, "AGENTS.md", 1, 300); err == nil && strings.TrimSpace(raw) != "" {
		sys += "\n\n工作区 AGENTS.md 约定（摘要）：\n" + truncRunes(raw, 4000)
	}
	if skills := workspace.DiscoverSkills(root); len(skills) > 0 {
		var b strings.Builder
		b.WriteString("\n\n工作区可用技能：\n")
		for _, s := range skills {
			fmt.Fprintf(&b, "- %s：%s\n", s.Name, s.Description)
		}
		sys += b.String()
	}
	msgs := []map[string]any{
		{"role": "system", "content": sys},
		{"role": "user", "content": prompt},
	}
	allDefs := a.agentToolDefsFor(writable == false, false)
	defs := make([]agentToolDef, 0, len(allDefs))
	for _, d := range allDefs {
		name, _ := d.Function["name"].(string)
		if allowed[name] && name != "task" {
			defs = append(defs, d)
		}
	}
	var final string
	for round := 1; round <= maxRounds; round++ {
		if ctx.Err() != nil {
			return agentToolOutcome{Summary: summaryLabel, Output: summaryLabel + "超时或已中断", IsError: true}, total
		}
		content, calls, usage, _, err := a.agentComplete(ctx, subModel, msgs, defs, nil)
		total.PromptTokens += usage.PromptTokens
		total.CompletionTokens += usage.CompletionTokens
		if err != nil {
			return agentToolOutcome{Summary: summaryLabel, Output: "子智能体调用失败：" + friendlyAgentError(err), IsError: true}, total
		}
		if len(calls) == 0 {
			final = strings.TrimSpace(content)
			break
		}
		tcs := make([]map[string]any, 0, len(calls))
		for _, c := range calls {
			if c.ID == "" {
				c.ID = "sub_" + fmt.Sprintf("%d", round)
			}
			tcs = append(tcs, map[string]any{
				"id": c.ID, "type": "function",
				"function": map[string]any{"name": c.Function.Name, "arguments": c.Function.Arguments},
			})
		}
		msgs = append(msgs, map[string]any{"role": "assistant", "content": content, "tool_calls": tcs})
		for _, call := range calls {
			name := call.Function.Name
			var args map[string]any
			raw := strings.TrimSpace(call.Function.Arguments)
			if raw == "" {
				raw = "{}"
			}
			if err := json.Unmarshal([]byte(raw), &args); err != nil {
				msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": "工具参数不是合法 JSON"})
				continue
			}
			if !allowed[name] || name == "task" {
				msg := "只读子智能体不能调用工具 " + name
				if writable {
					msg = "可写子智能体不能调用工具 " + name + "（不能执行 shell、Git 写入、终端或继续委派）"
				}
				msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": msg})
				continue
			}
			out := a.execAgentToolForUser(ctx, u, root, name, args, call.ID)
			msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": truncRunes(out.Output, 12000)})
		}
	}
	if final == "" {
		final = "子智能体完成了任务，但没有返回文字结论。"
	}
	return agentToolOutcome{Summary: summaryLabel, Output: truncRunes(final, 8000)}, total
}
