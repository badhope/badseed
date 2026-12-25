// Package textindex 提供代码与知识库共用的 FTS5 分词、查询和向量编解码能力，
// 避免两套检索互相复制粘贴。
package textindex

import (
	"encoding/binary"
	"math"
	"strings"
	"unicode"
)

var queryStopWords = map[string]bool{
	"the": true, "a": true, "an": true, "is": true, "are": true, "was": true, "were": true,
	"be": true, "been": true, "to": true, "of": true, "in": true, "on": true, "at": true,
	"for": true, "and": true, "or": true, "not": true, "with": true, "from": true, "by": true,
	"as": true, "it": true, "this": true, "that": true, "how": true, "what": true,
	"where": true, "which": true, "who": true, "when": true, "why": true, "do": true,
	"does": true, "did": true, "can": true, "could": true, "should": true, "would": true,
	"please": true, "find": true, "show": true, "me": true,
	"在哪": true, "哪里": true, "怎么": true, "如何": true, "什么": true, "请问": true,
	"帮我": true, "查找": true, "寻找": true, "一下": true, "哪儿": true, "位置": true,
	"的": true, "了": true, "吗": true, "呢": true, "是": true, "在": true,
}

func splitASCIIWord(word string) []string {
	if word == "" {
		return nil
	}
	var out []string
	add := func(s string) {
		s = strings.ToLower(s)
		if s == "" || isAllDigits(s) {
			return
		}
		if len([]rune(s)) >= 2 {
			out = append(out, s)
		}
	}
	add(word)
	rs := []rune(word)
	start := 0
	for i := 1; i < len(rs); i++ {
		prev, cur := rs[i-1], rs[i]
		nextLower := i+1 < len(rs) && unicode.IsLower(rs[i+1])
		if (unicode.IsLower(prev) && unicode.IsUpper(cur)) ||
			(unicode.IsUpper(prev) && unicode.IsUpper(cur) && nextLower) ||
			(unicode.IsLetter(prev) && unicode.IsDigit(cur)) ||
			(unicode.IsDigit(prev) && unicode.IsLetter(cur)) {
			add(strings.ToLower(string(rs[start:i])))
			start = i
		}
	}
	add(strings.ToLower(string(rs[start:])))
	return out
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return len(s) > 0
}

// Tokenize 把文本切成适合 FTS5 的词项：ASCII 按 camelCase / snake_case / 分隔符拆词，
// 中文输出单字 + 二元组，避免 unicode61 把整句当成一个词。
func Tokenize(text string) []string {
	var out []string
	var ascii []rune
	var cjk []rune
	flushASCII := func() {
		if len(ascii) == 0 {
			return
		}
		word := string(ascii)
		ascii = ascii[:0]
		out = append(out, splitASCIIWord(word)...)
	}
	flushCJK := func() {
		if len(cjk) == 0 {
			return
		}
		run := cjk
		cjk = nil
		for _, r := range run {
			out = append(out, string(r))
		}
		for i := 0; i+1 < len(run); i++ {
			out = append(out, string(run[i:i+2]))
		}
	}
	for _, r := range text {
		switch {
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			flushCJK()
			ascii = append(ascii, r)
		case r >= 0x4E00 && r <= 0x9FFF:
			flushASCII()
			cjk = append(cjk, r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return out
}

// QueryTokens 从自然语言或标识符查询里提取检索词项（去停用词、去重）。
func QueryTokens(query string) []string {
	raw := Tokenize(query)
	out := make([]string, 0, len(raw))
	hasMulti := false
	for _, t := range raw {
		if queryStopWords[t] {
			continue
		}
		if len([]rune(t)) >= 2 {
			hasMulti = true
		}
		out = append(out, t)
	}
	if hasMulti {
		filtered := out[:0]
		for _, t := range out {
			if len([]rune(t)) >= 2 {
				filtered = append(filtered, t)
			}
		}
		out = filtered
	}
	return DedupeStrings(out, 24)
}

// DedupeStrings 去重并限制数量。
func DedupeStrings(in []string, max int) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

// JoinTokens 用空格拼接词项写入 FTS5。
func JoinTokens(tokens []string) string {
	return strings.Join(DedupeStrings(tokens, 0), " ")
}

// FTSExpr 构造 OR 语义的 FTS5 MATCH 表达式；ASCII 长词支持前缀匹配。
func FTSExpr(qTokens []string) string {
	parts := make([]string, 0, len(qTokens))
	for _, t := range qTokens {
		if t == "" {
			continue
		}
		if isASCII(t) && len(t) >= 3 {
			parts = append(parts, `"`+t+`"*`)
		} else {
			parts = append(parts, `"`+t+`"`)
		}
	}
	return strings.Join(parts, " OR ")
}

func isASCII(s string) bool {
	for _, r := range s {
		if r >= 128 {
			return false
		}
	}
	return true
}

// NormalizeVec 返回归一化向量与原向量模长。
func NormalizeVec(v []float32) ([]float32, float64) {
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	norm = math.Sqrt(norm)
	if norm == 0 {
		return v, 0
	}
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(float64(x) / norm)
	}
	return out, norm
}

// EncodeVec 把归一化向量编码为 float32 小端 BLOB。
func EncodeVec(v []float32) []byte {
	n, _ := NormalizeVec(v)
	b := make([]byte, len(n)*4)
	for i, x := range n {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(x))
	}
	return b
}

// DecodeVec 解码 BLOB 为 float32 向量。
func DecodeVec(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

// DotVec 计算两个向量点积（归一化向量即余弦相似度）。
func DotVec(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}
