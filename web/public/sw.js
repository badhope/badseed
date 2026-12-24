// Badseed 轻量 service worker：只缓存静态外壳与带哈希的资源；/api 一律直连不缓存。
// 绝不把 HTML 回落页写进 /assets/* 的缓存，否则缺失分块会被当成 JS 一年不更新。
const CACHE = "badseed-shell-__SW_BUILD__";
const SHELL = ["/", "/manifest.webmanifest", "/theme-init.js", "/boot-recover.js", "/icon-192.png", "/icon-512.png", "/icon.svg", "/apple-touch-icon.png"];

function looksHTML(res) {
  return (res.headers.get("content-type") || "").toLowerCase().includes("text/html");
}

function cacheable(req, res) {
  if (!res || res.status !== 200 || res.type === "opaque") return false;
  const p = new URL(req.url).pathname;
  if (p === "/sw.js" || p === "/fresh" || p.startsWith("/api/") || p.startsWith("/admin")) return false;
  if (p.startsWith("/assets/")) return !looksHTML(res);
  return true;
}

self.addEventListener("install", (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(SHELL)).then(() => self.skipWaiting()));
});
self.addEventListener("activate", (e) => {
  e.waitUntil((async () => {
    const keys = await caches.keys();
    const shell = keys.filter((k) => k.startsWith("badseed-shell-") && k !== CACHE);
    // 只保留当前版本缓存，清理所有旧版本；不强行刷新已打开的页面，避免打断正在进行的对话。
    await Promise.all(shell.map((k) => caches.delete(k)));
    await self.clients.claim();
  })());
});
self.addEventListener("fetch", (e) => {
  const req = e.request;
  if (req.method !== "GET") return;
  const u = new URL(req.url);
  if (u.origin !== location.origin) return;
  if (u.pathname.startsWith("/api/") || u.pathname.startsWith("/admin") || u.pathname === "/sw.js" || u.pathname === "/fresh") return;
  // 页面导航：网络优先，离线回退缓存首页
  if (req.mode === "navigate") {
    e.respondWith(
      fetch(req).then((res) => {
        if (res && res.ok && looksHTML(res)) {
          const copy = res.clone();
          caches.open(CACHE).then((c) => c.put("/", copy));
        }
        return res;
      }).catch(() => caches.match("/"))
    );
    return;
  }
  const isAsset = u.pathname.startsWith("/assets/");
  e.respondWith((async () => {
    let hit = await caches.match(req);
    // 自愈历史上被缓存成 HTML 的 /assets/*.js（旧 bug 遗留）
    if (hit && isAsset && looksHTML(hit)) {
      const c = await caches.open(CACHE);
      await c.delete(req);
      hit = undefined;
    }
    if (hit) return hit;
    try {
      const res = await fetch(req);
      if (cacheable(req, res)) {
        const c = await caches.open(CACHE);
        await c.put(req, res.clone());
      }
      return res;
    } catch (err) {
      if (hit) return hit;
      throw err;
    }
  })());
});

// 标准 Web Push：后台收到服务端推送后弹出系统通知，点击聚焦或打开站内对应页面。
self.addEventListener("push", (e) => {
  let data = {};
  try { data = e.data ? e.data.json() : {}; } catch { data = { body: e.data ? e.data.text() : "" }; }
  const title = data.title || "Badseed";
  const body = data.body || "你有一条新的通知";
  const target = typeof data.url === "string" && data.url.startsWith("/") ? data.url : "/automation";
  e.waitUntil(self.registration.showNotification(title, {
    body,
    icon: "/icon-192.png",
    badge: "/icon-192.png",
    tag: "badseed-notice",
    data: { url: target },
  }));
});
self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const raw = e.notification.data && typeof e.notification.data.url === "string" ? e.notification.data.url : "/";
  const target = new URL(raw.startsWith("/") ? raw : "/" + raw, self.location.origin).href;
  e.waitUntil((async () => {
    const wins = await clients.matchAll({ type: "window", includeUncontrolled: true });
    for (const c of wins) {
      if (new URL(c.url).origin !== self.location.origin) continue;
      await c.focus();
      if ("navigate" in c) { try { await c.navigate(target); } catch { /* 忽略 */ } }
      return;
    }
    if (clients.openWindow) await clients.openWindow(target);
  })());
});
