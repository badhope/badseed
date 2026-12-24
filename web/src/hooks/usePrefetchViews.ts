import { useEffect } from "react"

const PREFETCH: Array<() => Promise<unknown>> = [
  () => import("../views/Files"),
  () => import("../views/Notes"),
  () => import("../views/Memory"),
  () => import("../views/Artifacts"),
  () => import("../views/TaskCenter"),
  () => import("../views/Automation"),
  () => import("../views/Settings"),
  () => import("../views/Help"),
  () => import("../views/Specialties"),
]

/** 首屏空闲后预取常用视图分块，切换页面不再等白屏；省流量/弱网环境跳过。 */
export function usePrefetchViews() {
  useEffect(() => {
    const conn = (navigator as Navigator & { connection?: { saveData?: boolean; effectiveType?: string } }).connection
    if (conn?.saveData || /(^|-)2g$/.test(conn?.effectiveType || "")) return
    let cancelled = false
    const run = () => {
      if (cancelled || (typeof navigator !== "undefined" && navigator.onLine === false)) return
      let i = 0
      const step = () => {
        if (cancelled || i >= PREFETCH.length) return
        const job = PREFETCH[i++]
        void job().catch(() => {}).finally(() => {
          if (typeof window.requestIdleCallback === "function") window.requestIdleCallback(step, { timeout: 1500 })
          else window.setTimeout(step, 260)
        })
      }
      step()
    }
    const timer = window.setTimeout(() => {
      if (typeof window.requestIdleCallback === "function") window.requestIdleCallback(run, { timeout: 2500 })
      else run()
    }, 1200)
    return () => { cancelled = true; window.clearTimeout(timer) }
  }, [])
}
