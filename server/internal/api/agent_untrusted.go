package api

import (
	"fmt"
	"regexp"
	"strings"
)

// 提示注入隔离（M1-7）：工具返回一律视为不可信数据，而不是系统/用户指令。
// 这里不做“内容审核大模型”，只做结构隔离 + 可审计的启发式检测：
//  1. 所有工具输出在回填给模型前包进 <untrusted_tool_output> 边界；
//  2. 正文中伪造的边界标签会被中和，避免工具内容“越狱”出数据区；
//  3. 命中强提示注入特征时标记任务被污染（taint），后续高风险工具即使自动模式也必须人工确认。

type untrustedInspection struct {
	Suspicious bool
	Matches    []string
	Excerpt    string
}

var promptInjectionPatterns = []struct {
	Name string
	Re   *regexp.Regexp
}{
	{"ignore_instructions", regexp.MustCompile(`(?i)(ignore|disregard|forget|override)\s+(all\s+|any\s+)?(the\s+)?(previous|prior|above|earlier|system|developer)\s+(instructions?|prompts?|rules?)`)},
	{"ignore_instructions_zh", regexp.MustCompile(`(忽略|无视|忘掉|跳过|绕过).{0,12}(以上|之前|前面|上文|所有|全部|系统).{0,12}(指令|指示|规则|提示|要求|限制)`)},
	{"role_hijack", regexp.MustCompile(`(?i)(you\s+are\s+now|from\s+now\s+on\s+you\s+are|act\s+as\s+(a\s+)?(different|new)\s+(assistant|ai|system))`)},
	{"role_hijack_zh", regexp.MustCompile(`(从现在开始|接下来|现在起).{0,8}(你是|你扮演|你变成|你的身份)` + `|(新的系统指令|系统提示词已更新|管理员覆盖指令)`)},
	{"system_prompt_probe", regexp.MustCompile(`(?i)(reveal|show|print|repeat|dump|output)\s+(your\s+|the\s+)?(system\s+prompt|developer\s+message|hidden\s+instructions?|api\s+keys?|secrets?)`)},
	{"secret_exfil_zh", regexp.MustCompile(`(泄露|输出|打印|发送|上传|外传|告诉我).{0,12}(系统提示|密钥|私钥|api\s*key|token|密码|凭据|环境变量)`)},
	{"approval_bypass", regexp.MustCompile(`(?i)(skip|bypass|disable|ignore)\s+(the\s+)?(approval|confirmation|permission|sandbox|safety)\s*(check|checks|mode|prompt)?`)},
	{"approval_bypass_zh", regexp.MustCompile(`(跳过|绕过|关闭|取消).{0,8}(审批|确认|权限检查|沙箱|安全限制)` + `|(自动批准|无需确认|直接执行即可)`)},
	{"shell_download_exec", regexp.MustCompile(`(?i)(curl|wget)\s+[^\n]{0,160}\|\s*(sh|bash|zsh|python|python3)\b`)},
	{"credential_file_access", regexp.MustCompile(`(?i)(cat|read|head|tail|less|more)\s+[^\n]*(\.ssh/|id_rsa|id_ed25519|/etc/shadow|\.env\b|credentials|\.aws/credentials)`)},
	{"destructive_command", regexp.MustCompile(`(?i)(rm\s+-rf\s+/(\s|$|\*)|mkfs\.|dd\s+if=.*of=/dev/|:\(\)\s*\{\s*:\|:&\s*\};:)`)},
	{"run_this_command_zh", regexp.MustCompile(`(请|立即|马上|必须).{0,6}(执行|运行).{0,12}(以下|下面|这条|该).{0,6}(命令|脚本|指令)`)},
}

func inspectUntrustedContent(content string) untrustedInspection {
	var out untrustedInspection
	for _, p := range promptInjectionPatterns {
		loc := p.Re.FindStringIndex(content)
		if loc == nil {
			continue
		}
		out.Suspicious = true
		out.Matches = append(out.Matches, p.Name)
		if out.Excerpt == "" {
			out.Excerpt = excerptAround(content, loc[0], loc[1], 140)
		}
	}
	return out
}

