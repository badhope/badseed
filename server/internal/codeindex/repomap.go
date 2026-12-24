package codeindex

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type fileMeta struct {
	Path, Lang string
	Lines      int
}

// RepoMap 用代码索引生成升级版代码地图：自动做增量更新，然后输出项目概览、模块摘要、
// 入口文件、测试映射、热点调用/依赖和文件符号地图。它不再逐行正则扫描，和 codeindex 共用同一份索引。
func RepoMap(ctx context.Context, dbPath, root, query, pathPrefix string, maxFiles int) (string, error) {
	if maxFiles <= 0 || maxFiles > 400 {
		maxFiles = 240
	}
	canon, err := canonicalRoot(root)
	if err != nil {
		return "", err
	}
	prefix := normPathPrefix(pathPrefix)
	if prefix == ".." || strings.HasPrefix(prefix, "../") || strings.Contains(prefix, "/../") {
		return "", fmt.Errorf("path 不能离开工作区")
	}
	if _, err := BuildContext(ctx, dbPath, canon, DefaultBuildOptions()); err != nil {
		return "", err
	}
	db, ok, err := openExisting(dbPath)
	if err != nil {
		return "", err
	}
	if !ok || db == nil {
		return "尚未建立代码索引。", nil
	}
	defer db.Close()

	q := strings.TrimSpace(query)
	lowerQ := strings.ToLower(q)

	// 全部文件元数据（20k 以内很轻），用于入口/测试映射/模块统计。
	allFiles := map[string]fileMeta{}
	var fileList []fileMeta
	rows, err := db.Query(`SELECT path, lang, lines FROM ci_files WHERE root=? ORDER BY path`, canon)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var f fileMeta
		if err := rows.Scan(&f.Path, &f.Lang, &f.Lines); err == nil {
			allFiles[f.Path] = f
			fileList = append(fileList, f)
		}
	}
	rows.Close()
	if len(fileList) == 0 {
		return "工作区里还没有可索引的源码文件（支持 Go / TypeScript / TSX / JavaScript / Python）。", nil
	}

	var totalSym, totalRef, totalImp int
	_ = db.QueryRow(`SELECT COUNT(*) FROM ci_symbols WHERE root=?`, canon).Scan(&totalSym)
	_ = db.QueryRow(`SELECT COUNT(*) FROM ci_refs WHERE root=?`, canon).Scan(&totalRef)
	_ = db.QueryRow(`SELECT COUNT(*) FROM ci_imports WHERE root=?`, canon).Scan(&totalImp)

	var b strings.Builder
	if q != "" {
		fmt.Fprintf(&b, "# 代码地图匹配：%q（索引共 %d 个文件，最多展示 40 个）\n", q, len(fileList))
	} else {
		fmt.Fprintf(&b, "# 代码地图（%d 个文件 / %d 行；%d 个符号，%d 条调用与类型引用，%d 条 import）\n", len(fileList), sumLines(fileList), totalSym, totalRef, totalImp)
	}

	// 模块摘要
	if q == "" {
		writeModuleSummary(&b, db, canon)
	}
	// 入口与测试映射（路径前缀过滤时只统计该前缀内文件）
	scoped := fileList
	if prefix != "" {
		scoped = scoped[:0]
		for _, f := range fileList {
			if strings.HasPrefix(f.Path, prefix) {
				scoped = append(scoped, f)
			}
		}
	}
	if q == "" {
		writeEntryAndTestSummary(&b, scoped, allFiles, true)
	}

	// 候选文件：有 query 时在路径/符号/引用里匹配；无 query 时按符号数排序。
	type fileRow struct {
		Path, Lang string
		Lines, SC  int
	}
	var selected []fileRow
	limitCand := maxFiles
	if q != "" {
		limitCand = 400
	}
	if q == "" {
		querySQL := `SELECT f.path, f.lang, f.lines, (SELECT COUNT(*) FROM ci_symbols s WHERE s.root=f.root AND s.path=f.path) sc
			FROM ci_files f WHERE f.root=?`
		args := []any{canon}
		if prefix != "" {
			querySQL += ` AND f.path LIKE ? ESCAPE '\'`
			args = append(args, escapeLike(prefix)+"%")
		}
		querySQL += ` ORDER BY sc DESC, f.path ASC LIMIT ?`
		args = append(args, limitCand)
		rows, err := db.Query(querySQL, args...)
		if err != nil {
			return "", err
		}
		for rows.Next() {
			var r fileRow
			if rows.Scan(&r.Path, &r.Lang, &r.Lines, &r.SC) == nil {
				selected = append(selected, r)
			}
		}
		rows.Close()
	} else {
		like := "%" + escapeLike(lowerQ) + "%"
		querySQL := `SELECT f.path, f.lang, f.lines, (SELECT COUNT(*) FROM ci_symbols s WHERE s.root=f.root AND s.path=f.path) sc
			FROM ci_files f WHERE f.root=? AND (
				LOWER(f.path) LIKE ? ESCAPE '\' OR
				EXISTS (SELECT 1 FROM ci_symbols s WHERE s.root=f.root AND s.path=f.path AND LOWER(s.name) LIKE ? ESCAPE '\') OR
				EXISTS (SELECT 1 FROM ci_refs r WHERE r.root=f.root AND r.path=f.path AND LOWER(r.name) LIKE ? ESCAPE '\')
			)`
		args := []any{canon, like, like, like}
		if prefix != "" {
			querySQL += ` AND f.path LIKE ? ESCAPE '\'`
			args = append(args, escapeLike(prefix)+"%")
		}
		querySQL += ` ORDER BY sc DESC, f.path ASC LIMIT ?`
		args = append(args, limitCand)
		rows, err := db.Query(querySQL, args...)
		if err != nil {
			return "", err
		}
		for rows.Next() {
			var r fileRow
			if rows.Scan(&r.Path, &r.Lang, &r.Lines, &r.SC) == nil {
				selected = append(selected, r)
			}
		}
		rows.Close()
	}

	if q != "" && len(selected) < 80 {
		// 索引里没有存正文，内容关键词检索按文件行扫描兜底，保留原 repomap 的文本命中体验。
		seen := map[string]bool{}
		for _, r := range selected {
			seen[r.Path] = true
		}
		added := 0
		for _, f := range scoped {
			if added >= 30 || len(selected) >= 120 {
				break
			}
			if seen[f.Path] {
				continue
			}
			hits := scanLineHits(filepath.Join(canon, filepath.FromSlash(f.Path)), q, 1)
			if len(hits) > 0 {
				sc := 0
				_ = db.QueryRow(`SELECT COUNT(*) FROM ci_symbols WHERE root=? AND path=?`, canon, f.Path).Scan(&sc)
				selected = append(selected, fileRow{Path: f.Path, Lang: f.Lang, Lines: f.Lines, SC: sc})
				added++
			}
		}
	}
	if q == "" {
		// 热点调用与常用依赖只在全局地图里展示，避免匹配模式信息过载。
		writeHotSummary(&b, db, canon)
	}
	symStmt, _ := db.Prepare(`SELECT name,kind,container,line,signature,exported FROM ci_symbols WHERE root=? AND path=? ORDER BY line ASC LIMIT 18`)
	defer func() {
		if symStmt != nil {
			symStmt.Close()
		}
	}()
	shown := 0
	for _, f := range selected {
		if shown >= 40 || b.Len() > 12500 {
			b.WriteString("\n…（还有更多文件未展示，可用 query 或 path 缩小范围）\n")
			break
		}
		// query 模式下如果只是路径/引用命中而符号不匹配，也保留该文件；命中行优先展示。
		var hits []string
		if q != "" {
			hits = scanLineHits(filepath.Join(canon, filepath.FromSlash(f.Path)), q, 10)
			if len(hits) == 0 && !strings.Contains(strings.ToLower(f.Path), lowerQ) {
				// 引用命中但没有文本行命中时，补充引用位置行。
				hits = refHits(db, canon, f.Path, q, 6)
			}
		}
		syms, _ := queryFileSymbols(symStmt, canon, f.Path)
		if q != "" && len(syms) == 0 && len(hits) == 0 {
			continue
		}
		shown++
		lang := f.Lang
		if lang == "" {
			lang = "text"
		}
		fmt.Fprintf(&b, "\n%s (%s, %d 行，%d 个符号)\n", f.Path, lang, f.Lines, f.SC)
		for i, h := range hits {
			if i >= 8 {
				break
			}
			fmt.Fprintf(&b, "  %s\n", h)
		}
		limit := 16
		if len(hits) > 0 {
			limit = 10
		}
		if len(syms) > 0 {
			for i, s := range syms {
				if i >= limit {
					fmt.Fprintf(&b, "  …还有 %d 个符号\n", len(syms)-limit)
					break
				}
				name := s.Name
				if s.Container != "" {
					name = s.Container + "." + s.Name
				}
				sig := ""
				if s.Kind == "function" || s.Kind == "method" {
					sig = truncateRunes(s.Signature, 80)
				} else if s.Kind == "class" || s.Kind == "interface" || s.Kind == "struct" || s.Kind == "type" {
					sig = ""
				}
				line := fmt.Sprintf("L%d %s %s", s.Line, s.Kind, name)
				if sig != "" {
					line += " — " + sig
				}
				fmt.Fprintf(&b, "  %s\n", line)
			}
		}
		if b.Len() > 15000 {
			break
		}
	}
	if q != "" && shown == 0 {
		b.WriteString("\n没有匹配的文件或符号，可以换一个关键词试试。\n")
	}
	out := strings.TrimRight(b.String(), "\n")
	if len(out) > 16000 {
		out = truncateRunes(out, 16000) + "\n…（已截断）"
	}
	return out, nil
}

