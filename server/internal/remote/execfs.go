package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"badseed.local/internal/shquote"
)

// ErrRemoteNotFound 表示远程路径在容器/WSL/主机内不存在。
var ErrRemoteNotFound = errors.New("远程文件或目录不存在")

type runtimeRunResult struct {
	Stdout    []byte
	Stderr    string
	ExitCode  int
	Truncated bool
}

// wrapRuntimeScript 把一段 POSIX sh 脚本放进目标运行环境：宿主机直接执行，Docker 用 docker exec，WSL 用 wsl.exe。
func (c *Client) wrapRuntimeScript(script string, pty bool) string {
	switch c.runtime {
	case "docker":
		flag := "-i"
		if pty {
			flag = "-it"
		}
		return "docker exec " + flag + " " + shquote.Quote(c.runtimeTarget) + " sh -lc " + shquote.Quote(script)
	case "wsl":
		return "wsl.exe -d " + shquote.Quote(c.runtimeTarget) + " -- sh -lc " + shquote.Quote(script)
	default:
		return script
	}
}

func (c *Client) wrapRuntimeShell(root, command string, pty bool) string {
	script := "cd -- " + shquote.Quote(root) + " && " + command
	return c.wrapRuntimeScript(script, pty)
}

func (c *Client) execRuntimeFiles() bool { return c.runtime == "docker" || c.runtime == "wsl" }

// runRuntimeScript 在 SSH 上执行一段（已包装运行时的）脚本，支持 stdin 与 stdout 上限，不把非零退出码当成传输错误。
func (c *Client) runRuntimeScript(ctx context.Context, script string, stdin io.Reader, stdoutLimit int64, timeout time.Duration) (runtimeRunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 || timeout > MaxExecTimeout {
		timeout = 30 * time.Second
	}
	if stdoutLimit <= 0 {
		stdoutLimit = 1 << 20
	}
	if c.local {
		return c.runLocalRuntimeScript(ctx, script, stdin, stdoutLimit, timeout)
	}
	sess, err := c.ssh.NewSession()
	if err != nil {
		return runtimeRunResult{}, fmt.Errorf("创建远程执行会话失败：%w", err)
	}
	defer sess.Close()
	if stdoutLimit > int64(^uint(0)>>1) {
		return runtimeRunResult{}, errors.New("输出上限过大")
	}
	outBuf := &LimitedBuffer{limit: int(stdoutLimit)}
	errBuf := &LimitedBuffer{limit: 64 << 10}
	sess.Stdout = outBuf
	sess.Stderr = errBuf
	if stdin != nil {
		sess.Stdin = stdin
	}
	full := c.wrapRuntimeScript(script, false)
	done := make(chan error, 1)
	go func() { done <- sess.Run(full) }()
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case err := <-done:
		res := runtimeRunResult{Stdout: outBuf.Bytes(), Stderr: errBuf.String(), Truncated: outBuf.Truncated}
		if err != nil {
			var exitErr *ssh.ExitError
			if errors.As(err, &exitErr) {
				res.ExitCode = exitErr.ExitStatus()
				return res, nil
			}
			var missing *ssh.ExitMissingError
			if errors.As(err, &missing) {
				res.ExitCode = -1
				return res, nil
			}
			return res, fmt.Errorf("远程执行失败：%w", err)
		}
		return res, nil
	case <-runCtx.Done():
		_ = sess.Close()
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return runtimeRunResult{}, fmt.Errorf("远程操作超时（%s）", timeout)
		}
		return runtimeRunResult{}, ctx.Err()
	}
}

// execPathGuard 生成对 root 下相对路径每一级的符号链接检查脚本；遇到不存在分量即停止，由后续命令处理缺失路径。
func execPathGuard(root, cleanRel string) string {
	if cleanRel == "" {
		return ""
	}
	parts := strings.Split(cleanRel, "/")
	quoted := make([]string, 0, len(parts))
	cur := root
	for _, p := range parts {
		if p == "" {
			continue
		}
		cur = path.Join(cur, p)
		quoted = append(quoted, shquote.Quote(cur))
	}
	if len(quoted) == 0 {
		return ""
	}
	return "for _bs_p in " + strings.Join(quoted, " ") + "; do\n" +
		"  if [ -L \"$_bs_p\" ]; then echo 'symbolic link path rejected' >&2; exit 13; fi\n" +
		"  if [ ! -e \"$_bs_p\" ]; then break; fi\n" +
		"done\n"
}

