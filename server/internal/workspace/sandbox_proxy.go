package workspace

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elazarl/goproxy"
)

const (
	sandboxProxyPort         = 18080
	sandboxProxyDirDest      = "/tmp/.badseed-proxy"
	sandboxProxySocketDest   = "/tmp/.badseed-proxy/proxy.sock"
	sandboxProxyAuthUsername = "bs"
)

// sandboxProxy 是 Badseed 内置的本地 HTTP(S) 白名单代理（基于成熟库 goproxy，只做标准 HTTP/CONNECT 转发）。
// 它监听在仅当前系统用户可访问的 Unix socket；沙箱内由 socat 把 127.0.0.1:18080 转发到该 socket。
// 每个工作区有独立随机令牌，代理按请求所属工作区实时读取 .badseed/sandbox.json 校验白名单。
type sandboxProxy struct {
	sockPath   string
	ln         net.Listener
	srv        *http.Server
	mu         sync.Mutex
	tokens     map[string]string // token -> workspace root
	rootTokens map[string]string // workspace root -> token
}

var defaultSandboxProxy struct {
	mu  sync.Mutex
	ins *sandboxProxy
	err error
}

// For tests: 允许把白名单目标解析到回环地址，避免单测依赖公网 DNS。
var proxyAllowLoopbackForTest bool

// StartSandboxProxy 启动当前进程唯一的本地白名单代理；dataDir 下生成 0700 权限的 Unix socket。
func StartSandboxProxy(dataDir string) error {
	defaultSandboxProxy.mu.Lock()
	defer defaultSandboxProxy.mu.Unlock()
	if defaultSandboxProxy.ins != nil {
		return nil
	}
	if defaultSandboxProxy.err != nil {
		return defaultSandboxProxy.err
	}
	dir := filepath.Join(dataDir, "sandbox-proxy")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		defaultSandboxProxy.err = fmt.Errorf("创建白名单代理目录失败：%w", err)
		return defaultSandboxProxy.err
	}
	_ = os.Chmod(dir, 0o700)
	sock := filepath.Join(dir, "proxy.sock")
	p, err := startSandboxProxyAt(sock)
	if err != nil {
		defaultSandboxProxy.err = err
		return err
	}
	defaultSandboxProxy.ins = p
	return nil
}

func startSandboxProxyAt(sockPath string) (*sandboxProxy, error) {
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		return nil, fmt.Errorf("创建代理 socket 目录失败：%w", err)
	}
	// Unix socket 路径有长度限制，清理旧 socket；若服务刚从崩溃恢复可能残留。
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("监听白名单代理 socket 失败：%w", err)
	}
	_ = os.Chmod(sockPath, 0o600)
	p := &sandboxProxy{
		sockPath: sockPath, ln: ln, tokens: map[string]string{}, rootTokens: map[string]string{},
	}
	gp := goproxy.NewProxyHttpServer()
	gp.Verbose = false
	gp.Tr = &http.Transport{
		Proxy:                 nil,
		DialContext:           proxySafeDialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 45 * time.Second,
		IdleConnTimeout:       60 * time.Second,
		ForceAttemptHTTP2:     false,
	}
	gp.OnRequest().DoFunc(func(req *http.Request, ctx *goproxy.ProxyCtx) (*http.Request, *http.Response) {
		hostPort, err := proxyRequestHostPort(req, false)
		if err != nil {
			return req, proxyErrorResponse(ctx.Req, http.StatusBadRequest, "白名单代理：请求地址不合法："+err.Error())
		}
		if resp := p.authorizeProxyReq(req, hostPort, false); resp != nil {
			return req, resp
		}
		return req, nil
	})
	gp.OnRequest().HandleConnectFunc(func(host string, ctx *goproxy.ProxyCtx) (*goproxy.ConnectAction, string) {
		hostPort, err := normalizeConnectHostPort(host)
		if err != nil {
			ctx.Resp = proxyErrorResponse(ctx.Req, http.StatusBadRequest, "白名单代理：CONNECT 地址不合法："+err.Error())
			return goproxy.RejectConnect, host
		}
		if resp := p.authorizeProxyReq(ctx.Req, hostPort, true); resp != nil {
			ctx.Resp = resp
			ctx.Resp.Status = fmt.Sprintf("%d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
			return goproxy.RejectConnect, hostPort
		}
		// 通过校验后，后续建连只允许拨号到解析出的公网地址，防止 DNS 重绑定。
		ctx.Dialer = func(dctx context.Context, network, addr string) (net.Conn, error) {
			return proxySafeDialContext(dctx, network, addr)
		}
		return goproxy.OkConnect, hostPort
	})
	p.srv = &http.Server{Handler: gp, ReadHeaderTimeout: 15 * time.Second}
	go func() {
		if err := p.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			// 代理异常退出时清空默认实例，下一次命令准备会显式失败而不是静默绕行。
			defaultSandboxProxy.mu.Lock()
			if defaultSandboxProxy.ins == p {
				defaultSandboxProxy.ins = nil
				defaultSandboxProxy.err = fmt.Errorf("白名单代理已停止：%v", err)
			}
			defaultSandboxProxy.mu.Unlock()
		}
	}()
	return p, nil
}

