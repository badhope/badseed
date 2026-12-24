package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTaskFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestTaskFileDiffAndHunkRevert(t *testing.T) {
	root := t.TempDir()
	snap := filepath.Join(root, ".snap")
	rel := "notes.txt"
	old := "line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\nline10\nline11\nline12\n"
	neu := "line1\nline2\nline3-changed\nline4\nline5\nline6\nline7\nline8\nline9\nline10\nline11\nline12\nline13\n"
	writeTaskFile(t, filepath.Join(snap, rel), old)
	writeTaskFile(t, filepath.Join(root, rel), neu)

	status, diff, err := TaskFileDiff(root, snap, rel)
	if err != nil || status != "modified" {
		t.Fatalf("diff status=%s err=%v text=%s", status, err, diff)
	}
	if !strings.Contains(diff, "--- a/notes.txt") || !strings.Contains(diff, "+++ b/notes.txt") || !strings.Contains(diff, "+line13") || !strings.Contains(diff, "+line3-changed") {
		t.Fatalf("unexpected diff:\n%s", diff)
	}
	_, hunks := buildUnifiedDiff(old, neu)
	if len(hunks) != 2 {
		t.Fatalf("expected 2 hunks, got %d", len(hunks))
	}
	// 还原第二块（追加 line9）
	if err := RevertTaskHunk(root, snap, rel, 1); err != nil {
		t.Fatalf("revert hunk 1: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(root, rel))
	if !strings.Contains(string(got), "line3-changed") || strings.Contains(string(got), "line13") {
		t.Fatalf("after hunk1 revert got:\n%s", got)
	}
	// 重新计算 diff 后还原唯一剩下的块（line5 修改）
	_, d2, err := TaskFileDiff(root, snap, rel)
	if err != nil || strings.Count(d2, "@@ -") != 1 {
		t.Fatalf("expected single remaining hunk, err=%v diff=%s", err, d2)
	}
	if err := RevertTaskHunk(root, snap, rel, 0); err != nil {
		t.Fatalf("revert hunk 0: %v", err)
	}
	got, _ = os.ReadFile(filepath.Join(root, rel))
	if string(got) != old {
		t.Fatalf("expected restored old, got %q", got)
	}
}

func TestTaskFileDiffAddedDeletedAndConflict(t *testing.T) {
	root := t.TempDir()
	snap := filepath.Join(root, ".snap")
	writeTaskFile(t, filepath.Join(snap, "keep.txt"), "x\n")
	// added file
	writeTaskFile(t, filepath.Join(root, "new.txt"), "hello\n")
	status, diff, err := TaskFileDiff(root, snap, "new.txt")
	if err != nil || status != "added" || !strings.Contains(diff, "+++ b/new.txt") || !strings.Contains(diff, "+hello") {
		t.Fatalf("added diff status=%s err=%v %s", status, err, diff)
	}
	if err := RevertTaskHunk(root, snap, "new.txt", 0); err != nil {
		t.Fatalf("revert added: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("added file should be removed, err=%v", err)
	}

	// conflict detection
	old := "a\nb\nc\nd\n"
	neu := "a\nb-changed\nc\nd\n"
	writeTaskFile(t, filepath.Join(snap, "m.txt"), old)
	writeTaskFile(t, filepath.Join(root, "m.txt"), neu)
	if err := RevertTaskHunk(root, snap, "m.txt", 0); err != nil {
		t.Fatalf("revert first: %v", err)
	}
	// now file differs from hunk expectation; revert again should fail cleanly
	if err := RevertTaskHunk(root, snap, "m.txt", 0); err == nil {
		t.Fatal("expected conflict/out-of-range error")
	}
}
