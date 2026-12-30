import { useEffect, useRef, useState } from "react"
import { X, ExternalLink, RefreshCw, Check, Ban, FileText, ListTree, AlertTriangle, Clock3, Image as ImageIcon, Terminal as TerminalIcon, Globe, FolderOpen } from "lucide-react"
import { api } from "../api"
import { BrowserPolicyCard } from "./BrowserPanel"

type WPEvent = {
  id: number
  type: string
  name: string
  summary: string
  approval?: string
  input?: string
  output?: string
  status: "waiting" | "approved" | "running" | "done" | "error" | "denied" | "cancelled" | string
  created_at?: number
  done_at?: number
}

type WPTask = {
  id: string
  session_id: string
  prompt: string
  model?: string
  model_name?: string
  status: "queued" | "running" | "waiting" | "done" | "error" | "cancelled" | string
  permission_mode?: "auto" | "confirm" | "plan" | string
  goal?: boolean
  rounds?: number
  live_text?: string
  result?: string
  error?: string
  changes?: { path: string; status: string }[]
  events?: WPEvent[]
  created_at?: number
  updated_at?: number
}

type Props = {
  sessionId: string
  prompt?: string
  onClose: () => void
  onOpenAgent: (sessionId: string) => void
}

const STATUS_TEXT: Record<string, string> = {
  queued: "排队中", running: "执行中", waiting: "等待确认", done: "已完成", error: "出错", cancelled: "已取消",
}
const TOOL_NAMES: Record<string, string> = {
  read: "读取文件", write: "写入文件", edit: "编辑文件", bash: "运行命令", glob: "查找文件", grep: "搜索内容",
  webfetch: "访问网页", skill: "加载技能", hook: "工作区钩子", plugin: "工作区插件", context: "上下文压缩",
  mcp: "MCP 工具", lsp: "语言服务", format: "格式化", todo: "待办计划", goal_check: "目标验收", recover: "断点恢复",
  prompt_guard: "注入防护", security: "安全防护", budget: "任务预算", model_compat: "模型兼容",
  diagnose: "项目诊断", generate_doc: "生成文档", task: "子智能体", repomap: "仓库地图", codeindex: "代码索引",
  image: "图片生成", think: "思考", browser: "浏览器",
}

function eventLabel(e: WPEvent): string {
  if (e.type === "thinking" || e.name === "think") return "思考"
  return TOOL_NAMES[e.name] || e.name || "步骤"
}

function relTime(ts?: number): string {
  if (!ts) return ""
  const d = Math.max(0, Math.floor(Date.now() / 1000 - ts))
  if (d < 5) return "刚刚"
  if (d < 60) return `${d} 秒前`
  if (d < 3600) return `${Math.floor(d / 60)} 分钟前`
  return new Date(ts * 1000).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" })
}

