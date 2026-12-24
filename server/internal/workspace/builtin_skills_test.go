package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSeedBuiltinSkills(t *testing.T) {
	root := t.TempDir()
	if err := SeedBuiltinSkills(root); err != nil {
		t.Fatalf("seed: %v", err)
	}
	skills := DiscoverSkills(root)
	if len(skills) < 15 {
		t.Fatalf("want >=15 builtin skills, got %d", len(skills))
	}
	seen := map[string]bool{}
	for _, s := range skills {
		seen[s.Name] = true
		if s.Description == "" {
			t.Fatalf("skill %s missing description", s.Name)
		}
	}
	for _, want := range []string{"code-review", "debugging", "frontend-design", "delivery-verify", "git-workflow", "repo-onboarding", "task-planning", "api-design", "refactoring", "data-analysis", "docs-writing", "web-research", "browser-testing", "dependency-upgrade"} {
		if !seen[want] {
			t.Fatalf("missing builtin skill %s", want)
		}
	}
	// 用户修改过的技能文件不能被再次播种覆盖
	custom := filepath.Join(root, "skills", "code-review", "SKILL.md")
	if err := os.WriteFile(custom, []byte("# custom review skill"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SeedBuiltinSkills(root); err != nil {
		t.Fatalf("reseed: %v", err)
	}
	raw, _ := os.ReadFile(custom)
	if !strings.Contains(string(raw), "custom review skill") {
		t.Fatalf("reseed overwrote user skill: %s", raw)
	}
	txt, err := ReadSkill(root, "debugging")
	if err != nil || !strings.Contains(txt, "根因") {
		t.Fatalf("ReadSkill debugging failed: %v", err)
	}
}
