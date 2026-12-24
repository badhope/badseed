package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPruneSnapshotsKeepsNewestAndNeverTouchesOtherData(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"task_keep", "task_old"} {
		dir := SnapshotDir(root, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(id), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(root, ".badseed", "skills", "s1")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	n := PruneSnapshots(root, map[string]bool{"task_keep": true})
	if n != 1 {
		t.Fatalf("应只删除 1 个旧快照，实际 %d", n)
	}
	if _, err := os.Stat(SnapshotDir(root, "task_keep")); err != nil {
		t.Fatalf("保留快照被误删：%v", err)
	}
	if _, err := os.Stat(SnapshotDir(root, "task_old")); err == nil {
		t.Fatalf("旧快照应被删除")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("快照以外的数据被误删：%v", err)
	}
}
