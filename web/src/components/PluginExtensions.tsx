import { useEffect, useState } from "react"
import { Check, Copy, KeyRound, Plug, Server } from "lucide-react"
import { api } from "../api"

type JSONSchema = {
  type?: string
  title?: string
  description?: string
  default?: any
  enum?: any[]
  format?: string
  items?: JSONSchema
  properties?: Record<string, JSONSchema>
  required?: string[]
  [key: string]: any
}

type PluginConfig = {
  name: string
  title: string
  version?: string
  description?: string
  config_schema: JSONSchema
  values: Record<string, any>
  updated_at?: number
}

function defaultsFromSchema(schema: JSONSchema): Record<string, any> {
  const out: Record<string, any> = {}
  const props = schema?.properties || {}
  for (const key of Object.keys(props)) {
    const p = props[key] || {}
    if (p.default !== undefined) out[key] = p.default
    else if (p.type === "boolean") out[key] = false
  }
  return out
}

function PluginField({ fieldKey, schema, value, isRequired, onChange }: { fieldKey: string; schema: JSONSchema; value: any; isRequired?: boolean; onChange: (v: any) => void }) {
  const label = schema.title || fieldKey
  const desc = schema.description || ""
  const format = schema.format || ""
  const jsonLike = schema.type === "object" || schema.type === "array"
  const [raw, setRaw] = useState(() => {
    if (!jsonLike) return ""
    try { return JSON.stringify(value ?? (schema.type === "array" ? [] : {}), null, 2) } catch { return "" }
  })
  const [jsonErr, setJsonErr] = useState("")

  if (Array.isArray(schema.enum) && schema.enum.length > 0) {
    return (
      <label className="plugin-config-field">
        <span className="plugin-config-label">{label}{schema.description && <em>{desc}</em>}</span>
        <select className="input" value={value ?? ""} onChange={(e) => onChange(e.target.value)}>
          {!isRequired && <option value="">（使用默认）</option>}
          {schema.enum.map((opt) => <option key={String(opt)} value={String(opt)}>{String(opt)}</option>)}
        </select>
      </label>
    )
  }
  if (schema.type === "boolean") {
    return (
      <label className="plugin-config-field plugin-config-boolean">
        <span className="plugin-config-label">{label}{schema.description && <em>{desc}</em>}</span>
        <button type="button" className={`chip ${value ? "on" : ""}`} aria-pressed={!!value} onClick={() => onChange(!value)}>
          {value ? "已开启" : "已关闭"}
        </button>
      </label>
    )
  }
  if (jsonLike) {
    const commit = (text: string) => {
      setRaw(text)
      try {
        const parsed = JSON.parse(text || (schema.type === "array" ? "[]" : "{}"))
        setJsonErr("")
        onChange(parsed)
      } catch { setJsonErr("请输入合法的 JSON") }
    }
    return (
      <label className="plugin-config-field plugin-config-wide">
        <span className="plugin-config-label">{label}{schema.description && <em>{desc}</em>}</span>
        <textarea className="input plugin-config-json" rows={3} spellCheck={false} value={raw} onChange={(e) => commit(e.target.value)} />
        {jsonErr && <span className="plugin-config-err" role="alert">{jsonErr}</span>}
      </label>
    )
  }
  if (schema.type === "integer" || schema.type === "number") {
    const str = value === undefined || value === null ? "" : String(value)
    return (
      <label className="plugin-config-field">
        <span className="plugin-config-label">{label}{schema.description && <em>{desc}</em>}</span>
        <input className="input" type="number" step={schema.type === "integer" ? 1 : "any"} value={str} placeholder={schema.default !== undefined ? String(schema.default) : ""}
          onChange={(e) => {
            const t = e.target.value
            if (t === "") { onChange(undefined); return }
            const n = Number(t)
            onChange(Number.isFinite(n) ? n : t)
          }} />
      </label>
    )
  }
  const isPassword = format === "password" || schema["x-secret"] === true
  return (
    <label className="plugin-config-field">
      <span className="plugin-config-label">{label}{schema.description && <em>{desc}</em>}</span>
      <input className="input" type={isPassword ? "password" : "text"} autoComplete={isPassword ? "new-password" : "off"}
        value={value === undefined || value === null ? "" : String(value)} placeholder={schema.default !== undefined ? String(schema.default) : ""}
        onChange={(e) => onChange(e.target.value)} />
    </label>
  )
}

