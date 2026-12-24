// Package tokenizer 提供模型感知的 token 计数：内置 OpenAI cl100k_base / o200k_base 词表
// （纯 Go 实现，不依赖联网下载），按模型族选择编码；无对应编码的模型回退 cl100k_base 近似。
// 非 UTF-8 文本或编码器异常时退回保守字符估算，保证计费与上下文压缩永不 panic。
package tokenizer

import (
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/tiktoken-go/tokenizer/codec"
)

type Encoding string

const (
	EncCl100k    Encoding = "cl100k_base"
	EncO200k     Encoding = "o200k_base"
	EncHeuristic Encoding = "heuristic"
)

var (
	onceCl  sync.Once
	clCodec *codec.Codec
	onceO2  sync.Once
	o2Codec *codec.Codec
)

func cl100k() *codec.Codec {
	onceCl.Do(func() { clCodec = codec.NewCl100kBase() })
	return clCodec
}

func o200k() *codec.Codec {
	onceO2.Do(func() { o2Codec = codec.NewO200kBase() })
	return o2Codec
}

// EncodingForModel 选择词表：GPT-4o / GPT-4.1 / GPT-5 / o1 / o3 / o4 系列用 o200k_base，
// 其余模型（GPT-4、GPT-3.5、Qwen、DeepSeek、GLM 等）用 cl100k_base 近似。
func EncodingForModel(model string) Encoding {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndexByte(m, '/'); i >= 0 {
		m = m[i+1:]
	}
	for _, p := range []string{
		"gpt-4o", "chatgpt-4o", "gpt-4.1", "gpt-4.5", "gpt-5", "gpt-oss",
		"o1", "o3", "o4",
	} {
		if strings.HasPrefix(m, p) {
			return EncO200k
		}
	}
	return EncCl100k
}

// Count 返回文本在指定模型下的 token 数（使用内置词表精确计数）。
func Count(model, text string) int {
	if text == "" {
		return 0
	}
	enc := EncodingForModel(model)
	if !utf8.ValidString(text) {
		return heuristic(text)
	}
	var n int
	var err error
	switch enc {
	case EncO200k:
		n, err = o200k().Count(text)
	default:
		n, err = cl100k().Count(text)
	}
	if err != nil || n < 0 {
		return heuristic(text)
	}
	if n == 0 && text != "" {
		return 1
	}
	return n
}

// Estimate 返回 token 数与实际使用的编码名（heuristic 表示回退估算）。
func Estimate(model, text string) (int, Encoding) {
	if text == "" {
		return 0, EncodingForModel(model)
	}
	if !utf8.ValidString(text) {
		return heuristic(text), EncHeuristic
	}
	enc := EncodingForModel(model)
	var n int
	var err error
	switch enc {
	case EncO200k:
		n, err = o200k().Count(text)
	default:
		n, err = cl100k().Count(text)
	}
	if err != nil || n < 0 {
		return heuristic(text), EncHeuristic
	}
	if n == 0 {
		n = 1
	}
	return n, enc
}

// heuristic 是编码器不可用时的保守兜底：CJK 1 字 1 token，其他字节约 4 字节 1 token。
func heuristic(s string) int {
	if s == "" {
		return 0
	}
	if !utf8.ValidString(s) {
		return (len(s) + 3) / 4
	}
	cjk, other := 0, 0
	for _, r := range s {
		if (r >= 0x2E80 && r <= 0x9FFF) || (r >= 0xAC00 && r <= 0xD7AF) || (r >= 0xF900 && r <= 0xFAFF) || (r >= 0xFF00 && r <= 0xFFEF) {
			cjk++
		} else {
			other++
		}
	}
	t := cjk + (other+3)/4
	if t < 1 {
		t = 1
	}
	return t
}
