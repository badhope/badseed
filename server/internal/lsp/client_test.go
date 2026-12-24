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
