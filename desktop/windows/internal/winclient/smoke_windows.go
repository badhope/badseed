//go:build windows

package winclient

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"

	"badseed.local/desktop/internal/buildinfo"
)

// newSmokeTestServer 提供一个本地假 Badseed 服务，仅用于 --ui-smoke 验证
// WebView2 初始化、连接页桥接、/api/health 探测与页面跳转全链路。
func newSmokeTestServer() *httptest.Server {
	inner := http.NewServeMux()
	inner.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"badseed","ok":true,"version":"smoke-1.25.2","sandbox":"bwrap"}`))
	})
	inner.HandleFunc("/api/notifications", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"notifications":[],"unread":0}`))
	})
	inner.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// 模拟 Badseed 主站的严格 CSP：页面内联脚本不可执行，只有 WebView2 注入脚本与同源资源可运行。
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:")
		_, _ = w.Write([]byte(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>Badseed Desktop Smoke</title></head><body><div id="smoke-ready">smoke-ready</div></body></html>`))
	})
	// 同时暴露在 /badseed 子路径下，让真实 Windows 冒烟覆盖子路径部署的探测与导航。
	outer := http.NewServeMux()
	outer.Handle("/badseed/", http.StripPrefix("/badseed", inner))
	outer.Handle("/", inner)
	return httptest.NewServer(outer)
}

// smokeConnectScript 在 --ui-smoke 模式注入：
// 1) 在本地连接页自动填入测试服务器并提交，走真实 badseedConnect 桥接与健康检查；
// 2) 到达测试站后回调 badseedSmokeLoaded 通知 Go 写报告并退出；
// 3) 若连接页返回错误则立即上报失败，避免等待超时。
func smokeConnectScript(targetURL string) string {
	return `(function () {
  var TARGET = ` + jsString(targetURL) + `;
  var notified = false;
  var initialErrorSeen = false;
  var errorSeenAt = 0;
  var startedAt = Date.now();
  function note(name) {
    try {
      if (typeof window.badseedSmokeNote === 'function') {
        var p = window.badseedSmokeNote(String(name));
        if (p && typeof p.catch === 'function') p.catch(function () {});
      }
    } catch (e) { /* 忽略 */ }
  }
  function fireLoaded(u) {
    try {
      if (typeof window.badseedSmokeLoaded === 'function') {
        var p = window.badseedSmokeLoaded(String(u));
        if (p && typeof p.catch === 'function') p.catch(function () {});
      }
    } catch (e) { /* 忽略 */ }
  }
  function tick() {
    try {
      var proto = location.protocol;
      if (proto !== 'http:' && proto !== 'https:') {
        var input = document.getElementById('server');
        var status = document.getElementById('status');
        if (!initialErrorSeen) {
          if (status && status.getAttribute('data-kind') === 'err' && (status.textContent || '').indexOf('无法连接上次的服务器') !== -1) {
            initialErrorSeen = true;
            errorSeenAt = Date.now();
            if (input) input.value = TARGET;
            note('offline-error');
          } else if (Date.now() - startedAt > 3000) {
            fireLoaded('error:离线启动回退未在连接页展示错误提示');
            return;
          }
          setTimeout(tick, 120);
          return;
        }
        // 不再由脚本主动提交：模拟用户稍后从托盘打开窗口，等待宿主触发 __badseedRetry()。
        if (status && status.getAttribute('data-kind') === 'err' && (status.textContent || '').indexOf('无法连接上次的服务器') === -1) {
          fireLoaded('error:离线回退后自动重试失败：' + (status.textContent || '连接页返回错误'));
          return;
        }
        if (Date.now() - errorSeenAt > 9000) {
          fireLoaded('error:离线回退后打开窗口未触发自动重试');
          return;
        }
        setTimeout(tick, 150);
        return;
      }
      if (document.getElementById('smoke-ready')) {
        if (!notified && typeof window.badseedNotifyUnread === 'function') {
          notified = true;
          try {
            var q = window.badseedNotifyUnread(1);
            if (q && typeof q.catch === 'function') q.catch(function () {});
          } catch (e) { /* 记录为未读桥接失败 */ }
          setTimeout(tick, 160);
          return;
        }
        fireLoaded('offline-ok|' + location.href);
        return;
      }
    } catch (e) { /* 继续重试 */ }
    setTimeout(tick, 150);
  }
  if (document.readyState === 'complete') setTimeout(tick, 180);
  else window.addEventListener('load', function () { setTimeout(tick, 220); });
})();`
}

func writeSmokeJSON(path string, report map[string]any) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, data, 0o644)
}

func writeSmokeFailure(path, stage, msg string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	_ = writeSmokeJSON(path, map[string]any{
		"ok":               false,
		"stage":            stage,
		"error":            msg,
		"version":          buildinfo.Version,
		"commit":           buildinfo.Commit,
		"webview2_runtime": webView2RuntimeVersion(),
		"checked_at":       time.Now().Format(time.RFC3339),
	})
}

func writeSmokeSuccess(path, url string, extra map[string]any) error {
	report := map[string]any{
		"ok":               true,
		"stage":            "connect-flow",
		"url":              url,
		"version":          buildinfo.Version,
		"commit":           buildinfo.Commit,
		"webview2_runtime": webView2RuntimeVersion(),
		"bridge":           true,
		"checked_at":       time.Now().Format(time.RFC3339),
	}
	for k, v := range extra {
		report[k] = v
	}
	return writeSmokeJSON(path, report)
}

func smokeTimeoutSeconds() time.Duration { return 30 * time.Second }
