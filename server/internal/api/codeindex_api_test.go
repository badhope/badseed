package api

import (
	"badseed.local/internal/store"
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/codeindex"
	"badseed.local/internal/workspace"
)

func TestCodeIndexAgentToolAndHTTPAPI(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	root := workspace.Root(a.cfg.DataDir, u.ID)
	if err := workspace.EnsureRoot(root); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(root, "pkg"), 0o755)
	if err := os.MkdirAll(filepath.Join(root, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "pkg", "greet.go"), []byte("package pkg\n\nimport \"strings\"\n\ntype Greeter struct{}\n\nfunc (g *Greeter) Greet(name string) string {\n\treturn strings.ToUpper(name)\n}\n\nfunc Use() string {\n\treturn (&Greeter{}).Greet(\"x\")\n}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "web", "app.ts"), []byte("import { x } from './x';\nexport function start() { return x(); }\nexport function go() { return start(); }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "web", "ignored.test.ts"), []byte("export function IgnoredFn() {}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".gitignore"), []byte("web/*.test.ts\n"), 0o644)

	// 智能体工具：build → status → symbols → refs → imports
	out := a.runCodeIndexTool(context.Background(), store.User{}, root, map[string]any{"action": "build"})
	if out.IsError || !strings.Contains(out.Output, "解析 2") || !strings.Contains(out.Output, "代码索引已更新") {
		t.Fatalf("build tool output unexpected: %+v", out)
	}
	out = a.runCodeIndexTool(context.Background(), store.User{}, root, map[string]any{"action": "status"})
	if out.IsError || !strings.Contains(out.Output, "代码索引已建立") || !strings.Contains(out.Output, "符号") {
		t.Fatalf("status output unexpected: %+v", out)
	}
	out = a.runCodeIndexTool(context.Background(), store.User{}, root, map[string]any{"action": "symbols", "query": "Greet"})
	if out.IsError || !strings.Contains(out.Output, "pkg/greet.go") || !strings.Contains(out.Output, "method") || !strings.Contains(out.Output, "Greeter.Greet") {
		t.Fatalf("symbols output unexpected: %+v", out)
	}
	out = a.runCodeIndexTool(context.Background(), store.User{}, root, map[string]any{"action": "refs", "name": "Greet"})
	if out.IsError || !strings.Contains(out.Output, "[调用]") || !strings.Contains(out.Output, "pkg/greet.go") {
		t.Fatalf("refs output unexpected: %+v", out)
	}
	out = a.runCodeIndexTool(context.Background(), store.User{}, root, map[string]any{"action": "imports", "module": "strings"})
	if out.IsError || !strings.Contains(out.Output, "pkg/greet.go") || !strings.Contains(out.Output, "→ strings") {
		t.Fatalf("imports output unexpected: %+v", out)
	}
	out = a.runCodeIndexTool(context.Background(), store.User{}, root, map[string]any{"action": "symbols", "query": "IgnoredFn"})
	if out.IsError || strings.Contains(out.Output, "web/ignored.test.ts") {
		t.Fatalf("gitignored file should not be indexed: %+v", out)
	}
	out = a.runCodeIndexTool(context.Background(), store.User{}, root, map[string]any{"action": "refs"})
	if !out.IsError {
		t.Fatalf("refs without name should fail: %+v", out)
	}

	// 增量：只改一个文件。
	_ = os.WriteFile(filepath.Join(root, "pkg", "greet.go"), []byte("package pkg\n\nfunc NewThing() int { return 1 }\n"), 0o644)
	out = a.runCodeIndexTool(context.Background(), store.User{}, root, map[string]any{"action": "build"})
	if out.IsError || !strings.Contains(out.Output, "解析 1") || !strings.Contains(out.Output, "复用 1") {
		t.Fatalf("incremental output unexpected: %+v", out)
	}
	out = a.runCodeIndexTool(context.Background(), store.User{}, root, map[string]any{"action": "symbols", "query": "NewThing"})
	if out.IsError || !strings.Contains(out.Output, "NewThing") {
		t.Fatalf("new symbol missing: %+v", out)
	}
	// 索引库在工作区之外的数据目录，不会污染工作区或进入 Git 差异。
	if _, err := os.Stat(filepath.Join(root, ".badseed", "index.db")); !os.IsNotExist(err) {
		t.Fatal("index db must not be inside workspace")
	}
	if _, err := os.Stat(codeindex.DBPath(a.cfg.DataDir)); err != nil {
		t.Fatalf("index db should be in data dir: %v", err)
	}

	// HTTP：status / symbols / refs / imports / build / 参数错误
	rec := httptest.NewRecorder()
	a.handleCodeIndexStatus(rec, httptest.NewRequest("GET", "/api/code-index/status", nil), u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"indexed":true`) {
		t.Fatalf("status API failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	a.handleCodeIndexSymbols(rec, httptest.NewRequest("GET", "/api/code-index/symbols?q=NewThing", nil), u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "NewThing") {
		t.Fatalf("symbols API failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	a.handleCodeIndexRefs(rec, httptest.NewRequest("GET", "/api/code-index/refs?name=start", nil), u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "web/app.ts") {
		t.Fatalf("refs API failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	a.handleCodeIndexRefs(rec, httptest.NewRequest("GET", "/api/code-index/refs", nil), u)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "缺少参数 name") {
		t.Fatalf("refs API should reject missing name: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	a.handleCodeIndexImports(rec, httptest.NewRequest("GET", "/api/code-index/imports?path=web/&module=./x", nil), u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "./x") {
		t.Fatalf("imports API failed: %d %s", rec.Code, rec.Body.String())
	}

	// build API 校验非法 max_files，以及正常 build 返回 report/status。
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/code-index/build", bytes.NewBufferString(`{"max_files":-1}`))
	req.Header.Set("Content-Type", "application/json")
	a.handleCodeIndexBuild(rec, req, u)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "max_files") {
		t.Fatalf("invalid max_files should be 400: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/code-index/build", bytes.NewBufferString(`{"max_files":100}`))
	req.Header.Set("Content-Type", "application/json")
	a.handleCodeIndexBuild(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("build API failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK     bool `json:"ok"`
		Report struct {
			Parsed int `json:"parsed"`
		} `json:"report"`
		Status struct {
			Indexed bool `json:"indexed"`
		} `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK || !resp.Status.Indexed || resp.Report.Parsed != 0 {
		t.Fatalf("build API body unexpected: %s err=%v", rec.Body.String(), err)
	}
}

func TestCodeIndexRegisteredInAgentTooling(t *testing.T) {
	a, _, _ := newAgentTestAPI(t)
	defs := a.agentToolDefsFor(false, true)
	found := false
	for _, d := range defs {
		if d.Function["name"] == "codeindex" {
			found = true
		}
	}
	if !found {
		t.Fatal("codeindex tool definition missing")
	}
	if !planReadOnlyTools["codeindex"] || !writableSubagentTools["codeindex"] {
		t.Fatal("codeindex should be available in read-only and writable subagent modes")
	}
	if !agentToolReplaySafe("codeindex") {
		t.Fatal("codeindex should be replay-safe for durable task resume")
	}
	if got := untrustedSourceForTool("codeindex", false); got != "file" {
		t.Fatalf("codeindex output should be treated as file source, got %s", got)
	}
	if toolNeedsApproval("confirm", "codeindex") {
		t.Fatal("codeindex should not need write approval")
	}
}
