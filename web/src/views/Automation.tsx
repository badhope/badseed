import { useEffect, useMemo, useRef, useState } from "react"
import { api } from "../api"
import { IconBell, IconTrash } from "../components/Icons"
import { copyText } from "../utils"
import { uiConfirm } from "../components/DialogHost"
import { Workflows } from "./Workflows"

type Reminder = { id: number; text: string; due_at: number; repeat: string; email: boolean; fired: boolean; created_at: number }
type Notif = { id: number; text: string; read: boolean; created_at: number }
type AIJob = { id: number; title: string; prompt: string; model?: string; repeat: string; hour: number; minute: number; next_at: number; enabled: boolean; last_run: number; last_result: string; last_error: string; last_status?: string }
type JobModel = { id: string; name: string; mine?: boolean; vision?: boolean; available?: boolean }
type AIJobRun = { id: number; job_id: number; status: string; result: string; error: string; trigger: string; duration_ms: number; created_at: number }
type Watch = { id: number; kind: "rss" | "page"; label: string; url: string; last_seen: string; email?: boolean; keyword?: string; checks: number; updated_at: number }
const REPEAT_LABEL: Record<string, string> = { none: "不重复", daily: "每天", weekday: "工作日", weekly: "每周" }

function fmtTime(ts: number) {
  const d = new Date(ts * 1000)
  return `${d.getMonth() + 1}月${d.getDate()}日 ${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`
}

