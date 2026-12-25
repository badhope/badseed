package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"badseed.local/internal/codeindex"
	"badseed.local/internal/lsp"
	"badseed.local/internal/workspace"
)

// lspResolveReadableFile 校验 LSP 工具要读取的普通文本文件（工作区内、非保留目录、不超过 1MB）。
func lspResolveReadableFile(root, path string) (full, clean string, raw []byte, err error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", "", nil, errors.New("缺少 path")
	}
	full, clean, err = workspace.Resolve(root, path)
	if err != nil {
		return "", "", nil, err
	}
	if workspace.IsReservedPath(clean) {
		return "", "", nil, errors.New(".badseed 是系统保留目录")
	}
	st, err := os.Stat(full)
	if err != nil || st.IsDir() {
		return "", "", nil, errors.New("文件不存在或不是普通文件")
	}
	if st.Size() > 1<<20 {
		return "", "", nil, errors.New("文件超过 1MB，不适合单次 LSP 查询")
	}
	raw, err = os.ReadFile(full)
	if err != nil {
		return "", "", nil, err
	}
	return full, clean, raw, nil
}

// isTypeScriptLanguageServer 判断是否为 typescript-language-server（它的 tsserver 只在打开同项目其他文件后才把整个工程纳入语义分析）。
func isTypeScriptLanguageServer(sc LSPServerConfig) bool {
	base := strings.ToLower(filepath.Base(sc.Command))
	return strings.Contains(base, "typescript-language-server") || base == "tsserver"
}

// primeTypeScriptProject 在 TypeScript 项目里额外打开 1-2 个同项目文件，触发 tsserver 加载 tsconfig 工程，
// 让跨文件 rename / references / definition / codeAction 能覆盖未打开的文件。
func primeTypeScriptProject(cctx context.Context, client *lsp.Client, root, clean string, sc LSPServerConfig) {
	if !isTypeScriptLanguageServer(sc) {
		return
	}
	ext := strings.ToLower(filepath.Ext(clean))
	patterns := []string{"**/*.ts", "**/*.tsx"}
	if ext == ".js" || ext == ".jsx" || ext == ".mjs" || ext == ".cjs" {
		patterns = []string{"**/*.js", "**/*.jsx", "**/*.mjs", "**/*.cjs"}
	}
	noisy := func(rel string) bool {
		low := "/" + strings.ToLower(filepath.ToSlash(rel))
		for _, seg := range []string{"/node_modules/", "/.badseed/", "/dist/", "/build/", "/.next/", "/coverage/", "/vendor/"} {
			if strings.Contains(low, seg) {
				return true
			}
		}
		return false
	}
	seen := map[string]bool{clean: true}
	dir := filepath.ToSlash(filepath.Dir(clean))
	if dir == "." {
		dir = ""
	}
	type cand struct {
		rel   string
		score int
	}
	cands := []cand{}
	for _, pat := range patterns {
		list, _ := workspace.Glob(root, pat, 80)
		for _, rel := range list {
			rel = filepath.ToSlash(rel)
			if seen[rel] || noisy(rel) {
				continue
			}
			seen[rel] = true
			score := 0
			if filepath.ToSlash(filepath.Dir(rel)) == dir {
				score += 2
			}
			if len(cands) < 80 {
				if raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); err == nil && len(raw) <= 512<<10 {
					baseNoExt := strings.TrimSuffix(filepath.Base(clean), filepath.Ext(clean))
					if baseNoExt != "" && strings.Contains(string(raw), baseNoExt) {
						score += 5
					}
				}
			}
			cands = append(cands, cand{rel: rel, score: score})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].rel < cands[j].rel
	})
	opened := 0
	for _, c := range cands {
		if opened >= 2 {
			break
		}
		full := filepath.Join(root, filepath.FromSlash(c.rel))
		st, err := os.Stat(full)
		if err != nil || st.IsDir() || st.Size() > 512<<10 {
			continue
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		_ = client.Open(cctx, full, langIDForExtension(filepath.Ext(c.rel)), string(raw))
		opened++
	}
}

func collectLSPDiagnostics(cctx context.Context, client *lsp.Client, full string) ([]lsp.Diagnostic, bool) {
	wctx, wcancel := context.WithTimeout(cctx, 4*time.Second)
	defer wcancel()
	diags, confirmed := client.WaitDiagnosticsResult(wctx, full, 2500*time.Millisecond)
	if !confirmed {
		if pulled, ok := client.RequestDiagnostics(wctx, full); ok {
			return pulled, true
		}
	}
	return diags, confirmed
}

