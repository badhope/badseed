package remote

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"badseed.local/internal/shquote"
)

// 本机 Docker Engine API 直连：只使用标准 HTTP API（unix socket 或回环 TCP），不依赖 Docker CLI 或 SSH。

func (c *Client) dockerDialContext(ctx context.Context) (net.Conn, error) {
	ep := c.dockerEndpoint
	if ep == "" {
		ep = DefaultDockerEndpoint
	}
	d := &net.Dialer{Timeout: 8 * time.Second}
	if strings.HasPrefix(ep, "unix://") {
		return d.DialContext(ctx, "unix", strings.TrimPrefix(ep, "unix://"))
	}
	if strings.HasPrefix(ep, "tcp://") {
		return d.DialContext(ctx, "tcp", strings.TrimPrefix(ep, "tcp://"))
	}
	return nil, errors.New("不支持的 Docker Engine 地址")
}

func (c *Client) dockerHTTPClient() (*http.Client, func()) {
	tr := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return c.dockerDialContext(ctx)
		},
	}
	return &http.Client{Transport: tr}, tr.CloseIdleConnections
}

func (c *Client) dockerPath(p string) string {
	v := strings.TrimPrefix(strings.TrimSpace(c.dockerAPIV), "v")
	if v == "" {
		v = "1.41"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return "/v" + v + p
}

func dockerErrMessage(status int, raw []byte) string {
	var out struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &out) == nil && strings.TrimSpace(out.Message) != "" {
		msg := strings.TrimSpace(out.Message)
		if len([]rune(msg)) > 160 {
			msg = string([]rune(msg)[:160]) + "…"
		}
		return msg
	}
	msg := strings.TrimSpace(string(raw))
	if len([]rune(msg)) > 160 {
		msg = string([]rune(msg)[:160]) + "…"
	}
	if msg == "" {
		return fmt.Sprintf("HTTP %d", status)
	}
	return fmt.Sprintf("HTTP %d：%s", status, msg)
}

func (c *Client) dockerRequest(ctx context.Context, method, apiPath string, body []byte, contentType string) (int, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cli, closeIdle := c.dockerHTTPClient()
	defer closeIdle()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+apiPath, rd)
	if err != nil {
		return 0, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return resp.StatusCode, raw, nil
}

