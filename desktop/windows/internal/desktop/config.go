// Package desktop 提供 Windows 桌面客户端与平台无关的核心逻辑：
// 配置读写、服务器地址校验、健康检查、更新检查与本地连接页生成。
package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DefaultServerURL 是 Badseed 官方站点的默认地址。
	DefaultServerURL = "https://bs.badhope.top"
	// MaxRecentServers 是连接页与托盘菜单保留的最近服务器数量。
	MaxRecentServers = 6
	configDirName    = "Badseed Desktop"
)

// Config 是 Windows 桌面端保存在 %APPDATA%\Badseed Desktop\config.json 的配置。
type Config struct {
	ServerURL            string   `json:"server_url,omitempty"`
	RecentServers        []string `json:"recent_servers,omitempty"`
	WindowX              int      `json:"window_x,omitempty"`
	WindowY              int      `json:"window_y,omitempty"`
	WindowWidth          int      `json:"window_width,omitempty"`
	WindowHeight         int      `json:"window_height,omitempty"`
	Maximized            bool     `json:"maximized,omitempty"`
	CloseToTray          bool     `json:"close_to_tray"`
	HotkeyEnabled        bool     `json:"hotkey_enabled"`
	NotificationsEnabled bool     `json:"notifications_enabled"`
	AutoCheckUpdate      bool     `json:"auto_check_update"`
	LastNotifiedUpdate   string   `json:"last_notified_update,omitempty"`
}

// DefaultConfig 返回首次运行时的默认设置。
func DefaultConfig() Config {
	return Config{
		CloseToTray:          true,
		HotkeyEnabled:        true,
		NotificationsEnabled: true,
		AutoCheckUpdate:      true,
	}
}

// ConfigDir 返回配置目录（Roaming AppData）。
func ConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("无法定位用户配置目录：%w", err)
	}
	return filepath.Join(base, configDirName), nil
}

// ConfigPath 返回配置文件完整路径。
func ConfigPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// LocalDataDir 返回本地数据目录（LocalAppData），用于 WebView2 用户数据与图标缓存。
func LocalDataDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("无法定位用户本地数据目录：%w", err)
	}
	return filepath.Join(base, configDirName), nil
}

// LoadConfig 读取配置；文件不存在时返回默认配置且不报错。
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("读取配置失败：%w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return cfg, nil
	}
	var loaded Config
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return cfg, fmt.Errorf("配置文件不是合法 JSON：%w", err)
	}
	loaded.RecentServers = dedupeServers(loaded.RecentServers)
	if len(loaded.RecentServers) > MaxRecentServers {
		loaded.RecentServers = loaded.RecentServers[:MaxRecentServers]
	}
	if loaded.WindowWidth < 0 || loaded.WindowHeight < 0 {
		loaded.WindowWidth, loaded.WindowHeight = 0, 0
	}
	return loaded, nil
}

// SaveConfig 原子写入配置（先写临时文件再重命名），权限仅当前用户可读写。
func SaveConfig(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("创建配置目录失败：%w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("编码配置失败：%w", err)
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("写入配置失败：%w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("保存配置失败：%w", err)
	}
	return nil
}

// AddRecent 将服务器地址放到最近列表最前并去重（最多 MaxRecentServers 个）。
func (c *Config) AddRecent(server string) {
	list := make([]string, 0, len(c.RecentServers)+1)
	list = append(list, server)
	for _, s := range c.RecentServers {
		if s != server {
			list = append(list, s)
		}
	}
	if len(list) > MaxRecentServers {
		list = list[:MaxRecentServers]
	}
	c.RecentServers = list
}

func dedupeServers(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) >= MaxRecentServers {
			break
		}
	}
	return out
}
