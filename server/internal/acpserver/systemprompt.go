package acpserver

import (
	"strings"
	"unicode/utf8"

	acp "github.com/coder/acp-go-sdk"
)

// maxSystemPromptRunes 限制编辑器注入的系统指令长度，避免把任务提示词预算挤爆。
const maxSystemPromptRunes = 8000

// parseSystemPrompt 解析 ACP session/systemPrompt。仅支持 append 模式与文本内容块：
// Badseed 的内置安全规则、工具约束与沙箱策略始终保留，客户端只能补充，不能覆盖。
func parseSystemPrompt(sp *acp.SystemPrompt) (string, error) {
	if sp == nil {
		return "", nil
	}
	if sp.Mode != acp.SystemPromptModeAppend {
		return "", invalidParams("systemPrompt 仅支持 append 模式，不能覆盖 Badseed 内置系统规则")
	}
	if len(sp.Content) == 0 {
		return "", invalidParams("systemPrompt 内容不能为空")
	}
	parts := make([]string, 0, len(sp.Content))
	for _, block := range sp.Content {
		if block.Text == nil {
			return "", invalidParams("systemPrompt 只支持 text 内容块")
		}
		if text := strings.TrimSpace(block.Text.Text); text != "" {
			parts = append(parts, text)
		}
	}
	text := strings.Join(parts, "\n\n")
	if strings.TrimSpace(text) == "" {
		return "", invalidParams("systemPrompt 内容不能为空")
	}
	if utf8.RuneCountInString(text) > maxSystemPromptRunes {
		return "", invalidParams("systemPrompt 过长，请控制在 8000 字以内")
	}
	return text, nil
}
