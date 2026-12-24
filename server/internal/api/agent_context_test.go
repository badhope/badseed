package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCompactAgentMessages(t *testing.T) {
	msgs := []map[string]any{
		{"role": "system", "content": "系统提示词：你是一个在工作区干活的智能体。"},
		{"role": "user", "content": "请修复整个项目的构建问题，并验证所有测试。"},
	}
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("call_%d", i)
		args := fmt.Sprintf(`{"path":"src/module_%d.go","pattern":"TODO_%d"}`, i, i)
		msgs = append(msgs,
			map[string]any{"role": "assistant", "content": fmt.Sprintf("第 %d 步先检查文件。", i), "tool_calls": []map[string]any{{
				"id": id, "type": "function",
				"function": map[string]any{"name": "read", "arguments": args},
			}}},
			map[string]any{"role": "tool", "tool_call_id": id, "content": "内容 " + strings.Repeat("很多细节", 600)},
		)
	}
	msgs = append(msgs, map[string]any{"role": "user", "content": "继续处理剩余问题"})
	before := agentContentTokens(msgs)
	if before <= 800 {
		t.Fatalf("测试消息本身不够长：%d", before)
	}
	out, ok := compactAgentMessages(msgs, 800)
	if !ok {
		t.Fatalf("应当触发压缩")
	}
	if out[0]["content"] != msgs[0]["content"] {
		t.Fatalf("系统提示不应被改动")
	}
	if out[1]["role"] != "user" || out[1]["content"] != "请修复整个项目的构建问题，并验证所有测试。" {
		t.Fatalf("原始用户任务应原样保留：%v", out[1])
	}
	if out[2]["role"] != "assistant" || !strings.Contains(out[2]["content"].(string), "已压缩") {
		t.Fatalf("缺少压缩摘要：%v", out[2])
	}
	if out[len(out)-1]["content"] != "继续处理剩余问题" {
		t.Fatalf("最后一条用户消息应保留")
	}
	for i := 2; i < len(out); i++ {
		if out[i]["role"] == "tool" {
			prev := out[i-1]["role"]
			if prev != "assistant" && prev != "tool" {
				t.Fatalf("压缩后在 tool 消息前出现了孤立边界：%v -> tool", prev)
			}
		}
	}
	if got := agentContentTokens(out); got >= before {
		t.Fatalf("压缩后 token 没下降：before=%d after=%d", before, got)
	}
}

func TestCompactAgentMessagesNoopWhenShort(t *testing.T) {
	msgs := []map[string]any{
		{"role": "system", "content": "sys"},
		{"role": "user", "content": "hi"},
	}
	out, ok := compactAgentMessages(msgs, 1000)
	if ok || len(out) != len(msgs) {
		t.Fatalf("短上下文不应压缩")
	}
}

func TestCompactAgentMessagesSmallButHuge(t *testing.T) {
	msgs := []map[string]any{
		{"role": "system", "content": "系统提示"},
		{"role": "user", "content": "帮我分析这个文件"},
		{"role": "assistant", "content": "先读取文件"},
		{"role": "tool", "tool_call_id": "c1", "content": strings.Repeat("很长的文件内容细节", 2000)},
	}
	before := agentContentTokens(msgs)
	out, ok := compactAgentMessages(msgs, 1200)
	if !ok {
		t.Fatalf("消息条数少但内容超长时必须压缩，不能直接跳过")
	}
	after := agentContentTokens(out)
	if after >= before || after > 1400 {
		t.Fatalf("压缩效果不足：before=%d after=%d", before, after)
	}
	if out[0]["content"] != "系统提示" || out[len(out)-1]["role"] != "tool" {
		t.Fatalf("系统提示与尾部工具消息结构应保留：%v", out)
	}
}

func TestCompactAgentMessagesKeepsToolArgsValidJSON(t *testing.T) {
	bigArgs := `{"path":"src/big.txt","content":"` + strings.Repeat("内容", 1000) + `"}`
	msgs := []map[string]any{
		{"role": "system", "content": "sys"},
		{"role": "user", "content": "task"},
	}
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("call_%d", i)
		msgs = append(msgs,
			map[string]any{"role": "assistant", "content": "步骤", "tool_calls": []map[string]any{{
				"id": id, "type": "function",
				"function": map[string]any{"name": "write", "arguments": bigArgs},
			}}},
			map[string]any{"role": "tool", "tool_call_id": id, "content": strings.Repeat("输出内容", 800)},
		)
	}
	msgs = append(msgs, map[string]any{"role": "user", "content": "继续"})
	out, ok := compactAgentMessages(msgs, 1300)
	if !ok {
		t.Fatalf("应触发压缩")
	}
	seen := 0
	for _, m := range out {
		tcs, _ := m["tool_calls"].([]map[string]any)
		for _, tc := range tcs {
			fn, _ := tc["function"].(map[string]any)
			args, _ := fn["arguments"].(string)
			seen++
			if !json.Valid([]byte(args)) {
				t.Fatalf("截断后的工具参数不是合法 JSON：%q", args[:min(len(args), 120)])
			}
		}
	}
	if seen == 0 {
		t.Fatalf("压缩结果里应保留最近工具调用用于上下文理解")
	}
}

func TestIsContextLengthErr(t *testing.T) {
	if !isContextLengthErr(fmt.Errorf("模型通道返回 HTTP 400：maximum context length exceeded")) {
		t.Fatalf("英文上下文超长应识别")
	}
	if !isContextLengthErr(fmt.Errorf("模型通道返回 HTTP 400：上下文过长")) {
		t.Fatalf("中文上下文超长应识别")
	}
	if isContextLengthErr(fmt.Errorf("模型通道返回 HTTP 429：rate limit")) {
		t.Fatalf("限流不应误判为上下文超长")
	}
}
