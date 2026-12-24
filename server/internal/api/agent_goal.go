package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const goalEvalSystemPrompt = `你是独立的目标验收员。另一个智能体声称已完成用户目标，你只根据给出的用户目标、最终回复和最近执行记录核验，不要相信“已完成”的自述，要看证据（写入了文件、命令输出、验证结果等）。
判断标准：用户目标里的每一项明确要求是否都有证据满足；如果缺少证据、验证失败、只做了一部分，应判定未通过，并给出具体可执行的缺口。不要因为过程看起来努力就放行。
只输出一个 JSON 对象，不要 Markdown 代码块，不要多余解释：{"met":true,"gaps":""} 或 {"met":false,"gaps":"具体缺口"}`

// parseGoalEval 解析验收员返回的 JSON；解析不了时按通过处理，避免模型格式问题把任务卡死。
func parseGoalEval(raw string) (bool, string) {
	s := strings.TrimSpace(raw)
	if i := strings.Index(s, "{"); i >= 0 {
		if j := strings.LastIndex(s, "}"); j > i {
			s = s[i : j+1]
		}
	}
	var out struct {
		Met  bool   `json:"met"`
		Gaps string `json:"gaps"`
	}
	if err := json.Unmarshal([]byte(s), &out); err == nil {
		return out.Met, strings.TrimSpace(out.Gaps)
	}
	low := strings.ToLower(raw)
	if strings.Contains(low, `"met":false`) || strings.Contains(low, `"met": false`) {
		return false, strings.TrimSpace(raw)
	}
	return true, ""
}

func goalEvalTranscript(msgs []map[string]any, result string) string {
	var b strings.Builder
	start := 0
	if len(msgs) > 16 {
		start = len(msgs) - 16
	}
	for _, m := range msgs[start:] {
		role, _ := m["role"].(string)
		if role == "system" {
			continue
		}
		if tcs, ok := m["tool_calls"].([]map[string]any); ok && len(tcs) > 0 {
			for _, tc := range tcs {
				fn, _ := tc["function"].(map[string]any)
				name, _ := fn["name"].(string)
				args, _ := fn["arguments"].(string)
				fmt.Fprintf(&b, "[调用工具 %s] %s\n", name, truncRunes(args, 500))
			}
		}
		if c, ok := m["content"].(string); ok && strings.TrimSpace(c) != "" {
			fmt.Fprintf(&b, "[%s] %s\n", role, truncRunes(c, 1200))
		}
	}
	fmt.Fprintf(&b, "[本次最终回复] %s\n", truncRunes(result, 3000))
	s := b.String()
	if len([]rune(s)) > 14000 {
		s = string([]rune(s)[:14000]) + "\n…（记录过长已截断）"
	}
	return s
}

// evaluateAgentGoal 在目标模式下做独立验收：主智能体说“完成”后，由一次不带工具的独立模型调用
// 对照原始目标检查证据，返回是否达标以及未达标缺口。调用失败时按通过处理，不阻塞任务。
func (a *API) evaluateAgentGoal(ctx context.Context, am agentModel, msgs []map[string]any, goal, result string) (bool, string, upstreamUsage) {
	evalMsgs := []map[string]any{
		{"role": "system", "content": goalEvalSystemPrompt},
		{"role": "user", "content": "用户目标：\n" + truncRunes(goal, 3000) + "\n\n执行过程与最终回复：\n" + goalEvalTranscript(msgs, result)},
	}
	content, _, usage, _, err := a.agentComplete(ctx, am, evalMsgs, nil, nil)
	if err != nil {
		return true, "", usage
	}
	met, gaps := parseGoalEval(content)
	if !met && gaps == "" {
		gaps = "验收检查认为目标尚未完全满足，请对照用户目标逐项检查并补齐后重试。"
	}
	return met, gaps, usage
}
