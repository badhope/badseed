//go:build windows

package winclient

import (
	"encoding/json"
)

// externalLinksScript 注入到所有页面：把站外链接与 mailto/tel 交给系统默认程序打开，
// 避免在瘦客户端内打开第二个不可控窗口。下载链接仍交给 WebView2 原生下载流程。
const externalLinksScript = `(function () {
  if (window.__badseedDesktopLinksHooked) return;
  if (location.protocol !== 'http:' && location.protocol !== 'https:') return;
  window.__badseedDesktopLinksHooked = true;

  function openExternal(href) {
    try {
      if (typeof window.badseedOpenExternal === 'function') {
        var p = window.badseedOpenExternal(href);
        if (p && typeof p.catch === 'function') p.catch(function () {});
        return true;
      }
    } catch (e) { /* 忽略桥接异常 */ }
    return false;
  }

  document.addEventListener('click', function (ev) {
    if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
    var a = ev.target && ev.target.closest ? ev.target.closest('a[href]') : null;
    if (!a) return;
    var raw = a.getAttribute('href') || '';
    if (!raw || raw.charAt(0) === '#') return;
    var u;
    try { u = new URL(a.href, location.href); } catch (e) { return; }
    if (u.protocol === 'mailto:' || u.protocol === 'tel:') {
      ev.preventDefault();
      ev.stopPropagation();
      openExternal(a.href);
      return;
    }
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return;
    // 同源链接（文件下载、大图、预览、打印页）交给 WebView2 以共享登录态的方式处理，
    // 只有站外链接才交给系统默认浏览器。
    if (u.host !== location.host) {
      ev.preventDefault();
      ev.stopPropagation();
      openExternal(u.href);
    }
  }, true);

  var nativeOpen = window.open;
  window.open = function (url) {
    if (url) {
      try {
        var u = new URL(String(url), location.href);
        if (u.protocol === 'mailto:' || u.protocol === 'tel:') {
          openExternal(u.href);
          return null;
        }
        if ((u.protocol === 'http:' || u.protocol === 'https:') && u.host !== location.host) {
          openExternal(u.href);
          return null;
        }
      } catch (e) { /* 交给原生实现 */ }
    }
    return nativeOpen ? nativeOpen.apply(window, arguments) : null;
  };
})();`

// unreadPollScript 复用现有同源 /api/notifications 接口，把未读数变化交给桌面端托盘提醒，
// 不读取也不转发通知正文，避免敏感内容出现在系统通知里。
const unreadPollScript = `(function () {
  if (window.__badseedDesktopUnreadStarted) return;
  if (window.top !== window) return;
  if (location.protocol !== 'http:' && location.protocol !== 'https:') return;
  window.__badseedDesktopUnreadStarted = true;

  var timer = null;
  var last = -1;
  var inFlight = false;

  async function poll() {
    if (inFlight) return;
    if (typeof window.badseedNotifyUnread !== 'function') return;
    inFlight = true;
    try {
      var resp = await fetch('/api/notifications', {
        method: 'GET',
        credentials: 'same-origin',
        headers: { 'Accept': 'application/json' }
      });
      if (resp.ok) {
        var data = await resp.json();
        var n = Number(data && data.unread);
        if (Number.isFinite(n) && n >= 0) {
          n = Math.min(999, Math.floor(n));
          if (n !== last) {
            last = n;
            try {
              var p = window.badseedNotifyUnread(n);
              if (p && typeof p.catch === 'function') p.catch(function () {});
            } catch (e) { /* 忽略桥接异常 */ }
          }
        }
      }
    } catch (e) { /* 离线或服务暂不可达时静默重试 */ }
    inFlight = false;
  }

  function schedule() {
    if (timer) clearTimeout(timer);
    timer = setTimeout(async function () {
      await poll();
      schedule();
    }, 30000);
  }

  setTimeout(async function () {
    await poll();
    schedule();
  }, 4000);
  document.addEventListener('visibilitychange', function () {
    if (!document.hidden) poll();
  });
  window.addEventListener('focus', function () { poll(); });
})();`

func jsString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `""`
	}
	return string(b)
}
