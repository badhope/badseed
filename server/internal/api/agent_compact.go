package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"badseed.local/internal/store"
)

// agentCompactionTranscript 把待压缩的较早执行记录整理为摘要器可读的纯文本。
func agentCompactionTranscript(msgs []map[string]any, cut, maxRunes int) string {
	if cut <= 2 || maxRunes <= 0 {
		return ""
	}
	start := 1
	if len(msgs) > 1 {
		if role, _ := msgs[1]["role"].(string); role == "user" {
			start = 2 // 第一条用户目标原文保留在上下文里，不进入摘要
		}
	}
	if start >= cut {
		return ""
	}
	lines := make([]string, 0, cut-start)
	for _, m := range msgs[start:cut] {
		role, _ := m["role"].(string)
		c, _ := m["content"].(string)
		switch role {
		case "user":
			lines = append(lines, "用户："+agentOneLine(c, 700))
		case "assistant":
			line := ""
			if strings.TrimSpace(c) != "" {
				line = "助手：" + agentOneLine(c, 500)
			}
			if tcs, ok := m["tool_calls"].([]map[string]any); ok && len(tcs) > 0 {
				parts := make([]string, 0, len(tcs))
				for _, tc := range tcs {
					if fn, ok := tc["function"].(map[string]any); ok {
						parts = append(parts, fmt.Sprintf("%v(%s)", fn["name"], truncRunes(fmt.Sprint(fn["arguments"]), 220)))
					}
				}
				if len(parts) > 0 {
					if line != "" {
						line += " "
					}
					line += "调用工具：" + strings.Join(parts, "，")
				}
			}
			if line != "" {
				lines = append(lines, line)
			}
		case "tool":
			lines = append(lines, "工具结果："+agentOneLine(c, 700))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	joined := strings.Join(lines, "\n")
	if len([]rune(joined)) <= maxRunes {
		return joined
	}
	// 超长时保留最早的目标相关记录与最近的进展，中间明确标注省略。
	runes := []rune(joined)
	headN := maxRunes * 2 / 5
	tailN := maxRunes - headN
	return string(runes[:headN]) + "\n…（中间较早记录省略）…\n" + string(runes[len(runes)-tailN:])
}

// buildCompactedMessagesWithSummary 用模型生成的摘要替换较早执行记录，同时保留系统提示与原始任务。
func buildCompactedMessagesWithSummary(msgs []map[string]any, cut int, summary string) []map[string]any {
	preserveFirstUser := cut > 2 && len(msgs) > 1 && msgs[1]["role"] == "user"
	start := 1
	if preserveFirstUser {
		start = 2
	}
	count := cut - start
	if count < 0 {
		count = 0
	}
	header := fmt.Sprintf("（较早的 %d 条执行记录已压缩为以下摘要；需要细节时可重新读取文件或重跑命令）\n%s", count, strings.TrimSpace(summary))
	out := make([]map[string]any, 0, len(msgs)-cut+3)
	if preserveFirstUser {
		out = append(out, msgs[0], msgs[1], map[string]any{"role": "assistant", "content": header})
	} else {
		out = append(out, msgs[0], map[string]any{"role": "assistant", "content": header})
	}
	out = append(out, msgs[cut:]...)
	return out
}

// compactAgentMessagesWithSummary 在确定性压缩前先尝试用当前模型生成摘要；
// 模型不可用或失败时回退到原有的确定性摘要，保证长任务不会因摘要失败而中断。
func (a *API) compactAgentMessagesWithSummary(ctx context.Context, u store.User, am agentModel, msgs []map[string]any, maxTokens int) (next []map[string]any, compacted, usedModel bool, usage upstreamUsage) {
	if maxTokens <= 0 {
		maxTokens = 16000
	}
	if agentContentTokens(msgs) <= maxTokens {
		return msgs, false, false, upstreamUsage{}
	}
	keepTail := 8
	if len(msgs) < 12 {
		keepTail = 4
	}
	cut := len(msgs) - keepTail
	if cut > 2 {
		for cut > 2 && msgs[cut]["role"] == "tool" {
			cut--
		}
	}
	if cut <= 2 || am.ID == "" || a == nil {
		out, changed := compactAgentMessages(msgs, maxTokens)
		return out, changed, false, upstreamUsage{}
	}
	transcript := agentCompactionTranscript(msgs, cut, 14000)
	if strings.TrimSpace(transcript) == "" {
		out, changed := compactAgentMessages(msgs, maxTokens)
		return out, changed, false, upstreamUsage{}
	}
	targetRunes := maxTokens / 3
	if targetRunes < 600 {
		targetRunes = 600
	}
	if targetRunes > 3000 {
		targetRunes = 3000
	}
	sys := "你是长任务执行上下文的压缩器。只输出压缩后的摘要正文，不要解释、不要 Markdown 代码块，不要编造材料里没有的内容。"
	prompt := fmt.Sprintf(`请把下面的智能体执行记录压缩成一份供后续继续执行使用的紧凑摘要。

要求：
1. 严格控制在 %d 个中文字符以内。
2. 必须保留：用户目标与禁止事项、已经确认的事实与结论、已读/已改的文件路径、关键代码符号与命令、遇到的错误及解决办法、当前进展、未完成事项与下一步。
3. 之前生成的摘要（如果记录开头包含「已压缩」的助手消息）要与新增记录合并，不能丢掉仍然有效的信息；被新进展推翻的信息以最新为准。
4. 删除思考过程、重复输出与无关闲聊；文件名、路径、命令、数字、专有名词原样保留。
5. 只依据提供的记录，不确定就省略，绝不猜测。

【执行记录】
%s`, targetRunes, transcript)

	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	summaryMsgs := []map[string]any{
		{"role": "system", "content": sys},
		{"role": "user", "content": prompt},
	}
	out, calls, su, _, err := a.agentComplete(cctx, am, summaryMsgs, nil, nil)
	if err == nil && len(calls) == 0 {
		clean := cleanSummaryOutput(out)
		if clean != "" {
			clean = truncRunes(clean, targetRunes*3/2)
			next = shrinkCompactedMessages(buildCompactedMessagesWithSummary(msgs, cut, clean), maxTokens)
			return next, true, true, su
		}
	}
	outMsgs, changed := compactAgentMessages(msgs, maxTokens)
	return outMsgs, changed, false, su
}
