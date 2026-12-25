package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/codeindex"
)

const extendedFakeLSP = `import sys, json, os
from urllib.parse import urlparse, unquote
from pathlib import Path

def read_msg():
    n = -1
    while True:
        line = sys.stdin.readline()
        if not line: return None
        line = line.strip()
        if not line: break
        if line.lower().startswith("content-length:"):
            n = int(line.split(":")[1])
    if n < 0: return None
    return json.loads(sys.stdin.read(n))

def write_msg(v):
    b = json.dumps(v).encode()
    sys.stdout.write("Content-Length: %d\r\n\r\n" % len(b)); sys.stdout.write(b.decode()); sys.stdout.flush()

def uri_of(root, name):
    return (Path(root) / name).as_uri()

root = ""
while True:
    m = read_msg()
    if m is None: break
    method = m.get("method"); mid = m.get("id"); params = m.get("params") or {}
    if method == "initialize":
        root = unquote(urlparse(params.get("rootUri", "")).path)
        write_msg({"jsonrpc":"2.0","id":mid,"result":{"capabilities":{
            "hoverProvider":True,"definitionProvider":True,"referencesProvider":True,
            "documentFormattingProvider":True,"workspaceSymbolProvider":True,
            "documentSymbolProvider":True,"renameProvider":{"prepareProvider":True},
            "codeActionProvider":True,"completionProvider":{}
        }}})
    elif method == "textDocument/didOpen":
        uri = params["textDocument"]["uri"]
        write_msg({"jsonrpc":"2.0","method":"textDocument/publishDiagnostics","params":{"uri":uri,"diagnostics":[{
            "range":{"start":{"line":0,"character":0},"end":{"line":0,"character":4}},
            "severity":2,"message":"fake diagnostic","source":"ext-lsp"
        }]}})
    elif method == "workspace/symbol":
        q = (params.get("query") or "").lower()
        syms = [
            {"name":"DemoFunc","kind":12,"containerName":"main","location":{"uri":uri_of(root,"main.txt"),"range":{"start":{"line":0,"character":5},"end":{"line":0,"character":12}}}},
            {"name":"OtherType","kind":23,"containerName":"pkg","location":{"uri":uri_of(root,"other.txt"),"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":7}}}},
        ]
        if q:
            syms = [s for s in syms if q in s["name"].lower()]
        write_msg({"jsonrpc":"2.0","id":mid,"result":syms})
    elif method == "textDocument/documentSymbol":
        write_msg({"jsonrpc":"2.0","id":mid,"result":[{
            "name":"Server","detail":"struct","kind":23,
            "range":{"start":{"line":0,"character":0},"end":{"line":0,"character":5}},
            "selectionRange":{"start":{"line":0,"character":0},"end":{"line":0,"character":5}},
            "children":[{"name":"Start","kind":6,
                "range":{"start":{"line":0,"character":0},"end":{"line":0,"character":5}},
                "selectionRange":{"start":{"line":0,"character":0},"end":{"line":0,"character":5}}}]
        }]})
    elif method == "textDocument/prepareRename":
        write_msg({"jsonrpc":"2.0","id":mid,"result":{"range":{"start":{"line":0,"character":5},"end":{"line":0,"character":12}}}})
    elif method == "textDocument/rename":
        new_name = params.get("newName", "New")
        write_msg({"jsonrpc":"2.0","id":mid,"result":{"documentChanges":[
            {"textDocument":{"uri":uri_of(root,"main.txt"),"version":1},"edits":[{"range":{"start":{"line":0,"character":5},"end":{"line":0,"character":12}},"newText":new_name}]},
            {"textDocument":{"uri":uri_of(root,"other.txt"),"version":1},"edits":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":7}},"newText":new_name}]}
        ]}})
    elif method == "textDocument/references":
        locs = [
            {"uri":uri_of(root,"main.txt"),"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":4}}},
            {"uri":uri_of(root,"other.txt"),"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":7}}},
            {"uri":uri_of(root,"other.txt"),"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":7}}},
        ]
        write_msg({"jsonrpc":"2.0","id":mid,"result":locs})
    elif method == "textDocument/codeAction":
        write_msg({"jsonrpc":"2.0","id":mid,"result":[
            {"title":"Fix header","kind":"quickfix","isPreferred":True,"edit":{"changes":{uri_of(root,"main.txt"):[
                {"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":4}},"newText":"FUNC"}]}}},
            {"title":"Organize via command","kind":"source.organizeImports","command":{"title":"Organize","command":"fake.organize","arguments":[]}},
            {"title":"Resolve me","kind":"refactor","data":{"kind":"resolve"}}
        ]})
    elif method == "codeAction/resolve":
        write_msg({"jsonrpc":"2.0","id":mid,"result":{"title":"Resolve me","edit":{"changes":{uri_of(root,"other.txt"):[
            {"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":7}},"newText":"ResolvedX"}]}}}})
    elif method == "workspace/executeCommand":
        write_msg({"jsonrpc":"2.0","id":"srv-apply-1","method":"workspace/applyEdit","params":{"edit":{"changes":{uri_of(root,"other.txt"):[
            {"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":7}},"newText":"CommandApplied"}]}}}})
        while True:
            r = read_msg()
            if r is None: break
            if str(r.get("id")) == "srv-apply-1":
                break
        write_msg({"jsonrpc":"2.0","id":mid,"result":None})
    elif method == "textDocument/formatting":
        write_msg({"jsonrpc":"2.0","id":mid,"result":[]})
    elif method == "shutdown":
        write_msg({"jsonrpc":"2.0","id":mid,"result":None})
    elif method == "exit":
        break
`

