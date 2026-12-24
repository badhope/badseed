package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func setupSymlinkCase(t *testing.T) (root, outside string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "root")
	outside = filepath.Join(base, "outside")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("OUTSIDE_SECRET_TOKEN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "leakdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere.txt", filepath.Join(root, "dangling.txt")); err != nil {
		t.Fatal(err)
	}
	return root, outside
}

func TestResolveRejectsSymlinkEscape(t *testing.T) {
	root, _ := setupSymlinkCase(t)
	for _, rel := range []string{"leak.txt", "leakdir/secret.txt", "dangling.txt"} {
		if got, _, err := Resolve(root, rel); err == nil {
			t.Fatalf("Resolve(%q) = %q, want error", rel, got)
		}
	}
	// 正常路径仍然可用
	if _, clean, err := Resolve(root, "sub/new.txt"); err != nil || clean != "sub/new.txt" {
		t.Fatalf("normal resolve failed: %q %v", clean, err)
	}
}

func TestReadWriteEditRawBlockSymlinkEscape(t *testing.T) {
	root, outside := setupSymlinkCase(t)
	before, _ := os.ReadFile(filepath.Join(outside, "secret.txt"))
	if _, err := Read(root, "leak.txt", 1, 10); err == nil {
		t.Fatal("Read followed symlink outside root")
	}
	if _, _, err := ReadRaw(root, "leak.txt"); err == nil {
		t.Fatal("ReadRaw followed symlink outside root")
	}
	if _, err := Write(root, "leak.txt", "PWNED"); err == nil {
		t.Fatal("Write followed symlink outside root")
	}
	if _, err := Write(root, "leakdir/pwn.txt", "PWNED"); err == nil {
		t.Fatal("Write escaped via symlink dir")
	}
	if _, err := Edit(root, "leak.txt", "OUTSIDE", "PWNED", false); err == nil {
		t.Fatal("Edit followed symlink outside root")
	}
	after, _ := os.ReadFile(filepath.Join(outside, "secret.txt"))
	if string(before) != string(after) {
		t.Fatalf("outside file changed: %q", after)
	}
	if _, err := os.Stat(filepath.Join(outside, "pwn.txt")); err == nil {
		t.Fatal("file was created outside root")
	}
}

func TestTreeGrepGlobSkipSymlinks(t *testing.T) {
	root, outside := setupSymlinkCase(t)
	if err := os.WriteFile(filepath.Join(outside, "extra.go"), []byte("OUTSIDE_SECRET_TOKEN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "real.txt"), []byte("hello OUTSIDE_SECRET_TOKEN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 工作区内部符号链接：允许解析，但遍历结果只列真实文件一次
	if err := os.Symlink(filepath.Join(root, "real.txt"), filepath.Join(root, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	entries, err := Tree(root, 100)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if e.Path == "leak.txt" || e.Path == "leakdir" || e.Path == "leakdir/secret.txt" || e.Path == "dangling.txt" || e.Path == "alias.txt" {
			t.Fatalf("Tree listed symlink entry %q", e.Path)
		}
		seen[e.Path] = true
	}
	if !seen["real.txt"] {
		t.Fatal("Tree missing real.txt")
	}
	hits, err := Grep(root, ".", "OUTSIDE_SECRET_TOKEN", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Path != "real.txt" {
		t.Fatalf("Grep leaked symlink content: %#v", hits)
	}
	globs, err := Glob(root, "*.go", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(globs) != 0 {
		t.Fatalf("Glob followed symlink dir: %#v", globs)
	}
	// 工作区内部的符号链接读的是内部目标，允许
	if txt, err := Read(root, "alias.txt", 1, 10); err != nil || !strings.Contains(txt, "OUTSIDE_SECRET_TOKEN") {
		t.Fatalf("internal symlink read failed: %q %v", txt, err)
	}
}

func TestReservedDirBlockedDirectAndViaSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".badseed", "versions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".badseed", "secret"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Resolve(root, ".badseed/secret"); err == nil {
		t.Fatal("direct .badseed access allowed")
	}
	if err := os.Symlink(filepath.Join(root, ".badseed"), filepath.Join(root, "vault")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Resolve(root, "vault/secret"); err == nil {
		t.Fatal(".badseed access allowed via symlink")
	}
	if _, err := Read(root, "vault/secret", 1, 5); err == nil {
		t.Fatal("Read allowed .badseed via symlink")
	}
}

func TestGrepLineTruncationKeepsUTF8(t *testing.T) {
	root := t.TempDir()
	line := strings.Repeat("中文测试", 100) // 400 个字符
	if err := os.WriteFile(filepath.Join(root, "zh.txt"), []byte(line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hits, err := Grep(root, ".", "中文", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || !utf8.ValidString(hits[0].Text) {
		t.Fatalf("bad utf8 hit: %#v", hits)
	}
}
