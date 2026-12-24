package execpolicy

import (
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

type shellSegment struct {
	text        string
	hasRedirect bool
}

type shellAnalysis struct {
	segments       []shellSegment
	hasSubshell    bool
	hasRedirect    bool
	hasControl     bool
	dynamicCommand bool
	parseError     bool
}

// analyzeShell 用完整 bash 语法树提取所有简单命令：复合语句、控制结构、子 shell、
// 命令替换、重定向都由 AST 识别，不再依赖引号/分号手写扫描。解析失败时退回轻量词法
// 分析并标记 parseError；调用方会禁止自动放行，避免畸形输入绕过 allow。
func analyzeShell(cmd string) shellAnalysis {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(cmd), "")
	if err != nil {
		an := analyzeShellLexical(cmd)
		an.parseError = true
		return an
	}
	var out shellAnalysis
	syntax.Walk(f, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.CallExpr:
			if text := callText(x, cmd); text != "" {
				out.segments = append(out.segments, shellSegment{text: text})
			}
			if len(x.Args) > 0 && wordDynamic(x.Args[0]) {
				out.dynamicCommand = true
			}
		case *syntax.Redirect:
			out.hasRedirect = true
		case *syntax.Subshell, *syntax.CmdSubst, *syntax.ProcSubst:
			out.hasSubshell = true
		case *syntax.IfClause, *syntax.ForClause, *syntax.WhileClause, *syntax.CaseClause,
			*syntax.Block, *syntax.FuncDecl, *syntax.ArithmCmd, *syntax.TestClause,
			*syntax.DeclClause, *syntax.LetClause, *syntax.TimeClause, *syntax.CoprocClause,
			*syntax.TryClause, *syntax.RepeatClause:
			out.hasControl = true
		case *syntax.Stmt:
			if x.Background {
				out.hasControl = true
			}
		}
		return true
	})
	if out.hasRedirect {
		for i := range out.segments {
			out.segments[i].hasRedirect = true
		}
	}
	return out
}

// callText 把一个简单命令还原为去引号后的文本，供正则规则匹配。
// 引号内的高危字样仍会暴露给规则（保守拦截）；命令替换保留 $() 形式以触发不安全判定。
func callText(c *syntax.CallExpr, src string) string {
	parts := make([]string, 0, len(c.Assigns)+len(c.Args))
	for _, a := range c.Assigns {
		parts = append(parts, sliceText(a.Pos(), a.End(), src))
	}
	for _, w := range c.Args {
		parts = append(parts, wordText(w, src))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

func sliceText(start, end syntax.Pos, src string) string {
	a, b := int(start.Offset()), int(end.Offset())
	if a < 0 || b > len(src) || a >= b {
		return ""
	}
	return src[a:b]
}

func wordText(w *syntax.Word, src string) string {
	if w == nil {
		return ""
	}
	var b strings.Builder
	for _, p := range w.Parts {
		writePart(&b, p, src)
	}
	return b.String()
}

func writePart(b *strings.Builder, p syntax.WordPart, src string) {
	switch x := p.(type) {
	case *syntax.Lit:
		b.WriteString(x.Value)
	case *syntax.SglQuoted:
		b.WriteString(x.Value)
	case *syntax.DblQuoted:
		for _, q := range x.Parts {
			writePart(b, q, src)
		}
	default:
		b.WriteString(sliceText(p.Pos(), p.End(), src))
	}
}

// wordDynamic 判断命令名是否含变量展开/命令替换/算术展开等运行期才确定的内容。
func wordDynamic(w *syntax.Word) bool {
	if w == nil {
		return false
	}
	for _, p := range w.Parts {
		if partDynamic(p) {
			return true
		}
	}
	return false
}

func partDynamic(p syntax.WordPart) bool {
	switch x := p.(type) {
	case *syntax.ParamExp, *syntax.CmdSubst, *syntax.ArithmExp, *syntax.ProcSubst:
		return true
	case *syntax.DblQuoted:
		for _, q := range x.Parts {
			if partDynamic(q) {
				return true
			}
		}
	}
	return false
}

// analyzeShellLexical 是语法解析失败时的保守回退：拆分引号外的命令分隔符与命令替换。
func analyzeShellLexical(cmd string) shellAnalysis {
	var out shellAnalysis
	var cur strings.Builder
	curRedirect := false
	flush := func() {
		text := strings.TrimSpace(cur.String())
		if text != "" {
			out.segments = append(out.segments, shellSegment{text: text, hasRedirect: curRedirect})
			if curRedirect {
				out.hasRedirect = true
			}
		}
		cur.Reset()
		curRedirect = false
	}
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(cmd); {
		c := cmd[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			i++
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(c)
			}
			i++
			continue
		}
		if inDouble {
			if c == '\\' {
				escaped = true
				i++
				continue
			}
			if c == '"' {
				inDouble = false
				i++
				continue
			}
			if c == '$' && i+1 < len(cmd) && cmd[i+1] == '(' {
				inner, end := extractParen(cmd, i+2)
				cur.WriteString("$(" + inner + ")")
				i = end
				continue
			}
			if c == '`' {
				inner, end := extractBacktick(cmd, i+1)
				cur.WriteString("`" + inner + "`")
				i = end
				continue
			}
			cur.WriteByte(c)
			i++
			continue
		}
		switch c {
		case '\\':
			escaped = true
			i++
		case '\'':
			inSingle = true
			i++
		case '"':
			inDouble = true
			i++
		case '#':
			if cur.Len() == 0 || strings.HasSuffix(cur.String(), " ") || strings.HasSuffix(cur.String(), "\t") {
				for i < len(cmd) && cmd[i] != '\n' {
					i++
				}
			} else {
				cur.WriteByte(c)
				i++
			}
		case '$':
			if i+1 < len(cmd) && cmd[i+1] == '(' {
				inner, end := extractParen(cmd, i+2)
				out.hasSubshell = true
				cur.WriteString("$(" + inner + ")")
				i = end
				continue
			}
			cur.WriteByte(c)
			i++
		case '`':
			inner, end := extractBacktick(cmd, i+1)
			out.hasSubshell = true
			cur.WriteString("`" + inner + "`")
			i = end
		case ';':
			flush()
			i++
			if i < len(cmd) && cmd[i] == ';' {
				i++
			}
		case '|':
			flush()
			if i+1 < len(cmd) && cmd[i+1] == '|' {
				i += 2
			} else {
				i++
			}
		case '&':
			flush()
			if i+1 < len(cmd) && cmd[i+1] == '&' {
				i += 2
			} else {
				i++
			}
		case '\n', '\r':
			flush()
			i++
		case '<', '>':
			curRedirect = true
			cur.WriteByte(c)
			i++
		case '(', ')':
			out.hasSubshell = true
			cur.WriteByte(c)
			i++
		default:
			cur.WriteByte(c)
			i++
		}
	}
	flush()
	return out
}

func extractParen(s string, start int) (inner string, end int) {
	depth := 1
	inSingle, inDouble, esc := false, false, false
	for i := start; i < len(s); i++ {
		c := s[i]
		if esc {
			esc = false
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' {
				esc = true
			} else if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\\':
			esc = true
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[start:i], i + 1
			}
		}
	}
	return s[start:], len(s)
}

