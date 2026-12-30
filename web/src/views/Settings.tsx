import { useEffect, useState } from "react"
import { centerActiveTab } from "../ux"
import { api, type AutoModelInfo, type Me, type Model } from "../api"
import { IconSearch, IconTrash } from "../components/Icons"
import { toast } from "sonner"
import { CodeSearchSettings } from "../components/CodeSearchSettings"
import { McpAccessCard, PluginConfigsPanel } from "../components/PluginExtensions"
import { uiConfirm, uiPrompt } from "../components/DialogHost"
import { openFeedback } from "../components/FeedbackDialog"
import { disablePush, enablePush, getPushStatus, pushSupported, type PushStatus } from "../push"
import { promptPwaInstall, usePwaInstall } from "../pwaInstall"
import { ExternalAgentImport } from "../components/ExternalAgentImport"

type Cmd = { id: number; title: string; content: string; example?: string; enabled?: boolean; sort_order?: number; created_at?: number }
type ModelPreset = { id: string; name: string; base_url: string; key_hint: string; note: string; models: string[] }

type MineModel = { id: string; name: string; base_url: string; key_hint: string; model: string; vision: boolean; context: number }
type PayOrder = { id: string; amount_micro: number; title: string; channel: string; status: string; created_at: number; paid_at: number; expires_at?: number; refunded_micro?: number; refunded_at?: number; refund_reason?: string }
type BillingSummary = { balance_micro: number; total_credit_micro: number; total_consume_micro: number; total_refund_micro: number; recent_consume_micro: number; ledger_count: number; order_count: number; pending_count: number }
type PayPkg = { id: string; yuan: number }
type PayInfo = { enabled: boolean; types: string[]; packages: PayPkg[]; orders: PayOrder[]; orders_total?: number; balance_micro?: number; expires_hours?: number }
type BalanceEntry = { id: number; delta_micro: number; balance_after_micro: number; kind: string; ref_id?: string; note?: string; created_at: number }
const LEDGER_LABEL: Record<string, string> = { recharge: "在线充值", redeem: "兑换码充值", admin_adjust: "管理员调整", consume: "模型消耗", refund: "退款扣回" }
const PAY_STATUS_LABEL: Record<string, string> = { pending: "待支付", paid: "已到账", closed: "已关闭", partially_refunded: "部分退款", refunded: "已退款" }
type CapSecret = { set: boolean; hint: string }
type ApiToken = { id: number; name: string; prefix: string; scope: string; created_at: number; last_used_at: number }
const TOKEN_SCOPE_LABEL: Record<string, string> = { full: "完整权限", tasks: "仅任务", read: "只读" }
type CapMine = { configured: boolean; mode: string; values: Record<string, string>; secrets: Record<string, CapSecret> }
type Capabilities = {
  platform: {
    search: { ready: boolean; provider: string; summary: string }
    stt: { ready: boolean; summary: string }
    tts: { ready: boolean; summary: string }
    image: { ready: boolean; summary: string }
    realtime: { ready: boolean; summary: string }
  }
  mine: { search: CapMine; stt: CapMine; tts: CapMine; image: CapMine; realtime: CapMine }
}
const CH_LABEL: Record<string, string> = { alipay: "支付宝", wxpay: "微信支付", qqpay: "QQ 钱包" }
function looksVisionModel(id: string): boolean {
  const s = id.toLowerCase()
  return /(gpt-4o|gpt-4\.1|gpt-4\.5|gpt-[5-9]|o[3-9]\b|claude|gemini|vision|vl\b|qwen.*vl|qvq|llava|pixtral|glm-[0-9.]+v|doubao.*vision|kimi.*vision|grok.*vision|internvl|minicpm-v|step-1v|yi-vision)/.test(s)
}

function groupMineModels(list: MineModel[]) {
  const map = new Map<string, { key: string; base_url: string; key_hint: string; items: MineModel[] }>()
  for (const m of list) {
    const base = m.base_url.replace(/\/+$/, "")
    const key = base + "|" + m.key_hint
    let g = map.get(key)
    if (!g) { g = { key, base_url: base, key_hint: m.key_hint, items: [] }; map.set(key, g) }
    g.items.push(m)
  }
  return Array.from(map.values())
}
function modelHost(base: string) {
  try { return new URL(base).host || base } catch { return base }
}

function settingsTabFromUrl(): "account" | "models" | "prefs" | "support" {
  if (typeof window === "undefined") return "account"
  // ZCode 对齐：每个设置分区有独立 URL（/settings/account|models|prefs|support），旧 ?tab= 深链继续兼容。
  const seg = window.location.pathname.replace(/\/+$/, "").split("/")[2] || ""
  if (seg === "models" || seg === "cap") return "models"
  if (seg === "prefs") return "prefs"
  if (seg === "support") return "support"
  if (seg === "account" || seg === "") {
    const t = new URLSearchParams(window.location.search).get("tab")
    if (t === "cap" || t === "models") return "models"
    if (t === "prefs") return "prefs"
    if (t === "support") return "support"
  }
  return "account"
}

type SettingsSearchItem = { tab: "account" | "models" | "prefs" | "support"; target: string; label: string; hint: string; keywords: string }
const SETTINGS_SEARCH_ITEMS: SettingsSearchItem[] = [
  { tab: "account", target: "set-account", label: "账户与安全", hint: "登录、密码、两步验证、数据导出", keywords: "账户 账号 密码 邮箱 登录 注册 退出 两步验证 TOTP 导出 数据 隐私 注销" },
  { tab: "account", target: "billing-card", label: "余额与充值", hint: "余额、充值档位、订单、退款、资金明细、账单 CSV", keywords: "余额 充值 订单 支付 退款 流水 账单 资金 CSV 兑换码 续付" },
  { tab: "models", target: "capabilities-card", label: "能力自检", hint: "服务/模型/语音/图像/搜索逐项真实自检", keywords: "能力 自检 健康 测试 诊断 服务 模型 语音 图像 搜索" },
  { tab: "models", target: "capabilities-card", label: "我的模型与能力（自带 Key）", hint: "接口地址、Key、模型名、语音/图像/搜索/实时语音配置", keywords: "模型 接口 地址 Key API 密钥 语音 图像 绘图 搜索 实时 预设 BYOK 自动路由 语义 代码搜索" },
  { tab: "prefs", target: "set-appearance", label: "外观与主题", hint: "浅色 / 深色主题切换", keywords: "外观 主题 浅色 深色 暗色 显示 模式" },
  { tab: "prefs", target: "set-commands", label: "快捷指令", hint: "自定义 / 指令与常用提示词", keywords: "快捷指令 命令 slash 指令 自定义 提示词 润色" },
  { tab: "prefs", target: "set-push", label: "通知推送（浏览器 / 后台推送）", hint: "PWA 安装、后台推送与通知权限", keywords: "通知 推送 PWA 后台 安装 权限 提醒" },
  { tab: "support", target: "set-feedback", label: "问题反馈", hint: "提交故障、建议或疑问", keywords: "反馈 问题 故障 建议 Bug 联系 客服" },
  { tab: "support", target: "set-help", label: "帮助与关于", hint: "使用说明、快捷键、版本信息、隐私协议", keywords: "帮助 关于 版本 快捷键 使用说明 隐私 协议" },
]