/** 设置页里的插件配置表单：读取插件声明的 config_schema 自动渲染并保存到插件数据目录。 */
export function PluginConfigsPanel() {
  const [plugins, setPlugins] = useState<PluginConfig[]>([])
  const [drafts, setDrafts] = useState<Record<string, Record<string, any>>>({})
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState("")
  const [msg, setMsg] = useState("")
  const [err, setErr] = useState("")

  async function load() {
    setErr("")
    setLoading(true)
    try {
      const d = await api<{ plugins: PluginConfig[] }>("/api/plugin-configs")
      const list = d.plugins || []
      setPlugins(list)
      const next: Record<string, Record<string, any>> = {}
      for (const p of list) next[p.name] = { ...defaultsFromSchema(p.config_schema), ...(p.values || {}) }
      setDrafts(next)
    } catch (e: any) {
      setErr(e?.message || "加载插件配置失败")
    } finally {
      setLoading(false)
    }
  }
  useEffect(() => { void load() /* eslint-disable-next-line react-hooks/exhaustive-deps */ }, [])

  async function save(p: PluginConfig) {
    const values = drafts[p.name] || {}
    // JSON Schema 中空字符串对可选字符串字段通常不合法；未填写且无默认值的可选字段直接省略。
    const cleaned: Record<string, any> = {}
    const required = new Set(p.config_schema?.required || [])
    for (const [k, v] of Object.entries(values)) {
      if (v === undefined) continue
      if (v === "" && !required.has(k)) continue
      cleaned[k] = v
    }
    setSaving(p.name); setMsg(""); setErr("")
    try {
      const d = await api<{ plugin: PluginConfig }>(`/api/plugin-configs/${encodeURIComponent(p.name)}`, { method: "PUT", body: JSON.stringify({ values: cleaned }) })
      const saved = d.plugin
      if (saved) {
        setPlugins((list) => list.map((x) => x.name === p.name ? saved : x))
        setDrafts((map) => ({ ...map, [p.name]: { ...defaultsFromSchema(saved.config_schema), ...(saved.values || {}) } }))
      }
      setMsg(`已保存「${p.title || p.name}」的配置；下次启动 MCP / 运行插件时生效。`)
    } catch (e: any) {
      setErr(e?.message || "保存插件配置失败")
    } finally {
      setSaving("")
    }
  }

  if (loading) return <div className="card plugin-config-card"><div className="small muted">正在读取插件配置…</div></div>
  if (!plugins.length && !err) return null
  return (
    <div className="card plugin-config-card" id="plugin-config-card">
      <div className="spread" style={{ alignItems: "flex-start", gap: 12 }}>
        <div>
          <h3><Plug size={16} style={{ verticalAlign: "-2px", marginRight: 6 }} />插件配置</h3>
          <p className="small muted" style={{ marginTop: 0 }}>安装了声明 <code>config_schema</code> 的 Agent Plugins 后，配置项会自动出现在这里；保存的值可用于 <code>mcp.json</code> 的 <code>${"{config.key}"}</code> 占位符。</p>
        </div>
        <button type="button" className="btn ghost small" onClick={() => void load()}>刷新</button>
      </div>
      {msg && <div className="small" style={{ color: "var(--ok)", marginBottom: 8 }} role="status">{msg}</div>}
      {err && <div className="error-bar" style={{ display: "flex", gap: 10, alignItems: "center", flexWrap: "wrap" }}><span>{err}</span><button type="button" className="btn ghost small" onClick={() => void load()}>重试</button></div>}
      {plugins.map((p) => {
        const props = p.config_schema?.properties || {}
        const keys = Object.keys(props)
        const required = new Set(p.config_schema?.required || [])
        const draft = drafts[p.name] || {}
        return (
          <div className="plugin-config-item" key={p.name}>
            <div className="plugin-config-head">
              <div>
                <strong>{p.title || p.name}</strong>
                <span className="small muted"> · {p.name}{p.version ? ` · v${p.version}` : ""}</span>
                {p.description && <div className="small muted">{p.description}</div>}
              </div>
              {p.updated_at ? <span className="small muted">上次保存 {new Date(p.updated_at * 1000).toLocaleString("zh-CN")}</span> : null}
            </div>
            {keys.length === 0 ? <div className="small muted">这个插件的 Schema 没有声明具体字段。</div> : (
              <div className="plugin-config-grid">
                {keys.map((k) => {
                  const schema = props[k] || {}
                  return (
                    <div key={k} className={(schema.type === "object" || schema.type === "array") ? "plugin-config-cell-wide" : ""}>
                      <PluginField fieldKey={k} schema={schema} isRequired={required.has(k)} value={draft[k]} onChange={(v) => {
                        setDrafts((map) => ({ ...map, [p.name]: { ...(map[p.name] || {}), [k]: v } }))
                      }} />
                    </div>
                  )
                })}
              </div>
            )}
            <div className="row" style={{ marginTop: 10, alignItems: "center" }}>
              <button type="button" className="btn primary small" disabled={saving === p.name} onClick={() => void save(p)}>{saving === p.name ? "保存中…" : "保存配置"}</button>
              <span className="small muted">配置仅保存到当前账号的插件数据目录，不会写入公开仓库。</span>
            </div>
          </div>
        )
      })}
    </div>
  )
}

/** 设置页的 Badseed MCP Server 接入说明卡。 */
export function McpAccessCard() {
  const [copied, setCopied] = useState(false)
  const endpoint = typeof window !== "undefined" ? `${window.location.origin}/api/mcp` : "/api/mcp"
  async function copy() {
    try {
      await navigator.clipboard.writeText(endpoint)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    } catch { /* 剪贴板不可用时保留可见地址 */ }
  }
  return (
    <div className="card mcp-access-card" id="mcp-access-card">
      <h3><Server size={16} style={{ verticalAlign: "-2px", marginRight: 6 }} />Badseed 作为 MCP Server</h3>
      <p className="small muted" style={{ marginTop: 0 }}>外部 MCP 客户端（如支持 Streamable HTTP 的桌面客户端或脚本）可以通过令牌访问工作区与任务查询；沿用现有 API 令牌鉴权与审计。</p>
      <div className="mcp-endpoint-row">
        <code className="mcp-endpoint">{endpoint}</code>
        <button type="button" className="btn small" onClick={() => void copy()}>{copied ? <><Check size={14} /> 已复制</> : <><Copy size={14} /> 复制地址</>}</button>
      </div>
      <div className="mcp-hints">
        <div><KeyRound size={14} /><span>协议 <b>Streamable HTTP</b>；请求头 <code>Authorization: Bearer bsk_…</code>，请在「账户与令牌」创建 API 令牌。</span></div>
        <div><Plug size={14} /><span><b>只读令牌</b>（read / tasks 可调用 <code>workspace_list</code>、<code>workspace_read</code>、<code>task_list</code>、<code>task_get</code>、<code>skill_list</code>）；<code>workspace_write</code> 只允许 <b>full</b> 令牌，并记录审计日志。</span></div>
      </div>
    </div>
  )
}
