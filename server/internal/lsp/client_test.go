package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("GO_LSP_HELPER") == "1" {
		helperServer()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func helperServer() {
	r := bufio.NewReader(os.Stdin)
	w := os.Stdout
	write := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "Content-Length: %d\r\n\r\n%s", len(b), b)
	}
	for {
		length := -1
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "content-length:") {
				length, _ = strconv.Atoi(strings.TrimSpace(line[len("content-length:"):]))
			}
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(body, &msg)
		switch msg.Method {
		case "initialize":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"capabilities": map[string]any{
				"hoverProvider": true, "definitionProvider": true, "referencesProvider": true,
				"completionProvider": map[string]any{}, "documentFormattingProvider": true,
				"workspaceSymbolProvider": true, "documentSymbolProvider": true, "renameProvider": map[string]any{"prepareProvider": true}, "codeActionProvider": true,
			}}})
		case "textDocument/didOpen":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			write(map[string]any{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": map[string]any{
				"uri": p.TextDocument.URI,
				"diagnostics": []map[string]any{{
					"range":    map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": 0, "character": 1}},
					"severity": 1, "message": "fake diagnostic", "source": "fake-lsp",
				}},
			}})
		case "textDocument/hover":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"contents": map[string]any{"kind": "markdown", "value": "hover info"}}})
		case "textDocument/definition":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"uri": "file:///tmp/def.go", "range": map[string]any{"start": map[string]any{"line": 2, "character": 4}, "end": map[string]any{"line": 2, "character": 8}}}})
		case "textDocument/references":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": []map[string]any{{"uri": "file:///tmp/ref1.go", "range": map[string]any{"start": map[string]any{"line": 1, "character": 0}, "end": map[string]any{"line": 1, "character": 1}}}}})
		case "textDocument/completion":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"items": []map[string]any{{"label": "Println", "detail": "func(a ...any)"}}}})
		case "textDocument/formatting":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": []map[string]any{{"range": map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": 0, "character": 12}}, "newText": "package main"}}})
		case "workspace/symbol":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": []map[string]any{{
				"name": "Run", "kind": 12, "containerName": "main",
				"location": map[string]any{"uri": "file:///tmp/main.go", "range": map[string]any{"start": map[string]any{"line": 4, "character": 0}, "end": map[string]any{"line": 4, "character": 3}}},
			}}})
		case "textDocument/documentSymbol":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": []map[string]any{{
				"name": "Server", "detail": "struct", "kind": 23,
				"range":          map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": 5, "character": 0}},
				"selectionRange": map[string]any{"start": map[string]any{"line": 0, "character": 5}, "end": map[string]any{"line": 0, "character": 11}},
				"children": []map[string]any{{
					"name": "Start", "kind": 6,
					"range":          map[string]any{"start": map[string]any{"line": 2, "character": 0}, "end": map[string]any{"line": 4, "character": 0}},
					"selectionRange": map[string]any{"start": map[string]any{"line": 2, "character": 4}, "end": map[string]any{"line": 2, "character": 9}},
				}},
			}}})
		case "textDocument/prepareRename":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"range": map[string]any{"start": map[string]any{"line": 0, "character": 8}, "end": map[string]any{"line": 0, "character": 9}}}})
		case "textDocument/rename":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"changes": map[string]any{"file:///tmp/ren.go": []map[string]any{{"range": map[string]any{"start": map[string]any{"line": 0, "character": 8}, "end": map[string]any{"line": 0, "character": 9}}, "newText": "NewName"}}}}})
		case "textDocument/codeAction":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": []map[string]any{
				{"title": "Fix it", "kind": "quickfix", "isPreferred": true, "edit": map[string]any{"changes": map[string]any{"file:///tmp/a.go": []map[string]any{{"range": map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": 0, "character": 1}}, "newText": "X"}}}}},
				{"title": "Organize", "kind": "source.organizeImports", "command": map[string]any{"title": "Organize", "command": "fake.organize", "arguments": []any{"x"}}, "data": map[string]any{"id": 1}},
			}})
		case "codeAction/resolve":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"title": "Organize", "edit": map[string]any{"changes": map[string]any{"file:///tmp/b.go": []map[string]any{{"range": map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": 0, "character": 1}}, "newText": "Y"}}}}}})
		case "workspace/executeCommand":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": nil})
		case "shutdown":
			write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": nil})
		case "exit":
			return
		}
	}
}

func TestLSPClientFullFlow(t *testing.T) {
	// 测试用假 LSP 服务器是 go test 自身二进制（位于 /tmp/go-build*），不在工作区内；
	// CI 机器装有 bubblewrap 时，沙箱只挂载工作区，子进程会看不到测试二进制，因此这里关闭沙箱。
	t.Setenv("BS_SANDBOX", "off")
	root := t.TempDir()
	file := filepath.Join(root, "main.go")
	_ = os.WriteFile(file, []byte("package main\n"), 0o644)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Start(ctx, "sh", []string{"-c", `GO_LSP_HELPER=1 exec "$0"`, os.Args[0]}, root)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Open(ctx, file, "go", "package main\n"); err != nil {
		t.Fatal(err)
	}
	diags := c.WaitDiagnostics(ctx, file, 2*time.Second)
	if len(diags) != 1 || diags[0].Message != "fake diagnostic" || SeverityLabel(diags[0].Severity) != "错误" {
		t.Fatalf("unexpected diagnostics: %+v", diags)
	}
	hov, err := c.Hover(ctx, file, Position{Line: 0, Character: 2})
	if err != nil || !strings.Contains(hov, "hover info") {
		t.Fatalf("hover failed: %q %v", hov, err)
	}
	defs, err := c.Definition(ctx, file, Position{Line: 0, Character: 1})
	if err != nil || len(defs) != 1 || defs[0].Range.Start.Line != 2 {
		t.Fatalf("definition failed: %+v %v", defs, err)
	}
	refs, err := c.References(ctx, file, Position{Line: 0, Character: 1})
	if err != nil || len(refs) != 1 || !strings.Contains(refs[0].URI, "ref1.go") {
		t.Fatalf("references failed: %+v %v", refs, err)
	}
	comp, err := c.Completion(ctx, file, Position{Line: 0, Character: 1})
	if err != nil || len(comp) != 1 || !strings.Contains(comp[0], "Println") {
		t.Fatalf("completion failed: %+v %v", comp, err)
	}
	edits, err := c.Formatting(ctx, file)
	if err != nil || len(edits) != 1 {
		t.Fatalf("formatting failed: %+v %v", edits, err)
	}
	if out := ApplyEdits("package main\n", edits); out != "package main\n" {
		t.Fatalf("ApplyEdits got %q", out)
	}
}

func TestApplyEditsUTF16(t *testing.T) {
	// 第一行有 emoji（UTF-16 占 2 个单元），替换第二行内容
	text := "a😀b\nhello world\n"
	edits := []TextEdit{{
		Range:   Range{Start: Position{Line: 1, Character: 6}, End: Position{Line: 1, Character: 11}},
		NewText: "gopher",
	}}
	if got := ApplyEdits(text, edits); got != "a😀b\nhello gopher\n" {
		t.Fatalf("unexpected: %q", got)
	}
}

func TestLSPClientNewFeatures(t *testing.T) {
	t.Setenv("BS_SANDBOX", "off")
	root := t.TempDir()
	file := filepath.Join(root, "main.go")
	_ = os.WriteFile(file, []byte("package main\nvar Demo = 1\n"), 0o644)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Start(ctx, "sh", []string{"-c", `GO_LSP_HELPER=1 exec "$0"`, os.Args[0]}, root)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Open(ctx, file, "go", "package main\nvar Demo = 1\n"); err != nil {
		t.Fatal(err)
	}
	syms, err := c.WorkspaceSymbols(ctx, "Run")
	if err != nil || len(syms) != 1 || syms[0].Name != "Run" || syms[0].Kind != 12 || syms[0].ContainerName != "main" {
		t.Fatalf("workspace symbols unexpected: %+v %v", syms, err)
	}
	doc, err := c.DocumentSymbols(ctx, file)
	if err != nil || len(doc) != 1 || len(doc[0].Children) != 1 || doc[0].Children[0].Name != "Start" {
		t.Fatalf("document symbols unexpected: %+v %v", doc, err)
	}
	raw, err := c.Rename(ctx, file, Position{Line: 1, Character: 4}, "NewName")
	if err != nil || len(raw) == 0 {
		t.Fatalf("rename failed: %s %v", string(raw), err)
	}
	edits, unsupported, err := ParseWorkspaceEdit(raw)
	if err != nil || len(unsupported) != 0 || len(edits) != 1 || edits["file:///tmp/ren.go"][0].NewText != "NewName" {
		t.Fatalf("parse rename edit unexpected: %+v %v %v", edits, unsupported, err)
	}
	actions, err := c.CodeActions(ctx, file, Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 3}}, nil)
	if err != nil || len(actions) != 2 || actions[0].Title != "Fix it" || !actions[0].IsPreferred || len(actions[0].Edit) == 0 {
		t.Fatalf("code actions unexpected: %+v %v", actions, err)
	}
	if actions[1].Command == nil || actions[1].Command.Command != "fake.organize" || len(actions[1].Data) == 0 {
		t.Fatalf("second action unexpected: %+v", actions[1])
	}
	resolved, err := c.ResolveCodeAction(ctx, actions[1])
	if err != nil || len(resolved.Edit) == 0 || resolved.Title != "Organize" {
		t.Fatalf("resolve code action unexpected: %+v %v", resolved, err)
	}
	if err := c.ExecuteCommand(ctx, "fake.organize", actions[1].Command.Arguments); err != nil {
		t.Fatalf("execute command failed: %v", err)
	}
}

func TestParseWorkspaceEditShapes(t *testing.T) {
	raw := json.RawMessage(`{"documentChanges":[
		{"textDocument":{"uri":"file:///w/a.go","version":1},"edits":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"newText":"A"}]},
		{"kind":"create","uri":"file:///w/new.go"},
		{"textDocument":{"uri":"file:///w/b.go"},"edits":[{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":1}},"newText":"B"}]}
	]}`)
	edits, unsupported, err := ParseWorkspaceEdit(raw)
	if err != nil || len(edits) != 2 || len(edits["file:///w/a.go"]) != 1 || len(edits["file:///w/b.go"]) != 1 {
		t.Fatalf("documentChanges parse unexpected: %+v %v", edits, err)
	}
	if len(unsupported) != 1 || unsupported[0] != "create" {
		t.Fatalf("unsupported ops unexpected: %+v", unsupported)
	}
	changes, unsupported2, err := ParseWorkspaceEdit(json.RawMessage(`{"changes":{"file:///w/a.go":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"newText":"Z"}]}}`))
	if err != nil || len(unsupported2) != 0 || len(changes["file:///w/a.go"]) != 1 || changes["file:///w/a.go"][0].NewText != "Z" {
		t.Fatalf("changes parse unexpected: %+v %v", changes, err)
	}
	if _, _, err := ParseWorkspaceEdit(json.RawMessage(`not-json`)); err == nil {
		t.Fatal("bad workspace edit should fail")
	}
}

func TestTokenRangeAt(t *testing.T) {
	text := "package main\nfunc demo😀() {\n\tname := DemoName\n}\n"
	r := TokenRangeAt(text, Position{Line: 2, Character: 10})
	if r.Start.Line != 2 || r.Start.Character != 9 || r.End.Character != 17 {
		t.Fatalf("token range at middle unexpected: %+v", r)
	}
	r2 := TokenRangeAt(text, Position{Line: 2, Character: 16})
	if r2.Start.Character != 9 || r2.End.Character != 17 {
		t.Fatalf("token range at end unexpected: %+v", r2)
	}
	r3 := TokenRangeAt(text, Position{Line: 2, Character: 6})
	if r3.Start != r3.End {
		t.Fatalf("range outside token should be zero length: %+v", r3)
	}
	r4 := TokenRangeAt("😀abc def", Position{Line: 0, Character: 2})
	if r4.Start.Character != 2 || r4.End.Character != 5 {
		t.Fatalf("utf16 token range unexpected: %+v", r4)
	}
}

func TestSymbolKindLabel(t *testing.T) {
	if SymbolKindLabel(12) != "函数" || SymbolKindLabel(5) != "类" || SymbolKindLabel(999) != "符号" {
		t.Fatalf("unexpected labels: %s %s %s", SymbolKindLabel(12), SymbolKindLabel(5), SymbolKindLabel(999))
	}
}
