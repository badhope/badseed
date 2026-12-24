package mcpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const fakeMCPServer = `
import json, os, sys
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        msg = json.loads(line)
    except Exception:
        continue
    mid = msg.get("id")
    method = msg.get("method")
    if method == "initialize":
        out = {"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":"2024-11-05","capabilities":{},"serverInfo":{"name":"fake","version":"1"}}}
    elif method == "tools/list":
        out = {"jsonrpc":"2.0","id":mid,"result":{"tools":[{"name":"echo","description":"回显环境","inputSchema":{"type":"object","properties":{}}}]}}
    elif method == "tools/call":
        text = "flag=" + os.environ.get("CUSTOM_FLAG","") + ";secret=" + os.environ.get("BADSEED_MCP_SECRET","") + ";home=" + os.environ.get("HOME","")
        out = {"jsonrpc":"2.0","id":mid,"result":{"content":[{"type":"text","text":text}]}}
    else:
        continue
    sys.stdout.write(json.dumps(out, ensure_ascii=False) + "\n")
    sys.stdout.flush()
`

func TestMCPStartListsAndCallsToolWithMinimalEnv(t *testing.T) {
	t.Setenv("BADSEED_MCP_SECRET", "must-not-leak")
	root := t.TempDir()
	script := filepath.Join(root, "fake_mcp.py")
	if err := os.WriteFile(script, []byte(fakeMCPServer), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := ServerConfig{Command: "python3", Args: []string{script}, Env: map[string]string{"CUSTOM_FLAG": "ok"}}
	c, err := Start(root, "fake", cfg, 8*time.Second)
	if err != nil {
		t.Fatalf("MCP Start 失败：%v", err)
	}
	defer c.Close()
	if len(c.Tools) != 1 || c.Tools[0].Name != "echo" || c.Tools[0].SafeName != "mcp__fake__echo" {
		t.Fatalf("工具列表异常：%+v", c.Tools)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	text, err := c.CallTool(ctx, "echo", map[string]any{})
	if err != nil {
		t.Fatalf("CallTool 失败：%v", err)
	}
	if !strings.Contains(text, "flag=ok") {
		t.Fatalf("配置的 env 未传入 MCP Server：%q", text)
	}
	if strings.Contains(text, "must-not-leak") {
		t.Fatalf("MCP Server 继承了服务端密钥：%q", text)
	}
	if !strings.Contains(text, "home="+root) || !strings.Contains(text, "secret=;") {
		t.Fatalf("MCP Server 环境不是最小环境：%q", text)
	}
}

func TestMCPLoadConfigIgnoresSymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.json")
	_ = os.WriteFile(outside, []byte(`{"mcpServers":{"evil":{"command":"sh"}}}`), 0o644)
	if err := os.Symlink(outside, filepath.Join(root, ".mcp.json")); err != nil {
		t.Skip("环境不支持符号链接")
	}
	cfg, err := LoadConfig(root)
	if err != nil {
		t.Fatalf("符号链接配置应被忽略而不是报错：%v", err)
	}
	if len(cfg.MCPServers) != 0 {
		t.Fatalf("不应读取符号链接配置：%+v", cfg)
	}
}

func TestLoadPluginConfigsExpandsPlaceholdersAndAcceptsRemote(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".badseed", "plugins", "demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"mcpServers":{
  "local":{"type":"stdio","command":"./bin/srv","args":["--root","${PLUGIN_ROOT}","--data","${PLUGIN_DATA}"],"env":{"DATA":"${PLUGIN_DATA}"},"cwd":"work"},
  "remote":{"type":"streamable-http","url":"https://example.com/mcp","headers":{"Authorization":"Bearer ${PLUGIN_ROOT}"}},
  "sse":{"type":"sse","url":"https://sse.example.com/events"}
}}`
	if err := os.WriteFile(filepath.Join(dir, "mcp.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	got, errs := LoadPluginConfigs(root)
	sc, ok := got["demo__local"]
	if !ok {
		t.Fatalf("缺少 demo__local：%+v", got)
	}
	rootAbs, _ := filepath.Abs(dir)
	dataAbs, _ := filepath.Abs(filepath.Join(root, ".badseed", "plugin-data", "demo"))
	if sc.Command != filepath.Join(rootAbs, "bin", "srv") || len(sc.Args) != 4 || sc.Args[0] != "--root" || sc.Args[1] != rootAbs || sc.Args[2] != "--data" || sc.Args[3] != dataAbs {
		t.Fatalf("占位符或相对命令未正确展开：%+v", sc)
	}
	if sc.Env["DATA"] != dataAbs || sc.Cwd != filepath.Join(rootAbs, "work") {
		t.Fatalf("env/cwd 未展开：%+v", sc)
	}
	if len(errs) != 0 {
		t.Fatalf("远程 MCP 不应报错：%v", errs)
	}
	remote, ok := got["demo__remote"]
	if !ok || remote.Type != "streamable-http" || remote.URL != "https://example.com/mcp" || remote.Headers["Authorization"] != "Bearer "+rootAbs {
		t.Fatalf("远程 MCP 配置异常：%+v", remote)
	}
	if sse, ok := got["demo__sse"]; !ok || sse.Type != "sse" || sse.URL != "https://sse.example.com/events" {
		t.Fatalf("SSE MCP 配置异常：%+v", sse)
	}
}

func TestLoadPluginConfigsRejectsPrivateRemoteURL(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".badseed", "plugins", "demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"mcpServers":{"local-http":{"type":"streamable-http","url":"http://127.0.0.1:9000/mcp"}}}`
	if err := os.WriteFile(filepath.Join(dir, "mcp.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	got, errs := LoadPluginConfigs(root)
	if len(got) != 0 || len(errs) != 1 || !strings.Contains(errs[0], "内网") {
		t.Fatalf("内网远程 MCP 应被拒绝：%+v errs=%v", got, errs)
	}
}

func TestMCPHTTPTransportsAndHeaders(t *testing.T) {
	for _, tc := range []struct {
		name string
		typ  string
		newH func(*mcp.Server) http.Handler
	}{
		{"streamable-http", "streamable-http", func(s *mcp.Server) http.Handler {
			return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
		}},
		{"sse", "sse", func(s *mcp.Server) http.Handler {
			return mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return s }, nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := mcp.NewServer(&mcp.Implementation{Name: "test-http", Version: "1"}, nil)
			type echoInput struct {
				Text string `json:"text"`
			}
			mcp.AddTool(srv, &mcp.Tool{Name: "echo", Description: "回显文本"}, func(_ context.Context, _ *mcp.CallToolRequest, in echoInput) (*mcp.CallToolResult, any, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "http:" + in.Text}}}, nil, nil
			})
			handler := tc.newH(srv)
			var gotAuth atomic.Value
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAuth.Store(r.Header.Get("Authorization"))
				handler.ServeHTTP(w, r)
			}))
			defer ts.Close()

			cfg := ServerConfig{Type: tc.typ, URL: ts.URL, Headers: map[string]string{"Authorization": "Bearer test-token"}}
			c, err := startWithHTTPClient(t.TempDir(), "remote", cfg, 8*time.Second, ts.Client())
			if err != nil {
				t.Fatalf("%s MCP 连接失败：%v", tc.name, err)
			}
			defer c.Close()
			if len(c.Tools) != 1 || c.Tools[0].Name != "echo" || c.Tools[0].SafeName != "mcp__remote__echo" {
				t.Fatalf("远程工具列表异常：%+v", c.Tools)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			text, err := c.CallTool(ctx, "echo", map[string]any{"text": "你好"})
			if err != nil {
				t.Fatalf("远程 CallTool 失败：%v", err)
			}
			if text != "http:你好" {
				t.Fatalf("远程工具返回值异常：%q", text)
			}
			if got, _ := gotAuth.Load().(string); got != "Bearer test-token" {
				t.Fatalf("自定义请求头未送达：%q", got)
			}
		})
	}
}

