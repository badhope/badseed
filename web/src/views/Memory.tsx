import { useEffect, useState } from "react"
import { AlertTriangle, Archive, History, RotateCcw, Trash2 } from "lucide-react"
import { api, type MemoryItem, type MemoryVersion } from "../api"
import { IconPencil, IconSearch, IconTrash } from "../components/Icons"
import { fmtDateTime } from "../utils"
import { uiConfirm, uiPrompt } from "../components/DialogHost"
import { usePagedList } from "../hooks/usePagedList"
import { EmptyState, ErrorState, ListLoadMore, PageSkeleton } from "../components/PageState"

type Project = { id: string; name: string }
type DupGroup = { ids: number[]; items: MemoryItem[]; score: number; reason: string }
type MemoryResp = {
  doc: string
  items?: MemoryItem[]
  active?: MemoryItem[]
  archived?: MemoryItem[]
  trash?: MemoryItem[]
  candidates?: { id: number; kind: string; text: string; confidence?: number; source_label?: string; project_id?: string }[]
  duplicates?: DupGroup[]
  confirm?: boolean
  mode?: string
  privacy?: boolean
}

const ACTION_LABEL: Record<string, string> = {
  create: "创建", update: "编辑", merge: "合并", merge_into: "被合并", archive: "归档", restore: "恢复",
  delete: "移入回收站", clear: "清空移入回收站", restore_version: "恢复历史版本", project_delete: "随项目归档",
}

function pct(v?: number) { return Math.round((v || 1) * 100) }

