import { useCallback, useEffect, useRef, useState } from "react"
import { createPortal } from "react-dom"
import { api } from "../api"
import { fmtDateTime } from "../utils"
import { uiConfirm } from "./DialogHost"

type TaskEvent = {
  id: number
  type: string
  name: string
  summary: string
  input?: string
  output?: string
  status: string
  approval?: string
  created_at: number
  done_at?: number
}

type Subtask = {
  id: string
  description?: string
  mode?: string
  model?: string
  model_name?: string
  status: string
  result?: string
  error?: string
  rounds?: number
}

type Task = {
  id: string
  session_id?: string
  prompt?: string
  model?: string
  model_name?: string
  status: string
  result?: string
  error?: string
  rounds?: number
  permission_mode?: string
  runtime?: string
  runtime_label?: string
  remote_root?: string
  project_id?: string
  budget_cost_micro?: number
  created_at: number
  updated_at: number
  finished_at?: number
  events?: TaskEvent[]
  subtasks?: Subtask[]
}

type Report = {
  task_id: string
  status: string
  runtime: string
  runtime_label: string
  project_id?: string
  remote_root?: string
  rounds: number
  duration_seconds: number
  result?: string
  error?: string
  tests: { event_id: number; kind: string; command: string; passed: boolean; status: string; output?: string; duration_ms?: number }[]
  changes: { path: string; status: string }[]
  changed_files: number
  approvals_total: number
  approvals_allowed: number
  pending_approvals: { event_id: number; name: string; summary: string; created_at: number }[]
  prompt_tokens?: number
  completion_tokens?: number
  token_source?: string
  budget_cost_micro?: number
  created_at: number
  finished_at?: number
}

type TaskChange = {
  path: string
  status: string
  diff: string
  file_accepted?: boolean
  accepted_hunks?: number
  total_hunks?: number
  can_rollback?: boolean
}

type ChangesResponse = { changes: TaskChange[]; can_rollback: boolean; rolled_back?: boolean }

type ReviewFinding = {
  path: string
  line?: number
  severity: string
  code: string
  message: string
  evidence?: string
  suggestion?: string
}

type ReviewFile = {
  path: string
  status: string
  additions: number
  deletions: number
  risk: string
  risk_label: string
  score: number
  reasons: string[]
  findings: ReviewFinding[]
  patch_suggestions: string[]
}

type ReviewReport = {
  source: string
  risk: string
  risk_label: string
  summary: { files: number; high: number; medium: number; low: number; additions: number; deletions: number; findings_high: number; findings_medium: number; findings_low: number }
  files: ReviewFile[]
  findings: ReviewFinding[]
  test_commands: string[]
  notes: string[]
  requires_human_merge: boolean
}

function statusLabel(status: string) {
  switch (status) {
    case "queued": return "排队中"
    case "running": return "执行中"
    case "waiting": return "等待确认"
    case "done": return "已完成"
    case "error": return "失败"
    case "cancelled": return "已取消"
    case "denied": return "已拒绝"
  }
  return status || "未知"
}

function statusTone(status: string) {
  if (status === "done") return "ok"
  if (status === "error" || status === "denied") return "err"
  if (status === "waiting") return "wait"
  if (status === "running" || status === "queued") return "run"
  return "off"
}

function riskTone(risk: string) {
  if (risk === "high") return "high"
  if (risk === "medium") return "medium"
  return "low"
}

function changeStatusLabel(status: string) {
  if (status === "added") return "新增"
  if (status === "deleted") return "删除"
  if (status === "renamed") return "重命名"
  return "修改"
}

function DiffView({ diff }: { diff: string }) {
  const lines = (diff || "").split("\n")
  return (
    <pre className="task-detail-diff" aria-label="文件差异">
      {lines.map((line, i) => {
        let cls = "diff-ctx"
        if (line.startsWith("+++") || line.startsWith("---") || line.startsWith("diff ") || line.startsWith("index ")) cls = "diff-meta"
        else if (line.startsWith("@@")) cls = "diff-hunk"
        else if (line.startsWith("+")) cls = "diff-add"
        else if (line.startsWith("-")) cls = "diff-del"
        return <span key={i} className={cls}>{line || " "}{"\n"}</span>
      })}
    </pre>
  )
}

function toolDisplayName(name?: string): string {
  return name === "remote" ? "远程工作区" : (name || "")
}

