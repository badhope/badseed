import { lazy, Suspense, useEffect, useState, useRef } from "react"
import { flushSync } from "react-dom"
import { ArrowLeft, ChevronDown, ChevronsUpDown, Megaphone, MessageCirclePlus, Monitor, MoreHorizontal, PanelLeft, Server } from "lucide-react"
import { api, type AutoModelInfo, type Me, type Model } from "./api"
import { Login } from "./views/Login"
import { Chat } from "./views/Chat"

// 非首屏视图按需加载：首屏只下载对话相关代码，其余页面切过去再取
const Files = lazy(() => import("./views/Files").then((m) => ({ default: m.Files })))
const Memory = lazy(() => import("./views/Memory").then((m) => ({ default: m.Memory })))
const Settings = lazy(() => import("./views/Settings").then((m) => ({ default: m.Settings })))
const Shared = lazy(() => import("./views/Shared").then((m) => ({ default: m.Shared })))
const Automation = lazy(() => import("./views/Automation").then((m) => ({ default: m.Automation })))
const Help = lazy(() => import("./views/Help").then((m) => ({ default: m.Help })))
const Compare = lazy(() => import("./views/Compare").then((m) => ({ default: m.Compare })))
const RemoteWorkspace = lazy(() => import("./views/RemoteWorkspace").then((m) => ({ default: m.RemoteWorkspace })))
const RemotePair = lazy(() => import("./views/RemotePair").then((m) => ({ default: m.RemotePair })))
const Assistants = lazy(() => import("./views/Assistants").then((m) => ({ default: m.Assistants })))
const Try = lazy(() => import("./views/Try").then((m) => ({ default: m.Try })))
const Privacy = lazy(() => import("./views/Legal").then((m) => ({ default: m.Privacy })))
const Terms = lazy(() => import("./views/Legal").then((m) => ({ default: m.Terms })))
const Notes = lazy(() => import("./views/Notes").then((m) => ({ default: m.Notes })))
const Agent = lazy(() => import("./views/Agent").then((m) => ({ default: m.Agent })))
const Specialties = lazy(() => import("./views/Specialties").then((m) => ({ default: m.Specialties })))
const ExamGrader = lazy(() => import("./views/ExamGrader").then((m) => ({ default: m.ExamGrader })))
const SpecialtyRunner = lazy(() => import("./views/SpecialtyRunner").then((m) => ({ default: m.SpecialtyRunner })))
const SpecialtyPluginRunner = lazy(() => import("./views/SpecialtyPluginRunner").then((m) => ({ default: m.SpecialtyPluginRunner })))
const Artifacts = lazy(() => import("./views/Artifacts").then((m) => ({ default: m.Artifacts })))
const TaskCenter = lazy(() => import("./views/TaskCenter").then((m) => ({ default: m.TaskCenter })))

const PageLoading = ({ label = "正在加载页面…" }: { label?: string }) => (
  <div className="route-loading" role="status" aria-live="polite">
    <span className="spinner" aria-hidden="true" />
    <span>{label}</span>
  </div>
)
import { IconBell, IconChat, IconClose, IconColumns, IconFolder, IconFeedback, IconGear, IconGlobe, IconHelp, IconLogout, IconPencil, IconPin, IconPlus, IconRobot, IconSearch, IconTask, IconTrash, IconUser, IconTerminal } from "./components/Icons"
import { BrandMark, BrandWord } from "./components/Brand"
import { uiConfirm, uiPrompt } from "./components/DialogHost"
import { openFeedback } from "./components/FeedbackDialog"
import { useFocusTrap } from "./hooks/useFocusTrap"
import { trackPageView } from "./telemetry"
import { clearCachedMe, deleteCachedSessionAnyUid, getCachedSessions, isOfflineFailure, readCachedMe, readCachedModels, saveCachedMe, saveCachedModels, saveCachedSessions } from "./offlineCache"
import { CommandPalette, type PaletteAction } from "./components/CommandPalette"
import { comboLabel, loadKeymap, matchCombo, KEYMAP_EVENT } from "./keymap"
import { usePrefetchViews } from "./hooks/usePrefetchViews"
import { centerActiveTab } from "./ux"

type View = "chat" | "agent" | "exam" | "checkup" | "research" | "custom" | "library" | "tools" | "automation" | "tasks" | "settings" | "help" | "remote" | "notfound"
type LibraryTab = "files" | "artifacts" | "notes" | "memory"
type ToolsTab = "assistants" | "specialties" | "compare" | "remote"
type AssistantOpt = { id: string; name: string; emoji: string; description?: string; category?: string; official?: boolean }
type Project = { id: string; name: string; dir?: string; threads?: number }

/** 与 Agent 工作区共用的当前项目 Cookie（服务端在未显式传 project_id 时按它解析独立目录）。 */
function readProjectCookie(): string {
  try {
    const m = document.cookie.match(/(?:^|;\s*)bs_ws_project=([^;]+)/)
    return m ? decodeURIComponent(m[1]) : ""
  } catch { return "" }
}
function writeProjectCookie(id: string) {
  try {
    document.cookie = id
      ? `bs_ws_project=${encodeURIComponent(id)}; path=/; max-age=2592000; SameSite=Lax`
      : "bs_ws_project=; path=/; max-age=0; SameSite=Lax"
  } catch { /* 忽略 */ }
}

function groupRecentItems<T extends { pinned?: boolean; updated_at?: number }>(items: T[]): { label: string; items: T[] }[] {
  if (!items.length) return []
  const pinned = items.filter((x) => x.pinned)
  const rest = items.filter((x) => !x.pinned)
  const now = new Date()
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
  const day = 24 * 60 * 60 * 1000
  const buckets: { label: string; min: number; max: number; items: T[] }[] = [
    { label: "今天", min: today, max: Infinity, items: [] },
    { label: "昨天", min: today - day, max: today, items: [] },
    { label: "7 天内", min: today - 7 * day, max: today - day, items: [] },
    { label: "更早", min: -Infinity, max: today - 7 * day, items: [] },
  ]
  for (const item of rest) {
    const raw = Number(item.updated_at || 0)
    const ts = raw > 0 && raw < 1e12 ? raw * 1000 : raw
    const bucket = buckets.find((b) => ts >= b.min && ts < b.max) || buckets[buckets.length - 1]
    bucket.items.push(item)
  }
  const groups: { label: string; items: T[] }[] = []
  if (pinned.length) groups.push({ label: "置顶", items: pinned })
  for (const b of buckets) if (b.items.length) groups.push({ label: b.label, items: b.items })
  return groups
}

const VIEW_PATHS: Record<View, string> = {
  chat: "/", agent: "/agent", exam: "/tools/specialties/exam-grader",
  checkup: "/tools/specialties/project-checkup", research: "/tools/specialties/material-research", custom: "/tools/specialties/plugin",
  library: "/library", tools: "/tools", automation: "/automation", tasks: "/tasks", settings: "/settings", help: "/help", remote: "/remote",
  notfound: "/",
}

/** 侧栏只保留四个一级入口：对话、资料库、自动化、工具；工作区是对话里的执行模式。 */
function viewFromLocation(): View {
  const p = window.location.pathname.replace(/\/+$/, "") || "/"
  if (p.startsWith("/tools/specialties/plugin/")) return pluginNameFromLocation() ? "custom" : "tools"
  for (const [v, path] of Object.entries(VIEW_PATHS) as [View, string][]) {
    if (p === path) return v
  }
  if (p === "/settings" || p.startsWith("/settings/")) return "settings"
  if (new URLSearchParams(window.location.search).has("out_trade_no")) return "settings"
  // 旧专项地址等未注册路径不再静默落回对话页，而是明确提示页面已迁移/不存在。
  return p === "/" ? "chat" : "notfound"
}

function pluginNameFromLocation(): string {
  const p = window.location.pathname.replace(/\/+$/, "") || "/"
  const m = p.match(/^\/tools\/specialties\/plugin\/([^/]+)$/)
  if (!m) return ""
  try { return decodeURIComponent(m[1]) } catch { return m[1] }
}

type AutoTab = "reminders" | "briefs" | "watchers" | "workflows" | "notifs"

function autoTabFromLocation(): AutoTab {
  const p = window.location.pathname.replace(/\/+$/, "") || "/"
  const q = new URLSearchParams(window.location.search).get("tab")
  if (p === "/automation" && (q === "briefs" || q === "watchers" || q === "workflows" || q === "notifs")) return q
  return "reminders"
}

function hubTabsFromLocation(): { library: LibraryTab; tools: ToolsTab } {
  const q = new URLSearchParams(window.location.search).get("tab")
  return {
    library: q === "notes" || q === "memory" || q === "artifacts" ? q : "files",
    tools: q === "compare" || q === "specialties" || q === "remote" ? q : "assistants",
  }
}

function GuestGate({ title, desc, onLogin, onBack }: { title: string; desc: string; onLogin: () => void; onBack: () => void }) {
  return (
    <div className="page gate-page">
      <div className="page-col">
        <div className="card gate-card">
          <h2>登录后使用{title}</h2>
          <p className="muted" style={{ maxWidth: 480, margin: "10px auto 22px", lineHeight: 1.8 }}>{desc}</p>
          <div className="row" style={{ justifyContent: "center" }}>
            <button className="btn primary" onClick={onLogin}>登录 / 注册，解锁完整功能</button>
            <button className="btn" onClick={onBack}>继续直接使用</button>
          </div>
          <p className="small muted" style={{ marginBottom: 0, marginTop: 16 }}>不想登录的话，回到对话依然可以正常聊天、做普通协作和添加自己的模型。</p>
        </div>
      </div>
    </div>
  )
}

