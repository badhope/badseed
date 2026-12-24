package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Model struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Context   int     `json:"context"`
	Vision    bool    `json:"vision"`
	PricePerK float64 `json:"price_per_k"` // 估算价，元 / 千字
	Upstream  string  `json:"-"`           // 上游真实模型名
}

type Config struct {
	Addr             string
	DataDir          string
	Secret           string
	Dev              bool
	UpstreamBase     string
	UpstreamKey      string
	FreeDaily        int
	MaxUploadBytes   int64
	ClassifierURL    string
	DocsURL          string
	WebDir           string
	MemoryAuto       bool
	SearchTopN       int
	DevEcho          bool   // 开发模式是否把验证码回显到浏览器（生产建议关）
	InviteOnly       bool   // 仅允许已建档（受邀）邮箱登录
	SMTPHost         string // 配了 SMTPHost 就真发邮件，不再回显
	SMTPPort         string
	SMTPUser         string
	SMTPPass         string
	SMTPFrom         string
	OCRModel         string // 独立 OCR 用哪个视觉模型（模型 ID，空则取第一个支持看图的平台模型）
	PublicURL        string // 站点对外地址，如 https://bs.badhope.top（支付回调/登录链接用）
	VAPIDSubject     string // Web Push VAPID 联系地址（mailto: 或 https），空则用 PublicURL
	PayGateway       string // 易支付兼容网关，如 https://pay.example.com
	PayPID           string
	PayKey           string
	PayTypes         string  // 可用渠道，逗号分隔：alipay,wxpay
	Models           []Model // 用户在模型选择器里能看到的平台模型
	FallbackModels   []Model // 仅在自动路由/主通道不可用时按顺序尝试的备用免费模型，不占选择器位置
	UserDailyCap     int64   // 单用户每日平台花费上限（micro，0=不限）
	GlobalDailyCap   int64   // 全站每日平台花费上限（micro，0=不限）
	STTBase          string  // OpenAI 兼容语音识别 /audio/transcriptions 基址（如 https://api.xxx.com/v1）
	STTKey           string
	STTModel         string
	TTSBase          string // OpenAI 兼容语音合成 /audio/speech 基址
	TTSKey           string
	TTSModel         string
	TTSVoice         string
	SearchProvider   string // bing | searx | bocha
	SearchSearxURL   string
	SearchAPIBase    string
	SearchAPIKey     string
	AgentCallTimeout time.Duration // 单次智能体模型调用超时，默认 5 分钟；本地慢模型可调大
	AgentTaskTimeout time.Duration // 单个智能体任务总超时，默认 15 分钟
}

