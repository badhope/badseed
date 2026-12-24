package codeindex

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	ignore "github.com/sabhiram/go-gitignore"
	_ "modernc.org/sqlite"
)

const (
	DefaultMaxFiles     = 20000
	DefaultMaxFileSize  = 1 << 20   // 单文件 1 MiB
	DefaultMaxTotalSize = 256 << 20 // 单次扫描读取上限 256 MiB
	chunkVersion        = 2         // 代码块 + FTS 索引结构版本；旧索引首次打开时会自动重建代码块
)

// BuildOptions 控制一次索引的上限；默认值足以覆盖 1 万文件级项目。
type BuildOptions struct {
	MaxFiles     int
	MaxFileSize  int64
	MaxTotalSize int64
	Force        bool // 忽略已存 hash，全部重新解析
}

func DefaultBuildOptions() BuildOptions {
	return BuildOptions{MaxFiles: DefaultMaxFiles, MaxFileSize: DefaultMaxFileSize, MaxTotalSize: DefaultMaxTotalSize}
}

// Report 是一次增量索引的结果。
type Report struct {
	Root         string         `json:"-"`
	Files        int            `json:"files"`         // 本次扫描并处理的候选文件
	IndexedFiles int            `json:"indexed_files"` // 索引内文件总数
	Parsed       int            `json:"parsed"`
	Reused       int            `json:"reused"`
	Removed      int            `json:"removed"`
	Skipped      int            `json:"skipped"`
	Truncated    bool           `json:"truncated"`
	MaxFiles     int            `json:"max_files"`
	Symbols      int            `json:"symbols"`
	Refs         int            `json:"refs"`
	Imports      int            `json:"imports"`
	Chunks       int            `json:"chunks"`
	Embedded     int            `json:"embedded"`
	Lines        int            `json:"lines"`
	Languages    map[string]int `json:"languages"`
	DurationMs   int64          `json:"duration_ms"`
	UpdatedAt    int64          `json:"updated_at"`
}

// RootStatus 是某个工作区已有索引的状态快照。
type RootStatus struct {
	Root         string         `json:"-"`
	Indexed      bool           `json:"indexed"`
	UpdatedAt    int64          `json:"updated_at,omitempty"`
	DurationMs   int64          `json:"duration_ms,omitempty"`
	Files        int            `json:"files"`
	Parsed       int            `json:"parsed,omitempty"`
	Skipped      int            `json:"skipped,omitempty"`
	Truncated    bool           `json:"truncated,omitempty"`
	Lines        int            `json:"lines"`
	Symbols      int            `json:"symbols"`
	Refs         int            `json:"refs"`
	Imports      int            `json:"imports"`
	Chunks       int            `json:"chunks"`
	Embedded     int            `json:"embedded"`
	Languages    map[string]int `json:"languages,omitempty"`
	MaxFiles     int            `json:"max_files"`
	LastError    string         `json:"last_error,omitempty"`
	Supported    []string       `json:"supported"`
	DBPathHidden string         `json:"-"`
}

var buildLocks sync.Map // canonical root -> *sync.Mutex

