package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"badseed.local/internal/workspace"
)

// runWorkspaceDiagnose 提供轻量只读项目诊断，作为完整 LSP 的实用替代：
// JSON 解析、Go vet、TypeScript --noEmit、Python AST 语法检查。
func runWorkspaceDiagnose(ctx context.Context, root string, args map[string]any) agentToolOutcome {
	sub := strings.TrimSpace(argStr(args, "path"))
	sub = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(sub)), "./")
	if sub == "." {
		sub = ""
	}
	if sub != "" {
		if _, clean, err := workspace.Resolve(root, sub); err != nil {
			return agentToolOutcome{Summary: "诊断 " + sub, Output: err.Error(), IsError: true}
		} else {
			sub = clean
		}
	}
	inScope := func(rel string) bool {
		if sub == "" {
			return true
		}
		return rel == sub || strings.HasPrefix(rel, sub+"/")
	}
	issues := []string{}
	notes := []string{}
	checked := []string{}

	// JSON 解析检查（任何项目都安全且很快）。
	jsonFiles, _ := workspace.Glob(root, "**/*.json", 300)
	jsonCount := 0
	for _, rel := range jsonFiles {
		if !inScope(rel) {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(rel))
		st, err := os.Stat(full)
		if err != nil || st.Size() > 256<<10 {
			continue
		}
		jsonCount++
		raw, err := os.ReadFile(full)
		if err != nil {
			issues = append(issues, rel+"：读取失败")
			continue
		}
		if !json.Valid(raw) {
			var tmp any
			msg := "JSON 语法错误"
			if e := json.Unmarshal(raw, &tmp); e != nil {
				msg = e.Error()
			}
			issues = append(issues, rel+"："+msg)
		}
		if jsonCount >= 120 {
			break
		}
	}
	if jsonCount > 0 {
		checked = append(checked, fmt.Sprintf("JSON %d 个", jsonCount))
	}

	// Go 项目：go vet 能发现多数编译与静态问题。
	if sub == "" {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			res := workspace.Exec(ctx, root, "go vet ./...", 90*time.Second)
			if res.TimedOut {
				issues = append(issues, "go vet 超时（90s）")
			} else if res.ExitCode != 0 {
				issues = append(issues, "go vet 失败：\n"+truncRunes(strings.TrimSpace(res.Output), 3000))
			} else {
				notes = append(notes, "go vet 通过")
			}
			checked = append(checked, "Go vet")
		}
	}

	// TypeScript 项目：仅使用本地已安装的 tsc，不联网下载依赖。
	if sub == "" {
		tsc := filepath.Join(root, "node_modules", ".bin", "tsc")
		if _, err := os.Stat(tsc); err == nil {
			if _, err := os.Stat(filepath.Join(root, "tsconfig.json")); err == nil {
				res := workspace.Exec(ctx, root, "./node_modules/.bin/tsc --noEmit", 120*time.Second)
				if res.TimedOut {
					issues = append(issues, "tsc 超时（120s）")
				} else if res.ExitCode != 0 {
					issues = append(issues, "TypeScript 类型检查失败：\n"+truncRunes(strings.TrimSpace(res.Output), 3000))
				} else {
					notes = append(notes, "TypeScript 类型检查通过")
				}
				checked = append(checked, "TypeScript")
			}
		}
	}

	// Python：用 ast.parse 只检查语法，不写 __pycache__。
	pyFiles, _ := workspace.Glob(root, "**/*.py", 80)
	pyScoped := []string{}
	for _, rel := range pyFiles {
		if inScope(rel) && len(pyScoped) < 25 {
			pyScoped = append(pyScoped, rel)
		}
	}
	if len(pyScoped) > 0 {
		script := `import ast,sys
bad=0
for p in sys.argv[1:]:
    try:
        ast.parse(open(p,encoding='utf-8').read(), filename=p)
    except Exception as e:
        print(f"{p}: {e}")
        bad+=1
sys.exit(1 if bad else 0)`
		parts := []string{shellQuote("python3"), "-c", shellQuote(script)}
		for _, rel := range pyScoped {
			parts = append(parts, shellQuote(filepath.Join(root, filepath.FromSlash(rel))))
		}
		res := workspace.Exec(ctx, root, strings.Join(parts, " "), 45*time.Second)
		if res.ExitCode != 0 || res.TimedOut {
			msg := strings.TrimSpace(res.Output)
			if res.TimedOut {
				msg = "语法检查超时"
			}
			issues = append(issues, "Python 语法检查失败：\n"+truncRunes(msg, 2000))
		} else {
			notes = append(notes, fmt.Sprintf("Python 语法通过（%d 个文件）", len(pyScoped)))
		}
		checked = append(checked, fmt.Sprintf("Python %d 个", len(pyScoped)))
	}

	var b strings.Builder
	if len(checked) > 0 {
		b.WriteString("已检查：" + strings.Join(checked, "、") + "\n")
	} else {
		b.WriteString("未发现可检查的 Go / TypeScript / Python / JSON 项目文件")
		if sub != "" {
			b.WriteString("（范围：" + sub + "）")
		}
		b.WriteString("\n")
	}
	for _, n := range notes {
		b.WriteString("✓ " + n + "\n")
	}
	if len(issues) > 0 {
		sort.Strings(issues)
		fmt.Fprintf(&b, "\n发现 %d 类问题：\n", len(issues))
		for i, it := range issues {
			if i >= 8 {
				b.WriteString("…（其余问题已截断）\n")
				break
			}
			b.WriteString("- " + it + "\n")
		}
	} else {
		b.WriteString("未发现问题。\n")
	}
	label := "诊断工作区"
	if sub != "" {
		label = "诊断 " + sub
	}
	return agentToolOutcome{Summary: label, Output: strings.TrimSpace(b.String()), IsError: len(issues) > 0}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
