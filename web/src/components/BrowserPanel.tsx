import { useEffect, useRef, useState } from "react"
import { Globe, RefreshCw, ExternalLink, ShieldCheck, AlertTriangle, Play, Pause, RotateCcw, Download, Trash2, History, MousePointer2 } from "lucide-react"
import { api } from "../api"
import { uiConfirm } from "./DialogHost"

type BrowserPolicy = { whitelist_only: boolean; allowed_hosts: string[]; deep_enabled?: boolean; isolate_tabs?: boolean }
type ShotFile = { path: string; size?: number; mod_time?: number }

export function BrowserPolicyCard({ onSaved }: { onSaved?: (p: BrowserPolicy) => void }) {
  const [policy, setPolicy] = useState<BrowserPolicy>({ whitelist_only: false, allowed_hosts: [], deep_enabled: false, isolate_tabs: false })
  const [hostsText, setHostsText] = useState("")
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState("")
  const [err, setErr] = useState("")

  async function load() {
    try {
      const d = await api<{ policy: BrowserPolicy }>("/api/browser/policy")
      const p = d.policy || { whitelist_only: false, allowed_hosts: [], deep_enabled: false, isolate_tabs: false }
      setPolicy(p)
      setHostsText((p.allowed_hosts || []).join("\n"))
      setErr("")
    } catch (e: any) { setErr(e?.message || "读取浏览器策略失败") }
    finally { setLoading(false) }
  }
  useEffect(() => { void load() }, [])

  async function toggleDeep() {
    const last = policy.deep_enabled !== false
    const next = !last
    if (next) {
      const ok = await uiConfirm({
        title: "开启浏览器深度能力？",
        description: "开启后：记录智能体浏览器的导航/点击/标签/下载审计轨迹（用于点击流回放），并开启 browser-output/downloads 下载管理；默认关闭，可随时关闭。所有浏览器调用仍受站点白名单、工作区沙箱与任务审批约束。",
        confirmText: "显式开启",
      })
      if (!ok) return
    }
    setPolicy({ ...policy, deep_enabled: next })
    setMsg("")
  }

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
      const d = await api<{ policy: BrowserPolicy }>("/api/browser/policy", { method: "PUT", body: JSON.stringify({ policy: { whitelist_only: policy.whitelist_only, allowed_hosts: hosts, deep_enabled: !!policy.deep_enabled, isolate_tabs: !!policy.isolate_tabs } }) })
      const p = d.policy || policy
      setPolicy(p); setHostsText((p.allowed_hosts || []).join("\n"))
      setMsg((p.whitelist_only ? `已保存：仅允许 ${p.allowed_hosts.length} 个白名单站点` : "已保存：允许访问任意 http/https 站点") + (p.deep_enabled ? " · 深度能力已开启" : " · 深度能力关闭"))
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
      <div className="browser-deep-opts">
        <label className="browser-deep-toggle">
          <input type="checkbox" checked={!!policy.deep_enabled} onChange={() => void toggleDeep()} disabled={loading} />
          <span><b>深度能力（默认关闭）</b><em>点击流审计与回放、下载管理；开启前需确认</em></span>
        </label>
        <label className="browser-deep-toggle">
          <input type="checkbox" checked={!!policy.isolate_tabs} onChange={(e) => setPolicy({ ...policy, isolate_tabs: e.target.checked })} disabled={loading || !policy.deep_enabled} />
          <span><b>多标签隔离策略</b><em>按项目工作区隔离标签审计、截图与浏览器下载目录</em></span>
        </label>
      </div>
      <div className="browser-policy-ops">
        <button type="button" className="btn small primary" onClick={() => void save()} disabled={busy || loading}>{busy ? "保存中…" : "保存浏览器策略"}</button>
        {msg && <span className="small" role="status">{msg}</span>}
        {err && <span className="small err" role="alert"><AlertTriangle size={12} /> {err}</span>}
      </div>
    </div>
  )
}