func rootLock(root string) *sync.Mutex {
	v, _ := buildLocks.LoadOrStore(root, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// DBPath 返回代码索引数据库路径（独立于业务主库，重启不丢，也不污染工作区仓库）。
func DBPath(dataDir string) string {
	return filepath.Join(dataDir, "code-index", "index.db")
}

func canonicalRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("工作区路径为空")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	return filepath.Clean(abs), nil
}

func openDB(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("创建代码索引目录失败：%w", err)
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(15000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS ci_roots(
			root TEXT PRIMARY KEY,
			updated_at INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			files INTEGER NOT NULL DEFAULT 0,
			parsed INTEGER NOT NULL DEFAULT 0,
			skipped INTEGER NOT NULL DEFAULT 0,
			truncated INTEGER NOT NULL DEFAULT 0,
			lines INTEGER NOT NULL DEFAULT 0,
			symbols INTEGER NOT NULL DEFAULT 0,
			refs INTEGER NOT NULL DEFAULT 0,
			imports INTEGER NOT NULL DEFAULT 0,
			languages TEXT NOT NULL DEFAULT '{}',
			last_error TEXT NOT NULL DEFAULT '',
			chunk_version INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS ci_chunks(
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			root TEXT NOT NULL,
			path TEXT NOT NULL,
			lang TEXT NOT NULL DEFAULT '',
			start_line INTEGER NOT NULL,
			end_line INTEGER NOT NULL,
			symbol TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL,
			tokens TEXT NOT NULL DEFAULT '',
			embedding BLOB,
			embedding_model TEXT NOT NULL DEFAULT '',
			embedded_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ci_chunks_root_path ON ci_chunks(root, path)`,
		`CREATE INDEX IF NOT EXISTS idx_ci_chunks_root_embed ON ci_chunks(root, embedding_model)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS ci_search_fts USING fts5(tokens, symbols, path, tokenize='unicode61')`,
		`CREATE TABLE IF NOT EXISTS ci_files(
			root TEXT NOT NULL,
			path TEXT NOT NULL,
			lang TEXT NOT NULL,
			size INTEGER NOT NULL,
			mtime_ns INTEGER NOT NULL,
			hash TEXT NOT NULL,
			lines INTEGER NOT NULL,
			error TEXT NOT NULL DEFAULT '',
			indexed_at INTEGER NOT NULL,
			PRIMARY KEY(root, path)
		)`,
		`CREATE TABLE IF NOT EXISTS ci_symbols(
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			root TEXT NOT NULL,
			path TEXT NOT NULL,
			name TEXT NOT NULL,
			kind TEXT NOT NULL,
			container TEXT NOT NULL DEFAULT '',
			signature TEXT NOT NULL DEFAULT '',
			line INTEGER NOT NULL,
			start_line INTEGER NOT NULL,
			end_line INTEGER NOT NULL,
			exported INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ci_symbols_root_name ON ci_symbols(root, name)`,
		`CREATE INDEX IF NOT EXISTS idx_ci_symbols_root_path ON ci_symbols(root, path, line)`,
		`CREATE TABLE IF NOT EXISTS ci_refs(
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			root TEXT NOT NULL,
			path TEXT NOT NULL,
			name TEXT NOT NULL,
			kind TEXT NOT NULL,
			container TEXT NOT NULL DEFAULT '',
			line INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ci_refs_root_name ON ci_refs(root, name)`,
		`CREATE INDEX IF NOT EXISTS idx_ci_refs_root_path ON ci_refs(root, path)`,
		`CREATE TABLE IF NOT EXISTS ci_imports(
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			root TEXT NOT NULL,
			path TEXT NOT NULL,
			module TEXT NOT NULL,
			line INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ci_imports_root_path ON ci_imports(root, path)`,
		`CREATE INDEX IF NOT EXISTS idx_ci_imports_root_module ON ci_imports(root, module)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			return fmt.Errorf("初始化代码索引表失败：%w", err)
		}
	}
	// v1.5.0 之前的 ci_roots 没有 chunk_version 列；补列后旧索引会在下一次构建时自动补建代码块。
	if err := ensureColumn(db, "ci_roots", "chunk_version", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return fmt.Errorf("升级代码索引表失败：%w", err)
	}
	return nil
}

func ensureColumn(db *sql.DB, table, column, def string) error {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	_, err = db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + def)
	return err
}

var builtinSkipDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true,
	"node_modules": true, "vendor": true, "third_party": false,
	"dist": true, "build": true, "out": true, "coverage": true,
	"target": true, "pkg": false, "bin": false,
	"testdata": true, "Pods": true,
	".venv": true, "venv": true, "__pycache__": true, ".tox": true,
	".next": true, ".nuxt": true, ".output": true, ".cache": true,
	".badseed": true, ".idea": true, ".vscode": true,
	".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true,
	".terraform": true, ".parcel-cache": true, ".turbo": true,
}

type ignoreSet struct {
	root  string
	cache map[string]*ignore.GitIgnore
}

func newIgnoreSet(root string) *ignoreSet {
	return &ignoreSet{root: root, cache: map[string]*ignore.GitIgnore{}}
}

func (s *ignoreSet) matcher(dir string) *ignore.GitIgnore {
	if m, ok := s.cache[dir]; ok {
		return m
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		s.cache[dir] = nil
		return nil
	}
	var lines []string
	for _, ln := range strings.Split(string(raw), "\n") {
		ln = strings.TrimRight(ln, "\r")
		if strings.TrimSpace(ln) == "" || strings.HasPrefix(strings.TrimSpace(ln), "#") {
			continue
		}
		lines = append(lines, ln)
	}
	if len(lines) == 0 {
		s.cache[dir] = nil
		return nil
	}
	m := ignore.CompileIgnoreLines(lines...)
	s.cache[dir] = m
	return m
}

func (s *ignoreSet) ignored(full string, isDir bool) bool {
	dir := filepath.Dir(full)
	if isDir {
		dir = full
	}
	// 从工作区根到当前目录逐层应用 .gitignore；越靠近子目录的规则后检查。
	var dirs []string
	for d := dir; ; d = filepath.Dir(d) {
		dirs = append(dirs, d)
		if d == s.root || len(d) <= len(s.root) || filepath.Dir(d) == d {
			break
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		m := s.matcher(dirs[i])
		if m == nil {
			continue
		}
		rel, err := filepath.Rel(dirs[i], full)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		rel = filepath.ToSlash(rel)
		if m.MatchesPath(rel) || (isDir && m.MatchesPath(rel+"/")) {
			return true
		}
	}
	return false
}

type candidate struct {
	Path string // 工作区相对路径，统一斜杠
	Full string
	Lang string
	Size int64
	Mod  int64
}

type existingFile struct {
	Hash string
	Size int64
	Mod  int64
	Err  string
}

// Build 在后台无上下文限制地增量构建索引。
func Build(dbPath, root string, opts BuildOptions) (Report, error) {
	return BuildContext(context.Background(), dbPath, root, opts)
}

// BuildContext 增量扫描工作区：按 mtime/size/hash 判断文件是否变化，只重新解析变化的文件，
// 并把符号、调用/类型引用和 import 写入 SQLite。单个文件语法错误不会中断整体构建。
func BuildContext(ctx context.Context, dbPath, root string, opts BuildOptions) (Report, error) {
	if opts.MaxFiles <= 0 {
		opts.MaxFiles = DefaultMaxFiles
	}
	if opts.MaxFileSize <= 0 {
		opts.MaxFileSize = DefaultMaxFileSize
	}
	if opts.MaxTotalSize <= 0 {
		opts.MaxTotalSize = DefaultMaxTotalSize
	}
	canon, err := canonicalRoot(root)
	if err != nil {
		return Report{}, err
	}
	info, err := os.Stat(canon)
	if err != nil {
		return Report{}, fmt.Errorf("工作区不存在或无法访问：%w", err)
	}
	if !info.IsDir() {
		return Report{}, errors.New("工作区路径不是目录")
	}

	start := time.Now()
	lock := rootLock(canon)
	lock.Lock()
	defer lock.Unlock()

	db, err := openDB(dbPath)
	if err != nil {
		return Report{}, err
	}
	defer db.Close()

	rep := Report{Root: canon, MaxFiles: opts.MaxFiles, Languages: map[string]int{}}

	var oldChunkVersion int
	_ = db.QueryRow(`SELECT COALESCE(chunk_version,0) FROM ci_roots WHERE root=?`, canon).Scan(&oldChunkVersion)
	needChunkMigrate := oldChunkVersion < chunkVersion

	// 1. 走盘收集候选文件，应用内置忽略目录、分层 .gitignore 与大小/数量上限。
	var candidates []candidate
	truncated := false
	skipped := 0
	ign := newIgnoreSet(canon)
	var totalWalkBytes int64
	walkErr := filepath.WalkDir(canon, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == canon {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if builtinSkipDirs[name] || strings.HasPrefix(name, ".") || ign.ignored(p, true) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		lang := langByExt(filepath.Ext(name))
		if lang == "" {
			return nil
		}
		if ign.ignored(p, false) {
			return nil
		}
		if len(candidates) >= opts.MaxFiles {
			truncated = true
			return fs.SkipAll
		}
		st, e := d.Info()
		if e != nil || st.Size() > opts.MaxFileSize {
			skipped++
			return nil
		}
		totalWalkBytes += st.Size()
		if totalWalkBytes > opts.MaxTotalSize {
			truncated = true
			return fs.SkipAll
		}
		rel, e := filepath.Rel(canon, p)
		if e != nil {
			return nil
		}
		candidates = append(candidates, candidate{Path: filepath.ToSlash(rel), Full: p, Lang: lang, Size: st.Size(), Mod: st.ModTime().UnixNano()})
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, fs.SkipAll) {
		return Report{}, fmt.Errorf("扫描工作区失败：%w", walkErr)
	}
	rep.Truncated = truncated
	rep.Skipped = skipped
	rep.Files = len(candidates)

	// 2. 读取已有文件记录，比较 hash，只解析变化文件。
	existing := map[string]existingFile{}
	rows, err := db.Query(`SELECT path, hash, size, mtime_ns, error FROM ci_files WHERE root=?`, canon)
	if err != nil {
		return Report{}, err
	}
	for rows.Next() {
		var p string
		var f existingFile
		if err := rows.Scan(&p, &f.Hash, &f.Size, &f.Mod, &f.Err); err == nil {
			existing[p] = f
		}
	}
	rows.Close()

	parsers, closeParsers := newParserSet()
	defer closeParsers()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Report{}, err
	}
	defer func() { _ = tx.Rollback() }()

	delSym, _ := tx.Prepare(`DELETE FROM ci_symbols WHERE root=? AND path=?`)
	delRef, _ := tx.Prepare(`DELETE FROM ci_refs WHERE root=? AND path=?`)
	delImp, _ := tx.Prepare(`DELETE FROM ci_imports WHERE root=? AND path=?`)
	delFile, _ := tx.Prepare(`DELETE FROM ci_files WHERE root=? AND path=?`)
	insFile, _ := tx.Prepare(`INSERT OR REPLACE INTO ci_files(root,path,lang,size,mtime_ns,hash,lines,error,indexed_at) VALUES(?,?,?,?,?,?,?,?,?)`)
	updFile, _ := tx.Prepare(`UPDATE ci_files SET size=?, mtime_ns=?, error='' WHERE root=? AND path=?`)
	insSym, _ := tx.Prepare(`INSERT INTO ci_symbols(root,path,name,kind,container,signature,line,start_line,end_line,exported) VALUES(?,?,?,?,?,?,?,?,?,?)`)
	insRef, _ := tx.Prepare(`INSERT INTO ci_refs(root,path,name,kind,container,line) VALUES(?,?,?,?,?,?)`)
	insImp, _ := tx.Prepare(`INSERT INTO ci_imports(root,path,module,line) VALUES(?,?,?,?)`)
	closeStmts := func() {
		for _, s := range []*sql.Stmt{delSym, delRef, delImp, delFile, insFile, updFile, insSym, insRef, insImp} {
			if s != nil {
				s.Close()
			}
		}
	}
	defer closeStmts()

	seen := make(map[string]bool, len(candidates))
	now := time.Now().Unix()
	var readBytes int64

	for i, c := range candidates {
		select {
		case <-ctx.Done():
			return Report{}, ctx.Err()
		default:
		}
		if readBytes+c.Size > opts.MaxTotalSize {
			rep.Truncated = true
			rep.Files = i
			break
		}
		seen[c.Path] = true
		raw, err := os.ReadFile(c.Full)
		if err != nil {
			rep.Skipped++
			continue
		}
		readBytes += int64(len(raw))
		sum := sha256.Sum256(raw)
		hash := hex.EncodeToString(sum[:])
		old, hasOld := existing[c.Path]
		if !opts.Force && !needChunkMigrate && hasOld && old.Hash == hash && old.Err == "" {
			rep.Reused++
			rep.Languages[c.Lang]++
			if old.Size != c.Size || old.Mod != c.Mod {
				_, _ = updFile.Exec(c.Size, c.Mod, canon, c.Path)
			}
			continue
		}

		parsed, perr := extractFile(c.Lang, raw, parsers[c.Lang])
		errText := ""
		if perr != nil {
			errText = perr.Error()
			parsed = &parsedFile{Lang: c.Lang, Lines: countLines(raw)}
		}
		if int64(len(raw)) > opts.MaxFileSize {
			rep.Skipped++
			continue
		}
		rep.Parsed++
		rep.Languages[c.Lang]++

		_, _ = delSym.Exec(canon, c.Path)
		_, _ = delRef.Exec(canon, c.Path)
		_, _ = delImp.Exec(canon, c.Path)
		if _, err := insFile.Exec(canon, c.Path, c.Lang, c.Size, c.Mod, hash, parsed.Lines, errText, now); err != nil {
			return Report{}, err
		}
		for _, s := range parsed.Symbols {
			s.Path = c.Path
			if _, err := insSym.Exec(canon, c.Path, s.Name, s.Kind, s.Container, s.Signature, s.Line, s.StartLine, s.EndLine, boolInt(s.Exported)); err != nil {
				return Report{}, err
			}
		}
		for _, r := range parsed.Refs {
			r.Path = c.Path
			if _, err := insRef.Exec(canon, c.Path, r.Name, r.Kind, r.Container, r.Line); err != nil {
				return Report{}, err
			}
		}
		for _, imp := range parsed.Imports {
			imp.Path = c.Path
			if _, err := insImp.Exec(canon, c.Path, imp.Module, imp.Line); err != nil {
				return Report{}, err
			}
		}
		if err := replaceFileChunks(ctx, tx, canon, c.Path, c.Lang, raw, parsed.Symbols); err != nil {
			return Report{}, err
		}
	}

	// 3. 清理已经不存在的文件（只在没有触发数量上限时执行，避免把没扫到的文件误删）。
	if !rep.Truncated {
		for p := range existing {
			if seen[p] {
				continue
			}
			_, _ = delSym.Exec(canon, p)
			_, _ = delRef.Exec(canon, p)
			_, _ = delImp.Exec(canon, p)
			if _, err := delFile.Exec(canon, p); err == nil {
				if err := deleteFileChunks(ctx, tx, canon, p); err != nil {
					return Report{}, err
				}
				rep.Removed++
			}
		}
	}
	closeStmts()

	// 4. 聚合统计与根状态。
	_ = tx.QueryRow(`SELECT COUNT(*) FROM ci_files WHERE root=?`, canon).Scan(&rep.IndexedFiles)
	_ = tx.QueryRow(`SELECT COUNT(*) FROM ci_symbols WHERE root=?`, canon).Scan(&rep.Symbols)
	_ = tx.QueryRow(`SELECT COUNT(*) FROM ci_refs WHERE root=?`, canon).Scan(&rep.Refs)
	_ = tx.QueryRow(`SELECT COUNT(*) FROM ci_imports WHERE root=?`, canon).Scan(&rep.Imports)
	_ = tx.QueryRow(`SELECT COUNT(*) FROM ci_chunks WHERE root=?`, canon).Scan(&rep.Chunks)
	_ = tx.QueryRow(`SELECT COUNT(*) FROM ci_chunks WHERE root=? AND embedding IS NOT NULL AND length(embedding)>0`, canon).Scan(&rep.Embedded)
	_ = tx.QueryRow(`SELECT COALESCE(SUM(lines),0) FROM ci_files WHERE root=?`, canon).Scan(&rep.Lines)

	rep.DurationMs = time.Since(start).Milliseconds()
	rep.UpdatedAt = time.Now().Unix()
	langJSON, _ := json.Marshal(rep.Languages)
	newCV := chunkVersion
	if rep.Truncated {
		// 截断扫描时可能有文件没被重新分块，保留旧的版本标记，下次完整构建再补。
		newCV = oldChunkVersion
	}
	_, err = tx.Exec(`INSERT INTO ci_roots(root,updated_at,duration_ms,files,parsed,skipped,truncated,lines,symbols,refs,imports,languages,last_error,chunk_version)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,'',?)
		ON CONFLICT(root) DO UPDATE SET
			updated_at=excluded.updated_at, duration_ms=excluded.duration_ms, files=excluded.files,
			parsed=excluded.parsed, skipped=excluded.skipped, truncated=excluded.truncated,
			lines=excluded.lines, symbols=excluded.symbols, refs=excluded.refs,
			imports=excluded.imports, languages=excluded.languages, last_error='',
			chunk_version=MAX(ci_roots.chunk_version, excluded.chunk_version)`,
		canon, rep.UpdatedAt, rep.DurationMs, rep.IndexedFiles, rep.Parsed, rep.Skipped,
		boolInt(rep.Truncated), rep.Lines, rep.Symbols, rep.Refs, rep.Imports, string(langJSON), newCV)
	if err != nil {
		return Report{}, err
	}
	if err := tx.Commit(); err != nil {
		return Report{}, err
	}
	return rep, nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// Status 返回某个工作区的索引状态；没有建过索引时 Indexed=false，不创建数据库文件。
func Status(dbPath, root string) (RootStatus, error) {
	canon, err := canonicalRoot(root)
	if err != nil {
		return RootStatus{}, err
	}
	st := RootStatus{Root: canon, MaxFiles: DefaultMaxFiles, Supported: []string{"go", "typescript", "tsx", "javascript", "python"}, Languages: map[string]int{}}
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	db, err := openDB(dbPath)
	if err != nil {
		return st, err
	}
	defer db.Close()
	var updated, dur int64
	var files, parsed, skipped, trunc, lines, syms, refs, imps int
	var langJSON, lastErr string
	err = db.QueryRow(`SELECT updated_at,duration_ms,files,parsed,skipped,truncated,lines,symbols,refs,imports,languages,last_error FROM ci_roots WHERE root=?`, canon).
		Scan(&updated, &dur, &files, &parsed, &skipped, &trunc, &lines, &syms, &refs, &imps, &langJSON, &lastErr)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Indexed = true
	st.UpdatedAt = updated
	st.DurationMs = dur
	st.Files = files
	st.Parsed = parsed
	st.Skipped = skipped
	st.Truncated = trunc != 0
	st.Lines = lines
	st.Symbols = syms
	st.Refs = refs
	st.Imports = imps
	st.LastError = lastErr
	_ = db.QueryRow(`SELECT COUNT(*) FROM ci_chunks WHERE root=?`, canon).Scan(&st.Chunks)
	_ = db.QueryRow(`SELECT COUNT(*) FROM ci_chunks WHERE root=? AND embedding IS NOT NULL AND length(embedding)>0`, canon).Scan(&st.Embedded)
	_ = json.Unmarshal([]byte(langJSON), &st.Languages)
	return st, nil
}

// ---- 查询 ----

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func normPathPrefix(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, `\`, `/`))
	p = strings.TrimPrefix(p, "./")
	p = strings.Trim(p, "/")
	if p == "" || p == "." {
		return ""
	}
	return p
}

func openExisting(dbPath string) (*sql.DB, bool, error) {
	if _, err := os.Stat(dbPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	db, err := openDB(dbPath)
	if err != nil {
		return nil, false, err
	}
	return db, true, nil
}

// ListSymbols 按名称关键词与路径前缀查符号；query 为空时列出路径下的符号（可用于文件大纲）。
func ListSymbols(dbPath, root, query, pathPrefix string, limit int) ([]Symbol, error) {
	canon, err := canonicalRoot(root)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 40
	}
	db, ok, err := openExisting(dbPath)
	if err != nil || !ok {
		return nil, err
	}
	defer db.Close()
	q := strings.TrimSpace(query)
	prefix := normPathPrefix(pathPrefix)
	args := []any{canon}
	where := []string{"root=?"}
	if q != "" {
		where = append(where, `LOWER(name) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+strings.ToLower(escapeLike(q))+"%")
	}
	if prefix != "" {
		where = append(where, `path LIKE ? ESCAPE '\'`)
		args = append(args, escapeLike(prefix)+"%")
	}
	order := "path ASC, line ASC"
	if q != "" {
		order = `CASE WHEN LOWER(name)=LOWER(?) THEN 0 WHEN LOWER(name) LIKE LOWER(?) ESCAPE '\' THEN 1 ELSE 2 END, path ASC, line ASC`
		// 参数顺序：WHERE 之后才是 ORDER BY 占位符，先补到 args 尾部。
		args = append(args, q, strings.ToLower(escapeLike(q))+"%")
	}
	args = append(args, limit)
	sqlStr := `SELECT path,name,kind,container,signature,line,start_line,end_line,exported FROM ci_symbols WHERE ` + strings.Join(where, " AND ") + ` ORDER BY ` + order + ` LIMIT ?`
	rows, err := db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Symbol
	for rows.Next() {
		var s Symbol
		var exp int
		if err := rows.Scan(&s.Path, &s.Name, &s.Kind, &s.Container, &s.Signature, &s.Line, &s.StartLine, &s.EndLine, &exp); err != nil {
			return nil, err
		}
		s.Exported = exp != 0
		out = append(out, s)
	}
	return out, rows.Err()
}

// FindRefs 查某个名称的调用/类型引用；name 支持精确优先、包含匹配。
func FindRefs(dbPath, root, name, pathPrefix string, limit int) ([]Ref, error) {
	canon, err := canonicalRoot(root)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("缺少要查询引用位置的名称")
	}
	if limit <= 0 || limit > 300 {
		limit = 60
	}
	db, ok, err := openExisting(dbPath)
	if err != nil || !ok {
		return nil, err
	}
	defer db.Close()
	where := []string{"root=?", `LOWER(name) LIKE ? ESCAPE '\'`}
	args := []any{canon, "%" + strings.ToLower(escapeLike(name)) + "%"}
	if p := normPathPrefix(pathPrefix); p != "" {
		where = append(where, `path LIKE ? ESCAPE '\'`)
		args = append(args, escapeLike(p)+"%")
	}
	args = append(args, name, limit)
	rows, err := db.Query(`SELECT path,name,kind,container,line FROM ci_refs WHERE `+strings.Join(where, " AND ")+` ORDER BY CASE WHEN name=? THEN 0 ELSE 1 END, path ASC, line ASC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Ref
	for rows.Next() {
		var r Ref
		if err := rows.Scan(&r.Path, &r.Name, &r.Kind, &r.Container, &r.Line); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListImports 查 import 关系，可按文件路径前缀或模块名包含过滤。
func ListImports(dbPath, root, pathPrefix, module string, limit int) ([]Import, error) {
	canon, err := canonicalRoot(root)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 300 {
		limit = 80
	}
	db, ok, err := openExisting(dbPath)
	if err != nil || !ok {
		return nil, err
	}
	defer db.Close()
	where := []string{"root=?"}
	args := []any{canon}
	if p := normPathPrefix(pathPrefix); p != "" {
		where = append(where, `path LIKE ? ESCAPE '\'`)
		args = append(args, escapeLike(p)+"%")
	}
	if m := strings.TrimSpace(module); m != "" {
		where = append(where, `LOWER(module) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+strings.ToLower(escapeLike(m))+"%")
	}
	args = append(args, limit)
	rows, err := db.Query(`SELECT path,module,line FROM ci_imports WHERE `+strings.Join(where, " AND ")+` ORDER BY path ASC, line ASC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Import
	for rows.Next() {
		var im Import
		if err := rows.Scan(&im.Path, &im.Module, &im.Line); err != nil {
			return nil, err
		}
		out = append(out, im)
	}
	return out, rows.Err()
}

// SupportedLanguages 给 API/工具展示当前支持的语言。
func SupportedLanguages() []string {
	out := []string{"go", "typescript", "tsx", "javascript", "python"}
	sort.Strings(out)
	return out
}
