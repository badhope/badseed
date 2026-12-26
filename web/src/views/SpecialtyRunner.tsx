import { useEffect, useRef, useState } from "react"
import { api } from "../api"
import { Markdown } from "../components/Markdown"
import { fmtDateTime } from "../utils"

type RunEvent = { id: number; name: string; summary: string; status: string; output?: string; input?: string }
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

type Kind = "project-checkup" | "material-research"

const CHECKUP_CATS = [
  { id: "deps", label: "依赖健康", desc: "依赖是否过旧、有已知风险、是否存在明显冗余" },
  { id: "tests", label: "测试与构建", desc: "测试能否运行、关键路径是否覆盖、构建脚本是否可用" },
  { id: "build", label: "启动与脚本", desc: "启动方式、环境变量、脚本是否完整清晰" },
  { id: "config", label: "配置与密钥", desc: "配置管理、密钥是否误提交、默认值是否安全" },
  { id: "quality", label: "代码风险", desc: "结构、明显 bug、可维护性与工程隐患" },
]

const DEPTHS = [
  { id: "quick", label: "快速", hint: "3–5 个可靠来源，先给概览" },
  { id: "standard", label: "标准", hint: "多源交叉核验，默认推荐" },
  { id: "deep", label: "深入", hint: "覆盖正反观点与最新进展" },
]

const statusText = (status: string, isCheckup: boolean): string => ({
  queued: "排队中", running: isCheckup ? "体检中" : "调研中", waiting: "等待确认", done: "已完成", error: "失败", cancelled: "已停止",
}[status] || status)

const TOOL_TEXT: Record<string, string> = {
  ls: "浏览目录", read: "读取文件", grep: "搜索", glob: "查找文件", bash: "运行命令", diagnose: "项目诊断",
  lsp: "LSP 查询", repomap: "代码地图", websearch: "联网搜索", webfetch: "抓取网页", write: "写入报告",
  edit: "编辑文件", apply_patch: "应用补丁", todowrite: "更新待办", task: "子智能体", skill: "加载技能",
  git_read: "Git 查询", terminal: "后台终端", format: "格式化", hook: "工作区钩子", context: "上下文压缩",
}

