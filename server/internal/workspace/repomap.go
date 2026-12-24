package workspace

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type repoMapFile struct {
	Path    string
	Lang    string
	Lines   int
	Symbols []string
	Hits    []string
}

var symbolPatterns = map[string][]*regexp.Regexp{
	"go": {
		regexp.MustCompile(`^\s*func\s+(\([^)]*\)\s*)?([A-Za-z_]\w*)\s*\(`),
		regexp.MustCompile(`^\s*type\s+([A-Za-z_]\w*)\s+`),
	},
	"ts": {
		regexp.MustCompile(`^\s*(export\s+)?(default\s+)?(async\s+)?(function|class|interface|type|enum|const)\s+([A-Za-z_$][\w$]*)`),
		regexp.MustCompile(`^\s*(export\s+)?(const|let)\s+([A-Za-z_$][\w$]*)\s*=\s*(async\s*)?(\([^)]*\)|[A-Za-z_$][\w$]*)\s*=>`),
	},
	"py": {
		regexp.MustCompile(`^\s*(async\s+)?def\s+([A-Za-z_]\w*)\s*\(`),
		regexp.MustCompile(`^\s*class\s+([A-Za-z_]\w*)`),
	},
	"rust": {
		regexp.MustCompile(`^\s*(pub\s+)?(async\s+)?(fn|struct|enum|trait|impl)\s+([A-Za-z_]\w*)?`),
	},
	"java": {
		regexp.MustCompile(`^\s*(public|private|protected|static|final|abstract|\s)*(class|interface|enum|record)\s+([A-Za-z_]\w*)`),
		regexp.MustCompile(`^\s*(public|private|protected|static|final|synchronized|\s)+[\w<>\[\],\s]+\s+([A-Za-z_]\w*)\s*\(`),
	},
}

func repoLang(ext string) string {
	switch ext {
	case ".go":
		return "go"
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return "ts"
	case ".py":
		return "py"
	case ".rs":
		return "rust"
	case ".java", ".kt", ".cs":
		return "java"
	case ".c", ".h", ".cpp", ".hpp", ".cc":
		return "clike"
	}
	return ""
}

func symbolForLine(lang, line string) string {
	pats := symbolPatterns[lang]
	for _, re := range pats {
		if m := re.FindStringSubmatch(line); len(m) > 0 {
			sym := strings.TrimSpace(line)
			if len(sym) > 110 {
				sym = sym[:110] + "…"
			}
			return sym
		}
	}
	if lang == "clike" {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "class ") || strings.HasPrefix(t, "struct ") || strings.HasPrefix(t, "enum ") || strings.Contains(t, "(") && strings.HasSuffix(t, "{") && !strings.HasPrefix(t, "if") && !strings.HasPrefix(t, "for") && !strings.HasPrefix(t, "while") && !strings.HasPrefix(t, "switch") {
			if len(t) > 110 {
				t = t[:110] + "…"
			}
			return t
		}
	}
	return ""
}

// RepoMap 生成轻量的代码地图（文件 + 行数 + 顶层符号），可按关键词过滤；用于快速理解项目结构。
func RepoMap(root, query string, maxFiles int) string {
	if maxFiles <= 0 || maxFiles > 400 {
		maxFiles = 240
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var files []repoMapFile
	count := 0
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (skipDirs[name] || strings.HasPrefix(name, ".") || name == "dist" || name == "build" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if count >= maxFiles {
			return filepath.SkipDir
		}
		ext := strings.ToLower(filepath.Ext(p))
		lang := repoLang(ext)
		if lang == "" && !textExts[ext] {
			return nil
		}
		if strings.HasSuffix(p, ".lock") || strings.HasSuffix(p, ".min.js") || strings.HasSuffix(p, ".map") {
			return nil
		}
		st, e := d.Info()
		if e != nil || st.Size() > 512<<10 {
			return nil
		}
		rel, e := filepath.Rel(root, p)
		if e != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		f, e := os.Open(p)
		if e != nil {
			return nil
		}
		defer f.Close()
		count++
		rm := repoMapFile{Path: rel, Lang: lang}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 512<<10)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			ln := sc.Text()
			if lang != "" {
				if sym := symbolForLine(lang, ln); sym != "" {
					item := fmt.Sprintf("L%d %s", lineNo, sym)
					rm.Symbols = append(rm.Symbols, item)
				}
			}
			if q != "" && strings.Contains(strings.ToLower(ln), q) {
				t := strings.TrimSpace(ln)
				if len(t) > 160 {
					t = t[:160] + "…"
				}
				rm.Hits = append(rm.Hits, fmt.Sprintf("L%d %s", lineNo, t))
				if len(rm.Hits) >= 20 {
					// 继续扫描只为统计行数，不再追加命中
					rm.Hits = append(rm.Hits, "…")
				}
			}
		}
		rm.Lines = lineNo
		if q == "" || strings.Contains(strings.ToLower(rel), q) || len(rm.Symbols) > 0 || len(rm.Hits) > 0 {
			files = append(files, rm)
		}
		return nil
	})
	if q != "" {
		// 有命中行的文件优先，其次文件名/语言
		filtered := files[:0]
		for _, f := range files {
			if len(f.Hits) > 0 || strings.Contains(strings.ToLower(f.Path), q) {
				filtered = append(filtered, f)
			}
		}
		files = filtered
	}
	sort.SliceStable(files, func(i, j int) bool {
		if (len(files[i].Hits) > 0) != (len(files[j].Hits) > 0) {
			return len(files[i].Hits) > 0
		}
		return len(files[i].Symbols) > len(files[j].Symbols)
	})
	var b strings.Builder
	if q != "" {
		fmt.Fprintf(&b, "# 代码地图匹配：%q（%d 个文件，最多列出 40 个）\n", query, len(files))
	} else {
		fmt.Fprintf(&b, "# 代码地图（%d 个文件；仅列顶层符号，详细内容用 read / grep）\n", len(files))
	}
	shown := 0
	for _, f := range files {
		if shown >= 40 || b.Len() > 14000 {
			b.WriteString("…（还有更多文件未展示，可用 path 或 query 缩小范围）\n")
			break
		}
		shown++
		lang := f.Lang
		if lang == "" {
			lang = "text"
		}
		fmt.Fprintf(&b, "\n%s (%s, %d 行)\n", f.Path, lang, f.Lines)
		limit := 16
		for i, h := range f.Hits {
			if i >= 12 {
				break
			}
			fmt.Fprintf(&b, "  %s\n", h)
		}
		if len(f.Hits) == 0 {
			for i, s := range f.Symbols {
				if i >= limit {
					fmt.Fprintf(&b, "  …还有 %d 个符号\n", len(f.Symbols)-limit)
					break
				}
				fmt.Fprintf(&b, "  %s\n", s)
			}
		}
		if b.Len() > 14000 {
			break
		}
	}
	if len(files) == 0 {
		b.WriteString("没有匹配的文件或符号，可以换一个关键词试试。\n")
	}
	out := b.String()
	if len(out) > 15000 {
		out = out[:15000] + "\n…（已截断）"
	}
	return out
}