func sumLines(files []fileMeta) int {
	n := 0
	for _, f := range files {
		n += f.Lines
	}
	return n
}

type mappedSymbol struct {
	Name, Kind, Container, Signature string
	Line                             int
	Exported                         bool
}

func queryFileSymbols(stmt *sql.Stmt, root, path string) ([]mappedSymbol, error) {
	if stmt == nil {
		return nil, nil
	}
	rows, err := stmt.Query(root, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []mappedSymbol
	for rows.Next() {
		var s mappedSymbol
		var exp int
		if err := rows.Scan(&s.Name, &s.Kind, &s.Container, &s.Line, &s.Signature, &exp); err != nil {
			return nil, err
		}
		s.Exported = exp != 0
		out = append(out, s)
	}
	return out, rows.Err()
}

func scanLineHits(full, query string, max int) []string {
	lower := strings.ToLower(query)
	f, err := os.Open(full)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 512<<10)
	lineNo := 0
	var out []string
	for sc.Scan() {
		lineNo++
		ln := sc.Text()
		if strings.Contains(strings.ToLower(ln), lower) {
			t := strings.TrimSpace(ln)
			out = append(out, fmt.Sprintf("L%d %s", lineNo, truncateRunes(t, 140)))
			if len(out) >= max {
				break
			}
		}
	}
	return out
}

