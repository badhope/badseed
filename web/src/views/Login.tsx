import { lazy, Suspense, useEffect, useRef, useState } from "react"
import { api, type Me } from "../api"
import { BrandMark, BrandWord, SeedOrb } from "../components/Brand"
import LivingBackdrop from "../components/LivingBackdrop"
import { useMediaQuery } from "../hooks/useMediaQuery"

const SeedOrb3D = lazy(() => import("../components/SeedOrb3D"))

type Mode = "login" | "register" | "code" | "reset"

const MODE_LABEL: Record<Mode, string> = {
  login: "密码登录",
  register: "注册",
  code: "验证码登录",
  reset: "重置密码",
}

function checkPassword(pw: string): string {
  if (pw.length < 8) return "密码至少需要 8 位"
  if (pw.length > 128) return "密码最多 128 位"
  if (!/[A-Za-z]/.test(pw) || !/\d/.test(pw)) return "密码需要同时包含字母和数字"
  return ""
}

export function Login({ onDone, onBack, mailReady = true, registrationOpen = true }: { onDone: (me: Me) => void; onBack?: () => void; mailReady?: boolean; registrationOpen?: boolean }) {
  const wideHero = useMediaQuery("(min-width: 721px)")
  const [mode, setMode] = useState<Mode>("login")
  const [email, setEmail] = useState(() => {
    try { return localStorage.getItem("bs_last_email") || "" } catch { return "" }
  })
  const [password, setPassword] = useState("")
  const [password2, setPassword2] = useState("")
  const [code, setCode] = useState("")
  const [msg, setMsg] = useState("")
  const [err, setErr] = useState("")
  const [busy, setBusy] = useState(false)
  const [sending, setSending] = useState(false)
  const [cooldown, setCooldown] = useState(0)
  const [needTotp, setNeedTotp] = useState(false)
  const [ticket, setTicket] = useState("")
  const [totpCode, setTotpCode] = useState("")
  const codeRef = useRef<HTMLInputElement | null>(null)

  useEffect(() => {
    if (!mailReady && (mode === "code" || mode === "reset")) {
      setMode("login"); setErr(""); setMsg("")
    }
  }, [mailReady, mode])

  useEffect(() => {
    if (cooldown <= 0) return
    const t = setTimeout(() => setCooldown((c) => c - 1), 1000)
    return () => clearTimeout(t)
  }, [cooldown])

  function switchMode(next: Mode) {
    if (busy || needTotp) return
    setMode(next)
    setErr("")
    setMsg("")
    setPassword("")
    setPassword2("")
    setCode("")
  }

  function rememberEmail(v: string) {
    try { localStorage.setItem("bs_last_email", v) } catch { /* 忽略 */ }
  }

  async function finish() {
    const me = await api<Me>("/api/me")
    onDone(me)
  }

  async function handleTotp(d: { need_totp?: boolean; ticket?: string }) {
    if (d.need_totp && d.ticket) {
      setNeedTotp(true)
      setTicket(d.ticket)
      setTotpCode("")
      setMsg("管理员账号需要再输入手机验证器里的 6 位动态码")
      return true
    }
    return false
  }

  async function loginWithPassword() {
    const em = email.trim().toLowerCase()
    if (!em.includes("@")) return setErr("请先填一个正确的邮箱")
    if (!password) return setErr("请输入密码")
    setErr(""); setMsg(""); setBusy(true)
    try {
      const d = await api<{ need_totp?: boolean; ticket?: string }>("/api/auth/login-password", {
        method: "POST", body: JSON.stringify({ email: em, password }),
      })
      rememberEmail(em)
      if (await handleTotp(d)) return
      await finish()
    } catch (e: any) {
      setErr(e.message)
    } finally { setBusy(false) }
  }

  async function register() {
    const em = email.trim().toLowerCase()
    if (!em.includes("@")) return setErr("请先填一个正确的邮箱")
    const pErr = checkPassword(password)
    if (pErr) return setErr(pErr)
    if (password !== password2) return setErr("两次输入的密码不一致")
    setErr(""); setMsg(""); setBusy(true)
    try {
      const d = await api<{ need_totp?: boolean; ticket?: string; linked?: boolean }>("/api/auth/register", {
        method: "POST", body: JSON.stringify({ email: em, password }),
      })
      rememberEmail(em)
      if (await handleTotp(d)) return
      await finish()
    } catch (e: any) {
      setErr(e.message)
    } finally { setBusy(false) }
  }

  async function sendCode() {
    const em = email.trim().toLowerCase()
    if (!em.includes("@")) return setErr("请先填一个正确的邮箱")
    if (cooldown > 0 || sending) return
    setErr(""); setMsg(""); setSending(true)
    try {
      const d = await api<{ ok: boolean; dev_code?: string; message?: string }>("/api/auth/send-code", {
        method: "POST", body: JSON.stringify({ email: em }),
      })
      rememberEmail(em)
      setCooldown(60)
      if (d.dev_code) {
        setMsg(`验证码已发送（开发模式：${d.dev_code}）`)
        setCode(d.dev_code)
      } else setMsg(d.message || "验证码已发送，请查收邮箱（注意垃圾箱）")
      setTimeout(() => codeRef.current?.focus(), 0)
    } catch (e: any) {
      setErr(e.message)
    } finally { setSending(false) }
  }

  async function loginWithCode() {
    if (!email.includes("@")) return setErr("请先填一个正确的邮箱")
    if (!code.trim()) return setErr("请填验证码")
    setErr(""); setMsg(""); setBusy(true)
    try {
      const d = await api<{ need_totp?: boolean; ticket?: string }>("/api/auth/verify", {
        method: "POST", body: JSON.stringify({ email: email.trim().toLowerCase(), code }),
      })
      rememberEmail(email.trim().toLowerCase())
      if (await handleTotp(d)) return
      await finish()
    } catch (e: any) {
      setErr(e.message)
    } finally { setBusy(false) }
  }

  async function resetPassword() {
    const em = email.trim().toLowerCase()
    if (!em.includes("@")) return setErr("请先填一个正确的邮箱")
    if (!code.trim()) return setErr("请填写邮箱验证码")
    const pErr = checkPassword(password)
    if (pErr) return setErr(pErr)
    if (password !== password2) return setErr("两次输入的密码不一致")
    setErr(""); setMsg(""); setBusy(true)
    try {
      await api("/api/auth/reset-password", {
        method: "POST", body: JSON.stringify({ email: em, code, new_password: password }),
      })
      rememberEmail(em)
      setMode("login")
      setPassword(""); setPassword2(""); setCode("")
      setMsg("密码已重置，请用新密码登录")
    } catch (e: any) {
      setErr(e.message)
    } finally { setBusy(false) }
  }

  async function verifyTotp() {
    if (!totpCode.trim()) return setErr("请输入 6 位动态验证码")
    setErr(""); setBusy(true)
    try {
      await api("/api/auth/verify-totp", { method: "POST", body: JSON.stringify({ ticket, code: totpCode.trim() }) })
      await finish()
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  function submitPrimary() {
    if (busy) return
    if (mode === "login") void loginWithPassword()
    else if (mode === "register") void register()
    else if (mode === "code") void loginWithCode()
    else void resetPassword()
  }

  const primaryLabel = busy
    ? (mode === "register" ? "正在注册…" : mode === "reset" ? "正在重置…" : "登录中…")
    : (mode === "register" ? "注册并登录" : mode === "reset" ? "重置密码" : "登录")

  return (
    <div className="login-wrap">
      <LivingBackdrop className="login-living" />
      <section className="login-hero" aria-label="Badseed 品牌">
        <div className="login-hero-top">
          <BrandMark size={40} className="brand-mark" />
          <BrandWord />
        </div>
        <div className="login-hero-copy">
          <span className="login-kicker">FIELD NOTES FOR THE MACHINE AGE</span>
          <h1>把想法种下<span>。</span></h1>
          <p>Badseed · 你的个人 AI 工作台</p>
        </div>
        {wideHero && (
          <Suspense fallback={<SeedOrb className="login-hero-art" size={520} />}>
            <SeedOrb3D className="login-hero-art" fallbackSize={520} />
          </Suspense>
        )}
        <span className="login-hero-foot">NOCTURNE SEED · 2026 · 开源自托管 · 自带模型 Key</span>
      </section>
      <div className="login-card">
        <div className="login-brand">
          <BrandMark size={34} className="brand-mark" />
          <BrandWord />
        </div>
        <div className="login-panel-head">
          <span className="login-mono">WELCOME BACK</span>
          <h2>欢迎回来</h2>
        </div>
        <p className="login-sub">
          把想法种下，聊天、资料、自动化与工作区都在一处。
          <br />
          用自己的模型 / 搜索 / 语音 Key，在设置里填好即可。
        </p>

        {needTotp ? (
          <>
            <div className="login-totp-note">已通过身份验证，还差最后一步二次验证</div>
            <div className="field">
              <label htmlFor="login-totp">手机验证器动态码</label>
              <input id="login-totp" className="input" placeholder="6 位动态验证码" value={totpCode}
                onChange={(e) => setTotpCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
                onKeyDown={(e) => e.key === "Enter" && verifyTotp()} autoComplete="one-time-code" inputMode="numeric" autoFocus />
            </div>
            <button type="button" className="btn primary block" onClick={verifyTotp} disabled={busy}>
              {busy ? "验证中…" : "完成二次验证"}
            </button>
            <div style={{ textAlign: "center", marginTop: 10 }}>
              <button type="button" className="btn ghost small" onClick={() => { setNeedTotp(false); setErr(""); setMsg(""); setBusy(false) }}>返回重新登录</button>
            </div>
          </>
        ) : (
          <>
            {mode === "reset" ? (
              <button type="button" className="login-back-link" onClick={() => switchMode("login")}>← 返回密码登录</button>
            ) : (
              <div className="login-tabs" role="tablist" aria-label="登录方式">
                {(["login", "register", "code"] as const).filter((m) => (m !== "code" || mailReady) && (m !== "register" || registrationOpen)).map((m) => (
                  <button key={m} type="button" role="tab" aria-selected={mode === m} className={`login-tab ${mode === m ? "on" : ""}`} onClick={() => switchMode(m)}>
                    {MODE_LABEL[m]}
                  </button>
                ))}
              </div>
            )}

            {mode === "reset" && <div className="login-mode-title">重置密码</div>}

            <div className="field">
              <label htmlFor="login-email">邮箱</label>
              <input id="login-email" name="email" className="input" type="email" autoComplete="email" inputMode="email"
                placeholder="you@example.com" value={email} onChange={(e) => setEmail(e.target.value)}
                onKeyDown={(e) => e.key === "Enter" && (mode === "code" || mode === "reset" ? (code ? submitPrimary() : sendCode()) : submitPrimary())} />
            </div>

            {(mode === "code" || mode === "reset") && (
              <div className="field">
                <label htmlFor="login-code">邮箱验证码</label>
                <div className="code-row">
                  <input id="login-code" name="code" ref={codeRef} className="input" placeholder="6 位数字" value={code}
                    onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
                    onKeyDown={(e) => e.key === "Enter" && submitPrimary()} autoComplete="one-time-code" inputMode="numeric" />
                  <button type="button" className="btn" onClick={sendCode} disabled={sending || cooldown > 0}>
                    {sending ? "发送中…" : cooldown > 0 ? `重新发送 ${cooldown}s` : "获取验证码"}
                  </button>
                </div>
              </div>
            )}

            {(mode === "login" || mode === "register" || mode === "reset") && (
              <div className="field">
                <label htmlFor="login-password">{mode === "reset" ? "新密码" : "密码"}</label>
                <input id="login-password" name="password" className="input" type="password"
                  autoComplete={mode === "login" ? "current-password" : "new-password"}
                  placeholder={mode === "login" ? "输入密码" : "至少 8 位，包含字母和数字"}
                  value={password} onChange={(e) => setPassword(e.target.value)}
                  onKeyDown={(e) => e.key === "Enter" && (mode === "register" || mode === "reset" ? submitPrimary() : loginWithPassword())} />
              </div>
            )}

            {(mode === "register" || mode === "reset") && (
              <div className="field">
                <label htmlFor="login-password2">确认密码</label>
                <input id="login-password2" name="password2" className="input" type="password" autoComplete="new-password"
                  placeholder="再输入一次密码" value={password2} onChange={(e) => setPassword2(e.target.value)}
                  onKeyDown={(e) => e.key === "Enter" && submitPrimary()} />
              </div>
            )}

            <button type="button" className="btn primary block" onClick={submitPrimary} disabled={busy || (mode === "code" && !code.trim())}>
              {mode === "code" ? (busy ? "登录中…" : "验证码登录") : primaryLabel}
            </button>

            {mode === "login" && mailReady && (
              <div className="login-links">
                <button type="button" className="login-link-btn" onClick={() => switchMode("reset")}>忘记密码？</button>
              </div>
            )}
            {mode === "login" && (!mailReady || !registrationOpen) && (
              <div className="small muted" style={{ textAlign: "center", marginTop: 8, lineHeight: 1.7 }}>
                {!mailReady && <>当前仅支持邮箱密码登录；如忘记密码请联系管理员重置。</>}
                {!mailReady && !registrationOpen && <br />}
                {!registrationOpen && <>当前暂未开放新用户注册。</>}
              </div>
            )}
            {mode === "code" && (
              <div className="login-links">
                <span className="small muted">未注册邮箱验证后自动注册，已注册邮箱直接登录</span>
              </div>
            )}
            {mode === "reset" && (
              <div className="login-links">
                <span className="small muted">先获取邮箱验证码，再设置新密码；重置后其它设备需重新登录</span>
              </div>
            )}
          </>
        )}

        <div className={`login-msg ${err ? "err" : ""}`} role={err ? "alert" : "status"} aria-live="polite">{err || msg}</div>
        <div style={{ textAlign: "center", marginTop: 8 }}>
          {onBack ? (
            <button type="button" className="btn ghost small" onClick={onBack}>先不登录，返回直接使用 →</button>
          ) : (
            <a className="small" href="/" style={{ color: "var(--accent)" }}>先不登录，直接使用 →</a>
          )}
        </div>
        <div className="small muted" style={{ textAlign: "center", marginTop: 12 }}>
          登录即表示同意 <a href="/terms">用户协议</a> 与 <a href="/privacy">隐私政策</a>
        </div>
      </div>
    </div>
  )
}
