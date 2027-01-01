package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"badseed.local/internal/lsp"
	"badseed.local/internal/shquote"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// LSPServerConfig 描述一个语言服务器的启动方式与适用扩展名。
type LSPServerConfig struct {
	Command    string   `json:"command"`
	Args       []string `json:"args,omitempty"`
	LanguageID string   `json:"language_id,omitempty"`
	Extensions []string `json:"extensions,omitempty"`
}

// LSPConfig 对应工作区 .badseed/lsp.json。
type LSPConfig struct {
	Servers map[string]LSPServerConfig `json:"servers"`
}

func normalizeLSPConfig(cfg LSPConfig) (LSPConfig, error) {
	out := LSPConfig{Servers: map[string]LSPServerConfig{}}
	if len(cfg.Servers) > 20 {
		return out, errors.New("最多配置 20 个语言服务器")
	}
	for name, sc := range cfg.Servers {
		key := strings.TrimSpace(name)
		if key == "" {
			return out, errors.New("语言服务器名称不能为空")
		}
		cmd := strings.TrimSpace(sc.Command)
		if cmd == "" {
			return out, fmt.Errorf("语言服务器 %s 缺少 command", key)
		}
		if len(sc.Args) > 20 {
			return out, fmt.Errorf("语言服务器 %s 的 args 最多 20 项", key)
		}
		for _, a := range sc.Args {
			if len(a) > 500 {
				return out, fmt.Errorf("语言服务器 %s 的参数过长", key)
			}
		}
		exts := []string{}
		for _, e := range sc.Extensions {
			e = strings.ToLower(strings.TrimSpace(e))
			if e == "" {
				continue
			}
			if !strings.HasPrefix(e, ".") {
				e = "." + e
			}
			if len(e) < 2 || len(e) > 12 || strings.ContainsAny(e, "/\\ ") {
				return out, fmt.Errorf("语言服务器 %s 的扩展名 %q 不合法", key, e)
			}
			exts = append(exts, e)
		}
		if len(exts) == 0 {
			// 未写 extensions 时，用名称推断，如 go → .go、python → .py
			base := strings.ToLower(key)
			if i := strings.IndexByte(base, '-'); i > 0 {
				base = base[:i]
			}
			switch base {
			case "go", "gopls":
				exts = []string{".go"}
			case "python", "pyright", "pylsp", "python3":
				exts = []string{".py"}
			case "typescript", "tsserver", "tsserver-ls":
				exts = []string{".ts", ".tsx", ".js", ".jsx"}
			case "javascript":
				exts = []string{".js", ".jsx", ".mjs", ".cjs"}
			case "clangd", "c", "cpp":
				exts = []string{".c", ".h", ".cc", ".cpp", ".hpp"}
			case "rust", "rust-analyzer":
				exts = []string{".rs"}
			case "json", "jsonls":
				exts = []string{".json", ".jsonc"}
			default:
				exts = []string{"." + strings.TrimPrefix(base, ".")}
			}
		}
		lang := strings.TrimSpace(sc.LanguageID)
		if lang == "" {
			lang = langIDForExtension(exts[0])
		}
		out.Servers[key] = LSPServerConfig{Command: cmd, Args: append([]string(nil), sc.Args...), LanguageID: lang, Extensions: exts}
	}
	return out, nil
}

func loadLSPConfig(root string) (LSPConfig, error) {
	raw, err := os.ReadFile(filepath.Join(root, ".badseed", "lsp.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return LSPConfig{Servers: map[string]LSPServerConfig{}}, nil
		}
		return LSPConfig{}, err
	}
	if len(raw) > 64<<10 {
		return LSPConfig{}, errors.New("lsp.json 过大")
	}
	var cfg LSPConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return LSPConfig{}, fmt.Errorf("lsp.json 不是合法 JSON：%v", err)
	}
	return normalizeLSPConfig(cfg)
}

