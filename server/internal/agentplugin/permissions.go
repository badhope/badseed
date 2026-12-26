package agentplugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// Permissions 是插件可选声明的能力边界清单，放在 plugin.json 顶层 permissions 字段。
// 其它 Agent Plugins 客户端会忽略未知字段，不影响标准包兼容性。
type Permissions struct {
	MCP     bool `json:"mcp,omitempty"`
	Network bool `json:"network,omitempty"`
	Files   bool `json:"files,omitempty"`
	Scripts bool `json:"scripts,omitempty"`
}

func (p Permissions) Empty() bool {
	return !p.MCP && !p.Network && !p.Files && !p.Scripts
}

// Keys 返回稳定顺序的权限键，便于比较与展示。
func (p Permissions) Keys() []string {
	out := make([]string, 0, 4)
	if p.MCP {
		out = append(out, "mcp")
	}
	if p.Network {
		out = append(out, "network")
	}
	if p.Files {
		out = append(out, "files")
	}
	if p.Scripts {
		out = append(out, "scripts")
	}
	return out
}

func (p Permissions) ContainsAll(base Permissions) bool {
	if base.MCP && !p.MCP || base.Network && !p.Network || base.Files && !p.Files || base.Scripts && !p.Scripts {
		return false
	}
	return true
}

// AddedKeys 返回 next 相比 prev 新增的权限键。
func AddedKeys(prev, next Permissions) []string {
	var out []string
	for _, k := range next.Keys() {
		if !containsKey(prev.Keys(), k) {
			out = append(out, k)
		}
	}
	return out
}

func RemovedKeys(prev, next Permissions) []string {
	var out []string
	for _, k := range prev.Keys() {
		if !containsKey(next.Keys(), k) {
			out = append(out, k)
		}
	}
	return out
}

func containsKey(list []string, key string) bool {
	for _, k := range list {
		if k == key {
			return true
		}
	}
	return false
}

func PermissionLabel(key string) string {
	switch key {
	case "mcp":
		return "MCP 工具"
	case "network":
		return "网络访问"
	case "files":
		return "工作区文件"
	case "scripts":
		return "本地脚本"
	default:
		return key
	}
}

// ValidateConfigSchema 校验插件 config_schema 是合法的 object 类型 JSON Schema。
func ValidateConfigSchema(raw json.RawMessage) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if len(raw) > 32<<10 {
		return errors.New("config_schema 最多 32KB")
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return errors.New("config_schema 必须是合法的 JSON Schema 对象")
	}
	if typ, _ := root["type"].(string); typ != "object" {
		return errors.New("config_schema 的 type 必须是 object")
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		return fmt.Errorf("config_schema 解析失败：%w", err)
	}
	if _, err := schema.Resolve(nil); err != nil {
		return fmt.Errorf("config_schema 校验失败：%w", err)
	}
	return nil
}

// ResolveConfigSchema 返回编译后的 Schema，用于保存配置时校验。
func ResolveConfigSchema(raw json.RawMessage) (*jsonschema.Resolved, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, fmt.Errorf("config_schema 不是合法的 JSON Schema：%w", err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("config_schema 校验失败：%w", err)
	}
	return resolved, nil
}

// ValidateConfigValues 按插件 Schema 校验用户保存的配置对象。
func ValidateConfigValues(raw json.RawMessage, values map[string]any) error {
	if strings.TrimSpace(string(raw)) == "" || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	resolved, err := ResolveConfigSchema(raw)
	if err != nil {
		return err
	}
	if resolved == nil {
		return nil
	}
	if values == nil {
		values = map[string]any{}
	}
	if err := resolved.Validate(values); err != nil {
		return fmt.Errorf("配置不符合插件声明的 Schema：%w", err)
	}
	return nil
}