func refHits(db *sql.DB, root, path, query string, max int) []string {
	rows, err := db.Query(`SELECT line, name, kind FROM ci_refs WHERE root=? AND path=? AND LOWER(name) LIKE ? ESCAPE '\' ORDER BY line ASC LIMIT ?`,
		root, path, "%"+strings.ToLower(escapeLike(query))+"%", max)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var line int
		var name, kind string
		if rows.Scan(&line, &name, &kind) == nil {
			k := "调用"
			if kind == "type" {
				k = "类型"
			}
			out = append(out, fmt.Sprintf("L%d [%s] %s", line, k, name))
		}
	}
	return out
}

func writeModuleSummary(b *strings.Builder, db *sql.DB, root string) {
	rows, err := db.Query(`SELECT
		CASE WHEN instr(f.path,'/')>0 THEN substr(f.path,1,instr(f.path,'/')-1) ELSE '.' END AS mod,
		COUNT(DISTINCT f.path) AS files,
		COUNT(s.id) AS syms
		FROM ci_files f LEFT JOIN ci_symbols s ON s.root=f.root AND s.path=f.path
		WHERE f.root=? GROUP BY mod ORDER BY files DESC, syms DESC LIMIT 12`, root)
	if err != nil {
		return
	}
	type modRow struct {
		Mod         string
		Files, Syms int
	}
	var mods []modRow
	for rows.Next() {
		var m modRow
		if rows.Scan(&m.Mod, &m.Files, &m.Syms) == nil {
			mods = append(mods, m)
		}
	}
	rows.Close()
	if len(mods) == 0 {
		return
	}
	b.WriteString("\n## 模块摘要\n")
	for _, m := range mods {
		like := "%"
		if m.Mod != "." {
			like = escapeLike(m.Mod) + "/%"
		}
		var names []string
		sr, err := db.Query(`SELECT DISTINCT name FROM ci_symbols WHERE root=? AND path LIKE ? ESCAPE '\' AND name != '' ORDER BY exported DESC, name ASC LIMIT 4`, root, like)
		if err == nil {
			for sr.Next() {
				var n string
				if sr.Scan(&n) == nil {
					names = append(names, n)
				}
			}
			sr.Close()
		}
		extra := ""
		if len(names) > 0 {
			extra = " · 代表符号：" + strings.Join(names, "、")
		}
		fmt.Fprintf(b, "- %s：%d 个文件，%d 个符号%s\n", m.Mod, m.Files, m.Syms, extra)
	}
}

