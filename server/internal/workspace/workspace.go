package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"
	"syscall"
	"time"
	"unicode/utf8"
)

type Entry struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
	Preview bool   `json:"preview"`
	Ext     string `json:"ext,omitempty"`
}

type ExecResult struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
	TimedOut bool   `json:"timed_out"`
}

var skipDirs = map[string]bool{".git": true, "node_modules": true, ".next": true, ".cache": true, ".venv": true, "venv": true, "__pycache__": true, ".badseed": true}

var textExts = map[string]bool{
	".txt": true, ".md": true, ".markdown": true, ".json": true, ".jsonc": true, ".js": true, ".mjs": true, ".cjs": true,
	".ts": true, ".tsx": true, ".jsx": true, ".css": true, ".scss": true, ".less": true, ".html": true, ".htm": true,
	".vue": true, ".svelte": true, ".py": true, ".go": true, ".rs": true, ".java": true, ".c": true, ".h": true,
	".cpp": true, ".hpp": true, ".cs": true, ".rb": true, ".php": true, ".sh": true, ".bash": true, ".zsh": true,
	".yml": true, ".yaml": true, ".toml": true, ".ini": true, ".conf": true, ".xml": true, ".csv": true, ".sql": true,
	".env": true, ".gitignore": true, ".svg": true, ".log": true, ".lock": true,
}

var imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".svg": true}

func Root(dataDir string, userID int64) string {
	return filepath.Join(dataDir, "workspaces", fmt.Sprintf("u%d", userID))
}

func EnsureRoot(root string) error {
	return os.MkdirAll(root, 0o755)
}

func withinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}

func isReservedRel(rel string) bool {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	return rel == ".badseed" || strings.HasPrefix(rel, ".badseed/")
}

// Resolve 把相对路径限制在工作区根目录内，拒绝绝对路径、.. 逃逸、经符号链接越界以及访问保留目录 .badseed。
// 返回值 full 是解析过符号链接后的真实路径；clean 保留调用方给出的规范相对路径用于展示。
func Resolve(root, rel string) (string, string, error) {
	return resolve(root, rel, false)
}

// ResolveInternal 供服务端自己读写 .badseed 下的配置（hooks / plugins / lsp）使用；
// 仍然解析并校验符号链接，只额外允许 .badseed 路径段，用户侧工具必须使用 Resolve。
func ResolveInternal(root, rel string) (string, string, error) {
	return resolve(root, rel, true)
}