function toLocalInput(d: Date) {
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function Automation({ notifSignal, tab, onTab, onRead }: { notifSignal: number; tab: "reminders" | "briefs" | "watchers" | "workflows" | "notifs"; onTab: (t: "reminders" | "briefs" | "watchers" | "workflows" | "notifs") => void; onRead: (unread?: number) => void }) {
  const addLock = useRef(false)
  const watchLock = useRef(false)
  const jobLock = useRef(false)
  const [reminders, setReminders] = useState<Reminder[]>([])
  const [notifs, setNotifs] = useState<Notif[]>([])
  const [notifFilter, setNotifFilter] = useState<"all" | "unread">("all")
  const [notifBusy, setNotifBusy] = useState(false)
  const [text, setText] = useState("")
  const [when, setWhen] = useState(() => toLocalInput(new Date(Date.now() + 30 * 60 * 1000)))
  const [repeat, setRepeat] = useState<"none" | "daily" | "weekday" | "weekly">("none")
  const [rEmail, setREmail] = useState(false)
  const [mailOk, setMailOk] = useState(false)
  const [err, setErr] = useState("")
  const [msg, setMsg] = useState("")
  const [watches, setWatches] = useState<Watch[]>([])
  const [wUrl, setWUrl] = useState("")
  const [wLabel, setWLabel] = useState("")
  const [wKind, setWKind] = useState<"auto" | "rss" | "page">("auto")
  const [wEmail, setWEmail] = useState(false)
  const [wErr, setWErr] = useState("")
  const [jobs, setJobs] = useState<AIJob[]>([])
  const [jTitle, setJTitle] = useState("")
  const [jPrompt, setJPrompt] = useState("")
  const [jRepeat, setJRepeat] = useState<"daily" | "weekday" | "weekly">("daily")
  const [jTime, setJTime] = useState("08:30")
  const [jModel, setJModel] = useState("auto")
  const [jobModels, setJobModels] = useState<JobModel[]>([])
  const [jErr, setJErr] = useState("")
  const [jRunning, setJRunning] = useState<number | null>(null)
  const [jOpen, setJOpen] = useState<number | null>(null)
  const [jCopied, setJCopied] = useState<number | null>(null)
  const [runs, setRuns] = useState<AIJobRun[]>([])
  const [runsJob, setRunsJob] = useState<number | null>(null)
  const [wKeyword, setWKeyword] = useState("")
  const [digest, setDigest] = useState(false)
  const [loadErr, setLoadErr] = useState("")

  const quick = useMemo(() => [
    { label: "10 分钟后", min: 10 },
    { label: "1 小时后", min: 60 },
    { label: "今晚 20:00", at: "20:00" },
    { label: "明早 09:00", at: "09:00", tomorrow: true },
  ], [])

  async function load() {
    setLoadErr("")
    try {
      const [a, b, c, d, dd, mm] = await Promise.all([
        api<{ reminders: Reminder[]; mail_configured?: boolean }>("/api/reminders"),
        api<{ notifications: Notif[]; unread: number }>("/api/notifications"),
        api<{ watches: Watch[] }>("/api/watches"),
        api<{ jobs: AIJob[] }>("/api/ai-jobs"),
        api<{ enabled: boolean }>("/api/notify-daily-digest").catch(() => ({ enabled: false })),
        api<{ models: JobModel[] }>("/api/models").catch(() => ({ models: [] as JobModel[] })),
      ])
      setJobModels(mm.models || [])
      setDigest(!!dd.enabled)
      setJobs(d.jobs || [])
      setReminders(a.reminders || [])
      setMailOk(!!a.mail_configured)
      setWatches(c.watches || [])
      setNotifs(b.notifications || [])
      onRead(b.unread || 0)
    } catch (e: any) {
      setLoadErr(e.message || "加载自动化数据失败，请稍后重试")
    }
  }
  // eslint-disable-next-line react-hooks/exhaustive-deps -- notifSignal 变化（含挂载）时刷新自动化数据，load 内部只读取最新状态
  useEffect(() => { void load() }, [notifSignal])

  async function markNotifRead(n: Notif) {
    if (n.read || notifBusy) return
    setNotifs((prev) => prev.map((x) => (x.id === n.id ? { ...x, read: true } : x)))
    try {
      const d = await api<{ ok: boolean; unread: number }>(`/api/notifications/${n.id}/read`, { method: "POST" })
      onRead(d.unread || 0)
    } catch {
      // 失败时重新拉取，避免已读状态和服务器不一致
      try {
        const b = await api<{ notifications: Notif[]; unread: number }>("/api/notifications")
        setNotifs(b.notifications || [])
      onRead(b.unread || 0)
      } catch { /* 忽略 */ }
    }
  }

  async function markAllNotifsRead() {
    if (notifBusy || !notifs.some((n) => !n.read)) return
    setNotifBusy(true)
    try {
      await api("/api/notifications/read", { method: "POST" })
      setNotifs((prev) => prev.map((x) => ({ ...x, read: true })))
      onRead(0)
    } catch (e: any) {
      setLoadErr(e?.message || "标记已读失败，请稍后再试")
    } finally {
      setNotifBusy(false)
    }
  }

  function applyQuick(q: { min?: number; at?: string; tomorrow?: boolean }) {
    if (q.min) {
      setWhen(toLocalInput(new Date(Date.now() + q.min * 60 * 1000)))
    } else if (q.at) {
      const [h, m] = q.at.split(":").map(Number)
      const d = new Date()
      d.setHours(h, m, 0, 0)
      if (q.tomorrow || d.getTime() <= Date.now()) d.setDate(d.getDate() + 1)
      setWhen(toLocalInput(d))
    }
  }

  async function add() {
    setErr(""); setMsg("")
    const t = text.trim()
    if (!t) return setErr("先写要提醒什么")
    const ts = Math.floor(new Date(when).getTime() / 1000)
    if (!ts || ts <= Date.now() / 1000) return setErr("时间要晚于现在")
    if (addLock.current) return
    addLock.current = true
    try {
      await api("/api/reminders", { method: "POST", body: JSON.stringify({ text: t, due_at: ts, repeat, email: mailOk && rEmail }) })
      setText("")
      setMsg(`已设好：${fmtTime(ts)}${repeat !== "none" ? `，之后${REPEAT_LABEL[repeat]}提醒` : ""}${mailOk && rEmail ? "，并会发邮件" : ""}`)
      setTimeout(() => setMsg(""), 2500)
      await load()
    } catch (e: any) {
      setErr(e.message)
    } finally { addLock.current = false }
  }

  async function del(id: number) {
    if (!(await uiConfirm({ title: "删除这条提醒？", description: "删除后不会再提醒。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/reminders/${id}`, { method: "DELETE" })
      setReminders((p) => p.filter((r) => r.id !== id))
    } catch (e: any) {
      setErr(e.message)
    }
  }

  async function addWatch() {
    setWErr("")
    const u = wUrl.trim()
    if (!/^https?:\/\//i.test(u)) return setWErr("请填 http:// 或 https:// 开头的地址")
    if (watchLock.current) return
    watchLock.current = true
    try {
      await api("/api/watches", { method: "POST", body: JSON.stringify({ url: u, label: wLabel, kind: wKind === "auto" ? "" : wKind, keyword: wKeyword, email: mailOk && wEmail }) })
      setWUrl(""); setWLabel(""); setWKind("auto"); setWEmail(false); setWKeyword("")
      await load()
      setTimeout(() => { void load() }, 2500) // 等第一次基线抓取回来显示状态
    } catch (e: any) {
      setWErr(e.message)
    } finally { watchLock.current = false }
  }

  async function delWatch(id: number) {
    if (!(await uiConfirm({ title: "删除这个监控项？", description: "删除后不再检查这个地址的更新。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/watches/${id}`, { method: "DELETE" })
      setWatches((p) => p.filter((x) => x.id !== id))
    } catch (e: any) {
      setWErr(e.message)
    }
  }

  async function addJob() {
    setJErr("")
    if (!jTitle.trim() || !jPrompt.trim()) return setJErr("标题和提示词都要填")
    const [h, m] = jTime.split(":").map(Number)
    if (isNaN(h) || isNaN(m)) return setJErr("时间格式不对")
    if (jobLock.current) return
    jobLock.current = true
    try {
      await api("/api/ai-jobs", { method: "POST", body: JSON.stringify({ title: jTitle.trim(), prompt: jPrompt.trim(), model: jModel, repeat: jRepeat, hour: h, minute: m }) })
      setJTitle(""); setJPrompt("")
      await load()
    } catch (e: any) { setJErr(e.message) } finally { jobLock.current = false }
  }
  async function toggleJob(j: AIJob) {
    try {
      await api(`/api/ai-jobs/${j.id}/enabled`, { method: "POST", body: JSON.stringify({ enabled: !j.enabled }) })
      setJobs((p) => p.map((x) => x.id === j.id ? { ...x, enabled: !j.enabled } : x))
    } catch (e: any) { setJErr(e.message) }
  }
  async function delJob(id: number) {
    if (!(await uiConfirm({ title: "删除这条定时简报？", description: "删除后不再自动运行，历史记录也会一并清理。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/ai-jobs/${id}`, { method: "DELETE" })
      setJobs((p) => p.filter((x) => x.id !== id))
    } catch (e: any) { setJErr(e.message) }
  }
  async function runJobNow(j: AIJob) {
    setJErr(""); setJRunning(j.id)
    try {
      // 后端执行上限 180 秒，这里给足等待时间，避免 45 秒被前端误判超时
      const r = await api<{ result: string }>(`/api/ai-jobs/${j.id}/run`, { method: "POST", timeoutMs: 195000 })
      setJobs((p) => p.map((x) => x.id === j.id ? { ...x, last_result: r.result, last_error: "", last_run: Math.floor(Date.now() / 1000) } : x))
      setJOpen(j.id)
    } catch (e: any) { setJErr(e.message) } finally { setJRunning(null) }
  }
  async function copyJobResult(j: AIJob) {
    const ok = await copyText(j.last_result)
    if (!ok) return
    setJCopied(j.id); setTimeout(() => setJCopied(null), 1500)
  }


  async function loadRuns(j: AIJob) {
    if (runsJob === j.id) { setRunsJob(null); setRuns([]); return }
    try {
      const d = await api<{ runs: AIJobRun[] }>(`/api/ai-jobs/${j.id}/runs`)
      setRuns(d.runs || []); setRunsJob(j.id)
    } catch (e: any) { setJErr(e.message) }
  }
  async function toggleDigest() {
    try {
      const d = await api<{ enabled: boolean }>("/api/notify-daily-digest", { method: "PUT", body: JSON.stringify({ enabled: !digest }) })
      setDigest(d.enabled)
    } catch (e: any) { setJErr(e.message) }
  }

  const upcoming = reminders.filter((r) => !r.fired)
  const fired = reminders.filter((r) => r.fired)

  return (
    <div className="page">
      <div className="page-col">
        <h2>自动化</h2>
        <p className="lead">定时提醒/日程（可每天、工作日或每周重复）、AI 定时简报、RSS 订阅更新和网页变化监控都在这里；触发的消息进入「通知」分区和左侧铃铛，勾了「发邮件」的还会同时发一封邮件。</p>
        {loadErr && <div className="error-bar">{loadErr}</div>}

        <div className="hub-tabs auto-tabs" role="tablist" aria-label="自动化分区">
          <button type="button" role="tab" aria-selected={tab === "reminders"} className={`hub-tab ${tab === "reminders" ? "on" : ""}`} onClick={() => onTab("reminders")}>提醒{upcoming.length > 0 ? ` · ${upcoming.length}` : ""}</button>
          <button type="button" role="tab" aria-selected={tab === "briefs"} className={`hub-tab ${tab === "briefs" ? "on" : ""}`} onClick={() => onTab("briefs")}>定时简报{jobs.length > 0 ? ` · ${jobs.length}` : ""}</button>
          <button type="button" role="tab" aria-selected={tab === "watchers"} className={`hub-tab ${tab === "watchers" ? "on" : ""}`} onClick={() => onTab("watchers")}>订阅与监控{watches.length > 0 ? ` · ${watches.length}` : ""}</button>
          <button type="button" role="tab" aria-selected={tab === "workflows"} className={`hub-tab ${tab === "workflows" ? "on" : ""}`} onClick={() => onTab("workflows")}>工作流</button>
          <button type="button" role="tab" aria-selected={tab === "notifs"} className={`hub-tab ${tab === "notifs" ? "on" : ""}`} onClick={() => onTab("notifs")}>通知{notifs.filter((n) => !n.read).length > 0 ? ` · ${notifs.filter((n) => !n.read).length}` : ""}</button>
        </div>

        {tab === "reminders" && (<>
        <div className="card">
          <h3>新建提醒</h3>
          <div className="row" style={{ marginBottom: 10 }}>
            <input className="input" style={{ flex: 1, minWidth: 220 }} placeholder="提醒我做什么？如：给客户回邮件" value={text}
              onChange={(e) => setText(e.target.value)} onKeyDown={(e) => e.key === "Enter" && add()} />
          </div>
          <div className="row" style={{ marginBottom: 10 }}>
            <input className="input" type="datetime-local" style={{ width: 230 }} value={when} onChange={(e) => setWhen(e.target.value)} />
            <button className="btn primary small" onClick={add}>设好提醒</button>
          </div>
          <div className="row chip-row" style={{ marginBottom: 10 }}>
            {quick.map((q) => (
              <button key={q.label} className="chip" onClick={() => applyQuick(q)}>{q.label}</button>
            ))}
          </div>
          <div className="row" style={{ marginBottom: 4 }}>
            <span className="small muted">重复：</span>
            <span className="chip-row">
              {(["none", "daily", "weekday", "weekly"] as const).map((r) => (
                <button key={r} className={`chip ${repeat === r ? "on" : ""}`} onClick={() => setRepeat(r)}>{REPEAT_LABEL[r]}</button>
              ))}
            </span>
            <label className="small" style={{ display: "inline-flex", alignItems: "center", gap: 5, marginLeft: 8, opacity: mailOk ? 1 : .55 }} title={mailOk ? "到点时同时发一封邮件" : "邮件服务尚未配置，暂时只会发站内通知"}>
              <input type="checkbox" checked={mailOk && rEmail} disabled={!mailOk} onChange={(e) => setREmail(e.target.checked)} /> 同时发邮件
            </label>
            {!mailOk && <span className="small muted">（暂未开通，仅站内通知）</span>}
          </div>
          {err && <div className="small" style={{ color: "var(--danger)", marginTop: 8 }}>{err}</div>}
          {msg && <div className="small" style={{ color: "var(--ok)", marginTop: 8 }}>{msg}</div>}
        </div>

        <div className="card">
          <div className="card-head">
            <h3>待触发（{upcoming.length}）</h3>
            <a className="btn ghost small" href="/api/reminders.ics" download title="把待触发的提醒/日程导出成 .ics，可导入手机或电脑日历">导出到日历（.ics）</a>
          </div>
          {upcoming.length === 0 && <div className="small muted">还没有安排提醒。</div>}
          {upcoming.map((r) => (
            <div className="mem-item" key={r.id}>
              <span className="badge accent">{fmtTime(r.due_at)}</span>
              <span className="txt">{r.text}
                {r.repeat && r.repeat !== "none" && <span className="small muted"> · {REPEAT_LABEL[r.repeat] || r.repeat}</span>}
                {r.email && <span className="small muted"> · 发邮件</span>}
              </span>
              <button className="x" onClick={() => del(r.id)} title="取消"><IconTrash size={15} /></button>
            </div>
          ))}
          {fired.length > 0 && (
            <>
              <div className="small muted" style={{ margin: "14px 0 6px" }}>已触发</div>
              {fired.map((r) => (
                <div className="mem-item dim" key={r.id}>
                  <span className="badge">{fmtTime(r.due_at)}</span>
                  <span className="txt">{r.text}</span>
                  <button className="x" onClick={() => del(r.id)} title="删除"><IconTrash size={15} /></button>
                </div>
              ))}
            </>
          )}
        </div>
        </>)}

        {tab === "briefs" && (<>
        <div className="card">
          <h3>AI 定时简报</h3>
          <p className="small muted" style={{ marginTop: 0 }}>到点让助手按你的提示词跑一次并生成结果，结果会发到通知里。比如每天早上 8:30 整理一条今日计划、每周一生成一份周报提纲。时间按北京时间。</p>
          <div className="row" style={{ marginBottom: 10 }}>
            <input className="input" style={{ width: 220 }} placeholder="标题，如：每日科技简报" value={jTitle} onChange={(e) => setJTitle(e.target.value)} />
            <input className="input" style={{ width: 140 }} type="time" value={jTime} onChange={(e) => setJTime(e.target.value)} />
            <select className="input" style={{ width: 120 }} value={jRepeat} onChange={(e) => setJRepeat(e.target.value as any)}>
              <option value="daily">每天</option><option value="weekday">工作日</option><option value="weekly">每周一</option>
            </select>
            <select className="input" style={{ flex: "1 1 200px", minWidth: 180 }} value={jModel} onChange={(e) => setJModel(e.target.value)} title="用哪个模型运行这个定时简报">
              <option value="auto">自动（优先我的模型）</option>
              {jobModels.some((m) => m.mine) && (
                <optgroup label="我的模型（用我的 Key，不占平台额度）">
                  {jobModels.filter((m) => m.mine).map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
                </optgroup>
              )}
              <optgroup label="平台模型（走平台额度）">
                {jobModels.filter((m) => !m.mine).map((m) => <option key={m.id} value={m.id} disabled={m.available === false}>{m.name}{m.available === false ? "（暂不可用）" : ""}</option>)}
              </optgroup>
            </select>
          </div>
          <textarea className="input" style={{ width: "100%", minHeight: 72, marginBottom: 10 }} placeholder="提示词写清楚你要它做什么，例如：用 5 条要点告诉我今天值得关注的 AI 行业动态，并给出每条的一句话影响。" value={jPrompt} onChange={(e) => setJPrompt(e.target.value)} />
          <div className="row">
            <button className="btn primary small" onClick={addJob}>创建定时简报</button>
          </div>
          {jErr && <div className="small" style={{ color: "var(--danger)", marginTop: 8 }}>{jErr}</div>}
          {jobs.length === 0 && <div className="small muted" style={{ marginTop: 10 }}>还没有 AI 定时简报。</div>}
          {jobs.map((j) => (
            <div key={j.id} style={{ borderTop: "1px dashed var(--line)", paddingTop: 10, marginTop: 10 }}>
              <div className="row" style={{ marginTop: 0, marginBottom: 4 }}>
                <span className={`badge ${j.enabled ? "accent" : ""}`}>{j.enabled ? `${REPEAT_LABEL[j.repeat] || j.repeat} ${String(j.hour).padStart(2, "0")}:${String(j.minute).padStart(2, "0")}` : "已暂停"}</span>
                <b style={{ fontSize: 14 }}>{j.title}</b>
                {j.model ? <span className="badge">{jobModels.find((m) => m.id === j.model)?.name || j.model}</span> : <span className="badge">自动模型</span>}
                {j.enabled && <span className="small muted">下次 {fmtTime(j.next_at)}</span>}
                <span style={{ marginLeft: "auto" }} className="row" />
                <button className="chip" onClick={() => runJobNow(j)} disabled={jRunning === j.id}>{jRunning === j.id ? "运行中…" : "立即运行 / 重试"}</button>
                <button className="chip" onClick={() => void loadRuns(j)}>{runsJob === j.id ? "收起历史" : "历史"}</button>
                <button className="chip" onClick={() => toggleJob(j)}>{j.enabled ? "暂停" : "恢复"}</button>
                <button className="x" onClick={() => delJob(j.id)} title="删除"><IconTrash size={15} /></button>
              </div>
              <div className="small muted" style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{j.prompt}</div>
              {(j.last_result || j.last_error) && (
                <div style={{ marginTop: 6 }}>
                  <div className="row" style={{ marginTop: 0, marginBottom: 4 }}>
                    <span className="small muted">{j.last_run ? `上次运行 ${fmtTime(j.last_run)}` : ""}{j.last_error ? " · 有错误" : ""}</span>
                    <button className="chip" onClick={() => setJOpen(jOpen === j.id ? null : j.id)}>{jOpen === j.id ? "收起结果" : "查看结果"}</button>
                    {jOpen === j.id && j.last_result && <button className="chip" onClick={() => copyJobResult(j)}>{jCopied === j.id ? "已复制" : "复制结果"}</button>}
                  </div>
                  {jOpen === j.id && (j.last_result
                    ? <div className="small" style={{ whiteSpace: "pre-wrap", background: "var(--bg)", borderRadius: 8, padding: 10, maxHeight: 260, overflow: "auto" }}>{j.last_result}</div>
                    : <div className="small" style={{ color: "var(--danger)" }}>{j.last_error}</div>)}
                </div>
              )}
              {runsJob === j.id && (
                <div style={{ marginTop: 8 }}>
                  {runs.length === 0 && <div className="small muted">还没有运行记录。</div>}
                  {runs.map((r) => (
                    <div key={r.id} className="small" style={{ padding: "6px 0", borderTop: "1px dashed var(--line)" }}>
                      <span className={`badge ${r.status === "success" ? "accent" : ""}`}>{r.status === "success" ? "成功" : "失败"}</span>{" "}
                      {fmtTime(r.created_at)} · {r.trigger === "manual" ? "手动" : "定时"} · {(r.duration_ms / 1000).toFixed(1)}s
                      {r.error && <div style={{ color: "var(--danger)" }}>{r.error}</div>}
                      {r.result && <div style={{ whiteSpace: "pre-wrap", marginTop: 4, maxHeight: 120, overflow: "auto" }}>{r.result.slice(0, 400)}</div>}
                    </div>
                  ))}
                </div>
              )}
            </div>
          ))}
          <div className="row" style={{ marginTop: 10, paddingTop: 10, borderTop: "1px dashed var(--line)" }}>
            <label className="small" style={{ display: "flex", alignItems: "center", gap: 6 }}>
              <input type="checkbox" checked={digest} onChange={() => void toggleDigest()} />
              每天 21:00 推送「每日汇总」（把当天提醒和 AI 简报合并成一条，走站内通知与已配置的 Webhook）
            </label>
          </div>
        </div>
        </>)}

        {tab === "watchers" && (<>
        <div className="card">
          <h3>订阅与监控</h3>
          <p className="small muted" style={{ marginTop: 0 }}>填一个 RSS / Atom 订阅地址，或任意网页地址；后台每 90 秒检查一次，有新内容或页面变化就发站内通知（首次只记录基线，不提醒）。</p>
          <div className="row" style={{ marginBottom: 10 }}>
            <input className="input" style={{ flex: 1, minWidth: 220 }} placeholder="https://example.com/rss 或 https://example.com/page" value={wUrl}
              onChange={(e) => setWUrl(e.target.value)} onKeyDown={(e) => e.key === "Enter" && addWatch()} />
            <input className="input" style={{ width: 150 }} placeholder="备注名（可选）" value={wLabel} onChange={(e) => setWLabel(e.target.value)} />
            <input className="input" style={{ width: 160 }} placeholder="只关心包含关键词（可选）" value={wKeyword} onChange={(e) => setWKeyword(e.target.value)} />
          </div>
          <div className="row" style={{ marginBottom: 10 }}>
            <button className={`chip ${wKind === "auto" ? "on" : ""}`} onClick={() => setWKind("auto")}>自动识别</button>
            <button className={`chip ${wKind === "rss" ? "on" : ""}`} onClick={() => setWKind("rss")}>RSS 订阅</button>
            <button className={`chip ${wKind === "page" ? "on" : ""}`} onClick={() => setWKind("page")}>网页变化</button>
            <button className="btn primary small" onClick={addWatch}>添加</button>
            <label className="small" style={{ display: "inline-flex", alignItems: "center", gap: 5, opacity: mailOk ? 1 : .55 }} title={mailOk ? "有变化时同时发一封邮件" : "邮件服务尚未配置"}>
              <input type="checkbox" checked={mailOk && wEmail} disabled={!mailOk} onChange={(e) => setWEmail(e.target.checked)} /> 变化时发邮件
            </label>
          </div>
          {wErr && <div className="small" style={{ color: "var(--danger)", marginBottom: 6 }}>{wErr}</div>}
          {watches.length === 0 && <div className="small muted">还没有监控项。</div>}
          {watches.map((w) => (
            <div className="mem-item" key={w.id}>
              <span className="badge accent">{w.kind === "rss" ? "订阅" : "网页"}</span>
              <span className="txt" style={{ minWidth: 0 }}>
                <b>{w.label}</b>
                <span className="small muted" style={{ display: "block", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{w.url}</span>
                {w.last_seen && <span className="small muted">已查 {w.checks} 次 · {w.last_seen}{w.keyword ? ` · 关键词「${w.keyword}」` : ""}{w.email ? " · 发邮件" : ""}</span>}
              </span>
              <button className="x" onClick={() => delWatch(w.id)} title="取消监控"><IconTrash size={15} /></button>
            </div>
          ))}
        </div>
        </>)}

        {tab === "workflows" && <Workflows />}

        {tab === "notifs" && (() => {
          const unreadN = notifs.filter((n) => !n.read).length
          const visible = notifFilter === "unread" ? notifs.filter((n) => !n.read) : notifs
          const now = new Date()
          const dayKey = (ts: number) => {
            const d = new Date(ts * 1000)
            const sameDay = (a: Date, b: Date) => a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()
            if (sameDay(d, now)) return "今天"
            const y = new Date(now); y.setDate(now.getDate() - 1)
            if (sameDay(d, y)) return "昨天"
            return `${d.getFullYear() === now.getFullYear() ? "" : d.getFullYear() + "年"}${d.getMonth() + 1}月${d.getDate()}日`
          }
          const groups: { label: string; items: Notif[] }[] = []
          for (const n of visible) {
            const label = dayKey(n.created_at)
            const last = groups[groups.length - 1]
            if (last && last.label === label) last.items.push(n)
            else groups.push({ label, items: [n] })
          }
          return (
            <div className="card">
              <div className="notif-head">
                <h3><span style={{ verticalAlign: -2, marginRight: 6 }}><IconBell /></span>通知（{notifs.length}{unreadN > 0 ? ` · ${unreadN} 条未读` : ""}）</h3>
                <div className="row notif-actions">
                  <button type="button" className={`chip ${notifFilter === "all" ? "on" : ""}`} onClick={() => setNotifFilter("all")}>全部</button>
                  <button type="button" className={`chip ${notifFilter === "unread" ? "on" : ""}`} onClick={() => setNotifFilter("unread")}>未读{unreadN > 0 ? ` ${unreadN}` : ""}</button>
                  <button type="button" className="btn ghost small" onClick={() => void markAllNotifsRead()} disabled={unreadN === 0 || notifBusy}>{notifBusy ? "处理中…" : "全部标为已读"}</button>
                </div>
              </div>
              {notifs.length === 0 && <div className="small muted">暂时没有通知。</div>}
              {notifs.length > 0 && visible.length === 0 && <div className="small muted">没有未读通知，都看过了。</div>}
              {groups.map((g) => (
                <div className="notif-group" key={g.label}>
                  <div className="notif-day">{g.label}</div>
                  {g.items.map((n) => (
                    <div className={`mem-item notif-row ${n.read ? "" : "unread"}`} key={n.id}>
                      <span className={`dot ${n.read ? "" : "on"}`} />
                      {n.read ? (
                        <span className="txt">{n.text}</span>
                      ) : (
                        <button type="button" className="txt notif-text-btn" title="点击标为已读" onClick={() => void markNotifRead(n)}>{n.text}</button>
                      )}
                      <span className="small muted" style={{ marginLeft: "auto", whiteSpace: "nowrap" }}>{fmtTime(n.created_at)}</span>
                    </div>
                  ))}
                </div>
              ))}
            </div>
          )
        })()}
      </div>
    </div>
  )
}
