package codeindex

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hasSymbol(syms []Symbol, name, kind string) bool {
	for _, s := range syms {
		if s.Name == name && (kind == "" || s.Kind == kind) {
			return true
		}
	}
	return false
}

func TestCodeIndexExtractAndIncremental(t *testing.T) {
	root := t.TempDir()
	dbPath := DBPath(t.TempDir())
	writeFile(t, root, ".gitignore", "ignored/\n*.gen.ts\n")
	writeFile(t, root, "go.mod", "module example.com/demo\n\ngo 1.22\n")
	writeFile(t, root, "main.go", `package main

import (
	"fmt"
	alias "example.com/demo/pkg"
)

type User struct {
	Name string
}

const Version = "1.0"

func (u *User) Hello(x int) string {
	return fmt.Sprint(alias.Value, u.Name, x)
}

func Run() string {
	u := &User{Name: "a"}
	return u.Hello(1)
}
`)
	writeFile(t, root, "pkg/util.go", `package pkg

var Value = "v"

func Add(a, b int) int { return a + b }
`)
	writeFile(t, root, "web/src/app.ts", `import { api } from "./api";
import React from 'react';

export interface User { name: string }

export class Service {
  run(id: number): string {
    return this.load(id);
  }
  load(id: number): string {
    return api(String(id));
  }
}

export async function boot(): Promise<void> {
  new Service().run(1);
}

const helper = (x: number) => x + 1;
type UserID = string;
enum Color { Red }
`)
	writeFile(t, root, "web/src/util.js", `import fs from "node:fs";
export function readIt(path) { return fs.readFileSync(path); }
const wrap = (p) => readIt(p);
class Box { open(){ return wrap("x"); } }
`)
	writeFile(t, root, "py/service.py", `import os
from pkg.mod import thing as t

class User:
    def hello(self, x):
        return t(x)

def top(a):
    return User().hello(a)
`)
	// 应被忽略的文件
	writeFile(t, root, "node_modules/lib/x.js", `function shouldNotAppear(){}`)
	writeFile(t, root, "ignored/gen.go", `package ignored
func IgnoredFunc(){}`)
	writeFile(t, root, "web/src/auto.gen.ts", `export function Generated(){}`)
	writeFile(t, root, "bad.go", `package main
func Good() {}
func Broken( {`)
	writeFile(t, root, "README.md", "# demo")

	rep, err := Build(dbPath, root, DefaultBuildOptions())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Parsed != 6 {
		t.Fatalf("first build parsed=%d, want 6; report=%+v", rep.Parsed, rep)
	}
	if rep.Reused != 0 || rep.Truncated {
		t.Fatalf("unexpected first report: %+v", rep)
	}
	if rep.Symbols == 0 || rep.Refs == 0 || rep.Imports == 0 {
		t.Fatalf("expected symbols/refs/imports, got %+v", rep)
	}

	syms, err := ListSymbols(dbPath, root, "Hello", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if !hasSymbol(syms, "Hello", "method") {
		t.Fatalf("Go method Hello not found: %+v", syms)
	}
	syms, _ = ListSymbols(dbPath, root, "Service", "", 20)
	if !hasSymbol(syms, "Service", "class") {
		t.Fatalf("TS class Service not found: %+v", syms)
	}
	syms, _ = ListSymbols(dbPath, root, "readIt", "", 20)
	if !hasSymbol(syms, "readIt", "function") {
		t.Fatalf("JS function readIt not found: %+v", syms)
	}
	syms, _ = ListSymbols(dbPath, root, "", "py/", 20)
	if !hasSymbol(syms, "User", "class") || !hasSymbol(syms, "hello", "function") {
		t.Fatalf("Python symbols missing: %+v", syms)
	}
	syms, _ = ListSymbols(dbPath, root, "shouldNotAppear", "", 20)
	if len(syms) != 0 {
		t.Fatalf("ignored file should not be indexed: %+v", syms)
	}
	syms, _ = ListSymbols(dbPath, root, "Generated", "", 20)
	if len(syms) != 0 {
		t.Fatalf("gitignored .gen.ts should not be indexed: %+v", syms)
	}
	syms, _ = ListSymbols(dbPath, root, "IgnoredFunc", "", 20)
	if len(syms) != 0 {
		t.Fatalf("gitignored dir should not be indexed: %+v", syms)
	}
	// 有语法错误的 Go 文件仍应尽量提取出可靠符号，且不中断整体索引。
	syms, _ = ListSymbols(dbPath, root, "Good", "bad.go", 20)
	if len(syms) == 0 {
		t.Fatalf("syntax-error file should still yield reliable symbols")
	}

	refs, err := FindRefs(dbPath, root, "Hello", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) == 0 || refs[0].Kind != "call" {
		t.Fatalf("expected call ref to Hello: %+v", refs)
	}
	refs, _ = FindRefs(dbPath, root, "hello", "", 20)
	if len(refs) == 0 {
		t.Fatalf("expected call ref to Python hello: %+v", refs)
	}
	refs, _ = FindRefs(dbPath, root, "Service", "", 20)
	if len(refs) == 0 {
		t.Fatalf("expected new Service ref: %+v", refs)
	}

	imps, err := ListImports(dbPath, root, "", "example.com/demo", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(imps) == 0 || imps[0].Path != "main.go" {
		t.Fatalf("Go import not found: %+v", imps)
	}
	imps, _ = ListImports(dbPath, root, "py/", "pkg.mod", 20)
	if len(imps) == 0 {
		t.Fatalf("Python import not found: %+v", imps)
	}
	imps, _ = ListImports(dbPath, root, "web/src/app.ts", "./api", 20)
	if len(imps) == 0 {
		t.Fatalf("TS import not found: %+v", imps)
	}

	st, err := Status(dbPath, root)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Indexed || st.Symbols != rep.Symbols || st.Files != rep.IndexedFiles {
		t.Fatalf("status mismatch: %+v vs %+v", st, rep)
	}

	// 增量：只改一个文件，只解析 1 个；旧符号应消失，新符号出现。
	time.Sleep(10 * time.Millisecond)
	writeFile(t, root, "pkg/util.go", `package pkg

func Add(a, b int) int { return a + b }
func Multiply(a, b int) int { return a * b }
`)
	rep2, err := Build(dbPath, root, DefaultBuildOptions())
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Parsed != 1 || rep2.Reused != rep.IndexedFiles-1 {
		t.Fatalf("incremental should parse only changed file: %+v", rep2)
	}
	if rep2.DurationMs > 2000 {
		t.Fatalf("incremental build too slow: %dms", rep2.DurationMs)
	}
	syms, _ = ListSymbols(dbPath, root, "Multiply", "pkg/", 20)
	if !hasSymbol(syms, "Multiply", "function") {
		t.Fatalf("new symbol missing: %+v", syms)
	}
	syms, _ = ListSymbols(dbPath, root, "Value", "pkg/", 20)
	if len(syms) != 0 {
		t.Fatalf("removed symbol should be gone: %+v", syms)
	}

	// 无变化：全部复用。
	rep3, err := Build(dbPath, root, DefaultBuildOptions())
	if err != nil {
		t.Fatal(err)
	}
	if rep3.Parsed != 0 || rep3.Reused != rep2.IndexedFiles {
		t.Fatalf("unchanged rebuild should reuse all: %+v", rep3)
	}

	// 删除文件：对应记录与符号清理。
	if err := os.Remove(filepath.Join(root, "web/src/util.js")); err != nil {
		t.Fatal(err)
	}
	rep4, err := Build(dbPath, root, DefaultBuildOptions())
	if err != nil {
		t.Fatal(err)
	}
	if rep4.Removed != 1 {
		t.Fatalf("expected one removed file: %+v", rep4)
	}
	syms, _ = ListSymbols(dbPath, root, "readIt", "", 20)
	if len(syms) != 0 {
		t.Fatalf("removed file symbols still present: %+v", syms)
	}

	// 重建进程视角：重新打开数据库仍可读到索引。
	st2, err := Status(dbPath, root)
	if err != nil || !st2.Indexed || st2.Symbols == 0 {
		t.Fatalf("index should persist across status calls: %+v err=%v", st2, err)
	}
}

func TestCodeIndexLimitsAndEmpty(t *testing.T) {
	root := t.TempDir()
	dbPath := DBPath(t.TempDir())
	for i := 0; i < 6; i++ {
		writeFile(t, root, fmt.Sprintf("f%d.go", i), fmt.Sprintf("package p\nfunc F%d() {}\n", i))
	}
	writeFile(t, root, "0huge.go", "package p\n"+strings.Repeat("// x\n", 400000))
	opts := DefaultBuildOptions()
	opts.MaxFiles = 3
	opts.MaxFileSize = 1024
	rep, err := Build(dbPath, root, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Truncated || rep.IndexedFiles != 3 {
		t.Fatalf("limit not enforced: %+v", rep)
	}
	if rep.Skipped == 0 {
		t.Fatalf("oversized file should be skipped: %+v", rep)
	}
	// 截断后再次构建不应把未见到的文件误删。
	rep2, err := Build(dbPath, root, opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Removed != 0 {
		t.Fatalf("truncated build must not delete unseen files: %+v", rep2)
	}
	st, err := Status(dbPath, root)
	if err != nil || st.Truncated == false || st.MaxFiles != DefaultMaxFiles {
		t.Fatalf("status should report indexed state: %+v err=%v", st, err)
	}
	// 未建索引的目录只返回 indexed=false，不创建库文件。
	other := t.TempDir()
	stEmpty, err := Status(DBPath(filepath.Join(other, "data")), other)
	if err != nil || stEmpty.Indexed {
		t.Fatalf("empty status unexpected: %+v err=%v", stEmpty, err)
	}
}

func TestCodeIndexContextCancel(t *testing.T) {
	root := t.TempDir()
	dbPath := DBPath(t.TempDir())
	writeFile(t, root, "main.go", "package main\nfunc A(){}\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := BuildContext(ctx, dbPath, root, DefaultBuildOptions()); err == nil {
		t.Fatalf("expected context cancellation error")
	}
}

// TestLargeRepoPerformance 是 1 万文件级验收测试，默认跳过；用
// BADSEED_CI_PERF=1 go test ./internal/codeindex -run TestLargeRepoPerformance -v -count=1 手动运行。
func TestLargeRepoPerformance(t *testing.T) {
	if os.Getenv("BADSEED_CI_PERF") != "1" {
		t.Skip("set BADSEED_CI_PERF=1 to run 10k-file performance acceptance")
	}
	root := t.TempDir()
	dbPath := DBPath(t.TempDir())
	const n = 10000
	for i := 0; i < n; i++ {
		dir := filepath.Join(root, fmt.Sprintf("pkg%02d", i%100))
		if i < 100 {
			_ = os.MkdirAll(dir, 0o755)
		}
		src := fmt.Sprintf("package p%02d\n\ntype T%d struct{ N int }\n\nfunc (t *T%d) Value() int { return t.N }\n\nfunc F%d(a int) int { return a + %d }\n", i%100, i, i, i, i)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%05d.go", i)), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	rep, err := Build(dbPath, root, DefaultBuildOptions())
	if err != nil {
		t.Fatal(err)
	}
	initial := time.Since(start)
	if rep.Parsed != n || rep.Symbols < n*3 {
		t.Fatalf("initial index incomplete: %+v", rep)
	}
	writeFile(t, root, "pkg00/f00000.go", "package p00\nfunc Changed(){}\n")
	start = time.Now()
	rep2, err := Build(dbPath, root, DefaultBuildOptions())
	if err != nil {
		t.Fatal(err)
	}
	inc := time.Since(start)
	if rep2.Parsed != 1 || rep2.Reused != n-1 {
		t.Fatalf("incremental should parse exactly one file: %+v", rep2)
	}
	t.Logf("10k files: initial=%s parsed=%d symbols=%d, incremental=%s parsed=%d reused=%d", initial, rep.Parsed, rep.Symbols, inc, rep2.Parsed, rep2.Reused)
	if inc > 5*time.Second {
		t.Fatalf("incremental update took %s, expected a few seconds", inc)
	}
}

func TestRepoMapIndexBased(t *testing.T) {
	root := t.TempDir()
	dbPath := DBPath(t.TempDir())
	writeFile(t, root, "cmd/app/main.go", "package main\nfunc main() { RunServer() }\n")
	writeFile(t, root, "pkg/util.go", "package pkg\nfunc RunServer() int { return helper() }\nfunc helper() int { return 1 }\n")
	writeFile(t, root, "pkg/util_test.go", "package pkg\nfunc TestRunServer(t *testing.T) { RunServer() }\n")
	writeFile(t, root, "web/src/main.ts", "import { renderApp } from './app';\nrenderApp();\n")
	writeFile(t, root, "web/src/app.ts", "export function renderApp() { return 'needle'; }\n")
	writeFile(t, root, "web/src/app.test.ts", "import { renderApp } from './app';\nrenderApp();\n")

	out, err := RepoMap(context.Background(), dbPath, root, "", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"模块摘要", "入口文件", "cmd/app/main.go", "测试映射", "pkg/util.go ← pkg/util_test.go", "web/src/app.ts ← web/src/app.test.ts", "热点调用", "RunServer"} {
		if !strings.Contains(out, want) {
			t.Fatalf("repomap missing %q:\n%s", want, out)
		}
	}
	// 自动增量：新增文件后再次调用即可在地图里看到。
	writeFile(t, root, "pkg/new.go", "package pkg\nfunc BrandNew() {}\n")
	filtered, err := RepoMap(context.Background(), dbPath, root, "BrandNew", "pkg/", 100)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filtered, "pkg/new.go") || !strings.Contains(filtered, "BrandNew") {
		t.Fatalf("repomap auto-incremental query missed new file:\n%s", filtered)
	}
	scoped, err := RepoMap(context.Background(), dbPath, root, "", "pkg/", 100)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(scoped, "web/src/main.ts") {
		t.Fatalf("path prefix filter leaked web files:\n%s", scoped)
	}
	if _, err := RepoMap(context.Background(), dbPath, root, "", "../outside", 100); err == nil {
		t.Fatal("path traversal prefix should be rejected")
	}
}