func (c *Client) listDirExec(root, rel string) ([]FileEntry, string, bool, error) {
	abs, cleanRel, err := CleanRemotePath(root, rel)
	if err != nil {
		return nil, "", false, err
	}
	nr, err := NormalizeRemoteRoot(root)
	if err != nil {
		return nil, "", false, err
	}
	script := execPathGuard(nr, cleanRel)
	script += "cd -- " + shquote.Quote(abs) + " 2>/dev/null || { echo 'remote directory not found' >&2; exit 2; }\n"
	script += `for _bs_p in * .[!.]* ..?*; do
  [ -e "$_bs_p" ] || [ -L "$_bs_p" ] || continue
  if [ -L "$_bs_p" ]; then
    printf 'L\t%s\n' "$_bs_p"
  elif [ -d "$_bs_p" ]; then
    printf 'D\t%s\n' "$_bs_p"
  elif [ -f "$_bs_p" ]; then
    _bs_sz=$(wc -c < "$_bs_p" | tr -d ' ')
    printf 'F\t%s\t%s\n' "$_bs_p" "$_bs_sz"
  fi
done
`
	res, err := c.runRuntimeScript(context.Background(), script, nil, 1<<20, 30*time.Second)
	if err != nil {
		return nil, "", false, err
	}
	if res.ExitCode == 13 {
		return nil, "", false, errors.New("远程路径包含符号链接，已拒绝访问")
	}
	if res.ExitCode == 2 {
		return nil, "", false, fmt.Errorf("读取远程目录失败：%w", ErrRemoteNotFound)
	}
	if res.ExitCode != 0 {
		return nil, "", false, fmt.Errorf("读取远程目录失败：%s", strings.TrimSpace(res.Stderr))
	}
	if res.Truncated {
		return nil, "", false, errors.New("远程目录条目过多（输出超过 1MB），请展开子目录或改用同步")
	}
	lines := strings.Split(strings.TrimRight(string(res.Stdout), "\n"), "\n")
	out := make([]FileEntry, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		name := fields[1]
		if name == "." || name == ".." || strings.ContainsAny(name, "\r\n") {
			continue
		}
		e := FileEntry{Name: name, Path: path.Join(cleanRel, name)}
		switch fields[0] {
		case "D":
			e.IsDir = true
		case "L":
			e.Symlink = true
		case "F":
			if len(fields) >= 3 {
				e.Size, _ = strconv.ParseInt(fields[2], 10, 64)
			}
		default:
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	truncated := false
	if len(out) > 500 {
		out = out[:500]
		truncated = true
	}
	return out, cleanRel, truncated, nil
}

func (c *Client) readFileExec(root, rel string, maxBytes int64) ([]byte, string, error) {
	if maxBytes <= 0 || maxBytes > MaxReadBytes {
		maxBytes = MaxReadBytes
	}
	abs, cleanRel, err := CleanRemotePath(root, rel)
	if err != nil {
		return nil, "", err
	}
	if cleanRel == "" {
		return nil, "", errors.New("请指定文件路径")
	}
	nr, err := NormalizeRemoteRoot(root)
	if err != nil {
		return nil, "", err
	}
	script := execPathGuard(nr, cleanRel)
	script += "p=" + shquote.Quote(abs) + "\n" +
		"if [ -L \"$p\" ]; then echo 'symbolic link' >&2; exit 13; fi\n" +
		"if [ ! -e \"$p\" ]; then echo 'missing' >&2; exit 2; fi\n" +
		"if [ -d \"$p\" ]; then echo 'directory' >&2; exit 14; fi\n" +
		"if [ ! -f \"$p\" ]; then echo 'not a regular file' >&2; exit 14; fi\n" +
		"_bs_sz=$(wc -c < \"$p\" | tr -d ' ')\n" +
		"if [ \"$_bs_sz\" -gt " + strconv.FormatInt(maxBytes, 10) + " ]; then exit 12; fi\n" +
		"cat -- \"$p\"\n"
	res, err := c.runRuntimeScript(context.Background(), script, nil, maxBytes+1, 30*time.Second)
	if err != nil {
		return nil, "", err
	}
	switch res.ExitCode {
	case 0:
		if res.Truncated || int64(len(res.Stdout)) > maxBytes {
			return nil, "", ErrTooLarge
		}
		return res.Stdout, cleanRel, nil
	case 12:
		return nil, "", ErrTooLarge
	case 13:
		return nil, "", errors.New("远程路径包含符号链接，已拒绝访问")
	case 2:
		return nil, "", fmt.Errorf("远程文件不存在：%w", ErrRemoteNotFound)
	case 14:
		return nil, "", errors.New("目标是目录或非普通文件，不能作为文件读取")
	default:
		return nil, "", fmt.Errorf("读取远程文件失败（退出码 %d）：%s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
}

func (c *Client) writeFileExec(root, rel string, data []byte) (string, error) {
	if len(data) > MaxWriteBytes {
		return "", ErrTooLarge
	}
	abs, cleanRel, err := CleanRemotePath(root, rel)
	if err != nil {
		return "", err
	}
	if cleanRel == "" {
		return "", errors.New("请指定文件路径")
	}
	nr, err := NormalizeRemoteRoot(root)
	if err != nil {
		return "", err
	}
	tmp := abs + ".bs-tmp-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	script := execPathGuard(nr, cleanRel)
	script += "set -e\n" +
		"tmp=" + shquote.Quote(tmp) + "\n" +
		"trap 'rm -f -- \"$tmp\"' EXIT HUP INT TERM\n" +
		"mkdir -p -- " + shquote.Quote(path.Dir(abs)) + "\n" +
		"cat > \"$tmp\"\n" +
		"mv -f -- \"$tmp\" " + shquote.Quote(abs) + "\n"
	res, err := c.runRuntimeScript(context.Background(), script, strings.NewReader(string(data)), 64<<10, 30*time.Second)
	if err != nil {
		return "", err
	}
	if res.ExitCode == 13 {
		return "", errors.New("远程路径包含符号链接，已拒绝访问")
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("写入远程文件失败（退出码 %d）：%s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	return cleanRel, nil
}

func (c *Client) walkRemoteExec(root string) ([]remoteFile, error) {
	nr, err := NormalizeRemoteRoot(root)
	if err != nil {
		return nil, err
	}
	script := "cd -- " + shquote.Quote(nr) + " 2>/dev/null || { echo 'remote root not found' >&2; exit 2; }\n" +
		"find . \\( -name .git -o -name node_modules -o -name .badseed -o -name .venv -o -name __pycache__ \\) -prune -o -type f -print\n"
	res, err := c.runRuntimeScript(context.Background(), script, nil, 1<<20, 60*time.Second)
	if err != nil {
		return nil, err
	}
	if res.ExitCode == 2 {
		return nil, fmt.Errorf("读取远程目录失败：%w", ErrRemoteNotFound)
	}
	if res.ExitCode != 0 {
		return nil, fmt.Errorf("遍历远程目录失败（退出码 %d）：%s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	if res.Truncated {
		return nil, errors.New("远程文件列表超过 1MB，请缩小远程根目录")
	}
	lines := strings.Split(strings.TrimRight(string(res.Stdout), "\n"), "\n")
	out := make([]remoteFile, 0, len(lines))
	var total int64
	for _, line := range lines {
		rel := strings.TrimPrefix(strings.TrimSpace(line), "./")
		if rel == "" || strings.HasPrefix(rel, "../") || rel == ".." {
			continue
		}
		if len(out) >= maxSyncFiles {
			return nil, fmt.Errorf("远程文件超过 %d 个，已中止同步（请缩小远程根目录）", maxSyncFiles)
		}
		// 逐个文件读取并计算大小与上限；这也顺便校验每一级路径不是符号链接。
		data, _, er := c.readFileExec(nr, rel, maxSyncFileBytes)
		if er != nil {
			if errors.Is(er, ErrTooLarge) {
				return nil, fmt.Errorf("远程文件 %s 超过 8MB，已中止同步", rel)
			}
			if errors.Is(er, ErrRemoteNotFound) {
				continue // 列表与读取之间被删除，跳过
			}
			return nil, fmt.Errorf("读取远程文件 %s 失败：%w", rel, er)
		}
		total += int64(len(data))
		if total > maxSyncTotalBytes {
			return nil, errors.New("远程目录总大小超过 64MB，已中止同步（请缩小远程根目录）")
		}
		out = append(out, remoteFile{Rel: rel, Size: int64(len(data)), ModTime: 0})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out, nil
}
