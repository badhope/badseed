import { useEffect, useRef, useState } from "react"
import { api } from "../api"
import { fmtDateTime } from "../utils"
import { IconBell, IconRefresh, IconRobot, IconTask } from "../components/Icons"
import { EmptyState, ErrorState, PageSkeleton } from "../components/PageState"
import { uiConfirm } from "../components/DialogHost"
import { TaskDetailDrawer } from "../components/TaskDetailDrawer"

type TaskItem = {
  id: string
  kind: "agent" | "exam" | string
  kind_label: string
  title: string
  status: string
  status_label: string
  summary?: string
  session_id?: string
  session_title?: string
  model?: string
  runtime?: string
  runtime_label?: string
  remote_root?: string
  progress?: string
  created_at: number
  updated_at: number
  finished_at?: number
  can_cancel?: boolean
  can_retry?: boolean
  resume_prompt?: string
}
type Reminder = { id: number; text: string; due_at: number; repeat: string; overdue?: boolean }
type Summary = { total: number; active: number; waiting: number; failed: number; done: number; attention: number; unread: number }
type TaskCenterData = { tasks: TaskItem[]; reminders: Reminder[]; summary: Summary; now: number }
type Filter = "all" | "active" | "waiting" | "failed" | "done"

const FILTERS: { key: Filter; label: string }[] = [
  { key: "all", label: "全部" },
  { key: "active", label: "进行中" },
  { key: "waiting", label: "待确认" },
  { key: "failed", label: "失败" },
  { key: "done", label: "已结束" },
]

function inFilter(t: TaskItem, f: Filter) {
  if (f === "all") return true
  if (f === "active") return t.status === "queued" || t.status === "running" || t.status === "waiting"
  if (f === "waiting") return t.status === "waiting"
  if (f === "failed") return t.status === "error"
  return t.status === "done" || t.status === "cancelled"
}

function statusTone(status: string) {
  if (status === "waiting") return "wait"
  if (status === "error") return "err"
  if (status === "running" || status === "queued") return "run"
  if (status === "done") return "ok"
  return "off"
}

function repeatLabel(repeat: string) {
  if (repeat === "daily") return "每天"
  if (repeat === "weekday") return "工作日"
  if (repeat === "weekly") return "每周"
  return "一次"
}

function initialFilter(): Filter {
  const f = new URLSearchParams(window.location.search).get("f")
  return f === "active" || f === "waiting" || f === "failed" || f === "done" ? f : "all"
}