func Load() Config {
	c := Config{
		Addr:           env("BS_ADDR", "127.0.0.1:4400"),
		DataDir:        env("BS_DATA_DIR", "./data"),
		Secret:         env("BS_SECRET", "dev-secret-change-me"),
		Dev:            env("BS_DEV", "1") == "1",
		UpstreamBase:   env("BS_UPSTREAM_BASE", ""),
		UpstreamKey:    env("BS_UPSTREAM_KEY", ""),
		FreeDaily:      envInt("BS_FREE_DAILY", 20),
		MaxUploadBytes: int64(envInt("BS_MAX_UPLOAD_MB", 20)) << 20,
		ClassifierURL:  env("BS_CLASSIFIER_URL", ""),
		DocsURL:        env("BS_DOCS_URL", "http://127.0.0.1:4501"),
		WebDir:         env("BS_WEB_DIR", "../web/dist"),
		MemoryAuto:     env("BS_MEMORY_AUTO", "1") == "1",
		SearchTopN:     envInt("BS_SEARCH_TOP_N", 5),
		DevEcho:        env("BS_DEV_ECHO", "0") == "1",
		InviteOnly:     env("BS_INVITE_ONLY", "0") == "1",
		SMTPHost:       env("BS_SMTP_HOST", ""),
		SMTPPort:       env("BS_SMTP_PORT", "465"),
		SMTPUser:       env("BS_SMTP_USER", ""),
		SMTPPass:       env("BS_SMTP_PASS", ""),
		SMTPFrom:       env("BS_SMTP_FROM", ""),
		OCRModel:       env("BS_OCR_MODEL", ""),
		PublicURL:      env("BS_PUBLIC_URL", ""),
		VAPIDSubject:   env("BS_VAPID_SUBJECT", ""),
		PayGateway:     env("BS_PAY_GATEWAY", ""),
		PayPID:         env("BS_PAY_PID", ""),
		PayKey:         env("BS_PAY_KEY", ""),
		PayTypes:       env("BS_PAY_TYPES", "alipay,wxpay"),
		Models:         defaultModels(),
		FallbackModels: defaultFallbackModels(),
	}
	c.UserDailyCap = envYuanMicro("BS_USER_DAILY_CAP", 5)
	c.GlobalDailyCap = envYuanMicro("BS_GLOBAL_DAILY_BUDGET", 100)
	c.STTBase = strings.TrimRight(env("BS_STT_BASE", ""), "/")
	c.STTKey = env("BS_STT_KEY", "")
	c.STTModel = env("BS_STT_MODEL", "whisper-1")
	c.TTSBase = strings.TrimRight(env("BS_TTS_BASE", ""), "/")
	c.TTSKey = env("BS_TTS_KEY", "")
	c.TTSModel = env("BS_TTS_MODEL", "tts-1")
	c.TTSVoice = env("BS_TTS_VOICE", "alloy")
	c.SearchProvider = env("BS_SEARCH_PROVIDER", "")
	c.SearchSearxURL = strings.TrimRight(env("BS_SEARCH_SEARX_URL", ""), "/")
	c.SearchAPIBase = strings.TrimRight(env("BS_SEARCH_API_BASE", ""), "/")
	c.SearchAPIKey = env("BS_SEARCH_API_KEY", "")
	c.AgentCallTimeout = time.Duration(envInt("BS_AGENT_CALL_TIMEOUT_SEC", 300)) * time.Second
	c.AgentTaskTimeout = time.Duration(envInt("BS_AGENT_TASK_TIMEOUT_SEC", 900)) * time.Second
	return c
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
func envYuanMicro(k string, def float64) int64 {
	v := strings.TrimSpace(env(k, ""))
	if v == "" {
		return int64(def * 1e6)
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 {
		return int64(def * 1e6)
	}
	return int64(f * 1e6)
}

// builtinModelsEnabled 平台默认不内置任何模型（BYOK：用户自己填接口地址与 Key）。
// 只有部署时显式设置 BS_BUILTIN_MODELS=on 并配好平台通道，才会启用下面的平台模型。
func builtinModelsEnabled() bool {
	return strings.ToLower(strings.TrimSpace(env("BS_BUILTIN_MODELS", "off"))) == "on"
}

// defaultModels 可选的平台内置三档模型（默认关闭，见 builtinModelsEnabled）：
// 轻量文本、视觉理解、旗舰推理。对外 ID 保持稳定，展示名与上游模型一一对应；
// 上游模型名可用 BS_MODEL_FAST / BS_MODEL_VISION / BS_MODEL_SMART 覆盖，BS_MODEL_VISION=off 可关闭视觉档。
func defaultModels() []Model {
	if !builtinModelsEnabled() {
		return nil
	}
	ms := []Model{
		{ID: "deepseek-v4.1-flash-CH", Name: "GPT-6.1 Terra", Context: 128000, Vision: false, PricePerK: 0.001, Upstream: env("BS_MODEL_FAST", "gpt-6.1-terra-CO")},
	}
	if v := strings.TrimSpace(env("BS_MODEL_VISION", "gpt-6-sol-CO")); v != "" && strings.ToLower(v) != "off" {
		ms = append(ms, Model{ID: "glm-4.6-KM", Name: "GPT-6 Sol 视觉", Context: 128000, Vision: true, PricePerK: 0.002, Upstream: v})
	}
	ms = append(ms, Model{ID: "gpt-5.5-CH", Name: "Claude Opus 5.5", Context: 200000, Vision: true, PricePerK: 0.01, Upstream: env("BS_MODEL_SMART", "claude-opus-5-5-HUB")})
	return ms
}

// defaultFallbackModels 是隐藏的备用模型链：平台主通道被限流、临时不可用或额度用尽时，
// 自动路由会继续按顺序尝试下一条，而不是让用户停在同一句报错上。优先选已验证可用的低档/中档模型。
func defaultFallbackModels() []Model {
	if !builtinModelsEnabled() {
		return nil
	}
	if strings.ToLower(strings.TrimSpace(env("BS_FALLBACK_MODELS", "on"))) == "off" {
		return nil
	}
	return []Model{
		{ID: "gpt-6.1-sol-CO", Name: "备用 · GPT-6.1 Sol", Context: 128000, Vision: true, PricePerK: 0, Upstream: "gpt-6.1-sol-CO"},
		{ID: "gpt-6-astra-CO", Name: "备用 · GPT-6 Astra", Context: 128000, Vision: true, PricePerK: 0, Upstream: "gpt-6-astra-CO"},
		{ID: "gpt-6.3-astra-AS", Name: "备用 · GPT-6.3 Astra", Context: 128000, Vision: true, PricePerK: 0, Upstream: "gpt-6.3-astra-AS"},
		{ID: "claude-opus-5-5-HUB", Name: "备用 · Claude Opus 5.5", Context: 200000, Vision: true, PricePerK: 0, Upstream: "claude-opus-5-5-HUB"},
	}
}
