package api

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func buildPluginZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParsePluginZipPathValidation(t *testing.T) {
	manifest := `{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"pathcheck","version":"1.0.0","description":"路径校验插件"}`
	skill := "---\nname: pathcheck\ndescription: Path check skill\n---\n\n正文"
	valid := buildPluginZip(t, map[string]string{
		"pathcheck/plugin.json":               manifest,
		"pathcheck/skills/pathcheck/SKILL.md": skill,
	})
	pkg, err := parsePluginZip(valid)
	if err != nil {
		t.Fatalf("带公共顶层目录的合法插件包应被接受：%v", err)
	}
	if pkg.Manifest.Name != "pathcheck" {
		t.Fatalf("manifest 解析异常：%+v", pkg.Manifest)
	}

	badNames := []string{
		"../evil.txt",
		"a/../../evil.txt",
		"a/../b.txt",
		"/abs.txt",
		"a\\..\\..\\evil.txt",
		".badseed/hooks.json",
		"a//b.txt",
	}
	for _, bad := range badNames {
		data := buildPluginZip(t, map[string]string{
			"plugin.json": manifest,
			bad:           "x",
		})
		if _, err := parsePluginZip(data); err == nil || !strings.Contains(err.Error(), "不安全") {
			t.Errorf("非法路径 %q 应被拒绝，得到 %v", bad, err)
		}
	}
}
