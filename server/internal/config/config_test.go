package config

import "testing"

func TestBuiltinModelsOffByDefault(t *testing.T) {
	t.Setenv("BS_BUILTIN_MODELS", "")
	t.Setenv("BS_MODEL_FAST", "fast-x")
	t.Setenv("BS_UPSTREAM_KEY", "sk-test")
	if ms := defaultModels(); len(ms) != 0 {
		t.Fatalf("builtin models should be off by default, got %d", len(ms))
	}
	if fb := defaultFallbackModels(); len(fb) != 0 {
		t.Fatalf("fallback models should be off by default, got %d", len(fb))
	}
	c := Load()
	if len(c.Models) != 0 || len(c.FallbackModels) != 0 {
		t.Fatalf("Load should not inject platform models by default")
	}
}

func TestDefaultModelsStableIDsAndEnvOverride(t *testing.T) {
	t.Setenv("BS_BUILTIN_MODELS", "on")
	t.Setenv("BS_MODEL_FAST", "fast-x")
	t.Setenv("BS_MODEL_VISION", "vision-y")
	t.Setenv("BS_MODEL_SMART", "smart-z")
	ms := defaultModels()
	if len(ms) != 3 {
		t.Fatalf("want 3 models, got %d", len(ms))
	}
	if ms[0].ID != "deepseek-v4.1-flash-CH" || ms[0].Upstream != "fast-x" {
		t.Fatalf("fast model mismatch: %+v", ms[0])
	}
	if ms[1].ID != "glm-4.6-KM" || ms[1].Upstream != "vision-y" || !ms[1].Vision {
		t.Fatalf("vision model mismatch: %+v", ms[1])
	}
	if ms[2].ID != "gpt-5.5-CH" || ms[2].Upstream != "smart-z" {
		t.Fatalf("smart model mismatch: %+v", ms[2])
	}
}

func TestVisionModelCanBeDisabled(t *testing.T) {
	t.Setenv("BS_BUILTIN_MODELS", "on")
	t.Setenv("BS_MODEL_VISION", "off")
	ms := defaultModels()
	if len(ms) != 2 {
		t.Fatalf("want 2 models when vision off, got %d", len(ms))
	}
	for _, m := range ms {
		if m.Vision && m.ID == "glm-4.6-KM" {
			t.Fatalf("vision model should be removed: %+v", m)
		}
	}
}

func TestFallbackModelsUsableDefaults(t *testing.T) {
	t.Setenv("BS_BUILTIN_MODELS", "on")
	t.Setenv("BS_FALLBACK_MODELS", "on")
	fb := defaultFallbackModels()
	if len(fb) == 0 {
		t.Fatal("fallback models should not be empty")
	}
	for _, m := range fb {
		if m.Upstream == "" || m.ID == "" {
			t.Fatalf("invalid fallback model: %+v", m)
		}
	}
}