// SandboxProxyStatus 返回白名单代理是否正在运行，供健康检查与设置页显示。
func SandboxProxyStatus() (ok bool, sock string, reason string) {
	defaultSandboxProxy.mu.Lock()
	defer defaultSandboxProxy.mu.Unlock()
	if defaultSandboxProxy.ins != nil {
		return true, defaultSandboxProxy.ins.sockPath, ""
	}
	if defaultSandboxProxy.err != nil {
		return false, "", defaultSandboxProxy.err.Error()
	}
	return false, "", "尚未启动"
}

func (p *sandboxProxy) tokenFor(root string) (string, error) {
	root = filepath.Clean(root)
	p.mu.Lock()
	defer p.mu.Unlock()
	if tok, ok := p.rootTokens[root]; ok {
		return tok, nil
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(buf)
	p.rootTokens[root] = tok
	p.tokens[tok] = root
	return tok, nil
}

func (p *sandboxProxy) rootForToken(tok string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	root, ok := p.tokens[tok]
	return root, ok
}

func proxyAuthToken(req *http.Request) string {
	if req == nil {
		return ""
	}
	raw := strings.TrimSpace(req.Header.Get("Proxy-Authorization"))
	if raw == "" {
		return ""
	}
	parts := strings.SplitN(raw, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Basic") {
		return ""
	}
	dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(parts[1]))
	if err != nil {
		return ""
	}
	user, pass, ok := strings.Cut(string(dec), ":")
	if !ok {
		return ""
	}
	if user != "" && user != sandboxProxyAuthUsername {
		return ""
	}
	return strings.TrimSpace(pass)
}

func proxyErrorResponse(req *http.Request, status int, msg string) *http.Response {
	if req == nil {
		req = &http.Request{}
	}
	resp := goproxy.NewResponse(req, "text/plain; charset=utf-8", status, msg+"\n")
	resp.Proto = "HTTP/1.1"
	resp.ProtoMajor = 1
	resp.ProtoMinor = 1
	resp.Status = fmt.Sprintf("%d %s", status, http.StatusText(status))
	if status == http.StatusProxyAuthRequired {
		resp.Header.Set("Proxy-Authenticate", `Basic realm="badseed-sandbox"`)
	}
	resp.Header.Set("X-Badseed-Sandbox-Proxy", "deny")
	return resp
}

func normalizeConnectHostPort(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("缺少目标主机")
	}
	if host, port, err := net.SplitHostPort(raw); err == nil {
		if host == "" || port == "" {
			return "", errors.New("主机或端口为空")
		}
		return net.JoinHostPort(strings.Trim(host, "[]"), port), nil
	}
	if strings.Count(raw, ":") == 1 {
		host, port, ok := strings.Cut(raw, ":")
		if !ok || host == "" || port == "" {
			return "", errors.New("主机或端口为空")
		}
		return net.JoinHostPort(host, port), nil
	}
	// 裸域名或裸 IPv6：CONNECT 默认 HTTPS 443。
	return net.JoinHostPort(strings.Trim(raw, "[]"), "443"), nil
}

func proxyRequestHostPort(req *http.Request, connect bool) (string, error) {
	if connect {
		return normalizeConnectHostPort(req.Host)
	}
	if req == nil {
		return "", errors.New("空请求")
	}
	host := req.URL.Host
	if host == "" {
		host = req.Host
	}
	if host == "" {
		return "", errors.New("缺少目标主机")
	}
	if h, p, err := net.SplitHostPort(host); err == nil {
		if h == "" || p == "" {
			return "", errors.New("主机或端口为空")
		}
		return net.JoinHostPort(strings.Trim(h, "[]"), p), nil
	}
	port := "80"
	if strings.EqualFold(req.URL.Scheme, "https") {
		port = "443"
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), port), nil
}

