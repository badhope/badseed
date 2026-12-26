package remote

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	MaxReadBytes   = 1 << 20 // 单文件读取上限 1MB
	MaxWriteBytes  = 2 << 20 // 单文件写入上限 2MB
	MaxExecOutput  = 1 << 20 // 单次远程命令输出上限 1MB
	MaxExecTimeout = 60 * time.Second
)

var (
	ErrHostKeyMismatch = errors.New("主机指纹与已保存的不一致，连接已中止")
	ErrHostKeyUnknown  = errors.New("尚未确认主机指纹")
	ErrPathOutsideRoot = errors.New("路径超出远程根目录")
	ErrTooLarge        = errors.New("文件超过大小限制")
)

// ConnSpec 是建立 SSH 连接需要的非敏感元信息。
type ConnSpec struct {
	Protocol      string // ssh（默认）| local
	Host          string
	Port          int
	Username      string
	AuthType      string // password | key
	HostKey       string // SHA256:... 指纹
	HostKeyType   string
	Runtime       string // host | docker | wsl；空等价 host
	RuntimeTarget string // Docker 容器名或 WSL 发行版名
	LocalEndpoint string // 本机 Docker Engine API：unix:///... 或 tcp://127.0.0.1:2375
}

// NormalizeRemoteRoot 规范化远程根目录：必须是绝对 POSIX 路径，不允许控制字符。
func NormalizeRemoteRoot(root string) (string, error) {
	root = strings.TrimSpace(strings.ReplaceAll(root, "\\", "/"))
	if root == "" {
		return "", errors.New("请输入远程根目录（绝对路径，例如 /home/user/app）")
	}
	if strings.ContainsAny(root, "\x00\r\n") {
		return "", errors.New("远程根目录包含非法字符")
	}
	if !strings.HasPrefix(root, "/") {
		return "", errors.New("远程根目录必须是绝对路径（以 / 开头）")
	}
	root = path.Clean(root)
	if root == "." {
		root = "/"
	}
	return root, nil
}

// ValidateHostPort 做基础主机/端口校验，并阻断常见云元数据地址，避免把凭据发往元数据服务。
func ValidateHostPort(host string, port int) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return errors.New("主机地址不能为空")
	}
	if len(host) > 253 || strings.ContainsAny(host, " \t\r\n\x00") || strings.Contains(host, "://") || strings.Contains(host, "/") {
		return errors.New("主机地址格式不正确（只填 IP 或域名，不要带协议和路径）")
	}
	if port < 1 || port > 65535 {
		return errors.New("端口必须在 1-65535 之间")
	}
	h := strings.ToLower(strings.Trim(host, "[]"))
	for _, blocked := range []string{"169.254.169.254", "metadata.google.internal", "metadata", "100.100.100.200", "fd00:ec2::254"} {
		if h == blocked {
			return errors.New("为了安全，不允许连接云元数据地址")
		}
	}
	return nil
}

func hostPort(host string, port int) string {
	return net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(port))
}

// ProbeHostKey 在不发送任何凭据的前提下读取远端 SSH 主机指纹，供用户核对后固定。
func ProbeHostKey(ctx context.Context, host string, port int, timeout time.Duration) (fingerprint, keyType string, err error) {
	if err := ValidateHostPort(host, port); err != nil {
		return "", "", err
	}
	if timeout <= 0 || timeout > 15*time.Second {
		timeout = 8 * time.Second
	}
	addr := hostPort(host, port)
	d := net.Dialer{Timeout: timeout}
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", "", fmt.Errorf("无法连接 %s：%w", addr, err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(timeout))
	var captured ssh.PublicKey
	cfg := &ssh.ClientConfig{
		User: "badseed-probe",
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			captured = key
			return nil
		},
		Timeout: timeout,
	}
	// NewClientConn 会完成密钥交换并调用 HostKeyCallback，随后因没有认证方式而失败；这正是探测阶段所期望的。
	conn, chans, reqs, next := ssh.NewClientConn(raw, addr, cfg)
	if captured == nil {
		if next != nil {
			return "", "", fmt.Errorf("SSH 握手失败：%w", next)
		}
		return "", "", errors.New("SSH 握手失败：未获取到主机公钥")
	}
	if conn != nil {
		go ssh.DiscardRequests(reqs)
		go func() {
			for ch := range chans {
				_ = ch.Reject(ssh.Prohibited, "probe only")
			}
		}()
		_ = conn.Close()
	}
	return ssh.FingerprintSHA256(captured), captured.Type(), nil
}

