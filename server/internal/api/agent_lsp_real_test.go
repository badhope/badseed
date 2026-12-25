package api

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func requireRealLSP(t *testing.T) {
	t.Helper()
	if os.Getenv("BADSEED_REAL_LSP") != "1" {
		t.Skip("set BADSEED_REAL_LSP=1 to run real language-server acceptance tests")
	}
	t.Setenv("BS_SANDBOX", "off")
}

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRealLSPGoRenameAndCodeAction(t *testing.T) {
	requireRealLSP(t)
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not installed")
	}
	root := t.TempDir()
	writeTestFile(t, root, "go.mod", "module example.com/demo\n\ngo 1.21\n")
	writeTestFile(t, root, "main.go", `package main

import (
	"fmt"
	"os"
)

func greet(name string) string {
	return "hi " + name
}

func main() {
	msg := greet("go")
	fmt.Println(msg)
}
`)
	ctx := context.Background()
	ren := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "rename", "path": "main.go", "line": 8, "column": 6, "new_name": "hello"})
	if ren.IsError || !strings.Contains(ren.Summary, "LSP 重命名") {
		t.Fatalf("gopls rename failed: %+v", ren)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "main.go"))
	src := string(raw)
	if !strings.Contains(src, "func hello(name string) string") || !strings.Contains(src, `msg := hello("go")`) || strings.Contains(src, "func greet") {
		t.Fatalf("gopls rename unexpected result:\n%s", src)
	}
	t.Logf("gopls rename: %s | %s", ren.Summary, ren.Output)

	diagReal := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "diagnostics", "path": "main.go", "refresh": true})
	t.Logf("gopls diagnostics: %s\n%s", diagReal.Summary, diagReal.Output)
	preview := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "code_action", "path": "main.go", "line": 5, "column": 3})
	if preview.IsError {
		t.Fatalf("gopls code action preview failed: %+v", preview)
	}
	t.Logf("gopls code action preview: %s\n%s", preview.Summary, preview.Output)
	if strings.Contains(preview.Output, "没有可用") {
		t.Fatalf("gopls returned no code actions for fmt.Printn: %+v", preview)
	}
	apply := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "code_action", "path": "main.go", "line": 5, "column": 3, "apply": true, "index": float64(1)})
	if apply.IsError {
		t.Fatalf("gopls code action apply failed: %+v", apply)
	}
	srcAfter := strings.TrimSpace(mustReadFile(t, filepath.Join(root, "main.go")))
	t.Logf("gopls code action apply: %s | %s\n%s", apply.Summary, apply.Output, srcAfter)
	if strings.Contains(srcAfter, "fmt.Printn") && !strings.Contains(apply.Output, "已应用") {
		t.Fatalf("gopls code action did not apply: %+v", apply)
	}
}

func TestRealLSPTypeScriptRenameAndCodeAction(t *testing.T) {
	requireRealLSP(t)
	if _, err := exec.LookPath("typescript-language-server"); err != nil {
		t.Skip("typescript-language-server not installed")
	}
	root := t.TempDir()
	writeTestFile(t, root, "tsconfig.json", `{"compilerOptions":{"target":"ES2020","module":"commonjs","strict":true},"include":["*.ts"]}`)
	writeTestFile(t, root, "util.ts", "export function greet(name: string): string {\n  return \"hi \" + name;\n}\n")
	writeTestFile(t, root, "index.ts", "import { greet } from \"./util\";\nconst msg = greet(\"ts\");\nconsole.log(msg);\nconst unused = 1;\n")
	ctx := context.Background()
	ren := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "rename", "path": "util.ts", "line": 1, "column": 18, "new_name": "hello"})
	if ren.IsError || !strings.Contains(ren.Summary, "LSP 重命名") {
		t.Fatalf("TS rename failed: %+v", ren)
	}
	utilSrc := mustReadFile(t, filepath.Join(root, "util.ts"))
	indexSrc := mustReadFile(t, filepath.Join(root, "index.ts"))
	if !strings.Contains(utilSrc, "function hello(") || !strings.Contains(indexSrc, "import { hello }") || !strings.Contains(indexSrc, "hello(\"ts\")") {
		t.Fatalf("TS rename unexpected:\nutil=%s\nindex=%s", utilSrc, indexSrc)
	}
	t.Logf("TS rename: %s | %s", ren.Summary, ren.Output)

	preview := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "code_action", "path": "index.ts", "line": 4, "column": 7})
	if preview.IsError {
		t.Fatalf("TS code action preview failed: %+v", preview)
	}
	t.Logf("TS code action preview: %s\n%s", preview.Summary, preview.Output)
	if strings.Contains(preview.Output, "没有可用") {
		t.Fatalf("TS returned no code actions for unused variable: %+v", preview)
	}
	// 首选 quickfix：删除未使用变量或添加下划线前缀。
	apply := runWorkspaceLSP(ctx, root, "", map[string]any{"action": "code_action", "path": "index.ts", "line": 4, "column": 7, "apply": true, "index": float64(1)})
	if apply.IsError {
		t.Fatalf("TS code action apply failed: %+v", apply)
	}
	indexAfter := mustReadFile(t, filepath.Join(root, "index.ts"))
	t.Logf("TS code action apply: %s | %s\n%s", apply.Summary, apply.Output, indexAfter)
	if indexAfter == indexSrc {
		t.Fatalf("TS code action did not change index.ts: %+v", apply)
	}
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