export default function App() {
  const [newChatShortcut, setNewChatShortcut] = useState(() => comboLabel(loadKeymap()["new-chat"]))
  useEffect(() => {
    const refresh = () => setNewChatShortcut(comboLabel(loadKeymap()["new-chat"]))
    window.addEventListener(KEYMAP_EVENT, refresh)
    return () => window.removeEventListener(KEYMAP_EVENT, refresh)
  }, [])

  const [me, setMe] = useState<Me | null>(null)
  const [models, setModels] = useState<Model[]>([])
  const [autoInfo, setAutoInfo] = useState<AutoModelInfo | null>(null)
  const [view, setViewState] = useState<View>(() => viewFromLocation())
  const [libraryTab, setLibraryTab] = useState<LibraryTab>(() => hubTabsFromLocation().library)
  const [toolsTab, setToolsTab] = useState<ToolsTab>(() => hubTabsFromLocation().tools)
  const lastChatSRef = useRef<string | null>(new URLSearchParams(window.location.search).get("s"))
  const newChatRef = useRef<() => void>(() => {})
  const hotkeyRef = useRef({ settings: () => {}, workspace: () => {}, toggleRail: () => {} })
  const viewRef = useRef(view)
  viewRef.current = view
  const navClosingRef = useRef(false)

  // 空闲时预取设置、工作区等非首屏路由分块：弱网/跨境链路上首次打开设置页不再长时间停在「正在加载页面」。
  useEffect(() => {
    let timer = 0
    let idle = 0
    const run = () => {
      void import("./views/Settings").catch(() => {})
      void import("./views/Agent").catch(() => {})
      void import("./views/Files").catch(() => {})
      void import("./views/Automation").catch(() => {})
    }
    timer = window.setTimeout(() => {
      const ric = (window as any).requestIdleCallback as undefined | ((cb: () => void, opts?: { timeout: number }) => number)
      if (ric) idle = ric(run, { timeout: 2500 })
      else run()
    }, 1200)
    return () => {
      window.clearTimeout(timer)
      const cic = (window as any).cancelIdleCallback as undefined | ((id: number) => void)
      if (idle && cic) cic(idle)
    }
  }, [])

  /** 视图切换统一走淡入上浮过渡（支持 View Transitions 的浏览器用原生快照，其余直接切换）。 */
  function setViewAnimated(v: View) {
    const doc = document as any
    const reduce = typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches
    if (!doc.startViewTransition || reduce) { setViewState(v); return }
    try {
      const tr = doc.startViewTransition(() => { flushSync(() => setViewState(v)) })
      // 连续快速切换视图时浏览器会跳过上一次过渡并 reject；捕获掉，避免控制台出现未处理错误
      tr?.finished?.catch(() => {})
      tr?.ready?.catch(() => {})
    } catch { setViewState(v) }
  }

  /** 切换视图并同步地址栏，支持浏览器前进后退与刷新保持当前模块 */
  function setView(v: View) {
    if (viewRef.current === "chat" && v !== "chat") {
      lastChatSRef.current = new URLSearchParams(window.location.search).get("s")
    }
    let target = VIEW_PATHS[v]
    if (v === "library" && libraryTab !== "files") target += "?tab=" + libraryTab
    if (v === "tools" && toolsTab !== "assistants") target += "?tab=" + toolsTab
    if (v === "chat" && lastChatSRef.current) target += "?s=" + encodeURIComponent(lastChatSRef.current)
    const cur = window.location.pathname + window.location.search
    if (cur !== target) {
      try { window.history.pushState({ view: v }, "", target) } catch { /* 忽略 */ }
    }
    setViewAnimated(v)
  }

  /** 直接打开设置的「模型与能力」独立页面（对话页无模型时的「去添加模型」走这里）。 */
  function openCapSettings() {
    try { window.history.pushState({ view: "settings" }, "", "/settings/models") } catch { /* 忽略 */ }
    setViewAnimated("settings")
    setRecentMenu(null)
  }

  /** 打开自定义 Agent Plugins 专项：路径可刷新、可分享，执行在独立会话里进行。 */
  function openCustomSpecialty(name: string) {
    setCustomPluginName(name)
    try { window.history.pushState({ view: "custom" }, "", "/tools/specialties/plugin/" + encodeURIComponent(name)) } catch { /* 忽略 */ }
    setViewAnimated("custom")
    setRecentMenu(null)
  }

  /** 切换资料库 / 工具内部的分区，同时同步地址栏便于刷新与分享。 */
  function setHubTab(kind: "library" | "tools", tab: LibraryTab | ToolsTab) {
    let target = kind === "library" ? "/library" : "/tools"
    if (kind === "library") {
      setLibraryTab(tab as LibraryTab)
      if (tab !== "files") target += "?tab=" + tab
    } else {
      setToolsTab(tab as ToolsTab)
      if (tab !== "assistants") target += "?tab=" + tab
    }
    try { window.history.pushState({ view: kind }, "", target) } catch { /* 忽略 */ }
    setViewAnimated(kind)
    setRecentMenu(null)
  }
  const [booted, setBooted] = useState(false)
  const [chatKey, setChatKey] = useState(0)
  const [agentInitialSession, setAgentInitialSession] = useState("")
  const [drawerSignal, setDrawerSignal] = useState(0)
  const [paletteOpen, setPaletteOpen] = useState(false)
  const [noteFocus, setNoteFocus] = useState<{ id: number; nonce: number } | null>(null)
  const [fileFocus, setFileFocus] = useState<{ id: string; nonce: number } | null>(null)
  const [unread, setUnread] = useState(0)
  const unreadRef = useRef(-1)
  const [taskPulse, setTaskPulse] = useState<{ attention: number; active: number }>({ attention: 0, active: 0 })
  const [offline, setOffline] = useState(typeof navigator !== "undefined" ? !navigator.onLine : false)
  const [swReady, setSwReady] = useState(false)
  const [notifSignal, setNotifSignal] = useState(0)
  const [autoTab, setAutoTab] = useState<AutoTab>(() => autoTabFromLocation())
  const [customPluginName, setCustomPluginName] = useState(() => pluginNameFromLocation())
  const [activeAssistant, setActiveAssistant] = useState<AssistantOpt | null>(null)
  const [assistants, setAssistants] = useState<AssistantOpt[]>([])
  const [chatCompare, setChatCompare] = useState(false)
  const [site, setSite] = useState<{ announcement: string; maintenance: boolean; maintenance_message: string; registration_open?: boolean; mail_ready?: boolean } | null>(null)
  const [annHidden, setAnnHidden] = useState(false)
  const [showLogin, setShowLogin] = useState(() => { try { return new URLSearchParams(window.location.search).get("login") === "1" } catch { return false } })
  // 移动端首屏与 GPT / 豆包一致：直接进入对话首页（问候 + 输入框），点左上角菜单展开导航与最近对话。
  const [mobileNavOpen, setMobileNavOpen] = useState(false)
  const [accountMenuOpen, setAccountMenuOpen] = useState(false)
  const [railCollapsed, setRailCollapsed] = useState(() => {
    try { return localStorage.getItem("bs_rail_collapsed") === "1" } catch { return false }
  })
  type RecentSession = { id: string; title: string; pinned?: boolean; updated_at?: number; kind?: string; project_id?: string }
  const [recent, setRecent] = useState<RecentSession[]>([])
  const [recentErr, setRecentErr] = useState("")
  const [projects, setProjects] = useState<Project[]>([])
  const [activeProjectId, setActiveProjectId] = useState(() => readProjectCookie())
  const [projectsCollapsed, setProjectsCollapsed] = useState(() => {
    try { return localStorage.getItem("bs_projects_collapsed") === "1" } catch { return false }
  })
  const [projectMenu, setProjectMenu] = useState<{ id: string; top: number; right: number } | null>(null)
  const recentsSeq = useRef(0)
  const recentsCtrl = useRef<AbortController | null>(null)
  const assistantsSeq = useRef(0)
  const assistantsCtrl = useRef<AbortController | null>(null)
  const [activeSessionId, setActiveSessionId] = useState<string | null>(() => new URLSearchParams(window.location.search).get("s"))
  const [recentMenu, setRecentMenu] = useState<{ id: string; top: number; right: number } | null>(null)

  const mobileNavActionRef = useRef<(() => void) | null>(null)
  const railRef = useRef<HTMLElement | null>(null)
  const firstViewRef = useRef(true)
  usePrefetchViews()
  useFocusTrap(mobileNavOpen, railRef, { initialSelector: ".rail-btn.new", onEscape: closeMobileNav })

  // 页面标题随模块 / 当前会话同步：浏览器标签、收藏、分享和读屏都能知道当前在哪。
  useEffect(() => {
    const path = window.location.pathname.replace(/\/+$/, "") || "/"
    let title = "Badseed · 把想法种下的个人 AI 工作台"
    if (/^\/s\//.test(path)) title = "分享的对话 · Badseed"
    else if (path === "/try") title = "免登录体验 · Badseed"
    else if (path === "/privacy") title = "隐私政策 · Badseed"
    else if (path === "/terms") title = "用户协议 · Badseed"
    else if (view === "chat") {
      const cur = activeSessionId ? recent.find((s) => s.id === activeSessionId) : null
      if (cur?.title) title = `${cur.title} · Badseed`
    } else if (view === "agent") title = "工作区 · Badseed"
    else if (view === "library") title = `${libraryTab === "files" ? "资料" : libraryTab === "artifacts" ? "产物" : libraryTab === "notes" ? "笔记" : "关于我"} · 资料库 · Badseed`
    else if (view === "tools") title = `${toolsTab === "assistants" ? "助手与技能" : toolsTab === "specialties" ? "专项市场" : toolsTab === "remote" ? "远程工作区" : "多模型对比"} · 工具 · Badseed`
    else if (view === "automation") title = "自动化 · Badseed"
    else if (view === "tasks") title = "任务中心 · Badseed"
    else if (view === "settings") title = "设置 · Badseed"
    else if (view === "help") title = "帮助与关于 · Badseed"
    else if (view === "exam") title = "改试卷助手 · Badseed"
    else if (view === "checkup") title = "项目体检 · Badseed"
    else if (view === "research") title = "资料调研 · Badseed"
    else if (view === "custom") title = `${customPluginName || "自定义专项"} · 专项 · Badseed`
    else if (view === "notfound") title = "页面不存在 · Badseed"
    document.title = title
  }, [view, activeSessionId, recent, libraryTab, toolsTab, customPluginName])

  // 轻量页面访问统计（只报页面名，不带会话、搜索词或任何内容）。
  useEffect(() => {
    let name = view
    if (view === "library") name += ":" + libraryTab
    if (view === "tools") name += ":" + toolsTab
    trackPageView(name)
  }, [view, libraryTab, toolsTab])

  // 移动端软键盘会压缩视觉视口：只在键盘确实弹出时把可视高度写到 --app-height；
  // 普通滚动时浏览器地址栏伸缩不会反复改外壳高度，避免页面“滑不动/抖动”。
  useEffect(() => {
    const vv = window.visualViewport
    if (!vv) return
    let last = ""
    const sync = () => {
      if (vv.scale && vv.scale > 1.01) return
      const keyboardOpen = window.innerHeight - vv.height > 120
      const h = keyboardOpen ? Math.round(vv.height) : 0
      const next = keyboardOpen && h > 0 ? String(h) : ""
      if (next === last) return
      last = next
      if (next) document.documentElement.style.setProperty("--app-height", `${next}px`)
      else document.documentElement.style.removeProperty("--app-height")
      document.body.classList.toggle("soft-keyboard-open", keyboardOpen)
    }
    sync()
    vv.addEventListener("resize", sync)
    vv.addEventListener("scroll", sync)
    window.addEventListener("orientationchange", sync)
    return () => {
      vv.removeEventListener("resize", sync)
      vv.removeEventListener("scroll", sync)
      window.removeEventListener("orientationchange", sync)
      document.documentElement.style.removeProperty("--app-height")
      document.body.classList.remove("soft-keyboard-open")
    }
  }, [])

  // 切页后把焦点交给主内容，并恢复该分区上次的滚动位置；对话流保持自己的滚动状态。
  const scrollMemoryRef = useRef<Record<string, number>>({})
  const routeKey = `${view}:${libraryTab}:${toolsTab}:${autoTab}`
  useEffect(() => {
    const main = document.getElementById("main-content")
    if (!main) return
    const key = routeKey
    const onScroll = (e: Event) => {
      const t = e.target
      if (t instanceof HTMLElement && t.matches(".page, .hub-body")) scrollMemoryRef.current[key] = t.scrollTop
    }
    main.addEventListener("scroll", onScroll, true)
    if (firstViewRef.current) { firstViewRef.current = false }
    const raf = requestAnimationFrame(() => {
      main.focus({ preventScroll: true })
      if (view !== "chat") {
        const scroller = main.querySelector<HTMLElement>(".page, .hub-body")
        if (scroller) scroller.scrollTop = scrollMemoryRef.current[key] ?? 0
      }
      window.setTimeout(() => centerActiveTab(main), 80)
    })
    return () => {
      cancelAnimationFrame(raf)
      main.removeEventListener("scroll", onScroll, true)
    }
  }, [view, libraryTab, toolsTab, autoTab, routeKey])

  function closeMobileNav(action?: () => void) {
    if (action) mobileNavActionRef.current = action
    if (navClosingRef.current) return
    if (window.history.state?.bsNav) {
      navClosingRef.current = true
      try { window.history.back(); return } catch { navClosingRef.current = false }
    }
    setMobileNavOpen(false)
    const next = mobileNavActionRef.current
    mobileNavActionRef.current = null
    if (next) setTimeout(next, 0)
  }

  function openMobileNav() {
    navClosingRef.current = false
    setRecentMenu(null)
    setMobileNavOpen(true)
  }

  function mobileGo(action: () => void) {
    if (mobileNavOpen) closeMobileNav(action)
    else action()
  }

  // 账户菜单：点外面或按 Esc 收起，避免悬浮在侧栏底部时挡住最近对话。
  useEffect(() => {
    if (!accountMenuOpen) return
    const close = () => setAccountMenuOpen(false)
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") close() }
    document.addEventListener("click", close)
    window.addEventListener("keydown", onKey)
    return () => { document.removeEventListener("click", close); window.removeEventListener("keydown", onKey) }
  }, [accountMenuOpen])

  // 移动端侧栏抽屉：写入同地址历史记录，按系统返回键先收起侧栏；Esc 与遮罩同样收起
  useEffect(() => {
    if (!mobileNavOpen) return
    if (!window.history.state?.bsNav) {
      try { window.history.pushState({ ...(window.history.state || {}), bsNav: true }, "") } catch { /* 忽略 */ }
    }
    const prevOverflow = document.body.style.overflow
    document.body.style.overflow = "hidden"
    const onPop = () => {
      navClosingRef.current = false
      setMobileNavOpen(false)
      const next = mobileNavActionRef.current
      mobileNavActionRef.current = null
      if (next) setTimeout(next, 0)
    }
    window.addEventListener("popstate", onPop)
    return () => {
      window.removeEventListener("popstate", onPop)
      document.body.style.overflow = prevOverflow
      if (window.history.state?.bsNav) {
        try { window.history.replaceState({ ...window.history.state, bsNav: false }, "") } catch { /* 忽略 */ }
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mobileNavOpen])

  async function refreshMe() {
    try {
      const m = await api<Me & { user?: { id: number } | null }>("/api/session")
      if (!m || !m.user) { clearCachedMe(); setMe(null); return null }
      saveCachedMe(m)
      setMe(m as Me)
      return m as Me
    } catch (e) {
      // 断网刷新时用本机身份快照继续进入界面，展示离线缓存的最近对话；联网后自动以服务器为准。
      if (isOfflineFailure(e)) {
        const cached = readCachedMe()
        if (cached) { setMe(cached as Me); return cached as Me }
      }
      return null
    }
  }

  async function loadModels() {
    try {
      const d = await api<{ models: Model[]; auto?: AutoModelInfo }>("/api/models")
      setModels(d.models || [])
      setAutoInfo(d.auto || null)
      saveCachedModels(d.models || [], d.auto || null)
    } catch (e) {
      // 断网刷新时用本机模型快照，离线对话里的模型名/来源仍能正常显示。
      if (isOfflineFailure(e)) {
        const cm = readCachedModels()
        if (cm) { setModels(cm.models); setAutoInfo(cm.auto) }
      }
    }
  }

  async function loadAssistants() {
    const seq = ++assistantsSeq.current
    assistantsCtrl.current?.abort()
    const ctrl = new AbortController()
    assistantsCtrl.current = ctrl
    try {
      const d = await api<{ assistants: AssistantOpt[] }>("/api/assistants", { signal: ctrl.signal })
      if (seq === assistantsSeq.current) setAssistants(d.assistants || [])
    } catch (e: any) {
      if (seq !== assistantsSeq.current || e?.name === "AbortError") return
      // 助手列表失败不阻塞主界面，错误已由 api 层记录，工具页会单独展示自己的失败原因。
    }
  }

  async function loadProjects() {
    if (!me || me.is_guest) { setProjects([]); return }
    try {
      const d = await api<{ projects: Project[] }>("/api/projects")
      const list = d.projects || []
      setProjects(list)
      // 当前项目被删除或 Cookie 指向已不存在的项目时，自动回退主工作区。
      if (activeProjectId && !list.some((x) => x.id === activeProjectId)) {
        setActiveProjectId(""); writeProjectCookie("")
      }
    } catch { /* 项目列表失败不阻塞主界面；Agent 页会展示自己的错误提示 */ }
  }

  async function switchGlobalProject(id: string) {
    setProjectMenu(null)
    setActiveProjectId(id)
    writeProjectCookie(id)
    window.dispatchEvent(new CustomEvent("bs:project-switch", { detail: { id } }))
  }

  async function createGlobalProject() {
    setProjectMenu(null)
    const name = (await uiPrompt({
      title: "新建项目",
      description: "每个项目有独立工作目录、AGENTS.md、策略、索引、技能与产物；创建后立即切换为当前项目。",
      placeholder: "项目名称",
      confirmText: "创建",
    }))?.trim()
    if (!name) return
    try {
      const d = await api<{ project: Project }>("/api/projects", { method: "POST", body: JSON.stringify({ name }) })
      await loadProjects()
      switchGlobalProject(d.project.id)
      window.dispatchEvent(new Event("bs:projects-changed"))
    } catch (e: any) {
      await uiConfirm({ title: "新建项目失败", description: e?.message || "请稍后再试。", confirmText: "知道了" })
    }
  }

  async function renameGlobalProject(p: Project) {
    setProjectMenu(null)
    const name = (await uiPrompt({
      title: `重命名项目「${p.name}」`,
      description: "项目目录里的文件不受影响，只更新项目显示名称。",
      defaultValue: p.name,
      placeholder: "新的项目名称",
      confirmText: "保存",
    }))?.trim()
    if (!name || name === p.name) return
    try {
      await api(`/api/projects/${p.id}`, { method: "PATCH", body: JSON.stringify({ name }) })
      await loadProjects()
      window.dispatchEvent(new Event("bs:projects-changed"))
    } catch (e: any) {
      await uiConfirm({ title: "重命名失败", description: e?.message || "请稍后再试。", confirmText: "知道了" })
    }
  }

  async function deleteGlobalProject(p: Project) {
    setProjectMenu(null)
    const ok = await uiConfirm({
      title: `删除项目「${p.name}」？`,
      description: "删除后项目目录及其中的任务会从项目列表中移除；仅能删除没有运行中任务的项目。",
      confirmText: "删除项目",
      danger: true,
    })
    if (!ok) return
    try {
      await api(`/api/projects/${p.id}`, { method: "DELETE" })
      if (activeProjectId === p.id) switchGlobalProject("")
      await loadProjects()
      window.dispatchEvent(new Event("bs:projects-changed"))
    } catch (e: any) {
      await uiConfirm({ title: "删除失败", description: e?.message || "请稍后再试。", confirmText: "知道了" })
    }
  }

  async function loadRecents() {
    const seq = ++recentsSeq.current
    recentsCtrl.current?.abort()
    const ctrl = new AbortController()
    recentsCtrl.current = ctrl
    try {
      const d = await api<{ sessions: RecentSession[] }>("/api/sessions?archived=0", { signal: ctrl.signal })
      if (seq !== recentsSeq.current) return
      // 对话与工作区任务统一进入最近记录：普通对话直接打开，带「任务」标记的记录进入对应工作区线程。
      const list = (d.sessions || []).slice(0, 30)
      setRecent(list)
      setRecentErr("")
      if (me) void saveCachedSessions(String(me.user.id), list)
    } catch (e: any) {
      if (seq !== recentsSeq.current || e?.name === "AbortError") return
      // 断网/连不上服务器时显示本机缓存的最近记录，仍能点开离线阅读。
      if (me && isOfflineFailure(e)) {
        const cached = await getCachedSessions(String(me.user.id))
        if (seq === recentsSeq.current && cached.length) {
          setRecent(cached.slice(0, 30))
          setRecentErr("")
          return
        }
      }
      setRecentErr(e?.message || "最近对话没有加载出来")
    }
  }

  async function renameRecent(s: RecentSession) {
    const next = (await uiPrompt({
      title: "重命名对话",
      description: "最多 60 个字，会同步更新侧栏与对话页标题。",
      defaultValue: s.title || "",
      placeholder: "输入新的对话标题",
      confirmText: "保存",
    }))?.trim()
    setRecentMenu(null)
    if (!next || next === s.title) return
    const title = Array.from(next).slice(0, 60).join("")
    const prev = recent
    setRecent((list) => list.map((x) => (x.id === s.id ? { ...x, title } : x)))
    try {
      await api(`/api/sessions/${s.id}`, { method: "PATCH", body: JSON.stringify({ title }) })
      window.dispatchEvent(new CustomEvent("bs:session-meta", { detail: { id: s.id, title } }))
      void loadRecents()
    } catch (e: any) {
      setRecent(prev)
      await uiConfirm({ title: "重命名失败", description: e?.message || "请稍后再试。", confirmText: "知道了" })
    }
  }

  async function pinRecent(s: RecentSession) {
    setRecentMenu(null)
    const next = !s.pinned
    setRecent((list) => {
      const changed = list.map((x) => (x.id === s.id ? { ...x, pinned: next } : x))
      return [...changed].sort((a, b) => Number(!!b.pinned) - Number(!!a.pinned))
    })
    try {
      await api(`/api/sessions/${s.id}`, { method: "PATCH", body: JSON.stringify({ pinned: next }) })
      window.dispatchEvent(new CustomEvent("bs:session-meta", { detail: { id: s.id, pinned: next } }))
      void loadRecents()
    } catch (e: any) {
      void loadRecents()
      await uiConfirm({ title: next ? "置顶失败" : "取消置顶失败", description: e?.message || "请稍后再试。", confirmText: "知道了" })
    }
  }

  async function deleteRecent(s: RecentSession) {
    setRecentMenu(null)
    const ok = await uiConfirm({
      title: `删除「${s.title || "未命名对话"}」？`,
      description: "删除后聊天记录不可恢复；如果正在查看这次对话，会回到新对话。",
      confirmText: "删除",
      danger: true,
    })
    if (!ok) return
    try {
      await api(`/api/sessions/${s.id}`, { method: "DELETE" })
      void deleteCachedSessionAnyUid(s.id)
      setRecent((list) => list.filter((x) => x.id !== s.id))
      window.dispatchEvent(new CustomEvent("bs:session-deleted", { detail: { id: s.id } }))
      if (activeSessionId === s.id) newChat()
      void loadRecents()
    } catch (e: any) {
      await uiConfirm({ title: "删除失败", description: e?.message || "请稍后再试。", confirmText: "知道了" })
    }
  }

  // 全局快捷键：命令面板、新对话、设置、工作区与侧栏；公开只读页与登录页不接管浏览器快捷键。
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing) return
      const km = loadKeymap()
      if (matchCombo(e, km["new-chat"])) {
        e.preventDefault()
        newChatRef.current()
        return
      }
      const path = window.location.pathname.replace(/\/+$/, "") || "/"
      if (showLogin || /^\/s\//.test(path) || ["/try", "/privacy", "/terms"].includes(path)) return
      if (matchCombo(e, km["open-settings"])) {
        e.preventDefault()
        hotkeyRef.current.settings()
        return
      }
      if (matchCombo(e, km["open-workspace"])) {
        e.preventDefault()
        hotkeyRef.current.workspace()
        return
      }
      if (matchCombo(e, km["toggle-sidebar"])) {
        e.preventDefault()
        hotkeyRef.current.toggleRail()
        return
      }
      if (!matchCombo(e, km["open-palette"])) return
      e.preventDefault()
      setPaletteOpen(true)
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [showLogin])

  const paletteActions: PaletteAction[] = [
    { id: "new-chat", label: "新建对话", hint: "回到对话页，开始一段新对话", keywords: "new chat 新对话", group: "操作", run: () => newChat() },
    { id: "upload-file", label: "上传资料", hint: "打开资料库并选择文件", keywords: "upload 文件 上传", group: "操作", run: () => { try { sessionStorage.setItem("bs_auto_upload", "1") } catch { /* 忽略 */ } setHubTab("library", "files"); window.setTimeout(() => window.dispatchEvent(new Event("bs-pick-file")), 80) } },
    { id: "open-exam", label: "打开改试卷助手", hint: "拍卷、批改、复核与导出", keywords: "exam 试卷 批改 老师", group: "操作", run: () => setView("exam") },
    { id: "open-agent", label: "打开工作区", hint: "让智能体读写文件、跑命令、交付产物", keywords: "agent workspace 工作区 智能体", group: "操作", run: () => setView("agent") },
    { id: "open-tasks", label: "打开任务中心", hint: "跨会话查看进行中、待确认、失败与已完成任务", keywords: "tasks 任务 中心 进度 待确认 失败", group: "操作", run: () => setView("tasks") },
    { id: "open-artifacts", label: "打开工作区产物", hint: "查看和下载生成的成果文件", keywords: "artifacts 产物 文件", group: "操作", run: () => setHubTab("library", "artifacts") },
    { id: "open-files", label: "打开我的资料", hint: "资料库里的上传文件", keywords: "files 资料 文件", group: "操作", run: () => setHubTab("library", "files") },
    { id: "open-notes", label: "打开笔记", hint: "查看从对话保存的笔记", keywords: "notes 笔记", group: "操作", run: () => setHubTab("library", "notes") },
    { id: "open-automation", label: "打开自动化", hint: "提醒、定时简报、订阅监控与通知", keywords: "automation 自动化 提醒 定时", group: "操作", run: () => setView("automation") },
    { id: "open-settings", label: "打开设置", hint: "模型与能力、账户、主题等", keywords: "settings 设置 模型 key", group: "操作", run: () => setView("settings") },
    { id: "open-help", label: "打开帮助与关于", hint: "使用说明与常见问题", keywords: "help 帮助 关于", group: "操作", run: () => setView("help") },
    { id: "feedback", label: "提交问题反馈", hint: "带上当前页面上下文反馈故障或建议", keywords: "feedback 反馈 问题 bug", group: "操作", run: () => openFeedback() },
  ]

  function openPaletteNote(id: number) {
    setNoteFocus({ id, nonce: Date.now() })
    setHubTab("library", "notes")
  }

  function openPaletteFile(id: string) {
    setFileFocus({ id, nonce: Date.now() })
    setHubTab("library", "files")
  }

  function openAllHistory() {
    mobileGo(() => {
      setRecentMenu(null)
      setView("chat")
      setDrawerSignal((n) => n + 1)
    })
  }

  function toggleRail() {
    setRailCollapsed((v) => {
      const next = !v
      try { localStorage.setItem("bs_rail_collapsed", next ? "1" : "0") } catch { /* 忽略 */ }
      return next
    })
  }

  hotkeyRef.current = { settings: () => setView("settings"), workspace: () => setView("agent"), toggleRail }

  function openAgentSession(sid: string) {
    setRecentMenu(null)
    setActiveSessionId(null)
    setChatCompare(false)
    setAgentInitialSession(sid)
    setView("agent")
    void loadRecents()
  }

  function openRecent(s: RecentSession) {
    const id = s.id
    mobileGo(() => {
      setRecentMenu(null)
      if ((s.kind || "chat") === "agent") {
        setActiveSessionId(null)
        setChatCompare(false)
        setAgentInitialSession(id)
        if (window.location.pathname !== "/agent") {
          try { window.history.pushState({ view: "agent" }, "", "/agent") } catch { /* 忽略 */ }
        }
        setViewAnimated("agent")
        return
      }
      setActiveSessionId(id)
      setChatCompare(false)
      lastChatSRef.current = id
      const target = "/?s=" + encodeURIComponent(id)
      if (window.location.pathname + window.location.search !== target) {
        try { window.history.pushState({ view: "chat" }, "", target) } catch { /* 忽略 */ }
      }
      setChatKey((k) => k + 1)
      setViewAnimated("chat")
    })
  }

  useEffect(() => {
    // 主题：上线前先把上次的选择套上
    const th = localStorage.getItem("bs_theme") || "light"
    document.documentElement.dataset.theme = th === "dark" ? "dark" : "light"
    document.documentElement.dataset.density = localStorage.getItem("bs_density") === "compact" ? "compact" : "comfortable"
    document.documentElement.dataset.reduceMotion = localStorage.getItem("bs_reduce_motion") === "1" ? "1" : "0"
    const path = window.location.pathname.replace(/\/+$/, "") || "/"
    // 公开页面不探测登录态，避免匿名访问时产生无谓的未登录请求
    if (/^\/s\//.test(path) || ["/try", "/privacy", "/terms"].includes(path)) {
      setBooted(true)
      return
    }
    ;(async () => {
      const s = await api<{ announcement: string; maintenance: boolean; maintenance_message: string; registration_open?: boolean; mail_ready?: boolean }>("/api/site/status").catch(() => null)
      setSite(s)
      if (s?.announcement) {
        try { setAnnHidden(localStorage.getItem("bs_ann_seen") === s.announcement) } catch { /* 忽略 */ }
      }
      const m = await refreshMe()
      if (m) await loadModels()
      setBooted(true)
    })()
  }, [])

  useEffect(() => {
    if (me) { void loadRecents(); void loadAssistants(); void loadProjects() }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [me, view])

  useEffect(() => {
    const reload = () => { void loadProjects() }
    window.addEventListener("bs:projects-changed", reload)
    return () => window.removeEventListener("bs:projects-changed", reload)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [me])

  useEffect(() => {
    if (!projectMenu) return
    const close = (e: MouseEvent) => {
      const t = e.target as Element | null
      if (!t?.closest?.(".rail-project-menu, .rail-project-more")) setProjectMenu(null)
    }
    document.addEventListener("click", close)
    return () => document.removeEventListener("click", close)
  }, [projectMenu])

  // 模型健康状态会随上游额度恢复/耗尽变化：定时与回到页面时刷新，避免选择器一直停留在旧状态。
  useEffect(() => {
    const refresh = () => { if (document.visibilityState !== "hidden") void loadModels() }
    const iv = setInterval(refresh, 60000)
    document.addEventListener("visibilitychange", refresh)
    return () => { clearInterval(iv); document.removeEventListener("visibilitychange", refresh) }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    const onPop = () => {
      const v = viewFromLocation()
      if (v === "chat") {
        const sid = new URLSearchParams(window.location.search).get("s")
        lastChatSRef.current = sid
        setActiveSessionId(sid)
      }
      setRecentMenu(null)
      setAccountMenuOpen(false)
      const tabs = hubTabsFromLocation()
      setLibraryTab(tabs.library)
      setToolsTab(tabs.tools)
      if (v === "custom") setCustomPluginName(pluginNameFromLocation())
      if (v === "automation") setAutoTab(autoTabFromLocation())
      setViewAnimated(v)
    }
    window.addEventListener("popstate", onPop)
    return () => window.removeEventListener("popstate", onPop)
  }, [])

  useEffect(() => {
    const onSessionChange = (e: Event) => {
      const id = (e as CustomEvent<{ id?: string | null }>).detail?.id ?? null
      setActiveSessionId(id)
      setRecentMenu(null)
    }
    const onSessionsChanged = () => { void loadRecents() }
    const onSessionMeta = (e: Event) => {
      const d = (e as CustomEvent<{ id?: string; title?: string; pinned?: boolean }>).detail
      if (!d?.id) return
      setRecent((list) => {
        const changed = list.map((x) => (x.id === d.id ? { ...x, ...(d.title !== undefined ? { title: d.title } : {}), ...(d.pinned !== undefined ? { pinned: d.pinned } : {}) } : x))
        return [...changed].sort((a, b) => Number(!!b.pinned) - Number(!!a.pinned))
      })
    }
    const onSessionDeleted = (e: Event) => {
      const id = (e as CustomEvent<{ id?: string }>).detail?.id
      if (id) setRecent((list) => list.filter((x) => x.id !== id))
    }
    window.addEventListener("bs:session-change", onSessionChange)
    window.addEventListener("bs:sessions-changed", onSessionsChanged)
    window.addEventListener("bs:session-meta", onSessionMeta)
    window.addEventListener("bs:session-deleted", onSessionDeleted)
    return () => {
      window.removeEventListener("bs:session-change", onSessionChange)
      window.removeEventListener("bs:sessions-changed", onSessionsChanged)
      window.removeEventListener("bs:session-meta", onSessionMeta)
      window.removeEventListener("bs:session-deleted", onSessionDeleted)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    if (!recentMenu) return
    const close = () => setRecentMenu(null)
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape") setRecentMenu(null) }
    document.addEventListener("click", close)
    window.addEventListener("keydown", onKey)
    return () => {
      document.removeEventListener("click", close)
      window.removeEventListener("keydown", onKey)
    }
  }, [recentMenu])

  async function refreshUnread() {
    try {
      const d = await api<{ unread: number }>("/api/notifications")
      const prev = unreadRef.current
      unreadRef.current = d.unread || 0
      setUnread(d.unread || 0)
      if (prev >= 0 && (d.unread || 0) > prev && "Notification" in window && Notification.permission === "granted") {
        try { new Notification("Badseed 提醒", { body: "你有一条新的站内通知，点开查看", icon: "/icon-192.png" }) } catch { /* 忽略 */ }
      }
    } catch {
      /* 忽略 */
    }
  }

  useEffect(() => {
    // 通知与自动化属于登录后的完整功能，访客不轮询通知接口，避免无意义的 403
    if (!me || me.is_guest) return
    void refreshUnread()
    const t = setInterval(() => { if (document.visibilityState !== "hidden") void refreshUnread() }, 15000)
    return () => clearInterval(t)
  }, [me])

  // 任务中心角标：轻量汇总轮询，有等待确认或失败时在导航上提示；离开页面不请求。
  useEffect(() => {
    if (!me || me.is_guest) { setTaskPulse({ attention: 0, active: 0 }); return }
    let stopped = false
    const refresh = async () => {
      if (document.visibilityState === "hidden") return
      try {
        const d = await api<{ summary?: { attention?: number; active?: number } }>("/api/task-center")
        if (!stopped && d.summary) setTaskPulse({ attention: d.summary.attention || 0, active: d.summary.active || 0 })
      } catch { /* 忽略：角标失败不影响主流程 */ }
    }
    void refresh()
    const t = setInterval(() => { void refresh() }, 30000)
    const onChanged = () => { void refresh() }
    window.addEventListener("bs:sessions-changed", onChanged)
    window.addEventListener("bs:tasks-changed", onChanged)
    return () => {
      stopped = true
      clearInterval(t)
      window.removeEventListener("bs:sessions-changed", onChanged)
      window.removeEventListener("bs:tasks-changed", onChanged)
    }
  }, [me])


  useEffect(() => {
    const on = () => setOffline(false)
    const off = () => setOffline(true)
    const upd = () => setSwReady(true)
    window.addEventListener("online", on)
    window.addEventListener("offline", off)
    window.addEventListener("bs-sw-update", upd)
    return () => {
      window.removeEventListener("online", on)
      window.removeEventListener("offline", off)
      window.removeEventListener("bs-sw-update", upd)
    }
  }, [])

  function clearUrlSession() {
    try {
      const u = new URL(window.location.href)
      if (!u.searchParams.has("s")) return
      u.searchParams.delete("s")
      window.history.replaceState(null, "", u.pathname + u.search + u.hash)
    } catch { /* 忽略 */ }
  }

  async function logout() {
    try {
      await api("/api/auth/logout", { method: "POST" })
    } catch {
      /* 忽略 */
    }
    clearUrlSession()
    try { window.history.replaceState(null, "", "/") } catch { /* 忽略 */ }
    lastChatSRef.current = null
    setActiveAssistant(null)
    setChatKey((k) => k + 1)
    clearCachedMe()
    setMe(null)
    setViewAnimated("chat")
  }

  // 公开分享页：/s/<shareId>，不要求登录（容忍末尾斜杠）
  const publicPath = window.location.pathname.replace(/\/+$/, "") || "/"
  const shareMatch = publicPath.match(/^\/s\/([A-Za-z0-9]+)$/)
  if (shareMatch) return <Suspense fallback={<div className="login-wrap"><PageLoading label="正在打开分享…" /></div>}><Shared id={shareMatch[1]} /></Suspense>
  if (publicPath === "/try") return <Suspense fallback={<div className="login-wrap"><PageLoading /></div>}><Try /></Suspense>
  if (publicPath === "/privacy") return <Suspense fallback={<div className="login-wrap"><PageLoading /></div>}><Privacy /></Suspense>
  if (publicPath === "/terms") return <Suspense fallback={<div className="login-wrap"><PageLoading /></div>}><Terms /></Suspense>

  if (!booted) return <div className="login-wrap"><span className="muted">正在打开 Badseed…</span></div>
  if (site?.maintenance && me?.role !== "admin") {
    return (
      <div className="login-wrap">
        <div className="login-card" style={{ textAlign: "center" }}>
          <div className="login-brand" style={{ justifyContent: "center" }}><BrandMark size={34} className="brand-mark" /><BrandWord /></div>
          <h2 style={{ margin: "16px 0 8px" }}>系统维护中</h2>
          <p className="muted" style={{ margin: 0 }}>{site.maintenance_message || "我们正在短暂维护，稍后再回来看看。"}</p>
        </div>
      </div>
    )
  }
  if (showLogin || !me) {
    return <Login mailReady={site?.mail_ready !== false} registrationOpen={site?.registration_open !== false} onBack={me ? () => setShowLogin(false) : undefined} onDone={async (m) => {
      // /try 等入口带 ?login=1 进来，登录后把标记清掉，刷新不会再弹回登录页
      try {
        const u = new URL(window.location.href)
        if (u.searchParams.get("login") === "1") {
          u.searchParams.delete("login")
          window.history.replaceState(null, "", u.pathname + (u.search ? u.search : "") + u.hash)
        }
      } catch { /* 忽略 */ }
      // 访客/账号切换后不能沿用上一个身份的会话链接，否则会去读取不属于当前账号的会话
      clearUrlSession()
      lastChatSRef.current = null
      setActiveSessionId(null)
      setRecentMenu(null)
      setRecent([])
      setActiveAssistant(null)
      setChatKey((k) => k + 1)
      setShowLogin(false)
      saveCachedMe(m)
      setMe(m)
      setViewAnimated("chat")
      await loadModels()
    }} />
  }

  newChatRef.current = newChat

  function newChat() {
    setActiveSessionId(null)
    setRecentMenu(null)
    clearUrlSession()
    lastChatSRef.current = null
    setChatKey((k) => k + 1)
    setActiveAssistant(null)
    setChatCompare(false)
    setView("chat")
  }

  // 项目上下文过滤最近对话：主工作区只显示未分组/普通对话，选中项目时显示该项目任务与普通对话。
  const visibleRecent = activeProjectId
    ? recent.filter((s) => !s.project_id || s.project_id === activeProjectId)
    : recent.filter((s) => !s.project_id)
  const activeProject = projects.find((p) => p.id === activeProjectId) || null
  const recentGroups = groupRecentItems(visibleRecent)

  return (
    <div className={`shell ${railCollapsed ? "rail-collapsed" : ""} ${mobileNavOpen ? "mobile-nav-open" : ""}`}>
      <a className="skip-link" href="#main-content">跳到主要内容</a>
      {me.is_guest && view === "chat" && (
        <button type="button" className="guest-login-cta" onClick={() => setShowLogin(true)}>登录 / 注册</button>
      )}
      {site?.announcement && !annHidden && (
        <div className="site-announce" role="status">
          <span><Megaphone size={15} aria-hidden="true" /> {site.announcement}</span>
          <button type="button" onClick={() => { setAnnHidden(true); try { localStorage.setItem("bs_ann_seen", site.announcement) } catch { /* 忽略 */ } }}>知道了</button>
        </div>
      )}
      {offline && <div className="net-banner">网络已断开，恢复后会自动继续；此刻发送消息可能失败</div>}
      {swReady && (
        <button className="update-toast" onClick={() => window.location.reload()} title="加载新版本">
          发现新版本，点此刷新
        </button>
      )}
      <aside className="rail" aria-label="主导航" ref={railRef} tabIndex={-1}>
        <button type="button" className="mobile-home-device" onClick={() => setProjectsCollapsed(false)} title="当前工作台：本机 · Badseed" aria-label="当前工作台：本机 · Badseed">
          <Monitor size={16} aria-hidden="true" />
          <span className="mobile-home-device-name">本机 · Badseed 工作台</span>
          <ChevronsUpDown size={14} aria-hidden="true" />
        </button>
        <div className="rail-head">
          <div className="brand" title="Badseed" aria-label="Badseed">
            <BrandMark size={30} className="brand-mark" />
            <span className="rail-word"><BrandWord /></span>
          </div>
          <button type="button" className="rail-toggle" onClick={toggleRail} title={railCollapsed ? "展开侧栏" : "收起侧栏"} aria-label={railCollapsed ? "展开侧栏" : "收起侧栏"}><PanelLeft size={17} /></button>
          <button type="button" className="rail-close" onClick={() => closeMobileNav()} title="关闭菜单" aria-label="关闭菜单"><IconClose size={18} /></button>
        </div>
        <button type="button" className="rail-btn new" onClick={() => mobileGo(newChat)} title={`新对话（${newChatShortcut}）`} aria-label="新对话"><MessageCirclePlus size={16} aria-hidden="true" /><span className="rail-lbl">新对话</span><span className="rail-shortcut" aria-hidden="true">{newChatShortcut}</span></button>
        <nav className="rail-nav" aria-label="工作台">
          <button type="button" aria-current={view === "chat" || view === "agent" ? "page" : undefined} className={`rail-btn ${view === "chat" || view === "agent" ? "on" : ""}`} onClick={() => mobileGo(() => { setChatCompare(false); setView("chat") })} title="对话 · 普通问答与工作区执行" aria-label="对话 · 普通问答与工作区执行"><IconChat size={16} /><span className="rail-lbl">对话</span></button>
          <button type="button" aria-current={view === "tasks" ? "page" : undefined} className={`rail-btn ${view === "tasks" ? "on" : ""}`} onClick={() => mobileGo(() => setView("tasks"))} title="任务中心 · 跨会话查看任务进度与待确认" aria-label="任务中心 · 跨会话查看任务进度与待确认">
            <IconTask size={16} /><span className="rail-lbl">任务</span>
            {taskPulse.attention > 0 ? <span className="rail-task-badge" aria-label={`${taskPulse.attention} 项需要处理`}>{taskPulse.attention > 9 ? "9+" : taskPulse.attention}</span> : taskPulse.active > 0 ? <span className="rail-dot" aria-hidden="true" /> : null}
          </button>
          <button type="button" aria-current={view === "library" ? "page" : undefined} className={`rail-btn ${view === "library" ? "on" : ""}`} onClick={() => mobileGo(() => setView("library"))} title="资料库 · 资料、产物、笔记与关于我" aria-label="资料库 · 资料、产物、笔记与关于我"><IconFolder size={16} /><span className="rail-lbl">资料库</span></button>
          <button type="button" aria-current={view === "automation" ? "page" : undefined} className={`rail-btn ${view === "automation" ? "on" : ""}`} onClick={() => mobileGo(() => { setAutoTab(unread > 0 ? "notifs" : "reminders"); setView("automation"); setNotifSignal((n) => n + 1) })} title="自动化 · 提醒与通知" aria-label="自动化 · 提醒与通知">
            <IconBell size={16} /><span className="rail-lbl">自动化</span>
            {unread > 0 && <span className="rail-dot" />}
          </button>
          <button type="button" aria-current={view === "tools" || view === "exam" || view === "checkup" || view === "research" || view === "custom" ? "page" : undefined} className={`rail-btn ${view === "tools" || view === "exam" || view === "checkup" || view === "research" || view === "custom" ? "on" : ""}`} onClick={() => mobileGo(() => setView("tools"))} title="工具 · 助手、专项工具、远程工作区与多模型对比" aria-label="工具 · 助手、专项工具、远程工作区与多模型对比"><IconRobot size={16} /><span className="rail-lbl">工具</span></button>
        </nav>
        <div className="rail-list-region">
          <div className="rail-list-head">
            <span className="rail-list-title">最近</span>
            <div className="rail-list-actions">
              <button type="button" onClick={() => mobileGo(() => setPaletteOpen(true))} title="搜索对话、资料与命令（Ctrl+K）" aria-label="搜索对话、资料与命令"><IconSearch size={14} /></button>
              <button type="button" onClick={() => mobileGo(newChat)} title="新对话" aria-label="新对话"><IconPlus size={15} /></button>
            </div>
          </div>
          {!me.is_guest && (
            <div className={`rail-projects ${projectsCollapsed ? "is-collapsed" : ""} ${projects.length === 0 && !activeProjectId ? "is-empty" : ""}`} aria-label="工作区项目">
              <div className="rail-projects-head">
                <button type="button" className="rail-section-toggle" onClick={() => setProjectsCollapsed((v) => { const next = !v; try { localStorage.setItem("bs_projects_collapsed", next ? "1" : "0") } catch { /* 忽略 */ } return next })} aria-expanded={!projectsCollapsed}>
                  <ChevronDown size={12} aria-hidden="true" /><span>项目</span>
                </button>
                <button type="button" className="rail-projects-add" onClick={() => void createGlobalProject()} title="新建项目" aria-label="新建项目"><IconPlus size={14} /></button>
              </div>
              {!projectsCollapsed && (projects.length > 0 || activeProjectId) && (<>
                <button type="button" className={`rail-project-item rail-project-main ${!activeProjectId ? "on" : ""}`} onClick={() => switchGlobalProject("")} title="主工作区（未分组）" aria-current={!activeProjectId ? "true" : undefined}>
                  <span className="rail-project-ico"><IconFolder size={14} /></span>
                  <span className="rail-project-name">主工作区</span>
                  <span className="rail-project-count">{recent.filter((s) => !s.project_id).length}</span>
                </button>
                {projects.map((p) => (
                  <div className={`rail-project-row ${activeProjectId === p.id ? "on" : ""}`} key={p.id}>
                    <button type="button" className="rail-project-item" onClick={() => switchGlobalProject(p.id)} title={`${p.name} · ${p.threads || 0} 个任务`} aria-current={activeProjectId === p.id ? "true" : undefined}>
                      <span className="rail-project-ico"><IconFolder size={14} /></span>
                      <span className="rail-project-name">{p.name}</span>
                      {!!p.threads && <span className="rail-project-count">{p.threads}</span>}
                    </button>
                    <button
                      type="button"
                      className="rail-project-more"
                      aria-label={`管理项目：${p.name}`}
                      title="重命名 / 删除项目"
                      aria-haspopup="menu"
                      aria-expanded={projectMenu?.id === p.id}
                      onClick={(e) => {
                        e.stopPropagation()
                        const r = e.currentTarget.getBoundingClientRect()
                        setProjectMenu((cur) => (cur?.id === p.id ? null : { id: p.id, top: Math.min(r.bottom + 4, window.innerHeight - 100), right: Math.max(8, window.innerWidth - r.right) }))
                      }}
                    >
                      <MoreHorizontal size={13} />
                    </button>
                    {projectMenu?.id === p.id && (
                      <div className="rail-project-menu" role="menu" tabIndex={-1} style={{ top: projectMenu.top, right: projectMenu.right }}>
                        <button type="button" role="menuitem" onClick={() => void renameGlobalProject(p)}><IconPencil size={13} />重命名</button>
                        <button type="button" role="menuitem" className="danger" onClick={() => void deleteGlobalProject(p)}><IconTrash size={13} />删除项目</button>
                      </div>
                    )}
                  </div>
                ))}
                {activeProject && <div className="rail-projects-current" title={activeProject.dir || activeProject.name}>当前：{activeProject.name}</div>}
              </>)}
            </div>
          )}
          {view !== "agent" && <div className="rail-recent">
            <div className="rail-recent-scroll">
              {recentErr && (
                <div className="rail-recent-err" role="alert">
                  <span>{recentErr}</span>
                  <button type="button" onClick={() => void loadRecents()}>重试</button>
                </div>
              )}
              {visibleRecent.length === 0 && !recentErr && <div className="rail-recent-empty">{activeProject ? "这个项目还没有对话" : "还没有对话"}</div>}
              {recentGroups.map((group) => (
                <div className="rail-recent-group" key={group.label}>
                  <div className="rail-recent-group-label">{group.label}</div>
                  {group.items.map((s) => {
                const active = view === "chat" && activeSessionId === s.id
                return (
                  <div key={s.id} className={`rail-recent-row ${active ? "on" : ""}`}>
                    <button type="button" className="rail-recent-item" aria-current={active ? "page" : undefined} onClick={() => openRecent(s)} title={s.title || "未命名对话"}>
                      {s.pinned && <IconPin size={12} aria-hidden="true" />}
                      {(s.kind || "chat") === "agent" && <span className="rail-kind-badge">任务</span>}
                      <span>{s.title || "未命名对话"}</span>
                    </button>
                    <button
                      type="button"
                      className="rail-recent-more"
                      aria-label={`管理对话：${s.title || "未命名对话"}`}
                      title="重命名 / 置顶 / 删除"
                      aria-haspopup="menu"
                      aria-expanded={recentMenu?.id === s.id}
                      onClick={(e) => {
                        e.stopPropagation()
                        const r = e.currentTarget.getBoundingClientRect()
                        const top = Math.min(r.bottom + 4, window.innerHeight - 118)
                        const right = Math.max(8, window.innerWidth - r.right)
                        setRecentMenu((cur) => (cur?.id === s.id ? null : { id: s.id, top, right }))
                      }}
                    >
                      <MoreHorizontal size={14} />
                    </button>
                    {recentMenu?.id === s.id && (
                      <div className="rail-recent-menu" role="menu" tabIndex={-1} style={{ top: recentMenu.top, right: recentMenu.right }}>
                        <button type="button" role="menuitem" onClick={() => void renameRecent(s)}><IconPencil size={13} />重命名</button>
                        <button type="button" role="menuitem" onClick={() => void pinRecent(s)}><IconPin size={13} />{s.pinned ? "取消置顶" : "置顶"}</button>
                        <button type="button" role="menuitem" className="danger" onClick={() => void deleteRecent(s)}><IconTrash size={13} />删除</button>
                      </div>
                    )}
                  </div>
                )
                  })}
                </div>
              ))}
            </div>
            <button type="button" className="rail-recent-all" onClick={openAllHistory}>管理全部对话</button>
          </div>}
        </div>
        <div className="rail-bottom">
          <div className="rail-account-wrap">
            <button type="button" className="rail-account" onClick={(e) => { e.stopPropagation(); setAccountMenuOpen((o) => !o); setRecentMenu(null) }} title="账户与设置" aria-label="账户与设置" aria-haspopup="menu" aria-expanded={accountMenuOpen}>
              <span className="rail-avatar">{me.is_guest ? "访" : (me.user.email || "U").slice(0, 1).toUpperCase()}</span>
              <span className="rail-account-info">
                <b>{me.is_guest ? "访客模式" : me.user.email.split("@")[0]}</b>
                <small>{me.is_guest ? "登录解锁完整功能" : me.user.email}</small>
              </span>
              <span className="rail-account-more" aria-hidden="true"><MoreHorizontal size={16} /></span>
            </button>
            {accountMenuOpen && (
              <div className="rail-account-menu" role="menu" tabIndex={-1}>
                {me.is_guest && (
                  <button type="button" role="menuitem" className="primary" onClick={() => { setAccountMenuOpen(false); mobileGo(() => setShowLogin(true)) }}>登录 / 注册</button>
                )}
                <button type="button" role="menuitem" onClick={() => { setAccountMenuOpen(false); mobileGo(() => setView("settings")) }}><IconGear size={15} />设置</button>
                <button type="button" role="menuitem" onClick={() => { setAccountMenuOpen(false); mobileGo(openFeedback) }}><IconFeedback size={15} />问题反馈</button>
                <button type="button" role="menuitem" onClick={() => { setAccountMenuOpen(false); mobileGo(() => setView("help")) }}><IconHelp size={15} />帮助与关于</button>
                {!me.is_guest && (
                  <button type="button" role="menuitem" className="danger" onClick={() => { setAccountMenuOpen(false); mobileGo(() => { void logout() }) }}><IconLogout size={15} />退出登录</button>
                )}
              </div>
            )}
          </div>
          <button type="button" className="rail-settings-btn" onClick={() => { setAccountMenuOpen(false); mobileGo(() => setView("settings")) }} title="设置" aria-label="设置"><IconGear size={16} /></button>
        </div>
      </aside>
      <main className="main" id="main-content" tabIndex={-1}>
        {view !== "chat" && view !== "agent" && (
          <div className="mobile-page-bar">
            <button type="button" onClick={() => openMobileNav()} aria-label="打开导航菜单" title="打开导航菜单"><ArrowLeft size={19} aria-hidden="true" /></button>
            <span className="mobile-page-bar-title">{{ tasks: "任务", library: "资料库", automation: "自动化", tools: "工具", exam: "改试卷助手", checkup: "项目体检", research: "资料研究", custom: "专项工具", settings: "设置", help: "帮助与关于", remote: "移动远控", notfound: "页面不存在" }[view] || "Badseed"}</span>
          </div>
        )}
        <div className="chat-main-wrap" style={{ display: view === "chat" ? "flex" : "none", flex: 1, minHeight: 0, flexDirection: "column" }}>
          <Chat key={chatKey} me={me} models={models} autoInfo={autoInfo} recentSessions={recent} hidden={view !== "chat" || chatCompare} onUsage={() => { void refreshMe() }} drawerSignal={drawerSignal} assistant={activeAssistant} assistants={assistants} onSelectAssistant={(a) => setActiveAssistant(a)} onOpenSettings={openCapSettings} onOpenCompare={() => { setChatCompare(true); setRecentMenu(null) }} onOpenWorkspaceTemplate={(prompt) => { try { localStorage.setItem("bs_agent_seed", prompt) } catch { /* 忽略 */ } setAgentInitialSession(""); setView("agent"); void loadRecents() }} onOpenAgentTask={(sid) => { setAgentInitialSession(sid); setView("agent"); void loadRecents() }} onOpenMobileHome={openMobileNav} projectName={activeProject?.name || "主工作区"} />
          {chatCompare && (
            <div className="chat-compare-pane">
              <div className="chat-compare-head">
                <button type="button" className="btn small ghost" onClick={() => setChatCompare(false)}>← 返回对话</button>
                <b>多模型对比</b>
                <span className="small muted">同一个问题，两个模型并排回答</span>
              </div>
              <Suspense fallback={<PageLoading label="正在打开多模型对比…" />}>
                <Compare models={models} hidden={false} onUsage={() => { void refreshMe() }} onNav={(v) => { if (v === "settings") openCapSettings(); else setView(v as View) }} />
              </Suspense>
            </div>
          )}
        </div>
        <Suspense fallback={<PageLoading />}>
        {view === "agent" && (me.is_guest
          ? <GuestGate title="工作区 · 智能体" desc="它会在真实工作区里按需读写文件、运行命令并保存产物，属于深度使用功能。直接聊天、协作和自定义模型不需要登录。" onLogin={() => setShowLogin(true)} onBack={() => setView("chat")} />
          : <Agent models={models} initialSessionId={agentInitialSession} onInitialSessionConsumed={() => setAgentInitialSession("")} onBack={() => { setChatCompare(false); setView("chat") }} />)}
        {view === "exam" && (me.is_guest
          ? <GuestGate title="专项 · 改试卷助手" desc="批改任务会保存你的题目、答题卡和成绩结果，登录后即可使用完整工作流。" onLogin={() => setShowLogin(true)} onBack={() => setView("chat")} />
          : <ExamGrader onBack={() => setHubTab("tools", "specialties")} onOpenSettings={() => setView("settings")} />)}
        {view === "checkup" && (me.is_guest
          ? <GuestGate title="专项 · 项目体检" desc="项目体检会在工作区运行诊断并生成报告，登录后即可使用完整工作流。" onLogin={() => setShowLogin(true)} onBack={() => setView("chat")} />
          : <SpecialtyRunner kind="project-checkup" onBack={() => setHubTab("tools", "specialties")} />)}
        {view === "research" && (me.is_guest
          ? <GuestGate title="专项 · 资料调研" desc="资料调研会把带来源的报告保存到工作区，登录后即可使用完整工作流。" onLogin={() => setShowLogin(true)} onBack={() => setView("chat")} />
          : <SpecialtyRunner kind="material-research" onBack={() => setHubTab("tools", "specialties")} />)}
        {view === "custom" && (me.is_guest
          ? <GuestGate title="专项 · 自定义插件" desc="自定义专项会在你的工作区执行并调用插件声明的技能，登录后即可使用。" onLogin={() => setShowLogin(true)} onBack={() => setView("chat")} />
          : <SpecialtyPluginRunner name={customPluginName} onBack={() => setHubTab("tools", "specialties")} />)}
        {view === "library" && (
          <div className="hub">
            <div className="hub-top">
              <div className="hub-top-inner">
                <div className="hub-title">
                  <h2>资料库</h2>
                  <p className="lead">资料、工作区产物、笔记和关于你的记忆，统一放在这里。</p>
                </div>
                <div className="hub-tabs" role="tablist" aria-label="资料库分区">
                  <button type="button" role="tab" aria-selected={libraryTab === "files"} className={`hub-tab ${libraryTab === "files" ? "on" : ""}`} onClick={() => setHubTab("library", "files")}><IconFolder size={15} />资料</button>
                  <button type="button" role="tab" aria-selected={libraryTab === "artifacts"} className={`hub-tab ${libraryTab === "artifacts" ? "on" : ""}`} onClick={() => setHubTab("library", "artifacts")}><IconTerminal size={15} />产物</button>
                  <button type="button" role="tab" aria-selected={libraryTab === "notes"} className={`hub-tab ${libraryTab === "notes" ? "on" : ""}`} onClick={() => setHubTab("library", "notes")}><IconPencil size={15} />笔记</button>
                  <button type="button" role="tab" aria-selected={libraryTab === "memory"} className={`hub-tab ${libraryTab === "memory" ? "on" : ""}`} onClick={() => setHubTab("library", "memory")}><IconUser size={15} />关于我</button>
                </div>
              </div>
            </div>
            <div className="hub-body">
              {libraryTab === "files" && <Files focus={fileFocus} />}
              {libraryTab === "artifacts" && <Artifacts onOpenWorkspace={() => setView("agent")} onContinueChat={(prompt) => { try { localStorage.setItem("bs_chat_seed", prompt) } catch { /* 忽略 */ } setChatCompare(false); setChatKey((k) => k + 1); setView("chat") }} />}
              {libraryTab === "notes" && <Notes focus={noteFocus} />}
              {libraryTab === "memory" && <Memory />}
            </div>
          </div>
        )}
        {view === "tools" && (
          <div className="hub hub-tools">
            <div className="hub-top">
              <div className="hub-top-inner">
                <div className="hub-title">
                  <h2>工具</h2>
                  <p className="lead">专用助手、专项工具、远程工作区与多模型对比；多模型对比也可以在对话里随时打开。</p>
                </div>
                <div className="hub-tabs" role="tablist" aria-label="工具分区">
                  <button type="button" role="tab" aria-selected={toolsTab === "assistants"} className={`hub-tab ${toolsTab === "assistants" ? "on" : ""}`} onClick={() => setHubTab("tools", "assistants")}><IconRobot size={15} />助手与技能</button>
                  <button type="button" role="tab" aria-selected={toolsTab === "specialties"} className={`hub-tab ${toolsTab === "specialties" ? "on" : ""}`} onClick={() => setHubTab("tools", "specialties")}><IconGlobe size={15} />专项工具</button>
                  <button type="button" role="tab" aria-selected={toolsTab === "compare"} className={`hub-tab ${toolsTab === "compare" ? "on" : ""}`} onClick={() => setHubTab("tools", "compare")}><IconColumns size={15} />多模型对比</button>
                  <button type="button" role="tab" aria-selected={toolsTab === "remote"} className={`hub-tab ${toolsTab === "remote" ? "on" : ""}`} onClick={() => setHubTab("tools", "remote")}><Server size={15} />远程工作区</button>
                </div>
              </div>
            </div>
            <div className="hub-body">
              {toolsTab === "assistants" && <Assistants onUse={(a) => { setActiveAssistant(a); setChatCompare(false); setChatKey((k) => k + 1); setView("chat") }} />}
              {toolsTab === "specialties" && (
                <Specialties
                  onlyExam
                  onOpenExam={() => setView("exam")}
                  onOpenCheckup={() => setView("checkup")}
                  onOpenResearch={() => setView("research")}
                  onOpenCustom={openCustomSpecialty}
                  onOpenAgent={(prompt) => { try { localStorage.setItem("bs_agent_seed", prompt) } catch { /* 忽略 */ } setView("agent") }}
                  onOpenChat={(prompt) => { try { localStorage.setItem("bs_chat_seed", prompt) } catch { /* 忽略 */ } setChatCompare(false); setChatKey((k) => k + 1); setView("chat") }}
                />
              )}
              {toolsTab === "compare" && <Compare models={models} hidden={false} onUsage={() => { void refreshMe() }} onNav={(v) => { if (v === "settings") openCapSettings(); else setView(v as View) }} />}
              {toolsTab === "remote" && (me.is_guest
                ? <GuestGate title="远程工作区" desc="远程工作区需要登录后使用：加密托管远程凭据、绑定项目目录、同步文件并执行远程命令。" onLogin={() => setShowLogin(true)} onBack={() => setHubTab("tools", "assistants")} />
                : <RemoteWorkspace />)}
            </div>
          </div>
        )}
        {view === "tasks" && (me.is_guest
          ? <GuestGate title="任务中心" desc="任务中心会汇总你的工作区任务、批改和提醒，登录后即可跨会话查看进度、停止任务与接着做。" onLogin={() => setShowLogin(true)} onBack={() => setView("chat")} />
          : <TaskCenter onOpenAgentSession={openAgentSession} onOpenExam={() => setView("exam")} onOpenAutomation={() => { setAutoTab("reminders"); setView("automation"); setNotifSignal((n) => n + 1) }} />)}
        {view === "automation" && (me.is_guest
          ? <GuestGate title="自动化 · 提醒与通知" desc="定时任务、提醒、Webhook 推送等属于完整应用功能，登录后即可使用；普通聊天与协作始终开放。" onLogin={() => setShowLogin(true)} onBack={() => setView("chat")} />
          : <Automation notifSignal={notifSignal} tab={autoTab} onTab={(t) => { setAutoTab(t); try { window.history.pushState({ view: "automation" }, "", t === "reminders" ? "/automation" : "/automation?tab=" + t) } catch { /* 忽略 */ } }} onRead={(n) => setUnread(typeof n === "number" ? n : 0)} />)}
        {view === "help" && <Help />}
        {view === "notfound" && (
          <div className="page"><div className="page-col"><div className="card">
            <h2>页面不存在或已迁移</h2>
            <p className="muted" style={{ margin: "10px 0 16px", lineHeight: 1.8 }}>这个地址已经不再使用。改试卷、项目体检、资料调研和自定义专项现在统一收在「工具 → 专项工具」里。</p>
            <div className="row">
              <button type="button" className="btn primary" onClick={() => setView("tools")}>打开工具</button>
              <button type="button" className="btn" onClick={() => setView("chat")}>回到对话</button>
            </div>
          </div></div></div>
        )}
        {view === "remote" && (me.is_guest
          ? <GuestGate title="移动远控配对" desc="手机扫码配对需要登录与电脑端同一账号，并由电脑端确认允许后才可建立连接。" onLogin={() => setShowLogin(true)} onBack={() => setView("chat")} />
          : <RemotePair />)}
        {view === "settings" && <Settings me={me} models={models} autoInfo={autoInfo} onUsage={() => { void refreshMe() }} onModelsChanged={() => { void loadModels() }} onNav={(v) => {
            if (v === "memory" || v === "notes") setHubTab("library", v)
            else if (v === "compare") { setChatCompare(true); setView("chat") }
            else setView("help")
          }} onLogout={logout} onLogin={() => setShowLogin(true)} />}
        </Suspense>
      </main>
      <CommandPalette
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        actions={paletteActions}
        recent={recent}
        onOpenSession={(s) => openRecent(s)}
        onOpenNote={openPaletteNote}
        onOpenFile={openPaletteFile}
      />
    </div>
  )
}