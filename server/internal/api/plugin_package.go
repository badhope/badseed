package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"badseed.local/internal/agentplugin"
	"badseed.local/internal/mcpclient"
	"badseed.local/internal/workspace"
)

const (
	maxPluginZipBytes = 2 << 20
	maxPluginFiles    = 120
	maxPluginFileSize = 1 << 20
)

// pluginZipPackage 是经过完整校验的 Agent Plugins 1.0 标准包。
// 本地导入与远程目录安装共用这一份解析/校验流水线，避免两套规则漂移。
type pluginZipPackage struct {
	Manifest  agentplugin.Manifest
	Files     map[string][]byte
	Checksum  string // sha256:<hex>
	Declared  agentplugin.Permissions
	Detected  agentplugin.Permissions
	Effective agentplugin.Permissions
}

func sha256Checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func normalizeChecksum(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(v, "sha256:") || v == "" {
		return v
	}
	return "sha256:" + v
}

func detectPluginPermissionsFromFiles(files map[string][]byte) agentplugin.Permissions {
	p := agentplugin.Permissions{Files: true}
	for path, raw := range files {
		lower := strings.ToLower(path)
		switch filepath.Ext(lower) {
		case ".py", ".sh", ".bash", ".js", ".mjs", ".cjs", ".ts", ".rb", ".pl", ".ps1", ".bat", ".cmd":
			p.Scripts = true
		}
		if lower == "mcp.json" {
			var fc struct {
				MCPServers map[string]struct {
					Type string `json:"type"`
					URL  string `json:"url"`
				} `json:"mcpServers"`
			}
			if json.Unmarshal(raw, &fc) == nil {
				for _, sc := range fc.MCPServers {
					p.MCP = true
					if mcpclient.NormalizeType(sc.Type) == "stdio" || strings.TrimSpace(sc.URL) == "" {
						p.Scripts = true
					} else {
						p.Network = true
					}
				}
			}
		}
	}
	return p
}

func effectiveFromDeclared(declared *agentplugin.Permissions, detected agentplugin.Permissions) agentplugin.Permissions {
	eff := detected
	if declared != nil {
		eff.MCP = eff.MCP || declared.MCP
		eff.Network = eff.Network || declared.Network
		eff.Files = eff.Files || declared.Files
		eff.Scripts = eff.Scripts || declared.Scripts
	}
	return eff
}

func pluginDirPermissions(dir string, manifest agentplugin.Manifest, mcpRaw string) agentplugin.Permissions {
	detected := agentplugin.Permissions{Files: true}
	if strings.TrimSpace(dir) != "" {
		_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			switch filepath.Ext(strings.ToLower(d.Name())) {
			case ".py", ".sh", ".bash", ".js", ".mjs", ".cjs", ".ts", ".rb", ".pl", ".ps1", ".bat", ".cmd":
				detected.Scripts = true
			}
			return nil
		})
	}
	if strings.TrimSpace(mcpRaw) != "" {
		detected.MCP = true
		var fc struct {
			MCPServers map[string]struct {
				Type string `json:"type"`
				URL  string `json:"url"`
			} `json:"mcpServers"`
		}
		if json.Unmarshal([]byte(mcpRaw), &fc) == nil {
			for _, sc := range fc.MCPServers {
				if mcpclient.NormalizeType(sc.Type) == "stdio" || strings.TrimSpace(sc.URL) == "" {
					detected.Scripts = true
				} else {
					detected.Network = true
				}
			}
		}
	}
	_ = manifest
	return detected
}

func permissionLabels(p agentplugin.Permissions) []string {
	keys := p.Keys()
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, agentplugin.PermissionLabel(k))
	}
	return out
}