export function TaskCenter({
  onOpenAgentSession,
  onOpenExam,
  onOpenAutomation,
}: {
  onOpenAgentSession: (sessionId: string) => void
  onOpenExam: () => void
  onOpenAutomation: () => void
}) {
  const [data, setData] = useState<TaskCenterData | null>(null)
  const [filter, setFilter] = useState<Filter>(initialFilter)
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState("")
  const [actionErr, setActionErr] = useState("")
  const [notice, setNotice] = useState("")
  const [busyId, setBusyId] = useState("")
  const [detailId, setDetailId] = useState("")
  const seqRef = useRef(0)

  async function load(quiet = false) {
    const seq = ++seqRef.current
    if (!quiet) setLoading(true)
    try {
      const d = await api<TaskCenterData>("/api/task-center")
      if (seq !== seqRef.current) return
      setData(d)
      setErr("")
    } catch (e: any) {
      if (seq !== seqRef.current) return
      setErr(e?.message || "任务中心暂时没加载出来")
    } finally {
      if (seq === seqRef.current) setLoading(false)
    }
  }

  useEffect(() => {
    void load()
    const iv = setInterval(() => { if (document.visibilityState !== "hidden") void load(true) }, 10000)
    const onRefresh = () => { void load(true) }
    window.addEventListener("bs:sessions-changed", onRefresh)
    window.addEventListener("bs:tasks-changed", onRefresh)
    return () => {
      clearInterval(iv)
      window.removeEventListener("bs:sessions-changed", onRefresh)
      window.removeEventListener("bs:tasks-changed", onRefresh)
    }
  }, [])

  function chooseFilter(f: Filter) {
    setFilter(f)
    const sp = new URLSearchParams(window.location.search)
    if (f === "all") sp.delete("f"); else sp.set("f", f)
    const qs = sp.toString()
    try { window.history.replaceState(window.history.state, "", "/tasks" + (qs ? "?" + qs : "")) } catch { /* 忽略 */ }
  }

  async function cancelTask(t: TaskItem) {
    if (!t.id.startsWith("agent:")) return
    const ok = await uiConfirm({
      title: "停止这个任务？",
      description: `「${t.title}」会立即停止，已经写出的文件和改动会保留，之后可以在任务中心接着做。`,
      confirmText: "停止任务",
      danger: true,
    })
    if (!ok) return
    const id = t.id.slice("agent:".length)
    setBusyId(t.id); setActionErr(""); setNotice("")
    try {
      await api(`/api/agent/tasks/${encodeURIComponent(id)}/cancel`, { method: "POST", body: "{}" })
      setNotice(`已停止：${t.title}`)
      window.dispatchEvent(new Event("bs:sessions-changed"))
      window.dispatchEvent(new Event("bs:tasks-changed"))
      await load(true)
    } catch (e: any) {
      setActionErr(e?.message || "停止任务失败，请稍后再试")
    } finally {
      setBusyId("")
    }
  }

  function resumeTask(t: TaskItem) {
    setActionErr(""); setNotice("")
    try {
      if (t.resume_prompt) localStorage.setItem("bs_agent_resume", t.resume_prompt)
      else localStorage.removeItem("bs_agent_resume")
      localStorage.removeItem("bs_agent_seed")
    } catch { /* 忽略 */ }
    onOpenAgentSession(t.session_id || "")
  }

  function openTask(t: TaskItem) {
    setActionErr(""); setNotice("")
    if (t.kind === "exam") { onOpenExam(); return }
    if (t.kind === "agent" && t.id.startsWith("agent:")) { setDetailId(t.id.slice("agent:".length)); return }
    onOpenAgentSession(t.session_id || "")
  }

  const summary = data?.summary
  const tasks = (data?.tasks || []).filter((t) => inFilter(t, filter))
  const counts: Record<Filter, number> = {
    all: summary?.total || 0,
    active: summary?.active || 0,
    waiting: summary?.waiting || 0,
    failed: summary?.failed || 0,
    done: summary?.done || 0,
  }

  return (
    <div className="hub task-center">
      <div className="hub-top">
        <div className="hub-top-inner">
          <div className="hub-title">
            <h2>任务中心</h2>
            <p className="lead">所有对话里的工作区任务、批改批次和即将到来的提醒集中在这里；不切会话也能看进度、停任务、接着做。</p>
          </div>
          <div className="task-head-ops">
            <button type="button" className="btn small ghost" onClick={() => void load()} disabled={loading}>
              <IconRefresh size={14} /> 刷新
            </button>
          </div>
        </div>
      </div>
      <div className="hub-body task-center-body">
        {loading && !data && <PageSkeleton rows={4} variant="cards" />}
        {err && !data && <ErrorState title="任务中心没加载出来" message={err} onRetry={() => void load()} />}
        {err && data && <ErrorState title="刷新任务中心失败，先显示上次结果" message={err} onRetry={() => void load(true)} />}
        {data && (
          <>
            <div className="task-overview" aria-label="任务概览">
              <button type="button" className={`task-stat ${filter === "active" ? "on" : ""}`} onClick={() => chooseFilter("active")}>
                <b>{summary?.active || 0}</b><span>进行中</span>
              </button>
              <button type="button" className={`task-stat warn ${filter === "waiting" ? "on" : ""}`} onClick={() => chooseFilter("waiting")}>
                <b>{summary?.waiting || 0}</b><span>等待确认</span>
              </button>
              <button type="button" className={`task-stat err ${filter === "failed" ? "on" : ""}`} onClick={() => chooseFilter("failed")}>
                <b>{summary?.failed || 0}</b><span>失败待处理</span>
              </button>
              <button type="button" className={`task-stat ok ${filter === "done" ? "on" : ""}`} onClick={() => chooseFilter("done")}>
                <b>{summary?.done || 0}</b><span>已结束</span>
              </button>
            </div>

            <div className="task-toolbar">
              <div className="task-filters" role="tablist" aria-label="按状态筛选任务">
                {FILTERS.map((f) => (
                  <button
                    key={f.key}
                    type="button"
                    role="tab"
                    aria-selected={filter === f.key}
                    className={`chip task-filter ${filter === f.key ? "on" : ""}`}
                    onClick={() => chooseFilter(f.key)}
                  >
                    {f.label} <em>{counts[f.key]}</em>
                  </button>
                ))}
              </div>
              <span className="small muted task-auto-note">每 10 秒自动刷新</span>
            </div>

            {actionErr && <div className="task-notice err" role="alert">{actionErr}</div>}
            {notice && <div className="task-notice" role="status">{notice}</div>}

            {tasks.length === 0 ? (
              <EmptyState
                icon={<IconTask size={22} />}
                title={filter === "all" ? "还没有任务" : `没有${FILTERS.find((f) => f.key === filter)?.label || ""}任务`}
                description={filter === "all" ? "去工作区把一件事交给智能体，任务开始后会出现在这里，即使你切到别的对话也能看进度。" : "切到「全部」看看其他任务。"}
                action={filter === "all"
                  ? <button type="button" className="btn primary" onClick={() => onOpenAgentSession("")}><IconRobot size={15} /> 去工作区新建任务</button>
                  : <button type="button" className="btn" onClick={() => chooseFilter("all")}>查看全部任务</button>}
              />
            ) : (
              <div className="task-list">
                {tasks.map((t) => (
                  <article key={t.id} className={`task-card status-${statusTone(t.status)}`}>
                    <div className="task-card-head">
                      <span className="task-kind">{t.kind_label}</span>
                      <span className={`task-status ${statusTone(t.status)}`}><i aria-hidden="true" />{t.status_label}</span>
                      {t.runtime_label && <span className="task-runtime">{t.runtime_label}</span>}
                      {t.progress && <span className="task-progress">{t.progress}</span>}
                      <span className="task-time" title={fmtDateTime(t.updated_at)}>{fmtDateTime(t.updated_at)}</span>
                    </div>
                    <h3 className="task-title">{t.title || "未命名任务"}</h3>
                    {(t.session_title || t.model || t.remote_root) && (
                      <div className="task-meta">
                        {t.session_title && <span>会话：{t.session_title}</span>}
                        {t.model && <span>模型：{t.model}</span>}
                        {t.remote_root && <span>远程目录：{t.remote_root}</span>}
                      </div>
                    )}
                    {t.summary && <p className="task-summary">{t.summary}</p>}
                    <div className="task-actions">
                      <button type="button" className="btn small primary" onClick={() => openTask(t)}>
                        {t.status === "waiting" ? "去确认" : t.kind === "exam" ? "打开改试卷" : "查看详情"}
                      </button>
                      {t.kind === "agent" && !!t.session_id && (
                        <button type="button" className="btn small ghost" onClick={() => onOpenAgentSession(t.session_id || "")}>
                          打开会话
                        </button>
                      )}
                      {t.can_cancel && (
                        <button type="button" className="btn small ghost" disabled={busyId === t.id} onClick={() => void cancelTask(t)}>
                          {busyId === t.id ? "正在停止…" : "停止"}
                        </button>
                      )}
                      {t.can_retry && (
                        <button type="button" className="btn small ghost" onClick={() => resumeTask(t)}>
                          接着做
                        </button>
                      )}
                    </div>
                  </article>
                ))}
              </div>
            )}

            {data.reminders.length > 0 && (
              <section className="card task-reminders" aria-label="即将到来的提醒">
                <div className="task-reminders-head">
                  <div>
                    <h3>即将到来的提醒</h3>
                    <p className="small muted">来自自动化的时间点任务，到点会在通知里提醒你。</p>
                  </div>
                  <button type="button" className="btn small ghost" onClick={onOpenAutomation}><IconBell size={13} /> 打开自动化</button>
                </div>
                <div className="task-reminder-list">
                  {data.reminders.map((r) => (
                    <div key={r.id} className={`task-reminder ${r.overdue ? "overdue" : ""}`}>
                      <span className="task-reminder-text">{r.text}</span>
                      <span className="task-reminder-meta">{r.overdue ? "已到点，等通知处理" : fmtDateTime(r.due_at)} · {repeatLabel(r.repeat)}</span>
                    </div>
                  ))}
                </div>
              </section>
            )}
          </>
        )}
      </div>
      {detailId && (
        <TaskDetailDrawer
          taskId={detailId}
          onClose={() => setDetailId("")}
          onOpenSession={(sid) => { setDetailId(""); onOpenAgentSession(sid) }}
          onChanged={() => { void load(true) }}
        />
      )}
    </div>
  )
}