func formatDiagnosticsOutcome(clean string, diags []lsp.Diagnostic, cached bool) agentToolOutcome {
	if len(diags) == 0 {
		if cached {
			return agentToolOutcome{Summary: "LSP 诊断 " + clean + "（缓存）", Output: "LSP 诊断没有发现问题（诊断缓存命中，文件未修改；refresh=true 可强制刷新）"}
		}
		return agentToolOutcome{Summary: "LSP 诊断 " + clean, Output: "LSP 诊断没有发现问题"}
	}
	var b strings.Builder
	if cached {
		b.WriteString("（诊断缓存命中，文件未修改；refresh=true 可强制刷新）\n")
	}
	for i, d := range diags {
		if i >= 100 {
			fmt.Fprintf(&b, "…（共 %d 条，已截断）\n", len(diags))
			break
		}
		src := ""
		if d.Source != "" {
			src = " (" + d.Source + ")"
		}
		fmt.Fprintf(&b, "%s:%d:%d: %s：%s%s\n", clean, d.Range.Start.Line+1, d.Range.Start.Character+1, lsp.SeverityLabel(d.Severity), d.Message, src)
	}
	summary := fmt.Sprintf("LSP 诊断 %s（%d 条）", clean, len(diags))
	if cached {
		summary = fmt.Sprintf("LSP 诊断 %s（%d 条，缓存）", clean, len(diags))
	}
	return agentToolOutcome{Summary: summary, Output: strings.TrimRight(b.String(), "\n"), IsError: true}
}

// lspExtForLanguage 把常用语言名转成扩展名。
func lspExtForLanguage(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "go", "golang", "gopls":
		return ".go"
	case "ts", "typescript", "typescriptreact", "javascript", "js", "jsx":
		return ".ts"
	case "tsx":
		return ".tsx"
	case "python", "py", "pyright", "pylsp":
		return ".py"
	case "c", "cpp", "c++", "clangd", "cc":
		return ".cpp"
	case "rust", "rs", "rust-analyzer":
		return ".rs"
	case "json", "jsonls":
		return ".json"
	}
	if strings.HasPrefix(lang, ".") {
		return strings.ToLower(lang)
	}
	return ""
}

func lspExtGroup(ext string) string {
	switch ext {
	case ".go":
		return ".go"
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return ".ts"
	case ".py":
		return ".py"
	case ".c", ".h", ".cc", ".cpp", ".hpp":
		return ".cpp"
	case ".rs":
		return ".rs"
	case ".json", ".jsonc":
		return ".json"
	}
	return ""
}

// pickWorkspaceLSPServer 为不绑定单个文件的操作（workspace/symbol）选出主语言服务器：
// 显式 language 参数 > 工作区唯一配置 > 工作区内该语言文件数量最多的可用服务器。
func pickWorkspaceLSPServer(root string, args map[string]any) (LSPServerConfig, error) {
	if lang := strings.TrimSpace(argStr(args, "language")); lang != "" {
		ext := lspExtForLanguage(lang)
		if ext == "" {
			return LSPServerConfig{}, fmt.Errorf("不认识的 language %q；可填 go / typescript / python / cpp / rust / json", lang)
		}
		return resolveLSPServer(root, ext)
	}
	if cfg, err := loadLSPConfig(root); err == nil && len(cfg.Servers) == 1 {
		for _, sc := range cfg.Servers {
			if len(sc.Extensions) > 0 {
				return resolveLSPServer(root, sc.Extensions[0])
			}
		}
	}
	extCount := map[string]int{}
	if list, err := workspace.Glob(root, "**/*", 6000); err == nil {
		for _, rel := range list {
			ext := strings.ToLower(filepath.Ext(rel))
			if lspExtGroup(ext) != "" {
				extCount[ext]++
			}
		}
	}
	type cand struct {
		ext string
		n   int
	}
	cands := make([]cand, 0, len(extCount))
	for ext, n := range extCount {
		cands = append(cands, cand{ext, n})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].n != cands[j].n {
			return cands[i].n > cands[j].n
		}
		return cands[i].ext < cands[j].ext
	})
	var lastErr error
	for _, c := range cands {
		sc, err := resolveLSPServer(root, c.ext)
		if err == nil {
			return sc, nil
		}
		lastErr = err
	}
	// 工作区里没有可识别的源码文件或主语言没有服务器时，尝试任一已安装/已配置的语言。
	for _, ext := range []string{".go", ".ts", ".py", ".cpp", ".rs", ".json"} {
		if sc, err := resolveLSPServer(root, ext); err == nil {
			return sc, nil
		} else if lastErr == nil {
			lastErr = err
		}
	}
	if lastErr != nil {
		return LSPServerConfig{}, lastErr
	}
	return LSPServerConfig{}, errors.New("当前环境没有可用于工作区符号搜索的语言服务器。安装方式：\n" + lspAllInstallGuides())
}

