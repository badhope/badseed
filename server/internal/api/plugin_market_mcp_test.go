package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"badseed.local/internal/agentplugin"
	"badseed.local/internal/mcpclient"
	"badseed.local/internal/workspace"
)

func buildPluginZipForTest(t *testing.T, manifest string, skillPath, skill string, extra map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("plugin.json")
	_, _ = w.Write([]byte(manifest))
	w, _ = zw.Create(skillPath)
	_, _ = w.Write([]byte(skill))
	for p, raw := range extra {
		w, _ = zw.Create(p)
		_, _ = w.Write(raw)
	}
	_ = zw.Close()
	return buf.Bytes()
}

func postMultipartZip(t *testing.T, a *API, tok string, zipData []byte) *httptest.ResponseRecorder {
	t.Helper()
	var upload bytes.Buffer
	mw := multipart.NewWriter(&upload)
	fw, _ := mw.CreateFormFile("file", "plugin.zip")
	_, _ = fw.Write(zipData)
	_ = mw.Close()
	return reqToken(a, http.MethodPost, "/api/specialty-market/import", tok, &upload, mw.FormDataContentType())
}

func TestPluginMarketCatalogChecksumSignaturePermissions(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")

	// 默认禁止把目录源指向内网地址（safehttp 防 SSRF）
	rec := reqToken(a, http.MethodPost, "/api/plugin-market/sources", tok, strings.NewReader(`{"name":"内网","url":"http://127.0.0.1:9/catalog.json"}`), "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "不允许") {
		t.Fatalf("内网目录源应被拒绝：%d %s", rec.Code, rec.Body.String())
	}

	skill1 := "---\nname: market-demo\ndescription: 目录插件演示\n---\n\n# 目录插件\n1. 执行演示任务"
	manifest1 := `{"$schema":"` + agentplugin.SchemaV1 + `","name":"market-demo","version":"1.0.0","description":"目录里的 Agent Plugins 示例","author":{"name":"Alice"},"permissions":{"files":true}}`
	zip1 := buildPluginZipForTest(t, manifest1, "skills/market-demo/SKILL.md", skill1, nil)

	skill2 := "---\nname: market-demo\ndescription: 目录插件演示（含 MCP）\n---\n\n# 目录插件 2\n1. 调用 MCP"
	manifest2 := `{"$schema":"` + agentplugin.SchemaV1 + `","name":"market-demo","version":"2.0.0","description":"目录里的 Agent Plugins 示例","author":{"name":"Alice"},"permissions":{"files":true,"mcp":true,"network":true}}`
	mcpJSON := []byte(`{"mcpServers":{"remote":{"type":"streamable-http","url":"https://example.com/mcp"}}}`)
	zip2 := buildPluginZipForTest(t, manifest2, "skills/market-demo/SKILL.md", skill2, map[string][]byte{"mcp.json": mcpJSON})

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(data []byte) string { return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data)) }
	mode := "ok"
	var active string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			data := zip1
			ver := "1.0.0"
			checksum := sha256Checksum(data)
			sig := sign(data)
			extra := map[string]any{}
			if mode == "v2" || mode == "badsig" || mode == "badsum" {
				data = zip2
				ver = "2.0.0"
				checksum = sha256Checksum(data)
				sig = sign(data)
				extra["permissions"] = map[string]any{"files": true, "mcp": true, "network": true}
			}
			if mode == "badsig" {
				other := []byte("not the plugin zip")
				sig = sign(other)
			}
			if mode == "badsum" {
				checksum = sha256Checksum([]byte("tampered"))
			}
			entry := map[string]any{
				"name": "market-demo", "title": "目录演示", "description": "目录里的 Agent Plugins 示例",
				"author": "Alice", "version": ver, "compatible_version": ">=1.0.0", "category": "效率",
				"tags": []string{"演示"}, "download_url": "/" + ver + ".zip", "checksum": checksum, "signature": sig,
			}
			for k, v := range extra {
				entry[k] = v
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"schema_version": 1, "plugins": []any{entry}})
		case "/1.0.0.zip":
			_, _ = w.Write(zip1)
		case "/2.0.0.zip":
			_, _ = w.Write(zip2)
		default:
			http.NotFound(w, r)
		}
	})
	ts := httptest.NewServer(handler)
	defer ts.Close()
	active = ts.URL + "/catalog.json"
	a.pluginMarketHTTP = ts.Client()

	// 添加目录源
	body := `{"name":"测试目录","url":"` + active + `","public_key":"` + base64.StdEncoding.EncodeToString(pub) + `"}`
	rec = reqToken(a, http.MethodPost, "/api/plugin-market/sources", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("添加目录源失败：%d %s", rec.Code, rec.Body.String())
	}
	var added struct {
		Source struct {
			ID string `json:"id"`
		} `json:"source"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &added); err != nil || added.Source.ID == "" {
		t.Fatalf("目录源返回异常：%s", rec.Body.String())
	}
	sourceID := added.Source.ID

	type marketResp struct {
		Sources []struct {
			ID          string `json:"id"`
			PluginCount int    `json:"plugin_count"`
			Error       string `json:"error"`
		} `json:"sources"`
		Plugins []struct {
			Name               string   `json:"name"`
			Version            string   `json:"version"`
			Compatible         bool     `json:"compatible"`
			Installed          bool     `json:"installed"`
			InstalledVersion   string   `json:"installed_version"`
			UpdateAvailable    bool     `json:"update_available"`
			PermissionKeys     []string `json:"permission_keys"`
			InstalledPermsKeys []string `json:"installed_permission_keys"`
		} `json:"plugins"`
		Installed []struct {
			Name       string `json:"name"`
			Version    string `json:"version"`
			SourceName string `json:"source_name"`
		} `json:"installed"`
	}
	getMarket := func() marketResp {
		rec := reqToken(a, http.MethodGet, "/api/plugin-market", tok, nil, "")
		if rec.Code != 200 {
			t.Fatalf("读取插件市场失败：%d %s", rec.Code, rec.Body.String())
		}
		var out marketResp
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("插件市场响应解析失败：%v %s", err, rec.Body.String())
		}
		return out
	}
	m := getMarket()
	if len(m.Sources) != 1 || m.Sources[0].PluginCount != 1 || m.Sources[0].Error != "" || len(m.Plugins) != 1 {
		t.Fatalf("目录浏览异常：%+v", m)
	}
	if m.Plugins[0].Name != "market-demo" || !m.Plugins[0].Compatible || m.Plugins[0].Installed {
		t.Fatalf("目录条目状态异常：%+v", m.Plugins[0])
	}

	// 未确认权限返回 409
	rec = reqToken(a, http.MethodPost, "/api/plugin-market/install", tok, strings.NewReader(`{"source_id":"`+sourceID+`","name":"market-demo"}`), "application/json")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), `"confirm_permissions_required":true`) || !strings.Contains(rec.Body.String(), `"files"`) {
		t.Fatalf("未确认权限应返回 409 权限提示：%d %s", rec.Code, rec.Body.String())
	}
	// 确认后安装 v1
	rec = reqToken(a, http.MethodPost, "/api/plugin-market/install", tok, strings.NewReader(`{"source_id":"`+sourceID+`","name":"market-demo","confirm_permissions":true}`), "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"signature_verified":true`) || !strings.Contains(rec.Body.String(), `"updated":false`) {
		t.Fatalf("安装目录插件失败：%d %s", rec.Code, rec.Body.String())
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	if pkg, err := loadCustomPlugin(root, "market-demo"); err != nil || pkg.Manifest.Version != "1.0.0" || pkg.MCPCount != 0 {
		t.Fatalf("安装后的插件包异常：%+v %v", pkg, err)
	}
	m = getMarket()
	if len(m.Installed) != 1 || !m.Plugins[0].Installed || m.Plugins[0].InstalledVersion != "1.0.0" || m.Plugins[0].UpdateAvailable || m.Plugins[0].InstalledPermsKeys == nil {
		t.Fatalf("安装后目录状态异常：%+v", m)
	}

	// 删除目录源不卸载已安装插件
	rec = reqToken(a, http.MethodDelete, "/api/plugin-market/sources/"+sourceID, tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("删除目录源失败：%d %s", rec.Code, rec.Body.String())
	}
	if _, err := loadCustomPlugin(root, "market-demo"); err != nil {
		t.Fatalf("删除目录源不应卸载本地插件：%v", err)
	}
	m = getMarket()
	if len(m.Sources) != 0 || len(m.Plugins) != 0 || len(m.Installed) != 1 {
		t.Fatalf("删除目录源后已安装插件应保留：%+v", m)
	}

	// 重新添加目录，切到 v2，升级前提示新增 MCP/网络权限
	rec = reqToken(a, http.MethodPost, "/api/plugin-market/sources", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("重新添加目录源失败：%d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &added)
	sourceID = added.Source.ID
	mode = "v2"
	m = getMarket()
	if len(m.Plugins) != 1 || !m.Plugins[0].UpdateAvailable || m.Plugins[0].Version != "2.0.0" {
		t.Fatalf("升级提示异常：%+v", m)
	}
	rec = reqToken(a, http.MethodPost, "/api/plugin-market/install", tok, strings.NewReader(`{"source_id":"`+sourceID+`","name":"market-demo"}`), "application/json")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), `"mcp"`) || !strings.Contains(rec.Body.String(), `"network"`) {
		t.Fatalf("升级权限变化应提示新增权限：%d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodPost, "/api/plugin-market/install", tok, strings.NewReader(`{"source_id":"`+sourceID+`","name":"market-demo","confirm_permissions":true}`), "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"updated":true`) || !strings.Contains(rec.Body.String(), `"previous_version":"1.0.0"`) {
		t.Fatalf("升级插件失败：%d %s", rec.Code, rec.Body.String())
	}
	cfg, errs := mcpclient.LoadPluginConfigs(root)
	if len(errs) != 0 || cfg["market-demo__remote"].Type != "streamable-http" || !strings.Contains(cfg["market-demo__remote"].URL, "example.com") {
		t.Fatalf("升级后的 MCP 配置未加载：%+v errs=%v", cfg, errs)
	}

	// 篡改包（checksum 不匹配）与签名错误必须拒绝
	mode = "badsum"
	rec = reqToken(a, http.MethodPost, "/api/plugin-market/install", tok, strings.NewReader(`{"source_id":"`+sourceID+`","name":"market-demo","confirm_permissions":true}`), "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "checksum") {
		t.Fatalf("checksum 篡改应被拒绝：%d %s", rec.Code, rec.Body.String())
	}
	mode = "badsig"
	rec = reqToken(a, http.MethodPost, "/api/plugin-market/install", tok, strings.NewReader(`{"source_id":"`+sourceID+`","name":"market-demo","confirm_permissions":true}`), "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "签名") {
		t.Fatalf("签名错误应被拒绝：%d %s", rec.Code, rec.Body.String())
	}

	// 卸载（走现有专项删除入口，同步清理目录安装记录）
	rec = reqToken(a, http.MethodDelete, "/api/specialty-market/plugins/market-demo", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("卸载插件失败：%d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".badseed", "plugins", "market-demo")); !os.IsNotExist(err) {
		t.Fatalf("卸载后插件目录仍存在")
	}
	mode = "ok"
	m = getMarket()
	if len(m.Installed) != 0 || m.Plugins[0].Installed {
		t.Fatalf("卸载后状态未清理：%+v", m)
	}
}

func TestPluginConfigSchemaAndMCPPlaceholderExpansion(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	manifest := `{
  "$schema":"` + agentplugin.SchemaV1 + `",
  "name":"cfg-demo","version":"1.0.0","description":"带配置表单的插件",
  "permissions":{"files":true,"scripts":true,"mcp":true},
  "config_schema":{
    "type":"object",
    "properties":{
      "api_key":{"type":"string","title":"API Key","description":"上游密钥","format":"password"},
      "endpoint":{"type":"string","title":"服务地址","default":"https://api.example.com"}
    },
    "required":["api_key"]
  }
}`
	skill := "---\nname: cfg-demo\ndescription: 带配置表单的插件\n---\n\n按配置调用服务。"
	mcpJSON := []byte(`{"mcpServers":{"demo":{"type":"stdio","command":"python3","args":["server.py","--endpoint","${config.endpoint}"],"env":{"API_KEY":"${config.api_key}"}}}}`)
	zipData := buildPluginZipForTest(t, manifest, "skills/cfg-demo/SKILL.md", skill, map[string][]byte{"mcp.json": mcpJSON})
	rec := postMultipartZip(t, a, tok, zipData)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "config_schema") || !strings.Contains(rec.Body.String(), `"permission_keys"`) {
		t.Fatalf("导入带配置插件失败：%d %s", rec.Code, rec.Body.String())
	}

	rec = reqToken(a, http.MethodGet, "/api/plugin-configs", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "cfg-demo") || !strings.Contains(rec.Body.String(), "API Key") {
		t.Fatalf("配置列表异常：%d %s", rec.Code, rec.Body.String())
	}
	// 缺少必填字段被 JSON Schema 拒绝
	rec = reqToken(a, http.MethodPut, "/api/plugin-configs/cfg-demo", tok, strings.NewReader(`{"values":{"endpoint":"https://api.example.com"}}`), "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "Schema") {
		t.Fatalf("缺少必填配置应被拒绝：%d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodPut, "/api/plugin-configs/cfg-demo", tok, strings.NewReader(`{"values":{"api_key":"sk-test-123","endpoint":"https://api.example.com/v1"}}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("保存插件配置失败：%d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodGet, "/api/plugin-configs/cfg-demo", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "sk-test-123") {
		t.Fatalf("读取插件配置异常：%d %s", rec.Code, rec.Body.String())
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	cfg, errs := mcpclient.LoadPluginConfigs(root)
	if len(errs) != 0 {
		t.Fatalf("MCP 配置不应有错误：%v", errs)
	}
	sc := cfg["cfg-demo__demo"]
	if len(sc.Args) != 3 || sc.Args[1] != "--endpoint" || sc.Args[2] != "https://api.example.com/v1" || sc.Env["API_KEY"] != "sk-test-123" {
		t.Fatalf("MCP 配置占位符未展开：%+v", sc)
	}
}

func TestSkillsStateImportAndProjectOverride(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	type skillsResp struct {
		Skills []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Enabled     bool   `json:"enabled"`
			Source      string `json:"source"`
		} `json:"skills"`
		DisabledCount int `json:"disabled_count"`
		RoleTemplates []struct {
			ID     string   `json:"id"`
			Skills []string `json:"skills"`
		} `json:"role_templates"`
	}
	getSkills := func(query string) skillsResp {
		rec := reqToken(a, http.MethodGet, "/api/skills"+query, tok, nil, "")
		if rec.Code != 200 {
			t.Fatalf("读取技能失败：%d %s", rec.Code, rec.Body.String())
		}
		var out skillsResp
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("技能响应解析失败：%v", err)
		}
		return out
	}
	sr := getSkills("")
	foundCodeReview, foundData := false, false
	for _, s := range sr.Skills {
		if s.Name == "code-review" && s.Enabled && s.Source == "builtin" {
			foundCodeReview = true
		}
		if s.Name == "data-analysis" {
			foundData = true
		}
	}
	if !foundCodeReview || !foundData || len(sr.RoleTemplates) < 4 {
		t.Fatalf("内置技能或角色模板缺失：review=%v data=%v roles=%d", foundCodeReview, foundData, len(sr.RoleTemplates))
	}

	// 全局停用 code-review
	rec := reqToken(a, http.MethodPut, "/api/skills/code-review/state", tok, strings.NewReader(`{"enabled":false}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("停用技能失败：%d %s", rec.Code, rec.Body.String())
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	for _, s := range workspace.EnabledSkills(root) {
		if s.Name == "code-review" {
			t.Fatalf("停用后智能体仍会加载 code-review")
		}
	}
	if got := getSkills(""); got.DisabledCount != 1 {
		t.Fatalf("全局停用计数异常：%+v", got)
	}

	// 新建项目：项目技能独立，code-review 在项目中仍启用
	rec = reqToken(a, http.MethodPost, "/api/projects", tok, strings.NewReader(`{"name":"技能项目"}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建项目失败：%d %s", rec.Code, rec.Body.String())
	}
	var proj struct {
		Project struct {
			ID string `json:"id"`
		} `json:"project"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &proj)
	pid := proj.Project.ID
	if pid == "" {
		t.Fatalf("项目 ID 为空：%s", rec.Body.String())
	}
	ps := getSkills("?project_id=" + pid)
	projReview := false
	for _, s := range ps.Skills {
		if s.Name == "code-review" && s.Enabled {
			projReview = true
		}
	}
	if !projReview {
		t.Fatalf("项目级技能不应被全局停用影响：%+v", ps.Skills)
	}

	// 导入标准 SKILL.md（全局），再在项目里覆盖同名技能
	globalSkill := "---\nname: my-skill\ndescription: 全局版本技能\n---\n\n## 步骤\n1. 全局执行"
	rec = reqToken(a, http.MethodPost, "/api/skills/import", tok, strings.NewReader(`{"content":`+mustJSONString(globalSkill)+`}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("导入 SKILL.md 失败：%d %s", rec.Code, rec.Body.String())
	}
	projectSkill := "---\nname: my-skill\ndescription: 项目覆盖版本\n---\n\n## 步骤\n1. 项目执行"
	rec = reqToken(a, http.MethodPost, "/api/skills/import?project_id="+pid, tok, strings.NewReader(`{"content":`+mustJSONString(projectSkill)+`}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("项目导入 SKILL.md 失败：%d %s", rec.Code, rec.Body.String())
	}
	findDesc := func(q string) string {
		for _, s := range getSkills(q).Skills {
			if s.Name == "my-skill" {
				return s.Description
			}
		}
		return ""
	}
	if findDesc("") != "全局版本技能" || findDesc("?project_id="+pid) != "项目覆盖版本" {
		t.Fatalf("项目覆盖未生效：global=%q project=%q", findDesc(""), findDesc("?project_id="+pid))
	}
	// 项目内停用 my-skill，不影响全局
	rec = reqToken(a, http.MethodPut, "/api/skills/my-skill/state?project_id="+pid, tok, strings.NewReader(`{"enabled":false}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("项目停用技能失败：%d %s", rec.Code, rec.Body.String())
	}
	globEnabled := false
	for _, s := range getSkills("").Skills {
		if s.Name == "my-skill" && s.Enabled {
			globEnabled = true
		}
	}
	if !globEnabled {
		t.Fatalf("项目停用误伤了全局技能")
	}
	if raw, err := workspace.ReadSkill(workspace.Root(a.cfg.DataDir, u.ID), "my-skill"); err != nil || !strings.Contains(raw, "全局版本技能") {
		t.Fatalf("全局 SKILL.md 内容异常：%v %s", err, raw)
	}

	// 非标准 SKILL.md 被拒绝
	rec = reqToken(a, http.MethodPost, "/api/skills/import", tok, strings.NewReader(`{"content":"没有 frontmatter"}`), "application/json")
	if rec.Code != 400 {
		t.Fatalf("非法 SKILL.md 应拒绝：%d %s", rec.Code, rec.Body.String())
	}
}

func mustJSONString(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func mcpTextOf(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if res == nil {
		t.Fatal("MCP 返回为空")
	}
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func TestBadseedMCPServerScopesToolsAndAudit(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	readTok := makeToken(t, st, u, "read")
	tasksTok := makeToken(t, st, u, "tasks")
	fullTok := makeToken(t, st, u, "full")
	root := workspace.Root(a.cfg.DataDir, u.ID)
	if _, err := workspace.Write(root, "mcp-demo.txt", "hello mcp\n第二行\n"); err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateAgentTask(u.ID, "", "MCP 查询演示任务", "mock", "Mock", "auto")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.UpdateAgentTaskStatus(task.ID, "done", "查询结果正常", "", 1)

	ts := httptest.NewServer(a.Handler())
	defer ts.Close()
	endpoint := ts.URL + "/api/mcp"

	// 未登录访问直接 401
	req, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("未鉴权 MCP 请求应返回 401：%d", resp.StatusCode)
	}

	// 反向代理后外部 Host 是公网域名，不应被 SDK 的 localhost Host 检查误拒（403 invalid Host header）。
	proxyReq, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	proxyReq.Host = "bs.badhope.top"
	proxyReq.Header.Set("Authorization", "Bearer "+readTok)
	proxyReq.Header.Set("Content-Type", "application/json")
	proxyReq.Header.Set("Accept", "application/json, text/event-stream")
	proxyResp, err := ts.Client().Do(proxyReq)
	if err != nil {
		t.Fatal(err)
	}
	proxyBody, _ := io.ReadAll(proxyResp.Body)
	_ = proxyResp.Body.Close()
	if proxyResp.StatusCode == 403 && strings.Contains(string(proxyBody), "invalid Host header") {
		t.Fatalf("反向代理公网 Host 被错误拒绝：%d %s", proxyResp.StatusCode, string(proxyBody))
	}

	connect := func(tok string) *mcp.ClientSession {
		client := mcp.NewClient(&mcp.Implementation{Name: "badseed-test-client", Version: "1"}, nil)
		tr := &mcp.StreamableClientTransport{
			Endpoint: endpoint, HTTPClient: ts.Client(), DisableStandaloneSSE: true,
			// 携带与正式 MCP 客户端相同的 Bearer 令牌头
			// SDK 通过 HTTPClient 的 Transport 注入；见下方 authClient。
		}
		_ = tr
		tr2 := &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: bearerClient(ts.Client(), tok), DisableStandaloneSSE: true}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		sess, err := client.Connect(ctx, tr2, nil)
		if err != nil {
			t.Fatalf("连接 Badseed MCP 失败：%v", err)
		}
		t.Cleanup(func() { _ = sess.Close() })
		return sess
	}
	call := func(sess *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("调用 MCP 工具 %s 失败：%v", name, err)
		}
		return res
	}

	// 只读令牌：可列工具、读文件、查任务；写文件被作用域拒绝
	readSess := connect(readTok)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	tools, err := readSess.ListTools(ctx, &mcp.ListToolsParams{})
	cancel()
	if err != nil {
		t.Fatalf("tools/list 失败：%v", err)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"workspace_list", "workspace_read", "workspace_write", "task_list", "task_get", "skill_list"} {
		if !names[want] {
			t.Fatalf("MCP 工具列表缺少 %s：%v", want, names)
		}
	}
	out := mcpTextOf(t, call(readSess, "workspace_read", map[string]any{"path": "mcp-demo.txt"}))
	if !strings.Contains(out, "hello mcp") {
		t.Fatalf("workspace_read 返回异常：%s", out)
	}
	denied := call(readSess, "workspace_write", map[string]any{"path": "mcp-denied.txt", "content": "x"})
	if !denied.IsError || !strings.Contains(mcpTextOf(t, denied), "scope=read") {
		t.Fatalf("只读令牌写工作区应被拒绝：%v %s", denied.IsError, mcpTextOf(t, denied))
	}
	if _, err := os.Stat(filepath.Join(root, "mcp-denied.txt")); !os.IsNotExist(err) {
		t.Fatalf("被拒绝的写入不应落盘")
	}
	listOut := mcpTextOf(t, call(readSess, "task_list", map[string]any{"limit": 5}))
	if !strings.Contains(listOut, task.ID) || !strings.Contains(listOut, "MCP 查询演示任务") {
		t.Fatalf("task_list 返回缺少任务：%s", listOut)
	}
	getOut := mcpTextOf(t, call(readSess, "task_get", map[string]any{"id": task.ID}))
	if !strings.Contains(getOut, "查询结果正常") {
		t.Fatalf("task_get 返回异常：%s", getOut)
	}
	skillsOut := mcpTextOf(t, call(readSess, "skill_list", map[string]any{}))
	if !strings.Contains(skillsOut, "code-review") {
		t.Fatalf("skill_list 返回异常：%s", skillsOut)
	}

	// tasks 令牌：可读任务，但仍不能写工作区
	tasksSess := connect(tasksTok)
	if res := call(tasksSess, "workspace_list", map[string]any{}); res.IsError {
		t.Fatalf("tasks 令牌应允许只读工具：%s", mcpTextOf(t, res))
	}
	if res := call(tasksSess, "workspace_write", map[string]any{"path": "mcp-tasks-denied.txt", "content": "x"}); !res.IsError || !strings.Contains(mcpTextOf(t, res), "full") {
		t.Fatalf("tasks 令牌写工作区应被拒绝：%s", mcpTextOf(t, res))
	}

	// full 令牌：写工作区成功并写入审计
	fullSess := connect(fullTok)
	wrote := call(fullSess, "workspace_write", map[string]any{"path": "mcp-written.txt", "content": "written via mcp\n"})
	if wrote.IsError {
		t.Fatalf("full 令牌写工作区失败：%s", mcpTextOf(t, wrote))
	}
	if raw, err := os.ReadFile(filepath.Join(root, "mcp-written.txt")); err != nil || string(raw) != "written via mcp\n" {
		t.Fatalf("MCP 写入文件内容异常：%v %q", err, string(raw))
	}
	auditFound := false
	for _, row := range st.ListAudit(20) {
		if strings.Contains(row.Action, "MCP 写入工作区文件") && row.Target == "mcp-written.txt" {
			auditFound = true
			break
		}
	}
	if !auditFound {
		t.Fatalf("MCP 写入未写入审计日志：%+v", st.ListAudit(5))
	}
	// 保留目录仍不可写
	if res := call(fullSess, "workspace_write", map[string]any{"path": ".badseed/evil.txt", "content": "x"}); !res.IsError {
		t.Fatalf("MCP 写入 .badseed 应被拒绝")
	}
}

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r2 := req.Clone(req.Context())
	r2.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r2)
}

func bearerClient(c *http.Client, token string) *http.Client {
	cp := *c
	base := cp.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	cp.Transport = bearerTransport{base: base, token: token}
	return &cp
}
