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

func TestManifestPermissionsAndConfigSchema(t *testing.T) {
	raw := []byte(`{"$schema":"` + SchemaV1 + `","name":"cfg-demo","permissions":{"mcp":true,"files":true},"config_schema":{"type":"object","properties":{"api_key":{"type":"string"}},"required":["api_key"]}}`)
	m, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("合法权限与配置 Schema 应通过：%v", err)
	}
	if m.Permissions == nil || !m.Permissions.MCP || m.Permissions.Network || len(m.ConfigSchema) == 0 {
		t.Fatalf("权限或配置 Schema 解析异常：%+v", m)
	}
	if err := ValidateConfigValues(m.ConfigSchema, map[string]any{}); err == nil {
		t.Fatalf("缺少必填字段应被 Schema 拒绝")
	}
	if err := ValidateConfigValues(m.ConfigSchema, map[string]any{"api_key": "sk-test"}); err != nil {
		t.Fatalf("合法配置应通过：%v", err)
	}
	for _, bad := range []string{
		`{"$schema":"` + SchemaV1 + `","name":"bad-one","config_schema":{"type":"array"}}`,
		`{"$schema":"` + SchemaV1 + `","name":"bad-two","config_schema":"not-object"}`,
	} {
		if _, err := ParseManifest([]byte(bad)); err == nil {
			t.Errorf("非法 config_schema 应被拒绝：%s", bad)
		}
	}
}
