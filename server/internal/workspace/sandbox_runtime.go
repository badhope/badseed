package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/creack/pty"
)

const maxCommandTimeout = time.Hour

// SandboxProxyStatusView 是白名单代理运行状态（给设置页与健康检查展示）。
type SandboxProxyStatusView struct {
	Available bool   `json:"available"`
	Socat     bool   `json:"socat"`
	Reason    string `json:"reason,omitempty"`
}

// SandboxStatus 汇总沙箱网络/资源治理的底层能力状态。
type SandboxStatus struct {
	Sandbox     bool                   `json:"sandbox"`
	Strict      bool                   `json:"strict"`
	SandboxMode string                 `json:"sandbox_mode"`
	Cgroup      ResourceStatus         `json:"cgroup"`
	Proxy       SandboxProxyStatusView `json:"proxy"`
}

// SandboxStatusSnapshot 返回当前主机沙箱能力快照。
func SandboxStatusSnapshot() SandboxStatus {
	ok, _, reason := SandboxProxyStatus()
	_, socatErr := exec.LookPath("socat")
	proxy := SandboxProxyStatusView{Available: ok, Socat: socatErr == nil}
	if !ok {
		proxy.Reason = reason
	} else if socatErr != nil {
		proxy.Reason = "缺少 socat，白名单模式暂不可用（部署脚本会自动安装）"
	}
	return SandboxStatus{
		Sandbox:     SandboxAvailable(),
		Strict:      SandboxStrict(),
		SandboxMode: SandboxMode(),
		Cgroup:      CgroupStatus(),
		Proxy:       proxy,
	}
}

type sandboxRun struct {
	cmd       *exec.Cmd
	policy    SandboxPolicy
	network   string
	cg        *Cgroup
	sandboxed bool
}

func getDefaultSandboxProxy() (*sandboxProxy, error) {
	defaultSandboxProxy.mu.Lock()
	defer defaultSandboxProxy.mu.Unlock()
	if defaultSandboxProxy.ins != nil {
		return defaultSandboxProxy.ins, nil
	}
	if defaultSandboxProxy.err != nil {
		return nil, defaultSandboxProxy.err
	}
	return nil, errors.New("白名单代理未启动")
}

func prepareSandboxRun(ctx context.Context, root, name string, argv, extraEnv []string, newSession bool, withResources bool) (*sandboxRun, error) {
	policy, err := EffectiveSandboxPolicy(ctx, root)
	if err != nil {
		return nil, fmt.Errorf("读取工作区沙箱策略失败：%w", err)
	}
	return prepareSandboxRunWithPolicy(ctx, root, name, argv, extraEnv, newSession, withResources, policy)
}

func prepareSandboxRunWithPolicy(ctx context.Context, root, name string, argv, extraEnv []string, newSession bool, withResources bool, policy SandboxPolicy) (*sandboxRun, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rootAbs, err := filepath.Abs(root)
	if err == nil {
		root = rootAbs
	}
	forceOff := strings.EqualFold(strings.TrimSpace(os.Getenv("BS_SANDBOX")), "off")
	available := SandboxAvailable()
	if SandboxStrict() && (forceOff || !available) {
		return nil, errors.New("命令沙箱不可用（缺少可用的 bubblewrap），严格模式已拒绝执行")
	}
	if policy.Network != SandboxNetworkAllow && !available {
		return nil, errors.New("断网/白名单模式需要可用的 bubblewrap 沙箱；当前主机未启用，已拒绝执行以避免绕过网络限制")
	}

	envExtra := append([]string{}, extraEnv...)
	envExtra = append(envExtra, "BADSEED_SANDBOX_NETWORK="+policy.Network)
	proxySock := ""
	if policy.Network == SandboxNetworkProxy {
		if _, err := sandboxSocatPath(); err != nil {
			return nil, err
		}
		p, err := getDefaultSandboxProxy()
		if err != nil {
			return nil, fmt.Errorf("白名单代理不可用：%w", err)
		}
		tok, err := p.tokenFor(root)
		if err != nil {
			return nil, fmt.Errorf("生成白名单令牌失败：%w", err)
		}
		// 绑定代理 socket 所在目录（仅含 proxy.sock，权限 0700）；bind-mount 单个 Unix socket 文件并不可靠。
		proxySock = filepath.Dir(p.sockPath)
		proxyURL := fmt.Sprintf("http://%s:%s@127.0.0.1:%d", sandboxProxyAuthUsername, tok, sandboxProxyPort)
		noProxy := "localhost,127.0.0.1,::1,0.0.0.0"
		envExtra = append(envExtra,
			"HTTP_PROXY="+proxyURL, "HTTPS_PROXY="+proxyURL, "ALL_PROXY="+proxyURL,
			"http_proxy="+proxyURL, "https_proxy="+proxyURL, "all_proxy="+proxyURL,
			"NO_PROXY="+noProxy, "no_proxy="+noProxy,
		)
	}

	var cg *Cgroup
	if withResources && policy.HasResourceLimits() {
		cg, err = createCgroup(policy)
		if err != nil {
			return nil, err
		}
	}

	env := minimalExecEnv(root, envExtra)
	if available {
		args := sandboxBwrapArgsFor(root, env, newSession, policy.Network, proxySock, sandboxProxyDirDest)
		if policy.Network == SandboxNetworkProxy {
			// 通过位置参数执行原始 argv，不把用户命令拼进 shell 字符串。
			args = append(args, "/bin/bash", "-c", proxyRelayScript, "badseed-proxy", name)
			args = append(args, argv...)
		} else {
			args = append(args, name)
			args = append(args, argv...)
		}
		cmd := exec.CommandContext(ctx, "bwrap", args...)
		cmd.Dir = root
		// bwrap 本身也不需要服务端密钥环境；真正进入沙箱的子进程环境只来自 --setenv。
		cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8"}
		return &sandboxRun{cmd: cmd, policy: policy, network: policy.Network, cg: cg, sandboxed: true}, nil
	}
	cmd := exec.CommandContext(ctx, name, argv...)
	cmd.Dir = root
	cmd.Env = env
	return &sandboxRun{cmd: cmd, policy: policy, network: policy.Network, cg: cg, sandboxed: false}, nil
}

