package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/creack/pty"

	"badseed.local/internal/shquote"
)

const DefaultDockerEndpoint = "unix:///var/run/docker.sock"

// NormalizeDockerEndpoint 校验并规范化本机 Docker Engine API 地址：仅允许本机 unix socket 或回环 TCP。
func NormalizeDockerEndpoint(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultDockerEndpoint, nil
	}
	if len(raw) > 512 || strings.ContainsAny(raw, "\x00\r\n") {
		return "", errors.New("本机 Docker Engine 地址不合法")
	}
	pu, err := url.Parse(raw)
	if err != nil || pu.Scheme == "" {
		return "", errors.New("本机 Docker Engine 地址需形如 unix:///var/run/docker.sock 或 tcp://127.0.0.1:2375")
	}
	switch strings.ToLower(pu.Scheme) {
	case "unix":
		if pu.Host != "" {
			return "", errors.New("unix:// 地址不能带主机名，例如 unix:///var/run/docker.sock")
		}
		p := path.Clean(pu.Path)
		if !strings.HasPrefix(p, "/") || p == "/" {
			return "", errors.New("unix socket 路径必须是绝对路径，例如 unix:///var/run/docker.sock")
		}
		return "unix://" + p, nil
	case "tcp":
		host := strings.ToLower(strings.Trim(pu.Hostname(), "[]"))
		if host == "" || pu.Port() == "" {
			return "", errors.New("tcp:// 地址需要主机和端口，例如 tcp://127.0.0.1:2375")
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			return "", errors.New("本机 Docker Engine TCP 地址只允许 127.0.0.1 / localhost / ::1")
		}
		port, err := strconv.Atoi(pu.Port())
		if err != nil || port < 1 || port > 65535 {
			return "", errors.New("本机 Docker Engine 端口需要在 1-65535 之间")
		}
		return "tcp://" + net.JoinHostPort(host, strconv.Itoa(port)), nil
	default:
		return "", errors.New("本机 Docker Engine 地址只支持 unix:///... 或 tcp://127.0.0.1:2375")
	}
}

func validateLocalTarget(rt, target string) error {
	if strings.TrimSpace(target) == "" {
		if rt == "docker" {
			return errors.New("请填写 Docker 容器名")
		}
		return errors.New("请填写 WSL 发行版名称")
	}
	if len(target) > 128 || strings.ContainsAny(target, "\x00\r\n\t ") {
		return errors.New("运行环境目标名称不合法")
	}
	return nil
}

