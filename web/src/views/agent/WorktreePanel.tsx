export type GitWorktree = { path: string; branch: string; head: string; main: boolean; status?: string; changed?: number; ahead?: number; behind?: number }

type Props = {
  worktrees: GitWorktree[]
  busy: boolean
  onMerge: (name: string) => void
  onOpen: (name: string) => void
  onRemove: (name: string) => void
  onDiscard: (name: string) => void
}

/** 独立工作树列表：展示状态/领先落后，并提供合并、在主工作区打开、移除、丢弃动作。 */
export function WorktreePanel({ worktrees, busy, onMerge, onOpen, onRemove, onDiscard }: Props) {
  const extra = worktrees.filter((w) => !w.main)
  return (
    <div className="repo-worktrees">
      <div className="repo-graph-head"><span className="repo-section-title">工作树</span><span className="small muted">{extra.length} 个独立工作树</span></div>
      {extra.length === 0 ? (
        <div className="small muted repo-graph-empty">还没有独立工作树。在下方输入名称并点「工作树」即可创建；并行任务也会自动创建独立工作树。</div>
      ) : (
        extra.map((w) => {
          const name = w.path.replace(/^\.badseed\/worktrees\//, "")
          const statusLabel = w.status === "dirty" ? `${w.changed || 1} 项改动` : w.status === "missing" ? "目录缺失" : "干净"
          return (
            <div className="repo-worktree-row" key={w.path}>
              <div className="repo-wt-main">
                <span className="repo-wt-name" title={w.path}>{name}</span>
                <span className="small muted repo-wt-branch" title={w.branch}>{w.branch}</span>
                <span className={`badge${w.status === "dirty" ? " accent" : ""}`}>{statusLabel}</span>
                {(w.ahead || 0) > 0 && <span className="badge" title="相对主分支的新提交">领先 {w.ahead}</span>}
                {(w.behind || 0) > 0 && <span className="badge" title="落后主分支的提交">落后 {w.behind}</span>}
              </div>
              <div className="repo-wt-actions">
                <button className="btn small" disabled={busy} onClick={() => onMerge(name)} title="提交并合并回主工作区当前分支">合并</button>
                <button className="btn ghost small" disabled={busy} onClick={() => onOpen(name)} title="在主工作区的终端里打开这个工作树">在主工作区打开</button>
                <button className="btn ghost small" disabled={busy} onClick={() => onRemove(name)} title="移除工作树目录">移除</button>
                <button className="btn ghost small repo-danger" disabled={busy} onClick={() => onDiscard(name)} title="丢弃工作树并删除分支">丢弃</button>
              </div>
            </div>
          )
        })
      )}
    </div>
  )
}
