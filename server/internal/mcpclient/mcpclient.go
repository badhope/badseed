// Package mcpclient 用官方 MCP Go SDK 连接工作区与插件声明的 MCP Server
// （stdio、streamable-http、sse），统一完成初始化、工具发现与调用。
// stdio Server 继续跑在工作区沙箱内；远程 Server 统一走带 SSRF 防护的 HTTP 客户端。
package mcpclient

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	mcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/version"
	"badseed.local/internal/workspace"
)

type ServerConfig struct {
	Type    string            `json:"type,omitempty"` // Agent Plugins 规范：stdio、streamable-http、sse
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	Cwd     string            `json:"cwd,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

type FileConfig struct {
	MCPServers map[string]ServerConfig `json:"mcpServers"`
}

type Tool struct {
	Server      string
	Name        string
	SafeName    string
	Description string
	InputSchema map[string]any
}

type Client struct {
	Name    string
	Root    string
	Tools   []Tool
	mu      sync.Mutex
	session *mcp.ClientSession
	closed  bool
}

var safeRE = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func SafeFunctionName(server, tool string) string {
	raw := "mcp__" + server + "__" + tool
	s := safeRE.ReplaceAllString(raw, "_")
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

// LoadConfig 读取工作区里的 .mcp.json 或 .badseed/mcp.json（Claude / Codex 风格）。
func LoadConfig(root string) (FileConfig, error) {
	var cfg FileConfig
	for _, rel := range []string{".mcp.json", ".badseed/mcp.json"} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if st, err := os.Lstat(full); err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			continue
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return FileConfig{}, fmt.Errorf("%s 解析失败：%w", rel, err)
		}
		return cfg, nil
	}
	return cfg, nil
}

// NormalizeType 统一 MCP 传输类型写法；空值按 Agent Plugins 约定视为 stdio。
func NormalizeType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "stdio":
		return "stdio"
	case "http", "streamable-http":
		return "streamable-http"
	case "sse":
		return "sse"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

// ValidateHeaders 拦截会破坏 HTTP 头结构的名称与值。
func ValidateHeaders(headers map[string]string) error {
	for k, v := range headers {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, "\r\n: \t") {
			return errors.New("请求头名称不合法")
		}
		if strings.ContainsAny(v, "\r\n") {
			return errors.New("请求头内容不能包含换行")
		}
	}
	return nil
}

// ValidateServerConfig 校验一个 MCP Server 配置，供插件保存、导入与启动共用。
func ValidateServerConfig(cfg ServerConfig) error {
	typ := NormalizeType(cfg.Type)
	if err := ValidateHeaders(cfg.Headers); err != nil {
		return err
	}
	switch typ {
	case "stdio":
		if strings.TrimSpace(cfg.Command) == "" {
			return errors.New("stdio MCP 缺少 command")
		}
	case "streamable-http", "sse":
		u := strings.TrimSpace(cfg.URL)
		if u == "" {
			return fmt.Errorf("%s MCP 缺少 url", typ)
		}
		if err := safehttp.ValidPublicURL(u); err != nil {
			return fmt.Errorf("%s MCP 地址不允许：%w", typ, err)
		}
	default:
		return fmt.Errorf("不支持的 MCP 传输类型「%s」，仅支持 stdio、streamable-http、sse", typ)
	}
	return nil
}

// BrowserMCPStatus 返回内置浏览器 MCP 的可用状态，供工作区运行状态与能力自检展示。
type BrowserMCPStatus struct {
	Enabled     bool   `json:"enabled"`
	Available   bool   `json:"available"`
	Command     string `json:"command"`
	BrowsersDir string `json:"browsers_dir,omitempty"`
	Error       string `json:"error,omitempty"`
}

func browserMCPConfig() (string, string, string) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("BS_BROWSER_MCP")))
	cmd := strings.TrimSpace(os.Getenv("BS_BROWSER_MCP_COMMAND"))
	defaultCmd := false
	if cmd == "" {
		cmd = "playwright-mcp"
		defaultCmd = true
	}
	browsersDir := strings.TrimSpace(os.Getenv("BS_PLAYWRIGHT_BROWSERS_PATH"))
	if browsersDir == "" {
		browsersDir = "/usr/local/share/ms-playwright"
	}
	_ = defaultCmd
	return mode, cmd, browsersDir
}

func BrowserStatus() BrowserMCPStatus {
	mode, cmd, browsersDir := browserMCPConfig()
	st := BrowserMCPStatus{Enabled: mode != "off" && mode != "0" && mode != "false" && mode != "no", Command: cmd, BrowsersDir: browsersDir}
	if !st.Enabled {
		return st
	}
	path, err := exec.LookPath(cmd)
	if err != nil {
		st.Error = "未找到 " + cmd + "（可通过 BS_BROWSER_MCP_COMMAND 指定）"
		return st
	}
	st.Available = true
	st.Command = path
	return st
}

// BuiltinWorkspaceServers 返回内置的官方 MCP Server 配置（当前为 Playwright MCP 浏览器）。
// 默认自动启用；BS_BROWSER_MCP=off 可关闭，BS_BROWSER_MCP_COMMAND / BS_PLAYWRIGHT_BROWSERS_PATH 可覆盖路径。
// 工作区或插件同名配置优先，不重复启动。
func BuiltinWorkspaceServers(root string) (map[string]ServerConfig, []string) {
	mode, cmd, browsersDir := browserMCPConfig()
	if mode == "off" || mode == "0" || mode == "false" || mode == "no" {
		return nil, nil
	}
	if _, err := exec.LookPath(cmd); err != nil {
		if mode == "on" || mode == "1" || mode == "true" || mode == "yes" || strings.TrimSpace(os.Getenv("BS_BROWSER_MCP_COMMAND")) != "" {
			return nil, []string{"内置浏览器 MCP 不可用：未找到 " + cmd + "（可设置 BS_BROWSER_MCP_COMMAND）"}
		}
		return nil, nil
	}
	outDir := filepath.Join(root, "browser-output")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, []string{"内置浏览器 MCP 输出目录创建失败：" + err.Error()}
	}
	args := []string{"--headless", "--browser", "chromium", "--isolated", "--ignore-roots", "--no-sandbox", "--console-level", "error", "--output-dir", outDir}
	// 浏览器的崩溃报告、NSS 证书库等运行数据放进沙箱的临时 /tmp，不污染用户工作区；
	// --isolated 的浏览器配置本身也会在进程退出时清理。
	env := map[string]string{"PLAYWRIGHT_BROWSERS_PATH": browsersDir, "HOME": "/tmp"}
	return map[string]ServerConfig{
		"browser": {Type: "stdio", Command: cmd, Args: args, Env: env},
	}, nil
}

// LoadPluginConfigs 读取工作区 .badseed/plugins/<plugin>/mcp.json（Agent Plugins 1.0 标准），
// 把各插件声明的 MCP Server 合并进工作区 MCP 配置；${PLUGIN_ROOT}、${PLUGIN_DATA} 按规范展开。
func LoadPluginConfigs(root string) (map[string]ServerConfig, []string) {
	out := map[string]ServerConfig{}
	errs := []string{}
	base := filepath.Join(root, ".badseed", "plugins")
	ents, err := os.ReadDir(base)
	if err != nil {
		return out, errs
	}
	for _, ent := range ents {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		pluginName := ent.Name()
		pluginRoot := filepath.Join(base, pluginName)
		cfgPath := filepath.Join(pluginRoot, "mcp.json")
		st, lerr := os.Lstat(cfgPath)
		if lerr != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			continue
		}
		raw, rerr := os.ReadFile(cfgPath)
		if rerr != nil || len(raw) > 128<<10 {
			errs = append(errs, "插件 "+pluginName+" 的 mcp.json 无法读取或过大")
			continue
		}
		var fc FileConfig
		if jerr := json.Unmarshal(raw, &fc); jerr != nil {
			errs = append(errs, "插件 "+pluginName+" 的 mcp.json 解析失败："+jerr.Error())
			continue
		}
		dataDir := filepath.Join(root, ".badseed", "plugin-data", pluginName)
		_ = os.MkdirAll(dataDir, 0o755)
		dataAbs, _ := filepath.Abs(dataDir)
		rootAbs, _ := filepath.Abs(pluginRoot)
		cfgValues := loadSavedPluginConfig(dataDir)
		missingCfg := map[string]bool{}
		expand := func(v string) string {
			v = strings.ReplaceAll(v, "${PLUGIN_ROOT}", rootAbs)
			v = strings.ReplaceAll(v, "${PLUGIN_DATA}", dataAbs)
			if len(cfgValues) == 0 {
				return v
			}
			return pluginConfigPlaceholderRE.ReplaceAllStringFunc(v, func(m string) string {
				sub := pluginConfigPlaceholderRE.FindStringSubmatch(m)
				if len(sub) != 2 {
					return m
				}
				if val, ok := cfgValues[sub[1]]; ok {
					return val
				}
				missingCfg[sub[1]] = true
				return m
			})
		}
		for server, sc := range fc.MCPServers {
			sc.Type = NormalizeType(sc.Type)
			if err := ValidateHeaders(sc.Headers); err != nil {
				errs = append(errs, "插件 "+pluginName+" 的 MCP「"+server+"」请求头不合法："+err.Error())
				continue
			}
			if sc.Headers != nil {
				headers := map[string]string{}
				for k, v := range sc.Headers {
					headers[k] = expand(v)
				}
				sc.Headers = headers
			}
			switch sc.Type {
			case "stdio":
				sc.Command = strings.TrimSpace(expand(sc.Command))
				if sc.Command == "" {
					errs = append(errs, "插件 "+pluginName+" 的 MCP「"+server+"」缺少 command")
					continue
				}
				if strings.HasPrefix(sc.Command, "./") || strings.HasPrefix(sc.Command, "../") {
					sc.Command = filepath.Clean(filepath.Join(rootAbs, sc.Command))
				}
				for i := range sc.Args {
					sc.Args[i] = expand(sc.Args[i])
				}
				if sc.Env != nil {
					env := map[string]string{}
					for k, v := range sc.Env {
						env[k] = expand(v)
					}
					sc.Env = env
				}
				if cwd := strings.TrimSpace(sc.Cwd); cwd != "" {
					cwd = expand(cwd)
					if !filepath.IsAbs(cwd) {
						cwd = filepath.Join(rootAbs, cwd)
					}
					sc.Cwd = filepath.Clean(cwd)
				} else {
					sc.Cwd = rootAbs
				}
			case "streamable-http", "sse":
				sc.URL = strings.TrimSpace(expand(sc.URL))
				if sc.URL == "" {
					errs = append(errs, "插件 "+pluginName+" 的 MCP「"+server+"」缺少 url")
					continue
				}
				if err := safehttp.ValidPublicURL(sc.URL); err != nil {
					errs = append(errs, "插件 "+pluginName+" 的 MCP「"+server+"」地址不允许："+err.Error())
					continue
				}
			default:
				errs = append(errs, "插件 "+pluginName+" 的 MCP「"+server+"」不支持的传输类型："+sc.Type)
				continue
			}
			key := pluginName + "__" + server
			if _, exists := out[key]; !exists {
				out[key] = sc
			}
		}
		for k := range missingCfg {
			errs = append(errs, "插件 "+pluginName+" 的配置缺少 "+k+"（请到设置 → 插件配置填写）")
		}
	}
	return out, errs
}

var pluginConfigPlaceholderRE = regexp.MustCompile(`\$\{config\.([A-Za-z0-9_.-]+)\}`)

// loadSavedPluginConfig 读取设置页保存的插件配置；只把简单标量展开进 mcp.json 占位符。
func loadSavedPluginConfig(dataDir string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(filepath.Join(dataDir, "config.json"))
	if err != nil || len(raw) == 0 || len(raw) > 128<<10 {
		return out
	}
	var file struct {
		Values map[string]any `json:"values"`
	}
	if json.Unmarshal(raw, &file) != nil {
		return out
	}
	for k, v := range file.Values {
		switch val := v.(type) {
		case string:
			out[k] = val
		case bool, float64, int, int64:
			out[k] = fmt.Sprint(val)
		}
	}
	return out
}

type headerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

func (h headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r2 := req.Clone(req.Context())
	for k, v := range h.headers {
		r2.Header.Set(k, v)
	}
	return h.base.RoundTrip(r2)
}

// withHeaders 给 SDK 的 HTTP 客户端附加自定义请求头（如 Authorization），不改变原有 Transport 的 SSRF 防护。
func withHeaders(hc *http.Client, headers map[string]string) *http.Client {
	if len(headers) == 0 {
		return hc
	}
	cp := *hc
	base := cp.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	cp.Transport = headerRoundTripper{base: base, headers: headers}
	return &cp
}

func schemaMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok && m != nil {
		return m
	}
	if v != nil {
		if raw, err := json.Marshal(v); err == nil {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil && m != nil {
				return m
			}
		}
	}
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

// Start 按配置连接 MCP Server，完成 initialize 和 tools/list。
func Start(root, name string, cfg ServerConfig, timeout time.Duration) (*Client, error) {
	return startWithHTTPClient(root, name, cfg, timeout, nil)
}

// startWithHTTPClient 允许测试注入本地 HTTP 客户端；正式调用传 nil，远程 MCP 强制走 safehttp。
func startWithHTTPClient(root, name string, cfg ServerConfig, timeout time.Duration, customHTTP *http.Client) (*Client, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	typ := NormalizeType(cfg.Type)
	cfg.Type = typ
	if err := ValidateHeaders(cfg.Headers); err != nil {
		return nil, err
	}
	var transport mcp.Transport
	switch typ {
	case "stdio":
		if strings.TrimSpace(cfg.Command) == "" {
			return nil, errors.New("缺少 command")
		}
		extra := make([]string, 0, len(cfg.Env))
		for k, v := range cfg.Env {
			if strings.ContainsAny(k, "=\x00") || k == "" {
				continue
			}
			extra = append(extra, k+"="+v)
		}
		// MCP Server 来自工作区可配置的 .mcp.json，必须与工作区命令同样运行在沙箱里，
		// 只给最小环境变量，不继承服务端密钥。这里用 Background 上下文，避免初始化超时连带杀掉长期会话。
		cmd, _ := workspace.SandboxedCommand(context.Background(), root, cfg.Command, cfg.Args, extra)
		cmd.Dir = root
		if cwd := strings.TrimSpace(cfg.Cwd); cwd != "" {
			if rel, err := filepath.Rel(root, cwd); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				cmd.Dir = cwd
			}
		}
		cmd.Stderr = io.Discard
		transport = &mcp.CommandTransport{Command: cmd}
	case "streamable-http", "sse":
		u := strings.TrimSpace(cfg.URL)
		if u == "" {
			return nil, fmt.Errorf("%s MCP 缺少 url", typ)
		}
		hc := customHTTP
		if hc == nil {
			if err := safehttp.ValidPublicURL(u); err != nil {
				return nil, fmt.Errorf("MCP 地址不允许：%w", err)
			}
			// 不设总超时（SSE 长连接会一直读），单次连接/响应头超时由 safehttp 控制。
			hc = safehttp.NewClient(0)
		}
		hc = withHeaders(hc, cfg.Headers)
		if typ == "streamable-http" {
			transport = &mcp.StreamableClientTransport{Endpoint: u, HTTPClient: hc, DisableStandaloneSSE: true}
		} else {
			transport = &mcp.SSEClientTransport{Endpoint: u, HTTPClient: hc}
		}
	default:
		return nil, fmt.Errorf("不支持的 MCP 传输类型「%s」，仅支持 stdio、streamable-http、sse", typ)
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	sdkClient := mcp.NewClient(&mcp.Implementation{Name: "badseed-workspace", Version: version.Version}, nil)
	// 固定到广泛部署的 2025-06-18 规范，避免 SDK 默认走最新的 server/discover 握手时，
	// 旧版 Server 不识新方法而静默不响应。
	session, err := sdkClient.Connect(ctx, transport, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	if err != nil {
		return nil, fmt.Errorf("initialize 失败：%w", err)
	}
	res, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("tools/list 失败：%w", err)
	}
	c := &Client{Name: name, Root: root, session: session}
	for _, t := range res.Tools {
		if t == nil || t.Name == "" {
			continue
		}
		desc := t.Description
		if desc == "" {
			desc = name + " MCP 工具"
		}
		c.Tools = append(c.Tools, Tool{
			Server: name, Name: t.Name, SafeName: SafeFunctionName(name, t.Name),
			Description: "[" + name + " MCP] " + desc, InputSchema: schemaMap(t.InputSchema),
		})
		if len(c.Tools) >= 40 {
			break
		}
	}
	return c, nil
}

func (c *Client) CallTool(ctx context.Context, toolName string, args map[string]any) (string, error) {
	c.mu.Lock()
	session, closed := c.session, c.closed
	c.mu.Unlock()
	if closed || session == nil {
		return "", errors.New("MCP 客户端已关闭")
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: args})
	if err != nil {
		return "", err
	}
	parts := make([]string, 0, len(res.Content))
	for i, content := range res.Content {
		switch v := content.(type) {
		case *mcp.TextContent:
			if v.Text != "" {
				parts = append(parts, v.Text)
			}
		case *mcp.ImageContent:
			data, derr := decodeMCPBase64(v.Data)
			if derr != nil {
				parts = append(parts, "[图片解析失败："+derr.Error()+"]")
				continue
			}
			if len(data) > 12<<20 {
				parts = append(parts, fmt.Sprintf("[图片过大，已忽略：%d KB]", len(data)/1024))
				continue
			}
			rel, serr := c.saveMCPImage(i, data, v.MIMEType)
			if serr != nil {
				parts = append(parts, "[图片保存失败："+serr.Error()+"]")
				continue
			}
			parts = append(parts, fmt.Sprintf("[图片已保存：%s（%d KB）]", rel, len(data)/1024))
		default:
			if raw, merr := json.Marshal(content); merr == nil {
				parts = append(parts, string(raw))
			}
		}
	}
	text := strings.Join(parts, "\n")
	if text == "" && res.StructuredContent != nil {
		if raw, merr := json.Marshal(res.StructuredContent); merr == nil {
			text = string(raw)
		}
	}
	if res.IsError {
		if text == "" {
			text = "MCP 工具返回错误"
		}
		return "", errors.New(text)
	}
	return text, nil
}

func decodeMCPBase64(raw []byte) ([]byte, error) {
	// MCP Go SDK 的 ImageContent.Data 已经是解码后的原始字节；这里只兼容 data URI 字面量。
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, "data:") {
		if i := strings.IndexByte(s, ','); i >= 0 {
			return base64.StdEncoding.DecodeString(strings.TrimSpace(s[i+1:]))
		}
	}
	if len(raw) == 0 {
		return nil, errors.New("空图片数据")
	}
	return raw, nil
}
func imageExtForMIME(mime string) string {
	m := strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0]))
	switch m {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	default:
		return ".png"
	}
}

// saveMCPImage 把 MCP 返回的图片内容落到工作区可见产物目录，避免 base64 撑爆模型上下文。
func (c *Client) saveMCPImage(idx int, data []byte, mime string) (string, error) {
	if strings.TrimSpace(c.Root) == "" {
		return "", errors.New("工作区目录为空")
	}
	relDir := "browser-output"
	if c.Name != "browser" {
		relDir = filepath.Join("mcp-output", safeRE.ReplaceAllString(c.Name, "_"))
	}
	dir := filepath.Join(c.Root, relDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("capture-%d-%d%s", time.Now().UnixNano(), idx, imageExtForMIME(mime))
	full := filepath.Join(dir, name)
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return "", err
	}
	rel, err := filepath.Rel(c.Root, full)
	if err != nil {
		return filepath.ToSlash(full), nil
	}
	return filepath.ToSlash(rel), nil
}

func (c *Client) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	session := c.session
	c.session = nil
	c.mu.Unlock()
	if session != nil {
		_ = session.Close()
	}
}