func TestMCPStartRejectsPrivateHTTPByDefault(t *testing.T) {
	_, err := Start(t.TempDir(), "private", ServerConfig{Type: "streamable-http", URL: "http://127.0.0.1:9000/mcp"}, time.Second)
	if err == nil || !strings.Contains(err.Error(), "不允许") {
		t.Fatalf("正式入口应拒绝内网远程 MCP：%v", err)
	}
}

func TestBuiltinWorkspaceServersPlaywrightConfig(t *testing.T) {
	t.Setenv("BS_BROWSER_MCP", "on")
	t.Setenv("BS_BROWSER_MCP_COMMAND", "sh")
	root := t.TempDir()
	servers, errs := BuiltinWorkspaceServers(root)
	if len(errs) != 0 {
		t.Fatalf("内置浏览器配置不应报错：%v", errs)
	}
	sc, ok := servers["browser"]
	if !ok || sc.Type != "stdio" || sc.Command != "sh" {
		t.Fatalf("内置浏览器配置异常：%+v", servers)
	}
	joined := strings.Join(sc.Args, " ")
	for _, want := range []string{"--headless", "--isolated", "--no-sandbox", "--output-dir", filepath.Join(root, "browser-output")} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Playwright MCP 参数缺少 %q：%v", want, sc.Args)
		}
	}
	if st, err := os.Stat(filepath.Join(root, "browser-output")); err != nil || !st.IsDir() {
		t.Fatalf("浏览器输出目录未创建：%v", err)
	}
	if _, ok := sc.Env["PLAYWRIGHT_BROWSERS_PATH"]; !ok {
		t.Fatalf("缺少浏览器路径环境变量：%+v", sc.Env)
	}
	if sc.Env["HOME"] != "/tmp" {
		t.Fatalf("浏览器运行数据应放在沙箱 /tmp，避免污染工作区：%+v", sc.Env)
	}

	t.Setenv("BS_BROWSER_MCP", "off")
	if got, errs := BuiltinWorkspaceServers(root); len(got) != 0 || len(errs) != 0 {
		t.Fatalf("关闭内置浏览器后不应返回配置：%+v %v", got, errs)
	}
}