/** 工作区浏览器侧栏：Playwright MCP 状态、验收截图与站点白名单策略。 */
type BrowserAuditEvent = { time: number; kind: string; tool: string; url?: string; action?: string; detail?: string; ok: boolean }
type BrowserDownload = { path: string; name: string; size: number; mod_time: number }

function fmtAuditTime(t: number): string {
  try { return new Date(t * 1000).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", second: "2-digit" }) } catch { return "" }
}

function fmtBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

const AUDIT_KIND_LABEL: Record<string, string> = { navigate: "导航", click: "点击", tab: "标签", download: "下载", other: "其它" }

/** 浏览器深度能力面板：点击流逐步回放、下载管理与审计清空。 */
export function BrowserDeepPanel() {
  const [deep, setDeep] = useState(false)
  const [isolate, setIsolate] = useState(false)
  const [events, setEvents] = useState<BrowserAuditEvent[]>([])
  const [downloads, setDownloads] = useState<BrowserDownload[]>([])
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState("")
  const [msg, setMsg] = useState("")
  const [step, setStep] = useState(0)
  const [playing, setPlaying] = useState(false)
  const timerRef = useRef<number | null>(null)

  async function load() {
    setLoading(true); setErr("")
    try {
      const d = await api<{ deep_enabled: boolean; isolate_tabs: boolean; events: BrowserAuditEvent[]; downloads: BrowserDownload[] }>("/api/browser/audit?limit=80")
      setDeep(!!d.deep_enabled); setIsolate(!!d.isolate_tabs); setEvents(d.events || []); setDownloads(d.downloads || [])
      setStep((prev) => Math.min(prev, Math.max(0, (d.events || []).length - 1)))
    } catch (e: any) { setErr(e?.message || "读取浏览器深度数据失败") }
    finally { setLoading(false) }
  }
  useEffect(() => { void load() }, [])
  useEffect(() => {
    if (!playing || events.length === 0) return
    timerRef.current = window.setInterval(() => {
      setStep((prev) => { if (prev >= events.length - 1) { setPlaying(false); return prev } return prev + 1 })
    }, 1100)
    return () => { if (timerRef.current) window.clearInterval(timerRef.current) }
  }, [playing, events.length])

  async function clearAudit() {
    if (!(await uiConfirm({ title: "清空浏览器点击流审计？", description: "审计事件会被清空，已下载的文件不会删除。", confirmText: "清空审计", danger: true }))) return
    try { await api("/api/browser/audit", { method: "DELETE" }); setEvents([]); setStep(0); setPlaying(false); setMsg("已清空审计事件") }
    catch (e: any) { setErr(e?.message || "清空失败") }
  }

  async function removeDownload(d: BrowserDownload) {
    if (!(await uiConfirm({ title: `删除下载文件「${d.name}」？`, description: "只删除 browser-output/downloads 下的这个文件，不可恢复。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/browser/download?path=${encodeURIComponent(d.path)}`, { method: "DELETE" })
      setDownloads((prev) => prev.filter((x) => x.path !== d.path)); setMsg("已删除下载文件")
    } catch (e: any) { setErr(e?.message || "删除失败") }
  }

  const current = events[step]

  return (
    <div className="browser-deep-card">
      <div className="browser-panel-head">
        <div className="browser-panel-title"><History size={14} aria-hidden="true" /> 点击流回放与下载管理</div>
        <button type="button" className="btn small ghost" onClick={() => void load()} disabled={loading}><RefreshCw size={13} /> 刷新</button>
      </div>
      {err && <div className="panel-err" role="alert"><AlertTriangle size={13} /> {err}</div>}
      {msg && <div className="small muted" role="status">{msg}</div>}
      {!deep ? (
        <div className="browser-empty">深度能力默认关闭。开启方式：在上方「站点访问白名单」勾选「深度能力」并保存，随后智能体的浏览器导航/点击/标签/下载调用会记录审计轨迹。</div>
      ) : (
        <>
          <div className="browser-deep-status">
            <span className="badge accent">深度能力已开启</span>
            <span className="badge">{isolate ? "多标签隔离：开" : "多标签隔离：关"}</span>
            <span className="small muted">共 {events.length} 条审计 · 下载 {downloads.length} 个</span>
            {events.length > 0 && <button type="button" className="btn small ghost" onClick={() => void clearAudit()}><Trash2 size={12} /> 清空审计</button>}
          </div>
          <div className="browser-replay" aria-label="点击流回放">
            {events.length === 0 ? (
              <div className="small muted browser-replay-empty">还没有审计事件。让智能体在任务里打开网页、点击或截图后再回到这里回放。</div>
            ) : (
              <>
                <div className="browser-replay-controls">
                  <button type="button" className="btn small" onClick={() => setPlaying((v) => !v)} aria-label={playing ? "暂停回放" : "回放点击流"}>{playing ? <><Pause size={12} /> 暂停</> : <><Play size={12} /> 回放</>}</button>
                  <button type="button" className="btn small ghost" onClick={() => { setPlaying(false); setStep(0) }} title="回到第一步"><RotateCcw size={12} /></button>
                  <button type="button" className="btn small ghost" disabled={step <= 0} onClick={() => { setPlaying(false); setStep((v) => Math.max(0, v - 1)) }}>上一步</button>
                  <button type="button" className="btn small ghost" disabled={step >= events.length - 1} onClick={() => { setPlaying(false); setStep((v) => Math.min(events.length - 1, v + 1)) }}>下一步</button>
                  <span className="small muted">第 {step + 1} / {events.length} 步</span>
                </div>
                <input className="browser-replay-range" type="range" min={0} max={Math.max(0, events.length - 1)} value={step} onChange={(e) => { setPlaying(false); setStep(Number(e.target.value)) }} aria-label="回放步骤" />
                {current && (
                  <div className="browser-replay-current">
                    <span className={`browser-audit-kind k-${current.kind}`}>{current.kind === "click" ? <MousePointer2 size={11} /> : null}{AUDIT_KIND_LABEL[current.kind] || current.kind}</span>
                    <b>{current.url || current.tool}</b>
                    <span className="small muted">{fmtAuditTime(current.time)} · {current.ok ? "成功" : "失败/拦截"}{current.action ? ` · ${current.action}` : ""}</span>
                    {current.detail && <code>{current.detail}</code>}
                  </div>
                )}
                <ol className="browser-audit-list">
                  {events.map((ev, i) => (
                    <li key={`${ev.time}:${i}`} className={i === step ? "on" : ""}>
                      <button type="button" onClick={() => { setPlaying(false); setStep(i) }}>
                        <span className="browser-audit-step">{i + 1}</span>
                        <span className={`browser-audit-kind k-${ev.kind}`}>{AUDIT_KIND_LABEL[ev.kind] || ev.kind}</span>
                        <span className="browser-audit-text">{ev.url || ev.action || ev.detail || ev.tool}</span>
                        <span className="small muted">{fmtAuditTime(ev.time)}</span>
                      </button>
                    </li>
                  ))}
                </ol>
              </>
            )}
          </div>
          <div className="browser-downloads">
            <div className="browser-gallery-head"><b><Download size={12} /> 下载文件（{downloads.length}）</b><span className="small muted">browser-output/downloads</span></div>
            {downloads.length === 0 ? <div className="small muted browser-replay-empty">还没有下载文件。</div> : downloads.map((d) => (
              <div className="browser-download-row" key={d.path}>
                <span className="browser-download-name" title={d.path}>{d.name}</span>
                <span className="small muted">{fmtBytes(d.size)} · {fmtAuditTime(d.mod_time)}</span>
                <a className="btn small ghost" href={`/api/workspace/file?path=${encodeURIComponent(d.path)}&download=1`} download={d.name} title="下载"><Download size={12} /></a>
                <button type="button" className="btn small ghost" onClick={() => void removeDownload(d)} title="删除下载文件" aria-label={`删除 ${d.name}`}><Trash2 size={12} /></button>
              </div>
            ))}
          </div>
        </>
      )}
    </div>
  )
}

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
      <BrowserDeepPanel />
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
