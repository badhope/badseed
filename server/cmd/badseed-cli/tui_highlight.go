package main

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var tuiCodeKeywords = map[string]bool{
	"package": true, "import": true, "func": true, "type": true, "struct": true, "interface": true,
	"return": true, "if": true, "else": true, "for": true, "range": true, "switch": true, "case": true,
	"default": true, "break": true, "continue": true, "go": true, "defer": true, "var": true, "const": true,
	"nil": true, "true": true, "false": true, "error": true, "string": true, "int": true, "bool": true,
	"export": true, "from": true, "let": true, "async": true, "await": true, "function": true,
	"class": true, "new": true, "this": true, "def": true, "lambda": true, "None": true, "True": true,
	"False": true, "public": true, "private": true, "static": true, "void": true, "try": true, "catch": true,
}

func tuiIsIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func tuiIsIdentPart(c byte) bool {
	return tuiIsIdentStart(c) || (c >= '0' && c <= '9')
}

// tuiHighlightCode 对一行代码做轻量语法高亮：注释、字符串、关键字；未识别内容保持原样，不改变文本内容与宽度。
func tuiHighlightCode(line string) string {
	comment := lipgloss.NewStyle().Foreground(tuiFaint).Italic(true)
	str := lipgloss.NewStyle().Foreground(tuiWarn)
	kw := lipgloss.NewStyle().Foreground(tuiInfo).Bold(true)
	var b strings.Builder
	i := 0
	for i < len(line) {
		c := line[i]
		// 注释：行首（忽略空白）出现 // 或 # 时整段着色。
		if (c == '/' && i+1 < len(line) && line[i+1] == '/') && strings.TrimSpace(line[:i]) == "" {
			b.WriteString(comment.Render(line[i:]))
			break
		}
		if c == '#' && strings.TrimSpace(line[:i]) == "" {
			b.WriteString(comment.Render(line[i:]))
			break
		}
		if c == '"' || c == '\'' || c == '`' {
			j := i + 1
			for j < len(line) {
				if line[j] == '\\' && c != '`' && j+1 < len(line) {
					j += 2
					continue
				}
				if line[j] == c {
					j++
					break
				}
				j++
			}
			b.WriteString(str.Render(line[i:j]))
			i = j
			continue
		}
		if tuiIsIdentStart(c) {
			j := i + 1
			for j < len(line) && tuiIsIdentPart(line[j]) {
				j++
			}
			word := line[i:j]
			if tuiCodeKeywords[word] {
				b.WriteString(kw.Render(word))
			} else {
				b.WriteString(word)
			}
			i = j
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}
