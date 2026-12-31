import { useEffect, useMemo, useRef, useState } from "react"
import { ArrowLeft, BookOpen, FileText, Moon, MoreHorizontal, Phone, Sparkles, Sun, Wrench } from "lucide-react"
import { copyText, downloadText } from "../utils"
import {
  api,
  apiBlob,
  chatStream,
  type AutoModelInfo,
  type Me,
  type Model,
  type Session,
  type MessageHit,
  type Source,
  type StoredMessage,
} from "../api"
import { createSmoothStream, type SmoothStream } from "../smoothStream"
import { Markdown } from "../components/Markdown"
import { WorkPanel } from "../components/WorkPanel"
import { ContextBar, type ContextStat, type ContextAction } from "../components/ContextBar"
import { ImageAnnotator } from "../components/ImageAnnotator"
import { IconClose, IconColumns, IconCopy, IconDownload, IconFolder, IconGlobe, IconMic, IconPaperclip, IconPlus, IconPencil, IconPin, IconRefresh, IconRobot, IconSearch, IconSend, IconShare, IconTerminal, IconThumbDown, IconThumbUp, IconTrash, IconVolume, IconWand } from "../components/Icons"
import { BrandMark } from "../components/Brand"

import { uiConfirm, uiPrompt } from "../components/DialogHost"
import { useLeaveGuard } from "../hooks/useLeaveGuard"
import { RealtimeVoiceSession, type RealtimeTurn } from "../realtimeVoice"
import { deleteCachedConversation, getCachedConversation, getCachedSessions, isOfflineFailure, readOutbox, saveCachedConversation, saveCachedSessions, writeOutbox, type OutboxItem } from "../offlineCache"
import { loadKeymap, matchCombo } from "../keymap"

type Msg = {
  id: string
  dbId?: number
  role: "user" | "assistant"
  content: string
  model?: string
  modelName?: string
  intent?: {
    primary: string; label: string; confidence: number; source: string; signals?: string[]
    auto_web?: boolean; auto_files?: boolean; ambiguous?: boolean; clarify?: string; deep?: boolean
    normalized?: string; was_incomplete?: boolean; completion_notes?: string[]; clarity?: string; is_followup?: boolean
    subtasks?: { goal: string; type: string; needs?: string[] }[]
  }
  context?: { compacted: boolean; dropped: number; kept: number; summary_chars?: number }
  sources?: Source[]
  webStatus?: { state: "searching" | "done"; ok: boolean; count?: number; message?: string }
  kb?: { file_id?: string; note_id?: number; memory_id?: number; source_type?: string; source_id?: string; name: string; snippet: string; offset?: number }[]
  reasoning?: string
  thoughtMs?: number
  streaming?: boolean
  stopped?: boolean
  error?: string
  imagePending?: boolean
  vote?: 1 | -1
  versions?: number
  versionIndex?: number
  versionTotal?: number
  busyRegen?: boolean
  attachments?: { id: string; name: string; kind: string; src?: string }[]
}

const uid = () => Math.random().toString(36).slice(2)

const BUILTIN_CMD = /^\/(web|search|搜|搜索|联网|kb|资料|查资料|文件|code|编程|代码|think|深想|深度|write|写作|translate|翻译|image|img|画图|绘图|生成图片)(?:\s+([\s\S]*))?$/i

function expandCommandVars(text: string): string {
  const d = new Date()
  const pad = (n: number) => String(n).padStart(2, "0")
  const date = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
  const time = `${pad(d.getHours())}:${pad(d.getMinutes())}`
  const weekday = ["星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"][d.getDay()]
  return text.replace(/\{\{\s*date\s*\}\}/g, date).replace(/\{\{\s*time\s*\}\}/g, time).replace(/\{\{\s*weekday\s*\}\}/g, weekday)
}

// splitBuiltinCommand 把行首快捷指令拆成「干净文本 + 强制意图」，输入框不再把 /web 原样发给模型。
function splitBuiltinCommand(raw: string): null | { text: string; web?: boolean; kb?: boolean; force?: string; usage: string } {
  const m = raw.trim().match(BUILTIN_CMD)
  if (!m) return null
  const k = m[1].toLowerCase()
  const rest = (m[2] || "").trim()
  if (["web", "search", "搜", "搜索", "联网"].includes(k)) return { text: rest, web: true, usage: "在 /web 后面写上要搜索的问题，例如：/web 今天深圳天气" }
  if (["kb", "资料", "查资料", "文件"].includes(k)) return { text: rest, kb: true, usage: "在 /kb 后面写上要在资料库里查的问题，例如：/kb 我的简历里写了什么" }
  if (["code", "编程", "代码"].includes(k)) return { text: rest, force: "code", usage: "在 /code 后面写上编程任务，例如：/code 写一个读取 CSV 的 Python 脚本" }
  if (["think", "深想", "深度"].includes(k)) return { text: rest, force: "think", usage: "在 /think 后面写上要深入分析的问题" }
  if (["write", "写作"].includes(k)) return { text: rest, force: "write", usage: "在 /write 后面写上要写的内容" }
  if (["translate", "翻译"].includes(k)) return { text: rest, force: "translate", usage: "在 /translate 后面写上要翻译的内容" }
  if (["image", "img", "画图", "绘图", "生成图片"].includes(k)) return { text: rest, force: "image", usage: "在 /image 后面描述想画的画面，例如：/image 雨夜霓虹灯下的城市街道，电影感" }
  return null
}

// 大图在发给视觉模型前先压到长边 1500px 的 JPEG（保持文字清晰）：实测超过 ~300KB 的图
// 在部分中转网关会被直接断开（503），压到 ~150KB 后整卷试卷 20 秒左右就能读完。
async function fileToChatDataURL(f: File): Promise<string> {
  const raw = await new Promise<string>((resolve, reject) => {
    const rd = new FileReader()
    rd.onload = () => resolve(String(rd.result || ""))
    rd.onerror = () => reject(new Error("读取图片失败"))
    rd.readAsDataURL(f)
  })
  if (f.size <= 300 * 1024) return raw
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const i = new Image()
      i.onload = () => resolve(i)
      i.onerror = () => reject(new Error("image load failed"))
      i.src = raw
    })
    if (!img.naturalWidth || !img.naturalHeight) return raw
    const draw = (scale: number) => {
      const k = Math.min(1, scale / Math.max(img.naturalWidth, img.naturalHeight))
      const c = document.createElement("canvas")
      c.width = Math.max(1, Math.round(img.naturalWidth * k)); c.height = Math.max(1, Math.round(img.naturalHeight * k))
      const ctx = c.getContext("2d")
      if (!ctx) return null
      ctx.fillStyle = "#fff"; ctx.fillRect(0, 0, c.width, c.height)
      ctx.drawImage(img, 0, 0, c.width, c.height)
      return c
    }
    const toBlob = (c: HTMLCanvasElement, q: number) => new Promise<Blob | null>((resolve) => c.toBlob(resolve, "image/jpeg", q))
    let scale = 1500
    let blob: Blob | null = null
    for (let attempt = 0; attempt < 3; attempt++) {
      const c = draw(scale)
      if (!c) break
      for (const q of [0.82, 0.72, 0.62, 0.52]) {
        blob = await toBlob(c, q)
        if (blob && blob.size <= 230 * 1024) break
      }
      if (blob && blob.size <= 230 * 1024) break
      scale = Math.round(scale * 0.8)
    }
    if (!blob || blob.size >= raw.length) return raw
    return await new Promise<string>((resolve, reject) => {
      const fr = new FileReader()
      fr.onload = () => resolve(String(fr.result || ""))
      fr.onerror = () => reject(new Error("读取图片失败"))
      fr.readAsDataURL(blob)
    })
  } catch { return raw }
}

async function fileUrlToDataURL(url: string): Promise<string> {
  const r = await fetch(url)
  if (!r.ok) throw new Error("读取图片失败")
  const blob = await r.blob()
  return await new Promise<string>((resolve, reject) => {
    const fr = new FileReader()
    fr.onload = () => resolve(String(fr.result || ""))
    fr.onerror = () => reject(new Error("读取图片失败"))
    fr.readAsDataURL(blob)
  })
}

function hideAttachmentPlaceholder(m: Msg) {
  if (!m.attachments?.length) return false
  return m.content === "（图片）" || (m.content.startsWith("📎 ") && !m.content.includes("\n"))
}

function relTime(ts: number) {
  const d = new Date(ts * 1000)
  const now = new Date()
  const same = d.toDateString() === now.toDateString()
  if (same) return d.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false })
  return `${d.getMonth() + 1}月${d.getDate()}日`
}

const SUGGESTION_SETS = [
  [
    "把这段话改得更自然一点",
    "把一份长文档总结成 5 个要点",
    "写一封得体的请假邮件",
    "用通俗的话解释一个概念",
  ],
  [
    "帮我列一份本周计划",
    "读段代码，说说它在做什么",
    "给这个想法挑挑毛病",
    "把会议记录整理成待办清单",
  ],
  [
    "写一段简洁的朋友圈文案",
    "把这段中文翻成自然的英文",
    "帮我把复杂的事说明白",
    "给一个产品起 5 个名字",
  ],
]

const POLISH_MODES = [
  { id: "polish", label: "润色表达", desc: "更通顺、自然，保留原意" },
  { id: "shorter", label: "更简洁", desc: "删掉重复和赘述" },
  { id: "formal", label: "更正式", desc: "适合邮件、汇报与对外沟通" },
  { id: "casual", label: "更口语", desc: "像日常聊天，轻松自然" },
  { id: "expand", label: "扩写一点", desc: "把省略的细节补具体" },
]

const RESEARCH_TEMPLATE = `请帮我做一份资料调研备忘。
主题：（把这里换成你要调研的具体问题）
要求：
1. 先把问题拆成 3–5 个可检索的子问题；
2. 联网检索多个来源，交叉核验关键事实与数字，并标注来源；
3. 区分已证实的事实、存在分歧的观点和仍待验证的推测；
4. 给出结论摘要、关键证据清单和下一步建议。`

const CHECKUP_TEMPLATE = "给当前工作区做一次项目体检：识别技术栈、入口与关键配置，运行只读诊断和现有测试/构建，按 P0/P1/P2 列出风险与修复建议，生成 checkup-report.md，不修改业务代码"

// 把回答末尾的 "::options A | B | C" 拆出来，渲染成可点的反问按钮
function splitOptions(text: string): { body: string; options: string[] } {
  const m = text.match(/(?:^|\n)::options[ \t]+([^\n]+)/)
  if (!m) return { body: text, options: [] }
  const options = m[1].split("|").map((x) => x.trim()).filter(Boolean).slice(0, 4)
  if (!options.length) return { body: text, options: [] }
  const body = text.replace(m[0], "").replace(/\n{3,}/g, "\n\n").trimEnd()
  return { body, options }
}

function zcodeGreeting(hour: number): string {
  if (hour >= 5 && hour < 9) return "早上好呀，新的一天开始啦"
  if (hour >= 9 && hour < 12) return "上午好呀，有什么想让我帮忙的吗"
  if (hour >= 12 && hour < 14) return "中午好呀，要不要先休息一下"
  if (hour >= 14 && hour < 18) return "下午好呀，接下来交给我吧"
  if (hour >= 18 && hour < 23) return "晚上好呀，今天辛苦啦"
  return "夜深啦，别忘了照顾好自己哦"
}