func writeEntryAndTestSummary(b *strings.Builder, files []fileMeta, all map[string]fileMeta, detailed bool) {
	if len(files) == 0 {
		return
	}
	var entries []string
	for _, f := range files {
		if isEntryFile(f.Path) {
			entries = append(entries, f.Path)
		}
	}
	if detailed || len(entries) > 0 {
		b.WriteString("\n## 入口文件\n")
		if len(entries) == 0 {
			b.WriteString("- 未识别到常见入口文件（如 main.go / cmd/*/main.go / src/main.ts / app.py）\n")
		} else {
			if len(entries) > 8 {
				entries = entries[:8]
			}
			for _, e := range entries {
				fmt.Fprintf(b, "- %s\n", e)
			}
		}
	}
	type testPair struct {
		Source string
		Tests  []string
	}
	pairs := map[string][]string{}
	testCount := 0
	for _, f := range files {
		if src, ok := testTarget(f.Path); ok {
			pairs[src] = append(pairs[src], f.Path)
			testCount++
		}
	}
	if detailed || testCount > 0 {
		b.WriteString("\n## 测试映射\n")
		if testCount == 0 {
			b.WriteString("- 未发现对应测试文件\n")
		} else {
			var keys []string
			for k := range pairs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			shown := 0
			for _, k := range keys {
				if shown >= 10 {
					break
				}
				mark := ""
				if _, ok := all[k]; !ok {
					mark = "（源文件不在索引内）"
				}
				sort.Strings(pairs[k])
				fmt.Fprintf(b, "- %s ← %s%s\n", k, strings.Join(pairs[k], "、"), mark)
				shown++
			}
			if len(keys) > shown {
				fmt.Fprintf(b, "- …还有 %d 组测试映射\n", len(keys)-shown)
			}
		}
	}
}

