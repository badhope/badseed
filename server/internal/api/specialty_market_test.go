package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"badseed.local/internal/agentplugin"
	"badseed.local/internal/mcpclient"
	"badseed.local/internal/workspace"
)

func TestSpecialtyMarketCreateExportDeleteImport(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")

	body := `{"name":"weekly-report","title":"周报整理","tagline":"把零散记录整理成周报","description":"把一周的工作记录整理成结构化周报","steps":["收集记录","提炼重点","生成周报"],"prompt":"请把用户输入整理成周报，写入 weekly-report.md。","input_label":"本周记录","mcp_json":"{\"mcpServers\":{\"demo\":{\"type\":\"stdio\",\"command\":\"python3\",\"args\":[\"server.py\"]}}}"}`
	rec := reqToken(a, http.MethodPost, "/api/specialty-market/plugins", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建自定义专项失败：%d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		OK     bool           `json:"ok"`
		Plugin map[string]any `json:"plugin"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || !created.OK {
		t.Fatalf("创建返回异常：%s", rec.Body.String())
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	// 文件必须是 Agent Plugins 1.0 / Agent Skills 规范结构
	if raw, err := readRegularLimited(root+"/.badseed/plugins/weekly-report/plugin.json", 64<<10); err != nil || !strings.Contains(string(raw), "agent-plugins.org/schemas/1.0.0/plugin.schema.json") {
		t.Fatalf("plugin.json 不符合 Agent Plugins 规范：%v %s", err, string(raw))
	}
	skills := workspace.DiscoverSkills(root)
	found := false
	for _, sk := range skills {
		if sk.Name == "weekly-report" && strings.Contains(sk.Description, "周报") {
			found = true
		}
	}
	if !found {
		t.Fatalf("自定义专项技能没有被工作区技能发现：%+v", skills)
	}
	mcpCfg, errs := mcpclient.LoadPluginConfigs(root)
	if len(errs) != 0 || mcpCfg["weekly-report__demo"].Type != "stdio" || mcpCfg["weekly-report__demo"].Command != "python3" {
		t.Fatalf("插件 mcp.json 未被加载：%+v errs=%v", mcpCfg, errs)
	}
	if raw, err := readRegularLimited(root+"/.badseed/plugins/weekly-report/mcp.json", 64<<10); err != nil || !strings.Contains(string(raw), agentplugin.MCPSchemaV1) {
		t.Fatalf("mcp.json 应补齐 Agent Plugins $schema：%v %s", err, string(raw))
	}
	// 列表合并进 /api/specialties
	rec = reqToken(a, http.MethodGet, "/api/specialties", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "weekly-report") {
		t.Fatalf("专项列表没有自定义插件：%d %s", rec.Code, rec.Body.String())
	}
	// 导出 ZIP
	rec = reqToken(a, http.MethodGet, "/api/specialty-market/plugins/weekly-report/export", tok, nil, "")
	if rec.Code != 200 || rec.Body.Len() < 100 {
		t.Fatalf("导出插件失败：%d", rec.Code)
	}
	zipData := rec.Body.Bytes()
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		t.Fatalf("导出的不是合法 ZIP：%v", err)
	}
	hasManifest, hasSkill := false, false
	for _, f := range zr.File {
		if f.Name == "plugin.json" {
			hasManifest = true
		}
		if strings.HasPrefix(f.Name, "skills/weekly-report/SKILL.md") {
			hasSkill = true
		}
	}
	if !hasManifest || !hasSkill {
		t.Fatalf("导出包缺少标准文件：%+v", zr.File)
	}
	// 删除后重新导入导出的标准包
	rec = reqToken(a, http.MethodDelete, "/api/specialty-market/plugins/weekly-report", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("删除自定义专项失败：%d %s", rec.Code, rec.Body.String())
	}
	var upload bytes.Buffer
	mw := multipart.NewWriter(&upload)
	fw, _ := mw.CreateFormFile("file", "weekly-report.zip")
	_, _ = fw.Write(zipData)
	_ = mw.Close()
	rec = reqToken(a, http.MethodPost, "/api/specialty-market/import", tok, &upload, mw.FormDataContentType())
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "weekly-report") {
		raw, _ := io.ReadAll(rec.Body)
		t.Fatalf("导入 Agent Plugins 包失败：%d %s", rec.Code, string(raw))
	}
	rec = reqToken(a, http.MethodGet, "/api/specialty-market", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "com.badseed") && !strings.Contains(rec.Body.String(), "weekly-report") {
		t.Fatalf("市场列表异常：%d", rec.Code)
	}
}

func TestSpecialtyImportRejectsUnsafePaths(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("../evil.txt")
	_, _ = w.Write([]byte("x"))
	_ = zw.Close()
	var upload bytes.Buffer
	mw := multipart.NewWriter(&upload)
	fw, _ := mw.CreateFormFile("file", "evil.zip")
	_, _ = fw.Write(buf.Bytes())
	_ = mw.Close()
	rec := reqToken(a, http.MethodPost, "/api/specialty-market/import", tok, &upload, mw.FormDataContentType())
	if rec.Code != 400 {
		t.Fatalf("危险路径应拒绝导入：%d %s", rec.Code, rec.Body.String())
	}
}

func importZipBytes(t *testing.T, a *API, tok string, data []byte) {
	t.Helper()
	var upload bytes.Buffer
	mw := multipart.NewWriter(&upload)
	fw, _ := mw.CreateFormFile("file", "plugin.zip")
	_, _ = fw.Write(data)
	_ = mw.Close()
	rec := reqToken(a, http.MethodPost, "/api/specialty-market/import", tok, &upload, mw.FormDataContentType())
	if rec.Code != 200 {
		t.Fatalf("导入 Agent Plugins 包失败：%d %s", rec.Code, rec.Body.String())
	}
}

func TestSpecialtyEditPreservesImportedMetadata(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	manifest := `{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"ported","version":"2.3.4","description":"导入的插件","author":{"name":"Alice"},"license":"MIT","keywords":["调研","周报"],"extensions":{"org.other":{"keep":true}}}`
	skill := "---\nname: ported\ndescription: Ported skill\nlicense: Apache-2.0\ncompatibility: badseed>=0.1\nmetadata:\n  owner: alice\n---\n\n原始技能正文"
	w, _ := zw.Create("plugin.json")
	_, _ = w.Write([]byte(manifest))
	w, _ = zw.Create("skills/ported/SKILL.md")
	_, _ = w.Write([]byte(skill))
	_ = zw.Close()
	importZipBytes(t, a, tok, buf.Bytes())

	body := `{"title":"改过的专项","tagline":"新说明","steps":["一步"],"prompt":"新的技能说明"}`
	rec := reqToken(a, http.MethodPut, "/api/specialty-market/plugins/ported", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("编辑导入插件失败：%d %s", rec.Code, rec.Body.String())
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	raw, err := readRegularLimited(root+"/.badseed/plugins/ported/plugin.json", 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	m, err := agentplugin.ParseManifest(raw)
	if err != nil {
		t.Fatalf("编辑后 plugin.json 不再合法：%v", err)
	}
	if m.Version != "2.3.4" || m.Author == nil || m.Author.Name != "Alice" || m.License != "MIT" || len(m.Keywords) != 2 {
		t.Fatalf("编辑后丢了导入包的清单元数据：%+v", m)
	}
	if _, ok := m.Extensions["org.other"]; !ok {
		t.Fatalf("编辑后丢了其它平台扩展：%+v", m.Extensions)
	}
	if !strings.Contains(string(m.Extensions["com.badseed"]), "改过的专项") {
		t.Fatalf("平台展示扩展未更新：%s", string(m.Extensions["com.badseed"]))
	}
	sraw, err := readRegularLimited(root+"/.badseed/plugins/ported/skills/ported/SKILL.md", 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	sk, err := agentplugin.ParseSkill(sraw)
	if err != nil {
		t.Fatalf("编辑后 SKILL.md 不再合法：%v", err)
	}
	if sk.License != "Apache-2.0" || sk.Compatibility != "badseed>=0.1" || sk.Metadata["owner"] != "alice" {
		t.Fatalf("编辑后丢了 SKILL.md 可选 frontmatter：%+v", sk)
	}
	if !strings.Contains(sk.Body, "新的技能说明") {
		t.Fatalf("技能正文未更新：%s", sk.Body)
	}
}

func TestSpecialtyImportRejectsDuplicateAndPrivateMCP(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	post := func(zipData []byte) int {
		var upload bytes.Buffer
		mw := multipart.NewWriter(&upload)
		fw, _ := mw.CreateFormFile("file", "plugin.zip")
		_, _ = fw.Write(zipData)
		_ = mw.Close()
		rec := reqToken(a, http.MethodPost, "/api/specialty-market/import", tok, &upload, mw.FormDataContentType())
		return rec.Code
	}
	manifest := `{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"dupcheck"}`
	skill := "---\nname: dupcheck\ndescription: test\n---\nbody"
	// 重复条目（同一路径写两次）必须拒绝，避免解包结果不可预期
	var dupZip bytes.Buffer
	zw := zip.NewWriter(&dupZip)
	w, _ := zw.Create("plugin.json")
	_, _ = w.Write([]byte(manifest))
	w, _ = zw.Create("skills/dupcheck/SKILL.md")
	_, _ = w.Write([]byte(skill))
	w, _ = zw.Create("skills/dupcheck/SKILL.md")
	_, _ = w.Write([]byte(skill + " "))
	_ = zw.Close()
	if code := post(dupZip.Bytes()); code != 400 {
		t.Fatalf("重复文件应拒绝：%d", code)
	}
	// 公网远程 MCP（streamable-http / sse）按 Agent Plugins 规范允许导入
	var remoteZip bytes.Buffer
	zw = zip.NewWriter(&remoteZip)
	w, _ = zw.Create("plugin.json")
	_, _ = w.Write([]byte(manifest))
	w, _ = zw.Create("skills/dupcheck/SKILL.md")
	_, _ = w.Write([]byte(skill))
	w, _ = zw.Create("mcp.json")
	_, _ = w.Write([]byte(`{"mcpServers":{"remote":{"type":"streamable-http","url":"https://example.com/mcp"}}}`))
	_ = zw.Close()
	if code := post(remoteZip.Bytes()); code != 200 {
		t.Fatalf("公网远程 MCP 应允许导入：%d", code)
	}
	// 指向本机/内网的远程 MCP 仍必须在导入时明确拒绝
	privManifest := `{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"privcheck"}`
	privSkill := "---\nname: privcheck\ndescription: test\n---\nbody"
	var privateZip bytes.Buffer
	zw = zip.NewWriter(&privateZip)
	w, _ = zw.Create("plugin.json")
	_, _ = w.Write([]byte(privManifest))
	w, _ = zw.Create("skills/privcheck/SKILL.md")
	_, _ = w.Write([]byte(privSkill))
	w, _ = zw.Create("mcp.json")
	_, _ = w.Write([]byte(`{"mcpServers":{"local":{"type":"sse","url":"http://127.0.0.1:9000/sse"}}}`))
	_ = zw.Close()
	if code := post(privateZip.Bytes()); code != 400 {
		t.Fatalf("内网远程 MCP 应拒绝导入：%d", code)
	}
}