func resolve(root, rel string, allowReserved bool) (string, string, error) {
	rel = strings.TrimSpace(rel)
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = strings.TrimPrefix(rel, "./")
	if strings.HasPrefix(rel, "/") {
		return "", "", errors.New("路径必须是工作区内的相对路径")
	}
	if rel == "" {
		rel = "."
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", "", errors.New("路径不能离开工作区")
	}
	if !allowReserved && isReservedRel(clean) {
		return "", "", errors.New(".badseed 是保留目录，不能直接访问或改写")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	realRoot := rootAbs
	if r, e := filepath.EvalSymlinks(rootAbs); e == nil {
		realRoot = r
	}
	cur := realRoot
	for i, part := range strings.Split(clean, string(os.PathSeparator)) {
		if part == "." || part == "" {
			continue
		}
		next := filepath.Join(cur, part)
		info, lerr := os.Lstat(next)
		if errors.Is(lerr, os.ErrNotExist) {
			// 当前层不存在时后面的子路径不可能成为符号链接，按字面拼接到已解析的真实目录。
			cur = filepath.Join(cur, filepath.Join(strings.Split(clean, string(os.PathSeparator))[i:]...))
			break
		}
		if lerr != nil {
			return "", "", fmt.Errorf("路径不可访问：%v", lerr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, e := filepath.EvalSymlinks(next)
			if e != nil {
				return "", "", errors.New("路径包含无效或悬空的符号链接")
			}
			if !withinDir(realRoot, target) {
				return "", "", errors.New("路径不能通过符号链接离开工作区")
			}
			if !allowReserved {
				if relTarget, re := filepath.Rel(realRoot, target); re == nil && isReservedRel(relTarget) {
					return "", "", errors.New(".badseed 是保留目录，不能通过符号链接访问")
				}
			}
			cur = target
			continue
		}
		cur = next
	}
	if !withinDir(realRoot, cur) {
		return "", "", errors.New("路径不能离开工作区")
	}
	if canonRel, re := filepath.Rel(realRoot, cur); re != nil || (!allowReserved && isReservedRel(canonRel)) {
		return "", "", errors.New(".badseed 是保留目录，不能直接访问或改写")
	}
	return cur, clean, nil
}

func Previewable(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return textExts[ext] || imageExts[ext]
}

func IsImage(name string) bool {
	return imageExts[strings.ToLower(filepath.Ext(name))]
}

func IsText(name string) bool {
	return textExts[strings.ToLower(filepath.Ext(name))]
}

// Tree 列出工作区里的目录与文件（跳过依赖/缓存目录），最多 limit 条。
func Tree(root string, limit int) ([]Entry, error) {
	if limit <= 0 || limit > 1000 {
		limit = 400
	}
	if err := EnsureRoot(root); err != nil {
		return nil, err
	}
	out := []Entry{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		name := d.Name()
		if d.IsDir() && skipDirs[name] {
			return filepath.SkipDir
		}
		if len(out) >= limit {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return nil
		}
		if d.IsDir() && strings.HasPrefix(name, ".") && name != "." {
			return filepath.SkipDir
		}
		out = append(out, Entry{
			Path: rel, Name: name, IsDir: d.IsDir(), Size: info.Size(), ModTime: info.ModTime().Unix(),
			Preview: !d.IsDir() && Previewable(name), Ext: strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), "."),
		})
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return out[i].Path < out[j].Path
	})
	return out, err
}

func looksBinary(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	sample := b
	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	return bytes.IndexByte(sample, 0) >= 0 || !utf8.Valid(sample)
}

