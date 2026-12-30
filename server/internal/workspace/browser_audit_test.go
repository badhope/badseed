package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBrowserDeepPolicyDefaultAndAudit(t *testing.T) {
	root := t.TempDir()
	p, err := LoadBrowserPolicy(root)
	if err != nil {
		t.Fatalf("load default policy: %v", err)
	}
	if p.DeepEnabled || p.IsolateTabs {
		t.Fatalf("deep capabilities must be off by default: %+v", p)
	}
	if _, err := SaveBrowserPolicy(root, BrowserPolicy{WhitelistOnly: true, AllowedHosts: []string{"example.com"}, DeepEnabled: true, IsolateTabs: true}); err != nil {
		t.Fatalf("save policy: %v", err)
	}
	p, err = LoadBrowserPolicy(root)
	if err != nil || !p.DeepEnabled || !p.IsolateTabs || !p.WhitelistOnly {
		t.Fatalf("deep policy not persisted: %+v err=%v", p, err)
	}
	AppendBrowserAudit(root, BrowserAuditEvent{Kind: "navigate", Tool: "browser_navigate", URL: "https://example.com/a", OK: true})
	AppendBrowserAudit(root, BrowserAuditEvent{Kind: "click", Tool: "browser_click", Action: "提交", OK: true})
	events, err := ReadBrowserAudit(root, 10)
	if err != nil || len(events) != 2 || events[0].Kind != "navigate" || events[1].Kind != "click" {
		t.Fatalf("audit events wrong: %+v err=%v", events, err)
	}
	if err := ClearBrowserAudit(root); err != nil {
		t.Fatalf("clear audit: %v", err)
	}
	events, _ = ReadBrowserAudit(root, 10)
	if len(events) != 0 {
		t.Fatalf("audit not cleared: %+v", events)
	}
}

func TestBrowserDownloadDeleteBoundary(t *testing.T) {
	root := t.TempDir()
	dlDir := filepath.Join(root, "browser-output", "downloads")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "report.pdf"), []byte("pdf"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	list := ListBrowserDownloads(root)
	if len(list) != 1 || list[0].Name != "report.pdf" || list[0].Path != "browser-output/downloads/report.pdf" {
		t.Fatalf("download list wrong: %+v", list)
	}
	if err := DeleteBrowserDownload(root, "browser-output/../keep.txt"); err == nil {
		t.Fatalf("path traversal should be rejected")
	}
	if err := DeleteBrowserDownload(root, "keep.txt"); err == nil {
		t.Fatalf("deleting outside downloads should be rejected")
	}
	if _, err := os.Stat(filepath.Join(root, "keep.txt")); err != nil {
		t.Fatalf("keep.txt must remain: %v", err)
	}
	if err := DeleteBrowserDownload(root, "browser-output/downloads/report.pdf"); err != nil {
		t.Fatalf("delete download: %v", err)
	}
	if len(ListBrowserDownloads(root)) != 0 {
		t.Fatalf("download should be removed")
	}
}
