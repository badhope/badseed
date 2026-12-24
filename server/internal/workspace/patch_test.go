package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyPatchAddUpdateDeleteMove(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "app.txt"), []byte("line1\nline2\nline3\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "old.txt"), []byte("old\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "gone.txt"), []byte("bye\n"), 0o644)
	patch := `*** Begin Patch
*** Add File: dir/new.txt
+hello
+world
*** Update File: app.txt
@@
 line1
-line2
+LINE2
+extra
 line3
*** Update File: old.txt
*** Move to: moved.txt
@@
-old
+new
*** Delete File: gone.txt
*** End Patch
`
	changes, err := ApplyPatch(root, patch)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 5 {
		t.Fatalf("expected 5 changes, got %+v", changes)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "dir/new.txt")); string(b) != "hello\nworld\n" {
		t.Fatalf("add mismatch: %q", string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(root, "app.txt")); string(b) != "line1\nLINE2\nextra\nline3\n" {
		t.Fatalf("update mismatch: %q", string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(root, "moved.txt")); string(b) != "new\n" {
		t.Fatalf("move mismatch: %q", string(b))
	}
	if _, err := os.Stat(filepath.Join(root, "old.txt")); !os.IsNotExist(err) {
		t.Fatal("old.txt should be moved away")
	}
	if _, err := os.Stat(filepath.Join(root, "gone.txt")); !os.IsNotExist(err) {
		t.Fatal("gone.txt should be deleted")
	}
}

func TestApplyPatchAtomicAndGuards(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("alpha\nbeta\n"), 0o644)
	bad := `*** Begin Patch
*** Update File: a.txt
@@
-alpha
+ALPHA
*** Update File: missing.txt
@@
-nope
+x
*** End Patch`
	if _, err := ApplyPatch(root, bad); err == nil {
		t.Fatal("expected missing file error")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "alpha\nbeta\n" {
		t.Fatal("failed patch must not partially modify files")
	}
	for _, reserved := range []string{
		"*** Begin Patch\n*** Add File: .badseed/hooks.json\n+{}\n*** End Patch",
		"*** Begin Patch\n*** Update File: ../outside.txt\n@@\n-a\n+b\n*** End Patch",
	} {
		if _, err := ApplyPatch(root, reserved); err == nil || !strings.Contains(err.Error(), "保留") && !strings.Contains(err.Error(), "工作区") {
			t.Fatalf("expected reserved/escape error, got %v", err)
		}
	}
}