/** Chat 内嵌工作区任务面板（ZCode SidePane 对齐）：轮询任务、展示步骤/改动/审批，保留跳转完整工作区。 */
export function WorkPanel({ sessionId, prompt, onClose, onOpenAgent }: Props) {
  const [task, setTask] = useState<WPTask | null>(null)
  const [err, setErr] = useState("")
  const [loading, setLoading] = useState(true)
  const [tab, setTab] = useState<"overview" | "steps" | "changes" | "artifacts" | "terminal" | "browser">("overview")
  const [approving, setApproving] = useState("")
  const [wsFiles, setWsFiles] = useState<{ path: string; size?: number; is_dir?: boolean; mod_time?: number }[]>([])
  const [wsLoading, setWsLoading] = useState(false)
  const [previewPath, setPreviewPath] = useState("")
  const [terminals, setTerminals] = useState<{ id: string; command?: string; running?: boolean; pty?: boolean; exit_code?: number }[]>([])
  const [termId, setTermId] = useState("")
  const [termOut, setTermOut] = useState("")
  const [termErr, setTermErr] = useState("")
  const aliveRef = useRef(true)
  const tabInitRef = useRef(false)

  async function load() {
    try {
      const d = await api<{ tasks: WPTask[] }>(`/api/agent/tasks?session_id=${encodeURIComponent(sessionId)}`)
      if (!aliveRef.current) return
      const list = d.tasks || []
      const latest = list.length ? list[list.length - 1] : null
      setTask(latest)
      setErr("")
      if (latest && !tabInitRef.current) {
        tabInitRef.current = true
        // 运行中默认看步骤，完成/出错默认看概览；用户手动切过后不再覆盖。
        if (latest.changes?.length && latest.status !== "running") setTab("changes")
      }
    } catch (e: any) {
      if (aliveRef.current) setErr(e?.message || "任务状态加载失败")
    } finally {
      if (aliveRef.current) setLoading(false)
    }
  }

  useEffect(() => {
    aliveRef.current = true
    setLoading(true); setTask(null); setErr(""); tabInitRef.current = false; setTab("overview")
    void load()
    const iv = window.setInterval(() => {
      if (document.visibilityState === "visible") void load()
    }, 1300)
    return () => { aliveRef.current = false; window.clearInterval(iv) }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sessionId])

  async function loadWorkspaceFiles() {
    setWsLoading(true)
    try {
      const d = await api<{ files: { path: string; size?: number; is_dir?: boolean; mod_time?: number }[] }>("/api/workspace/files")
      if (aliveRef.current) setWsFiles(d.files || [])
    } catch { /* 工作区文件读取失败时保持空态 */ }
    finally { if (aliveRef.current) setWsLoading(false) }
  }

  async function loadTerminals() {
    try {
      const d = await api<{ terminals?: { id: string; command?: string; running?: boolean; pty?: boolean; exit_code?: number }[] }>("/api/workspace/runtime")
      if (!aliveRef.current) return
      const list = d.terminals || []
      setTerminals(list)
      setTermId((cur) => cur || list[0]?.id || "")
      if (!list.length) setTermOut("")
    } catch { /* ignore */ }
  }

  async function loadTerminalOutput(id: string) {
    if (!id) { setTermOut(""); return }
    const t = terminals.find((x) => x.id === id)
    if (t?.pty) { setTermOut(""); return }
    try {
      const d = await api<{ output: string }>(`/api/workspace/terminals/output?id=${encodeURIComponent(id)}&offset=-1`)
      if (!aliveRef.current) return
      setTermOut(d.output || "")
      setTermErr("")
    } catch (e: any) {
      if (aliveRef.current) setTermErr(e?.message || "读取终端输出失败")
    }
  }

  useEffect(() => {
    if (tab === "artifacts" || tab === "browser") {
      if (!wsFiles.length && !wsLoading) void loadWorkspaceFiles()
    }
    if (tab === "terminal") {
      void loadTerminals().then(() => { /* 输出由下方 effect 拉取 */ })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab])

  useEffect(() => {
    if (tab !== "terminal" || !termId) return
    void loadTerminalOutput(termId)
    const iv = window.setInterval(() => {
      if (document.visibilityState === "visible") void loadTerminalOutput(termId)
    }, 2000)
    return () => window.clearInterval(iv)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab, termId, terminals.length])

  async function decide(ev: WPEvent, decision: "allow" | "deny") {
    if (!task) return
    setApproving(String(ev.id))
    try {
      await api(`/api/agent/tasks/${task.id}/events/${ev.id}/approval`, {
        method: "POST",
        body: JSON.stringify({ decision, remember: false }),
      })
      await load()
    } catch (e: any) {
      setErr(e?.message || "审批提交失败")
    } finally {
      setApproving("")
    }
  }

  const status = task?.status || (loading ? "running" : "")
  const live = status === "queued" || status === "running" || status === "waiting"
  const events = task?.events || []
  const changes = task?.changes || []
  const changesDetails = changes
  const isImagePath = (p: string) => /\.(png|jpe?g|webp|gif|svg|bmp)$/i.test(p)
  const isDeliverable = (p: string) => /\.(png|jpe?g|webp|gif|svg|bmp|pdf|md|txt|csv|json|xlsx|xls|docx|doc|pptx|ppt|html?)$/i.test(p)
  const artifactPaths = new Set(changes.map((c) => c.path))
  const artifactFiles = wsFiles
    .filter((f) => !f.is_dir && isDeliverable(f.path) && !f.path.startsWith("skills/") && !f.path.startsWith("projects/") && !f.path.startsWith(".badseed/") && !f.path.startsWith("browser-output/"))
    .sort((a, b) => (Number(artifactPaths.has(b.path)) - Number(artifactPaths.has(a.path))) || ((b.mod_time || 0) - (a.mod_time || 0)))
    .slice(0, 40)
  const browserShots = wsFiles
    .filter((f) => !f.is_dir && isImagePath(f.path) && /^browser-output\//.test(f.path))
    .sort((a, b) => (b.mod_time || 0) - (a.mod_time || 0))
  const summaryText = task?.status === "done" ? task.result : task?.status === "error" ? task.error : task?.live_text
  const permLabel = task?.permission_mode === "confirm" ? "执行前确认" : task?.permission_mode === "plan" ? "只读计划" : "自动执行"

  return (
    <aside className="work-panel" aria-label="工作区任务面板">
      <div className="work-panel-head">
        <div className="work-panel-title">
          <span className={`work-status-dot ${status}`} aria-hidden="true" />
          <b>工作区任务</b>
          <span className={`work-status-pill ${status}`}>{STATUS_TEXT[status] || (loading ? "加载中…" : "未知")}</span>
        </div>
        <div className="work-panel-head-ops">
          <button type="button" className="work-panel-icon" onClick={() => void load()} title="刷新" aria-label="刷新任务状态"><RefreshCw size={14} /></button>
          <button type="button" className="work-panel-icon" onClick={() => onOpenAgent(sessionId)} title="在完整工作区打开" aria-label="在完整工作区打开"><ExternalLink size={14} /></button>
          <button type="button" className="work-panel-icon" onClick={onClose} title="关闭面板" aria-label="关闭面板"><X size={15} /></button>
        </div>
      </div>
      <div className="work-panel-tabs" role="tablist" aria-label="任务面板视图">
        <button type="button" role="tab" aria-selected={tab === "overview"} className={tab === "overview" ? "on" : ""} onClick={() => setTab("overview")}>概览</button>
        <button type="button" role="tab" aria-selected={tab === "steps"} className={tab === "steps" ? "on" : ""} onClick={() => setTab("steps")}>步骤 {events.length ? `· ${events.length}` : ""}</button>
        <button type="button" role="tab" aria-selected={tab === "changes"} className={tab === "changes" ? "on" : ""} onClick={() => setTab("changes")}>改动 {changes.length ? `· ${changes.length}` : ""}</button>
        <button type="button" role="tab" aria-selected={tab === "artifacts"} className={tab === "artifacts" ? "on" : ""} onClick={() => setTab("artifacts")}><ImageIcon size={12} aria-hidden="true" /> 产物</button>
        <button type="button" role="tab" aria-selected={tab === "terminal"} className={tab === "terminal" ? "on" : ""} onClick={() => setTab("terminal")}><TerminalIcon size={12} aria-hidden="true" /> 终端</button>
        <button type="button" role="tab" aria-selected={tab === "browser"} className={tab === "browser" ? "on" : ""} onClick={() => setTab("browser")}><Globe size={12} aria-hidden="true" /> 浏览器</button>
      </div>

      {err && <div className="work-panel-err" role="alert"><AlertTriangle size={13} /> {err}</div>}

      <div className="work-panel-body">
        {loading && !task && <div className="work-panel-empty"><Clock3 size={16} /> 正在读取任务状态…</div>}
        {!loading && !task && !err && (
          <div className="work-panel-empty">还没有找到任务记录；任务刚创建时可能稍晚出现，可点右上角刷新，或「在完整工作区打开」。</div>
        )}

        {task && tab === "overview" && (
          <div className="work-panel-overview">
            <div className="work-panel-prompt">{task.prompt || prompt || "（任务描述为空）"}</div>
            <div className="work-meta-grid">
              <span><small>模型</small>{task.model_name || task.model || "自动选择"}</span>
              <span><small>执行方式</small>{permLabel}{task.goal ? " · 目标模式" : ""}</span>
              <span><small>轮数</small>{task.rounds ? `${task.rounds} 轮` : "—"}</span>
              <span><small>更新时间</small>{relTime(task.updated_at || task.created_at)}</span>
            </div>
            {live && !summaryText && (
              <div className="work-running-note"><span className="spinner" aria-hidden="true" /> 智能体正在工作，步骤与输出会实时更新…</div>
            )}
            {summaryText && (
              <div className={`work-summary ${task.status === "error" ? "err" : ""}`}>
                <div className="work-summary-title">{task.status === "done" ? "交付结果" : task.status === "error" ? "任务出错" : "实时输出"}</div>
                <div className="work-summary-text">{summaryText}</div>
              </div>
            )}
            {task.status === "waiting" && events.some((e) => e.status === "waiting") && (
              <div className="work-wait-note">有步骤等待你确认，请切到「步骤」里允许或拒绝。</div>
            )}
            <div className="work-panel-actions">
              <button type="button" className="btn small" onClick={() => onOpenAgent(sessionId)}><ExternalLink size={13} /> 在完整工作区打开</button>
              <button type="button" className="btn small ghost" onClick={() => setTab("steps")}><ListTree size={13} /> 查看步骤</button>
              {changes.length > 0 && <button type="button" className="btn small ghost" onClick={() => setTab("changes")}><FileText size={13} /> 查看改动</button>}
            </div>
          </div>
        )}

        {task && tab === "steps" && (
          <div className="work-timeline">
            {events.length === 0 && <div className="work-panel-empty">还没有步骤记录；任务执行后会在这里实时出现工具与阶段。</div>}
            {events.map((ev) => (
              <div className={`work-step ${ev.status}`} key={ev.id}>
                <span className={`work-step-dot ${ev.status}`} aria-hidden="true" />
                <div className="work-step-main">
                  <div className="work-step-top">
                    <b>{eventLabel(ev)}</b>
                    <span className={`work-step-status ${ev.status}`}>{ev.status === "waiting" ? "等待确认" : ev.status === "running" ? "执行中" : ev.status === "done" ? "完成" : ev.status === "error" ? "出错" : ev.status === "denied" ? "已拒绝" : ev.status === "cancelled" ? "已取消" : ev.status}</span>
                    <time>{relTime(ev.created_at)}</time>
                  </div>
                  {ev.summary && <div className="work-step-summary">{ev.summary}</div>}
                  {ev.status === "waiting" && ev.approval && <div className="work-step-approval">审批说明：{ev.approval}</div>}
                  {ev.status === "waiting" && (
                    <div className="work-step-ops">
                      <button type="button" className="btn small primary" disabled={!!approving} onClick={() => void decide(ev, "allow")}><Check size={12} /> 允许</button>
                      <button type="button" className="btn small" disabled={!!approving} onClick={() => void decide(ev, "deny")}><Ban size={12} /> 拒绝</button>
                    </div>
                  )}
                </div>
              </div>
            ))}
          </div>
        )}

        {task && tab === "changes" && (
          <div className="work-changes">
            {changesDetails.length === 0 && <div className="work-panel-empty">本次任务还没有文件改动。完成读写后会列出修改的文件；差异复核请在完整工作区打开。</div>}
            {changesDetails.map((c) => (
              <div className={`work-change-row ${c.status}`} key={c.path}>
                <span className="work-change-ico" aria-hidden="true"><FileText size={14} /></span>
                <span className="work-change-path">{c.path}</span>
                <span className={`work-change-status ${c.status}`}>{c.status === "added" ? "新增" : c.status === "deleted" ? "删除" : "修改"}</span>
              </div>
            ))}
            {changesDetails.length > 0 && (
              <div className="work-panel-actions">
                <button type="button" className="btn small" onClick={() => onOpenAgent(sessionId)}><ExternalLink size={13} /> 打开工作区复核与预览</button>
              </div>
            )}
          </div>
        )}

        {tab === "artifacts" && (
          <div className="work-artifacts">
            <div className="work-section-head">
              <span><FolderOpen size={13} /> 工作区产物与交付文件 {wsLoading ? "· 读取中…" : ""}</span>
              <button type="button" className="btn small ghost" onClick={() => void loadWorkspaceFiles()}>刷新</button>
            </div>
            {!wsLoading && artifactFiles.length === 0 && (
              <div className="work-panel-empty">还没有产物文件。任务写入的文档、图片或报告会出现在这里；也可以在完整工作区查看全部文件。</div>
            )}
            <div className="work-artifact-grid">
              {artifactFiles.map((f) => isImagePath(f.path) ? (
                <button type="button" className="work-artifact-thumb" key={f.path} onClick={() => setPreviewPath(f.path)} title={f.path}>
                  <img src={`/api/workspace/file?path=${encodeURIComponent(f.path)}`} alt={f.path} loading="lazy" />
                  <span>{f.path.split("/").pop()}</span>
                </button>
              ) : (
                <a className="work-artifact-file" key={f.path} href={`/api/workspace/file?path=${encodeURIComponent(f.path)}`} target="_blank" rel="noreferrer" title={`打开 ${f.path}`}>
                  <FileText size={14} aria-hidden="true" />
                  <span className="work-artifact-name">{f.path}</span>
                  <ExternalLink size={12} aria-hidden="true" />
                </a>
              ))}
            </div>
            <div className="work-panel-actions">
              <button type="button" className="btn small" onClick={() => onOpenAgent(sessionId)}><ExternalLink size={13} /> 在完整工作区查看全部文件</button>
            </div>
          </div>
        )}

        {tab === "terminal" && (
          <div className="work-terminal">
            <div className="work-section-head">
              <span><TerminalIcon size={13} /> 工作区终端输出</span>
              <button type="button" className="btn small ghost" onClick={() => { void loadTerminals(); if (termId) void loadTerminalOutput(termId) }}>刷新</button>
            </div>
            {terminals.length === 0 && <div className="work-panel-empty">还没有终端记录。智能体运行命令后，这里会显示最近的终端输出；交互式终端请在完整工作区打开。</div>}
            {terminals.length > 0 && (
              <div className="work-term-toolbar">
                <select className="input" value={termId} onChange={(e) => setTermId(e.target.value)} aria-label="选择终端">
                  {terminals.map((t) => <option key={t.id} value={t.id}>{t.id}{t.command ? ` · ${t.command.slice(0, 28)}` : ""}{t.running ? " · 运行中" : ""}</option>)}
                </select>
                {terminals.find((t) => t.id === termId)?.pty && <span className="small muted">交互式 PTY 请在完整工作区操作</span>}
              </div>
            )}
            {termErr && <div className="work-panel-err" role="alert"><AlertTriangle size={13} /> {termErr}</div>}
            {termOut && <pre className="work-term-out">{termOut}</pre>}
            {termId && !termOut && !termErr && !terminals.find((t) => t.id === termId)?.pty && <div className="work-panel-empty">这个终端暂时没有输出。</div>}
            <div className="work-panel-actions">
              <button type="button" className="btn small" onClick={() => onOpenAgent(sessionId)}><ExternalLink size={13} /> 打开完整终端</button>
            </div>
          </div>
        )}

        {tab === "browser" && (
          <div className="work-browser">
            <div className="work-section-head">
              <span><Globe size={13} /> 浏览器验收截图（Playwright MCP）</span>
              <button type="button" className="btn small ghost" onClick={() => void loadWorkspaceFiles()}>刷新</button>
            </div>
            {!wsLoading && browserShots.length === 0 && (
              <div className="work-panel-empty">还没有浏览器截图。智能体使用内置 Playwright 浏览器打开网页、点击并截图后，图片会保存在 <code>browser-output/</code>，这里会自动列出。</div>
            )}
            <div className="work-artifact-grid">
              {browserShots.map((f) => (
                <button type="button" className="work-artifact-thumb" key={f.path} onClick={() => setPreviewPath(f.path)} title={f.path}>
                  <img src={`/api/workspace/file?path=${encodeURIComponent(f.path)}`} alt={f.path} loading="lazy" />
                  <span>{f.path.replace(/^browser-output\//, "").split("/").pop()}</span>
                </button>
              ))}
            </div>
            {browserShots.length > 0 && (
              <div className="work-panel-actions">
                <button type="button" className="btn small" onClick={() => onOpenAgent(sessionId)}><ExternalLink size={13} /> 在完整工作区预览</button>
              </div>
            )}
            <details className="work-browser-policy">
              <summary>站点白名单与浏览器权限</summary>
              <BrowserPolicyCard />
            </details>
          </div>
        )}
      </div>
      {previewPath && (
        <div className="work-preview" role="dialog" aria-modal="true" aria-label="图片预览">
          <div className="work-preview-inner">
            <div className="work-preview-head">
              <span title={previewPath}>{previewPath}</span>
              <div>
                <a className="btn small ghost" href={`/api/workspace/file?path=${encodeURIComponent(previewPath)}`} target="_blank" rel="noreferrer"><ExternalLink size={12} /> 原图</a>
                <button type="button" className="btn small ghost" onClick={() => setPreviewPath("")}>关闭</button>
              </div>
            </div>
            <img src={`/api/workspace/file?path=${encodeURIComponent(previewPath)}`} alt={previewPath} />
          </div>
        </div>
      )}
    </aside>
  )
}