func langIDForExtension(ext string) string {
	switch strings.ToLower(ext) {
	case ".go":
		return "go"
	case ".ts":
		return "typescript"
	case ".tsx":
		return "typescriptreact"
	case ".js", ".mjs", ".cjs":
		return "javascript"
	case ".jsx":
		return "javascriptreact"
	case ".py":
		return "python"
	case ".rs":
		return "rust"
	case ".c", ".h":
		return "c"
	case ".cc", ".cpp", ".hpp":
		return "cpp"
	case ".json", ".jsonc":
		return "json"
	case ".html", ".htm":
		return "html"
	case ".css":
		return "css"
	case ".md", ".markdown":
		return "markdown"
	case ".yaml", ".yml":
		return "yaml"
	case ".sh", ".bash":
		return "shellscript"
	}
	return "plaintext"
}

func autoLSPServers(ext string) []LSPServerConfig {
	switch strings.ToLower(ext) {
	case ".go":
		return []LSPServerConfig{{Command: "gopls", Args: []string{"serve"}, LanguageID: "go", Extensions: []string{".go"}}}
	case ".ts", ".tsx":
		return []LSPServerConfig{{Command: "typescript-language-server", Args: []string{"--stdio"}, LanguageID: langIDForExtension(ext), Extensions: []string{".ts", ".tsx"}}}
	case ".js", ".jsx", ".mjs", ".cjs":
		return []LSPServerConfig{{Command: "typescript-language-server", Args: []string{"--stdio"}, LanguageID: langIDForExtension(ext), Extensions: []string{".js", ".jsx", ".mjs", ".cjs"}}}
	case ".py":
		return []LSPServerConfig{
			{Command: "pyright-langserver", Args: []string{"--stdio"}, LanguageID: "python", Extensions: []string{".py"}},
			{Command: "pylsp", Args: []string{}, LanguageID: "python", Extensions: []string{".py"}},
		}
	case ".rs":
		return []LSPServerConfig{{Command: "rust-analyzer", Args: []string{}, LanguageID: "rust", Extensions: []string{".rs"}}}
	case ".c", ".h", ".cc", ".cpp", ".hpp":
		return []LSPServerConfig{{Command: "clangd", Args: []string{}, LanguageID: langIDForExtension(ext), Extensions: []string{".c", ".h", ".cc", ".cpp", ".hpp"}}}
	case ".json", ".jsonc":
		return []LSPServerConfig{{Command: "vscode-json-language-server", Args: []string{"--stdio"}, LanguageID: "json", Extensions: []string{".json", ".jsonc"}}}
	}
	return nil
}

// resolveLSPServer 按工作区配置或自动探测，为文件扩展名找可执行的语言服务器。
func resolveLSPServer(root, ext string) (LSPServerConfig, error) {
	cfg, err := loadLSPConfig(root)
	if err != nil {
		return LSPServerConfig{}, err
	}
	ext = strings.ToLower(ext)
	names := make([]string, 0, len(cfg.Servers))
	for n := range cfg.Servers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		sc := cfg.Servers[n]
		for _, e := range sc.Extensions {
			if e != ext {
				continue
			}
			if _, err := exec.LookPath(sc.Command); err != nil {
				return LSPServerConfig{}, fmt.Errorf("已为 %s 配置语言服务器 %s（命令 %s），但当前环境找不到该命令。安装方式：%s；或修改 .badseed/lsp.json 里的命令", ext, n, sc.Command, lspInstallGuideForExt(ext))
			}
			return sc, nil
		}
	}
	for _, sc := range autoLSPServers(ext) {
		if _, err := exec.LookPath(sc.Command); err == nil {
			return sc, nil
		}
	}
	return LSPServerConfig{}, fmt.Errorf("当前环境没有可用于 %s 的语言服务器。安装方式：%s；也可在设置 → 语言服务器里一键安装，或在 .badseed/lsp.json 配置自定义命令；临时可先用 diagnose 或 codeindex 做轻量检查", ext, lspInstallGuideForExt(ext))
}

