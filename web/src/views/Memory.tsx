import { useEffect, useState } from "react"
import { api, type MemoryItem } from "../api"
import { IconPencil, IconSearch, IconTrash } from "../components/Icons"
import { fmtDate } from "../utils"
import { uiConfirm, uiPrompt } from "../components/DialogHost"

export function Memory() {
  const [doc, setDoc] = useState("")
  const [items, setItems] = useState<MemoryItem[]>([])
  const [text, setText] = useState("")
  const [kind, setKind] = useState<"long" | "temp">("long")
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState("")
  const [err, setErr] = useState("")
  const [candidates, setCandidates] = useState<{ id: number; kind: string; text: string }[]>([])
  const [confirmMode, setConfirmMode] = useState(false)
  const [mode, setMode] = useState<"0" | "1" | "2">("0")
  const [privacy, setPrivacy] = useState(false)
  const [query, setQuery] = useState("")
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [editId, setEditId] = useState<number | null>(null)
  const [editText, setEditText] = useState("")
  const [editKind, setEditKind] = useState<"long" | "temp">("long")
  const [busy, setBusy] = useState(false)

  async function load() {
    try {
      const d = await api<{ doc: string; items: MemoryItem[]; candidates?: { id: number; kind: string; text: string }[]; confirm?: boolean; mode?: string; privacy?: boolean }>("/api/memory")
      setDoc(d.doc || "")
      setItems(d.items || [])
      setCandidates(d.candidates || [])
      setConfirmMode(!!d.confirm)
      setMode((d.mode as any) || "0")
      setPrivacy(!!d.privacy)
    } catch (e: any) { setErr(e.message) }
  }
  useEffect(() => { void load() }, [])

  async function reloadItems(keyword = query) {
    try {
      if (keyword.trim()) {
        const d = await api<{ items: MemoryItem[] }>("/api/memory/search?q=" + encodeURIComponent(keyword.trim()))
        setItems(d.items || [])
      } else {
        const d = await api<{ items: MemoryItem[] }>("/api/memory")
        setItems(d.items || [])
      }
    } catch (e: any) { setErr(e.message) }
  }

  useEffect(() => {
    if (!query.trim()) { void reloadItems(""); return }
    const t = setTimeout(() => { void reloadItems(query) }, 260)
    return () => clearTimeout(t)
  }, [query])

  async function saveDoc() {
    setSaving(true); setErr("")
    try {
      await api("/api/memory", { method: "PUT", body: JSON.stringify({ doc }) })
      setSaved("已保存"); setTimeout(() => setSaved(""), 1800)
    } catch (e: any) { setErr(e.message) } finally { setSaving(false) }
  }

  async function addItem() {
    const t = text.trim(); if (!t) return
    try {
      await api("/api/memory/items", { method: "POST", body: JSON.stringify({ kind, text: t }) })
      setText(""); await load(); await reloadItems()
    } catch (e: any) { setErr(e.message) }
  }

  async function removeItem(id: number) {
    try {
      await api(`/api/memory/items/${id}`, { method: "DELETE" })
      setItems((prev) => prev.filter((x) => x.id !== id))
      setSelected((p) => { const n = new Set(p); n.delete(id); return n })
    } catch (e: any) { setErr(e.message) }
  }

  function startEdit(it: MemoryItem) {
    setEditId(it.id); setEditText(it.text); setEditKind(it.kind)
  }
  async function saveEdit(id: number) {
    if (!editText.trim()) return
    setBusy(true)
    try {
      await api(`/api/memory/items/${id}`, { method: "PUT", body: JSON.stringify({ kind: editKind, text: editText.trim() }) })
      setEditId(null); await load(); await reloadItems()
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  async function mergeSelected() {
    const ids = Array.from(selected)
    if (ids.length < 2) return
    const parts = items.filter((x) => selected.has(x.id)).map((x) => x.text)
    const merged = await uiPrompt({ title: "合并重复记忆", description: "可以修改合并后的内容，保存后会替换这些重复条目。", defaultValue: parts.join("；"), placeholder: "合并后的记忆内容" })
    if (merged === null || !merged.trim()) return
    setBusy(true)
    try {
      await api("/api/memory/merge", { method: "POST", body: JSON.stringify({ ids, text: merged.trim() }) })
      setSelected(new Set()); await load(); await reloadItems()
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  async function clearAll() {
    if (!(await uiConfirm({ title: "清空全部记忆？", description: "全部记忆条目和待确认候选都会被清空，「关于我」自我介绍会保留。", confirmText: "清空", danger: true }))) return
    try {
      await api("/api/memory/clear", { method: "POST" })
      setItems([]); setCandidates([]); setSelected(new Set())
    } catch (e: any) { setErr(e.message) }
  }

  async function togglePrivacy() {
    const next = !privacy
    try {
      await api("/api/memory/privacy", { method: "POST", body: JSON.stringify({ enabled: next }) })
      setPrivacy(next)
    } catch (e: any) { setErr(e.message) }
  }

  async function setMemMode(next: "0" | "1" | "2") {
    try {
      await api("/api/memory/confirm", { method: "POST", body: JSON.stringify({ mode: next }) })
      setMode(next); setConfirmMode(next === "1")
      if (next !== "1") { await load() }
    } catch (e: any) { setErr(e.message) }
  }
  async function acceptCandidate(id: number) {
    try {
      await api(`/api/memory/candidates/${id}/accept`, { method: "POST" })
      setCandidates((p) => p.filter((x) => x.id !== id)); await load(); await reloadItems()
    } catch (e: any) { setErr(e.message) }
  }
  async function dismissCandidate(id: number) {
    try {
      await api(`/api/memory/candidates/${id}`, { method: "DELETE" })
      setCandidates((p) => p.filter((x) => x.id !== id))
    } catch (e: any) { setErr(e.message) }
  }

  return (
    <div className="page">
      <div className="page-col">
        <h2>关于我</h2>
        <p className="lead">助手每次对话都会按相关度读取这份说明和下面的记忆。它会自己记下要点，你也可以随时编辑、合并、删改。</p>
        {err && <div className="error-bar">{err}</div>}

        <div className="card">
          <h3>自我介绍</h3>
          <textarea className="doc" placeholder="比如：我叫阿明，在杭州做技术产品；回答尽量简洁，多用表格对比。" value={doc} onChange={(e) => { setDoc(e.target.value); setSaved("") }} />
          <div className="row" style={{ marginTop: 10 }}>
            <button className="btn primary small" onClick={saveDoc} disabled={saving}>{saving ? "保存中…" : "保存"}</button>
            {saved && <span className="small muted">{saved}</span>}
          </div>
        </div>

        <div className="card">
          <div className="row" style={{ justifyContent: "space-between", marginTop: 0 }}>
            <h3 style={{ margin: 0 }}>自动记忆方式</h3>
            <div className="row" style={{ marginTop: 0 }}>
              <button className={`chip ${mode === "0" ? "on" : ""}`} onClick={() => setMemMode("0")}>自动写入</button>
              <button className={`chip ${mode === "1" ? "on" : ""}`} onClick={() => setMemMode("1")}>先让我确认</button>
              <button className={`chip ${mode === "2" ? "on" : ""}`} onClick={() => setMemMode("2")}>不自动记忆</button>
            </div>
          </div>
          <p className="small muted" style={{ margin: "8px 0 0" }}>{mode === "2" ? "已关闭自动记忆：之后的对话不会被提炼，只有你手动添加的条目。之前记住的内容仍可删除。" : confirmMode ? "之后从对话里提炼出的记忆会先放在下面等你确认，不会直接记住。" : "之后从对话里提炼出的记忆会直接写入下面的列表，可随时删除。"}</p>
          <div className="row" style={{ marginTop: 10, justifyContent: "space-between" }}>
            <label className="small" style={{ display: "flex", alignItems: "center", gap: 8 }}>
              <input type="checkbox" checked={privacy} onChange={togglePrivacy} />
              隐私模式：不读取也不自动写入记忆（本次不把任何记忆发给模型）
            </label>
            {privacy && <span className="badge accent">隐私模式已开启</span>}
          </div>
        </div>

        {candidates.length > 0 && (
          <div className="card" style={{ borderColor: "var(--accent)" }}>
            <h3>待确认的记忆（{candidates.length}）</h3>
            <p className="small muted" style={{ marginTop: 0 }}>这些是从最近对话里提炼出来的，确认后才会被助手长期记住。</p>
            {candidates.map((c) => (
              <div className="mem-item" key={c.id}>
                <span className="badge accent">{c.kind === "temp" ? "临时" : "长期"}</span>
                <span className="txt">{c.text}</span>
                <button className="chip" onClick={() => acceptCandidate(c.id)}>记住</button>
                <button className="x" onClick={() => dismissCandidate(c.id)} title="忽略"><IconTrash size={15} /></button>
              </div>
            ))}
          </div>
        )}

        <div className="card">
          <div className="row" style={{ justifyContent: "space-between", marginTop: 0 }}>
            <h3 style={{ margin: 0 }}>它记得的事</h3>
            {items.length > 0 && <button className="btn small danger" onClick={clearAll}>一键清空</button>}
          </div>
          <div className="row mem-search-row" style={{ margin: "10px 0" }}>
            <input className="input" style={{ flex: 1, minWidth: 180 }} placeholder="搜索记忆（支持同义词）" title="搜索记忆，支持同义词，如「价格」也能找到「费用」" value={query} onChange={(e) => setQuery(e.target.value)} />
            <IconSearch size={16} />
          </div>
          <div className="row mem-add-row" style={{ marginBottom: 10 }}>
            <select className="input" value={kind} onChange={(e) => setKind(e.target.value as any)} style={{ width: 110 }} aria-label="记忆类型">
              <option value="long">长期</option><option value="temp">临时</option>
            </select>
            <input className="input" style={{ flex: 1, minWidth: 180 }} placeholder="让它记住一件事…" title="例如：我在做 Badseed 这个产品" aria-label="要记住的内容" value={text}
              onChange={(e) => setText(e.target.value)} onKeyDown={(e) => e.key === "Enter" && addItem()} />
            <button className="btn small" onClick={addItem}>记住</button>
          </div>
          {selected.size >= 2 && (
            <div className="row" style={{ marginBottom: 10, padding: 8, background: "var(--bg)", borderRadius: 10 }}>
              <span className="small muted">已选 {selected.size} 条</span>
              <button className="btn small primary" onClick={() => void mergeSelected()} disabled={busy}>合并为一条</button>
              <button className="btn small ghost" onClick={() => setSelected(new Set())}>取消选择</button>
            </div>
          )}
          {items.length === 0 && <div className="empty">{query.trim() ? "没有匹配的记忆。" : "还没有记忆。聊几句之后，它会自己记下你的偏好和情况。"}</div>}
          {items.map((it) => (
            <div className="mem-item" key={it.id}>
              {editId === it.id ? (
                <div style={{ flex: 1, display: "flex", flexDirection: "column", gap: 6 }}>
                  <div className="row" style={{ marginTop: 0 }}>
                    <select className="input" value={editKind} onChange={(e) => setEditKind(e.target.value as any)} style={{ width: 96 }}>
                      <option value="long">长期</option><option value="temp">临时</option>
                    </select>
                    <input className="input" style={{ flex: 1 }} value={editText} onChange={(e) => setEditText(e.target.value)} autoFocus />
                  </div>
                  <div className="row" style={{ marginTop: 0 }}>
                    <button className="btn small primary" disabled={busy || !editText.trim()} onClick={() => void saveEdit(it.id)}>保存</button>
                    <button className="btn small ghost" onClick={() => setEditId(null)}>取消</button>
                  </div>
                </div>
              ) : (
                <>
                  <input type="checkbox" checked={selected.has(it.id)} onChange={(e) => setSelected((p) => { const n = new Set(p); e.target.checked ? n.add(it.id) : n.delete(it.id); return n })} title="勾选两条以上可合并" />
                  <span className={`badge ${it.kind === "long" ? "accent" : ""}`}>{it.kind === "long" ? "长期" : "临时"}</span>
                  <span className="txt">{it.text}</span>
                  <span className="small muted" title={`来源：${it.source === "auto" ? "对话自动提炼" : "手动添加"}`}>
                    {it.source === "auto" ? "自动" : "手动"} · {fmtDate(it.updated_at || it.created_at)}
                  </span>
                  <button className="x" onClick={() => startEdit(it)} title="编辑"><IconPencil size={14} /></button>
                  <button className="x" onClick={() => removeItem(it.id)} title="忘掉"><IconTrash size={15} /></button>
                </>
              )}
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}
