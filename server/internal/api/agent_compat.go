package api

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// maxAgentCompatRetries 是模型返回空响应或非法 tool_calls 时，同一任务内自动纠正重试的次数上限。
const maxAgentCompatRetries = 2

// yuanToMicro 把用户填写的“元”换算成 micro 元（1 元 = 1,000,000 micro），与账务字段保持一致。
func yuanToMicro(yuan float64) int64 {
	if math.IsNaN(yuan) || math.IsInf(yuan, 0) || yuan < 0 {
		return -1
	}
	return int64(math.Round(yuan * 1_000_000))
}

// budgetValidationError 校验单任务预算输入；0 表示不限，返回空字符串表示合法。
func budgetValidationError(tokens int, costMicro int64, rounds, seconds int) string {
	if tokens < 0 || (tokens > 0 && (tokens < 100 || tokens > 10_000_000)) {
		return "Token 预算需在 100–10000000 之间（0 表示不限）"
	}
	if costMicro < 0 || (costMicro > 0 && (costMicro < 10_000 || costMicro > 1_000_000_000)) {
		return "金额预算需在 0.01–1000 元之间（0 表示不限）"
	}
	if rounds < 0 || rounds > 60 {
		return "轮数预算需在 1–60 之间（0 表示不限）"
	}
	if seconds < 0 || (seconds > 0 && (seconds < 10 || seconds > 7200)) {
		return "时间预算需在 10–7200 秒之间（0 表示不限）"
	}
	return ""
}

// validateAgentToolCalls 检查上游返回的工具调用结构是否完整、参数是否为合法 JSON 对象。
// 返回空字符串表示合法；否则返回面向用户的中文原因。
func validateAgentToolCalls(calls []nativeToolCall, validNames map[string]bool) string {
	for i, c := range calls {
		name := strings.TrimSpace(c.Function.Name)
		if name == "" {
			return fmt.Sprintf("第 %d 个工具调用缺少函数名", i+1)
		}
		if len(validNames) > 0 && !validNames[name] {
			return fmt.Sprintf("模型调用了当前任务不可用的工具 %q", name)
		}
		raw := strings.TrimSpace(c.Function.Arguments)
		if raw == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(raw), &obj); err != nil || obj == nil {
			return fmt.Sprintf("工具 %s 的参数不是合法 JSON 对象（%s）", name, truncRunes(strings.ReplaceAll(raw, "\n", " "), 120))
		}
	}
	return ""
}

// agentModelCompatHint 返回给模型的纠正提示，帮助不支持严格 function calling 的模型下一轮返回合法结构。
func agentModelCompatHint(reason string) string {
	return "你上一轮返回的工具调用格式不合法：" + reason + "。请重新回复：如果需要工具，必须返回 function name 正确的 tool_calls，且 arguments 是合法 JSON 对象；如果不需要工具，请直接用文字给出结论。不要输出解释如何修复的文字，只输出合法调用或最终答复。"
}

// agentEmptyResponseHint 在模型返回空响应时追加给模型，避免直接空转。
func agentEmptyResponseHint() string {
	return "你上一轮没有返回任何文字或工具调用。请继续完成当前任务：需要调用工具就返回合法 tool_calls，否则直接给出最终答复。"
}
