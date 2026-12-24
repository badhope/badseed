package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGlobMatchesNestedAndRoot(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"main.go":               "package main",
		"src/app.go":            "package app",
		"src/deep/util.go":      "package deep",
		"src/deep/readme.md":    "# readme",
		"node_modules/x/bad.go": "package bad",
		".git/config":           "ignored",
	}
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Glob(root, "**/*.go", 50)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"main.go", "src/app.go", "src/deep/util.go"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	got, err = Glob(root, "src/**/*.md", 50)
	if err != nil || len(got) != 1 || got[0] != "src/deep/readme.md" {
		t.Fatalf("nested glob got %v err %v", got, err)
	}
	if _, err := Glob(root, "../*.go", 10); err == nil {
		t.Fatal("expected traversal to be rejected")
	}
}
func TestSkillLifecycle(t *testing.T) {
	root := t.TempDir()
	if err := EnsureRoot(root); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(root, "skills/daily/SKILL.md", "# Daily\n\ndescription: 每日整理\n"); err != nil {
		t.Fatal(err)
	}
	list := DiscoverSkills(root)
	if len(list) != 1 || list[0].Name != "daily" || !strings.Contains(list[0].Description, "每日整理") {
		t.Fatalf("unexpected skills: %+v", list)
	}
	if raw, err := ReadSkill(root, "daily"); err != nil || !strings.Contains(raw, "每日整理") {
		t.Fatalf("read skill: %q %v", raw, err)
	}
	if err := DeleteSkill(root, "daily"); err != nil {
		t.Fatal(err)
	}
	if len(DiscoverSkills(root)) != 0 {
		t.Fatal("skill should be deleted")
	}
	if err := DeleteSkill(root, "../x"); err == nil {
		t.Fatal("expected invalid skill name to be rejected")
	}
}