export function Memory() {
  const [scope, setScope] = useState("")
  const [projects, setProjects] = useState<Project[]>([])
  const [doc, setDoc] = useState("")
  const [active, setActive] = useState<MemoryItem[]>([])
  const [items, setItems] = useState<MemoryItem[]>([])
  const [archived, setArchived] = useState<MemoryItem[]>([])
  const [trash, setTrash] = useState<MemoryItem[]>([])
  const [duplicates, setDuplicates] = useState<DupGroup[]>([])
  const [view, setView] = useState<"active" | "archived" | "trash">("active")
  const [text, setText] = useState("")
  const [kind, setKind] = useState<"long" | "temp">("long")
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState("")
  const [err, setErr] = useState("")
  const [notice, setNotice] = useState("")
  const [candidates, setCandidates] = useState<MemoryResp["candidates"]>([])
  const [confirmMode, setConfirmMode] = useState(false)
  const [mode, setMode] = useState<"0" | "1" | "2">("0")
  const [privacy, setPrivacy] = useState(false)
  const [query, setQuery] = useState(() => new URLSearchParams(window.location.search).get("sq") || "")
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [editId, setEditId] = useState<number | null>(null)
  const [editText, setEditText] = useState("")
  const [editKind, setEditKind] = useState<"long" | "temp">("long")
  const [editConfidence, setEditConfidence] = useState(1)
  const [busy, setBusy] = useState(false)
  const [historyId, setHistoryId] = useState<number | null>(null)
  const [versions, setVersions] = useState<MemoryVersion[]>([])
  const [loading, setLoading] = useState(true)

  function scopeQuery(scopeArg: string) {
    return scopeArg ? "?project_id=" + encodeURIComponent(scopeArg) : ""
  }

  async function load(scopeArg = scope, preserveQuery = true) {
    setLoading(true)
    try {
      const d = await api<MemoryResp>("/api/memory" + scopeQuery(scopeArg))
      setDoc(d.doc || "")
      const act = d.active || d.items || []
      setActive(act)
      setArchived(d.archived || [])
      setTrash(d.trash || [])
      setCandidates(d.candidates || [])
      setDuplicates(d.duplicates || [])
      setConfirmMode(!!d.confirm)
      setMode((d.mode as any) || "0")
      setPrivacy(!!d.privacy)
      if (preserveQuery && query.trim()) {
        const sd = await api<{ items: MemoryItem[] }>(`/api/memory/search?q=${encodeURIComponent(query.trim())}${scopeArg ? "&project_id=" + encodeURIComponent(scopeArg) : ""}`)
        setItems(sd.items || [])
      } else {
        setItems(act)
      }
    } catch (e: any) { setErr(e.message) } finally { setLoading(false) }
  }

  useEffect(() => {
    void (async () => {
      try {
        const d = await api<{ projects: Project[] }>("/api/projects")
        setProjects(d.projects || [])
      } catch { /* 项目列表失败不影响记忆页 */ }
      await load("")
    })()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 挂载时先读项目列表再加载全局记忆；load 只读取最新状态
  }, [])

  async function reloadItems(keyword = query, scopeArg = scope) {
    try {
      if (!keyword.trim()) {
        const d = await api<MemoryResp>("/api/memory" + scopeQuery(scopeArg))
        const act = d.active || d.items || []
        setActive(act); setItems(act); setArchived(d.archived || []); setTrash(d.trash || []); setDuplicates(d.duplicates || [])
      } else {
        const d = await api<{ items: MemoryItem[] }>(`/api/memory/search?q=${encodeURIComponent(keyword.trim())}${scopeArg ? "&project_id=" + encodeURIComponent(scopeArg) : ""}`)
        setItems(d.items || [])
      }
    } catch (e: any) { setErr(e.message) }
  }

  useEffect(() => {
    const t = setTimeout(() => { void reloadItems(query, scope) }, 260)
    return () => clearTimeout(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 搜索防抖只随 query/scope 触发，reloadItems 每次渲染重建但只使用传入参数
  }, [query, scope])

  function switchScope(next: string) {
    setScope(next); setView("active"); setSelected(new Set()); setEditId(null); setHistoryId(null); setVersions([]); setNotice("")
    void load(next)
  }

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
      await api("/api/memory/items", { method: "POST", body: JSON.stringify({ kind, text: t, project_id: scope, confidence: 1 }) })
      setText(""); await load(scope); setNotice("已记住")
    } catch (e: any) { setErr(e.message) }
  }

  async function removeItem(id: number) {
    setBusy(true)
    try {
      await api(`/api/memory/items/${id}`, { method: "DELETE" })
      setItems((prev) => prev.filter((x) => x.id !== id))
      setActive((prev) => prev.filter((x) => x.id !== id))
      setSelected((p) => { const n = new Set(p); n.delete(id); return n })
      if (historyId === id) { setHistoryId(null); setVersions([]) }
      setNotice("已移入回收站，可随时恢复")
      await load(scope)
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  function startEdit(it: MemoryItem) {
    setEditId(it.id); setEditText(it.text); setEditKind(it.kind); setEditConfidence(it.confidence ?? 1); setHistoryId(null)
  }
  async function saveEdit(id: number) {
    if (!editText.trim()) return
    setBusy(true); setErr("")
    try {
      await api(`/api/memory/items/${id}`, { method: "PUT", body: JSON.stringify({ kind: editKind, text: editText.trim(), confidence: editConfidence }) })
      setEditId(null); await load(scope); setNotice("已保存修改并记录历史版本")
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  async function archiveItem(id: number) {
    setBusy(true); setErr("")
    try {
      await api(`/api/memory/items/${id}/archive`, { method: "POST" })
      if (historyId === id) { setHistoryId(null); setVersions([]) }
      if (editId === id) setEditId(null)
      await load(scope); setNotice("已归档，不再进入对话或检索")
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  async function restoreItem(id: number) {
    setBusy(true); setErr("")
    try {
      await api(`/api/memory/items/${id}/restore`, { method: "POST" })
      await load(scope); setNotice("已恢复到生效记忆")
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  async function purgeItem(id: number) {
    if (!(await uiConfirm({ title: "彻底删除这条记忆？", description: "彻底删除后无法恢复，这条记忆的全部历史版本也会一并清空。", confirmText: "彻底删除", danger: true }))) return
    setBusy(true); setErr("")
    try {
      await api(`/api/memory/trash/${id}`, { method: "DELETE" })
      await load(scope); setNotice("已彻底删除")
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  async function toggleHistory(it: MemoryItem) {
    if (historyId === it.id) { setHistoryId(null); setVersions([]); return }
    setHistoryId(it.id); setVersions([]); setErr("")
    try {
      const d = await api<{ versions: MemoryVersion[] }>(`/api/memory/items/${it.id}/versions`)
      setVersions(d.versions || [])
    } catch (e: any) { setErr(e.message) }
  }

  async function restoreVersion(it: MemoryItem, v: MemoryVersion) {
    setBusy(true); setErr("")
    try {
      await api(`/api/memory/items/${it.id}/versions/${v.id}/restore`, { method: "POST" })
      const d = await api<{ versions: MemoryVersion[] }>(`/api/memory/items/${it.id}/versions`)
      setVersions(d.versions || [])
      await load(scope); setNotice("已恢复选中的历史版本")
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  async function mergeSelected() {
    const ids = Array.from(selected)
    if (ids.length < 2) return
    const parts = items.filter((x) => selected.has(x.id)).map((x) => x.text)
    const merged = await uiPrompt({ title: "合并重复记忆", description: "可以修改合并后的内容，保存后会保留一条并合并历史，其余条目移入回收站。", defaultValue: parts.join("；"), placeholder: "合并后的记忆内容" })
    if (merged === null || !merged.trim()) return
    setBusy(true); setErr("")
    try {
      await api("/api/memory/merge", { method: "POST", body: JSON.stringify({ ids, text: merged.trim() }) })
      setSelected(new Set()); await load(scope); setNotice("已合并为一条记忆")
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  async function mergeGroup(g: DupGroup) {
    const merged = await uiPrompt({ title: "合并可能重复的记忆", description: `${g.reason}（相似度 ${Math.round(g.score * 100)}%）。可以修改合并后的内容，其余条目会移入回收站。`, defaultValue: g.items.map((x) => x.text).join("；"), placeholder: "合并后的记忆内容" })
    if (merged === null || !merged.trim()) return
    setBusy(true); setErr("")
    try {
      await api("/api/memory/merge", { method: "POST", body: JSON.stringify({ ids: g.ids, text: merged.trim() }) })
      setSelected(new Set()); await load(scope); setNotice("已合并重复建议")
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
  }

  async function clearAll() {
    const label = scope ? `项目「${projects.find((p) => p.id === scope)?.name || "当前项目"}」` : "全局"
    if (!(await uiConfirm({ title: `清空${label}记忆？`, description: `${label}的活跃记忆会全部移入回收站，可随时恢复；其他范围的记忆不受影响，「关于我」自我介绍会保留。`, confirmText: "移入回收站", danger: true }))) return
    setBusy(true); setErr("")
    try {
      await api("/api/memory/clear", { method: "POST", body: JSON.stringify({ project_id: scope }) })
      setSelected(new Set()); await load(scope); setNotice("已移入回收站")
    } catch (e: any) { setErr(e.message) } finally { setBusy(false) }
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
      if (next !== "1") { await load(scope) }
    } catch (e: any) { setErr(e.message) }
  }
  async function acceptCandidate(id: number) {
    try {
      await api(`/api/memory/candidates/${id}/accept`, { method: "POST" })
      setCandidates((p) => (p || []).filter((x) => x.id !== id)); await load(scope); setNotice("已记住这条候选")
    } catch (e: any) { setErr(e.message) }
  }
  async function dismissCandidate(id: number) {
    try {
      await api(`/api/memory/candidates/${id}`, { method: "DELETE" })
      setCandidates((p) => (p || []).filter((x) => x.id !== id))
    } catch (e: any) { setErr(e.message) }
  }

  function sourceLinks(it: MemoryItem) {
    const nodes = []
    if (it.source_file_id) {
      nodes.push(<a key="file" className="mem-src-link" target="_blank" rel="noreferrer" href={`/library?tab=files&focus=${encodeURIComponent(it.source_file_id)}`}>文件《{it.source_file_name || it.source_label || "附件"}》</a>)
    }
    if (it.source_session_id) {
      nodes.push(<a key="session" className="mem-src-link" target="_blank" rel="noreferrer" href={`/?s=${encodeURIComponent(it.source_session_id)}`}>{it.source_label || "来源对话"}</a>)
    }
    if (nodes.length === 0) {
      nodes.push(<span key="plain">{it.source_label || (it.source === "auto" ? "对话自动提炼" : it.source === "candidate" ? "候选确认" : "手动添加")}</span>)
    }
    return nodes
  }

  const list = view === "active" ? items : view === "archived" ? archived : trash
  const pagedList = usePagedList(list, { pageSize: 40, resetKey: view + "|" + scope + "|" + query.trim() })
  const scopeName = scope ? (projects.find((p) => p.id === scope)?.name || "当前项目") : "全局"

  return (
    <div className="page">
      <div className="page-col">
        <h2>关于我</h2>
        <p className="lead">助手每次对话会按相关度读取你的自我介绍与对应范围的记忆。全局记忆在所有对话生效；项目记忆只在对应项目会话中生效，不串到其他项目或全局。</p>
        {err && <ErrorState title="记忆操作未完成" message={err} onRetry={() => void load(scope)} />}
        {notice && <div className="mem-notice" role="status">{notice}<button type="button" className="x" onClick={() => setNotice("")} aria-label="关闭提示">×</button></div>}

        <div className="card">
          <div className="spread" style={{ marginTop: 0 }}>
            <h3 style={{ margin: 0 }}>记忆范围</h3>
            <span className="badge accent">{scope ? `项目：${scopeName}` : "全局"}</span>
          </div>
          <div className="mem-scope-row" role="tablist" aria-label="记忆范围">
            <button type="button" role="tab" aria-selected={scope === ""} className={`chip ${scope === "" ? "on" : ""}`} onClick={() => switchScope("")}>全局</button>
            {projects.map((p) => (
              <button type="button" role="tab" aria-selected={scope === p.id} key={p.id} className={`chip ${scope === p.id ? "on" : ""}`} onClick={() => switchScope(p.id)}>{p.name}</button>
            ))}
          </div>
          <p className="small muted" style={{ margin: "8px 0 0" }}>
            {scope ? "当前管理项目专属记忆；该项目的对话会同时读取全局记忆与这里的项目记忆。" : "当前管理全局记忆；项目专属记忆请切换到对应项目查看和管理。"}
          </p>
        </div>

        {scope === "" && (
          <>
        <div className="card">
          <h3>自我介绍（全局）</h3>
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
          <p className="small muted" style={{ margin: "8px 0 0" }}>{mode === "2" ? "已关闭自动记忆：之后的对话不会被提炼，只有你手动添加的条目。之前记住的内容仍可删除。" : confirmMode ? "之后从对话里提炼出的记忆会先放在下面等你确认，不会直接记住。" : "之后从对话里提炼出的记忆会直接写入当前对应的记忆范围，可随时删除。"}</p>
          <div className="row" style={{ marginTop: 10, justifyContent: "space-between" }}>
            <label className="small" style={{ display: "flex", alignItems: "center", gap: 8 }}>
              <input type="checkbox" checked={privacy} onChange={togglePrivacy} />
              隐私模式：不读取也不自动写入记忆（本次不把任何记忆发给模型）
            </label>
            {privacy && <span className="badge accent">隐私模式已开启</span>}
          </div>
        </div>
          </>
        )}

        {(candidates || []).length > 0 && (
          <div className="card" style={{ borderColor: "var(--accent)" }}>
            <h3>待确认的记忆（{candidates?.length}）</h3>
            <p className="small muted" style={{ marginTop: 0 }}>这些是从最近对话里提炼出来的，确认后才会被助手记住；保留项目范围与来源。</p>
            {(candidates || []).map((c) => (
              <div className="mem-item" key={c.id}>
                <span className="badge accent">{c.kind === "temp" ? "临时" : "长期"}</span>
                <span className="txt">{c.text}</span>
                <span className="small muted">{c.source_label || "对话提炼"}</span>
                <button className="chip" onClick={() => acceptCandidate(c.id)}>记住</button>
                <button className="x" onClick={() => dismissCandidate(c.id)} title="忽略"><IconTrash size={15} /></button>
              </div>
            ))}
          </div>
        )}

        {duplicates.length > 0 && view === "active" && (
          <div className="card mem-dup-card">
            <h3><AlertTriangle size={16} aria-hidden="true" /> 发现 {duplicates.length} 组可能重复的记忆</h3>
            <p className="small muted" style={{ marginTop: 0 }}>系统按内容包含关系与词项重合度给出建议，合并前仍可手动修改文本。</p>
            {duplicates.map((g, idx) => (
              <div className="mem-dup-group" key={g.ids.join("-") + "-" + idx}>
                <div className="mem-dup-head"><span className="badge">{g.reason}</span><span className="small muted">相似度 {Math.round(g.score * 100)}% · {g.items.length} 条</span><button className="btn small primary" onClick={() => void mergeGroup(g)} disabled={busy}>合并为一组</button></div>
                <ul>{g.items.map((it) => <li key={it.id}>{it.text}</li>)}</ul>
              </div>
            ))}
          </div>
        )}

        <div className="card">
          <div className="spread" style={{ marginTop: 0, gap: 10, flexWrap: "wrap" }}>
            <h3 style={{ margin: 0 }}>{scope ? `「${scopeName}」的记忆` : "全局记忆"}</h3>
            <div className="mem-view-tabs" role="tablist" aria-label="记忆状态">
              <button type="button" role="tab" aria-selected={view === "active"} className={`chip small ${view === "active" ? "on" : ""}`} onClick={() => setView("active")}>生效 {active.length}</button>
              <button type="button" role="tab" aria-selected={view === "archived"} className={`chip small ${view === "archived" ? "on" : ""}`} onClick={() => setView("archived")}><Archive size={13} aria-hidden="true" /> 归档 {archived.length}</button>
              <button type="button" role="tab" aria-selected={view === "trash"} className={`chip small ${view === "trash" ? "on" : ""}`} onClick={() => setView("trash")}><Trash2 size={13} aria-hidden="true" /> 回收站 {trash.length}</button>
            </div>
          </div>

          {view === "active" && (
            <>
              <div className="row mem-search-row" style={{ margin: "10px 0" }}>
                <input className="input" style={{ flex: 1, minWidth: 180 }} placeholder="搜索当前范围的记忆（支持同义词）" title="搜索记忆，支持同义词，如「价格」也能找到「费用」" value={query} onChange={(e) => setQuery(e.target.value)} />
                <IconSearch size={16} />
                {query.trim() && <button className="btn small ghost" onClick={() => setQuery("")}>清空</button>}
              </div>
              <div className="row mem-add-row" style={{ marginBottom: 10 }}>
                <select className="input" value={kind} onChange={(e) => setKind(e.target.value as any)} style={{ width: 110 }} aria-label="记忆类型">
                  <option value="long">长期</option><option value="temp">临时</option>
                </select>
                <input className="input" style={{ flex: 1, minWidth: 180 }} placeholder={scope ? `在「${scopeName}」里记住一件事…` : "让它记住一件事（全局生效）…"} title="例如：我在做 Badseed 这个产品；回答尽量简洁" aria-label="要记住的内容" value={text}
                  onChange={(e) => setText(e.target.value)} onKeyDown={(e) => e.key === "Enter" && void addItem()} />
                <button className="btn small" onClick={() => void addItem()}>记住</button>
              </div>
              {selected.size >= 2 && (
                <div className="row mem-bulk-row" style={{ marginBottom: 10 }}>
                  <span className="small muted">已选 {selected.size} 条</span>
                  <button className="btn small primary" onClick={() => void mergeSelected()} disabled={busy}>合并为一条</button>
                  <button className="btn small ghost" onClick={() => setSelected(new Set())}>取消选择</button>
                </div>
              )}
              {active.length > 0 && (
                <div className="row" style={{ justifyContent: "space-between", marginBottom: 4 }}>
                  <span className="small muted">{query.trim() ? `搜索命中 ${items.length} 条` : `共 ${active.length} 条生效记忆`}</span>
                  <button className="btn small danger" onClick={() => void clearAll()} disabled={busy}>清空当前范围</button>
                </div>
              )}
            </>
          )}
          {view === "archived" && <p className="small muted mem-view-hint">归档的记忆不会进入对话、也不会被检索；可随时恢复到生效。</p>}
          {view === "trash" && <p className="small muted mem-view-hint">删除的记忆会先放在这里，可随时恢复；彻底删除后无法找回，全部历史版本也会清空。</p>}

          {!loading && list.length === 0 && (
            <EmptyState
              title={view === "active" ? (query.trim() ? "没有匹配的记忆" : scope ? "这个项目还没有专属记忆" : "还没有记忆") : view === "archived" ? "没有归档的记忆" : "回收站是空的"}
              description={view === "active" ? (query.trim() ? "换个关键词试试，或切换到全局范围查看。" : scope ? "在对应项目的对话里聊几句，专属记忆会出现在这里。" : "聊几句之后，它会自己记下你的偏好和情况；也可以手动添加。") : view === "archived" ? "归档的记忆不会进入对话或检索，可在这里随时恢复。" : "删除的记忆会先放在这里，可在彻底删除前恢复。"}
            />
          )}
          {loading && list.length === 0 && <PageSkeleton rows={4} />}
          {view === "active" && pagedList.visible.map((it) => {
            const editing = editId === it.id
            const showingHistory = historyId === it.id
            return (
              <div className="mem-item mem-item-rich" key={it.id}>
                <div className="mem-item-main">
                  {editing ? (
                    <div style={{ flex: 1, display: "flex", flexDirection: "column", gap: 6 }}>
                      <div className="row" style={{ marginTop: 0, flexWrap: "wrap" }}>
                        <select className="input" value={editKind} onChange={(e) => setEditKind(e.target.value as any)} style={{ width: 96 }}>
                          <option value="long">长期</option><option value="temp">临时</option>
                        </select>
                        <label className="small mem-conf-edit">置信度 <input type="number" min={0} max={100} step={5} value={Math.round(editConfidence * 100)} onChange={(e) => setEditConfidence(Math.max(0.1, Math.min(1, (Number(e.target.value) || 0) / 100)))} />%</label>
                      </div>
                      <input className="input" style={{ flex: 1 }} value={editText} onChange={(e) => setEditText(e.target.value)} autoFocus />
                      <div className="row" style={{ marginTop: 0 }}>
                        <button className="btn small primary" disabled={busy || !editText.trim()} onClick={() => void saveEdit(it.id)}>保存</button>
                        <button className="btn small ghost" onClick={() => setEditId(null)}>取消</button>
                      </div>
                    </div>
                  ) : (
                    <>
                      <input type="checkbox" checked={selected.has(it.id)} onChange={(e) => setSelected((p) => { const n = new Set(p); if (e.target.checked) n.add(it.id); else n.delete(it.id); return n })} title="勾选两条以上可合并；或与重复建议一起合并" />
                      <span className={`badge ${it.kind === "long" ? "accent" : ""}`}>{it.kind === "long" ? "长期" : "临时"}</span>
                      <span className="txt">{it.text}</span>
                    </>
                  )}
                  {!editing && (
                    <div className="mem-item-side">
                      <span className="mem-confidence" title="记忆置信度">置信度 {pct(it.confidence)}%</span>
                      <span className="small muted mem-meta" title={`更新：${fmtDateTime(it.updated_at || it.created_at)}`}>{sourceLinks(it)} · {fmtDateTime(it.updated_at || it.created_at)}</span>
                      <div className="row mem-item-actions">
                        <button className="btn ghost small" onClick={() => void toggleHistory(it)} title="查看版本历史"><History size={13} aria-hidden="true" /> <span>历史</span></button>
                        <button className="btn ghost small" onClick={() => startEdit(it)} title="编辑记忆"><IconPencil size={13} aria-hidden="true" /> <span>编辑</span></button>
                        <button className="btn ghost small" onClick={() => void archiveItem(it.id)} disabled={busy} title="归档这条记忆"><Archive size={13} aria-hidden="true" /> <span>归档</span></button>
                        <button className="btn ghost small danger-text" onClick={() => void removeItem(it.id)} disabled={busy} title="移入回收站"><IconTrash size={14} aria-hidden="true" /> <span>删除</span></button>
                      </div>
                    </div>
                  )}
                </div>
                {showingHistory && (
                  <div className="mem-history-panel">
                    <div className="small muted">版本历史（最新在前）</div>
                    {versions.length === 0 && <div className="small muted">正在读取历史…</div>}
                    {versions.map((v) => (
                      <div className="mem-version" key={v.id}>
                        <div className="mem-version-head"><span className="badge">{ACTION_LABEL[v.action] || v.action}</span><span className="small muted">{fmtDateTime(v.created_at)} · 置信度 {pct(v.confidence)}%</span></div>
                        <div className="mem-version-text">{v.text}</div>
                        <div className="row" style={{ marginTop: 4 }}>
                          <button className="btn small ghost" onClick={() => void restoreVersion(it, v)} disabled={busy}><RotateCcw size={13} aria-hidden="true" /> 恢复此版本</button>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )
          })}

          {view === "archived" && pagedList.visible.map((it) => (
            <div className="mem-item mem-item-rich" key={it.id}>
              <div className="mem-item-main">
                <span className={`badge ${it.kind === "long" ? "accent" : ""}`}>{it.kind === "long" ? "长期" : "临时"}</span>
                <span className="txt">{it.text}</span>
                <div className="mem-item-side">
                  <span className="small muted">置信度 {pct(it.confidence)}% · 归档于 {fmtDateTime(it.archived_at || it.updated_at || it.created_at)}</span>
                  <div className="row mem-item-actions">
                    <button className="btn small" onClick={() => void restoreItem(it.id)} disabled={busy}><RotateCcw size={13} aria-hidden="true" /> 恢复</button>
                    <button className="btn ghost small danger-text" onClick={() => void removeItem(it.id)} disabled={busy}><IconTrash size={14} aria-hidden="true" /> 移到回收站</button>
                  </div>
                </div>
              </div>
            </div>
          ))}

          {view === "trash" && pagedList.visible.map((it) => (
            <div className="mem-item mem-item-rich" key={it.id}>
              <div className="mem-item-main">
                <span className="badge">{it.kind === "long" ? "长期" : "临时"}</span>
                <span className="txt">{it.text}</span>
                <div className="mem-item-side">
                  <span className="small muted">移入回收站于 {fmtDateTime(it.archived_at || it.updated_at || it.created_at)}</span>
                  <div className="row mem-item-actions">
                    <button className="btn small" onClick={() => void restoreItem(it.id)} disabled={busy}><RotateCcw size={13} aria-hidden="true" /> 恢复</button>
                    <button className="btn small danger" onClick={() => void purgeItem(it.id)} disabled={busy}><Trash2 size={13} aria-hidden="true" /> 彻底删除</button>
                  </div>
                </div>
              </div>
            </div>
          ))}
          <ListLoadMore hidden={pagedList.hidden} total={pagedList.total} onMore={pagedList.loadMore} />
        </div>
      </div>
    </div>
  )
}