func setupExtendedFakeLSP(t *testing.T) (root string) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	root = t.TempDir()
	scriptPath := filepath.Join(root, ".badseed", "fake_ext_lsp.py")
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scriptPath, []byte(extendedFakeLSP), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"servers": map[string]any{"fake": map[string]any{
		"command": python, "args": []string{scriptPath}, "language_id": "plaintext", "extensions": []string{".txt"},
	}}})
	if err := os.WriteFile(filepath.Join(root, ".badseed", "lsp.json"), cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.txt"), []byte("func OldName() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "other.txt"), []byte("OldName()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestLSPExtendedFeatures(t *testing.T) {
	root := setupExtendedFakeLSP(t)
	ctx := context.Background()

	// 1) workspace/symbol + path 过滤
	ws := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "workspace_symbol", "query": "demo"})
	if ws.IsError || !strings.Contains(ws.Output, "main.txt:1:6 DemoFunc (函数 · main)") {
		t.Fatalf("workspace symbol unexpected: %+v", ws)
	}
	wsFiltered := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "workspace_symbol", "path": "other.txt"})
	if wsFiltered.IsError || !strings.Contains(wsFiltered.Output, "other.txt") || strings.Contains(wsFiltered.Output, "main.txt") {
		t.Fatalf("workspace symbol path filter unexpected: %+v", wsFiltered)
	}

	// 2) documentSymbol 层级大纲
	doc := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "document_symbols", "path": "main.txt"})
	if doc.IsError || !strings.Contains(doc.Output, "Server — struct [结构体]") || !strings.Contains(doc.Output, "  Start [方法]") {
		t.Fatalf("document symbols unexpected: %+v", doc)
	}

	// 3) diagnostics 缓存：首次真实查询，第二次命中缓存，refresh=true 强制刷新，文件修改后失效
	diag := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "diagnostics", "path": "main.txt"})
	if !diag.IsError || !strings.Contains(diag.Output, "fake diagnostic") || strings.Contains(diag.Output, "诊断缓存命中") {
		t.Fatalf("fresh diagnostics unexpected: %+v", diag)
	}
	cached := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "diagnostics", "path": "main.txt"})
	if !cached.IsError || !strings.Contains(cached.Output, "诊断缓存命中") || !strings.Contains(cached.Summary, "缓存") {
		t.Fatalf("cached diagnostics unexpected: %+v", cached)
	}
	refreshed := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "diagnostics", "path": "main.txt", "refresh": true})
	if refreshed.IsError && strings.Contains(refreshed.Output, "诊断缓存命中") {
		t.Fatalf("refresh should bypass cache: %+v", refreshed)
	}
	if err := os.WriteFile(filepath.Join(root, "main.txt"), []byte("func OldName() {}\n// changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	afterChange := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "diagnostics", "path": "main.txt"})
	if strings.Contains(afterChange.Output, "诊断缓存命中") {
		t.Fatalf("changed file should not hit cache: %+v", afterChange)
	}

	// 4) references 单点 + 批量（含排序去重）
	refs := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "references", "path": "main.txt", "line": 1, "column": 1})
	if refs.IsError || !strings.Contains(refs.Output, "main.txt:1:1") || !strings.Contains(refs.Output, "other.txt:1:1") || strings.Contains(refs.Output, "other.txt:1:1\nother.txt:1:1") {
		t.Fatalf("single references unexpected: %+v", refs)
	}
	batch := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "references", "queries": []any{
		map[string]any{"path": "main.txt", "line": 1, "column": 1},
		map[string]any{"path": "other.txt", "line": 1, "column": 1},
	}})
	if batch.IsError || !strings.Contains(batch.Summary, "2 个位置，4 处引用") || !strings.Contains(batch.Output, "== main.txt:1:1 ==") || !strings.Contains(batch.Output, "== other.txt:1:1 ==") {
		t.Fatalf("batch references unexpected: %+v", batch)
	}
	batchPartial := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "references", "queries": []any{
		map[string]any{"path": "main.txt", "line": 1, "column": 1},
		map[string]any{"path": "missing.txt", "line": 1, "column": 1},
	}})
	if batchPartial.IsError || !strings.Contains(batchPartial.Output, "缺失") && !strings.Contains(batchPartial.Output, "不存在") {
		t.Fatalf("batch references partial failure unexpected: %+v", batchPartial)
	}

	// 5) rename 多文件跨文件写入
	ren := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "rename", "path": "main.txt", "line": 1, "column": 6, "new_name": "Renamed"})
	if ren.IsError || !strings.Contains(ren.Summary, "2 个文件") || !strings.Contains(ren.Output, "other.txt") {
		t.Fatalf("rename unexpected: %+v", ren)
	}
	mainRaw, _ := os.ReadFile(filepath.Join(root, "main.txt"))
	otherRaw, _ := os.ReadFile(filepath.Join(root, "other.txt"))
	if !strings.Contains(string(mainRaw), "func Renamed() {}") || !strings.Contains(string(otherRaw), "Renamed()") {
		t.Fatalf("rename not applied: main=%q other=%q", string(mainRaw), string(otherRaw))
	}
	if err := os.WriteFile(filepath.Join(root, "other.txt"), []byte("OldName()\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 6) codeAction 预览 → 直接编辑应用 → resolve 应用 → command + workspace/applyEdit 应用
	preview := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "code_action", "path": "main.txt", "line": 1, "column": 1})
	if preview.IsError || !strings.Contains(preview.Output, "Fix header") || !strings.Contains(preview.Output, "Organize via command") || !strings.Contains(preview.Output, "Resolve me") || strings.Contains(preview.Output, "已应用") {
		t.Fatalf("code action preview unexpected: %+v", preview)
	}
	apply1 := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "code_action", "path": "main.txt", "line": 1, "column": 1, "apply": true, "index": float64(1)})
	if apply1.IsError || !strings.Contains(apply1.Summary, "Fix header") {
		t.Fatalf("code action apply edit unexpected: %+v", apply1)
	}
	mainRaw, _ = os.ReadFile(filepath.Join(root, "main.txt"))
	if !strings.HasPrefix(string(mainRaw), "FUNC Renamed") {
		t.Fatalf("code action edit not applied: %q", string(mainRaw))
	}
	applyResolve := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "code_action", "path": "main.txt", "line": 1, "column": 1, "apply": true, "title": "Resolve me"})
	if applyResolve.IsError || !strings.Contains(applyResolve.Summary, "Resolve me") {
		t.Fatalf("code action resolve unexpected: %+v", applyResolve)
	}
	otherRaw, _ = os.ReadFile(filepath.Join(root, "other.txt"))
	if !strings.Contains(string(otherRaw), "ResolvedX()") {
		t.Fatalf("resolved edit not applied: %q", string(otherRaw))
	}
	if err := os.WriteFile(filepath.Join(root, "other.txt"), []byte("OldName()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	applyCmd := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "code_action", "path": "main.txt", "line": 1, "column": 1, "apply": true, "title": "Organize via command"})
	if applyCmd.IsError || !strings.Contains(applyCmd.Summary, "Organize via command") {
		t.Fatalf("code action command unexpected: %+v", applyCmd)
	}
	otherRaw, _ = os.ReadFile(filepath.Join(root, "other.txt"))
	if !strings.Contains(string(otherRaw), "CommandApplied()") {
		t.Fatalf("applyEdit command not applied: %q", string(otherRaw))
	}
}

func TestLSPWorkspaceEditGuards(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello"), 0o644)
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"outside", `{"changes":{"file:///etc/passwd":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"newText":"x"}]}}`, "工作区之外"},
		{"reserved", `{"changes":{"file://` + filepath.ToSlash(filepath.Join(root, ".badseed", "lsp.json")) + `":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"newText":"x"}]}}`, "保留目录"},
		{"resource-op", `{"documentChanges":[{"kind":"create","uri":"file://` + filepath.ToSlash(root) + `/new.txt"}]}`, "暂不支持"},
		{"empty", `{}`, "没有返回任何文本编辑"},
	}
	for _, tc := range cases {
		if _, err := applyWorkspaceEditToRoot(root, json.RawMessage(tc.raw)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: expected error containing %q, got %v", tc.name, tc.want, err)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(raw) != "hello" {
		t.Fatalf("failed edits must not change files: %q", string(raw))
	}
	// 允许向尚不存在的文件插入内容（如“迁移到新文件”类代码操作）。
	createRaw := json.RawMessage(`{"changes":{"file://` + filepath.ToSlash(filepath.Join(root, "created.txt")) + `":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":0}},"newText":"new content\n"}]}}`)
	if res, err := applyWorkspaceEditToRoot(root, createRaw); err != nil || len(res.Files) != 1 {
		t.Fatalf("create file edit unexpected: %+v %v", res, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "created.txt")); string(raw) != "new content\n" {
		t.Fatalf("created file content unexpected: %q", string(raw))
	}
	// 多文件编辑中任一文件写入失败（目录占用目标）时应回滚已写文件。
	_ = os.Mkdir(filepath.Join(root, "blocked.txt"), 0o755)
	raw := `{"changes":{` +
		`"file://` + filepath.ToSlash(filepath.Join(root, "a.txt")) + `":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"newText":"H"}],` +
		`"file://` + filepath.ToSlash(filepath.Join(root, "blocked.txt")) + `":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"newText":"X"}]}}`
	if _, err := applyWorkspaceEditToRoot(root, json.RawMessage(raw)); err == nil {
		t.Fatal("blocked target should fail")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "hello" {
		t.Fatalf("rollback failed: %q", string(got))
	}
}

func TestLSPPermissionsAndReplaySafety(t *testing.T) {
	if lspActionWrites(map[string]any{"action": "diagnostics"}) || lspActionWrites(map[string]any{"action": "code_action"}) || lspActionWrites(map[string]any{"action": "code_action", "apply": false}) {
		t.Fatal("read-only lsp actions must not be treated as writes")
	}
	if !lspActionWrites(map[string]any{"action": "rename"}) || !lspActionWrites(map[string]any{"action": "code_action", "apply": true}) {
		t.Fatal("rename and applied code_action must be treated as writes")
	}
	if !toolNeedsApprovalForArgs("confirm", "lsp", map[string]any{"action": "rename"}) {
		t.Fatal("rename should need approval in confirm mode")
	}
	if !toolNeedsApprovalForArgs("confirm", "lsp", map[string]any{"action": "code_action", "apply": true}) {
		t.Fatal("code_action apply should need approval in confirm mode")
	}
	if toolNeedsApprovalForArgs("confirm", "lsp", map[string]any{"action": "diagnostics"}) {
		t.Fatal("diagnostics should not need approval")
	}
	if !injectionHighRiskTool("lsp", false, map[string]any{"action": "rename"}) || injectionHighRiskTool("lsp", false, map[string]any{"action": "hover"}) {
		t.Fatal("only writing lsp actions should be high-risk under injection")
	}
	if agentToolCallReplaySafe("lsp", `{"action":"rename","path":"a.go","new_name":"b"}`) {
		t.Fatal("rename must not be replayed after interruption")
	}
	if agentToolCallReplaySafe("lsp", `{"action":"code_action","apply":true}`) {
		t.Fatal("applied code_action must not be replayed after interruption")
	}
	if !agentToolCallReplaySafe("lsp", `{"action":"workspace_symbol","query":"x"}`) {
		t.Fatal("read-only lsp query should be replay safe")
	}
}

func TestLSPNoServerGivesInstallGuideAndCodeindexFallback(t *testing.T) {
	// 清空 PATH，模拟未安装任何语言服务器的环境。
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc Demo() {}\n"), 0o644)
	guide := runWorkspaceLSP(context.Background(), root, "", map[string]any{"action": "document_symbols", "path": "main.go"})
	if !guide.IsError || !strings.Contains(guide.Output, "安装方式") || !strings.Contains(guide.Output, "gopls") {
		t.Fatalf("no-server guide unexpected: %+v", guide)
	}
	ren := runWorkspaceLSP(context.Background(), root, "", map[string]any{"action": "rename", "path": "main.go", "line": 2, "column": 6, "new_name": "Renamed"})
	if !ren.IsError || !strings.Contains(ren.Output, "gopls") {
		t.Fatalf("rename no-server guide unexpected: %+v", ren)
	}
	// 已构建 codeindex 时，workspace_symbol / document_symbols 在 LSP 不可用时复用本地索引。
	dataDir := t.TempDir()
	if _, err := codeindex.BuildContext(context.Background(), codeindex.DBPath(dataDir), root, codeindex.DefaultBuildOptions()); err != nil {
		t.Fatalf("codeindex build failed: %v", err)
	}
	ws := runWorkspaceLSP(context.Background(), root, dataDir, map[string]any{"action": "workspace_symbol", "query": "Demo", "language": "go"})
	if ws.IsError || !strings.Contains(ws.Summary, "codeindex 回退") || !strings.Contains(ws.Output, "main.go:2:1 Demo") || !strings.Contains(ws.Output, "安装方式") {
		t.Fatalf("codeindex workspace fallback unexpected: %+v", ws)
	}
	doc := runWorkspaceLSP(context.Background(), root, dataDir, map[string]any{"action": "document_symbols", "path": "main.go"})
	if doc.IsError || !strings.Contains(doc.Summary, "codeindex 回退") || !strings.Contains(doc.Output, "Demo") {
		t.Fatalf("codeindex document fallback unexpected: %+v", doc)
	}
}

func TestLSPConfigAPIIncludesWizardCatalog(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	req, _ := http.NewRequest(http.MethodGet, "/api/lsp", nil)
	w := newTestResponse()
	a.handleGetLSP(w, req, u)
	if w.code != 200 {
		t.Fatalf("get lsp: %d %s", w.code, w.buf.String())
	}
	var resp struct {
		Config   LSPConfig         `json:"config"`
		Catalog  []lspCatalogEntry `json:"catalog"`
		Detected []string          `json:"detected"`
	}
	if err := json.Unmarshal([]byte(w.buf.String()), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Catalog) != 6 {
		t.Fatalf("expected 6 catalog entries, got %d", len(resp.Catalog))
	}
	seen := map[string]bool{}
	for _, e := range resp.Catalog {
		seen[e.Key] = true
		if e.Key == "" || e.Name == "" || e.Command == "" || e.Config.Command == "" || len(e.Extensions) == 0 || e.InstallHint == "" {
			t.Fatalf("incomplete catalog entry: %+v", e)
		}
	}
	for _, key := range []string{"go", "typescript", "python", "cpp", "rust", "json"} {
		if !seen[key] {
			t.Fatalf("catalog missing %s", key)
		}
	}
}
