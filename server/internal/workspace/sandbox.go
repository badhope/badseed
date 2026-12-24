package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

var sandboxProbe struct {
	once sync.Once
	ok   bool
}

// sandboxProbeArgs 返回一组最小的 bwrap 参数，用于探测当前容器/主机是否真的允许 user namespace 沙箱。
// SandboxNetworkIsolated 报告是否通过 BS_SANDBOX_NET=isolated 开启了断网严格模式（默认保留网络供 npm/pip 安装依赖）。
func SandboxNetworkIsolated() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("BS_SANDBOX_NET")), "isolated")
}

// SandboxStrict 报告是否开启严格模式：bwrap 不可用时拒绝执行任何子进程命令，
// 而不是静默降级为无文件系统隔离的普通进程。生产环境由 systemd drop-in 开启。
func SandboxStrict() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("BS_SANDBOX_STRICT"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func sandboxProbeArgs() []string {
	args := []string{"--die-with-parent", "--unshare-ipc", "--unshare-uts", "--new-session", "--clearenv", "--tmpfs", "/"}
	if SandboxNetworkIsolated() {
		args = append(args, "--unshare-net")
	}
	args = append(args, sandboxSystemBinds()...)
	args = append(args, "--dev-bind", "/dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp", "--chdir", "/tmp", "--remount-ro", "/", "/bin/true")
	return args
}

// sandboxSystemBinds 只读挂载运行命令所必需的系统目录与 /etc 最小文件，宿主机其它目录（/opt、/root、其他用户数据）完全不可见。
func sandboxSystemBinds() []string {
	args := []string{}
	for _, d := range []string{"/usr", "/bin", "/sbin", "/lib", "/lib64"} {
		if _, err := os.Stat(d); err == nil {
			args = append(args, "--ro-bind", d, d)
		}
	}
	for _, p := range []string{
		"/etc/ssl", "/etc/pki", "/etc/ca-certificates",
		"/etc/resolv.conf", "/etc/hosts", "/etc/passwd", "/etc/group", "/etc/nsswitch.conf", "/etc/localtime",
		"/etc/alternatives", "/etc/ld.so.cache", "/etc/ld.so.conf", "/etc/ld.so.conf.d",
	} {
		if _, err := os.Stat(p); err == nil {
			args = append(args, "--ro-bind", p, p)
		}
	}
	return args
}

// SandboxAvailable 报告当前机器是否具备 bubblewrap：有则 bash / 终端 / Git 命令都在只读系统 + 可写工作区的沙箱中执行。
func SandboxAvailable() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("BS_SANDBOX")), "off") {
		return false
	}
	sandboxProbe.once.Do(func() {
		if _, err := exec.LookPath("bwrap"); err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "bwrap", sandboxProbeArgs()...)
		cmd.Stdout, cmd.Stderr = nil, nil
		sandboxProbe.ok = cmd.Run() == nil
	})
	return sandboxProbe.ok
}

func minimalExecEnv(root string, extraEnv []string) []string {
	path := os.Getenv("PATH")
	if path == "" {
		path = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	env := []string{
		"PATH=" + path,
		"HOME=" + root,
		"TMPDIR=/tmp",
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"TERM=dumb",
		"USER=badseed",
		"LOGNAME=badseed",
		"BADSEED_WORKSPACE=" + root,
	}
	return mergeExecEnv(env, extraEnv)
}

// mergeExecEnv 用同名变量覆盖默认值而不是简单追加：Linux 的 getenv 取第一个匹配项，
// 直接 append 会让 TERM=dumb 之类的默认值覆盖调用方传入的覆盖值（PTY 需要 TERM=xterm-256color）。
func mergeExecEnv(base, extra []string) []string {
	out := append([]string{}, base...)
	index := make(map[string]int, len(out))
	for i, kv := range out {
		if j := strings.IndexByte(kv, '='); j > 0 {
			index[kv[:j]] = i
		}
	}
	for _, kv := range extra {
		j := strings.IndexByte(kv, '=')
		if j <= 0 {
			continue
		}
		if i, ok := index[kv[:j]]; ok {
			out[i] = kv
		} else {
			index[kv[:j]] = len(out)
			out = append(out, kv)
		}
	}
	return out
}

// SandboxMode 返回当前命令执行沙箱状态，用于健康检查与运维诊断。
func SandboxMode() string {
	if SandboxAvailable() {
		if SandboxNetworkIsolated() {
			return "bwrap-net-isolated"
		}
		return "bwrap"
	}
	if SandboxStrict() {
		return "blocked-no-bwrap"
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("BS_SANDBOX")), "off") {
		return "disabled-by-env"
	}
	return "degraded-no-bwrap"
}

func sandboxBwrapArgs(root string, env []string, newSession bool) []string {
	network := SandboxNetworkAllow
	if SandboxNetworkIsolated() {
		network = SandboxNetworkOffline
	}
	return sandboxBwrapArgsFor(root, env, newSession, network, "", "")
}