export function SpecialtyRunner({ kind, onBack }: { kind: Kind; onBack: () => void }) {
  const isCheckup = kind === "project-checkup"
  const [cats, setCats] = useState<string[]>(CHECKUP_CATS.map((c) => c.id))
  const [focus, setFocus] = useState("")
  const [topic, setTopic] = useState("")
  const [depth, setDepth] = useState("standard")
  const [runs, setRuns] = useState<RunTask[]>([])
  const [selected, setSelected] = useState<RunTask | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState("")
  const [reloadTick, setReloadTick] = useState(0)
  const pollRef = useRef<number | null>(null)
  const selectedRef = useRef<RunTask | null>(null)
  const runSeqRef = useRef(0)
  const taskSeqRef = useRef(0)
  const runCtrlRef = useRef<AbortController | null>(null)
  const taskCtrlRef = useRef<AbortController | null>(null)
  useEffect(() => { selectedRef.current = selected }, [selected])

  async function loadRuns(selectId?: string) {
    const seq = ++runSeqRef.current
    runCtrlRef.current?.abort()
    const ctrl = new AbortController()
    runCtrlRef.current = ctrl
    try {
      const d = await api<{ runs: RunTask[] }>(`/api/specialties/${kind}/runs`, { signal: ctrl.signal })
      if (seq !== runSeqRef.current || ctrl.signal.aborted) return
      const list = d.runs || []
      setRuns(list)
      const found = selectId ? list.find((r) => r.id === selectId) : list[0]
      if (found && (selectId || !selectedRef.current)) await loadTask(found.id)
    } catch (e: any) {
      if (seq !== runSeqRef.current || e?.name === "AbortError") return
      setErr(e?.message || "读取记录失败，请稍后重试")
    } finally {
      if (seq === runSeqRef.current && !ctrl.signal.aborted) setLoading(false)
    }
  }

  async function loadTask(id: string) {
    const seq = ++taskSeqRef.current
    taskCtrlRef.current?.abort()
    const ctrl = new AbortController()
    taskCtrlRef.current = ctrl
    try {
      const d = await api<{ task: RunTask }>(`/api/agent/tasks/${id}`, { signal: ctrl.signal })
      if (seq !== taskSeqRef.current || ctrl.signal.aborted) return
      if (d.task) {
        setSelected(d.task)
        setRuns((prev) => prev.map((r) => (r.id === d.task.id ? { ...r, ...d.task } : r)))
      }
    } catch (e: any) {
      if (seq !== taskSeqRef.current || e?.name === "AbortError") return
      setErr(e?.message || "读取任务失败，请稍后重试")
    }
  }

  useEffect(() => {
    runSeqRef.current++
    taskSeqRef.current++
    setRuns([])
    setSelected(null)
    selectedRef.current = null
    setLoading(true)
    setErr("")
    void loadRuns()
    const runSeqRefLocal = runSeqRef
    const taskSeqRefLocal = taskSeqRef
    const runCtrlRefLocal = runCtrlRef
    const taskCtrlRefLocal = taskCtrlRef
    return () => {
      runSeqRefLocal.current++
      taskSeqRefLocal.current++
      runCtrlRefLocal.current?.abort()
      taskCtrlRefLocal.current?.abort()
      if (pollRef.current) window.clearInterval(pollRef.current)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 专项类型或重载标记变化时重新初始化列表与任务状态
  }, [kind, reloadTick])

  const selectedId = selected?.id
  const selectedStatus = selected?.status
  useEffect(() => {
    if (pollRef.current) { window.clearInterval(pollRef.current); pollRef.current = null }
    if (!selectedId || !selectedStatus) return
    const active = selectedStatus === "queued" || selectedStatus === "running" || selectedStatus === "waiting"
    if (!active) return
    pollRef.current = window.setInterval(() => { if (document.visibilityState !== "hidden") void loadTask(selectedId) }, 2000)
    return () => { if (pollRef.current) { window.clearInterval(pollRef.current); pollRef.current = null } }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 只随选中任务的 id 与状态启停轮询；loadTask 只读取最新状态
  }, [selectedId, selectedStatus])

  function toggleCat(id: string) {
    setCats((prev) => prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id])
  }

  async function submit() {
    setErr("")
    if (isCheckup && cats.length === 0) { setErr("至少选择一个检查项"); return }
    if (!isCheckup && !topic.trim()) { setErr("请填写要调研的主题"); return }
    setBusy(true)
    setErr("")
    try {
      const body = isCheckup ? { categories: cats, focus: focus.trim() } : { topic: topic.trim(), depth, focus: focus.trim() }
      const d = await api<{ task: RunTask }>(`/api/specialties/${kind}/runs`, { method: "POST", body: JSON.stringify(body) })
      if (d.task) {
        setSelected(d.task)
        setRuns((prev) => [d.task, ...prev])
        if (!isCheckup) setTopic("")
      }
      await loadRuns(d.task?.id)
    } catch (e: any) {
      setErr(e?.message || "启动失败")
    } finally {
      setBusy(false)
    }
  }

  const active = selected && ["queued", "running", "waiting"].includes(selected.status)
  const reportName = isCheckup ? "checkup-report.md" : "research-report.md"

  return (
    <div className="page spec-page sr-page">
      <div className="page-col spec-col">
        <header className="sr-head">
          <button type="button" className="btn ghost small sr-back" onClick={onBack}>← 专项</button>
          <div className="sr-head-main">
            <div className="spec-eyebrow">{isCheckup ? "专项 · 项目体检" : "专项 · 资料调研"}</div>
            <h2>{isCheckup ? "项目体检" : "资料调研"}</h2>
            <p className="lead">{isCheckup
              ? "选择要检查的方面，工作区智能体会读取代码、跑诊断和测试，输出带证据与优先级的体检报告。"
              : "写下一个主题，智能体会拆分问题、多源检索与核验，输出带来源链接的调研备忘。"}</p>
          </div>
        </header>

        {err && (
          <div className="spec-error spec-error-row" role="alert">
            <span>{err}</span>
            <button type="button" className="btn small" onClick={() => {
              if (!selected) { setErr(""); setReloadTick((n) => n + 1) } else { setErr(""); void loadTask(selected.id) }
            }}>重试</button>
          </div>
        )}

        <div className="sr-grid">
          <section className="card sr-form" aria-label={isCheckup ? "体检设置" : "调研设置"}>
            {isCheckup ? (
              <>
                <div className="sr-section-title"><b>检查项</b><span className="small muted">默认全选，可只查关心的方面</span></div>
                <div className="sr-cats">
                  {CHECKUP_CATS.map((c) => (
                    <label key={c.id} className={`sr-cat ${cats.includes(c.id) ? "on" : ""}`}>
                      <input type="checkbox" checked={cats.includes(c.id)} onChange={() => toggleCat(c.id)} />
                      <span><b>{c.label}</b><small>{c.desc}</small></span>
                    </label>
                  ))}
                </div>
              </>
            ) : (
              <>
                <div className="sr-section-title"><b>调研主题</b><span className="small muted">必填</span></div>
                <input className="input sr-topic" aria-label="调研主题" value={topic} onChange={(e) => setTopic(e.target.value)} maxLength={240} placeholder="例如：2026 年 AI 编程助手市场格局与主要玩家差异" />
                <div className="sr-section-title"><b>调研深度</b></div>
                <div className="sr-depth-row">
                  {DEPTHS.map((d) => (
                    <button type="button" key={d.id} className={`sr-depth ${depth === d.id ? "on" : ""}`} onClick={() => setDepth(d.id)} title={d.hint}>
                      <b>{d.label}</b><small>{d.hint}</small>
                    </button>
                  ))}
                </div>
              </>
            )}
            <div className="sr-section-title"><b>补充关注</b><span className="small muted">选填</span></div>
            <textarea className="input sr-focus" aria-label="补充关注" rows={3} value={focus} onChange={(e) => setFocus(e.target.value)} maxLength={1000}
              placeholder={isCheckup ? "例如：重点看鉴权、数据库迁移和部署脚本；我准备下周上线" : "例如：重点看国内可用的产品、定价和开源替代"} />
            <div className="sr-submit-row">
              <button type="button" className="btn primary" disabled={busy || !!active} onClick={() => void submit()}>
                {busy ? "正在创建…" : active ? (isCheckup ? "正在体检，请稍候…" : "正在调研，请稍候…") : isCheckup ? "开始项目体检" : "开始资料调研"}
              </button>
              <span className="small muted">{isCheckup ? "只读分析，不改业务代码，只在工作区生成报告" : "会联网检索并核验来源，结果写入工作区报告"}</span>
            </div>
          </section>

          <section className="card sr-detail" aria-label="当前任务">
            {!selected ? (
              <div className="sr-empty">
                <b>{isCheckup ? "还没有选择体检" : "还没有选择调研"}</b>
                <p className="small muted">填好左侧设置后点击开始；完成后会在这里显示逐步骤过程和结果，报告同时保存到工作区。</p>
              </div>
            ) : (
              <>
                <div className="sr-detail-head">
                  <span className={`agent-status ${selected.status}`}>{statusText(selected.status, isCheckup)}</span>
                  <span className="small muted">{selected.model_name || "自动选模型"}{selected.rounds ? ` · ${selected.rounds} 轮` : ""} · {fmtDateTime(selected.created_at)}</span>
                  {active && <span className="small muted sr-poll">自动刷新中…</span>}
                </div>
                <div className="sr-prompt small muted">{selected.prompt.split("\n").slice(0, 3).join(" · ").slice(0, 220)}</div>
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
                {active && <div className="agent-thinking"><span className="thinking-orb" aria-hidden="true" />智能体正在检查与整理中，长任务会在后台继续…</div>}
                {selected.status === "done" && selected.result && (
                  <div className="sr-result">
                    <div className="sr-result-head"><b>结果</b><span className="badge">已写入 {reportName}</span></div>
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
          {loading && <div className="small muted">加载中…</div>}
          {!loading && runs.length === 0 && <div className="spec-empty">还没有记录，发起第一次{isCheckup ? "体检" : "调研"}试试。</div>}
          <div className="sr-runs">
            {runs.map((r) => (
              <button type="button" key={r.id} className={`sr-run ${selected?.id === r.id ? "on" : ""}`} onClick={() => void loadTask(r.id)}>
                <span className={`agent-status ${r.status}`}>{statusText(r.status, isCheckup)}</span>
                <span className="sr-run-title">{r.prompt.split("\n").find((l) => l.trim())?.slice(0, 70) || "专项任务"}</span>
                <span className="small muted">{fmtDateTime(r.created_at)}</span>
              </button>
            ))}
          </div>
        </section>
      </div>
    </div>
  )
}
