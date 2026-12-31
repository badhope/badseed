export type GitGraphCommit = { hash: string; short: string; parents: string[]; refs: string[]; author: string; date: string; subject: string }

type Props = {
  branches: string[]
  current: string
  commits: GitGraphCommit[]
  busy: boolean
  err: string
  hasMore: boolean
  disabled: boolean
  onRefresh: () => void
  onLoadMore: () => void
  onSwitch: (branch: string) => void
}

/** 工作区仓库的提交图与分支切换面板（从 Agent.tsx 拆出的独立模块）。 */
export function GitGraphPanel({ branches, current, commits, busy, err, hasMore, disabled, onRefresh, onLoadMore, onSwitch }: Props) {
  return (
    <div className="repo-graph">
      <div className="repo-graph-head">
        <span className="repo-section-title">提交图</span>
        <span className="small muted">当前 {current || "main"}</span>
        <button className="btn ghost small" disabled={busy} onClick={onRefresh} title="刷新提交图与分支">{busy ? "读取中…" : "刷新"}</button>
      </div>
      {branches.length > 0 && (
        <div className="repo-branch-chips" role="group" aria-label="切换分支">
          {branches.map((b) => (
            <button key={b} type="button" className={`repo-branch-chip${b === current ? " on" : ""}`} disabled={disabled || b === current} onClick={() => onSwitch(b)} title={b === current ? "当前分支" : `切换到分支 ${b}`}>{b}</button>
          ))}
        </div>
      )}
      {err && <div className="small repo-err">{err}</div>}
      {!busy && !err && commits.length === 0 && <div className="small muted repo-graph-empty">还没有提交记录。提交一次改动后，这里会出现提交图和分支引用。</div>}
      {commits.length > 0 && (
        <div className="repo-graph-list">
          {commits.map((c) => (
            <div className={`repo-graph-row${c.parents.length > 1 ? " merge" : ""}`} key={c.hash}>
              <span className="repo-graph-node" aria-hidden="true"><i /></span>
              <div className="repo-graph-main">
                <div className="repo-graph-subject">
                  {c.refs.map((r) => <span key={r} className={`repo-ref-tag${r.includes("HEAD") ? " head" : ""}`}>{r.replace("HEAD -> ", "")}</span>)}
                  <span>{c.subject}</span>
                </div>
                <div className="small muted repo-graph-meta">{c.author} · {c.date} · <code>{c.short}</code>{c.parents.length > 1 ? " · 合并提交" : ""}</div>
              </div>
            </div>
          ))}
        </div>
      )}
      {hasMore && <button className="btn ghost small" disabled={busy} onClick={onLoadMore}>{busy ? "加载中…" : "加载更多提交"}</button>}
    </div>
  )
}
