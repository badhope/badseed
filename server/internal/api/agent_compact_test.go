package api

import (
	"context"
	"strings"
	"testing"

	"badseed.local/internal/store"
)

func TestAgentCompactionTranscriptKeepsToolCallsAndSkipsOriginalGoal(t *testing.T) {
	msgs := []map[string]any{
		{"role": "system", "content": "sys"},
		{"role": "user", "content": "原始目标：实现登录"},
		{"role": "assistant", "content": "先看代码", "tool_calls": []map[string]any{
			{"id": "c1", "type": "function", "function": map[string]any{"name": "read", "arguments": `{"path":"web/src/App.tsx"}`}},
		}},
		{"role": "tool", "tool_call_id": "c1", "content": "export default function App() {}"},
		{"role": "assistant", "content": "再看配置"},
	}
	got := agentCompactionTranscript(msgs, len(msgs), 4000)
	if strings.Contains(got, "原始目标") {
		t.Fatalf("第一条用户消息应原样保留，不进入摘要：%s", got)
	}
	if !strings.Contains(got, "web/src/App.tsx") || !strings.Contains(got, "工具结果") {
		t.Fatalf("摘要材料缺少工具调用或结果：%s", got)
	}
}

func TestBuildCompactedMessagesWithSummaryPreservesHeadAndTail(t *testing.T) {
	msgs := []map[string]any{
		{"role": "system", "content": "sys"},
		{"role": "user", "content": "原始目标"},
		{"role": "assistant", "content": "old"},
		{"role": "tool", "content": "old tool"},
		{"role": "assistant", "content": "recent"},
		{"role": "tool", "content": "recent tool"},
	}
	out := buildCompactedMessagesWithSummary(msgs, 4, "## 已完成\n- 读了 App.tsx")
	if len(out) != 5 {
		t.Fatalf("压缩后消息数异常：%d", len(out))
	}
	if out[0]["content"] != "sys" || out[1]["content"] != "原始目标" {
		t.Fatal("系统提示与原始目标应保留")
	}
	sum, _ := out[2]["content"].(string)
	if !strings.Contains(sum, "已压缩") || !strings.Contains(sum, "较早") || !strings.Contains(sum, "App.tsx") {
		t.Fatalf("摘要格式不符合预期：%q", sum)
	}
	if out[3]["content"] != "recent" || out[4]["content"] != "recent tool" {
		t.Fatal("最近消息应保留")
	}
}

func TestCompactAgentMessagesFallbackWithoutModel(t *testing.T) {
	msgs := []map[string]any{
		{"role": "system", "content": "sys"},
		{"role": "user", "content": "目标"},
	}
	for i := 0; i < 12; i++ {
		msgs = append(msgs,
			map[string]any{"role": "assistant", "content": strings.Repeat("分析结果，", 200)},
			map[string]any{"role": "tool", "content": strings.Repeat("工具输出，", 200)},
		)
	}
	a := &API{}
	out, compacted, viaModel, usage := a.compactAgentMessagesWithSummary(context.Background(), store.User{}, agentModel{}, msgs, 1000)
	if !compacted || viaModel || usage.PromptTokens != 0 {
		t.Fatalf("无模型时应走确定性回退：compacted=%v viaModel=%v usage=%+v", compacted, viaModel, usage)
	}
	if len(out) >= len(msgs) {
		t.Fatalf("压缩后消息数应减少：%d -> %d", len(msgs), len(out))
	}
	if sum, _ := out[2]["content"].(string); !strings.Contains(sum, "已压缩") {
		t.Fatalf("应生成压缩摘要消息：%q", sum)
	}
}
