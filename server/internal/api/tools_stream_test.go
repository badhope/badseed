package api

import (
	"strings"
	"testing"
)

func TestParseToolStream(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"choices":[{"delta":{"role":"assistant","content":"你"}}]}`,
		`data: {"choices":[{"delta":{"content":"好"}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"write","arguments":"{\"path\":"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.txt\",\"content\":\"hi\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"read","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`,
		`data: {"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":7,"total_tokens":19}}`,
		`data: [DONE]`,
	}, "\n\n")
	var deltas []string
	content, calls, usage, emitted, err := parseToolStream(strings.NewReader(sse), func(s string) { deltas = append(deltas, s) })
	if err != nil || !emitted {
		t.Fatalf("parse failed err=%v emitted=%v", err, emitted)
	}
	if content != "你好" || strings.Join(deltas, "") != "你好" {
		t.Fatalf("content=%q deltas=%v", content, deltas)
	}
	if len(calls) != 2 {
		t.Fatalf("calls=%d %#v", len(calls), calls)
	}
	if calls[0].ID != "call_a" || calls[0].Function.Name != "write" || calls[0].Function.Arguments != `{"path":"a.txt","content":"hi"}` {
		t.Fatalf("call0=%#v", calls[0])
	}
	if calls[1].ID != "call_b" || calls[1].Function.Name != "read" || calls[1].Function.Arguments != `{"path":"a.txt"}` {
		t.Fatalf("call1=%#v", calls[1])
	}
	if usage.PromptTokens != 12 || usage.CompletionTokens != 7 {
		t.Fatalf("usage=%#v", usage)
	}
}