// DialOptions 控制连接超时与重试。
type DialOptions struct {
	Timeout time.Duration
}

// Client 是一条已认证的 SSH/SFTP 连接，调用方负责 Close。
type Client struct {
	ssh            *ssh.Client
	sftp           *sftp.Client
	runtime        string // host | docker | wsl
	runtimeTarget  string
	local          bool
	dockerEndpoint string
	dockerAPIV     string
	closeMu        sync.Mutex
	closed         bool
}

func (c *Client) SSH() *ssh.Client { return c.ssh }

func Dial(ctx context.Context, spec ConnSpec, secret, passphrase string, opt DialOptions) (*Client, error) {
	if strings.EqualFold(strings.TrimSpace(spec.Protocol), "local") {
		return dialLocal(ctx, spec, opt)
	}
	if err := ValidateHostPort(spec.Host, spec.Port); err != nil {
		return nil, err
	}
	if strings.TrimSpace(spec.Username) == "" {
		return nil, errors.New("用户名不能为空")
	}
	rt := strings.ToLower(strings.TrimSpace(spec.Runtime))
	if rt == "" {
		rt = "host"
	}
	if rt != "host" && rt != "docker" && rt != "wsl" {
		return nil, errors.New("不支持的远程运行环境（只支持 host / docker / wsl）")
	}
	target := strings.TrimSpace(spec.RuntimeTarget)
	if rt == "docker" || rt == "wsl" {
		if target == "" {
			return nil, errors.New("请填写容器名（Docker）或发行版名（WSL）")
		}
		if len(target) > 128 || strings.ContainsAny(target, "\x00\r\n") {
			return nil, errors.New("运行环境目标名称不合法")
		}
	}
	if strings.TrimSpace(spec.HostKey) == "" {
		return nil, ErrHostKeyUnknown
	}
	if strings.TrimSpace(secret) == "" {
		if spec.AuthType == "key" {
			return nil, errors.New("请填写 SSH 私钥")
		}
		return nil, errors.New("请填写 SSH 密码")
	}
	timeout := opt.Timeout
	if timeout <= 0 || timeout > 20*time.Second {
		timeout = 10 * time.Second
	}
	addr := hostPort(spec.Host, spec.Port)
	d := net.Dialer{Timeout: timeout}
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("无法连接 %s：%w", addr, err)
	}
	_ = raw.SetDeadline(time.Now().Add(timeout))

	var hostKeyErr error
	expectedFP := strings.TrimSpace(spec.HostKey)
	cfg := &ssh.ClientConfig{
		User: strings.TrimSpace(spec.Username),
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			got := ssh.FingerprintSHA256(key)
			if subtle.ConstantTimeCompare([]byte(got), []byte(expectedFP)) != 1 {
				hostKeyErr = ErrHostKeyMismatch
				return fmt.Errorf("%w（收到 %s）", ErrHostKeyMismatch, got)
			}
			if spec.HostKeyType != "" && key.Type() != spec.HostKeyType {
				hostKeyErr = ErrHostKeyMismatch
				return fmt.Errorf("%w（类型 %s 与保存的 %s 不一致）", ErrHostKeyMismatch, key.Type(), spec.HostKeyType)
			}
			return nil
		},
		Timeout: timeout,
	}
	if spec.AuthType == "key" {
		var signer ssh.Signer
		if strings.TrimSpace(passphrase) != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(secret), []byte(passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(secret))
		}
		if err != nil {
			_ = raw.Close()
			if strings.Contains(strings.ToLower(err.Error()), "passphrase") {
				return nil, errors.New("私钥受口令保护，请填写私钥口令")
			}
			return nil, fmt.Errorf("无法解析 SSH 私钥：%w", err)
		}
		cfg.Auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	} else {
		cfg.Auth = []ssh.AuthMethod{ssh.Password(secret)}
	}
	conn, chans, reqs, err := ssh.NewClientConn(raw, addr, cfg)
	if err != nil {
		_ = raw.Close()
		if hostKeyErr != nil {
			return nil, hostKeyErr
		}
		return nil, fmt.Errorf("SSH 认证或握手失败：%w", err)
	}
	_ = raw.SetDeadline(time.Time{})
	client := ssh.NewClient(conn, chans, reqs)
	return &Client{ssh: client, runtime: rt, runtimeTarget: target}, nil
}

