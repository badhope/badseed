import { useCallback, useEffect, useState } from "react"
import { AlertTriangle, Check, Loader2, Monitor, RefreshCw, Smartphone, Unplug } from "lucide-react"
import { api } from "../api"

type PairingInfo = {
  token?: string
  workspace?: string
  device_name?: string
  status?: "waiting" | "requested" | "approved" | "rejected" | string
  expires_at?: number
}

function pairErr(e: unknown, fallback: string): string {
  return (e as { message?: string })?.message || fallback
}

/** 移动端远控配对三段式：选择电脑 → 等待电脑审批 → 已连接进入任务首页。 */
export function RemotePair() {
  const token = new URLSearchParams(window.location.search).get("pair") || ""
  const [info, setInfo] = useState<PairingInfo | null>(null)
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState("")
  const [busy, setBusy] = useState(false)
  const [disconnected, setDisconnected] = useState(false)
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000))

  const load = useCallback(async (silent = false) => {
    if (!token) { setLoading(false); return }
    if (!silent) setLoading(true)
    try {
      const d = await api<{ pairing: PairingInfo }>(`/api/remote/pairing/${encodeURIComponent(token)}`)
      setInfo(d.pairing)
      setErr("")
    } catch (e: unknown) {
      if (!silent) setErr(pairErr(e, "读取配对信息失败"))
    } finally { if (!silent) setLoading(false) }
  }, [token])

  useEffect(() => { void load() }, [load])
  useEffect(() => {
    const t = window.setInterval(() => setNow(Math.floor(Date.now() / 1000)), 1000)
    return () => window.clearInterval(t)
  }, [])
  useEffect(() => {
    if (!token || info?.status !== "requested") return
    const t = window.setInterval(() => { void load(true) }, 2000)
    return () => window.clearInterval(t)
  }, [token, info?.status, load])

  const status = info?.status || "waiting"
  const left = Math.max(0, (info?.expires_at || 0) - now)
  const expired = !loading && !err && !!info?.expires_at && left <= 0 && status !== "approved"

  async function requestPair() {
    setBusy(true); setErr("")
    try {
      const platform = /iphone|ipad|android/i.test(navigator.userAgent) ? "手机" : "移动设备"
      const d = await api<{ pairing: PairingInfo }>(`/api/remote/pairing/${encodeURIComponent(token)}/request`, {
        method: "POST",
        body: JSON.stringify({ device_name: `${platform} · ${navigator.platform || "Web"}` }),
      })
      setInfo(d.pairing)
    } catch (e: unknown) { setErr(pairErr(e, "发起配对请求失败")) }
    finally { setBusy(false) }
  }

  async function disconnect() {
    setBusy(true); setErr("")
    try {
      await api(`/api/remote/pairing/${encodeURIComponent(token)}/reject`, { method: "POST", body: "{}" })
      setDisconnected(true)
    } catch (e: unknown) { setErr(pairErr(e, "断开连接失败")) }
    finally { setBusy(false) }
  }

  if (!token) {
    return (
      <div className="page remote-pair-wrap"><div className="card remote-pair-card">
        <div className="remote-pair-icon"><AlertTriangle size={22} /></div>
        <h2>缺少配对令牌</h2>
        <p className="muted">请回到电脑端的「工具 → 远程工作区」，点击「生成扫码配对」后重新扫描二维码。</p>
        <button type="button" className="btn primary" onClick={() => { window.location.href = "/" }}>返回任务首页</button>
      </div></div>
    )
  }

  if (loading) {
    return <div className="page remote-pair-wrap"><div className="card remote-pair-card"><Loader2 size={22} className="spin" /><p className="muted">正在读取配对信息…</p></div></div>
  }

  if (err) {
    return (
      <div className="page remote-pair-wrap"><div className="card remote-pair-card">
        <div className="remote-pair-icon warn"><AlertTriangle size={22} /></div>
        <h2>配对不可用</h2>
        <p className="muted">{err}</p>
        <button type="button" className="btn" onClick={() => { window.location.href = "/" }}>返回任务首页</button>
      </div></div>
    )
  }

  if (disconnected) {
    return (
      <div className="page remote-pair-wrap"><div className="card remote-pair-card">
        <div className="remote-pair-icon"><Unplug size={22} /></div>
        <h2>已断开远控连接</h2>
        <p className="muted">本次配对已作废；如需再次连接，请在电脑端重新生成二维码。</p>
        <button type="button" className="btn primary" onClick={() => { window.location.href = "/" }}>返回任务首页</button>
      </div></div>
    )
  }

  if (expired) {
    return (
      <div className="page remote-pair-wrap"><div className="card remote-pair-card">
        <div className="remote-pair-icon warn"><AlertTriangle size={22} /></div>
        <h2>二维码已过期</h2>
        <p className="muted">配对令牌有效期 10 分钟；请在电脑端重新点击「生成扫码配对」后再扫描。</p>
        <button type="button" className="btn" onClick={() => { window.location.href = "/" }}>返回任务首页</button>
      </div></div>
    )
  }

  if (status === "approved") {
    return (
      <div className="page remote-pair-wrap">
        <div className="card remote-pair-card">
          <div className="remote-pair-steps" aria-label="配对步骤">
            <span className="done"><Check size={12} /> 选择电脑</span><i /><span className="done"><Check size={12} /> 电脑确认</span><i /><span className="on">3 已连接</span>
          </div>
          <div className="remote-pair-icon ok"><Check size={24} /></div>
          <h2>已连接这台电脑</h2>
          <p className="muted">工作区：<b>{info?.workspace || "主工作区"}</b>{info?.device_name ? ` · 设备：${info.device_name}` : ""}</p>
          <button type="button" className="btn primary remote-pair-main-btn" onClick={() => { window.location.href = "/" }}>进入任务首页</button>
          <button type="button" className="btn ghost" disabled={busy} onClick={() => void disconnect()}>{busy ? "断开中…" : "断开这次配对"}</button>
        </div>
      </div>
    )
  }

  if (status === "requested") {
    return (
      <div className="page remote-pair-wrap">
        <div className="card remote-pair-card">
          <div className="remote-pair-steps" aria-label="配对步骤">
            <span className="done"><Check size={12} /> 选择电脑</span><i /><span className="on">2 等待电脑确认</span><i /><span>3 远程会话</span>
          </div>
          <div className="remote-pair-icon wait"><Loader2 size={24} className="spin" /></div>
          <h2>等待电脑端确认</h2>
          <p className="muted">已向 <b>{info?.workspace || "主工作区"}</b> 发送连接请求（设备：{info?.device_name || "移动设备"}）。请回到电脑端「远程工作区」点击「允许连接」，本页会自动进入下一步。</p>
          <p className="small muted">剩余有效时间：{Math.floor(left / 60)} 分 {left % 60} 秒</p>
          <button type="button" className="btn ghost" onClick={() => void load()}><RefreshCw size={14} /> 刷新状态</button>
        </div>
      </div>
    )
  }

  return (
    <div className="page remote-pair-wrap">
      <div className="card remote-pair-card">
        <div className="remote-pair-steps" aria-label="配对步骤">
          <span className="on">1 选择电脑</span><i /><span>2 电脑确认</span><i /><span>3 远程会话</span>
        </div>
        <div className="remote-pair-icon"><Smartphone size={22} /></div>
        <h2>选择要连接的电脑</h2>
        <p className="muted">扫描二维码后，在下面选择这台电脑并请求配对；电脑端允许后即可进入任务首页继续会话。</p>
        <div className="remote-pair-device">
          <span className="remote-pair-device-ic"><Monitor size={18} /></span>
          <div>
            <b>Badseed 电脑端</b>
            <span className="small muted">工作区：{info?.workspace || "主工作区"} · 在线</span>
          </div>
          <span className="remote-pair-online">可连接</span>
        </div>
        {err && <div className="error-bar" role="alert">{err}</div>}
        <button type="button" className="btn primary remote-pair-main-btn" disabled={busy} onClick={() => void requestPair()}>{busy ? "正在发送请求…" : "连接这台电脑"}</button>
        <p className="small muted">配对码 {info?.token ? String(info.token).slice(0, 6).toUpperCase() : "—"} · 有效期至 {info?.expires_at ? new Date(info.expires_at * 1000).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" }) : "—"}</p>
      </div>
    </div>
  )
}
