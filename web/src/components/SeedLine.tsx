export type SeedStat = { label: string; value: string; title?: string }
export type SeedAction = { label: string; onClick: () => void; title?: string; primary?: boolean; disabled?: boolean }

/** 种子线：一条轻量上下文条，把当前对话 / 任务长出的资料、来源和下一步动作串在一起。 */
export function SeedLine({ stats, actions, hint }: { stats: SeedStat[]; actions?: SeedAction[]; hint?: string }) {
  if (stats.length === 0 && (!actions || actions.length === 0)) return null
  return (
    <div className="seed-line" role="region" aria-label="当前上下文">
      <div className="seed-line-mark" aria-hidden="true"><i /></div>
      <div className="seed-line-main">
        <span className="seed-line-title">种子线{hint ? <small>{hint}</small> : null}</span>
        <div className="seed-line-stats">
          {stats.map((s) => (
            <span className="seed-chip" key={s.label + s.value} title={s.title || `${s.label}：${s.value}`}>
              <em>{s.label}</em><b>{s.value}</b>
            </span>
          ))}
        </div>
      </div>
      {actions && actions.length > 0 && (
        <div className="seed-line-actions">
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
  )
}