// dockerVerify 在保存/测试连接时验证 Engine 版本与目标容器运行状态。
func (c *Client) dockerVerify(ctx context.Context) error {
	status, raw, err := c.dockerRequest(ctx, http.MethodGet, "/version", nil, "")
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errors.New("连接本机 Docker Engine 超时，请确认 Docker 正在运行")
		}
		return fmt.Errorf("连接本机 Docker Engine 失败：%w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("连接本机 Docker Engine 失败：%s", dockerErrMessage(status, raw))
	}
	var ver struct {
		Version    string `json:"Version"`
		APIVersion string `json:"ApiVersion"`
	}
	if err := json.Unmarshal(raw, &ver); err != nil {
		return errors.New("本机 Docker Engine /version 返回格式异常")
	}
	c.dockerAPIV = strings.TrimPrefix(strings.TrimSpace(ver.APIVersion), "v")
	if c.dockerAPIV == "" {
		c.dockerAPIV = "1.41"
	}
	status, raw, err = c.dockerRequest(ctx, http.MethodGet, c.dockerPath("/containers/"+url.PathEscape(c.runtimeTarget)+"/json"), nil, "")
	if err != nil {
		return fmt.Errorf("读取 Docker 容器信息失败：%w", err)
	}
	if status == http.StatusNotFound {
		return fmt.Errorf("本机 Docker 容器「%s」不存在", c.runtimeTarget)
	}
	if status != http.StatusOK {
		return fmt.Errorf("读取 Docker 容器信息失败：%s", dockerErrMessage(status, raw))
	}
	var info struct {
		State struct {
			Running bool `json:"Running"`
		} `json:"State"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return errors.New("本机 Docker 容器信息返回格式异常")
	}
	if !info.State.Running {
		return fmt.Errorf("本机 Docker 容器「%s」未运行，请先启动容器", c.runtimeTarget)
	}
	return nil
}

func (c *Client) dockerExecCreate(ctx context.Context, script string, tty, attachStdin bool) (string, error) {
	payload, _ := json.Marshal(map[string]any{
		"AttachStdout": true,
		"AttachStderr": true,
		"AttachStdin":  attachStdin,
		"Tty":          tty,
		"Cmd":          []string{"sh", "-lc", script},
	})
	status, raw, err := c.dockerRequest(ctx, http.MethodPost, c.dockerPath("/containers/"+url.PathEscape(c.runtimeTarget)+"/exec"), payload, "application/json")
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return "", fmt.Errorf("本机 Docker 创建执行失败：%s", dockerErrMessage(status, raw))
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || strings.TrimSpace(out.ID) == "" {
		return "", errors.New("本机 Docker 创建执行未返回执行 ID")
	}
	return out.ID, nil
}

type dockerHijack struct {
	conn      net.Conn
	br        *bufio.Reader
	closeOnce sync.Once
}

func (h *dockerHijack) Read(p []byte) (int, error)  { return h.br.Read(p) }
func (h *dockerHijack) Write(p []byte) (int, error) { return h.conn.Write(p) }
func (h *dockerHijack) Close() error {
	var err error
	h.closeOnce.Do(func() { err = h.conn.Close() })
	return err
}
func (h *dockerHijack) closeWrite() {
	if cw, ok := h.conn.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}

func (c *Client) dockerExecStart(ctx context.Context, execID string, tty bool) (*dockerHijack, error) {
	conn, err := c.dockerDialContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("连接 Docker Engine 失败：%w", err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	p := c.dockerPath("/exec/" + url.PathEscape(execID) + "/start")
	body := fmt.Sprintf(`{"Detach":false,"Tty":%t}`, tty)
	req := fmt.Sprintf("POST %s HTTP/1.1\r\nHost: docker\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", p, len(body), body)
	if _, err := io.WriteString(conn, req); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("启动 Docker 执行失败：%w", err)
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("读取 Docker 执行响应失败：%w", err)
	}
	parts := strings.SplitN(strings.TrimSpace(statusLine), " ", 3)
	if len(parts) < 2 {
		_ = conn.Close()
		return nil, errors.New("本机 Docker 执行响应状态行异常")
	}
	code, _ := strconv.Atoi(parts[1])
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("读取 Docker 执行响应头失败：%w", err)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	if code != http.StatusSwitchingProtocols && code != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(br, 64<<10))
		_ = conn.Close()
		return nil, fmt.Errorf("启动 Docker 执行失败：%s", dockerErrMessage(code, raw))
	}
	return &dockerHijack{conn: conn, br: br}, nil
}

type dockerExecInfo struct {
	Running  bool
	ExitCode int
}

func (c *Client) dockerExecInspect(ctx context.Context, execID string) (dockerExecInfo, error) {
	ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	status, raw, err := c.dockerRequest(ictx, http.MethodGet, c.dockerPath("/exec/"+url.PathEscape(execID)+"/json"), nil, "")
	if err != nil {
		return dockerExecInfo{}, err
	}
	if status != http.StatusOK {
		return dockerExecInfo{}, fmt.Errorf("读取 Docker 执行状态失败：%s", dockerErrMessage(status, raw))
	}
	var out struct {
		Running  bool `json:"Running"`
		ExitCode int  `json:"ExitCode"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return dockerExecInfo{}, errors.New("本机 Docker 执行状态返回格式异常")
	}
	return dockerExecInfo{Running: out.Running, ExitCode: out.ExitCode}, nil
}

