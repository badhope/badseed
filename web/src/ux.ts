/** 全站轻量滚动与触控体验增强：不改业务组件，只补齐移动端/桌面端常用交互策略。 */

const H_SCROLL = ".chips-scroll, .drawer-tabs, .hub-tabs, .auto-tabs, .settings-tabs, .context-bar-stats"

function isHorizontalScroller(el: HTMLElement): boolean {
  if (!el.matches(H_SCROLL)) return false
  return el.scrollWidth > el.clientWidth + 2
}

/** 把当前激活的标签/卡片滚到横向滚动条中间，移动端切换分区时不会停在屏幕外。 */
export function centerElementInScroller(el: HTMLElement | null | undefined) {
  if (!el) return
  const scroller = el.closest<HTMLElement>(H_SCROLL)
  if (!scroller || !isHorizontalScroller(scroller)) return
  const er = el.getBoundingClientRect()
  const sr = scroller.getBoundingClientRect()
  const target = scroller.scrollLeft + (er.left + er.width / 2) - (sr.left + sr.width / 2)
  const max = scroller.scrollWidth - scroller.clientWidth
  const left = Math.max(0, Math.min(max, target))
  const reduce = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
  try { scroller.scrollTo({ left, behavior: reduce ? "auto" : "smooth" }) } catch { scroller.scrollLeft = left }
}

export function centerActiveTab(scope: ParentNode = document) {
  const active = scope.querySelector<HTMLElement>(
    ".hub-tabs [aria-selected='true'], .hub-tabs .on, .auto-tabs [aria-selected='true'], .auto-tabs .on, .settings-tabs [aria-selected='true'], .settings-tabs .on, .drawer-tabs .on",
  )
  centerElementInScroller(active)
}

/** 初始化全站横向滚轮转换与点击自动居中。返回清理函数。 */
export function initScrollUX(): () => void {
  // 桌面鼠标滚轮停在横向标签条/卡片条上时，把纵向滚轮转成横向滚动；
  // 到边界就放行，避免把页面滚动“吃掉”。
  const onWheel = (ev: WheelEvent) => {
    if (ev.ctrlKey || ev.shiftKey || Math.abs(ev.deltaY) <= Math.abs(ev.deltaX)) return
    const target = ev.target instanceof Element ? ev.target.closest<HTMLElement>(H_SCROLL) : null
    if (!target || !isHorizontalScroller(target)) return
    const max = target.scrollWidth - target.clientWidth
    const next = target.scrollLeft + ev.deltaY * (ev.deltaMode === 1 ? 16 : 1)
    if ((ev.deltaY > 0 && target.scrollLeft >= max - 1) || (ev.deltaY < 0 && target.scrollLeft <= 1)) return
    target.scrollLeft = Math.max(0, Math.min(max, next))
    ev.preventDefault()
  }

  // 点击横向标签/功能卡片后，等 React 更新选中态再把该项居中。
  const onClick = (ev: MouseEvent) => {
    const el = ev.target instanceof Element ? ev.target.closest<HTMLElement>(
      ".hub-tab, .settings-tab, .auto-tabs button, .drawer-tabs button, .context-bar-stats button, .chips-scroll button",
    ) : null
    if (!el) return
    window.setTimeout(() => centerElementInScroller(el), 60)
  }

  document.addEventListener("wheel", onWheel, { passive: false })
  document.addEventListener("click", onClick, true)
  return () => {
    document.removeEventListener("wheel", onWheel)
    document.removeEventListener("click", onClick, true)
  }
}