func extractBacktick(s string, start int) (inner string, end int) {
	esc := false
	for i := start; i < len(s); i++ {
		if esc {
			esc = false
			continue
		}
		if s[i] == '\\' {
			esc = true
			continue
		}
		if s[i] == '`' {
			return s[start:i], i + 1
		}
	}
	return s[start:], len(s)
}

// policyCandidates 返回完整命令、每个简单命令段以及嵌套命令替换中的命令文本。
func policyCandidates(cmd string, depth int) []string {
	if depth > 4 || strings.TrimSpace(cmd) == "" {
		return nil
	}
	out := []string{cmd}
	an := analyzeShell(cmd)
	for _, seg := range an.segments {
		if seg.text != cmd {
			out = append(out, seg.text)
		}
	}
	// 语法树已遍历全部嵌套 CmdSubst（含反引号），因此段列表本身包含内部命令；
	// 保留轻量递归补漏，覆盖解析失败时的回退分析。
	if an.parseError {
		for _, inner := range extractSubsFromLexical(cmd) {
			out = append(out, policyCandidates(inner, depth+1)...)
		}
	}
	return out
}

// extractSubsFromLexical 提取 $() 与反引号中的原始文本，仅在语法解析失败时兜底。
func extractSubsFromLexical(cmd string) []string {
	var out []string
	var scan func(s string)
	scan = func(s string) {
		inSingle, inDouble, esc := false, false, false
		for i := 0; i < len(s); i++ {
			c := s[i]
			if esc {
				esc = false
				continue
			}
			if inSingle {
				if c == '\'' {
					inSingle = false
				}
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '\'' && !inDouble {
				inSingle = true
				continue
			}
			if c == '"' {
				inDouble = !inDouble
				continue
			}
			if c == '$' && i+1 < len(s) && s[i+1] == '(' {
				inner, end := extractParen(s, i+2)
				out = append(out, inner)
				scan(inner)
				i = end - 1
				continue
			}
			if c == '`' {
				inner, end := extractBacktick(s, i+1)
				out = append(out, inner)
				scan(inner)
				i = end - 1
			}
		}
	}
	scan(cmd)
	return out
}
