import { StrictMode } from "react"
import { createRoot } from "react-dom/client"
import { Toaster } from "sonner"
import App from "./App"
import { ErrorBoundary } from "./components/ErrorBoundary"
import { DialogHost } from "./components/DialogHost"
import { FeedbackDialog } from "./components/FeedbackDialog"
import { initTelemetry } from "./telemetry"
import { initPwaInstall } from "./pwaInstall"
import { initScrollUX } from "./ux"
import "./styles.css"

initTelemetry()
initPwaInstall()
initScrollUX()

// 发布新版本后，旧页面懒加载旧分块可能失败：捕获 Vite 预加载错误，自动刷新一次拿新入口（20 秒内不重复，防循环）。
window.addEventListener("vite:preloadError", (event) => {
  try {
    // 离线时不要 reload：否则浏览器会跳到原生“网络错误”页；交给错误边界提示刷新。
    if (typeof navigator !== "undefined" && navigator.onLine === false) return
    const key = "bs_stale_chunk_reload_at"
    const last = Number(sessionStorage.getItem(key) || "0")
    if (Date.now() - last < 20000) return
    sessionStorage.setItem(key, String(Date.now()))
    event.preventDefault()
    window.location.reload()
  } catch { /* 忽略 */ }
})

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ErrorBoundary>
      <App />
    </ErrorBoundary>
    <DialogHost />
    <FeedbackDialog />
    <Toaster position="top-center" offset={16} toastOptions={{ className: "bs-toast", duration: 2600 }} />
  </StrictMode>,
)
try { (window as unknown as { __bsBootOk?: boolean }).__bsBootOk = true } catch { /* 忽略 */ }

// 装上轻量 PWA：支持的环境里注册 service worker，可“添加到主屏幕/安装应用”
if ("serviceWorker" in navigator && (location.protocol === "https:" || location.hostname === "localhost" || location.hostname === "127.0.0.1")) {
  window.addEventListener("load", () => {
    navigator.serviceWorker
      .register("/sw.js", { updateViaCache: "none" })
      .then((reg) => {
        // 打开页面立即向服务器确认一次 sw.js，避免 HTTP 缓存延迟新版本接管
        reg.update().catch(() => {})
        // 上线了新版本：新 sw 安装完成后通知页面显示「点此刷新」，不自动刷新打断正在进行的对话
        reg.addEventListener("updatefound", () => {
          const nw = reg.installing
          if (!nw) return
          nw.addEventListener("statechange", () => {
            if (nw.state === "installed" && navigator.serviceWorker.controller) {
              window.dispatchEvent(new Event("bs-sw-update"))
            }
          })
        })
        let lastCheck = 0
        const checkUpdate = (force = false) => {
          const now = Date.now()
          if (!force && now - lastCheck < 60 * 1000) return
          lastCheck = now
          reg.update().catch(() => {})
        }
        document.addEventListener("visibilitychange", () => { if (document.visibilityState === "visible") checkUpdate() })
        window.addEventListener("focus", () => checkUpdate())
        window.setInterval(() => checkUpdate(true), 30 * 60 * 1000)
      })
      .catch(() => {})
  })
}