// codeindexSymbolFallback 在 LSP 不可用或失败时复用已有 codeindex 索引查符号，避免重复维护第二套索引。
func codeindexSymbolFallback(root, dataDir, query, pathPrefix string, limit int) (string, bool) {
	if strings.TrimSpace(dataDir) == "" {
		return "", false
	}
	dbPath := codeindex.DBPath(dataDir)
	st, err := codeindex.Status(dbPath, root)
	if err != nil || !st.Indexed || st.Files == 0 {
		return "", false
	}
	syms, err := codeindex.ListSymbols(dbPath, root, query, pathPrefix, limit)
	if err != nil {
		return "", false
	}
	if len(syms) == 0 {
		return "codeindex 索引里没有匹配的符号。", true
	}
	var b strings.Builder
	for _, s := range syms {
		extra := s.Kind
		if s.Container != "" {
			extra += " · " + s.Container
		}
		fmt.Fprintf(&b, "%s:%d:1 %s (%s)\n", s.Path, s.Line, s.Name, extra)
	}
	return strings.TrimRight(b.String(), "\n"), true
}

func formatWorkspaceSymbolList(root string, syms []lsp.WorkspaceSymbol, pathPrefix string, limit int) (string, int) {
	type row struct {
		label string
		sym   lsp.WorkspaceSymbol
	}
	prefix := strings.Trim(strings.TrimSpace(filepath.ToSlash(pathPrefix)), "/")
	rows := make([]row, 0, len(syms))
	for _, s := range syms {
		if s.URI == "" {
			continue
		}
		label := lsp.FormatLocationLabel(root, s.URI)
		if prefix != "" && label != prefix && !strings.HasPrefix(label, prefix+"/") {
			continue
		}
		rows = append(rows, row{label, s})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].label != rows[j].label {
			return rows[i].label < rows[j].label
		}
		if rows[i].sym.Range.Start.Line != rows[j].sym.Range.Start.Line {
			return rows[i].sym.Range.Start.Line < rows[j].sym.Range.Start.Line
		}
		return rows[i].sym.Name < rows[j].sym.Name
	})
	total := len(rows)
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	var b strings.Builder
	for _, r := range rows {
		extra := lsp.SymbolKindLabel(r.sym.Kind)
		if r.sym.ContainerName != "" {
			extra += " · " + r.sym.ContainerName
		}
		fmt.Fprintf(&b, "%s:%d:%d %s (%s)\n", r.label, r.sym.Range.Start.Line+1, r.sym.Range.Start.Character+1, r.sym.Name, extra)
	}
	return strings.TrimRight(b.String(), "\n"), total
}

func runLSPWorkspaceSymbol(ctx context.Context, root, dataDir string, args map[string]any) agentToolOutcome {
	query := strings.TrimSpace(argStr(args, "query"))
	if query == "" {
		query = strings.TrimSpace(argStr(args, "name"))
	}
	pathPrefix := strings.TrimSpace(argStr(args, "path"))
	limit := argInt(args, "limit")
	if limit <= 0 {
		limit = 40
	}
	if limit > 100 {
		limit = 100
	}
	var lspErr error
	if sc, err := pickWorkspaceLSPServer(root, args); err != nil {
		lspErr = err
	} else {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		client, err := lsp.Start(cctx, sc.Command, sc.Args, root)
		if err != nil {
			lspErr = err
		} else {
			syms, werr := client.WorkspaceSymbols(cctx, query)
			_ = client.Close()
			if werr != nil {
				lspErr = werr
			} else {
				out, total := formatWorkspaceSymbolList(root, syms, pathPrefix, limit)
				if total == 0 {
					if strings.TrimSpace(query) == "" {
						return agentToolOutcome{Summary: "LSP 工作区符号", Output: "语言服务器没有返回工作区符号（" + sc.Command + "）"}
					}
					return agentToolOutcome{Summary: "LSP 工作区符号", Output: "没有找到匹配的工作区符号：" + query}
				}
				sum := fmt.Sprintf("LSP 工作区符号（%d 个", total)
				if total > limit {
					sum += "，显示前 " + fmt.Sprint(limit) + " 个"
				}
				sum += "）"
				return agentToolOutcome{Summary: sum, Output: out}
			}
		}
	}
	if out, ok := codeindexSymbolFallback(root, dataDir, query, pathPrefix, limit); ok {
		head := "（LSP 不可用：" + lspErr.Error() + "；已回退到 codeindex 本地符号索引；执行 codeindex build 可更新索引）"
		return agentToolOutcome{Summary: "工作区符号（codeindex 回退）", Output: head + "\n" + out}
	}
	msg := lspErr.Error()
	if query == "" {
		msg += "\n提示：也可以在 codeindex 构建后使用 codeindex symbols，或传入 language 指定语言（go / typescript / python / cpp / rust / json）"
	}
	return agentToolOutcome{Summary: "LSP 工作区符号", Output: msg, IsError: true}
}

