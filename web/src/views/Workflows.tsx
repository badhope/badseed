import { useEffect, useRef, useState } from "react"
import {
  ArrowDown, ArrowRight, ArrowUp, Ban, CheckCircle2, Circle, Clock3, Download, FileText, GitBranch,
  Layers, ListChecks, Loader2, Play, Plus, RotateCcw, Search, ShieldCheck, SkipForward, Sparkles, Trash2, XCircle,
} from "lucide-react"
import { api, apiBlob } from "../api"
import { Markdown } from "../components/Markdown"
import { uiConfirm } from "../components/DialogHost"
import { copyText, fmtDateTime } from "../utils"

type StepDef = {
  id: string
  name: string
  prompt: string
  depends_on: string[]
  when?: string
  approval_before?: boolean
  plan_only?: boolean
  retry?: number
  retry_delay_seconds?: number
  timeout_seconds?: number
  output_schema?: string
}
type Workflow = {
  id: number
  name: string
  description: string
  steps: StepDef[]
  schedule: string
  hour: number
  minute: number
  next_at: number
  enabled: boolean
  input_schema?: string
  max_parallel?: number
  timezone?: string
  webhook_enabled?: boolean
  webhook_token?: string
  webhook_secret?: string
  trigger_watch_ids?: number[]
  trigger_on_task_done?: boolean
  created_at: number
  updated_at: number
}
type WatchInfo = { id: number; kind: string; label: string; url: string; last_seen?: string }
type StepResult = {
  index: number
  id: string
  name: string
  prompt: string
  status: string
  result?: string
  error?: string
  task_id?: string
  attempts?: number
  skipped_reason?: string
  started_at?: number
  finished_at?: number
  duration_ms?: number
  model?: string
  prompt_tokens?: number
  completion_tokens?: number
  cost_micro?: number
  reused?: boolean
}
type StepLog = {
  id: number
  run_id: number
  workflow_id: number
  step_index: number
  step_id: string
  attempt: number
  status: string
  task_id?: string
  session_id?: string
  model?: string
  prompt_tokens?: number
  completion_tokens?: number
  cost_micro?: number
  started_at?: number
  finished_at?: number
  duration_ms?: number
  error?: string
  reason?: string
  created_at: number
}
type Run = { id: number; workflow_id: number; workflow_name: string; status: string; input: string; current_step: number; waiting_step: number; steps: StepResult[]; session_id: string; error: string; created_at: number; started_at: number; finished_at: number; trigger_source?: string; trigger_label?: string; retry_of?: number; prompt_tokens?: number; completion_tokens?: number; cost_micro?: number }
type RunFilters = { q: string; status: string; trigger_source: string; range: string }
type Editor = { id?: number; name: string; description: string; schedule: string; hour: number; minute: number; enabled: boolean; input_schema: string; max_parallel: number; timezone: string; webhook_enabled: boolean; webhook_token: string; webhook_secret: string; trigger_watch_ids: number[]; trigger_on_task_done: boolean; steps: StepDef[] }
type RunReply = { run?: Run }
type DagPreview = { layers: StepDef[][]; error: string }
type WorkflowTemplate = { key: string; title: string; tagline: string; meta: string; icon: typeof GitBranch; make: () => Editor }

const MAX_STEPS = 12
const MAX_PARALLEL = 8
const STEP_ID_RE = /^[A-Za-z][A-Za-z0-9_-]{0,31}$/

const STATUS_TEXT: Record<string, string> = { queued: "排队中", running: "执行中", waiting: "等待确认", done: "已完成", error: "失败", cancelled: "已停止", pending: "待执行", approved: "已确认" }
const STEP_STATUS: Record<string, string> = { pending: "待执行", approved: "已确认", running: "执行中", done: "完成", error: "失败", cancelled: "已停止", skipped: "已跳过" }
const SCHEDULE_TEXT: Record<string, string> = { none: "手动运行", daily: "每天", weekday: "工作日", workday: "法定工作日", weekly: "每周一" }
const TRIGGER_TEXT: Record<string, string> = { manual: "手动运行", schedule: "定时触发", webhook: "Webhook 入站", watch: "订阅 / 监控", task: "任务完成", retry: "失败重跑" }
const EMPTY_RUN_FILTERS: RunFilters = { q: "", status: "", trigger_source: "", range: "" }
const RUN_TIME_RANGES: [string, string][] = [["", "全部时间"], ["today", "今天"], ["24h", "近 24 小时"], ["7d", "近 7 天"], ["30d", "近 30 天"]]
const RUN_STATUS_OPTIONS: [string, string][] = [["", "全部状态"], ["done", "已完成"], ["error", "失败"], ["cancelled", "已停止"], ["waiting", "等待确认"], ["running", "执行中"], ["queued", "排队中"]]
const TIMEZONE_OPTIONS: [string, string][] = [
  ["Asia/Shanghai", "北京时间（UTC+8）"],
  ["Asia/Hong_Kong", "香港（UTC+8）"],
  ["Asia/Tokyo", "东京（UTC+9）"],
  ["Asia/Singapore", "新加坡（UTC+8）"],
  ["UTC", "UTC"],
  ["Europe/London", "伦敦"],
  ["America/New_York", "纽约"],
  ["America/Los_Angeles", "洛杉矶"],
]
const TRIGGER_DEFAULTS = { timezone: "Asia/Shanghai", webhook_enabled: false, webhook_token: "", webhook_secret: "", trigger_watch_ids: [] as number[], trigger_on_task_done: false }

function blankStep(id: string, deps: string[], index: number): StepDef {
  return { id, name: `步骤 ${index + 1}`, prompt: "", depends_on: deps }
}

function emptyEditor(): Editor {
  return {
    name: "", description: "", schedule: "none", hour: 9, minute: 0, enabled: true,
    input_schema: "", max_parallel: 4, ...TRIGGER_DEFAULTS,
    steps: [{ id: "step-1", name: "收集与整理", prompt: "根据启动输入，先整理需要的资料与现状，输出一份清晰的要点清单。", depends_on: [] }],
  }
}

const TEMPLATES: WorkflowTemplate[] = [
  {
    key: "weekly-report",
    title: "周报生产线",
    tagline: "两路并行整理素材与风险，再合并成一份可直接发送的周报。",
    meta: "并行分支 · 重试 · 输出 Schema",
    icon: FileText,
    make: () => ({
      name: "周报生产线", description: "把本周的工作记录整理成一份结构清晰的周报", schedule: "weekly", hour: 17, minute: 0, enabled: false,
      input_schema: '{\n  "type": "object",\n  "properties": {\n    "topic": { "type": "string", "description": "本周主题" },\n    "notes": { "type": "string", "description": "零散的工作记录" }\n  },\n  "required": ["topic"]\n}',
      max_parallel: 2, ...TRIGGER_DEFAULTS,
      steps: [
        {
          id: "gather", name: "整理素材", depends_on: [], retry: 1, timeout_seconds: 300,
          prompt: '根据启动输入 {{input}}（JSON），整理本周完成事项、关键数据和待解决问题，只输出 JSON：{"summary":"一段摘要","highlights":["要点"]}。',
          output_schema: '{"type":"object","properties":{"summary":{"type":"string"},"highlights":{"type":"array","items":{"type":"string"}}},"required":["summary"]}',
        },
        {
          id: "check", name: "风险与待办", depends_on: [], timeout_seconds: 300,
          prompt: "根据启动输入 {{input}}（JSON），检查其中的风险、遗漏和下周待办，输出清晰列表。",
        },
        {
          id: "merge", name: "汇总成稿", depends_on: ["gather", "check"], retry: 1, timeout_seconds: 300,
          prompt: "合并 {{steps.gather.output}} 与 {{steps.check.output}}，写成一份可直接发送的周报：先给摘要，再列重点进展、风险与下周计划。",
        },
      ],
    }),
  },
  {
    key: "review-publish",
    title: "审稿定稿",
    tagline: "先起草和审阅，关键一步停下来等你确认，再输出终稿。",
    meta: "人工确认 · 串行步骤",
    icon: ShieldCheck,
    make: () => ({
      name: "审稿定稿", description: "起草、审阅并在确认后输出终稿", schedule: "none", hour: 9, minute: 0, enabled: true,
      input_schema: "", max_parallel: 2, ...TRIGGER_DEFAULTS,
      steps: [
        { id: "draft", name: "起草初稿", prompt: "根据启动输入 {{input}} 写一份 600–900 字的初稿，观点清晰，并有具体例子。", depends_on: [], retry: 1, timeout_seconds: 300 },
        { id: "review", name: "审阅意见", prompt: "审阅 {{steps.draft.output}}，列出事实风险、结构问题和可执行的修改建议。", depends_on: ["draft"], timeout_seconds: 300 },
        { id: "final", name: "修订定稿", prompt: "根据审阅意见 {{steps.review.output}} 修订初稿，输出最终版本。", depends_on: ["review"], approval_before: true, retry: 1, timeout_seconds: 300 },
      ],
    }),
  },
  {
    key: "daily-brief",
    title: "每日简报",
    tagline: "并行收集事实与观察角度，再合成一份 300 字以内的简报。",
    meta: "每日定时（默认暂停）· 并行合并",
    icon: ListChecks,
    make: () => ({
      name: "每日简报", description: "围绕一个主题整理当天的事实、观察与简报", schedule: "daily", hour: 8, minute: 30, enabled: false,
      input_schema: '{\n  "type": "object",\n  "properties": {\n    "topic": { "type": "string", "description": "今天想关注的主题" }\n  },\n  "required": ["topic"]\n}',
      max_parallel: 2, ...TRIGGER_DEFAULTS,
      steps: [
        { id: "facts", name: "收集事实", prompt: "围绕 {{input}} 整理 5–8 条关键事实，标注每条的时间与来源，不要编造。", depends_on: [], retry: 1, timeout_seconds: 300 },
        { id: "angles", name: "提炼视角", prompt: "围绕 {{input}} 提出 3 个值得继续追踪的问题或观察角度。", depends_on: [], timeout_seconds: 300 },
        { id: "brief", name: "生成简报", prompt: "把 {{steps.facts.output}} 与 {{steps.angles.output}} 合成一份 300 字以内的中文简报，先讲结论，再列事实与后续观察。", depends_on: ["facts", "angles"], timeout_seconds: 300 },
      ],
    }),
  },
]

