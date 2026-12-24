package agentplugin

import (
	"testing"
)

func TestManifestAndSkillRoundTrip(t *testing.T) {
	m, err := ParseManifest([]byte(`{"$schema":"` + SchemaV1 + `","name":"weekly-digest","version":"1.0.0","description":"每周汇总","extensions":{"com.badseed":{"title":"每周汇总"}}}`))
	if err != nil || m.Name != "weekly-digest" || m.Badseed().Title != "每周汇总" {
		t.Fatalf("manifest 解析失败：%+v %v", m, err)
	}
	raw, err := BuildSkill("weekly-digest", "每周把资料整理成一份简报", "# 步骤\n1. 收集资料\n2. 输出简报", nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSkill([]byte(raw))
	if err != nil || s.Name != "weekly-digest" || s.Description == "" || s.Body == "" {
		t.Fatalf("skill 往返失败：%+v %v", s, err)
	}
	for _, bad := range []string{"../evil", "Hello", "a--b", "-abc", ".hidden"} {
		if ValidName(bad) {
			t.Errorf("应拒绝非法插件名 %q", bad)
		}
	}
}
