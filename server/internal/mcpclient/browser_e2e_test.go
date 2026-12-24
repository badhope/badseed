package mcpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// 仅在显式设置 BS_TEST_REAL_BROWSER=1 时运行，依赖本机已安装官方 Playwright MCP 与 Chromium。
func TestRealPlaywrightMCPIntegration(t *testing.T) {
	if os.Getenv("BS_TEST_REAL_BROWSER") != "1" {
		t.Skip("set BS_TEST_REAL_BROWSER=1 to run real Playwright MCP integration test")
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>Badseed Browser Test</title></head><body><h1 id="title">Badseed Browser OK</h1><button id="btn" onclick="document.getElementById('title').textContent='Clicked'">Click me</button></body></html>`))
	}))
	defer ts.Close()

	root := t.TempDir()
	servers, errs := BuiltinWorkspaceServers(root)
	if len(errs) > 0 {
		t.Fatalf("内置浏览器配置错误：%v", errs)
	}
	sc, ok := servers["browser"]
	if !ok {
		t.Fatalf("缺少内置 browser 配置")
	}
	c, err := Start(root, "browser", sc, 20*time.Second)
	if err != nil {
		t.Fatalf("启动真实 Playwright MCP 失败：%v", err)
	}
	defer c.Close()
	names := make([]string, 0, len(c.Tools))
	hasNav, hasSnap, hasShot := false, false, false
	for _, tool := range c.Tools {
		names = append(names, tool.Name)
		switch tool.Name {
		case "browser_navigate":
			hasNav = true
		case "browser_snapshot":
			hasSnap = true
		case "browser_take_screenshot":
			hasShot = true
		}
	}
	t.Logf("browser MCP tools: %v", names)
	if !hasNav || !hasSnap || !hasShot {
		t.Fatalf("浏览器工具不完整：%v", names)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if text, err := c.CallTool(ctx, "browser_navigate", map[string]any{"url": ts.URL}); err != nil || !strings.Contains(text, "Badseed Browser Test") {
		t.Fatalf("browser_navigate 失败：%v text=%s", err, text)
	}
	if text, err := c.CallTool(ctx, "browser_snapshot", map[string]any{}); err != nil || !strings.Contains(text, "Badseed Browser OK") {
		t.Fatalf("browser_snapshot 失败：%v text=%s", err, text)
	}
	if text, err := c.CallTool(ctx, "browser_take_screenshot", map[string]any{}); err != nil || !strings.Contains(text, "图片已保存") {
		t.Fatalf("browser_take_screenshot 失败：%v text=%s", err, text)
	}
	matches, _ := os.ReadDir(root + "/browser-output")
	if len(matches) == 0 {
		t.Fatalf("截图未保存到 browser-output")
	}
}