export function TaskDetailDrawer({
  taskId,
  onClose,
  onOpenSession,
  onChanged,
}: {
  taskId: string
  onClose: () => void
  onOpenSession: (sessionId: string) => void
  onChanged: () => void
}) {
  const [task, setTask] = useState<Task | null>(null)
  const [report, setReport] = useState<Report | null>(null)
  const [changes, setChanges] = useState<ChangesResponse | null>(null)
  const [changesErr, setChangesErr] = useState("")
  const [review, setReview] = useState<ReviewReport | null>(null)
  const [reviewErr, setReviewErr] = useState("")
  const [reviewLoading, setReviewLoading] = useState(false)
  const [err, setErr] = useState("")
  const [notice, setNotice] = useState("")
  const [actionErr, setActionErr] = useState("")
  const [loading, setLoading] = useState(true)
  const [busyEvent, setBusyEvent] = useState(0)
  const [busyChange, setBusyChange] = useState("")
  const seqRef = useRef(0)
  const activeRef = useRef(true)

  const loadChanges = useCallback(async (quiet = false) => {
    try {
      const c = await api<ChangesResponse>(`/api/agent/tasks/${encodeURIComponent(taskId)}/changes`, { noRetry: true })
      if (!activeRef.current) return
      setChanges(c)
      setChangesErr("")
    } catch (e: any) {
      if (!activeRef.current) return
      if (!quiet) setChanges(null)
      setChangesErr(e?.message || "读取任务改动失败")
    }
  }, [taskId])

  const loadAll = useCallback(async (quiet = false) => {
    const seq = ++seqRef.current
    if (!quiet) setLoading(true)
    try {
      const t = await api<{ task: Task }>(`/api/agent/tasks/${encodeURIComponent(taskId)}`, { noRetry: true })
      if (seq !== seqRef.current || !activeRef.current) return
      setTask(t.task)
      setErr("")
      const [rep] = await Promise.allSettled([
        api<{ report: Report }>(`/api/agent/tasks/${encodeURIComponent(taskId)}/report`, { noRetry: true }),
      ])
      if (seq !== seqRef.current || !activeRef.current) return
      if (rep.status === "fulfilled") setReport(rep.value.report)
      await loadChanges(true)
    } catch (e: any) {
      if (seq !== seqRef.current || !activeRef.current) return
      setErr(e?.message || "任务详情加载失败")
    } finally {
      if (seq === seqRef.current && activeRef.current) setLoading(false)
    }
  }, [taskId, loadChanges])

  useEffect(() => {
    activeRef.current = true
    setTask(null); setReport(null); setChanges(null); setChangesErr(""); setReview(null); setReviewErr("")
    setErr(""); setNotice(""); setActionErr("")
    void loadAll()
    return () => { activeRef.current = false }
  }, [loadAll])

  const liveStatus = task && ["queued", "running", "waiting"].includes(task.status) ? task.status : ""
  useEffect(() => {
    if (!liveStatus) return
    const iv = setInterval(() => {
      if (document.visibilityState !== "hidden") void loadAll(true)
    }, 4000)
    return () => clearInterval(iv)
  }, [liveStatus, loadAll])

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key === "Escape") onClose()
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [onClose])

  async function decide(ev: TaskEvent, allow: boolean) {
    if (busyEvent) return
    setBusyEvent(ev.id); setActionErr(""); setNotice("")
    try {
      await api(`/api/agent/tasks/${encodeURIComponent(taskId)}/events/${ev.id}/approval`, {
        method: "POST",
        body: JSON.stringify({ decision: allow ? "allow" : "deny" }),
      })
      setNotice(allow ? `已允许：${ev.summary || toolDisplayName(ev.name)}` : `已拒绝：${ev.summary || toolDisplayName(ev.name)}`)
      window.dispatchEvent(new Event("bs:tasks-changed"))
      await loadAll(true)
      onChanged()
    } catch (e: any) {
      setActionErr(e?.message || "提交确认失败，请稍后再试")
    } finally {
      setBusyEvent(0)
    }
  }

  async function reviewChange(ch: TaskChange, action: "accept" | "reject") {
    if (busyChange) return
    if (action === "reject") {
      const ok = await uiConfirm({
        title: "拒绝并还原这个文件？",
        description: `会把 ${ch.path} 还原到任务开始前的状态，任务其他文件不受影响。`,
        confirmText: "拒绝并还原",
        danger: true,
      })
      if (!ok) return
    }
    setBusyChange(ch.path); setActionErr(""); setNotice("")
    try {
      await api(`/api/agent/tasks/${encodeURIComponent(taskId)}/review`, {
        method: "POST",
        body: JSON.stringify({ action, items: [{ path: ch.path }], all: false }),
      })
      setNotice(action === "accept" ? `已接受 ${ch.path}` : `已拒绝并还原 ${ch.path}`)
      window.dispatchEvent(new Event("bs:tasks-changed"))
      await loadAll(true)
      onChanged()
    } catch (e: any) {
      setActionErr(e?.message || "文件复核提交失败")
    } finally {
      setBusyChange("")
    }
  }

  async function runReview() {
    if (reviewLoading) return
    setReviewLoading(true); setReviewErr("")
    try {
      const r = await api<ReviewReport>(`/api/agent/tasks/${encodeURIComponent(taskId)}/review/analyze`, {
        method: "POST",
        body: "{}",
      })
      setReview(r)
    } catch (e: any) {
      setReviewErr(e?.message || "代码审查预检失败")
    } finally {
      setReviewLoading(false)
    }
  }

  const events = (task?.events || []).filter((ev) => ev.type !== "usage")
  const pending = events.filter((ev) => ev.status === "waiting" && !ev.approval)
  const runtimeLabel = report?.runtime_label || task?.runtime_label || (task?.runtime === "remote" ? "远程 SSH" : task?.runtime === "worktree" ? "并行工作树" : "本机")
  const totalTokens = (report?.prompt_tokens || 0) + (report?.completion_tokens || 0)
  const budgetYuan = (report?.budget_cost_micro || task?.budget_cost_micro || 0) / 1_000_000

  return createPortal(
    <div className="task-detail-mask" role="presentation" onClick={onClose}>
      {/* 点击抽屉内部不应关闭遮罩；Esc 关闭由 window 监听处理 */}
      {/* eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions, jsx-a11y/click-events-have-key-events */}
      <aside className="task-detail-drawer" role="dialog" aria-modal="true" aria-label="任务详情" onClick={(e) => e.stopPropagation()}>
        <header className="task-detail-head">
          <div className="task-detail-title">
            <span className="task-detail-kicker">任务详情</span>
            <h3>{(task?.prompt || "加载中…").slice(0, 120)}</h3>
            <div className="task-detail-sub">
              {task && <>
                <span className={`task-status ${statusTone(task.status)}`}><i aria-hidden="true" />{statusLabel(task.status)}</span>
                <span className="task-detail-runtime">{runtimeLabel}</span>
                {task.id && <span className="mono">#{task.id.slice(0, 8)}</span>}
              </>}
            </div>
          </div>
          <div className="task-detail-head-ops">
            {task?.session_id && <button type="button" className="btn small ghost" onClick={() => onOpenSession(task.session_id || "")}>打开会话</button>}
            <button type="button" className="btn small ghost" onClick={onClose}>关闭</button>
          </div>
        </header>

        <div className="task-detail-body">
          {loading && !task && <div className="task-detail-loading">正在读取任务详情…</div>}
          {err && !task && <div className="task-notice err" role="alert">{err} <button type="button" className="btn small ghost" onClick={() => void loadAll()}>重试</button></div>}
          {err && task && <div className="task-notice err" role="alert">刷新失败：{err}</div>}
          {actionErr && <div className="task-notice err" role="alert">{actionErr}</div>}
          {notice && <div className="task-notice" role="status">{notice}</div>}

          {task && (
            <>
              <section className="task-detail-overview" aria-label="任务概览">
                <div><span>运行环境</span><b>{runtimeLabel}{task.remote_root ? ` · ${task.remote_root}` : ""}</b></div>
                <div><span>模型</span><b>{task.model_name || task.model || "—"}</b></div>
                <div><span>轮数 / 耗时</span><b>{report?.rounds || task.rounds || 0} 轮 · {report?.duration_seconds ? `${report.duration_seconds} 秒` : "—"}</b></div>
                <div><span>Token 用量</span><b>{totalTokens > 0 ? `${totalTokens}（输入 ${report?.prompt_tokens || 0} / 输出 ${report?.completion_tokens || 0}）` : "暂无统计"}{report?.token_source === "estimated" ? " · 估算" : ""}</b></div>
                <div><span>费用</span><b>{budgetYuan > 0 ? `预算上限 ¥${budgetYuan.toFixed(2)}` : "免费 / 未设上限"}</b></div>
                <div><span>审批 / 改动</span><b>{report?.approvals_total || 0} 次确认 · {report?.changed_files ?? 0} 个文件</b></div>
              </section>

              {(task.result || task.error) && (
                <section className="task-detail-block">
                  <h4>{task.error ? "失败原因" : "结果摘要"}</h4>
                  <p className={`task-detail-result ${task.error ? "err" : ""}`}>{task.error || task.result}</p>
                </section>
              )}

              {pending.length > 0 && (
                <section className="task-detail-block task-detail-pending" aria-label="待确认操作">
                  <h4>等待你确认（{pending.length}）</h4>
                  {pending.map((ev) => (
                    <div key={ev.id} className="task-detail-approval">
                      <div>
                        <b>{toolDisplayName(ev.name)}</b>
                        <span>{ev.summary || "这个高风险操作需要确认后才会执行"}</span>
                      </div>
                      <div className="task-detail-approval-btns">
                        <button type="button" className="btn small primary" disabled={busyEvent === ev.id} onClick={() => void decide(ev, true)}>
                          {busyEvent === ev.id ? "提交中…" : "允许执行"}
                        </button>
                        <button type="button" className="btn small ghost" disabled={busyEvent === ev.id} onClick={() => void decide(ev, false)}>拒绝</button>
                      </div>
                    </div>
                  ))}
                </section>
              )}

              {report && report.tests.length > 0 && (
                <section className="task-detail-block">
                  <h4>测试与构建</h4>
                  <ul className="task-detail-tests">
                    {report.tests.map((t) => (
                      <li key={t.event_id}>
                        <span className={`task-detail-test-kind ${t.passed ? "ok" : "err"}`}>{t.passed ? "通过" : t.status === "running" ? "运行中" : "失败"}</span>
                        <code>{t.command}</code>
                        {t.duration_ms ? <span className="muted">{Math.round(t.duration_ms / 100) / 10}s</span> : null}
                      </li>
                    ))}
                  </ul>
                </section>
              )}

              {(task.subtasks || []).length > 0 && (
                <section className="task-detail-block">
                  <h4>子智能体（{task.subtasks?.length}）</h4>
                  <ul className="task-detail-subtasks">
                    {task.subtasks?.map((st) => (
                      <li key={st.id}>
                        <span className={`task-status ${statusTone(st.status)}`}><i aria-hidden="true" />{statusLabel(st.status)}</span>
                        <span className="task-detail-subtask-desc">{st.description || "子任务"} {st.model_name ? `· ${st.model_name}` : ""} {st.rounds ? `· ${st.rounds} 轮` : ""}</span>
                        {(st.error || st.result) && <p>{st.error || st.result}</p>}
                      </li>
                    ))}
                  </ul>
                </section>
              )}

              <section className="task-detail-block">
                <div className="task-detail-block-head">
                  <h4>步骤日志（{events.length}）</h4>
                  <button type="button" className="btn small ghost" onClick={() => void loadAll(true)}>刷新</button>
                </div>
                {events.length === 0 ? <p className="small muted">还没有步骤记录。</p> : (
                  <ol className="task-detail-events">
                    {events.map((ev) => (
                      <li key={ev.id} className={`task-detail-event ${statusTone(ev.status)}`}>
                        <div className="task-detail-event-head">
                          <span className="task-detail-event-name">{ev.name === "remote" ? "远程工作区" : (ev.name || ev.type)}</span>
                          <span className={`task-detail-ev-status ${statusTone(ev.status)}`}>{statusLabel(ev.status)}{ev.approval === "allow" ? " · 已允许" : ev.approval === "deny" ? " · 已拒绝" : ""}</span>
                          {ev.created_at > 0 && <span className="muted">{fmtDateTime(ev.created_at)}</span>}
                        </div>
                        <div className="task-detail-event-sum">{ev.summary}</div>
                        {ev.output && ev.output.trim() !== "" && (
                          <details>
                            <summary>输出</summary>
                            <pre>{ev.output.length > 6000 ? ev.output.slice(0, 6000) + "\n…（已截断）" : ev.output}</pre>
                          </details>
                        )}
                        {(!ev.output || ev.output.trim() === "") && ev.input && ev.input !== "{}" && (
                          <details>
                            <summary>参数</summary>
                            <pre>{ev.input.length > 2000 ? ev.input.slice(0, 2000) + "\n…（已截断）" : ev.input}</pre>
                          </details>
                        )}
                      </li>
                    ))}
                  </ol>
                )}
              </section>

              <section className="task-detail-block">
                <div className="task-detail-block-head">
                  <h4>变更与逐文件复核{changes ? `（${changes.changes.length}）` : ""}</h4>
                  {changes?.changes?.length ? <span className="small muted">接受只标记已复核；拒绝会还原文件</span> : null}
                </div>
                {changesErr && !changes?.changes?.length && <p className="small muted">{changesErr}</p>}
                {changes?.rolled_back && <p className="small muted">任务改动已全部还原。</p>}
                {changes?.changes?.length ? (
                  <div className="task-detail-changes">
                    {changes.changes.map((ch) => {
                      const accepted = !!ch.file_accepted || (ch.total_hunks ? (ch.accepted_hunks || 0) >= ch.total_hunks : false)
                      return (
                        <details key={ch.path} className="task-detail-change">
                          <summary>
                            <span className="task-detail-change-path">{ch.path}</span>
                            <span className="task-detail-change-meta">{changeStatusLabel(ch.status)} · {accepted ? "已接受" : "待复核"}</span>
                          </summary>
                          <div className="task-detail-change-actions">
                            <button type="button" className="btn small primary" disabled={busyChange === ch.path || accepted} onClick={() => void reviewChange(ch, "accept")}>
                              {accepted ? "已接受" : busyChange === ch.path ? "处理中…" : "接受这个文件"}
                            </button>
                            <button type="button" className="btn small ghost" disabled={busyChange === ch.path} onClick={() => void reviewChange(ch, "reject")}>拒绝并还原</button>
                          </div>
                          <DiffView diff={ch.diff} />
                        </details>
                      )
                    })}
                  </div>
                ) : (!changesErr ? <p className="small muted">这次任务没有可复核的文件改动。</p> : null)}
              </section>

              <section className="task-detail-block">
                <div className="task-detail-block-head">
                  <h4>代码审查预检</h4>
                  <button type="button" className="btn small" disabled={reviewLoading} onClick={() => void runReview()}>
                    {reviewLoading ? "分析中…" : review ? "重新分析" : "生成审查报告"}
                  </button>
                </div>
                {reviewErr && <div className="task-notice err" role="alert">{reviewErr}</div>}
                {!review && !reviewErr && <p className="small muted">按改动路径与内容做风险分级、逐文件评论和测试建议；只给建议，不自动合并。</p>}
                {review && (
                  <div className="task-review">
                    <div className="task-review-summary">
                      <span className={`task-review-risk ${riskTone(review.risk)}`}>{review.risk_label}</span>
                      <span>文件 {review.summary.files}（高 {review.summary.high} / 中 {review.summary.medium} / 低 {review.summary.low}）</span>
                      <span>+{review.summary.additions} / -{review.summary.deletions}</span>
                      <span>发现 高 {review.summary.findings_high} / 中 {review.summary.findings_medium} / 低 {review.summary.findings_low}</span>
                    </div>
                    {review.test_commands.length > 0 && (
                      <div className="task-review-tests"><b>建议验证：</b>{review.test_commands.map((c) => <code key={c}>{c}</code>)}</div>
                    )}
                    {review.findings.length === 0 ? <p className="small muted">确定性规则未发现需要提示的项，仍建议人工阅读 diff。</p> : (
                      <ul className="task-review-findings">
                        {review.findings.map((f, i) => (
                          <li key={i} className={riskTone(f.severity)}>
                            <div><span className={`task-review-sev ${riskTone(f.severity)}`}>{f.severity === "high" ? "高" : f.severity === "medium" ? "中" : "低"}</span><code>{f.path}{f.line ? `:${f.line}` : ""}</code><span className="muted">{f.code}</span></div>
                            <p>{f.message}</p>
                            {f.evidence && <pre>{f.evidence}</pre>}
                            {f.suggestion && <p className="small muted">建议：{f.suggestion}</p>}
                          </li>
                        ))}
                      </ul>
                    )}
                    {review.files.some((f) => f.patch_suggestions.length > 0) && (
                      <details className="task-review-patches">
                        <summary>逐文件建议补丁说明</summary>
                        {review.files.filter((f) => f.patch_suggestions.length > 0).map((f) => (
                          <div key={f.path}>
                            <b>{f.path}</b> <span className={`task-review-risk ${riskTone(f.risk)}`}>{f.risk_label}</span>
                            <pre>{f.patch_suggestions.join("\n")}</pre>
                          </div>
                        ))}
                      </details>
                    )}
                    {review.notes.length > 0 && <p className="small muted">{review.notes.join(" ")}</p>}
                  </div>
                )}
              </section>
            </>
          )}
        </div>
      </aside>
    </div>,
    document.body,
  )
}
