package workspace

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSandboxPolicyNormalizeAndAllowHost(t *testing.T) {
	p, err := NormalizeSandboxPolicy(SandboxPolicy{
		Network:    " PROXY ",
		AllowHosts: []string{"Example.COM", "*.Foo.org:443", " example.com ", "127.0.0.1:8080", "# comment", ""},
		CPUCores:   0.5, MemoryMB: 128, Pids: 64, CommandTimeoutSec: 30, DiskQuotaMB: 32,
	})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if p.Network != SandboxNetworkProxy || len(p.AllowHosts) != 3 {
		t.Fatalf("unexpected policy: %+v", p)
	}
	if !p.MatchesAllowHost("example.com:443") || !p.MatchesAllowHost("example.com:80") {
		t.Fatal("域名白名单未命中默认 80/443")
	}
	if p.MatchesAllowHost("example.com:8443") {
		t.Fatal("未指定端口的域名不应放行非 80/443 端口")
	}
	if !p.MatchesAllowHost("api.foo.org:443") || p.MatchesAllowHost("api.foo.org:80") || p.MatchesAllowHost("foo.org:443") {
		t.Fatal("通配符域名匹配不符合预期")
	}
	if !p.MatchesAllowHost("127.0.0.1:8080") || p.MatchesAllowHost("127.0.0.1:8081") {
		t.Fatal("精确 host:端口 匹配不符合预期")
	}
	if _, err := NormalizeSandboxPolicy(SandboxPolicy{Network: "open"}); err == nil {
		t.Fatal("非法网络模式应报错")
	}
	if _, err := NormalizeSandboxPolicy(SandboxPolicy{Network: "proxy", MemoryMB: 16}); err == nil {
		t.Fatal("过小内存限制应报错")
	}
	if _, err := NormalizeSandboxPolicy(SandboxPolicy{Network: "proxy", AllowHosts: []string{"https://example.com"}}); err == nil {
		t.Fatal("带协议的白名单应报错")
	}
}

