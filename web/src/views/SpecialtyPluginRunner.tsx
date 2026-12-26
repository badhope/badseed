import { useEffect, useRef, useState } from "react"
import { api } from "../api"
import { Markdown } from "../components/Markdown"
import { fmtDateTime } from "../utils"

type RunEvent = { id: number; name: string; summary: string; status: string; output?: string }
type RunTask = {
  id: string
  prompt: string
  status: "queued" | "running" | "waiting" | "done" | "error" | "cancelled" | string
  result?: string
  error?: string
  model_name?: string
  rounds?: number
  created_at: number
  updated_at: number
  events?: RunEvent[]
}
type PluginDetail = {
  name: string
  title: string
  tagline: string
  prompt: string
  steps?: string[]
  version?: string
  mcp_count?: number
  input_label?: string
  input_placeholder?: string
  input_hint?: string
  skills?: { name: string; description: string; rel_path?: string }[]
}
type MarketItem = { id: string; custom?: boolean; tagline?: string; accent?: string; prompt?: string }
const TOOL_TEXT: Record<string, string> = {
  ls: "浏览目录", read: "读取文件", grep: "搜索", glob: "查找文件", bash: "运行命令", diagnose: "项目诊断",
  lsp: "LSP 查询", websearch: "联网搜索", webfetch: "抓取网页", write: "写入文件", edit: "编辑文件", apply_patch: "应用补丁",
  todowrite: "更新待办", task: "子智能体", skill: "加载技能", git_read: "Git 查询", terminal: "后台终端", mcp: "调用 MCP",
}
const STATUS_TEXT: Record<string, string> = { queued: "排队中", running: "执行中", waiting: "等待确认", done: "已完成", error: "失败", cancelled: "已停止" }

