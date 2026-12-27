package desktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseDesktopReleaseTag(t *testing.T) {
	good := map[string]string{
		"desktop-v1.0.0":      "1.0.0",
		"desktop-v1.2.3":      "1.2.3",
		"desktop-v2.0.0-beta": "2.0.0-beta",
	}
	for tag, want := range good {
		got, ok := ParseDesktopReleaseTag(tag)
		if !ok || got != want {
			t.Fatalf("ParseDesktopReleaseTag(%q) = %q,%v want %q", tag, got, ok, want)
		}
	}
	for _, tag := range []string{"v1.25.2", "desktop-v1.0", "desktop-vx.y.z", "", "desktop-1.0.0"} {
		if got, ok := ParseDesktopReleaseTag(tag); ok {
			t.Fatalf("ParseDesktopReleaseTag(%q) unexpectedly ok = %q", tag, got)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"v1.0.0", "1.0.0", 0},
		{"1.0.1", "1.0.0", 1},
		{"1.0.0", "1.0.1", -1},
		{"1.10.0", "1.9.9", 1},
		{"2.0.0", "1.99.99", 1},
		{"1.0.0-beta", "1.0.0", 0},
	}
	for _, c := range cases {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Fatalf("CompareVersions(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestCheckUpdate(t *testing.T) {
	body := `[
	  {"tag_name":"v1.25.2","html_url":"https://example.com/v1.25.2","draft":false,"prerelease":false},
	  {"tag_name":"desktop-v1.0.0","html_url":"https://example.com/desktop-v1.0.0","draft":false,"prerelease":false},
	  {"tag_name":"desktop-v1.1.0","html_url":"https://example.com/desktop-v1.1.0","draft":false,"prerelease":true},
	  {"tag_name":"desktop-v1.0.2","html_url":"https://example.com/desktop-v1.0.2","draft":false,"prerelease":false,
	   "assets":[{"name":"BadseedDesktop-windows-amd64.exe","browser_download_url":"https://example.com/dl/BadseedDesktop.exe"},{"name":"sha256","browser_download_url":"https://example.com/dl/sha"}]}
	]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/vnd.github+json" {
			t.Errorf("missing accept header: %q", r.Header.Get("Accept"))
		}
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	info, err := CheckUpdate(context.Background(), srv.Client(), srv.URL, "1.0.0")
	if err != nil {
		t.Fatalf("CheckUpdate: %v", err)
	}
	if !info.Available || info.Version != "1.0.2" || info.Tag != "desktop-v1.0.2" {
		t.Fatalf("unexpected update info: %+v", info)
	}
	if info.AssetURL != "https://example.com/dl/BadseedDesktop.exe" || info.URL != "https://example.com/desktop-v1.0.2" {
		t.Fatalf("unexpected urls: %+v", info)
	}
	// 当前已是最新
	info2, err := CheckUpdate(context.Background(), srv.Client(), srv.URL, "1.0.2")
	if err != nil || info2.Available {
		t.Fatalf("expected no update: %+v err=%v", info2, err)
	}
	// 服务端异常
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer bad.Close()
	if _, err := CheckUpdate(context.Background(), bad.Client(), bad.URL, "1.0.0"); err == nil {
		t.Fatal("expected error for 500")
	}
	limited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) }))
	defer limited.Close()
	if _, err := CheckUpdate(context.Background(), limited.Client(), limited.URL, "1.0.0"); err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "限流") {
		t.Fatalf("403 should return friendly rate-limit error, got %v", err)
	}
}
