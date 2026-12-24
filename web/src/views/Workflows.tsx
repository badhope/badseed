import { useEffect, useRef, useState } from "react"
import { ArrowDown, ArrowUp, Play, Plus, Trash2 } from "lucide-react"
import { api } from "../api"
import { Markdown } from "../components/Markdown"
import { uiConfirm } from "../components/DialogHost"
import { fmtDateTime } from "../utils"

type StepDef = { id?: string; name: string; prompt: string; approval_before?: boolean; plan_only?: boolean }
type Workflow = { id: number; name: string; description: string; steps: StepDef[]; schedule: string; hour: number; minute: number; next_at: number; enabled: boolean; created_at: number; updated_at: number }
type StepResult = { index: number; id: string; name: string; prompt: string; status: string; result?: string; error?: string; task_id?: string; started_at?: number; finished_at?: number }
type Run = { id: number; workflow_id: number; workflow_name: string; status: string; input: string; current_step: number; waiting_step: number; steps: StepResult[]; session_id: string; error: string; created_at: number; started_at: number; finished_at: number }
type Editor = { id?: number; name: string; description: string; schedule: string; hour: number; minute: number; enabled: boolean; steps: StepDef[] }
type RunReply = { run?: Run }

const STATUS_TEXT: Record<string, string> = { queued: "排队中", running: "执行中", waiting: "等待确认", done: "已完成", error: "失败", cancelled: "已停止", pending: "待执行", approved: "已确认", runningStep: "执行中" }
const STEP_STATUS: Record<string, string> = { pending: "待执行", approved: "已确认", running: "执行中", done: "完成", error: "失败", cancelled: "已停止" }
const SCHEDULE_TEXT: Record<string, string> = { none: "手动运行", daily: "每天", weekday: "工作日", weekly: "每周一" }

function emptyEditor(): Editor {
  return { name: "", description: "", schedule: "none", hour: 9, minute: 0, enabled: true, steps: [{ name: "收集与整理", prompt: "根据启动输入，先整理需要的资料与现状，输出一份清晰的要点清单。" }] }
}

function runActive(r?: Run | null) {
  return !!r && ["queued", "running", "waiting"].includes(r.status)
}

