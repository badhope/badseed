import { useEffect, useState } from "react"
import { Globe, RefreshCw, ExternalLink, ShieldCheck, AlertTriangle } from "lucide-react"
import { api } from "../api"
import { uiConfirm } from "./DialogHost"

type BrowserPolicy = { whitelist_only: boolean; allowed_hosts: string[] }
type ShotFile = { path: string; size?: number; mod_time?: number }

export function BrowserPolicyCard({ onSaved }: { onSaved?: (p: BrowserPolicy) => void }) {
  const [policy, setPolicy] = useState<BrowserPolicy>({ whitelist_only: false, allowed_hosts: [] })
  const [hostsText, setHostsText] = useState("")
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState("")
  const [err, setErr] = useState("")

  async function load() {
    try {
      const d = await api<{ policy: BrowserPolicy }>("/api/browser/policy")
      const p = d.policy || { whitelist_only: false, allowed_hosts: [] }
      setPolicy(p)
      setHostsText((p.allowed_hosts || []).join("\n"))
      setErr("")
    } catch (e: any) { setErr(e?.message || "读取浏览器策略失败") }
    finally { setLoading(false) }
  }
  useEffect(() => { void load() }, [])

  async function toggleWhitelist() {
    const next = !policy.whitelist_only
    if (next) {
      const ok = await uiConfirm({
        title: "开启浏览器站点白名单？",
        description: "开启后，智能体的内置 Playwright 浏览器只能访问下方列出的站点；未列出的域名会被后端拦截并返回中文原因。留空则拦截全部网页导航，可随后再添加。",
        confirmText: "开启白名单",
      })
      if (!ok) return
    }
    setPolicy({ ...policy, whitelist_only: next })
    setMsg("")
  }

  async function save() {
    setBusy(true); setErr(""); setMsg("")
    try {
      const hosts = hostsText.split(/[\n,，\s]+/).map((x) => x.trim()).filter(Boolean)
      const d = await api<{ policy: BrowserPolicy }>("/api/browser/policy", { method: "PUT", body: JSON.stringify({ policy: { whitelist_only: policy.whitelist_only, allowed_hosts: hosts } }) })
      const p = d.policy || policy
      setPolicy(p); setHostsText((p.allowed_hosts || []).join("\n"))
      setMsg(p.whitelist_only ? `已保存：仅允许 ${p.allowed_hosts.length} 个白名单站点` : "已保存：允许访问任意 http/https 站点")
      onSaved?.(p)
    } catch (e: any) { setErr(e?.message || "保存浏览器策略失败") }
    finally { setBusy(false) }
  }

  return (
    <div className="browser-policy-card">
      <div className="browser-policy-head">
        <span><ShieldCheck size={14} aria-hidden="true" /> 站点访问白名单</span>
        <button type="button" className={`browser-policy-toggle ${policy.whitelist_only ? "on" : ""}`} onClick={() => void toggleWhitelist()} aria-pressed={policy.whitelist_only} disabled={loading}>
          {policy.whitelist_only ? "仅白名单站点" : "允许任意站点"}
        </button>
      </div>
      <p className="small muted">支持域名、完整 URL 与通配符：<code>example.com</code>、<code>https://docs.example.com</code>、<code>*.badhope.top</code>；每行一个或用逗号分隔，最多 50 个。</p>
      <textarea
        className="input"
        rows={3}
        value={hostsText}
        onChange={(e) => setHostsText(e.target.value)}
        placeholder={"example.com\ndocs.example.com\n*.badhope.top"}
        aria-label="浏览器站点白名单"
        spellCheck={false}
      />
      <div className="browser-policy-ops">
        <button type="button" className="btn small primary" onClick={() => void save()} disabled={busy || loading}>{busy ? "保存中…" : "保存白名单"}</button>
        {msg && <span className="small" role="status">{msg}</span>}
        {err && <span className="small err" role="alert"><AlertTriangle size={12} /> {err}</span>}
      </div>
    </div>
  )
}

/** 工作区浏览器侧栏：Playwright MCP 状态、验收截图与站点白名单策略。 */
export function BrowserPanel() {
  const [shots, setShots] = useState<ShotFile[]>([])
  const [status, setStatus] = useState<{ enabled?: boolean; available?: boolean; error?: string } | null>(null)
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState("")
  const [preview, setPreview] = useState("")

  async function load() {
    setLoading(true); setErr("")
    try {
      const [fd, rd] = await Promise.all([
        api<{ files: ShotFile[] }>("/api/workspace/files").catch(() => ({ files: [] })),
        api<{ browser?: { enabled?: boolean; available?: boolean; error?: string } }>("/api/workspace/runtime").catch(() => ({ browser: null })),
      ])
      const list = (fd.files || []).filter((f) => /^browser-output\//.test(f.path) && /\.(png|jpe?g|webp|gif|svg)$/i.test(f.path)).sort((a, b) => (b.mod_time || 0) - (a.mod_time || 0))
      setShots(list)
      setStatus(rd.browser || null)
    } catch (e: any) { setErr(e?.message || "读取浏览器状态失败") }
    finally { setLoading(false) }
  }
  useEffect(() => { void load() }, [])

  return (
    <div className="browser-panel">
      <div className="browser-panel-head">
        <div className="browser-panel-title"><Globe size={14} aria-hidden="true" /> 内置浏览器（Playwright MCP）</div>
        <button type="button" className="btn small ghost" onClick={() => void load()} disabled={loading}><RefreshCw size={13} /> 刷新</button>
      </div>
      <div className="browser-status-row">
        {status?.available ? <span className="badge accent">浏览器可用</span> : <span className="badge">浏览器 {status?.enabled === false ? "已关闭" : "未安装"}</span>}
        <span className="small muted">智能体可在工作区真实打开网页、点击、输入并截图验收；截图保存到 <code>browser-output/</code>。</span>
        {status?.error && <span className="small err">{status.error}</span>}
      </div>
      {err && <div className="panel-err" role="alert"><AlertTriangle size={13} /> {err}</div>}
      <div className="browser-gallery-head"><b>验收截图（{shots.length}）</b><span className="small muted">点击查看原图</span></div>
      {!loading && shots.length === 0 && (
        <div className="browser-empty">还没有浏览器截图。任务里让智能体打开页面并截图后，会自动出现在这里。</div>
      )}
      <div className="browser-gallery">
        {shots.map((f) => (
          <button type="button" key={f.path} className="browser-shot" onClick={() => setPreview(f.path)} title={f.path}>
            <img src={`/api/workspace/file?path=${encodeURIComponent(f.path)}`} alt={f.path} loading="lazy" />
            <span>{f.path.replace(/^browser-output\//, "")}</span>
          </button>
        ))}
      </div>
      <BrowserPolicyCard />
      {preview && (
        <div className="work-preview browser-preview" role="dialog" aria-modal="true" aria-label="浏览器截图预览">
          <div className="work-preview-inner">
            <div className="work-preview-head">
              <span title={preview}>{preview}</span>
              <div>
                <a className="btn small ghost" href={`/api/workspace/file?path=${encodeURIComponent(preview)}`} target="_blank" rel="noreferrer"><ExternalLink size={12} /> 原图</a>
                <button type="button" className="btn small ghost" onClick={() => setPreview("")}>关闭</button>
              </div>
            </div>
            <img src={`/api/workspace/file?path=${encodeURIComponent(preview)}`} alt={preview} />
          </div>
        </div>
      )}
    </div>
  )
}