function runActive(r?: Run | null) {
  return !!r && ["queued", "running", "waiting"].includes(r.status)
}

function clampInt(v: string, min: number, max: number): number {
  const n = Number(v)
  if (!Number.isFinite(n)) return min
  return Math.min(max, Math.max(min, Math.trunc(n)))
}

function nextStepID(steps: StepDef[]): string {
  const used = new Set(steps.map((s) => s.id))
  for (let n = 1; n <= MAX_STEPS + 1; n++) {
    const id = `step-${n}`
    if (!used.has(id)) return id
  }
  return `step-${steps.length + 1}`
}

function dedupe(list: string[]): string[] {
  const out: string[] = []
  const seen = new Set<string>()
  for (const item of list) {
    if (!item || seen.has(item)) continue
    seen.add(item)
    out.push(item)
  }
  return out
}

function runStats(run: Run) {
  const steps = run.steps || []
  const total = steps.length
  const done = steps.filter((s) => s.status === "done").length
  const error = steps.filter((s) => s.status === "error").length
  const skipped = steps.filter((s) => s.status === "skipped").length
  const running = steps.filter((s) => s.status === "running").length
  const finished = steps.filter((s) => ["done", "error", "skipped", "cancelled"].includes(s.status)).length
  return { total, done, error, skipped, running, finished, pct: total > 0 ? Math.round((finished / total) * 100) : 0 }
}

function fmtDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return ""
  const s = Math.round(seconds)
  if (s < 60) return `${s} 秒`
  const m = Math.floor(s / 60)
  if (m < 60) return s % 60 ? `${m} 分 ${s % 60} 秒` : `${m} 分钟`
  const h = Math.floor(m / 60)
  return m % 60 ? `${h} 小时 ${m % 60} 分` : `${h} 小时`
}

