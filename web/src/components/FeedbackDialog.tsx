import * as Dialog from "@radix-ui/react-dialog"
import { useEffect, useState } from "react"
import { api } from "../api"
import { IconClose, IconFeedback } from "./Icons"
import { getRecentErrors, type RecentClientError } from "../telemetry"

const FEEDBACK_EVENT = "bs:open-feedback"
const DRAFT_KEY = "bs_feedback_draft"
const CATS = ["报告故障", "功能建议", "使用问题", "其他"]

type Draft = { cat?: string; text?: string; contact?: string }
function readDraft(): Draft {
  try { return JSON.parse(localStorage.getItem(DRAFT_KEY) || "{}") || {} } catch { return {} }
}

type FeedbackItem = {
  id: number
  category: string
  content: string
  status: string
  reply?: string
  created_at: number
  replied_at?: number
}

/** 在任意位置打开全局问题反馈面板。 */
export function openFeedback() {
  try { window.dispatchEvent(new Event(FEEDBACK_EVENT)) } catch { /* 忽略 */ }
}

function fmtTime(sec?: number) {
  if (!sec) return ""
  try { return new Date(sec * 1000).toLocaleString("zh-CN", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" }) } catch { return "" }
}

export function FeedbackDialog() {
  const [open, setOpen] = useState(false)
  const [draft] = useState<Draft>(() => readDraft())
  const [cat, setCat] = useState(() => (draft.cat && CATS.includes(draft.cat) ? draft.cat : "报告故障"))
  const [text, setText] = useState(() => draft.text || "")
  const [contact, setContact] = useState(() => draft.contact || "")
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState("")
  const [err, setErr] = useState("")
  const [mine, setMine] = useState<FeedbackItem[]>([])
  const [mineErr, setMineErr] = useState("")
  const [recentErrors, setRecentErrors] = useState<RecentClientError[]>([])
  const [attachContext, setAttachContext] = useState(true)

  async function loadMine() {
    setMineErr("")
    try {
      const d = await api<{ items: FeedbackItem[] }>("/api/feedback/mine")
      setMine(d.items || [])
    } catch (e: any) {
      setMineErr(e?.message || "读取反馈记录失败")
    }
  }

  useEffect(() => {
    try {
      if (text.trim() || contact.trim()) localStorage.setItem(DRAFT_KEY, JSON.stringify({ cat, text, contact }))
      else localStorage.removeItem(DRAFT_KEY)
    } catch { /* 忽略 */ }
  }, [cat, text, contact])

  useEffect(() => {
    const onOpen = () => {
      setMsg(""); setErr("")
      setRecentErrors(getRecentErrors(3))
      setAttachContext(true)
      setOpen(true)
      void loadMine()
    }
    window.addEventListener(FEEDBACK_EVENT, onOpen)
    return () => window.removeEventListener(FEEDBACK_EVENT, onOpen)
  }, [])

  async function submit() {
    setMsg(""); setErr("")
    const typed = text.trim()
    if (typed.length < 2) { setErr("请多写几个字，方便我们理解问题"); return }
    let content = typed
    if (attachContext && recentErrors.length > 0) {
      const lines = recentErrors.map((e) => `- ${e.type === "js_error" ? "脚本错误" : "接口失败"}：${e.detail.slice(0, 110)}${e.path ? `（${e.path.slice(0, 80)}）` : ""}`)
      const footer = "\n\n—— 自动附带的最近错误摘要（已脱敏）——\n" + lines.join("\n")
      if (typed.length + footer.length <= 1000) content = typed + footer
      else if (1000 - footer.length > 24) content = typed.slice(0, 1000 - footer.length - 2).trimEnd() + "…" + footer
    }
    setBusy(true)
    try {
      await api("/api/feedback", {
        method: "POST",
        body: JSON.stringify({ category: cat, content, contact: contact.trim(), page: window.location.pathname + window.location.search }),
      })
      setText(""); setContact("")
      try { localStorage.removeItem(DRAFT_KEY) } catch { /* 忽略 */ }
      setMsg("已收到，处理后会回复在这个面板里")
      await loadMine()
    } catch (e: any) {
      setErr(e?.message || "提交失败，请稍后再试")
    } finally {
      setBusy(false)
    }
  }

  const page = typeof window !== "undefined" ? window.location.pathname + window.location.search : ""
  const pageLabel = page === "/" || page === "" ? "首页" : page

  return (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      <Dialog.Portal>
        <Dialog.Overlay className="dlg-overlay" />
        <Dialog.Content className="dlg-content feedback-dialog" aria-describedby="fb-desc">
          <div className="fb-head">
            <div>
              <Dialog.Title className="dlg-title"><span className="fb-title-ico"><IconFeedback size={16} /></span>问题反馈</Dialog.Title>
              <Dialog.Description id="fb-desc" className="dlg-desc">遇到故障、用着别扭，或者想要新功能，都可以直接写在这里。管理员处理后会回复在本面板，方便你回来查看；没提交的内容会自动保留草稿。</Dialog.Description>
            </div>
            <Dialog.Close asChild><button type="button" className="rail-icon-btn fb-close" aria-label="关闭问题反馈"><IconClose size={16} /></button></Dialog.Close>
          </div>

          <div className="fb-cats" role="group" aria-label="反馈类型">
            {CATS.map((c) => (
              <button key={c} type="button" className={`chip small ${cat === c ? "on" : ""}`} onClick={() => setCat(c)}>{c}</button>
            ))}
          </div>

          <textarea
            className="input fb-text"
            rows={5}
            maxLength={1000}
            placeholder="描述你遇到的问题：在哪个页面、做了什么操作、看到了什么…"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
          <div className="fb-meta"><span className="muted">{text.length}/1000</span>{page && <span className="muted">附带当前页面：<code>{pageLabel}</code></span>}</div>
          {recentErrors.length > 0 && (
            <label className="fb-context" htmlFor="fb-attach-context">
              <input id="fb-attach-context" type="checkbox" checked={attachContext} onChange={(e) => setAttachContext(e.target.checked)} />
              <span>
                <b>附带最近 {recentErrors.length} 条错误摘要</b>
                <small>只含错误信息与接口路径（已脱敏），不含聊天、文件内容或账号信息；最近一条：{recentErrors[recentErrors.length - 1].detail}</small>
              </span>
            </label>
          )}
          <input
            className="input"
            maxLength={100}
            placeholder="联系方式（选填：邮箱 / 微信 / QQ）"
            value={contact}
            onChange={(e) => setContact(e.target.value)}
          />

          <div className="fb-actions">
            <button type="button" className="btn primary" onClick={() => void submit()} disabled={busy}>{busy ? "提交中…" : "提交反馈"}</button>
            {msg && <span className="small fb-msg-ok">{msg}</span>}
            {err && <span className="small fb-msg-err" role="alert">{err}</span>}
          </div>

          <div className="fb-mine">
            <div className="fb-mine-head">
              <b>我提交过的反馈</b>
              <button type="button" className="chip small ghost" onClick={() => void loadMine()}>刷新</button>
            </div>
            {mineErr && <div className="small fb-msg-err">{mineErr}</div>}
            {!mineErr && mine.length === 0 && <div className="small muted">还没有提交过反馈。</div>}
            {mine.map((f) => (
              <div className="fb-item" key={f.id}>
                <div className="fb-item-head">
                  <span className="chip small">{f.category || "其他"}</span>
                  <span className={`badge ${f.reply ? "ok" : f.status === "done" ? "ok" : "off"}`}>{f.reply ? "已回复" : f.status === "done" ? "已处理" : "待处理"}</span>
                  <span className="small muted fb-item-time">{fmtTime(f.created_at)}</span>
                </div>
                <div className="fb-item-body">{f.content}</div>
                {f.reply && <div className="fb-item-reply"><b>管理员回复</b><span>{f.reply}</span></div>}
              </div>
            ))}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