func parsePluginZip(data []byte) (*pluginZipPackage, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("插件包为空")
	}
	if len(data) > maxPluginZipBytes {
		return nil, fmt.Errorf("插件包不能超过 2MB")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("不是合法的 ZIP 文件")
	}
	if len(zr.File) == 0 || len(zr.File) > maxPluginFiles {
		return nil, fmt.Errorf("插件包为空或文件数量超过 %d", maxPluginFiles)
	}
	files := map[string][]byte{}
	total := 0
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		if zf.Mode()&os.ModeSymlink != 0 || zf.Mode()&os.ModeDevice != 0 {
			return nil, fmt.Errorf("插件包里不能包含符号链接或设备文件")
		}
		name := strings.ReplaceAll(zf.Name, "\\", "/")
		name = strings.TrimPrefix(name, "./")
		clean := filepath.ToSlash(filepath.Clean(name))
		if clean == "." || clean == "" || strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") || clean == ".badseed" || strings.HasPrefix(clean, ".badseed/") {
			return nil, fmt.Errorf("插件包包含不安全的路径：%s", zf.Name)
		}
		if _, dup := files[clean]; dup {
			return nil, fmt.Errorf("插件包包含重复文件：%s", clean)
		}
		if zf.UncompressedSize64 > maxPluginFileSize || len(files) > maxPluginFiles {
			return nil, fmt.Errorf("插件包单个文件过大或文件过多")
		}
		rc, err := zf.Open()
		if err != nil {
			return nil, fmt.Errorf("读取插件包条目失败")
		}
		raw, rerr := io.ReadAll(io.LimitReader(rc, maxPluginFileSize+1))
		_ = rc.Close()
		if rerr != nil || len(raw) > maxPluginFileSize {
			return nil, fmt.Errorf("插件包条目读取失败或过大")
		}
		total += len(raw)
		if total > maxPluginZipBytes {
			return nil, fmt.Errorf("解压后的插件包不能超过 2MB")
		}
		files[clean] = raw
	}
	// 有些打包工具会把插件放在顶层文件夹里；自动剥掉唯一的公共目录。
	manifestRaw, ok := files["plugin.json"]
	if !ok {
		prefix := ""
		for p := range files {
			if i := strings.Index(p, "/"); i > 0 && (prefix == "" || prefix == p[:i]) {
				prefix = p[:i]
			} else {
				prefix = ""
				break
			}
		}
		if prefix != "" {
			trimmed := map[string][]byte{}
			for p, raw := range files {
				if strings.HasPrefix(p, prefix+"/") {
					trimmed[strings.TrimPrefix(p, prefix+"/")] = raw
				}
			}
			if _, ok := trimmed["plugin.json"]; ok {
				files = trimmed
				manifestRaw = files["plugin.json"]
				ok = true
			}
		}
	}
	if !ok {
		return nil, fmt.Errorf("插件包缺少根目录 plugin.json（Agent Plugins 1.0 规范）")
	}
	manifest, err := agentplugin.ParseManifest(manifestRaw)
	if err != nil {
		return nil, err
	}
	if reservedSpecialtyIDs[manifest.Name] {
		return nil, fmt.Errorf("插件标识与内置专项重名，请修改 plugin.json 的 name")
	}
	skillCount := 0
	for p, raw := range files {
		if strings.HasPrefix(p, "skills/") && strings.HasSuffix(p, "/SKILL.md") && strings.Count(p, "/") == 2 {
			sk, serr := agentplugin.ParseSkill(raw)
			if serr != nil {
				return nil, fmt.Errorf("%s：%s", p, serr.Error())
			}
			if filepath.Base(filepath.Dir(p)) != sk.Name {
				return nil, fmt.Errorf("%s 的 name 必须与所在目录名一致", p)
			}
			skillCount++
		}
	}
	if skillCount == 0 {
		return nil, fmt.Errorf("插件包至少需要一个 skills/<name>/SKILL.md（Agent Skills 规范）")
	}
	if raw, ok := files["mcp.json"]; ok {
		var fc struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if json.Unmarshal(raw, &fc) != nil || fc.MCPServers == nil {
			return nil, fmt.Errorf("mcp.json 需要包含 mcpServers 对象（Agent Plugins mcp.schema.json）")
		}
		for sname, sraw := range fc.MCPServers {
			var sc mcpclient.ServerConfig
			if json.Unmarshal(sraw, &sc) != nil {
				return nil, fmt.Errorf("mcp.json 的「%s」配置无法解析", sname)
			}
			if err := mcpclient.ValidateServerConfig(sc); err != nil {
				return nil, fmt.Errorf("mcp.json 的「%s」%s", sname, err.Error())
			}
		}
	}
	declared := agentplugin.Permissions{}
	if manifest.Permissions != nil {
		declared = *manifest.Permissions
	}
	detected := detectPluginPermissionsFromFiles(files)
	pkg := &pluginZipPackage{
		Manifest: manifest, Files: files, Checksum: sha256Checksum(data),
		Declared: declared, Detected: detected, Effective: effectiveFromDeclared(manifest.Permissions, detected),
	}
	return pkg, nil
}

func (a *API) installParsedPlugin(root string, pkg *pluginZipPackage) (customPluginPackage, error) {
	var zero customPluginPackage
	dir, err := pluginDirPath(root, pkg.Manifest.Name)
	if err != nil {
		return zero, err
	}
	// 覆盖安装已有插件不受 50 个上限影响。
	if _, stErr := os.Stat(filepath.Join(dir, "plugin.json")); stErr != nil {
		if existing, _ := a.listCustomPlugins(root); len(existing) >= 50 {
			return zero, fmt.Errorf("最多安装 50 个自定义专项")
		}
	}
	_ = os.RemoveAll(dir)
	for p, raw := range pkg.Files {
		if _, err := workspace.WriteInternal(root, ".badseed/plugins/"+pkg.Manifest.Name+"/"+p, string(raw)); err != nil {
			_ = os.RemoveAll(dir)
			return zero, fmt.Errorf("写入插件包失败：%s", err.Error())
		}
	}
	loaded, err := loadCustomPlugin(root, pkg.Manifest.Name)
	if err != nil {
		_ = os.RemoveAll(dir)
		return zero, fmt.Errorf("插件包校验失败：%s", err.Error())
	}
	return loaded, nil
}