// Read 返回文件文本，offset 从 1 开始按行偏移，limit 行数上限。
func Read(root, rel string, offset, limit int) (string, error) {
	full, clean, err := Resolve(root, rel)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(full)
	if err != nil {
		return "", fmt.Errorf("读取失败：%s 不存在", clean)
	}
	if st.IsDir() {
		return "", errors.New("这是一个目录，请用 ls 查看")
	}
	if st.Size() > 4<<20 {
		return "", errors.New("文件超过 4MB，暂不直接读取")
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	if looksBinary(raw) {
		return "", errors.New("这是二进制文件，不能按文本读取")
	}
	text := string(raw)
	lines := strings.Split(text, "\n")
	if offset < 1 {
		offset = 1
	}
	if offset > len(lines) {
		return "", nil
	}
	if limit <= 0 || limit > 2000 {
		limit = 2000
	}
	end := offset - 1 + limit
	if end > len(lines) {
		end = len(lines)
	}
	out := strings.Join(lines[offset-1:end], "\n")
	if end < len(lines) {
		out += fmt.Sprintf("\n…（共 %d 行，当前显示第 %d–%d 行）", len(lines), offset, end)
	}
	return out, nil
}

// ReadRaw 给预览/下载使用。
func ReadRaw(root, rel string) ([]byte, string, error) {
	full, clean, err := Resolve(root, rel)
	if err != nil {
		return nil, "", err
	}
	st, err := os.Stat(full)
	if err != nil || st.IsDir() {
		return nil, "", errors.New("文件不存在")
	}
	if st.Size() > 20<<20 {
		return nil, "", errors.New("文件超过 20MB")
	}
	b, err := os.ReadFile(full)
	return b, clean, err
}

func Write(root, rel, content string) (int, error) {
	full, clean, err := Resolve(root, rel)
	if err != nil {
		return 0, err
	}
	if clean == "." {
		return 0, errors.New("需要文件路径")
	}
	if len(content) > 4<<20 {
		return 0, errors.New("写入内容超过 4MB")
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return 0, err
	}
	return len(content), nil
}

// WriteInternal 与 Write 相同，但允许服务端写入 .badseed 下的内部配置。
func WriteInternal(root, rel, content string) (int, error) {
	full, clean, err := ResolveInternal(root, rel)
	if err != nil {
		return 0, err
	}
	if clean == "." {
		return 0, errors.New("需要文件路径")
	}
	if len(content) > 4<<20 {
		return 0, errors.New("写入内容超过 4MB")
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return 0, err
	}
	return len(content), nil
}

func Edit(root, rel, oldText, newText string, replaceAll bool) (int, error) {
	full, clean, err := Resolve(root, rel)
	if err != nil {
		return 0, err
	}
	if oldText == "" {
		return 0, errors.New("old 不能为空")
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return 0, fmt.Errorf("读取失败：%s 不存在", clean)
	}
	src := string(raw)
	n := strings.Count(src, oldText)
	if n == 0 {
		return 0, errors.New("没有找到要替换的原文")
	}
	if !replaceAll && n > 1 {
		return 0, fmt.Errorf("原文出现 %d 次，请提供更多上下文，或把 replace_all 设为 true", n)
	}
	var out string
	if replaceAll {
		out = strings.ReplaceAll(src, oldText, newText)
	} else {
		out = strings.Replace(src, oldText, newText, 1)
	}
	if err := os.WriteFile(full, []byte(out), 0o644); err != nil {
		return 0, err
	}
	if replaceAll {
		return n, nil
	}
	return 1, nil
}

type GrepHit struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

func Grep(root, rel, pattern string, limit int) ([]GrepHit, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		re, err = regexp.Compile(regexp.QuoteMeta(pattern))
		if err != nil {
			return nil, err
		}
	}
	if limit <= 0 || limit > 300 {
		limit = 80
	}
	startFull, baseRel, err := Resolve(root, rel)
	if err != nil {
		return nil, err
	}
	hits := []GrepHit{}
	check := func(path string) error {
		info, e := os.Lstat(path)
		if e != nil || info.Mode()&os.ModeSymlink != 0 || info.IsDir() || info.Size() > 1<<20 {
			return nil
		}
		if !IsText(path) {
			return nil
		}
		raw, e := os.ReadFile(path)
		if e != nil || looksBinary(raw) {
			return nil
		}
		r, _ := filepath.Rel(root, path)
		r = filepath.ToSlash(r)
		for i, line := range strings.Split(string(raw), "\n") {
			if re.MatchString(line) {
				if utf8.RuneCountInString(line) > 240 {
					line = string([]rune(line)[:240]) + "…"
				}
				hits = append(hits, GrepHit{Path: r, Line: i + 1, Text: line})
				if len(hits) >= limit {
					return errStop
				}
			}
		}
		return nil
	}
	st, err := os.Stat(startFull)
	if err != nil {
		return nil, fmt.Errorf("路径不存在：%s", baseRel)
	}
	if !st.IsDir() {
		if err := check(startFull); err != nil && err != errStop {
			return nil, err
		}
		return hits, nil
	}
	err = filepath.WalkDir(startFull, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] || (path != startFull && strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		return check(path)
	})
	if err == errStop {
		err = nil
	}
	return hits, err
}

var errStop = errors.New("stop")

