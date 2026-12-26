import { useEffect, useState } from "react"
import QRCode from "qrcode"
import { IconCopy, IconDownload } from "../components/Icons"
import { Markdown } from "../components/Markdown"
import { BrandMark, BrandWord } from "../components/Brand"
import { copyText, downloadText } from "../utils"

type PubMsg = { role: "user" | "assistant"; content: string; model?: string }

export function Shared({ id }: { id: string }) {
  const [data, setData] = useState<{ title: string; messages: PubMsg[]; created_at: number } | null>(null)
  const [err, setErr] = useState("")
  const [copied, setCopied] = useState(false)
  const [needPwd, setNeedPwd] = useState(false)
  const [pwd, setPwd] = useState("")
  const [pwdErr, setPwdErr] = useState("")
  const [loading, setLoading] = useState(true)
  const [qr, setQr] = useState("")
  const [showQR, setShowQR] = useState(false)

  function plainText() {
    if (!data) return ""
    const lines = [`# ${data.title || "一次对话"}`, ""]
    for (const m of data.messages) {
      if (m.role === "user") lines.push("**我**", "", m.content, "")
      else lines.push(`**Badseed${m.model ? "（" + m.model + "）" : ""}**`, "", m.content.replace(/(?:^|\n)::options[ \t]+[^\n]+/g, "").trimEnd(), "")
    }
    lines.push("---", "", "*本对话内容由 AI 生成或辅助生成，仅供参考。*", "")
    return lines.join("\n")
  }

  async function copyAll() {
    const ok = await copyText(plainText())
    if (!ok) return
    setCopied(true); setTimeout(() => setCopied(false), 1600)
  }

  function exportMd() {
    if (!data) return
    downloadText(plainText(), (data.title || "badseed-chat") + ".md")
  }

  async function loadShare(p?: string) {
    setLoading(true); setPwdErr("")
    try {
      const r = await fetch(`/api/share/${id}${p ? `?pwd=${encodeURIComponent(p)}` : ""}`)
      const d = await r.json().catch(() => ({}))
      if (r.status === 401 && d.need_password) { if (p) setPwdErr("密码不对，请重试"); setNeedPwd(true); setLoading(false); return }
      if (!r.ok) { setErr(d.error || "分享不存在"); setLoading(false); return }
      setNeedPwd(false); setData(d)
    } catch { setErr("网络错误，请稍后再试") }
    setLoading(false)
  }

  // eslint-disable-next-line react-hooks/exhaustive-deps -- 仅分享 id 变化时重新读取分享内容，loadShare 每次渲染重建
  useEffect(() => { void loadShare() }, [id])
  useEffect(() => {
    if (!data) return
    QRCode.toDataURL(window.location.href, { width: 360, margin: 2, color: { dark: "#111827", light: "#ffffff" } })
      .then((url) => setQr(url)).catch(() => setQr(""))
  }, [data])

  if (needPwd)
    return (
      <div className="login-wrap">
        <div className="login-card" style={{ textAlign: "center" }}>
          <div className="login-brand" style={{ justifyContent: "center" }}><BrandMark size={32} className="brand-mark" /><BrandWord /></div>
          <p className="login-sub">该分享需要访问密码</p>
          <div className="row" style={{ justifyContent: "center" }}>
            <input className="input" type="password" placeholder="请输入访问密码" value={pwd} onChange={(e) => setPwd(e.target.value)} onKeyDown={(e) => e.key === "Enter" && loadShare(pwd.trim())} style={{ width: 200 }} />
            <button className="btn primary small" onClick={() => { if (!pwd.trim()) { setPwdErr("请输入密码"); return } void loadShare(pwd.trim()) }}>打开</button>
          </div>
          {pwdErr && <p className="small" style={{ color: "var(--danger)" }}>{pwdErr}</p>}
          <p className="small muted">没有密码？请联系分享者获取。</p>
        </div>
      </div>
    )
  if (err)
    return (
      <div className="login-wrap">
        <div className="login-card" style={{ textAlign: "center" }}>
          <div className="login-brand" style={{ justifyContent: "center" }}><BrandMark size={32} className="brand-mark" /><BrandWord /></div>
          <p className="login-sub" style={{ marginBottom: 0 }}>{err}</p>
        </div>
      </div>
    )
  if (!data)
    return <div className="login-wrap"><span className="muted">{loading ? "正在打开分享…" : "分享内容为空"}</span></div>

  return (
    <div className="page" style={{ paddingTop: 34 }}>
      <div className="page-col">
        <div className="row" style={{ marginBottom: 18 }}>
          <BrandMark size={30} className="brand-mark" />
          <b style={{ fontFamily: "var(--serif)", fontSize: 19 }}>Badseed 分享</b>
          <span className="badge" style={{ marginLeft: "auto" }}>只读</span>
          <button className="btn ghost small" onClick={copyAll} title="复制整段对话"><IconCopy size={14} /><span className="lbl">{copied ? "已复制" : "复制全文"}</span></button>
          <button className="btn ghost small" onClick={exportMd} title="导出为 Markdown"><IconDownload size={14} /><span className="lbl">导出</span></button>
          <button className="btn ghost small" onClick={() => setShowQR((v) => !v)} title="生成二维码分享到手机或微信">{showQR ? "收起二维码" : "二维码"}</button>
        </div>
        <h2 style={{ marginBottom: 18 }}>{data.title || "一次对话"}</h2>
        {showQR && qr && (
          <div className="card qr-card" style={{ textAlign: "center" }}>
            <img src={qr} alt="分享二维码" style={{ width: 180, height: 180, borderRadius: 12 }} />
            <div className="small muted" style={{ marginTop: 6 }}>用手机扫码打开，或长按保存图片分享到微信</div>
            <a className="btn small ghost" href={qr} download={"badseed-share-" + id + ".png"} style={{ marginTop: 6 }}>下载二维码</a>
          </div>
        )}
        <div style={{ display: "flex", flexDirection: "column", gap: 20 }}>
          {data.messages.map((m, i) =>
            m.role === "user" ? (
              <div key={i} className="msg user"><div className="bubble">{m.content}</div></div>
            ) : (
              <div key={i} className="msg assistant">
                <div className="msg-head">
                  <BrandMark size={22} className="brand-mark-sm" />
                  <span>Badseed</span>
                  {m.model && <span className="badge accent">{m.model}</span>}
                </div>
                <div className="body"><Markdown text={m.content.replace(/(?:^|\n)::options[ \t]+[^\n]+/g, "").trimEnd()} /></div>
              </div>
            ),
          )}
        </div>
        <p className="small muted" style={{ textAlign: "center", marginTop: 36 }}>
          由 Badseed 分享 · {new Date(data.created_at * 1000).toLocaleDateString("zh-CN")} · <a href="/" style={{ color: "var(--accent)" }}>打开 Badseed</a>
        </p>
      <p className="small muted" style={{ marginTop: 28, textAlign: "center" }}>本页内容由 AI 生成或辅助生成，仅供参考。</p>
      </div>
    </div>
  )
}