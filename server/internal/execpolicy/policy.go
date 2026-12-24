// Package execpolicy 实现工作区命令执行策略：内置高危命令 deny / 需确认 ask 规则，
// 并允许用户通过 .badseed/policy.json 追加正则规则。判定优先级：deny > ask > allow > 默认。
package execpolicy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"badseed.local/internal/workspace"
)

type Config struct {
	Allow []string `json:"allow"`
	Ask   []string `json:"ask"`
	Deny  []string `json:"deny"`
}

type Rule struct {
	Pattern string `json:"pattern"`
	Source  string `json:"source,omitempty"` // builtin / workspace
	re      *regexp.Regexp
}

type Decision struct {
	Action string `json:"action"` // allow / ask / deny
	Rule   string `json:"rule,omitempty"`
	Source string `json:"source,omitempty"` // builtin / workspace
	Detail string `json:"detail,omitempty"`
}

type Policy struct {
	Allow []Rule `json:"-"`
	Ask   []Rule `json:"-"`
	Deny  []Rule `json:"-"`
	// Custom 仅保存用户文件中的规则，供接口回显；内置规则始终生效。
	Custom Config `json:"custom"`
	// root 是策略绑定的工作区目录，用于在执行 bash/sh/source 等脚本前静态检查脚本正文。
	root string
}

var builtinDeny = []string{
	`(?i)\brm\s+(-[a-z]*[rf][a-z]*\s+)+(/|\*|~)(\s|$)`,
	`(?i)\bmkfs(\.|\s|$)`,
	`(?i)\b(shutdown|reboot|poweroff|halt)\b`,
	`(?i)\bdd\s+.*of=/dev/`,
	`:\(\)\s*\{\s*:\|:&\s*\};:`,
	`(?i)\bchmod\s+(-[a-z]*R[a-z]*\s+)+0?00\s+/`,
	`(?i)(>|of=)\s*/dev/(sd|vd|nvme|hd)`,
}

var builtinAsk = []string{
	`(?i)(^|[;&|]\s*)sudo(\s|$)`,
	`(?i)\bgit\s+push\b`,
	`(?i)\bgit\s+reset\s+--hard\b`,
	`(?i)\bgit\s+clean\s+-[a-z]*f`,
	`(?i)\b(npm|pnpm|yarn)\s+publish\b`,
	`(?i)\bcargo\s+publish\b`,
	`(?i)\btwine\s+upload\b`,
	`(?i)\b(docker|podman)\s+push\b`,
	`(?i)\bgh\s+release\s+create\b`,
	`(?i)\bkubectl\s+delete\b`,
	`(?i)\bterraform\s+destroy\b`,
	`(?i)(curl|wget)[^|]*\|\s*(sudo\s+)?(ba|z|da)?sh\b`,
	`(?i)\brm\s+-[a-z]*[rf][a-z]*\s+`,
	`(?i)\b(shred|wipe)\b`,
	`(?i)\b(base64|xxd)\b.*\|\s*(ba)?sh\b`,
	`(?i)\beval\b.*\b(rm|curl|wget)\b`,
	`(?i)\beval\b`,
	`(?i)(^|[;&|]\s*)(alias|source)\s+\S`,
	`(?i)(^|[;&|]\s*)\.\s+\S`,
	`(?i)(^|[;&|(]\s*|\s)(?:ba|z|da|k|a)?sh\s+([^-n\s]\S*|-[^n\s-]\S*\s+\S)`,
	`(?i)(^|[|;&]\s*)(sh|bash|zsh|dash)\s*$`,
}

var builtinAllow = []string{
	`^(pwd|ls|cat|head|tail|wc|grep|rg|echo|printf|which|whoami|uname|date|env|id|type)(\s|$)`,
	`^git\s+(status|diff|log|show|blame|rev-parse|ls-files|describe)(\s|$)`,
	`^git\s+remote\s+(-v|show)(\s|$)`,
	`^git\s+branch\s+(-a|-r|--list|--show-current)(\s|$)`,
	`^git\s+branch$`,
	`^go\s+(version|env|list)(\s|$)`,
	`^node\s+(-v|--version)$`,
	`^npm\s+(-v|--version)$`,
	`^python3?\s+(--version|-V)$`,
	`^rg\s+`,
}

func compileRules(patterns []string, source string) ([]Rule, error) {
	out := make([]Rule, 0, len(patterns))
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		re, err := regexp.Compile(p)
		if err != nil {
			return out, fmt.Errorf("%s 规则 %q 不是合法正则：%v", source, p, err)
		}
		out = append(out, Rule{Pattern: p, Source: source, re: re})
	}
	return out, nil
}

func Default() *Policy {
	p := &Policy{}
	var err error
	if p.Deny, err = compileRules(builtinDeny, "builtin"); err != nil {
		panic("内置 deny 规则非法：" + err.Error())
	}
	if p.Ask, err = compileRules(builtinAsk, "builtin"); err != nil {
		panic("内置 ask 规则非法：" + err.Error())
	}
	if p.Allow, err = compileRules(builtinAllow, "builtin"); err != nil {
		panic("内置 allow 规则非法：" + err.Error())
	}
	return p
}

func BuiltinConfig() Config {
	return Config{Allow: append([]string{}, builtinAllow...), Ask: append([]string{}, builtinAsk...), Deny: append([]string{}, builtinDeny...)}
}