// sandboxBwrapArgsFor 按工作区策略构造 bubblewrap 参数。
// network=offline/proxy 时通过 --unshare-net 建立独立网络命名空间，沙箱内只能访问自身 loopback；
// proxy 模式额外把白名单代理的 Unix socket 绑定进沙箱，再由 socat 转发到 127.0.0.1。
func sandboxBwrapArgsFor(root string, env []string, newSession bool, network, proxySockPath, proxyMountDest string) []string {
	args := []string{"--die-with-parent", "--unshare-ipc", "--unshare-uts"}
	if newSession {
		// 普通命令开新会话，避免子进程通过 TIOCSTI 等方式影响外层终端。
		// PTY 终端需要保留 pty.StartWithSize 设置的 controlling terminal，否则 bash 无法启用作业控制。
		args = append(args, "--new-session")
	}
	args = append(args, "--clearenv", "--tmpfs", "/")
	if network == SandboxNetworkOffline || network == SandboxNetworkProxy {
		args = append(args, "--unshare-net")
	}
	args = append(args, sandboxSystemBinds()...)
	args = append(args,
		"--dev-bind", "/dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--bind", root, root,
	)
	if network == SandboxNetworkProxy && proxySockPath != "" && proxyMountDest != "" {
		args = append(args, "--bind", proxySockPath, proxyMountDest)
	}
	args = append(args, "--chdir", root, "--remount-ro", "/")
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 {
			args = append(args, "--setenv", kv[:i], kv[i+1:])
		}
	}
	return args
}

// SandboxedCommand 以给定 argv 构造受沙箱约束的命令（工作区 bash、LSP/MCP 子进程等共用）。
// 读取工作区策略并应用网络模式/白名单代理；资源 cgroup 限制由 Exec/终端入口按 sandboxRun 启用。
func SandboxedCommand(ctx context.Context, root, name string, argv []string, extraEnv []string) (*exec.Cmd, bool) {
	run, err := prepareSandboxRun(ctx, root, name, argv, extraEnv, true, false)
	if err != nil {
		cmd, _ := blockedMessageCommand(ctx, root, err.Error())
		return cmd, false
	}
	return run.cmd, run.sandboxed
}

// SandboxedPTYCommand 构造交互式 PTY 命令：仍走 bwrap 与最小环境，但保留调用方终端会话。
func SandboxedPTYCommand(ctx context.Context, root, name string, argv []string, extraEnv []string) (*exec.Cmd, bool) {
	run, err := prepareSandboxRun(ctx, root, name, argv, extraEnv, false, false)
	if err != nil {
		cmd, _ := blockedMessageCommand(ctx, root, err.Error())
		return cmd, false
	}
	return run.cmd, run.sandboxed
}

func sandboxedCommand(ctx context.Context, root, name string, argv []string, extraEnv []string, newSession bool) (*exec.Cmd, bool) {
	rootAbs, err := filepath.Abs(root)
	if err == nil {
		root = rootAbs
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("BS_SANDBOX")), "off") && SandboxStrict() {
		return blockedSandboxCommand(ctx, root)
	}
	if !SandboxAvailable() && SandboxStrict() {
		return blockedSandboxCommand(ctx, root)
	}
	env := minimalExecEnv(root, extraEnv)
	if SandboxAvailable() {
		args := sandboxBwrapArgs(root, env, newSession)
		args = append(args, name)
		args = append(args, argv...)
		cmd := exec.CommandContext(ctx, "bwrap", args...)
		cmd.Dir = root
		return cmd, true
	}
	cmd := exec.CommandContext(ctx, name, argv...)
	cmd.Dir = root
	cmd.Env = env
	return cmd, false
}

// blockedSandboxCommand 不执行任何用户命令，只输出固定错误并以 126 退出，供 bash/终端/插件/LSP/MCP 统一识别。
func blockedSandboxCommand(ctx context.Context, root string) (*exec.Cmd, bool) {
	return blockedMessageCommand(ctx, root, "badseed: 命令沙箱不可用（缺少可用的 bubblewrap），严格模式已拒绝执行")
}

func blockedMessageCommand(ctx context.Context, root, msg string) (*exec.Cmd, bool) {
	if strings.TrimSpace(msg) == "" {
		msg = "badseed: 命令沙箱拒绝了本次执行"
	}
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "printf '%s\n' \"$BADSEED_BLOCK_MSG\" >&2; exit 126")
	cmd.Dir = root
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "BADSEED_BLOCK_MSG=" + msg}
	return cmd, false
}

// buildWorkspaceCmd 构造执行命令：优先 bubblewrap（只读绑定系统目录、仅工作区与 /tmp 可写、清空服务端环境变量），
// 没有 bwrap 时降级为普通 bash，但仍然只传最小环境变量，绝不继承服务端密钥。
func buildWorkspaceCmd(ctx context.Context, root, command string, extraEnv []string) (*exec.Cmd, bool) {
	return SandboxedCommand(ctx, root, "/bin/bash", []string{"-c", command}, extraEnv)
}

// NormalizedExitCode 把被信号终止的进程从 Go 默认的 -1 规范为 shell 约定的 128+signal，
// 避免终端/命令面板把 OOM(137)、SIGTERM(143) 显示成 -1。
func NormalizedExitCode(ps *os.ProcessState) int {
	if ps == nil {
		return 1
	}
	if code := ps.ExitCode(); code >= 0 {
		return code
	}
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return 1
}
