package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverAndReadPluginSkills(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("skills/hello/SKILL.md", "---\nname: hello\ndescription: 本地技能\n---\n本地正文")
	write(".badseed/plugins/demo/plugin.json", `{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"demo"}`)
	write(".badseed/plugins/demo/skills/hello/SKILL.md", "---\nname: hello\ndescription: 插件里的重名技能\n---\n插件正文")
	write(".badseed/plugins/demo/skills/notes/SKILL.md", "---\nname: notes\ndescription: 插件独有技能\n---\n笔记正文")
	found := map[string]string{}
	for _, sk := range DiscoverSkills(root) {
		found[sk.Name] = sk.Description
	}
	if found["hello"] != "本地技能" || found["demo--hello"] != "插件里的重名技能" || found["notes"] != "插件独有技能" {
		t.Fatalf("插件技能发现不符合预期：%v", found)
	}
	if raw, err := ReadSkill(root, "demo--hello"); err != nil || !strings.Contains(raw, "插件正文") {
		t.Fatalf("按 plugin--skill 读取失败：%v %s", err, raw)
	}
	if raw, err := ReadSkill(root, "notes"); err != nil || !strings.Contains(raw, "笔记正文") {
		t.Fatalf("按技能原名读取插件技能失败：%v %s", err, raw)
	}
}