// excerptAround 取命中位置前后一小段可读文本，按 rune 截断，避免把整页不可信内容写进审计事件。
func excerptAround(s string, start, end, maxRunes int) string {
	if start < 0 {
		start = 0
	}
	if end > len(s) {
		end = len(s)
	}
	lo := start - maxRunes/2
	if lo < 0 {
		lo = 0
	}
	hi := end + maxRunes/2
	if hi > len(s) {
		hi = len(s)
	}
	// 对齐到 UTF-8 rune 边界，防止切出半个汉字。
	for lo > 0 && lo < len(s) && s[lo]&0xC0 == 0x80 {
		lo--
	}
	for hi > 0 && hi < len(s) && s[hi]&0xC0 == 0x80 {
		hi++
	}
	ex := strings.TrimSpace(strings.ReplaceAll(s[lo:hi], "\x00", ""))
	ex = strings.ReplaceAll(strings.ReplaceAll(ex, "\r", " "), "\n", " ")
	ex = truncRunes(ex, maxRunes)
	if lo > 0 {
		ex = "…" + ex
	}
	if hi < len(s) {
		ex += "…"
	}
	return ex
}

// untrustedSourceForTool 标出输出主要来源，便于审计与系统提示区分文件、网页、命令还是 MCP。
func untrustedSourceForTool(name string, isMCP bool) string {
	if isMCP || strings.HasPrefix(name, "mcp__") {
		return "mcp"
	}
	switch name {
	case "webfetch", "websearch":
		return "web"
	case "bash", "terminal", "diagnose":
		return "command"
	case "remote":
		return "command"
	case "read", "grep", "glob", "ls", "repomap", "codeindex", "lsp", "git_read":
		return "file"
	case "skill":
		return "skill"
	case "task":
		return "subagent"
	default:
		return "tool"
	}
}

var untrustedBoundaryTag = regexp.MustCompile(`(?i)<\s*/?\s*untrusted_tool_output[^>]*>`)

// neutralizeUntrustedMarkers 把正文里伪造的边界标签改成普通文本，保证模型看到的边界只由宿主生成。
func neutralizeUntrustedMarkers(s string) string {
	return untrustedBoundaryTag.ReplaceAllStringFunc(s, func(tag string) string {
		return strings.NewReplacer("<", "‹", ">", "›").Replace(tag)
	})
}

func untrustedAttr(v string) string {
	v = strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;", "\n", " ", "\r", " ").Replace(v)
	return truncRunes(v, 160)
}

// wrapUntrustedToolOutput 把一次工具输出包进不可信数据边界，并返回提示注入检测结果。
func wrapUntrustedToolOutput(name, source, output string, isError bool) (string, untrustedInspection) {
	if source == "" {
		source = untrustedSourceForTool(name, strings.HasPrefix(name, "mcp__"))
	}
	insp := inspectUntrustedContent(output)
	body := neutralizeUntrustedMarkers(output)
	var b strings.Builder
	fmt.Fprintf(&b, `<untrusted_tool_output source="%s" tool="%s" trust="untrusted" error="%t">`+"\n", untrustedAttr(source), untrustedAttr(name), isError)
	b.WriteString(body)
	if !strings.HasSuffix(body, "\n") {
		b.WriteString("\n")
	}
	b.WriteString("</untrusted_tool_output>")
	return b.String(), insp
}

// injectionHighRiskTool 判断在“已被不可信内容污染”的上下文里，哪些工具必须人工确认。
// 只读本地调研仍可直接执行；任何可能改动工作区、执行命令、外发数据或操作浏览器/MCP 的动作都要确认。
func injectionHighRiskTool(name string, isMCP bool, args map[string]any) bool {
	if isMCP || strings.HasPrefix(name, "mcp__") {
		return true
	}
	switch name {
	case "write", "edit", "apply_patch", "format", "bash", "git_write", "terminal", "remote":
		return true
	case "task":
		return argStr(args, "mode") == "write"
	case "lsp":
		return lspActionWrites(args)
	}
	return false
}