export function Workflows() {
  const [workflows, setWorkflows] = useState<Workflow[]>([])
  const [runs, setRuns] = useState<Run[]>([])
  const [selected, setSelected] = useState<Run | null>(null)
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState("")
  const [msg, setMsg] = useState("")
  const [editor, setEditor] = useState<Editor | null>(null)
  const [saving, setSaving] = useState(false)
  const [editErr, setEditErr] = useState("")
  const [runFor, setRunFor] = useState<number | null>(null)
  const [runInput, setRunInput] = useState("")
  const [starting, setStarting] = useState(false)
  const [acting, setActing] = useState(false)
  const [openResult, setOpenResult] = useState<Record<number, boolean>>({})
  const selectedRef = useRef<Run | null>(null)
  const runSeq = useRef(0)
  const loadTaskSeq = useRef(0)
  const editorRef = useRef<HTMLDivElement | null>(null)
  useEffect(() => { selectedRef.current = selected }, [selected])

  async function load(selectRunId?: number) {
    const seq = ++runSeq.current
    try {
      const d = await api<{ workflows: Workflow[]; runs: Run[] }>("/api/workflows")
      if (seq !== runSeq.current) return
      setWorkflows(d.workflows || [])
      const list = d.runs || []
      setRuns(list)
      const find = selectRunId ? list.find((r) => r.id === selectRunId) : (!selectedRef.current ? list[0] : null)
      if (find) { loadTaskSeq.current++; setSelected(find) }
      else if (selectedRef.current) { loadTaskSeq.current++; setSelected(list.find((r) => r.id === selectedRef.current?.id) || null) }
    } catch (e: any) {
      if (seq === runSeq.current && e?.name !== "AbortError") setErr(e?.message || "读取工作流失败，请稍后重试")
    } finally {
      if (seq === runSeq.current) setLoading(false)
    }
  }

  async function loadRun(id: number) {
    const seq = ++loadTaskSeq.current
    try {
      const d = await api<{ run: Run }>(`/api/workflow-runs/${id}`)
      if (seq !== loadTaskSeq.current) return
      if (d.run) {
        setSelected(d.run)
        setRuns((prev) => prev.map((r) => (r.id === id ? d.run : r)))
      }
    } catch { /* 保留当前内容 */ }
  }

  useEffect(() => {
    setLoading(true); setErr("")
    void load()
    return () => { runSeq.current++ }
  }, [])

  useEffect(() => {
    if (!runActive(selected)) return
    const id = selected!.id
    const t = window.setInterval(() => { if (document.visibilityState !== "hidden") void loadRun(id) }, 2000)
    return () => window.clearInterval(t)
  }, [selected?.id, selected?.status])

  function openEditor(w?: Workflow) {
    setMsg(""); setEditErr("")
    if (w) {
      setEditor({
        id: w.id, name: w.name, description: w.description, schedule: w.schedule || "none", hour: w.hour, minute: w.minute,
        enabled: w.enabled, steps: (w.steps || []).map((s) => ({ ...s })),
      })
    } else setEditor(emptyEditor())
    setTimeout(() => editorRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 30)
  }

  function patchStep(i: number, patch: Partial<StepDef>) {
    if (!editor) return
    setEditor({ ...editor, steps: editor.steps.map((s, idx) => idx === i ? { ...s, ...patch } : s) })
  }

  function moveStep(i: number, dir: -1 | 1) {
    if (!editor) return
    const j = i + dir
    if (j < 0 || j >= editor.steps.length) return
    const next = [...editor.steps]
    ;[next[i], next[j]] = [next[j], next[i]]
    setEditor({ ...editor, steps: next })
  }

  async function save() {
    if (!editor || saving) return
    setEditErr("")
    if (!editor.name.trim()) { setEditErr("请填写工作流名称"); return }
    if (editor.steps.some((s) => !s.prompt.trim())) { setEditErr("每一步都需要填写任务说明"); return }
    setSaving(true)
    try {
      const body = JSON.stringify({ name: editor.name.trim(), description: editor.description.trim(), steps: editor.steps, schedule: editor.schedule, hour: editor.hour, minute: editor.minute, enabled: editor.enabled })
      if (editor.id) {
        await api(`/api/workflows/${editor.id}`, { method: "PUT", body })
        setMsg("已保存工作流")
      } else {
        await api("/api/workflows", { method: "POST", body })
        setMsg("已创建工作流")
      }
      setEditor(null)
      await load()
    } catch (e: any) {
      setEditErr(e?.message || "保存失败，请稍后重试")
    } finally { setSaving(false) }
  }

  async function remove(w: Workflow) {
    if (!(await uiConfirm({ title: `删除工作流「${w.name}」？`, description: "工作流和它的历史运行记录都会删除，已经写入工作区的文件不受影响。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/workflows/${w.id}`, { method: "DELETE" })
      if (editor?.id === w.id) setEditor(null)
      if (selected?.workflow_id === w.id) setSelected(null)
      setMsg("已删除工作流")
      await load()
    } catch (e: any) { setErr(e?.message || "删除失败") }
  }

  async function toggle(w: Workflow) {
    try {
      await api(`/api/workflows/${w.id}`, {
        method: "PUT",
        body: JSON.stringify({ name: w.name, description: w.description, steps: w.steps, schedule: w.schedule, hour: w.hour, minute: w.minute, enabled: !w.enabled }),
      })
      await load()
    } catch (e: any) { setErr(e?.message || "切换失败") }
  }

  async function startRun(w: Workflow) {
    if (starting) return
    setStarting(true); setErr("")
    try {
      const d = await api<RunReply>(`/api/workflows/${w.id}/run`, { method: "POST", body: JSON.stringify({ input: runInput.trim() }) })
      setRunFor(null); setRunInput(""); setMsg(`已启动「${w.name}」`)
      if (d.run) { setSelected(d.run); selectedRef.current = d.run }
      await load(d.run?.id)
    } catch (e: any) {
      setErr(e?.message || "启动失败")
    } finally { setStarting(false) }
  }

  async function approve(run: Run) {
    if (acting) return
    setActing(true); setErr("")
    try {
      const d = await api<RunReply>(`/api/workflow-runs/${run.id}/approve`, { method: "POST", body: "{}" })
      if (d.run) { setSelected(d.run); selectedRef.current = d.run }
      await load(run.id)
    } catch (e: any) { setErr(e?.message || "确认失败") } finally { setActing(false) }
  }

  async function cancelRun(run: Run) {
    if (acting) return
    if (!(await uiConfirm({ title: "停止这次工作流运行？", description: "正在执行的步骤会被中断，已完成的步骤结果会保留。", confirmText: "停止", danger: true }))) return
    setActing(true)
    try {
      const d = await api<RunReply>(`/api/workflow-runs/${run.id}/cancel`, { method: "POST", body: "{}" })
      if (d.run) { setSelected(d.run); selectedRef.current = d.run }
      await load(run.id)
    } catch (e: any) { setErr(e?.message || "停止失败") } finally { setActing(false) }
  }

  return (
    <div className="wf-wrap">
      {msg && <div className="spec-notice" role="status">{msg}</div>}
      {err && <div className="spec-error spec-error-row" role="alert"><span>{err}</span><button type="button" className="btn small" onClick={() => { setErr(""); void load() }}>重试</button></div>}

      <div className="wf-top card">
        <div>
          <h3>轻量工作流</h3>
          <p className="small muted">把几段智能体任务串起来顺序执行：上一步结果自动交给下一步，关键步骤可停下来等你确认，也可以按天/工作日/每周定时启动。每一步都是一个完整的工作区任务，出现在任务中心里。</p>
        </div>
        <button type="button" className="btn primary small" onClick={() => openEditor()}><Plus size={15} /> 新建工作流</button>
      </div>

      {editor && (
        <section className="card wf-editor" ref={editorRef} aria-label={editor.id ? "编辑工作流" : "新建工作流"}>
          <div className="market-editor-head">
            <div><h3>{editor.id ? `编辑工作流「${editor.name || ""}」` : "新建工作流"}</h3><p className="small muted">步骤里的 <code>{"{{input}}"}</code> 会替换成启动输入，<code>{"{{steps.step-1.output}}"}</code> 会替换成前面步骤的结果。</p></div>
            <button type="button" className="x" onClick={() => setEditor(null)} aria-label="关闭编辑器">✕</button>
          </div>
          {editErr && <div className="spec-error" role="alert">{editErr}</div>}
          <div className="market-form-grid">
            <label className="market-field"><span>名称 <b>*</b></span><input className="input" maxLength={60} value={editor.name} placeholder="例如：周报生产线" onChange={(e) => setEditor({ ...editor, name: e.target.value })} /></label>
            <label className="market-field"><span>目标说明</span><input className="input" maxLength={500} value={editor.description} placeholder="这套流程最终要产出什么" onChange={(e) => setEditor({ ...editor, description: e.target.value })} /></label>
            <label className="market-field"><span>定时方式</span>
              <select className="input" value={editor.schedule} onChange={(e) => setEditor({ ...editor, schedule: e.target.value })}>
                <option value="none">手动运行</option><option value="daily">每天</option><option value="weekday">工作日</option><option value="weekly">每周一</option>
              </select>
            </label>
            {editor.schedule !== "none" && (
              <label className="market-field"><span>触发时间（北京时间）</span>
                <input className="input" type="time" value={`${String(editor.hour).padStart(2, "0")}:${String(editor.minute).padStart(2, "0")}`} onChange={(e) => { const [h, m] = e.target.value.split(":").map(Number); setEditor({ ...editor, hour: isNaN(h) ? 9 : h, minute: isNaN(m) ? 0 : m }) }} />
              </label>
            )}
          </div>
          <div className="wf-steps-edit">
            {editor.steps.map((st, i) => (
              <div className="wf-step-edit" key={i}>
                <div className="wf-step-head">
                  <span className="wf-step-no">{i + 1}</span>
                  <input className="input" maxLength={40} value={st.name} placeholder={`步骤 ${i + 1} 名称`} onChange={(e) => patchStep(i, { name: e.target.value })} aria-label={`第 ${i + 1} 步名称`} />
                  <button type="button" className="btn small ghost" disabled={i === 0} onClick={() => moveStep(i, -1)} title="上移步骤" aria-label="上移步骤"><ArrowUp size={15} /></button>
                  <button type="button" className="btn small ghost" disabled={i === editor.steps.length - 1} onClick={() => moveStep(i, 1)} title="下移步骤" aria-label="下移步骤"><ArrowDown size={15} /></button>
                  <button type="button" className="btn small ghost" disabled={editor.steps.length <= 1} onClick={() => setEditor({ ...editor, steps: editor.steps.filter((_, idx) => idx !== i) })} title="删除步骤" aria-label="删除步骤"><Trash2 size={15} /></button>
                </div>
                <textarea className="input" rows={4} value={st.prompt} maxLength={8000} placeholder="这一步要做什么；需要的话引用 {{input}} 或前面步骤的结果" onChange={(e) => patchStep(i, { prompt: e.target.value })} aria-label={`第 ${i + 1} 步任务说明`} />
                <div className="wf-step-opts">
                  <label><input type="checkbox" checked={!!st.approval_before} onChange={(e) => patchStep(i, { approval_before: e.target.checked })} /> 执行前需要我确认</label>
                  <label><input type="checkbox" checked={!!st.plan_only} onChange={(e) => patchStep(i, { plan_only: e.target.checked })} /> 只读规划（不改文件）</label>
                </div>
              </div>
            ))}
            {editor.steps.length < 12 && (
              <button type="button" className="btn small" onClick={() => setEditor({ ...editor, steps: [...editor.steps, { name: "", prompt: "" }] })}><Plus size={14} /> 加一步</button>
            )}
          </div>
          <div className="market-editor-actions">
            <button type="button" className="btn primary" disabled={saving} onClick={() => void save()}>{saving ? "保存中…" : "保存工作流"}</button>
            <button type="button" className="btn" onClick={() => setEditor(null)}>取消</button>
          </div>
        </section>
      )}

      {loading ? (
        <div className="spec-loading"><span className="spinner" aria-hidden="true" /> 正在打开工作流…</div>
      ) : (
        <div className="wf-grid">
          <div className="wf-list-col">
            <div className="spec-section-title"><span>我的工作流</span><small>{workflows.length} 个</small></div>
            {workflows.length === 0 ? (
              <div className="market-empty card">
                <div><b>还没有工作流</b><p className="small muted">比如：先整理资料 → 等你确认 → 写最终稿。建好后点运行，每一步进度和结果都会留在这里。</p></div>
                <button type="button" className="btn primary small" onClick={() => openEditor()}><Plus size={15} /> 新建工作流</button>
              </div>
            ) : workflows.map((w) => (
              <article className="card wf-card" key={w.id}>
                <div className="wf-card-head">
                  <div>
                    <h4>{w.name}</h4>
                    {w.description && <p className="small muted">{w.description}</p>}
                  </div>
                  <span className={`badge ${w.enabled && w.schedule !== "none" ? "accent" : ""}`}>
                    {w.schedule === "none" ? SCHEDULE_TEXT.none : `${w.enabled ? "" : "已暂停 · "}${SCHEDULE_TEXT[w.schedule] || w.schedule} ${String(w.hour).padStart(2, "0")}:${String(w.minute).padStart(2, "0")}`}
                  </span>
                </div>
                <div className="wf-card-steps">
                  {(w.steps || []).map((s, i) => <span key={i}>{i > 0 && <i>→</i>}{s.approval_before ? "⏸ " : ""}{s.name || `步骤 ${i + 1}`}</span>)}
                </div>
                <div className="wf-card-actions">
                  <button type="button" className="btn primary small" onClick={() => { setRunFor(runFor === w.id ? null : w.id); setRunInput("") }}><Play size={14} /> 运行</button>
                  <button type="button" className="btn small" onClick={() => openEditor(w)}>编辑</button>
                  {w.schedule !== "none" && <button type="button" className="btn small" onClick={() => void toggle(w)}>{w.enabled ? "暂停定时" : "恢复定时"}</button>}
                  <button type="button" className="btn small" onClick={() => void remove(w)}><Trash2 size={14} /> 删除</button>
                </div>
                {runFor === w.id && (
                  <div className="wf-run-box">
                    <label className="small"><b>启动输入</b><span className="muted">（可留空，对应步骤里的 {"{{input}}"}）</span></label>
                    <textarea className="input" rows={2} maxLength={4000} value={runInput} placeholder="这次要处理什么？例如：整理 12 月第 3 周的工作记录" onChange={(e) => setRunInput(e.target.value)} autoFocus />
                    <div className="wf-run-box-actions">
                      <button type="button" className="btn primary small" disabled={starting} onClick={() => void startRun(w)}>{starting ? "启动中…" : "开始运行"}</button>
                      <button type="button" className="btn small" onClick={() => setRunFor(null)}>取消</button>
                    </div>
                  </div>
                )}
              </article>
            ))}
          </div>

          <div className="wf-detail-col">
            <div className="spec-section-title"><span>运行详情</span><small>{selected ? fmtDateTime(selected.created_at) : "选择一次运行查看"}</small></div>
            {!selected ? (
              <div className="card sr-empty"><b>还没有运行记录</b><p className="small muted">启动一个工作流后，这里会按步骤显示状态、结果和需要你确认的地方。</p></div>
            ) : (
              <section className="card wf-detail" aria-label="工作流运行详情">
                <div className="wf-detail-head">
                  <span className={`agent-status ${selected.status}`}>{STATUS_TEXT[selected.status] || selected.status}</span>
                  <b>{selected.workflow_name || "工作流"}</b>
                  {runActive(selected) && <span className="small muted sr-poll">自动刷新中…</span>}
                </div>
                {selected.input && <div className="small muted wf-input-note">启动输入：{selected.input}</div>}
                {selected.error && <div className="agent-error">{selected.error}</div>}
                {selected.status === "waiting" && (
                  <div className="wf-approval">
                    <span>第 {(selected.waiting_step >= 0 ? selected.waiting_step : selected.current_step) + 1} 步等你确认后才会执行。</span>
                    <button type="button" className="btn primary small" disabled={acting} onClick={() => void approve(selected)}>{acting ? "确认中…" : "确认并继续"}</button>
                  </div>
                )}
                {runActive(selected) && <div className="wf-detail-ops"><button type="button" className="btn small" disabled={acting} onClick={() => void cancelRun(selected)}>停止运行</button></div>}
                <div className="wf-timeline">
                  {(selected.steps || []).map((st) => {
                    const open = openResult[st.index] ?? (st.status === "done" || st.status === "error" || st.status === "running")
                    return (
                      <div className={`wf-step-result status-${st.status}`} key={st.index}>
                        <button type="button" className="wf-step-result-head" onClick={() => setOpenResult({ ...openResult, [st.index]: !open })}>
                          <span className="wf-step-no">{st.index + 1}</span>
                          <b>{st.name}</b>
                          <span className={`wf-step-state ${st.status}`}>{STEP_STATUS[st.status] || st.status}</span>
                          <span className="wf-step-toggle">{open ? "收起" : "展开"}</span>
                        </button>
                        {open && (
                          <div className="wf-step-result-body">
                            {st.status === "pending" || st.status === "approved" ? <div className="small muted">还没有执行。</div> : null}
                            {st.status === "running" && <div className="small muted">智能体正在执行这一步，完成后结果会自动传给下一步…</div>}
                            {st.status === "error" && <div className="agent-error">{st.error || "这一步失败了"}</div>}
                            {st.result && <div className="sr-markdown"><Markdown text={st.result} /></div>}
                          </div>
                        )}
                      </div>
                    )
                  })}
                </div>
              </section>
            )}

            <div className="spec-section-title"><span>最近运行</span><small>{runs.length} 条</small></div>
            <div className="wf-run-list">
              {runs.length === 0 && <div className="spec-empty">还没有运行记录。</div>}
              {runs.map((r) => (
                <button type="button" key={r.id} className={`wf-run-item ${selected?.id === r.id ? "on" : ""}`} onClick={() => void loadRun(r.id)}>
                  <span className={`agent-status ${r.status}`}>{STATUS_TEXT[r.status] || r.status}</span>
                  <span className="wf-run-name">{r.workflow_name || "工作流"}</span>
                  <span className="small muted">{fmtDateTime(r.created_at)}</span>
                </button>
              ))}
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
