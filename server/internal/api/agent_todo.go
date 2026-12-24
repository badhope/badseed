package api

import (
	"fmt"
	"strings"
)

// runTodoWrite 校验并格式化模型提交的待办清单；不写工作区文件，结果作为工具事件展示并回传模型。
func runTodoWrite(args map[string]any) agentToolOutcome {
	raw, ok := args["todos"]
	if !ok {
		return agentToolOutcome{Summary: "更新待办清单", Output: "缺少 todos 数组", IsError: true}
	}
	items, ok := raw.([]any)
	if !ok {
		return agentToolOutcome{Summary: "更新待办清单", Output: "todos 必须是数组", IsError: true}
	}
	if len(items) == 0 {
		return agentToolOutcome{Summary: "更新待办清单", Output: "待办清单不能为空", IsError: true}
	}
	if len(items) > 50 {
		return agentToolOutcome{Summary: "更新待办清单", Output: "待办清单最多 50 项", IsError: true}
	}
	var b strings.Builder
	done := 0
	for i, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			return agentToolOutcome{Summary: "更新待办清单", Output: fmt.Sprintf("第 %d 项格式不正确", i+1), IsError: true}
		}
		content := strings.TrimSpace(argStr(m, "content"))
		if content == "" {
			return agentToolOutcome{Summary: "更新待办清单", Output: fmt.Sprintf("第 %d 项缺少 content", i+1), IsError: true}
		}
		if len([]rune(content)) > 300 {
			content = string([]rune(content)[:300]) + "…"
		}
		status := strings.TrimSpace(argStr(m, "status"))
		var mark string
		switch status {
		case "completed":
			mark = "[x]"
			done++
		case "in_progress":
			mark = "[~]"
		case "pending", "":
			mark = "[ ]"
		default:
			return agentToolOutcome{Summary: "更新待办清单", Output: fmt.Sprintf("第 %d 项 status 只能是 pending / in_progress / completed", i+1), IsError: true}
		}
		fmt.Fprintf(&b, "%d. %s %s\n", i+1, mark, strings.ReplaceAll(content, "\n", " "))
	}
	return agentToolOutcome{
		Summary: fmt.Sprintf("更新待办（%d/%d 完成）", done, len(items)),
		Output:  "当前待办清单：\n" + strings.TrimRight(b.String(), "\n"),
	}
}
