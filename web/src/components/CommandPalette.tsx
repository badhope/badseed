import { useEffect, useMemo, useRef, useState } from "react"
import { createPortal } from "react-dom"
import { Search, CornerDownLeft, ArrowUp, ArrowDown, MessageSquare, FileText, NotebookPen, FolderOpen } from "lucide-react"
import { api, type MessageHit } from "../api"
import { useFocusTrap } from "../hooks/useFocusTrap"
import { KEY_ACTIONS, comboFromEvent, comboLabel, findKeyConflicts, loadKeymap, resetKeymap, saveKeymap, type Keymap } from "../keymap"

export type PaletteAction = {
  id: string
  label: string
  hint?: string
  keywords?: string
  group?: string
  run: () => void
}

type PaletteSession = { id: string; title: string; kind?: string; updated_at?: number }
type NoteHit = { id: number; title: string; updated_at: number }
type FileHit = { id: string; name: string }

type PaletteItem = {
  key: string
  group: string
  label: string
  sub?: string
  icon: React.ReactNode
  run: () => void
}

type Props = {
  open: boolean
  onClose: () => void
  actions: PaletteAction[]
  recent: PaletteSession[]
  onOpenSession: (s: PaletteSession) => void
  onOpenNote: (id: number) => void
  onOpenFile: (id: string) => void
}

