package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigMissingReturnsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "config.json")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !cfg.CloseToTray || !cfg.HotkeyEnabled || !cfg.NotificationsEnabled || !cfg.AutoCheckUpdate {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.ServerURL != "" || len(cfg.RecentServers) != 0 {
		t.Fatalf("new config should not have server: %+v", cfg)
	}
}

func TestSaveLoadConfigRoundTripAndRecentLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.json")
	cfg := DefaultConfig()
	cfg.ServerURL = "https://bs.badhope.top"
	cfg.WindowX, cfg.WindowY, cfg.WindowWidth, cfg.WindowHeight = 100, 80, 1280, 820
	cfg.Maximized = true
	cfg.CloseToTray = false
	for i := 0; i < MaxRecentServers; i++ {
		cfg.AddRecent("https://s" + string(rune('1'+i)) + ".example.com")
	}
	cfg.AddRecent("https://s3.example.com")  // 重复地址会移到最前
	cfg.AddRecent("https://new.example.com") // 超出上限时最旧的被挤出
	if len(cfg.RecentServers) != MaxRecentServers {
		t.Fatalf("recent len = %d, want %d", len(cfg.RecentServers), MaxRecentServers)
	}
	if cfg.RecentServers[0] != "https://new.example.com" || cfg.RecentServers[1] != "https://s3.example.com" {
		t.Fatalf("recent order = %v", cfg.RecentServers)
	}
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var check map[string]any
	if err := json.Unmarshal(raw, &check); err != nil {
		t.Fatalf("saved config not json: %v", err)
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.ServerURL != cfg.ServerURL || loaded.WindowWidth != 1280 || loaded.Maximized != true || loaded.CloseToTray != false {
		t.Fatalf("roundtrip mismatch: %+v", loaded)
	}
	if len(loaded.RecentServers) != MaxRecentServers || loaded.RecentServers[0] != "https://new.example.com" {
		t.Fatalf("recent roundtrip mismatch: %+v", loaded.RecentServers)
	}
}

func TestLoadConfigRejectsBrokenJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err == nil {
		t.Fatal("expected error for broken json")
	}
	if !cfg.CloseToTray {
		t.Fatalf("should fall back to defaults: %+v", cfg)
	}
}