export function Settings({ me, models, autoInfo, onUsage, onModelsChanged, onNav, onLogout, onLogin }: { me: Me; models: Model[]; autoInfo?: AutoModelInfo | null; onUsage: () => void; onModelsChanged: () => void; onNav?: (v: "notes" | "compare" | "memory" | "help") => void; onLogout: () => void; onLogin: () => void }) {
  const isGuest = !!me.is_guest
  const [code, setCode] = useState("")
  const [msg, setMsg] = useState("")
  const [err, setErr] = useState("")
  const [pwOpen, setPwOpen] = useState(false)
  const [pwSet, setPwSet] = useState(!!me.has_password)
  const [curPw, setCurPw] = useState("")
  const [newPw, setNewPw] = useState("")
  const [newPw2, setNewPw2] = useState("")
  const [pwErr, setPwErr] = useState("")
  const [pwBusy, setPwBusy] = useState(false)
  const [notifPerm, setNotifPerm] = useState<string>(() => ("Notification" in window ? Notification.permission : "unsupported"))
  const pwa = usePwaInstall()
  const [installMsg, setInstallMsg] = useState("")
  const [theme, setTheme] = useState(localStorage.getItem("bs_theme") || "light")
  const [density, setDensity] = useState<"comfortable" | "compact">(() => (localStorage.getItem("bs_density") === "compact" ? "compact" : "comfortable"))
  const [reduceMotion, setReduceMotion] = useState<boolean>(() => localStorage.getItem("bs_reduce_motion") === "1")
  const [cmds, setCmds] = useState<Cmd[]>([])
  const [cEditId, setCEditId] = useState<number | null>(null)
  const [cTitle, setCTitle] = useState("")
  const [cContent, setCContent] = useState("")
  const [cExample, setCExample] = useState("")
  const [cErr, setCErr] = useState("")
  const [myModels, setMyModels] = useState<MineModel[]>([])
  const [mEditId, setMEditId] = useState<string | null>(null)
  const [testingId, setTestingId] = useState<string>("")
  const [mName, setMName] = useState("")
  const [mUrl, setMUrl] = useState("")
  const [mKey, setMKey] = useState("")
  const [mModel, setMModel] = useState("")
  const [mVision, setMVision] = useState(false)
  const [mErr, setMErr] = useState("")
  const [mMsg, setMMsg] = useState("")
  const [mDiscovering, setMDiscovering] = useState(false)
  const [mDiscovered, setMDiscovered] = useState<string[]>([])
  const [mDiscoverFilter, setMDiscoverFilter] = useState("")
  const [mSelected, setMSelected] = useState<Set<string>>(new Set())
  const [mAddBusy, setMAddBusy] = useState(false)
  const [mAddOpen, setMAddOpen] = useState(false)
  const [mPresets, setMPresets] = useState<ModelPreset[]>([])
  const [mPresetId, setMPresetId] = useState("")
  const [mTestRes, setMTestRes] = useState<Record<string, { ok: boolean; text: string }>>({})
  const [pay, setPay] = useState<PayInfo | null>(null)
  const [payPkg, setPayPkg] = useState("p10")
  const [payCh, setPayCh] = useState("")
  const [payMsg, setPayMsg] = useState("")
  const [payErr, setPayErr] = useState("")
  const [paying, setPaying] = useState(false)
  const [ledger, setLedger] = useState<BalanceEntry[]>([])
  const [ledgerTotal, setLedgerTotal] = useState(0)
  const [ledgerBusy, setLedgerBusy] = useState(false)
  const [billingSummary, setBillingSummary] = useState<BillingSummary | null>(null)
  const platformModelCount = models.filter((m) => !m.mine).length
  const [hookUrl, setHookUrl] = useState("")
  const [hookMsg, setHookMsg] = useState("")
  const [hookErr, setHookErr] = useState("")
  const [pushStatus, setPushStatus] = useState<PushStatus | null>(null)
  const [pushBusy, setPushBusy] = useState(false)
  const [pushMsg, setPushMsg] = useState("")
  const [pushErr, setPushErr] = useState("")
  const [capTab, setCapTab] = useState<"model" | "voice" | "image" | "search">("model")
  const [settingsTab, setSettingsTab] = useState<"account" | "models" | "prefs" | "support">(() => settingsTabFromUrl())
  const [settingsSearch, setSettingsSearch] = useState("")
  const settingsSearchHits = settingsSearch.trim()
    ? SETTINGS_SEARCH_ITEMS.filter((it) => (it.label + " " + it.hint + " " + it.keywords).toLowerCase().includes(settingsSearch.trim().toLowerCase())).slice(0, 8)
    : []
  function goToSettingItem(it: SettingsSearchItem) {
    setSettingsSearch("")
    setSettingsTab(it.tab)
    const target = "/settings/" + it.tab
    if (window.location.pathname + window.location.search !== target) {
      try { window.history.pushState({ view: "settings" }, "", target) } catch { /* 忽略 */ }
    }
    window.setTimeout(() => {
      const el = document.getElementById(it.target)
      if (!el) return
      el.scrollIntoView({ behavior: "smooth", block: "center" })
      el.classList.add("settings-flash")
      window.setTimeout(() => el.classList.remove("settings-flash"), 1300)
    }, 160)
  }
  useEffect(() => {
    const t = window.setTimeout(() => {
      centerActiveTab(document)
      // 切换设置分区回到顶部，避免带着上一个分区的滚动位置落到新内容中段。
      const page = document.querySelector(".settings-panel")?.closest<HTMLElement>(".page")
      if (page) page.scrollTop = 0
    }, 60)
    return () => window.clearTimeout(t)
  }, [settingsTab])
  const [caps, setCaps] = useState<Capabilities | null>(null)
  const [capMsg, setCapMsg] = useState("")
  const [capErr, setCapErr] = useState("")
  const [capLoadErr, setCapLoadErr] = useState("")
  const [health, setHealth] = useState<{ ok: boolean; version?: string; sandbox?: string } | null>(null)
  const [checkBusy, setCheckBusy] = useState(false)
  const [checkMsg, setCheckMsg] = useState("")
  const [capProbes, setCapProbes] = useState<Record<string, { state: "testing" | "ok" | "err" | "off"; text: string }>>({})
  const [capProbeDetail, setCapProbeDetail] = useState("")
  const [capReady, setCapReady] = useState(false)
  const [sttBase, setSttBase] = useState("")
  const [sttKey, setSttKey] = useState("")
  const [sttModel, setSttModel] = useState("")
  const [ttsBase, setTtsBase] = useState("")
  const [ttsKey, setTtsKey] = useState("")
  const [ttsModel, setTtsModel] = useState("")
  const [ttsVoice, setTtsVoice] = useState("")
  const [rtBase, setRtBase] = useState("")
  const [rtKey, setRtKey] = useState("")
  const [rtModel, setRtModel] = useState("")
  const [rtVoice, setRtVoice] = useState("")
  const [imageBase, setImageBase] = useState("")
  const [imageKey, setImageKey] = useState("")
  const [imageModel, setImageModel] = useState("")
  const [sProvider, setSProvider] = useState("bing")
  const [sSearx, setSSearx] = useState("")
  const [sBase, setSBase] = useState("")
  const [sKey, setSKey] = useState("")
  const [sTesting, setSTesting] = useState(false)
  const [tokens, setTokens] = useState<ApiToken[]>([])
  const [tokenName, setTokenName] = useState("")
  const [tokenScope, setTokenScope] = useState("full")
  const [newToken, setNewToken] = useState("")
  const [tokenErr, setTokenErr] = useState("")
  const [tokenMsg, setTokenMsg] = useState("")
  // 设置分区与地址栏同步：刷新/前进后退能回到同一个分区，从别处跳到本页也能立即切过去
  useEffect(() => {
    const onPop = () => { if (window.location.pathname.startsWith("/settings")) setSettingsTab(settingsTabFromUrl()) }
    window.addEventListener("popstate", onPop)
    return () => window.removeEventListener("popstate", onPop)
  }, [])

  useEffect(() => { if (isGuest) return; api<{ url: string }>("/api/notify-webhook").then((d) => setHookUrl(d.url || "")).catch(() => { /* 忽略 */ }) }, [isGuest])
  async function refreshPushStatus() {
    if (isGuest || !pushSupported()) return
    try { setPushStatus(await getPushStatus()) } catch (e: any) { setPushErr(e.message || "读取推送状态失败") }
  }
  useEffect(() => {
    void refreshPushStatus()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- isGuest 变化（含挂载）时读取一次推送状态；refreshPushStatus 只读最新状态
  }, [isGuest])
  async function turnOnPush() {
    setPushErr(""); setPushMsg(""); setPushBusy(true)
    try {
      const st = pushStatus || await getPushStatus()
      const next = await enablePush(st.public_key)
      setPushStatus(next)
      setPushMsg("后台推送已开启：关闭页面或锁屏后，提醒与任务通知也会送达")
    } catch (e: any) { setPushErr(e.message || "开启后台推送失败") }
    finally { setPushBusy(false) }
  }
  async function turnOffPush() {
    setPushErr(""); setPushMsg(""); setPushBusy(true)
    try { setPushStatus(await disablePush()); setPushMsg("当前设备已关闭后台推送") }
    catch (e: any) { setPushErr(e.message || "关闭后台推送失败") }
    finally { setPushBusy(false) }
  }
  async function testPush() {
    setPushErr(""); setPushMsg(""); setPushBusy(true)
    try { await api("/api/push/test", { method: "POST" }); setPushMsg("测试推送已发送，请查看系统通知栏") }
    catch (e: any) { setPushErr(e.message || "测试推送失败") }
    finally { setPushBusy(false) }
  }
  async function loadTokens() {
    try {
      const d = await api<{ tokens: ApiToken[] }>("/api/tokens")
      setTokens(d.tokens || [])
    } catch (e: any) { setTokenErr(e.message || "加载令牌失败") }
  }
  useEffect(() => { if (!isGuest) void loadTokens() /* eslint-disable-next-line react-hooks/exhaustive-deps */ }, [isGuest])
  async function createToken() {
    setTokenErr(""); setTokenMsg(""); setNewToken("")
    try {
      const d = await api<{ token: string; name: string }>("/api/tokens", { method: "POST", body: JSON.stringify({ name: tokenName, scope: tokenScope }) })
      setNewToken(d.token)
      setTokenName("")
      setTokenMsg("令牌已创建。它只显示这一次，请立即复制保存。")
      await loadTokens()
    } catch (e: any) { setTokenErr(e.message || "创建令牌失败") }
  }
  async function removeToken(t: ApiToken) {
    if (!(await uiConfirm({ title: `删除令牌「${t.name}」？`, description: "使用这个令牌的 CLI / SDK / 脚本会立即失去访问权限。", confirmText: "删除令牌", danger: true }))) return
    setTokenErr(""); setTokenMsg("")
    try { await api(`/api/tokens/${t.id}`, { method: "DELETE" }); await loadTokens() }
    catch (e: any) { setTokenErr(e.message || "删除令牌失败") }
  }
  useEffect(() => {
    // 支持 /settings/models 与旧 /settings?tab=cap 深链直接定位到「模型与能力」
    const isModelsPath = window.location.pathname.replace(/\/+$/, "").endsWith("/settings/models")
    if (!isModelsPath && new URLSearchParams(window.location.search).get("tab") !== "cap") return
    setSettingsTab("models")
    const t = setTimeout(() => {
      document.getElementById("capabilities-card")?.scrollIntoView({ behavior: "smooth", block: "start" })
    }, 260)
    return () => clearTimeout(t)
  }, [])

  async function loadCmds() {
    try {
      const d = await api<{ commands: Cmd[] }>("/api/commands")
      setCmds(d.commands || [])
    } catch (e: any) {
      setCErr(e.message || "加载快捷指令失败")
    }
  }
  async function loadMyModels(): Promise<MineModel[]> {
    try {
      const d = await api<{ models: MineModel[] }>("/api/user-models")
      const list = d.models || []
      setMyModels(list)
      return list
    } catch (e: any) {
      setMErr(e.message || "加载我的模型失败")
      return []
    }
  }
  async function loadPresets() {
    try {
      const d = await api<{ presets: ModelPreset[] }>("/api/model-presets")
      setMPresets(d.presets || [])
    } catch { /* 预设只是填写辅助，失败不影响手动配置 */ }
  }
  function applyModelPreset(id: string) {
    setMPresetId(id); setMErr(""); setMMsg(""); setMDiscovered([]); setMSelected(new Set()); setMDiscoverFilter("")
    const p = mPresets.find((x) => x.id === id)
    if (!p) return
    setMUrl(p.base_url)
    if (p.models?.length) {
      setMModel(p.models[0]); setMVision(looksVisionModel(p.models[0]))
      setMMsg(`已选「${p.name}」，接口地址和常用模型已填好；填上 API Key 后可直接添加，或点「识别可用模型」读取账号可用列表。`)
    } else {
      setMModel(""); setMVision(false)
      setMMsg(`已选「${p.name}」，接口地址已填好；填上 API Key 后点「识别可用模型」或手动填写模型 ID。`)
    }
  }
  async function loadLedger(offset = 0) {
    if (isGuest) return
    setLedgerBusy(true)
    try {
      const d = await api<{ entries: BalanceEntry[]; total: number }>(`/api/billing/ledger?limit=10&offset=${offset}`)
      setLedgerTotal(d.total || 0)
      setLedger((prev) => offset === 0 ? (d.entries || []) : [...prev, ...(d.entries || [])])
    } catch {
      /* 流水加载失败不影响充值区其他功能 */
    } finally {
      setLedgerBusy(false)
    }
  }

  async function loadPay() {
    if (isGuest) return
    try {
      const d = await api<PayInfo>("/api/pay/info")
      setPay(d)
      if (d.types?.length && !d.types.includes(payCh)) setPayCh(d.types[0])
      if (d.packages?.length && !d.packages.some((p) => p.id === payPkg)) setPayPkg(d.packages[0].id)
      try { setBillingSummary(await api<BillingSummary>("/api/billing/summary")) } catch { /* 汇总失败不影响充值 */ }
      await loadLedger(0)
    } catch {
      /* 忽略 */
    }
  }

  async function checkOrder(id: string, silent = false) {
    try {
      const d = await api<{ order: PayOrder }>(`/api/pay/status?id=${encodeURIComponent(id)}`)
      if (d.order.status === "paid") {
        setPayMsg(`支付成功，已到账 ¥${(d.order.amount_micro / 1_000_000).toFixed(2)}`)
        setPayErr("")
        onUsage()
      } else if (d.order.status === "closed") {
        if (!silent) { setPayErr("订单已关闭或超过支付有效期，请重新下单"); setPayMsg("") }
      } else if (d.order.status === "refunded") {
        if (!silent) { setPayErr("这笔订单已经退款"); setPayMsg("") }
      } else if (!silent) {
        setPayErr("这笔订单还没有支付成功；如果已经付过款，请稍等几秒再点「刷新状态」")
        setPayMsg("")
      }
      await loadPay()
      return d.order.status === "paid"
    } catch (e: any) {
      if (!silent) setPayErr(e.message)
      return false
    }
  }

  async function resumeOrder(o: PayOrder) {
    setPayErr(""); setPayMsg(""); setPaying(true)
    try {
      const d = await api<{ order: PayOrder; pay_url: string }>(`/api/pay/orders/${encodeURIComponent(o.id)}/pay`, { method: "POST" })
      window.location.href = d.pay_url
    } catch (e: any) {
      setPayErr(e.message || "继续支付失败，请刷新订单状态")
      setPaying(false)
      await loadPay()
    }
  }

  async function cancelOrder(o: PayOrder) {
    if (!(await uiConfirm({ title: "取消这笔充值订单？", description: `订单 ${o.id} 关闭后将不能继续支付，需要时请重新下单。`, confirmText: "取消订单", cancelText: "保留订单", danger: true }))) return
    setPayErr(""); setPayMsg("")
    try {
      await api(`/api/pay/orders/${encodeURIComponent(o.id)}/cancel`, { method: "POST" })
      setPayMsg("订单已关闭")
      await loadPay()
      onUsage()
    } catch (e: any) {
      setPayErr(e.message || "取消订单失败")
    }
  }

  async function payNow() {
    if (!pay?.enabled || paying) return
    setPayErr(""); setPayMsg(""); setPaying(true)
    try {
      const d = await api<{ order: PayOrder; pay_url: string }>("/api/pay/create", { method: "POST", body: JSON.stringify({ package_id: payPkg, channel: payCh }) })
      window.location.href = d.pay_url
    } catch (e: any) {
      setPayErr(e.message)
      setPaying(false)
    }
  }

  useEffect(() => {
    void loadCmds()
    // 等模型与能力配置都返回后再允许逐项自检，避免加载间隙点「模型」被误判为未配置。
    void Promise.allSettled([loadMyModels(), loadCaps(), loadPresets()]).finally(() => setCapReady(true))
    void loadPay()
    // 从支付网关跳回来时会带 out_trade_no，自动确认一次到账
    const oid = new URLSearchParams(window.location.search).get("out_trade_no")
    if (oid) {
      window.history.replaceState(null, "", window.location.pathname)
      setPayMsg("正在确认支付结果…")
      void checkOrder(oid, true).then((ok) => {
        if (!ok) {
          setPayMsg("")
          setPayErr("还没有查到到账记录：如果已完成付款，请在下方订单里点「刷新状态」稍等片刻")
        }
      })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 仅挂载时加载设置页的命令、模型、预设、支付套餐并确认回跳订单
  }, [])

  useEffect(() => { setPwSet(!!me.has_password) }, [me.has_password])

  async function savePassword() {
    setPwErr("")
    if (pwSet && !curPw) return setPwErr("请输入当前密码")
    if (newPw.length < 8) return setPwErr("新密码至少 8 位")
    if (!/[A-Za-z]/.test(newPw) || !/\d/.test(newPw)) return setPwErr("新密码需要同时包含字母和数字")
    if (newPw !== newPw2) return setPwErr("两次输入的新密码不一致")
    setPwBusy(true)
    try {
      await api("/api/auth/password", { method: "POST", body: JSON.stringify({ current_password: curPw, new_password: newPw }) })
      setPwSet(true)
      setPwOpen(false); setCurPw(""); setNewPw(""); setNewPw2("")
      toast.success(pwSet ? "登录密码已修改" : "登录密码已设置，下次可用邮箱 + 密码登录")
      onUsage?.()
    } catch (e: any) {
      setPwErr(e.message || "保存失败")
    } finally { setPwBusy(false) }
  }

  async function addMyModel() {
    setMErr(""); setMMsg("")
    const name = (mEditId ? mName.trim() : (mName.trim() || mModel.trim()))
    if (!name || !mUrl.trim() || !mModel.trim()) return setMErr("名称、接口地址、模型 ID 都要填")
    try {
      if (mEditId) {
        await api(`/api/user-models/${mEditId}`, { method: "PUT", body: JSON.stringify({ name, base_url: mUrl, api_key: mKey, model: mModel, vision: mVision }) })
        setMMsg("已保存修改")
      } else {
        await api("/api/user-models", { method: "POST", body: JSON.stringify({ name, base_url: mUrl, api_key: mKey, model: mModel, vision: mVision }) })
        setMMsg("已添加，可在对话页的模型菜单里选它（不扣平台额度）")
      }
      setMEditId(null); setMName(""); setMUrl(""); setMKey(""); setMModel(""); setMVision(false); setMSelected(new Set()); setMDiscovered([]); setMDiscoverFilter(""); setMPresetId("")
      await loadMyModels()
      onModelsChanged()
    } catch (e: any) {
      setMErr(e.message)
    }
  }

  function startEditModel(m: MineModel) {
    setMErr(""); setMMsg(""); setMDiscovered([]); setMDiscoverFilter(""); setMSelected(new Set())
    setMEditId(m.id); setMName(m.name); setMUrl(m.base_url); setMKey(""); setMModel(m.model); setMVision(m.vision)
  }

  function cancelEditModel() {
    setMEditId(null); setMName(""); setMUrl(""); setMKey(""); setMModel(""); setMVision(false); setMErr(""); setMMsg(""); setMDiscovered([]); setMDiscoverFilter(""); setMSelected(new Set()); setMPresetId("")
  }

  // 填好接口地址与 Key 后，识别这个中转站实际可用的模型列表，点选即可切换，避免手打/写死模型 ID。
  async function discoverMyModels() {
    setMErr(""); setMMsg("")
    if (!mUrl.trim()) return setMErr("先填接口地址（如 https://api.deepseek.com/v1）")
    if (!mKey.trim() && !mEditId) return setMErr("填上 API Key 后才能读取这个中转站的可用模型")
    setMDiscovering(true)
    try {
      const d = await api<{ ok: boolean; models: string[]; count: number }>("/api/user-models/discover", {
        method: "POST", timeoutMs: 25000,
        body: JSON.stringify({ base_url: mUrl, api_key: mKey, id: mEditId || "" }),
      })
      const list = d.models || []
      setMDiscovered(list); setMDiscoverFilter(""); setMSelected(new Set())
      if (list.length === 0) {
        setMErr("接口没有返回可用模型，请确认地址是否以 /v1 结尾，或展开下方「手动填写模型 ID」")
      } else if (mEditId) {
        setMMsg(`识别到 ${list.length} 个模型，点一个模型名填入编辑表单`)
      } else {
        setMMsg(`识别到 ${list.length} 个模型：勾选想用的（可多选），再点底部「添加选中的 N 个模型」`)
      }
    } catch (e: any) {
      setMErr(e.message || "识别可用模型失败")
    } finally { setMDiscovering(false) }
  }

  function toggleDiscovered(id: string) {
    if (mEditId) {
      setMModel(id)
      setMVision(looksVisionModel(id))
      setMMsg(`已填入「${id}」，确认名称与看图能力后点「保存修改」`)
      return
    }
    setMSelected((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id); else next.add(id)
      return next
    })
  }

  async function addSelectedModels() {
    setMErr(""); setMMsg("")
    const chosen = mDiscovered.filter((id) => mSelected.has(id))
    if (chosen.length === 0) return setMErr("先勾选至少一个模型")
    if (!mUrl.trim() || (!mKey.trim() && !mEditId)) return setMErr("接口地址和 API Key 都要填")
    setMAddBusy(true)
    try {
      const d = await api<{ added_count: number; skipped_count: number }>("/api/user-models/batch", {
        method: "POST", timeoutMs: 30000,
        body: JSON.stringify({ base_url: mUrl, api_key: mKey, name_prefix: mName.trim(), items: chosen.map((id) => ({ model: id, vision: looksVisionModel(id) })) }),
      })
      const parts = [`已添加 ${d.added_count} 个模型`]
      if (d.skipped_count > 0) parts.push(`跳过 ${d.skipped_count} 个（已存在或达到数量上限）`)
      setMMsg(parts.join("，") + "，可在下方列表测试或管理")
      setMSelected(new Set()); setMDiscovered([]); setMDiscoverFilter(""); setMKey(""); setMAddOpen(false)
      await loadMyModels()
      onModelsChanged()
    } catch (e: any) {
      setMErr(e.message || "批量添加失败")
    } finally { setMAddBusy(false) }
  }

  async function testMyModel(m: MineModel) {
    setTestingId(m.id)
    setMTestRes((p) => ({ ...p, [m.id]: { ok: true, text: "正在向模型发一条极短的真实对话请求（最长等 60 秒）…" } }))
    try {
      const d = await api<{ ok: boolean; ms: number; reply: string }>(`/api/user-models/${m.id}/test`, { method: "POST", timeoutMs: 75000 })
      setMTestRes((p) => ({ ...p, [m.id]: { ok: true, text: `连接成功 · ${d.ms} ms${d.reply ? " · 模型回复：" + d.reply : " · 模型已返回"}` } }))
    } catch (e: any) {
      setMTestRes((p) => ({ ...p, [m.id]: { ok: false, text: `测试失败：${e.message}` } }))
    } finally {
      setTestingId("")
    }
  }

  async function delMyModel(id: string) {
    const m = myModels.find((x) => x.id === id)
    if (!(await uiConfirm({ title: `删除模型「${m?.name || "我的模型"}」？`, description: "删除后对话和特工会改用其他可用模型，需要时再添加即可。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/user-models/${id}`, { method: "DELETE" })
      if (mEditId === id) cancelEditModel()
      await loadMyModels()
      onModelsChanged()
    } catch (e: any) {
      setMErr(e.message)
    }
  }

  async function loadHealth() {
    try {
      const d = await api<{ ok: boolean; version?: string; sandbox?: string }>("/api/health")
      setHealth(d)
      return d
    } catch {
      setHealth({ ok: false })
      return { ok: false }
    }
  }

  function setCapProbe(kind: string, state: "testing" | "ok" | "err" | "off", text: string) {
    setCapProbes((p) => ({ ...p, [kind]: { state, text } }))
    if (state !== "testing") setCapProbeDetail(text)
  }

  function gotoCapTab(tab: "model" | "voice" | "search") {
    setCapTab(tab)
    window.setTimeout(() => document.getElementById("capabilities-card")?.scrollIntoView({ behavior: "smooth", block: "start" }), 40)
  }

  async function probeCapability(kind: "service" | "model" | "vision" | "search" | "stt" | "tts", ctx?: { caps?: Capabilities | null; myModels?: MineModel[]; health?: { ok: boolean; version?: string; sandbox?: string } }) {
    const capsNow = ctx?.caps !== undefined ? ctx.caps : caps
    const mineNow = ctx?.myModels ?? myModels
    if (!capReady && !ctx) {
      setCapProbeDetail("配置还在加载中，请稍候再点一次")
      return
    }
    setCapProbe(kind, "testing", "")
    try {
      if (kind === "service") {
        const h = await loadHealth()
        if (h.ok) setCapProbe(kind, "ok", `服务在线${h.version ? ` · v${h.version}` : ""}${h.sandbox ? ` · 沙箱 ${h.sandbox}` : ""}`)
        else setCapProbe(kind, "err", "服务健康检查未通过，请稍后重试")
        return
      }
      if (kind === "model" || kind === "vision") {
        const autoId = kind === "vision" ? autoInfo?.vision_model_id : autoInfo?.text_model_id
        const target = (autoId ? mineNow.find((m) => m.id === autoId) : undefined)
          || (kind === "vision" ? mineNow.find((m) => m.vision) : mineNow.find((m) => !m.vision) || mineNow[0])
        if (!target) {
          const msg = kind === "vision"
            ? "还没有可看图的模型：请在下方模型连接里添加支持图片输入的模型，并打开「支持看图」"
            : "还没有本账号的模型连接：请在下方「模型」里添加接口地址、Key 与模型名"
          setCapProbe(kind, "off", msg)
          if (kind === "model" || kind === "vision") gotoCapTab("model")
          return
        }
        const d = await api<{ ok: boolean; ms: number; reply: string }>(`/api/user-models/${target.id}/test`, { method: "POST", timeoutMs: 75000 })
        setCapProbe(kind, "ok", `${kind === "vision" ? "看图模型" : "模型"}测试通过：${target.name} · ${d.ms} ms${d.reply ? ` · 回复 ${d.reply}` : ""}`)
        return
      }
      if (kind === "search") {
        const d = await api<{ provider: string; count: number; sample: string }>("/api/capabilities/search/test", { method: "POST", timeoutMs: 25000 })
        const pname = d.provider === "bing" ? "必应" : d.provider === "bocha" ? "博查" : d.provider === "searx" ? "SearXNG" : d.provider
        setCapProbe(kind, "ok", `联网搜索测试通过：${pname} 返回 ${d.count} 条结果，例如《${d.sample}》`)
        return
      }
      const ready = kind === "stt"
        ? !!(capsNow?.platform.stt.ready || capsNow?.mine.stt.configured)
        : !!(capsNow?.platform.tts.ready || capsNow?.mine.tts.configured)
      if (!ready) {
        setCapProbe(kind, "off", `${kind === "stt" ? "语音识别" : "语音合成"}尚未配置：已帮你切到下方「语音」，填写接口地址与 Key 后再点一次测试`)
        gotoCapTab("voice")
        return
      }
      const d = await api<{ ok: boolean; ms: number; bytes?: number; text?: string }>(`/api/capabilities/${kind}/test`, { method: "POST", timeoutMs: 30000 })
      if (kind === "stt") setCapProbe(kind, "ok", `语音识别测试通过：${d.ms} ms${d.text ? ` · 听到「${d.text}」` : " · 接口已正常响应"}`)
      else setCapProbe(kind, "ok", `语音合成测试通过：${d.ms} ms · 返回 ${Math.round((d.bytes || 0) / 1024)} KB 音频`)
    } catch (e: any) {
      setCapProbe(kind, "err", e?.message || "测试失败，请检查配置后重试")
    }
  }

  async function runSelfCheck() {
    if (checkBusy) return
    setCheckBusy(true); setCheckMsg("正在检查服务、模型与能力…"); setCapProbeDetail("")
    try {
      const [h, c, mm] = await Promise.all([loadHealth(), loadCaps(), loadMyModels()])
      const tasks: Promise<void>[] = [
        probeCapability("service", { health: h, caps: c, myModels: mm }),
        probeCapability("model", { health: h, caps: c, myModels: mm }),
        probeCapability("search", { health: h, caps: c, myModels: mm }),
      ]
      if (c?.platform.stt.ready || c?.mine.stt.configured) tasks.push(probeCapability("stt", { caps: c, myModels: mm, health: h }))
      else setCapProbe("stt", "off", "语音识别尚未配置")
      if (c?.platform.tts.ready || c?.mine.tts.configured) tasks.push(probeCapability("tts", { caps: c, myModels: mm, health: h }))
      else setCapProbe("tts", "off", "语音合成尚未配置")
      if (mm.some((m) => m.vision)) tasks.push(probeCapability("vision", { caps: c, myModels: mm, health: h }))
      else setCapProbe("vision", "off", "未配置可看图模型")
      await Promise.allSettled(tasks)
      setCheckMsg("自检完成：已逐项发出真实请求，结果见下方详情；点任意一项也可以单独重测")
    } catch (e: any) {
      setCheckMsg(e?.message || "自检失败，请稍后再试")
    } finally { setCheckBusy(false) }
  }

  useEffect(() => {
    if (settingsTab === "models") void loadHealth()
  }, [settingsTab])

  async function loadCaps() {
    setCapLoadErr("")
    try {
      const d = await api<Capabilities>("/api/capabilities")
      setCaps(d)
      setSttBase(d.mine.stt.values.base || "")
      setSttModel(d.mine.stt.values.model || "")
      setTtsBase(d.mine.tts.values.base || "")
      setTtsModel(d.mine.tts.values.model || "")
      setTtsVoice(d.mine.tts.values.voice || "")
      setRtBase(d.mine.realtime.values.base || "")
      setRtModel(d.mine.realtime.values.model || "")
      setRtVoice(d.mine.realtime.values.voice || "")
      setImageBase(d.mine.image.values.base || "")
      setImageModel(d.mine.image.values.model || "")
      setSProvider(d.mine.search.values.provider || "bing")
      setSSearx(d.mine.search.values.searx_url || "")
      setSBase(d.mine.search.values.api_base || "")
      return d
    } catch (e: any) {
      setCapLoadErr(e.message || "加载能力配置失败")
      return null
    }
  }
  async function saveCapability(kind: "search" | "stt" | "tts" | "image" | "realtime", body: Record<string, string>) {
    setCapErr(""); setCapMsg("")
    try {
      await api(`/api/capabilities/${kind}`, { method: "PUT", body: JSON.stringify({ ...body, mode: "own" }) })
      setCapMsg("已保存并使用你的配置")
      await loadCaps()
    } catch (e: any) { setCapErr(e.message) }
  }
  async function testSearchCapability() {
    setCapErr(""); setCapMsg(""); setSTesting(true)
    try {
      const d = await api<{ provider: string; count: number; sample: string }>("/api/capabilities/search/test", { method: "POST" })
      const pname = d.provider === "bing" ? "必应" : d.provider === "bocha" ? "博查" : d.provider === "searx" ? "SearXNG" : d.provider
      setCapMsg(`搜索测试通过：${pname} 返回 ${d.count} 条结果，例如《${d.sample}》`)
    } catch (e: any) {
      setCapErr(e.message || "搜索测试失败")
    } finally {
      setSTesting(false)
    }
  }
  async function switchCap(kind: "search" | "stt" | "tts" | "image" | "realtime", mode: "platform" | "own") {
    setCapErr(""); setCapMsg("")
    try {
      await api(`/api/capabilities/${kind}`, { method: "PUT", body: JSON.stringify({ mode }) })
      setCapMsg(mode === "own" ? "已切换为使用你的配置" : "已切换为跟随平台配置")
      await loadCaps()
      onModelsChanged()
    } catch (e: any) { setCapErr(e.message) }
  }

  function applyTheme(v: string) {
    setTheme(v)
    localStorage.setItem("bs_theme", v)
    document.documentElement.dataset.theme = v === "dark" ? "dark" : "light"
  }

  function applyDensity(v: "comfortable" | "compact") {
    setDensity(v)
    localStorage.setItem("bs_density", v)
    document.documentElement.dataset.density = v
  }

  function applyReduceMotion(v: boolean) {
    setReduceMotion(v)
    localStorage.setItem("bs_reduce_motion", v ? "1" : "0")
    document.documentElement.dataset.reduceMotion = v ? "1" : "0"
  }

  async function redeem() {
    const c = code.trim()
    if (!c) return
    setErr(""); setMsg("")
    try {
      const d = await api<{ amount_micro: number }>("/api/redeem", { method: "POST", body: JSON.stringify({ code: c }) })
      setMsg(`兑换成功，到账 ¥${(d.amount_micro / 1_000_000).toFixed(2)}`)
      setCode("")
      onUsage()
      await loadPay()
    } catch (e: any) {
      setErr(e.message)
    }
  }

  async function addCmd() {
    if (!cTitle.trim() || !cContent.trim()) return setCErr("名称和内容都要填")
    setCErr("")
    try {
      if (cEditId) {
        const old = cmds.find((c) => c.id === cEditId)
        await api(`/api/commands/${cEditId}`, { method: "PUT", body: JSON.stringify({ title: cTitle, content: cContent, example: cExample, enabled: old?.enabled !== false }) })
      } else {
        await api("/api/commands", { method: "POST", body: JSON.stringify({ title: cTitle, content: cContent, example: cExample, enabled: true }) })
      }
      setCEditId(null); setCTitle(""); setCContent(""); setCExample(""); setCExample("")
      await loadCmds()
    } catch (e: any) {
      setCErr(e.message)
    }
  }

  async function saveHook() {
    setHookErr(""); setHookMsg("")
    try {
      await api("/api/notify-webhook", { method: "PUT", body: JSON.stringify({ url: hookUrl.trim() }) })
      setHookMsg(hookUrl.trim() ? "已保存推送地址" : "已关闭推送")
      setTimeout(() => setHookMsg(""), 2000)
    } catch (e: any) { setHookErr(e.message) }
  }
  async function testHook() {
    setHookErr(""); setHookMsg("")
    try {
      await api("/api/notify-webhook", { method: "PUT", body: JSON.stringify({ url: hookUrl.trim() }) })
      await api("/api/notify-webhook/test", { method: "POST" })
      setHookMsg("测试通知已发送，请到群里查看")
    } catch (e: any) { setHookErr(e.message) }
  }

  async function deleteAccount() {
    if (!(await uiConfirm({ title: "确定要注销账号吗？", description: "这会永久删除你的全部对话、文件、记忆和自动化任务，无法恢复。", confirmText: "继续", danger: true }))) return
    const typed = await uiPrompt({ title: "最后一次确认", description: "请输入 DELETE 确认永久注销账号。", placeholder: "DELETE", confirmText: "永久注销", danger: true })
    if (typed === null) return
    if (typed.trim() !== "DELETE") { toast.error("输入不匹配，已取消注销"); return }
    try {
      await api("/api/account", { method: "DELETE", body: JSON.stringify({ confirm: "DELETE" }) })
      onLogout()
    } catch (e: any) { toast.error(e.message || "注销失败") }
  }

  async function toggleCmd(c: Cmd) {
    setCErr("")
    try {
      await api(`/api/commands/${c.id}`, { method: "PUT", body: JSON.stringify({ title: c.title, content: c.content, example: c.example || "", enabled: c.enabled === false }) })
      await loadCmds()
    } catch (e: any) { setCErr(e.message || "切换启用状态失败") }
  }

  async function moveCmd(index: number, delta: number) {
    const j = index + delta
    if (j < 0 || j >= cmds.length) return
    const next = [...cmds]
    const [it] = next.splice(index, 1)
    next.splice(j, 0, it)
    setCmds(next)
    setCErr("")
    try {
      await api("/api/commands/reorder", { method: "POST", body: JSON.stringify({ ids: next.map((c) => c.id) }) })
      await loadCmds()
    } catch (e: any) { setCErr(e.message || "保存排序失败"); await loadCmds() }
  }

  async function delCmd(id: number) {
    if (!(await uiConfirm({ title: "删除这条快捷指令？", description: "删除后输入 / 就找不到它了。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/commands/${id}`, { method: "DELETE" })
      setCmds((prev) => prev.filter((c) => c.id !== id))
      if (cEditId === id) { setCEditId(null); setCTitle(""); setCContent(""); setCExample("") }
    } catch (e: any) {
      setCErr(e.message)
    }
  }

  return (
    <div className="page">
      <div className="page-col settings-col">
        <div className="settings-layout">
          <aside className="settings-side" aria-label="设置目录">
            <div className="settings-side-head">
              <h2>设置</h2>
              <p className="lead">管理你的账户、模型与使用偏好。所有改动立即保存，访客状态下也能自定义模型与快捷指令。</p>
            </div>
            <div className="settings-search">
              <div className="settings-search-box">
                <IconSearch size={14} aria-hidden="true" />
                <input
                  type="search"
                  value={settingsSearch}
                  onChange={(e) => setSettingsSearch(e.target.value)}
                  onKeyDown={(e) => { if (e.key === "Enter" && settingsSearchHits[0]) { e.preventDefault(); goToSettingItem(settingsSearchHits[0]) } if (e.key === "Escape") setSettingsSearch("") }}
                  placeholder="搜索设置项，如 模型 / 余额 / 主题"
                  aria-label="搜索设置项"
                />
              </div>
              {settingsSearch.trim() && (
                <div className="settings-search-results" role="listbox" aria-label="设置搜索结果">
                  {settingsSearchHits.map((it) => (
                    <button key={it.tab + it.target + it.label} type="button" role="option" aria-selected="false" className="settings-search-item" onClick={() => goToSettingItem(it)}>
                      <span>{it.label}</span>
                      <small>{it.hint}</small>
                    </button>
                  ))}
                  {settingsSearchHits.length === 0 && <div className="settings-search-empty">没有匹配的设置项，试试「模型 / 余额 / 主题 / 反馈」</div>}
                </div>
              )}
            </div>
            <div className="settings-tabs" role="tablist" aria-label="设置分区">
              {([
                ["account", "账户与安全"],
                ["models", "模型与能力"],
                ["prefs", "偏好与提醒"],
                ["support", "帮助与反馈"],
              ] as const).map(([id, label]) => (
                <button key={id} type="button" role="tab" aria-selected={settingsTab === id} className={`settings-tab ${settingsTab === id ? "on" : ""}`} onClick={() => {
                  setSettingsSearch("")
                  setSettingsTab(id)
                  const target = "/settings/" + id
                  if (window.location.pathname + window.location.search !== target) {
                    try { window.history.pushState({ view: "settings" }, "", target) } catch { /* 忽略 */ }
                  }
                }}>{label}</button>
              ))}
            </div>
          </aside>

          <div className="settings-main">
        <div className="settings-panel" key={settingsTab} role="tabpanel">
        {settingsTab === "account" && (<>
          <div className="card" id="set-account">
            <h3>账户</h3>
            <div className="row" style={{ justifyContent: "space-between" }}>
              <div>
                <div>{isGuest ? "访客模式 · 无需登录，直接使用" : me.user.email}</div>
                <div className="small muted">
                  {isGuest ? "临时访客" : me.role === "admin" ? "管理员" : "普通用户"}
                  {platformModelCount > 0
                    ? <> · 余额 ¥{me.balance_yuan.toFixed(2)} · 今日免费剩余 {me.free_remaining} / {me.free_daily} 条{!isGuest && <> · 自带模型/搜索/语音 Key 不占平台额度</>}</>
                    : <> · 自带 Key 模式 · 用你自己的模型、搜索、语音额度</>}
                </div>
              </div>
              <div className="row">
                {onNav && <button className="btn small" onClick={() => onNav("memory")} title="查看和编辑助手记住的关于你的信息">关于我</button>}
                {isGuest ? (
                  <button className="btn primary small" onClick={onLogin}>登录 / 注册（解锁完整功能）</button>
                ) : (
                  <>
                    <a className="btn small" href="/api/export" download title="导出全部对话、记忆、文件记录等数据（JSON）">导出数据</a>
                    <button className="btn small" onClick={onLogout}>退出登录</button>
                  </>
                )}
              </div>
            </div>
            {!isGuest && (
              <div className="account-pw">
                <div className="account-pw-head">
                  <div>
                    <b>登录密码</b>
                    <div className="small muted">{pwSet ? "已设置，可用邮箱 + 密码登录" : "还没有设置，目前只能用邮箱验证码登录"}</div>
                  </div>
                  <button type="button" className="btn small" onClick={() => { setPwOpen((v) => !v); setPwErr("") }}>
                    {pwOpen ? "收起" : pwSet ? "修改密码" : "设置密码"}
                  </button>
                </div>
                {pwOpen && (
                  <div className="account-pw-form">
                    {pwSet && (
                      <div className="field">
                        <label htmlFor="pw-cur">当前密码</label>
                        <input id="pw-cur" className="input" type="password" autoComplete="current-password" placeholder="输入当前密码" value={curPw} onChange={(e) => setCurPw(e.target.value)} />
                      </div>
                    )}
                    <div className="account-pw-grid">
                      <div className="field">
                        <label htmlFor="pw-new">新密码</label>
                        <input id="pw-new" className="input" type="password" autoComplete="new-password" placeholder="至少 8 位，包含字母和数字" value={newPw} onChange={(e) => setNewPw(e.target.value)} />
                      </div>
                      <div className="field">
                        <label htmlFor="pw-new2">确认新密码</label>
                        <input id="pw-new2" className="input" type="password" autoComplete="new-password" placeholder="再输入一次" value={newPw2} onChange={(e) => setNewPw2(e.target.value)} onKeyDown={(e) => e.key === "Enter" && void savePassword()} />
                      </div>
                    </div>
                    {pwErr && <div className="small" style={{ color: "var(--danger)", marginBottom: 8 }}>{pwErr}</div>}
                    <button type="button" className="btn primary small" onClick={() => void savePassword()} disabled={pwBusy}>
                      {pwBusy ? "保存中…" : pwSet ? "保存新密码" : "设置密码"}
                    </button>
                  </div>
                )}
              </div>
            )}
          </div>

          <div className="card" id="account-model-source">
            <h3>模型来源（本账号）</h3>
            <p className="small muted" style={{ marginTop: 0 }}>
              {autoInfo?.summary || "模型来源只属于当前账号：你添加了哪些接口、哪些模型，都记在这个账号下。"}
            </p>
            {autoInfo && autoInfo.mode !== "none" && (() => {
              const t = autoInfo.models.find((x) => x.id === autoInfo.text_model_id)
              const v = autoInfo.models.find((x) => x.id === autoInfo.vision_model_id)
              return (
                <div className="account-source-auto">
                  <div className="small"><b>「自动选择」现在会用：</b>{autoInfo.mode === "platform" ? "平台提供的模型通道" : "本账号自己添加的模型"}（{autoInfo.count} 个）</div>
                  <div className="row" style={{ marginTop: 6, gap: 6 }}>
                    {t && <span className="badge accent">文字任务 → {t.name} · {t.source.label}</span>}
                    {v && <span className="badge">看图任务 → {v.name} · {v.source.label}</span>}
                    {!t && !v && <span className="badge danger">模型暂时都在冷却，稍后自动恢复</span>}
                  </div>
                  {!!autoInfo.routes?.length && (
                    <div className="auto-route-grid" aria-label="自动路由规则">
                      <div className="small muted" style={{ marginBottom: 2 }}>自动路由规则（按任务档位实际选用的模型）</div>
                      {autoInfo.routes.map((r) => (
                        <div className={`auto-route-item ${r.ready ? "" : "off"}`} key={r.task}>
                          <span className="auto-route-tag">{r.label}</span>
                          <div className="auto-route-main">
                            <b>{r.model_name || "未配置模型"}</b>
                            <small>{r.note}</small>
                          </div>
                          <span className={`badge ${r.ready ? "accent" : "danger"}`}>{r.ready ? "可用" : "暂不可用"}</span>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )
            })()}
            {models.some((m) => !m.mine) && (
              <div className="small muted" style={{ marginTop: 8 }}>
                平台通道：{Array.from(new Set(models.filter((m) => !m.mine).map((m) => m.source?.provider || (m.source?.label || "平台通道").replace(/^平台通道 · /, "")))).join("、")}
              </div>
            )}
            {myModels.length > 0 ? (() => {
              const groups = groupMineModels(myModels)
              return (
                <div style={{ marginTop: 10 }}>
                  <div className="settings-subtitle" style={{ marginBottom: 6 }}>本账号已配的来源（{groups.length} 个连接 · {myModels.length} 个模型）</div>
                  <div className="account-source-list">
                    {groups.map((g) => (
                      <div className="account-source-item" key={g.key}>
                        <div className="account-source-head">
                          <b>{modelHost(g.base_url)}</b>
                          <span className="badge">{g.items.length} 个模型</span>
                        </div>
                        <div className="small muted mono">{g.base_url} · Key {g.key_hint}</div>
                        <div className="small account-source-models">{g.items.map((m) => <span key={m.id} className="model-source-pill">{m.name !== m.model ? m.name : m.model}{m.vision ? " · 可看图" : ""}</span>)}</div>
                      </div>
                    ))}
                  </div>
                </div>
              )
            })() : (autoInfo?.mode === "platform" || models.some((m) => !m.mine)) ? (
              <div className="small muted" style={{ marginTop: 10 }}>
                这个账号还没有添加自己的模型连接，当前使用平台提供的模型通道；也可以添加自己的接口地址和 Key 作为补充。
              </div>
            ) : (
              <div className="model-alert" style={{ marginTop: 10 }}>
                <span>这个账号还没有配置任何模型来源。「自动选择」目前没有可用模型，请自己去添加接口地址和 Key。</span>
              </div>
            )}
            <div className="row" style={{ marginTop: 10, alignItems: "center" }}>
              <button type="button" className="btn primary small" onClick={() => setSettingsTab("models")}>{myModels.length > 0 ? "管理模型来源" : (autoInfo?.mode === "platform" || models.some((m) => !m.mine)) ? "添加自己的模型" : "去配置模型"}</button>
              <span className="small muted">来源按账号分开保存；切换账号后各自独立，其他账号需自己配置，平台不会统一代为提供。</span>
            </div>
          </div>

          <div className="card">
            <h3>数据与隐私</h3>
            <p className="small muted" style={{ marginTop: 0 }}>
              {isGuest
                ? "访客数据保存在当前浏览器关联的临时账号中，刷新不丢、不同设备不同步；清除浏览器数据或 cookie 后会开启新的访客。登录真实账号后可长期保存并导出或注销数据。"
                : "「导出数据」会把你的对话、记忆、提醒、文件记录等打包成 JSON 下载。注销账号会永久删除全部个人数据，不能恢复。"}
            </p>
            <div className="row">
              {!isGuest && <button className="btn ghost small" style={{ color: "var(--danger)" }} onClick={deleteAccount}>注销账号</button>}
              <a className="small" href="/privacy" target="_blank" rel="noreferrer">隐私政策</a>
              <a className="small" href="/terms" target="_blank" rel="noreferrer">用户协议</a>
            </div>
          </div>

          {!isGuest && (<>
            <details className="card settings-more" id="api-tokens-card">
              <summary><span>API 令牌（CLI / SDK）</span><small className="muted">{tokens.length} 个令牌</small></summary>
              <div className="settings-more-body">
              <p className="small muted" style={{ marginTop: 0 }}>用于命令行客户端 <code>badseed-cli</code>、Go SDK 或你自己的脚本调用智能体任务与工作区。令牌等同于账号密码，请妥善保存；随时可以撤销。</p>
              <div className="row" style={{ marginBottom: 8 }}>
                <input className="input" style={{ flex: 1, minWidth: 180 }} placeholder="令牌名称（可选），如：我的笔记本" maxLength={40} value={tokenName} onChange={(e) => setTokenName(e.target.value)} />
                <select className="input" style={{ width: "auto" }} value={tokenScope} onChange={(e) => setTokenScope(e.target.value)} title="令牌权限范围">
                  <option value="full">完整权限（全部接口）</option>
                  <option value="tasks">仅任务（任务 + 工作区只读）</option>
                  <option value="read">只读（仅 GET）</option>
                </select>
                <button className="btn primary small" onClick={() => void createToken()}>创建令牌</button>
              </div>
              {tokenErr && <div className="small" style={{ color: "var(--danger)", marginBottom: 6 }}>{tokenErr}</div>}
              {tokenMsg && <div className="small" style={{ color: "var(--ok, #0a7)", marginBottom: 6 }}>{tokenMsg}</div>}
              {newToken && (
                <div className="token-reveal">
                  <code>{newToken}</code>
                  <button className="btn small" onClick={() => { navigator.clipboard?.writeText(newToken).then(() => toast.success("已复制令牌"), () => toast.error("复制失败，请手动选择复制")) }}>复制</button>
                </div>
              )}
              {tokens.length === 0 && <div className="small muted">还没有创建过 API 令牌。</div>}
              {tokens.map((t) => (
                <div className="mem-item" key={t.id}>
                  <span className="badge accent">{t.prefix}</span>
                  <span className="txt small" style={{ minWidth: 0 }}>{t.name}</span>
                  <span className="badge">{TOKEN_SCOPE_LABEL[t.scope || "full"] || t.scope}</span>
                  <span className="small muted" style={{ whiteSpace: "nowrap" }}>{t.last_used_at ? `最近使用 ${new Date(t.last_used_at * 1000).toLocaleString("zh-CN")}` : "从未使用"}</span>
                  <button className="x" onClick={() => void removeToken(t)} title="删除令牌"><IconTrash size={15} /></button>
                </div>
              ))}
              <div className="small muted settings-api-docs" style={{ marginTop: 8, lineHeight: 1.7 }}>
                <div>CLI 示例：<code>BADSEED_TOKEN=bsk_… badseed-cli run "检查项目结构" --mode plan</code></div>
                <div>更多命令：<code>watch / resume / git status / workflow list / memory search / models / completion bash</code>；<code>badseed-cli app-server</code> 提供 stdio JSON-RPC 适配（badseed.app-server.v1）。</div>
                <div>SDK：<code>import sdk "badseed.local/sdk/badseed"</code>，源码位于 <code>server/sdk/badseed</code>。</div>
                <div className="settings-api-links">
                  <a href="/api/openapi.json" target="_blank" rel="noreferrer">OpenAPI 3.1 契约</a>
                  <a href="/api/mcp" target="_blank" rel="noreferrer">MCP 接入入口</a>
                </div>
              </div>
              </div>
            </details>

            <div className="card" id="billing-card">
              <h3>余额与充值</h3>
              <div className="settings-balance-line">当前余额 <b>¥{me.balance_yuan.toFixed(2)}</b><span className="small muted"> · 自带 Key 不扣余额；平台未内置模型时不产生模型费用</span></div>
              {billingSummary && (
                <div className="row small muted" style={{ gap: 10, margin: "0 0 8px", flexWrap: "wrap" }} aria-label="资金汇总">
                  <span>累计入账 <b>¥{(billingSummary.total_credit_micro / 1_000_000).toFixed(2)}</b></span>
                  <span>累计消耗 <b>¥{(billingSummary.total_consume_micro / 1_000_000).toFixed(2)}</b></span>
                  <span>近 30 天消耗 <b>¥{(billingSummary.recent_consume_micro / 1_000_000).toFixed(2)}</b></span>
                  {billingSummary.total_refund_micro > 0 && <span>累计退款 <b>¥{(billingSummary.total_refund_micro / 1_000_000).toFixed(2)}</b></span>}
                </div>
              )}
              {payMsg && <div className="small" style={{ color: "var(--ok)", marginBottom: 8 }}>{payMsg}</div>}
              {payErr && <div className="small" style={{ color: "var(--danger)", marginBottom: 8 }}>{payErr}</div>}
              {pay?.enabled ? (
                <>
                  <div className="row" style={{ marginBottom: 10 }}>
                    {pay.packages.map((p) => (
                      <button key={p.id} className={`chip ${payPkg === p.id ? "on" : ""}`} onClick={() => setPayPkg(p.id)}>¥{p.yuan}</button>
                    ))}
                    <span className="small muted" style={{ marginLeft: 6 }}>方式：</span>
                    {pay.types.map((t) => (
                      <button key={t} className={`chip ${payCh === t ? "on" : ""}`} onClick={() => setPayCh(t)}>{CH_LABEL[t] || t}</button>
                    ))}
                  </div>
                  <button className="btn primary small" onClick={payNow} disabled={paying}>
                    {paying ? "正在创建订单…" : `去支付 ¥${pay.packages.find((p) => p.id === payPkg)?.yuan ?? ""}`}
                  </button>
                  <div className="small muted" style={{ marginTop: 6 }}>待支付订单 {pay.expires_hours ?? 24} 小时内有效；离开支付页后可在下方订单里继续支付或取消。</div>
                  {pay && pay.orders.length > 0 && (
                    <details className="settings-orders" style={{ marginTop: 12 }} open={pay.orders.some((o) => o.status === "pending")}>
                      <summary className="small muted">充值订单（{pay.orders_total ?? pay.orders.length}）</summary>
                      {pay.orders.map((o) => (
                        <div className="mem-item billing-row" key={o.id} style={{ alignItems: "flex-start" }}>
                          <span className={`badge ${o.status === "paid" ? "accent" : ""}`}>{PAY_STATUS_LABEL[o.status] || o.status}</span>
                          <span className="txt small" style={{ minWidth: 0 }}>
                            {o.title} · ¥{(o.amount_micro / 1_000_000).toFixed(2)} · {new Date(o.created_at * 1000).toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false })}
                            {o.status === "pending" && o.expires_at ? <span className="muted"> · {new Date(o.expires_at * 1000).toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false })} 前有效</span> : null}
                            {o.status === "partially_refunded" ? <span className="muted"> · 已退 ¥{((o.refunded_micro || 0) / 1_000_000).toFixed(2)} / ¥{(o.amount_micro / 1_000_000).toFixed(2)}</span> : null}
                            {o.status === "refunded" && o.refund_reason ? <span className="muted"> · {o.refund_reason}</span> : null}
                          </span>
                          {o.status === "pending" && (
                            <span className="row billing-actions" style={{ gap: 4, flexWrap: "wrap" }}>
                              <button className="btn primary small" onClick={() => void resumeOrder(o)} disabled={paying || !pay.enabled}>去支付</button>
                              <button className="btn ghost small" onClick={() => void checkOrder(o.id)}>刷新状态</button>
                              <button className="btn ghost small" onClick={() => void cancelOrder(o)}>取消</button>
                            </span>
                          )}
                        </div>
                      ))}
                    </details>
                  )}
                </>
              ) : (
                <p className="small muted" style={{ margin: "0 0 4px" }}>在线支付暂未开通；如需充值，可以使用兑换码。</p>
              )}
              <div className="settings-divider" />
              <div className="settings-subtitle">兑换码充值</div>
              <div className="row">
                <input className="input" style={{ flex: 1, minWidth: 200 }} placeholder="BS-XXXX-XXXX" value={code}
                  onChange={(e) => setCode(e.target.value)} onKeyDown={(e) => e.key === "Enter" && redeem()} />
                <button className="btn primary small" onClick={redeem}>兑换</button>
              </div>
              {msg && <div className="small" style={{ color: "var(--ok)", marginTop: 8 }}>{msg}</div>}
              {err && <div className="small" style={{ color: "var(--danger)", marginTop: 8 }}>{err}</div>}
              <details className="settings-orders" style={{ marginTop: 14 }} onToggle={(e) => { if (e.currentTarget.open && ledger.length === 0 && !ledgerBusy) void loadLedger(0) }}>
                <summary className="small muted">资金明细（{ledgerTotal}）</summary>
                {ledger.length === 0 ? (
                  <div className="small muted" style={{ padding: "4px 0" }}>{ledgerBusy ? "加载中…" : "还没有资金变动记录"}</div>
                ) : (
                  ledger.map((it) => (
                    <div className="mem-item billing-row" key={it.id} style={{ alignItems: "flex-start" }}>
                      <span className="badge">{LEDGER_LABEL[it.kind] || it.kind}</span>
                      <span className="txt small" style={{ minWidth: 0 }}>
                        <b style={{ color: it.delta_micro >= 0 ? "var(--ok)" : "var(--danger)" }}>{it.delta_micro >= 0 ? "+" : "−"}¥{(Math.abs(it.delta_micro) / 1_000_000).toFixed(2)}</b>
                        {it.note ? <span className="muted"> · {it.note}</span> : null}
                        <span className="muted"> · 余额 ¥{(it.balance_after_micro / 1_000_000).toFixed(2)} · {new Date(it.created_at * 1000).toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false })}</span>
                      </span>
                    </div>
                  ))
                )}
                <div className="row" style={{ justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", marginTop: 6 }}>
                  {ledgerTotal > ledger.length ? (
                    <button className="btn ghost small" disabled={ledgerBusy} onClick={() => void loadLedger(ledger.length)}>{ledgerBusy ? "加载中…" : "加载更多"}</button>
                  ) : <span />}
                  {ledgerTotal > 0 && <a className="btn ghost small" href="/api/billing/ledger?format=csv" download>导出账单 CSV</a>}
                </div>
              </details>
            </div>
          </>)}
        </>)}

        {settingsTab === "models" && (<>
          <div className="card cap-self-check" aria-live="polite">
            <div className="spread cap-self-head">
              <div>
                <h3>能力自检</h3>
                <p className="small muted">点任意一项单独测试，或点右侧「重新自检」逐项发出真实请求；未配置的项会直接带你去配置。</p>
              </div>
              <button type="button" className="btn small" onClick={() => void runSelfCheck()} disabled={checkBusy}>{checkBusy ? "自检中…" : "重新自检"}</button>
            </div>
            <div className="cap-self-grid">
              <button type="button" className={`cap-self-item as-btn ${capProbes.service?.state === "ok" || (!capProbes.service && health?.ok) ? "ok" : health && !health.ok ? "off" : ""}`} onClick={() => void probeCapability("service")} disabled={!capReady || capProbes.service?.state === "testing"} title="点击测试服务健康状态">
                <i />服务：{!capReady || capProbes.service?.state === "testing" ? "加载中…" : health ? (health.ok ? "在线" : "异常") : "点击测试"}{capReady && health?.version ? ` · v${health.version}` : ""}
              </button>
              <button type="button" className={`cap-self-item as-btn ${capProbes.model?.state === "ok" || (!capProbes.model && myModels.length > 0) ? "ok" : capProbes.model ? "off" : ""}`} onClick={() => void probeCapability("model")} disabled={!capReady || capProbes.model?.state === "testing"} title="点击发一条真实对话测试模型">
                <i />模型：{!capReady || capProbes.model?.state === "testing" ? "加载中…" : myModels.length ? `${myModels.length} 个自带模型 · 点击测试` : "未配置 · 点击去添加"}
              </button>
              <button type="button" className={`cap-self-item as-btn ${capProbes.vision?.state === "ok" || (!capProbes.vision && (myModels.some((m) => m.vision) || models.some((m) => m.available !== false && m.vision))) ? "ok" : "off"}`} onClick={() => void probeCapability("vision")} disabled={!capReady || capProbes.vision?.state === "testing"} title="点击测试看图模型连接">
                <i />看图：{!capReady || capProbes.vision?.state === "testing" ? "加载中…" : (myModels.some((m) => m.vision) || models.some((m) => m.available !== false && m.vision)) ? "已配置 · 点击测试" : "未配置 · 点击去添加"}
              </button>
              <button type="button" className={`cap-self-item as-btn ${capProbes.search?.state === "ok" || (!capProbes.search && caps && (caps.platform.search.ready || caps.mine.search.configured)) ? "ok" : caps ? "off" : ""}`} onClick={() => void probeCapability("search")} disabled={!capReady || capProbes.search?.state === "testing"} title="点击真实搜索一次">
                <i />联网搜索：{!capReady || capProbes.search?.state === "testing" ? "加载中…" : caps ? (caps.platform.search.ready || caps.mine.search.configured ? "就绪 · 点击测试" : "未配置 · 点击去配置") : "点击测试"}
              </button>
              <button type="button" className={`cap-self-item as-btn ${capProbes.stt?.state === "ok" || (!capProbes.stt && caps && (caps.platform.stt.ready || caps.mine.stt.configured)) ? "ok" : caps ? "off" : ""}`} onClick={() => void probeCapability("stt")} disabled={!capReady || capProbes.stt?.state === "testing"} title="点击真实请求一次语音识别">
                <i />语音识别：{!capReady || capProbes.stt?.state === "testing" ? "加载中…" : caps ? (caps.platform.stt.ready || caps.mine.stt.configured ? "就绪 · 点击测试" : "未配置 · 点击去配置") : "点击测试"}
              </button>
              <button type="button" className={`cap-self-item as-btn ${capProbes.tts?.state === "ok" || (!capProbes.tts && caps && (caps.platform.tts.ready || caps.mine.tts.configured)) ? "ok" : caps ? "off" : ""}`} onClick={() => void probeCapability("tts")} disabled={!capReady || capProbes.tts?.state === "testing"} title="点击真实合成一句短语音">
                <i />语音合成：{!capReady || capProbes.tts?.state === "testing" ? "加载中…" : caps ? (caps.platform.tts.ready || caps.mine.tts.configured ? "就绪 · 点击测试" : "未配置 · 点击去配置") : "点击测试"}
              </button>
              <button type="button" className={`cap-self-item as-btn ${caps && (caps.platform.realtime.ready || caps.mine.realtime.configured) ? "ok" : caps ? "off" : ""}`} onClick={() => { setCapTab("voice"); setCapErr(""); setCapMsg(""); window.setTimeout(() => document.getElementById("capabilities-card")?.scrollIntoView({ behavior: "smooth", block: "start" }), 40) }} disabled={!capReady} title="实时语音配置入口">
                <i />实时语音：{!capReady || !caps ? "加载中…" : (caps.platform.realtime.ready || caps.mine.realtime.configured ? "就绪 · 去配置" : "未配置 · 点击去配置")}
              </button>
              <button type="button" className={`cap-self-item as-btn ${caps && (caps.platform.image.ready || caps.mine.image.configured) ? "ok" : caps ? "off" : ""}`} onClick={() => { setCapTab("image"); setCapErr(""); setCapMsg(""); window.setTimeout(() => document.getElementById("capabilities-card")?.scrollIntoView({ behavior: "smooth", block: "start" }), 40) }} disabled={!capReady} title="图片生成配置入口">
                <i />图片生成：{!capReady || !caps ? "加载中…" : (caps.platform.image.ready || caps.mine.image.configured ? "就绪 · 去配置" : "未配置 · 点击去配置")}
              </button>
            </div>
            {capProbeDetail && <div className={`small cap-self-detail ${Object.values(capProbes).some((p) => p.state === "err" && p.text === capProbeDetail) ? "err" : ""}`} role="status">{capProbeDetail}</div>}
            {checkMsg && <div className="small muted cap-self-msg" role="status">{checkMsg}</div>}
          </div>
          <div className="card" id="capabilities-card">
            <h3>我的模型与能力（自带 Key）</h3>
            <p className="small muted" style={{ marginTop: 0 }}>
              平台不内置模型：在这里接入你自己的模型、语音和搜索服务，按你的服务商计费。这些连接只记在当前账号下，Key 只保存在服务器、只显示后四位；切换到别的账号需要各自配置。
            </p>
            <div className="row" style={{ marginBottom: 12 }}>
              <button className={`chip ${capTab === "model" ? "on" : ""}`} onClick={() => { setCapTab("model"); setCapErr(""); setCapMsg("") }}>模型</button>
              <button className={`chip ${capTab === "voice" ? "on" : ""}`} onClick={() => { setCapTab("voice"); setCapErr(""); setCapMsg("") }}>语音</button>
              <button className={`chip ${capTab === "image" ? "on" : ""}`} onClick={() => { setCapTab("image"); setCapErr(""); setCapMsg("") }}>图像</button>
              <button className={`chip ${capTab === "search" ? "on" : ""}`} onClick={() => { setCapTab("search"); setCapErr(""); setCapMsg("") }}>搜索</button>
            </div>
            {capErr && <div className="small" style={{ color: "var(--danger)", marginBottom: 6 }}>{capErr}</div>}
            {capMsg && <div className="small" style={{ color: "var(--ok)", marginBottom: 6 }}>{capMsg}</div>}
            {capLoadErr && (
              <div className="error-bar" style={{ display: "flex", alignItems: "center", gap: 10, flexWrap: "wrap" }}>
                <span>{capLoadErr}</span>
                <button className="btn ghost small" onClick={() => void loadCaps()}>重试</button>
              </div>
            )}

            {capTab === "model" && (() => {
              const groups = groupMineModels(myModels)
              const showAddForm = !!mEditId || myModels.length === 0 || mAddOpen
              return (
              <>
                {groups.length === 0 && (
                  <div className="model-alert">
                    <span>当前账号还没有模型来源。照着下面三步自己做：① 找到你信任的模型服务商，填它的接口地址（一般以 /v1 结尾）和 Key；② 点「识别可用模型」，勾选一个或多个想用的模型并点「添加选中的 N 个模型」；③ 回到对话就能直接聊。</span>
                  </div>
                )}
                {mErr && <div className="small" style={{ color: "var(--danger)", marginBottom: 6 }}>{mErr}</div>}
                {mMsg && <div className="small" style={{ color: "var(--ok)", marginBottom: 6 }}>{mMsg}</div>}
                {groups.length > 0 && (
                  <>
                    <div className="settings-subtitle" style={{ marginTop: 6 }}>本账号已配的模型来源（{groups.length} 个连接 · {myModels.length} 个模型）</div>
                    <div className="model-groups">
                      {groups.map((g) => (
                        <div className="model-group" key={g.key}>
                          <div className="model-group-head">
                            <div className="model-group-title">
                              <span className="model-group-host">{modelHost(g.base_url)}</span>
                              <span className="badge">{g.items.length} 个模型</span>
                            </div>
                            <div className="model-group-meta">
                              <span className="badge accent">本账号添加</span>
                              <span className="mono">{g.base_url}</span>
                              <span>Key {g.key_hint}</span>
                            </div>
                          </div>
                          <div className="model-group-list">
                            {g.items.map((m) => {
                              const tr = mTestRes[m.id]
                              const testing = testingId === m.id
                              return (
                                <div className="my-model" key={m.id}>
                                  <div className="my-model-main">
                                    <div className="my-model-title">
                                      <span className="mono my-model-id">{m.name !== m.model ? m.name : m.model}</span>
                                      {m.name !== m.model && <span className="small muted mono">{m.model}</span>}
                                      {m.vision && <span className="badge">可看图</span>}
                                    </div>
                                    <div className="my-model-actions">
                                      <button type="button" className="x act" onClick={() => void testMyModel(m)} disabled={testing} title="向该模型发一条真实对话请求检查是否可用">{testing ? "测试中…" : "测试"}</button>
                                      <button type="button" className="x act" onClick={() => startEditModel(m)} title="编辑">编辑</button>
                                      <button type="button" className="x" onClick={() => delMyModel(m.id)} title="删除模型"><IconTrash size={15} /></button>
                                    </div>
                                  </div>
                                  {tr && <div className={`my-model-test ${tr.ok ? "ok" : "bad"}`}>{tr.text}</div>}
                                </div>
                              )
                            })}
                          </div>
                        </div>
                      ))}
                    </div>
                  </>
                )}
                {showAddForm && (
                  <div className="model-add-section">
                    {myModels.length > 0 && !mEditId && (
                      <div className="row model-add-head" style={{ justifyContent: "space-between", alignItems: "center", marginTop: 12 }}>
                        <div className="settings-subtitle" style={{ marginBottom: 0 }}>接入新的模型连接</div>
                        <button type="button" className="btn ghost small" onClick={() => { setMAddOpen(false); setMErr(""); setMMsg(""); setMKey(""); setMDiscovered([]); setMDiscoverFilter(""); setMSelected(new Set()) }}>收起</button>
                      </div>
                    )}
                    <p className="small muted" style={{ marginTop: groups.length > 0 ? 6 : 0 }}>
                      填 OpenAI 兼容接口地址与 Key（结尾到 /v1），点「识别可用模型」后勾选想用的（可一次多选添加）；同一接口地址和 Key 的模型会自动归到同一个连接里。
                    </p>
                    {!mEditId && mPresets.length > 0 && (() => {
                      const preset = mPresets.find((p) => p.id === mPresetId)
                      return (
                        <div className="model-preset-box" style={{ marginBottom: 10 }}>
                          <div className="row" style={{ alignItems: "center", marginBottom: 6 }}>
                            <select className="input" style={{ maxWidth: 260 }} value={mPresetId} onChange={(e) => applyModelPreset(e.target.value)} aria-label="国内厂商预设">
                              <option value="">选择国内厂商预设（自动填接口地址）</option>
                              {mPresets.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                            </select>
                            {preset?.models?.length ? (
                              <div className="row" style={{ gap: 5, flexWrap: "wrap" }}>
                                {preset.models.map((id) => (
                                  <button key={id} type="button" className={`chip ${mModel === id ? "on" : ""}`} onClick={() => { setMModel(id); setMVision(looksVisionModel(id)) }} title={`使用 ${id}`}>{id}</button>
                                ))}
                              </div>
                            ) : null}
                          </div>
                          {preset && <div className="small muted">{preset.note} {preset.key_hint ? `（Key 形如 ${preset.key_hint}）` : ""}</div>}
                        </div>
                      )
                    })()}
                {mEditId ? (
                  <div className="model-edit-card">
                    <div className="small muted" style={{ marginBottom: 6 }}>正在编辑已有模型（API Key 留空沿用原来的 Key）</div>
                    <div className="row" style={{ marginBottom: 8 }}>
                      <input className="input" style={{ width: 200 }} placeholder="显示名称" value={mName} onChange={(e) => setMName(e.target.value)} />
                      <input className="input" style={{ flex: 1, minWidth: 200 }} placeholder="接口地址，如 https://api.deepseek.com/v1" value={mUrl} onChange={(e) => setMUrl(e.target.value)} aria-label="接口地址" />
                      <input className="input" style={{ flex: 1, minWidth: 180 }} type="password" placeholder="API Key（留空沿用原 Key）" value={mKey} onChange={(e) => setMKey(e.target.value)} autoComplete="off" aria-label="API Key" />
                    </div>
                    <div className="row" style={{ marginBottom: 8 }}>
                      <input className="input" style={{ flex: 1, minWidth: 180 }} placeholder="模型 ID" value={mModel} onChange={(e) => setMModel(e.target.value)} aria-label="模型 ID" />
                      <label className="small check-inline"><input type="checkbox" checked={mVision} onChange={(e) => setMVision(e.target.checked)} /> 支持看图</label>
                      <button type="button" className="btn small" onClick={() => void discoverMyModels()} disabled={mDiscovering} title="用上面的接口地址与 Key（留空则用原 Key）重新读取可用模型">
                        {mDiscovering ? "识别中…" : "识别可用模型"}
                      </button>
                    </div>
                    <div className="row">
                      <button className="btn primary small" onClick={addMyModel}>保存修改</button>
                      <button className="btn ghost small" onClick={cancelEditModel}>取消</button>
                    </div>
                  </div>
                ) : (
                  <>
                    <div className="row" style={{ marginBottom: 8 }}>
                      <input className="input" style={{ width: 248, minWidth: 170 }} placeholder="显示名称前缀（可选），如 我的 DeepSeek" value={mName} onChange={(e) => setMName(e.target.value)} />
                      <input className="input" style={{ flex: 1, minWidth: 220 }} placeholder="接口地址，如 https://api.deepseek.com/v1" value={mUrl} onChange={(e) => setMUrl(e.target.value)} />
                    </div>
                    <div className="row" style={{ marginBottom: 8 }}>
                      <input className="input" style={{ flex: 1, minWidth: 200 }} type="password" placeholder="API Key（sk-…）" value={mKey} onChange={(e) => setMKey(e.target.value)} autoComplete="off" />
                      <button type="button" className="btn small" onClick={() => void discoverMyModels()} disabled={mDiscovering} title="按上面的接口地址与 Key 读取该中转站可用模型">
                        {mDiscovering ? "识别中…" : "识别可用模型"}
                      </button>
                    </div>
                    {mPresetId && mModel.trim() && (
                      <div className="row" style={{ marginBottom: 8, alignItems: "center" }}>
                        <span className="small muted">已选预设模型 <span className="mono">{mModel}</span>，填上 Key 后可直接添加</span>
                        <button type="button" className="btn primary small" onClick={addMyModel} disabled={!mKey.trim()}>直接添加这个模型</button>
                      </div>
                    )}
                    <details className="model-manual">
                      <summary className="small muted">手动填写模型 ID / 单独添加一个（识别列表里没有时用）</summary>
                      <div className="row" style={{ marginTop: 8 }}>
                        <input className="input" style={{ flex: 1, minWidth: 180 }} placeholder="模型 ID，如 deepseek-chat" value={mModel} onChange={(e) => setMModel(e.target.value)} aria-label="手动填写模型 ID" />
                        <label className="small check-inline"><input type="checkbox" checked={mVision} onChange={(e) => setMVision(e.target.checked)} /> 支持看图</label>
                        <button className="btn small" onClick={addMyModel}>添加这个模型</button>
                      </div>
                    </details>
                  </>
                )}
                {mDiscovered.length > 0 && (() => {
                  const q = mDiscoverFilter.trim().toLowerCase()
                  const visible = mDiscovered.filter((id) => !q || id.toLowerCase().includes(q))
                  const picked = mDiscovered.filter((id) => mSelected.has(id)).length
                  return (
                    <div className="model-discover">
                      <div className="model-discover-head">
                        <b className="small">识别到 {mDiscovered.length} 个模型</b>
                        <input className="input" style={{ maxWidth: 230 }} placeholder="筛选模型名…" value={mDiscoverFilter} onChange={(e) => setMDiscoverFilter(e.target.value)} aria-label="筛选模型名" />
                      </div>
                      {!mEditId && (
                        <div className="model-discover-tools">
                          <span className="small muted">已选 {picked} 个</span>
                          <button type="button" className="btn ghost small" onClick={() => setMSelected((prev) => { const n = new Set(prev); visible.slice(0, 300).forEach((id) => n.add(id)); return n })}>全选当前</button>
                          <button type="button" className="btn ghost small" onClick={() => setMSelected(new Set())} disabled={picked === 0}>清空</button>
                        </div>
                      )}
                      <div className="model-discover-chips" role="listbox" aria-multiselectable={!mEditId} aria-label="识别到的可用模型">
                        {visible.slice(0, 300).map((id) => {
                          const on = mEditId ? mModel === id : mSelected.has(id)
                          return (
                            <button key={id} type="button" role="option" aria-selected={on} className={`chip model-pick ${on ? "on" : ""}`} onClick={() => toggleDiscovered(id)} title={id}>
                              <span className="model-pick-id">{id}</span>
                              {looksVisionModel(id) && <span className="chip-sub">可能看图</span>}
                              {on && <span className="model-pick-tick" aria-hidden="true">✓</span>}
                            </button>
                          )
                        })}
                        {visible.length === 0 && <span className="small muted">没有匹配「{mDiscoverFilter}」的模型</span>}
                      </div>
                      {!mEditId && (
                        <div className="model-discover-foot">
                          <span className="small muted">点模型名勾选/取消，可一次添加多个；默认不替你选。</span>
                          <button type="button" className="btn primary small" onClick={() => void addSelectedModels()} disabled={picked === 0 || mAddBusy}>
                            {mAddBusy ? "添加中…" : `添加选中的 ${picked} 个模型`}
                          </button>
                        </div>
                      )}
                      {mEditId && <div className="small muted" style={{ marginTop: 6 }}>点一个模型名填入下方编辑表单，确认后点「保存修改」。</div>}
                    </div>
                  )
                })()}
                  </div>
                )}
                {!showAddForm && (
                  <div className="row" style={{ marginTop: 12, justifyContent: "center" }}>
                    <button type="button" className="btn small" onClick={() => { setMAddOpen(true); setMErr(""); setMMsg("") }}>＋ 添加模型 / 接入新连接</button>
                  </div>
                )}
              </>
              )
            })()}

            {capTab === "voice" && caps && (
              <>
                <div className="cap-block">
                  <div className="row" style={{ justifyContent: "space-between" }}>
                    <b className="small">语音识别（说话转文字）</b>
                    <span className={`badge ${caps.mine.stt.mode === "own" ? "accent" : ""}`}>
                      {caps.mine.stt.mode === "own" ? "使用我的配置" : caps.platform.stt.ready ? "跟随平台" : "平台未开通"}
                    </span>
                  </div>
                  <div className="small muted" style={{ margin: "4px 0 8px" }}>
                    平台：{caps.platform.stt.ready ? caps.platform.stt.summary : "暂未开通，可填下面自己的 Key"}
                  </div>
                  <div className="row" style={{ marginBottom: 8 }}>
                    <input className="input" style={{ flex: 1, minWidth: 200 }} placeholder="接口地址，如 https://api.example.com/v1" value={sttBase} onChange={(e) => setSttBase(e.target.value)} />
                    <input className="input" style={{ width: 170 }} placeholder="模型，如 whisper-1" value={sttModel} onChange={(e) => setSttModel(e.target.value)} />
                  </div>
                  <div className="row">
                    <input className="input" style={{ flex: 1, minWidth: 200 }} type="password" placeholder={caps.mine.stt.secrets.key?.set ? `API Key（已保存 ${caps.mine.stt.secrets.key.hint}，留空不改）` : "API Key"} value={sttKey} onChange={(e) => setSttKey(e.target.value)} />
                    <button className="btn primary small" onClick={() => { void saveCapability("stt", { base: sttBase, key: sttKey, model: sttModel }); setSttKey("") }}>保存并使用</button>
                    {caps.mine.stt.mode === "own" && <button className="btn small" onClick={() => void switchCap("stt", "platform")}>跟随平台</button>}
                  </div>
                </div>
                <div className="cap-block" style={{ marginTop: 14 }}>
                  <div className="row" style={{ justifyContent: "space-between" }}>
                    <b className="small">语音合成（把回答读出来）</b>
                    <span className={`badge ${caps.mine.tts.mode === "own" ? "accent" : ""}`}>
                      {caps.mine.tts.mode === "own" ? "使用我的配置" : caps.platform.tts.ready ? "跟随平台" : "平台未开通"}
                    </span>
                  </div>
                  <div className="small muted" style={{ margin: "4px 0 8px" }}>
                    平台：{caps.platform.tts.ready ? caps.platform.tts.summary : "暂未开通，可填下面自己的 Key"}
                  </div>
                  <div className="row" style={{ marginBottom: 8 }}>
                    <input className="input" style={{ flex: 1, minWidth: 200 }} placeholder="接口地址，如 https://api.example.com/v1" value={ttsBase} onChange={(e) => setTtsBase(e.target.value)} />
                    <input className="input" style={{ width: 130 }} placeholder="模型 tts-1" value={ttsModel} onChange={(e) => setTtsModel(e.target.value)} />
                    <input className="input" style={{ width: 110 }} placeholder="音色 alloy" value={ttsVoice} onChange={(e) => setTtsVoice(e.target.value)} />
                  </div>
                  <div className="row">
                    <input className="input" style={{ flex: 1, minWidth: 200 }} type="password" placeholder={caps.mine.tts.secrets.key?.set ? `API Key（已保存 ${caps.mine.tts.secrets.key.hint}，留空不改）` : "API Key"} value={ttsKey} onChange={(e) => setTtsKey(e.target.value)} />
                    <button className="btn primary small" onClick={() => { void saveCapability("tts", { base: ttsBase, key: ttsKey, model: ttsModel, voice: ttsVoice }); setTtsKey("") }}>保存并使用</button>
                    {caps.mine.tts.mode === "own" && <button className="btn small" onClick={() => void switchCap("tts", "platform")}>跟随平台</button>}
                  </div>
                </div>
                <div className="cap-block" style={{ marginTop: 14 }}>
                  <div className="row" style={{ justifyContent: "space-between" }}>
                    <b className="small">实时语音对话（Realtime WebSocket）</b>
                    <span className={`badge ${caps.mine.realtime.mode === "own" ? "accent" : ""}`}>
                      {caps.mine.realtime.mode === "own" ? "使用我的配置" : caps.platform.realtime.ready ? "跟随平台" : "平台未开通"}
                    </span>
                  </div>
                  <div className="small muted" style={{ margin: "4px 0 8px" }}>
                    平台：{caps.platform.realtime.ready ? caps.platform.realtime.summary : "暂未开通；不配置也可使用上方语音识别 + 合成的轮次通话"}
                  </div>
                  <div className="row" style={{ marginBottom: 8 }}>
                    <input className="input" style={{ flex: 1, minWidth: 200 }} placeholder="接口地址，如 https://api.openai.com/v1" value={rtBase} onChange={(e) => setRtBase(e.target.value)} />
                    <input className="input" style={{ width: 190 }} placeholder="模型 gpt-4o-realtime-preview" value={rtModel} onChange={(e) => setRtModel(e.target.value)} />
                    <input className="input" style={{ width: 110 }} placeholder="音色 alloy" value={rtVoice} onChange={(e) => setRtVoice(e.target.value)} />
                  </div>
                  <div className="row">
                    <input className="input" style={{ flex: 1, minWidth: 200 }} type="password" placeholder={caps.mine.realtime.secrets.key?.set ? `API Key（已保存 ${caps.mine.realtime.secrets.key.hint}，留空不改）` : "API Key"} value={rtKey} onChange={(e) => setRtKey(e.target.value)} />
                    <button className="btn primary small" onClick={() => { void saveCapability("realtime", { base: rtBase, key: rtKey, model: rtModel, voice: rtVoice }); setRtKey("") }}>保存并使用</button>
                    {caps.mine.realtime.mode === "own" && <button className="btn small" onClick={() => void switchCap("realtime", "platform")}>跟随平台</button>}
                  </div>
                  <p className="small muted" style={{ marginBottom: 0 }}>配置后对话里的「通话」会优先使用低延迟实时语音，可直接开口打断；未配置时继续用语音识别 + 合成的轮次通话。</p>
                </div>
              </>
            )}

            {capTab === "image" && caps && (
              <div className="cap-block">
                <div className="row" style={{ justifyContent: "space-between" }}>
                  <b className="small">图片生成（AI 绘图）</b>
                  <span className={`badge ${caps.mine.image.mode === "own" ? "accent" : ""}`}>
                    {caps.mine.image.mode === "own" ? "使用我的配置" : caps.platform.image.ready ? "跟随平台" : "平台未开通"}
                  </span>
                </div>
                <div className="small muted" style={{ margin: "4px 0 8px" }}>
                  平台：{caps.platform.image.ready ? caps.platform.image.summary : "暂未开通，可填下面自己的 Key（OpenAI 兼容 /images/generations）"}
                </div>
                <div className="row" style={{ marginBottom: 8 }}>
                  <input className="input" style={{ flex: 1, minWidth: 200 }} placeholder="接口地址，如 https://api.openai.com/v1" value={imageBase} onChange={(e) => setImageBase(e.target.value)} />
                  <input className="input" style={{ width: 160 }} placeholder="模型 gpt-image-1" value={imageModel} onChange={(e) => setImageModel(e.target.value)} />
                </div>
                <div className="row">
                  <input className="input" style={{ flex: 1, minWidth: 200 }} type="password" placeholder={caps.mine.image.secrets.key?.set ? `API Key（已保存 ${caps.mine.image.secrets.key.hint}，留空不改）` : "API Key"} value={imageKey} onChange={(e) => setImageKey(e.target.value)} />
                  <button className="btn primary small" onClick={() => { void saveCapability("image", { base: imageBase, key: imageKey, model: imageModel }); setImageKey("") }}>保存并使用</button>
                  {caps.mine.image.mode === "own" && <button className="btn small" onClick={() => void switchCap("image", "platform")}>跟随平台</button>}
                </div>
                <p className="small muted" style={{ marginBottom: 0 }}>保存后回到对话输入 <code>/image 一只在窗边晒太阳的橘猫</code> 即可生成；图片会自动存入资料库，敏感内容以你的服务商规则为准。</p>
              </div>
            )}

            {capTab === "search" && caps && (
              <div className="cap-block">
                <div className="row" style={{ justifyContent: "space-between" }}>
                  <b className="small">联网搜索</b>
                  <span className={`badge ${caps.mine.search.mode === "own" ? "accent" : ""}`}>
                    {caps.mine.search.mode === "own" ? "使用我的配置" : "跟随平台"}
                  </span>
                </div>
                <div className="small muted" style={{ margin: "4px 0 8px" }}>平台：{caps.platform.search.summary}</div>
                <div className="row" style={{ marginBottom: 8 }}>
                  <select className="input" style={{ width: 190 }} value={sProvider} onChange={(e) => setSProvider(e.target.value)}>
                    <option value="bing">必应（免费，无需 Key）</option>
                    <option value="bocha">博查 API（需要 Key）</option>
                    <option value="searx">SearXNG（自己的实例）</option>
                  </select>
                  {sProvider === "searx" && (
                    <input className="input" style={{ flex: 1, minWidth: 220 }} placeholder="SearXNG 地址，如 https://searx.example.com" value={sSearx} onChange={(e) => setSSearx(e.target.value)} />
                  )}
                  {sProvider === "bocha" && (
                    <input className="input" style={{ flex: 1, minWidth: 220 }} placeholder="接口地址，如 https://api.bochaai.com/v1" value={sBase} onChange={(e) => setSBase(e.target.value)} />
                  )}
                </div>
                {sProvider === "bocha" && (
                  <div className="row" style={{ marginBottom: 8 }}>
                    <input className="input" style={{ flex: 1, minWidth: 220 }} type="password" placeholder={caps.mine.search.secrets.api_key?.set ? `API Key（已保存 ${caps.mine.search.secrets.api_key.hint}，留空不改）` : "博查 API Key"} value={sKey} onChange={(e) => setSKey(e.target.value)} />
                  </div>
                )}
                <div className="row">
                  <button className="btn primary small" onClick={() => { void saveCapability("search", { provider: sProvider, searx_url: sSearx, api_base: sBase, api_key: sKey }); setSKey("") }}>保存并使用</button>
                  <button className="btn small" onClick={() => void testSearchCapability()} disabled={sTesting} title="用已保存的搜索配置实际搜一次">{sTesting ? "测试中…" : "测试搜索"}</button>
                  {caps.mine.search.mode === "own" && <button className="btn small" onClick={() => void switchCap("search", "platform")}>跟随平台</button>}
                </div>
                <p className="small muted" style={{ marginBottom: 0 }}>开启联网搜索时，会优先使用你保存的来源；没有就自动用平台配置。</p>
              </div>
            )}
            <CodeSearchSettings models={myModels} />
          </div>

          {models.some((m) => !m.mine) && (() => {
            const pm = models.filter((m) => !m.mine)
            return (
              <details className="card settings-more">
                <summary><span>平台通道提供的模型</span><small className="muted">当前可用 {pm.filter((m) => m.available !== false).length} 个 / 共 {pm.length} 个</small></summary>
                <div className="settings-more-body">
                  {pm.map((m) => (
                    <div className="file-row" key={m.id}>
                      <div className="meta">
                        <div className="name">{m.name} <span className="mono muted">{m.id}</span>{m.available === false && <span className="badge danger" style={{ marginLeft: 6 }}>{m.unavailable_reason || "暂不可用"}</span>}</div>
                        <div className="sub">来源：{m.source?.label || "平台通道"} · 上下文 {Math.round(m.context / 1000)}k · {m.vision ? "支持看图" : "纯文本"} · 约 ¥{m.price_per_k}/千字</div>
                      </div>
                    </div>
                  ))}
                </div>
              </details>
            )
          })()}
        </>)}

        {settingsTab === "prefs" && (<>
          <div className="card" id="set-appearance">
            <h3>外观</h3>
            <div className="row">
              <button className={`chip ${theme === "light" ? "on" : ""}`} onClick={() => applyTheme("light")}>浅色（中性）</button>
              <button className={`chip ${theme === "dark" ? "on" : ""}`} onClick={() => applyTheme("dark")}>深色（中性）</button>
            </div>
            <div className="a11y-pref-block">
              <div className="a11y-pref-label">界面密度</div>
              <div className="row" role="group" aria-label="界面密度">
                <button className={`chip ${density === "comfortable" ? "on" : ""}`} aria-pressed={density === "comfortable"} onClick={() => applyDensity("comfortable")}>舒适（默认）</button>
                <button className={`chip ${density === "compact" ? "on" : ""}`} aria-pressed={density === "compact"} onClick={() => applyDensity("compact")}>紧凑（更多内容）</button>
              </div>
              <div className="a11y-pref-label" style={{ marginTop: 10 }}>动效与无障碍</div>
              <div className="row" role="group" aria-label="动效偏好">
                <button className={`chip ${!reduceMotion ? "on" : ""}`} aria-pressed={!reduceMotion} onClick={() => applyReduceMotion(false)}>跟随系统动效</button>
                <button className={`chip ${reduceMotion ? "on" : ""}`} aria-pressed={reduceMotion} onClick={() => applyReduceMotion(true)}>减少动效</button>
              </div>
              <p className="small muted" style={{ margin: "7px 0 0", lineHeight: 1.55 }}>键盘可用 Tab 在按钮、输入框与侧栏之间移动，焦点有 2px 高对比轮廓；系统开启「减弱动态效果」时自动生效；高对比度模式下正文与边框对比度会加强。深浅主题正文对比度 ≥ 4.5:1。</p>
            </div>
            <div className="row" style={{ marginTop: 10, alignItems: "center" }}>
              {"Notification" in window ? (
                <button className={`chip ${notifPerm === "granted" ? "on" : ""}`} onClick={async () => {
                  const p = await Notification.requestPermission()
                  setNotifPerm(p)
                  if (p === "granted") {
                    try { new Notification("Badseed 桌面通知", { body: "开启成功：回答完成或有新提醒时会在这里提示你", icon: "/icon-192.png" }) } catch { /* 忽略 */ }
                  }
                }}>
                  {notifPerm === "granted" ? "桌面通知：已开启（点此测试）" : notifPerm === "denied" ? "桌面通知：已被浏览器拦截" : "开启桌面通知"}
                </button>
              ) : (
                <span className="small muted">当前浏览器不支持桌面通知</span>
              )}
              <span className="small muted">切到别的标签页或最小化时，回答完成会弹出系统提示。</span>
            </div>
            <div className="row" style={{ marginTop: 10, alignItems: "center" }}>
              {pwa.installed ? (
                <span className="small muted">已作为应用安装，可从桌面 / 主屏幕直接打开。</span>
              ) : pwa.available ? (
                <button className="chip" onClick={async () => {
                  const outcome = await promptPwaInstall()
                  setInstallMsg(outcome === "accepted" ? "已开始安装，安装完成后可像 App 一样使用。" : outcome === "dismissed" ? "已取消安装，随时可以在这里重新安装。" : "当前浏览器暂时没有提供安装入口。")
                }}>安装到桌面 / 主屏幕</button>
              ) : (
                <span className="small muted">想把 Badseed 当 App 用：在浏览器菜单选「安装应用」或「添加到主屏幕」。iPhone 需用 Safari 的分享菜单「添加到主屏幕」。</span>
              )}
              {installMsg && <span className="small muted" role="status">{installMsg}</span>}
            </div>
            <details className="pwa-platform-guide">
              <summary>各平台安装方式（Windows / macOS / Linux / Android / iOS）</summary>
              <ul>
                <li><b>Windows / macOS / Linux</b>：用 Chrome / Edge 打开本站 → 地址栏右侧「安装应用」；或使用「桌面端」下载 Windows WebView2 轻客户端。macOS/Linux 不单独做 Electron 壳，PWA 窗口已支持独立窗口、离线壳与桌面图标，维护成本更低。</li>
                <li><b>Android</b>：Chrome 菜单「添加到主屏幕 / 安装应用」，由 PWA 提供独立窗口、离线缓存与 Web Push，暂不堆原生 APK。</li>
                <li><b>iOS</b>：Safari 分享菜单「添加到主屏幕」；安装后可接收 Web Push。</li>
                <li><b>手机远控电脑</b>：电脑端「工具 → 远程工作区 → 移动远控」生成扫码配对，手机登录同一账号扫码并在电脑端点击「允许连接」。</li>
              </ul>
            </details>
          </div>

          {!isGuest && <ExternalAgentImport />}

          {!isGuest && <PluginConfigsPanel />}

          {!isGuest && <McpAccessCard />}

          {!isGuest && (
            <div className="card">
              <h3>后台推送（PWA / 手机）</h3>
              {!pushSupported() ? (
                <p className="small muted" style={{ margin: 0 }}>当前浏览器不支持标准 Web Push；最新版 Chrome / Edge 可直接使用，iPhone 请先点浏览器「添加到主屏幕」再开启。</p>
              ) : (
                <>
                  <p className="small muted" style={{ marginTop: 0 }}>开启后，即使关闭页面或锁屏，提醒、自动化和任务完成通知也会通过系统通知栏送达。每账号最多绑定 {pushStatus?.max || 5} 台设备。</p>
                  {pushStatus && pushStatus.subject_configured === false && (
                    <div className="small" style={{ color: "var(--warn)", marginBottom: 8 }}>站点还没有配置公网地址，部分浏览器可能拒收推送；请管理员设置 BS_PUBLIC_URL 或 BS_VAPID_SUBJECT。</div>
                  )}
                  <div className="row notify-row">
                    {pushStatus?.subscribed ? (
                      <button className="btn small" onClick={() => void turnOffPush()} disabled={pushBusy}>{pushBusy ? "处理中…" : "关闭当前设备推送"}</button>
                    ) : (
                      <button className="btn primary small" onClick={() => void turnOnPush()} disabled={pushBusy}>{pushBusy ? "开启中…" : "开启后台推送"}</button>
                    )}
                    <button className="btn small" onClick={() => void testPush()} disabled={pushBusy || !pushStatus?.subscribed}>发送测试通知</button>
                    <span className="small muted">已绑定 {pushStatus?.count || 0} / {pushStatus?.max || 5} 台设备</span>
                  </div>
                  {pushMsg && <div className="small" style={{ color: "var(--ok)", marginTop: 8 }}>{pushMsg}</div>}
                  {pushErr && <div className="small" style={{ color: "var(--danger)", marginTop: 8 }}>{pushErr}</div>}
                </>
              )}
            </div>
          )}

          <div className="card" id="set-commands">
            <h3>快捷指令</h3>
            <p className="small muted" style={{ marginTop: 0 }}>保存常用提示词，在输入框敲 <code>/</code> 就能一键填入。</p>
            <div className="cmd-editor-box" id="cmd-editor" style={{ marginBottom: 10, scrollMarginTop: 16 }}>
              <div className="row">
                <input className="input" style={{ width: 160 }} placeholder="名称，如：润色" value={cTitle} onChange={(e) => setCTitle(e.target.value)} />
                <input className="input" style={{ flex: 1, minWidth: 200 }} placeholder="提示词内容，如：帮我把这段话改得更自然" value={cContent}
                  onChange={(e) => setCContent(e.target.value)} onKeyDown={(e) => e.key === "Enter" && addCmd()} />
              </div>
              <div className="row" style={{ marginTop: 6 }}>
                <input className="input" style={{ flex: 1, minWidth: 200 }} placeholder="示例提示（可选），如：把“今天天气不错”改得更有文学感" value={cExample} onChange={(e) => setCExample(e.target.value)} maxLength={200} />
                <button className="btn primary small" onClick={addCmd}>{cEditId ? "保存修改" : "保存指令"}</button>
                {cEditId && <button className="btn ghost small" onClick={() => { setCEditId(null); setCTitle(""); setCContent(""); setCExample(""); setCErr("") }}>取消</button>}
              </div>
            </div>
            <p className="small muted" style={{ marginTop: 0 }}>内容里可用变量：<code>{"{{date}}"}</code> 当前日期、<code>{"{{time}}"}</code> 当前时间、<code>{"{{weekday}}"}</code> 星期；在对话输入框敲 <code>/</code> 时自动替换。</p>
            {cEditId && <div className="small muted" style={{ marginBottom: 6 }}>正在编辑指令，保存后原指令会更新。</div>}
            {cErr && <div className="small" style={{ color: "var(--danger)", marginBottom: 6 }}>{cErr}</div>}
            {cmds.length === 0 && <div className="small muted">还没有自定义指令。</div>}
            {cmds.map((c, i) => (
              <div className={`mem-item cmd-admin-row${c.enabled === false ? " off" : ""}`} key={c.id}>
                <span className="badge accent">/{c.title}</span>
                <span className="txt small cmd-admin-text">
                  <span>{c.content}</span>
                  {c.example && <span className="small muted cmd-admin-example">示例：{c.example}</span>}
                </span>
                <span className="cmd-admin-ops">
                  <button className="x act" disabled={i === 0} onClick={() => void moveCmd(i, -1)} title="上移" aria-label={`上移指令 ${c.title}`}>↑</button>
                  <button className="x act" disabled={i === cmds.length - 1} onClick={() => void moveCmd(i, 1)} title="下移" aria-label={`下移指令 ${c.title}`}>↓</button>
                  <button className="x act" onClick={() => void toggleCmd(c)} title={c.enabled === false ? "启用" : "禁用"} aria-pressed={c.enabled !== false}>{c.enabled === false ? "已禁用" : "已启用"}</button>
                  <button className="x act" onClick={() => { setCEditId(c.id); setCTitle(c.title); setCContent(c.content); setCExample(c.example || ""); setCErr(""); document.getElementById("cmd-editor")?.scrollIntoView({ behavior: "smooth", block: "center" }) }} title="编辑">编辑</button>
                  <button className="x" onClick={() => delCmd(c.id)} title="删除"><IconTrash size={15} /></button>
                </span>
              </div>
            ))}
          </div>

          {!isGuest && (
            <div className="card">
              <h3>通知推送（飞书 / 钉钉 / 企业微信机器人）</h3>
              <p className="small muted" style={{ marginTop: 0 }}>把群机器人的 Webhook 地址填在这里，之后提醒、AI 定时简报会同时推到那里，不打开网站也能收到。留空保存即关闭。</p>
              <div className="row notify-row">
                <input className="input" style={{ flex: 1, minWidth: 220 }} placeholder="粘贴群机器人 Webhook 地址" value={hookUrl} onChange={(e) => setHookUrl(e.target.value)} />
                <button className="btn primary small" onClick={saveHook}>保存</button>
                <button className="btn small" onClick={testHook}>发送测试</button>
              </div>
              {hookMsg && <div className="small" style={{ color: "var(--ok)", marginTop: 8 }}>{hookMsg}</div>}
              {hookErr && <div className="small" style={{ color: "var(--danger)", marginTop: 8 }}>{hookErr}</div>}
            </div>
          )}
        </>)}

        {settingsTab === "support" && (<>
          <div className="card" id="set-feedback">
            <h3>问题反馈</h3>
            <p className="small muted" style={{ marginTop: 0 }}>遇到故障、想要新功能，或者哪里用起来别扭，都可以提交反馈；提交后能在这里查看处理进度和管理员回复。</p>
            <div className="row">
              <button className="btn primary small" onClick={openFeedback}>打开问题反馈</button>
              <span className="small muted">侧栏底部和账号菜单也能随时打开</span>
            </div>
          </div>

          <div className="card" id="set-help">
            <h3>帮助与关于</h3>
            <p className="small muted" style={{ marginTop: 0 }}>查看使用说明、快捷键、常见问题与版本信息。</p>
            <div className="row">
              {onNav && <button className="btn small" onClick={() => onNav("help")}>打开帮助与关于</button>}
              <a className="small" href="/privacy" target="_blank" rel="noreferrer">隐私政策</a>
              <a className="small" href="/terms" target="_blank" rel="noreferrer">用户协议</a>
            </div>
          </div>
        </>)}
        </div>
          </div>
        </div>
      </div>
    </div>
  )
}
