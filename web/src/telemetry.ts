// 轻量前端监控：只看页面访问、Web Vitals、脚本错误和接口失败，不采集任何输入内容、文件内容或账号信息。
// 上报失败完全静默，不影响业务；优先 sendBeacon，退化为 fetch keepalive。

type ClientEventType = "page_view" | "web_vital" | "js_error" | "api_error"

type ClientEvent = {
  type: ClientEventType
  name?: string
  path?: string
  value?: number
  detail?: string
}

const ENDPOINT = "/api/client-events"
const MAX_QUEUE = 40
const BATCH_SIZE = 20
const FLUSH_DELAY = 6000

const queue: ClientEvent[] = []
let timer: number | null = null
let started = false
let errorsSent = 0
let vitalsSent = false
let lcp = 0
let cls = 0
let inp = 0
let ttfb = 0
let lastPageKey = ""
export type RecentClientError = { at: number; type: "js_error" | "api_error"; name: string; detail: string; path: string }
const recentErrors: RecentClientError[] = []

function safePath(raw?: string): string {
  let p = raw || ""
  if (!p && typeof window !== "undefined") p = window.location.pathname
  p = p.split("?")[0].split("#")[0]
  // 分享链接 /s/<token> 与沙箱预览令牌不进监控
  p = p.replace(/^\/s\/[^/]+/, "/s/[redacted]")
  p = p.replace(/^\/api\/workspace\/preview-doc\/[^/]+/, "/api/workspace/preview-doc/:id")
  // 接口路径里的会话/任务/文件 ID 归一化
  p = p.replace(/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi, ":id")
  p = p.replace(/\/[0-9a-f]{12,}/gi, "/:id")
  p = p.replace(/\/\d+(?=\/|$)/g, "/:n")
  return p.slice(0, 160)
}

function safeDetail(raw: unknown): string {
  let s = typeof raw === "string" ? raw : raw instanceof Error ? raw.message : String(raw ?? "")
  s = s.replace(/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g, "[email]")
  s = s.replace(/[A-Za-z0-9_-]{32,}/g, "[redacted]")
  return s.replace(/\s+/g, " ").trim().slice(0, 180)
}

function scheduleFlush() {
  if (timer != null || typeof window === "undefined") return
  timer = window.setTimeout(() => {
    timer = null
    flushTelemetry(false)
  }, FLUSH_DELAY)
}

function sendBatch(events: ClientEvent[], beacon: boolean) {
  if (!events.length || typeof window === "undefined") return
  const body = JSON.stringify({ events })
  try {
    if (beacon && typeof navigator !== "undefined" && typeof navigator.sendBeacon === "function") {
      const blob = new Blob([body], { type: "application/json" })
      if (navigator.sendBeacon(ENDPOINT, blob)) return
    }
    void fetch(ENDPOINT, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body,
      keepalive: true,
    }).catch(() => {})
  } catch { /* 监控永远不打扰用户 */ }
}

function flushTelemetry(beacon = false) {
  if (timer != null) { clearTimeout(timer); timer = null }
  while (queue.length) sendBatch(queue.splice(0, BATCH_SIZE), beacon)
}

function trackEvent(type: ClientEventType, name?: string, value?: number, detail?: string, path?: string) {
  try {
    if (queue.length >= MAX_QUEUE) queue.shift()
    const rec = {
      type,
      name: name ? name.slice(0, 60) : undefined,
      path: safePath(path),
      value: typeof value === "number" && Number.isFinite(value) ? Math.round(value * 1000) / 1000 : undefined,
      detail: detail ? safeDetail(detail) : undefined,
    }
    queue.push(rec)
    if (type === "js_error" || type === "api_error") {
      const message = (rec.detail || rec.name || "未知错误").slice(0, 150)
      recentErrors.push({ at: Date.now(), type, name: rec.name || "", detail: message, path: rec.path || safePath() })
      if (recentErrors.length > 6) recentErrors.shift()
    }
    scheduleFlush()
  } catch { /* 忽略 */ }
}

export function trackPageView(name: string) {
  const key = `${safePath()}#${name}`
  if (key === lastPageKey) return
  lastPageKey = key
  trackEvent("page_view", name)
}

export function trackApiFailure(path: string, detail: string) {
  trackEvent("api_error", "request", undefined, detail, path)
}

function reportError(kind: string, message: unknown) {
  if (errorsSent >= 8) return
  errorsSent++
  trackEvent("js_error", kind, undefined, safeDetail(message) || "未知错误")
}

export function trackRenderError(error: unknown) {
  reportError("render", error)
}

function flushVitals() {
  if (vitalsSent) return
  vitalsSent = true
  if (lcp > 0) trackEvent("web_vital", "lcp", lcp)
  if (cls > 0) trackEvent("web_vital", "cls", cls)
  if (inp > 0) trackEvent("web_vital", "inp", inp)
  if (ttfb > 0) trackEvent("web_vital", "ttfb", ttfb)
}

function observe(type: string, cb: (entries: any[]) => void, extra: Record<string, unknown> = {}) {
  try {
    if (typeof PerformanceObserver === "undefined") return
    const supported = (PerformanceObserver as any).supportedEntryTypes
    if (Array.isArray(supported) && !supported.includes(type)) return
    const po = new PerformanceObserver((list) => cb(list.getEntries() as any[]))
    po.observe({ type, buffered: true, ...extra } as PerformanceObserverInit)
  } catch { /* 浏览器不支持就跳过 */ }
}

export function initTelemetry() {
  if (started || typeof window === "undefined") return
  started = true
  try {
    const nav = performance.getEntriesByType?.("navigation")?.[0] as PerformanceNavigationTiming | undefined
    if (nav && nav.responseStart > 0) ttfb = nav.responseStart - (nav.startTime || 0)
  } catch { /* 忽略 */ }

  observe("largest-contentful-paint", (entries) => {
    const last = entries[entries.length - 1]
    if (last?.startTime) lcp = Math.max(lcp, last.startTime)
  })
  observe("layout-shift", (entries) => {
    for (const e of entries) if (!e.hadRecentInput && typeof e.value === "number") cls += e.value
  })
  observe("event", (entries) => {
    for (const e of entries) if (typeof e.duration === "number") inp = Math.max(inp, e.duration)
  }, { durationThreshold: 40 })

  window.addEventListener("error", (ev) => {
    // 资源加载失败（无 error 对象）不报，避免图片/图标缺失刷屏
    if (!(ev as ErrorEvent).error && !(ev as ErrorEvent).message) return
    reportError("error", (ev as ErrorEvent).message || (ev as ErrorEvent).error)
  })
  window.addEventListener("unhandledrejection", (ev) => {
    reportError("promise", (ev as PromiseRejectionEvent).reason)
  })
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden") {
      flushVitals()
      flushTelemetry(true)
    }
  })
  window.addEventListener("pagehide", () => {
    flushVitals()
    flushTelemetry(true)
  })
}
/** 供问题反馈面板附带最近错误摘要（已脱敏，不含输入内容）。 */
export function getRecentErrors(limit = 3): RecentClientError[] {
  return recentErrors.slice(-Math.max(0, limit))
}
