// Package agentplugin 解析与生成 Agent Plugins 1.0 包（plugin.json + skills/<name>/SKILL.md + mcp.json）。
// 规范来源：https://agent-plugins.org/schemas/1.0.0/plugin.schema.json 与 Agent Skills（agentskills.io）。
package agentplugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	SchemaV1    = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
	MCPSchemaV1 = "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json"
)

var pluginNameRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,62}[a-z0-9])?$`)

// ValidName 校验 Agent Plugins 规定的 name：小写字母、数字、- 或 .，首尾必须是字母数字，不允许连续 -- 或 ..。
func ValidName(name string) bool {
	if !pluginNameRE.MatchString(name) || strings.Contains(name, "--") || strings.Contains(name, "..") {
		return false
	}
	return true
}

type Author struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
	URL   string `json:"url,omitempty"`
}

// Manifest 是 plugin.json 的公开字段；未知字段按规范忽略并保留在 Raw 中供扩展使用。
type Manifest struct {
	Schema       string                     `json:"$schema"`
	Name         string                     `json:"name"`
	Version      string                     `json:"version,omitempty"`
	Description  string                     `json:"description,omitempty"`
	Author       *Author                    `json:"author,omitempty"`
	Homepage     string                     `json:"homepage,omitempty"`
	Repository   string                     `json:"repository,omitempty"`
	License      string                     `json:"license,omitempty"`
	Keywords     []string                   `json:"keywords,omitempty"`
	Permissions  *Permissions               `json:"permissions,omitempty"`
	ConfigSchema json.RawMessage            `json:"config_schema,omitempty"`
	Extensions   map[string]json.RawMessage `json:"extensions,omitempty"`
}

// BadseedExtension 是插件在本平台的展示与运行扩展（放在 extensions["com.badseed"]），
// 其他 Agent Plugins 客户端会按规范忽略未知扩展，不影响包的可移植性。
type BadseedExtension struct {
	Title            string   `json:"title,omitempty"`
	Tagline          string   `json:"tagline,omitempty"`
	Icon             string   `json:"icon,omitempty"`
	Accent           string   `json:"accent,omitempty"`
	Steps            []string `json:"steps,omitempty"`
	InputLabel       string   `json:"input_label,omitempty"`
	InputPlaceholder string   `json:"input_placeholder,omitempty"`
	InputHint        string   `json:"input_hint,omitempty"`
	DefaultPrompt    string   `json:"default_prompt,omitempty"`
}

func ParseManifest(raw []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, fmt.Errorf("plugin.json 不是合法 JSON：%w", err)
	}
	if err := ValidateManifest(m); err != nil {
		return m, err
	}
	return m, nil
}

func ValidateManifest(m Manifest) error {
	if strings.TrimSpace(m.Schema) == "" {
		return errors.New("plugin.json 缺少 $schema")
	}
	if !strings.HasPrefix(strings.TrimSpace(m.Schema), "https://agent-plugins.org/schemas/") {
		return errors.New("plugin.json 的 $schema 必须是 Agent Plugins 规范地址")
	}
	if !ValidName(m.Name) {
		return errors.New("插件名称必须是小写字母、数字、- 或 . 组成（1-64 位，首尾不是符号，不能有 -- 或 ..）")
	}
	if len(m.Description) > 1024 {
		return errors.New("插件描述最多 1024 字")
	}
	if len(m.Keywords) > 32 {
		return errors.New("插件关键词最多 32 个")
	}
	if err := ValidateConfigSchema(m.ConfigSchema); err != nil {
		return err
	}
	return nil
}

func (m Manifest) Badseed() BadseedExtension {
	var ext BadseedExtension
	if raw, ok := m.Extensions["com.badseed"]; ok {
		_ = json.Unmarshal(raw, &ext)
	}
	return ext
}

// Skill 是 Agent Skills 标准中的 SKILL.md：YAML frontmatter 至少包含 name 与 description，正文是工作流说明。
type Skill struct {
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	License       string         `json:"license,omitempty"`
	Compatibility string         `json:"compatibility,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	Body          string         `json:"body"`
	Raw           string         `json:"raw,omitempty"`
	RelPath       string         `json:"rel_path,omitempty"`
}

type skillFront struct {
	Name          string         `yaml:"name"`
	Description   string         `yaml:"description"`
	License       string         `yaml:"license"`
	Compatibility string         `yaml:"compatibility"`
	Metadata      map[string]any `yaml:"metadata"`
}

var skillNameRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)

func ValidSkillName(name string) bool {
	return skillNameRE.MatchString(name) && !strings.Contains(name, "--")
}

// ParseSkill 解析 Agent Skills 规定的 SKILL.md。
func ParseSkill(raw []byte) (Skill, error) {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return Skill{}, errors.New("SKILL.md 缺少 YAML frontmatter（必须以 --- 开头）")
	}
	rest := text[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return Skill{}, errors.New("SKILL.md 的 frontmatter 没有结束标记 ---")
	}
	head := rest[:end]
	body := rest[end+4:]
	body = strings.TrimPrefix(body, "\n")
	var f skillFront
	if err := yaml.Unmarshal([]byte(head), &f); err != nil {
		return Skill{}, fmt.Errorf("SKILL.md frontmatter 不是合法 YAML：%w", err)
	}
	f.Name = strings.TrimSpace(f.Name)
	f.Description = strings.TrimSpace(f.Description)
	if f.Name == "" || f.Description == "" {
		return Skill{}, errors.New("SKILL.md frontmatter 必须包含 name 和 description")
	}
	if len(f.Name) > 64 || !ValidSkillName(f.Name) {
		return Skill{}, errors.New("SKILL.md 的 name 只能是小写字母、数字和单个 -（1-64 位）")
	}
	if len([]rune(f.Description)) > 1024 {
		return Skill{}, errors.New("SKILL.md 的 description 最多 1024 字")
	}
	return Skill{
		Name: f.Name, Description: f.Description, License: f.License, Compatibility: f.Compatibility,
		Metadata: f.Metadata, Body: strings.TrimSpace(body), Raw: text,
	}, nil
}

// BuildSkill 生成符合 Agent Skills 规范的 SKILL.md 文本（用 YAML 库序列化 frontmatter，避免手写转义出错）。
func BuildSkill(name, description, body string, metadata map[string]any) (string, error) {
	return BuildSkillFull(name, description, body, "", "", metadata)
}

// BuildSkillFull 在 BuildSkill 基础上保留 Agent Skills 的可选 frontmatter 字段（编辑导入包时不丢元数据）。
func BuildSkillFull(name, description, body, license, compatibility string, metadata map[string]any) (string, error) {
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if !ValidSkillName(name) {
		return "", errors.New("技能名称只能是小写字母、数字和单个 -")
	}
	if description == "" {
		return "", errors.New("技能描述不能为空")
	}
	front := map[string]any{"name": name, "description": description}
	if license = strings.TrimSpace(license); license != "" {
		front["license"] = license
	}
	if compatibility = strings.TrimSpace(compatibility); compatibility != "" {
		front["compatibility"] = compatibility
	}
	if len(metadata) > 0 {
		front["metadata"] = metadata
	}
	head, err := yaml.Marshal(front)
	if err != nil {
		return "", err
	}
	return "---\n" + string(head) + "---\n\n" + strings.TrimSpace(body) + "\n", nil
}
