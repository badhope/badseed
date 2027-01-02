package safehttp

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestBlocked(t *testing.T) {
	bad := []string{
		"127.0.0.1", "10.0.0.5", "192.168.1.1", "172.16.0.1", "169.254.169.254",
		"100.64.0.1", "0.0.0.0", "224.0.0.1", "240.0.0.1", "192.0.0.1", "192.0.2.1",
		"198.18.0.1", "198.51.100.1", "203.0.113.1", "::1", "fc00::1", "fe80::1",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254", "2001:db8::1", "64:ff9b::7f00:1",
		"192.88.99.1", "2002:c000:0201::1", "fe80::1%eth0",
	}
	for _, s := range bad {
		if !blocked(parseIP(s)) {
			t.Errorf("%s should be blocked", s)
		}
	}
	if blocked(parseIP("8.8.8.8")) || blocked(parseIP("1.1.1.1")) || blocked(parseIP("2606:4700:4700::1111")) {
		t.Error("public ip blocked")
	}
	if !blocked(netip.Addr{}) {
		t.Error("invalid ip should be blocked")
	}
}

func TestValidPublicURL(t *testing.T) {
	good := []string{"https://example.com/v1", "http://8.8.8.8:80/path"}
	for _, u := range good {
		if err := ValidPublicURL(u); err != nil {
			t.Errorf("ValidPublicURL(%q) = %v, want nil", u, err)
		}
	}
	bad := []string{
		"", "ftp://example.com", "file:///etc/passwd", "http://127.0.0.1:80",
		"http://[::1]/", "http://169.254.169.254/latest/meta-data", "http://192.168.1.1",
		"http:///nohost", strings.Repeat("https://example.com/", 200),
	}
	for _, u := range bad {
		if err := ValidPublicURL(u); err == nil {
			t.Errorf("ValidPublicURL(%q) want error", u)
		}
	}
}

func TestNewClientBlocksPrivateAndNonStandardPorts(t *testing.T) {
	c := NewClient(5 * time.Second)
	tr, ok := c.Transport.(*http.Transport)
	if !ok || tr.DialContext == nil {
		t.Fatal("transport dialer missing")
	}
	ctx := context.Background()
	for _, addr := range []string{"127.0.0.1:80", "10.0.0.1:443", "localhost:443", "8.8.8.8:8080"} {
		if _, err := tr.DialContext(ctx, "tcp", addr); err == nil {
			t.Errorf("dial %s should be rejected", addr)
		}
	}
}

func TestRedirectPolicy(t *testing.T) {
	c := NewClient(time.Second)
	if c.CheckRedirect == nil {
		t.Fatal("missing redirect policy")
	}
	req, _ := http.NewRequest("GET", "ftp://example.com/a", nil)
	if err := c.CheckRedirect(req, nil); err == nil {
		t.Error("ftp redirect should be rejected")
	}
	req2, _ := http.NewRequest("GET", "https://example.com/b", nil)
	if err := c.CheckRedirect(req2, make([]*http.Request, 5)); err == nil {
		t.Error("too many redirects should be rejected")
	}
	if err := c.CheckRedirect(req2, make([]*http.Request, 1)); err != nil {
		t.Errorf("valid https redirect rejected: %v", err)
	}
}

func TestModelClientHeaderTimeout(t *testing.T) {
	c := NewModelClient(0)
	if c.Timeout != 0 {
		t.Errorf("timeout = %v, want 0", c.Timeout)
	}
	if c.Transport.(*http.Transport).ResponseHeaderTimeout != 180*time.Second {
		t.Error("model client header timeout should be 180s")
	}
	c = NewModelClient(600 * time.Second)
	if got := c.Transport.(*http.Transport).ResponseHeaderTimeout; got != 600*time.Second {
		t.Errorf("header timeout = %v, want 600s", got)
	}
}

func TestDefaultClientTimeout(t *testing.T) {
	c := NewClient(0)
	if got := c.Transport.(*http.Transport).ResponseHeaderTimeout; got != 10*time.Second {
		t.Errorf("header timeout = %v, want 10s", got)
	}
}

func parseIP(s string) netip.Addr {
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}
	}
	return ip
}
