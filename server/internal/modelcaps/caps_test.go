package modelcaps

import "testing"

func TestKindAndCapabilities(t *testing.T) {
	cases := []struct {
		id, up, wantKind string
		wantAgent        bool
	}{
		{"gpt-4o", "", "chat", true},
		{"deepseek-r1", "", "chat", true},
		{"text-embedding-3-large", "", "embedding", false},
		{"bge-m3", "", "embedding", false},
		{"gpt-image-1", "", "image", false},
		{"whisper-1", "", "audio", false},
		{"my-model", "flux-pro", "image", false},
	}
	for _, c := range cases {
		if got := KindOf(c.id, c.up); got != c.wantKind {
			t.Errorf("KindOf(%q,%q)=%q want %q", c.id, c.up, got, c.wantKind)
		}
		if got := SupportsAgent(c.id, "", c.up); got != c.wantAgent {
			t.Errorf("SupportsAgent(%q,%q)=%v want %v", c.id, c.up, got, c.wantAgent)
		}
	}
	reason := For("deepseek-r1", "DeepSeek R1", "", false, 64000)
	if !reason.Reasoning || !reason.Tools || !reason.Streaming || reason.MaxContext != 64000 || reason.Vision {
		t.Fatalf("推理模型能力异常：%+v", reason)
	}
	vision := For("gpt-4o", "GPT-4o", "", true, 0)
	if !vision.Vision || vision.MaxContext != 32000 || vision.Reasoning {
		t.Fatalf("视觉模型能力异常：%+v", vision)
	}
	emb := For("text-embedding-3-large", "", "", true, 8192)
	if emb.Tools || emb.Streaming || emb.Vision || emb.Kind != "embedding" {
		t.Fatalf("非聊天模型不应具备工具/视觉能力：%+v", emb)
	}
}
