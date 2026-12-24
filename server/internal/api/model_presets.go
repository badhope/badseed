package api

import (
	"net/http"

	"badseed.local/internal/store"
)

// ModelPreset 是国内主流 OpenAI 兼容模型服务商的接入预设：只预填公开的接口地址与常见模型 ID，
// API Key 仍由用户自己填写并仅保存在本人账号下，不内置任何厂商密钥。
type ModelPreset struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	BaseURL string   `json:"base_url"`
	KeyHint string   `json:"key_hint"`
	Note    string   `json:"note"`
	Models  []string `json:"models"`
}

var domesticModelPresets = []ModelPreset{
	{
		ID: "deepseek", Name: "DeepSeek", BaseURL: "https://api.deepseek.com/v1", KeyHint: "sk-…",
		Note: "官方 OpenAI 兼容接口；Key 在 DeepSeek 开放平台创建。", Models: []string{"deepseek-chat", "deepseek-reasoner"},
	},
	{
		ID: "qwen", Name: "通义千问（阿里云百炼）", BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", KeyHint: "sk-…",
		Note: "阿里云百炼 OpenAI 兼容模式，Key 在百炼控制台创建。", Models: []string{"qwen-plus", "qwen-max", "qwen-turbo"},
	},
	{
		ID: "glm", Name: "智谱 GLM", BaseURL: "https://open.bigmodel.cn/api/paas/v4", KeyHint: "API Key",
		Note: "智谱开放平台 OpenAI 兼容接口，Key 在智谱开放平台创建。", Models: []string{"glm-4-plus", "glm-4-flash", "glm-4v-plus"},
	},
	{
		ID: "doubao", Name: "豆包（火山方舟）", BaseURL: "https://ark.cn-beijing.volces.com/api/v3", KeyHint: "ARK API Key",
		Note: "火山方舟通常填写控制台里的推理接入点 ID（ep-…）或 Model ID；识别不到列表时可手动填模型 ID。", Models: []string{"doubao-1-5-pro-32k-250115"},
	},
	{
		ID: "kimi", Name: "Kimi（月之暗面）", BaseURL: "https://api.moonshot.cn/v1", KeyHint: "sk-…",
		Note: "月之暗面开放平台，Key 在 Moonshot 控制台创建。", Models: []string{"kimi-latest", "moonshot-v1-8k", "moonshot-v1-32k"},
	},
	{
		ID: "minimax", Name: "MiniMax", BaseURL: "https://api.minimax.chat/v1", KeyHint: "API Key",
		Note: "MiniMax 开放平台 OpenAI 兼容接口；模型 ID 以控制台当前可用为准，可点「识别可用模型」读取。", Models: []string{"MiniMax-Text-01", "abab6.5s-chat"},
	},
	{
		ID: "siliconflow", Name: "硅基流动 SiliconFlow", BaseURL: "https://api.siliconflow.cn/v1", KeyHint: "sk-…",
		Note: "硅基流动聚合接口，模型 ID 通常带厂商前缀（如 deepseek-ai/…）。", Models: []string{"deepseek-ai/DeepSeek-V3", "Qwen/Qwen2.5-72B-Instruct"},
	},
}

func (a *API) handleModelPresets(w http.ResponseWriter, r *http.Request, _ store.User) {
	writeJSON(w, 200, map[string]any{"presets": domesticModelPresets})
}