func (c *Client) Close() error {
	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	if c.local {
		return nil
	}
	if c.sftp != nil {
		_ = c.sftp.Close()
	}
	if c.ssh != nil {
		return c.ssh.Close()
	}
	return nil
}

func (c *Client) SFTP() (*sftp.Client, error) {
	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	if c.closed {
		return nil, errors.New("连接已关闭")
	}
	if c.local {
		return nil, errors.New("本机 Docker / WSL 连接使用执行模式，不支持 SFTP")
	}
	if c.sftp != nil {
		return c.sftp, nil
	}
	sc, err := sftp.NewClient(c.ssh, sftp.MaxPacket(1<<15))
	if err != nil {
		return nil, fmt.Errorf("打开 SFTP 会话失败：%w", err)
	}
	c.sftp = sc
	return sc, nil
}

// CleanRemotePath 把相对路径限定到 root 内，禁止 .. 或控制字符穿越。
func CleanRemotePath(root, rel string) (abs, cleanRel string, err error) {
	nr, err := NormalizeRemoteRoot(root)
	if err != nil {
		return "", "", err
	}
	rel = strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	if strings.ContainsAny(rel, "\x00\r\n") {
		return "", "", ErrPathOutsideRoot
	}
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return nr, "", nil
	}
	cleaned := path.Clean(rel)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", "", ErrPathOutsideRoot
	}
	if cleaned == "." {
		cleaned = ""
	}
	abs = path.Join(nr, cleaned)
	if nr != "/" && abs != nr && !strings.HasPrefix(abs, nr+"/") {
		return "", "", ErrPathOutsideRoot
	}
	return abs, cleaned, nil
}

// ensureNoSymlinkComponents 检查 root 下的相对路径每一级都不是符号链接，防止经由符号链接逃出远程根目录。
// allowMissing=true 用于写入新文件：遇到尚不存在的路径分量即可停止。
func ensureNoSymlinkComponents(sc *sftp.Client, root, cleanRel string, allowMissing bool) error {
	if cleanRel == "" {
		return nil
	}
	parts := strings.Split(cleanRel, "/")
	cur := root
	for i, part := range parts {
		cur = path.Join(cur, part)
		info, err := sc.Lstat(cur)
		if err != nil {
			if allowMissing && (errors.Is(err, os.ErrNotExist) || strings.Contains(strings.ToLower(err.Error()), "no such file")) {
				return nil
			}
			return fmt.Errorf("远程路径不存在：%w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("远程路径包含符号链接，已拒绝访问")
		}
		if i < len(parts)-1 && !info.IsDir() {
			return errors.New("远程路径的上级不是目录")
		}
	}
	return nil
}

type FileEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"` // 相对根目录
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size,omitempty"`
	ModTime int64  `json:"mod_time,omitempty"`
	Symlink bool   `json:"symlink,omitempty"`
}

