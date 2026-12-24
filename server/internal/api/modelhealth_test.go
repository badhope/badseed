package api

import (
	"errors"
	"testing"
	"time"
)

func TestClassifyUpstreamFailure(t *testing.T) {
	cases := []struct {
		status int
		body   string
		down   bool
		reason string
	}{
		{429, `{"error":{"code":"insufficient_quota"}}`, true, "上游额度不足"},
		{402, "余额不足", true, "上游额度不足"},
		{401, `{"error":{"message":"Incorrect API key"}}`, true, "上游凭据无效"},
		{404, `{"error":"model not found"}`, true, "模型通道未配置"},
		{429, "rate limit exceeded", true, "上游请求过于频繁"},
		{503, `{"error":{"message":"模型暂时不可用，请稍后重试或换用同档位其他模型。","type":"upstream_error"}}`, false, ""},
		{400, `{"error":{"message":"model_not_found"}}`, true, "上游模型暂时不可用"},
		{500, "internal error", false, ""},
		{400, "bad request", false, ""},
	}
	for _, c := range cases {
		down, reason, _ := classifyUpstreamFailure(c.status, c.body)
		if down != c.down || reason != c.reason {
			t.Fatalf("status=%d body=%q => down=%v reason=%q, want down=%v reason=%q", c.status, c.body, down, reason, c.down, c.reason)
		}
	}
}

func TestModelHealthLifecycle(t *testing.T) {
	h := newModelHealth()
	if ok, _ := h.availability("gpt-5.5"); !ok {
		t.Fatal("未知模型默认应当可用")
	}
	h.markDown("gpt-5.5", "上游额度不足", 30*time.Minute)
	if ok, reason := h.availability("gpt-5.5"); ok || reason != "上游额度不足" {
		t.Fatalf("标记不可用后应返回不可用：ok=%v reason=%q", ok, reason)
	}
	h.markUp("gpt-5.5")
	if ok, _ := h.availability("gpt-5.5"); !ok {
		t.Fatal("markUp 后应恢复可用")
	}
	h.noteErr("gpt-5.5", errors.New("upstream 429: insufficient_quota"))
	if ok, _ := h.availability("gpt-5.5"); ok {
		t.Fatal("429 额度错误后应标记不可用")
	}
	h.markDown("gpt-5.5", "旧原因", 1*time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if ok, _ := h.availability("gpt-5.5"); !ok {
		t.Fatal("冷却到期后应自动恢复可用")
	}
}

func TestClassifyFreeQuotaExhausted(t *testing.T) {
	body := `{"error":{"message":"该免费线路今日额度已用完（免费线路每日 0 点重置）","type":"free_quota_exhausted"}}`
	down, reason, cd := classifyUpstreamFailure(403, body)
	if !down || reason != "上游今日免费额度已用完" || cd < 5*time.Minute {
		t.Fatalf("unexpected classification: down=%v reason=%q cd=%v", down, reason, cd)
	}
}
