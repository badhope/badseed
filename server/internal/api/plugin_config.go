package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"badseed.local/internal/agentplugin"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

const maxPluginConfigBytes = 64 << 10

type pluginConfigFile struct {
	Values    map[string]any `json:"values"`
	UpdatedAt int64          `json:"updated_at"`
}

func pluginConfigRel(name string) string {
	return ".badseed/plugin-data/" + name + "/config.json"
}

func loadPluginConfigFile(root, name string) pluginConfigFile {
	out := pluginConfigFile{Values: map[string]any{}}
	full, _, err := workspace.ResolveInternal(root, pluginConfigRel(name))
	if err != nil {
		return out
	}
	raw, err := readRegularLimited(full, maxPluginConfigBytes)
	if err != nil || len(raw) == 0 {
		return out
	}
	var loaded pluginConfigFile
	if json.Unmarshal(raw, &loaded) != nil {
		return out
	}
	if loaded.Values == nil {
		loaded.Values = map[string]any{}
	}
	return loaded
}

func savePluginConfigFile(root, name string, values map[string]any) (pluginConfigFile, error) {
	if values == nil {
		values = map[string]any{}
	}
	rawValues, err := json.Marshal(values)
	if err != nil {
		return pluginConfigFile{}, err
	}
	if len(rawValues) > maxPluginConfigBytes {
		return pluginConfigFile{}, errors.New("配置内容超过 64KB")
	}
	file := pluginConfigFile{Values: values, UpdatedAt: time.Now().Unix()}
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return pluginConfigFile{}, err
	}
	if len(raw) > maxPluginConfigBytes+8<<10 {
		return pluginConfigFile{}, errors.New("配置内容超过 64KB")
	}
	if _, err := workspace.WriteInternal(root, pluginConfigRel(name), string(raw)+"\n"); err != nil {
		return pluginConfigFile{}, err
	}
	return file, nil
}

type pluginConfigView struct {
	Name         string          `json:"name"`
	Title        string          `json:"title"`
	Version      string          `json:"version,omitempty"`
	Description  string          `json:"description,omitempty"`
	ConfigSchema json.RawMessage `json:"config_schema"`
	Values       map[string]any  `json:"values"`
	UpdatedAt    int64           `json:"updated_at,omitempty"`
}

func pluginConfigViewFor(root, name string, pkg customPluginPackage) pluginConfigView {
	file := loadPluginConfigFile(root, name)
	man := customPluginManifest(pkg)
	return pluginConfigView{
		Name: name, Title: man.Name, Version: pkg.Manifest.Version, Description: man.Tagline,
		ConfigSchema: pkg.Manifest.ConfigSchema, Values: file.Values, UpdatedAt: file.UpdatedAt,
	}
}

func (a *API) handleListPluginConfigs(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	out := []pluginConfigView{}
	ents, err := os.ReadDir(customPluginsDir(root))
	if err == nil {
		for _, ent := range ents {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			pkg, lerr := loadCustomPlugin(root, ent.Name())
			if lerr != nil || len(pkg.Manifest.ConfigSchema) == 0 || strings.TrimSpace(string(pkg.Manifest.ConfigSchema)) == "null" {
				continue
			}
			out = append(out, pluginConfigViewFor(root, ent.Name(), pkg))
		}
	}
	writeJSON(w, 200, map[string]any{"plugins": out})
}

func (a *API) handleGetPluginConfig(w http.ResponseWriter, r *http.Request, u store.User) {
	name := strings.TrimSpace(r.PathValue("name"))
	if !agentplugin.ValidName(name) {
		writeErr(w, 400, "插件名称不合法")
		return
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	pkg, err := loadCustomPlugin(root, name)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"plugin": pluginConfigViewFor(root, name, pkg)})
}

func (a *API) handlePutPluginConfig(w http.ResponseWriter, r *http.Request, u store.User) {
	name := strings.TrimSpace(r.PathValue("name"))
	if !agentplugin.ValidName(name) {
		writeErr(w, 400, "插件名称不合法")
		return
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	pkg, err := loadCustomPlugin(root, name)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	if len(pkg.Manifest.ConfigSchema) == 0 || strings.TrimSpace(string(pkg.Manifest.ConfigSchema)) == "null" {
		writeErr(w, 400, "这个插件没有声明配置项")
		return
	}
	var in struct {
		Values map[string]any `json:"values"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if in.Values == nil {
		in.Values = map[string]any{}
	}
	if err := agentplugin.ValidateConfigValues(pkg.Manifest.ConfigSchema, in.Values); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	file, err := savePluginConfigFile(root, name, in.Values)
	if err != nil {
		writeErr(w, 400, "保存插件配置失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "plugin": pluginConfigViewFor(root, name, pkg), "updated_at": file.UpdatedAt})
}

// pluginDataDir 返回插件数据目录，供 MCP 配置占位符读取配置值。
func pluginDataDir(root, name string) string {
	return filepath.Join(root, ".badseed", "plugin-data", name)
}