func (r *sandboxRun) Start() error {
	if r == nil || r.cmd == nil {
		return errors.New("命令未初始化")
	}
	if r.cg == nil {
		return r.cmd.Start()
	}
	return r.cg.StartCommand(r.cmd)
}

func (r *sandboxRun) StartPTY(cols, rows int) (*os.File, error) {
	if r == nil || r.cmd == nil {
		return nil, errors.New("命令未初始化")
	}
	ws := &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}
	if r.cg == nil {
		return pty.StartWithSize(r.cmd, ws)
	}
	return r.cg.StartPTY(r.cmd, ws)
}

func (r *sandboxRun) Kill() {
	if r != nil && r.cg != nil {
		r.cg.Kill()
	}
}

func (r *sandboxRun) Finish() ResourceReport {
	if r == nil {
		return ResourceReport{}
	}
	return r.cg.Finish(r.policy)
}

// effectiveCommandTimeout 按工作区策略收紧单命令时长；策略上限只能缩短不能放宽入口超时。
func effectiveCommandTimeout(requested time.Duration, policy SandboxPolicy) time.Duration {
	timeout := requested
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if timeout > maxCommandTimeout {
		timeout = maxCommandTimeout
	}
	if policy.CommandTimeoutSec > 0 {
		capTimeout := time.Duration(policy.CommandTimeoutSec) * time.Second
		if timeout > capTimeout {
			timeout = capTimeout
		}
	}
	if timeout < time.Second {
		timeout = time.Second
	}
	return timeout
}

// ExecArgs 在完整沙箱（文件系统 + 网络策略 + 资源 cgroup + 磁盘配额监控）中执行 argv 命令。
func ExecArgs(ctx context.Context, root, name string, argv []string, timeout time.Duration, extraEnv []string) ExecResult {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(name) == "" {
		return ExecResult{ExitCode: 2, Output: "命令为空"}
	}
	if err := EnsureRoot(root); err != nil {
		return ExecResult{ExitCode: 1, Output: err.Error()}
	}
	policy, err := EffectiveSandboxPolicy(ctx, root)
	if err != nil {
		return ExecResult{ExitCode: 1, Output: "读取工作区沙箱策略失败：" + err.Error()}
	}
	timeout = effectiveCommandTimeout(timeout, policy)
	startUsed := int64(0)
	if policy.DiskQuotaMB > 0 {
		startUsed, _ = WorkspaceUsageBytes(root)
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	run, err := prepareSandboxRunWithPolicy(cctx, root, name, argv, extraEnv, true, true, policy)
	if err != nil {
		return ExecResult{ExitCode: 126, Output: err.Error()}
	}
	cmd := run.cmd
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	var buf limitedBuffer
	buf.limit = 24 << 10
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := run.Start(); err != nil {
		run.Kill()
		return ExecResult{ExitCode: 1, Output: err.Error()}
	}
	var quotaKilled atomic.Bool
	stopDisk := func() {}
	if policy.DiskQuotaMB > 0 {
		limit := int64(policy.DiskQuotaMB) << 20
		threshold := limit
		if startUsed > threshold {
			threshold = startUsed
		}
		stopDisk = startDiskMonitor(cctx, root, policy, threshold, func(used, lim int64) {
			quotaKilled.Store(true)
			if cmd.Process != nil {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			run.Kill()
		})
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	timedOut := false
	select {
	case waitErr = <-done:
	case <-cctx.Done():
		timedOut = cctx.Err() == context.DeadlineExceeded
		run.Kill()
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		waitErr = <-done
	}
	stopDisk()
	report := run.Finish()
	if report.Reason != "" {
		buf.Write([]byte("\n[资源限制] " + report.Reason))
	}
	quotaExceeded := quotaKilled.Load()
	if policy.DiskQuotaMB > 0 {
		used, limit := int64(0), int64(policy.DiskQuotaMB)<<20
		if u, err := WorkspaceUsageBytes(root); err == nil {
			used = u
		}
		if used > limit && used > startUsed {
			quotaExceeded = true
			buf.Write([]byte("\n[磁盘配额] " + DiskQuotaExceededMessage(used, limit)))
		}
	}
	res := ExecResult{Output: buf.String(), TimedOut: timedOut}
	if cmd.ProcessState != nil {
		res.ExitCode = NormalizedExitCode(cmd.ProcessState)
	} else if waitErr != nil {
		res.ExitCode = 1
	}
	if (report.Reason != "" || quotaExceeded) && res.ExitCode == 0 {
		res.ExitCode = 137
	}
	if timedOut {
		res.Output += fmt.Sprintf("\n[命令超时，已终止（%s）]", timeout)
	}
	if len(res.Output) > 16<<10 {
		res.Output = ClipHeadTailUTF8(res.Output, 16<<10)
	}
	return res
}