// ListDir 列出 root 下 rel 目录；不跟随符号链接。
func (c *Client) ListDir(root, rel string) ([]FileEntry, string, bool, error) {
	if c.execRuntimeFiles() {
		return c.listDirExec(root, rel)
	}
	abs, cleanRel, err := CleanRemotePath(root, rel)
	if err != nil {
		return nil, "", false, err
	}
	sc, err := c.SFTP()
	if err != nil {
		return nil, "", false, err
	}
	rootAbs, err := NormalizeRemoteRoot(root)
	if err != nil {
		return nil, "", false, err
	}
	if err := ensureNoSymlinkComponents(sc, rootAbs, cleanRel, false); err != nil {
		return nil, "", false, err
	}
	infos, err := sc.ReadDir(abs)
	if err != nil {
		return nil, "", false, fmt.Errorf("读取远程目录失败：%w", err)
	}
	out := make([]FileEntry, 0, len(infos))
	truncated := false
	for _, info := range infos {
		name := info.Name()
		if name == "." || name == ".." {
			continue
		}
		if len(out) >= 500 {
			truncated = true
			break
		}
		p := path.Join(cleanRel, name)
		out = append(out, FileEntry{
			Name:    name,
			Path:    p,
			IsDir:   info.IsDir(),
			Size:    info.Size(),
			ModTime: info.ModTime().Unix(),
			Symlink: info.Mode()&os.ModeSymlink != 0,
		})
	}
	return out, cleanRel, truncated, nil
}

type LimitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	Truncated bool
}