func formatDocumentSymbolsTree(syms []lsp.DocumentSymbol, limit int) (string, int) {
	var b strings.Builder
	n := 0
	truncated := false
	var walk func(list []lsp.DocumentSymbol, depth int)
	walk = func(list []lsp.DocumentSymbol, depth int) {
		for _, s := range list {
			if n >= limit {
				truncated = true
				return
			}
			n++
			indent := strings.Repeat("  ", depth)
			fmt.Fprintf(&b, "%s%s", indent, s.Name)
			if s.Detail != "" {
				fmt.Fprintf(&b, " — %s", s.Detail)
			}
			r := s.SelectionRange
			if r.Start.Line == 0 && r.Start.Character == 0 && s.Range.Start.Line != 0 {
				r = s.Range
			}
			fmt.Fprintf(&b, " [%s] :%d:%d\n", lsp.SymbolKindLabel(s.Kind), r.Start.Line+1, r.Start.Character+1)
			if len(s.Children) > 0 {
				walk(s.Children, depth+1)
			}
		}
	}
	walk(syms, 0)
	if truncated {
		b.WriteString("…（符号较多，已截断；可调大 limit 或查看更小的文件/目录）\n")
	}
	return strings.TrimRight(b.String(), "\n"), n
}

func runLSPDocumentSymbols(ctx context.Context, root, dataDir string, args map[string]any) agentToolOutcome {
	path := strings.TrimSpace(argStr(args, "path"))
	full, clean, raw, err := lspResolveReadableFile(root, path)
	if err != nil {
		return agentToolOutcome{Summary: "LSP 文档大纲 " + path, Output: err.Error(), IsError: true}
	}
	limit := argInt(args, "limit")
	if limit <= 0 {
		limit = 120
	}
	if limit > 300 {
		limit = 300
	}
	var lspErr error
	if sc, err := resolveLSPServer(root, strings.ToLower(filepath.Ext(clean))); err != nil {
		lspErr = err
	} else {
		cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		client, err := lsp.Start(cctx, sc.Command, sc.Args, root)
		if err != nil {
			lspErr = err
		} else {
			_ = client.Open(cctx, full, sc.LanguageID, string(raw))
			syms, derr := client.DocumentSymbols(cctx, full)
			_ = client.Close()
			if derr != nil {
				lspErr = derr
			} else {
				if len(syms) == 0 {
					return agentToolOutcome{Summary: "LSP 文档大纲 " + clean, Output: "这个文件没有可显示的文档符号（" + sc.Command + " 未返回 documentSymbol）"}
				}
				out, n := formatDocumentSymbolsTree(syms, limit)
				return agentToolOutcome{Summary: fmt.Sprintf("LSP 文档大纲 %s（%d 个符号）", clean, n), Output: out}
			}
		}
	}
	if out, ok := codeindexSymbolFallback(root, dataDir, "", clean, limit); ok {
		head := "（LSP 不可用：" + lspErr.Error() + "；已回退到 codeindex 本地符号索引）"
		return agentToolOutcome{Summary: "文档大纲（codeindex 回退）· " + clean, Output: head + "\n" + out}
	}
	return agentToolOutcome{Summary: "LSP 文档大纲 " + clean, Output: lspErr.Error(), IsError: true}
}

type workspaceEditApplied struct {
	Files      []string
	EditCounts map[string]int
	TotalEdits int
}