export function Chat({ me, models, autoInfo, hidden, onUsage, drawerSignal, assistant, assistants = [], onSelectAssistant, onOpenSettings, onOpenCompare, onOpenWorkspaceTemplate, onOpenAgentTask, onOpenMobileHome, projectName }: {
  me: Me
  models: Model[]
  autoInfo?: AutoModelInfo | null
  hidden: boolean
  onUsage: () => void
  drawerSignal: number
  assistant?: { id: string; name: string; emoji: string } | null
  assistants?: { id: string; name: string; emoji: string; description?: string; category?: string; official?: boolean }[]
  recentSessions?: { id: string; title: string }[]
  onSelectAssistant?: (a: { id: string; name: string; emoji: string } | null) => void
  onOpenWorkspaceTemplate?: (prompt: string) => void
  onOpenSettings?: () => void
  onOpenAgentTask?: (sessionId: string) => void
  onOpenCompare?: () => void
  onOpenMobileHome?: () => void
  projectName?: string
}) {
  const [sessionId, setSessionId] = useState<string | null>(null)
  const [title, setTitle] = useState("新对话")
  const [messages, setMessages] = useState<Msg[]>([])
  const [input, setInput] = useState("")
  const [model, setModel] = useState<string>("auto")
  const [sending, setSending] = useState(false)
  const sendingRef = useRef(false)
  const [workPanel, setWorkPanel] = useState<{ sessionId: string; prompt: string; open: boolean } | null>(null)
  const [mention, setMention] = useState<{ kind: "@" | "$"; q: string } | null>(null)
  const [mentionIdx, setMentionIdx] = useState(0)
  const [mentionFiles, setMentionFiles] = useState<{ path: string; size: number }[]>([])
  const [mentionSkills, setMentionSkills] = useState<string[]>([])
  const [mentionErr, setMentionErr] = useState("")
  const mentionLoadedRef = useRef(false)
  const mentionLoadingRef = useRef(false)
  // 运行中排队（ZCode/Astra 对齐）：当前回答生成期间可继续输入并排队，完成后自动续发；失败/停止保留队列。
  const [runQueue, setRunQueue] = useState<{ id: string; text: string }[]>([])
  const runQueueRef = useRef<{ id: string; text: string }[]>([])
  useEffect(() => { runQueueRef.current = runQueue }, [runQueue])
  const [workPerm, setWorkPerm] = useState<"auto" | "confirm" | "plan">(() => {
    try { const v = localStorage.getItem("bs_work_perm"); if (v === "confirm" || v === "plan" || v === "auto") return v } catch { /* 忽略 */ }
    return "auto"
  })
  const [workGoal, setWorkGoal] = useState(() => {
    try { return localStorage.getItem("bs_work_goal") === "1" } catch { return false }
  })
  useEffect(() => { try { localStorage.setItem("bs_work_perm", workPerm) } catch { /* 忽略 */ } }, [workPerm])
  useEffect(() => { try { localStorage.setItem("bs_work_goal", workGoal ? "1" : "0") } catch { /* 忽略 */ } }, [workGoal])
  const [offlineReading, setOfflineReading] = useState(false)
  const uidStr = String(me.user.id)
  const [outbox, setOutbox] = useState<OutboxItem[]>([])
  const outboxRef = useRef<OutboxItem[]>([])
  const [onlineTick, setOnlineTick] = useState(0)
  const [outboxPaused, setOutboxPaused] = useState(false)
  useEffect(() => {
    const list = readOutbox(uidStr)
    outboxRef.current = list
    setOutbox(list)
    setOutboxPaused(false)
  }, [uidStr])
  useEffect(() => {
    const onNet = () => {
      if (typeof navigator === "undefined" || navigator.onLine) setOutboxPaused(false)
      setOnlineTick((n) => n + 1)
    }
    const onVisible = () => {
      if (document.visibilityState === "visible" && (typeof navigator === "undefined" || navigator.onLine)) {
        setOutboxPaused(false)
        setOnlineTick((n) => n + 1)
      }
    }
    window.addEventListener("online", onNet)
    window.addEventListener("offline", onNet)
    document.addEventListener("visibilitychange", onVisible)
    return () => { window.removeEventListener("online", onNet); window.removeEventListener("offline", onNet); document.removeEventListener("visibilitychange", onVisible) }
  }, [])
  function updateOutbox(next: OutboxItem[]) {
    const clean = next.filter((x) => x.text.trim()).slice(-20)
    outboxRef.current = clean
    setOutbox(clean)
    writeOutbox(uidStr, clean)
  }
  // 联网后自动恢复离线会话并逐条发出当前对话的待发送消息。
  useEffect(() => {
    if (typeof navigator === "undefined" || !navigator.onLine) return
    if (offlineReading) {
      if (sessionId) void openSession(sessionId)
      else void loadSessions()
      return
    }
    if (sending || sendingRef.current || models.length === 0 || outboxPaused) return
    const queue = outboxRef.current
    const idx = queue.findIndex((q) => !q.sessionId || q.sessionId === sessionId)
    if (idx < 0) return
    const item = queue[idx]
    updateOutbox(queue.filter((_, i) => i !== idx))
    setErr("")
    void send(item.text, { docs: [], images: [] }, { outboxId: item.id, outboxSessionId: item.sessionId, rawText: item.text })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [onlineTick, outbox, offlineReading, sending, models.length, sessionId, model, outboxPaused])
  const prefUserRef = useRef<string>("")
  // 按账号记住上次选择的模型：账号切换时读取各自的偏好，互不串用。
  useEffect(() => {
    const uid = String(me.user.id)
    prefUserRef.current = uid
    let cancelled = false
    api<{ model: string }>("/api/prefs/chat-model").then((d) => {
      if (cancelled || prefUserRef.current !== uid) return
      const saved = (d.model || "auto").trim()
      if (!saved || saved === "auto") { setModel("auto"); return }
      if (saved.startsWith("um-") || models.some((m) => m.id === saved && m.available !== false)) setModel(saved)
    }).catch(() => { /* 读取失败保持自动选择 */ })
    return () => { cancelled = true }
  }, [me.user.id]) // eslint-disable-line react-hooks/exhaustive-deps
  function chooseModel(id: string) {
    setModel(id)
    api("/api/prefs/chat-model", { method: "POST", body: JSON.stringify({ model: id }) }).catch(() => { /* 偏好保存失败不影响本次使用 */ })
  }
  const modelSourceLabel = (m: Model) => m.source?.label || (m.mine ? "我的连接" : "平台通道")
  const modelSourceById = (id?: string) => {
    if (!id) return ""
    const mm = models.find((x) => x.id === id)
    if (mm) return modelSourceLabel(mm)
    return autoInfo?.models.find((x) => x.id === id)?.source?.label || ""
  }
  const [web, setWeb] = useState(false)
  const [workMode, setWorkMode] = useState(false)
  const webTouched = useRef(false)
  const kbTouched = useRef(false)
  const [useKb, setUseKb] = useState(() => {
    try { return localStorage.getItem("bs_use_kb") === "1" } catch { return false }
  })
  const [images, setImages] = useState<string[]>([])
  const [editImageIdx, setEditImageIdx] = useState<number | null>(null)
  const [err, setErr] = useState("")
  const [visibleCount, setVisibleCount] = useState(60)
  const draftLoadedRef = useRef(false)
  const visibleMessages = messages.length > visibleCount ? messages.slice(-visibleCount) : messages
  const hiddenMessageCount = Math.max(0, messages.length - visibleMessages.length)
  const [menu, setMenu] = useState<null | "model" | "slash" | "more" | "assistant" | "polish">(null)
  const [drawer, setDrawer] = useState(false)
  const [sessions, setSessions] = useState<Session[]>([])
  const [q, setQ] = useState("")
  const [sessView, setSessView] = useState<"active" | "archived">("active")
  const [tagFilter, setTagFilter] = useState("")
  const [tagList, setTagList] = useState<string[]>([])
  const [hitItems, setHitItems] = useState<MessageHit[]>([])
  const [globalFiles, setGlobalFiles] = useState<{ id: string; name: string; kind: string; folder?: string; tags?: string }[]>([])
  const [globalFeatures, setGlobalFeatures] = useState<{ name: string; path: string; icon: string }[]>([])
  const [selMode, setSelMode] = useState(false)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [toolConfirms, setToolConfirms] = useState<{ id: number; name: string; summary: string; status: "pending" | "done" | "rejected" }[]>([])
  const [selQuote, setSelQuote] = useState<{ text: string; x: number; y: number } | null>(null)
  const searchRef = useRef<HTMLInputElement | null>(null)
  const [commands, setCommands] = useState<{ id: number; title: string; content: string; example?: string; enabled?: boolean }[]>([])
  const [sharedId, setSharedId] = useState<string | null>(null)
  const [sharedHasPwd, setSharedHasPwd] = useState(false)
  const [sharedExpires, setSharedExpires] = useState(0)
  const [shareOptsOpen, setShareOptsOpen] = useState(false)
  const [shareTtl, setShareTtl] = useState(0)
  const [sharePwd, setSharePwd] = useState("")
  const [voiceInfo, setVoiceInfo] = useState<{ stt: boolean; tts: boolean; realtime?: boolean; realtime_voice?: string }>({ stt: false, tts: false })
  const voiceInfoRef = useRef(voiceInfo)
  const srvRecRef = useRef<MediaRecorder | null>(null)
  const srvStreamRef = useRef<MediaStream | null>(null)
  const srvAudioRef = useRef<HTMLAudioElement | null>(null)
  const srvBusyRef = useRef(false)
  const [toolNote, setToolNote] = useState("")
  const [notice, setNotice] = useState("")
  const noticeTimer = useRef<any>(null)
  function notify(text: string) {
    setNotice(text)
    if (noticeTimer.current) clearTimeout(noticeTimer.current)
    noticeTimer.current = setTimeout(() => setNotice(""), 2600)
  }
  // 如果当前选中的平台模型被标记为暂不可用，自动回到“自动选择”，避免继续撞报错。
  useEffect(() => {
    if (model === "auto") return
    const cur = models.find((m) => m.id === model)
    if (cur && cur.available === false) chooseModel("auto")
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [models, model])

  useEffect(() => { voiceInfoRef.current = voiceInfo }, [voiceInfo])
  useEffect(() => { api<{ stt: boolean; tts: boolean; realtime?: boolean; realtime_voice?: string }>("/api/voice/info").then((d) => setVoiceInfo(d)).catch(() => { /* 忽略 */ }) }, [])
  const [shareMsg, setShareMsg] = useState("")
  const [speakingId, setSpeakingId] = useState<string | null>(null)
  const [copiedId, setCopiedId] = useState<string | null>(null)
  const [atBottom, setAtBottom] = useState(true)
  const [sugIdx, setSugIdx] = useState(0)
  const [polishBusy, setPolishBusy] = useState("")
  const [polishPrev, setPolishPrev] = useState<string | null>(null)
  const [polishNote, setPolishNote] = useState("")
  const composerRef = useRef<HTMLDivElement | null>(null)
  const [docs, setDocs] = useState<{ id: string; name: string; text_len: number }[]>([])
  const [uploading, setUploading] = useState(false)
  const [listening, setListening] = useState(false)
  const [dragOver, setDragOver] = useState(false)
  const recRef = useRef<any>(null)
  const [voiceMode, setVoiceMode] = useState(false)
  const [realtimeMode, setRealtimeMode] = useState(false)
  const [rtTurns, setRtTurns] = useState<RealtimeTurn[]>([])
  const rtTurnsRef = useRef<RealtimeTurn[]>([])
  const rtSessionRef = useRef<RealtimeVoiceSession | null>(null)
  const sessionIdRef = useRef<string | null>(null)
  useEffect(() => { sessionIdRef.current = sessionId }, [sessionId])
  const [voiceState, setVoiceState] = useState<"idle" | "listening" | "thinking" | "speaking">("idle")
  useLeaveGuard(sending, "回答还在生成中，刷新或关闭会中断这次回答。确定离开吗？")
  const voiceModeRef = useRef(false)
  const callRecRef = useRef<any>(null)
  const lastAnswerRef = useRef("")
  const [editId, setEditId] = useState<string | null>(null)
  const [sessMoreId, setSessMoreId] = useState<string | null>(null)
  const [editTitle, setEditTitle] = useState("")
  const [editingMsg, setEditingMsg] = useState<string | null>(null)
  const [editMsgText, setEditMsgText] = useState("")
  const [editBusy, setEditBusy] = useState(false)
  const [chatTheme, setChatTheme] = useState<"light" | "dark">(() => {
    try { return document.documentElement.dataset.theme === "dark" ? "dark" : "light" } catch { return "light" }
  })
  function toggleChatTheme() {
    const next = chatTheme === "dark" ? "light" : "dark"
    try { document.documentElement.dataset.theme = next; localStorage.setItem("bs_theme", next) } catch { /* 忽略 */ }
    setChatTheme(next)
  }

  const taRef = useRef<HTMLTextAreaElement | null>(null)
  const scrollRef = useRef<HTMLDivElement | null>(null)
  const stickRef = useRef(true)
  const fileRef = useRef<HTMLInputElement | null>(null)
  const abortRef = useRef<AbortController | null>(null)
  // 每次发送递增；新建对话/新请求后旧的流收尾时不能再改 sending 或清掉新请求的 abortRef
  const reqSeq = useRef(0)
  const openSeqRef = useRef(0)
  const openCtrlRef = useRef<AbortController | null>(null)
  // 流式输出双指针缓冲（与多模型对比共用同一套实现，见 smoothStream.ts）
  const streamRef = useRef<SmoothStream | null>(null)

  const modelName = (id?: string) => {
    if (!id || id === "auto") return "自动选择"
    return models.find((m) => m.id === id)?.name || id
  }
  const shortModelName = (id?: string) => {
    const n = modelName(id)
    if (!id || id === "auto" || n.length <= 14) return n
    const parts = n.split("-").filter(Boolean)
    return parts.length >= 3 ? parts.slice(-2).join("-") : n
  }

  useEffect(() => {
    if (hidden) return
    try {
      const draft = localStorage.getItem("bs_note_draft")
      if (draft) { localStorage.removeItem("bs_note_draft"); setInput(draft); setTimeout(() => { taRef.current?.focus(); autosize() }, 50) }
      const seed = localStorage.getItem("bs_chat_seed")
      if (seed) { localStorage.removeItem("bs_chat_seed"); setInput(seed); setTimeout(() => { taRef.current?.focus(); autosize() }, 50) }
      const seedFiles = localStorage.getItem("bs_chat_files")
      if (seedFiles) {
        localStorage.removeItem("bs_chat_files")
        try {
          const arr = JSON.parse(seedFiles)
          if (Array.isArray(arr)) {
            setDocs(arr.filter((f: any) => f && f.id && f.name).slice(0, 3).map((f: any) => ({ id: String(f.id), name: String(f.name), text_len: Number(f.text_len) || 0 })))
          }
        } catch { /* 忽略损坏的引用列表 */ }
      }
      if (!draft && !seed) {
        const saved = localStorage.getItem("bs_chat_draft")
        if (saved) { setInput(saved); setTimeout(() => { taRef.current?.focus(); autosize() }, 50) }
      }
    } catch { /* 忽略 */ }
    draftLoadedRef.current = true
    taRef.current?.focus()
  }, [hidden])

  // 输入框草稿：断网、误刷新或切页回来时不丢已经写好的内容（只在输入框有字时保存）。
  useEffect(() => {
    if (hidden || !draftLoadedRef.current) return
    const t = setTimeout(() => {
      try {
        if (input.trim()) localStorage.setItem("bs_chat_draft", input)
        else localStorage.removeItem("bs_chat_draft")
      } catch { /* 忽略 */ }
    }, 280)
    return () => clearTimeout(t)
  }, [input, hidden])

  // 每次对话内容稳定后刷新本机离线缓存（只保留正文/模型/引用等精简字段，不缓存图片 base64）。
  useEffect(() => {
    if (!sessionId || offlineReading) return
    const t = setTimeout(() => {
      const compact = messages
        .filter((m) => !m.streaming && (m.dbId || m.content))
        .map((m, i) => ({
          id: m.dbId || i + 1,
          session_id: sessionId,
          role: m.role,
          content: m.content,
          model: m.model,
          created_at: Math.floor(Date.now() / 1000),
          versions: m.versions,
          version_index: m.versionIndex,
          version_total: m.versionTotal,
          vote: m.vote,
          attachments: m.attachments?.map((a) => ({ id: a.id, name: a.name, kind: a.kind })),
          sources: m.sources,
        }))
      if (compact.length) void saveCachedConversation(uidStr, { id: sessionId, title }, compact)
    }, 900)
    return () => clearTimeout(t)
  }, [sessionId, title, messages, offlineReading, uidStr])

  useEffect(() => {
    if (drawerSignal > 0 && !hidden) void openDrawer()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [drawerSignal])

  useEffect(() => {
    api<{ commands: { id: number; title: string; content: string; example?: string; enabled?: boolean }[] }>("/api/commands")
      .then((d) => setCommands(d.commands || []))
      .catch(() => {})
  }, [])

  useEffect(() => {
    const el = scrollRef.current
    if (!el || !stickRef.current) return
    el.scrollTop = el.scrollHeight
  }, [messages])

  function onChatScroll() {
    const el = scrollRef.current
    if (!el) return
    const near = el.scrollHeight - el.scrollTop - el.clientHeight < 90
    stickRef.current = near
    setAtBottom(near)
  }

  function scrollToBottom() {
    const el = scrollRef.current
    if (!el) return
    stickRef.current = true
    setAtBottom(true)
    el.scrollTo({ top: el.scrollHeight, behavior: "smooth" })
  }

  useEffect(() => {
    const reqSeqRef = reqSeq
    const openSeqRefLocal = openSeqRef
    return () => {
      reqSeqRef.current++
      openSeqRefLocal.current++
      openCtrlRef.current?.abort()
      abortRef.current?.abort()
      streamRef.current?.dispose()
      streamRef.current = null
      voiceModeRef.current = false
      srvBusyRef.current = false
      try { rtSessionRef.current?.stop() } catch { /* 忽略 */ }
      rtSessionRef.current = null
      try { callRecRef.current?.abort?.() } catch { /* 忽略 */ }
      if ("speechSynthesis" in window) window.speechSynthesis.cancel()
    }
  }, [])

  useEffect(() => {
    if (!menu) return
    const close = (e: MouseEvent) => {
      if (composerRef.current && !composerRef.current.contains(e.target as Node)) setMenu(null)
    }
    document.addEventListener("mousedown", close)
    return () => document.removeEventListener("mousedown", close)
  }, [menu])

  // 自定义菜单键盘导航：上下键循环、Home/End、Esc 关闭并把焦点还给触发按钮；快捷指令菜单保持输入框聚焦。
  useEffect(() => {
    if (!menu || menu === "slash" || hidden) return
    const root = composerRef.current?.querySelector<HTMLElement>(".menu")
    if (!root) return
    const trigger = composerRef.current?.querySelector<HTMLElement>('button[aria-expanded="true"]')
    const prev = trigger || (document.activeElement instanceof HTMLElement ? document.activeElement : null)
    const items = () => Array.from(root.querySelectorAll<HTMLButtonElement>("button.menu-item:not([disabled])"))
    const focusAt = (i: number) => {
      const list = items()
      if (list.length) list[(i + list.length) % list.length].focus({ preventScroll: true })
    }
    const onKey = (e: KeyboardEvent) => {
      if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) return
      const list = items()
      if (!list.length) return
      const idx = list.indexOf(document.activeElement as HTMLButtonElement)
      if (e.key === "ArrowDown") { e.preventDefault(); focusAt(idx + 1) }
      else if (e.key === "ArrowUp") { e.preventDefault(); focusAt(idx - 1) }
      else if (e.key === "Home") { e.preventDefault(); focusAt(0) }
      else if (e.key === "End") { e.preventDefault(); focusAt(list.length - 1) }
    }
    document.addEventListener("keydown", onKey)
    const timer = window.setTimeout(() => focusAt(0), 0)
    return () => {
      window.clearTimeout(timer)
      document.removeEventListener("keydown", onKey)
      const active = document.activeElement
      if (prev && document.contains(prev) && (!active || active === document.body || root.contains(active))) prev.focus({ preventScroll: true })
    }
  }, [menu, hidden])

  // 快捷键：Esc 关闭弹层/停止生成、/ 聚焦输入框（Ctrl/⌘+K 由全局命令面板处理）
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const km = loadKeymap()
      if (matchCombo(e, km["new-chat"])) {
        e.preventDefault()
        if (hidden) return
        setMenu(null)
        newChat()
        return
      }
      if (e.key === "Escape") {
        if (document.querySelector(".dlg-content")) return
        if (menu) { setMenu(null); return }
        if (drawer) { e.preventDefault(); closeDrawer(); return }
        if (sending) { e.preventDefault(); abortRef.current?.abort(); return }
        return
      }
      if (matchCombo(e, km["focus-composer"]) && !hidden && !drawer && !menu) {
        const t = e.target as HTMLElement | null
        const tag = t?.tagName
        if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || t?.isContentEditable) return
        e.preventDefault()
        taRef.current?.focus()
        setTimeout(autosize, 0)
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hidden, sessView, tagFilter, menu, drawer, sending])

  async function loadSessions(keyword = q, view = sessView, tag = tagFilter) {
    try {
      const qs = new URLSearchParams()
      if (keyword.trim()) qs.set("q", keyword.trim())
      qs.set("archived", view === "archived" ? "1" : "0")
      if (tag.trim()) qs.set("tag", tag.trim())
      const d = await api<{ sessions: Session[] }>("/api/sessions?" + qs.toString())
      // 工作区智能体任务线程只在工作区展示；普通对话的历史抽屉与侧栏不混入，避免点开是一段空对话。
      const list = (d.sessions || []).filter((s) => (s.kind || "chat") !== "agent")
      setSessions(list)
      setOfflineReading(false)
      if (!tag.trim() && view === "active") {
        const ts = new Set<string>()
        list.forEach((s) => (s.tags || "").split(",").map((x) => x.trim()).filter(Boolean).forEach((x) => ts.add(x)))
        setTagList(Array.from(ts).slice(0, 12))
        if (!keyword.trim()) void saveCachedSessions(uidStr, list)
      }
    } catch (e: any) {
      // 断网/连不上服务器时回退本机缓存的最近对话，仍可打开只读查看。
      if (!keyword.trim() && view === "active" && isOfflineFailure(e)) {
        const cached = (await getCachedSessions(uidStr)).filter((s) => (s.kind || "chat") !== "agent")
        if (cached.length) {
          setSessions(cached)
          setOfflineReading(true)
          return
        }
      }
      /* 其他错误保持原列表，不打断当前对话 */
    }
  }

  function closeDrawer() {
    setSessMoreId(null)
    if (window.history.state?.bsDrawer) {
      try { window.history.back(); return } catch { /* 忽略 */ }
    }
    setDrawer(false)
  }

  // 打开历史抽屉时写入一条同地址历史记录：移动端按系统返回键先收起抽屉，而不是直接离开页面
  useEffect(() => {
    if (!drawer) return
    if (!window.history.state?.bsDrawer) {
      try { window.history.pushState({ ...(window.history.state || {}), bsDrawer: true }, "") } catch { /* 忽略 */ }
    }
    const prevOverflow = document.body.style.overflow
    document.body.style.overflow = "hidden"
    const onPop = () => { setDrawer(false); setSessMoreId(null) }
    window.addEventListener("popstate", onPop)
    return () => {
      window.removeEventListener("popstate", onPop)
      document.body.style.overflow = prevOverflow
      if (window.history.state?.bsDrawer) {
        try { window.history.replaceState({ ...window.history.state, bsDrawer: false }, "") } catch { /* 忽略 */ }
      }
    }
  }, [drawer])

  async function openDrawer() {
    if (!drawer) setDrawer(true)
    await loadSessions("", sessView, tagFilter)
    setTimeout(() => searchRef.current?.focus(), 0)
  }

  useEffect(() => {
    if (!drawer || q.trim().length < 1) { setHitItems([]); setGlobalFiles([]); setGlobalFeatures([]); return }
    const t = setTimeout(() => {
      api<{ messages: MessageHit[]; files: { id: string; name: string; kind: string; folder?: string; tags?: string }[]; features: { name: string; path: string; icon: string }[] }>("/api/search/global?q=" + encodeURIComponent(q.trim()))
        .then((d) => { setHitItems(d.messages || []); setGlobalFiles(d.files || []); setGlobalFeatures(d.features || []) })
        .catch(() => { setHitItems([]); setGlobalFiles([]); setGlobalFeatures([]) })
    }, 220)
    return () => clearTimeout(t)
  }, [drawer, q])

  function syncUrlSession(id: string | null) {
    try {
      const u = new URL(window.location.href)
      if (id) u.searchParams.set("s", id)
      else u.searchParams.delete("s")
      window.history.replaceState(null, "", u.pathname + u.search + u.hash)
    } catch { /* 忽略 */ }
    window.dispatchEvent(new CustomEvent("bs:session-change", { detail: { id } }))
  }

  function notifySessionsChanged() {
    window.dispatchEvent(new CustomEvent("bs:sessions-changed"))
  }

  function notifySessionMeta(detail: { id: string; title?: string; pinned?: boolean }) {
    window.dispatchEvent(new CustomEvent("bs:session-meta", { detail }))
  }

  async function openSession(id: string, focusMsgId?: number) {
    const seq = ++openSeqRef.current
    openCtrlRef.current?.abort()
    const ctrl = new AbortController()
    openCtrlRef.current = ctrl
    // 通过对话内抽屉切换时，若上一个对话仍在生成或加载，先停掉旧流，避免旧回答写进新对话。
    if (sessionId !== id) {
      reqSeq.current++
      abortRef.current?.abort()
      abortRef.current = null
      streamRef.current?.dispose()
      streamRef.current = null
      sendingRef.current = false
      setSending(false)
    }
    setDrawer(false)
    setSessMoreId(null)
    setErr("")
    try {
      const d = await api<{ session: Session; messages: StoredMessage[] }>(`/api/sessions/${id}`, { signal: ctrl.signal })
      if (seq !== openSeqRef.current || ctrl.signal.aborted) return
      syncUrlSession(d.session.id)
      setSessionId(d.session.id)
      setTitle(d.session.title || "新对话")
      const ms: Msg[] = d.messages.map((m) => ({
        id: "s" + m.id,
        dbId: m.id,
        role: m.role,
        content: m.content,
        model: m.model,
        modelName: m.model ? modelName(m.model) : undefined,
        versions: m.versions,
        versionIndex: m.version_index,
        versionTotal: m.version_total,
        vote: m.vote === 1 ? 1 : m.vote === -1 ? -1 : undefined,
        attachments: m.attachments,
        sources: m.sources,
        webStatus: m.sources?.length ? { state: "done" as const, ok: true, count: m.sources.length } : undefined,
      }))
      setMessages(ms)
      setOfflineReading(false)
      void saveCachedConversation(uidStr, d.session, d.messages)
      setVisibleCount(60)
      if (focusMsgId) {
        const idx = ms.findIndex((m) => m.dbId === focusMsgId)
        if (idx >= 0) setVisibleCount(Math.max(60, ms.length - idx))
      }
      setSharedId(null); setSharedHasPwd(false); setSharedExpires(0)
      void api<{ share: { id: string; has_password: boolean; expires_at: number } | null }>(`/api/sessions/${id}/share`)
        .then((r) => { if (r.share) { setSharedId(r.share.id); setSharedHasPwd(r.share.has_password); setSharedExpires(r.share.expires_at) } })
        .catch(() => { /* 忽略 */ })
      if (focusMsgId) {
        setTimeout(() => {
          const el = document.getElementById("m-" + focusMsgId)
          if (el) { el.scrollIntoView({ block: "center", behavior: "smooth" }); el.classList.add("flash"); setTimeout(() => el.classList.remove("flash"), 1800) }
        }, 120)
      }
    } catch (e: any) {
      if (seq !== openSeqRef.current || e?.name === "AbortError") return
      if (e?.status === 404) {
        reqSeq.current++
        setSessionId(null)
        setTitle("新对话")
        setMessages([])
        setVisibleCount(60)
        syncUrlSession(null)
        notifySessionsChanged()
        setErr("这条对话不存在或已被删除，已回到新对话。")
        return
      }
      if (isOfflineFailure(e)) {
        const cached = await getCachedConversation(uidStr, id)
        if (seq !== openSeqRef.current || ctrl.signal.aborted) return
        if (cached) {
          const ms: Msg[] = (cached.messages || []).map((m: StoredMessage) => ({
            id: "c" + m.id,
            dbId: m.id,
            role: m.role,
            content: m.content,
            model: m.model,
            modelName: m.model ? modelName(m.model) : undefined,
            versions: m.versions,
            versionIndex: m.version_index,
            versionTotal: m.version_total,
            vote: m.vote === 1 ? 1 : m.vote === -1 ? -1 : undefined,
            attachments: m.attachments,
            sources: m.sources,
            webStatus: m.sources?.length ? { state: "done" as const, ok: true, count: m.sources.length } : undefined,
          }))
          syncUrlSession(id)
          setSessionId(id)
          setTitle(cached.session?.title || "新对话")
          setMessages(ms)
          setVisibleCount(60)
          setOfflineReading(true)
          setErr("")
          setSharedId(null); setSharedHasPwd(false); setSharedExpires(0)
          return
        }
        setErr("当前离线，这条对话还没有缓存在本机；联网后再打开即可。")
        return
      }
      setErr(e?.message || "对话加载失败，请稍后重试")
    }
  }

  async function batchDelete() {
    const ids = Array.from(selected)
    if (!ids.length || !(await uiConfirm({ title: `删除选中的 ${ids.length} 个对话？`, description: "删除后不可恢复。", confirmText: "删除", danger: true }))) return
    try {
      await api("/api/sessions/batch-delete", { method: "POST", body: JSON.stringify({ ids }) })
      setSelected(new Set()); setSelMode(false)
      notifySessionsChanged()
      if (sessionId && ids.includes(sessionId)) newChat()
      await loadSessions(q, sessView, tagFilter)
    } catch (e: any) { setErr(e.message) }
  }

  function newChat() {
    reqSeq.current++
    openSeqRef.current++
    sendingRef.current = false
    abortRef.current?.abort()
    abortRef.current = null
    syncUrlSession(null)
    setSessionId(null)
    setTitle("新对话")
    setMessages([])
    setVisibleCount(60)
    try { localStorage.removeItem("bs_chat_draft") } catch { /* 忽略 */ }
    setErr("")
    setMenu(null)
    setPolishPrev(null); setPolishNote("")
    setSending(false)
    setImages([])
    setSharedId(null); setSharedHasPwd(false); setSharedExpires(0); setShareOptsOpen(false)
    setDrawer(false)
    setSessMoreId(null)
    setTimeout(() => taRef.current?.focus(), 0)
  }

  useEffect(() => {
    const sid = new URLSearchParams(window.location.search).get("s")
    if (sid) void openSession(sid)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  useEffect(() => {
    if (!sessMoreId) return
    const close = () => setSessMoreId(null)
    document.addEventListener("click", close)
    return () => document.removeEventListener("click", close)
  }, [sessMoreId])

  useEffect(() => {
    const onMeta = (e: Event) => {
      const d = (e as CustomEvent<{ id?: string; title?: string; pinned?: boolean }>).detail
      if (!d?.id) return
      setSessions((prev) => {
        const changed = prev.map((x) => (x.id === d.id ? { ...x, ...(d.title !== undefined ? { title: d.title } : {}), ...(d.pinned !== undefined ? { pinned: d.pinned } : {}) } : x))
        return [...changed].sort((a, b) => Number(!!b.pinned) - Number(!!a.pinned))
      })
      if (d.title !== undefined && sessionId === d.id) setTitle(d.title)
    }
    const onDeleted = (e: Event) => {
      const id = (e as CustomEvent<{ id?: string }>).detail?.id
      if (!id) return
      void deleteCachedConversation(uidStr, id)
      updateOutbox(outboxRef.current.filter((q) => q.sessionId !== id))
      setSessions((prev) => prev.filter((x) => x.id !== id))
      if (sessionId === id) newChat()
    }
    window.addEventListener("bs:session-meta", onMeta)
    window.addEventListener("bs:session-deleted", onDeleted)
    return () => {
      window.removeEventListener("bs:session-meta", onMeta)
      window.removeEventListener("bs:session-deleted", onDeleted)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sessionId])



  async function removeSession(id: string, e: React.MouseEvent) {
    e.stopPropagation()
    if (!(await uiConfirm({ title: "删除这次对话？", description: "删除后不可恢复。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/sessions/${id}`, { method: "DELETE" })
      setSessions((prev) => prev.filter((s) => s.id !== id))
      window.dispatchEvent(new CustomEvent("bs:session-deleted", { detail: { id } }))
      if (sessionId === id) newChat()
    } catch (er: any) {
      setErr(er.message)
    }
  }

  async function togglePin(s: Session, e: React.MouseEvent) {
    e.stopPropagation()
    const next = !s.pinned
    setSessions((prev) => {
      const list = prev.map((x) => (x.id === s.id ? { ...x, pinned: next } : x))
      return [...list].sort((a, b) => Number(!!b.pinned) - Number(!!a.pinned))
    })
    try {
      await api(`/api/sessions/${s.id}`, { method: "PATCH", body: JSON.stringify({ pinned: next }) })
      notifySessionMeta({ id: s.id, pinned: next })
      notifySessionsChanged()
    } catch (er: any) {
      setErr(er.message)
    }
  }

  function patch(id: string, fn: (m: Msg) => Partial<Msg>) {
    setMessages((prev) => prev.map((m) => (m.id === id ? { ...m, ...fn(m) } : m)))
  }

  function finishStreamNow(runFinal = true) {
    const st = streamRef.current
    streamRef.current = null
    st?.flush(runFinal)
  }

  function autosize() {
    const ta = taRef.current
    if (!ta) return
    ta.style.height = "auto"
    ta.style.height = Math.min(220, Math.max(52, ta.scrollHeight)) + "px"
  }

  function addFiles(files: File[]) {
    for (const f of files) {
      if (f.type.startsWith("image/")) {
        if (f.size > 8 * 1024 * 1024) {
          setErr("图片不能超过 8MB")
          continue
        }
        if (images.length >= 4) { setErr("最多附 4 张图片"); continue }
        void fileToChatDataURL(f).then((url) => setImages((prev) => (prev.length >= 4 ? prev : [...prev, url]))).catch(() => setErr("读取图片失败"))
      } else {
        void uploadDoc(f)
      }
    }
  }

  function onPickImages(e: React.ChangeEvent<HTMLInputElement>) {
    const files = Array.from(e.target.files || [])
    e.target.value = ""
    addFiles(files)
  }

  async function applyAnnotatedImage(idx: number, res: { id?: string; name?: string; blob?: Blob }) {
    try {
      let blob = res.blob
      if (!blob && res.id) {
        const r = await fetch(`/api/files/${encodeURIComponent(res.id)}`, { credentials: "same-origin" })
        if (!r.ok) throw new Error("读取标注图片失败")
        blob = await r.blob()
      }
      if (!blob) throw new Error("缺少图片数据")
      const url = await fileToChatDataURL(new File([blob], res.name || "标注图片.png", { type: blob.type || "image/png" }))
      setImages((prev) => prev.map((x, j) => (j === idx ? url : x)))
    } catch (e: any) {
      setErr(e?.message || "应用标注图片失败")
    }
  }

  function onPasteFiles(e: React.ClipboardEvent) {
    const files = Array.from(e.clipboardData?.files || [])
    if (files.length > 0) {
      e.preventDefault()
      addFiles(files)
    }
  }

  function stopSrvMedia() {
    srvBusyRef.current = false
    try { if (srvRecRef.current && srvRecRef.current.state !== "inactive") srvRecRef.current.stop() } catch { /* 忽略 */ }
    srvRecRef.current = null
    srvStreamRef.current?.getTracks().forEach((t) => t.stop())
    srvStreamRef.current = null
  }
  function stopSrvAudio() {
    if (srvAudioRef.current) {
      try { srvAudioRef.current.pause() } catch { /* 忽略 */ }
      srvAudioRef.current = null
    }
    if ("speechSynthesis" in window) window.speechSynthesis.cancel()
  }
  async function uploadSTT(blob: Blob): Promise<string> {
    const fd = new FormData()
    const ext = blob.type.includes("mp4") ? "mp4" : blob.type.includes("ogg") ? "ogg" : blob.type.includes("wav") ? "wav" : "webm"
    fd.append("audio", blob, "speech." + ext)
    const d = await api<{ text?: string }>("/api/voice/stt", { method: "POST", body: fd, timeoutMs: 120000 })
    return String(d.text || "").trim()
  }

  async function startSrvDictate() {
    if (!navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === "undefined") {
      setErr("当前浏览器不支持录音")
      return
    }
    setErr("")
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
      srvStreamRef.current = stream
      const rec = new MediaRecorder(stream)
      const chunks: BlobPart[] = []
      rec.ondataavailable = (e) => { if (e.data.size) chunks.push(e.data) }
      rec.onstop = async () => {
        stream.getTracks().forEach((t) => t.stop())
        if (srvStreamRef.current === stream) srvStreamRef.current = null
        srvRecRef.current = null
        srvBusyRef.current = false
        setListening(false)
        if (!chunks.length) return
        const blob = new Blob(chunks, { type: rec.mimeType || "audio/webm" })
        try {
          const t = await uploadSTT(blob)
          if (t) setInput((prev) => (prev ? prev + t : t))
        } catch (e: any) {
          setErr(e.message || "语音识别失败，请稍后再试")
        }
      }
      srvRecRef.current = rec
      srvBusyRef.current = true
      rec.start()
      setListening(true)
    } catch {
      setErr("麦克风权限被拒绝或无法打开麦克风")
      setListening(false)
    }
  }

  function toggleVoice() {
    if (srvBusyRef.current) {
      stopSrvMedia()
      setListening(false)
      return
    }
    if (listening) {
      recRef.current?.stop?.()
      setListening(false)
      return
    }
    if (voiceInfoRef.current.stt) {
      void startSrvDictate()
      return
    }
    const SR = (window as any).SpeechRecognition || (window as any).webkitSpeechRecognition
    if (!SR) {
      setErr("当前浏览器不支持语音输入（Chrome / Edge 可用，手机自带键盘的语音输入也可以直接用）")
      return
    }
    try {
      const rec = new SR()
      rec.lang = "zh-CN"
      rec.continuous = true
      rec.interimResults = false
      let base = input
      rec.onresult = (ev: any) => {
        let add = ""
        for (let i = ev.resultIndex; i < ev.results.length; i++) {
          if (ev.results[i].isFinal) add += ev.results[i][0].transcript
        }
        if (add) {
          base = base ? base + add : add
          setInput(base)
          setTimeout(autosize, 0)
        }
      }
      rec.onerror = (ev: any) => {
        if (ev.error === "not-allowed" || ev.error === "service-not-allowed") setErr("麦克风权限被拒绝，请在浏览器地址栏里允许使用麦克风")
        else if (ev.error === "no-speech") { /* 没听到声音，忽略 */ }
        else setErr("语音识别出错：" + ev.error)
        setListening(false)
      }
      rec.onend = () => setListening(false)
      recRef.current = rec
      rec.start()
      setErr("")
      setListening(true)
    } catch {
      setErr("语音输入启动失败，请稍后再试")
      setListening(false)
    }
  }
  async function persistRealtimeTurns(turns: RealtimeTurn[]) {
    const clean = turns.map((t) => ({ role: t.role, content: (t.content || "").trim() })).filter((t) => t.content)
    if (!clean.length) return
    try {
      let sid = sessionIdRef.current
      if (!sid) {
        const d = await api<{ session: Session }>("/api/sessions", { method: "POST", body: "{}" })
        sid = d.session.id
        sessionIdRef.current = sid
        setSessionId(sid)
        syncUrlSession(sid)
      }
      await api(`/api/sessions/${sid}/voice-messages`, { method: "POST", body: JSON.stringify({ messages: clean }) })
      notifySessionsChanged()
      void loadSessions()
      void openSession(sid)
    } catch { /* 保存通话记录失败不打断当前对话 */ }
  }

  async function startRealtimeCall() {
    setRealtimeMode(true)
    setRtTurns([])
    rtTurnsRef.current = []
    voiceModeRef.current = true
    setVoiceMode(true)
    setVoiceState("listening")
    setErr("")
    const sess: RealtimeVoiceSession = new RealtimeVoiceSession({
      voice: voiceInfoRef.current.realtime_voice,
      onState: (st) => { if (voiceModeRef.current && rtSessionRef.current === sess) setVoiceState(st) },
      onTurns: (turns) => { if (rtSessionRef.current !== sess) return; rtTurnsRef.current = turns; setRtTurns(turns) },
      onError: (msg) => { if (rtSessionRef.current === sess) setErr(msg) },
      onClose: () => {
        if (rtSessionRef.current !== sess) return
        const turns = rtTurnsRef.current.map((t) => ({ ...t }))
        rtSessionRef.current = null
        voiceModeRef.current = false
        setVoiceMode(false); setRealtimeMode(false); setVoiceState("idle")
        setRtTurns([]); rtTurnsRef.current = []
        if (turns.length) void persistRealtimeTurns(turns)
      },
    })
    rtSessionRef.current = sess
    try {
      await sess.start()
    } catch (e: any) {
      if (rtSessionRef.current === sess) {
        rtSessionRef.current = null
        try { sess.stop() } catch { /* 忽略 */ }
        voiceModeRef.current = false
        setVoiceMode(false); setRealtimeMode(false); setVoiceState("idle")
        setRtTurns([]); rtTurnsRef.current = []
        setErr(e?.message || "实时语音启动失败，请检查麦克风权限或实时语音配置")
      }
    }
  }

  function stopVoiceCall(msg?: string) {
    const rt = rtSessionRef.current
    const turns = rt ? rtTurnsRef.current.map((t) => ({ ...t })) : []
    rtSessionRef.current = null
    if (rt) { try { rt.stop() } catch { /* 忽略 */ } }
    voiceModeRef.current = false
    setVoiceMode(false)
    setRealtimeMode(false)
    setVoiceState("idle")
    setRtTurns([]); rtTurnsRef.current = []
    try { callRecRef.current?.abort?.() } catch { /* 忽略 */ }
    callRecRef.current = null
    stopSrvMedia()
    stopSrvAudio()
    if (rt && turns.length) void persistRealtimeTurns(turns)
    if (msg) setErr(msg)
  }

  async function speakSrv(ans: string, restart: () => void) {
    setVoiceState("speaking")
    try {
      const text = splitOptions(ans).body.replace(/```[\s\S]*?```/g, "（代码已省略）").trim().slice(0, 600)
      if (!text) throw new Error("empty")
      const blob = await apiBlob("/api/voice/tts", { method: "POST", body: JSON.stringify({ text }), timeoutMs: 120000 })
      if (!voiceModeRef.current) return
      const url = URL.createObjectURL(blob)
      const ad = new Audio(url)
      srvAudioRef.current = ad
      const next = () => {
        URL.revokeObjectURL(url)
        if (srvAudioRef.current === ad) srvAudioRef.current = null
        if (voiceModeRef.current) { setVoiceState("listening"); setTimeout(() => { if (voiceModeRef.current) restart() }, 350) }
      }
      ad.onended = next
      ad.onerror = () => { URL.revokeObjectURL(url); next() }
      await ad.play()
    } catch {
      if (voiceModeRef.current) { setVoiceState("listening"); setTimeout(() => { if (voiceModeRef.current) restart() }, 600) }
    }
  }

  function startSrvCallListen() {
    if (!voiceModeRef.current) return
    if (!navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === "undefined") {
      stopVoiceCall("当前浏览器不支持语音对话（需要麦克风与录音能力）")
      return
    }
    void (async () => {
      try {
        const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
        if (!voiceModeRef.current) { stream.getTracks().forEach((t) => t.stop()); return }
        srvStreamRef.current = stream
        const rec = new MediaRecorder(stream)
        const chunks: BlobPart[] = []
        rec.ondataavailable = (e) => { if (e.data.size) chunks.push(e.data) }
        let finished = false
        let ac: AudioContext | null = null
        let iv: any = null
        const finish = async (sendIt: boolean) => {
          if (finished) return
          finished = true
          if (iv) clearInterval(iv)
          try { if (rec.state !== "inactive") rec.stop() } catch { /* 忽略 */ }
          stream.getTracks().forEach((t) => t.stop())
          if (srvStreamRef.current === stream) srvStreamRef.current = null
          srvRecRef.current = null
          try { if (ac) await ac.close() } catch { /* 忽略 */ }
          if (!sendIt || !voiceModeRef.current) return
          const blob = new Blob(chunks, { type: rec.mimeType || "audio/webm" })
          if (!blob.size) { setVoiceState("listening"); setTimeout(() => { if (voiceModeRef.current) startSrvCallListen() }, 400); return }
          try {
            setVoiceState("thinking")
            const text = await uploadSTT(blob)
            if (!voiceModeRef.current) return
            if (!text) { setVoiceState("listening"); setTimeout(() => { if (voiceModeRef.current) startSrvCallListen() }, 350); return }
            await send(text)
            if (!voiceModeRef.current) return
            const ans = lastAnswerRef.current
            if (!ans) { stopVoiceCall("语音对话已结束：刚才这句话没有得到回答，请检查网络后再试"); return }
            await speakSrv(ans, startSrvCallListen)
          } catch {
            if (voiceModeRef.current) { setVoiceState("listening"); setTimeout(() => { if (voiceModeRef.current) startSrvCallListen() }, 600) }
          }
        }
        const AudioCtx = (window as any).AudioContext || (window as any).webkitAudioContext
        if (!AudioCtx) { void finish(true); return }
        ac = new AudioCtx()
        const src = ac!.createMediaStreamSource(stream)
        const an = ac!.createAnalyser()
        an.fftSize = 512
        src.connect(an)
        const data = new Uint8Array(an.frequencyBinCount)
        const started = Date.now()
        let spoke = false
        let quiet = 0
        iv = setInterval(() => {
          if (!voiceModeRef.current || finished) return
          an.getByteTimeDomainData(data)
          let sum = 0
          for (const v of data) { const x = (v - 128) / 128; sum += x * x }
          const rms = Math.sqrt(sum / data.length)
          if (rms > 0.025) { spoke = true; quiet = 0 } else if (spoke) { quiet++ }
          if ((spoke && quiet >= 12) || Date.now() - started > 15000 || (!spoke && Date.now() - started > 8000)) void finish(spoke)
        }, 100)
        srvRecRef.current = rec
        setVoiceState("listening")
        rec.start()
      } catch {
        stopVoiceCall("麦克风权限被拒绝或无法打开麦克风")
      }
    })()
  }

  function startCallListen() {
    if (!voiceModeRef.current) return
    if ("speechSynthesis" in window) window.speechSynthesis.cancel()
    const SR = (window as any).SpeechRecognition || (window as any).webkitSpeechRecognition
    if (!SR) return
    try {
      const rec = new SR()
      rec.lang = "zh-CN"
      rec.continuous = false
      rec.interimResults = true
      let done = false
      const finish = (text: string) => {
        if (done) return
        done = true
        callRecRef.current = null
        if (!voiceModeRef.current) return
        if (!text.trim()) {
          setTimeout(() => { if (voiceModeRef.current) startCallListen() }, 350)
          return
        }
        setVoiceState("thinking")
        setVoiceMode(true)
        // 把识别到的内容作为用户消息发出，回答结束后自动朗读
        setTimeout(async () => {
          await send(text.trim())
          if (!voiceModeRef.current) return
          const ans = lastAnswerRef.current
          if (!ans) {
            stopVoiceCall("语音对话已结束：刚才这句话没有得到回答，请检查网络后再试")
            return
          }
          if (!("speechSynthesis" in window)) {
            stopVoiceCall("当前浏览器不支持朗读，无法继续语音对话")
            return
          }
          setVoiceState("speaking")
          const u = new SpeechSynthesisUtterance(ans)
          u.lang = "zh-CN"
          u.onend = () => {
            if (voiceModeRef.current) {
              setVoiceState("listening")
              setTimeout(() => { if (voiceModeRef.current) startCallListen() }, 350)
            }
          }
          u.onerror = () => {
            if (voiceModeRef.current) {
              setVoiceState("listening")
              setTimeout(() => { if (voiceModeRef.current) startCallListen() }, 600)
            }
          }
          window.speechSynthesis.speak(u)
        }, 0)
      }
      rec.onresult = (ev: any) => {
        let finalText = ""
        for (let i = ev.resultIndex || 0; i < ev.results.length; i++) {
          if (ev.results[i].isFinal) finalText += ev.results[i][0].transcript
        }
        if (finalText) finish(finalText)
      }
      rec.onerror = (ev: any) => {
        if (!voiceModeRef.current) return
        const code = ev?.error || "unknown"
        if (code === "no-speech") {
          setTimeout(() => { if (voiceModeRef.current) startCallListen() }, 400)
        } else if (code === "not-allowed" || code === "service-not-allowed") {
          stopVoiceCall("麦克风权限被拒绝：请在浏览器地址栏里允许使用麦克风后再开语音对话")
        } else if (code === "aborted") {
          /* 主动停止 */
        } else {
          stopVoiceCall("语音识别出错（" + code + "），已结束语音对话")
        }
      }
      rec.onend = () => {
        // 用户没说话时浏览器会自动结束识别，此时继续监听
        if (voiceModeRef.current && !done) {
          done = true
          callRecRef.current = null
          setVoiceState("listening")
          setTimeout(() => { if (voiceModeRef.current) startCallListen() }, 350)
        }
      }
      callRecRef.current = rec
      setVoiceState("listening")
      rec.start()
    } catch {
      stopVoiceCall("语音对话启动失败，请稍后再试")
    }
  }

  function startVoiceCall() {
    if (voiceMode) {
      stopVoiceCall()
      return
    }
    const useRealtime = !!voiceInfoRef.current.realtime
    const useSrv = voiceInfoRef.current.stt && voiceInfoRef.current.tts
    if (useRealtime && (!navigator.mediaDevices?.getUserMedia || typeof WebSocket === "undefined")) {
      setErr("当前浏览器不支持实时语音对话（需要麦克风与 WebSocket）")
      return
    }
    if (!useRealtime && !useSrv) {
      const SR = (window as any).SpeechRecognition || (window as any).webkitSpeechRecognition
      if (!SR) {
        setErr("当前浏览器不支持语音对话（请用 Chrome / Edge；手机自带键盘的语音输入仍可用于单次听写）")
        return
      }
    }
    if ("speechSynthesis" in window) window.speechSynthesis.cancel()
    if (listening) { recRef.current?.stop?.(); setListening(false) }
    setErr("")
    lastAnswerRef.current = ""
    if (useRealtime) { void startRealtimeCall(); return }
    voiceModeRef.current = true
    setVoiceMode(true)
    if (useSrv) startSrvCallListen()
    else startCallListen()
  }


  async function uploadDoc(f: File) {
    if (f.size > 20 * 1024 * 1024) {
      setErr("文件不能超过 20MB")
      return
    }
    setErr("")
    setUploading(true)
    try {
      const fd = new FormData()
      fd.append("file", f)
      const d = await api<{ file: { id: string; name: string; text_len: number } }>("/api/files", { method: "POST", body: fd, timeoutMs: 120000 })
      setDocs((prev) => [...prev, d.file])
    } catch (e: any) {
      setErr(e.message || "上传失败")
    } finally {
      setUploading(false)
    }
  }

  async function toggleArchive(s: Session, e: React.MouseEvent) {
    e.stopPropagation()
    const next = !s.archived
    try {
      await api(`/api/sessions/${s.id}`, { method: "PATCH", body: JSON.stringify({ archived: next }) })
      setSessions((prev) => prev.filter((x) => x.id !== s.id))
      notifySessionsChanged()
      if (sessionId === s.id && next) newChat()
    } catch (er: any) { setErr(er.message) }
  }

  async function editTags(s: Session, e: React.MouseEvent) {
    e.stopPropagation()
    const v = await uiPrompt({ title: "给这次对话加标签", description: "多个用逗号分隔，最多 6 个；留空保存会清空标签。", defaultValue: s.tags || "", placeholder: "例如：工作, 学习" })
    if (v == null) return
    try {
      const d = await api<{ session: Session }>(`/api/sessions/${s.id}`, { method: "PATCH", body: JSON.stringify({ tags: v }) })
      setSessions((prev) => prev.map((x) => (x.id === s.id ? { ...x, tags: d.session.tags } : x)))
      void loadSessions(q, sessView, tagFilter)
    } catch (er: any) { setErr(er.message) }
  }

  async function branchAt(m: Msg) {
    if (!sessionId || !m.dbId) return
    try {
      const d = await api<{ session: Session }>(`/api/sessions/${sessionId}/branch`, { method: "POST", body: JSON.stringify({ message_id: m.dbId }) })
      notifySessionsChanged()
      await loadSessions("", "active", "")
      await openSession(d.session.id)
    } catch (er: any) { setErr(er.message) }
  }

  async function renameSession(id: string) {
    const t = editTitle.trim().slice(0, 60)
    if (!t) return setEditId(null)
    try {
      await api(`/api/sessions/${id}`, { method: "PATCH", body: JSON.stringify({ title: t }) })
      setSessions((prev) => prev.map((x) => (x.id === id ? { ...x, title: t } : x)))
      if (sessionId === id) setTitle(t)
      notifySessionMeta({ id, title: t })
      notifySessionsChanged()
      setEditId(null)
    } catch (e: any) {
      setErr(e.message)
    }
  }

  function clearDraftInput() {
    setInput("")
    setPolishPrev(null); setPolishNote("")
    try { localStorage.removeItem("bs_chat_draft") } catch { /* 忽略 */ }
  }

  function queueCurrent(runMode = workMode): boolean {
    const t = input.trim()
    if (!t) return false
    if (runMode || docs.length > 0 || images.length > 0) {
      setErr("当前回答还在生成中；带附件或工作区任务请等当前回答结束或点停止后再发送。")
      return false
    }
    const item = { id: "rq-" + Date.now().toString(36) + Math.random().toString(36).slice(2, 6), text: t }
    runQueueRef.current = [...runQueueRef.current, item]
    setRunQueue(runQueueRef.current)
    clearDraftInput()
    setErr("")
    setTimeout(() => taRef.current?.focus(), 0)
    return true
  }

  function popQueue() {
    const [first, ...rest] = runQueueRef.current
    runQueueRef.current = rest
    setRunQueue(rest)
    return first
  }

  function flushQueueAfterDone() {
    if (!runQueueRef.current.length) return
    setTimeout(() => {
      if (sendingRef.current) return
      const next = popQueue()
      if (next) void send(next.text)
    }, 180)
  }

  async function send(textArg?: string, preset?: { docs: { id: string; name: string }[]; images: string[] }, opts?: { outboxId?: string; outboxSessionId?: string | null; rawText?: string }) {
    const rawText = (textArg ?? input).trim()
    const parsedCmd = splitBuiltinCommand(rawText)
    if (parsedCmd && !parsedCmd.text) {
      setErr(parsedCmd.usage)
      return
    }
    const text = parsedCmd ? parsedCmd.text : rawText
    const useDocs = preset ? preset.docs : docs
    const useImages = preset ? preset.images : images
    const isImageCmd = parsedCmd?.force === "image"
    if (isImageCmd && (useDocs.length > 0 || useImages.length > 0)) {
      setErr("画图指令暂不支持同时附带图片或文档，请先移除附件后再发送。")
      return
    }
    const wantsWorkTask = (workMode || parsedCmd?.force === "code") && !!text
    if (!text && useImages.length === 0 && useDocs.length === 0) return
    if (sending || sendingRef.current) {
      if (!textArg && !preset && !opts) queueCurrent(wantsWorkTask)
      return
    }
    if (offlineReading || (typeof navigator !== "undefined" && navigator.onLine === false)) {
      const workTask = (workMode || parsedCmd?.force === "code") && !!text
      if (text && !workTask && useImages.length === 0 && useDocs.length === 0 && !preset) {
        const item: OutboxItem = { id: "q-" + Date.now().toString(36) + Math.random().toString(36).slice(2, 6), sessionId, text, createdAt: Date.now() }
        updateOutbox([...outboxRef.current, item])
        setInput("")
        setPolishPrev(null); setPolishNote("")
        try { localStorage.removeItem("bs_chat_draft") } catch { /* 忽略 */ }
        setErr("")
        notify("当前离线，已加入待发送队列；恢复联网后会自动发出")
        return
      }
      if (opts?.outboxId && !outboxRef.current.some((x) => x.id === opts.outboxId)) {
        const back: OutboxItem = { id: opts.outboxId, sessionId: opts.outboxSessionId ?? sessionId, text: opts.rawText || rawText, createdAt: Date.now() }
        updateOutbox([back, ...outboxRef.current])
        setOutboxPaused(true)
      }
      setErr("当前网络已断开，带附件或工作区执行的内容请联网后再发送；文字草稿已保留在输入框。")
      return
    }
    if (!isImageCmd && models.length === 0) {
      setErr("还没有可用模型：请先到「设置 → 模型与能力」添加自己的模型（接口地址和 Key），添好后就能开始对话。")
      return
    }
    // 统一入口：输入框里开启“执行”或使用 /code 时，直接在当前会话/新线程里交给工作区智能体执行。
    if (!isImageCmd && !opts?.outboxId && (workMode || parsedCmd?.force === "code") && text) {
      if (useImages.length > 0 || useDocs.length > 0) {
        setErr("工作区执行暂不支持同时附带图片或文档，请先移除附件后再发送。")
        return
      }
      setErr("")
      setMenu(null)
      setSending(true)
      sendingRef.current = true
      try {
        const d = await api<{ task: { id: string }; session_id: string }>("/api/agent/tasks", {
          method: "POST",
          body: JSON.stringify({ message: text, model: model === "auto" ? "auto" : model, permission_mode: workPerm, goal: workGoal, role: "general", ...(sessionId ? { session_id: sessionId } : {}) }),
        })
        if (!preset) clearDraftInput()
        notifySessionsChanged()
        setWorkPanel({ sessionId: d.session_id, prompt: text, open: true })
      } catch (e: any) {
        setErr(e?.message || "创建工作任务失败")
      } finally {
        sendingRef.current = false
        setSending(false)
      }
      return
    }
    setErr("")
    setMenu(null)
    finishStreamNow()

    const userMsg: Msg = {
      id: uid(), role: "user", content: text,
      attachments: [
        ...useDocs.map((d) => ({ id: d.id, name: d.name, kind: "doc" })),
        ...useImages.map((src) => ({ id: "", name: "图片", kind: "image", src })),
      ],
    }
    const asstId = uid()
    const asstMsg: Msg = { id: asstId, role: "assistant", content: "", streaming: true, reasoning: "", imagePending: isImageCmd, modelName: isImageCmd ? "图片生成" : (model === "auto" ? undefined : modelName(model)) }
    const stream = createSmoothStream((content, reasoning) => patch(asstId, () => ({ content, reasoning })))
    streamRef.current = stream

    if (!sessionId && text) setTitle(text.replace(/\s+/g, " ").slice(0, 18))
    stickRef.current = true
    setAtBottom(true)
    setMessages((prev) => [...prev, userMsg, asstMsg])
    if (!preset) {
      setInput("")
      setImages([])
      setDocs([])
      try { localStorage.removeItem("bs_chat_draft") } catch { /* 忽略 */ }
    }
    const sendImages = useImages
    const sendDocs = useDocs.map((d) => d.id)
    sendingRef.current = true
    setSending(true)
    setTimeout(() => taRef.current?.focus(), 0)
    setTimeout(autosize, 0)

    const myReq = ++reqSeq.current
    const ctrl = new AbortController()
    abortRef.current = ctrl
    let finished = false
    let completedOk = false
    try {
      for await (const ev of chatStream(
        {
          session_id: sessionId || undefined, message: text, model,
          web: parsedCmd?.web ? true : web,
          use_files: parsedCmd?.kb ? true : useKb,
          web_explicit: parsedCmd?.web ? false : webTouched.current,
          use_files_explicit: parsedCmd?.kb ? false : kbTouched.current,
          force_intent: parsedCmd?.force || undefined,
          images: sendImages, files: sendDocs, assistant_id: assistant?.id || undefined,
        },
        ctrl.signal,
      )) {
        if (reqSeq.current !== myReq) break
        if (ev.type === "meta") {
          if (!sessionId) { setSessionId(ev.session_id); syncUrlSession(ev.session_id); notifySessionsChanged() }
          if (ev.user_message_id) patch(userMsg.id, () => ({ dbId: ev.user_message_id }))
          patch(asstId, () => ({ model: ev.model, modelName: ev.model_name }))
        } else if (ev.type === "intent") {
          patch(asstId, () => ({ intent: ev }))
        } else if ((ev as any).type === "route" && (ev as any).target === "agent") {
          // 意图理解判断需要读写工作区：不在纯聊天里假装完成，直接在当前会话创建智能体任务并切到工作区。
          finished = true
          const rv = ev as any
          try {
            // 自动转交时新建工作区任务线程，保留原聊天记录不被改写成工作区线程。
            const d = await api<{ task: { id: string }; session_id: string }>("/api/agent/tasks", {
              method: "POST",
              body: JSON.stringify({
                message: rv.message || text,
                model: model === "auto" ? "auto" : model,
                permission_mode: workPerm,
                goal: workGoal,
                role: "general",
              }),
            })
            setMessages((prev) => prev.filter((m) => m.id !== asstId && m.id !== userMsg.id))
            notifySessionsChanged()
            setWorkPanel({ sessionId: d.session_id, prompt: rv.message || text, open: true })
          } catch (e: any) {
            setErr(e?.message || "转交工作区执行失败，请稍后重试。")
          }
          break
        } else if (ev.type === "context") {
          patch(asstId, () => ({ context: { compacted: ev.compacted, dropped: ev.dropped, kept: ev.kept, summary_chars: ev.summary_chars } }))
        } else if (ev.type === "sources") {
          patch(asstId, () => ({ sources: ev.items }))
        } else if (ev.type === "web_status") {
          patch(asstId, () => ({ webStatus: { state: ev.state || "done", ok: ev.ok, count: ev.count, message: ev.message } }))
        } else if (ev.type === "kb") {
          patch(asstId, () => ({ kb: ev.items }))
        } else if ((ev as any).type === "tool_confirm") {
          const c = ev as any
          setToolConfirms((prev) => [...prev, { id: c.id, name: c.name, summary: c.summary, status: "pending" }])
        } else if (ev.type === "tool") {
          setToolNote((prev) => (prev ? prev + "、" + ev.summary : ev.summary))
        } else if (ev.type === "reasoning") {
          if (streamRef.current === stream) stream.pushReasoning(ev.text)
        } else if (ev.type === "delta") {
          if (streamRef.current === stream) stream.pushContent(ev.text)
        } else if (ev.type === "done") {
          finished = true
          completedOk = true
          lastAnswerRef.current = ev.content || ""
          const finalize = () => {
            patch(asstId, (m) => ({
              dbId: ev.message_id, streaming: false, stopped: false, error: undefined, imagePending: false,
              content: ev.content || m.content || "", reasoning: m.reasoning || "",
              thoughtMs: ev.thought_ms,
            }))
            onUsage()
            loadSessions()
            notifySessionsChanged()
            if (document.hidden && "Notification" in window && Notification.permission === "granted") {
              try {
                const brief = splitOptions(ev.content || "").body.replace(/\s+/g, " ").trim().slice(0, 80)
                new Notification("Badseed 回复完成", { body: brief || "回答已经生成，点开查看", icon: "/icon-192.png", tag: asstId })
              } catch { /* 忽略 */ }
            }
          }
          if (streamRef.current === stream) {
            // done 有时会早于最后几帧显示：以服务端最终正文为准继续平滑追平，再切换成完成态。
            stream.finish(ev.content || "", finalize)
          } else {
            finalize()
          }
        } else if (ev.type === "error") {
          finished = true
          lastAnswerRef.current = ""
          finishStreamNow(false)
          patch(asstId, (m) => ({ streaming: false, stopped: false, error: ev.message, imagePending: false, content: m.content || "" }))
        }
      }
      if (!finished && !ctrl.signal.aborted) {
        finishStreamNow(false)
        patch(asstId, (m) => ({ streaming: false, stopped: false, error: m.content ? "连接意外中断，回答可能不完整；可以点「继续写」接着完成，或重新回答。" : "连接意外中断，没有收到回答，请重试。" }))
      }
    } catch (e: any) {
      if (e?.name === "AbortError") {
        finishStreamNow(false)
        patch(asstId, () => ({ streaming: false, stopped: true, error: undefined }))
      } else {
        finishStreamNow(false)
        patch(asstId, (m) => ({
          streaming: false,
          stopped: false,
          error: m.content ? "网络断开了一下，已保留写好的部分；可以点「继续写」接着完成。" : (e.message || "请求失败"),
        }))
        // 从待发送队列自动发出的消息如果发送失败，必须放回队列，避免断网/刷新导致消息丢失。
        if (opts?.outboxId && !outboxRef.current.some((x) => x.id === opts.outboxId)) {
          const failedItem: OutboxItem = {
            id: opts.outboxId,
            sessionId: opts.outboxSessionId ?? sessionId,
            text: opts.rawText || rawText,
            createdAt: Date.now(),
          }
          updateOutbox([failedItem, ...outboxRef.current])
          setOutboxPaused(true)
          setErr(isOfflineFailure(e) ? "网络仍不可用，消息已保留在待发送队列；恢复联网后可自动重发。" : "发送失败，消息已保留在待发送队列，可点重试重新发送。")
        }
      }
    } finally {
      // 已被新对话或更新的请求取代时，这里不能重置发送状态
      if (reqSeq.current === myReq) {
        sendingRef.current = false
        setSending(false)
        abortRef.current = null
        if (completedOk) flushQueueAfterDone()
      }
      onUsage()
    }
  }

  function onKeyDown(e: React.KeyboardEvent<HTMLTextAreaElement>) {
    if (mention) {
      if (mentionItems.length > 0 && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
        e.preventDefault()
        setMentionIdx((i) => (e.key === "ArrowDown" ? (i + 1) % mentionItems.length : (i - 1 + mentionItems.length) % mentionItems.length))
        return
      }
      if (mentionItems.length > 0 && (e.key === "Enter" || e.key === "Tab") && !e.nativeEvent.isComposing) {
        e.preventDefault()
        insertMention(mentionItems[Math.min(mentionIdx, mentionItems.length - 1)].value)
        return
      }
      if (e.key === "Escape") { setMention(null); return }
    }
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      send()
    }
    if (e.key === "Escape") setMenu(null)
  }

  function captureSelection() {
    try {
      const sel = window.getSelection()
      const text = sel?.toString().trim() || ""
      if (!text || text.length < 2) { setSelQuote(null); return }
      const node = sel?.anchorNode
      const el = node && node.nodeType === 1 ? (node as Element) : node?.parentElement
      if (!el?.closest(".msg")) { setSelQuote(null); return }
      const range = sel?.rangeCount ? sel.getRangeAt(0) : null
      const rect = range?.getBoundingClientRect()
      if (!rect) return
      setSelQuote({
        text: text.slice(0, 1200),
        x: Math.max(8, Math.min(window.innerWidth - 190, rect.left + rect.width / 2 - 78)),
        y: Math.max(8, rect.top - 42),
      })
    } catch { setSelQuote(null) }
  }

  function quoteSelection() {
    if (!selQuote) return
    const quoted = selQuote.text.split(/\r?\n/).map((line) => "> " + line).join("\n")
    setInput((prev) => (prev.trim() ? `${quoted}\n\n${prev}` : `${quoted}\n\n`))
    setSelQuote(null)
    try { window.getSelection()?.removeAllRanges() } catch { /* 忽略 */ }
    setTimeout(() => { taRef.current?.focus(); autosize() }, 0)
  }

  function onInputChange(v: string) {
    setInput(v)
    if (polishPrev !== null && v !== input) { setPolishPrev(null); setPolishNote("") }
    const isBuiltin = /^\/(web|search|搜|搜索|联网|kb|资料|查资料|文件|code|编程|代码|think|深想|深度|write|写作|translate|翻译|image|img|画图|绘图|生成图片)\s/i.test(v)
    setMenu(v.startsWith("/") && !isBuiltin ? "slash" : null)
    const mm = v.match(/(?:^|\s)([@$])([^\s@$]*)$/)
    if (mm) {
      setMention({ kind: mm[1] as "@" | "$", q: mm[2] })
      setMentionIdx(0)
      void loadMentionData()
    } else setMention(null)
    setTimeout(autosize, 0)
  }

  async function loadMentionData() {
    if (mentionLoadedRef.current || mentionLoadingRef.current) return
    mentionLoadingRef.current = true
    try {
      const d = await api<{ files: { path: string; is_dir?: boolean; size?: number }[] }>("/api/workspace/files")
      const all = d.files || []
      const skills = Array.from(new Set(all.map((f) => {
        const m = f.path.match(/^skills\/([^/]+)\/SKILL\.md$/)
        return m ? m[1] : ""
      }).filter(Boolean))).sort()
      const files = all
        .filter((f) => !f.is_dir && f.path !== "skills" && !f.path.startsWith("skills/") && !/^projects\/[^/]+\/skills(\/|$)/.test(f.path))
        .map((f) => ({ path: f.path, size: f.size || 0 }))
      setMentionFiles(files)
      setMentionSkills(skills)
      setMentionErr("")
      mentionLoadedRef.current = true
    } catch (e: any) {
      setMentionErr(e?.message || "读取工作区文件失败；登录后可使用 @ 引用")
    } finally {
      mentionLoadingRef.current = false
    }
  }

  const mentionItems = mention
    ? mention.kind === "@"
      ? mentionFiles.filter((f) => f.path.toLowerCase().includes(mention.q.toLowerCase())).slice(0, 8).map((f) => ({ value: f.path, meta: f.size >= 1024 ? `${(f.size / 1024).toFixed(1)} KB` : `${f.size} B` }))
      : mentionSkills.filter((name) => name.toLowerCase().includes(mention.q.toLowerCase())).slice(0, 8).map((name) => ({ value: name, meta: "工作区技能" }))
    : []

  function insertMention(value: string) {
    if (!mention) return
    const token = mention.kind === "@" ? "@" + value : "$" + value
    setInput((prev) => prev.replace(/(?:^|\s)?[@$][^\s@$]*$/, (m) => (m.startsWith(" ") ? " " : "") + token + " "))
    setMention(null); setMentionIdx(0)
    setTimeout(() => { taRef.current?.focus(); autosize() }, 0)
  }

  function insertSlash(prefix: string) {
    setInput(prefix)
    setMenu(null)
    setTimeout(() => { taRef.current?.focus(); autosize() }, 0)
  }

  const slashFilter = input.startsWith("/") ? input.slice(1).trim().toLowerCase() : ""
  const slashItems = useMemo(() => {
    const items: { key: string; label: string; meta?: string; run: () => void }[] = []
    items.push({ key: "cmd:/web", label: "/web 联网搜索", meta: "实时信息", run: () => insertSlash("/web ") })
    items.push({ key: "cmd:/kb", label: "/kb 查我的资料", meta: "资料库", run: () => insertSlash("/kb ") })
    items.push({ key: "cmd:/code", label: "/code 编程开发", meta: "深度模型", run: () => insertSlash("/code ") })
    items.push({ key: "cmd:/think", label: "/think 深度思考", meta: "分析推理", run: () => insertSlash("/think ") })
    items.push({ key: "cmd:/write", label: "/write 写作创作", meta: "文案写作", run: () => insertSlash("/write ") })
    items.push({ key: "cmd:/translate", label: "/translate 翻译", meta: "多语言", run: () => insertSlash("/translate ") })
    items.push({ key: "cmd:/image", label: "/image 生成图片", meta: "AI 绘图", run: () => insertSlash("/image ") })
    items.push({ key: "new", label: "开始新对话", run: () => { newChat() } })
    items.push({ key: "m:auto", label: "模型：自动选择", run: () => { chooseModel("auto"); setInput(""); setMenu(null) } })
    for (const m of models) {
      if (m.available === false) continue
      items.push({ key: "m:" + m.id, label: "模型：" + m.name, meta: `${m.vision ? "可看图 · " : ""}${modelSourceLabel(m)}`, run: () => { chooseModel(m.id); setInput(""); setMenu(null) } })
    }
    for (const c of commands) {
      if (c.enabled === false) continue
      items.push({
        key: "cmd:" + c.id,
        label: "指令：" + c.title,
        meta: c.example ? `示例：${c.example}` : "自定义",
        run: () => { setInput(expandCommandVars(c.content)); setMenu(null); setTimeout(() => { taRef.current?.focus(); autosize() }, 0) },
      })
    }
    return items.filter((it) => !slashFilter || it.label.toLowerCase().includes(slashFilter) || it.key.includes(slashFilter))
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 斜杠菜单只由筛选词、模型与指令列表驱动；insertSlash/newChat 为每次渲染重建的输入辅助函数
  }, [slashFilter, models, commands])

  function startEditMsg(m: Msg) {
    if (!m.dbId) return
    setErr("")
    setEditingMsg(m.id)
    setEditMsgText(hideAttachmentPlaceholder(m) ? "" : m.content)
  }

  async function saveEditMsg(m: Msg) {
    const text = editMsgText.trim()
    const atts = m.attachments || []
    if ((!text && atts.length === 0) || editBusy) return
    const idx = messages.findIndex((x) => x.id === m.id)
    if (idx < 0 || !sessionId || !m.dbId) return
    setEditBusy(true)
    try {
      // 编辑重发时把原消息的附件一起带上；已持久化的图片先读回 data URL，避免改字把图弄丢
      const presetDocs = atts.filter((a) => a.kind !== "image" && a.id).map((a) => ({ id: a.id, name: a.name }))
      const presetImages: string[] = []
      for (const a of atts) {
        if (a.kind !== "image") continue
        if (a.src) presetImages.push(a.src)
        else if (a.id) {
          try { presetImages.push(await fileUrlToDataURL("/api/files/" + a.id)) } catch { /* 读不到就忽略该图，不阻塞重发 */ }
        }
      }
      await api(`/api/sessions/${sessionId}/rewind`, { method: "POST", body: JSON.stringify({ message_id: m.dbId }) })
      setEditingMsg(null)
      setMessages((prev) => prev.slice(0, idx))
      stickRef.current = true
      setAtBottom(true)
      await send(text, { docs: presetDocs, images: presetImages })
    } catch (e: any) {
      setErr(e.message || "重发失败")
    } finally {
      setEditBusy(false)
    }
  }

  async function regenerate(msgId: string) {
    const m = messages.find((x) => x.id === msgId)
    if (!m || !m.dbId || m.busyRegen || editBusy) return
    // 保存过消息的走「多版本重答」：旧回答保留，可来回切换
    if (m.dbId) {
      patch(m.id, () => ({ busyRegen: true, error: undefined }))
      try {
        const d = await api<{ message: StoredMessage; versions: number }>(`/api/messages/${m.dbId}/regenerate`, { method: "POST", body: JSON.stringify({ model: model !== "auto" ? model : undefined }) })
        patch(m.id, () => ({ content: d.message.content, model: d.message.model, modelName: d.message.model ? modelName(d.message.model) : m.modelName, versions: d.message.versions ?? d.versions, versionIndex: d.message.version_index, versionTotal: d.message.version_total, busyRegen: false }))
        onUsage()
      } catch (e: any) {
        patch(m.id, () => ({ busyRegen: false, error: e.message || "重答失败" }))
      }
      return
    }
    // 尚未落库的流式回答：回退重发
    const idx = messages.findIndex((x) => x.id === msgId)
    if (idx < 1) return
    const prevUser = messages[idx - 1]
    if (prevUser?.role !== "user") return
    if (!sessionId || !prevUser.dbId) { void send(prevUser.content); return }
    setEditBusy(true)
    try {
      await api(`/api/sessions/${sessionId}/rewind`, { method: "POST", body: JSON.stringify({ message_id: prevUser.dbId }) })
      setMessages((prev) => prev.slice(0, idx - 1))
      stickRef.current = true
      setAtBottom(true)
      await send(prevUser.content)
    } catch (e: any) {
      setErr(e.message || "重答失败")
    } finally { setEditBusy(false) }
  }

  async function switchVersion(msgId: string, dir: 1 | -1) {
    const m = messages.find((x) => x.id === msgId)
    if (!m?.dbId || m.busyRegen) return
    patch(m.id, () => ({ busyRegen: true }))
    try {
      const d = await api<{ versions: { id: number; content: string; model: string; active?: boolean }[] }>(`/api/messages/${m.dbId}/versions`)
      const vs = d.versions || []
      if (vs.length <= 1) { patch(m.id, () => ({ busyRegen: false, versions: 0, versionIndex: 1, versionTotal: 1 })); return }
      let cur = vs.findIndex((v) => v.active)
      if (cur < 0) cur = vs.length - 1
      const pick = vs[(cur + (dir === 1 ? 1 : -1) + vs.length) % vs.length]
      const r = await api<{ message: StoredMessage }>(`/api/messages/${m.dbId}/switch-version`, { method: "POST", body: JSON.stringify({ version_id: pick.id }) })
      patch(m.id, () => ({ content: r.message.content, model: r.message.model, modelName: r.message.model ? modelName(r.message.model) : m.modelName, versions: r.message.versions ?? Math.max(0, vs.length - 1), versionIndex: r.message.version_index, versionTotal: r.message.version_total, busyRegen: false }))
    } catch (e: any) {
      patch(m.id, () => ({ busyRegen: false, error: e.message || "切换版本失败" }))
    }
  }

  async function voteMsg(m: Msg, v: 1 | -1) {
    if (!m.dbId) return
    const next = m.vote === v ? 0 : v
    const prev = m.vote
    patch(m.id, () => ({ vote: next === 0 ? undefined : next }))
    try {
      await api(`/api/messages/${m.dbId}/vote`, { method: "POST", body: JSON.stringify({ vote: next }) })
    } catch (e: any) {
      patch(m.id, () => ({ vote: prev }))
      setErr(e.message || "反馈保存失败")
    }
  }

  function copy(text: string, msgId?: string) {
    void copyText(text).then((ok) => {
      if (!ok || !msgId) return
      setCopiedId(msgId)
      setTimeout(() => setCopiedId((cur) => (cur === msgId ? null : cur)), 1600)
    })
  }

  function speak(m: Msg) {
    if (!("speechSynthesis" in window)) {
      setErr("当前浏览器不支持朗读")
      return
    }
    if (speakingId === m.id) {
      window.speechSynthesis.cancel()
      setSpeakingId(null)
      return
    }
    window.speechSynthesis.cancel()
    const u = new SpeechSynthesisUtterance(splitOptions(m.content).body)
    u.lang = "zh-CN"
    u.onend = () => setSpeakingId(null)
    u.onerror = () => setSpeakingId(null)
    setSpeakingId(m.id)
    window.speechSynthesis.speak(u)
  }

  async function doShare() {
    if (!sessionId) return
    try {
      const d = await api<{ share: { id: string; path: string; has_password: boolean; expires_at: number } }>(`/api/sessions/${sessionId}/share`, { method: "POST", body: JSON.stringify({ ttl_hours: shareTtl, password: sharePwd.trim() }) })
      const url = window.location.origin + d.share.path
      setSharedId(d.share.id)
      setSharedHasPwd(!!d.share.has_password)
      setSharedExpires(d.share.expires_at || 0)
      // 保留设置区，直接展示当前分享地址，自动复制失败时用户也能看到/手动复制
      setShareOptsOpen(true)
      const ok = await copyText(url)
      setShareMsg(ok ? (sharePwd.trim() ? "分享链接已复制（已设访问密码）" : "分享链接已复制") : "分享已生成，但浏览器未允许自动复制；请点上方「复制链接」重试")
      setTimeout(() => setShareMsg(""), 3200)
    } catch (e: any) {
      setErr(e.message)
    }
  }

  async function copyShareLink() {
    if (!sharedId) return
    const url = window.location.origin + "/s/" + sharedId
    const ok = await copyText(url)
    if (ok) {
      setShareMsg("分享链接已复制" + (sharedHasPwd ? "（已设访问密码）" : ""))
      setTimeout(() => setShareMsg(""), 2400)
      return
    }
    setShareMsg("")
    await uiPrompt({ title: "复制分享链接", description: "浏览器没有允许自动复制，请手动复制下面这段链接发给对方。", defaultValue: url, placeholder: "分享链接", confirmText: "知道了" })
  }

  async function revokeShare() {
    if (!sharedId) return
    try {
      await api(`/api/shares/${sharedId}`, { method: "DELETE" })
      setSharedId(null); setSharedHasPwd(false); setSharedExpires(0)
      setShareMsg("已撤销分享")
      setTimeout(() => setShareMsg(""), 2000)
    } catch (e: any) {
      setErr(e.message)
    }
  }

  function exportMd() {
    const modelOf = (id?: string) => (id ? modelName(id) : "")
    const lines: string[] = ["# " + (title || "Badseed 对话"), ""]
    for (const m of messages) {
      if (m.role === "user") lines.push("**我**", "", m.content, "")
      else if (m.content) lines.push(`**Badseed${m.model ? "（" + modelOf(m.model) + "）" : ""}**`, "", splitOptions(m.content).body, "")
    }
    downloadText(lines.join("\n"), (title || "badseed-chat") + ".md")
  }

  async function saveAnswerAsNote(m: Msg) {
    if (!m?.content) return
    try {
      await api("/api/notes", { method: "POST", body: JSON.stringify({ title: (title || "对话") + " 的回答", content: splitOptions(m.content).body, session_id: sessionId, message_id: m.dbId || 0 }) })
      notify("已存入笔记，可在侧栏「笔记」里查看")
    } catch (e: any) { setErr(e.message) }
  }

  const hasMsgs = messages.length > 0
  const lastAssistant = [...messages].reverse().find((m) => m.role === "assistant" && !!m.content && !m.streaming)
  const lastUser = [...messages].reverse().find((m) => m.role === "user")
  const seedStats: ContextStat[] = []
  if (hasMsgs) {
    const asked = messages.filter((m) => m.role === "user").length
    const attachments = messages.reduce((n, m) => n + (m.attachments?.length || 0), 0)
    const kbHits = messages.reduce((n, m) => n + (m.kb?.length || 0), 0)
    const kbNames = Array.from(new Set(messages.flatMap((m) => (m.kb || []).map((k) => k.name))))
    const sourceCount = messages.reduce((n, m) => n + (m.sources?.length || 0), 0)
    seedStats.push({ label: "对话", value: `${asked} 问`, title: `本会话共 ${asked} 次提问` })
    if (attachments > 0) seedStats.push({ label: "附件", value: `${attachments} 个` })
    if (kbHits > 0) seedStats.push({ label: "资料", value: `${kbHits} 段${kbNames.length ? " · " + kbNames.slice(0, 2).join("、") + (kbNames.length > 2 ? " 等" : "") : ""}`, title: "回答引用的资料库片段，点开回答下的资料引用可核验原文" })
    if (sourceCount > 0) seedStats.push({ label: "网页", value: `${sourceCount} 个来源` })
    if (lastAssistant?.model) seedStats.push({ label: "模型", value: shortModelName(lastAssistant.model), title: "最近一次回答使用的模型" })
  }
  function seedToWorkspace() {
    if (!onOpenWorkspaceTemplate) return
    const q = (lastUser?.content || "").slice(0, 600)
    const a = splitOptions(lastAssistant?.content || "").body.slice(0, 1600)
    const prompt = `请基于下面这段对话继续完成任务，先检查当前工作区文件与已完成内容，不要重复已经做过的工作。\n\n【之前的问题】\n${q || "（见对话）"}\n\n【已有回答】\n${a || "（暂无回答）"}\n\n【接下来要做】\n`
    onOpenWorkspaceTemplate(prompt)
  }
  const seedActions: ContextAction[] = hasMsgs ? [
    { label: "存为笔记", onClick: () => { if (lastAssistant) void saveAnswerAsNote(lastAssistant) }, disabled: !lastAssistant, title: "把最近一次回答存进笔记，后续可继续编辑" },
    { label: "去工作区继续", onClick: seedToWorkspace, disabled: !onOpenWorkspaceTemplate, title: "带着这段对话的上下文进入工作区，接着做事并交付产物" },
    { label: "分享", onClick: () => setShareOptsOpen(true), title: "生成只读分享链接" },
    { label: "导出", onClick: exportMd, title: "导出为 Markdown 文件" },
  ] : []
  const platformModelCount = models.filter((m) => !m.mine).length
  const moreActive = [useKb, !!assistant, voiceMode, listening, web, workMode].filter(Boolean).length

  return (
    // eslint-disable-next-line jsx-a11y/no-static-element-interactions -- 拖放上传是上传按钮的补充，键盘用户走上传按钮 — 保留拖放
    <div className="chat" style={{ display: hidden ? "none" : "flex" }}
      onDragOver={(e) => { if (e.dataTransfer?.types?.includes("Files")) { e.preventDefault(); if (!dragOver) setDragOver(true) } }}
      onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setDragOver(false) }}
      onDrop={(e) => { e.preventDefault(); setDragOver(false); const files = Array.from(e.dataTransfer?.files || []); if (files.length) addFiles(files) }}
    >
      {dragOver && <div className="drop-hint">松手即可上传图片或文档</div>}
      <div className="chat-top">
        <button type="button" className="chat-top-back" onClick={() => onOpenMobileHome?.()} title="返回任务列表" aria-label="返回任务列表"><ArrowLeft size={19} aria-hidden="true" /></button>
        <button className="btn ghost small hist-m" onClick={openDrawer} title="历史对话"><IconSearch /></button>
        <div className="title">{hasMsgs ? title : "新对话"}</div>
        {platformModelCount > 0 && <div className="sub">{me.free_remaining > 0 ? `今日免费剩余 ${me.free_remaining} 条` : `余额 ¥${me.balance_yuan.toFixed(2)}`}</div>}
        {shareMsg && <span className="small share-toast" style={{ color: "var(--accent)" }}>{shareMsg}</span>}
        <div className="chat-top-actions">
          {hasMsgs && (
            <>
              <button className="btn ghost small" onClick={() => setShareOptsOpen((v) => !v)} title={sharedId ? "管理只读分享链接" : "生成只读分享链接"}><IconShare /><span className="lbl">分享</span></button>
              {sharedId && <button className="btn ghost small" onClick={copyShareLink} title="复制当前分享链接"><IconCopy /><span className="lbl">复制链接</span></button>}
              {sharedId && <button className="btn ghost small" onClick={revokeShare} title="撤销分享">撤销</button>}
              <button className="btn ghost small" onClick={exportMd} title="导出为 Markdown"><IconDownload /><span className="lbl">导出</span></button>
            </>
          )}
          {onOpenCompare && <button className="btn ghost small" onClick={onOpenCompare} title="多模型对比"><IconColumns /><span className="lbl">对比</span></button>}
          <button className="btn ghost small" onClick={() => onOpenAgentTask?.("")} title="在完整工作区打开"><IconTerminal /><span className="lbl">工作区</span></button>
        </div>
        <button type="button" className="chat-theme-toggle" onClick={toggleChatTheme} title={chatTheme === "dark" ? "切换到浅色" : "切换到深色"} aria-label={chatTheme === "dark" ? "切换到浅色" : "切换到深色"}>
          {chatTheme === "dark" ? <Sun size={17} aria-hidden="true" /> : <Moon size={17} aria-hidden="true" />}
        </button>
      </div>
      <div className="chat-mobile-context">
        <span className="chat-mobile-project" title={projectName || "主工作区"}><IconFolder size={14} aria-hidden="true" /><span>{projectName || "主工作区"}</span></span>
        <span className="chat-mobile-context-sep" aria-hidden="true">/</span>
        <span className="chat-mobile-context-task">{hasMsgs ? title : "新对话"}</span>
        <button type="button" className="chat-mobile-workspace-btn" onClick={() => onOpenAgentTask?.("")} title="在完整工作区打开"><IconTerminal size={14} aria-hidden="true" /><span>工作区</span></button>
      </div>

      {offlineReading && (
        <div className="offline-read-banner" role="status">
          当前离线，正在查看本机缓存的最近对话；联网后会自动恢复正常记录，也可以继续发送。
        </div>
      )}

      {shareOptsOpen && (
        <div className="row" style={{ margin: "8px 16px 0", padding: 10, background: "var(--bg)", borderRadius: 10 }}>
          {sharedId && (
            <div className="share-current small">
              当前已分享：<span className="mono">/s/{sharedId}</span>
              {sharedHasPwd ? " · 有访问密码" : ""}
              {sharedExpires > 0 ? ` · 到期 ${new Date(sharedExpires * 1000).toLocaleDateString("zh-CN")}` : " · 永久有效"}
              <span className="muted">（重新生成会更新现有链接的设置）</span>
            </div>
          )}
          <span className="small muted">有效期</span>
          <select className="input" style={{ width: 110 }} value={shareTtl} onChange={(e) => setShareTtl(Number(e.target.value))}>
            <option value={0}>永久</option><option value={24}>1 天</option><option value={168}>7 天</option><option value={720}>30 天</option>
          </select>
          <input className="input" style={{ width: 150 }} placeholder="访问密码（可选）" value={sharePwd} onChange={(e) => setSharePwd(e.target.value)} />
          <button className="btn primary small" onClick={doShare}>生成并复制链接</button>
          <button className="btn ghost small" onClick={() => setShareOptsOpen(false)}>取消</button>
        </div>
      )}
      {hasMsgs && <ContextBar stats={seedStats} actions={seedActions} hint="对话工具 · 存为笔记 / 分享 / 导出" storageKey="bs_chat_context_open" />}
      {toolNote && <div className="small muted tool-note"><Wrench size={13} aria-hidden="true" /> 已调用工具：{toolNote}</div>}
      {selQuote && (
        <div className="sel-quote-bar" role="toolbar" aria-label="选中文本操作" style={{ left: selQuote.x, top: selQuote.y }}>
          <button type="button" onMouseDown={(e) => e.preventDefault()} onClick={quoteSelection} title="把选中的文字作为引用放入输入框">引用回复</button>
          <button type="button" onMouseDown={(e) => e.preventDefault()} onClick={() => { void copyText(selQuote.text); setSelQuote(null); try { window.getSelection()?.removeAllRanges() } catch { /* 忽略 */ } }}>复制</button>
        </div>
      )}
      {workPanel && !workPanel.open && (
        <div className="work-panel-reopen" role="status">
          <span>工作区任务已提交：{workPanel.prompt.slice(0, 36)}{workPanel.prompt.length > 36 ? "…" : ""}</span>
          <button type="button" className="btn small" onClick={() => setWorkPanel({ ...workPanel, open: true })}>查看进度</button>
        </div>
      )}
      {workPanel?.open && (
        <WorkPanel
          sessionId={workPanel.sessionId}
          prompt={workPanel.prompt}
          onClose={() => setWorkPanel((cur) => (cur ? { ...cur, open: false } : cur))}
          onOpenAgent={(sid) => { setWorkPanel(null); onOpenAgentTask?.(sid) }}
        />
      )}
      {!hasMsgs ? (
        <div className="home">
          <div className="home-inner">
            <div className="home-greet">
              <div className="home-watermark" aria-hidden="true"><BrandMark size={360} /></div>
              <p className="home-greeting">{zcodeGreeting(new Date().getHours())}</p>
            </div>
            {renderComposer()}
            <div className="suggestions-head">
              <span className="small">不知道从哪说起？点一句试试</span>
              <button type="button" className="suggestions-refresh" title="换一组示例" onClick={() => setSugIdx((i) => (i + 1) % SUGGESTION_SETS.length)}>
                <IconRefresh size={12} /> 换一批
              </button>
            </div>
            <div className="suggestions">
              {SUGGESTION_SETS[sugIdx].map((s) => (
                <button key={s} className="suggestion" onClick={() => { setInput(s); setTimeout(() => { taRef.current?.focus(); autosize() }, 0) }}>{s}</button>
              ))}
            </div>
            {!me.is_guest && (
              <div className="home-templates" aria-label="快捷模板">
                <span className="home-templates-lbl">模板</span>
                <button type="button" className="home-template" onClick={() => { setInput(RESEARCH_TEMPLATE); setWorkMode(false); setTimeout(() => { taRef.current?.focus(); autosize() }, 0) }} title="把资料调研模板填入输入框，改好主题后发送"><IconSearch size={14} /> 资料调研</button>
                {onOpenWorkspaceTemplate && <button type="button" className="home-template" onClick={() => onOpenWorkspaceTemplate(CHECKUP_TEMPLATE)} title="带着项目体检模板进入工作区，由智能体检查当前项目并产出报告"><IconTerminal size={14} /> 项目体检</button>}
              </div>
            )}
            <div className="home-keys">Enter 发送 · Shift+Enter 换行 · @ 引用文件 · $ 调用技能 · Ctrl/⌘ K 搜索 · / 快捷指令</div>
            {err && <div className="error-bar" role="alert">{err}</div>}
          </div>

        </div>
      ) : (
        <>
          {/* eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- 选中回答文本后弹出引用/复制工具条 */}
          <div className="chat-scroll" role="log" aria-label="对话消息" ref={scrollRef} onScroll={() => { onChatScroll(); setSelQuote(null) }} onMouseUp={captureSelection}>
            <div className="chat-col">
              {hiddenMessageCount > 0 && (
                <div className="chat-window-more">
                  <button type="button" className="btn ghost small" onClick={() => setVisibleCount((n) => n + 80)}>
                    加载更早的消息（还有 {hiddenMessageCount} 条）
                  </button>
                  <span className="small muted">当前显示最近 {visibleMessages.length} / {messages.length} 条，避免长对话卡顿</span>
                </div>
              )}
              {visibleMessages.map((m) =>
                m.role === "user" ? (
                  <div key={m.id} id={m.dbId ? "m-" + m.dbId : undefined} className="msg user">
                    {editingMsg === m.id ? (
                      <div className="edit-msg">
                        <textarea
                          autoFocus
                          value={editMsgText}
                          placeholder={m.attachments?.length ? "补充文字说明（可选）" : "修改消息内容"}
                          onChange={(e) => setEditMsgText(e.target.value)}
                          onKeyDown={(e) => {
                            if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); void saveEditMsg(m) }
                            if (e.key === "Escape") setEditingMsg(null)
                          }}
                        />
                        <div className="edit-msg-foot">
                          <span className="small muted">保存后会从这条开始重新回答，后面的内容会被替换</span>
                          <button className="btn small ghost" onClick={() => setEditingMsg(null)} disabled={editBusy}>取消</button>
                          <button className="btn small primary" onClick={() => void saveEditMsg(m)} disabled={editBusy || (!editMsgText.trim() && !(m.attachments?.length))}>
                            {editBusy ? "发送中…" : "保存并重发"}
                          </button>
                        </div>
                      </div>
                    ) : (
                      <>
                        {!!m.attachments?.length && (
                          <div className="msg-attachments">
                            {m.attachments.map((a, i) => a.kind === "image" ? (
                              <button key={a.id || i} className="msg-attach-img" onClick={() => window.open(a.src || ("/api/files/" + a.id), "_blank", "noopener")} title="查看大图">
                                <img src={a.src || ("/api/files/" + a.id)} alt={a.name || "图片"} loading="lazy" decoding="async" />
                              </button>
                            ) : (
                              <a key={a.id || i} className="msg-attach-doc" href={"/api/files/" + a.id} target="_blank" rel="noreferrer" title="下载/查看文件"><FileText size={13} aria-hidden="true" /> {a.name}</a>
                            ))}
                          </div>
                        )}
                        <div className="bubble-wrap">
                          {!hideAttachmentPlaceholder(m) && !!m.content && <div className="bubble">{m.content}</div>}
                          {!sending && m.dbId && (
                            <button className="msg-edit" onClick={() => startEditMsg(m)} title="编辑并重发">
                              <IconPencil size={13} />
                            </button>
                          )}
                        </div>
                      </>
                    )}
                  </div>
                ) : (
                  <div key={m.id} id={m.dbId ? "m-" + m.dbId : undefined} className={`msg assistant${m.streaming ? " is-streaming" : ""}`}>
                    <div className="msg-head">
                      <BrandMark size={26} className="brand-mark-sm" />
                      <span>Badseed</span>
                      {m.modelName && <span className="badge accent">{m.modelName}</span>}
                    </div>
                    {!m.streaming && (m.modelName || m.intent?.label) && (
                      <details className="model-why">
                        <summary>模型与判断依据</summary>
                        <div className="model-why-body">
                          {m.modelName && <div><b>本次模型</b><span>{m.modelName}</span></div>}
                          {m.modelName && modelSourceById(m.model) && <div><b>模型来源</b><span>{modelSourceById(m.model)}</span></div>}
                          {m.intent?.label && <div><b>任务判断</b><span>{m.intent.label}{m.intent.source === "auto" ? " · 自动判断" : ""}</span></div>}
                          {(!!m.kb?.length || !!m.sources?.length || !!m.attachments?.length) && (
                            <div><b>参考内容</b><span>{[m.attachments?.length ? `${m.attachments.length} 个附件` : "", m.kb?.length ? `${m.kb.length} 段资料` : "", m.sources?.length ? `${m.sources.length} 个网页来源` : ""].filter(Boolean).join(" · ")}</span></div>
                          )}
                          <p>自动选择会优先用健康且适配当前任务（看图、联网、写作等）的模型；某个模型不可用时会自动冷却并换下一个，不需要你手动重试。</p>
                        </div>
                      </details>
                    )}
                    {!!m.reasoning && (
                      <details className="think" open={!!m.streaming && !m.content}>
                        <summary>{m.streaming && !m.content ? "正在深度思考…" : m.thoughtMs ? `已思考 ${(m.thoughtMs / 1000).toFixed(1)} 秒` : (m.streaming ? "思考过程" : "查看思考过程")}</summary>
                        <div className="think-body">{m.reasoning}</div>
                      </details>
                    )}
                    {m.content ? (
                      <div className={`body ${m.streaming ? "streaming" : ""}`}>
                        <Markdown text={splitOptions(m.content).body} />
                        {m.streaming ? null : (() => {
                          const opts = splitOptions(m.content).options
                          return opts.length > 0 ? (
                            <div className="ask-options">
                              {opts.map((o) => (
                                <button key={o} className="ask-chip" onClick={() => { setInput(o); setTimeout(() => { taRef.current?.focus(); autosize() }, 0) }}>{o}</button>
                              ))}
                            </div>
                          ) : null
                        })()}
                      </div>
                    ) : m.streaming ? (
                      <div className="thinking-indicator" role="status" aria-label={m.imagePending ? "正在生成图片" : "正在思考"}>
                        <span className="thinking-orb" aria-hidden="true" />
                        <span>{m.imagePending ? "正在生成图片" : "正在思考"}</span>
                        <span className="thinking-dots" aria-hidden="true"><i /><i /><i /></span>
                      </div>
                    ) : null}
                    {m.stopped && !m.streaming && (
                      <div className="msg-stopped" role="status">
                        <span>已停止生成</span>
                        {m.content ? (
                          <button className="btn small" onClick={() => void send("继续")} disabled={sending}>继续写</button>
                        ) : (
                          <button className="btn small" onClick={() => void regenerate(m.id)} disabled={m.busyRegen || editBusy}>重试</button>
                        )}
                      </div>
                    )}
                    {m.error && (
                      <div className="msg-error" role="alert">
                        <span>{m.error}</span>
                        <div className="msg-error-actions">
                          {m.content ? (
                            <button className="btn small" onClick={() => void send("继续")} disabled={sending}>继续写</button>
                          ) : (
                            <button className="btn small" onClick={() => void regenerate(m.id)} disabled={m.busyRegen || editBusy}>重试</button>
                          )}
                        </div>
                      </div>
                    )}
                    {m.context?.compacted && (
                      <div className="context-note" title="较早的对话已压缩成结构化摘要并继续保留在上下文中，最近对话保持原文。">
                        已整理较早对话 · 保留最近 {m.context.kept} 条
                      </div>
                    )}
                    {m.intent && (m.intent.primary !== "chat" || m.intent.auto_web || m.intent.auto_files || m.intent.ambiguous || m.intent.was_incomplete || m.intent.is_followup || (m.intent.subtasks?.length || 0) > 1) && (
                      <>
                        <div className={`intent-note ${m.intent.ambiguous ? "warn" : ""}`} title={m.intent.signals?.length ? "识别依据：" + m.intent.signals.join("；") : undefined}>
                          <span className="intent-main">意图 · {m.intent.label}</span>
                          {m.intent.is_followup && <span className="intent-follow" title="结合上一轮对话理解了你的指代">延续上文</span>}
                          {m.intent.auto_web && <span>自动联网</span>}
                          {m.intent.auto_files && <span>自动查资料</span>}
                          {m.intent.ambiguous && <span>需补充信息</span>}
                          {(m.intent.subtasks?.length || 0) > 1 && <span title={m.intent.subtasks!.map((t, i) => `${i + 1}. ${t.goal}`).join("\n")}>拆成 {m.intent.subtasks!.length} 步</span>}
                        </div>
                        {m.intent.was_incomplete && !m.intent.ambiguous && m.intent.normalized && (
                          <div className="intent-completed" title={m.intent.completion_notes?.length ? "补全说明：" + m.intent.completion_notes.join("；") : "按日常惯例补全了省略信息"}>
                            <span>已按惯例补全</span>
                            <span className="intent-completed-text">{m.intent.normalized}</span>
                          </div>
                        )}
                      </>
                    )}
                    {!!m.kb?.length && (
                      <details className="kb-used" open={m.kb.every((k) => k.source_type === "file" && (k.offset || 0) === 0) && m.kb.length <= 3}>
                        <summary><BookOpen size={14} aria-hidden="true" /> 引用了资料库里的 {m.kb.length} 段内容：{Array.from(new Set(m.kb.map((k) => (k.source_type === "note" ? "笔记：" : "") + k.name))).join("、")}</summary>
                        {m.kb.map((k, i) => (
                          <button className="kb-hit kb-link" key={i} onClick={() => {
                            if (k.source_type === "note") {
                              window.location.href = "/library?tab=notes&note=" + encodeURIComponent(String(k.note_id || "")) + "&sq=" + encodeURIComponent(k.name || "")
                            } else if (k.source_type === "memory") {
                              window.location.href = "/library?tab=memory&sq=" + encodeURIComponent((k.snippet || k.name || "").slice(0, 40))
                            } else {
                              window.location.href = "/library?tab=files&focus=" + encodeURIComponent(k.file_id || "") + "&offset=" + (k.offset || 0) + "&snippet=" + encodeURIComponent((k.snippet || "").slice(0, 240))
                            }
                          }} title="打开原文并高亮这段">
                            <div className="kb-name">{k.source_type === "note" ? "笔记《" + k.name + "》" : "《" + k.name + "》"} <span className="small muted">点击看原文 ›</span></div>
                            <div className="kb-snip">{k.snippet}</div>
                          </button>
                        ))}
                      </details>
                    )}
                    {m.webStatus && (
                      <div className={`web-status ${m.webStatus.state === "searching" ? "searching" : m.webStatus.ok ? "" : "warn"}`}>
                        <IconGlobe size={13} aria-hidden="true" />
                        {m.webStatus.state === "searching"
                          ? (m.webStatus.message || "正在联网查找网页…")
                          : m.webStatus.ok
                            ? `已联网检索，参考了 ${m.webStatus.count || 0} 个网页`
                            : (m.webStatus.message || "联网搜索没有返回结果，本次回答主要依据已有知识。")}
                      </div>
                    )}
                    {!!m.sources?.length && (
                      <div className="sources">
                        <div className="sources-title">来源</div>
                        {m.sources.map((s) => (
                          <a key={s.index} className="source" href={s.url} target="_blank" rel="noreferrer noopener">
                            <span className="idx">[{s.index}]</span>
                            <span style={{ minWidth: 0 }}>
                              <div className="t">{s.title}</div>
                              <div className="u">{s.url}</div>
                            </span>
                          </a>
                        ))}
                      </div>
                    )}
                    {!m.streaming && !!(m.versions && m.versions > 0) && (
                      <div className="version-bar">
                        <button onClick={() => void switchVersion(m.id, -1)} disabled={m.busyRegen} title="切换到上一个回答版本">‹ 上一版</button>
                        <span>{m.versionIndex && m.versionTotal ? `第 ${m.versionIndex} / ${m.versionTotal} 版` : `共 ${1 + (m.versions || 0)} 个回答版本`}</span>
                        <button onClick={() => void switchVersion(m.id, 1)} disabled={m.busyRegen} title="切换到下一个回答版本">下一版 ›</button>
                      </div>
                    )}
                    {!m.streaming && (m.content || m.error) && (
                      <div className="msg-actions">
                        {!!m.content && (
                          <button onClick={() => copy(splitOptions(m.content).body, m.id)} title="复制" aria-label="复制回答">
                            <IconCopy /> <span className="act-lbl">{copiedId === m.id ? "已复制" : "复制"}</span>
                          </button>
                        )}
                        {!!m.content && (
                          <button className={speakingId === m.id ? "on" : ""} onClick={() => speak(m)} title="朗读" aria-label="朗读回答">
                            <IconVolume /> <span className="act-lbl">{speakingId === m.id ? "停止" : "朗读"}</span>
                          </button>
                        )}
                        <button onClick={() => regenerate(m.id)} disabled={m.busyRegen} title="重新生成（旧回答会保留，可切换）" aria-label="重新回答"><IconRefresh /> <span className="act-lbl">{m.busyRegen ? "生成中…" : "重答"}</span></button>
                        {sessionId && m.dbId && <button onClick={() => void branchAt(m)} title="从这里分出一条新对话，原对话保留" aria-label="分支对话"><IconShare /> <span className="act-lbl">分支</span></button>}
                        <button onClick={() => void saveAnswerAsNote(m)} title="把这回答存成笔记" aria-label="存为笔记"><IconPencil size={14} /> <span className="act-lbl">存笔记</span></button>
                        <button onClick={async () => { try { await api("/api/files/generate", { method: "POST", body: JSON.stringify({ kind: "pdf", title: (title || "对话") + " 的回答", content: splitOptions(m.content).body, session_id: sessionId }) }); notify("PDF 已生成到我的文件，可到「文件」下载") } catch (e: any) { setErr(e.message || "PDF 导出失败") } }} title="把这回答导出为 PDF" aria-label="导出为 PDF"><IconDownload size={14} /> <span className="act-lbl">导出PDF</span></button>
                        <button className={m.vote === 1 ? "on" : ""} onClick={() => void voteMsg(m, 1)} title="有帮助"><IconThumbUp /></button>
                        <button className={m.vote === -1 ? "on" : ""} onClick={() => void voteMsg(m, -1)} title="没帮助"><IconThumbDown /></button>
                      </div>
                    )}
                  </div>
                ),
              )}
              {toolConfirms.map((c) => (
                <div className="tool-confirm" key={c.id}>
                  <div><b>需要你确认：</b>{c.summary}</div>
                  {c.status === "pending" ? (
                    <div className="row" style={{ marginTop: 6 }}>
                      <button className="btn primary small" onClick={async () => { try { const r = await api<{ result: string }>(`/api/tool-actions/${c.id}/confirm`, { method: "POST" }); setToolConfirms((p) => p.map((x) => x.id === c.id ? { ...x, status: "done" } : x)); notify(r.result || "已完成") } catch (e: any) { setErr(e.message) } }}>确认执行</button>
                      <button className="btn ghost small" onClick={async () => { try { await api(`/api/tool-actions/${c.id}/reject`, { method: "POST" }); setToolConfirms((p) => p.map((x) => x.id === c.id ? { ...x, status: "rejected" } : x)) } catch { /* 忽略 */ } }}>取消</button>
                    </div>
                  ) : <span className="small muted">{c.status === "done" ? "已确认执行" : "已取消"}</span>}
                </div>
              ))}
            </div>
          </div>
          {!atBottom && (
            <button className="to-bottom" onClick={scrollToBottom} title="回到最新消息">↓ 回到底部</button>
          )}
          {notice && <div className="toast" role="status">{notice}</div>}
          <div className="chat-bottom">
            {renderComposer()}
            {err && <div className="error-bar" role="alert">{err}</div>}
          </div>
        </>
      )}

      {drawer && (
        <>
          <div className="drawer-mask" role="presentation" onClick={() => closeDrawer()} />
          <div className="drawer">
            <div className="drawer-head">
              <input ref={searchRef} className="input" placeholder="搜标题和全部消息…" title="搜索标题和全部消息（Ctrl/⌘ + K）" value={q}
                onChange={(e) => { setQ(e.target.value); void loadSessions(e.target.value) }} />
              <button className="btn ghost small" onClick={() => newChat()} title="开始新对话" aria-label="开始新对话"><IconPlus size={14} /> 新对话</button>
              <button className="btn ghost small" onClick={() => { setSelMode((v) => !v); setSelected(new Set()) }} title="批量管理">{selMode ? "完成" : "批量"}</button>
              <button className="btn ghost small" onClick={() => closeDrawer()} aria-label="关闭历史记录"><IconClose /></button>
            </div>
            <div className="drawer-hint">Ctrl/⌘ + K 搜索 · Esc 关闭 · / 聚焦输入</div>
            <div className="drawer-tabs">
              <button className={`chip small ${sessView === "active" ? "on" : ""}`} onClick={() => { setSessView("active"); void loadSessions(q, "active", tagFilter) }}>对话</button>
              <button className={`chip small ${sessView === "archived" ? "on" : ""}`} onClick={() => { setSessView("archived"); void loadSessions(q, "archived", tagFilter) }}>已归档</button>
              {tagList.map((t) => (
                <button key={t} className={`chip small ${tagFilter === t ? "on" : ""}`} onClick={() => { const next = tagFilter === t ? "" : t; setTagFilter(next); void loadSessions(q, sessView, next) }}>#{t}</button>
              ))}
              {tagFilter && <button className="chip small ghost" onClick={() => { setTagFilter(""); void loadSessions(q, sessView, "") }}>清除标签</button>}
            </div>
            {q.trim().length >= 2 && hitItems.length > 0 && (
              <div className="hit-list">
                <div className="hit-title">消息命中 {hitItems.length} 条</div>
                {hitItems.slice(0, 8).map((h) => (
                  <button key={h.message_id} className="hit-item" onClick={() => void openSession(h.session_id, h.message_id)}>
                    <span className="hit-meta">{h.role === "user" ? "你" : "Badseed"} · {h.session_title}</span>
                    <span className="hit-snip">{h.snippet}</span>
                  </button>
                ))}
              </div>
            )}
            {(globalFeatures.length > 0 || globalFiles.length > 0) && (
              <div className="hit-list">
                {globalFeatures.length > 0 && (<><div className="hit-title">功能入口</div>{globalFeatures.slice(0, 5).map((f) => (
                  <button key={f.path} className="hit-item" onClick={() => { setDrawer(false); window.location.href = f.path }}><span className="hit-meta">{f.icon} {f.name}</span><span className="hit-snip">{f.path}</span></button>
                ))}</>)}
                {globalFiles.length > 0 && (<><div className="hit-title">文件</div>{globalFiles.slice(0, 5).map((f) => (
                  <button key={f.id} className="hit-item" onClick={() => { setDrawer(false); window.location.href = "/library?tab=files&focus=" + encodeURIComponent(f.id) }}><span className="hit-meta"><FileText size={12} aria-hidden="true" /> {f.name}{f.folder ? " · " + f.folder : ""}</span><span className="hit-snip">{f.tags || f.kind}</span></button>
                ))}</>)}
              </div>
            )}
            <div className="drawer-list">
              {sessions.length === 0 && <div className="empty">{sessView === "archived" ? "还没有归档的对话" : "还没有对话"}</div>}
              {sessions.map((s) => (
                <div key={s.id} role="button" tabIndex={0} className={`sess-item ${sessionId === s.id ? "on" : ""}`}
                  onClick={() => { if (selMode) { setSelected((prev) => { const n = new Set(prev); if (n.has(s.id)) n.delete(s.id); else n.add(s.id); return n }) } else if (editId !== s.id) void openSession(s.id) }}
                  onKeyDown={(e) => { if (e.target === e.currentTarget && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); e.currentTarget.click() } }}>
                  {selMode && <input type="checkbox" checked={selected.has(s.id)} readOnly style={{ marginRight: 6 }} />}
                  {editId === s.id ? (
                    <input
                      className="input sess-edit"
                      autoFocus
                      value={editTitle}
                      onChange={(e) => setEditTitle(e.target.value)}
                      onClick={(e) => e.stopPropagation()}
                      onBlur={() => renameSession(s.id)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter") renameSession(s.id)
                        if (e.key === "Escape") setEditId(null)
                      }}
                    />
                  ) : (
                    <span className="t">{s.title || "新对话"}</span>
                  )}
                  {s.pinned && <span className="pin-tag">置顶</span>}
                  {(s.tags || "").split(",").filter(Boolean).slice(0, 2).map((t) => (
                    <span key={t} className="tag-tag">#{t}</span>
                  ))}
                  <span className="d">{relTime(s.updated_at)}</span>
                  <div className={`sess-actions ${sessMoreId === s.id ? "open" : ""}`}>
                    <button
                      type="button"
                      className="x sess-more-btn"
                      onClick={(e) => { e.stopPropagation(); setSessMoreId((cur) => (cur === s.id ? null : s.id)) }}
                      title="更多操作"
                      aria-label="更多操作"
                      aria-expanded={sessMoreId === s.id}
                    ><MoreHorizontal size={15} /></button>
                    <div className="sess-act-inner">
                      <button className={`x ${s.pinned ? "on" : ""}`} data-label={s.pinned ? "取消置顶" : "置顶"} onClick={(e) => void togglePin(s, e)} title={s.pinned ? "取消置顶" : "置顶"} aria-label={s.pinned ? "取消置顶" : "置顶"}><IconPin size={14} /></button>
                      <button className="x x-text" onClick={(e) => void editTags(s, e)} title="编辑标签" aria-label="编辑标签"><span className="tag-hash">#</span><span className="x-text-long">标签</span></button>
                      <button className="x x-text" onClick={(e) => void toggleArchive(s, e)} title={s.archived ? "恢复到对话列表" : "归档（从对话列表收起）"} aria-label={s.archived ? "恢复" : "归档"}>{s.archived ? "恢复" : "归档"}</button>
                      <button className="x" data-label="重命名" onClick={(e) => { e.stopPropagation(); setEditId(s.id); setEditTitle(s.title || "") }} title="重命名" aria-label="重命名"><IconPencil size={14} /></button>
                      <button className="x danger" data-label="删除" onClick={(e) => removeSession(s.id, e)} title="删除" aria-label="删除"><IconTrash size={14} /></button>
                    </div>
                  </div>
                </div>
              ))}
            </div>
            {selMode && (
              <div className="row" style={{ padding: 10, borderTop: "1px solid var(--line)" }}>
                <span className="small muted">已选 {selected.size} 个</span>
                <button className="btn small" onClick={() => { setSelected(new Set(sessions.map((x) => x.id))) }}>全选</button>
                <button className="btn small danger" disabled={!selected.size} onClick={() => void batchDelete()}>删除选中</button>
              </div>
            )}
          </div>
        </>
      )}

      <input ref={fileRef} type="file" accept="image/*,.pdf,.docx,.doc,.pptx,.xlsx,.csv,.txt,.md" multiple style={{ display: "none" }} onChange={onPickImages} />
    </div>
  )

  async function polishText(mode: string) {
    const src = input.trim()
    if (!src || polishBusy) return
    const label = POLISH_MODES.find((x) => x.id === mode)?.label || "润色"
    setPolishBusy(mode)
    setPolishOpenClose()
    setErr("")
    try {
      const r = await api<{ text: string }>("/api/polish", { method: "POST", body: JSON.stringify({ text: input, mode, model: model === "auto" ? "" : model }) })
      const next = (r.text || "").trim()
      if (!next) throw new Error("模型没有返回润色结果，请重试")
      setPolishPrev(input)
      setInput(next)
      setPolishNote(label)
      setTimeout(() => { taRef.current?.focus(); autosize() }, 0)
    } catch (e: any) {
      setErr(e.message || "润色失败，请稍后重试")
    } finally {
      setPolishBusy("")
    }
  }
  function setPolishOpenClose() { setMenu(null) }
  function undoPolish() {
    if (polishPrev === null) return
    setInput(polishPrev)
    setPolishPrev(null)
    setPolishNote("")
    setTimeout(() => { taRef.current?.focus(); autosize() }, 0)
  }

  function renderOutbox() {
    const cur = outbox.filter((q) => !q.sessionId || q.sessionId === sessionId)
    if (!cur.length) return null
    const onlineNow = typeof navigator === "undefined" || navigator.onLine
    return (
      <div className="outbox-bar" role="status" aria-live="polite">
        <div className="outbox-head">
          <b>待发送 {cur.length} 条</b>
          <span className="small muted">{outboxPaused ? "上次发送未成功，消息已保留" : onlineNow ? "正在自动发出…" : "当前离线，恢复联网后自动发出"}</span>
          {outboxPaused && (
            <button type="button" className="btn small ghost" onClick={() => { setOutboxPaused(false); setOnlineTick((n) => n + 1) }}>重试发送</button>
          )}
        </div>
        <div className="outbox-list">
          {cur.slice(0, 3).map((q) => (
            <div className="outbox-item" key={q.id}>
              <span className="outbox-text">{q.text}</span>
              <button type="button" className="x" aria-label="删除这条待发送消息" title="不发了" onClick={() => updateOutbox(outboxRef.current.filter((x) => x.id !== q.id))}>×</button>
            </div>
          ))}
          {cur.length > 3 && <div className="small muted">还有 {cur.length - 3} 条…</div>}
        </div>
      </div>
    )
  }

  function renderComposer() {
    if (offlineReading) {
      return (
        <div className="composer offline-composer">
          {renderOutbox()}
          <div className="offline-composer-note" role="status">当前离线阅读本机缓存的对话。联网后输入框和模型会自动恢复；已写的草稿会保留。</div>
        </div>
      )
    }
    return (
      <div className="composer" ref={composerRef}>
        {renderOutbox()}
        {models.length === 0 && (
          <div className="model-alert">
            <span>还没有可用模型。平台不内置模型，先到「设置 → 模型与能力」填上自己的接口地址和 Key，添加一个模型就能开始对话。</span>
            {onOpenSettings && <button className="btn small" onClick={onOpenSettings}>去添加模型</button>}
          </div>
        )}
        {models.length > 0 && models.every((m) => m.available === false) && !models.some((m) => m.mine) && (
          <div className="model-alert">
            <span>平台自带模型当前额度用完了。填上你自己的模型（接口地址 + Key）就能继续用，不花平台额度。</span>
            {onOpenSettings && <button className="btn small" onClick={onOpenSettings}>去添加</button>}
          </div>
        )}
        {voiceMode && (
          <div className={`voice-bar ${realtimeMode ? "realtime" : ""}`}>
            <span className={`voice-dot ${voiceState}`} />
            <div className="voice-main">
              <span className="voice-txt">
                {realtimeMode
                  ? (voiceState === "speaking" ? "实时语音 · 正在回答…（可直接打断）"
                    : voiceState === "thinking" ? "实时语音 · 正在理解…"
                    : "实时语音 · 正在听你说话…")
                  : (voiceState === "listening" ? "正在听你说话…（说完停顿一下会自动发送）"
                    : voiceState === "thinking" ? "正在思考并生成回答…"
                    : voiceState === "speaking" ? "正在朗读回答，读完会自动继续听…"
                    : "语音对话")}
              </span>
              {realtimeMode && rtTurns.length > 0 && (
                <div className="voice-transcript" aria-live="polite">
                  {rtTurns.slice(-2).map((t, i) => (
                    <div key={i} className={`voice-line ${t.role}`}><b>{t.role === "user" ? "你" : "Badseed"}</b><span>{t.content}</span></div>
                  ))}
                </div>
              )}
            </div>
            <button className="btn small ghost" onClick={() => stopVoiceCall()}>结束语音</button>
          </div>
        )}
        {runQueue.length > 0 && (
          <div className="run-queue" role="status" aria-live="polite">
            <div className="run-queue-head">
              <span className="run-queue-title">运行中排队 · {runQueue.length}</span>
              <span className="run-queue-hint">{sending ? "当前回答结束后自动发送" : "点发送下一条继续"}</span>
              <div className="run-queue-actions">
                {!sending && <button type="button" onClick={() => { const next = popQueue(); if (next) void send(next.text) }}>发送下一条</button>}
                <button type="button" onClick={() => { runQueueRef.current = []; setRunQueue([]) }}>清空</button>
              </div>
            </div>
            <div className="run-queue-list">
              {runQueue.map((q) => (
                <span className="run-queue-item" key={q.id} title={q.text}>
                  <span className="run-queue-text">{q.text}</span>
                  <button type="button" aria-label="移出排队" onClick={() => { const next = runQueueRef.current.filter((x) => x.id !== q.id); runQueueRef.current = next; setRunQueue(next) }}><IconClose size={11} /></button>
                </span>
              ))}
            </div>
          </div>
        )}
        {workMode && (
          <div className="work-opts" role="group" aria-label="工作区执行选项">
            <span className="work-opts-label">工作区执行</span>
            {([
              ["auto", "自动执行", "自动执行工具与写入；高风险操作仍会确认"],
              ["confirm", "执行前确认", "每次写文件/跑命令前都要你确认"],
              ["plan", "只读计划", "只读探索并给出计划，不修改文件"],
            ] as const).map(([id, label, tip]) => (
              <button key={id} type="button" className={`work-opt ${workPerm === id ? "on" : ""}`} title={tip} aria-pressed={workPerm === id} onClick={() => setWorkPerm(id)}>{label}</button>
            ))}
            <span className="work-opts-sep" aria-hidden="true" />
            <button type="button" className={`work-opt ${workGoal ? "on" : ""}`} aria-pressed={workGoal} title="目标模式：围绕需要持续完成的目标先拆待办，逐步执行并验收，未通过会继续修" onClick={() => setWorkGoal((v) => !v)}>{workGoal ? "目标模式 ✓" : "目标模式"}</button>
          </div>
        )}
        {(images.length > 0 || docs.length > 0) && (
          <div className="attachments">
            {docs.map((d) => (
              <div className="attach doc-chip" key={d.id} title={d.text_len > 0 ? `已读取正文 ${d.text_len} 字` : "该文件未能读取正文"}>
                <span className="doc-name"><FileText size={13} aria-hidden="true" /> {d.name}</span>
                <span className="doc-state">{d.text_len > 0 ? `${d.text_len} 字` : "无正文"}</span>
                <button onClick={() => setDocs((prev) => prev.filter((x) => x.id !== d.id))}><IconClose size={11} /></button>
              </div>
            ))}
            {images.map((src, i) => (
              <div className="attach img-chip" key={i}>
                <img src={src} alt={`待发送图片 ${i + 1}`} />
                <button type="button" className="attach-edit" onClick={() => setEditImageIdx(i)} title="标注 / 裁剪这张图片" aria-label={`编辑图片 ${i + 1}`}>标注</button>
                <button type="button" className="attach-remove" onClick={() => setImages((prev) => prev.filter((_, j) => j !== i))} aria-label="移除图片"><IconClose size={11} /></button>
              </div>
            ))}
          </div>
        )}
        {polishPrev !== null && (
          <div className="polish-result" role="status">
            <span><IconWand size={13} aria-hidden="true" /> 已{polishNote || "润色"}，可继续改或直接发送</span>
            <button type="button" onClick={undoPolish} title="恢复润色前的文字">撤销</button>
          </div>
        )}
        {mention && (
          <div className="chat-mention-menu" role="listbox" aria-label={mention.kind === "@" ? "引用工作区文件" : "调用工作区技能"}>
            <div className="chat-mention-head">{mention.kind === "@" ? "@ 引用工作区文件作为上下文" : "$ 调用工作区技能"}<span>↑↓ 选择 · Enter 插入 · Esc 关闭</span></div>
            {mentionItems.map((it, i) => (
              <button
                key={it.value}
                type="button"
                role="option"
                aria-selected={i === Math.min(mentionIdx, mentionItems.length - 1)}
                className={`chat-mention-item ${i === Math.min(mentionIdx, mentionItems.length - 1) ? "on" : ""}`}
                onMouseDown={(e) => { e.preventDefault(); insertMention(it.value) }}
                onMouseEnter={() => setMentionIdx(i)}
              >
                <b>{mention.kind === "@" ? "@" + it.value : "$" + it.value}</b>
                <span>{it.meta}</span>
              </button>
            ))}
            {mentionItems.length === 0 && (
              <div className="chat-mention-empty">
                {mentionErr || (mention.kind === "@" ? "没有匹配的工作区文件；登录并打开工作区后可引用文件" : "没有匹配的工作区技能")}
              </div>
            )}
          </div>
        )}
        <textarea
          ref={taRef}
          value={input}
          aria-label="输入消息"
          placeholder={workMode ? "描述要在工作区完成的任务，智能体会读写文件并交付结果…" : "给 Badseed 发消息…"}
          title="Enter 发送 · Shift+Enter 换行 · @ 引用工作区文件 · $ 调用技能 · Ctrl/⌘+K 搜索历史 · / 快捷指令 · Esc 关闭或停止生成"
          rows={1}
          onChange={(e) => onInputChange(e.target.value)}
          onKeyDown={onKeyDown}
          onPaste={onPasteFiles}
          disabled={sending && false}
        />
        <div className="composer-bar">
          <div className="chips-scroll">
          <button className="chip chip-primary" onClick={() => fileRef.current?.click()} disabled={uploading} title="上传图片或文档（PDF / Word / PPT / Excel / 文本）" aria-label="上传附件"><IconPaperclip />{uploading ? <span className="chip-lbl">读取中</span> : null}</button>
          <button type="button" className={`chip more-chip ${menu === "more" ? "on" : ""}`} onClick={() => setMenu(menu === "more" ? null : "more")} aria-label="更多功能" aria-expanded={menu === "more"} title="更多功能：资料库、语音、联网、工作区与多模型对比"><IconPlus size={16} />{moreActive > 0 && <span className="more-count">{moreActive}</span>}</button>
          <button type="button" className={`chip polish-chip ${menu === "polish" ? "on" : ""}`} onClick={() => setMenu(menu === "polish" ? null : "polish")} disabled={!input.trim() || !!polishBusy || sending} aria-label="润色输入内容" aria-expanded={menu === "polish"} title="发送前润色：改表达，不动事实，可撤销">
            <IconWand size={14} /><span className="chip-lbl">{polishBusy ? "润色中…" : "润色"}</span>
          </button>
          <button
            className={`chip chip-more-item ${useKb ? "on" : ""}`}
            onClick={() => {
              const next = !useKb
              kbTouched.current = true
              setUseKb(next)
              try { localStorage.setItem("bs_use_kb", next ? "1" : "0") } catch { /* 忽略 */ }
            }}
            title="打开后，每次提问都会自动在「我的文件」里找相关片段一起给模型（不用手动附文件）"
            aria-label="资料库"
          ><BookOpen size={15} aria-hidden="true" /><span className="chip-lbl">资料库</span></button>
          <button type="button" className={`chip assistant-pick ${assistant ? "on" : ""}`} onClick={() => setMenu(menu === "assistant" ? null : "assistant")} title={assistant ? `当前助手：${assistant.name}，点击切换` : "选择助手人设"} aria-label={assistant ? `当前助手：${assistant.name}，点击切换` : "选择助手人设"} aria-expanded={menu === "assistant"}>
            {assistant ? <><span className="asst-chip-emoji">{assistant.emoji}</span><span className="chip-lbl asst-chip-name"> {assistant.name}</span></> : <IconRobot size={15} />}
          </button>
          <button className={`chip chip-more-item ${voiceMode ? "on" : ""}`} onClick={startVoiceCall} title={voiceInfo.realtime ? "实时语音：低延迟连续对话，可直接打断" : "语音对话：说完自动发送、回答自动朗读，可一轮轮连续聊"} aria-label={voiceInfo.realtime ? "实时语音" : "语音对话"}>
            {voiceMode ? <><span className="voice-live-dot" aria-hidden="true" /><span className="chip-lbl">{realtimeMode ? "实时中" : "语音中"}</span></> : <><Phone size={15} aria-hidden="true" /><span className="chip-lbl">{voiceInfo.realtime ? "实时" : "通话"}</span></>}
          </button>
          <button className={`chip chip-more-item ${listening ? "on" : ""}`} onClick={toggleVoice} title="单次语音听写（把说的话填进输入框，不自动发送）" aria-label="语音听写"><IconMic />{listening ? <span className="chip-lbl">听写中</span> : null}</button>
          <button className={`chip chip-more-item ${web ? "on" : ""}`} onClick={() => { webTouched.current = true; setWeb((v) => !v) }} title="联网搜索" aria-label="联网搜索"><IconGlobe /><span className="chip-lbl">联网</span></button>
          <button className={`chip chip-more-item ${workMode ? "on" : ""}`} onClick={() => setWorkMode((v) => !v)} title="工作区执行：让智能体在工作区读写文件、运行命令并把交付物保存下来（也可直接输入 /code）" aria-label="工作区执行" aria-pressed={workMode}><IconTerminal size={14} /><span className="chip-lbl">工作区</span></button>
          {onOpenCompare && <button className="chip chip-more-item" onClick={onOpenCompare} title="多模型对比：同一个问题交给两个模型并排回答" aria-label="多模型对比"><IconColumns size={14} /><span className="chip-lbl">对比</span></button>}
          </div>
          <div className="composer-tail">
            {models.length === 0 ? (
              <button className="chip model-chip" onClick={() => onOpenSettings?.()} title="先到设置里添加自己的模型"><span className="model-chip-name">添加模型</span></button>
            ) : (
              <button className="chip model-chip" onClick={() => setMenu(menu === "model" ? null : "model")} title={model === "auto" ? "选择模型" : `${modelName(model)} · 点击切换`} aria-label={`选择模型：${modelName(model)}`} aria-haspopup="menu" aria-expanded={menu === "model"}>
                <span className="model-chip-name">{model === "auto" ? "自动选择" : shortModelName(model)}</span>
              </button>
            )}
            {sending && input.trim() && (
              <button type="button" className="chip queue-send" onClick={() => queueCurrent()} title="当前回答结束后自动发送这条消息" aria-label="加入排队">排队</button>
            )}
            {sending ? (
              <button className="chip send stop" onClick={() => abortRef.current?.abort()} title="停止生成（Esc）" aria-label="停止生成"><span className="stop-ico" /></button>
            ) : (
              <button className="chip send" onClick={() => send()} disabled={(!input.trim() && images.length === 0 && docs.length === 0) || uploading} title="发送"><IconSend /></button>
            )}
          </div>

          {menu === "more" && (
            <div className="menu more-menu" role="dialog" aria-label="更多功能">
              <div className="menu-title">更多功能</div>
              <div className="more-grid">
                <button type="button" className={`menu-item ${useKb ? "on" : ""}`} onClick={() => {
                  const next = !useKb
                  kbTouched.current = true
                  setUseKb(next)
                  try { localStorage.setItem("bs_use_kb", next ? "1" : "0") } catch { /* 忽略 */ }
                  setMenu(null)
                }}><BookOpen size={15} aria-hidden="true" /> 资料库{useKb ? " · 开" : ""}</button>
                <button type="button" className={`menu-item ${assistant ? "on" : ""}`} onClick={() => setMenu("assistant")}><IconRobot size={15} aria-hidden="true" /> {assistant ? `助手：${assistant.emoji} ${assistant.name}` : "选择助手人设"}</button>
                <button type="button" className={`menu-item ${web ? "on" : ""}`} onClick={() => { webTouched.current = true; setWeb((v) => !v); setMenu(null) }}><IconGlobe size={15} aria-hidden="true" /> 联网搜索{web ? " · 开" : ""}</button>
                <button type="button" className={`menu-item ${workMode ? "on" : ""}`} onClick={() => { setWorkMode((v) => !v); setMenu(null) }}><IconTerminal size={14} aria-hidden="true" /> 工作区执行{workMode ? " · 开" : ""}</button>
                {onOpenCompare && (
                  <button type="button" className="menu-item" onClick={() => { setMenu(null); onOpenCompare() }}><IconColumns size={15} aria-hidden="true" /> 多模型对比</button>
                )}
                <button type="button" className="menu-item" onClick={() => { setMenu(null); insertSlash("/image ") }}><Sparkles size={15} aria-hidden="true" /> AI 绘图<span className="menu-hint">输入 /image 描述画面</span></button>
                <button type="button" className={`menu-item ${voiceMode ? "on" : ""}`} onClick={() => { setMenu(null); startVoiceCall() }}><Phone size={15} aria-hidden="true" /> {voiceInfo.realtime ? "实时语音" : "语音对话"}{voiceMode ? " · 进行中" : ""}</button>
                <button type="button" className={`menu-item ${listening ? "on" : ""}`} onClick={() => { setMenu(null); toggleVoice() }}><IconMic size={15} aria-hidden="true" /> 语音听写{listening ? " · 听写中" : ""}</button>
              </div>
            </div>
          )}
          {menu === "polish" && (
            <div className="menu polish-menu" role="dialog" aria-label="润色输入内容">
              <div className="menu-title">发送前润色 <span className="meta">只改表达，不动事实</span></div>
              <div className="polish-grid">
                {POLISH_MODES.map((m) => (
                  <button key={m.id} type="button" className="menu-item polish-item" onClick={() => void polishText(m.id)} disabled={!!polishBusy}>
                    <b>{m.label}</b><span>{m.desc}</span>
                  </button>
                ))}
              </div>
              <div className="polish-foot">结果会替换输入框，可一键撤销 · 当前模型：{model === "auto" ? "自动选择" : shortModelName(model)}</div>
            </div>
          )}
          {menu === "assistant" && (
            <div className="menu assistant-menu" role="dialog" aria-label="选择助手人设">
              <div className="menu-title">助手人设（作用于下一条消息）</div>
              <button type="button" className={`menu-item ${!assistant ? "on" : ""}`} onClick={() => { onSelectAssistant?.(null); setMenu(null) }}>
                通用助手 <span className="meta">默认人设，不附加提示词</span>
              </button>
              {assistants.map((a) => (
                <button key={a.id} type="button" className={`menu-item ${assistant?.id === a.id ? "on" : ""}`} onClick={() => { onSelectAssistant?.({ id: a.id, name: a.name, emoji: a.emoji }); setMenu(null) }}>
                  <span>{a.emoji} {a.name}</span> <span className="meta">{a.category || (a.official ? "官方" : "我的助手")}</span>
                </button>
              ))}
              {assistants.length === 0 && <div className="muted small" style={{ padding: "8px 10px" }}>还没有可用助手，可在「工具 → 助手与技能」里新建。</div>}
            </div>
          )}
          {menu === "model" && (
            <div className="menu">
              <div className="menu-title">选择模型</div>
              <button className={`menu-item ${model === "auto" ? "on" : ""}`} onClick={() => { chooseModel("auto"); setMenu(null) }}>
                自动选择 <span className="meta">{autoInfo ? (autoInfo.mode === "own" ? `来自本账号 ${autoInfo.count} 个模型` : autoInfo.mode === "platform" ? "平台通道 · 按任务挑" : "未配置来源") : (platformModelCount === 0 ? "用我的模型" : "按任务挑")}</span>
              </button>
              {models.map((m) => {
                const down = m.available === false
                return (
                  <button key={m.id} className={`menu-item ${model === m.id ? "on" : ""}`} disabled={down} title={down ? (m.unavailable_reason || "暂不可用") : undefined} onClick={() => { if (down) return; chooseModel(m.id); setMenu(null) }}>
                    {m.name} <span className="meta">{down ? (m.unavailable_reason || "暂不可用") : `${m.vision ? "可看图 · " : ""}${modelSourceLabel(m)}${m.mine ? " · 我的 key · 不扣额度" : ` · 约 ¥${m.price_per_k}/千字`}`}</span>
                  </button>
                )
              })}
              <div className="menu-note">{autoInfo?.summary || "「自动选择」会优先挑健康且适配当前任务的模型；不可用的模型会冷却并自动换下一个。"}</div>
            </div>
          )}
          {menu === "slash" && (
            <div className="menu">
              <div className="menu-title">快捷指令</div>
              {slashItems.map((it) => (
                <button key={it.key} className="menu-item" onClick={it.run}>
                  {it.label} {it.meta && <span className="meta">{it.meta}</span>}
                </button>
              ))}
              {slashItems.length === 0 && <div className="muted small" style={{ padding: "8px 10px" }}>没有匹配的指令</div>}
            </div>
          )}
        </div>
      {editImageIdx !== null && images[editImageIdx] && (
        <ImageAnnotator
          src={images[editImageIdx]}
          name={`附图-${editImageIdx + 1}.png`}
          persist={false}
          onClose={() => setEditImageIdx(null)}
          onSaved={(res) => { const idx = editImageIdx; setEditImageIdx(null); void applyAnnotatedImage(idx, res) }}
        />
      )}
      </div>
    )
  }
}