func TestSandboxPolicySaveLoadAndOfflineContext(t *testing.T) {
	root := t.TempDir()
	if _, err := SaveSandboxPolicy(root, SandboxPolicy{Network: "proxy", AllowHosts: []string{"example.com"}, CPUCores: 0.25, MemoryMB: 0, Pids: 0, DiskQuotaMB: 0}); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := LoadSandboxPolicy(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Network != SandboxNetworkProxy || got.CPUCores != 0.25 || got.MemoryMB != 0 || len(got.AllowHosts) != 1 {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}
	eff, err := EffectiveSandboxPolicy(context.Background(), root)
	if err != nil || eff.Network != SandboxNetworkProxy {
		t.Fatalf("effective normal: %+v err=%v", eff, err)
	}
	offCtx := WithSandboxOffline(context.Background())
	if !SandboxOfflineActive(offCtx) {
		t.Fatal("offline context 应生效")
	}
	effOff, err := EffectiveSandboxPolicy(offCtx, root)
	if err != nil || effOff.Network != SandboxNetworkOffline || len(effOff.AllowHosts) != 0 {
		t.Fatalf("offline 应收紧策略: %+v err=%v", effOff, err)
	}
	// 损坏的策略文件必须报错而不是静默放行
	if err := os.WriteFile(filepath.Join(root, ".badseed", "sandbox.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := EffectiveSandboxPolicy(context.Background(), root); err == nil {
		t.Fatal("损坏策略文件应返回错误")
	}
	if _, err := SaveSandboxPolicy(root, SandboxPolicy{Network: SandboxNetworkOffline, MemoryMB: 10}); err == nil {
		t.Fatal("非法策略保存应失败")
	}
}

func TestDiskQuotaWriteAndExec(t *testing.T) {
	root := t.TempDir()
	if _, err := SaveSandboxPolicy(root, SandboxPolicy{Network: SandboxNetworkAllow, MemoryMB: 0, Pids: 0, DiskQuotaMB: 16}); err != nil {
		t.Fatal(err)
	}
	// 占位 15MB，再写 2MB 应被写入入口拒绝
	if err := os.WriteFile(filepath.Join(root, "big.bin"), make([]byte, 15<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(root, "two.bin", string(make([]byte, 2<<20))); err == nil || !strings.Contains(err.Error(), "磁盘配额") {
		t.Fatalf("超配额写入应被拒绝，got %v", err)
	}
	if _, err := Write(root, "small.bin", "ok"); err != nil {
		t.Fatalf("未超配额的小文件应可写: %v", err)
	}
	// 命令写入超过 16MB 后，结束后复核应标记配额超限（本地无 bwrap 时降级执行，同样经过资源治理管线）
	t.Setenv("BS_SANDBOX", "off")
	t.Setenv("BS_SANDBOX_CGROUP", "off")
	if err := os.Remove(filepath.Join(root, "big.bin")); err != nil {
		t.Fatal(err)
	}
	res := Exec(context.Background(), root, "head -c 17000000 /dev/zero > overflow.bin && echo done", 20*time.Second)
	if !strings.Contains(res.Output, "磁盘配额") {
		t.Fatalf("命令超配额应给出明确原因，exit=%d out=%q", res.ExitCode, res.Output)
	}
}

func TestEffectiveCommandTimeoutClamp(t *testing.T) {
	p := SandboxPolicy{CommandTimeoutSec: 3}
	if got := effectiveCommandTimeout(120*time.Second, p); got != 3*time.Second {
		t.Fatalf("策略上限应夹取入口超时: %v", got)
	}
	if got := effectiveCommandTimeout(2*time.Second, p); got != 2*time.Second {
		t.Fatalf("入口更短超时应保留: %v", got)
	}
	if got := effectiveCommandTimeout(0, SandboxPolicy{}); got != 120*time.Second {
		t.Fatalf("默认超时应为 120s: %v", got)
	}
	if got := effectiveCommandTimeout(3*time.Hour, SandboxPolicy{}); got != time.Hour {
		t.Fatalf("超长超时应被夹到 1h: %v", got)
	}
}

func TestOfflinePolicyRejectsWhenNoBwrap(t *testing.T) {
	if SandboxAvailable() {
		t.Skip("本机有 bwrap，交由集成环境验证")
	}
	t.Setenv("BS_SANDBOX", "")
	root := t.TempDir()
	if _, err := SaveSandboxPolicy(root, SandboxPolicy{Network: SandboxNetworkOffline, MemoryMB: 0, Pids: 0}); err != nil {
		t.Fatal(err)
	}
	res := Exec(context.Background(), root, "echo ran", 5*time.Second)
	if res.ExitCode != 126 || !strings.Contains(res.Output, "bubblewrap") {
		t.Fatalf("没有 bwrap 时 offline 必须 fail-closed，got exit=%d out=%q", res.ExitCode, res.Output)
	}
	if _, err := os.Stat(filepath.Join(root, "should-not-exist")); !os.IsNotExist(err) {
		t.Fatal("不应执行任何命令")
	}
}

func TestParseCgroupEventFileAndResourceReport(t *testing.T) {
	dir := t.TempDir()
	mem := filepath.Join(dir, "memory.events")
	if err := os.WriteFile(mem, []byte("low 0\nhigh 0\nmax 5\noom 2\noom_kill 1\noom_group_kill 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ev := parseCgroupEventFile(mem)
	if ev["oom_kill"] != 1 || ev["max"] != 5 {
		t.Fatalf("parse events mismatch: %+v", ev)
	}
	if !isPublicProxyIP(net.ParseIP("1.1.1.1")) || isPublicProxyIP(net.ParseIP("127.0.0.1")) ||
		isPublicProxyIP(net.ParseIP("10.0.0.1")) || isPublicProxyIP(net.ParseIP("100.64.0.1")) ||
		isPublicProxyIP(net.ParseIP("169.254.1.1")) || isPublicProxyIP(net.ParseIP("::1")) ||
		isPublicProxyIP(net.ParseIP("192.168.1.1")) {
		t.Fatal("公网/内网地址分类不正确")
	}
}

func basicProxyAuth(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(sandboxProxyAuthUsername+":"+token))
}

func unixProxyClient(sock string) *http.Client {
	proxyURL, _ := url.Parse("http://127.0.0.1:18080")
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", sock)
			},
		},
	}
}

func TestSandboxProxyAuthAllowlistAndFiltering(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := startSandboxProxyAt(filepath.Join(dir, "proxy.sock"))
	if err != nil {
		t.Fatalf("start proxy: %v", err)
	}
	defer p.srv.Close()
	tok, err := p.tokenFor(root)
	if err != nil {
		t.Fatal(err)
	}
	client := unixProxyClient(p.sockPath)
	do := func(method, target, auth string) (int, string) {
		req, err := http.NewRequest(method, target, nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		if auth != "" {
			req.Header.Set("Proxy-Authorization", auth)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("proxy request %s %s: %v", method, target, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, _ := do("GET", "http://example.test:80/", ""); code != http.StatusProxyAuthRequired {
		t.Fatalf("无认证应返回 407，got %d", code)
	}
	if code, _ := do("GET", "http://example.test:80/", basicProxyAuth("wrong")); code != http.StatusProxyAuthRequired {
		t.Fatalf("错误令牌应返回 407，got %d", code)
	}
	// 默认 allow 模式下代理令牌不可用
	if code, body := do("GET", "http://example.test:80/", basicProxyAuth(tok)); code != http.StatusForbidden || !strings.Contains(body, "未启用白名单") {
		t.Fatalf("allow 模式下代理应拒绝，got %d %q", code, body)
	}
	if _, err := SaveSandboxPolicy(root, SandboxPolicy{Network: SandboxNetworkProxy, AllowHosts: []string{"example.test", "127.0.0.1:18080"}, MemoryMB: 0, Pids: 0}); err != nil {
		t.Fatal(err)
	}
	if code, body := do("GET", "http://not-allowed.test:80/", basicProxyAuth(tok)); code != http.StatusForbidden || !strings.Contains(body, "不在当前工作区允许列表") {
		t.Fatalf("非白名单主机应 403，got %d %q", code, body)
	}
	// 白名单里写回环地址：解析阶段也必须拦截
	if code, body := do("GET", "http://127.0.0.1:18080/", basicProxyAuth(tok)); code != http.StatusForbidden || !strings.Contains(body, "内网、回环或保留地址") {
		t.Fatalf("回环地址应被拒绝，got %d %q", code, body)
	}
}

func TestSandboxProxyAllowsHTTPAndConnect(t *testing.T) {
	proxyAllowLoopbackForTest = true
	defer func() { proxyAllowLoopbackForTest = false }()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := startSandboxProxyAt(filepath.Join(dir, "proxy.sock"))
	if err != nil {
		t.Fatalf("start proxy: %v", err)
	}
	defer p.srv.Close()
	tok, _ := p.tokenFor(root)

	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok-plain:" + r.URL.Path))
	}))
	defer plain.Close()
	u1, _ := url.Parse(plain.URL)
	if _, err := SaveSandboxPolicy(root, SandboxPolicy{Network: SandboxNetworkProxy, AllowHosts: []string{u1.Host}, MemoryMB: 0, Pids: 0}); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", plain.URL+"/hello", nil)
	req.Header.Set("Proxy-Authorization", basicProxyAuth(tok))
	resp, err := unixProxyClient(p.sockPath).Do(req)
	if err != nil {
		t.Fatalf("HTTP via proxy: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(b) != "ok-plain:/hello" {
		t.Fatalf("HTTP 白名单转发不符: %d %q", resp.StatusCode, string(b))
	}

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok-tls:" + r.URL.Path))
	}))
	defer tlsSrv.Close()
	u2, _ := url.Parse(tlsSrv.URL)
	if _, err := SaveSandboxPolicy(root, SandboxPolicy{Network: SandboxNetworkProxy, AllowHosts: []string{u1.Host, u2.Host}, MemoryMB: 0, Pids: 0}); err != nil {
		t.Fatal(err)
	}
	proxyURL, _ := url.Parse("http://" + url.UserPassword(sandboxProxyAuthUsername, tok).String() + "@127.0.0.1:18080")
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", p.sockPath)
			},
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	resp2, err := client.Get(tlsSrv.URL + "/secure")
	if err != nil {
		t.Fatalf("HTTPS CONNECT via proxy: %v", err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != 200 || string(b2) != "ok-tls:/secure" {
		t.Fatalf("HTTPS CONNECT 转发不符: %d %q", resp2.StatusCode, string(b2))
	}
}

func TestConnectHostPortNormalization(t *testing.T) {
	cases := map[string]string{
		"example.com":       "example.com:443",
		"example.com:8443":  "example.com:8443",
		"[2001:db8::1]:443": "[2001:db8::1]:443",
		"2001:db8::1":       "[2001:db8::1]:443",
	}
	for in, want := range cases {
		got, err := normalizeConnectHostPort(in)
		if err != nil || got != want {
			t.Fatalf("normalize %q: got %q err=%v want %q", in, got, err, want)
		}
	}
}

func TestSandboxProxyDeniedConnectRaw(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := startSandboxProxyAt(filepath.Join(dir, "proxy.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.srv.Close()
	tok, _ := p.tokenFor(root)
	if _, err := SaveSandboxPolicy(root, SandboxPolicy{Network: SandboxNetworkProxy, AllowHosts: []string{"registry.npmjs.org"}, MemoryMB: 0, Pids: 0}); err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("unix", p.sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\nProxy-Authorization: "+basicProxyAuth(tok)+"\r\n\r\n")
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	raw, _ := io.ReadAll(conn)
	t.Logf("raw response: %q", string(raw))
	if !strings.Contains(string(raw), "HTTP/1.1 403 Forbidden") || !strings.Contains(string(raw), "不在当前工作区允许列表") {
		t.Fatalf("CONNECT 拒绝响应不正确: %q", string(raw))
	}
}
