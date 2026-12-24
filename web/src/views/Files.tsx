import { useEffect, useRef, useState } from "react"
import { Folder } from "lucide-react"
import { api, type FileRow } from "../api"
import { IconClose, IconCopy, IconDownload, IconPaperclip, IconTrash } from "../components/Icons"
import { copyText, fmtDateTime, fmtSize } from "../utils"
import { uiConfirm } from "../components/DialogHost"
import { useAsyncResource } from "../hooks/useAsyncResource"
import { ErrorState, PageSkeleton } from "../components/PageState"

const KIND_LABEL: Record<string, string> = {
  doc: "DOC", sheet: "XLS", slides: "PPT", pdf: "PDF", image: "IMG", text: "TXT", file: "FILE",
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
    .map((t) => t.trim()).filter((t, i, arr) => t.length >= 4 && arr.indexOf(t) === i)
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
  const [ocrRes, setOcrRes] = useState<{ id: string; name: string; text: string; chars: number; empty?: boolean } | null>(null)
  const [textRes, setTextRes] = useState<{ id: string; name: string; text: string; chars: number; truncated?: boolean } | null>(null)
  const [copied, setCopied] = useState(false)
  const [fq, setFq] = useState(() => new URLSearchParams(window.location.search).get("sq") || "")
  const [folderFilter, setFolderFilter] = useState(() => new URLSearchParams(window.location.search).get("folder") || "")
  const [folderDraft, setFolderDraft] = useState<{ id: string; folder: string; tags: string } | null>(null)
  const [reBusy, setReBusy] = useState("")
  const [highlight, setHighlight] = useState<{ offset: number; query?: string } | null>(null)
  const ref = useRef<HTMLInputElement | null>(null)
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

  async function load() {
    await res.reload({ quiet: true })
  }
  async function focusFileById(id: string, hl?: { offset: number; query?: string } | null) {
    const f = (res.data?.files || []).find((x) => x.id === id)
    if (!f) return
    setHighlight(hl || null)
    const d = await api<{ id: string; name: string; text: string; chars: number; truncated?: boolean }>(`/api/files/${id}/text`)
    setTextRes(d); setOcrRes(null); setCopied(false)
    setTimeout(() => { const el = document.getElementById("file-focus-" + id); if (el) el.scrollIntoView({ block: "center" }) }, 100)
  }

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
  useEffect(() => {
    if (!focus || !res.data || focus.nonce === focusNonceRef.current) return
    focusNonceRef.current = focus.nonce
    setFq("")
    setFolderFilter("")
    void focusFileById(focus.id, null).catch((e: any) => setErr(e?.message || "读取正文失败"))
  }, [focus?.nonce, res.data])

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

  return (
    <div className="page"
      onDragOver={(e) => { if (e.dataTransfer?.types?.includes("Files")) { e.preventDefault(); if (!dragOver) setDragOver(true) } }}
      onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragOver(false) }}
      onDrop={(e) => { e.preventDefault(); setDragOver(false); const list = Array.from(e.dataTransfer?.files || []); if (list.length) void uploadList(list) }}>
      {dragOver && <div className="files-drop" aria-hidden="true"><div><IconPaperclip size={24} /><b>松开即可上传到资料库</b><span>支持文档、表格、图片与文本，可一次拖入多个</span></div></div>}
      <div className="page-col">
        <h2>我的文件</h2>
        <p className="lead">你上传的资料和助手生成的文件都放在这里。</p>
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
        {res.error && !res.data && <ErrorState title="资料库没加载出来" message={res.error} onRetry={() => void res.reload()} />}
        {res.error && res.data && <ErrorState title="刷新资料库失败" message={res.error} onRetry={() => void res.reload({ quiet: true })} />}
        {(!res.loading || res.data) && !(res.error && !res.data) && (
        <div className="card">
          <div className="spread" style={{ marginBottom: 10, gap: 10, flexWrap: "wrap" }}>
            <div className="small muted">这里也是你的资料库：在对话里打开「资料库」开关，提问时会自动从这些文件的正文里检索相关内容。</div>
            {files.length > 0 && (
              <div className="file-search-wrap">
                <input className="input file-search" placeholder="按文件名或标签筛选…" aria-label="按文件名或标签筛选" value={fq}
                  onChange={(e) => setFq(e.target.value)} onKeyDown={(e) => { if (e.key === "Escape") { setFq(""); e.currentTarget.blur() } }} />
                {fq && <button type="button" className="file-search-clear" onClick={() => setFq("")} aria-label="清空筛选" title="清空筛选（Esc）"><IconClose size={13} /></button>}
              </div>
            )}
          </div>
          {Array.from(new Set(files.map((f) => f.folder || "").filter(Boolean))).length > 0 && (
            <div className="drawer-tabs" style={{ marginBottom: 8 }}>
              <button className={`chip small ${!folderFilter ? "on" : ""}`} onClick={() => setFolderFilter("")}>全部目录</button>
              {Array.from(new Set(files.map((f) => f.folder || "").filter(Boolean))).map((fo) => (
                <button key={fo} className={`chip small ${folderFilter === fo ? "on" : ""}`} onClick={() => setFolderFilter(folderFilter === fo ? "" : fo)}><Folder size={13} aria-hidden="true" /> {fo}</button>
              ))}
            </div>
          )}
          {files.length === 0 ? (
            <div className="empty">还没有文件。上传一个，或者让助手帮你生成一份文档。</div>
          ) : files.filter((f) => (!fq.trim() || f.name.toLowerCase().includes(fq.trim().toLowerCase()) || (f.tags || "").toLowerCase().includes(fq.trim().toLowerCase())) && (!folderFilter || f.folder === folderFilter)).length === 0 ? (
            <div className="empty">没有匹配「{fq.trim()}」的文件。</div>
          ) : (
            files.filter((f) => (!fq.trim() || f.name.toLowerCase().includes(fq.trim().toLowerCase()) || (f.tags || "").toLowerCase().includes(fq.trim().toLowerCase())) && (!folderFilter || f.folder === folderFilter)).map((f) => (
              <div className={`file-row ${textRes?.id === f.id ? "on" : ""}`} key={f.id} id={"file-focus-" + f.id}>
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
                    <button className="btn small ghost" onClick={() => void runOCR(f)} disabled={ocrBusy === f.id} title="独立识别图片里的文字">
                      {ocrBusy === f.id ? "识别中…" : "识别文字"}
                    </button>
                  )}
                  <a className="btn small ghost" href={`/api/files/${f.id}`} title="下载"><IconDownload /></a>
                  <button className="btn small ghost" onClick={() => remove(f.id)} title="删除"><IconTrash /></button>
                </div>
              </div>
            ))
          )}
        </div>
        )}
        <input ref={ref} type="file" multiple style={{ display: "none" }} onChange={upload} />
      </div>
    </div>
  )
}