import { useEffect, useRef, useState } from "react"
import { Folder } from "lucide-react"
import { api, type FileRow, type KnowledgeHit } from "../api"
import { IconClose, IconCopy, IconDownload, IconPaperclip, IconTrash } from "../components/Icons"
import { copyText, fmtDateTime, fmtSize } from "../utils"
import { uiConfirm, uiPrompt } from "../components/DialogHost"
import { ImageAnnotator } from "../components/ImageAnnotator"
import { useAsyncResource } from "../hooks/useAsyncResource"
import { usePagedList } from "../hooks/usePagedList"
import { ListLoadMore } from "../components/PageState"
import { ErrorState, PageSkeleton } from "../components/PageState"

const KIND_LABEL: Record<string, string> = {
  doc: "DOC", sheet: "XLS", slides: "PPT", pdf: "PDF", image: "IMG", text: "TXT", file: "FILE",
}

type KnowledgeReport = {
  query: string
  mode: string
  warning?: string
  results: KnowledgeHit[]
  groups: Record<string, KnowledgeHit[]>
  duration_ms: number
  embedded_chunks: number
  pending_embedding: number
}

type KnowledgeIndexView = {
  status: {
    initialized: boolean; chunk_size: number; files_total: number; files_with_text: number; files_indexed: number; files_empty: number
    notes_total: number; notes_indexed: number; memories_total: number; memories_indexed: number; chunks: number
    embedded_chunks: number; pending_embedding: number; last_indexed_at: number
  }
  embedding: { enabled: boolean; effective: boolean; reason?: string; embedding_model?: string; user_model?: { name: string; model: string } }
  embedding_stats: { total: number; embedded: number; pending: number }
}

type EvidenceView = { before: string; hit: string; after: string; matched: boolean; clippedStart: boolean; clippedEnd: boolean }

function evidenceView(text: string, offset: number, query?: string): EvidenceView {
  const rs = Array.from(text)
  const len = rs.length
  let pos = Math.max(0, Math.min(Math.round(offset) || 0, Math.max(0, len - 1)))
  let hitLen = 0
  let matched = false
  const qn = (query || "").replace(/\s+/g, " ").trim()
  const terms = [qn, qn.replace(/^…+|…+$/g, "").trim(), qn.slice(0, 36), qn.slice(0, 18), qn.slice(-18)]
    .map((t) => t.trim()).filter((t, i, arr) => t.length >= 2 && arr.indexOf(t) === i)
  const tryIn = (haystack: string, base: number, term: string) => {
    const i = haystack.toLowerCase().indexOf(term.toLowerCase())
    if (i < 0) return false
    pos = base + Array.from(haystack.slice(0, i)).length
    hitLen = Array.from(term).length
    matched = true
    return true
  }
  if (terms.length) {
    const ws = Math.max(0, pos - 220)
    const we = Math.min(len, pos + 700)
    const windowText = rs.slice(ws, we).join("")
    for (const term of terms) {
      if (tryIn(windowText, ws, term)) break
    }
    if (!matched) {
      for (const term of terms) {
        if (tryIn(text, 0, term)) break
      }
    }
  }
  const start = Math.max(0, pos - 110)
  const end = Math.min(len, pos + Math.max(hitLen, 0) + 240)
  return {
    before: rs.slice(start, pos).join(""),
    hit: matched ? rs.slice(pos, pos + hitLen).join("") : "",
    after: rs.slice(pos + hitLen, end).join(""),
    matched,
    clippedStart: start > 0,
    clippedEnd: end < len,
  }
}

