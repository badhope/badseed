import { useEffect, type RefObject } from "react"

const FOCUSABLE = [
  "a[href]",
  "button:not([disabled])",
  "input:not([disabled]):not([type='hidden'])",
  "select:not([disabled])",
  "textarea:not([disabled])",
  "[tabindex]:not([tabindex='-1'])",
  "[contenteditable='true']",
].join(",")

function visibleFocusables(root: HTMLElement) {
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter((el) => {
    if (el.getAttribute("aria-hidden") === "true") return false
    const style = window.getComputedStyle(el)
    return style.display !== "none" && style.visibility !== "hidden" && el.offsetParent !== null
  })
}

/**
 * 把键盘焦点圈在抽屉 / 自定义弹层内；打开时聚焦第一个可操作项，关闭后归还触发元素。
 * Radix 弹窗自带此能力；这个 hook 用来补齐其余自定义浮层。
 */
export function useFocusTrap(active: boolean, containerRef: RefObject<HTMLElement | null>, opts?: { initialSelector?: string; onEscape?: () => void }) {
  useEffect(() => {
    if (!active) return
    const root = containerRef.current
    if (!root) return
    const prev = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const timer = window.setTimeout(() => {
      const preferred = opts?.initialSelector ? root.querySelector<HTMLElement>(opts.initialSelector) : null
      const list = visibleFocusables(root)
      ;(preferred || list[0] || root).focus({ preventScroll: true })
    }, 0)

    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Tab" && e.key !== "Escape") return
      // 嵌套弹层：焦点在更上层的 dialog 里时，底层抽屉不再抢 Tab / Escape。
      const active = document.activeElement instanceof HTMLElement ? document.activeElement : null
      const owner = active?.closest('[role="dialog"][aria-modal="true"]')
      if (owner && owner !== root) return
      if (e.key === "Escape") {
        if (!opts?.onEscape) return
        e.preventDefault()
        opts.onEscape()
        return
      }
      const list = visibleFocusables(root)
      if (list.length === 0) { e.preventDefault(); root.focus({ preventScroll: true }); return }
      const first = list[0]
      const last = list[list.length - 1]
      const current = document.activeElement as HTMLElement | null
      if (e.shiftKey) {
        if (!current || current === first || !root.contains(current)) { e.preventDefault(); last.focus() }
      } else if (current === last) {
        e.preventDefault(); first.focus()
      }
    }
    document.addEventListener("keydown", onKey)
    return () => {
      window.clearTimeout(timer)
      document.removeEventListener("keydown", onKey)
      if (prev && document.contains(prev)) prev.focus({ preventScroll: true })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active])
}