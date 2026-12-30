import { useEffect, useRef, useState } from "react"
import { ArrowRight, BookOpen, ClipboardCheck, Download, GraduationCap, Pencil, Plus, RefreshCw, Search, ShieldCheck, Sparkles, Activity, Trash2, Upload } from "lucide-react"
import { api, apiBlob, ApiError } from "../api"
import { downloadBlob } from "../utils"
import { uiConfirm } from "../components/DialogHost"

type Specialty = {
  id: string
  name: string
  tagline: string
  status: "live" | "soon" | string
  route: string
  accent?: string
  icon?: string
  steps?: string[]
  engine?: string
  base_capabilities?: string[]
  permissions?: string[]
  artifacts?: string[]
  custom?: boolean
  source?: string
  version?: string
  skill?: string
  mcp_count?: number
  keywords?: string[]
  input_label?: string
  input_placeholder?: string
  input_hint?: string
  prompt?: string
  permission_keys?: string[]
}

type MarketSource = { id: string; name: string; url: string; public_key_set?: boolean; plugin_count: number; error?: string; added_at?: number }
type CatalogPlugin = {
  name: string; title?: string; description?: string; author?: string; version: string; compatible_version?: string
  category?: string; tags?: string[]; homepage?: string; download_url: string; checksum: string; signature?: string
  source_id: string; source_name?: string; resolved_download_url?: string; installed: boolean; installed_version?: string
  update_available: boolean; compatible: boolean; compatibility_message?: string
  permission_keys?: string[]; installed_permission_keys?: string[]; permissions?: Record<string, boolean>
  installed_permissions?: Record<string, boolean>
}
type PluginMarketResp = { sources: MarketSource[]; plugins: CatalogPlugin[]; installed?: { name: string; title: string; version: string }[]; errors?: string[]; server_version?: string }

type Template = { name: string; title: string; tagline: string; prompt: string }
type EditorState = { name: string; title: string; tagline: string; stepsText: string; prompt: string; mcpJson: string; editing: boolean; icon: string; permissions: Record<string, boolean>; configSchema: string }
type MarketResp = { specialties: Specialty[]; templates?: Template[]; custom_count?: number; warnings?: string[] }

const EMPTY_EDITOR: EditorState = { name: "", title: "", tagline: "", stepsText: "收集输入\n执行任务\n整理结果", prompt: "", mcpJson: "", editing: false, icon: "sparkles", permissions: { files: true }, configSchema: "" }
const PERMISSION_OPTIONS: [string, string, string][] = [
  ["files", "工作区文件", "读取任务输入与工作区文件"],
  ["mcp", "MCP 工具", "调用 mcp.json 声明的 MCP 服务"],
  ["network", "网络访问", "访问公网 HTTP/HTTPS 服务"],
  ["scripts", "本地脚本", "运行随包附带的脚本命令"],
]

const PROMPT_TEMPLATE = `请完成用户交办的专项任务。先理解目标与约束，再逐步执行；需要查资料就搜索并核验来源，需要写文件就写进工作区，最后用简洁中文汇报结果与文件路径。

## 工作流程
1. 阅读用户输入与工作区现状，明确要交付的结果。
2. 按步骤完成工作，记录关键判断与依据。
3. 自检结果是否完整，再交付。`

function SpecIcon({ icon, size = 22 }: { icon?: string; size?: number }) {
  if (icon === "graduation") return <GraduationCap size={size} strokeWidth={1.8} />
  if (icon === "pulse") return <Activity size={size} strokeWidth={1.8} />
  if (icon === "book") return <BookOpen size={size} strokeWidth={1.8} />
  return <Sparkles size={size} strokeWidth={1.8} />
}

const PROJECT_CHECKUP_PROMPT = `请对我的工作区做一次项目体检，并按顺序完成：
1. 先列出工作区目录并识别技术栈、入口与关键配置；
2. 运行 diagnose 和项目现有的测试 / 构建检查（只读或安全命令）；
3. 从依赖健康、测试覆盖、构建脚本、配置与密钥、明显工程风险几个角度给出结论；
4. 在工作区生成 checkup-report.md：先写总体结论，再按 P0 / P1 / P2 列出问题和可执行的修复建议。
不要修改业务代码，只产出体检报告。`

const MATERIAL_RESEARCH_PROMPT = `请帮我做一份资料调研备忘。
主题：（把这里换成你要调研的具体问题）
要求：
1. 先把问题拆成 3–5 个可检索的子问题；
2. 联网检索多个来源，交叉核验关键事实与数字，并标注来源；
3. 区分已证实的事实、存在分歧的观点和仍待验证的推测；
4. 最后给出结论摘要、关键证据清单和下一步建议。`

const SPEC_BENEFITS: Record<string, string[]> = {
  "exam-grader": ["上传答题卡自动识别", "按评分细则逐题给分", "支持老师复核改分", "导出成绩单与班级报告"],
  "project-checkup": ["按维度检查项目", "指出风险与缺失项", "给出可执行的改进建议"],
  "material-research": ["多来源检索资料", "交叉比对提炼结论", "生成带出处的调研报告"],
}