func (a *API) handleGetLSP(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	_ = workspace.EnsureRoot(root)
	cfg, err := loadLSPConfig(root)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"config": cfg, "detected": lspDetectedCommands(), "catalog": lspCatalog()})
}

func (a *API) handlePutLSP(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Config LSPConfig `json:"config"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	cfg, err := normalizeLSPConfig(in.Config)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	_ = workspace.EnsureRoot(root)
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	if _, err := workspace.WriteInternal(root, ".badseed/lsp.json", string(raw)+"\n"); err != nil {
		writeErr(w, 400, "保存语言服务器配置失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "config": cfg})
}

func clampLineCol(args map[string]any) (int, int) {
	line := argInt(args, "line")
	col := argInt(args, "column")
	if line < 1 {
		line = 1
	}
	if col < 1 {
		col = 1
	}
	return line - 1, col - 1
}

func formatLocations(root string, locs []lsp.Location, limit int) string {
	if len(locs) == 0 {
		return "没有找到结果"
	}
	rootAbs, _ := filepath.Abs(root)
	var b strings.Builder
	n := 0
	for _, loc := range locs {
		if n >= limit {
			fmt.Fprintf(&b, "…（还有更多结果）\n")
			break
		}
		n++
		p := lsp.URIPath(loc.URI)
		label := p
		if rel, err := filepath.Rel(rootAbs, p); err == nil && !strings.HasPrefix(rel, "..") {
			label = filepath.ToSlash(rel)
		}
		fmt.Fprintf(&b, "%s:%d:%d\n", label, loc.Range.Start.Line+1, loc.Range.Start.Character+1)
	}
	return strings.TrimRight(b.String(), "\n")
}

// lspActionWrites 判断 lsp 工具本次调用是否会修改工作区文件（需要确认，且不能在只读规划模式执行）。
func lspActionWrites(args map[string]any) bool {
	action := strings.ToLower(strings.TrimSpace(argStr(args, "action")))
	switch action {
	case "rename":
		return true
	case "code_action", "codeaction", "code-action":
		return argBool(args, "apply")
	}
	return false
}

// runWorkspaceLSP 执行 LSP 代码查询与编辑：status / diagnostics / hover / definition / references（支持批量）/
// completion / workspace_symbol / document_symbols / rename / code_action。
func runWorkspaceLSP(ctx context.Context, root, dataDir string, args map[string]any) agentToolOutcome {
	action := strings.ToLower(strings.TrimSpace(argStr(args, "action")))
	if action == "" {
		action = "diagnostics"
	}
	switch action {
	case "workspace_symbols", "workspace/symbol", "workspace-symbol":
		action = "workspace_symbol"
	case "document_symbol", "documentsymbol", "documentsymbols", "outline":
		action = "document_symbols"
	case "codeaction", "code-action":
		action = "code_action"
	}
	switch action {
	case "status":
		inst, missing := []string{}, []string{}
		for _, e := range lspCatalog() {
			if e.Installed {
				inst = append(inst, e.Command)
			} else {
				missing = append(missing, e.Command)
			}
		}
		installed := "（无）"
		if len(inst) > 0 {
			installed = strings.Join(inst, ", ")
		}
		missingText := "（无）"
		if len(missing) > 0 {
			missingText = strings.Join(missing, ", ")
		}
		var b strings.Builder
		fmt.Fprintf(&b, "已安装语言服务器：%s\n未安装：%s\n诊断缓存：%d 个文件（TTL 10 分钟，refresh=true 可强制刷新）\n", installed, missingText, lspDiagCacheCount(root))
		if len(missing) > 0 {
			b.WriteString("未安装服务器的安装指引：\n" + lspAllInstallGuides() + "\n")
		}
		b.WriteString("支持 Go / TypeScript / JavaScript / Python / C / C++ / Rust / JSON；也可在 .badseed/lsp.json 配置自定义命令，或在设置 → 语言服务器里一键安装。")
		return agentToolOutcome{Summary: "LSP 状态", Output: b.String()}
	case "workspace_symbol":
		return runLSPWorkspaceSymbol(ctx, root, dataDir, args)
	case "document_symbols":
		return runLSPDocumentSymbols(ctx, root, dataDir, args)
	case "rename":
		return runLSPRename(ctx, root, args)
	case "code_action":
		return runLSPCodeAction(ctx, root, args)
	case "references":
		if qs := lspReferenceQueries(args); len(qs) > 0 {
			return runLSPBatchReferences(ctx, root, qs)
		}
	case "diagnostics", "hover", "definition", "completion":
	default:
		return agentToolOutcome{Summary: "LSP", Output: "action 只能是 status / diagnostics / hover / definition / references / completion / workspace_symbol / document_symbols / rename / code_action", IsError: true}
	}
	path := strings.TrimSpace(argStr(args, "path"))
	if path == "" {
		return agentToolOutcome{Summary: "LSP 查询", Output: "缺少 path", IsError: true}
	}
	full, clean, raw, err := lspResolveReadableFile(root, path)
	if err != nil {
		return agentToolOutcome{Summary: "LSP · " + path, Output: err.Error(), IsError: true}
	}
	sc, err := resolveLSPServer(root, strings.ToLower(filepath.Ext(clean)))
	if err != nil {
		return agentToolOutcome{Summary: "LSP · " + clean, Output: err.Error(), IsError: true}
	}
	serverSig := sc.Command + "\x00" + strings.Join(sc.Args, "\x00")
	var statMTime, statSize int64
	if st, serr := os.Stat(full); serr == nil {
		statMTime, statSize = st.ModTime().UnixNano(), st.Size()
	}
	if action == "diagnostics" && !argBool(args, "refresh") {
		if diags, ok := lookupLSPDiagCache(root, clean, serverSig, statMTime, statSize, time.Now()); ok {
			return formatDiagnosticsOutcome(clean, diags, true)
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client, err := lsp.Start(cctx, sc.Command, sc.Args, root)
	if err != nil {
		return agentToolOutcome{Summary: "LSP · " + clean, Output: err.Error(), IsError: true}
	}
	defer client.Close()
	if err := client.Open(cctx, full, sc.LanguageID, string(raw)); err != nil {
		return agentToolOutcome{Summary: "LSP · " + clean, Output: err.Error(), IsError: true}
	}
	if action == "definition" || action == "references" || action == "hover" {
		primeTypeScriptProject(cctx, client, root, clean, sc)
	}
	line, col := clampLineCol(args)
	pos := lsp.Position{Line: line, Character: col}
	switch action {
	case "diagnostics":
		diags, confirmed := collectLSPDiagnostics(cctx, client, full)
		if confirmed && statMTime != 0 {
			storeLSPDiagCache(root, clean, serverSig, statMTime, statSize, diags, time.Now())
		}
		return formatDiagnosticsOutcome(clean, diags, false)
	case "hover":
		text, err := client.Hover(cctx, full, pos)
		if err != nil {
			return agentToolOutcome{Summary: "LSP 悬停 " + clean, Output: err.Error(), IsError: true}
		}
		return agentToolOutcome{Summary: fmt.Sprintf("LSP 悬停 %s:%d:%d", clean, line+1, col+1), Output: truncRunes(text, 4000)}
	case "definition":
		locs, err := client.Definition(cctx, full, pos)
		if err != nil {
			return agentToolOutcome{Summary: "LSP 定义 " + clean, Output: err.Error(), IsError: true}
		}
		locs = lsp.SortLocations(locs)
		return agentToolOutcome{Summary: "LSP 跳转定义 " + clean, Output: formatLocations(root, locs, 30)}
	case "references":
		locs, err := client.References(cctx, full, pos)
		if err != nil {
			return agentToolOutcome{Summary: "LSP 引用 " + clean, Output: err.Error(), IsError: true}
		}
		locs = lsp.SortLocations(locs)
		return agentToolOutcome{Summary: fmt.Sprintf("LSP 引用 %s（%d 处）", clean, len(locs)), Output: formatLocations(root, locs, 60)}
	case "completion":
		items, err := client.Completion(cctx, full, pos)
		if err != nil {
			return agentToolOutcome{Summary: "LSP 补全 " + clean, Output: err.Error(), IsError: true}
		}
		if len(items) == 0 {
			return agentToolOutcome{Summary: "LSP 补全 " + clean, Output: "这个位置没有补全建议"}
		}
		return agentToolOutcome{Summary: fmt.Sprintf("LSP 补全 %s（%d 项）", clean, len(items)), Output: strings.Join(items, "\n")}
	}
	return agentToolOutcome{Summary: "LSP", Output: "未知 action", IsError: true}
}

func basicTrimFormat(src string) string {
	out := strings.ReplaceAll(src, "\r\n", "\n")
	out = strings.ReplaceAll(out, "\r", "\n")
	lines := strings.Split(out, "\n")
	kept := make([]string, 0, len(lines))
	blank := 0
	for _, ln := range lines {
		ln = strings.TrimRight(ln, " \t")
		if ln == "" {
			blank++
			if blank > 2 {
				continue
			}
		} else {
			blank = 0
		}
		kept = append(kept, ln)
	}
	out = strings.TrimRight(strings.Join(kept, "\n"), "\n")
	if out != "" {
		out += "\n"
	}
	return out
}

func runToolCommand(ctx context.Context, root, command string, timeout time.Duration) error {
	res := workspace.Exec(ctx, root, command, timeout)
	if res.TimedOut {
		return errors.New("格式化命令超时")
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Output)
		if msg == "" {
			msg = fmt.Sprintf("退出码 %d", res.ExitCode)
		}
		return errors.New(msg)
	}
	return nil
}

// formatOneFile 依次尝试 LSP 格式化、CLI 格式化器与内置基础整理，返回使用的方式。
func formatOneFile(ctx context.Context, root, full, rel string) (string, error) {
	raw, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	src := string(raw)
	ext := strings.ToLower(filepath.Ext(rel))
	if len(raw) > 1<<20 {
		return "", errors.New("文件超过 1MB，跳过格式化")
	}
	// 1) 已配置或自动可用的 LSP 格式化
	if sc, serr := resolveLSPServer(root, ext); serr == nil {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		client, err := lsp.Start(cctx, sc.Command, sc.Args, root)
		if err == nil {
			_ = client.Open(cctx, full, sc.LanguageID, src)
			edits, ferr := client.Formatting(cctx, full)
			_ = client.Close()
			cancel()
			if ferr == nil {
				out := lsp.ApplyEdits(src, edits)
				if out != src {
					if _, werr := workspace.Write(root, rel, out); werr != nil {
						return "", werr
					}
				}
				return "LSP 格式化", nil
			}
		} else {
			cancel()
		}
	}
	// 2) 内置 JSON 格式化
	if ext == ".json" {
		if !json.Valid(raw) {
			return "", errors.New("JSON 语法不合法，未格式化")
		}
		var buf bytes.Buffer
		if err := json.Indent(&buf, raw, "", "  "); err != nil {
			return "", err
		}
		out := strings.TrimRight(buf.String(), "\n") + "\n"
		if out != src {
			if _, err := workspace.Write(root, rel, out); err != nil {
				return "", err
			}
		}
		return "内置 JSON 格式化", nil
	}
	// 3) 常见 CLI 格式化器（存在才使用）
	q := shquote.Quote(rel)
	var cmd string
	var mode string
	switch ext {
	case ".go":
		if _, err := exec.LookPath("gofmt"); err == nil {
			cmd, mode = "gofmt -w "+q, "gofmt"
		}
	case ".py":
		if _, err := exec.LookPath("ruff"); err == nil {
			cmd, mode = "ruff format --quiet "+q, "ruff format"
		} else if _, err := exec.LookPath("black"); err == nil {
			cmd, mode = "black -q "+q, "black"
		}
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".css", ".scss", ".less", ".html", ".htm", ".md", ".markdown", ".yaml", ".yml", ".vue", ".svelte":
		if st, err := os.Stat(filepath.Join(root, "node_modules", ".bin", "prettier")); err == nil && !st.IsDir() {
			cmd, mode = "./node_modules/.bin/prettier --write --log-level silent "+q, "prettier"
		} else if _, err := exec.LookPath("prettier"); err == nil {
			cmd, mode = "prettier --write --log-level silent "+q, "prettier"
		}
	}
	if cmd != "" {
		if err := runToolCommand(ctx, root, cmd, 60*time.Second); err != nil {
			return "", fmt.Errorf("%s 格式化失败：%v", mode, err)
		}
		return mode, nil
	}
	// 4) 基础整理（统一换行、去行尾空白、压缩多余空行、补末尾换行）
	out := basicTrimFormat(src)
	if out != src {
		if _, err := workspace.Write(root, rel, out); err != nil {
			return "", err
		}
	}
	return "基础整理（未安装专用格式化器）", nil
}

// runWorkspaceFormat 自动格式化指定文件或目录内所有文本文件。
func runWorkspaceFormat(ctx context.Context, root string, args map[string]any) agentToolOutcome {
	sub := strings.TrimSpace(argStr(args, "path"))
	if sub == "" {
		sub = "."
	}
	full, clean, err := workspace.Resolve(root, sub)
	if err != nil {
		return agentToolOutcome{Summary: "格式化 " + sub, Output: err.Error(), IsError: true}
	}
	if workspace.IsReservedPath(clean) {
		return agentToolOutcome{Summary: "格式化 " + clean, Output: ".badseed 是系统保留目录", IsError: true}
	}
	st, err := os.Stat(full)
	if err != nil {
		return agentToolOutcome{Summary: "格式化 " + clean, Output: "路径不存在", IsError: true}
	}
	files := []string{}
	if st.IsDir() {
		pattern := "**/*"
		if clean != "." {
			pattern = clean + "/**/*"
		}
		list, _ := workspace.Glob(root, pattern, 300)
		for _, rel := range list {
			if workspace.IsText(filepath.Base(rel)) && !workspace.IsReservedPath(rel) {
				files = append(files, rel)
			}
			if len(files) >= 80 {
				break
			}
		}
	} else {
		if workspace.IsReservedPath(clean) {
			return agentToolOutcome{Summary: "格式化 " + clean, Output: ".badseed 是系统保留目录", IsError: true}
		}
		if !workspace.IsText(filepath.Base(clean)) && strings.ToLower(filepath.Ext(clean)) != ".json" {
			return agentToolOutcome{Summary: "格式化 " + clean, Output: "只支持格式化文本文件", IsError: true}
		}
		files = append(files, clean)
	}
	if len(files) == 0 {
		return agentToolOutcome{Summary: "格式化 " + clean, Output: "没有找到可格式化的文本文件"}
	}
	lines := []string{}
	failed := 0
	for _, rel := range files {
		target := filepath.Join(root, filepath.FromSlash(rel))
		mode, ferr := formatOneFile(ctx, root, target, rel)
		if ferr != nil {
			failed++
			lines = append(lines, rel+"：失败（"+ferr.Error()+"）")
			continue
		}
		lines = append(lines, rel+"："+mode)
	}
	summary := fmt.Sprintf("格式化 %d 个文件", len(files)-failed)
	isErr := failed > 0
	if failed > 0 {
		summary = fmt.Sprintf("格式化 %d 个文件（%d 个失败）", len(files)-failed, failed)
	}
	return agentToolOutcome{Summary: summary, Output: truncRunes(strings.Join(lines, "\n"), 12000), IsError: isErr}
}
