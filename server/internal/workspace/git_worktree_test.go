package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParallelWorktreeBaseAndMerge(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git not available")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureParallelBase(root); err != nil {
		t.Fatalf("EnsureParallelBase: %v", err)
	}
	wt, err := GitParallelClone(root, "parallel-test")
	if err != nil {
		t.Fatalf("GitWorktreeAdd: %v", err)
	}
	wtDir := filepath.Join(root, filepath.FromSlash(wt.Path))
	if base, err := os.ReadFile(filepath.Join(wtDir, "a.txt")); err != nil || string(base) != "base\n" {
		t.Fatalf("worktree baseline missing existing file: %q err=%v", string(base), err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, "b.txt"), []byte("from worktree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := GitWorktreeMerge(root, "parallel-test"); err != nil {
		t.Fatalf("GitWorktreeMerge: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, "b.txt"))
	if err != nil || string(got) != "from worktree\n" {
		t.Fatalf("merged file = %q, err=%v", string(got), err)
	}

	// 冲突：两边同时改 a.txt，合并应失败并中止，主工作区保持自己的内容。
	wt2, err := GitParallelClone(root, "parallel-conflict")
	if err != nil {
		t.Fatalf("GitWorktreeAdd 2: %v", err)
	}
	wt2Dir := filepath.Join(root, filepath.FromSlash(wt2.Path))
	if err := os.WriteFile(filepath.Join(wt2Dir, "a.txt"), []byte("worktree change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("main change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := GitWorktreeMerge(root, "parallel-conflict"); err == nil || !strings.Contains(err.Error(), "合并冲突") {
		t.Fatalf("expected merge conflict, got %v", err)
	}
	got, _ = os.ReadFile(filepath.Join(root, "a.txt"))
	if string(got) != "main change\n" {
		t.Fatalf("main file after aborted merge = %q", string(got))
	}
}
