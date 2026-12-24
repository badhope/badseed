// Package modelcaps 统一推断与描述模型能力，供模型广场展示、自动选模与任务前校验使用。
package modelcaps

import (
	"regexp"
	"strings"
)

type Capabilities struct {
	Kind       string `json:"kind"`        // chat / embedding / image / audio / unknown
	Tools      bool   `json:"tools"`       // 支持 OpenAI 风格工具调用
	Vision     bool   `json:"vision"`      // 支持图片输入
	Streaming  bool   `json:"streaming"`   // 支持流式输出
	Reasoning  bool   `json:"reasoning"`   // 推理/思考型模型
	MaxContext int    `json:"max_context"` // 上下文窗口（tokens）
}

var (
	reEmbedding = regexp.MustCompile(`(?i)(^|[-_/])(embed|embedding|bge|e5|text-embedding|gte)([-_/]|$)`)
	reImageGen  = regexp.MustCompile(`(?i)(^|[-_/])(dall-?e|gpt-image|imagen|flux|stable-diffusion|sdxl|midjourney|seedream|wanx|kolors)([-_/]|$)`)
	reAudio     = regexp.MustCompile(`(?i)(^|[-_/])(whisper|tts|speech|audio|realtime)([-_/]|$)`)
	reReasoning = regexp.MustCompile(`(?i)(^|[-_/])(o1|o3|o4)([-_/].*)?$|reasoner|r1|qwq|thinking|deepseek-r1|reasoning|推理`)
)

// KindOf 根据模型 ID / 上游名判断模型类型；默认按聊天模型处理。
func KindOf(id, upstream string) string {
	for _, s := range []string{strings.TrimSpace(upstream), strings.TrimSpace(id)} {
		if s == "" {
			continue
		}
		if reEmbedding.MatchString(s) {
			return "embedding"
		}
		if reImageGen.MatchString(s) {
			return "image"
		}
		if reAudio.MatchString(s) {
			return "audio"
		}
	}
	return "chat"
}

// For 生成能力描述：Vision 来自模型配置（用户勾选或平台声明），Context 未配置时给保守默认值。
func For(id, name, upstream string, vision bool, context int) Capabilities {
	kind := KindOf(id, upstream)
	if kind == "" {
		kind = "chat"
	}
	probe := strings.TrimSpace(id) + " " + strings.TrimSpace(name)
	c := Capabilities{
		Kind:       kind,
		Vision:     vision && kind == "chat",
		Streaming:  kind == "chat",
		Tools:      kind == "chat",
		Reasoning:  kind == "chat" && reReasoning.MatchString(probe),
		MaxContext: context,
	}
	if c.MaxContext <= 0 {
		if kind == "chat" {
			c.MaxContext = 32000
		} else {
			c.MaxContext = 0
		}
	}
	return c
}

// SupportsAgent 判断模型是否能用于需要工具调用的智能体任务（聊天类模型才可）。
func SupportsAgent(id, name, upstream string) bool {
	return KindOf(id, upstream) == "chat"
}