// dialLocal 建立本机 Docker Engine API 直连或本机 wsl.exe 传输，不经过 SSH。
// 连接时立即验证 Docker 引擎/容器运行状态或 WSL 发行版可用性，避免保存不可用的连接。
func dialLocal(ctx context.Context, spec ConnSpec, opt DialOptions) (*Client, error) {
	rt := strings.ToLower(strings.TrimSpace(spec.Runtime))
	if rt != "docker" && rt != "wsl" {
		return nil, errors.New("本机连接只支持 Docker 容器或 WSL 运行环境")
	}
	target := strings.TrimSpace(spec.RuntimeTarget)
	if err := validateLocalTarget(rt, target); err != nil {
		return nil, err
	}
	timeout := opt.Timeout
	if timeout <= 0 || timeout > 20*time.Second {
		timeout = 10 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	switch rt {
	case "docker":
		ep, err := NormalizeDockerEndpoint(spec.LocalEndpoint)
		if err != nil {
			return nil, err
		}
		c := &Client{local: true, runtime: "docker", runtimeTarget: target, dockerEndpoint: ep}
		if err := c.dockerVerify(cctx); err != nil {
			return nil, err
		}
		return c, nil
	case "wsl":
		exe, err := localWSLExe()
		if err != nil {
			return nil, err
		}
		cmd := exec.CommandContext(cctx, exe, "-d", target, "--", "true")
		out, err := cmd.CombinedOutput()
		if err != nil {
			if errors.Is(cctx.Err(), context.DeadlineExceeded) {
				return nil, errors.New("本机 WSL 连接超时，请确认发行版已启动")
			}
			msg := strings.TrimSpace(string(out))
			if len([]rune(msg)) > 180 {
				msg = string([]rune(msg)[:180]) + "…"
			}
			if msg == "" {
				msg = err.Error()
			}
			return nil, fmt.Errorf("本机 WSL 连接失败（%s）：%s", target, msg)
		}
		return &Client{local: true, runtime: "wsl", runtimeTarget: target}, nil
	}
	return nil, errors.New("不支持的本机运行环境")
}

func localWSLExe() (string, error) {
	for _, name := range []string{"wsl.exe", "wsl"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("本机未找到 wsl.exe，无法使用本机 WSL 传输（需要 Badseed 运行在 Windows 或带 wsl.exe 互操作环境）")
}

func (c *Client) runLocalRuntimeScript(ctx context.Context, script string, stdin io.Reader, stdoutLimit int64, timeout time.Duration) (runtimeRunResult, error) {
	switch c.runtime {
	case "docker":
		return c.dockerExecRun(ctx, script, stdin, stdoutLimit, timeout)
	case "wsl":
		return c.runLocalWSLScript(ctx, script, stdin, stdoutLimit, timeout)
	default:
		return runtimeRunResult{}, errors.New("本机连接只支持 Docker / WSL 运行环境")
	}
}

func (c *Client) runLocalWSLScript(ctx context.Context, script string, stdin io.Reader, stdoutLimit int64, timeout time.Duration) (runtimeRunResult, error) {
	exe, err := localWSLExe()
	if err != nil {
		return runtimeRunResult{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 || timeout > MaxExecTimeout {
		timeout = 30 * time.Second
	}
	if stdoutLimit <= 0 {
		stdoutLimit = 1 << 20
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, exe, "-d", c.runtimeTarget, "--", "sh", "-lc", script)
	outBuf := &LimitedBuffer{limit: int(stdoutLimit)}
	errBuf := &LimitedBuffer{limit: 64 << 10}
	cmd.Stdout = outBuf
	cmd.Stderr = errBuf
	if stdin != nil {
		cmd.Stdin = stdin
	}
	err = cmd.Run()
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return runtimeRunResult{}, fmt.Errorf("远程操作超时（%s）：%w", timeout, context.DeadlineExceeded)
	}
	if ctx.Err() != nil {
		return runtimeRunResult{}, ctx.Err()
	}
	res := runtimeRunResult{Stdout: outBuf.Bytes(), Stderr: errBuf.String(), Truncated: outBuf.Truncated}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.ExitCode = ee.ExitCode()
			return res, nil
		}
		return res, fmt.Errorf("本机 WSL 执行失败：%w", err)
	}
	return res, nil
}

func (c *Client) startLocalWSLPTY(root, command string, cols, rows int) (*PTYSession, error) {
	exe, err := localWSLExe()
	if err != nil {
		return nil, err
	}
	script := "cd -- " + shquote.Quote(root) + " && " + ptyInnerCommand(command)
	cmd := exec.Command(exe, "-d", c.runtimeTarget, "--", "sh", "-lc", script)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	ws := &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}
	f, err := pty.StartWithSize(cmd, ws)
	if err != nil {
		return nil, fmt.Errorf("启动本机 WSL 终端失败：%w", err)
	}
	return &PTYSession{
		stdin: f, stdout: f,
		resizeFn: func(cols, rows int) error {
			return pty.Setsize(f, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
		},
		waitFn: func() error { return cmd.Wait() },
		exitCodeFn: func(err error) int {
			if err == nil {
				return 0
			}
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return ee.ExitCode()
			}
			return -1
		},
		closeFn: func() error {
			_ = f.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			return nil
		},
	}, nil
}