export function Files({ focus }: { focus?: { id: string; nonce: number } | null } = {}) {
  const res = useAsyncResource(async (signal) => {
    const d = await api<{ files: FileRow[]; used_bytes: number; quota_bytes: number }>("/api/files", { signal })
    return { files: d.files || [], used: d.used_bytes || 0, quota: d.quota_bytes || (1 << 30) }
  }, [])
  const files = res.data?.files || []
  const used = res.data?.used || 0
  const quota = res.data?.quota || (1 << 30)
  const [err, setErr] = useState("")
  const [busy, setBusy] = useState(false)
  const [dragOver, setDragOver] = useState(false)
  const [ocrBusy, setOcrBusy] = useState("")
  const [editImage, setEditImage] = useState<FileRow | null>(null)
  const [ocrRes, setOcrRes] = useState<{ id: string; name: string; text: string; chars: number; empty?: boolean } | null>(null)
  const [textRes, setTextRes] = useState<{ id: string; name: string; text: string; chars: number; truncated?: boolean } | null>(null)
  const [copied, setCopied] = useState(false)
  const [fq, setFq] = useState(() => new URLSearchParams(window.location.search).get("sq") || "")
  const [folderFilter, setFolderFilter] = useState(() => new URLSearchParams(window.location.search).get("folder") || "")
  const [folderDraft, setFolderDraft] = useState<{ id: string; folder: string; tags: string } | null>(null)
  const [reBusy, setReBusy] = useState("")
  const [highlight, setHighlight] = useState<{ offset: number; query?: string } | null>(null)
  const [indexView, setIndexView] = useState<KnowledgeIndexView | null>(null)
  const [idxBusy, setIdxBusy] = useState("")
  const [chunkDraft, setChunkDraft] = useState("480")
  const [ksScope, setKsScope] = useState<"file" | "note" | "memory" | "all">("file")
  const [ksRep, setKsRep] = useState<KnowledgeReport | null>(null)
  const [ksLoading, setKsLoading] = useState(false)
  const [selectedFiles, setSelectedFiles] = useState<Set<string>>(new Set())
  const [notice, setNotice] = useState("")
  const ref = useRef<HTMLInputElement | null>(null)
  const idxLoadedRef = useRef(false)
  const ksSeq = useRef(0)
  const focusOnce = useRef(false)
  const autoUploadOnce = useRef(false)
  const focusNonceRef = useRef(0)

  // 筛选状态同步到地址栏：刷新、收藏与分享都能恢复当前搜索与目录。
  useEffect(() => {
    const sp = new URLSearchParams(window.location.search)
    if (fq.trim()) sp.set("sq", fq); else sp.delete("sq")
    if (folderFilter) sp.set("folder", folderFilter); else sp.delete("folder")
    const qs = sp.toString()
    const next = window.location.pathname + (qs ? "?" + qs : "")
    if (next !== window.location.pathname + window.location.search) {
      try { window.history.replaceState(window.history.state, "", next) } catch { /* 忽略 */ }
    }
  }, [fq, folderFilter])

  useEffect(() => {
    const onPop = () => {
      const sp = new URLSearchParams(window.location.search)
      setFq(sp.get("sq") || "")
      setFolderFilter(sp.get("folder") || "")
    }
    window.addEventListener("popstate", onPop)
    return () => window.removeEventListener("popstate", onPop)
  }, [])

  async function loadIndex(quiet = true) {
    try {
      const d = await api<KnowledgeIndexView>("/api/knowledge/index")
      setIndexView(d)
      if (!idxLoadedRef.current) {
        idxLoadedRef.current = true
        setChunkDraft(String(d.status.chunk_size))
      }
    } catch (e: any) {
      if (!quiet) setErr(e?.message || "读取知识索引状态失败")
    }
  }

  async function load() {
    await res.reload({ quiet: true })
    await loadIndex(true)
  }

  useEffect(() => { void loadIndex(true) }, [])

  useEffect(() => {
    const q = fq.trim()
    if (!q) { setKsRep(null); setKsLoading(false); return }
    const seq = ++ksSeq.current
    setKsLoading(true)
    const t = setTimeout(async () => {
      try {
        const types = ksScope === "all" ? "file,note,memory" : ksScope
        const d = await api<KnowledgeReport>(`/api/knowledge/search?q=${encodeURIComponent(q)}&types=${types}&limit=8`)
        if (seq === ksSeq.current) setKsRep(d)
      } catch (e: any) {
        if (seq === ksSeq.current) { setKsRep(null); setErr(e?.message || "知识检索失败") }
      } finally {
        if (seq === ksSeq.current) setKsLoading(false)
      }
    }, 280)
    return () => clearTimeout(t)
  }, [fq, ksScope])

  async function focusFileById(id: string, hl?: { offset: number; query?: string } | null) {
    setHighlight(hl || null)
    const d = await api<{ id: string; name: string; text: string; chars: number; truncated?: boolean }>(`/api/files/${id}/text`)
    setTextRes(d); setOcrRes(null); setCopied(false)
    setTimeout(() => { const el = document.getElementById("file-focus-" + id); if (el) el.scrollIntoView({ block: "center" }) }, 100)
  }

  function hitClick(h: KnowledgeHit) {
    if (h.source_type === "file" && h.file_id) {
      void focusFileById(h.file_id, { offset: h.offset, query: fq.trim() || h.title }).catch((e: any) => setErr(e?.message || "读取文件失败"))
      return
    }
    if (h.source_type === "note") {
      window.location.href = `/library?tab=notes&note=${h.note_id || ""}&sq=${encodeURIComponent(fq.trim() || h.title)}`
      return
    }
    window.location.href = `/library?tab=memory&sq=${encodeURIComponent(fq.trim() || h.title)}`
  }

  function toggleSelectFile(id: string) {
    setSelectedFiles((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id); else next.add(id)
      return next
    })
  }

  async function rebuildIndex() {
    setIdxBusy("rebuild"); setErr("")
    try {
      const d = await api<KnowledgeIndexView>("/api/knowledge/index/rebuild", { method: "POST", timeoutMs: 120000 })
      setIndexView(d); setChunkDraft(String(d.status.chunk_size)); setNotice("知识索引已重建")
    } catch (e: any) { setErr(e?.message || "重建索引失败") } finally { setIdxBusy("") }
  }

  async function saveChunkSize() {
    const n = Number(chunkDraft)
    if (!Number.isFinite(n) || n < 200 || n > 2000) { setErr("分块大小需在 200–2000 字之间"); return }
    setIdxBusy("chunk"); setErr("")
    try {
      const d = await api<KnowledgeIndexView>("/api/knowledge/index", { method: "PUT", body: JSON.stringify({ chunk_size: Math.round(n) }), timeoutMs: 120000 })
      setIndexView(d); setChunkDraft(String(d.status.chunk_size)); setNotice("分块设置已保存并重建索引")
    } catch (e: any) { setErr(e?.message || "保存分块设置失败") } finally { setIdxBusy("") }
  }

  async function embedKnowledge() {
    setIdxBusy("embed"); setErr("")
    try {
      const d = await api<{ ok: boolean; report: { embedded: number; pending: number }; index: KnowledgeIndexView }>("/api/knowledge/embed", { method: "POST", body: JSON.stringify({ limit: 128 }), timeoutMs: 180000 })
      setIndexView(d.index); setNotice(d.report.embedded > 0 ? `已生成 ${d.report.embedded} 个片段的语义向量` : "没有待生成向量的片段")
    } catch (e: any) { setErr(e?.message || "生成语义向量失败") } finally { setIdxBusy("") }
  }

  async function bulkMeta(kind: "folder" | "tags") {
    const ids = Array.from(selectedFiles)
    if (ids.length === 0) return
    if (kind === "folder") {
      const folder = await uiPrompt({ title: `给 ${ids.length} 个文件设置目录`, description: "留空保存会移到未分类目录。", defaultValue: folderFilter || "", placeholder: "例如：工作 / 项目资料" })
      if (folder === null) return
      try {
        const d = await api<{ updated: number; skipped: number }>("/api/files/bulk", { method: "POST", body: JSON.stringify({ ids, action: "meta", folder: folder.trim() }) })
        setSelectedFiles(new Set()); await load(); setNotice(`已更新 ${d.updated} 个文件的目录`)
      } catch (e: any) { setErr(e?.message || "批量设置目录失败") }
      return
    }
    const tags = await uiPrompt({ title: `给 ${ids.length} 个文件添加标签`, description: "多个标签用逗号分隔，已有标签会自动去重。", defaultValue: "", placeholder: "例如：重点,待读" })
    if (tags === null || !tags.trim()) return
    try {
      const d = await api<{ updated: number; skipped: number }>("/api/files/bulk", { method: "POST", body: JSON.stringify({ ids, action: "meta", tags: tags.trim(), tags_mode: "append" }) })
      setSelectedFiles(new Set()); await load(); setNotice(`已为 ${d.updated} 个文件添加标签`)
    } catch (e: any) { setErr(e?.message || "批量添加标签失败") }
  }

  async function bulkDelete() {
    const ids = Array.from(selectedFiles)
    if (ids.length === 0) return
    if (!(await uiConfirm({ title: `删除选中的 ${ids.length} 个文件？`, description: "删除后无法恢复，它们在资料库索引里的内容也会同步失效。", confirmText: "删除", danger: true }))) return
    try {
      const d = await api<{ deleted: number; skipped: number }>("/api/files/bulk", { method: "POST", body: JSON.stringify({ ids, action: "delete" }) })
      setSelectedFiles(new Set()); setTextRes(null); setOcrRes(null); setHighlight(null)
      await load(); setNotice(`已删除 ${d.deleted} 个文件`)
    } catch (e: any) { setErr(e?.message || "批量删除失败") }
  }

  function askSelected() {
    if (selectedFiles.size > 3) { setErr("带引用提问一次最多选 3 个文件"); return }
    const chosen = files.filter((f) => selectedFiles.has(f.id))
    if (chosen.length === 0) return
    try {
      localStorage.setItem("bs_chat_files", JSON.stringify(chosen.map((f) => ({ id: f.id, name: f.name, kind: f.kind, text_len: f.text_len || 0 }))))
      localStorage.setItem("bs_use_kb", "1")
      localStorage.setItem("bs_chat_seed", "请根据我选中的资料回答问题，并在回答中标注引用出处：\n")
    } catch { /* 忽略 */ }
    window.location.href = "/"
  }

  useEffect(() => {
    if (!res.data) return
    const valid = new Set((res.data.files || []).map((f) => f.id))
    setSelectedFiles((prev) => {
      if (prev.size === 0) return prev
      const next = new Set<string>()
      prev.forEach((id) => { if (valid.has(id)) next.add(id) })
      return next.size === prev.size ? prev : next
    })
  }, [res.data])

  useEffect(() => {
    if (!res.data || focusOnce.current) return
    focusOnce.current = true
    void (async () => {
      try {
        const sp = new URLSearchParams(window.location.search)
        const focus = sp.get("focus")
        const off = Number(sp.get("offset") || "0")
        const q = sp.get("q") || sp.get("snippet") || undefined
        if (focus) {
          setFq("")
          setFolderFilter("")
          await focusFileById(focus, (off > 0 || q) ? { offset: off, query: q } : null)
        }
      } catch { /* 忽略 */ }
    })()
  }, [res.data])

  // 命令面板打开指定资料：不需要刷新整页，直接定位并读取正文。
  const focusId = focus?.id
  const focusNonce = focus?.nonce
  useEffect(() => {
    if (!focusId || !res.data || focusNonce == null || focusNonce === focusNonceRef.current) return
    focusNonceRef.current = focusNonce
    setFq("")
    setFolderFilter("")
    void focusFileById(focusId, null).catch((e: any) => setErr(e?.message || "读取正文失败"))
  }, [focusId, focusNonce, res.data])

  // 命令面板「上传资料」：进入本页后直接打开文件选择器。
  useEffect(() => {
    if (!res.data || autoUploadOnce.current) return
    try {
      if (sessionStorage.getItem("bs_auto_upload") === "1") {
        autoUploadOnce.current = true
        sessionStorage.removeItem("bs_auto_upload")
        setTimeout(() => ref.current?.click(), 80)
      }
    } catch { /* 忽略 */ }
  }, [res.data])

  useEffect(() => {
    const onPick = () => ref.current?.click()
    window.addEventListener("bs-pick-file", onPick)
    return () => window.removeEventListener("bs-pick-file", onPick)
  }, [])

  async function uploadList(list: File[]) {
    if (list.length === 0 || busy) return
    setBusy(true)
    setErr("")
    try {
      for (const f of list) {
        const fd = new FormData()
        fd.append("file", f)
        try {
          await api("/api/files", { method: "POST", body: fd, timeoutMs: 120000 })
        } catch (e: any) {
          throw new Error(`${f.name}：${e?.message || "上传失败"}`)
        }
      }
      setNotice(`已上传 ${list.length} 个文件，知识索引已自动更新`)
    } catch (er: any) {
      setErr(er.message)
    } finally {
      await load()
      setBusy(false)
    }
  }

  async function upload(e: React.ChangeEvent<HTMLInputElement>) {
    const list = Array.from(e.target.files || [])
    e.target.value = ""
    await uploadList(list)
  }

  async function viewText(f: FileRow) {
    setErr("")
    try {
      const d = await api<{ id: string; name: string; text: string; chars: number; truncated?: boolean }>(`/api/files/${f.id}/text`)
      setTextRes(d)
      setOcrRes(null)
      setCopied(false)
      setHighlight(null)
    } catch (e: any) {
      setErr(e.message || "读取正文失败")
    }
  }

  async function copyTextRes() {
    if (!textRes) return
    const ok = await copyText(textRes.text)
    if (!ok) { setErr("复制失败，请手动选中复制"); return }
    setCopied(true); setTimeout(() => setCopied(false), 1500)
  }

  async function runOCR(f: FileRow) {
    setErr("")
    setOcrBusy(f.id)
    setCopied(false)
    try {
      const d = await api<{ file_id: string; name: string; text: string; chars: number; empty?: boolean }>("/api/ocr", { method: "POST", body: JSON.stringify({ file_id: f.id }), timeoutMs: 120000 })
      setOcrRes({ id: d.file_id, name: d.name, text: d.text, chars: d.chars, empty: d.empty })
      await load()
    } catch (e: any) {
      setErr(e.message || "识别失败")
    } finally {
      setOcrBusy("")
    }
  }

  async function copyOcr() {
    if (!ocrRes) return
    const ok = await copyText(ocrRes.text)
    if (!ok) { setErr("复制失败，请手动选中复制"); return }
    setCopied(true); setTimeout(() => setCopied(false), 1500)
  }

  async function remove(id: string) {
    if (!(await uiConfirm({ title: "删除这个文件？", description: "删除后无法恢复，关联的资料库检索也会失效。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/files/${id}`, { method: "DELETE" })
      setTextRes((cur) => (cur?.id === id ? null : cur))
      setOcrRes((cur) => (cur?.id === id ? null : cur))
      setHighlight(null)
      setFolderDraft((cur) => (cur?.id === id ? null : cur))
      await load()
    } catch (e: any) {
      setErr(e.message)
    }
  }


  async function saveMeta(f: FileRow) {
    if (!folderDraft || folderDraft.id !== f.id) return
    try {
      await api(`/api/files/${f.id}`, { method: "PATCH", body: JSON.stringify({ folder: folderDraft.folder, tags: folderDraft.tags }) })
      setFolderDraft(null)
      await load()
    } catch (e: any) { setErr(e.message) }
  }

  async function reextract(f: FileRow) {
    setReBusy(f.id); setErr("")
    try {
      const d = await api<{ text: string; chars: number }>(`/api/files/${f.id}/reextract`, { method: "POST", timeoutMs: 120000 })
      await load()
      setTextRes({ id: f.id, name: f.name, text: d.text, chars: d.chars })
      setOcrRes(null)
    } catch (e: any) { setErr(e.message || "重新解析失败") } finally { setReBusy("") }
  }

  const evidence = highlight && textRes?.text.trim() ? evidenceView(textRes.text, highlight.offset, highlight.query) : null
  const idx = indexView?.status
  const emb = indexView?.embedding
  const embStats = indexView?.embedding_stats
  const filteredFiles = files.filter((f) => (!fq.trim() || f.name.toLowerCase().includes(fq.trim().toLowerCase()) || (f.tags || "").toLowerCase().includes(fq.trim().toLowerCase())) && (!folderFilter || f.folder === folderFilter))
  const revealFileId = textRes?.id || (focus ? focus.id : "")
  const revealIndex = revealFileId ? filteredFiles.findIndex((f) => f.id === revealFileId) : -1
  const pagedFiles = usePagedList(filteredFiles, { pageSize: 30, resetKey: fq.trim() + "|" + folderFilter, revealIndex })
  const allFilteredSelected = filteredFiles.length > 0 && filteredFiles.every((f) => selectedFiles.has(f.id))

  return (
    // eslint-disable-next-line jsx-a11y/no-static-element-interactions -- 拖放上传是上传按钮的补充，键盘用户走上传按钮 — 保留页面级拖放
    <div className="page"
      onDragOver={(e) => { if (e.dataTransfer?.types?.includes("Files")) { e.preventDefault(); if (!dragOver) setDragOver(true) } }}
      onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragOver(false) }}
      onDrop={(e) => { e.preventDefault(); setDragOver(false); const list = Array.from(e.dataTransfer?.files || []); if (list.length) void uploadList(list) }}>
      {dragOver && <div className="files-drop" aria-hidden="true"><div><IconPaperclip size={24} /><b>松开即可上传到资料库</b><span>支持文档、表格、图片与文本，可一次拖入多个</span></div></div>}
      <div className="page-col">
        <h2>我的文件</h2>
        <p className="lead">你上传的资料和助手生成的文件都放在这里；资料、笔记与记忆共用一套本地知识索引，支持带引用检索。</p>
        {notice && <div className="mem-notice" role="status">{notice}<button type="button" className="x" onClick={() => setNotice("")} aria-label="关闭提示">×</button></div>}
        <div className="card">
          <div className="spread">
            <div className="small muted">{res.loading && !res.data ? "正在读取资料库…" : `已用 ${fmtSize(used)} / ${fmtSize(quota)}`}</div>
            <button className="btn primary small" onClick={() => ref.current?.click()} disabled={busy}>
              <IconPaperclip size={15} /> {busy ? "上传中…" : "上传文件"}
            </button>
          </div>
          <div className="quota"><i style={{ width: Math.min(100, (used / quota) * 100) + "%" }} /></div>
          {err && <div className="small" role="alert" style={{ color: "var(--danger)", marginTop: 8 }}>{err}</div>}
        </div>
        {idx && emb && (
          <div className="card kb-index-card">
            <div className="spread kb-index-head">
              <div>
                <h3>知识索引</h3>
                <div className="small muted kb-index-stats">
                  <span>资料 {idx.files_indexed}/{idx.files_with_text}</span>
                  <span>笔记 {idx.notes_indexed}/{idx.notes_total}</span>
                  <span>记忆 {idx.memories_indexed}/{idx.memories_total}</span>
                  <span>{idx.chunks} 个片段</span>
                  <span>已向量 {idx.embedded_chunks} / 待处理 {emb.effective ? (embStats?.pending ?? idx.pending_embedding) : idx.pending_embedding}</span>
                </div>
              </div>
              <div className="row kb-index-actions">
                <button className="btn small ghost" onClick={() => void rebuildIndex()} disabled={!!idxBusy}>{idxBusy === "rebuild" ? "重建中…" : "重建索引"}</button>
                <button className="btn small ghost" onClick={() => void embedKnowledge()} disabled={!!idxBusy || !emb.effective || (embStats?.pending ?? 0) === 0} title={emb.effective ? "为用户自带的 embedding 模型生成知识片段向量" : "需先在设置中开启语义检索"}>{idxBusy === "embed" ? "生成中…" : "生成语义向量"}</button>
              </div>
            </div>
            {idx.files_empty > 0 && <div className="small muted" style={{ marginTop: 6 }}>{idx.files_empty} 个文件暂无可检索正文，可重新解析或识别文字后再重建索引。</div>}
            <div className="kb-index-config">
              <label className="small">分块大小 <input className="input kb-chunk-input" type="number" min={200} max={2000} step={10} value={chunkDraft} onChange={(e) => setChunkDraft(e.target.value)} aria-label="知识分块大小" /> 字</label>
              <button className="btn small ghost" onClick={() => void saveChunkSize()} disabled={!!idxBusy || String(idx.chunk_size) === chunkDraft.trim()}>{idxBusy === "chunk" ? "重建中…" : "保存并重建"}</button>
              <span className="small muted kb-embed-hint">{emb.effective ? `语义检索已开启（${emb.embedding_model}，与代码语义搜索共用 BYOK 配置）` : emb.enabled ? `语义检索配置待完善：${emb.reason || "请检查模型配置"}` : "语义检索未开启，当前使用本地 FTS5 关键词检索（可在 设置 → 模型与能力 开启）"}</span>
            </div>
          </div>
        )}
        {ocrRes && (
          <div className="card ocr-panel">
            <div className="spread" style={{ marginBottom: 8 }}>
              <div className="small"><b>识别结果</b> · {ocrRes.name} · {ocrRes.chars} 字</div>
              <div className="row">
                <button className="btn ghost small" onClick={copyOcr}><IconCopy size={14} /> {copied ? "已复制" : "复制文字"}</button>
                <button className="btn ghost small" onClick={() => setOcrRes(null)}>关闭</button>
              </div>
            </div>
            {ocrRes.empty ? (
              <div className="small muted">这张图里没有识别到文字。</div>
            ) : (
              <pre className="ocr-text">{ocrRes.text}</pre>
            )}
            <div className="small muted" style={{ marginTop: 8 }}>识别出的文字已存进这个文件的正文，下次在对话里附上它也能直接用。</div>
          </div>
        )}
        {textRes && (
          <div className="card ocr-panel">
            <div className="spread" style={{ marginBottom: 8 }}>
              <div className="small"><b>文件正文</b> · {textRes.name} · {textRes.chars} 字{textRes.truncated ? "（预览前 5 万字）" : ""}</div>
              <div className="row">
                <button className="btn ghost small" onClick={copyTextRes}><IconCopy size={14} /> {copied ? "已复制" : "复制正文"}</button>
                <button className="btn ghost small" onClick={() => setTextRes(null)}>关闭</button>
              </div>
            </div>
            {evidence && (
              <div className="kb-highlight" role="note">
                <div className="kb-highlight-label">
                  {evidence.matched ? "已定位到引用原文，标黄处就是资料库命中的片段" : "已按引用位置定位到原文附近（未找到完全一致的片段）"}
                  <span className="kb-highlight-meta">{evidence.matched ? "可对照下方完整正文核验" : `位置约在第 ${Math.max(1, highlight?.offset || 0)} 字`}</span>
                </div>
                <div className="kb-highlight-text">
                  {evidence.clippedStart ? "…" : ""}{evidence.before}
                  {evidence.hit && <mark>{evidence.hit}</mark>}
                  {evidence.after}{evidence.clippedEnd ? "…" : ""}
                </div>
              </div>
            )}
            {textRes.text.trim() ? (
              <pre className="ocr-text">{textRes.text}</pre>
            ) : (
              <div className="small muted">这个文件还没有可显示的正文（图片可以在下面点「识别文字」提取）。</div>
            )}
            <div className="small muted" style={{ marginTop: 8 }}>正文来自上传时的自动抽取；在对话里打开「资料库」开关就会自动检索这些内容。</div>
          </div>
        )}
        {res.loading && !res.data && <PageSkeleton rows={5} />}
        {res.error && !res.data && <ErrorState title="资料库没加载出来" message={res.error} onRetry={() => void load()} />}
        {res.error && res.data && <ErrorState title="刷新资料库失败" message={res.error} onRetry={() => void load()} />}
        {(!res.loading || res.data) && !(res.error && !res.data) && (
        <div className="card">
          <div className="spread" style={{ marginBottom: 10, gap: 10, flexWrap: "wrap" }}>
            <div className="small muted">这里也是你的资料库：在对话里打开「资料库」开关，提问时会自动检索资料、笔记与记忆，并返回可定位的引用。</div>
            {files.length > 0 && (
              <div className="file-search-wrap">
                <input className="input file-search" placeholder="搜索文件名、标签或正文…" aria-label="搜索文件名、标签或正文" value={fq}
                  onChange={(e) => setFq(e.target.value)} onKeyDown={(e) => { if (e.key === "Escape") { setFq(""); e.currentTarget.blur() } }} />
                {fq && <button type="button" className="file-search-clear" onClick={() => setFq("")} aria-label="清空筛选" title="清空筛选（Esc）"><IconClose size={13} /></button>}
              </div>
            )}
          </div>
          <div className="kb-scope-row" role="tablist" aria-label="内容检索范围">
            <span className="small muted">内容检索</span>
            {([["file", "资料"], ["note", "笔记"], ["memory", "记忆"], ["all", "全部"]] as const).map(([key, label]) => (
              <button type="button" role="tab" aria-selected={ksScope === key} key={key} className={`chip small ${ksScope === key ? "on" : ""}`} onClick={() => setKsScope(key)}>{label}</button>
            ))}
          </div>
          {fq.trim() && (
            <div className="kb-search-box" aria-live="polite">
              <div className="kb-search-head">
                <span className="small muted">{ksLoading ? "正在检索知识库…" : ksRep ? `命中 ${ksRep.results.length} 条 · ${ksRep.mode === "hybrid" ? "关键词 + 向量混合检索" : "本地 FTS5 关键词检索"} · ${ksRep.duration_ms} ms` : ""}</span>
                {ksRep?.warning && <span className="small muted kb-warn">{ksRep.warning}</span>}
              </div>
              {ksRep && ksRep.results.length > 0 && (
                <div className="kb-result-list">
                  {ksRep.results.map((h, i) => (
                    <button type="button" className="kb-result" key={`${h.source_type}-${h.source_id}-${h.offset}-${i}`} onClick={() => hitClick(h)} title={h.source_type === "file" ? "打开原文并定位高亮" : "打开并定位到对应内容"}>
                      <span className={`kb-type ${h.source_type}`}>{h.source_type === "file" ? "资料" : h.source_type === "note" ? "笔记" : "记忆"}</span>
                      <span className="kb-result-main">
                        <span className="kb-result-title">{h.source_type === "note" ? `笔记：${h.title}` : h.title}</span>
                        <span className="kb-result-snippet">{h.snippet}</span>
                      </span>
                      <span className="kb-result-meta">{h.source === "hybrid" ? "混合" : h.source === "vector" ? "向量" : "关键词"}{h.source_type === "file" ? ` · 第 ${h.offset} 字` : ""}</span>
                    </button>
                  ))}
                </div>
              )}
              {ksRep && ksRep.results.length === 0 && !ksLoading && <div className="small muted kb-empty">没有在所选范围里找到内容，试试更具体的关键词。</div>}
            </div>
          )}
          {Array.from(new Set(files.map((f) => f.folder || "").filter(Boolean))).length > 0 && (
            <div className="drawer-tabs" style={{ marginBottom: 8 }}>
              <button className={`chip small ${!folderFilter ? "on" : ""}`} onClick={() => setFolderFilter("")}>全部目录</button>
              {Array.from(new Set(files.map((f) => f.folder || "").filter(Boolean))).map((fo) => (
                <button key={fo} className={`chip small ${folderFilter === fo ? "on" : ""}`} onClick={() => setFolderFilter(folderFilter === fo ? "" : fo)}><Folder size={13} aria-hidden="true" /> {fo}</button>
              ))}
            </div>
          )}
          {selectedFiles.size > 0 && (
            <div className="file-bulk-bar">
              <span className="small"><b>已选 {selectedFiles.size} 个</b></span>
              <div className="row file-bulk-actions">
                <button className="btn small ghost" onClick={() => void bulkMeta("folder")}>设置目录</button>
                <button className="btn small ghost" onClick={() => void bulkMeta("tags")}>添加标签</button>
                <button className="btn small ghost danger-text" onClick={() => void bulkDelete()}>删除</button>
                <button className="btn small primary" onClick={askSelected} disabled={selectedFiles.size > 3} title={selectedFiles.size > 3 ? "一次最多选 3 个文件带引用提问" : "带着选中的文件回到对话，回答会带可点击引用"}>{selectedFiles.size > 3 ? "最多选 3 个提问" : "带引用提问"}</button>
                <button className="btn small ghost" onClick={() => setSelectedFiles(new Set())}>取消选择</button>
              </div>
            </div>
          )}
          {files.length === 0 ? (
            <div className="empty">还没有文件。上传一个，或者让助手帮你生成一份文档。</div>
          ) : (
            <>
              {filteredFiles.length > 0 && (
                <label className="small file-select-all">
                  <input type="checkbox" checked={allFilteredSelected} onChange={() => setSelectedFiles((prev) => {
                    const next = new Set(prev)
                    if (allFilteredSelected) filteredFiles.forEach((f) => next.delete(f.id))
                    else filteredFiles.forEach((f) => next.add(f.id))
                    return next
                  })} /> 全选当前列表（{filteredFiles.length}）
                </label>
              )}
              {filteredFiles.length === 0 ? (
                <div className="empty">{ksRep && ksRep.results.length > 0 ? `文件名与标签没有匹配「${fq.trim()}」，可查看上方知识检索结果。` : `没有匹配「${fq.trim()}」的文件。`}</div>
              ) : pagedFiles.visible.map((f) => (
                <div className={`file-row ${textRes?.id === f.id ? "on" : ""}`} key={f.id} id={"file-focus-" + f.id}>
                  <input type="checkbox" className="file-select" checked={selectedFiles.has(f.id)} onChange={() => toggleSelectFile(f.id)} aria-label={`选择 ${f.name}`} />
                  <div className="file-ico">{KIND_LABEL[f.kind] || "FILE"}</div>
                  <div className="meta">
                    <div className="name">{f.name}</div>
                    <div className="sub">{fmtSize(f.size)} · {fmtDateTime(f.created_at)}{f.folder ? ` · 文件夹 ${f.folder}` : ""}{f.tags ? ` · #${f.tags}` : ""}{f.session_id ? " · 来自对话" : ""}{(f.text_len ?? 0) > 0 ? ` · 已抽取 ${f.text_len} 字` : (f.kind === "image" ? "" : " · 未抽取正文")}</div>
                    {folderDraft?.id === f.id && (
                      <div className="row" style={{ marginTop: 6 }}>
                        <input className="input" style={{ width: 130 }} placeholder="目录，如：工作" value={folderDraft.folder} onChange={(e) => setFolderDraft({ ...folderDraft, folder: e.target.value })} />
                        <input className="input" style={{ width: 150 }} placeholder="标签，逗号分隔" value={folderDraft.tags} onChange={(e) => setFolderDraft({ ...folderDraft, tags: e.target.value })} />
                        <button className="btn small primary" onClick={() => void saveMeta(f)}>保存</button>
                        <button className="btn small ghost" onClick={() => setFolderDraft(null)}>取消</button>
                      </div>
                    )}
                  </div>
                  <div className="file-acts">
                    <button className="btn small ghost" onClick={() => setFolderDraft(folderDraft?.id === f.id ? null : { id: f.id, folder: f.folder || "", tags: f.tags || "" })} title="设置目录与标签">整理</button>
                    {f.kind !== "image" && (f.text_len ?? 0) === 0 && (
                      <button className="btn small ghost" onClick={() => void reextract(f)} disabled={reBusy === f.id} title="重新解析正文（解析质检）">{reBusy === f.id ? "解析中…" : "重新解析"}</button>
                    )}
                    {(f.text_len ?? 0) > 0 && (
                      <button className="btn small ghost" onClick={() => void viewText(f)} title="查看已抽取的正文">
                        正文
                      </button>
                    )}
                    {f.kind === "image" && (
                      <>
                        <button className="btn small ghost" onClick={() => setEditImage(f)} title="旋转、裁剪、矩形/箭头/文字标注并保存为新附件">编辑图片</button>
                        <button className="btn small ghost" onClick={() => void runOCR(f)} disabled={ocrBusy === f.id} title="独立识别图片里的文字">
                          {ocrBusy === f.id ? "识别中…" : "识别文字"}
                        </button>
                      </>
                    )}
                    <a className="btn small ghost" href={`/api/files/${f.id}`} title="下载"><IconDownload /></a>
                    <button className="btn small ghost" onClick={() => remove(f.id)} title="删除"><IconTrash /></button>
                  </div>
                </div>
              ))}
              <ListLoadMore hidden={pagedFiles.hidden} total={pagedFiles.total} onMore={pagedFiles.loadMore} />
            </>
          )}
        </div>
        )}
        <input ref={ref} type="file" multiple style={{ display: "none" }} onChange={upload} />
        {editImage && (
          <ImageAnnotator
            src={`/api/files/${editImage.id}`}
            name={editImage.name}
            onClose={() => setEditImage(null)}
            onSaved={() => { setNotice("已保存标注图片到资料库"); void load() }}
          />
        )}
      </div>
    </div>
  )
}