import { useState } from "react";

export type ContextStat = { label: string; value: string; title?: string }
export type ContextAction = { label: string; onClick: () => void; title?: string; primary?: boolean; disabled?: boolean }

/**
 * 上下文条：一条轻量信息条，把当前对话 / 任务的统计、来源和下一步动作收拢在一起。
 * 可折叠：默认折叠时只占一行，展开后才显示统计与动作；展开状态按 storageKey 记住。
 */
export function ContextBar({
  stats,
  actions,
  hint,
  defaultOpen = false,
  storageKey = "bs_context_bar_open",
}: {
  stats: ContextStat[]
  actions?: ContextAction[]
  hint?: string
  defaultOpen?: boolean
  storageKey?: string
}) {
  const [open, setOpen] = useState<boolean>(() => {
    try {
      const saved = localStorage.getItem(storageKey)
      return saved === null ? defaultOpen : saved === "1"
    } catch { return defaultOpen }
  })
  const toggle = () => setOpen((prev) => {
    const next = !prev
    try { localStorage.setItem(storageKey, next ? "1" : "0") } catch { /* 忽略 */ }
    return next
  })
  if (stats.length === 0 && (!actions || actions.length === 0)) return null
  const brief = stats.slice(0, 2).map((s) => `${s.label} ${s.value}`).join(" · ")
  return (
    <div className={`context-bar ${open ? "is-open" : "is-collapsed"}`} role="region" aria-label="当前上下文">
      <button
        type="button"
        className="context-bar-toggle"
        onClick={toggle}
        aria-expanded={open}
        title={open ? "收起上下文条，给对话内容让出空间" : "展开上下文条：查看统计与存为笔记、去工作区继续、分享、导出"}
      >
        <span className="context-bar-mark" aria-hidden="true"><i /></span>
        <span className="context-bar-title">上下文条{hint ? <small>{hint}</small> : null}</span>
        {!open && brief && <span className="context-bar-brief" aria-hidden="true">{brief}</span>}
        <span className="context-bar-toggle-label">{open ? "收起" : "展开"}</span>
        <svg className="context-bar-chev" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6" /></svg>
      </button>
      {open && (
        <div className="context-bar-detail">
          {stats.length > 0 && (
            <div className="context-bar-stats">
              {stats.map((s) => (
                <span className="context-chip" key={s.label + s.value} title={s.title || `${s.label}：${s.value}`}>
                  <em>{s.label}</em><b>{s.value}</b>
                </span>
              ))}
            </div>
          )}
          {actions && actions.length > 0 && (
            <div className="context-bar-actions">
              {actions.map((a) => (
                <button
                  key={a.label}
                  type="button"
                  className={`btn small ${a.primary ? "primary" : "ghost"}`}
                  onClick={a.onClick}
                  title={a.title || a.label}
                  disabled={a.disabled}
                >
                  {a.label}
                </button>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  )
}