import { useEffect } from "react"

/** 正在生成回答或执行长任务时，刷新 / 关闭页面给出浏览器离开确认。 */
export function useLeaveGuard(active: boolean, message = "任务还在进行中，离开后可能需要重新开始。确定离开吗？") {
  useEffect(() => {
    if (!active) return
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      e.returnValue = message
      return message
    }
    window.addEventListener("beforeunload", onBeforeUnload)
    return () => window.removeEventListener("beforeunload", onBeforeUnload)
  }, [active, message])
}