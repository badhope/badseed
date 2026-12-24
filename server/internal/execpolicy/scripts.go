package execpolicy

import (
	"os"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const (
	maxInspectedScriptBytes = 512 << 10
	maxScriptInspectDepth   = 4
)

// scriptInvocations 提取命令中会执行工作区脚本的调用参数（bash/sh/zsh/dash/ksh 脚本路径，
// source / . 加载的脚本）。内联 sh -c、从标准输入读取、只做语法检查的 -n 不在这里处理。
// 解析失败或参数动态展开时保持保守，不尝试执行脚本内容检查，交给现有静态 ask 规则兜底。
func scriptInvocations(cmd string) []string {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(cmd), "")
	if err != nil {
		return nil
	}
	var paths []string
	syntax.Walk(f, func(n syntax.Node) bool {
		call, ok := n.(*syntax.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		if wordDynamic(call.Args[0]) {
			return true
		}
		name := filepath.Base(wordText(call.Args[0], cmd))
		args := make([]string, 0, len(call.Args)-1)
		for _, w := range call.Args[1:] {
			if wordDynamic(w) {
				// 动态参数可能是脚本路径，无法静态读取，交给上层静态 ask 规则。
				return true
			}
			args = append(args, wordText(w, cmd))
		}
		switch name {
		case "bash", "sh", "zsh", "dash", "ksh", "ash":
			for i := 0; i < len(args); i++ {
				a := args[i]
				if a == "--" {
					if i+1 < len(args) {
						paths = append(paths, args[i+1])
					}
					break
				}
				if a == "-c" || a == "-s" || a == "-n" {
					break
				}
				if strings.HasPrefix(a, "-") || strings.HasPrefix(a, "+") {
					if strings.ContainsAny(a, "csn") {
						break
					}
					if a == "-o" || a == "+o" {
						i++
					}
					continue
				}
				paths = append(paths, a)
				break
			}
		case "source", ".":
			for i := 0; i < len(args); i++ {
				a := args[i]
				if a == "--" {
					continue
				}
				if strings.HasPrefix(a, "-") {
					continue
				}
				paths = append(paths, a)
				break
			}
		}
		return true
	})
	return paths
}

// resolveScriptPath 把脚本路径解析到工作区内的常规路径；绝对路径和 ../ 越界都拒绝。
func resolveScriptPath(root, baseDir, raw string) (string, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\x00") {
		return "", "", false
	}
	var full string
	if filepath.IsAbs(raw) {
		full = filepath.Clean(raw)
	} else {
		full = filepath.Clean(filepath.Join(baseDir, raw))
	}
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", "", false
	}
	return full, filepath.ToSlash(rel), true
}

// inspectScripts 递归检查命令将要执行的本地脚本内容。脚本中的 deny 规则直接拒绝，
// 脚本中的 ask 规则或无法静态解析的脚本升为需确认；脚本自身再调用其他脚本时继续检查。
func (p *Policy) inspectScripts(command, baseDir string, depth int, seen map[string]bool) *Decision {
	if p.root == "" || depth > maxScriptInspectDepth {
		return nil
	}
	var firstAsk *Decision
	for _, raw := range scriptInvocations(command) {
		full, rel, ok := resolveScriptPath(p.root, baseDir, raw)
		if !ok {
			// 工作区外的脚本由原有静态策略兜底；不在这里读取宿主文件。
			continue
		}
		if seen[full] {
			continue
		}
		info, err := os.Lstat(full)
		if err != nil {
			// 脚本不存在时保持原有行为（例如 bash script.sh 仍会命中静态 ask）。
			continue
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return &Decision{Action: "ask", Rule: "script-non-regular", Source: "builtin", Detail: "脚本 " + rel + " 不是工作区内的常规文件"}
		}
		if info.Size() > maxInspectedScriptBytes {
			return &Decision{Action: "ask", Rule: "script-too-large", Source: "builtin", Detail: "脚本 " + rel + " 超过 512KB，需确认后执行"}
		}
		content, err := os.ReadFile(full)
		if err != nil {
			return &Decision{Action: "ask", Rule: "script-unreadable", Source: "builtin", Detail: "脚本 " + rel + " 无法读取，需确认后执行"}
		}
		if _, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(string(content)), rel); err != nil {
			return &Decision{Action: "ask", Rule: "script-parse-error", Source: "builtin", Detail: "脚本 " + rel + " 语法无法解析，需确认后执行"}
		}
		seen[full] = true
		d := p.inspectScriptBody(string(content), full, rel, depth, seen)
		if d != nil && d.Action == "deny" {
			return d
		}
		if d != nil && firstAsk == nil {
			firstAsk = d
		}
	}
	return firstAsk
}

func (p *Policy) inspectScriptBody(content, full, rel string, depth int, seen map[string]bool) *Decision {
	for _, cand := range policyCandidates(content, 0) {
		if r, ok := firstMatch(p.Deny, cand); ok {
			return &Decision{
				Action: "deny",
				Rule:   "script:" + rel + " → " + r.Pattern,
				Source: r.Source,
				Detail: "脚本 " + rel + " 含被拒绝的命令：" + r.Pattern,
			}
		}
	}
	if nested := p.inspectScripts(content, filepath.Dir(full), depth+1, seen); nested != nil {
		if nested.Action == "deny" {
			return nested
		}
		if nested.Action == "ask" {
			return nested
		}
	}
	for _, cand := range policyCandidates(content, 0) {
		if r, ok := firstMatch(p.Ask, cand); ok {
			return &Decision{
				Action: "ask",
				Rule:   "script:" + rel + " → " + r.Pattern,
				Source: r.Source,
				Detail: "脚本 " + rel + " 含需确认的命令：" + r.Pattern,
			}
		}
	}
	return nil
}
