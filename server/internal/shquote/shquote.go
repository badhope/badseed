// Package shquote 提供 POSIX shell 单参数安全转义，统一复用成熟 shell 语法库 mvdan.cc/sh/v3。
package shquote

import (
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Quote 返回在 POSIX shell 中作为一个完整参数、且展开后严格等于 s 的字符串。
func Quote(s string) string {
	if q, err := syntax.Quote(s, syntax.LangPOSIX); err == nil {
		return q
	}
	// 极端情况（例如含 NUL 字节无法被 shell 表达）保留兜底单引号转义，避免返回空串或 panic。
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Join 把参数逐个安全转义后用空格拼接成一条 shell 命令行。
func Join(args ...string) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = Quote(a)
	}
	return strings.Join(parts, " ")
}