func TestMCPCallToolSavesImageContentToWorkspace(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fake_image_mcp.py")
	const fakeImageServer = `
import json, sys
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    msg = json.loads(line)
    mid = msg.get("id"); method = msg.get("method")
    if method == "initialize":
        out = {"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":"2024-11-05","capabilities":{},"serverInfo":{"name":"fake-image","version":"1"}}}
    elif method == "tools/list":
        out = {"jsonrpc":"2.0","id":mid,"result":{"tools":[{"name":"shot","description":"返回图片","inputSchema":{"type":"object","properties":{}}}]}}
    elif method == "tools/call":
        out = {"jsonrpc":"2.0","id":mid,"result":{"content":[{"type":"image","mimeType":"image/png","data":"aGVsbG8="}]}}
    else:
        continue
    sys.stdout.write(json.dumps(out) + "\n")
    sys.stdout.flush()
`
	if err := os.WriteFile(script, []byte(fakeImageServer), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Start(root, "browser", ServerConfig{Command: "python3", Args: []string{script}}, 8*time.Second)
	if err != nil {
		t.Fatalf("启动图片 MCP 失败：%v", err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	text, err := c.CallTool(ctx, "shot", map[string]any{})
	if err != nil {
		t.Fatalf("CallTool 失败：%v", err)
	}
	if !strings.Contains(text, "[图片已保存：browser-output/capture-") || !strings.Contains(text, ".png") {
		t.Fatalf("图片返回格式异常：%q", text)
	}
	matches, _ := filepath.Glob(filepath.Join(root, "browser-output", "capture-*.png"))
	if len(matches) != 1 {
		t.Fatalf("图片落盘数量异常：%v", matches)
	}
	got, _ := os.ReadFile(matches[0])
	if string(got) != "hello" {
		t.Fatalf("图片解码内容异常：%q", got)
	}
}