/** 全局命令面板（Ctrl/⌘+K）：搜对话、资料、笔记，也能直接执行全站操作。 */
export function CommandPalette({ open, onClose, actions, recent, onOpenSession, onOpenNote, onOpenFile }: Props) {
  const [query, setQuery] = useState("")
  const [active, setActive] = useState(0)
  const [remote, setRemote] = useState<{ sessions: PaletteSession[]; notes: NoteHit[]; files: FileHit[]; messages: MessageHit[]; loading: boolean }>({
    sessions: [], notes: [], files: [], messages: [], loading: false,
  })
  const dialogRef = useRef<HTMLDivElement | null>(null)
  const inputRef = useRef<HTMLInputElement | null>(null)
  const [history, setHistory] = useState<string[]>(() => {
    try {
      const raw = JSON.parse(localStorage.getItem("bs_cmd_history") || "[]")
      return Array.isArray(raw) ? raw.filter((x) => typeof x === "string").slice(0, 8) : []
    } catch { return [] }
  })
  const [showHelp, setShowHelp] = useState(false)
  const [keymap, setKeymap] = useState<Keymap>(() => loadKeymap())
  const [kmMsg, setKmMsg] = useState("")

  useFocusTrap(open, dialogRef, { initialSelector: "input", onEscape: onClose })

  useEffect(() => {
    if (!open) return
    setKeymap(loadKeymap()); setKmMsg("")
    setQuery("")
    setActive(0)
    setShowHelp(false)
    setRemote({ sessions: [], notes: [], files: [], messages: [], loading: false })
    const t = window.setTimeout(() => inputRef.current?.focus(), 0)
    return () => window.clearTimeout(t)
  }, [open])

  const q = query.trim()
  useEffect(() => {
    setActive(0)
    if (!open || !q) {
      setRemote({ sessions: [], notes: [], files: [], messages: [], loading: false })
      return
    }
    const ctrl = new AbortController()
    setRemote((r) => ({ ...r, loading: true }))
    const t = window.setTimeout(async () => {
      try {
        const [sd, nd, fd, md] = await Promise.all([
          api<{ sessions: PaletteSession[] }>(`/api/sessions?q=${encodeURIComponent(q)}&archived=0`, { signal: ctrl.signal }).catch(() => ({ sessions: [] })),
          api<{ notes: NoteHit[] }>("/api/notes", { signal: ctrl.signal }).catch(() => ({ notes: [] })),
          api<{ files: FileHit[] }>("/api/files", { signal: ctrl.signal }).catch(() => ({ files: [] })),
          api<{ messages?: MessageHit[] }>(`/api/search/global?q=${encodeURIComponent(q)}`, { signal: ctrl.signal }).catch(() => ({ messages: [] })),
        ])
        if (ctrl.signal.aborted) return
        const lq = q.toLowerCase()
        const notes = (nd.notes || []).filter((n) => (n.title || "").toLowerCase().includes(lq)).slice(0, 4)
        const files = (fd.files || []).filter((f) => (f.name || "").toLowerCase().includes(lq)).slice(0, 4)
        setRemote({ sessions: (sd.sessions || []).slice(0, 5), notes, files, messages: (md.messages || []).slice(0, 4), loading: false })
      } catch {
        if (!ctrl.signal.aborted) setRemote({ sessions: [], notes: [], files: [], messages: [], loading: false })
      }
    }, 180)
    return () => { clearTimeout(t); ctrl.abort() }
  }, [q, open])

  const items = useMemo<PaletteItem[]>(() => {
    const lq = q.toLowerCase()
    const list: PaletteItem[] = []
    const matchedActions = actions.filter((a) => !lq || `${a.label} ${a.hint || ""} ${a.keywords || ""}`.toLowerCase().includes(lq))
    for (const a of matchedActions.slice(0, 10)) {
      list.push({ key: "action:" + a.id, group: a.group || "操作", label: a.label, sub: a.hint, icon: <span className="cmd-ico" aria-hidden="true">⌘</span>, run: a.run })
    }
    if (q) {
      for (const s of remote.sessions) {
        list.push({
          key: "session:" + s.id, group: (s.kind || "chat") === "agent" ? "工作区任务" : "对话",
          label: s.title || "未命名对话", sub: (s.kind || "chat") === "agent" ? "工作区任务" : "对话",
          icon: <MessageSquare size={15} />, run: () => onOpenSession(s),
        })
      }
      for (const n of remote.notes) {
        list.push({ key: "note:" + n.id, group: "笔记", label: n.title || "未命名笔记", sub: "打开笔记", icon: <NotebookPen size={15} />, run: () => onOpenNote(n.id) })
      }
      for (const m of remote.messages) {
        list.push({
          key: "message:" + m.message_id, group: "对话内容",
          label: m.snippet || m.session_title || "对话记录", sub: m.session_title || (m.role === "user" ? "我发送的内容" : "回答内容"),
          icon: <MessageSquare size={15} />, run: () => onOpenSession({ id: m.session_id, title: m.session_title }),
        })
      }
      for (const f of remote.files) {
        list.push({ key: "file:" + f.id, group: "资料", label: f.name, sub: "打开资料原文", icon: <FileText size={15} />, run: () => onOpenFile(f.id) })
      }
    } else {
      const recentChats = recent.filter((s) => (s.kind || "chat") !== "agent").slice(0, 5)
      for (const s of recentChats) {
        list.push({ key: "recent:" + s.id, group: "最近对话", label: s.title || "未命名对话", sub: "打开对话", icon: <MessageSquare size={15} />, run: () => onOpenSession(s) })
      }
      const recentTasks = recent.filter((s) => (s.kind || "chat") === "agent").slice(0, 4)
      for (const s of recentTasks) {
        list.push({ key: "task:" + s.id, group: "最近工作区任务", label: s.title || "未命名任务", sub: "打开任务", icon: <FolderOpen size={15} />, run: () => onOpenSession(s) })
      }
    }
    return list
  }, [actions, q, recent, remote, onOpenSession, onOpenNote, onOpenFile])

  useEffect(() => {
    setActive((i) => Math.min(i, Math.max(0, items.length - 1)))
  }, [items.length])

  if (!open || typeof document === "undefined") return null

  function rememberQuery() {
    const v = q.trim()
    if (!v) return
    const next = [v, ...history.filter((x) => x !== v)].slice(0, 8)
    setHistory(next)
    try { localStorage.setItem("bs_cmd_history", JSON.stringify(next)) } catch { /* 忽略 */ }
  }

  function captureShortcut(id: string, e: React.KeyboardEvent<HTMLInputElement>) {
    if (e.key === "Escape") { e.currentTarget.blur(); return }
    if (e.key === "Backspace" || e.key === "Delete") {
      e.preventDefault(); setKeymap((m) => ({ ...m, [id]: "" })); setKmMsg(""); return
    }
    const combo = comboFromEvent(e)
    if (!combo) return
    e.preventDefault()
    setKeymap((m) => ({ ...m, [id]: combo }))
    setKmMsg("")
  }
  function saveShortcuts() {
    const c = findKeyConflicts(keymap)
    if (Object.keys(c).length > 0) { setKmMsg("存在冲突的键位，请先修改高亮项"); return }
    if (KEY_ACTIONS.some((a) => !keymap[a.id])) { setKmMsg("每个操作都需要设置一个快捷键"); return }
    saveKeymap(keymap); setKmMsg("已保存自定义键位")
  }
  function resetShortcuts() {
    setKeymap(resetKeymap()); setKmMsg("已恢复默认键位")
  }

  function clearHistory() {
    setHistory([])
    try { localStorage.removeItem("bs_cmd_history") } catch { /* 忽略 */ }
  }

  function choose(it: PaletteItem | undefined) {
    if (!it) return
    rememberQuery()
    onClose()
    // 等面板关闭与焦点归还后再执行导航/动作，避免抢焦点或卸载冲突
    window.setTimeout(() => it!.run(), 0)
  }

  function onInputKey(e: React.KeyboardEvent<HTMLInputElement>) {
    if (e.nativeEvent.isComposing) return
    if (e.key === "Escape") { e.preventDefault(); onClose(); return }
    if (e.key === "ArrowDown") { e.preventDefault(); setActive((i) => items.length ? (i + 1) % items.length : 0); return }
    if (e.key === "ArrowUp") { e.preventDefault(); setActive((i) => items.length ? (i - 1 + items.length) % items.length : 0); return }
    if (e.key === "Enter") { e.preventDefault(); choose(items[active]) }
  }

  let lastGroup = ""
  const keyConflicts = findKeyConflicts(keymap)

  return createPortal(
    <div className="cmd-overlay" role="presentation" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose() }}>
      <div className="cmd-dialog" role="dialog" aria-modal="true" aria-label="全局命令面板" ref={dialogRef}>
        <div className="cmd-input-row">
          <Search size={17} aria-hidden="true" />
          <input
            ref={inputRef}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={onInputKey}
            placeholder="搜索对话、对话内容、资料、笔记，或直接执行操作…"
            aria-label="搜索或执行命令"
            aria-controls="cmd-palette-list"
            aria-activedescendant={items[active] ? "cmd-item-" + active : undefined}
            autoComplete="off"
          />
          <button type="button" className="cmd-close" onClick={() => setShowHelp((v) => !v)} aria-label="查看快捷键" title="查看快捷键">{showHelp ? "返回" : "快捷键"}</button>
          <button type="button" className="cmd-close" onClick={onClose} aria-label="关闭命令面板">Esc</button>
        </div>
        {!showHelp && !q && history.length > 0 && (
          <div className="cmd-history" aria-label="最近搜索">
            <span className="cmd-history-title">最近搜索</span>
            <div className="cmd-history-list">
              {history.map((h) => (
                <button key={h} type="button" className="cmd-history-chip" onClick={() => setQuery(h)} title={`搜索：${h}`}>{h}</button>
              ))}
              <button type="button" className="cmd-history-clear" onClick={clearHistory}>清除</button>
            </div>
          </div>
        )}
        {showHelp ? (
          <div className="cmd-shortcuts" aria-label="键盘快捷键">
            <div className="cmd-shortcuts-title">键盘快捷键</div>
            {[
              ["Ctrl / ⌘ + K", "打开搜索与命令面板"],
              ["Ctrl / ⌘ + Shift + O", "新建对话"],
              ["/", "聚焦输入框 / 打开快捷指令"],
              ["@", "引用工作区文件（工作区任务支持）"],
              ["$", "调用工作区技能"],
              ["Enter", "发送消息；面板中打开选中项"],
              ["Shift + Enter", "输入框内换行"],
              ["↑ / ↓", "在搜索或提及面板中选择"],
              ["Esc", "关闭面板 / 停止生成 / 取消引用"],
            ].map(([k, d]) => (
              <div className="cmd-shortcut-row" key={k}><kbd>{k}</kbd><span>{d}</span></div>
            ))}
            <div className="cmd-keymap-editor">
              <div className="cmd-shortcuts-title">自定义键位</div>
              <p className="small muted cmd-keymap-tip">点击输入框后直接按下新组合键；Backspace 清空，Esc 取消。Ctrl 与 ⌘ 统一记为 Ctrl / ⌘，保存前会检测冲突。</p>
              {KEY_ACTIONS.map((a) => (
                <label className={`cmd-keymap-row${keyConflicts[a.id] ? " conflict" : ""}`} key={a.id}>
                  <span className="cmd-keymap-label"><b>{a.label}</b><small>{a.hint}</small></span>
                  <input
                    className="input cmd-keymap-input"
                    readOnly
                    value={keymap[a.id] ? comboLabel(keymap[a.id]) : "未设置"}
                    onKeyDown={(e) => captureShortcut(a.id, e)}
                    aria-label={`${a.label} 快捷键，按下新的组合键`}
                  />
                  {keyConflicts[a.id] && <em className="cmd-keymap-conflict">{keyConflicts[a.id]}</em>}
                </label>
              ))}
              <div className="row cmd-keymap-actions">
                <button type="button" className="btn primary small" onClick={saveShortcuts}>保存键位</button>
                <button type="button" className="btn small" onClick={resetShortcuts}>恢复默认</button>
                {kmMsg && <span className={`small ${kmMsg.includes("冲突") || kmMsg.includes("需要") ? "cmd-keymap-err" : "muted"}`}>{kmMsg}</span>}
              </div>
            </div>
            <button type="button" className="btn small" onClick={() => setShowHelp(false)}>返回搜索</button>
          </div>
        ) : (
        <>
        <div className="cmd-list" id="cmd-palette-list" role="listbox" aria-label="命令与搜索结果">
          {items.length === 0 && (
            <div className="cmd-empty">
              <b>{remote.loading ? "正在找…" : `没有找到「${q}」`}</b>
              <span>换个更短的关键词，或直接尝试「设置 / 改试卷 / 上传资料」。</span>
            </div>
          )}
          {items.map((it, idx) => {
            const header = it.group !== lastGroup ? it.group : ""
            lastGroup = it.group
            return (
              <div key={it.key}>
                {header && <div className="cmd-group">{header}</div>}
                <button
                  type="button"
                  id={"cmd-item-" + idx}
                  role="option"
                  aria-selected={idx === active}
                  className={`cmd-item ${idx === active ? "on" : ""}`}
                  onMouseMove={() => setActive(idx)}
                  onClick={() => choose(it)}
                  onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); choose(it) } }}
                >
                  <span className="cmd-item-ico" aria-hidden="true">{it.icon}</span>
                  <span className="cmd-item-body">
                    <b>{it.label}</b>
                    {it.sub && <small>{it.sub}</small>}
                  </span>
                  {idx === active && <CornerDownLeft size={14} className="cmd-enter" aria-hidden="true" />}
                </button>
              </div>
            )
          })}
          {q && remote.loading && <div className="cmd-loading small muted">正在搜索对话、笔记和资料…</div>}
        </div>
        </>
        )}
        <div className="cmd-foot" aria-hidden="true">
          <span><ArrowUp size={12} /><ArrowDown size={12} /> 选择</span>
          <span><CornerDownLeft size={12} /> 打开</span>
          <span>Esc 关闭</span>
          <span className="cmd-foot-tip">支持搜索对话 / 对话内容 / 笔记 / 资料</span>
        </div>
      </div>
    </div>,
    document.body,
  )
}