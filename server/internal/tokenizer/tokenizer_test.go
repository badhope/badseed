package tokenizer

import (
	"strings"
	"testing"
)

func TestEncodingForModel(t *testing.T) {
	cases := map[string]Encoding{
		"gpt-4o":             EncO200k,
		"openai/gpt-4o-mini": EncO200k,
		"gpt-4.1":            EncO200k,
		"gpt-5-codex":        EncO200k,
		"o3-mini":            EncO200k,
		"gpt-4":              EncCl100k,
		"gpt-3.5-turbo":      EncCl100k,
		"qwen-max":           EncCl100k,
		"deepseek-chat":      EncCl100k,
		"moonshot-v1-8k":     EncCl100k,
		"glm-4-plus":         EncCl100k,
	}
	for model, want := range cases {
		if got := EncodingForModel(model); got != want {
			t.Errorf("EncodingForModel(%q)=%q, want %q", model, got, want)
		}
	}
}

func TestCountMatchesKnownTokens(t *testing.T) {
	// cl100k_base：hello world 为 2 token；o200k_base 同样为 2 token。
	if n := Count("gpt-4", "hello world"); n != 2 {
		t.Errorf("cl100k hello world = %d, want 2", n)
	}
	if n := Count("gpt-4o", "hello world"); n != 2 {
		t.Errorf("o200k hello world = %d, want 2", n)
	}
	if n := Count("qwen-max", "你好，世界"); n <= 0 {
		t.Errorf("CJK token 数应大于 0，得到 %d", n)
	}
	if n := Count("gpt-4o", ""); n != 0 {
		t.Errorf("空字符串应为 0，得到 %d", n)
	}
}

func TestEstimateFallbackForInvalidUTF8(t *testing.T) {
	s := string([]byte{0xff, 0xfe, 0x00, 0x01, 0x02, 0x03, 0x04})
	n, enc := Estimate("gpt-4o", s)
	if enc != EncHeuristic || n != 2 {
		t.Fatalf("无效 UTF-8 应回退启发式：n=%d enc=%s", n, enc)
	}
}

func TestLongTextDoesNotPanic(t *testing.T) {
	s := strings.Repeat("Badseed 基础设施 token 计数。\n", 200)
	n, enc := Estimate("gpt-4o", s)
	if n < 200 || enc != EncO200k {
		t.Fatalf("长文本计数异常：n=%d enc=%s", n, enc)
	}
}
