//go:build windows

package winclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"badseed.local/desktop/assets"
	"badseed.local/desktop/internal/buildinfo"
	"badseed.local/desktop/internal/desktop"
	"golang.org/x/sys/windows/registry"
)

const (
	webView2ClientGUID = "{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"
	webView2Download   = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"
	runRegistryKey     = `Software\Microsoft\Windows\CurrentVersion\Run`
	runRegistryValue   = "BadseedDesktop"
)

// webView2RuntimeVersion 从注册表读取已安装的 WebView2 Evergreen Runtime 版本。
func webView2RuntimeVersion() string {
	paths := []string{
		`SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\` + webView2ClientGUID,
		`SOFTWARE\Microsoft\EdgeUpdate\Clients\` + webView2ClientGUID,
	}
	views := []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY, 0}
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		for _, p := range paths {
			for _, view := range views {
				k, err := registry.OpenKey(root, p, registry.QUERY_VALUE|view)
				if err != nil {
					continue
				}
				pv, _, err := k.GetStringValue("pv")
				_ = k.Close()
				if err == nil && pv != "" && pv != "0.0.0.0" {
					return pv
				}
			}
		}
	}
	return ""
}

func autoStartCommand() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return `"` + filepath.Clean(exe) + `" --minimized`, nil
}

func isAutoStartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runRegistryKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetStringValue(runRegistryValue)
	if err != nil {
		return false
	}
	want, err := autoStartCommand()
	if err != nil {
		return strings.TrimSpace(val) != ""
	}
	return strings.EqualFold(strings.TrimSpace(val), want)
}

func setAutoStart(enabled bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runRegistryKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return fmt.Errorf("无法打开开机自启注册表项：%w", err)
	}
	defer k.Close()
	if enabled {
		cmd, err := autoStartCommand()
		if err != nil {
			return err
		}
		if err := k.SetStringValue(runRegistryValue, cmd); err != nil {
			return fmt.Errorf("写入开机自启失败：%w", err)
		}
		return nil
	}
	if err := k.DeleteValue(runRegistryValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("关闭开机自启失败：%w", err)
	}
	return nil
}

// ensureIconFile 把内嵌 ICO 写到本地数据目录，供 LoadImageW 加载托盘与窗口图标。
func ensureIconFile(dir string) (string, error) {
	if len(assets.Icon) == 0 {
		return "", errors.New("内嵌图标为空")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "badseed.ico")
	old, err := os.ReadFile(path)
	if err == nil && len(old) == len(assets.Icon) && string(old) == string(assets.Icon) {
		return path, nil
	}
	if err := os.WriteFile(path, assets.Icon, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

type selfCheckReport struct {
	App                string `json:"app"`
	Version            string `json:"version"`
	Commit             string `json:"commit"`
	BuiltAt            string `json:"built_at"`
	GOOS               string `json:"goos"`
	GOARCH             string `json:"goarch"`
	ExePath            string `json:"exe_path"`
	ConfigPath         string `json:"config_path"`
	DataDir            string `json:"data_dir"`
	ServerConfigured   bool   `json:"server_configured"`
	WebView2Runtime    string `json:"webview2_runtime"`
	WebView2Available  bool   `json:"webview2_available"`
	AutoStartSupported bool   `json:"autostart_supported"`
	CheckedAt          string `json:"checked_at"`
}

func buildSelfCheckReport() selfCheckReport {
	exe, _ := os.Executable()
	cfgPath, _ := desktop.ConfigPath()
	dataDir, _ := desktop.LocalDataDir()
	cfg, _ := desktop.LoadConfig(cfgPath)
	rt := webView2RuntimeVersion()
	return selfCheckReport{
		App:                buildinfo.AppName,
		Version:            buildinfo.Version,
		Commit:             buildinfo.Commit,
		BuiltAt:            buildinfo.BuiltAt,
		GOOS:               "windows",
		GOARCH:             "amd64",
		ExePath:            exe,
		ConfigPath:         cfgPath,
		DataDir:            dataDir,
		ServerConfigured:   strings.TrimSpace(cfg.ServerURL) != "",
		WebView2Runtime:    rt,
		WebView2Available:  rt != "",
		AutoStartSupported: true,
		CheckedAt:          time.Now().Format(time.RFC3339),
	}
}

func writeSelfCheckReport(path string, report selfCheckReport) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if path == "-" {
		_, err = os.Stdout.Write(data)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil && filepath.Dir(path) != "." {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
