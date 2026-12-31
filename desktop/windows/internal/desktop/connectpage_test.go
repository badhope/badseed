package desktop

import (
	"html"
	"strings"
	"testing"
)

func TestConnectPageHTML(t *testing.T) {
	raw := ConnectPageHTML(ConnectPageData{
		Version:     "1.0.0",
		DefaultURL:  "https://bs.badhope.top",
		Recent:      []string{"https://bs.badhope.top", "https://self.example.com/badseed"},
		CloseToTray: true,
	})
	html := html.UnescapeString(raw)
	for _, want := range []string{
		"Badseed Desktop", "BADSEED · WINDOWS CLIENT", "连接到你的 Badseed", "https://bs.badhope.top",
		"https://self.example.com/badseed", "window.badseedConnect", "__badseedConnectResult",
		"v1.0.0", "Ctrl+Alt+B", "系统自带 WebView2", "关闭收进托盘",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("connect page missing %q", want)
		}
	}
	if strings.Contains(html, "{{.") || strings.Contains(html, "{{if") {
		t.Fatal("connect page still contains template markers")
	}
}

func TestConnectPageEscapesRecentURL(t *testing.T) {
	html := ConnectPageHTML(ConnectPageData{
		Recent: []string{`https://example.com/" onmouseover="alert(1)`},
	})
	if strings.Contains(html, `onmouseover="alert(1)"`) {
		t.Fatal("recent server URL was not escaped")
	}
	if !strings.Contains(html, "onmouseover") {
		t.Fatal("escaped URL content should still be present as text")
	}
}

func TestSetBuildVersion(t *testing.T) {
	old := buildVersion
	defer func() { buildVersion = old }()
	SetBuildVersion("1.2.3")
	if got := desktopVersionForUA(); got != "1.2.3" {
		t.Fatalf("UA version = %q", got)
	}
	SetBuildVersion("   ")
	if got := desktopVersionForUA(); got != "1.2.3" {
		t.Fatalf("blank version should not override: %q", got)
	}
}

func TestConnectPageInitialErrorAndAccessibility(t *testing.T) {
	raw := ConnectPageHTML(ConnectPageData{
		Version:      "1.0.3",
		DefaultURL:   "https://bs.badhope.top",
		InitialError: `无法连接 <offline>：timeout`,
	})
	if !strings.Contains(raw, `data-kind="err"`) {
		t.Fatal("initial error should render error state")
	}
	page := html.UnescapeString(raw)
	if !strings.Contains(page, "无法连接 <offline>：timeout") {
		t.Fatal("initial error text missing")
	}
	if strings.Contains(raw, `无法连接 <offline>`) {
		t.Fatal("initial error must be HTML-escaped")
	}
	for _, want := range []string{
		`aria-describedby="server-hint"`, `id="server-hint"`, `button:focus-visible`,
		`min-height: 44px`, `prefers-reduced-motion`, `data.ok === false`, `__badseedRetry`,
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("connect page missing accessibility detail %q", want)
		}
	}
}
