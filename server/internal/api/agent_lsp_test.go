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

	"badseed.local/internal/workspace"
)

func TestFormatJSONAndApproval(t *testing.T) {
	a := &API{}
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "data.json"), []byte(`{"a":1,"b":[2,3]}`), 0o644)
	out := a.execAgentTool(context.Background(), root, "format", map[string]any{"path": "data.json"}, "c1")
	if out.IsError || !strings.Contains(out.Output, "内置 JSON 格式化") {
		t.Fatalf("format failed: %+v", out)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "data.json"))
	if string(raw) != "{\n  \"a\": 1,\n  \"b\": [\n    2,\n    3\n  ]\n}\n" {
		t.Fatalf("unexpected formatted json: %q", string(raw))
	}
	_ = os.WriteFile(filepath.Join(root, "bad.json"), []byte(`{"a":`), 0o644)
	bad := a.execAgentTool(context.Background(), root, "format", map[string]any{"path": "bad.json"}, "c2")
	if !bad.IsError || !strings.Contains(bad.Output, "JSON 语法不合法") {
		t.Fatalf("bad json should fail: %+v", bad)
	}
	if _, ok := planReadOnlyTools["lsp"]; !ok {
		t.Fatal("lsp should be allowed in plan mode")
	}
	if _, ok := planReadOnlyTools["format"]; ok {
		t.Fatal("format must not be allowed in plan mode")
	}
	if toolNeedsApproval("confirm", "lsp") {
		t.Fatal("lsp read-only queries should not need approval")
	}
	if !toolNeedsApproval("confirm", "format") {
		t.Fatal("format modifies files and needs approval in confirm mode")
	}
}

func TestLSPAndFormatWithConfiguredServer(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	root := t.TempDir()
	script := `import sys, json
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
while True:
    m = read_msg()
    if m is None: break
    method = m.get("method"); mid = m.get("id")
    if method == "initialize":
        write_msg({"jsonrpc":"2.0","id":mid,"result":{"capabilities":{"hoverProvider":True,"definitionProvider":True,"documentFormattingProvider":True}}})
    elif method == "textDocument/didOpen":
        uri = m["params"]["textDocument"]["uri"]
        write_msg({"jsonrpc":"2.0","method":"textDocument/publishDiagnostics","params":{"uri":uri,"diagnostics":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"severity":2,"message":"fake diagnostic","source":"py-lsp"}]}})
    elif method == "textDocument/hover":
        write_msg({"jsonrpc":"2.0","id":mid,"result":{"contents":{"kind":"markdown","value":"hover info"}}})
    elif method == "textDocument/definition":
        write_msg({"jsonrpc":"2.0","id":mid,"result":{"uri":"file:///tmp/def.txt","range":{"start":{"line":2,"character":4},"end":{"line":2,"character":6}}}})
    elif method == "textDocument/formatting":
        write_msg({"jsonrpc":"2.0","id":mid,"result":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":5}},"newText":"HELLO"}]})
    elif method == "shutdown":
        write_msg({"jsonrpc":"2.0","id":mid,"result":None})
    elif method == "exit":
        break
`
	scriptPath := filepath.Join(root, ".badseed", "fake_lsp.py")
	_ = os.MkdirAll(filepath.Dir(scriptPath), 0o755)
	_ = os.WriteFile(scriptPath, []byte(script), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".badseed", "lsp.json"), []byte(`{"servers":{"fake":{"command":"`+python+`","args":["`+scriptPath+`"],"language_id":"plaintext","extensions":[".txt"]}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(root, "main.txt"), []byte("hello\n"), 0o644)
	ctx := context.Background()
	diag := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "diagnostics", "path": "main.txt"})
	if !diag.IsError || !strings.Contains(diag.Output, "warning") && !strings.Contains(diag.Output, "警告") || !strings.Contains(diag.Output, "fake diagnostic") {
		t.Fatalf("lsp diagnostics unexpected: %+v", diag)
	}
	hov := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "hover", "path": "main.txt", "line": 1, "column": 2})
	if hov.IsError || !strings.Contains(hov.Output, "hover info") {
		t.Fatalf("lsp hover unexpected: %+v", hov)
	}
	def := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "definition", "path": "main.txt", "line": 1, "column": 1})
	if def.IsError || !strings.Contains(def.Output, "def.txt:3:5") {
		t.Fatalf("lsp definition unexpected: %+v", def)
	}
	// format 应优先走 LSP
	fout := aFormat(t, ctx, root, "main.txt")
	if fout.IsError || !strings.Contains(fout.Output, "LSP 格式化") {
		t.Fatalf("format should use lsp: %+v", fout)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "main.txt")); string(raw) != "HELLO\n" {
		t.Fatalf("formatted content unexpected: %q", string(raw))
	}
}

func aFormat(t *testing.T, ctx context.Context, root, path string) agentToolOutcome {
	t.Helper()
	return (&API{}).execAgentTool(ctx, root, "format", map[string]any{"path": path}, "fmt")
}

func TestLSPConfigAPI(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	bad := `{"config":{"servers":{"x":{"command":""}}}}`
	req := &http.Request{Method: http.MethodPut}
	req.Body = readCloser{strings.NewReader(bad)}
	w := newTestResponse()
	a.handlePutLSP(w, req, u)
	if w.code != 400 {
		t.Fatalf("empty command should be rejected: %d", w.code)
	}
	good := `{"config":{"servers":{"gopls":{"command":"gopls","args":["serve"]}}}}`
	req = &http.Request{Method: http.MethodPut}
	req.Body = readCloser{strings.NewReader(good)}
	w = newTestResponse()
	a.handlePutLSP(w, req, u)
	if w.code != 200 {
		t.Fatalf("save lsp config failed: %d %s", w.code, w.buf.String())
	}
	var resp struct {
		Config struct {
			Servers map[string]LSPServerConfig `json:"servers"`
		} `json:"config"`
	}
	if err := json.Unmarshal([]byte(w.buf.String()), &resp); err != nil {
		t.Fatal(err)
	}
	sc, ok := resp.Config.Servers["gopls"]
	if !ok || len(sc.Extensions) == 0 || sc.Extensions[0] != ".go" {
		t.Fatalf("normalized config unexpected: %+v", resp.Config)
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	if _, err := loadLSPConfig(root); err != nil {
		t.Fatal(err)
	}
}
