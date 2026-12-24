import { useEffect, useRef, useState } from "react"
import { ArrowRight, BookOpen, ClipboardCheck, Download, GraduationCap, Pencil, Plus, Sparkles, Activity, Trash2, Upload } from "lucide-react"
import { api, apiBlob } from "../api"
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
}

type Template = { name: string; title: string; tagline: string; prompt: string }
type EditorState = { name: string; title: string; tagline: string; stepsText: string; prompt: string; mcpJson: string; editing: boolean; icon: string }
type MarketResp = { specialties: Specialty[]; templates?: Template[]; custom_count?: number; warnings?: string[] }

const EMPTY_EDITOR: EditorState = { name: "", title: "", tagline: "", stepsText: "收集输入\n执行任务\n整理结果", prompt: "", mcpJson: "", editing: false, icon: "sparkles" }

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

  async function refresh() {
    try {
      const d = await api<MarketResp>("/api/specialty-market")
      setList(d.specialties || [])
      setTemplates(d.templates || [])
      setWarnings(d.warnings || [])
    } catch { /* 保留当前列表 */ }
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
      openEditor({
        name: p.name || name, title: p.title || "", tagline: p.tagline || "", stepsText: steps.join("\n"),
        prompt: p.prompt || "", mcpJson: p.mcp_json || "", editing: true, icon: p.icon || "sparkles",
      })
    } catch (e: any) {
      setErr(e?.message || "读取专项详情失败")
    }
  }

  function useTemplate(t: Template) {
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
      const body = {
        name: editor.name.trim(), title: editor.title.trim(), tagline: editor.tagline.trim(), description: editor.tagline.trim() || editor.title.trim(),
        icon: editor.icon, accent: editor.icon === "book" ? "#59628c" : editor.icon === "pulse" ? "#32605b" : "#9a4d32",
        steps: stepLines,
        prompt: editor.prompt.trim(), mcp_json: editor.mcpJson.trim(),
      }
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
            <section aria-label="我的专项">
              <div className="spec-section-title"><span>我的专项</span><small>{custom.length} 个 · 由你自定义或导入</small></div>
              {custom.length === 0 ? (
                <div className="market-empty">
                  <div>
                    <b>还没有自定义专项</b>
                    <p className="small muted">从模板开始，一分钟做一个自己的专项；也可以导入别人分享的 Agent Plugins 包。</p>
                    <div className="market-templates">
                      {templates.map((t) => (
                        <button type="button" key={t.name} className="chip" onClick={() => useTemplate(t)} title={t.tagline}>用模板：{t.title}</button>
                      ))}
                    </div>
                  </div>
                  <button type="button" className="btn primary small" onClick={() => openEditor()}><Plus size={15} /> 创建专项</button>
                </div>
              ) : (
                <div className="spec-grid market-custom-grid">
                  {custom.map((s) => (
                    <article key={s.id} className="spec-card live market-card" style={{ ["--spec-accent" as any]: s.accent || "#9a4d32" }}>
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
                  <article key={s.id} className="spec-card live" style={{ ["--spec-accent" as any]: s.accent || "#9a4d32" }}>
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
