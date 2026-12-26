import { useEffect, useRef, useState } from "react"
import { api } from "../api"
import { IconPencil, IconPlus, IconTrash } from "../components/Icons"
import { fmtDateTime } from "../utils"
import { uiConfirm } from "../components/DialogHost"
import { PageSkeleton } from "../components/PageState"

type Note = { id: number; title: string; content: string; session_id?: string; message_id?: number; created_at: number; updated_at: number }

export function Notes({ focus }: { focus?: { id: number; nonce: number } | null } = {}) {
  const [notes, setNotes] = useState<Note[]>([])
  const [cur, setCur] = useState<Note | null>(null)
  const [title, setTitle] = useState("")
  const [content, setContent] = useState("")
  const [err, setErr] = useState("")
  const [msg, setMsg] = useState("")
  const [nq, setNq] = useState(() => new URLSearchParams(window.location.search).get("sq") || "")
  const [busy, setBusy] = useState(false)
  const [editing, setEditing] = useState(false)
  const [loading, setLoading] = useState(true)
  const [pdfFile, setPdfFile] = useState<{ id: string; name: string } | null>(null)
  const focusNonceRef = useRef(0)

  // 笔记搜索与当前打开的笔记同步到地址栏，刷新 / 分享可恢复。
  useEffect(() => {
    if (loading) return
    const sp = new URLSearchParams(window.location.search)
    if (nq.trim()) sp.set("sq", nq); else sp.delete("sq")
    if (editing && cur?.id != null) sp.set("note", String(cur.id)); else sp.delete("note")
    const qs = sp.toString()
    const next = window.location.pathname + (qs ? "?" + qs : "")
    if (next !== window.location.pathname + window.location.search) {
      try { window.history.replaceState(window.history.state, "", next) } catch { /* 忽略 */ }
    }
  }, [nq, editing, cur?.id, loading])

  useEffect(() => {
    const onPop = () => {
      const sp = new URLSearchParams(window.location.search)
      setNq(sp.get("sq") || "")
    }
    window.addEventListener("popstate", onPop)
    return () => window.removeEventListener("popstate", onPop)
  }, [])

  async function load(selectId?: number, open = false) {
    setLoading(true)
    try {
      const d = await api<{ notes: Note[] }>("/api/notes")
      const list = d.notes || []
      setNotes(list)
      const id = selectId ?? cur?.id
      const n = list.find((x) => x.id === id) || list[0] || null
      setCur(n); setTitle(n?.title || ""); setContent(n?.content || "")
      if (selectId !== undefined || open) setEditing(true)
      else if (!n) setEditing(false)
    } catch (e: any) { setErr(e.message) } finally { setLoading(false) }
  }
  useEffect(() => {
    const id = Number(new URLSearchParams(window.location.search).get("note") || "0")
    void load(id > 0 ? id : undefined, id > 0)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 仅挂载时按地址栏 note 参数决定是否打开笔记；load 只读取最新状态
  }, [])

  // 命令面板打开指定笔记：列表已加载时直接切过去，不再重新请求。
  const focusId = focus?.id
  const focusNonce = focus?.nonce
  useEffect(() => {
    if (!focusId || focusNonce == null || focusNonce === focusNonceRef.current) return
    const n = notes.find((x) => x.id === focusId)
    if (!n) return
    focusNonceRef.current = focusNonce
    pick(n)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 只随命令面板请求 nonce/id 与笔记列表变化触发；pick 只更新本地编辑状态
  }, [focusNonce, focusId, notes])

  function pick(n: Note) { setCur(n); setTitle(n.title); setContent(n.content); setMsg(""); setErr(""); setPdfFile(null); setEditing(true) }
  function newNote() { setCur(null); setTitle(""); setContent(""); setMsg(""); setErr(""); setPdfFile(null); setEditing(true) }
  function backToList() { setEditing(false); setMsg(""); setErr("") }

  async function save() {
    if (!content.trim()) { setErr("内容不能为空"); return }
    setBusy(true); setErr(""); setMsg("")
    try {
      let saved: Note
      if (cur) {
        const d = await api<{ note: Note }>(`/api/notes/${cur.id}`, { method: "PUT", body: JSON.stringify({ title, content }) })
        saved = d.note; setMsg("已保存")
      } else {
        const d = await api<{ note: Note }>("/api/notes", { method: "POST", body: JSON.stringify({ title, content }) })
        saved = d.note; setMsg("已创建")
      }
      // 明确选回刚保存/新建的这条，避免新建后被列表第一条覆盖
      setCur(saved); await load(saved.id, true)
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  async function remove(id: number) {
    if (!(await uiConfirm({ title: "删除这条笔记？", description: "删除后无法恢复。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/notes/${id}`, { method: "DELETE" })
      if (cur?.id === id) { setCur(null); setTitle(""); setContent("") }
      await load()
      if (notes.length <= 1) setEditing(false)
    } catch (e: any) { setErr(e.message) }
  }

  async function exportPDF() {
    if (!content.trim()) return
    setBusy(true); setErr(""); setMsg(""); setPdfFile(null)
    try {
      const d = await api<{ file: { id: string; name: string } }>("/api/files/generate", { method: "POST", body: JSON.stringify({ kind: "pdf", title: title || "笔记", content }) })
      setPdfFile(d.file)
      setMsg("PDF 已生成，可下载或到资料库里查看")
    } catch (e: any) { setErr(e.message || "PDF 导出失败") } finally { setBusy(false) }
  }

  function feedAssistant() {
    if (!content.trim()) return
    try { localStorage.setItem("bs_note_draft", `请基于我的笔记《${title || "未命名笔记"}》来帮我继续处理：\n\n${content}\n\n我的要求：`) } catch { /* 忽略 */ }
    window.location.href = "/"
  }

  return (
    <div className="page">
      <div className="page-col">
        <h2>笔记</h2>
        <p className="lead">把对话里的回答存成笔记，随时编辑、导出 PDF，或者把笔记再发给助手继续处理。</p>
        {err && <div className="error-bar">{err}</div>}
        <div className="row" style={{ marginBottom: 12 }}>
          {notes.length > 0 && <button className="btn primary small" onClick={newNote}><IconPlus size={15} /> 新建笔记</button>}
          {notes.length > 0 && !editing && (
            <input className="input notes-search" placeholder="按标题或正文找笔记…" aria-label="搜索笔记" value={nq}
              onChange={(e) => setNq(e.target.value)} onKeyDown={(e) => { if (e.key === "Escape") { setNq(""); e.currentTarget.blur() } }} />
          )}
          {msg && <span className="small" style={{ color: "var(--ok)" }}>{msg}</span>}
          {pdfFile && <a className="btn small" href={"/api/files/" + pdfFile.id} download={pdfFile.name}>下载 {pdfFile.name}</a>}
        </div>
        {loading && notes.length === 0 && !editing ? (
          <PageSkeleton rows={3} />
        ) : notes.length === 0 && !editing ? (
          <div className="card notes-empty">
            <div className="notes-empty-ico" aria-hidden="true"><IconPencil size={22} /></div>
            <h3>还没有笔记</h3>
            <p>把对话里的回答一键存成笔记，也可以在这里新建；随时编辑、导出 PDF，或再发给助手继续处理。</p>
            <button className="btn primary small" onClick={newNote}><IconPlus size={15} /> 新建第一篇笔记</button>
          </div>
        ) : (
        <div className={`notes-layout ${editing ? "editing" : "browsing"}`}>
          <div className="card notes-list">
            {notes.length === 0 && <div className="empty">还没有笔记。点上方「新建笔记」，或在对话回答下方点「存笔记」。</div>}
            {notes.length > 0 && notes.filter((n) => !nq.trim() || (n.title || "").toLowerCase().includes(nq.trim().toLowerCase()) || (n.content || "").toLowerCase().includes(nq.trim().toLowerCase())).length === 0 && (
              <div className="empty">没有匹配「{nq.trim()}」的笔记。</div>
            )}
            {notes.filter((n) => !nq.trim() || (n.title || "").toLowerCase().includes(nq.trim().toLowerCase()) || (n.content || "").toLowerCase().includes(nq.trim().toLowerCase())).map((n) => (
              <div key={n.id} role="button" tabIndex={0} className={`note-item ${cur?.id === n.id && editing ? "on" : ""}`} onClick={() => pick(n)}
                onKeyDown={(e) => { if (e.target === e.currentTarget && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); e.currentTarget.click() } }}>
                <div className="t">{n.title || "未命名笔记"}</div>
                <div className="small muted">{fmtDateTime(n.updated_at)}</div>
                <button className="x" onClick={(e) => { e.stopPropagation(); void remove(n.id) }} title="删除"><IconTrash size={14} /></button>
              </div>
            ))}
          </div>
          {editing && (
            <div className="card notes-edit">
              <button type="button" className="btn ghost small notes-back" onClick={backToList}>← 笔记列表</button>
              <input className="input" style={{ width: "100%", marginBottom: 10, fontWeight: 600 }} placeholder="笔记标题" value={title} onChange={(e) => setTitle(e.target.value)} />
              <textarea className="doc" style={{ minHeight: 340 }} placeholder="笔记正文…" value={content} onChange={(e) => setContent(e.target.value)} />
              <div className="row" style={{ marginTop: 10 }}>
                <button className="btn primary small" onClick={() => void save()} disabled={busy || !content.trim()}>{busy ? "处理中…" : cur ? "保存修改" : "创建笔记"}</button>
                <button className="btn small" onClick={() => void exportPDF()} disabled={busy || !content.trim()} title="生成 PDF 存到我的文件并下载">导出 PDF</button>
                <button className="btn small" onClick={feedAssistant} disabled={!content.trim()} title="带着这篇笔记回到对话">发给助手继续</button>
              </div>
            </div>
          )}
        </div>
        )}
      </div>
    </div>
  )
}