// authorizeProxyReq 校验 Basic 令牌、工作区白名单与目标公网属性；校验通过返回 nil。
func (p *sandboxProxy) authorizeProxyReq(req *http.Request, hostPort string, connect bool) *http.Response {
	if req == nil {
		return proxyErrorResponse(req, http.StatusProxyAuthRequired, "白名单代理：缺少代理认证信息")
	}
	tok := proxyAuthToken(req)
	if tok == "" {
		return proxyErrorResponse(req, http.StatusProxyAuthRequired, "白名单代理：需要工作区令牌认证")
	}
	root, ok := p.rootForToken(tok)
	if !ok {
		return proxyErrorResponse(req, http.StatusProxyAuthRequired, "白名单代理：令牌无效或已随服务重启失效")
	}
	policy, err := LoadSandboxPolicy(root)
	if err != nil {
		return proxyErrorResponse(req, http.StatusForbidden, "白名单代理：工作区沙箱策略读取失败："+err.Error())
	}
	if policy.Network != SandboxNetworkProxy {
		return proxyErrorResponse(req, http.StatusForbidden, "白名单代理：当前工作区未启用白名单模式，已拒绝外联")
	}
	if !policy.MatchesAllowHost(hostPort) {
		return proxyErrorResponse(req, http.StatusForbidden, fmt.Sprintf("白名单代理：目标 %s 不在当前工作区允许列表内", hostPort))
	}
	host, _, err := net.SplitHostPort(hostPort)
	if err != nil {
		return proxyErrorResponse(req, http.StatusBadRequest, "白名单代理：目标地址不合法")
	}
	if _, err := resolveProxyPublicIPs(req.Context(), host); err != nil {
		return proxyErrorResponse(req, http.StatusForbidden, "白名单代理："+err.Error())
	}
	return nil
}

func isPublicProxyIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if proxyAllowLoopbackForTest && ip.IsLoopback() {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() {
		return false
	}
	if addr.Is4() {
		b := addr.As4()
		// 保留/特殊用途网段：0/8、CGNAT 100.64/10、192.0.0/24、198.18/15、240/4
		if b[0] == 0 || b[0] >= 240 || (b[0] == 100 && b[1] >= 64 && b[1] <= 127) ||
			(b[0] == 192 && b[1] == 0 && b[2] == 0) || (b[0] == 198 && (b[1] == 18 || b[1] == 19)) {
			return false
		}
	}
	return true
}

var proxyLookupIPs = func(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.IP)
	}
	return out, nil
}

func resolveProxyPublicIPs(ctx context.Context, host string) ([]net.IP, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := proxyLookupIPs(lctx, host)
	if err != nil || len(ips) == 0 {
		if err == nil {
			err = errors.New("没有解析到地址")
		}
		return nil, fmt.Errorf("目标 %s 解析失败：%v", host, err)
	}
	public := make([]net.IP, 0, len(ips))
	for _, ip := range ips {
		if isPublicProxyIP(ip) {
			public = append(public, ip)
		}
	}
	if len(public) == 0 {
		return nil, fmt.Errorf("目标 %s 解析到内网、回环或保留地址，已被白名单代理拒绝", host)
	}
	return public, nil
}

// proxySafeDialContext 解析目标并只连接公网地址，防止 DNS 重绑定或直接填内网 IP 绕过白名单。
func proxySafeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("目标地址不合法：%w", err)
	}
	if n, err := strconv.Atoi(port); err != nil || n <= 0 || n > 65535 {
		return nil, errors.New("目标端口不合法")
	}
	ips, err := resolveProxyPublicIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	var lastErr error
	for _, ip := range ips {
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("连接目标失败")
	}
	return nil, lastErr
}

// proxyRelayScript 在断网网络命名空间内启动 socat，把本地 127.0.0.1:18080 转发到绑定的 Unix socket。
// socat 是成熟的标准 TCP↔Unix 中继工具；脚本通过位置参数执行原始命令，不拼接用户命令文本。
const proxyRelayScript = `socat TCP4-LISTEN:` + "18080" + `,bind=127.0.0.1,reuseaddr,fork UNIX-CONNECT:` + sandboxProxySocketDest + ` >/dev/null 2>&1 &
sp=$!
trap 'kill "$sp" 2>/dev/null || true' EXIT
i=0
while [ "$i" -lt 100 ]; do
  if (exec 3<>/dev/tcp/127.0.0.1/` + "18080" + `) 2>/dev/null; then
    exec 3>&- 3<&-
    break
  fi
  i=$((i+1))
  sleep 0.02
done
"$@"
rc=$?
exit $rc`

func sandboxSocatPath() (string, error) {
	path, err := exec.LookPath("socat")
	if err != nil {
		return "", errors.New("白名单代理模式需要 socat 中转（部署脚本会自动安装，请安装 socat 后重试）")
	}
	return path, nil
}
