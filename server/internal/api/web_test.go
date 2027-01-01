package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/config"
)

func TestHandleFreshClearsCacheAndRedirects(t *testing.T) {
	a := &API{}
	req := httptest.NewRequest(http.MethodGet, "/fresh", nil)
	rec := httptest.NewRecorder()
	a.handleFresh(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Clear-Site-Data"); got != `"cache"` {
		t.Fatalf("Clear-Site-Data = %q", got)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("Cache-Control = %q", cc)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "caches.delete") || !strings.Contains(body, "unregister") || !strings.Contains(body, "location.replace('/?fresh='") {
		t.Fatalf("fresh page script missing cleanup logic")
	}
}

func TestAssetCacheImmutable(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "app-abc.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: config.Config{WebDir: dir}}
	req := httptest.NewRequest(http.MethodGet, "/assets/app-abc.js", nil)
	rec := httptest.NewRecorder()
	a.handleWeb(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("asset status = %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("asset Cache-Control = %q", got)
	}
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	a.handleWeb(rec, req)
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Fatalf("index Cache-Control = %q", got)
	}
	// 缺失的哈希资源必须 404，绝不能回落成 200 HTML（更不能带 immutable）
	req = httptest.NewRequest(http.MethodGet, "/assets/index-oldhash.js", nil)
	rec = httptest.NewRecorder()
	a.handleWeb(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset status = %d, want 404", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); strings.Contains(got, "immutable") || !strings.Contains(got, "no-store") {
		t.Fatalf("missing asset Cache-Control = %q", got)
	}
	if ct := rec.Header().Get("Content-Type"); strings.HasPrefix(ct, "text/html") {
		t.Fatalf("missing asset content-type = %q", ct)
	}
	// /assets 目录本身不能回落成 index.html（否则会返回 200 HTML）
	for _, p := range []string{"/assets/", "/assets"} {
		req = httptest.NewRequest(http.MethodGet, p, nil)
		rec = httptest.NewRecorder()
		a.handleWeb(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", p, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); strings.Contains(got, "immutable") || !strings.Contains(got, "no-store") {
			t.Fatalf("%s Cache-Control = %q", p, got)
		}
	}
	// 无扩展名的 SPA 深链仍应回落到 index.html，且不缓存
	req = httptest.NewRequest(http.MethodGet, "/agent/some-task", nil)
	rec = httptest.NewRecorder()
	a.handleWeb(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html>") {
		t.Fatalf("spa route status = %d body = %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Fatalf("spa route Cache-Control = %q", got)
	}
}

func TestRecoveryMiddlewareReturnsJSON(t *testing.T) {
	a := &API{mux: http.NewServeMux()}
	a.mux.HandleFunc("/api/boom", func(http.ResponseWriter, *http.Request) { panic("boom") })
	req := httptest.NewRequest(http.MethodGet, "/api/boom", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "服务暂时异常") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if got := rec.Header().Get("Strict-Transport-Security"); got == "" {
		t.Fatalf("missing HSTS on https request")
	}
	// 流式接口仍需能断言 Flusher
	sw := &statusWriter{ResponseWriter: httptest.NewRecorder()}
	if _, ok := any(sw).(http.Flusher); !ok {
		t.Fatalf("statusWriter must implement http.Flusher")
	}
}

func TestUnknownAPIReturnsJSON404(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>spa</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: config.Config{WebDir: dir}}
	rec := httptest.NewRecorder()
	a.handleWeb(rec, httptest.NewRequest(http.MethodGet, "/api/not-a-real-endpoint", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content-type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "接口不存在") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}
