import type { CSSProperties, ReactNode } from "react"
import { IconRefresh } from "./Icons"

function Skeleton({ width, height = 14, radius = 8, className = "", style }: {
  width?: number | string
  height?: number | string
  radius?: number | string
  className?: string
  style?: CSSProperties
}) {
  return <span aria-hidden="true" className={`ui-skeleton ${className}`} style={{ width, height, borderRadius: radius, ...style }} />
}

/** 列表 / 卡片页通用骨架屏，首开时先占住版式，避免白屏与跳动。 */
export function PageSkeleton({ rows = 4, variant = "list" }: { rows?: number; variant?: "list" | "cards" }) {
  return (
    <div className="ui-skeleton-wrap" role="status" aria-live="polite" aria-label="正在加载内容">
      <span className="sr-only">正在加载内容…</span>
      {variant === "cards" ? (
        <div className="ui-skeleton-cards">
          {Array.from({ length: rows }).map((_, i) => (
            <div className="card ui-skeleton-card" key={i}>
              <Skeleton width="42%" height={16} />
              <Skeleton width="92%" height={12} />
              <Skeleton width="68%" height={12} />
            </div>
          ))}
        </div>
      ) : (
        <div className="card ui-skeleton-list">
          {Array.from({ length: rows }).map((_, i) => (
            <div className="ui-skeleton-row" key={i}>
              <Skeleton width={38} height={38} radius={12} />
              <div className="ui-skeleton-lines">
                <Skeleton width={`${58 + (i % 3) * 9}%`} height={14} />
                <Skeleton width={`${34 + (i % 2) * 12}%`} height={11} />
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}

export function EmptyState({ icon, title, description, action }: {
  icon?: ReactNode
  title: string
  description?: string
  action?: ReactNode
}) {
  return (
    <div className="ui-empty">
      {icon && <div className="ui-empty-ico" aria-hidden="true">{icon}</div>}
      <h3>{title}</h3>
      {description && <p>{description}</p>}
      {action && <div className="ui-empty-action">{action}</div>}
    </div>
  )
}

export function ErrorState({ title = "这一块暂时没加载出来", message, onRetry, retryText = "重试" }: {
  title?: string
  message?: string
  onRetry?: () => void
  retryText?: string
}) {
  return (
    <div className="card ui-error" role="alert">
      <div className="ui-error-ico" aria-hidden="true">!</div>
      <div className="ui-error-body">
        <b>{title}</b>
        {message && <p>{message}</p>}
      </div>
      {onRetry && (
        <button type="button" className="btn small" onClick={onRetry}><IconRefresh size={14} /> {retryText}</button>
      )}
    </div>
  )
}
/** 长列表「显示更多」条：与 usePagedList 配套，统一说明还剩多少条并给出可点击按钮。 */
export function ListLoadMore({ hidden, total, onMore, label = "显示更多" }: {
  hidden: number
  total: number
  onMore: () => void
  label?: string
}) {
  if (hidden <= 0) return null
  return (
    <div className="list-more" role="status" aria-live="polite">
      <button type="button" className="btn small ghost" onClick={onMore}>{label}（还有 {hidden} 条）</button>
      <span className="small muted">已显示 {total - hidden} / {total} 条，分批加载保持页面流畅</span>
    </div>
  )
}