function fmtFullTime(ts?: number): string {
  if (!ts) return ""
  const d = new Date(ts * 1000)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function fmtShortTime(ts?: number): string {
  if (!ts) return ""
  const d = new Date(ts * 1000)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function fmtStepDuration(ms?: number): string {
  if (!ms || ms <= 0) return ""
  if (ms < 1000) return `${Math.round(ms)} 毫秒`
  const s = ms / 1000
  if (s < 60) return `${s < 10 ? s.toFixed(1).replace(/\.0$/, "") : Math.round(s)} 秒`
  return fmtDuration(Math.round(s))
}

function fmtTokens(n?: number): string {
  return Number(n || 0).toLocaleString("zh-CN")
}

function fmtCost(micro?: number): string {
  const yuan = Number(micro || 0) / 1e6
  if (yuan <= 0) return "¥0.00"
  if (yuan < 0.01) return `¥${yuan.toFixed(6)}`
  return `¥${yuan.toFixed(4)}`
}

// 列表筛选与导出共用同一套查询参数，保证“看到什么就导出什么”。
function buildRunQuery(filters: RunFilters, opts: { limit?: number; csv?: boolean } = {}): string {
  const p = new URLSearchParams()
  const q = filters.q.trim()
  if (q) p.set("q", q)
  if (filters.status) p.set("status", filters.status)
  if (filters.trigger_source) p.set("trigger_source", filters.trigger_source)
  const now = Math.floor(Date.now() / 1000)
  if (filters.range === "today") {
    const d = new Date()
    d.setHours(0, 0, 0, 0)
    p.set("from", String(Math.floor(d.getTime() / 1000)))
  } else if (filters.range === "24h") p.set("from", String(now - 86400))
  else if (filters.range === "7d") p.set("from", String(now - 7 * 86400))
  else if (filters.range === "30d") p.set("from", String(now - 30 * 86400))
  if (opts.csv) {
    p.set("format", "csv")
    p.set("limit", "5000")
  } else if (opts.limit) {
    p.set("limit", String(opts.limit))
  }
  return p.toString()
}

function downloadStamp(): string {
  const d = new Date()
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}${pad(d.getSeconds())}`
}

// 按 JSON Schema 的 properties / type / example 生成一份可编辑的输入示例，只在本地推导，不修改 Schema。
function schemaExample(raw: string): string {
  if (!raw.trim()) return ""
  let schema: any
  try { schema = JSON.parse(raw) } catch { return "" }
  const pick = (s: any, key: string, depth: number): any => {
    if (!s || typeof s !== "object" || depth > 4) return ""
    if (s.example !== undefined) return s.example
    if (s.default !== undefined) return s.default
    if (Array.isArray(s.enum) && s.enum.length > 0) return s.enum[0]
    const type = Array.isArray(s.type) ? s.type.find((t: any) => t !== "null") : s.type
    if (type === "object" || s.properties) {
      const out: Record<string, any> = {}
      for (const [k, v] of Object.entries(s.properties || {})) out[k] = pick(v, k, depth + 1)
      return out
    }
    if (type === "array") return s.items ? [pick(s.items, key, depth + 1)] : []
    if (type === "integer" || type === "number") return 1
    if (type === "boolean") return true
    if (type === "string") {
      const desc = typeof s.description === "string" ? s.description.trim() : ""
      if (desc) return `请填写${desc.slice(0, 24)}`
      return key ? `示例${key}` : "示例文本"
    }
    return ""
  }
  const sample = pick(schema, "", 0)
  if (typeof sample === "string" || sample === null) return ""
  return JSON.stringify(sample, null, 2)
}

// 客户端预览分层并提前发现循环依赖，最终仍由服务端 Kahn 校验兜底。
function previewDAG(steps: StepDef[]): DagPreview {
  const byID = new Map(steps.map((s) => [s.id, s]))
  const indeg = new Map<string, number>()
  const next = new Map<string, string[]>()
  for (const s of steps) {
    indeg.set(s.id, 0)
    next.set(s.id, [])
  }
  for (const s of steps) {
    for (const dep of s.depends_on || []) {
      if (dep === s.id) return { layers: [], error: `步骤「${s.id}」不能依赖自己` }
      if (!byID.has(dep)) return { layers: [], error: `步骤「${s.id}」依赖了不存在的步骤「${dep}」` }
      indeg.set(s.id, (indeg.get(s.id) || 0) + 1)
      next.get(dep)!.push(s.id)
    }
  }
  const layerOf = new Map<string, number>()
  const queue = steps.filter((s) => !indeg.get(s.id)).map((s) => s.id)
  for (const id of queue) layerOf.set(id, 0)
  let seen = 0
  while (queue.length > 0) {
    const id = queue.shift()!
    seen++
    for (const nxt of next.get(id) || []) {
      layerOf.set(nxt, Math.max(layerOf.get(nxt) || 0, (layerOf.get(id) || 0) + 1))
      const left = (indeg.get(nxt) || 0) - 1
      indeg.set(nxt, left)
      if (left === 0) queue.push(nxt)
    }
  }
  if (seen !== steps.length) return { layers: [], error: "步骤依赖存在循环，请检查上游依赖" }
  const layers: StepDef[][] = []
  for (const s of steps) {
    const idx = layerOf.get(s.id) || 0
    while (layers.length <= idx) layers.push([])
    layers[idx].push(s)
  }
  // 同一层内按步骤顺序排列，保持编辑器里的阅读顺序。
  for (const layer of layers) {
    layer.sort((a, b) => steps.indexOf(a) - steps.indexOf(b))
  }
  return { layers, error: "" }
}

function StepStateIcon({ status }: { status: string }) {
  if (status === "done") return <CheckCircle2 size={13} />
  if (status === "running") return <Loader2 size={13} />
  if (status === "error") return <XCircle size={13} />
  if (status === "cancelled") return <Ban size={13} />
  if (status === "skipped") return <SkipForward size={13} />
  if (status === "approved") return <CheckCircle2 size={13} />
  if (status === "pending") return <Clock3 size={13} />
  return <Circle size={13} />
}

export function Workflows() {
  const [workflows, setWorkflows] = useState<Workflow[]>([])
  const [runs, setRuns] = useState<Run[]>([])
  const [watches, setWatches] = useState<WatchInfo[]>([])
  const [selected, setSelected] = useState<Run | null>(null)
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState("")
  const [msg, setMsg] = useState("")
  const [editor, setEditor] = useState<Editor | null>(null)
  const [saving, setSaving] = useState(false)
  const [editErr, setEditErr] = useState("")
  const [idDraft, setIdDraft] = useState<{ index: number; value: string } | null>(null)
  const [runFor, setRunFor] = useState<number | null>(null)
  const [runInput, setRunInput] = useState("")
  const [starting, setStarting] = useState(false)
  const [acting, setActing] = useState(false)
  const [openResult, setOpenResult] = useState<Record<number, boolean>>({})
  const [rotating, setRotating] = useState(false)
  const [showHookSecret, setShowHookSecret] = useState(false)
  const [hookCopied, setHookCopied] = useState("")
  const [recentRuns, setRecentRuns] = useState<Run[]>([])
  const [filters, setFilters] = useState<RunFilters>(EMPTY_RUN_FILTERS)
  const [historyLoading, setHistoryLoading] = useState(false)
  const [runLogs, setRunLogs] = useState<StepLog[]>([])
  const [logsLoading, setLogsLoading] = useState(false)
  const [retrying, setRetrying] = useState(false)
  const [exporting, setExporting] = useState(false)
  const selectedRef = useRef<Run | null>(null)
  const runSeq = useRef(0)
  const historySeq = useRef(0)
  const logSeq = useRef(0)
  const filterInitRef = useRef(false)
  const loadTaskSeq = useRef(0)
  const editorRef = useRef<HTMLDivElement | null>(null)
  const editErrRef = useRef<HTMLDivElement | null>(null)
  const baselineRef = useRef("")
  const rootRef = useRef<HTMLDivElement | null>(null)
  useEffect(() => { selectedRef.current = selected }, [selected])
  const selectedLogKey = selected ? `${selected.id}:${selected.status}:${selected.finished_at}:${(selected.steps || []).map((s) => `${s.status}:${s.attempts || 0}`).join(",")}` : ""

  // 工作流页自己管理底部留白，避免吸底保存条被通用页底 padding 顶起。
  useEffect(() => {
    const page = rootRef.current?.closest(".page")
    if (!page) return
    page.classList.add("wf-page")
    return () => page.classList.remove("wf-page")
  }, [])

  // 新建流程没有已保存基线：已有名称或做过修改就算未保存；模板载入后也会提示未保存。
  const editorDirty = !!editor && (editor.id ? baselineRef.current !== JSON.stringify(editor) : editor.name.trim() !== "" || baselineRef.current !== JSON.stringify(editor))
  const runningCount = recentRuns.filter((r) => r.status === "running" || r.status === "queued").length
  const waitingCount = recentRuns.filter((r) => r.status === "waiting").length
  const hasActiveFilters = !!(filters.q.trim() || filters.status || filters.trigger_source || filters.range)

  function focusEditError() {
    window.requestAnimationFrame(() => editErrRef.current?.scrollIntoView({ behavior: "smooth", block: "center" }))
  }

  async function load(selectRunId?: number) {
    const seq = ++runSeq.current
    const hseq = ++historySeq.current
    try {
      const [d, hd] = await Promise.all([
        api<{ workflows: Workflow[]; runs: Run[]; watches?: WatchInfo[] }>("/api/workflows"),
        api<{ runs: Run[]; count: number }>(`/api/workflow-runs?${buildRunQuery(filters, { limit: 30 })}`),
      ])
      if (seq !== runSeq.current) return
      setWorkflows(d.workflows || [])
      setWatches(d.watches || [])
      setRecentRuns(d.runs || [])
      const list = hd.runs || []
      if (hseq === historySeq.current) setRuns(list)
      let next: Run | null = null
      if (selectRunId) next = list.find((r) => r.id === selectRunId) || null
      else if (!selectedRef.current) next = list[0] || null
      else next = list.find((r) => r.id === selectedRef.current?.id) || null
      if (!next) {
        const wantID = selectRunId || selectedRef.current?.id
        if (wantID) {
          try {
            const detail = await api<{ run: Run }>(`/api/workflow-runs/${wantID}`)
            if (seq !== runSeq.current) return
            next = detail.run || null
          } catch {
            if (selectRunId) next = null
          }
        }
      }
      if (next) { setSelected(next); selectedRef.current = next }
      else if (selectRunId) { setSelected(null); selectedRef.current = null }
    } catch (e: any) {
      if (seq === runSeq.current && e?.name !== "AbortError") setErr(e?.message || "读取工作流失败，请稍后重试")
    } finally {
      if (seq === runSeq.current) setLoading(false)
    }
  }

  async function loadHistory(f: RunFilters) {
    const seq = ++historySeq.current
    setHistoryLoading(true)
    try {
      const hd = await api<{ runs: Run[]; count: number }>(`/api/workflow-runs?${buildRunQuery(f, { limit: 30 })}`)
      if (seq !== historySeq.current) return
      const list = hd.runs || []
      setRuns(list)
      const cur = selectedRef.current
      if (cur) {
        const match = list.find((r) => r.id === cur.id)
        if (match) { setSelected(match); selectedRef.current = match }
      }
    } catch (e: any) {
      if (seq === historySeq.current && e?.name !== "AbortError") setErr(e?.message || "筛选运行记录失败")
    } finally {
      if (seq === historySeq.current) setHistoryLoading(false)
    }
  }

  async function loadLogs(runID: number) {
    const seq = ++logSeq.current
    setLogsLoading(true)
    try {
      const d = await api<{ logs: StepLog[] }>(`/api/workflow-runs/${runID}/logs`)
      if (seq !== logSeq.current) return
      setRunLogs(d.logs || [])
    } catch {
      if (seq === logSeq.current) setRunLogs([])
    } finally {
      if (seq === logSeq.current) setLogsLoading(false)
    }
  }

  async function loadRun(id: number) {
    const seq = ++loadTaskSeq.current
    try {
      const d = await api<{ run: Run }>(`/api/workflow-runs/${id}`)
      if (seq !== loadTaskSeq.current) return
      if (d.run) {
        setSelected(d.run)
        selectedRef.current = d.run
        setRuns((prev) => prev.map((r) => (r.id === id ? d.run : r)))
        setRecentRuns((prev) => prev.map((r) => (r.id === id ? d.run : r)))
      }
    } catch { /* 保留当前内容 */ }
  }

  useEffect(() => {
    setLoading(true); setErr("")
    void load()
    return () => { runSeq.current++; historySeq.current++; logSeq.current++ }
  }, [])

  useEffect(() => {
    if (!filterInitRef.current) { filterInitRef.current = true; return }
    const delay = filters.q ? 280 : 0
    const t = window.setTimeout(() => { void loadHistory(filters) }, delay)
    return () => window.clearTimeout(t)
  }, [filters.q, filters.status, filters.trigger_source, filters.range])

  useEffect(() => {
    if (!runActive(selected)) return
    const id = selected!.id
    const t = window.setInterval(() => { if (document.visibilityState !== "hidden") void loadRun(id) }, 2000)
    return () => window.clearInterval(t)
  }, [selected?.id, selected?.status])

  useEffect(() => {
    logSeq.current++
    setOpenResult({})
    setRunLogs([])
    setLogsLoading(false)
  }, [selected?.id])

  useEffect(() => {
    if (selected?.id) void loadLogs(selected.id)
  }, [selectedLogKey])

  function fromTemplate(t: WorkflowTemplate): Editor {
    const base = t.make()
    const used = new Set(workflows.map((w) => w.name))
    if (!used.has(base.name)) return base
    for (let i = 2; i < 100; i++) {
      const name = `${base.name} ${i}`
      if (!used.has(name)) return { ...base, name }
    }
    return base
  }

  function startEditing(next: Editor) {
    baselineRef.current = JSON.stringify(next)
    setEditor(next)
    setMsg(""); setEditErr(""); setIdDraft(null); setShowHookSecret(false); setHookCopied("")
    window.setTimeout(() => editorRef.current?.scrollIntoView({ behavior: "smooth", block: "start" }), 30)
  }

  async function openEditor(w?: Workflow) {
    if (editor && editorDirty) {
      const ok = await uiConfirm({ title: "放弃当前未保存的修改？", description: "继续会把正在编辑的内容替换掉。", confirmText: "继续", danger: true })
      if (!ok) return
    }
    if (w) {
      startEditing({
        id: w.id, name: w.name, description: w.description, schedule: w.schedule || "none", hour: w.hour, minute: w.minute,
        enabled: w.enabled, input_schema: w.input_schema || "", max_parallel: w.max_parallel || 4,
        timezone: w.timezone || "Asia/Shanghai", webhook_enabled: !!w.webhook_enabled,
        webhook_token: w.webhook_token || "", webhook_secret: w.webhook_secret || "",
        trigger_watch_ids: [...(w.trigger_watch_ids || [])], trigger_on_task_done: !!w.trigger_on_task_done,
        steps: (w.steps || []).map((s) => ({ ...s, depends_on: [...(s.depends_on || [])] })),
      })
    } else startEditing(emptyEditor())
  }

  async function applyTemplate(t: WorkflowTemplate) {
    if (editor && editorDirty) {
      const ok = await uiConfirm({ title: "替换当前编辑内容？", description: `当前未保存的修改会被「${t.title}」模板覆盖。`, confirmText: "替换", danger: true })
      if (!ok) return
    }
    startEditing(fromTemplate(t))
  }

  async function closeEditor() {
    if (saving) return
    if (editor && editorDirty) {
      const ok = await uiConfirm({ title: "放弃未保存的修改？", description: "当前编辑内容尚未保存，关闭后会丢失。", confirmText: "放弃修改", danger: true })
      if (!ok) return
    }
    setEditor(null); setIdDraft(null); setEditErr(""); setShowHookSecret(false); setHookCopied("")
  }

  function patchStep(i: number, patch: Partial<StepDef>) {
    if (!editor) return
    setEditor({ ...editor, steps: editor.steps.map((s, idx) => idx === i ? { ...s, ...patch } : s) })
  }

  function toggleDep(i: number, depID: string) {
    if (!editor) return
    const cur = editor.steps[i].depends_on || []
    const next = cur.includes(depID) ? cur.filter((d) => d !== depID) : [...cur, depID]
    // 按步骤顺序排列依赖，保存后的 JSON 更稳定。
    const order = new Map(editor.steps.map((s, idx) => [s.id, idx]))
    next.sort((a, b) => (order.get(a) ?? 99) - (order.get(b) ?? 99))
    patchStep(i, { depends_on: next })
  }

  function renameStepID(i: number, raw: string) {
    if (!editor) return
    const next = raw.trim()
    const old = editor.steps[i].id
    setIdDraft(null)
    setEditErr("")
    if (next === old) return
    if (!STEP_ID_RE.test(next)) {
      setEditErr("步骤 ID 需以字母开头，只能包含字母、数字、下划线或连字符，最多 32 个字符")
      return
    }
    if (editor.steps.some((s, idx) => idx !== i && s.id === next)) {
      setEditErr(`步骤 ID「${next}」已被其他步骤使用`)
      return
    }
    const replaceText = (text: string, from: string, to: string) => text.split(from).join(to)
    const replaceExprRefs = (text?: string) => {
      if (!text || !text.includes(old)) return text
      let out = replaceText(text, `{{steps.${old}.`, `{{steps.${next}.`)
      out = replaceText(out, `"${old}"`, `"${next}"`)
      out = replaceText(out, `'${old}'`, `'${next}'`)
      return replaceText(out, `steps.${old}.`, `steps.${next}.`)
    }
    const steps = editor.steps.map((s, idx) => {
      const depends_on = dedupe((s.depends_on || []).map((d) => d === old ? next : d))
      const when = replaceExprRefs(s.when)
      if (idx === i) return { ...s, id: next, depends_on }
      return { ...s, depends_on, when, prompt: s.prompt.split(`{{steps.${old}.`).join(`{{steps.${next}.`) }
    })
    setEditor({ ...editor, steps })
  }

  function moveStep(i: number, dir: -1 | 1) {
    if (!editor) return
    const j = i + dir
    if (j < 0 || j >= editor.steps.length) return
    const next = [...editor.steps]
    ;[next[i], next[j]] = [next[j], next[i]]
    setEditor({ ...editor, steps: next })
  }

  function removeStep(i: number) {
    if (!editor || editor.steps.length <= 1) return
    const removed = editor.steps[i]
    const parents = (removed.depends_on || []).filter((d) => d !== removed.id)
    const steps = editor.steps.filter((_, idx) => idx !== i).map((s) => ({
      ...s,
      depends_on: dedupe((s.depends_on || []).flatMap((d) => d === removed.id ? parents : [d]).filter((d) => d !== s.id)),
    }))
    setEditor({ ...editor, steps })
  }

  function addStep() {
    if (!editor || editor.steps.length >= MAX_STEPS) return
    const id = nextStepID(editor.steps)
    const prev = editor.steps[editor.steps.length - 1]
    // 默认接在最后一步之后，延续原来的顺序体验；想并行就取消勾选上游依赖。
    const deps = prev && prev.id ? [prev.id] : []
    setEditor({ ...editor, steps: [...editor.steps, blankStep(id, deps, editor.steps.length)] })
  }

  function validateEditor(ed: Editor): string {
    if (!ed.name.trim()) return "请填写工作流名称"
    if (ed.steps.length === 0) return "至少添加一个步骤"
    if (ed.steps.length > MAX_STEPS) return `一个工作流最多 ${MAX_STEPS} 步`
    if (ed.max_parallel < 1 || ed.max_parallel > MAX_PARALLEL) return `最大并行步数需在 1–${MAX_PARALLEL} 之间`
    const ids = new Set<string>()
    for (let i = 0; i < ed.steps.length; i++) {
      const s = ed.steps[i]
      if (!s.id.trim()) return `第 ${i + 1} 步还没有步骤 ID`
      if (!STEP_ID_RE.test(s.id)) return `第 ${i + 1} 步 ID 不合法`
      if (ids.has(s.id)) return `步骤 ID「${s.id}」重复`
      ids.add(s.id)
      if (!s.prompt.trim()) return `第 ${i + 1} 步「${s.name || s.id}」还没有填写任务说明`
      if (s.when && [...s.when].length > 500) return `第 ${i + 1} 步条件表达式最多 500 字`
      if (s.output_schema?.trim()) {
        try { JSON.parse(s.output_schema) } catch { return `第 ${i + 1} 步输出 Schema 不是合法 JSON` }
      }
    }
    if (ed.input_schema.trim()) {
      try { JSON.parse(ed.input_schema) } catch { return "工作流输入 Schema 不是合法 JSON" }
    }
    const preview = previewDAG(ed.steps)
    if (preview.error) return preview.error
    return ""
  }

  async function save() {
    if (!editor || saving) return
    setEditErr("")
    const invalid = validateEditor(editor)
    if (invalid) { setEditErr(invalid); focusEditError(); return }
    setSaving(true)
    try {
      const steps = editor.steps.map((s) => ({
        id: s.id.trim(),
        name: s.name.trim(),
        prompt: s.prompt.trim(),
        depends_on: dedupe((s.depends_on || []).filter(Boolean)),
        when: (s.when || "").trim(),
        approval_before: !!s.approval_before,
        plan_only: !!s.plan_only,
        retry: Math.max(0, Math.trunc(s.retry || 0)),
        retry_delay_seconds: Math.max(0, Math.trunc(s.retry_delay_seconds || 0)),
        timeout_seconds: Math.max(0, Math.trunc(s.timeout_seconds || 0)),
        output_schema: (s.output_schema || "").trim(),
      }))
      const body = JSON.stringify({
        name: editor.name.trim(), description: editor.description.trim(), steps, schedule: editor.schedule,
        hour: editor.hour, minute: editor.minute, enabled: editor.enabled,
        input_schema: editor.input_schema.trim(), max_parallel: editor.max_parallel,
        timezone: editor.timezone, webhook_enabled: editor.webhook_enabled,
        trigger_watch_ids: editor.trigger_watch_ids, trigger_on_task_done: editor.trigger_on_task_done,
      })
      if (editor.id) {
        await api(`/api/workflows/${editor.id}`, { method: "PUT", body })
        setMsg("已保存工作流")
      } else {
        const created = await api<{ workflow?: Workflow }>("/api/workflows", { method: "POST", body })
        setMsg(created.workflow?.webhook_enabled ? "已创建工作流；Webhook 地址与密钥已生成，可在「编辑」中复制" : "已创建工作流")
      }
      baselineRef.current = JSON.stringify(editor)
      setEditor(null)
      setIdDraft(null)
      await load()
    } catch (e: any) {
      setEditErr(e?.message || "保存失败，请稍后重试"); focusEditError()
    } finally { setSaving(false) }
  }

  async function rotateWebhook() {
    if (!editor?.id || rotating || saving || editorDirty) return
    if (!(await uiConfirm({ title: "重新生成 Webhook 地址与密钥？", description: "旧地址和旧签名密钥会立即失效，外部调用方需要用新凭据重新配置。", confirmText: "重新生成", danger: true }))) return
    setRotating(true); setErr("")
    try {
      const d = await api<{ workflow: Workflow }>(`/api/workflows/${editor.id}/webhook/rotate`, { method: "POST", body: "{}" })
      const next: Editor = { ...editor, webhook_token: d.workflow.webhook_token || "", webhook_secret: d.workflow.webhook_secret || "" }
      baselineRef.current = JSON.stringify(next)
      setEditor(next)
      setShowHookSecret(false); setHookCopied("")
      setMsg("已重新生成 Webhook 地址与签名密钥")
      await load()
    } catch (e: any) {
      setErr(e?.message || "重新生成失败，请稍后重试")
    } finally { setRotating(false) }
  }

  function toggleWatchTrigger(id: number) {
    if (!editor) return
    const has = editor.trigger_watch_ids.includes(id)
    setEditor({ ...editor, trigger_watch_ids: has ? editor.trigger_watch_ids.filter((x) => x !== id) : [...editor.trigger_watch_ids, id] })
  }

  function copyHook(field: string, text: string) {
    void copyText(text).then((ok) => {
      if (!ok) { setErr("复制失败，请手动选中复制"); return }
      setHookCopied(field)
      window.setTimeout(() => setHookCopied((cur) => cur === field ? "" : cur), 1600)
    })
  }

  async function remove(w: Workflow) {
    if (!(await uiConfirm({ title: `删除工作流「${w.name}」？`, description: "工作流和它的历史运行记录都会删除，已经写入工作区的文件不受影响。", confirmText: "删除", danger: true }))) return
    try {
      await api(`/api/workflows/${w.id}`, { method: "DELETE" })
      if (editor?.id === w.id) setEditor(null)
      if (selected?.workflow_id === w.id) { setSelected(null); selectedRef.current = null }
      if (runFor === w.id) setRunFor(null)
      setMsg("已删除工作流")
      await load()
    } catch (e: any) { setErr(e?.message || "删除失败") }
  }

  async function toggle(w: Workflow) {
    try {
      await api(`/api/workflows/${w.id}`, {
        method: "PUT",
        body: JSON.stringify({
          name: w.name, description: w.description, steps: w.steps, schedule: w.schedule, hour: w.hour, minute: w.minute,
          enabled: !w.enabled, input_schema: w.input_schema || "", max_parallel: w.max_parallel || 4,
        }),
      })
      await load()
    } catch (e: any) { setErr(e?.message || "切换失败") }
  }

  async function startRun(w: Workflow) {
    if (starting) return
    setStarting(true); setErr("")
    try {
      const d = await api<RunReply>(`/api/workflows/${w.id}/run`, { method: "POST", body: JSON.stringify({ input: runInput.trim() }) })
      setRunFor(null); setRunInput(""); setMsg(`已启动「${w.name}」`)
      if (d.run) { setSelected(d.run); selectedRef.current = d.run }
      await load(d.run?.id)
    } catch (e: any) {
      setErr(e?.message || "启动失败")
    } finally { setStarting(false) }
  }

  async function approve(run: Run) {
    if (acting) return
    setActing(true); setErr("")
    try {
      const d = await api<RunReply>(`/api/workflow-runs/${run.id}/approve`, { method: "POST", body: "{}" })
      if (d.run) { setSelected(d.run); selectedRef.current = d.run }
      await load(run.id)
    } catch (e: any) { setErr(e?.message || "确认失败") } finally { setActing(false) }
  }

  async function cancelRun(run: Run) {
    if (acting) return
    if (!(await uiConfirm({ title: "停止这次工作流运行？", description: "正在执行的步骤会被中断，已完成的步骤结果会保留。", confirmText: "停止", danger: true }))) return
    setActing(true)
    try {
      const d = await api<RunReply>(`/api/workflow-runs/${run.id}/cancel`, { method: "POST", body: "{}" })
      if (d.run) { setSelected(d.run); selectedRef.current = d.run }
      await load(run.id)
    } catch (e: any) { setErr(e?.message || "停止失败") } finally { setActing(false) }
  }

  async function retryRun(run: Run) {
    if (retrying) return
    setRetrying(true); setErr("")
    try {
      const d = await api<RunReply>(`/api/workflow-runs/${run.id}/retry`, { method: "POST", body: "{}" })
      if (d.run) { setSelected(d.run); selectedRef.current = d.run }
      setMsg(`已启动重跑（原运行 #${run.id}），已完成步骤会直接沿用`)
      await load(d.run?.id)
    } catch (e: any) { setErr(e?.message || "重跑失败，请稍后重试") } finally { setRetrying(false) }
  }

  async function exportCSV() {
    if (exporting) return
    setExporting(true); setErr("")
    try {
      const blob = await apiBlob(`/api/workflow-runs?${buildRunQuery(filters, { csv: true })}`)
      const url = URL.createObjectURL(blob)
      const a = document.createElement("a")
      a.href = url
      a.download = `badseed-workflow-runs-${downloadStamp()}.csv`
      document.body.appendChild(a)
      a.click()
      a.remove()
      window.setTimeout(() => URL.revokeObjectURL(url), 1000)
      setMsg(hasActiveFilters ? "已导出当前筛选结果 CSV" : "已导出运行记录 CSV")
    } catch (e: any) { setErr(e?.message || "导出失败，请稍后重试") } finally { setExporting(false) }
  }

  function resetFilters() {
    setFilters(EMPTY_RUN_FILTERS)
  }

  const editorPreview = editor ? previewDAG(editor.steps) : null
  const waitingIndex = selected ? (selected.waiting_step >= 0 ? selected.waiting_step : -1) : -1
  const waitingStep = selected && waitingIndex >= 0 ? selected.steps?.[waitingIndex] : undefined
  const selectedStats = selected ? runStats(selected) : null
  const selectedReused = selected ? (selected.steps || []).filter((s) => s.reused).length : 0
  const selectedDuration = selected?.started_at && selected?.finished_at
    ? fmtDuration(selected.finished_at - selected.started_at)
    : selected && runActive(selected) && selected.started_at ? "进行中" : ""
  const stepLogsByIndex: Record<number, StepLog[]> = {}
  for (const lg of runLogs) {
    const arr = stepLogsByIndex[lg.step_index] || []
    arr.push(lg)
    stepLogsByIndex[lg.step_index] = arr
  }

  return (
    <div className="wf-wrap" ref={rootRef}>
      {msg && <div className="spec-notice" role="status">{msg}</div>}
      {err && <div className="spec-error spec-error-row" role="alert"><span>{err}</span><button type="button" className="btn small" onClick={() => { setErr(""); void load() }}>重试</button></div>}

      <div className="card wf-hero">
        <div className="wf-hero-main">
          <span className="wf-hero-icon" aria-hidden="true"><GitBranch size={18} /></span>
          <div>
            <h3>工作流编排</h3>
            <p className="small muted">把多步任务画成一张依赖图：并行、条件跳过、失败重试、超时中止和 JSON 校验；可由手动、定时、Webhook、订阅监控或任务完成触发，沿用现有工具、审批、通知与配额。</p>
          </div>
        </div>
        <div className="wf-hero-side">
          {!loading && (
            <div className="wf-stats" aria-label="工作流概览">
              <span className="wf-stat"><b>{workflows.length}</b> 条流程</span>
              <span className={`wf-stat ${runningCount > 0 ? "live" : ""}`}><b>{runningCount}</b> 运行中</span>
              <span className={`wf-stat ${waitingCount > 0 ? "warn" : ""}`}><b>{waitingCount}</b> 待确认</span>
            </div>
          )}
          <button type="button" className="btn primary small" onClick={() => void openEditor()}><Plus size={15} /> 新建工作流</button>
        </div>
      </div>

      {editor && (
        <section className="card wf-editor" ref={editorRef} aria-label={editor.id ? "编辑工作流" : "新建工作流"}>
          <div className="market-editor-head wf-editor-head">
            <div>
              <h3>{editor.id ? `编辑工作流「${editor.name || "未命名"}」` : "新建工作流"}</h3>
              <p className="small muted">先给流程起个名字，再把步骤连起来。每一步结束后，结果会交给下游步骤，并出现在右侧的运行详情里。</p>
            </div>
            <button type="button" className="x" disabled={saving} onClick={() => void closeEditor()} aria-label="关闭编辑器">✕</button>
          </div>
          {!editor.id && (
            <div className="wf-template-strip">
              <span><Sparkles size={13} /> 从模板开始</span>
              {TEMPLATES.map((t) => (
                <button type="button" key={t.key} className="chip" title={t.tagline} onClick={() => void applyTemplate(t)}>{t.title}</button>
              ))}
            </div>
          )}
          <details className="wf-help">
            <summary>变量与条件写法</summary>
            <div className="wf-help-grid">
              <div><b>任务说明里</b><p>用 <code>{"{{input}}"}</code> 取启动输入，用 <code>{"{{steps.步骤ID.output}}"}</code> 引用上游步骤结果。</p></div>
              <div><b>条件表达式</b><p>可使用 <code>input</code>、<code>inputs</code>、<code>stepStatus("id")</code>、<code>stepOutput("id")</code>、<code>stepDone("id")</code>、<code>hasPrefix</code>、<code>lower</code>、<code>match</code> 等只读函数。</p></div>
            </div>
          </details>
          {editErr && <div className="spec-error" role="alert" ref={editErrRef}>{editErr}</div>}
          <div className="market-form-grid">
            <label className="market-field"><span>名称 <b>*</b></span><input className="input" maxLength={60} value={editor.name} placeholder="例如：周报生产线" onChange={(e) => setEditor({ ...editor, name: e.target.value })} /></label>
            <label className="market-field"><span>目标说明</span><input className="input" maxLength={500} value={editor.description} placeholder="这套流程最终要产出什么" onChange={(e) => setEditor({ ...editor, description: e.target.value })} /></label>
            <label className="market-field"><span>定时方式</span>
              <select className="input" value={editor.schedule} onChange={(e) => setEditor({ ...editor, schedule: e.target.value })}>
                <option value="none">手动运行</option><option value="daily">每天</option><option value="weekday">周一至周五</option><option value="workday">中国法定工作日（含调休）</option><option value="weekly">每周一</option>
              </select>
            </label>
            {editor.schedule !== "none" && (
              <>
                <label className="market-field"><span>触发时间（当地时区）</span>
                  <input className="input" type="time" value={`${String(editor.hour).padStart(2, "0")}:${String(editor.minute).padStart(2, "0")}`} onChange={(e) => { const [h, m] = e.target.value.split(":").map(Number); setEditor({ ...editor, hour: isNaN(h) ? 9 : h, minute: isNaN(m) ? 0 : m }) }} />
                </label>
                <label className="market-field"><span>时区</span>
                  <select className="input" value={editor.timezone} onChange={(e) => setEditor({ ...editor, timezone: e.target.value })}>
                    {TIMEZONE_OPTIONS.map(([value, label]) => <option key={value} value={value}>{label}</option>)}
                    {!TIMEZONE_OPTIONS.some(([value]) => value === editor.timezone) && <option value={editor.timezone}>{editor.timezone}</option>}
                  </select>
                </label>
              </>
            )}
          </div>
          {editor.schedule === "workday" && <p className="wf-schedule-hint small muted">按国务院节假日安排计算：自动跳过法定节假日并识别调休上班日（内置 2025–2026 年官方日历，之后年份回退到周一至周五）。</p>}

          <div className="wf-trigger-box">
            <div className="wf-trigger-box-head">
              <b>自动触发</b>
              <small className="muted">手动运行始终可用；下面几种方式可以同时启用</small>
            </div>
            <div className="wf-trigger-opts">
              <label className="wf-trigger-opt">
                <input type="checkbox" checked={editor.webhook_enabled} onChange={(e) => setEditor({ ...editor, webhook_enabled: e.target.checked })} />
                <span><b>Webhook 入站</b><small>外部系统用 POST 触发，地址令牌 + HMAC 验签</small></span>
              </label>
              <label className="wf-trigger-opt">
                <input type="checkbox" checked={editor.trigger_on_task_done} onChange={(e) => setEditor({ ...editor, trigger_on_task_done: e.target.checked })} />
                <span><b>任务完成时</b><small>工作区智能体任务完成后触发（不含工作流步骤）</small></span>
              </label>
            </div>
            {editor.webhook_enabled && (
              <div className="wf-hook-panel">
                {editor.webhook_token ? (
                  <>
                    <div className="wf-hook-row">
                      <span className="wf-hook-label">入站地址</span>
                      <code className="wf-hook-value">{typeof window !== "undefined" ? `${window.location.origin}/api/workflow-hooks/${editor.webhook_token}` : `/api/workflow-hooks/${editor.webhook_token}`}</code>
                      <div className="wf-hook-btns">
                        <button type="button" className="btn small" onClick={() => copyHook("url", `${window.location.origin}/api/workflow-hooks/${editor.webhook_token}`)}>{hookCopied === "url" ? "已复制" : "复制地址"}</button>
                      </div>
                    </div>
                    <div className="wf-hook-row">
                      <span className="wf-hook-label">签名密钥</span>
                      <code className="wf-hook-value wf-hook-secret">{showHookSecret ? editor.webhook_secret : "•".repeat(24)}</code>
                      <div className="wf-hook-btns">
                        <button type="button" className="btn small ghost" onClick={() => setShowHookSecret((v) => !v)}>{showHookSecret ? "隐藏" : "显示"}</button>
                        <button type="button" className="btn small" onClick={() => copyHook("secret", editor.webhook_secret)}>{hookCopied === "secret" ? "已复制" : "复制密钥"}</button>
                      </div>
                    </div>
                    <div className="wf-hook-foot">
                      <details className="wf-hook-help">
                        <summary>签名与幂等说明</summary>
                        <p>请求头带 <code>X-Badseed-Timestamp</code>（Unix 秒，5 分钟内有效）与 <code>X-Badseed-Signature: sha256=&lt;hex(HMAC_SHA256(secret, timestamp + "." + 原始请求体))&gt;</code>。建议同时带 <code>X-Badseed-Delivery</code>（或 <code>Idempotency-Key</code>），同一个键重复回调只执行一次；请求体最长 64 KB，会原样作为启动输入。</p>
                      </details>
                      {editor.id && <button type="button" className="btn small ghost wf-hook-rotate" disabled={editorDirty || rotating || saving} title={editorDirty ? "请先保存当前修改，再重新生成" : "旧地址与旧密钥会立即失效"} onClick={() => void rotateWebhook()}>{rotating ? "生成中…" : "重新生成地址与密钥"}</button>}
                    </div>
                  </>
                ) : (
                  <small className="muted">保存后生成专属入站地址与签名密钥；保存后再次点「编辑」即可复制。</small>
                )}
              </div>
            )}
            <div className="wf-watch-box">
              <div className="wf-watch-head">
                <b>订阅 / 监控更新时</b>
                <small className="muted">RSS 新条目、网页变化或命中关键词时触发</small>
              </div>
              {watches.length === 0 ? (
                <small className="muted">还没有订阅或监控，可到「订阅与监控」页签添加。</small>
              ) : (
                <div className="wf-watch-list">
                  {watches.map((wch) => {
                    const on = editor.trigger_watch_ids.includes(wch.id)
                    return (
                      <button type="button" key={wch.id} className={`wf-dep-chip ${on ? "on" : ""}`} aria-pressed={on} onClick={() => toggleWatchTrigger(wch.id)} title={wch.url}>
                        {on ? "✓ " : ""}{wch.kind === "rss" ? "RSS" : "网页"} · {wch.label || wch.url}
                      </button>
                    )
                  })}
                </div>
              )}
            </div>
          </div>

          <details className="wf-step-adv wf-workflow-adv">
            <summary>高级：并行度与启动输入 Schema</summary>
            <div className="wf-adv-grid">
              <label className="wf-adv-field"><span>最大并行步数（1–{MAX_PARALLEL}）</span>
                <input className="input" type="number" min={1} max={MAX_PARALLEL} value={editor.max_parallel} onChange={(e) => setEditor({ ...editor, max_parallel: clampInt(e.target.value, 1, MAX_PARALLEL) })} />
              </label>
              <label className="wf-adv-field wide"><span>启动输入 JSON Schema（可选）</span>
                <textarea className="input" rows={3} value={editor.input_schema} placeholder={'例如：{"type":"object","properties":{"topic":{"type":"string"}},"required":["topic"]}'} onChange={(e) => setEditor({ ...editor, input_schema: e.target.value })} />
                <small className="wf-adv-hint">配置后，启动运行时输入必须是合法 JSON 并符合该 Schema；留空则不限制格式。</small>
              </label>
            </div>
          </details>

          <div className="wf-steps-edit">
            {editor.steps.map((st, i) => {
              const deps = st.depends_on || []
              const advCount = [st.when?.trim(), st.retry, st.retry_delay_seconds, st.timeout_seconds, st.output_schema?.trim()].filter((v) => v !== undefined && v !== "" && v !== 0).length
              const otherSteps = editor.steps.filter((_, idx) => idx !== i)
              return (
                <div className="wf-step-edit" key={i}>
                  <div className="wf-step-head">
                    <span className="wf-step-no">{i + 1}</span>
                    <input className="input wf-step-name" maxLength={40} value={st.name} placeholder={`步骤 ${i + 1} 名称`} onChange={(e) => patchStep(i, { name: e.target.value })} aria-label={`第 ${i + 1} 步名称`} />
                    <label className="wf-step-idwrap"><span>ID</span>
                      <input
                        className="input"
                        value={idDraft?.index === i ? idDraft.value : st.id}
                        maxLength={32}
                        spellCheck={false}
                        aria-label={`第 ${i + 1} 步 ID`}
                        onFocus={() => setIdDraft({ index: i, value: st.id })}
                        onChange={(e) => setIdDraft({ index: i, value: e.target.value })}
                        onBlur={(e) => renameStepID(i, e.target.value)}
                        onKeyDown={(e) => { if (e.key === "Enter") (e.target as HTMLInputElement).blur() }}
                      />
                    </label>
                    <button type="button" className="btn small ghost" disabled={i === 0} onClick={() => moveStep(i, -1)} title="上移步骤" aria-label="上移步骤"><ArrowUp size={15} /></button>
                    <button type="button" className="btn small ghost" disabled={i === editor.steps.length - 1} onClick={() => moveStep(i, 1)} title="下移步骤" aria-label="下移步骤"><ArrowDown size={15} /></button>
                    <button type="button" className="btn small ghost" disabled={editor.steps.length <= 1} onClick={() => removeStep(i)} title="删除步骤" aria-label="删除步骤"><Trash2 size={15} /></button>
                  </div>
                  <textarea className="input" rows={4} value={st.prompt} maxLength={8000} placeholder="这一步要做什么；需要的话引用 {{input}} 或 {{steps.上游ID.output}}" onChange={(e) => patchStep(i, { prompt: e.target.value })} aria-label={`第 ${i + 1} 步任务说明`} />
                  <div className="wf-deps">
                    <span className="wf-deps-label">上游依赖</span>
                    <div className="wf-deps-list">
                      {otherSteps.length === 0 && <span className="small muted">入口步骤，无需依赖</span>}
                      {otherSteps.map((other) => {
                        const on = deps.includes(other.id)
                        return (
                          <button type="button" key={other.id} className={`wf-dep-chip ${on ? "on" : ""}`} aria-pressed={on} onClick={() => toggleDep(i, other.id)} title={`${on ? "取消依赖" : "依赖"} ${other.name || other.id}`}>
                            {on ? "✓ " : ""}{other.name || other.id}<small>{other.id}</small>
                          </button>
                        )
                      })}
                    </div>
                    <small className="wf-adv-hint">不选表示入口可立即执行；选多个表示等所有上游完成后一起交给这一步。步骤之间不能形成循环。</small>
                  </div>
                  <div className="wf-step-opts">
                    <label><input type="checkbox" checked={!!st.approval_before} onChange={(e) => patchStep(i, { approval_before: e.target.checked })} /> 执行前需要我确认</label>
                    <label><input type="checkbox" checked={!!st.plan_only} onChange={(e) => patchStep(i, { plan_only: e.target.checked })} /> 只读规划（不改文件）</label>
                  </div>
                  <details className="wf-step-adv">
                    <summary>条件、重试、超时与输出 Schema{advCount > 0 ? `（已设置 ${advCount} 项）` : ""}</summary>
                    <div className="wf-adv-grid">
                      <label className="wf-adv-field wide"><span>执行条件（可选，返回 true 才执行）</span>
                        <input className="input" maxLength={500} value={st.when || ""} placeholder='例如：stepDone("step-1") && hasPrefix(lower(stepOutput("step-1")), "周报")' onChange={(e) => patchStep(i, { when: e.target.value })} />
                        <small className="wf-adv-hint">留空时，只要任一上游失败或被跳过，本步也会自动跳过；写了条件表达式后可按需处理失败上游或做分支合并。</small>
                      </label>
                      <label className="wf-adv-field"><span>失败重试次数（0–3）</span>
                        <input className="input" type="number" min={0} max={3} value={st.retry || ""} placeholder="0" onChange={(e) => patchStep(i, { retry: clampInt(e.target.value || "0", 0, 3) })} />
                      </label>
                      <label className="wf-adv-field"><span>重试间隔秒（0–30）</span>
                        <input className="input" type="number" min={0} max={30} value={st.retry_delay_seconds || ""} placeholder="0" onChange={(e) => patchStep(i, { retry_delay_seconds: clampInt(e.target.value || "0", 0, 30) })} />
                      </label>
                      <label className="wf-adv-field"><span>单步超时秒（0 不限制，最多 3600）</span>
                        <input className="input" type="number" min={0} max={3600} value={st.timeout_seconds || ""} placeholder="0" onChange={(e) => patchStep(i, { timeout_seconds: clampInt(e.target.value || "0", 0, 3600) })} />
                      </label>
                      <label className="wf-adv-field wide"><span>输出 JSON Schema（可选）</span>
                        <textarea className="input" rows={3} value={st.output_schema || ""} placeholder={'例如：{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}'} onChange={(e) => patchStep(i, { output_schema: e.target.value })} />
                        <small className="wf-adv-hint">配置后会从步骤输出里提取 JSON 并校验；不通过算本次尝试失败，可按重试次数再试。通过后后续步骤可用 <code>{`{{steps.${st.id}.output}}`}</code> 引用。</small>
                      </label>
                    </div>
                  </details>
                </div>
              )
            })}
            {editor.steps.length < MAX_STEPS && (
              <button type="button" className="btn small wf-add-step" onClick={addStep}><Plus size={14} /> 加一步</button>
            )}
          </div>

          <div className="wf-dag-preview">
            <div className="wf-dag-preview-head"><Layers size={14} /> <b>执行结构预览</b><small>同一层内的步骤会在并行度允许时同时运行</small></div>
            {editorPreview?.error ? (
              <div className="agent-error">{editorPreview.error}</div>
            ) : (
              <div className="wf-dag-layers">
                {(editorPreview?.layers || []).map((layer, idx) => (
                  <div className="wf-dag-layer" key={idx}>
                    <span className="wf-dag-layer-label">第 {idx + 1} 层{layer.length > 1 ? ` · ${layer.length} 步可并行` : ""}</span>
                    <div className="wf-dag-nodes">
                      {layer.map((s) => (
                        <span className="wf-dag-node" key={s.id}>
                          {s.approval_before ? "⏸ " : ""}{s.name || s.id}
                          <small>{s.id}</small>
                          {s.when?.trim() && <em>条件</em>}
                        </span>
                      ))}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>

          <div className={`wf-savebar ${editorDirty ? "is-dirty" : ""}`}>
            <div className="wf-savebar-summary">
              <span>{editor.steps.length} 步 · 最多 {editor.max_parallel} 步并行</span>
              <small>{saving ? "正在保存…" : editorDirty ? "有未保存的修改" : editor.id ? "当前内容已同步" : "新工作流"}</small>
            </div>
            <div className="wf-savebar-btns">
              <button type="button" className="btn primary" disabled={saving} onClick={() => void save()}>{saving ? "保存中…" : "保存工作流"}</button>
              <button type="button" className="btn" disabled={saving} onClick={() => void closeEditor()}>取消</button>
            </div>
          </div>
        </section>
      )}

      {loading ? (
        <div className="spec-loading"><span className="spinner" aria-hidden="true" /> 正在打开工作流…</div>
      ) : (
        <div className="wf-grid">
          <div className="wf-list-col">
            <div className="spec-section-title"><span>我的工作流</span><small>{workflows.length} 个</small></div>
            {workflows.length === 0 ? (
              <div className="card wf-empty">
                <div className="wf-empty-head">
                  <span className="wf-empty-icon" aria-hidden="true"><GitBranch size={20} /></span>
                  <div>
                    <b>从一条流程开始</b>
                    <p className="small muted">选一个模板起步，或从空白新建。建好后点「运行」，每一步的进度、尝试次数和结果都会留在这里。</p>
                  </div>
                </div>
                <div className="wf-template-grid">
                  {TEMPLATES.map((t) => {
                    const Icon = t.icon
                    return (
                      <button type="button" className="wf-template" key={t.key} onClick={() => void applyTemplate(t)}>
                        <span className="wf-template-top">
                          <span className="wf-template-icon" aria-hidden="true"><Icon size={15} /></span>
                          <b>{t.title}</b>
                          <ArrowRight size={14} className="wf-template-arrow" />
                        </span>
                        <p>{t.tagline}</p>
                        <small>{t.meta}</small>
                      </button>
                    )
                  })}
                </div>
                <div className="wf-empty-foot">
                  <button type="button" className="btn small" onClick={() => void openEditor()}><Plus size={15} /> 空白新建</button>
                </div>
              </div>
            ) : workflows.map((w) => {
              const depLabel = (id: string) => w.steps.find((s) => s.id === id)?.name || id
              const latest = recentRuns.find((r) => r.workflow_id === w.id)
              const activeCard = editor?.id === w.id || runFor === w.id || selected?.workflow_id === w.id
              const inputSample = w.input_schema ? schemaExample(w.input_schema) : ""
              const watchCount = (w.trigger_watch_ids || []).length
              const hasTriggers = !!w.webhook_enabled || watchCount > 0 || !!w.trigger_on_task_done
              return (
                <article className={`card wf-card ${activeCard ? "is-current" : ""}`} key={w.id}>
                  <div className="wf-card-head">
                    <div>
                      <h4>{w.name}</h4>
                      {w.description && <p className="small muted">{w.description}</p>}
                    </div>
                    <span className={`badge ${w.enabled && w.schedule !== "none" ? "accent" : ""}`}>
                      {w.schedule === "none" ? SCHEDULE_TEXT.none : `${w.enabled ? "" : "已暂停 · "}${SCHEDULE_TEXT[w.schedule] || w.schedule} ${String(w.hour).padStart(2, "0")}:${String(w.minute).padStart(2, "0")}`}
                    </span>
                  </div>
                  <div className="wf-card-meta small muted">
                    <span>{w.steps.length} 步 · 最多并行 {w.max_parallel || 4} 步{w.input_schema ? " · 启动输入有 Schema" : ""}{w.schedule !== "none" && w.timezone && w.timezone !== "Asia/Shanghai" ? ` · ${w.timezone}` : ""}</span>
                    {latest && <span className={`wf-last-run ${latest.status}`}>最近 · {STATUS_TEXT[latest.status] || latest.status} · {fmtDateTime(latest.created_at)}</span>}
                  </div>
                  {hasTriggers && (
                    <div className="wf-trigger-tags">
                      {w.webhook_enabled && <span className="wf-trigger-tag hook">Webhook 入站</span>}
                      {watchCount > 0 && <span className="wf-trigger-tag">监控触发 · {watchCount} 项</span>}
                      {w.trigger_on_task_done && <span className="wf-trigger-tag">任务完成触发</span>}
                    </div>
                  )}
                  <div className="wf-card-steps">
                    {(w.steps || []).map((s) => {
                      const roots = (s.depends_on || []).length === 0
                      return (
                        <span className={`wf-chip ${roots ? "entry" : ""}`} key={s.id}>
                          {s.approval_before ? "⏸ " : ""}{s.name || s.id}
                          <small>{roots ? "入口" : `← ${(s.depends_on || []).map(depLabel).join(" / ")}`}</small>
                        </span>
                      )
                    })}
                  </div>
                  <div className="wf-card-actions">
                    <button type="button" className="btn primary small" onClick={() => { setRunFor(runFor === w.id ? null : w.id); setRunInput("") }}><Play size={14} /> 运行</button>
                    <button type="button" className="btn small" onClick={() => void openEditor(w)}>编辑</button>
                    {w.schedule !== "none" && <button type="button" className="btn small" onClick={() => void toggle(w)}>{w.enabled ? "暂停定时" : "恢复定时"}</button>}
                    <button type="button" className="btn small ghost wf-delete-btn" onClick={() => void remove(w)}><Trash2 size={14} /> 删除</button>
                  </div>
                  {runFor === w.id && (
                    <div className="wf-run-box">
                      <div className="wf-run-box-head">
                        <b>启动这次运行</b>
                        <small className="muted">可留空{w.input_schema ? "；已配置输入 Schema，需填合法 JSON" : "，对应步骤里的 {{input}}"}</small>
                      </div>
                      <textarea
                        className="input"
                        rows={w.input_schema ? 4 : 2}
                        maxLength={4000}
                        value={runInput}
                        placeholder={w.input_schema ? '例如：{"topic":"12 月第 3 周工作记录"}' : "这次要处理什么？例如：整理 12 月第 3 周的工作记录"}
                        onChange={(e) => setRunInput(e.target.value)}
                        onKeyDown={(e) => { if ((e.metaKey || e.ctrlKey) && e.key === "Enter") { e.preventDefault(); void startRun(w) } }}
                        autoFocus={typeof window === "undefined" || window.innerWidth > 720}
                      />
                      <div className="wf-run-tools">
                        {w.input_schema && (
                          <details className="wf-schema-hint">
                            <summary>查看输入 Schema</summary>
                            <pre>{w.input_schema}</pre>
                          </details>
                        )}
                        {inputSample && <button type="button" className="btn small ghost" onClick={() => setRunInput(inputSample)} title="按 Schema 生成一份可编辑的 JSON 示例">填入示例</button>}
                      </div>
                      <div className="wf-run-box-actions">
                        <button type="button" className="btn primary small" disabled={starting} onClick={() => void startRun(w)}>{starting ? "启动中…" : "开始运行"}</button>
                        <button type="button" className="btn small" onClick={() => setRunFor(null)}>取消</button>
                        <span className="wf-kbd-hint">⌘ / Ctrl + Enter 启动</span>
                      </div>
                    </div>
                  )}
                </article>
              )
            })}
          </div>

          <div className="wf-detail-col">
            <div className="spec-section-title"><span>运行详情</span><small>{selected ? fmtDateTime(selected.created_at) : "选择一次运行查看"}</small></div>
            {!selected ? (
              <div className="card wf-detail-empty">
                <span className="wf-detail-empty-icon" aria-hidden="true"><Clock3 size={20} /></span>
                <b>还没有运行记录</b>
                <p className="small muted">启动一个工作流后，这里会按步骤显示状态、尝试次数、跳过原因、结果和需要你确认的地方。</p>
              </div>
            ) : (
              <section className={`card wf-detail status-${selected.status}`} aria-label="工作流运行详情">
                <div className="wf-detail-head">
                  <span className={`agent-status ${selected.status}`}>{STATUS_TEXT[selected.status] || selected.status}</span>
                  <b>{selected.workflow_name || "工作流"}</b>
                  {runActive(selected) && <span className="small muted sr-poll">自动刷新中…</span>}
                </div>
                {!!selected.retry_of && (
                  <div className="small muted wf-retry-note">
                    重跑自 <button type="button" className="wf-link-btn" onClick={() => void loadRun(selected.retry_of!)}>运行 #{selected.retry_of}</button>
                    <span> · 已完成的步骤沿用上次结果，不重复执行</span>
                  </div>
                )}
                {selected.input && <div className="small muted wf-input-note">启动输入：{selected.input}</div>}
                {(selected.trigger_source || selected.trigger_label) && (
                  <div className="small muted wf-trigger-note">触发方式：{TRIGGER_TEXT[selected.trigger_source || "manual"] || selected.trigger_source}{selected.trigger_label ? ` · ${selected.trigger_label}` : ""}</div>
                )}
                <div className="wf-run-stats" aria-label="运行时间与用量">
                  <div><small>开始时间</small><b>{selected.started_at ? fmtFullTime(selected.started_at) : "尚未开始"}</b></div>
                  <div><small>结束时间</small><b>{selected.finished_at ? fmtFullTime(selected.finished_at) : runActive(selected) ? "进行中" : "—"}</b></div>
                  <div><small>用时</small><b>{selectedDuration || "—"}</b></div>
                  <div><small>Token 用量</small><b>{fmtTokens(selected.prompt_tokens)} 入 / {fmtTokens(selected.completion_tokens)} 出</b></div>
                  <div><small>费用</small><b>{fmtCost(selected.cost_micro)}</b></div>
                </div>
                {selectedStats && selectedStats.total > 0 && (
                  <div className="wf-progress">
                    <div className="wf-progress-track" role="progressbar" aria-label="步骤完成进度" aria-valuemin={0} aria-valuemax={100} aria-valuenow={selectedStats.pct}><i style={{ width: `${selectedStats.pct}%` }} /></div>
                    <div className="wf-progress-meta small muted">
                      <span><b>{selectedStats.done}/{selectedStats.total}</b> 步完成{selectedStats.running > 0 ? ` · ${selectedStats.running} 执行中` : ""}{selectedStats.skipped > 0 ? ` · ${selectedStats.skipped} 跳过` : ""}{selectedStats.error > 0 ? ` · ${selectedStats.error} 失败` : ""}</span>
                      {selectedReused > 0 && <span>{selectedReused} 步沿用上次</span>}
                    </div>
                  </div>
                )}
                {selected.error && <div className="agent-error">{selected.error}</div>}
                {selected.status === "waiting" && (
                  <div className="wf-approval">
                    <span>{waitingStep ? `步骤「${waitingStep.name || waitingStep.id}」等你确认后才会继续执行。` : "有一步等你确认后才会继续执行。"}</span>
                    <button type="button" className="btn primary small" disabled={acting} onClick={() => void approve(selected)}>{acting ? "确认中…" : "确认并继续"}</button>
                  </div>
                )}
                <div className="wf-detail-ops">
                  {runActive(selected) && <button type="button" className="btn small wf-stop-btn" disabled={acting} onClick={() => void cancelRun(selected)}>停止运行</button>}
                  {!runActive(selected) && ["error", "cancelled"].includes(selected.status) && (
                    <>
                      <button type="button" className="btn primary small wf-retry-btn" disabled={retrying} onClick={() => void retryRun(selected)}><RotateCcw size={14} /> {retrying ? "正在启动重跑…" : "重跑失败分支"}</button>
                      <span className="small muted wf-retry-hint">沿用已完成步骤，只重跑失败或未完成的步骤</span>
                    </>
                  )}
                </div>
                <div className="wf-timeline">
                  {(selected.steps || []).map((st) => {
                    const isWaiting = selected.status === "waiting" && st.index === waitingIndex
                    const open = openResult[st.index] ?? (isWaiting || ["done", "error", "running", "skipped", "cancelled"].includes(st.status))
                    const stepLogs = stepLogsByIndex[st.index] || []
                    const stepDurMs = st.duration_ms || (st.started_at && st.finished_at ? (st.finished_at - st.started_at) * 1000 : 0)
                    return (
                      <div className={`wf-step-result status-${st.status} ${isWaiting ? "is-waiting" : ""}`} key={st.index}>
                        <button type="button" className="wf-step-result-head" aria-expanded={open} onClick={() => setOpenResult({ ...openResult, [st.index]: !open })}>
                          <span className="wf-step-no">{st.index + 1}</span>
                          <b>{st.name}</b>
                          <code className="wf-step-id-badge">{st.id}</code>
                          {st.reused && <span className="wf-reused-badge">沿用上次</span>}
                          {!!st.attempts && st.attempts > 1 && <span className="wf-step-attempts">第 {st.attempts} 次尝试</span>}
                          <span className={`wf-step-state ${st.status}`}><StepStateIcon status={st.status} />{STEP_STATUS[st.status] || st.status}</span>
                          <span className="wf-step-toggle">{open ? "收起" : "展开"}</span>
                        </button>
                        {open && (
                          <div className="wf-step-result-body">
                            {st.reused && <div className="wf-reused-note"><CheckCircle2 size={13} /> 这一步沿用上次运行的结果，没有重新执行，也不计入本次 Token 与费用。</div>}
                            {!st.reused && (st.model || stepDurMs > 0 || !!(st.prompt_tokens || st.completion_tokens || st.cost_micro)) && (
                              <div className="wf-step-metrics">
                                {st.model && <span>模型 <b>{st.model}</b></span>}
                                {stepDurMs > 0 && <span>耗时 <b>{fmtStepDuration(stepDurMs)}</b></span>}
                                {(!!st.prompt_tokens || !!st.completion_tokens) && <span>Token <b>{fmtTokens(st.prompt_tokens)} 入 / {fmtTokens(st.completion_tokens)} 出</b></span>}
                                {!!st.cost_micro && <span>费用 <b>{fmtCost(st.cost_micro)}</b></span>}
                              </div>
                            )}
                            {isWaiting && st.status !== "running" && <div className="small muted">等待你确认后才会继续执行。</div>}
                            {st.status === "pending" && !isWaiting ? <div className="small muted">还没有执行。</div> : null}
                            {st.status === "approved" && <div className="small muted">已确认，等待开始执行。</div>}
                            {st.status === "running" && <div className="small muted">{!!st.attempts && st.attempts > 1 ? `已尝试 ${st.attempts} 次，正在等待本次结果…` : "智能体正在执行这一步，完成后结果会自动交给下游步骤…"}</div>}
                            {st.status === "skipped" && <div className="small muted">已跳过：{st.skipped_reason || "未满足执行条件"}</div>}
                            {st.status === "cancelled" && <div className="small muted">这一步已停止。</div>}
                            {st.status === "error" && <div className="agent-error">{st.error || "这一步失败了"}</div>}
                            {st.result && <div className="sr-markdown"><Markdown text={st.result} /></div>}
                            {stepLogs.length > 0 && (
                              <div className="wf-step-logs">
                                <div className="wf-step-logs-head"><b>执行日志</b><small>{stepLogs.length} 条</small></div>
                                {stepLogs.map((lg) => (
                                  <div className={`wf-log-row status-${lg.status}`} key={lg.id}>
                                    <div className="wf-log-top">
                                      <span className={`wf-log-state ${lg.status}`}><StepStateIcon status={lg.status} />{STEP_STATUS[lg.status] || lg.status}</span>
                                      <b>{lg.attempt > 0 ? `第 ${lg.attempt} 次尝试` : "未执行"}</b>
                                      {lg.started_at ? <span className="wf-log-time">开始 {fmtShortTime(lg.started_at)}</span> : null}
                                      {lg.finished_at ? <span className="wf-log-time">结束 {fmtShortTime(lg.finished_at)}</span> : null}
                                    </div>
                                    <div className="wf-log-meta">
                                      {!!lg.duration_ms && <span>耗时 {fmtStepDuration(lg.duration_ms)}</span>}
                                      {lg.model && <span>模型 {lg.model}</span>}
                                      {(!!lg.prompt_tokens || !!lg.completion_tokens) && <span>Token {fmtTokens(lg.prompt_tokens)} 入 / {fmtTokens(lg.completion_tokens)} 出</span>}
                                      {!!lg.cost_micro && <span>费用 {fmtCost(lg.cost_micro)}</span>}
                                    </div>
                                    {lg.error ? <div className="agent-error wf-log-err">{lg.error}</div> : null}
                                    {lg.reason && !lg.error ? <div className="small muted wf-log-reason">{lg.reason}</div> : null}
                                  </div>
                                ))}
                              </div>
                            )}
                          </div>
                        )}
                      </div>
                    )
                  })}
                </div>
                {logsLoading && runLogs.length === 0 && <div className="small muted wf-logs-loading">正在读取步骤执行日志…</div>}
              </section>
            )}

            <div className="wf-history-head">
              <div className="spec-section-title wf-history-title"><span>历史运行</span><small>{historyLoading ? "筛选中…" : `${runs.length} 条`}</small></div>
              <div className="wf-history-actions">
                {hasActiveFilters && <button type="button" className="btn small ghost" onClick={resetFilters}><RotateCcw size={13} /> 重置</button>}
                <button type="button" className="btn small" disabled={exporting} onClick={() => void exportCSV()}><Download size={14} /> {exporting ? "导出中…" : "导出 CSV"}</button>
              </div>
            </div>
            <div className="wf-filters" role="search" aria-label="筛选历史运行">
              <label className="wf-filter-field wf-filter-q">
                <span>关键词</span>
                <div className="wf-search-box">
                  <Search size={14} aria-hidden="true" />
                  <input className="input" value={filters.q} placeholder="搜索流程、触发说明或输入…" onChange={(e) => setFilters({ ...filters, q: e.target.value })} />
                </div>
              </label>
              <label className="wf-filter-field">
                <span>状态</span>
                <select className="input" value={filters.status} onChange={(e) => setFilters({ ...filters, status: e.target.value })}>
                  {RUN_STATUS_OPTIONS.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
                </select>
              </label>
              <label className="wf-filter-field">
                <span>触发来源</span>
                <select className="input" value={filters.trigger_source} onChange={(e) => setFilters({ ...filters, trigger_source: e.target.value })}>
                  <option value="">全部来源</option>
                  {Object.entries(TRIGGER_TEXT).map(([v, label]) => <option key={v} value={v}>{label}</option>)}
                </select>
              </label>
              <label className="wf-filter-field">
                <span>时间范围</span>
                <select className="input" value={filters.range} onChange={(e) => setFilters({ ...filters, range: e.target.value })}>
                  {RUN_TIME_RANGES.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
                </select>
              </label>
            </div>
            <div className="wf-run-list">
              {runs.length === 0 && <div className="spec-empty">{hasActiveFilters ? "没有符合当前筛选条件的运行记录。" : "还没有运行记录。"}</div>}
              {runs.map((r) => {
                const stats = runStats(r)
                return (
                  <button type="button" key={r.id} className={`wf-run-item ${selected?.id === r.id ? "on" : ""}`} title={`${r.workflow_name || "工作流"} · ${fmtDateTime(r.created_at)}`} onClick={() => void loadRun(r.id)}>
                    <span className={`agent-status ${r.status}`}>{STATUS_TEXT[r.status] || r.status}</span>
                    <span className="wf-run-name">{r.workflow_name || "工作流"}</span>
                    <span className="wf-run-meta small muted">
                      {stats.total > 0 && <span>完成 {stats.done}/{stats.total}</span>}
                      {r.trigger_source && r.trigger_source !== "manual" && <span className="wf-run-source">{TRIGGER_TEXT[r.trigger_source] || r.trigger_source}</span>}
                      {!!r.retry_of && <span className="wf-run-source">重跑自 #{r.retry_of}</span>}
                      <span>{fmtDateTime(r.created_at)}</span>
                    </span>
                  </button>
                )
              })}
            </div>
          </div>
        </div>
      )}
    </div>
  )
}