// applyWorkspaceEditToRoot 把 LSP WorkspaceEdit 安全地落到工作区：
// 先完整校验所有路径与内容并计算新文本，再逐个写入；任一写入失败会回滚已写文件。
func applyWorkspaceEditToRoot(root string, raw json.RawMessage) (workspaceEditApplied, error) {
	out := workspaceEditApplied{EditCounts: map[string]int{}}
	editsByURI, unsupported, err := lsp.ParseWorkspaceEdit(raw)
	if err != nil {
		return out, fmt.Errorf("解析语言服务器返回的编辑失败：%v", err)
	}
	if len(unsupported) > 0 {
		return out, fmt.Errorf("该编辑包含暂不支持自动执行的资源操作（%s），未做任何修改；请改用文件工具手动处理", strings.Join(unsupported, "、"))
	}
	if len(editsByURI) == 0 {
		return out, errors.New("语言服务器没有返回任何文本编辑")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return out, err
	}
	sep := string(os.PathSeparator)
	pending := map[string][]lsp.TextEdit{}
	for uri, list := range editsByURI {
		if len(list) == 0 {
			continue
		}
		p := lsp.URIPath(uri)
		if !filepath.IsAbs(p) {
			return out, fmt.Errorf("语言服务器返回了无法识别的文件位置 %q，未做任何修改", uri)
		}
		rel, rerr := filepath.Rel(rootAbs, p)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+sep) || filepath.IsAbs(rel) {
			return out, fmt.Errorf("语言服务器返回了工作区之外的修改（%s），已拒绝且未做任何修改", p)
		}
		_, clean, rerr := workspace.Resolve(root, filepath.ToSlash(rel))
		if rerr != nil {
			return out, fmt.Errorf("语言服务器返回的修改路径不合法（%s）：%v", rel, rerr)
		}
		if workspace.IsReservedPath(clean) {
			return out, errors.New("语言服务器试图修改 .badseed 保留目录，已拒绝且未做任何修改")
		}
		pending[clean] = append(pending[clean], list...)
	}
	if len(pending) == 0 {
		return out, errors.New("语言服务器没有返回任何文本编辑")
	}
	rels := make([]string, 0, len(pending))
	for rel := range pending {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	type target struct {
		rel, full, original, updated string
		edits                        int
		created                      bool
	}
	targets := make([]target, 0, len(rels))
	for _, rel := range rels {
		full, _, rerr := workspace.Resolve(root, rel)
		if rerr != nil {
			return out, rerr
		}
		st, serr := os.Stat(full)
		created := false
		original := ""
		if serr != nil {
			if os.IsNotExist(serr) {
				// 允许代码操作（如“迁移到新文件”）向尚不存在的文件插入内容；只接受从空内容出发的有效编辑。
				created = true
			} else {
				return out, fmt.Errorf("读取 %s 失败：%v，未做任何修改", rel, serr)
			}
		} else {
			if st.IsDir() {
				return out, fmt.Errorf("目标路径是目录：%s，未做任何修改", rel)
			}
			if st.Size() > 4<<20 {
				return out, fmt.Errorf("要修改的文件超过 4MB：%s，未做任何修改", rel)
			}
			raw, rerr := os.ReadFile(full)
			if rerr != nil {
				return out, fmt.Errorf("读取 %s 失败：%v", rel, rerr)
			}
			original = string(raw)
		}
		updated := lsp.ApplyEdits(original, pending[rel])
		if updated == original {
			continue
		}
		targets = append(targets, target{rel: rel, full: full, original: original, updated: updated, edits: len(pending[rel]), created: created})
	}
	if len(targets) == 0 {
		return out, errors.New("编辑没有产生实际改动（新名称可能与原名相同，或位置不在可编辑范围）")
	}
	written := make([]target, 0, len(targets))
	rollback := func() {
		for i := len(written) - 1; i >= 0; i-- {
			if written[i].created {
				_ = os.Remove(written[i].full)
			} else {
				_, _ = workspace.Write(root, written[i].rel, written[i].original)
			}
		}
	}
	for _, t := range targets {
		if _, werr := workspace.Write(root, t.rel, t.updated); werr != nil {
			rollback()
			return out, fmt.Errorf("写入 %s 失败（已回滚先前写入的文件）：%v", t.rel, werr)
		}
		written = append(written, t)
		clearLSPDiagCache(root, t.rel)
	}
	for _, t := range targets {
		out.Files = append(out.Files, t.rel)
		out.EditCounts[t.rel] = t.edits
		out.TotalEdits += t.edits
	}
	return out, nil
}