func (c *Client) dockerExecRun(ctx context.Context, script string, stdin io.Reader, stdoutLimit int64, timeout time.Duration) (runtimeRunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 || timeout > MaxExecTimeout {
		timeout = 30 * time.Second
	}
	if stdoutLimit <= 0 {
		stdoutLimit = MaxExecOutput
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	execID, err := c.dockerExecCreate(runCtx, script, false, stdin != nil)
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return runtimeRunResult{}, fmt.Errorf("远程操作超时（%s）：%w", timeout, context.DeadlineExceeded)
		}
		return runtimeRunResult{}, err
	}
	hij, err := c.dockerExecStart(runCtx, execID, false)
	if err != nil {
		return runtimeRunResult{}, err
	}
	defer hij.Close()
	if stdin != nil {
		go func() {
			_, _ = io.Copy(hij, stdin)
			hij.closeWrite()
		}()
	}
	outBuf := &LimitedBuffer{limit: int(stdoutLimit)}
	errBuf := &LimitedBuffer{limit: 64 << 10}
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(hij.br, hdr[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
				return runtimeRunResult{}, fmt.Errorf("远程操作超时（%s）：%w", timeout, context.DeadlineExceeded)
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return runtimeRunResult{}, fmt.Errorf("远程操作超时（%s）：%w", timeout, context.DeadlineExceeded)
			}
			if runCtx.Err() != nil {
				return runtimeRunResult{}, runCtx.Err()
			}
			return runtimeRunResult{}, fmt.Errorf("读取 Docker 执行输出失败：%w", err)
		}
		if hdr[1] != 0 || hdr[2] != 0 || hdr[3] != 0 {
			return runtimeRunResult{}, errors.New("本机 Docker 执行输出帧格式异常")
		}
		size := int(binary.BigEndian.Uint32(hdr[4:8]))
		if size < 0 || size > 16<<20 {
			return runtimeRunResult{}, errors.New("本机 Docker 执行输出帧过大")
		}
		buf := make([]byte, size)
		if _, err := io.ReadFull(hij.br, buf); err != nil {
			break
		}
		switch hdr[0] {
		case 1:
			_, _ = outBuf.Write(buf)
		case 2:
			_, _ = errBuf.Write(buf)
		}
	}
	if runCtx.Err() != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return runtimeRunResult{}, fmt.Errorf("远程操作超时（%s）：%w", timeout, context.DeadlineExceeded)
		}
		return runtimeRunResult{}, runCtx.Err()
	}
	exitCode := -1
	inspectCtx := context.Background()
	if ctx.Err() == nil {
		for i := 0; i < 60; i++ {
			info, ierr := c.dockerExecInspect(inspectCtx, execID)
			if ierr == nil && !info.Running {
				exitCode = info.ExitCode
				break
			}
			if ierr != nil && i == 0 {
				return runtimeRunResult{}, ierr
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	return runtimeRunResult{
		Stdout:    outBuf.Bytes(),
		Stderr:    errBuf.String(),
		ExitCode:  exitCode,
		Truncated: outBuf.Truncated,
	}, nil
}

type dockerPTYState struct {
	client   *Client
	execID   string
	hij      *dockerHijack
	mu       sync.Mutex
	closed   bool
	finished bool
	exitCode int
}

func (s *dockerPTYState) wait() error {
	for {
		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return nil
		}
		info, err := s.client.dockerExecInspect(context.Background(), s.execID)
		if err == nil && !info.Running {
			s.mu.Lock()
			s.finished = true
			s.exitCode = info.ExitCode
			s.mu.Unlock()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (s *dockerPTYState) code() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished {
		return s.exitCode
	}
	return -1
}

func (c *Client) startDockerPTY(root, command string, cols, rows int) (*PTYSession, error) {
	script := "cd -- " + shquote.Quote(root) + " && " + ptyInnerCommand(command)
	execID, err := c.dockerExecCreate(context.Background(), script, true, true)
	if err != nil {
		return nil, err
	}
	hij, err := c.dockerExecStart(context.Background(), execID, true)
	if err != nil {
		return nil, err
	}
	st := &dockerPTYState{client: c, execID: execID, hij: hij}
	resize := func(cols, rows int) error {
		q := url.Values{}
		q.Set("h", strconv.Itoa(rows))
		q.Set("w", strconv.Itoa(cols))
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		status, raw, err := c.dockerRequest(ctx, http.MethodPost, c.dockerPath("/exec/"+url.PathEscape(execID)+"/resize")+"?"+q.Encode(), nil, "")
		if err != nil {
			return fmt.Errorf("调整 Docker 终端窗口失败：%w", err)
		}
		if status != http.StatusOK && status != http.StatusCreated && status != http.StatusNoContent {
			return fmt.Errorf("调整 Docker 终端窗口失败：%s", dockerErrMessage(status, raw))
		}
		return nil
	}
	_ = resize(cols, rows)
	return &PTYSession{
		stdin:      hij,
		stdout:     hij.br,
		resizeFn:   resize,
		waitFn:     func() error { return st.wait() },
		exitCodeFn: func(error) int { return st.code() },
		closeFn: func() error {
			st.mu.Lock()
			st.closed = true
			st.mu.Unlock()
			return hij.Close()
		},
	}, nil
}
