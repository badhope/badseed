import { IconClose } from "../../components/Icons"

type Subagent = {
  id: string
  description?: string
  mode: "read" | "write"
  model?: string
  model_name?: string
  max_rounds?: number
  status: string
  result?: string
  error?: string
  rounds?: number
  prompt_tokens?: number
  completion_tokens?: number
  created_at?: number
  finished_at?: number
}
type SubagentEvent = { id: number; name: string; summary?: string; input?: string; output?: string; status: string }
type ParentTask = { id: string; events?: SubagentEvent[] }

type Props = {
  task: ParentTask
  sub: Subagent
  canceling: boolean
  statusLabel: Record<string, string>
  toolLabel: Record<string, string>
  onClose: () => void
  onCancel: () => void
}

/** 子智能体详情弹窗：展示角色、模型、轮次、token 与结果，并允许取消运行中的子任务。 */
export function SubagentModal({ task, sub, canceling, statusLabel, toolLabel, onClose, onCancel }: Props) {
  const running = sub.status === "queued" || sub.status === "running"
  const events = (task.events || []).filter((ev) => ev.name === "task" || (sub.description && (ev.summary || "").includes(sub.description)) || (ev.input || "").includes(sub.id))
  return (
    <div className="subagent-modal-mask" role="button" tabIndex={-1} aria-label="关闭子智能体详情" onClick={(e) => { if (e.target === e.currentTarget) onClose() }} onKeyDown={(e) => { if (e.key === "Escape" || e.key === "Enter") onClose() }}>
      <div className="subagent-modal" role="dialog" aria-modal="true" aria-label="子智能体详情">
        <div className="subagent-modal-head">
          <div className="subagent-modal-title">
            <span className="agent-subtask-dot" aria-hidden="true" />
            <b>{sub.description || "子任务"}</b>
            <span className={`agent-status ${sub.status}`}>{statusLabel[sub.status] || sub.status}</span>
          </div>
          <button type="button" className="btn ghost small" onClick={onClose} aria-label="关闭子智能体详情"><IconClose size={14} /></button>
        </div>
        <div className="subagent-meta-grid">
          <div><span className="muted">角色</span><b>{sub.mode === "write" ? "可写子智能体" : "只读子智能体"}</b></div>
          <div><span className="muted">模型</span><b>{sub.model_name || sub.model || "自动"}</b></div>
          <div><span className="muted">轮次</span><b>{sub.rounds || 0}{sub.max_rounds ? ` / ${sub.max_rounds}` : ""}</b></div>
          <div><span className="muted">Tokens</span><b>输入 {sub.prompt_tokens || 0} · 输出 {sub.completion_tokens || 0}</b></div>
          <div><span className="muted">创建</span><b>{sub.created_at ? new Date(sub.created_at * 1000).toLocaleString("zh-CN") : "—"}</b></div>
          <div><span className="muted">结束</span><b>{sub.finished_at ? new Date(sub.finished_at * 1000).toLocaleString("zh-CN") : running ? "进行中" : "—"}</b></div>
        </div>
        {sub.error && <pre className="agent-subtask-out error">{sub.error}</pre>}
        <div className="subagent-section-title">结果</div>
        <pre className="agent-subtask-out">{sub.result || (running ? "子智能体仍在执行中，完成后会在这里显示结果。" : "没有返回文本结果。")}</pre>
        <div className="subagent-section-title">事件（来自所属任务持久化记录）</div>
        {events.length === 0 ? <div className="small muted">没有匹配到独立的子智能体事件；子智能体的调用记录在所属任务的 task 工具事件中，结果以上方为准。</div> : events.slice(-12).map((ev) => (
          <div className={`subagent-ev ${ev.status}`} key={ev.id}>
            <div className="small"><b>{toolLabel[ev.name] || ev.name}</b> · {ev.summary} <span className="muted">{ev.status}</span></div>
            {ev.output && <pre className="agent-subtask-out">{ev.output}</pre>}
          </div>
        ))}
        <div className="subagent-modal-foot">
          <button type="button" className="btn small" onClick={onCancel} disabled={!running || canceling}>{canceling ? "取消中…" : "取消子智能体"}</button>
          <button type="button" className="btn small" onClick={onClose}>关闭</button>
        </div>
      </div>
    </div>
  )
}