func runLSPRename(ctx context.Context, root string, args map[string]any) agentToolOutcome {
	path := strings.TrimSpace(argStr(args, "path"))
	full, clean, raw, err := lspResolveReadableFile(root, path)
	if err != nil {
		return agentToolOutcome{Summary: "LSP 重命名 " + path, Output: err.Error(), IsError: true}
	}
	newName := strings.TrimSpace(argStr(args, "new_name"))
	if newName == "" {
		newName = strings.TrimSpace(argStr(args, "name"))
	}
	if newName == "" {
		return agentToolOutcome{Summary: "LSP 重命名 " + clean, Output: "缺少 new_name（重命名后的新名称）", IsError: true}
	}
	if strings.ContainsAny(newName, " \t\r\n") {
		return agentToolOutcome{Summary: "LSP 重命名 " + clean, Output: "new_name 不能包含空白字符", IsError: true}
	}
	line, col := clampLineCol(args)
	sc, err := resolveLSPServer(root, strings.ToLower(filepath.Ext(clean)))
	if err != nil {
		return agentToolOutcome{Summary: "LSP 重命名 " + clean, Output: err.Error(), IsError: true}
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client, err := lsp.Start(cctx, sc.Command, sc.Args, root)
	if err != nil {
		return agentToolOutcome{Summary: "LSP 重命名 " + clean, Output: err.Error(), IsError: true}
	}
	defer client.Close()
	if err := client.Open(cctx, full, sc.LanguageID, string(raw)); err != nil {
		return agentToolOutcome{Summary: "LSP 重命名 " + clean, Output: err.Error(), IsError: true}
	}
	primeTypeScriptProject(cctx, client, root, clean, sc)
	editRaw, err := client.Rename(cctx, full, lsp.Position{Line: line, Character: col}, newName)
	if err != nil {
		return agentToolOutcome{Summary: "LSP 重命名 " + clean, Output: err.Error(), IsError: true}
	}
	if len(editRaw) == 0 {
		return agentToolOutcome{Summary: "LSP 重命名 " + clean, Output: "这个位置没有可重命名的符号（请把 line/column 放到标识符上再试）"}
	}
	applied, err := applyWorkspaceEditToRoot(root, editRaw)
	if err != nil {
		return agentToolOutcome{Summary: "LSP 重命名 " + clean, Output: err.Error(), IsError: true}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "已重命名 %s:%d:%d 处的符号 → %s，共修改 %d 个文件（%d 处编辑）：\n", clean, line+1, col+1, newName, len(applied.Files), applied.TotalEdits)
	for _, f := range applied.Files {
		fmt.Fprintf(&b, "- %s（%d 处）\n", f, applied.EditCounts[f])
	}
	return agentToolOutcome{Summary: fmt.Sprintf("LSP 重命名 → %s（%d 个文件）", newName, len(applied.Files)), Output: strings.TrimRight(b.String(), "\n")}
}

func rangesOverlap(a, b lsp.Range) bool {
	// LSP 行列按 (line, character) 字典序比较；零长度范围也参与判断。
	le := func(x, y lsp.Position) bool {
		return x.Line < y.Line || (x.Line == y.Line && x.Character <= y.Character)
	}
	lt := func(x, y lsp.Position) bool {
		return x.Line < y.Line || (x.Line == y.Line && x.Character < y.Character)
	}
	return le(a.Start, b.End) && le(b.Start, a.End) && !(a.Start == a.End && (lt(b.End, a.Start) || lt(a.End, b.Start)))
}

func runLSPCodeAction(ctx context.Context, root string, args map[string]any) agentToolOutcome {
	path := strings.TrimSpace(argStr(args, "path"))
	full, clean, raw, err := lspResolveReadableFile(root, path)
	if err != nil {
		return agentToolOutcome{Summary: "LSP 代码操作 " + path, Output: err.Error(), IsError: true}
	}
	line, col := clampLineCol(args)
	pos := lsp.Position{Line: line, Character: col}
	rng := lsp.Range{Start: pos, End: pos}
	if argInt(args, "end_line") > 0 || argInt(args, "end_column") > 0 {
		el := argInt(args, "end_line")
		ec := argInt(args, "end_column")
		if el < 1 {
			el = line + 1
		}
		if ec < 1 {
			ec = col + 1
		}
		rng = lsp.Range{Start: pos, End: lsp.Position{Line: el - 1, Character: ec - 1}}
		if rng.End.Line < rng.Start.Line || (rng.End.Line == rng.Start.Line && rng.End.Character < rng.Start.Character) {
			rng.Start, rng.End = rng.End, rng.Start
		}
	} else {
		rng = lsp.TokenRangeAt(string(raw), pos)
	}
	sc, err := resolveLSPServer(root, strings.ToLower(filepath.Ext(clean)))
	if err != nil {
		return agentToolOutcome{Summary: "LSP 代码操作 " + clean, Output: err.Error(), IsError: true}
	}
	cctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	client, err := lsp.Start(cctx, sc.Command, sc.Args, root)
	if err != nil {
		return agentToolOutcome{Summary: "LSP 代码操作 " + clean, Output: err.Error(), IsError: true}
	}
	defer client.Close()
	if err := client.Open(cctx, full, sc.LanguageID, string(raw)); err != nil {
		return agentToolOutcome{Summary: "LSP 代码操作 " + clean, Output: err.Error(), IsError: true}
	}
	primeTypeScriptProject(cctx, client, root, clean, sc)
	// 把该范围附近的诊断一并交给语言服务器，quickfix 类操作依赖上下文诊断。
	diags, _ := collectLSPDiagnostics(cctx, client, full)
	ctxDiags := make([]lsp.Diagnostic, 0, len(diags))
	for _, d := range diags {
		if rangesOverlap(d.Range, rng) {
			ctxDiags = append(ctxDiags, d)
		}
	}
	actions, err := client.CodeActions(cctx, full, rng, ctxDiags)
	if err != nil {
		return agentToolOutcome{Summary: "LSP 代码操作 " + clean, Output: err.Error(), IsError: true}
	}
	if len(actions) == 0 {
		return agentToolOutcome{Summary: "LSP 代码操作 " + clean, Output: fmt.Sprintf("这个位置没有可用的代码操作（范围 %s:%d:%d-%d:%d）", clean, rng.Start.Line+1, rng.Start.Character+1, rng.End.Line+1, rng.End.Character+1)}
	}
	if !argBool(args, "apply") {
		var b strings.Builder
		fmt.Fprintf(&b, "可用代码操作（使用 apply=true&index=N 应用，或 title 指定标题）：\n")
		for i, a := range actions {
			if i >= 30 {
				fmt.Fprintf(&b, "…（共 %d 项，已截断）\n", len(actions))
				break
			}
			kind := a.Kind
			if kind == "" {
				kind = "代码操作"
			}
			flags := []string{}
			if a.IsPreferred {
				flags = append(flags, "首选")
			}
			if len(a.Edit) > 0 {
				flags = append(flags, "含编辑")
			} else if a.Command != nil {
				flags = append(flags, "含命令")
			} else if len(a.Data) > 0 {
				flags = append(flags, "需解析")
			}
			flagText := ""
			if len(flags) > 0 {
				flagText = "（" + strings.Join(flags, "、") + "）"
			}
			fmt.Fprintf(&b, "%d. [%s] %s%s\n", i+1, kind, a.Title, flagText)
		}
		return agentToolOutcome{Summary: fmt.Sprintf("LSP 代码操作预览 %s（%d 项）", clean, len(actions)), Output: strings.TrimRight(b.String(), "\n")}
	}
	// 选择要应用的代码操作：title 精确/包含匹配优先，其次 1 基 index（默认 1）。
	chosen := -1
	if title := strings.TrimSpace(argStr(args, "title")); title != "" {
		lt := strings.ToLower(title)
		for i, a := range actions {
			if strings.ToLower(a.Title) == lt {
				chosen = i
				break
			}
		}
		if chosen < 0 {
			for i, a := range actions {
				if strings.Contains(strings.ToLower(a.Title), lt) {
					chosen = i
					break
				}
			}
		}
		if chosen < 0 {
			return agentToolOutcome{Summary: "LSP 代码操作 " + clean, Output: "没有找到标题包含 “" + title + "” 的代码操作", IsError: true}
		}
	} else {
		idx := argInt(args, "index")
		if idx == 0 {
			idx = 1
		}
		if idx < 1 || idx > len(actions) {
			return agentToolOutcome{Summary: "LSP 代码操作 " + clean, Output: fmt.Sprintf("index=%d 超出范围（共 %d 项，从 1 开始）", idx, len(actions)), IsError: true}
		}
		chosen = idx - 1
	}
	action := actions[chosen]
	if len(action.Edit) == 0 && len(action.Data) > 0 {
		if resolved, rerr := client.ResolveCodeAction(cctx, action); rerr == nil {
			action = resolved
		}
	}
	applied := []workspaceEditApplied{}
	if len(action.Edit) > 0 {
		res, aerr := applyWorkspaceEditToRoot(root, action.Edit)
		if aerr != nil {
			return agentToolOutcome{Summary: "LSP 代码操作 " + clean, Output: aerr.Error(), IsError: true}
		}
		applied = append(applied, res)
	} else if action.Command != nil && action.Command.Command != "" {
		// TypeScript 等服务器通过 workspace/executeCommand 完成操作，再反向请求 workspace/applyEdit。
		var mu sync.Mutex
		var cbRes []workspaceEditApplied
		var cbErr string
		client.SetApplyEditHandler(func(edit json.RawMessage) (bool, string) {
			res, aerr := applyWorkspaceEditToRoot(root, edit)
			mu.Lock()
			defer mu.Unlock()
			if aerr != nil {
				cbErr = aerr.Error()
				return false, aerr.Error()
			}
			cbRes = append(cbRes, res)
			return true, ""
		})
		if eerr := client.ExecuteCommand(cctx, action.Command.Command, action.Command.Arguments); eerr != nil {
			mu.Lock()
			detail := cbErr
			mu.Unlock()
			if detail != "" {
				return agentToolOutcome{Summary: "LSP 代码操作 " + clean, Output: fmt.Sprintf("执行命令失败：%v；应用编辑失败：%s", eerr, detail), IsError: true}
			}
			return agentToolOutcome{Summary: "LSP 代码操作 " + clean, Output: "执行命令失败：" + eerr.Error(), IsError: true}
		}
		mu.Lock()
		applied = append(applied, cbRes...)
		cbErr = ""
		mu.Unlock()
		if len(applied) == 0 {
			return agentToolOutcome{Summary: "LSP 代码操作：" + action.Title, Output: "命令已执行，但语言服务器没有返回文件编辑；请检查工作区或重新运行诊断确认", IsError: true}
		}
	} else {
		return agentToolOutcome{Summary: "LSP 代码操作 " + clean, Output: "这个代码操作既没有编辑也没有可执行命令，无法应用", IsError: true}
	}
	fileSet := []string{}
	counts := map[string]int{}
	total := 0
	for _, res := range applied {
		for _, f := range res.Files {
			if _, ok := counts[f]; !ok {
				fileSet = append(fileSet, f)
			}
			counts[f] += res.EditCounts[f]
		}
		total += res.TotalEdits
	}
	sort.Strings(fileSet)
	var b strings.Builder
	fmt.Fprintf(&b, "已应用代码操作「%s」，共修改 %d 个文件（%d 处编辑）：\n", action.Title, len(fileSet), total)
	for _, f := range fileSet {
		fmt.Fprintf(&b, "- %s（%d 处）\n", f, counts[f])
	}
	return agentToolOutcome{Summary: fmt.Sprintf("LSP 代码操作：%s（%d 个文件）", action.Title, len(fileSet)), Output: strings.TrimRight(b.String(), "\n")}
}

func lspReferenceQueries(args map[string]any) []map[string]any {
	for _, key := range []string{"queries", "positions"} {
		v, ok := args[key]
		if !ok || v == nil {
			continue
		}
		raw, err := json.Marshal(v)
		if err != nil {
			continue
		}
		var out []map[string]any
		if json.Unmarshal(raw, &out) == nil {
			return out
		}
	}
	return nil
}

func runLSPBatchReferences(ctx context.Context, root string, queries []map[string]any) agentToolOutcome {
	if len(queries) > 30 {
		return agentToolOutcome{Summary: "LSP 批量引用", Output: "一次最多查询 30 个位置，请拆分后重试", IsError: true}
	}
	bctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	type session struct {
		client *lsp.Client
		opened map[string]bool
		primed bool
	}
	sessions := map[string]*session{}
	closeAll := func() {
		for _, s := range sessions {
			_ = s.client.Close()
		}
	}
	defer closeAll()
	var b strings.Builder
	totalLocs, success, failed := 0, 0, 0
	truncated := false
	for i, q := range queries {
		path := strings.TrimSpace(argStr(q, "path"))
		full, clean, raw, err := lspResolveReadableFile(root, path)
		if err != nil {
			failed++
			fmt.Fprintf(&b, "== #%d %s ==\n错误：%v\n", i+1, path, err)
			continue
		}
		line := argInt(q, "line")
		col := argInt(q, "column")
		if line < 1 {
			line = 1
		}
		if col < 1 {
			col = 1
		}
		sc, err := resolveLSPServer(root, strings.ToLower(filepath.Ext(clean)))
		if err != nil {
			failed++
			fmt.Fprintf(&b, "== %s:%d:%d ==\n错误：%v\n", clean, line, col, err)
			continue
		}
		key := sc.Command + "\x00" + strings.Join(sc.Args, "\x00")
		sess := sessions[key]
		if sess == nil {
			client, serr := lsp.Start(bctx, sc.Command, sc.Args, root)
			if serr != nil {
				failed++
				fmt.Fprintf(&b, "== %s:%d:%d ==\n错误：%v\n", clean, line, col, serr)
				continue
			}
			sess = &session{client: client, opened: map[string]bool{}}
			sessions[key] = sess
		}
		if !sess.opened[full] {
			if oerr := sess.client.Open(bctx, full, sc.LanguageID, string(raw)); oerr != nil {
				failed++
				fmt.Fprintf(&b, "== %s:%d:%d ==\n错误：%v\n", clean, line, col, oerr)
				continue
			}
			sess.opened[full] = true
			if !sess.primed {
				primeTypeScriptProject(bctx, sess.client, root, clean, sc)
				sess.primed = true
			}
		}
		locs, rerr := sess.client.References(bctx, full, lsp.Position{Line: line - 1, Character: col - 1})
		if rerr != nil {
			failed++
			fmt.Fprintf(&b, "== %s:%d:%d ==\n错误：%v\n", clean, line, col, rerr)
			continue
		}
		locs = lsp.SortLocations(locs)
		success++
		fmt.Fprintf(&b, "== %s:%d:%d ==\n", clean, line, col)
		if len(locs) == 0 {
			b.WriteString("没有找到引用\n")
			continue
		}
		for n, loc := range locs {
			if n >= 60 || totalLocs >= 400 {
				truncated = true
				fmt.Fprintf(&b, "…（该位置共 %d 处引用，已截断）\n", len(locs))
				break
			}
			label := lsp.FormatLocationLabel(root, loc.URI)
			fmt.Fprintf(&b, "%s:%d:%d\n", label, loc.Range.Start.Line+1, loc.Range.Start.Character+1)
			totalLocs++
		}
	}
	if truncated {
		b.WriteString("（结果较多，整体/单点上限 400/60 处，已截断）\n")
	}
	summary := fmt.Sprintf("LSP 批量引用（%d 个位置，%d 处引用）", success, totalLocs)
	if failed > 0 {
		summary = fmt.Sprintf("LSP 批量引用（%d 个位置，%d 处引用，%d 个失败）", success, totalLocs, failed)
	}
	out := strings.TrimRight(b.String(), "\n")
	if out == "" {
		out = "没有查询到引用"
	}
	return agentToolOutcome{Summary: summary, Output: out, IsError: success == 0 && failed > 0}
}
