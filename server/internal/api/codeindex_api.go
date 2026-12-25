package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/codeindex"
	"badseed.local/internal/store"
)

func codeIndexDBPath(cfgDataDir string) string { return codeindex.DBPath(cfgDataDir) }

func codeIndexQueryInt(r *http.Request, key string, def int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func (a *API) handleCodeIndexStatus(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	st, err := codeindex.Status(codeIndexDBPath(a.cfg.DataDir), root)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "读取代码索引状态失败：" + err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"status": st, "enabled": true})
}

func (a *API) handleCodeIndexBuild(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		MaxFiles    int   `json:"max_files"`
		MaxFileSize int64 `json:"max_file_size"`
		Force       bool  `json:"force"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			writeJSON(w, 400, map[string]any{"error": "请求格式不正确，需要 JSON"})
			return
		}
	}
	opts := codeindex.DefaultBuildOptions()
	if in.MaxFiles != 0 {
		if in.MaxFiles < 1 || in.MaxFiles > 100000 {
			writeJSON(w, 400, map[string]any{"error": "max_files 需要在 1 到 100000 之间"})
			return
		}
		opts.MaxFiles = in.MaxFiles
	}
	if in.MaxFileSize != 0 {
		if in.MaxFileSize < 1024 || in.MaxFileSize > 10<<20 {
			writeJSON(w, 400, map[string]any{"error": "max_file_size 需要在 1 KiB 到 10 MiB 之间"})
			return
		}
		opts.MaxFileSize = in.MaxFileSize
	}
	opts.Force = in.Force
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	rep, err := codeindex.BuildContext(r.Context(), codeIndexDBPath(a.cfg.DataDir), root, opts)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			writeJSON(w, 499, map[string]any{"error": "索引构建已取消"})
			return
		}
		writeJSON(w, 500, map[string]any{"error": "构建代码索引失败：" + err.Error()})
		return
	}
	st, _ := codeindex.Status(codeIndexDBPath(a.cfg.DataDir), root)
	writeJSON(w, 200, map[string]any{"ok": true, "report": rep, "status": st})
}

func (a *API) handleCodeIndexSymbols(w http.ResponseWriter, r *http.Request, u store.User) {
	q := r.URL.Query().Get("q")
	if q == "" {
		q = r.URL.Query().Get("query")
	}
	path := r.URL.Query().Get("path")
	limit := codeIndexQueryInt(r, "limit", 40)
	if limit > 200 {
		limit = 200
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	syms, err := codeindex.ListSymbols(codeIndexDBPath(a.cfg.DataDir), root, q, path, limit)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "查询代码符号失败：" + err.Error()})
		return
	}
	if syms == nil {
		syms = []codeindex.Symbol{}
	}
	writeJSON(w, 200, map[string]any{"symbols": syms, "count": len(syms)})
}

func (a *API) handleCodeIndexRefs(w http.ResponseWriter, r *http.Request, u store.User) {
	name := r.URL.Query().Get("name")
	if name == "" {
		name = r.URL.Query().Get("q")
	}
	if strings.TrimSpace(name) == "" {
		writeJSON(w, 400, map[string]any{"error": "缺少参数 name，需要要查引用的符号或函数名"})
		return
	}
	path := r.URL.Query().Get("path")
	limit := codeIndexQueryInt(r, "limit", 60)
	if limit > 300 {
		limit = 300
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	refs, err := codeindex.FindRefs(codeIndexDBPath(a.cfg.DataDir), root, name, path, limit)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "查询代码引用失败：" + err.Error()})
		return
	}
	if refs == nil {
		refs = []codeindex.Ref{}
	}
	writeJSON(w, 200, map[string]any{"refs": refs, "count": len(refs)})
}

func (a *API) handleCodeIndexImports(w http.ResponseWriter, r *http.Request, u store.User) {
	path := r.URL.Query().Get("path")
	module := r.URL.Query().Get("module")
	limit := codeIndexQueryInt(r, "limit", 80)
	if limit > 300 {
		limit = 300
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	imps, err := codeindex.ListImports(codeIndexDBPath(a.cfg.DataDir), root, path, module, limit)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "查询 import 失败：" + err.Error()})
		return
	}
	if imps == nil {
		imps = []codeindex.Import{}
	}
	writeJSON(w, 200, map[string]any{"imports": imps, "count": len(imps)})
}

// ---- 工作区智能体工具 codeindex ----

func formatCodeIndexStatus(st codeindex.RootStatus) string {
	if !st.Indexed {
		return "代码索引尚未建立（支持 Go / TypeScript / TSX / JavaScript / Python）。调用 codeindex action=build 可构建，索引存放在服务端数据目录，重启不丢。"
	}
	langs := codeindexLangSummary(st.Languages)
	trunc := ""
	if st.Truncated {
		trunc = "；已达扫描上限，只覆盖部分文件"
	}
	return fmt.Sprintf("代码索引已建立：%d 个文件 / %d 行，%d 个符号，%d 条调用与类型引用，%d 条 import，%d 个可搜索代码块（已向量化 %d）；语言 %s；上次耗时 %d ms，更新时间 %s%s。关键词搜索可用 codeindex action=search 直接查询。",
		st.Files, st.Lines, st.Symbols, st.Refs, st.Imports, st.Chunks, st.Embedded, langs, st.DurationMs,
		time.Unix(st.UpdatedAt, 0).Format("2006-01-02 15:04:05"), trunc)
}

func codeindexLangSummary(m map[string]int) string {
	if len(m) == 0 {
		return "无"
	}
	order := []string{"go", "typescript", "tsx", "javascript", "python"}
	var parts []string
	for _, k := range order {
		if n := m[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", k, n))
		}
	}
	if len(parts) == 0 {
		for k, n := range m {
			parts = append(parts, fmt.Sprintf("%s %d", k, n))
		}
	}
	return strings.Join(parts, "、")
}

func formatCodeIndexReport(rep codeindex.Report) string {
	var b strings.Builder
	b.WriteString("代码索引已更新（增量构建完成）\n")
	trunc := ""
	if rep.Truncated {
		trunc = fmt.Sprintf("；已达上限（max_files=%d）或总读取上限，索引只覆盖部分文件", rep.MaxFiles)
	}
	fmt.Fprintf(&b, "- 本次扫描 %d 个源码文件：解析 %d、复用 %d、删除 %d、跳过 %d%s\n", rep.Files, rep.Parsed, rep.Reused, rep.Removed, rep.Skipped, trunc)
	fmt.Fprintf(&b, "- 索引内共 %d 个文件 / %d 行：%d 个符号，%d 条调用与类型引用，%d 条 import，%d 个可搜索代码块（已向量化 %d）\n", rep.IndexedFiles, rep.Lines, rep.Symbols, rep.Refs, rep.Imports, rep.Chunks, rep.Embedded)
	fmt.Fprintf(&b, "- 语言：%s；耗时 %d ms；更新时间 %s\n", codeindexLangSummary(rep.Languages), rep.DurationMs, time.Unix(rep.UpdatedAt, 0).Format("2006-01-02 15:04:05"))
	return strings.TrimRight(b.String(), "\n")
}

func (a *API) runCodeIndexTool(ctx context.Context, u store.User, root string, args map[string]any) agentToolOutcome {
	action := strings.ToLower(strings.TrimSpace(argStr(args, "action")))
	if action == "" {
		action = "status"
	}
	dbPath := codeIndexDBPath(a.cfg.DataDir)
	switch action {
	case "build":
		opts := codeindex.DefaultBuildOptions()
		if n := argInt(args, "max_files"); n > 0 {
			if n > 100000 {
				return agentToolOutcome{Summary: "代码索引", Output: "max_files 不能超过 100000", IsError: true}
			}
			opts.MaxFiles = n
		}
		if argBool(args, "force") {
			opts.Force = true
		}
		rep, err := codeindex.BuildContext(ctx, dbPath, root, opts)
		if err != nil {
			return agentToolOutcome{Summary: "建立代码索引", Output: "建立代码索引失败：" + err.Error(), IsError: true}
		}
		return agentToolOutcome{Summary: fmt.Sprintf("更新代码索引（解析 %d，复用 %d）", rep.Parsed, rep.Reused), Output: formatCodeIndexReport(rep)}
	case "status":
		st, err := codeindex.Status(dbPath, root)
		if err != nil {
			return agentToolOutcome{Summary: "代码索引状态", Output: "读取代码索引状态失败：" + err.Error(), IsError: true}
		}
		return agentToolOutcome{Summary: "代码索引状态", Output: formatCodeIndexStatus(st)}
	case "symbols":
		q := strings.TrimSpace(argStr(args, "query"))
		if q == "" {
			q = strings.TrimSpace(argStr(args, "name"))
		}
		pathPrefix := strings.TrimSpace(argStr(args, "path"))
		limit := argInt(args, "limit")
		if limit <= 0 {
			limit = 40
		}
		if st, _ := codeindex.Status(dbPath, root); !st.Indexed {
			return agentToolOutcome{Summary: "查询代码符号", Output: "尚未建立代码索引，请先调用 codeindex action=build。", IsError: true}
		}
		syms, err := codeindex.ListSymbols(dbPath, root, q, pathPrefix, limit)
		if err != nil {
			return agentToolOutcome{Summary: "查询代码符号", Output: "查询代码符号失败：" + err.Error(), IsError: true}
		}
		label := "查询代码符号"
		if q != "" {
			label += " · " + truncRunes(q, 20)
		}
		if len(syms) == 0 {
			return agentToolOutcome{Summary: label, Output: fmt.Sprintf("没有找到匹配的符号（query=%q, path=%q）。可以换关键词，或先 codeindex action=build 更新索引。", q, pathPrefix)}
		}
		var b strings.Builder
		fmt.Fprintf(&b, "# 符号查询：%q（path 前缀 %q，显示 %d 条）\n", q, pathPrefix, len(syms))
		for _, s := range syms {
			name := s.Name
			if s.Container != "" {
				name = s.Container + "." + s.Name
			}
			line := fmt.Sprintf("%s:%d  %s %s", s.Path, s.Line, s.Kind, name)
			if s.Signature != "" {
				line += " — " + truncRunes(s.Signature, 140)
			}
			b.WriteString(line + "\n")
		}
		return agentToolOutcome{Summary: label, Output: strings.TrimRight(b.String(), "\n")}
	case "refs":
		name := strings.TrimSpace(argStr(args, "name"))
		if name == "" {
			name = strings.TrimSpace(argStr(args, "query"))
		}
		if name == "" {
			return agentToolOutcome{Summary: "查询代码引用", Output: "缺少 name（要查询调用/类型引用位置的函数或符号名）", IsError: true}
		}
		pathPrefix := strings.TrimSpace(argStr(args, "path"))
		limit := argInt(args, "limit")
		if limit <= 0 {
			limit = 60
		}
		if st, _ := codeindex.Status(dbPath, root); !st.Indexed {
			return agentToolOutcome{Summary: "查询代码引用", Output: "尚未建立代码索引，请先调用 codeindex action=build。", IsError: true}
		}
		refs, err := codeindex.FindRefs(dbPath, root, name, pathPrefix, limit)
		if err != nil {
			return agentToolOutcome{Summary: "查询代码引用", Output: "查询代码引用失败：" + err.Error(), IsError: true}
		}
		label := "查询代码引用 · " + truncRunes(name, 24)
		if len(refs) == 0 {
			return agentToolOutcome{Summary: label, Output: fmt.Sprintf("没有找到对 %q 的调用/类型引用（可确认名称拼写，或先 codeindex action=build）。", name)}
		}
		var b strings.Builder
		fmt.Fprintf(&b, "# 引用位置：%q（显示 %d 条）\n", name, len(refs))
		for _, r := range refs {
			kind := "调用"
			if r.Kind == "type" {
				kind = "类型"
			}
			line := fmt.Sprintf("%s:%d  [%s] %s", r.Path, r.Line, kind, r.Name)
			if r.Container != "" {
				line += "  in " + r.Container
			}
			b.WriteString(line + "\n")
		}
		return agentToolOutcome{Summary: label, Output: strings.TrimRight(b.String(), "\n")}
	case "imports":
		pathPrefix := strings.TrimSpace(argStr(args, "path"))
		module := strings.TrimSpace(argStr(args, "module"))
		if module == "" {
			module = strings.TrimSpace(argStr(args, "query"))
		}
		if pathPrefix == "" && module == "" {
			return agentToolOutcome{Summary: "查询 import", Output: "至少需要 path（文件/目录前缀）或 module（模块名关键词）之一", IsError: true}
		}
		limit := argInt(args, "limit")
		if limit <= 0 {
			limit = 80
		}
		if st, _ := codeindex.Status(dbPath, root); !st.Indexed {
			return agentToolOutcome{Summary: "查询 import", Output: "尚未建立代码索引，请先调用 codeindex action=build。", IsError: true}
		}
		imps, err := codeindex.ListImports(dbPath, root, pathPrefix, module, limit)
		if err != nil {
			return agentToolOutcome{Summary: "查询 import", Output: "查询 import 失败：" + err.Error(), IsError: true}
		}
		label := "查询 import"
		if module != "" {
			label += " · " + truncRunes(module, 24)
		}
		if len(imps) == 0 {
			return agentToolOutcome{Summary: label, Output: fmt.Sprintf("没有找到匹配的 import（path=%q, module=%q）。", pathPrefix, module)}
		}
		var b strings.Builder
		fmt.Fprintf(&b, "# import 关系（path=%q, module=%q，显示 %d 条）\n", pathPrefix, module, len(imps))
		for _, im := range imps {
			fmt.Fprintf(&b, "%s:%d  → %s\n", im.Path, im.Line, im.Module)
		}
		return agentToolOutcome{Summary: label, Output: strings.TrimRight(b.String(), "\n")}
	case "search":
		q := strings.TrimSpace(argStr(args, "query"))
		if q == "" {
			q = strings.TrimSpace(argStr(args, "q"))
		}
		if q == "" {
			return agentToolOutcome{Summary: "搜索代码", Output: "缺少 query（自然语言问题或关键词，例如“登录限流在哪”或 loginRateLimit）", IsError: true}
		}
		mode := strings.ToLower(strings.TrimSpace(argStr(args, "mode")))
		if mode == "" {
			mode = "auto"
		}
		if mode != "auto" && mode != "keyword" && mode != "hybrid" {
			return agentToolOutcome{Summary: "搜索代码", Output: "mode 只支持 auto / keyword / hybrid", IsError: true}
		}
		pathPrefix := strings.TrimSpace(argStr(args, "path"))
		if strings.Contains(pathPrefix, "..") {
			return agentToolOutcome{Summary: "搜索代码", Output: "path 不能包含 ..", IsError: true}
		}
		limit := argInt(args, "limit")
		if limit <= 0 {
			limit = 8
		}
		if limit > 30 {
			limit = 30
		}
		if _, err := codeindex.BuildContext(ctx, dbPath, root, codeindex.DefaultBuildOptions()); err != nil {
			return agentToolOutcome{Summary: "搜索代码", Output: "先更新代码索引失败：" + err.Error(), IsError: true}
		}
		opts := codeindex.SearchOptions{Mode: mode, Limit: limit, PathPrefix: pathPrefix}
		if mode != "keyword" {
			if emb, _, eff := a.codeSearchEmbedder(u); eff.Effective && emb != nil {
				opts.Embedder = emb
				opts.EmbeddingModel = emb.embName
			}
		}
		srep, err := codeindex.Search(ctx, dbPath, root, q, opts)
		if err != nil {
			return agentToolOutcome{Summary: "搜索代码", Output: "代码搜索失败：" + err.Error(), IsError: true}
		}
		label := "搜索代码 · " + truncRunes(q, 24)
		if len(srep.Results) == 0 {
			label = "搜索代码（无结果）· " + truncRunes(q, 24)
		}
		return agentToolOutcome{Summary: label, Output: formatCodeSearchReport(srep)}
	case "embed":
		if u.ID == 0 {
			return agentToolOutcome{Summary: "生成代码向量", Output: "当前上下文没有用户账号，无法读取代码向量配置", IsError: true}
		}
		emb, cfg, eff := a.codeSearchEmbedder(u)
		if !eff.Effective || emb == nil {
			return agentToolOutcome{Summary: "生成代码向量", Output: "尚未开启或未配置好向量检索：" + firstNonEmpty(eff.Reason, "请先到设置里开启并选择 embedding 模型"), IsError: true}
		}
		limit := argInt(args, "limit")
		if limit <= 0 {
			limit = 64
		}
		if limit > 512 {
			return agentToolOutcome{Summary: "生成代码向量", Output: "limit 最大 512", IsError: true}
		}
		if _, err := codeindex.BuildContext(ctx, dbPath, root, codeindex.DefaultBuildOptions()); err != nil {
			return agentToolOutcome{Summary: "生成代码向量", Output: "先更新代码索引失败：" + err.Error(), IsError: true}
		}
		erep, err := codeindex.EmbedPending(ctx, dbPath, root, cfg.EmbeddingModel, emb, limit)
		if err != nil {
			return agentToolOutcome{Summary: "生成代码向量", Output: "生成代码向量失败：" + err.Error(), IsError: true}
		}
		out := fmt.Sprintf("已生成代码向量：本次 %d 个代码块（%d 批），模型 %s；索引共 %d 个代码块，已向量化 %d，待处理 %d；耗时 %d ms。",
			erep.Embedded, erep.Batches, erep.Model, erep.Total, erep.Total-erep.Pending, erep.Pending, erep.DurationMs)
		if erep.Pending > 0 {
			out += fmt.Sprintf("\n还有 %d 个代码块未向量化，可再次调用 codeindex action=embed（可传 limit）继续。", erep.Pending)
		}
		return agentToolOutcome{Summary: fmt.Sprintf("生成代码向量（%d 块，剩余 %d）", erep.Embedded, erep.Pending), Output: out}
	default:
		return agentToolOutcome{Summary: "代码索引", Output: "不支持的 action：" + action + "；可用 build / status / symbols / refs / imports / search / embed", IsError: true}
	}
}