export function SpecialtyPluginRunner({ name, onBack }: { name: string; onBack: () => void }) {
  const [plugin, setPlugin] = useState<PluginDetail | null>(null)
  const [meta, setMeta] = useState<MarketItem | null>(null)
  const [input, setInput] = useState("")
  const [focus, setFocus] = useState("")
  const [skill, setSkill] = useState("")
  const [runs, setRuns] = useState<RunTask[]>([])
  const [selected, setSelected] = useState<RunTask | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState("")
  const [reloadTick, setReloadTick] = useState(0)
  const selectedRef = useRef<RunTask | null>(null)
  const runSeq = useRef(0)
  const taskSeq = useRef(0)
  const pollRef = useRef<number | null>(null)
  useEffect(() => { selectedRef.current = selected }, [selected])

  async function loadRuns(selectId?: string) {
    const seq = ++runSeq.current
    try {
      const d = await api<{ runs: RunTask[] }>(`/api/specialty-market/plugins/${encodeURIComponent(name)}/runs`)
      if (seq !== runSeq.current) return
      const list = d.runs || []
      setRuns(list)
      const found = selectId ? list.find((r) => r.id === selectId) : (!selectedRef.current ? list[0] : null)
      if (found) await loadTask(found.id)
    } catch (e: any) {
      if (seq === runSeq.current && e?.name !== "AbortError") setErr(e?.message || "读取运行记录失败")
    }
  }

  async function loadTask(id: string) {
    const seq = ++taskSeq.current
    try {
      const d = await api<{ task: RunTask }>(`/api/agent/tasks/${encodeURIComponent(id)}`)
      if (seq !== taskSeq.current) return
      if (d.task) {
        setSelected(d.task)
        setRuns((prev) => prev.map((r) => (r.id === d.task.id ? { ...r, ...d.task } : r)))
      }
    } catch (e: any) {
      if (seq === taskSeq.current && e?.name !== "AbortError") setErr(e?.message || "读取任务失败")
    }
  }

  useEffect(() => {
    const ctrl = new AbortController()
    const runSeqRef = runSeq
    const taskSeqRef = taskSeq
    runSeqRef.current++; taskSeqRef.current++
    setLoading(true); setErr(""); setPlugin(null); setRuns([]); setSelected(null); selectedRef.current = null
    ;(async () => {
      try {
        const [detail, market] = await Promise.all([
          api<{ plugin: PluginDetail }>(`/api/specialty-market/plugins/${encodeURIComponent(name)}`, { signal: ctrl.signal }),
          api<{ specialties: MarketItem[] }>("/api/specialty-market", { signal: ctrl.signal }).catch(() => ({ specialties: [] })),
        ])
        if (ctrl.signal.aborted) return
        setPlugin(detail.plugin)
        setMeta((market.specialties || []).find((x) => x.id === name) || null)
        setSkill(detail.plugin.skills?.[0]?.name || "")
      } catch (e: any) {
        if (!ctrl.signal.aborted && e?.name !== "AbortError") setErr(e?.message || "读取专项失败")
      } finally {
        if (!ctrl.signal.aborted) { setLoading(false); void loadRuns() }
      }
    })()
    return () => {
      ctrl.abort(); runSeqRef.current++; taskSeqRef.current++
      if (pollRef.current) { window.clearInterval(pollRef.current); pollRef.current = null }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 插件名或重载标记变化时重新读取插件详情与运行记录
  }, [name, reloadTick])

  const selectedId = selected?.id
  const selectedStatus = selected?.status
  useEffect(() => {
    if (pollRef.current) { window.clearInterval(pollRef.current); pollRef.current = null }
    if (!selectedId || !selectedStatus) return
    if (!["queued", "running", "waiting"].includes(selectedStatus)) return
    pollRef.current = window.setInterval(() => { if (document.visibilityState !== "hidden") void loadTask(selectedId) }, 2000)
    return () => { if (pollRef.current) { window.clearInterval(pollRef.current); pollRef.current = null } }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 只随选中任务的 id 与状态启停轮询；loadTask 只读取最新状态
  }, [selectedId, selectedStatus])

  async function submit() {
    if (busy) return
    setErr(""); setBusy(true)
    try {
      const d = await api<{ task: RunTask }>(`/api/specialty-market/plugins/${encodeURIComponent(name)}/run`, {
        method: "POST", body: JSON.stringify({ input: input.trim(), focus: focus.trim(), skill }),
      })
      if (d.task) {
        setSelected(d.task); selectedRef.current = d.task
        setRuns((prev) => [d.task, ...prev])
      }
      await loadRuns(d.task?.id)
    } catch (e: any) {
      setErr(e?.message || "启动专项失败")
    } finally { setBusy(false) }
  }

  const active = !!selected && ["queued", "running", "waiting"].includes(selected.status)
  const title = plugin?.title || name

  return (
    <div className="page spec-page sr-page">
      <div className="page-col spec-col">
        <header className="sr-head">
          <button type="button" className="btn ghost small sr-back" onClick={onBack}>← 专项市场</button>
          <div className="sr-head-main">
            <div className="spec-eyebrow">专项 · Agent Plugins 1.0</div>
            <h2>{title}</h2>
            <p className="lead">{plugin?.tagline || meta?.tagline || "按插件包的 SKILL.md 执行这一类任务。"}</p>
            {plugin && (
              <div className="sr-plugin-meta small muted">
                包名 {plugin.name} · 版本 {plugin.version || "1.0.0"} · {plugin.mcp_count ? `${plugin.mcp_count} 个 MCP 服务` : "纯 Agent Skills"} · 可导出为 .zip 标准包
              </div>
            )}
          </div>
        </header>

        {err && (
          <div className="spec-error spec-error-row" role="alert">
            <span>{err}</span>
            <button type="button" className="btn small" onClick={() => { setErr(""); setReloadTick((n) => n + 1) }}>重试</button>
          </div>
        )}

        {loading ? (
          <div className="spec-loading"><span className="spinner" aria-hidden="true" /> 正在读取插件包…</div>
        ) : plugin ? (
          <>
            <div className="sr-grid">
              <section className="card sr-form" aria-label="专项输入">
                {plugin.steps && plugin.steps.length > 0 && (
                  <>
                    <div className="sr-section-title"><b>工作流程</b><span className="small muted">由插件包内置</span></div>
                    <ol className="spec-flow sr-plugin-steps">
                      {plugin.steps.map((st, i) => <li key={st}><span>{i + 1}</span>{st}</li>)}
                    </ol>
                  </>
                )}
                {plugin.skills && plugin.skills.length > 1 && (
                  <>
                    <div className="sr-section-title"><b>选择技能</b></div>
                    <select className="input" value={skill} onChange={(e) => setSkill(e.target.value)} aria-label="选择技能">
                      {plugin.skills.map((s) => <option key={s.name} value={s.name}>{s.name} · {s.description}</option>)}
                    </select>
                  </>
                )}
                <div className="sr-section-title"><b>{plugin.input_label || "任务输入"}</b><span className="small muted">{plugin.input_hint || "可留空，按默认流程执行"}</span></div>
                <textarea className="input sr-topic" rows={5} aria-label={plugin.input_label || "任务输入"} value={input} maxLength={4000} onChange={(e) => setInput(e.target.value)} placeholder={plugin.input_placeholder || "写下这次要处理的内容、材料位置或目标…"} />
                <div className="sr-section-title"><b>补充关注</b><span className="small muted">选填</span></div>
                <textarea className="input sr-focus" rows={3} aria-label="补充关注" value={focus} maxLength={1000} onChange={(e) => setFocus(e.target.value)} placeholder="例如：语气更正式一点；重点看第二和第三部分；输出到工作区 reports/ 目录" />
                <div className="sr-submit-row">
                  <button type="button" className="btn primary" disabled={busy} onClick={() => void submit()}>
                    {busy ? "正在创建…" : `运行${title}`}
                  </button>
                  <span className="small muted">智能体在独立会话里执行，任务可在「任务中心」继续查看</span>
                </div>
              </section>

              <section className="card sr-detail" aria-label="当前任务">
                {!selected ? (
                  <div className="sr-empty">
                    <b>还没有运行记录</b>
                    <p className="small muted">填写输入后点击运行；执行过程会显示在这里，结果也会保存到工作区。</p>
                  </div>
                ) : (
                  <>
                    <div className="sr-detail-head">
                      <span className={`agent-status ${selected.status}`}>{STATUS_TEXT[selected.status] || selected.status}</span>
                      <span className="small muted">{selected.model_name || "自动选模型"}{selected.rounds ? ` · ${selected.rounds} 轮` : ""} · {fmtDateTime(selected.created_at)}</span>
                      {active && <span className="small muted sr-poll">自动刷新中…</span>}
                    </div>
                    <div className="sr-prompt small muted">{selected.prompt.split("\n").slice(0, 3).join(" · ").slice(0, 240)}</div>
                    {(selected.events || []).length > 0 && (
                      <div className="sr-events">
                        {(selected.events || []).map((ev) => (
                          <div className="sr-event" key={ev.id}>
                            <span className="sr-event-dot" />
                            <span className="sr-event-name">{TOOL_TEXT[ev.name] || ev.name}</span>
                            <span className="sr-event-sum">{ev.summary}</span>
                            <span className="sr-event-state">{ev.status === "error" ? "有问题" : ev.status === "running" ? "执行中…" : "完成"}</span>
                          </div>
                        ))}
                      </div>
                    )}
                    {active && <div className="agent-thinking"><span className="thinking-orb" aria-hidden="true" />智能体正在按 SKILL.md 执行，长任务会在后台继续…</div>}
                    {selected.status === "done" && selected.result && (
                      <div className="sr-result">
                        <div className="sr-result-head"><b>结果</b><span className="badge">已完成</span></div>
                        <div className="sr-markdown"><Markdown text={selected.result} /></div>
                      </div>
                    )}
                    {selected.status === "error" && <div className="agent-error">任务失败：{selected.error || "未知错误"}</div>}
                    {selected.status === "cancelled" && <div className="agent-cancelled">任务已停止。</div>}
                  </>
                )}
              </section>
            </div>

            <section aria-label="历史记录" className="sr-history">
              <div className="spec-section-title"><span>历史记录</span><small>{runs.length} 次</small></div>
              {runs.length === 0 && <div className="spec-empty">还没有记录，发起第一次「{title}」试试。</div>}
              <div className="sr-runs">
                {runs.map((r) => (
                  <button type="button" key={r.id} className={`sr-run ${selected?.id === r.id ? "on" : ""}`} onClick={() => void loadTask(r.id)}>
                    <span className={`agent-status ${r.status}`}>{STATUS_TEXT[r.status] || r.status}</span>
                    <span className="sr-run-title">{r.prompt.split("\n").find((l) => l.trim())?.slice(0, 70) || title}</span>
                    <span className="small muted">{fmtDateTime(r.created_at)}</span>
                  </button>
                ))}
              </div>
            </section>
          </>
        ) : null}
      </div>
    </div>
  )
}
