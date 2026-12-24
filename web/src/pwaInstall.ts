import { useSyncExternalStore } from "react"

type InstallPromptEvent = Event & {
  prompt: () => Promise<void>
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>
}

let deferred: InstallPromptEvent | null = null
let installed = false
let state = { available: false, installed: false }
const listeners = new Set<() => void>()

function emit() {
  state = { available: !!deferred, installed }
  listeners.forEach((fn) => fn())
}

/** 捕获浏览器安装事件：支持的环境里在设置页提供“安装应用”，安装后同步状态。 */
export function initPwaInstall() {
  if (typeof window === "undefined") return
  try {
    installed = window.matchMedia("(display-mode: standalone)").matches || !!(navigator as unknown as { standalone?: boolean }).standalone
  } catch { installed = false }
  emit()
  window.addEventListener("beforeinstallprompt", (e) => {
    e.preventDefault()
    deferred = e as InstallPromptEvent
    emit()
  })
  window.addEventListener("appinstalled", () => {
    deferred = null
    installed = true
    emit()
  })
}

export function usePwaInstall() {
  return useSyncExternalStore(
    (cb) => { listeners.add(cb); return () => listeners.delete(cb) },
    () => state,
    () => ({ available: false, installed: false }),
  )
}

export async function promptPwaInstall(): Promise<"accepted" | "dismissed" | "unavailable"> {
  if (!deferred) return "unavailable"
  const ev = deferred
  deferred = null
  emit()
  await ev.prompt()
  const choice = await ev.userChoice.catch(() => ({ outcome: "dismissed" as const }))
  if (choice.outcome === "accepted") installed = true
  emit()
  return choice.outcome
}