export function Specialties({ onlyExam: _onlyExam, onOpenExam, onOpenCheckup, onOpenResearch, onOpenCustom, onOpenAgent, onOpenChat }: { onlyExam?: boolean; onOpenExam: () => void; onOpenCheckup: () => void; onOpenResearch: () => void; onOpenCustom: (name: string) => void; onOpenAgent: (prompt: string) => void; onOpenChat: (prompt: string) => void }) {
  const [list, setList] = useState<Specialty[]>([])
  const [templates, setTemplates] = useState<Template[]>([])
  const [warnings, setWarnings] = useState<string[]>([])
  const [err, setErr] = useState("")
  const [msg, setMsg] = useState("")
  const [loading, setLoading] = useState(true)
  const [retryTick, setRetryTick] = useState(0)
  const [editor, setEditor] = useState<EditorState | null>(null)
  const [saving, setSaving] = useState(false)
  const [importing, setImporting] = useState(false)
  const [editErr, setEditErr] = useState("")
  const [market, setMarket] = useState<PluginMarketResp | null>(null)
  const [marketQuery, setMarketQuery] = useState("")
  const [marketErr, setMarketErr] = useState("")
  const [marketLoading, setMarketLoading] = useState(false)
  const [sourceOpen, setSourceOpen] = useState(false)
  const [sourceName, setSourceName] = useState("")
  const [sourceUrl, setSourceUrl] = useState("")
  const [sourceKey, setSourceKey] = useState("")
  const [sourceSaving, setSourceSaving] = useState(false)
  const [sourceErr, setSourceErr] = useState("")
  const [installingKey, setInstallingKey] = useState("")
  const fileRef = useRef<HTMLInputElement | null>(null)
  const editorRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    const ctrl = new AbortController()
    setErr("")
    setLoading(true)
    ;(async () => {
      try {
        const d = await api<MarketResp>("/api/specialty-market", { signal: ctrl.signal })
        if (!ctrl.signal.aborted) {
          setList(d.specialties || [])
          setTemplates(d.templates || [])
          setWarnings(d.warnings || [])
        }
      } catch (e: any) {
        if (!ctrl.signal.aborted && e?.name !== "AbortError") setErr(e?.message || "加载专项列表失败，请稍后重试")
      } finally {
        if (!ctrl.signal.aborted) setLoading(false)
      }
    })()
    return () => ctrl.abort()
  }, [retryTick])

  async function loadMarket() {
    setMarketErr("")
    setMarketLoading(true)
    try {
      const d = await api<PluginMarketResp>("/api/plugin-market", { noRetry: true })
      setMarket({ sources: d.sources || [], plugins: d.plugins || [], installed: d.installed || [], errors: d.errors || [], server_version: d.server_version })
    } catch (e: any) {
      setMarketErr(e?.message || "加载插件目录失败")
    } finally {
      setMarketLoading(false)
    }
  }

  useEffect(() => {
    void loadMarket()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [retryTick])

  async function refresh() {
    try {
      const d = await api<MarketResp>("/api/specialty-market")
      setList(d.specialties || [])
      setTemplates(d.templates || [])
      setWarnings(d.warnings || [])
    } catch { /* 保留当前列表 */ }
    void loadMarket()
  }

  async function addSource() {
    setSourceErr("")
    if (!sourceUrl.trim()) { setSourceErr("请填写目录 JSON 地址"); return }
    setSourceSaving(true)
    try {
      await api("/api/plugin-market/sources", { method: "POST", body: JSON.stringify({ name: sourceName.trim(), url: sourceUrl.trim(), public_key: sourceKey.trim() }) })
      setSourceName(""); setSourceUrl(""); setSourceKey(""); setSourceOpen(false)
      setMsg("已添加插件目录源")
      await loadMarket()
    } catch (e: any) {
      setSourceErr(e?.message || "添加目录源失败")
    } finally { setSourceSaving(false) }
  }

  async function removeSource(src: MarketSource) {
    if (!(await uiConfirm({ title: `移除目录源「${src.name}」？`, description: "只是不再从这个目录浏览和安装；已经安装的插件会继续保留并在本地运行，断网也不受影响。", confirmText: "移除目录", danger: true }))) return
    setMarketErr("")
    try {
      await api(`/api/plugin-market/sources/${encodeURIComponent(src.id)}`, { method: "DELETE" })
      setMsg(`已移除目录源「${src.name}」，已安装的插件保持不变`)
      await loadMarket()
    } catch (e: any) { setMarketErr(e?.message || "移除目录源失败") }
  }

  async function installFromMarket(p: CatalogPlugin) {
    const key = `${p.source_id}:${p.name}`
    if (installingKey) return
    setInstallingKey(key); setMsg(""); setErr("")
    try {
      const res = await api<{ updated?: boolean; version?: string }>("/api/plugin-market/install", { method: "POST", body: JSON.stringify({ source_id: p.source_id, name: p.name }) })
      setMsg(`${res?.updated ? "已升级" : "已安装"}插件「${p.title || p.name}」${res?.version ? ` v${res.version}` : ""}`)
      await refresh()
      return
    } catch (e: any) {
      if (!(e instanceof ApiError) || e.status !== 409 || !e.payload?.confirm_permissions_required) {
        setErr(e?.message || "安装插件失败")
        return
      }
      const change = e.payload.permission_change || {}
      const added: string[] = change.added_labels || []
      const removed: string[] = change.removed_labels || []
      const next: string[] = change.next || p.permission_keys || []
      const isUpdate = !!p.installed
      const desc = `${isUpdate ? "升级" : "安装"}插件「${p.title || p.name}」${p.version ? ` v${p.version}` : ""}。${added.length ? `新增权限：${added.join("、")}` : "权限无新增"}${removed.length ? `；移除权限：${removed.join("、")}` : ""}；安装后权限：${next.length ? next.join("、") : "基础工作区访问"}。插件声明的 MCP / 脚本继续受工作区沙箱与执行策略约束。`
      const ok = await uiConfirm({ title: isUpdate ? `确认升级「${p.title || p.name}」？` : `确认安装「${p.title || p.name}」？`, description: desc, confirmText: isUpdate ? "确认升级" : "确认安装" })
      if (!ok) return
      try {
        const res = await api<{ updated?: boolean; version?: string }>("/api/plugin-market/install", { method: "POST", body: JSON.stringify({ source_id: p.source_id, name: p.name, confirm_permissions: true }) })
        setMsg(`${res?.updated ? "已升级" : "已安装"}插件「${p.title || p.name}」${res?.version ? ` v${res.version}` : ""}`)
        await refresh()
      } catch (e2: any) {
        setErr(e2?.message || "安装插件失败")
      }
    } finally {
      setInstallingKey("")
    }
  }

  async function uninstallFromMarket(name: string, title: string) {
    if (!(await uiConfirm({ title: `卸载插件「${title}」？`, description: "会从当前工作区移除这个 Agent Plugins 包及其数据目录；已生成的对话与任务记录仍保留。", confirmText: "卸载", danger: true }))) return
    setErr(""); setMsg("")
    try {
      await api(`/api/specialty-market/plugins/${encodeURIComponent(name)}`, { method: "DELETE" })
      setMsg(`已卸载插件「${title}」`)
      await refresh()
    } catch (e: any) { setErr(e?.message || "卸载插件失败") }
  }

  const visible = list
  const live = visible.filter((s) => s.status === "live" && !s.custom)
  const custom = visible.filter((s) => s.custom)
  const soon = visible.filter((s) => s.status !== "live" && !s.custom)

  function openEditor(next?: EditorState) {
    setMsg("")
    setEditErr("")
    setEditor(next || { ...EMPTY_EDITOR, prompt: PROMPT_TEMPLATE })
    setTimeout(() => editorRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 30)
  }

  async function editCustom(name: string) {
    setMsg("")
    setEditErr("")
    try {
      const d = await api<{ plugin: any }>(`/api/specialty-market/plugins/${encodeURIComponent(name)}`)
      const p = d.plugin || {}
      const steps = Array.isArray(p.steps) ? p.steps : []
      let schemaText = ""
      if (p.config_schema) {
        try { schemaText = typeof p.config_schema === "string" ? p.config_schema : JSON.stringify(p.config_schema, null, 2) } catch { schemaText = "" }
      }
      openEditor({
        name: p.name || name, title: p.title || "", tagline: p.tagline || "", stepsText: steps.join("\n"),
        prompt: p.prompt || "", mcpJson: p.mcp_json || "", editing: true, icon: p.icon || "sparkles",
        permissions: { ...(p.declared_permissions || p.permissions || {}) }, configSchema: schemaText,
      })
    } catch (e: any) {
      setErr(e?.message || "读取专项详情失败")
    }
  }

  function applyTemplate(t: Template) {
    openEditor({ ...EMPTY_EDITOR, name: t.name, title: t.title, tagline: t.tagline, prompt: t.prompt })
  }

  async function saveEditor() {
    if (!editor || saving) return
    setEditErr("")
    if (!editor.title.trim()) { setEditErr("请填写专项名称"); return }
    const pname = editor.name.trim()
    if (pname && (!/^[a-z0-9](?:[a-z0-9.-]{0,62}[a-z0-9])?$/.test(pname) || pname.includes("--") || pname.includes(".."))) {
      setEditErr("插件标识只能用小写字母、数字、- 或 .（1-64 位，首尾不是符号，不能有 -- 或 ..）；留空会自动生成")
      return
    }
    const stepLines = editor.stepsText.split("\n").map((s) => s.trim()).filter(Boolean)
    if (stepLines.length > 12) { setEditErr("流程步骤最多 12 个"); return }
    if (stepLines.some((s) => s.length > 60)) { setEditErr("每个流程步骤最多 60 字"); return }
    setSaving(true)
    try {
      const configSchema = editor.configSchema.trim()
      if (configSchema) {
        try {
          const parsed = JSON.parse(configSchema)
          if (!parsed || typeof parsed !== "object" || parsed.type !== "object") { setEditErr("配置表单 Schema 必须是 type 为 object 的 JSON Schema"); return }
        } catch { setEditErr("配置表单 Schema 不是合法 JSON"); return }
      }
      const body: Record<string, any> = {
        name: editor.name.trim(), title: editor.title.trim(), tagline: editor.tagline.trim(), description: editor.tagline.trim() || editor.title.trim(),
        icon: editor.icon, accent: editor.icon === "book" ? "#59628c" : editor.icon === "pulse" ? "#32605b" : "#2F6B4F",
        steps: stepLines,
        prompt: editor.prompt.trim(), mcp_json: editor.mcpJson.trim(),
        permissions: editor.permissions || {},
      }
      if (configSchema) body.config_schema = configSchema
      if (editor.editing) {
        await api(`/api/specialty-market/plugins/${encodeURIComponent(editor.name)}`, { method: "PUT", body: JSON.stringify(body) })
        setMsg("已更新专项")
      } else {
        const d = await api<{ plugin: any }>("/api/specialty-market/plugins", { method: "POST", body: JSON.stringify(body) })
        setMsg(`已创建专项「${d.plugin?.title || body.title}」`)
      }
      setEditor(null)
      await refresh()
    } catch (e: any) {
      setEditErr(e?.message || "保存失败，请稍后重试")
    } finally {
      setSaving(false)
    }
  }

  async function removeCustom(name: string, title: string) {
    if (!(await uiConfirm({ title: `删除专项「${title}」？`, description: "会从你的工作区移除这个 Agent Plugins 包；已生成的任务记录仍保留在任务中心。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/specialty-market/plugins/${encodeURIComponent(name)}`, { method: "DELETE" })
      setMsg(`已删除专项「${title}」`)
      if (editor?.name === name) setEditor(null)
      await refresh()
    } catch (e: any) {
      setErr(e?.message || "删除失败")
    }
  }

  async function exportCustom(name: string) {
    try {
      downloadBlob(await apiBlob(`/api/specialty-market/plugins/${encodeURIComponent(name)}/export`), `${name}.zip`)
      setMsg("已导出标准 Agent Plugins 包（.zip）")
    } catch (e: any) {
      setErr(e?.message || "导出失败")
    }
  }

  async function importPackage(file?: File | null) {
    if (!file || importing) return
    setImporting(true)
    setErr("")
    setMsg("")
    try {
      const fd = new FormData()
      fd.append("file", file, file.name)
      const d = await api<{ plugin?: { title?: string; name?: string } }>("/api/specialty-market/import", { method: "POST", body: fd, timeoutMs: 120000 })
      setMsg(`已导入专项「${d.plugin?.title || d.plugin?.name || file.name}」`)
      await refresh()
    } catch (e: any) {
      setErr(e?.message || "导入失败，请确认是 Agent Plugins 标准包")
    } finally {
      setImporting(false)
      if (fileRef.current) fileRef.current.value = ""
    }
  }

  return (
    <div className="page spec-page">
      <div className="page-col spec-col">
        <header className="spec-head">
          <div>
            <div className="spec-eyebrow"><ClipboardCheck size={14} /> 专项市场 · Agent Plugins 1.0</div>
            <h2>专项</h2>
            <p className="lead">把一类工作固定成完整流程：结构化输入、专用执行、可复核结果和能直接交出去的产物。自定义专项采用 <b>Agent Plugins 1.0</b> 包格式（<code>plugin.json</code> + <code>SKILL.md</code> + 可选 <code>mcp.json</code>），可导入导出，也能被其它支持该标准的客户端读取。</p>
            <div className="market-actions">
              <button type="button" className="btn primary small" onClick={() => openEditor()}><Plus size={15} /> 创建专项</button>
              <button type="button" className="btn small" disabled={importing} onClick={() => fileRef.current?.click()}><Upload size={15} /> {importing ? "导入中…" : "导入插件包"}</button>
              <input ref={fileRef} type="file" accept=".zip,application/zip" hidden onChange={(e) => void importPackage(e.target.files?.[0])} aria-label="导入 Agent Plugins 包" />
              <span className="small muted">标准：Agent Plugins 1.0 · Agent Skills · MCP</span>
            </div>
          </div>
        </header>

        {msg && <div className="spec-notice" role="status">{msg}</div>}
        {err && (
          <div className="spec-error spec-error-row" role="alert">
            <span>{err}</span>
            <button type="button" className="btn small" onClick={() => { setErr(""); setRetryTick((n) => n + 1) }}>重试</button>
          </div>
        )}
        {warnings.length > 0 && <div className="spec-notice warn">部分插件未能加载：{warnings.join("；")}</div>}

        {editor && (
          <section className="card market-editor" ref={editorRef} aria-label={editor.editing ? "编辑专项" : "创建专项"}>
            <div className="market-editor-head">
              <div>
                <h3>{editor.editing ? `编辑专项「${editor.title || editor.name}」` : "创建自定义专项"}</h3>
                <p className="small muted">你只需要填名称、说明和步骤；平台会自动生成符合 Agent Plugins 1.0 与 Agent Skills 规范的包。</p>
              </div>
              <button type="button" className="x" onClick={() => setEditor(null)} aria-label="关闭编辑器">✕</button>
            </div>
            {editErr && <div className="spec-error" role="alert">{editErr}</div>}
            <div className="market-form-grid">
              <label className="market-field">
                <span>专项名称 <b>*</b></span>
                <input className="input" value={editor.title} maxLength={40} placeholder="例如：周报整理" onChange={(e) => setEditor({ ...editor, title: e.target.value })} />
              </label>
              <label className="market-field">
                <span>插件标识（英文，可留空自动生成）</span>
                <input className="input" value={editor.name} disabled={editor.editing} maxLength={64} placeholder="weekly-report" onChange={(e) => setEditor({ ...editor, name: e.target.value.toLowerCase() })} />
              </label>
              <label className="market-field market-field-wide">
                <span>一句话说明 <b>*</b></span>
                <input className="input" value={editor.tagline} maxLength={300} placeholder="把一周的零散记录整理成结构清晰、有重点的周报。" onChange={(e) => setEditor({ ...editor, tagline: e.target.value })} />
              </label>
              <label className="market-field">
                <span>图标</span>
                <select className="input" value={editor.icon} onChange={(e) => setEditor({ ...editor, icon: e.target.value })}>
                  <option value="sparkles">种子 / 通用</option>
                  <option value="book">书本 / 调研</option>
                  <option value="pulse">脉搏 / 检查</option>
                  <option value="graduation">学位帽 / 教学</option>
                </select>
              </label>
              <label className="market-field">
                <span>流程步骤（每行一步）</span>
                <textarea className="input" rows={3} value={editor.stepsText} placeholder={"收集记录\n提炼重点\n生成周报"} onChange={(e) => setEditor({ ...editor, stepsText: e.target.value })} />
              </label>
              <label className="market-field market-field-wide">
                <span>技能说明（会写进 SKILL.md，告诉智能体怎么干） <b>*</b></span>
                <textarea className="input market-prompt" rows={9} value={editor.prompt} placeholder={PROMPT_TEMPLATE} onChange={(e) => setEditor({ ...editor, prompt: e.target.value })} />
              </label>
            </div>
            <details className="market-advanced">
              <summary>高级：附带 MCP 服务（mcp.json，可选）</summary>
              <p className="small muted">按 Agent Plugins 1.0 的 <code>mcp.json</code> 规范填写；其中的 MCP 服务会并入工作区智能体工具。支持 <code>type: "stdio"</code>、<code>"streamable-http"</code> 与 <code>"sse"</code>（远程地址仅允许公网 http/https，可配 <code>headers</code>）；可用 <code>${"{PLUGIN_ROOT}"}</code> 与 <code>${"{PLUGIN_DATA}"}</code> 占位符。</p>
              <textarea className="input market-mcp" rows={6} spellCheck={false} value={editor.mcpJson} placeholder={'{\n  "mcpServers": {\n    "my-server": { "type": "stdio", "command": "python3", "args": ["server.py"] }\n  }\n}'} onChange={(e) => setEditor({ ...editor, mcpJson: e.target.value })} />
            </details>
            <details className="market-advanced">
              <summary>高级：权限声明与配置表单（可选）</summary>
              <div className="market-perm-grid" role="group" aria-label="插件权限声明">
                {PERMISSION_OPTIONS.map(([key, label, hint]) => {
                  const checked = !!editor.permissions?.[key]
                  return (
                    <label key={key} className={`market-perm-option ${checked ? "on" : ""}`}>
                      <input type="checkbox" checked={checked} onChange={(e) => setEditor({ ...editor, permissions: { ...editor.permissions, [key]: e.target.checked } })} />
                      <span><b>{label}</b><em>{hint}</em></span>
                    </label>
                  )
                })}
              </div>
              <p className="small muted" style={{ margin: "6px 0" }}>实际权限还会按包内 <code>mcp.json</code> 与脚本文件检测，安装或升级新增权限时会再次提示确认。</p>
              <label className="market-field">
                <span>配置表单 Schema（JSON Schema，可选）</span>
                <textarea className="input market-mcp" rows={5} spellCheck={false} value={editor.configSchema} placeholder={'{\n  "type": "object",\n  "properties": {\n    "api_key": { "type": "string", "title": "API Key", "format": "password" }\n  },\n  "required": ["api_key"]\n}'} onChange={(e) => setEditor({ ...editor, configSchema: e.target.value })} />
              </label>
              <p className="small muted" style={{ margin: "6px 0 0" }}>声明后，安装插件会在设置页自动生成可保存表单；保存的字段可在 <code>mcp.json</code> 中用 <code>${"{config.字段名}"}</code> 占位符引用。</p>
            </details>
            <div className="market-editor-actions">
              <button type="button" className="btn primary" disabled={saving} onClick={() => void saveEditor()}>{saving ? "保存中…" : "保存专项"}</button>
              <button type="button" className="btn" onClick={() => setEditor(null)}>取消</button>
            </div>
          </section>
        )}

        {loading ? (
          <div className="spec-loading"><span className="spinner" aria-hidden="true" /> 正在打开专项…</div>
        ) : (
          <>
            <section aria-label="插件目录" className="plugin-market-section">
              <div className="spec-section-title plugin-market-head">
                <span>插件目录</span>
                <div className="plugin-market-tools">
                  <small>{market?.sources?.length ? `${market.sources.length} 个目录源 · 安装前校验 checksum 与签名` : "从远程目录浏览、安装与更新 Agent Plugins 1.0 包"}</small>
                  <button type="button" className="btn ghost small" onClick={() => void loadMarket()} disabled={marketLoading} title="刷新目录"><RefreshCw size={14} className={marketLoading ? "spin" : ""} /> {marketLoading ? "刷新中…" : "刷新"}</button>
                  <button type="button" className="btn small" onClick={() => { setSourceOpen((v) => !v); setSourceErr("") }}><Plus size={14} /> {sourceOpen ? "收起" : "添加目录源"}</button>
                </div>
              </div>
              <div className="plugin-market-search">
                <div className="wf-search-box">
                  <Search size={14} aria-hidden="true" />
                  <input className="input" value={marketQuery} onChange={(e) => setMarketQuery(e.target.value)} placeholder="搜索插件名称、描述、作者或分类…" aria-label="搜索插件目录" />
                </div>
                {marketQuery && <button type="button" className="btn ghost small" onClick={() => setMarketQuery("")}>清除</button>}
              </div>
              {(market?.plugins || []).some((p) => p.installed) && (
                <details className="plugin-mcp-status" open>
                  <summary><span>已安装插件与 MCP 状态</span><small className="muted">{(market?.plugins || []).filter((p) => p.installed).length} 个已安装 · 权限清单与运行状态</small></summary>
                  <div className="plugin-mcp-list">
                    {(market?.plugins || []).filter((p) => p.installed).map((p) => (
                      <div className="plugin-mcp-row" key={`${p.source_id}:${p.name}`}>
                        <div className="plugin-mcp-main"><b>{p.title || p.name}</b><span className="small muted mono">{p.name} · v{p.installed_version || p.version} · 来源 {p.source_name || "目录"}</span></div>
                        <div className="plugin-perm-row">
                          {(p.permission_keys || []).length > 0 ? p.permission_keys!.map((k) => <span className="plugin-perm-chip" key={k}>{k}</span>) : <span className="small muted">未声明权限（按包内 mcp.json 检测）</span>}
                        </div>
                        <span className="badge accent">已安装{p.update_available ? ` · 可更新到 v${p.version}` : ""}</span>
                      </div>
                    ))}
                  </div>
                </details>
              )}

              {sourceOpen && (
                <div className="card plugin-source-form" aria-label="添加插件目录源">
                  <div className="plugin-source-form-grid">
                    <label className="market-field">
                      <span>目录名称（可选）</span>
                      <input className="input" value={sourceName} maxLength={40} placeholder="例如：社区插件目录" onChange={(e) => setSourceName(e.target.value)} />
                    </label>
                    <label className="market-field plugin-source-url-field">
                      <span>目录 JSON 地址 <b>*</b></span>
                      <input className="input" value={sourceUrl} placeholder="https://example.com/plugins.json" onChange={(e) => setSourceUrl(e.target.value)} />
                    </label>
                    <label className="market-field plugin-source-key-field">
                      <span>目录公钥（可选，Ed25519 base64）</span>
                      <input className="input" value={sourceKey} placeholder="填写后所有条目必须通过签名校验" onChange={(e) => setSourceKey(e.target.value)} />
                    </label>
                  </div>
                  <p className="small muted" style={{ margin: "6px 0 0" }}>目录是公开的 JSON 文档，包含插件名称、描述、作者、版本、兼容版本、分类、截图、下载地址与 <code>sha256</code> 校验和；配置公钥后还会强制校验 Ed25519 签名。只允许公网 http/https 地址。移除目录源不会卸载已安装插件，断网也不影响已安装插件运行。</p>
                  {sourceErr && <div className="small" style={{ color: "var(--danger)", marginTop: 8 }} role="alert">{sourceErr}</div>}
                  <div className="row" style={{ marginTop: 10 }}>
                    <button type="button" className="btn primary small" disabled={sourceSaving} onClick={() => void addSource()}>{sourceSaving ? "添加中…" : "添加目录源"}</button>
                    <button type="button" className="btn ghost small" onClick={() => { setSourceOpen(false); setSourceErr("") }}>取消</button>
                  </div>
                </div>
              )}

              {marketErr && <div className="spec-error spec-error-row" role="alert"><span>{marketErr}</span><button type="button" className="btn small" onClick={() => void loadMarket()}>重试</button></div>}
              {market?.errors && market.errors.length > 0 && <div className="spec-notice warn">部分目录暂时无法读取（已安装插件不受影响）：{market.errors.join("；")}</div>}

              {(market?.sources?.length || 0) > 0 && (
                <div className="plugin-source-list" aria-label="已添加的目录源">
                  {market!.sources.map((src) => (
                    <div className="plugin-source-item" key={src.id}>
                      <div className="plugin-source-main">
                        <span className="plugin-source-name">{src.name}</span>
                        <span className="small muted plugin-source-url">{src.url}</span>
                        {src.public_key_set && <span className="badge accent"><ShieldCheck size={11} /> 已配置签名公钥</span>}
                        {src.error ? <span className="badge danger">读取失败</span> : <span className="badge">{src.plugin_count} 个插件</span>}
                      </div>
                      <button type="button" className="x" onClick={() => void removeSource(src)} title="移除目录源" aria-label={`移除目录源 ${src.name}`}><Trash2 size={15} /></button>
                    </div>
                  ))}
                </div>
              )}

              {marketLoading && !market && <div className="spec-loading"><span className="spinner" aria-hidden="true" /> 正在读取插件目录…</div>}

              {(market?.sources?.length || 0) === 0 && !marketLoading && (
                <div className="market-empty plugin-market-empty">
                  <div>
                    <b>还没有添加插件目录</b>
                    <p className="small muted">添加一个远程目录 JSON，就能直接浏览、安装和更新遵循 Agent Plugins 1.0 的插件包；本地已安装的插件和专项不依赖目录，离线照常运行。</p>
                  </div>
                  <button type="button" className="btn primary small" onClick={() => { setSourceOpen(true); setSourceErr("") }}><Plus size={15} /> 添加目录源</button>
                </div>
              )}

              {(market?.plugins?.length || 0) > 0 && (() => {
                const q = marketQuery.trim().toLowerCase()
                const filtered = market!.plugins.filter((p) => !q || [p.name, p.title, p.description, p.author, p.category].some((v) => (v || "").toLowerCase().includes(q)))
                if (filtered.length === 0) return <div className="market-empty"><div><b>没有匹配「{marketQuery}」的插件</b><p className="small muted">换个关键词，或清空搜索查看全部插件。</p></div><button type="button" className="btn small" onClick={() => setMarketQuery("")}>清空搜索</button></div>
                return (
                <div className="spec-grid plugin-catalog-grid">
                  {filtered.map((p) => {
                    const key = `${p.source_id}:${p.name}`
                    const busy = installingKey === key
                    const perms = p.permission_keys || []
                    return (
                      <article className="spec-card plugin-catalog-card" key={key}>
                        <div className="plugin-catalog-top">
                          <div className="plugin-catalog-title">
                            <h3>{p.title || p.name}</h3>
                            <div className="small muted"><span className="mono">{p.name}</span> · v{p.version}{p.author ? ` · ${p.author}` : ""}</div>
                          </div>
                          <div className="plugin-catalog-badges">
                            {p.installed && <span className="badge accent">已安装 {p.installed_version ? `v${p.installed_version}` : ""}</span>}
                            {p.update_available && <span className="badge warn">可更新</span>}
                          </div>
                        </div>
                        <p>{p.description || "（目录没有填写描述）"}</p>
                        <div className="small muted plugin-catalog-meta">
                          <span>来源：{p.source_name || "目录"}</span>
                          {p.category && <span>分类：{p.category}</span>}
                          {p.compatible_version && <span>兼容：{p.compatible_version}</span>}
                        </div>
                        <div className="plugin-perm-row" aria-label="插件权限">
                          <span className="small muted">声明权限：</span>
                          {perms.length > 0 ? perms.map((label) => <span className="plugin-perm-chip" key={label}>{label}</span>) : <span className="small muted">未声明，安装时按包内容检测并确认</span>}
                        </div>
                        {!p.compatible && <div className="plugin-incompatible small">当前版本不兼容：{p.compatibility_message || "需要升级 Badseed"}</div>}
                        <div className="plugin-card-actions">
                          {p.installed && !p.update_available && (
                            <button type="button" className="btn primary small" onClick={() => onOpenCustom(p.name)}>打开插件 <ArrowRight size={14} /></button>
                          )}
                          {p.compatible && !p.installed && (
                            <button type="button" className="btn primary small" disabled={!!installingKey} onClick={() => void installFromMarket(p)}>{busy ? "安装中…" : `安装 v${p.version}`}</button>
                          )}
                          {p.compatible && p.installed && p.update_available && (
                            <button type="button" className="btn primary small" disabled={!!installingKey} onClick={() => void installFromMarket(p)}>{busy ? "升级中…" : `更新到 v${p.version}`}</button>
                          )}
                          {p.installed && (
                            <button type="button" className="btn small" disabled={!!installingKey} onClick={() => void uninstallFromMarket(p.name, p.title || p.name)}><Trash2 size={14} /> 卸载</button>
                          )}
                        </div>
                      </article>
                    )
                  })}
                </div>
                )
              })()}
            </section>

            <section aria-label="我的专项">
              <div className="spec-section-title"><span>我的专项</span><small>{custom.length} 个 · 由你自定义或导入</small></div>
              {custom.length === 0 ? (
                <div className="market-empty">
                  <div>
                    <b>还没有自定义专项</b>
                    <p className="small muted">从模板开始，一分钟做一个自己的专项；也可以导入别人分享的 Agent Plugins 包。</p>
                    <div className="market-templates">
                      {templates.map((t) => (
                        <button type="button" key={t.name} className="chip" onClick={() => applyTemplate(t)} title={t.tagline}>用模板：{t.title}</button>
                      ))}
                    </div>
                  </div>
                  <button type="button" className="btn primary small" onClick={() => openEditor()}><Plus size={15} /> 创建专项</button>
                </div>
              ) : (
                <div className="spec-grid market-custom-grid">
                  {custom.map((s) => (
                    <article key={s.id} className="spec-card live market-card" style={{ ["--spec-accent" as any]: s.accent || "#2F6B4F" }}>
                      <div className="spec-live-main">
                        <div className="spec-card-top">
                          <span className="spec-icon"><SpecIcon icon={s.icon} size={23} /></span>
                          <span className="spec-pill live"><span className="spec-dot" /> {s.mcp_count ? `含 ${s.mcp_count} 个 MCP` : "自定义"}</span>
                        </div>
                        <h3>{s.name}</h3>
                        <p>{s.tagline}</p>
                        {s.steps && s.steps.length > 0 && (
                          <div className="spec-steps-inline">{s.steps.slice(0, 4).map((st, i) => <span key={st}>{i > 0 && <i>·</i>}{st}</span>)}</div>
                        )}
                        <div className="market-card-actions">
                          <button type="button" className="btn primary spec-open" onClick={() => onOpenCustom(s.id)}>打开{s.name} <ArrowRight size={15} /></button>
                          <button type="button" className="btn small" onClick={() => void editCustom(s.id)} title="编辑专项"><Pencil size={14} /> 编辑</button>
                          <button type="button" className="btn small" onClick={() => void exportCustom(s.id)} title="导出为标准 Agent Plugins 包"><Download size={14} /> 导出</button>
                          <button type="button" className="btn small" onClick={() => void removeCustom(s.id, s.name)} title="删除专项"><Trash2 size={14} /> 删除</button>
                        </div>
                      </div>
                      <div className="spec-live-side market-meta">
                        <div className="spec-flow-title">标准包结构</div>
                        <div className="small muted market-package-tree">
                          <span>plugin.json</span>
                          <span>skills/{s.skill || s.id}/SKILL.md</span>
                          {s.mcp_count ? <span>mcp.json（{s.mcp_count} 个服务）</span> : null}
                        </div>
                        <div className="small muted">版本 {s.version || "1.0.0"} · 可导出分享给支持 Agent Plugins 的客户端</div>
                        {s.permission_keys && s.permission_keys.length > 0 && <div className="small muted">权限：{s.permission_keys.join("、")}</div>}
                      </div>
                    </article>
                  ))}
                </div>
              )}
            </section>

            <section aria-label="精选专项">
              <div className="spec-section-title"><span>精选专项</span><small>{live.length} 个 · 平台打磨好的完整工作流</small></div>
              <div className="spec-grid">
                {live.map((s) => (
                  <article key={s.id} className="spec-card live" style={{ ["--spec-accent" as any]: s.accent || "#2F6B4F" }}>
                    <div className="spec-live-main">
                      <div className="spec-card-top">
                        <span className="spec-icon"><SpecIcon icon={s.icon} size={23} /></span>
                        <span className="spec-pill live"><span className="spec-dot" /> 已开放</span>
                      </div>
                      <h3>{s.name}</h3>
                      <p>{s.tagline}</p>
                      {(SPEC_BENEFITS[s.id] || s.base_capabilities || []).length > 0 && (
                        <div className="spec-caps" aria-label="主要能力">
                          {(SPEC_BENEFITS[s.id] || (s.base_capabilities || []).slice(0, 4)).map((c) => <span key={c}>{c}</span>)}
                        </div>
                      )}
                      <button type="button" className="btn primary spec-open" onClick={() => {
                        if (s.id === "project-checkup") onOpenCheckup()
                        else if (s.id === "material-research") onOpenResearch()
                        else onOpenExam()
                      }}>
                        打开{s.name} <ArrowRight size={15} />
                      </button>
                    </div>
                    {s.steps && s.steps.length > 0 && (
                      <div className="spec-live-side">
                        <div className="spec-flow-title">一条完整工作流</div>
                        <ol className="spec-flow">
                          {s.steps.map((step, i) => (
                            <li key={step}><span>{i + 1}</span>{step}</li>
                          ))}
                        </ol>
                      </div>
                    )}
                  </article>
                ))}
                {live.length === 0 && !err && <div className="spec-empty">暂时还没有开放的专项。</div>}
              </div>
            </section>

            {soon.length > 0 && (
              <section aria-label="更多工作流">
                <div className="spec-section-title"><span>更多工作流</span><small>由工作区智能体与对话引擎驱动，现在就能用</small></div>
                <div className="spec-grid soon-grid">
                  {soon.map((s) => (
                    <article key={s.id} className="spec-card soon">
                      <div className="spec-card-top">
                        <span className="spec-icon"><SpecIcon icon={s.icon} /></span>
                        <span className="spec-pill soon">实验入口</span>
                      </div>
                      <h3>{s.name}</h3>
                      <p>{s.tagline}</p>
                      {s.steps && s.steps.length > 0 && (
                        <div className="spec-steps-inline">
                          {s.steps.map((step, i) => <span key={step}>{i > 0 && <i>·</i>}{step}</span>)}
                        </div>
                      )}
                      {s.id === "project-checkup" && (
                        <button type="button" className="btn small spec-try" onClick={() => onOpenAgent(PROJECT_CHECKUP_PROMPT)}>用工作区智能体体检 <ArrowRight size={14} /></button>
                      )}
                      {s.id === "material-research" && (
                        <button type="button" className="btn small spec-try" onClick={() => onOpenChat(MATERIAL_RESEARCH_PROMPT)}>开始资料调研 <ArrowRight size={14} /></button>
                      )}
                    </article>
                  ))}
                </div>
              </section>
            )}

            <div className="spec-principle">
              <Sparkles size={16} aria-hidden="true" />
              <span>专项只负责“这一类工作”：数据存在自己的批改任务或任务中心里，每一步都能回看、能修改、能导出。</span>
            </div>
          </>
        )}
      </div>
    </div>
  )
}