func (b *LimitedBuffer) Write(p []byte) (int, error) {
	remain := b.limit - b.buf.Len()
	if remain <= 0 {
		b.Truncated = true
		return len(p), nil
	}
	if len(p) > remain {
		_, _ = b.buf.Write(p[:remain])
		b.Truncated = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *LimitedBuffer) Bytes() []byte  { return b.buf.Bytes() }
func (b *LimitedBuffer) String() string { return b.buf.String() }

// ReadFile 读取远程文本/二进制内容；大小超过 maxBytes 返回 ErrTooLarge，拒绝符号链接。
func (c *Client) ReadFile(root, rel string, maxBytes int64) ([]byte, string, error) {
	if c.execRuntimeFiles() {
		return c.readFileExec(root, rel, maxBytes)
	}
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
	sc, err := c.SFTP()
	if err != nil {
		return nil, "", err
	}
	rootAbs, err := NormalizeRemoteRoot(root)
	if err != nil {
		return nil, "", err
	}
	if err := ensureNoSymlinkComponents(sc, rootAbs, cleanRel, false); err != nil {
		return nil, "", err
	}
	info, err := sc.Lstat(abs)
	if err != nil {
		return nil, "", fmt.Errorf("远程文件不存在：%w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, "", errors.New("不接受符号链接")
	}
	if info.IsDir() {
		return nil, "", errors.New("目标是目录，不能作为文件读取")
	}
	if info.Size() > maxBytes {
		return nil, "", ErrTooLarge
	}
	f, err := sc.Open(abs)
	if err != nil {
		return nil, "", fmt.Errorf("打开远程文件失败：%w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("读取远程文件失败：%w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, "", ErrTooLarge
	}
	return data, cleanRel, nil
}

// WriteFile 原子写入远程文件（先写临时文件再 rename），自动创建父目录。
func (c *Client) WriteFile(root, rel string, data []byte) (string, error) {
	if c.execRuntimeFiles() {
		return c.writeFileExec(root, rel, data)
	}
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
	sc, err := c.SFTP()
	if err != nil {
		return "", err
	}
	rootAbs, err := NormalizeRemoteRoot(root)
	if err != nil {
		return "", err
	}
	if err := ensureNoSymlinkComponents(sc, rootAbs, cleanRel, true); err != nil {
		return "", err
	}
	if err := sc.MkdirAll(path.Dir(abs)); err != nil {
		return "", fmt.Errorf("创建远程目录失败：%w", err)
	}
	tmp := abs + ".bs-tmp-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	f, err := sc.Create(tmp)
	if err != nil {
		return "", fmt.Errorf("创建远程临时文件失败：%w", err)
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = sc.Remove(tmp)
		if werr != nil {
			return "", fmt.Errorf("写入远程文件失败：%w", werr)
		}
		return "", fmt.Errorf("关闭远程文件失败：%w", cerr)
	}
	// 有些 SFTP 服务（OpenSSH 的 posix-rename 扩展）才能覆盖已有文件；先尝试 PosixRename，再退回 Remove+Rename。
	if err := sc.PosixRename(tmp, abs); err != nil {
		_ = sc.Remove(abs)
		if err := sc.Rename(tmp, abs); err != nil {
			_ = sc.Remove(tmp)
			return "", fmt.Errorf("保存远程文件失败：%w", err)
		}
	}
	return cleanRel, nil
}

type ExecResult struct {
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exit_code"`
	TimedOut   bool   `json:"timed_out,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Exec 在远程根目录执行一次非交互命令，限制超时与输出大小；非零退出码作为正常结果返回。
func (c *Client) Exec(ctx context.Context, root, command string, timeout time.Duration) (ExecResult, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return ExecResult{}, errors.New("命令不能为空")
	}
	nr, err := NormalizeRemoteRoot(root)
	if err != nil {
		return ExecResult{}, err
	}
	if timeout <= 0 || timeout > MaxExecTimeout {
		timeout = 30 * time.Second
	}
	start := time.Now()
	if c.local {
		script := "cd -- " + shellQuote(nr) + " && " + command
		res, lerr := c.runRuntimeScript(ctx, script, nil, MaxExecOutput, timeout)
		if lerr != nil {
			if errors.Is(lerr, context.DeadlineExceeded) {
				return ExecResult{TimedOut: true, ExitCode: -1, DurationMS: time.Since(start).Milliseconds()}, nil
			}
			return ExecResult{}, lerr
		}
		return ExecResult{Stdout: string(res.Stdout), Stderr: res.Stderr, ExitCode: res.ExitCode, Truncated: res.Truncated, DurationMS: time.Since(start).Milliseconds()}, nil
	}
	sess, err := c.ssh.NewSession()
	if err != nil {
		return ExecResult{}, fmt.Errorf("创建远程命令会话失败：%w", err)
	}
	defer sess.Close()
	stdout := &LimitedBuffer{limit: MaxExecOutput}
	stderr := &LimitedBuffer{limit: MaxExecOutput}
	sess.Stdout = stdout
	sess.Stderr = stderr
	full := c.wrapRuntimeShell(nr, command, false)

	done := make(chan error, 1)
	go func() { done <- sess.Run(full) }()
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res := ExecResult{}
	select {
	case err := <-done:
		res.DurationMS = time.Since(start).Milliseconds()
		res.Stdout, res.Stderr = stdout.String(), stderr.String()
		res.Truncated = stdout.Truncated || stderr.Truncated
		if err != nil {
			var exitErr *ssh.ExitError
			if errors.As(err, &exitErr) {
				res.ExitCode = exitErr.ExitStatus()
				return res, nil
			}
			var missing *ssh.ExitMissingError
			if errors.As(err, &missing) && ctx.Err() != nil {
				res.TimedOut = true
				return res, nil
			}
			return res, fmt.Errorf("远程命令执行失败：%w", err)
		}
		return res, nil
	case <-runCtx.Done():
		_ = sess.Close()
		res.DurationMS = time.Since(start).Milliseconds()
		res.Stdout, res.Stderr = stdout.String(), stderr.String()
		res.Truncated = stdout.Truncated || stderr.Truncated
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			res.TimedOut = true
			res.ExitCode = -1
			return res, nil
		}
		return res, ctx.Err()
	}
}

func clampRemotePTYSize(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 30
	}
	if cols < 20 {
		cols = 20
	}
	if cols > 300 {
		cols = 300
	}
	if rows < 5 {
		rows = 5
	}
	if rows > 120 {
		rows = 120
	}
	return cols, rows
}

// PTYSession 是一条远程交互式终端会话；调用方读取输出、写入按键并按需调整窗口大小。
type PTYSession struct {
	stdin      io.WriteCloser
	stdout     io.Reader
	resizeFn   func(cols, rows int) error
	waitFn     func() error
	exitCodeFn func(err error) int
	closeFn    func() error
	closeOnce  sync.Once
	closeErr   error
}

func ptyInnerCommand(command string) string {
	inner := strings.TrimSpace(command)
	if inner == "" {
		inner = "if [ -x /bin/bash ]; then exec /bin/bash -l; else exec /bin/sh -l; fi"
	}
	return inner
}

func (c *Client) ptyCommand(root, command string) string {
	return c.wrapRuntimeShell(root, ptyInnerCommand(command), true)
}

// StartPTY 在远程根目录启动一个带 PTY 的交互式 shell（或指定命令）。
func (c *Client) StartPTY(root, command string, cols, rows int) (*PTYSession, error) {
	nr, err := NormalizeRemoteRoot(root)
	if err != nil {
		return nil, err
	}
	cols, rows = clampRemotePTYSize(cols, rows)
	if c.local {
		if c.runtime == "docker" {
			return c.startDockerPTY(nr, command, cols, rows)
		}
		if c.runtime == "wsl" {
			return c.startLocalWSLPTY(nr, command, cols, rows)
		}
		return nil, errors.New("本机协议只支持 Docker 容器或 WSL 运行环境")
	}
	sess, err := c.ssh.NewSession()
	if err != nil {
		return nil, fmt.Errorf("创建远程终端会话失败：%w", err)
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("申请远程 PTY 失败：%w", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return nil, err
	}
	if err := sess.Start(c.ptyCommand(nr, command)); err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("启动远程终端失败：%w", err)
	}
	return &PTYSession{
		stdin: stdin, stdout: stdout,
		resizeFn: func(cols, rows int) error { return sess.WindowChange(rows, cols) },
		waitFn:   func() error { return sess.Wait() },
		exitCodeFn: func(err error) int {
			return sshPTYExitCode(err)
		},
		closeFn: func() error {
			var cerr error
			if stdin != nil {
				_ = stdin.Close()
			}
			if sess != nil {
				cerr = sess.Close()
			}
			if c != nil {
				_ = c.Close()
			}
			return cerr
		},
	}, nil
}

func sshPTYExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitStatus()
	}
	var missing *ssh.ExitMissingError
	if errors.As(err, &missing) {
		return -1
	}
	return -1
}

func (p *PTYSession) Read(b []byte) (int, error)  { return p.stdout.Read(b) }
func (p *PTYSession) Write(b []byte) (int, error) { return p.stdin.Write(b) }

func (p *PTYSession) Resize(cols, rows int) error {
	cols, rows = clampRemotePTYSize(cols, rows)
	if p.resizeFn != nil {
		return p.resizeFn(cols, rows)
	}
	return nil
}

func (p *PTYSession) Wait() error {
	if p.waitFn != nil {
		return p.waitFn()
	}
	return nil
}

// ExitCode 从 Wait 返回的错误中提取远程命令退出码。
func (p *PTYSession) ExitCode(err error) int {
	if p.exitCodeFn != nil {
		return p.exitCodeFn(err)
	}
	return sshPTYExitCode(err)
}

// Close 关闭终端会话及其独占连接。
func (p *PTYSession) Close() error {
	p.closeOnce.Do(func() {
		if p.closeFn != nil {
			p.closeErr = p.closeFn()
		}
	})
	return p.closeErr
}
