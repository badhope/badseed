package workspace

import (
	"errors"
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

func TestTaskFileReviewKeysAndBatchRevert(t *testing.T) {
	root := t.TempDir()
	snap := filepath.Join(root, ".snap")
	old := "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\nl11\nl12\nl13\nl14\nl15\nl16\n"
	neu := "l1-changed\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\nl11\nl12\nl13\nl14\nl15\nl16-added\n"
	writeTaskFile(t, filepath.Join(snap, "a.txt"), old)
	writeTaskFile(t, filepath.Join(root, "a.txt"), neu)

	status, diff, hunks, err := TaskFileReview(root, snap, "a.txt", nil)
	if err != nil || status != "modified" || len(hunks) != 2 || !strings.Contains(diff, "+l1-changed") {
		t.Fatalf("review: status=%s hunks=%+v err=%v", status, hunks, err)
	}
	if hunks[0].Key == "" || hunks[0].Key == hunks[1].Key || hunks[0].Added == 0 || hunks[0].Removed == 0 {
		t.Fatalf("bad hunk info: %+v", hunks)
	}
	accepted := map[string]bool{hunks[0].Key: true}
	_, _, marked, err := TaskFileReview(root, snap, "a.txt", accepted)
	if err != nil || !marked[0].Accepted || marked[1].Accepted {
		t.Fatalf("accepted flags mismatch: %+v err=%v", marked, err)
	}

	// 只还原第一块后，剩余块的 key 应保持稳定（基于快照坐标与块内容）。
	if err := RevertTaskSelection(root, snap, []ReviewTarget{{Path: "a.txt", HunkKey: hunks[0].Key}}); err != nil {
		t.Fatalf("revert first hunk: %v", err)
	}
	_, _, remainHunks, err := TaskFileReview(root, snap, "a.txt", nil)
	if err != nil || len(remainHunks) != 1 || remainHunks[0].Key != hunks[1].Key {
		t.Fatalf("remaining hunk key should stay stable: got %+v want %s err=%v", remainHunks, hunks[1].Key, err)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "a.txt"))
	if !strings.HasPrefix(string(raw), "l1\nl2\n") || !strings.Contains(string(raw), "l16-added") {
		t.Fatalf("after first hunk revert:\n%s", raw)
	}

	// 一次拒绝剩余块：全部还原到快照。
	if err := RevertTaskSelection(root, snap, []ReviewTarget{{Path: "a.txt", HunkKey: hunks[1].Key}}); err != nil {
		t.Fatalf("revert second hunk: %v", err)
	}
	raw, _ = os.ReadFile(filepath.Join(root, "a.txt"))
	if string(raw) != old {
		t.Fatalf("expected restored old, got %q", raw)
	}
}

func TestRevertTaskSelectionBatchAtomicConflictAndWholeFile(t *testing.T) {
	root := t.TempDir()
	snap := filepath.Join(root, ".snap")
	oldA := "a1\na2\na3\na4\na5\na6\na7\na8\na9\na10\na11\na12\na13\na14\n"
	newA := "a1-new\na2\na3\na4\na5\na6\na7\na8\na9\na10\na11\na12\na13\na14-new\n"
	writeTaskFile(t, filepath.Join(snap, "a.txt"), oldA)
	writeTaskFile(t, filepath.Join(root, "a.txt"), newA)
	writeTaskFile(t, filepath.Join(snap, "b.txt"), "old-b\n")
	writeTaskFile(t, filepath.Join(root, "b.txt"), "new-b\n")
	writeTaskFile(t, filepath.Join(root, "added.txt"), "hello\n")
	// deleted.txt 快照里有，工作区已删除。
	writeTaskFile(t, filepath.Join(snap, "deleted.txt"), "deleted-origin\n")

	_, _, hunksA, err := TaskFileReview(root, snap, "a.txt", nil)
	if err != nil || len(hunksA) != 2 {
		t.Fatalf("hunks A: %+v err=%v", hunksA, err)
	}
	// 旧 key 与实际内容冲突时，批量目标中的其他文件也不能被写入（原子校验）。
	// 先人为改坏 a.txt 的第二个差异块内容，保留第一个块可还原。
	broken := "a1-new\na2\na3\na4\na5\na6\na7\na8\na9\na10\na11\na12\na13\na14-broken\n"
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, brokenHunks, err := TaskFileReview(root, snap, "a.txt", nil)
	if err != nil || len(brokenHunks) != 2 {
		t.Fatalf("broken hunks: %+v err=%v", brokenHunks, err)
	}
	// 使用改动后重新计算的第二块 key 本来可还原；这里把第一块 key 替换成已不存在的 key 触发冲突。
	err = RevertTaskSelection(root, snap, []ReviewTarget{
		{Path: "a.txt", HunkKey: "deadbeefdeadbeef"},
		{Path: "b.txt", HunkKey: ""},
	})
	var ce *ReviewConflictError
	if !errors.As(err, &ce) || !strings.Contains(err.Error(), "冲突") {
		t.Fatalf("expected conflict error, got %v", err)
	}
	rawB, _ := os.ReadFile(filepath.Join(root, "b.txt"))
	if string(rawB) != "new-b\n" {
		t.Fatalf("atomic batch should not modify other files on conflict, got %q", rawB)
	}

	// 使用 stale key 还原第一块：内容因末尾改坏导致第二块变化，但第一块仍匹配应成功；随后整文件恢复。
	if err := RevertTaskSelection(root, snap, []ReviewTarget{{Path: "a.txt", HunkKey: brokenHunks[0].Key}}); err != nil {
		t.Fatalf("revert first block on broken tail: %v", err)
	}
	rawA, _ := os.ReadFile(filepath.Join(root, "a.txt"))
	if !strings.HasPrefix(string(rawA), "a1\na2\n") {
		t.Fatalf("first block should be reverted:\n%s", rawA)
	}
	// 整文件拒绝修改文件：恢复到快照。
	if err := RevertTaskSelection(root, snap, []ReviewTarget{{Path: "a.txt", HunkKey: FileReviewKey}, {Path: "added.txt", HunkKey: FileReviewKey}, {Path: "deleted.txt", HunkKey: FileReviewKey}}); err != nil {
		t.Fatalf("whole-file restore: %v", err)
	}
	rawA, _ = os.ReadFile(filepath.Join(root, "a.txt"))
	if string(rawA) != oldA {
		t.Fatalf("whole file restore a mismatch: %q", rawA)
	}
	if _, err := os.Stat(filepath.Join(root, "added.txt")); !os.IsNotExist(err) {
		t.Fatalf("added file should be removed, err=%v", err)
	}
	rawD, err := os.ReadFile(filepath.Join(root, "deleted.txt"))
	if err != nil || string(rawD) != "deleted-origin\n" {
		t.Fatalf("deleted file should be restored: %q err=%v", rawD, err)
	}
}
