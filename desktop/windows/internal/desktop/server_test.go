package desktop

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNormalizeServerURL(t *testing.T) {
	okCases := map[string]string{
		"bs.badhope.top":                   "https://bs.badhope.top",
		"  https://bs.badhope.top/  ":      "https://bs.badhope.top",
		"HTTPS://Example.COM/Badseed/":     "https://Example.COM/Badseed",
		"localhost:8080":                   "http://localhost:8080",
		"127.0.0.1:8080/":                  "http://127.0.0.1:8080",
		"192.168.1.20:8000/badseed/":       "http://192.168.1.20:8000/badseed",
		"10.0.0.8":                         "http://10.0.0.8",
		"[::1]:8080/":                      "http://[::1]:8080",
		"http://example.com/sub/path/":     "http://example.com/sub/path",
		"https://example.com:8443/badseed": "https://example.com:8443/badseed",
	}
	for in, want := range okCases {
		got, err := NormalizeServerURL(in)
		if err != nil {
			t.Fatalf("NormalizeServerURL(%q) error: %v", in, err)
		}
		if got != want {
			t.Fatalf("NormalizeServerURL(%q) = %q, want %q", in, got, want)
		}
	}
	badCases := []string{
		"", "   ", "https://bs bad.top", "ftp://example.com", "mailto:a@b.com",
		"https://user:pass@example.com", "https://example.com/?x=1", "https://example.com/#frag",
		"https://", "https://example.com/a/../b", "https://example.com/" + strings.Repeat("a", 2100),
	}
	for _, in := range badCases {
		if got, err := NormalizeServerURL(in); err == nil {
			t.Fatalf("NormalizeServerURL(%q) = %q, want error", in, got)
		}
	}
}

func TestHealthURL(t *testing.T) {
	if got := HealthURL("https://bs.badhope.top/"); got != "https://bs.badhope.top/api/health" {
		t.Fatalf("HealthURL = %q", got)
	}
	if got := HealthURL("https://example.com/badseed"); got != "https://example.com/badseed/api/health" {
		t.Fatalf("HealthURL subpath = %q", got)
	}
}

func TestProbeServerSuccessAndErrors(t *testing.T) {
	client := &http.Client{Timeout: 3 * time.Second}
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/health" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"name":"badseed","ok":true,"version":"1.25.2","sandbox":"bwrap"}`)
		}))
		defer srv.Close()
		info, err := ProbeServer(ctx, srv.URL, client)
		if err != nil {
			t.Fatalf("ProbeServer: %v", err)
		}
		if info.Version != "1.25.2" || info.BaseURL != srv.URL || info.Sandbox != "bwrap" {
			t.Fatalf("unexpected info: %+v", info)
		}
	})

	t.Run("not badseed name", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"name":"other","ok":true,"version":"9.9.9"}`)
		}))
		defer srv.Close()
		if _, err := ProbeServer(ctx, srv.URL, client); err == nil || !strings.Contains(err.Error(), "其他服务") {
			t.Fatalf("unexpected err: %v", err)
		}
	})

	t.Run("ok false", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"name":"badseed","ok":false}`)
		}))
		defer srv.Close()
		if _, err := ProbeServer(ctx, srv.URL, client); err == nil || !strings.Contains(err.Error(), "ok=false") {
			t.Fatalf("unexpected err: %v", err)
		}
	})

	t.Run("html page", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `<!doctype html><title>not json</title>`)
		}))
		defer srv.Close()
		if _, err := ProbeServer(ctx, srv.URL, client); err == nil || !strings.Contains(err.Error(), "不是 Badseed") {
			t.Fatalf("unexpected err: %v", err)
		}
	})

	t.Run("redirect rejected", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/login", http.StatusFound)
		}))
		defer srv.Close()
		if _, err := ProbeServer(ctx, srv.URL, client); err == nil || !strings.Contains(err.Error(), "跳转") {
			t.Fatalf("unexpected err: %v", err)
		}
	})

	t.Run("404 and 500", func(t *testing.T) {
		for _, code := range []int{http.StatusNotFound, http.StatusInternalServerError} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
			}))
			_, err := ProbeServer(ctx, srv.URL, client)
			srv.Close()
			if err == nil {
				t.Fatalf("status %d: expected error", code)
			}
		}
	})
}

func TestServerLabel(t *testing.T) {
	cases := []struct {
		in   string
		max  int
		want string
	}{
		{"https://bs.badhope.top/", 48, "bs.badhope.top"},
		{"https://example.com/badseed/", 48, "example.com/badseed"},
		{"http://192.168.1.20:8080/sub", 48, "192.168.1.20:8080/sub"},
		{"https://very-long-host.example.com/a/very/long/path", 20, "very-long-host.exam…"},
		{"", 48, ""},
	}
	for _, c := range cases {
		if got := ServerLabel(c.in, c.max); got != c.want {
			t.Fatalf("ServerLabel(%q,%d) = %q, want %q", c.in, c.max, got, c.want)
		}
	}
}

func TestDescribeProbeError(t *testing.T) {
	cases := []struct {
		name string
		ctx  context.Context
		err  error
		want string
	}{
		{"deadline", context.Background(), context.DeadlineExceeded, "连接超时"},
		{"dns", context.Background(), &net.DNSError{Name: "bad.invalid", Err: "no such host"}, "域名解析失败（bad.invalid）"},
		{"cert", context.Background(), &tls.CertificateVerificationError{}, "HTTPS 证书校验失败"},
		{"refused", context.Background(), errors.New("dial tcp 127.0.0.1:1: connectex: No connection could be made because the target machine actively refused it."), "连接被拒绝"},
		{"timeout text", context.Background(), errors.New("i/o timeout"), "连接超时"},
		{"unreachable", context.Background(), errors.New("network is unreachable"), "网络不可达"},
		{"reset", context.Background(), errors.New("wsarecv: An existing connection was forcibly closed by the remote host."), "连接被服务器重置"},
		{"proxy", context.Background(), errors.New("proxyconnect tcp: dial tcp: connection refused"), "代理连接失败"},
		{"fallback", context.Background(), errors.New("unexpected boom"), "无法连接服务器：unexpected boom"},
	}
	for _, c := range cases {
		if got := describeProbeError(c.ctx, c.err); !strings.Contains(got, c.want) {
			t.Fatalf("%s: describeProbeError() = %q, want substring %q", c.name, got, c.want)
		}
	}
}