// Normalize 校验并清洗用户提交的策略配置。
func Normalize(cfg Config) (Config, error) {
	var out Config
	var err error
	cleanList := func(name string, in []string) ([]string, error) {
		if len(in) > 60 {
			return nil, fmt.Errorf("%s 最多 60 条规则", name)
		}
		seen := map[string]bool{}
		out := make([]string, 0, len(in))
		for _, raw := range in {
			p := strings.TrimSpace(raw)
			if p == "" || seen[p] {
				continue
			}
			if len(p) > 200 {
				return nil, fmt.Errorf("%s 规则过长（最多 200 字符）", name)
			}
			if _, err := regexp.Compile(p); err != nil {
				return nil, fmt.Errorf("%s 规则 %q 不是合法正则：%v", name, p, err)
			}
			seen[p] = true
			out = append(out, p)
		}
		return out, nil
	}
	if out.Allow, err = cleanList("allow", cfg.Allow); err != nil {
		return Config{}, err
	}
	if out.Ask, err = cleanList("ask", cfg.Ask); err != nil {
		return Config{}, err
	}
	if out.Deny, err = cleanList("deny", cfg.Deny); err != nil {
		return Config{}, err
	}
	return out, nil
}

// Load 读取工作区策略文件并合并内置规则；文件不存在时只使用内置规则。
// 即使自定义规则有误，也会返回内置策略用于兜底。
func Load(root string) (*Policy, error) {
	p := Default()
	if abs, err := filepath.Abs(root); err == nil {
		p.root = abs
	} else {
		p.root = filepath.Clean(root)
	}
	probe := filepath.Join(root, ".badseed", "policy.json")
	lst, lerr := os.Lstat(probe)
	if lerr != nil {
		if os.IsNotExist(lerr) {
			return p, nil
		}
		return p, fmt.Errorf("读取 policy.json 失败：%v", lerr)
	}
	if lst.Mode()&os.ModeSymlink != 0 {
		return p, errors.New("policy.json 不能是符号链接")
	}
	full, _, err := workspace.ResolveInternal(root, ".badseed/policy.json")
	if err != nil {
		return p, fmt.Errorf("读取 policy.json 失败：%v", err)
	}
	info, err := os.Stat(full)
	if err != nil {
		return p, fmt.Errorf("读取 policy.json 失败：%v", err)
	}
	if !info.Mode().IsRegular() {
		return p, errors.New("policy.json 必须是常规文件")
	}
	if info.Size() > 128<<10 {
		return p, errors.New("policy.json 过大（最多 128KB）")
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return p, fmt.Errorf("读取 policy.json 失败：%v", err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return p, nil
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return p, fmt.Errorf("policy.json 不是合法 JSON：%v", err)
	}
	cfg, err = Normalize(cfg)
	if err != nil {
		return p, err
	}
	p.Custom = cfg
	add := func(dst *[]Rule, patterns []string) {
		more, _ := compileRules(patterns, "workspace")
		*dst = append(*dst, more...)
	}
	add(&p.Allow, cfg.Allow)
	add(&p.Ask, cfg.Ask)
	add(&p.Deny, cfg.Deny)
	return p, nil
}

var builtinAllowUnsafe = regexp.MustCompile("[;&|`$<>()\n\r]|--output|(^|\\s)-o(\\s|$)")

func firstMatch(rules []Rule, command string) (Rule, bool) {
	for _, r := range rules {
		if r.re.MatchString(command) {
			return r, true
		}
	}
	return Rule{}, false
}

// Evaluate 返回命令策略判定。空命令或没有命中任何规则时动作为空字符串（按调用方权限模式默认处理）。
// 判定覆盖完整命令、引号外拆出的每个命令段，以及 $(...) / 反引号里的命令替换。
func (p *Policy) Evaluate(command string) Decision {
	if p == nil {
		p = Default()
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return Decision{}
	}
	candidates := policyCandidates(command, 0)
	// 1) deny 最高优先级：任意一段或嵌套命令命中就拒绝。
	for _, cand := range candidates {
		if r, ok := firstMatch(p.Deny, cand); ok {
			return Decision{Action: "deny", Rule: r.Pattern}
		}
	}
	// 1.5) 脚本预检：bash/sh/source 调用的工作区脚本先解析正文，脚本内的 deny 直接拒绝，
	//      脚本内的 ask 或无法静态解析的脚本升为需确认；不能只检查外层命令字符串。
	if p.root != "" {
		if sd := p.inspectScripts(command, p.root, 0, map[string]bool{}); sd != nil {
			if sd.Action == "deny" || sd.Action == "ask" {
				return *sd
			}
		}
	}
	// 2) ask：任意一段或嵌套命令命中就要求确认，即使外层是自动模式。
	for _, cand := range candidates {
		if r, ok := firstMatch(p.Ask, cand); ok {
			return Decision{Action: "ask", Rule: r.Pattern}
		}
	}
	// 动态命令名（如 $CMD -rf /）无法静态判断真实程序，即使在自动模式也要求确认。
	an := analyzeShell(command)
	if an.dynamicCommand {
		return Decision{Action: "ask", Rule: "shell-dynamic-command", Source: "builtin"}
	}
	// 3) allow：按简单命令逐段放行；只有每一段都命中允许规则、且没有重定向/子 shell/控制结构/
	//    语法错误/动态命令名时才自动放行。内置规则只作用于不含控制符或 --output 的单条简单命令。
	if an.hasSubshell || an.hasRedirect || an.hasControl || an.parseError || len(an.segments) == 0 {
		return Decision{}
	}
	firstRule := ""
	for _, seg := range an.segments {
		if seg.hasRedirect {
			return Decision{}
		}
		r, ok := firstMatch(p.Allow, seg.text)
		if !ok {
			return Decision{}
		}
		if r.Source == "builtin" && builtinAllowUnsafe.MatchString(seg.text) {
			return Decision{}
		}
		if firstRule == "" {
			firstRule = r.Pattern
		}
	}
	if firstRule != "" {
		return Decision{Action: "allow", Rule: firstRule}
	}
	return Decision{}
}
