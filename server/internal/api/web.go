package api

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// handleWeb 托管 web/dist（Vite 构建产物）；只有无扩展名的页面路由才回落到 index.html。
// 关键：缺失的 /assets/*.js|css 必须返回 404，绝不能回落成 200 的 index.html——
// 否则浏览器/Service Worker 会把 HTML 当作 JS 按一年 immutable 缓存，旧入口页永久白屏。
func (a *API) handleWeb(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
		writeErr(w, 404, "接口不存在")
		return
	}
	dir := a.cfg.WebDir
	index := filepath.Join(dir, "index.html")
	if _, err := os.Stat(index); err != nil {
		writeErr(w, 404, "前端还没构建（web/dist 不存在）")
		return
	}
	rel := strings.TrimPrefix(filepath.Clean(r.URL.Path), "/")
	if rel == "" || rel == "." || strings.Contains(rel, "..") {
		rel = "index.html"
	}
	// 带扩展名的路径或 assets/ 下的一定是静态资源：找不到就 404，不做 SPA 回落。
	// 目录本身（/assets 或 /assets/）也按静态资源 404 处理，与 Nginx 直出行为一致。
	isAssetPath := rel == "assets" || strings.HasPrefix(rel, "assets/")
	isStaticPath := isAssetPath || (rel != "index.html" && path.Ext(rel) != "")
	full := filepath.Join(dir, rel)
	st, err := os.Stat(full)
	if err != nil || st.IsDir() {
		if isStaticPath {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			http.Error(w, "资源不存在", http.StatusNotFound)
			return
		}
		rel = "index.html"
		full = index
	}
	if rel == "index.html" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
	} else {
		switch {
		case strings.HasSuffix(rel, ".js"):
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		case strings.HasSuffix(rel, ".css"):
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		case strings.HasSuffix(rel, ".svg"):
			w.Header().Set("Content-Type", "image/svg+xml")
		case strings.HasSuffix(rel, ".woff2"):
			w.Header().Set("Content-Type", "font/woff2")
		case strings.HasSuffix(rel, ".webmanifest"):
			w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
		case strings.HasSuffix(rel, ".png"):
			w.Header().Set("Content-Type", "image/png")
		}
		if isAssetPath {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else if w.Header().Get("Cache-Control") == "" {
			w.Header().Set("Cache-Control", "no-cache")
		}
	}
	if strings.HasSuffix(rel, "sw.js") {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeFile(w, r, full)
}

// handleFresh 是给旧设备/PWA 的一次性“强制换新”入口：
// 清掉浏览器 HTTP 缓存、CacheStorage 与旧 Service Worker，再跳回最新首页，不影响登录 cookie。
func (a *API) handleFresh(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Clear-Site-Data", `"cache"`)
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Badseed · 正在更新</title>
<style>body{margin:0;background:#FAFAFA;color:#171717;font:15px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh}div{text-align:center;padding:24px}b{font-size:20px;color:#171717}p{color:#6B6B6B}</style></head>
<body><div><b>Badseed 正在更新</b><p id="s">正在清理旧缓存并打开最新版本…</p></div>
<script>
(async function(){
  try {
    if (window.caches) {
      var keys = await caches.keys();
      await Promise.all(keys.map(function(k){ return caches.delete(k); }));
    }
    if (navigator.serviceWorker) {
      var regs = await navigator.serviceWorker.getRegistrations();
      await Promise.all(regs.map(function(reg){ return reg.unregister(); }));
    }
  } catch (e) {}
  location.replace('/?fresh=' + Date.now());
})();
</script></body></html>`)
}
