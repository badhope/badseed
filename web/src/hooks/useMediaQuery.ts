import { useEffect, useState } from "react"

/** 订阅 CSS 媒体查询；用于只在可见布局下挂载 WebGL/3D 以节省移动端资源。 */
export function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() => {
    try { return typeof window !== "undefined" && !!window.matchMedia && window.matchMedia(query).matches } catch { return false }
  })
  useEffect(() => {
    if (typeof window === "undefined" || !window.matchMedia) return
    const mq = window.matchMedia(query)
    const onChange = () => setMatches(mq.matches)
    onChange()
    mq.addEventListener?.("change", onChange)
    return () => mq.removeEventListener?.("change", onChange)
  }, [query])
  return matches
}