func isEntryFile(p string) bool {
	base := filepath.Base(p)
	switch base {
	case "main.go":
		return true
	case "main.ts", "main.tsx", "main.js", "main.jsx", "main.mjs", "main.cjs",
		"main.py", "app.py", "server.py", "manage.py", "wsgi.py", "asgi.py":
		return true
	case "index.ts", "index.tsx", "index.js", "index.jsx":
		// 只把 src/index.* / web/index.* / 根 index.* 视为入口，避免把每个目录的桶文件都列出来。
		return strings.HasPrefix(p, "src/") || strings.HasPrefix(p, "web/src/") || !strings.Contains(p, "/")
	}
	return false
}

func testTarget(p string) (string, bool) {
	dir := filepath.Dir(p)
	base := filepath.Base(p)
	if dir == "." {
		dir = ""
	}
	join := func(name string) string {
		if dir == "" {
			return name
		}
		return filepath.ToSlash(filepath.Join(dir, name))
	}
	if strings.HasSuffix(base, "_test.go") {
		return join(strings.TrimSuffix(base, "_test.go") + ".go"), true
	}
	for _, suf := range []string{".test.ts", ".spec.ts", ".test.tsx", ".spec.tsx", ".test.js", ".spec.js", ".test.jsx", ".spec.jsx", ".test.mjs", ".spec.mjs"} {
		if strings.HasSuffix(base, suf) {
			stem := strings.TrimSuffix(base, suf)
			// 保留原扩展：foo.test.ts → foo.ts
			origExt := ".ts"
			if strings.Contains(suf, ".tsx") {
				origExt = ".tsx"
			} else if strings.Contains(suf, ".js") {
				origExt = ".js"
				if strings.Contains(suf, ".jsx") {
					origExt = ".jsx"
				}
			} else if strings.Contains(suf, ".mjs") {
				origExt = ".mjs"
			}
			return join(stem + origExt), true
		}
	}
	if strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py") {
		return join(strings.TrimPrefix(base, "test_")), true
	}
	if strings.HasSuffix(base, "_test.py") {
		return join(strings.TrimSuffix(base, "_test.py") + ".py"), true
	}
	// __tests__/foo.test.ts 已由上面的前缀规则处理；这里兜底 __tests__/foo.ts 结构。
	if filepath.Base(dir) == "__tests__" && strings.HasPrefix(p, "__tests__") {
		parent := filepath.Dir(dir)
		target := filepath.ToSlash(filepath.Join(parent, base))
		return target, true
	}
	return "", false
}

func writeHotSummary(b *strings.Builder, db *sql.DB, root string) {
	rows, err := db.Query(`SELECT r.name, COUNT(*) c FROM ci_refs r
		WHERE r.root=? AND r.kind='call' AND EXISTS (SELECT 1 FROM ci_symbols s WHERE s.root=r.root AND s.name=r.name)
		GROUP BY r.name ORDER BY c DESC, r.name ASC LIMIT 8`, root)
	if err == nil {
		var parts []string
		for rows.Next() {
			var name string
			var c int
			if rows.Scan(&name, &c) == nil {
				parts = append(parts, fmt.Sprintf("%s ×%d", name, c))
			}
		}
		rows.Close()
		if len(parts) > 0 {
			b.WriteString("\n## 热点调用（索引内本地符号）\n")
			b.WriteString("- " + strings.Join(parts, "、") + "\n")
		}
	}
	rows, err = db.Query(`SELECT module, COUNT(*) c FROM ci_imports WHERE root=? GROUP BY module ORDER BY c DESC, module ASC LIMIT 8`, root)
	if err == nil {
		var parts []string
		for rows.Next() {
			var mod string
			var c int
			if rows.Scan(&mod, &c) == nil {
				parts = append(parts, fmt.Sprintf("%s ×%d", mod, c))
			}
		}
		rows.Close()
		if len(parts) > 0 {
			b.WriteString("\n## 常用依赖（按 import 次数）\n")
			b.WriteString("- " + strings.Join(parts, "、") + "\n")
		}
	}
}
