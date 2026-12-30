package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBrowserPolicyNormalizeAndMatch(t *testing.T) {
	root := t.TempDir()
	// 默认不限制
	if ok, _ := BrowserURLAllowed(root, "https://example.com/a"); !ok {
		t.Fatalf("默认浏览器策略不应拦截")
	}
	p, err := SaveBrowserPolicy(root, BrowserPolicy{WhitelistOnly: true, AllowedHosts: []string{"https://Example.com/path", "*.badhope.top", "localhost:3000", "example.com"}})
	if err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if len(p.AllowedHosts) != 3 {
		t.Fatalf("期望去重后 3 个站点，实际 %v", p.AllowedHosts)
	}
	if ok, _ := BrowserURLAllowed(root, "https://example.com/x"); !ok {
		t.Fatalf("example.com 应允许")
	}
	if ok, _ := BrowserURLAllowed(root, "https://sub.badhope.top/"); !ok {
		t.Fatalf("通配站点应允许")
	}
	if ok, reason := BrowserURLAllowed(root, "https://evil.test/"); ok || reason == "" {
		t.Fatalf("未在白名单站点应拦截并给出原因: ok=%v reason=%q", ok, reason)
	}
	if ok, _ := BrowserURLAllowed(root, "file:///etc/passwd"); ok {
		t.Fatalf("非 http(s) 应拦截")
	}
	if _, err := NormalizeBrowserPolicy(BrowserPolicy{WhitelistOnly: true, AllowedHosts: []string{"bad host!"}}); err == nil {
		t.Fatalf("非法域名应报错")
	}
	// 损坏文件不应静默放行
	if err := os.WriteFile(filepath.Join(root, ".badseed", "browser.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, _ := BrowserURLAllowed(root, "https://example.com/"); ok {
		t.Fatalf("损坏策略应拒绝访问")
	}
}