// Glob 按通配符查找工作区文件，支持 * ? [] 与跨目录的 **（如 **/*.go、src/**/*.ts）。
func Glob(root, pattern string, limit int) ([]string, error) {
	pattern = strings.TrimSpace(strings.ReplaceAll(pattern, "\\", "/"))
	if pattern == "" {
		pattern = "**"
	}
	if strings.HasPrefix(pattern, "/") {
		return nil, errors.New("pattern 必须是工作区内的相对路径，不能以 / 开头")
	}
	for _, seg := range strings.Split(pattern, "/") {
		if seg == ".." {
			return nil, errors.New("pattern 必须是工作区内的相对路径，不能包含 ..")
		}
	}
	if !strings.Contains(pattern, "/") {
		pattern = "**/" + pattern
	}
	if limit <= 0 || limit > 500 {
		limit = 120
	}
	out := []string{}
	err := filepath.WalkDir(root, func(fp string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if fp != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, e := filepath.Rel(root, fp)
		if e != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if globMatch(pattern, rel) {
			out = append(out, rel)
			if len(out) >= limit {
				return errStop
			}
		}
		return nil
	})
	if err != nil && err != errStop {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func globMatch(pattern, name string) bool {
	ok, err := doublestar.Match(pattern, filepath.ToSlash(name))
	return err == nil && ok
}

var blockedPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\brm\s+(-[a-z]*[rf][a-z]*\s+)+(/|\*|~)(\s|$)`),
	regexp.MustCompile(`(?i)\bmkfs(\.|\s|$)`),
	regexp.MustCompile(`(?i)\b(shutdown|reboot|poweroff|halt)\b`),
	regexp.MustCompile(`(?i)\bdd\s+.*of=/dev/`),
	regexp.MustCompile(`:\(\)\s*\{\s*:\|:&\s*\};:`),
}

func BlockedCommand(cmd string) bool {
	for _, re := range blockedPatterns {
		if re.MatchString(cmd) {
			return true
		}
	}
	return false
}

// Exec 在用户工作区内用 bash 执行命令，带超时和输出上限；超时会杀掉整个进程组。
func Exec(ctx context.Context, root, command string, timeout time.Duration) ExecResult {
	return ExecEnv(ctx, root, command, timeout, nil)
}

// ExecEnv 与 Exec 相同，额外把 extraEnv 追加进子进程环境（用于工作区钩子传递事件信息）。
func ExecEnv(ctx context.Context, root, command string, timeout time.Duration, extraEnv []string) ExecResult {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(command) == "" {
		return ExecResult{ExitCode: 2, Output: "命令为空"}
	}
	if BlockedCommand(command) {
		return ExecResult{ExitCode: 126, Output: "已拦截明显破坏宿主机的危险命令"}
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if timeout > 10*time.Minute {
		timeout = 10 * time.Minute
	}
	if err := EnsureRoot(root); err != nil {
		return ExecResult{ExitCode: 1, Output: err.Error()}
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, _ := buildWorkspaceCmd(cctx, root, command, extraEnv)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	var buf limitedBuffer
	buf.limit = 24 << 10
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		return ExecResult{ExitCode: 1, Output: err.Error()}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	timedOut := false
	select {
	case waitErr = <-done:
	case <-cctx.Done():
		timedOut = cctx.Err() == context.DeadlineExceeded
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		waitErr = <-done
	}
	res := ExecResult{Output: buf.String(), TimedOut: timedOut}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	} else if waitErr != nil {
		res.ExitCode = 1
	}
	if timedOut {
		res.Output += fmt.Sprintf("\n[命令超时，已终止（%s）]", timeout)
	}
	if len(res.Output) > 16<<10 {
		res.Output = ClipHeadTailUTF8(res.Output, 16<<10)
	}
	return res
}

// ClipUTF8 按字节上限截断字符串且不切断 UTF-8 多字节字符（只保留开头）。
func ClipUTF8(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := s[:max]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

// ClipHeadTailUTF8 在字节预算内保留开头与结尾，中间用省略提示代替；不会切坏多字节字符。
func ClipHeadTailUTF8(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	half := max / 2
	head := ClipUTF8(s, half)
	tailStart := len(s) - half
	for tailStart < len(s) && !utf8.RuneStart(s[tailStart]) {
		tailStart++
	}
	for tailStart < len(s) && !utf8.ValidString(s[tailStart:]) {
		tailStart++
	}
	return head + "\n…（中间输出已省略）…\n" + s[tailStart:]
}

// limitedBuffer 在内存上限内同时保留输出的开头与结尾，避免关键报错恰好落在被截掉的尾部。
type limitedBuffer struct {
	head, tail bytes.Buffer
	limit      int
	dropped    int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	orig := len(p)
	if b.limit <= 0 {
		return orig, nil
	}
	headLimit := b.limit / 2
	tailLimit := b.limit - headLimit
	if b.head.Len() < headLimit && len(p) > 0 {
		n := headLimit - b.head.Len()
		if n > len(p) {
			n = len(p)
		}
		b.head.Write(p[:n])
		p = p[n:]
	}
	if len(p) == 0 {
		return orig, nil
	}
	// 溢出到中间的字节丢弃；尾部始终保留最新的 tailLimit 字节。
	if len(p) >= tailLimit {
		b.dropped += b.tail.Len() + len(p) - tailLimit
		b.tail.Reset()
		b.tail.Write(p[len(p)-tailLimit:])
		return orig, nil
	}
	if b.tail.Len()+len(p) > tailLimit {
		drop := b.tail.Len() + len(p) - tailLimit
		b.dropped += drop
		// 丢弃 tail 最旧的 drop 字节
		if drop >= b.tail.Len() {
			drop -= b.tail.Len()
			b.tail.Reset()
		} else {
			b.tail.Next(drop)
			drop = 0
		}
		if drop > 0 {
			p = p[drop:]
		}
	}
	b.tail.Write(p)
	return orig, nil
}

func (b *limitedBuffer) String() string {
	head := strings.ToValidUTF8(b.head.String(), "")
	tail := strings.ToValidUTF8(b.tail.String(), "")
	if b.dropped > 0 {
		return strings.TrimRight(head+"\n…（中间省略 "+fmt.Sprint(b.dropped)+" 字节）…\n"+tail, "\n")
	}
	return strings.TrimRight(head+tail, "\n")
}

// ---------- 任务快照与回滚 ----------

type Change struct {
	Path   string `json:"path"`
	Status string `json:"status"` // added | modified | deleted
}

func SnapshotDir(root, taskID string) string {
	return filepath.Join(root, ".badseed", "snapshots", taskID)
}

func copyFile(dst, src string, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode.Perm()|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func snapshotFiles(root string) ([]string, error) {
	paths := []string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path == root {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return nil
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	})
	return paths, err
}

// Snapshot 把当前工作区文件完整复制到快照目录（跳过依赖/缓存/.badseed），用于任务完成后对比和回滚。
func Snapshot(root, snapDir string) error {
	if err := EnsureRoot(root); err != nil {
		return err
	}
	_ = os.RemoveAll(snapDir)
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		return err
	}
	paths, err := snapshotFiles(root)
	if err != nil {
		return err
	}
	for _, rel := range paths {
		src := filepath.Join(root, filepath.FromSlash(rel))
		st, err := os.Stat(src)
		if err != nil || st.Size() > 20<<20 {
			continue
		}
		dst := filepath.Join(snapDir, filepath.FromSlash(rel))
		if err := copyFile(dst, src, st.Mode()); err != nil {
			return err
		}
	}
	// 记录文件列表，空工作区也能正确判断「只新增了文件」
	return os.WriteFile(filepath.Join(snapDir, ".manifest"), []byte(strings.Join(paths, "\n")), 0o644)
}

func snapshotList(snapDir string) []string {
	b, err := os.ReadFile(filepath.Join(snapDir, ".manifest"))
	if err != nil {
		// 回退到遍历快照目录
		out := []string{}
		_ = filepath.WalkDir(snapDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, e := filepath.Rel(snapDir, path)
			if e == nil && rel != ".manifest" {
				out = append(out, filepath.ToSlash(rel))
			}
			return nil
		})
		return out
	}
	if strings.TrimSpace(string(b)) == "" {
		return []string{}
	}
	out := strings.Split(string(b), "\n")
	res := make([]string, 0, len(out))
	for _, p := range out {
		if strings.TrimSpace(p) != "" {
			res = append(res, p)
		}
	}
	return res
}

func fileDigest(path string) (int64, [32]byte, bool) {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return 0, [32]byte{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, [32]byte{}, false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return 0, [32]byte{}, false
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return st.Size(), sum, true
}

// DiffSnapshot 对比任务前快照与当前工作区，返回新增/修改/删除的文件。
func DiffSnapshot(root, snapDir string) ([]Change, error) {
	if _, err := os.Stat(snapDir); err != nil {
		return nil, errors.New("任务快照不存在")
	}
	before := snapshotList(snapDir)
	beforeSet := map[string]bool{}
	for _, p := range before {
		beforeSet[p] = true
	}
	now, err := snapshotFiles(root)
	if err != nil {
		return nil, err
	}
	nowSet := map[string]bool{}
	changes := []Change{}
	for _, p := range before {
		nowSet[p] = true
		szB, hB, okB := fileDigest(filepath.Join(snapDir, filepath.FromSlash(p)))
		szN, hN, okN := fileDigest(filepath.Join(root, filepath.FromSlash(p)))
		if !okN {
			changes = append(changes, Change{Path: p, Status: "deleted"})
			continue
		}
		if !okB || szB != szN || hB != hN {
			changes = append(changes, Change{Path: p, Status: "modified"})
		}
	}
	for _, p := range now {
		if !beforeSet[p] {
			changes = append(changes, Change{Path: p, Status: "added"})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return changes, nil
}

// RestoreSnapshotFile 只还原一个文件到任务前状态：任务前已存在则覆盖恢复，任务新增则删除。
func RestoreSnapshotFile(root, snapDir, rel string) error {
	if _, err := os.Stat(snapDir); err != nil {
		return errors.New("任务快照不存在")
	}
	full, clean, err := Resolve(root, rel)
	if err != nil {
		return err
	}
	cleanSlash := filepath.ToSlash(clean)
	if cleanSlash == "." || cleanSlash == "" {
		return errors.New("请指定具体文件")
	}
	existed := false
	for _, p := range snapshotList(snapDir) {
		if p == cleanSlash {
			existed = true
			break
		}
	}
	if !existed {
		_ = os.Remove(full)
		dir := filepath.Dir(full)
		rootAbs, _ := filepath.Abs(root)
		for dir != rootAbs && strings.HasPrefix(dir, rootAbs+string(os.PathSeparator)) {
			if err := os.Remove(dir); err != nil {
				break
			}
			dir = filepath.Dir(dir)
		}
		return nil
	}
	src := filepath.Join(snapDir, filepath.FromSlash(cleanSlash))
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	return copyFile(full, src, st.Mode())
}

// RestoreSnapshot 把工作区恢复到任务前状态：还原旧文件、删除任务新增的文件。
func RestoreSnapshot(root, snapDir string) error {
	if _, err := os.Stat(snapDir); err != nil {
		return errors.New("任务快照不存在")
	}
	before := snapshotList(snapDir)
	beforeSet := map[string]bool{}
	for _, p := range before {
		beforeSet[p] = true
	}
	now, err := snapshotFiles(root)
	if err != nil {
		return err
	}
	for _, p := range now {
		if beforeSet[p] {
			continue
		}
		full, clean, e := Resolve(root, p)
		if e != nil || clean == "." {
			continue
		}
		_ = os.Remove(full)
		// 顺手清理空目录（不越过 root）
		dir := filepath.Dir(full)
		for dir != root && strings.HasPrefix(dir, root+string(os.PathSeparator)) {
			if err := os.Remove(dir); err != nil {
				break
			}
			dir = filepath.Dir(dir)
		}
	}
	for _, p := range before {
		src := filepath.Join(snapDir, filepath.FromSlash(p))
		dst, _, e := Resolve(root, p)
		if e != nil {
			return e
		}
		st, e := os.Stat(src)
		if e != nil {
			continue
		}
		if e := copyFile(dst, src, st.Mode()); e != nil {
			return e
		}
	}
	return nil
}

func RemoveSnapshot(snapDir string) {
	if filepath.Base(snapDir) != "" && strings.Contains(filepath.ToSlash(snapDir), "/.badseed/snapshots/") {
		_ = os.RemoveAll(snapDir)
	}
}

// PruneSnapshots 删除不在保留集合里的任务快照目录，返回删除数量。
func PruneSnapshots(root string, keep map[string]bool) int {
	dir := filepath.Join(root, ".badseed", "snapshots")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if !e.IsDir() || keep[e.Name()] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err == nil {
			removed++
		}
	}
	return removed
}

// ---------- 工作区 Skills ----------

type SkillInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
}

func skillRoots(root string) []string {
	return []string{filepath.Join(root, "skills"), filepath.Join(root, ".badseed", "skills")}
}

func parseSkillDesc(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(raw, "\n")
	// Agent Skills 的 SKILL.md 以 YAML frontmatter 开头；优先读标准 description 字段（支持引号与折叠写法）。
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		end := -1
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				end = i
				break
			}
		}
		if end > 1 {
			var front struct {
				Description string `yaml:"description"`
			}
			if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &front); err == nil {
				if d := strings.TrimSpace(front.Description); d != "" {
					return truncRunesLocal(d, 120)
				}
			}
			lines = lines[end+1:]
		}
	}
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "---") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(t), "description:") {
			t = strings.TrimSpace(strings.TrimPrefix(t, "description:"))
		}
		if t != "" {
			return truncRunesLocal(t, 120)
		}
	}
	return ""
}

func truncRunesLocal(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// DiscoverSkills 查询工作区 skills/<name>/SKILL.md、.badseed/skills/<name>/SKILL.md，
// 以及工作区 Agent Plugins 包（.badseed/plugins/<plugin>/skills/<name>/SKILL.md）。
func DiscoverSkills(root string) []SkillInfo {
	out := []SkillInfo{}
	seen := map[string]bool{}
	add := func(name, p string) {
		raw, err := os.ReadFile(p)
		if err != nil {
			return
		}
		disp := name
		if seen[disp] {
			return
		}
		seen[disp] = true
		rel, _ := filepath.Rel(root, p)
		out = append(out, SkillInfo{Name: disp, Description: parseSkillDesc(string(raw)), Path: filepath.ToSlash(rel)})
	}
	for _, base := range skillRoots(root) {
		ents, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, ent := range ents {
			if !ent.IsDir() {
				continue
			}
			add(ent.Name(), filepath.Join(base, ent.Name(), "SKILL.md"))
		}
	}
	pluginsBase := filepath.Join(root, ".badseed", "plugins")
	if plugs, err := os.ReadDir(pluginsBase); err == nil {
		for _, pl := range plugs {
			if !pl.IsDir() || strings.HasPrefix(pl.Name(), ".") {
				continue
			}
			skillsBase := filepath.Join(pluginsBase, pl.Name(), "skills")
			ents, err := os.ReadDir(skillsBase)
			if err != nil {
				continue
			}
			for _, ent := range ents {
				if !ent.IsDir() {
					continue
				}
				disp := ent.Name()
				if seen[disp] {
					disp = pl.Name() + "--" + ent.Name()
				}
				add(disp, filepath.Join(skillsBase, ent.Name(), "SKILL.md"))
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func DeleteSkill(root, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, `/\..`) {
		return errors.New("技能名称不合法")
	}
	for _, base := range skillRoots(root) {
		dir := filepath.Join(base, name)
		if _, err := os.Stat(dir); err == nil {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}
	}
	return nil
}

func ReadSkill(root, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, `/\\..`) {
		return "", errors.New("技能名称不合法")
	}
	for _, base := range skillRoots(root) {
		p := filepath.Join(base, name, "SKILL.md")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			raw, err := os.ReadFile(p)
			if err != nil {
				return "", err
			}
			if len(raw) > 64<<10 {
				raw = raw[:64<<10]
			}
			return string(raw), nil
		}
	}
	// Agent Plugins 包里的技能：支持 skill 原名与 plugin--skill 两种写法。
	pluginsBase := filepath.Join(root, ".badseed", "plugins")
	if plugs, err := os.ReadDir(pluginsBase); err == nil {
		for _, pl := range plugs {
			if !pl.IsDir() || strings.HasPrefix(pl.Name(), ".") {
				continue
			}
			skillsBase := filepath.Join(pluginsBase, pl.Name(), "skills")
			ents, err := os.ReadDir(skillsBase)
			if err != nil {
				continue
			}
			for _, ent := range ents {
				if !ent.IsDir() {
					continue
				}
				if ent.Name() != name && pl.Name()+"--"+ent.Name() != name {
					continue
				}
				p := filepath.Join(skillsBase, ent.Name(), "SKILL.md")
				if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
					raw, err := os.ReadFile(p)
					if err != nil {
						return "", err
					}
					if len(raw) > 64<<10 {
						raw = raw[:64<<10]
					}
					return string(raw), nil
				}
			}
		}
	}
	return "", fmt.Errorf("没有找到技能：%s", name)
}
