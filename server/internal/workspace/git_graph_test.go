package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func initGraphRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("1"), 0o644)
	run("add", "-A")
	run("commit", "-m", "first")
	run("checkout", "-b", "feature")
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("2"), 0o644)
	run("add", "-A")
	run("commit", "-m", "second")
	run("checkout", "main")
	return dir
}

func TestGitGraphPaginationAndRefs(t *testing.T) {
	root := initGraphRepo(t)
	commits, more, err := GitGraph(root, 1, 0)
	if err != nil || len(commits) != 1 || !more {
		t.Fatalf("page1 commits=%v more=%v err=%v", commits, more, err)
	}
	if len(commits[0].Refs) == 0 || commits[0].Short == "" || len(commits[0].Parents) == 0 && commits[0].Subject != "first" {
		t.Fatalf("unexpected commit %+v", commits[0])
	}
	all, more2, err := GitGraph(root, 10, 0)
	if err != nil || len(all) != 2 || more2 {
		t.Fatalf("all len=%d more=%v err=%v", len(all), more2, err)
	}
}

func TestGitWorktreeStatusAndDiscard(t *testing.T) {
	root := initGraphRepo(t)
	wt, err := GitWorktreeAdd(root, "demo")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, filepath.FromSlash(wt.Path))
	os.WriteFile(filepath.Join(dir, "w.txt"), []byte("x"), 0o644)
	list, err := GitWorktreeList(root)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range list {
		if w.Path == wt.Path {
			found = true
			if w.Status != "dirty" || w.Changed == 0 {
				t.Fatalf("worktree should be dirty: %+v", w)
			}
		}
	}
	if !found {
		t.Fatalf("worktree missing in %+v", list)
	}
	if msg, err := GitWorktreeDiscard(root, "demo"); err != nil || msg == "" {
		t.Fatalf("discard: %v %v", msg, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("worktree dir should be removed")
	}
}
