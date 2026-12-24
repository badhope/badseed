import { useEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent } from "react"
import {
  AlertTriangle, ArrowLeft, ArrowRight, BarChart3, Camera, Check, ChevronDown, ChevronLeft, ChevronRight, ChevronUp, ClipboardCheck, ClipboardList,
  Copy, Download, Eye, FileSpreadsheet, FileText, FileSearch, GraduationCap, History, Image as ImageIcon, Info, Layers, Loader2, Plus,
  Lightbulb, Printer, RefreshCw, RotateCw, Save, SlidersHorizontal, Sparkles, Trash2, Undo2, UploadCloud, Users, X, ZoomIn, ZoomOut, Library,
} from "lucide-react"
import { api, apiBlob } from "../api"
import { uiConfirm } from "../components/DialogHost"
import { buildPdfFromJpegs, renderAnnotatedPage, type ExportAnnotation, type ExportScoreItem } from "./examAnnotExport"
import { copyText, downloadBlob } from "../utils"
import { useFocusTrap } from "../hooks/useFocusTrap"

type Question = {
  id: string
  no: string
  title: string
  type: string
  knowledge?: string
  max_score: number
  answer: string
  rubric: string
}

type GradeBand = { label: string; min_rate: number }
type RosterStudent = { student_no: string; name: string }
type PageRef = { file_id: string; name: string }

type Batch = {
  id: string
  title: string
  subject: string
  grade: string
  class_name: string
  preset: string
  model?: string
  instructions?: string
  subject_template?: string
  questions: Question[]
  total_score: number
  status: string
  paper_count: number
  done_count: number
  error_count: number
  roster?: RosterStudent[]
  anonymous: boolean
  pass_line: number
  excellent_line: number
  grade_bands?: GradeBand[]
  retention_days: number
  review_deadline?: number
  watermark: boolean
  created_at: number
  updated_at: number
}

type PointHit = { point: string; hit: boolean; score: number; note?: string }

type Item = {
  question_id: string
  no: string
  score: number
  max_score: number
  reason: string
  evidence: string
  student_answer?: string
  objective?: boolean
  point_hits?: PointHit[]
  confidence: number
  flag?: string
  page_index?: number
  bbox?: number[]
  bbox_status?: string
}

type Annotation = {
  id: string
  page_index: number
  type: "check" | "cross" | "text" | "ink" | string
  x?: number
  y?: number
  text?: string
  color?: string
  points?: number[]
}

type ExamShare = { id: string; path: string; expires_at: number; created_at: number }

type Result = {
  items: Item[]
  total_score: number
  raw_score?: number
  adjust_score?: number
  adjust_reason?: string
  special_status?: string
  confidence: number
  feedback: string
  grade?: string
  student_name?: string
  student_no?: string
  strengths?: string[]
  improvements?: string[]
  flags?: string[]
  reviewed: boolean
  teacher_note?: string
  model?: string
  vision?: boolean
  double_checked?: boolean
  engine_version?: string
  annotations?: Annotation[]
}

type PageQuality = { page?: number; score: number; level: string; warnings?: string[]; width?: number; height?: number; blur?: number; skew?: number; brightness?: number; contrast?: number; corrected?: boolean; cropped?: boolean }
type PaperQuality = { score: number; level: string; warnings?: string[]; pages?: PageQuality[] }

type Paper = {
  id: string
  batch_id: string
  student_name: string
  student_no: string
  file_id: string
  file_name: string
  file_hash?: string
  pages?: PageRef[]
  status: "pending" | "ocr" | "grading" | "done" | "error" | string
  ocr_text: string
  quality?: PaperQuality
  result?: Result
  total_score: number
  confidence: number
  error?: string
  created_at: number
  updated_at: number
}

type FormState = {
  title: string
  subject: string
  grade: string
  class_name: string
  preset: string
  instructions: string
  subject_template: string
  model: string
  anonymous: boolean
  pass_line: number
  excellent_line: number
  grade_bands: GradeBand[]
  retention_days: number
  review_deadline: number
  watermark: boolean
  questions: Question[]
}

type NewDraft = { title: string; subject: string; grade: string; class_name: string; preset: string; instructions: string; subject_template: string }

type PresetDef = { id: string; name: string; desc: string }
type TemplateDef = { id: string; name: string; subject: string; desc: string; instructions: string }
type ModelOption = { id: string; name: string; vision: boolean; mine?: boolean; available?: boolean; unavailable_reason?: string }
type Job = { id: string; kind: string; model?: string; status: string; total: number; done: number; error_count: number; cancel_requested?: boolean; message?: string; created_at: number; updated_at: number }
type RosterEntry = { student_no: string; name: string; status: string; paper_ids: string[] }
type RosterCheck = { roster_count: number; paper_count: number; matched: number; missing: number; duplicate: number; unassigned: number; entries: RosterEntry[]; extras: { paper_id: string; student_no: string; name: string }[]; duplicates: string[] }
type Estimate = { pending: number; failed: number; done: number; target: number; model: string; model_name?: string; vision: boolean; warning?: string; tokens_per_paper: number; estimated_cost_micro: number; estimated_minutes: number; concurrency: number }
type Audit = { id: string; action: string; detail: string; undone: boolean; created_at: number }
type QuestionStat = { question_id: string; no: string; title: string; type: string; knowledge: string; max_score: number; avg: number; rate: number; full_rate: number; zero_rate: number; difficulty: number; discrimination: number }
type KnowledgeStat = { name: string; question_count: number; max_score: number; avg: number; rate: number }
type TypicalError = { question_id: string; no: string; reason: string; evidence: string; student_name: string }
type ArchivePoint = { batch_id: string; title: string; created_at: number; rate: number }
type ArchiveKnowledge = { name: string; score: number; max_score: number; rate: number; first_rate: number; last_rate: number; delta: number; exams: number; history: ArchivePoint[] }
type ArchiveRecord = { batch_id: string; paper_id: string; title: string; subject: string; grade?: string; class_name?: string; created_at: number; total_score: number; max_score: number; rate: number; grade_label?: string; rank: number; countable: number; knowledge?: KnowledgeStat[]; weak_questions?: TypicalError[] }
type StudentArchive = { student_no: string; name: string; records: ArchiveRecord[]; knowledge: ArchiveKnowledge[]; avg_rate: number; trend?: string }
type QuestionBank = { id: string; name: string; subject?: string; grade?: string; preset?: string; instructions?: string; subject_template?: string; questions: Question[]; total_score: number; pass_line?: number; excellent_line?: number; grade_bands?: GradeBand[]; created_at: number; updated_at?: number }

type Report = {
  total_papers: number; countable: number; excluded: number; avg: number; max: number; min: number; median: number; std_dev: number;
  pass_rate: number; excellent_rate: number; pass_line: number; excellent_line: number; total_score: number;
  grade_dist: { label: string; min_rate: number; count: number }[];
  questions: QuestionStat[]; knowledge: KnowledgeStat[]; typical_errors: TypicalError[]; roster: RosterCheck
}

const DEFAULT_PRESETS: PresetDef[] = [
  { id: "standard", name: "标准考试评分", desc: "默认规则：按采分点和步骤给分，0.5 分粒度，严格但不过度扣格式分。" },
  { id: "strict", name: "升学/大考标准", desc: "参照中考、高考阅卷：采分点严格、不重复扣分、字迹不清保守给分并降低置信度。" },
  { id: "homework", name: "日常作业批改", desc: "重思路与订正：过程分宽松，评语以鼓励和指出错因为主，适合每天批作业。" },
  { id: "right_wrong", name: "只判对错", desc: "快速判卷：每题只记全对、半对或错误，不细扣步骤。" },
  { id: "level", name: "等级评价", desc: "逐题仍给分，总评按得分率换算 A/B/C/D 等级，评语面向学生成长。" },
]

const DEFAULT_TEMPLATES: TemplateDef[] = [
  { id: "general", name: "通用模板", subject: "", desc: "适合大多数笔试科目与常规题型。", instructions: "" },
  { id: "math_steps", name: "数学步骤分", subject: "数学", desc: "按列式、推导、结果、答句给分步骤分，同一错误不重复扣。", instructions: "" },
  { id: "chinese_essay", name: "语文作文", subject: "语文", desc: "内容、结构、语言、书写分维度评价。", instructions: "" },
  { id: "english_essay", name: "英语作文", subject: "英语", desc: "内容要点、语法词汇、连贯衔接、分项给分。", instructions: "" },
]
const DEFAULT_BANDS: GradeBand[] = [{ label: "A", min_rate: 90 }, { label: "B", min_rate: 80 }, { label: "C", min_rate: 60 }, { label: "D", min_rate: 0 }]

function qualityShortLabel(warnings: string[]): string {
  const t = warnings.join("；")
  if (/模糊|清晰度/.test(t)) return "清晰度一般"
  if (/反光|过曝|偏白/.test(t)) return "可能反光"
  if (/偏暗/.test(t)) return "光线偏暗"
  if (/分辨率/.test(t)) return "分辨率偏低"
  if (/倾斜|纠偏/.test(t)) return "已自动纠偏"
  if (/对比度/.test(t)) return "对比度偏低"
  return "建议查看"
}

const QTYPES: [string, string][] = [
  ["choice", "选择题"],
  ["judgment", "判断题"],
  ["fill", "填空题"],
  ["calculation", "计算题"],
  ["experiment", "实验题"],
  ["essay", "解答/论述题"],
  ["other", "其他"],
]

const SAMPLE_QUESTIONS: Question[] = [
  {
    id: "q1", no: "1", title: "选择题（5 小题）", type: "choice", max_score: 20,
    answer: "1.A  2.C  3.B  4.D  5.A",
    rubric: "每小题 4 分，答错不倒扣；只写选项不写过程不扣分。",
  },
  {
    id: "q2", no: "2", title: "填空题（4 小题）", type: "fill", max_score: 16,
    answer: "(1) 12  (2) 3/5  (3) 0.25  (4) x ≥ 2",
    rubric: "每空 4 分；数值或等价表达均可，区间端点漏等号扣 1 分。",
  },
  {
    id: "q3", no: "3", title: "计算题（2 小题）", type: "calculation", max_score: 20,
    answer: "第(1)题结果 7/2；第(2)题结果 x = 3，y = -1",
    rubric: "每小题 10 分：列式正确 4 分，过程完整 4 分，结果正确 2 分；关键步骤错误后续不重复扣分。",
  },
  {
    id: "q4", no: "4", title: "实验与简答", type: "experiment", max_score: 14,
    answer: "控制变量法；结论：在其他条件相同时，温度升高，反应速率加快。",
    rubric: "方法 4 分，现象描述 4 分，结论 6 分；意思对即可。",
  },
  {
    id: "q5", no: "5", title: "应用题", type: "essay", max_score: 20,
    answer: "设未知数并列方程，解得：甲 45 件，乙 30 件。",
    rubric: "设未知数 3 分，列方程 5 分，求解过程 7 分，作答与单位 5 分。",
  },
  {
    id: "q6", no: "6", title: "开放题", type: "essay", max_score: 10,
    answer: "观点明确，能结合材料给出两条言之成理的依据。",
    rubric: "观点 3 分，依据每条 2 分，表达 3 分；言之成理即可酌情给分。",
  },
]

function newQuestion(no: number): Question {
  return {
    id: "q_" + Math.random().toString(36).slice(2, 8),
    knowledge: "",
    no: String(no), title: "", type: "essay", max_score: 10, answer: "", rubric: "",
  }
}

function formFromBatch(b: Batch): FormState {
  return {
    title: b.title || "",
    subject: b.subject || "",
    grade: b.grade || "",
    class_name: b.class_name || "",
    preset: b.preset || "standard",
    instructions: b.instructions || "",
    subject_template: b.subject_template || "general",
    model: b.model || "",
    anonymous: !!b.anonymous,
    pass_line: b.pass_line || 60,
    excellent_line: b.excellent_line || 85,
    grade_bands: (b.grade_bands && b.grade_bands.length ? b.grade_bands : DEFAULT_BANDS).map((x) => ({ ...x })),
    retention_days: b.retention_days || 30,
    review_deadline: b.review_deadline || 0,
    watermark: b.watermark !== false,
    questions: (b.questions || []).map((q) => ({ ...q })),
  }
}

function toDateTimeLocal(ts: number): string {
  if (!ts) return ""
  const d = new Date(ts * 1000)
  const p = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`
}

function num(v: unknown): number {
  const n = typeof v === "number" ? v : parseFloat(String(v ?? ""))
  return Number.isFinite(n) ? n : 0
}

function truncateText(v: string, max: number): string {
  const t = (v || "").replace(/\s+/g, " ").trim()
  return t.length > max ? t.slice(0, max) + "…" : t
}

function fmtNum(v: number, digits = 1): string {
  if (!Number.isFinite(v)) return "0"
  if (Math.abs(v - Math.round(v)) < 0.0001) return String(Math.round(v))
  return v.toFixed(digits).replace(/\.?0+$/, "")
}

function totalOf(qs: Question[]): number {
  return Math.round(qs.reduce((s, q) => s + num(q.max_score), 0) * 100) / 100
}

function isImageFile(name: string): boolean {
  return /\.(png|jpe?g|webp|gif)$/i.test(name || "")
}

function statusMeta(p: Paper) {
  switch (p.status) {
    case "done":
      if (p.result?.reviewed) return { label: "已复核", cls: "ok" }
      if ((p.result?.flags?.length || 0) > 0 || p.confidence < 0.6) return { label: "建议复核", cls: "warn" }
      return { label: "已批改", cls: "ok" }
    case "ocr": return { label: "识别中", cls: "accent" }
    case "grading": return { label: "批改中", cls: "accent" }
    case "error": return { label: "批改失败", cls: "danger" }
    default: return { label: "待批改", cls: "" }
  }
}

function statusText(p: Paper): string {
  switch (p.status) {
    case "pending": return "等待开始批改"
    case "ocr": return "正在识别答题卡文字…"
    case "grading": return "AI 正在逐题批改…"
    case "done": return p.result?.reviewed ? "老师已复核" : "批改完成，可点开复核"
    case "error": return p.error || "批改失败"
    default: return p.status
  }
}

function parentText(batch: Batch, p: Paper): string {
  if (!p.result) return ""
  const r = p.result
  const status = r.special_status === "absent" ? "（缺考）" : r.special_status === "deferred" ? "（缓考）" : r.special_status === "invalid" ? "（成绩无效）" : ""
  const lines: string[] = []
  lines.push(`【${batch.title || "本次测验"}】${p.student_name}同学成绩反馈`)
  lines.push(`总分：${fmtNum(r.total_score)} / ${fmtNum(batch.total_score)}${status}${r.grade ? `，等级：${r.grade}` : ""}`)
  if (r.strengths?.length) lines.push("做得好的地方：" + r.strengths.join("；"))
  if (r.improvements?.length) lines.push("下一步建议：" + r.improvements.join("；"))
  if (r.feedback?.trim()) lines.push("老师评语：" + r.feedback.trim())
  if (r.items?.length) lines.push("逐题情况：" + r.items.map((it) => `${it.no}题 ${fmtNum(it.score)}/${fmtNum(it.max_score)}分`).join("，"))
  if (r.teacher_note?.trim()) lines.push("老师备注：" + r.teacher_note.trim())
  return lines.join("\n")
}

function paperPages(p: Paper): PageRef[] {
  if (p.pages && p.pages.length) return p.pages
  return p.file_id ? [{ file_id: p.file_id, name: p.file_name }] : []
}

type BoxEdit = { page_index: number; bbox: number[]; bbox_status: string }

function cleanBBox(b?: number[] | null): number[] | null {
  if (!Array.isArray(b) || b.length !== 4) return null
  const v = b.map((n) => Number(n))
  if (v.some((n) => !Number.isFinite(n))) return null
  const x1 = Math.max(0, Math.min(1000, Math.min(v[0], v[2])))
  const y1 = Math.max(0, Math.min(1000, Math.min(v[1], v[3])))
  const x2 = Math.max(0, Math.min(1000, Math.max(v[0], v[2])))
  const y2 = Math.max(0, Math.min(1000, Math.max(v[1], v[3])))
  if (x2 - x1 < 5 || y2 - y1 < 5) return null
  return [x1, y1, x2, y2].map((n) => Math.round(n))
}

function clampNum(v: number, lo: number, hi: number): number {
  return Math.max(lo, Math.min(hi, v))
}

const ANNOT_COLORS: Array<{ id: string; label: string }> = [
  { id: "red", label: "红" }, { id: "amber", label: "橙" }, { id: "blue", label: "蓝" }, { id: "green", label: "绿" },
]

function cloneAnnotations(list?: Annotation[] | null): Annotation[] {
  return (list || []).map((a) => ({ ...a, points: Array.isArray(a.points) ? [...a.points] : undefined }))
}

function makeAnnoId(): string {
  return "an-" + Math.random().toString(36).slice(2, 9) + Date.now().toString(36).slice(-4)
}

function splitAnnoLines(text: string, maxChars = 14): string[] {
  const out: string[] = []
  for (const para of String(text || "").split(/\n/)) {
    const chars = Array.from(para)
    for (let i = 0; i < chars.length; i += maxChars) out.push(chars.slice(i, i + maxChars).join(""))
  }
  return out.length ? out.slice(0, 6) : [""]
}

function examScoreTone(score: number, max: number): "full" | "partial" | "zero" {
  if (max <= 0) return "zero"
  const rate = score / max
  if (rate >= 0.999) return "full"
  if (rate <= 0.001) return "zero"
  return "partial"
}

// 浏览器端上传前优化：等比缩小、EXIF 方向校正、自动色阶，并用拉普拉斯方差估计清晰度。
async function prepareImageFile(file: File, enhance: boolean): Promise<{ file: File; warning?: string }> {
  if (!file.type.startsWith("image/") || file.type === "image/gif") return { file }
  try {
    const bitmap = await createImageBitmap(file, { imageOrientation: "from-image" } as ImageBitmapOptions).catch(() => createImageBitmap(file))
    const maxSide = 2000
    const scale = Math.min(1, maxSide / Math.max(bitmap.width, bitmap.height))
    const w = Math.max(1, Math.round(bitmap.width * scale))
    const h = Math.max(1, Math.round(bitmap.height * scale))
    const canvas = document.createElement("canvas")
    canvas.width = w; canvas.height = h
    const ctx = canvas.getContext("2d", { willReadFrequently: true })
    if (!ctx) return { file }
    ctx.drawImage(bitmap, 0, 0, w, h)
    bitmap.close?.()
    if (enhance) {
      const img = ctx.getImageData(0, 0, w, h)
      const d = img.data
      // 以灰度亮度直方图 2% / 98% 分位自动拉伸色阶，改善阴影和灰暗照片。
      const hist = new Uint32Array(256)
      let count = 0
      for (let i = 0; i < d.length; i += 16) {
        const y = Math.round(0.299 * d[i] + 0.587 * d[i + 1] + 0.114 * d[i + 2])
        hist[y]++; count++
      }
      const pick = (q: number) => {
        let acc = 0; const target = count * q
        for (let v = 0; v < 256; v++) { acc += hist[v]; if (acc >= target) return v }
        return q < 0.5 ? 0 : 255
      }
      const lo = pick(0.02), hi = pick(0.98)
      if (hi - lo > 24 && (lo > 12 || hi < 242)) {
        const gain = 255 / (hi - lo)
        for (let i = 0; i < d.length; i += 4) {
          d[i] = Math.max(0, Math.min(255, (d[i] - lo) * gain))
          d[i + 1] = Math.max(0, Math.min(255, (d[i + 1] - lo) * gain))
          d[i + 2] = Math.max(0, Math.min(255, (d[i + 2] - lo) * gain))
        }
        ctx.putImageData(img, 0, 0)
      }
    }
    // 清晰度估计：64px 小图拉普拉斯响应方差。
    const small = document.createElement("canvas"); small.width = 96; small.height = Math.max(1, Math.round(96 * h / w))
    const sctx = small.getContext("2d", { willReadFrequently: true })
    let warning: string | undefined
    if (sctx) {
      sctx.drawImage(canvas, 0, 0, small.width, small.height)
      const sd = sctx.getImageData(0, 0, small.width, small.height).data
      const gray = new Float32Array(small.width * small.height)
      for (let i = 0; i < gray.length; i++) gray[i] = 0.299 * sd[i * 4] + 0.587 * sd[i * 4 + 1] + 0.114 * sd[i * 4 + 2]
      let sum = 0, sum2 = 0, n = 0
      for (let y = 1; y < small.height - 1; y++) for (let x = 1; x < small.width - 1; x++) {
        const i = y * small.width + x
        const lap = 4 * gray[i] - gray[i - 1] - gray[i + 1] - gray[i - small.width] - gray[i + small.width]
        sum += lap; sum2 += lap * lap; n++
      }
      const variance = n > 0 ? (sum2 / n - (sum / n) ** 2) : 0
      if (variance < 55) warning = "这张照片可能偏模糊或光线不足，建议重拍更清晰的一张"
    }
    const blob: Blob = await new Promise((resolve) => canvas.toBlob((b) => resolve(b || file), "image/jpeg", 0.9))
    const base = file.name.replace(/\.[^.]+$/, "") || "答题卡"
    return { file: new File([blob], base + ".jpg", { type: "image/jpeg", lastModified: Date.now() }), warning }
  } catch {
    return { file }
  }
}

function computeStats(papers: Paper[], batch: Batch | null) {
  const done = papers.filter((p) => p.status === "done" && p.result)
  const max = batch?.total_score || 0
  const scores = done.map((p) => p.total_score)
  const sum = scores.reduce((a, b) => a + b, 0)
  const avg = done.length ? sum / done.length : 0
  const rates = scores.map((s) => (max > 0 ? (s / max) * 100 : 0))
  const pass = rates.filter((r) => r >= 60).length
  const excellent = rates.filter((r) => r >= 85).length
  const buckets = [0, 0, 0, 0, 0]
  for (const r of rates) {
    if (r < 60) buckets[0]++
    else if (r < 70) buckets[1]++
    else if (r < 80) buckets[2]++
    else if (r < 90) buckets[3]++
    else buckets[4]++
  }
  const qstats = (batch?.questions || []).map((q) => {
    let total = 0, low = 0, count = 0
    for (const p of done) {
      const it = p.result?.items.find((x) => x.question_id === q.id)
      if (!it) continue
      count++
      total += it.score
      if (it.confidence < 0.6 || it.flag) low++
    }
    const avgScore = count ? total / count : 0
    return { ...q, avgScore, rate: q.max_score > 0 ? (avgScore / q.max_score) * 100 : 0, low, count }
  })
  return {
    done, max, avg, highest: scores.length ? Math.max(...scores) : 0, lowest: scores.length ? Math.min(...scores) : 0,
    passRate: done.length ? (pass / done.length) * 100 : 0, excellentRate: done.length ? (excellent / done.length) * 100 : 0,
    buckets, qstats,
  }
}

export function ExamGrader({ onBack, onOpenSettings }: { onBack?: () => void; onOpenSettings?: () => void }) {
  const [batches, setBatches] = useState<Batch[]>([])
  const [selectedId, setSelectedId] = useState("")
  const [batch, setBatch] = useState<Batch | null>(null)
  const [papers, setPapers] = useState<Paper[]>([])
  const [loading, setLoading] = useState(true)
  const [err, setErr] = useState("")
  const [notice, setNotice] = useState("")

  const [presets, setPresets] = useState<PresetDef[]>(DEFAULT_PRESETS)
  const [templates, setTemplates] = useState<TemplateDef[]>(DEFAULT_TEMPLATES)
  const [modelOptions, setModelOptions] = useState<ModelOption[]>([])
  const [form, setForm] = useState<FormState>({ title: "", subject: "", grade: "", class_name: "", preset: "standard", instructions: "", subject_template: "general", model: "", anonymous: false, pass_line: 60, excellent_line: 85, grade_bands: DEFAULT_BANDS.map((x) => ({ ...x })), retention_days: 30, review_deadline: 0, watermark: true, questions: [] })
  const [rosterCheck, setRosterCheck] = useState<RosterCheck | null>(null)
  const [job, setJob] = useState<Job | null>(null)
  const [report, setReport] = useState<Report | null>(null)
  const [estimate, setEstimate] = useState<Estimate | null>(null)
  const [uploadOpts, setUploadOpts] = useState({ onePaper: false, splitPdf: true, enhance: true })
  const [blurWarnings, setBlurWarnings] = useState<string[]>([])
  const [rosterOpen, setRosterOpen] = useState(false)
  const [rosterText, setRosterText] = useState("")
  const [rosterBusy, setRosterBusy] = useState(false)
  const [groupBusy, setGroupBusy] = useState(false)
  const [groupNote, setGroupNote] = useState("")
  const [batchScoreOpen, setBatchScoreOpen] = useState(false)
  const [batchScoreQ, setBatchScoreQ] = useState("")
  const [batchScoreMode, setBatchScoreMode] = useState("full")
  const [batchScoreVal, setBatchScoreVal] = useState("1")
  const [batchScoreOnlyReview, setBatchScoreOnlyReview] = useState(false)
  const [batchScoreBusy, setBatchScoreBusy] = useState(false)
  const [openQ, setOpenQ] = useState<Record<string, boolean>>({})
  const [dirty, setDirty] = useState(false)
  const [setupOpen, setSetupOpen] = useState(true)
  const [savingSetup, setSavingSetup] = useState(false)

  const [newOpen, setNewOpen] = useState(false)
  const [newDraft, setNewDraft] = useState<NewDraft>({ title: "", subject: "", grade: "", class_name: "", preset: "standard", instructions: "", subject_template: "general" })
  const [intentMissing, setIntentMissing] = useState<string[]>([])
  const [intentTemplate, setIntentTemplate] = useState("general")
  const [newErr, setNewErr] = useState("")
  const [creating, setCreating] = useState(false)
  const [intentText, setIntentText] = useState("")
  const [intentBusy, setIntentBusy] = useState(false)
  const [intentInfo, setIntentInfo] = useState("")
  const [extracting, setExtracting] = useState(false)
  const [extractNote, setExtractNote] = useState("")
  const [paperFilter, setPaperFilter] = useState<"all" | "review">("all")
  const keyFileRef = useRef<HTMLInputElement>(null)
  const cameraRef = useRef<HTMLInputElement>(null)
  const rosterFileRef = useRef<HTMLInputElement>(null)

  const [uploading, setUploading] = useState<{ done: number; total: number; name: string } | null>(null)
  const [dragOver, setDragOver] = useState(false)
  const fileRef = useRef<HTMLInputElement>(null)

  const [startingGrade, setStartingGrade] = useState(false)
  const [detailId, setDetailId] = useState("")
  const [editScores, setEditScores] = useState<Record<string, string>>({})
  const [editFeedback, setEditFeedback] = useState("")
  const [teacherNote, setTeacherNote] = useState("")
  const [ocrDraft, setOcrDraft] = useState("")
  const [savingReview, setSavingReview] = useState(false)
  const [adjustScore, setAdjustScore] = useState("0")
  const [adjustReason, setAdjustReason] = useState("")
  const [specialStatus, setSpecialStatus] = useState("")
  const [viewZoom, setViewZoom] = useState(1)
  const [viewRotate, setViewRotate] = useState(0)
  const [viewPage, setViewPage] = useState(0)
  const [bboxEdits, setBboxEdits] = useState<Record<string, BoxEdit>>({})
  const [bboxDirty, setBboxDirty] = useState(false)
  const [selectedItemId, setSelectedItemId] = useState("")
  const [drawingItemId, setDrawingItemId] = useState("")
  const [drawPurpose, setDrawPurpose] = useState<"box" | "crop">("box")
  const [drawPreview, setDrawPreview] = useState<number[] | null>(null)
  const [cropTitle, setCropTitle] = useState("")
  const [cropAnswer, setCropAnswer] = useState("")
  const [cropRubric, setCropRubric] = useState("")
  const [cropMax, setCropMax] = useState("")
  const [cropBusyId, setCropBusyId] = useState("")
  const [cropSaving, setCropSaving] = useState(false)
  const [cropLast, setCropLast] = useState("")
  const [cropStdOpen, setCropStdOpen] = useState(false)
  const sheetRef = useRef<HTMLDivElement>(null)
  const itemRefs = useRef<Record<string, HTMLDivElement | null>>({})
  const dragRef = useRef<{ qid: string; mode: string; startX: number; startY: number; orig: number[]; rect: DOMRect } | null>(null)
  const drawRef = useRef<{ qid: string; purpose: "box" | "crop"; startX: number; startY: number; rect: DOMRect } | null>(null)
  const drawPreviewRef = useRef<number[] | null>(null)
  const [audits, setAudits] = useState<Audit[]>([])
  const [canUndo, setCanUndo] = useState(false)
  const [showHistory, setShowHistory] = useState(false)
  const [archiveOpen, setArchiveOpen] = useState(false)
  const [archive, setArchive] = useState<StudentArchive | null>(null)
  const [archiveLoading, setArchiveLoading] = useState(false)
  const [archiveErr, setArchiveErr] = useState("")
  const [banks, setBanks] = useState<QuestionBank[]>([])
  const [bankId, setBankId] = useState("")
  const [bankSaveOpen, setBankSaveOpen] = useState(false)
  const [bankName, setBankName] = useState("")
  const [bankSaving, setBankSaving] = useState(false)
  const [bankErr, setBankErr] = useState("")
  const [annotations, setAnnotations] = useState<Annotation[]>([])
  const [annotationsDirty, setAnnotationsDirty] = useState(false)
  const [annotTool, setAnnotTool] = useState<"select" | "check" | "cross" | "text" | "ink">("select")
  const [annotColor, setAnnotColor] = useState("red")
  const [selectedAnnoId, setSelectedAnnoId] = useState("")
  const [editingAnnoId, setEditingAnnoId] = useState("")
  const [exporting, setExporting] = useState<{ done: number; total: number; label: string } | null>(null)
  const [saveOpen, setSaveOpen] = useState(false)
  const [saveBusy, setSaveBusy] = useState("")
  const [shareOpen, setShareOpen] = useState(false)
  const [shareInfo, setShareInfo] = useState<ExamShare | null>(null)
  const [shareBusy, setShareBusy] = useState(false)
  const [shareTtl, setShareTtl] = useState(168)
  const [deleteBatchOpen, setDeleteBatchOpen] = useState(false)
  const [deleteBatchFiles, setDeleteBatchFiles] = useState(false)
  const [deletePaperTarget, setDeletePaperTarget] = useState<Paper | null>(null)
  const [deletePaperFiles, setDeletePaperFiles] = useState(false)
  const annoDragRef = useRef<{ id: string; startX: number; startY: number; origX: number; origY: number; rect: DOMRect } | null>(null)
  const inkRef = useRef<{ id: string; rect: DOMRect; lastX: number; lastY: number; points: number[] } | null>(null)
  const annoInputRef = useRef<HTMLInputElement | null>(null)
  const detailRef = useRef<HTMLDivElement>(null)
  const newModalRef = useRef<HTMLDivElement>(null)
  const saveModalRef = useRef<HTMLDivElement>(null)
  const shareModalRef = useRef<HTMLDivElement>(null)
  const deleteBatchModalRef = useRef<HTMLDivElement>(null)
  const deletePaperModalRef = useRef<HTMLDivElement>(null)
  const archiveModalRef = useRef<HTMLDivElement>(null)
  const bankModalRef = useRef<HTMLDivElement>(null)
  const batchScoreModalRef = useRef<HTMLDivElement>(null)

  const seqRef = useRef(0)
  const noticeTimer = useRef<number | null>(null)

  function flash(msg: string) {
    setNotice(msg)
    if (noticeTimer.current) window.clearTimeout(noticeTimer.current)
    noticeTimer.current = window.setTimeout(() => setNotice(""), 3600)
  }

  async function loadBatches() {
    const d = await api<{ batches: Batch[] }>("/api/specialties/exam-grader/batches")
    const list = d.batches || []
    setBatches(list)
    return list
  }

  async function selectBatch(id: string, force = false) {
    if (dirty && !force) {
      const ok = await uiConfirm({ title: "放弃未保存的修改？", description: "当前试卷设置还有改动没保存，切换任务后会丢失这些修改。", confirmText: "放弃并切换" })
      if (!ok) return
    }
    const seq = ++seqRef.current
    setSelectedId(id)
    setDetailId("")
    setErr("")
    if (!id) {
      setBatch(null); setPapers([])
      return
    }
    try {
      const d = await api<{ batch: Batch; papers: Paper[]; roster_check?: RosterCheck; job?: Job | null; jobs?: Job[] }>(`/api/specialties/exam-grader/batches/${id}`)
      if (seq !== seqRef.current) return
      setBatch(d.batch)
      setPapers(d.papers || [])
      setRosterCheck(d.roster_check || null)
      setJob(d.job || null)
      setReport(null); setEstimate(null); setAudits([]); setBlurWarnings([]); setGroupNote("")
      setForm(formFromBatch(d.batch))
      setOpenQ({})
      setDirty(false)
      setSetupOpen((d.papers || []).length === 0)
    } catch (e: any) {
      if (seq === seqRef.current) setErr(e?.message || "加载批改任务失败")
    }
  }

  async function refreshCurrent(silent = true) {
    if (!selectedId) return
    const seq = seqRef.current
    try {
      const d = await api<{ batch: Batch; papers: Paper[]; roster_check?: RosterCheck; job?: Job | null; jobs?: Job[] }>(`/api/specialties/exam-grader/batches/${selectedId}`)
      if (seq !== seqRef.current) return
      setBatch(d.batch)
      setPapers(d.papers || [])
      setRosterCheck(d.roster_check || null)
      setJob(d.job || null)
    } catch (e: any) {
      if (!silent) setErr(e?.message || "刷新失败")
    }
  }

  useEffect(() => {
    let alive = true
    ;(async () => {
      try {
        try {
          const meta = await api<{ presets: PresetDef[]; templates?: TemplateDef[] }>("/api/specialties/exam-grader/meta")
          if (alive && meta.presets?.length) setPresets(meta.presets)
          if (alive && meta.templates?.length) setTemplates(meta.templates)
        } catch { /* 使用内置兜底规则 */ }
        try {
          const ml = await api<{ models: ModelOption[] }>("/api/models")
          if (alive) setModelOptions(ml.models || [])
        } catch { /* 模型列表读取失败时仍可用自动选择 */ }
        try {
          const bk = await api<{ templates: QuestionBank[] }>("/api/specialties/exam-grader/question-banks")
          if (alive) setBanks(bk.templates || [])
        } catch { /* 题库模板为空不影响主流程 */ }
        const list = await loadBatches()
        if (!alive) return
        if (list.length > 0) await selectBatch(list[0].id)
      } catch (e: any) {
        if (alive) setErr(e?.message || "加载批改任务失败")
      } finally {
        if (alive) setLoading(false)
      }
    })()
    return () => { alive = false; if (noticeTimer.current) window.clearTimeout(noticeTimer.current) }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const jobRunning = !!job && (job.status === "queued" || job.status === "running")
  const hasRunning = jobRunning || (batch?.status === "grading") || papers.some((p) => p.status === "ocr" || p.status === "grading")
  useEffect(() => {
    if (!selectedId || !hasRunning) return
    const t = window.setInterval(() => { if (document.visibilityState !== "hidden") void refreshCurrent(true) }, 1800)
    return () => window.clearInterval(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedId, hasRunning])

  const detailPaper = useMemo(() => papers.find((p) => p.id === detailId) || null, [papers, detailId])
  // 自定义弹层 / 抽屉统一焦点圈闭：打开后焦点进入，Tab 不跑到背后页面，关闭后回到触发按钮。
  useFocusTrap(newOpen, newModalRef, { initialSelector: "textarea" })
  useFocusTrap(!!(detailPaper && batch), detailRef)
  useFocusTrap(saveOpen, saveModalRef, { initialSelector: ".exam-download-option:not([disabled])" })
  useFocusTrap(shareOpen, shareModalRef)
  useFocusTrap(deleteBatchOpen, deleteBatchModalRef)
  useFocusTrap(!!deletePaperTarget, deletePaperModalRef)
  useFocusTrap(archiveOpen, archiveModalRef)
  useFocusTrap(bankSaveOpen, bankModalRef, { initialSelector: "input" })
  useFocusTrap(batchScoreOpen, batchScoreModalRef, { initialSelector: "select" })
  const selectedQuestion = useMemo(() => batch?.questions.find((q) => q.id === selectedItemId) || null, [batch, selectedItemId])
  const cropFieldsRef = useRef({ title: "", answer: "", rubric: "", max: "" })
  cropFieldsRef.current = { title: cropTitle, answer: cropAnswer, rubric: cropRubric, max: cropMax }
  const selectedItemRef = useRef("")
  selectedItemRef.current = selectedItemId
  const cropGradeRef = useRef<(qid: string, bbox: number[], pageIndex: number) => void>(() => {})

  useEffect(() => {
    if (!detailPaper) return
    setOcrDraft(detailPaper.ocr_text || "")
    setViewZoom(1); setViewRotate(0); setViewPage(0); setShowHistory(false)
    setBboxDirty(false); setDrawingItemId(""); setDrawPurpose("box"); setDrawPreview(null); drawPreviewRef.current = null; dragRef.current = null; drawRef.current = null; setCropBusyId(""); setCropLast("")
    setAnnotationsDirty(false); setAnnotTool("select"); setSelectedAnnoId(""); setEditingAnnoId(""); annoDragRef.current = null; inkRef.current = null
    setShareOpen(false); setShareInfo(null)
    if (detailPaper.result) {
      const m: Record<string, string> = {}
      const bm: Record<string, BoxEdit> = {}
      for (const it of detailPaper.result.items) {
        m[it.question_id] = String(it.score)
        const bb = cleanBBox(it.bbox)
        if (bb) bm[it.question_id] = { page_index: Math.max(0, Number(it.page_index) || 0), bbox: bb, bbox_status: it.bbox_status || "ai" }
      }
      setEditScores(m)
      setBboxEdits(bm)
      setAnnotations(cloneAnnotations(detailPaper.result.annotations))
      const firstBoxed = detailPaper.result.items.find((it) => bm[it.question_id])
      setSelectedItemId(firstBoxed?.question_id || detailPaper.result.items[0]?.question_id || "")
      setEditFeedback(detailPaper.result.feedback || "")
      setTeacherNote(detailPaper.result.teacher_note || "")
      setAdjustScore(String(detailPaper.result.adjust_score || 0))
      setAdjustReason(detailPaper.result.adjust_reason || "")
      setSpecialStatus(detailPaper.result.special_status || "")
    } else {
      setEditScores({}); setBboxEdits({}); setAnnotations([]); setSelectedItemId(""); setEditFeedback(""); setTeacherNote(""); setAdjustScore("0"); setAdjustReason(""); setSpecialStatus("")
    }
    let alive = true
    api<{ audits: Audit[]; can_undo: boolean }>(`/api/specialties/exam-grader/papers/${detailPaper.id}/audits`)
      .then((d) => { if (alive) { setAudits(d.audits || []); setCanUndo(!!d.can_undo) } })
      .catch(() => { if (alive) { setAudits([]); setCanUndo(false) } })
    return () => { alive = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [detailPaper?.id, detailPaper?.status, detailPaper?.updated_at])

  // 切到哪一题，单题框选打分面板就载入哪一题的标准答案与给分标准。
  useEffect(() => {
    setCropTitle(selectedQuestion?.title || "")
    setCropAnswer(selectedQuestion?.answer || "")
    setCropRubric(selectedQuestion?.rubric || "")
    setCropMax(selectedQuestion ? String(selectedQuestion.max_score) : "")
  }, [detailId, selectedItemId, selectedQuestion?.id, selectedQuestion?.title, selectedQuestion?.answer, selectedQuestion?.rubric, selectedQuestion?.max_score])
  useEffect(() => { setCropLast(""); setCropStdOpen(false) }, [detailId, selectedItemId])

  const doneNForReport = papers.filter((p) => p.status === "done").length
  const reportKey = papers.map((p) => `${p.id}:${p.status}:${p.total_score}:${p.student_name}:${p.student_no}:${p.result?.special_status || ""}:${p.result?.adjust_score || 0}:${p.result?.raw_score || 0}`).join("|")
  useEffect(() => {
    if (!selectedId || !batch || doneNForReport === 0) { setReport(null); return }
    let alive = true
    api<{ report: Report }>(`/api/specialties/exam-grader/batches/${selectedId}/report`)
      .then((d) => { if (alive) setReport(d.report) })
      .catch(() => { if (alive) setReport(null) })
    return () => { alive = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedId, doneNForReport, reportKey, batch?.updated_at])

  useEffect(() => {
    if (!selectedId || !batch || papers.length === 0) { setEstimate(null); return }
    let alive = true
    api<Estimate>(`/api/specialties/exam-grader/batches/${selectedId}/estimate`)
      .then((d) => { if (alive) setEstimate(d) })
      .catch(() => { if (alive) setEstimate(null) })
    return () => { alive = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedId, papers.length, papers.reduce((a, p) => a + p.status.length, 0), batch?.model])

  function stepPaper(dir: number) {
    if (!papers.length || !detailId) return
    const cur = papers.findIndex((p) => p.id === detailId)
    if (cur < 0) return
    const next = papers[(cur + dir + papers.length) % papers.length]
    if (next) openDetail(next)
  }

  useEffect(() => {
    if (!detailId) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        if (editingAnnoId) { commitAnnoText(); return }
        if (drawingItemId) {
          setDrawingItemId(""); setDrawPreview(null); drawPreviewRef.current = null; drawRef.current = null
          return
        }
        setDetailId(""); return
      }
      const el = e.target as HTMLElement | null
      const tag = el?.tagName || ""
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || el?.isContentEditable) return
      if ((e.key === "Delete" || e.key === "Backspace") && selectedAnnoId) { e.preventDefault(); deleteSelectedAnno(); return }
      if (e.key === "ArrowRight" || e.key === "j") { e.preventDefault(); stepPaper(1) }
      else if (e.key === "ArrowLeft" || e.key === "k") { e.preventDefault(); stepPaper(-1) }
      else if (e.key === "s") { e.preventDefault(); void saveReview(true) }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [detailId, papers, drawingItemId, selectedAnnoId, editingAnnoId, annotations])

  // 其他自定义弹层：Esc 按最上层关闭，避免和试卷详情抽屉的 Esc 冲突。
  useEffect(() => {
    const anyOpen = newOpen || saveOpen || shareOpen || deleteBatchOpen || !!deletePaperTarget || archiveOpen || bankSaveOpen || batchScoreOpen
    if (!anyOpen) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return
      e.preventDefault()
      e.stopPropagation()
      if (newOpen) { if (!creating) setNewOpen(false); return }
      if (bankSaveOpen) { if (!bankSaving) setBankSaveOpen(false); return }
      if (batchScoreOpen) { if (!batchScoreBusy) setBatchScoreOpen(false); return }
      if (shareOpen) { if (!shareBusy) setShareOpen(false); return }
      if (saveOpen) { if (!saveBusy) setSaveOpen(false); return }
      if (archiveOpen) { setArchiveOpen(false); return }
      if (deletePaperTarget) { setDeletePaperTarget(null); return }
      if (deleteBatchOpen) { setDeleteBatchOpen(false); return }
    }
    window.addEventListener("keydown", onKey, true)
    return () => window.removeEventListener("keydown", onKey, true)
  }, [newOpen, saveOpen, shareOpen, deleteBatchOpen, deletePaperTarget, archiveOpen, bankSaveOpen, batchScoreOpen, creating, bankSaving, batchScoreBusy, shareBusy, saveBusy])

  const stats = useMemo(() => computeStats(papers, batch), [papers, batch])
  const formTotal = useMemo(() => totalOf(form.questions), [form.questions])
  const pendingCount = papers.filter((p) => p.status === "pending" || p.status === "error").length
  const doneCount = papers.filter((p) => p.status === "done").length
  const reviewedCount = papers.filter((p) => p.status === "done" && p.result?.reviewed).length
  const runningCount = papers.filter((p) => p.status === "ocr" || p.status === "grading").length
  const errorCount = papers.filter((p) => p.status === "error").length
  const diffModel = (form.model || "") !== (batch?.model || "")

  function patchForm(p: Partial<FormState>) {
    setForm((f) => ({ ...f, ...p }))
    setDirty(true)
  }
  function patchQuestion(qid: string, p: Partial<Question>) {
    setForm((f) => ({ ...f, questions: f.questions.map((q) => (q.id === qid ? { ...q, ...p } : q)) }))
    setDirty(true)
  }
  function addQuestion() {
    const nq = newQuestion(form.questions.length + 1)
    setForm((f) => ({ ...f, questions: [...f.questions, nq] }))
    setOpenQ((m) => ({ ...m, [nq.id]: true }))
    setDirty(true)
  }
  function removeQuestion(qid: string) {
    setForm((f) => ({ ...f, questions: f.questions.filter((q) => q.id !== qid) }))
    setDirty(true)
  }
  function useSample() {
    setForm((f) => ({ ...f, title: f.title || "高一数学 · 期中测验", subject: f.subject || "数学", grade: f.grade || "高一", class_name: f.class_name || "1 班", preset: f.preset || "standard", questions: SAMPLE_QUESTIONS.map((q) => ({ ...q })) }))
    setOpenQ({})
    setDirty(true)
    flash("已填入示例试卷，可直接保存或修改")
  }

  async function quickSample() {
    setErr(""); setCreating(true)
    try {
      await createBatch(true, { title: "高一数学 · 期中测验", subject: "数学", grade: "高一", class_name: "1 班", preset: "standard", instructions: "", subject_template: "math_steps" })
      flash("已创建示例试卷，下一步上传答题卡即可")
    } finally {
      setCreating(false)
    }
  }

  async function saveSetup() {
    if (!selectedId) return
    if (form.questions.length === 0) { setErr("至少保留一道题"); return }
    for (const q of form.questions) {
      if (num(q.max_score) <= 0) { setErr(`第 ${q.no || "?"} 题满分必须大于 0`); return }
    }
    setErr(""); setSavingSetup(true)
    try {
      const d = await api<{ batch: Batch; reset?: boolean; changed_questions?: number; partial_recomputed?: number; partial_queued?: number; job?: Job | null }>(`/api/specialties/exam-grader/batches/${selectedId}`, {
        method: "PUT",
        body: JSON.stringify({
          title: form.title, subject: form.subject, grade: form.grade, class_name: form.class_name,
          preset: form.preset, instructions: form.instructions, subject_template: form.subject_template, model: form.model || "",
          anonymous: form.anonymous, pass_line: num(form.pass_line), excellent_line: num(form.excellent_line),
          grade_bands: form.grade_bands, retention_days: Math.round(num(form.retention_days)), review_deadline: Math.round(num(form.review_deadline)), watermark: form.watermark,
          questions: form.questions.map((q) => ({ ...q, max_score: num(q.max_score), knowledge: q.knowledge || "" })),
        }),
      })
      setBatch(d.batch)
      setForm(formFromBatch(d.batch))
      setDirty(false)
      if (d.job) setJob(d.job)
      const changed = d.changed_questions || 0
      if (changed === 0) flash("试卷设置已保存")
      else if (d.partial_queued) flash(`已保存，原有成绩保留；${d.partial_queued} 份受变更题目影响，正在局部重批，其他题目不受影响`)
      else if (d.partial_recomputed) flash(`已保存，已按新标准答案即时重算 ${d.partial_recomputed} 项，其余成绩保留`)
      else flash("试卷设置已保存，未影响已有成绩")
      await refreshCurrent(true)
      const list = await loadBatches()
      if (list.length) setBatches(list)
    } catch (e: any) {
      setErr(e?.message || "保存试卷设置失败")
    } finally {
      setSavingSetup(false)
    }
  }

  function applyBank() {
    const tpl = banks.find((b) => b.id === bankId)
    if (!tpl) return
    patchForm({
      subject: tpl.subject || "",
      grade: tpl.grade || "",
      preset: tpl.preset || "standard",
      instructions: tpl.instructions || "",
      subject_template: tpl.subject_template || "general",
      pass_line: tpl.pass_line || 60,
      excellent_line: tpl.excellent_line || 85,
      grade_bands: (tpl.grade_bands && tpl.grade_bands.length ? tpl.grade_bands : DEFAULT_BANDS).map((x) => ({ ...x })),
      questions: (tpl.questions || []).map((q) => ({ ...q })),
    })
    setOpenQ({})
    flash(`已载入题库「${tpl.name}」的 ${tpl.questions.length} 道题，核对后点「保存试卷设置」生效`)
  }
  function openBankSave() {
    setBankErr("")
    setBankName(`${form.subject || "通用"} · ${form.title || "试卷"}`.slice(0, 60))
    setBankSaveOpen(true)
  }
  async function saveBank() {
    const name = bankName.trim()
    if (!name) { setBankErr("请填写题库模板名称"); return }
    if (form.questions.length === 0) { setBankErr("至少保留一道题才能存为模板"); return }
    setBankErr(""); setBankSaving(true)
    try {
      const d = await api<{ template: QuestionBank }>("/api/specialties/exam-grader/question-banks", {
        method: "POST",
        body: JSON.stringify({
          name, subject: form.subject, grade: form.grade, preset: form.preset, instructions: form.instructions,
          subject_template: form.subject_template, pass_line: num(form.pass_line), excellent_line: num(form.excellent_line),
          grade_bands: form.grade_bands,
          questions: form.questions.map((q) => ({ ...q, max_score: num(q.max_score), knowledge: q.knowledge || "" })),
        }),
      })
      setBanks((list) => [d.template, ...list.filter((x) => x.id !== d.template.id)])
      setBankId(d.template.id)
      setBankSaveOpen(false)
      flash(`已存为题库模板「${d.template.name}」，下次新建或换班考试可直接载入`)
    } catch (e: any) {
      setBankErr(e?.message || "保存题库模板失败")
    } finally {
      setBankSaving(false)
    }
  }
  async function deleteBank() {
    const tpl = banks.find((b) => b.id === bankId)
    if (!tpl) return
    const ok = await uiConfirm({ title: `删除题库模板「${tpl.name}」？`, description: "只删除这份可复用的题目模板，不会影响已有的考试任务和成绩。", confirmText: "删除模板" })
    if (!ok) return
    try {
      await api(`/api/specialties/exam-grader/question-banks/${tpl.id}`, { method: "DELETE" })
      setBanks((list) => list.filter((x) => x.id !== tpl.id))
      setBankId("")
      flash("题库模板已删除")
    } catch (e: any) {
      setErr(e?.message || "删除题库模板失败")
    }
  }

  async function parseIntent() {
    const text = intentText.trim()
    if (!text) { setNewErr("先用一句话说说要改什么，例如“帮我改高一数学期中试卷，按中考标准，步骤分严一点”"); return }
    setNewErr(""); setIntentInfo(""); setIntentBusy(true)
    try {
      const d = await api<{
        title: string; subject: string; grade: string; class_name: string;
        preset: string; instructions: string; source?: string; warning?: string;
        missing?: string[]; suggested_template?: string;
      }>("/api/specialties/exam-grader/parse-intent", { method: "POST", body: JSON.stringify({ text }) })
      const next: NewDraft = {
        title: d.title || newDraft.title, subject: d.subject || "", grade: d.grade || "",
        class_name: d.class_name || "", preset: d.preset || "standard", instructions: d.instructions || "",
        subject_template: d.suggested_template || "general",
      }
      setNewDraft(next)
      setIntentMissing(d.missing || [])
      setIntentTemplate(next.subject_template)
      const pname = presets.find((p) => p.id === next.preset)?.name || next.preset
      const tname = templates.find((t) => t.id === next.subject_template)?.name
      const missingText = (d.missing || []).filter((x) => x !== "班级").length ? ` · 还需补充：${(d.missing || []).join("、")}` : ""
      setIntentInfo(`已识别：${next.title} · ${[next.subject, next.grade, next.class_name].filter(Boolean).join(" ") || "学段未说明"} · 规则「${pname}」${tname && next.subject_template !== "general" ? ` · 建议模板「${tname}」` : ""}${next.instructions ? " · 已保留你的补充要求" : ""}${missingText}${d.source === "heuristic" ? "（关键词兜底识别，建议核对）" : ""}`)
    } catch (e: any) {
      setNewErr(e?.message || "识别需求失败，请直接填写下面的信息")
    } finally {
      setIntentBusy(false)
    }
  }

  async function extractKey(file: File) {
    if (!selectedId) return
    if (hasRunning) { flash("正在批改中，请等这一轮结束再上传"); return }
    if (form.questions.some((q) => q.title.trim() || q.answer.trim())) {
      const ok = await uiConfirm({ title: "用识别结果替换现有题目？", description: "会按上传的试卷/答案重新生成题目、标准答案和评分细则，当前未保存的题目修改会被替换。", confirmText: "识别并替换" })
      if (!ok) return
    }
    setErr(""); setExtractNote(""); setExtracting(true)
    try {
      const fd = new FormData()
      fd.append("file", file, file.name)
      // 提取可能超过 30 秒（大图 OCR + 模型整理），走异步任务轮询，避免被外部网关 30 秒超时断开。
      const job = await api<{ id: string }>("/api/specialties/exam-grader/extract-key-jobs", { method: "POST", body: fd, timeoutMs: 60000 })
      type ExtractDraft = { title?: string; subject?: string; grade?: string; questions: Question[]; total_score: number }
      let dft: ExtractDraft | null = null
      for (let i = 0; i < 200; i++) {
        await new Promise((r) => setTimeout(r, 1500))
        const st = await api<{ status: string; draft?: ExtractDraft; error?: string }>(`/api/specialties/exam-grader/extract-key-jobs/${job.id}`, { timeoutMs: 20000 })
        if (st.status === "done" && st.draft) { dft = st.draft; break }
        if (st.status === "error") throw new Error(st.error || "自动识题失败，可以手动填写题目")
      }
      if (!dft) throw new Error("识别时间有点久，请稍后在「设置试卷」里重试或手动填写题目")
      setForm((f) => ({
        ...f,
        title: dft.title?.trim() || f.title,
        subject: dft.subject?.trim() || f.subject,
        grade: dft.grade?.trim() || f.grade,
        questions: (dft.questions || []).map((q) => ({ ...q })),
      }))
      setOpenQ({})
      setDirty(true)
      setSetupOpen(true)
      setExtractNote(`已从「${file.name}」识别 ${dft.questions.length} 道题，满分 ${fmtNum(dft.total_score)}。请先核对题目、分值和评分细则，再点“保存试卷设置”。`)
      flash("已自动识别试卷题目，请核对后保存")
    } catch (e: any) {
      setErr(e?.message || "自动识题失败，可以手动填写题目")
    } finally {
      setExtracting(false)
      if (keyFileRef.current) keyFileRef.current.value = ""
    }
  }

  async function createBatch(withSample: boolean, draftOverride?: NewDraft) {
    const draft = draftOverride || newDraft
    if (!draft.title.trim()) { setNewErr("请填写考试名称，或先用一句话识别需求"); return }
    setNewErr(""); setCreating(true)
    try {
      const questions: Question[] = withSample ? SAMPLE_QUESTIONS.map((q) => ({ ...q })) : [newQuestion(1)]
      const d = await api<{ batch: Batch }>("/api/specialties/exam-grader/batches", {
        method: "POST",
        body: JSON.stringify({ ...draft, title: draft.title.trim(), questions }),
      })
      setNewOpen(false)
      setNewDraft({ title: "", subject: "", grade: "", class_name: "", preset: "standard", instructions: "", subject_template: "general" })
      setIntentText(""); setIntentInfo(""); setIntentMissing([])
      setDirty(false)
      await loadBatches()
      await selectBatch(d.batch.id, true)
      setSetupOpen(false)
      flash(withSample ? "已创建示例批改任务" : "已创建批改任务")
    } catch (e: any) {
      setNewErr(e?.message || "创建失败")
    } finally {
      setCreating(false)
    }
  }

  async function uploadFiles(files: File[]) {
    if (!selectedId || files.length === 0) return
    if (hasRunning) { flash("正在批改中，请等这一轮结束再上传"); return }
    setErr(""); setBlurWarnings([]); setGroupNote("")
    const warnings: string[] = []
    setUploading({ done: 0, total: files.length, name: uploadOpts.enhance ? "正在优化图片…" : "准备上传…" })
    try {
      const prepared: File[] = []
      for (let i = 0; i < files.length; i++) {
        const f = files[i]
        setUploading({ done: i, total: files.length, name: f.name })
        if (uploadOpts.enhance && f.type.startsWith("image/")) {
          const r = await prepareImageFile(f, true)
          if (r.warning) warnings.push(`${f.name}：${r.warning}`)
          prepared.push(r.file)
        } else {
          prepared.push(f)
        }
      }
      setBlurWarnings(warnings)
      const chunkSize = uploadOpts.onePaper ? prepared.length : 6
      let uploaded = 0
      const skipped: string[] = []
      const notes: string[] = []
      const qualityWarn: string[] = []
      for (let start = 0; start < prepared.length; start += Math.max(1, chunkSize)) {
        const chunk = prepared.slice(start, start + Math.max(1, chunkSize))
        setUploading({ done: start, total: prepared.length, name: chunk[0]?.name || "上传中" })
        const fd = new FormData()
        for (const f of chunk) fd.append("files", f, f.name)
        if (uploadOpts.onePaper) fd.append("one_paper", "1")
        fd.append("split_pdf", uploadOpts.splitPdf ? "1" : "0")
        const d = await api<{ papers: Paper[]; skipped_duplicates?: string[]; notes?: string[] }>(`/api/specialties/exam-grader/batches/${selectedId}/papers`, { method: "POST", body: fd, timeoutMs: 300000 })
        uploaded += d.papers?.length || 0
        if (d.skipped_duplicates?.length) skipped.push(...d.skipped_duplicates)
        if (d.notes?.length) notes.push(...d.notes)
        for (const p of d.papers || []) {
          if (p.quality && (p.quality.warnings?.length || 0) > 0) {
            qualityWarn.push(`${p.student_name || p.file_name}（画质 ${p.quality.score}）：${p.quality.warnings!.join("、")}`)
          }
        }
      }
      setUploading(null)
      await refreshCurrent(true)
      if (!dirty) setSetupOpen(false)
      const extra = [
        uploaded > 0 ? `已上传 ${uploaded} 份答题卡` : "没有新增答题卡",
        skipped.length ? `跳过重复 ${skipped.length} 份` : "",
        qualityWarn.length ? `${qualityWarn.length} 份画质待改善` : "",
        notes.length ? notes.join("；") : "",
      ].filter(Boolean).join(" · ")
      flash(extra + "，下一步点「开始批改」")
      if (skipped.length || notes.length || warnings.length || qualityWarn.length) {
        setGroupNote([...skipped, ...notes, ...warnings, ...qualityWarn].join("；"))
      }
    } catch (e: any) {
      setUploading(null)
      setErr(e?.message || "上传答题卡失败")
      await refreshCurrent(true)
    }
  }

  function onPickFiles(e: React.ChangeEvent<HTMLInputElement>) {
    const list = Array.from(e.target.files || [])
    e.target.value = ""
    void uploadFiles(list)
  }
  function onDrop(e: React.DragEvent) {
    e.preventDefault()
    setDragOver(false)
    if (uploading) return
    const files = Array.from(e.dataTransfer.files || [])
    void uploadFiles(files)
  }

  async function startGrade(redoAll = false, onlyErrors = false) {
    if (!selectedId) return
    if (hasRunning) return
    if (papers.length === 0) { flash("请先上传答题卡"); return }
    const failedIds = papers.filter((p) => p.status === "error").map((p) => p.id)
    if (onlyErrors && failedIds.length === 0) { flash("当前没有失败的试卷"); return }
    setErr(""); setStartingGrade(true); setRosterOpen(false)
    try {
      const body: Record<string, unknown> = redoAll ? { redo_all: true } : {}
      if (onlyErrors) body.paper_ids = failedIds
      const d = await api<{ job?: Job }>(`/api/specialties/exam-grader/batches/${selectedId}/grade`, { method: "POST", body: JSON.stringify(body) })
      if (d.job) setJob(d.job)
      setBatch((b) => (b ? { ...b, status: "grading" } : b))
      setPapers((prev) => prev.map((p) => (redoAll || onlyErrors || p.status === "pending" || p.status === "error" ? { ...p, status: "pending", result: undefined, error: "", total_score: 0, confidence: 0 } : p)))
      flash(redoAll ? "已开始重新批改全部试卷" : onlyErrors ? `已开始重试 ${failedIds.length} 份失败试卷` : `已开始批改 ${pendingCount} 份答题卡`)
      await refreshCurrent(true)
    } catch (e: any) {
      setErr(e?.message || "启动批改失败")
    } finally {
      setStartingGrade(false)
    }
  }

  async function cancelJob() {
    if (!selectedId) return
    try {
      await api(`/api/specialties/exam-grader/batches/${selectedId}/cancel`, { method: "POST" })
      flash("已请求停止，正在结束当前份，已完成的结果会保留")
      window.setTimeout(() => void refreshCurrent(false), 800)
    } catch (e: any) {
      flash(e?.message || "停止失败")
    }
  }

  async function autoGroup() {
    if (!selectedId || groupBusy) return
    setGroupBusy(true); setGroupNote("")
    try {
      const d = await api<{ ok: boolean; merged?: number; warnings?: string[] }>(`/api/specialties/exam-grader/batches/${selectedId}/auto-group`, { method: "POST", timeoutMs: 240000 })
      const warn = (d.warnings || []).join("；")
      setGroupNote([`已自动合并 ${d.merged || 0} 组多页试卷`, warn].filter(Boolean).join("；"))
      flash(`已按学号/姓名合并多页试卷${warn ? "，有缺页提醒" : ""}`)
      await refreshCurrent(true)
    } catch (e: any) {
      flash(e?.message || "智能合卷失败")
    } finally {
      setGroupBusy(false)
    }
  }

  async function saveRoster(input: { file?: File; text?: string }) {
    if (!selectedId || rosterBusy) return
    setRosterBusy(true)
    try {
      let d: { batch?: Batch; roster?: RosterStudent[]; roster_check?: RosterCheck }
      if (input.file) {
        const fd = new FormData(); fd.append("file", input.file, input.file.name)
        d = await api(`/api/specialties/exam-grader/batches/${selectedId}/roster`, { method: "POST", body: fd })
      } else {
        d = await api(`/api/specialties/exam-grader/batches/${selectedId}/roster`, { method: "POST", body: JSON.stringify({ text: input.text || "" }) })
      }
      if (d.batch) setBatch(d.batch)
      setRosterCheck(d.roster_check || null)
      setRosterText(""); setRosterOpen(true)
      flash(`名单已保存，共 ${d.roster?.length || d.roster_check?.roster_count || 0} 人`)
      await refreshCurrent(true)
    } catch (e: any) {
      flash(e?.message || "导入名单失败")
    } finally {
      setRosterBusy(false)
    }
  }

  async function clearRoster() {
    if (!selectedId) return
    try {
      await api(`/api/specialties/exam-grader/batches/${selectedId}/roster`, { method: "DELETE" })
      setRosterCheck(null)
      flash("已清空班级名单")
      await refreshCurrent(true)
    } catch (e: any) {
      flash(e?.message || "清空名单失败")
    }
  }

  async function applyBatchScore() {
    if (!selectedId || batchScoreBusy) return
    const needQ = batchScoreMode === "full" || batchScoreMode === "score"
    if (needQ && !batchScoreQ) { flash("请选择要统一改分的题目"); return }
    setBatchScoreBusy(true)
    try {
      const d = await api<{ ok: boolean; changed: number }>(`/api/specialties/exam-grader/batches/${selectedId}/batch-score`, {
        method: "POST",
        body: JSON.stringify({ question_id: needQ ? batchScoreQ : "", mode: batchScoreMode, value: num(batchScoreVal), only_review: batchScoreOnlyReview }),
      })
      setBatchScoreOpen(false)
      flash(`已批量调整 ${d.changed || 0} 份试卷，可逐份撤销`)
      await refreshCurrent(true)
    } catch (e: any) {
      flash(e?.message || "批量改分失败")
    } finally {
      setBatchScoreBusy(false)
    }
  }

  function openBatchScore(questionId = "") {
    const qid = questionId || batch?.questions[0]?.id || ""
    setBatchScoreQ(qid)
    setBatchScoreMode("score")
    setBatchScoreVal(String(batch?.questions.find((x) => x.id === qid)?.max_score || 1))
    setBatchScoreOnlyReview(false)
    setBatchScoreOpen(true)
  }

  async function undoLast() {
    if (!detailPaper) return
    try {
      const d = await api<{ paper: Paper; undo?: boolean }>(`/api/specialties/exam-grader/papers/${detailPaper.id}/undo`, { method: "POST" })
      setPapers((list) => list.map((x) => (x.id === d.paper.id ? d.paper : x)))
      const a = await api<{ audits: Audit[]; can_undo: boolean }>(`/api/specialties/exam-grader/papers/${detailPaper.id}/audits`)
      setAudits(a.audits || []); setCanUndo(!!a.can_undo)
      flash("已撤销上一步改动，分数与评语已恢复")
      await refreshCurrent(false)
    } catch (e: any) {
      flash(e?.message || "撤销失败")
    }
  }

  async function patchPaper(p: Paper, patch: Partial<Pick<Paper, "student_name" | "student_no">>) {
    try {
      const d = await api<{ paper: Paper }>(`/api/specialties/exam-grader/papers/${p.id}`, { method: "PATCH", body: JSON.stringify(patch) })
      setPapers((list) => list.map((x) => (x.id === p.id ? d.paper : x)))
    } catch (e: any) {
      flash(e?.message || "保存学生信息失败")
    }
  }

  async function regradePaper(p: Paper, opts: { ocr_text?: string; redo_ocr?: boolean } = {}) {
    if (p.result?.reviewed) {
      const ok = await uiConfirm({ title: "重新批改这份已复核的试卷？", description: "重新批改会生成新的逐题得分，老师已保存的改分和备注会被覆盖。", confirmText: "重新批改" })
      if (!ok) return
    }
    try {
      await api(`/api/specialties/exam-grader/papers/${p.id}/regrade`, { method: "POST", body: JSON.stringify(opts) })
      setPapers((list) => list.map((x) => (x.id === p.id ? {
        ...x, status: "pending", error: "", result: undefined, total_score: 0, confidence: 0,
        ...(opts.ocr_text !== undefined ? { ocr_text: opts.ocr_text } : {}),
      } : x)))
      setBatch((b) => (b ? { ...b, status: "grading" } : b))
      flash("已开始重新批改这份答题卡")
    } catch (e: any) {
      flash(e?.message || "重新批改失败")
    }
  }

  async function saveReview(goNext = false) {
    if (!detailPaper || !detailPaper.result) return
    setSavingReview(true)
    try {
      const items = detailPaper.result.items.map((it) => {
        const raw = editScores[it.question_id] ?? String(it.score)
        const v = Math.max(0, Math.min(it.max_score, num(raw)))
        const be = bboxEdits[it.question_id]
        return be
          ? { question_id: it.question_id, score: v, page_index: be.page_index, bbox: be.bbox, bbox_status: be.bbox_status }
          : { question_id: it.question_id, score: v }
      })
      const hadAnnoChange = annotationsDirty
      const d = await api<{ paper: Paper; audits?: Audit[] }>(`/api/specialties/exam-grader/papers/${detailPaper.id}/review`, {
        method: "POST",
        body: JSON.stringify({
          items, annotations, teacher_note: teacherNote, feedback: editFeedback,
          adjust_score: num(adjustScore), adjust_reason: adjustReason, special_status: specialStatus,
        }),
      })
      setPapers((list) => list.map((x) => (x.id === d.paper.id ? d.paper : x)))
      setAudits(d.audits || [])
      setCanUndo(true)
      setBboxDirty(false)
      setAnnotationsDirty(false)
      setEditingAnnoId("")
      flash(goNext ? "已保存，已切到下一份" : hadAnnoChange ? "复核已保存，总分、题框与红笔批注已更新" : "复核已保存，总分和题框已更新")
      if (goNext) stepPaper(1)
    } catch (e: any) {
      flash(e?.message || "保存复核失败")
    } finally {
      setSavingReview(false)
    }
  }

  async function copyParentFeedback() {
    if (!detailPaper || !batch) return
    const text = parentText(batch, detailPaper)
    const ok = await copyText(text)
    flash(ok ? "家长版反馈已复制" : "浏览器未允许复制，请手动选择下方文本")
  }

  function printFeedback() {
    window.print()
  }

  async function exportCSV() {
    if (!batch) return
    try {
      const blob = await apiBlob(`/api/specialties/exam-grader/batches/${batch.id}/export.csv`)
      downloadBlob(blob, `${batch.title || "成绩单"}-成绩单.csv`)
      flash("成绩单已导出")
    } catch (e: any) {
      flash(e?.message || "导出失败")
    }
  }

  async function exportXLSX() {
    if (!batch) return
    try {
      const blob = await apiBlob(`/api/specialties/exam-grader/batches/${batch.id}/export.xlsx`)
      downloadBlob(blob, `${batch.title || "成绩单"}-成绩分析.xlsx`)
      flash("成绩分析工作簿已导出")
    } catch (e: any) {
      flash(e?.message || "导出失败")
    }
  }

  async function openPrintPage(path: string, errLabel: string) {
    const w = window.open("", "_blank")
    if (!w) { flash("浏览器拦截了新窗口，请允许弹出窗口后重试"); return }
    try { w.opener = null } catch { /* 忽略 */ }
    w.document.write("<p style=\"font-family:sans-serif;padding:24px;color:#555\">正在生成，请稍候…</p>")
    try {
      const html = await (await apiBlob(path)).text()
      w.document.open(); w.document.write(html); w.document.close()
    } catch (e: any) {
      try { w.close() } catch { /* ignore */ }
      flash(e?.message || errLabel)
    }
  }

  function openAnswerSheet() {
    if (!batch) return
    void openPrintPage(`/api/specialties/exam-grader/batches/${batch.id}/answer-sheet`, "生成答题卡失败")
  }

  function openReviewHandout() {
    if (!batch) return
    void openPrintPage(`/api/specialties/exam-grader/batches/${batch.id}/review-handout`, "生成讲评课讲义失败")
  }

  async function openArchive(p: Paper) {
    setArchiveOpen(true); setArchive(null); setArchiveErr(""); setArchiveLoading(true)
    try {
      const qs = new URLSearchParams()
      if (p.student_no?.trim()) qs.set("student_no", p.student_no.trim())
      if (p.student_name?.trim()) qs.set("name", p.student_name.trim())
      const d = await api<{ archive: StudentArchive }>(`/api/specialties/exam-grader/students?${qs.toString()}`)
      setArchive(d.archive)
    } catch (e: any) {
      setArchiveErr(e?.message || "读取学习档案失败")
    } finally {
      setArchiveLoading(false)
    }
  }

  function openDetail(p: Paper) {
    setDetailId(p.id)
    window.setTimeout(() => detailRef.current?.scrollTo({ top: 0 }), 0)
  }

  function scrollTo(id: string) {
    document.getElementById(id)?.scrollIntoView({ behavior: "smooth", block: "start" })
  }

  const setupTotal = batch ? totalOf(form.questions) : formTotal
  const stepStatus = (() => {
    const s = [
      { label: "设置试卷", hint: "题目 · 评分细则", done: !!batch && !!form.title, active: false },
      { label: "上传答题卡", hint: "拍照 / 拆页 / 连拍", done: papers.length > 0, active: false },
      { label: "AI 批改", hint: "规则判分 · 双评", done: doneCount > 0, active: false },
      { label: "老师复核", hint: "改分 · 撤销 · 批量", done: doneCount > 0 && reviewedCount === doneCount, active: false },
      { label: "出分与导出", hint: "班级报告 · XLSX", done: doneCount > 0, active: false },
    ]
    let active = 0
    if (papers.length === 0) active = 1
    else if (hasRunning || doneCount === 0) active = 2
    else if (reviewedCount < doneCount) active = 3
    else active = 4
    s[active].active = true
    return s
  })()

  const editRawTotal = detailPaper?.result
    ? detailPaper.result.items.reduce((sum, it) => sum + Math.max(0, Math.min(it.max_score, num(editScores[it.question_id] ?? it.score))), 0)
    : 0
  const editTotal = Math.max(0, editRawTotal + num(adjustScore))

  const unreviewedPapers = papers
    .filter((p) => p.status === "done" && p.result && !p.result.reviewed)
    .sort((a, b) => (b.result?.flags?.length || 0) - (a.result?.flags?.length || 0))
  const needReviewPapers = papers.filter((p) => p.status === "done" && p.result && !p.result.reviewed && ((p.result.flags?.length || 0) > 0 || p.confidence < 0.6))
  const flaggedCount = needReviewPapers.length
  const tablePapers = paperFilter === "review" ? needReviewPapers : papers
  const reviewRate = doneCount > 0 ? (reviewedCount / doneCount) * 100 : 0
  const avgRate = batch && batch.total_score > 0 && stats.done.length > 0 ? (stats.avg / batch.total_score) * 100 : 0
  const activeBands = (batch?.grade_bands && batch.grade_bands.length ? batch.grade_bands : form.grade_bands?.length ? form.grade_bands : DEFAULT_BANDS)
  const gradeDistribution = report?.grade_dist?.length
    ? report.grade_dist.map((x) => ({ grade: x.label, count: x.count }))
    : activeBands.map((b) => ({
        grade: b.label,
        count: papers.filter((p) => {
          if (p.status !== "done" || !p.result) return false
          if (p.result.special_status) return false
          const max = batch?.total_score || 0
          const rate = max > 0 ? (p.total_score / max) * 100 : 0
          const sorted = [...activeBands].sort((x, y) => y.min_rate - x.min_rate)
          const hit = sorted.find((x) => rate >= x.min_rate)?.label || ""
          return hit === b.label
        }).length,
      }))
  const setupLooksBlank = !!batch && batch.questions.length <= 1 && !batch.questions[0]?.title?.trim() && !batch.questions[0]?.answer?.trim()
  const imagePaperCount = papers.filter((p) => paperPages(p).some((pg) => isImageFile(pg.name))).length
  const visionMissing = imagePaperCount > 0 && pendingCount > 0 && !!estimate && !estimate.vision

  const askAutoExtract = () => {
    setSetupOpen(true)
    window.setTimeout(() => keyFileRef.current?.click(), 60)
  }
  const guide = (() => {
    if (!batch) return null
    if (dirty) {
      return {
        step: "别忘了保存",
        title: "试卷设置有改动，先保存才会生效",
        desc: "保存后只重算变更的题目，未改动的成绩会保留；修改标准答案时，已有客观题作答会被即时按新答案重算。",
        action: { label: savingSetup ? "保存中…" : "保存试卷设置", run: () => void saveSetup(), disabled: savingSetup, icon: <Check size={15} /> },
      }
    }
    if (setupLooksBlank) {
      return {
        step: "第 1 步 · 准备试卷",
        title: "把试卷或答案交给 AI，自动生成题目和评分细则",
        desc: "拍一张试卷、给分模板、参考答案或评分标准都行，支持图片、PDF、Word、TXT；不想上传也可以去设置区点「填入示例试卷」。",
        action: { label: extracting ? "AI 正在识别…" : "上传给分模板 / 标准答案", run: askAutoExtract, disabled: extracting || hasRunning, icon: <FileSearch size={15} /> },
      }
    }
    if (papers.length === 0) {
      return {
        step: "第 2 步 · 上传答题卡",
        title: "上传学生的答题卡，每份一个文件",
        desc: "支持多选 JPG / PNG / PDF / Word，也能用「手机拍照」连续拍多张；PDF 可自动按页拆卷，上传后还能智能合卷、核对班级名单。",
        action: { label: uploading ? "正在上传…" : "选择答题卡", run: () => fileRef.current?.click(), disabled: !!uploading || hasRunning, icon: <UploadCloud size={15} /> },
      }
    }
    if (hasRunning) {
      return {
        step: "第 3 步 · AI 批改中",
        title: `AI 正在批改，已完成 ${doneCount} / ${papers.length} 份`,
        desc: "可以离开页面，后台会继续批改；完成后这里会自动更新，并告诉你哪些试卷需要重点复核。",
        action: null,
      }
    }
    if (pendingCount > 0) {
      return {
        step: "第 3 步 · 开始批改",
        title: `已上传 ${papers.length} 份答题卡，可以开始批改了`,
        desc: `AI 会逐题给分、客观题按标准答案规则判分、把握不大的题自动二次复核；每份用你配置的模型批改 1 次${estimate ? `，预计约 ${estimate.estimated_minutes} 分钟` : ""}。`,
        action: { label: startingGrade ? "启动中…" : `开始批改 · ${pendingCount} 份`, run: () => void startGrade(false), disabled: startingGrade, icon: <Sparkles size={15} /> },
      }
    }
    if (doneCount > 0 && unreviewedPapers.length > 0) {
      return {
        step: "第 4 步 · 老师复核",
        title: `还有 ${unreviewedPapers.length} 份没复核${flaggedCount > 0 ? `，其中 ${flaggedCount} 份有建议重点看的题` : ""}`,
        desc: "点开试卷可以逐题改分、写备注、调整总分与特殊状态；左侧支持缩放旋转看原卷，键盘 ←/→ 切卷、S 保存下一份，还能撤销上一步。",
        action: { label: flaggedCount > 0 ? "先看建议复核的试卷" : "打开第一份待复核试卷", run: () => { if (unreviewedPapers[0]) openDetail(unreviewedPapers[0]) }, icon: <Eye size={15} /> },
      }
    }
    if (doneCount > 0) {
      return {
        step: "第 5 步 · 出分导出",
        title: "全部批改和复核都完成了，可以出班级报告与工作簿",
        desc: "平均分、及格率、逐题得分率和知识点掌握都已生成；需要下载成绩或存到资料库，点一个入口就行。",
        action: { label: "导出 / 存到资料库", run: () => setSaveOpen(true), icon: <FileSpreadsheet size={15} /> },
      }
    }
    return null
  })()

  const detailPages = detailPaper ? paperPages(detailPaper) : []
  const safePage = Math.min(viewPage, Math.max(0, detailPages.length - 1))
  const activePage = detailPages[safePage]
  const activeFileId = activePage?.file_id || detailPaper?.file_id || ""
  const activeFileName = activePage?.name || detailPaper?.file_name || ""
  const activeIsPdf = activeFileName.toLowerCase().endsWith(".pdf")
  const imagePageActive = isImageFile(activeFileName)
  const detailItems = detailPaper?.result?.items || []
  const pageBoxItems = detailItems.filter((it) => {
    const be = bboxEdits[it.question_id]
    return !!be && be.bbox.length === 4 && be.page_index === safePage
  })
  const boxedCount = detailItems.filter((it) => bboxEdits[it.question_id]?.bbox?.length === 4).length
  const pageAnnos = annotations.filter((a) => (a.page_index || 0) === safePage)
  const selectedAnno = pageAnnos.find((a) => a.id === selectedAnnoId) || null
  const editingAnno = annotations.find((a) => a.id === editingAnnoId && (a.page_index || 0) === safePage) || null
  const liveItemScore = (it: Item) => clampNum(num(editScores[it.question_id] ?? it.score), 0, it.max_score)
  const cropItem = detailItems.find((it) => it.question_id === selectedItemId) || detailItems[0] || null
  const cropBoxEdit = cropItem ? bboxEdits[cropItem.question_id] : undefined
  const cropHasBox = !!cropBoxEdit && cropBoxEdit.bbox.length === 4
  const cropStdDirty = !!selectedQuestion && (
    cropTitle.trim() !== (selectedQuestion.title || "").trim()
    || cropAnswer.trim() !== (selectedQuestion.answer || "").trim()
    || cropRubric.trim() !== (selectedQuestion.rubric || "").trim()
    || Math.abs(num(cropMax) - selectedQuestion.max_score) > 0.001
  )
  function selectCropItem(qid: string) {
    if (!qid) return
    if (drawingItemId && drawingItemId !== qid) cancelDrawing()
    setSelectedItemId(qid)
  }
  function nextCropItem() {
    if (!detailItems.length) return
    const idx = detailItems.findIndex((x) => x.question_id === selectedItemId)
    const nx = detailItems[(idx + 1 + detailItems.length) % detailItems.length]
    selectCropItem(nx.question_id)
    window.setTimeout(() => itemRefs.current[nx.question_id]?.scrollIntoView({ behavior: "smooth", block: "center" }), 60)
  }

  function focusItemCard(qid: string) {
    if (drawingItemId && drawingItemId !== qid) cancelDrawing()
    setSelectedItemId(qid)
    window.setTimeout(() => itemRefs.current[qid]?.scrollIntoView({ behavior: "smooth", block: "center" }), 60)
  }

  function cancelDrawing() {
    setDrawingItemId(""); setDrawPurpose("box"); setDrawPreview(null); drawPreviewRef.current = null; drawRef.current = null
  }

  function goPage(n: number) {
    if (drawingItemId) cancelDrawing()
    if (editingAnnoId) commitAnnoText()
    setSelectedAnnoId("")
    setViewPage(clampNum(n, 0, Math.max(0, detailPages.length - 1)))
  }

  function startDrawing(it: Item) {
    if (!imagePageActive) { flash("只有图片答题卡支持在卷面上框选"); return }
    const be = bboxEdits[it.question_id]
    if (be && be.bbox.length === 4 && be.page_index !== safePage) setViewPage(be.page_index)
    setViewZoom(1); setViewRotate(0)
    if (editingAnnoId) commitAnnoText()
    setAnnotTool("select")
    setSelectedItemId(it.question_id)
    setDrawPurpose("box")
    setDrawingItemId(it.question_id)
    setDrawPreview(null); drawPreviewRef.current = null; drawRef.current = null
    // 移动端题目卡片在下方，进入绘制时把整卷滚回视野。
    window.setTimeout(() => {
      const el = sheetRef.current
      if (!el) return
      const r = el.getBoundingClientRect()
      if (r.top < 60 || r.bottom > window.innerHeight - 40) el.scrollIntoView({ behavior: "smooth", block: "center" })
    }, 90)
  }

  function locateItem(it: Item) {
    const be = bboxEdits[it.question_id]
    if (be && be.bbox.length === 4) {
      if (be.page_index !== safePage) setViewPage(be.page_index)
      focusItemCard(it.question_id)
    } else {
      startDrawing(it)
    }
  }

  function startCropDrawing(it: Item) {
    if (cropBusyId) { flash("正在按框选区域打分，请稍等片刻"); return }
    if (!imagePageActive) { flash("只有图片答题卡支持框选单题打分"); return }
    const be = bboxEdits[it.question_id]
    if (be && be.bbox.length === 4 && be.page_index !== safePage) setViewPage(be.page_index)
    setViewZoom(1); setViewRotate(0)
    if (editingAnnoId) commitAnnoText()
    setAnnotTool("select")
    setSelectedItemId(it.question_id)
    setDrawPurpose("crop")
    setDrawingItemId(it.question_id)
    setDrawPreview(null); drawPreviewRef.current = null; drawRef.current = null
    window.setTimeout(() => {
      const el = sheetRef.current
      if (!el) return
      const r = el.getBoundingClientRect()
      if (r.top < 60 || r.bottom > window.innerHeight - 40) el.scrollIntoView({ behavior: "smooth", block: "center" })
    }, 90)
  }

  async function reloadAudits(paperId: string) {
    try {
      const d = await api<{ audits: Audit[]; can_undo: boolean }>(`/api/specialties/exam-grader/papers/${paperId}/audits`)
      setAudits(d.audits || []); setCanUndo(!!d.can_undo)
    } catch { /* 历史刷新失败不影响本次打分 */ }
  }

  async function saveCropStandard() {
    if (!detailPaper || !selectedItemId || cropSaving) return
    if (!cropAnswer.trim() && !cropRubric.trim()) { flash("请先填写这道题的标准答案或给分标准"); return }
    setCropSaving(true)
    try {
      const d = await api<{ paper: Paper; batch: Batch; question: Question }>(`/api/specialties/exam-grader/papers/${encodeURIComponent(detailPaper.id)}/crop-grade`, {
        method: "POST",
        body: JSON.stringify({ question_id: selectedItemId, save_only: true, title: cropTitle.trim(), answer: cropAnswer.trim(), rubric: cropRubric.trim(), max_score: num(cropMax) }),
      })
      if (d.batch) setBatch(d.batch)
      setPapers((list) => list.map((x) => (x.id === d.paper.id ? { ...d.paper, updated_at: x.updated_at } : x)))
      setCropLast(`已保存第 ${d.question.no} 题的答案与给分标准`)
      flash(`第 ${d.question.no} 题的答案与给分标准已保存，之后框选打分按新标准执行`)
    } catch (e: any) {
      setErr(e?.message || "保存答案与给分标准失败")
    } finally {
      setCropSaving(false)
    }
  }

  async function runCropGrade(qid: string, bbox: number[], pageIndex: number) {
    if (!detailPaper || !batch) return
    const cf = cropFieldsRef.current
    setCropBusyId(qid)
    try {
      const d = await api<{ paper: Paper; item: Item; batch: Batch; question: Question; old_score: number; standard_updated: boolean }>(`/api/specialties/exam-grader/papers/${encodeURIComponent(detailPaper.id)}/crop-grade`, {
        method: "POST",
        body: JSON.stringify({
          question_id: qid, page_index: pageIndex, bbox, title: cf.title.trim(), answer: cf.answer.trim(), rubric: cf.rubric.trim(), max_score: num(cf.max), model: batch.model || "",
        }),
      })
      if (d.batch) setBatch(d.batch)
      setPapers((list) => list.map((x) => (x.id === d.paper.id ? { ...d.paper, updated_at: x.updated_at } : x)))
      setEditScores((m) => ({ ...m, [qid]: String(d.item.score) }))
      setBboxEdits((m) => ({ ...m, [qid]: { page_index: pageIndex, bbox, bbox_status: "confirmed" } }))
      const msg = `第 ${d.item.no} 题已按框选区域打分：${fmtNum(d.item.score)} / ${fmtNum(d.item.max_score)} 分${d.standard_updated ? "（已用新答案/给分标准）" : ""}`
      if (selectedItemRef.current === qid) setCropLast(msg)
      flash(msg)
      void reloadAudits(detailPaper.id)
    } catch (e: any) {
      setErr(e?.message || "单题框选打分失败")
    } finally {
      setCropBusyId("")
    }
  }

  cropGradeRef.current = (qid, bbox, pageIndex) => { void runCropGrade(qid, bbox, pageIndex) }

  function clearItemBox(qid: string) {
    setBboxEdits((m) => ({ ...m, [qid]: { page_index: 0, bbox: [], bbox_status: "" } }))
    setBboxDirty(true)
    flash("已清除该题题框，记得点「保存复核」生效")
  }

  // ---------- 红笔批注（勾 / 叉 / 文字 / 画笔） ----------

  function chooseAnnotTool(tool: "select" | "check" | "cross" | "text" | "ink") {
    if (editingAnnoId) commitAnnoText()
    setAnnotTool(tool)
    if (tool !== "select") cancelDrawing()
  }

  function addStampAnno(type: "check" | "cross" | "text", x: number, y: number) {
    const id = makeAnnoId()
    const nx = Math.round(clampNum(x, 0, type === "text" ? 760 : 960))
    const ny = Math.round(clampNum(y, 0, type === "text" ? 860 : 960))
    const an: Annotation = { id, page_index: safePage, type, x: nx, y: ny, text: type === "text" ? "" : undefined, color: annotColor }
    setAnnotations((list) => [...list, an])
    setSelectedAnnoId(id)
    setAnnotationsDirty(true)
    if (type === "text") setEditingAnnoId(id)
  }

  function onAnnoSurfacePointerDown(e: ReactPointerEvent<SVGRectElement>) {
    if (!sheetRef.current || !detailPaper?.result) return
    if (editingAnnoId) { commitAnnoText(); }
    if (annotTool === "select") return
    if (viewRotate % 360 !== 0) { flash("请先把原卷旋转重置为 0° 再画批注"); return }
    e.preventDefault(); e.stopPropagation()
    const rect = sheetRef.current.getBoundingClientRect()
    if (rect.width <= 0 || rect.height <= 0) return
    const x = clampNum(((e.clientX - rect.left) / rect.width) * 1000, 0, 1000)
    const y = clampNum(((e.clientY - rect.top) / rect.height) * 1000, 0, 1000)
    if (annotTool === "check" || annotTool === "cross" || annotTool === "text") {
      addStampAnno(annotTool, x, y)
      return
    }
    if (annotTool === "ink") {
      const id = makeAnnoId()
      const p0 = [Math.round(x), Math.round(y)]
      setAnnotations((list) => [...list, { id, page_index: safePage, type: "ink", points: p0, color: annotColor }])
      setSelectedAnnoId(id)
      setAnnotationsDirty(true)
      inkRef.current = { id, rect, lastX: x, lastY: y, points: p0 }
    }
  }

  function onAnnoPointerDown(e: ReactPointerEvent, an: Annotation) {
    if (annotTool !== "select") return
    e.stopPropagation()
    setSelectedAnnoId(an.id)
    if (an.type === "ink" || !sheetRef.current) return
    if (viewRotate % 360 !== 0) { flash("请先把原卷旋转重置为 0° 再移动批注"); return }
    if (e.pointerType === "touch" && selectedAnnoId !== an.id) return
    e.preventDefault()
    const rect = sheetRef.current.getBoundingClientRect()
    if (rect.width <= 0 || rect.height <= 0) return
    annoDragRef.current = { id: an.id, startX: e.clientX, startY: e.clientY, origX: Number(an.x) || 0, origY: Number(an.y) || 0, rect }
  }

  function deleteAnno(id: string) {
    setAnnotations((list) => list.filter((a) => a.id !== id))
    if (selectedAnnoId === id) setSelectedAnnoId("")
    if (editingAnnoId === id) setEditingAnnoId("")
    setAnnotationsDirty(true)
  }

  function deleteSelectedAnno() {
    if (!selectedAnnoId) return
    deleteAnno(selectedAnnoId)
  }

  function updateAnnoText(id: string, text: string) {
    setAnnotations((list) => list.map((a) => (a.id === id ? { ...a, text } : a)))
    setAnnotationsDirty(true)
  }

  function commitAnnoText() {
    if (!editingAnnoId) return
    const id = editingAnnoId
    setEditingAnnoId("")
    setAnnotations((list) => {
      const target = list.find((a) => a.id === id)
      if (target && !String(target.text || "").trim()) return list.filter((a) => a.id !== id)
      return list.map((a) => (a.id === id ? { ...a, text: String(a.text || "").trim() } : a))
    })
    setAnnotTool("select")
  }

  useEffect(() => {
    if (!editingAnnoId) return
    const t = window.setTimeout(() => annoInputRef.current?.focus(), 30)
    return () => window.clearTimeout(t)
  }, [editingAnnoId])

  // ---------- 带批注整卷导出 ----------

  const exportScoreOf = (it: Item) => clampNum(num(editScores[it.question_id] ?? it.score), 0, it.max_score)
  const exportItems = (items: Item[], scoreOf?: (it: Item) => number): ExportScoreItem[] => items.map((it) => ({
    no: it.no, score: scoreOf ? scoreOf(it) : it.score, max_score: it.max_score, bbox: it.bbox, page_index: it.page_index || 0,
  }))
  const exportAnnos = (list?: Annotation[]): ExportAnnotation[] => (list || []).map((a) => ({
    id: a.id, page_index: a.page_index || 0, type: a.type, x: a.x, y: a.y, text: a.text, color: a.color, points: a.points,
  }))
  function imagePagesOf(p: Paper) {
    return paperPages(p).map((pg, idx) => ({ ...pg, idx })).filter((pg) => isImageFile(pg.name))
  }
  function pageImageUrl(p: Paper, idx: number): string {
    return `/api/specialties/exam-grader/papers/${encodeURIComponent(p.id)}/pages/${idx}/image`
  }
  function safeExportName(s: string): string {
    return (s || "考试").replace(/[\\/:*?"<>|]/g, "_")
  }

  async function exportCurrentPagePNG() {
    if (!detailPaper?.result || exporting) return
    if (!isImageFile(activeFileName)) { flash("当前页不是图片，无法导出 PNG"); return }
    setExporting({ done: 0, total: 1, label: "正在生成当前页批注图…" })
    try {
      const out = await renderAnnotatedPage(pageImageUrl(detailPaper, safePage), safePage, exportItems(detailItems, exportScoreOf), exportAnnos(annotations))
      downloadBlob(out.png, `${safeExportName(batch?.title || "考试")}-${detailPaper.student_name || "学生"}-第${safePage + 1}页-批注.png`)
      flash("当前页带批注 PNG 已导出")
    } catch (e: any) {
      flash(e?.message || "导出 PNG 失败")
    } finally {
      setExporting(null)
    }
  }

  async function exportPaperPDF(p: Paper, annos?: Annotation[], scoreOf?: (it: Item) => number) {
    if (!p.result || exporting) return
    const pages = imagePagesOf(p)
    if (!pages.length) { flash("这份试卷没有可导出的图片页"); return }
    const items = exportItems(p.result.items, scoreOf)
    const aa = exportAnnos(annos ?? p.result.annotations)
    setExporting({ done: 0, total: pages.length, label: `${p.student_name || "试卷"} · 准备导出` })
    try {
      const imgs: { jpeg: Uint8Array; width: number; height: number }[] = []
      for (let i = 0; i < pages.length; i++) {
        setExporting({ done: i, total: pages.length, label: `${p.student_name || "试卷"} · 第 ${pages[i].idx + 1} 页` })
        const out = await renderAnnotatedPage(pageImageUrl(p, pages[i].idx), pages[i].idx, items, aa)
        imgs.push({ jpeg: out.jpeg, width: out.width, height: out.height })
      }
      downloadBlob(buildPdfFromJpegs(imgs), `${safeExportName(batch?.title || "考试")}-${p.student_name || "学生"}-批注卷.pdf`)
      flash("带批注整卷 PDF 已导出")
    } catch (e: any) {
      flash(e?.message || "导出 PDF 失败")
    } finally {
      setExporting(null)
    }
  }

  async function exportBatchPDF() {
    if (!batch || exporting) return
    const targets = papers.filter((p) => p.status === "done" && p.result && imagePagesOf(p).length > 0)
    if (!targets.length) { flash("还没有可导出的图文批改结果"); return }
    const totalPages = targets.reduce((n, p) => n + imagePagesOf(p).length, 0)
    setExporting({ done: 0, total: totalPages, label: "准备批量导出" })
    try {
      const imgs: { jpeg: Uint8Array; width: number; height: number }[] = []
      let done = 0
      for (const p of targets) {
        const pages = imagePagesOf(p)
        const items = exportItems(p.result!.items)
        const aa = exportAnnos(p.result!.annotations)
        for (const pg of pages) {
          setExporting({ done, total: totalPages, label: `${p.student_name || "学生"} · 第 ${pg.idx + 1} 页` })
          const out = await renderAnnotatedPage(pageImageUrl(p, pg.idx), pg.idx, items, aa)
          imgs.push({ jpeg: out.jpeg, width: out.width, height: out.height })
          done++
          setExporting({ done, total: totalPages, label: `${p.student_name || "学生"} · 第 ${pg.idx + 1} 页` })
        }
      }
      downloadBlob(buildPdfFromJpegs(imgs), `${safeExportName(batch.title)}-全班批注卷.pdf`)
      flash(`已导出 ${targets.length} 份试卷，共 ${imgs.length} 页带批注 PDF`)
    } catch (e: any) {
      flash(e?.message || "批量导出失败")
    } finally {
      setExporting(null)
    }
  }

  // ---------- 保存到资料库 / 笔记 / 家长分享 ----------

  async function saveBatchAsset(kind: "xlsx" | "report" | "handout" | "mistakes") {
    if (!batch || saveBusy) return
    setSaveBusy(kind)
    try {
      const d = await api<{ file?: { name: string }; note?: { id: number } }>(`/api/specialties/exam-grader/batches/${batch.id}/save`, {
        method: "POST", body: JSON.stringify({ kind }),
      })
      setSaveOpen(false)
      if (kind === "xlsx") flash(`已存到「我的文件」：${d.file?.name || "成绩分析工作簿.xlsx"}`)
      else if (kind === "report") flash("班级分析报告已存为笔记，并保存了一份到「我的文件」")
      else if (kind === "mistakes") flash("错题集已存为笔记，并保存了一份到「我的文件」")
      else flash(`讲评课讲义已存到「我的文件」：${d.file?.name || "讲评课讲义.html"}`)
    } catch (e: any) {
      flash(e?.message || "保存失败")
    } finally {
      setSaveBusy("")
    }
  }

  async function saveParentNote() {
    if (!detailPaper || !batch) return
    const text = parentText(batch, detailPaper)
    try {
      await api("/api/notes", { method: "POST", body: JSON.stringify({ title: `${detailPaper.student_name || "学生"} · ${batch.title || "成绩"}反馈`, content: text }) })
      flash("家长版反馈已存为笔记（资料库 → 笔记）")
    } catch (e: any) {
      flash(e?.message || "存为笔记失败")
    }
  }

  async function saveArchiveNote() {
    if (!archive || !detailPaper) return
    const lines: string[] = []
    lines.push(`# ${archive.name || detailPaper.student_name || "学生"} · 学习档案${archive.student_no ? `（学号 ${archive.student_no}）` : ""}`)
    lines.push("")
    lines.push(`- 共 ${archive.records.length} 次考试，平均得分率 ${fmtNum(archive.avg_rate)}%${archive.trend === "up" ? "，趋势上升" : archive.trend === "down" ? "，趋势下滑" : ""}`)
    if (archive.knowledge.length) {
      lines.push("", "## 知识点掌握")
      for (const k of archive.knowledge) lines.push(`- ${k.name}：${fmtNum(k.rate)}%（${k.exams} 次）`)
    }
    lines.push("", "## 历次考试")
    for (const r of archive.records) {
      lines.push(`- ${new Date(r.created_at * 1000).toLocaleDateString("zh-CN")} ${r.title || "未命名考试"}：${fmtNum(r.total_score)}/${fmtNum(r.max_score)}（${fmtNum(r.rate)}%）`)
      if ((r.weak_questions || []).length) lines.push(`  - 失分题：${(r.weak_questions || []).map((w) => `第${w.no}题 ${w.reason || ""}`.trim()).join("；")}`)
    }
    try {
      await api("/api/notes", { method: "POST", body: JSON.stringify({ title: `${archive.name || detailPaper.student_name || "学生"} · 学习档案`, content: lines.join("\n") }) })
      flash("学习档案已存为笔记（资料库 → 笔记）")
    } catch (e: any) {
      flash(e?.message || "存为笔记失败")
    }
  }

  async function savePaperMistakes() {
    if (!detailPaper) return
    try {
      const d = await api<{ note?: { id: number }; wrong_count?: number }>(`/api/specialties/exam-grader/papers/${detailPaper.id}/mistakes`, { method: "POST" })
      flash(d.wrong_count ? `已把 ${d.wrong_count} 道错题存为错题本笔记（资料库 → 笔记）` : "本次没有错题，已存为错题本笔记")
    } catch (e: any) {
      flash(e?.message || "保存错题本失败")
    }
  }

  async function openShareModal() {
    if (!detailPaper) return
    setShareOpen(true); setShareInfo(null); setShareBusy(true)
    try {
      const d = await api<{ share: ExamShare | null }>(`/api/specialties/exam-grader/papers/${detailPaper.id}/share`)
      setShareInfo(d.share)
    } catch (e: any) {
      flash(e?.message || "读取分享链接失败")
    } finally {
      setShareBusy(false)
    }
  }

  async function createShareLink() {
    if (!detailPaper || shareBusy) return
    setShareBusy(true)
    try {
      const d = await api<{ share: ExamShare }>(`/api/specialties/exam-grader/papers/${detailPaper.id}/share`, {
        method: "POST", body: JSON.stringify({ ttl_hours: shareTtl }),
      })
      setShareInfo(d.share)
      flash("已生成家长版反馈链接")
    } catch (e: any) {
      flash(e?.message || "生成分享链接失败")
    } finally {
      setShareBusy(false)
    }
  }

  async function revokeShareLink() {
    if (!detailPaper || shareBusy) return
    setShareBusy(true)
    try {
      await api(`/api/specialties/exam-grader/papers/${detailPaper.id}/share`, { method: "DELETE" })
      setShareInfo(null)
      flash("分享链接已撤销")
    } catch (e: any) {
      flash(e?.message || "撤销分享链接失败")
    } finally {
      setShareBusy(false)
    }
  }

  async function copyShareLink() {
    if (!shareInfo) return
    const url = window.location.origin + shareInfo.path
    const ok = await copyText(url)
    flash(ok ? "家长版反馈链接已复制" : "浏览器未允许复制，请手动选择链接复制")
  }

  // ---------- 删除时可选同时清理原卷 ----------

  async function confirmDeleteBatch() {
    if (!batch) return
    try {
      const qs = deleteBatchFiles ? "?delete_files=1" : ""
      const d = await api<{ deleted_files?: number }>(`/api/specialties/exam-grader/batches/${batch.id}${qs}`, { method: "DELETE" })
      setDeleteBatchOpen(false)
      const list = await loadBatches()
      setDirty(false)
      if (list.length) await selectBatch(list[0].id, true)
      else { setSelectedId(""); setBatch(null); setPapers([]); setReport(null); setJob(null); setRosterCheck(null); setForm({ title: "", subject: "", grade: "", class_name: "", preset: "standard", instructions: "", subject_template: "general", model: "", anonymous: false, pass_line: 60, excellent_line: 85, grade_bands: DEFAULT_BANDS.map((x) => ({ ...x })), retention_days: 30, review_deadline: 0, watermark: true, questions: [] }) }
      flash(deleteBatchFiles && (d.deleted_files || 0) > 0 ? `批改任务已删除，同时清理 ${d.deleted_files} 个原卷文件` : "批改任务已删除，原卷仍保留在「我的文件」")
    } catch (e: any) {
      setErr(e?.message || "删除失败")
    }
  }

  async function confirmDeletePaper() {
    const p = deletePaperTarget
    if (!p) return
    try {
      const qs = deletePaperFiles ? "?delete_files=1" : ""
      const d = await api<{ deleted_files?: number }>(`/api/specialties/exam-grader/papers/${p.id}${qs}`, { method: "DELETE" })
      setDeletePaperTarget(null)
      setPapers((list) => list.filter((x) => x.id !== p.id))
      if (detailId === p.id) setDetailId("")
      await refreshCurrent(true)
      flash(deletePaperFiles && (d.deleted_files || 0) > 0 ? `已移除试卷并清理 ${d.deleted_files} 个原卷文件` : "已移除这份答题卡，原卷仍保留在「我的文件」")
    } catch (e: any) {
      setErr(e?.message || "移除失败")
    }
  }

  function onBoxPointerDown(e: ReactPointerEvent, qid: string, mode: string) {
    if (viewRotate % 360 !== 0) { flash("请先把原卷旋转重置为 0° 再调整题框"); return }
    const edit = bboxEdits[qid]
    if (!edit || edit.bbox.length !== 4 || !sheetRef.current) return
    if (e.pointerType === "touch" && selectedItemId !== qid) {
      // 移动端第一次点框只选中，第二次拖动才移动，避免滑屏时误改框。
      setSelectedItemId(qid); focusItemCard(qid)
      return
    }
    e.preventDefault(); e.stopPropagation()
    const rect = sheetRef.current.getBoundingClientRect()
    if (rect.width <= 0 || rect.height <= 0) return
    dragRef.current = { qid, mode, startX: e.clientX, startY: e.clientY, orig: [...edit.bbox], rect }
    setSelectedItemId(qid)
  }

  function onDrawPointerDown(e: ReactPointerEvent) {
    if (!drawingItemId || !sheetRef.current) return
    e.preventDefault(); e.stopPropagation()
    const rect = sheetRef.current.getBoundingClientRect()
    if (rect.width <= 0 || rect.height <= 0) return
    const x = clampNum((e.clientX - rect.left) / rect.width * 1000, 0, 1000)
    const y = clampNum((e.clientY - rect.top) / rect.height * 1000, 0, 1000)
    drawRef.current = { qid: drawingItemId, purpose: drawPurpose, startX: x, startY: y, rect }
    const prev = [Math.round(x), Math.round(y), Math.round(x), Math.round(y)]
    drawPreviewRef.current = prev
    setDrawPreview(prev)
  }

  // 拖框（含移动端单题框选）期间锁定页面滚动，避免触控被浏览器抢去滚动而触发 pointercancel。
  useEffect(() => {
    if (!drawingItemId) return
    const stopTouchScroll = (e: TouchEvent) => { e.preventDefault() }
    window.addEventListener("touchmove", stopTouchScroll, { passive: false })
    return () => window.removeEventListener("touchmove", stopTouchScroll)
  }, [drawingItemId])

  useEffect(() => {
    const onMove = (e: PointerEvent) => {
      const d = dragRef.current
      if (d) {
        e.preventDefault()
        const dx = (e.clientX - d.startX) / Math.max(1, d.rect.width) * 1000
        const dy = (e.clientY - d.startY) / Math.max(1, d.rect.height) * 1000
        let [x1, y1, x2, y2] = d.orig
        const minSize = 18
        if (d.mode === "move") {
          const w = x2 - x1, h = y2 - y1
          const nx1 = clampNum(x1 + dx, 0, 1000 - w)
          const ny1 = clampNum(y1 + dy, 0, 1000 - h)
          x1 = nx1; y1 = ny1; x2 = nx1 + w; y2 = ny1 + h
        } else {
          if (d.mode.includes("w")) x1 = clampNum(x1 + dx, 0, x2 - minSize)
          if (d.mode.includes("e")) x2 = clampNum(x2 + dx, x1 + minSize, 1000)
          if (d.mode.includes("n")) y1 = clampNum(y1 + dy, 0, y2 - minSize)
          if (d.mode.includes("s")) y2 = clampNum(y2 + dy, y1 + minSize, 1000)
        }
        const nb = [x1, y1, x2, y2].map((n) => Math.round(n))
        setBboxEdits((m) => ({
          ...m,
          [d.qid]: { page_index: m[d.qid]?.page_index ?? 0, bbox: nb, bbox_status: "confirmed" },
        }))
        setBboxDirty(true)
        return
      }
      const ad = annoDragRef.current
      if (ad) {
        e.preventDefault()
        const dx = (e.clientX - ad.startX) / Math.max(1, ad.rect.width) * 1000
        const dy = (e.clientY - ad.startY) / Math.max(1, ad.rect.height) * 1000
        const nx = Math.round(clampNum(ad.origX + dx, 0, 960))
        const ny = Math.round(clampNum(ad.origY + dy, 0, 960))
        setAnnotations((list) => list.map((a) => (a.id === ad.id ? { ...a, x: nx, y: ny } : a)))
        setAnnotationsDirty(true)
        return
      }
      const ik = inkRef.current
      if (ik) {
        e.preventDefault()
        const x = clampNum((e.clientX - ik.rect.left) / Math.max(1, ik.rect.width) * 1000, 0, 1000)
        const y = clampNum((e.clientY - ik.rect.top) / Math.max(1, ik.rect.height) * 1000, 0, 1000)
        if (Math.hypot(x - ik.lastX, y - ik.lastY) < 3.5) return
        ik.lastX = x; ik.lastY = y
        ik.points = [...ik.points, Math.round(x), Math.round(y)].slice(0, 600)
        const pts = [...ik.points]
        setAnnotations((list) => list.map((a) => (a.id === ik.id ? { ...a, points: pts } : a)))
        setAnnotationsDirty(true)
        return
      }
      const dr = drawRef.current
      if (dr) {
        e.preventDefault()
        const x = clampNum((e.clientX - dr.rect.left) / Math.max(1, dr.rect.width) * 1000, 0, 1000)
        const y = clampNum((e.clientY - dr.rect.top) / Math.max(1, dr.rect.height) * 1000, 0, 1000)
        const prev = [Math.round(Math.min(dr.startX, x)), Math.round(Math.min(dr.startY, y)), Math.round(Math.max(dr.startX, x)), Math.round(Math.max(dr.startY, y))]
        drawPreviewRef.current = prev
        setDrawPreview(prev)
      }
    }
    const onUp = () => {
      if (annoDragRef.current) {
        annoDragRef.current = null
        return
      }
      if (inkRef.current) {
        const ik = inkRef.current
        inkRef.current = null
        if (ik.points.length < 4) {
          setAnnotations((list) => list.filter((a) => a.id !== ik.id))
          setSelectedAnnoId((cur) => (cur === ik.id ? "" : cur))
        }
        return
      }
      if (dragRef.current) {
        dragRef.current = null
        setBboxDirty(true)
        return
      }
      const dr = drawRef.current
      if (!dr) return
      drawRef.current = null
      const prev = drawPreviewRef.current
      drawPreviewRef.current = null
      setDrawPreview(null)
      if (prev && prev[2] - prev[0] >= 18 && prev[3] - prev[1] >= 18) {
        const isCropGrade = dr.purpose === "crop"
        setBboxEdits((m) => ({ ...m, [dr.qid]: { page_index: safePage, bbox: prev, bbox_status: isCropGrade ? "confirmed" : "manual" } }))
        if (!isCropGrade) setBboxDirty(true)
        setSelectedItemId(dr.qid)
        setDrawingItemId("")
        setDrawPurpose("box")
        if (isCropGrade) {
          cropGradeRef.current(dr.qid, prev, safePage)
        } else {
          flash("已框选该题作答区域，记得点「保存复核」生效")
          window.setTimeout(() => itemRefs.current[dr.qid]?.scrollIntoView({ behavior: "smooth", block: "center" }), 80)
        }
      } else {
        flash(dr.purpose === "crop" ? "框选范围太小，请把整道题的作答区都框进来" : "框选范围太小，请在卷面上拖出一个更大的框")
      }
    }
    window.addEventListener("pointermove", onMove, { passive: false })
    window.addEventListener("pointerup", onUp)
    window.addEventListener("pointercancel", onUp)
    return () => {
      window.removeEventListener("pointermove", onMove)
      window.removeEventListener("pointerup", onUp)
      window.removeEventListener("pointercancel", onUp)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [safePage])

  return (
    <div className="page exam-page">
      <div className="exam-shell">
        <header className="exam-top">
          <div className="exam-top-left">
            <button type="button" className="btn ghost small exam-back" onClick={() => onBack?.()} title="返回专项">
              <ArrowLeft size={15} /> 专项
            </button>
            <span className="exam-brand-icon"><GraduationCap size={19} strokeWidth={1.8} /></span>
            <div>
              <div className="exam-title-row">
                <h2>改试卷助手</h2>
                <span className="exam-special-badge">专项</span>
              </div>
              <p className="exam-subtitle">不用懂提示词：交试卷、传答题卡，AI 识别打分算总分，你只需复核和导出。</p>
            </div>
          </div>
          <div className="exam-top-actions">
            {batches.length > 0 && (
              <select
                className="input exam-batch-sel"
                aria-label="切换批改任务"
                value={selectedId}
                onChange={(e) => void selectBatch(e.target.value)}
              >
                {batches.map((b) => <option key={b.id} value={b.id}>{b.title || "未命名考试"} · {b.done_count}/{b.paper_count} 已批</option>)}
              </select>
            )}
            <button type="button" className="btn small" onClick={() => { setNewErr(""); setNewOpen(true) }}><Plus size={15} /> 新建批改</button>
            {batch && (
              <button type="button" className="btn ghost small exam-icon-btn" onClick={() => { setDeleteBatchFiles(false); setDeleteBatchOpen(true) }} title="删除当前批改任务" aria-label="删除当前批改任务"><Trash2 size={15} /></button>
            )}
          </div>
        </header>

        <input
          ref={keyFileRef}
          type="file"
          className="exam-hidden-file"
          aria-hidden="true"
          tabIndex={-1}
          accept=".png,.jpg,.jpeg,.webp,.gif,.pdf,.doc,.docx,.txt,.md"
          onChange={(e) => { const f = e.target.files?.[0]; if (f) void extractKey(f) }}
        />
        {notice && <div className="exam-notice" role="status"><Check size={15} /> {notice}</div>}
        {err && <div className="exam-error" role="alert"><AlertTriangle size={16} /> <span>{err}</span><button type="button" onClick={() => setErr("")} aria-label="关闭错误提示"><X size={14} /></button></div>}

        {loading ? (
          <div className="exam-loading"><span className="spinner" aria-hidden="true" /> 正在打开批改任务…</div>
        ) : !batch ? (
          <section className="exam-empty-hero">
            <span className="exam-empty-icon"><GraduationCap size={30} strokeWidth={1.6} /></span>
            <h3>不用懂提示词，把试卷和答题卡交给它</h3>
            <p>说一句要改什么，或者直接上传试卷照片，AI 自动整理题目和评分标准；再传学生答题卡，它逐题打分、算总分，你只负责复核和导出。</p>
            <div className="exam-empty-steps">
              <div><b>1</b><span><strong>交试卷</strong>上传试卷/答案或说一句需求，自动出题</span></div>
              <div><b>2</b><span><strong>传答题卡</strong>每份一个文件，文件名写学生姓名</span></div>
              <div><b>3</b><span><strong>复核导出</strong>看标黄提醒改分，一键导出成绩单</span></div>
            </div>
            <div className="exam-empty-actions">
              <button type="button" className="btn primary" onClick={() => { setNewErr(""); setIntentInfo(""); setNewOpen(true) }}><Plus size={16} /> 新建批改任务</button>
              <button type="button" className="btn" onClick={() => void quickSample()} disabled={creating}>{creating ? "创建中…" : "先用示例试卷体验"}</button>
            </div>
            <span className="small muted">示例试卷 6 道题、满分 100，创建后直接上传答题卡即可看到完整流程</span>
          </section>
        ) : (
          <>
            <nav className="exam-stepper" aria-label="批改进度">
              {stepStatus.map((s, i) => (
                <button
                  key={s.label}
                  type="button"
                  className={`exam-step ${s.active ? "active" : ""} ${s.done ? "done" : ""}`}
                  onClick={() => scrollTo(i <= 1 ? "exam-setup" : i === 2 ? "exam-upload" : "exam-results")}
                >
                  <span className="exam-step-num">{s.done && !s.active ? <Check size={13} /> : i + 1}</span>
                  <span className="exam-step-txt"><b>{s.label}</b><small>{s.hint}</small></span>
                </button>
              ))}
            </nav>

            {guide && (
              <section className="exam-guide" aria-label="下一步引导">
                <div className="exam-guide-icon"><Lightbulb size={19} /></div>
                <div className="exam-guide-body">
                  <span className="exam-guide-step">{guide.step}</span>
                  <h3>{guide.title}</h3>
                  <p>{guide.desc}</p>
                </div>
                {guide.action && (
                  <button type="button" className="btn primary exam-guide-btn" onClick={guide.action.run} disabled={guide.action.disabled}>
                    {guide.action.icon}{guide.action.label}<ArrowRight size={14} />
                  </button>
                )}
                {hasRunning && <span className="spinner exam-guide-spin" aria-hidden="true" />}
              </section>
            )}

            {/* 01 试卷设置 */}
            <section id="exam-setup" className="card exam-card">
              <div className="exam-card-head">
                <div>
                  <div className="exam-kicker">STEP 01 · 试卷设置</div>
                  <h3>{setupOpen ? "题目与评分细则" : "试卷设置"}</h3>
                </div>
                <div className="exam-card-head-ops">
                  <span className="exam-total-pill">满分 <b>{fmtNum(setupTotal)}</b></span>
                  <button type="button" className="btn small ghost" onClick={() => setSetupOpen((v) => !v)}>
                    {setupOpen ? <ChevronUp size={15} /> : <ChevronDown size={15} />} {setupOpen ? "收起" : "展开编辑"}
                  </button>
                </div>
              </div>

              <div className="exam-template-bar" id="exam-upload-template">
                <div className="exam-template-info">
                  <span className="exam-template-icon"><FileSearch size={17} /></span>
                  <div>
                    <b>上传给分模板 / 标准答案</b>
                    <small>传试卷、给分模板或参考答案（图片 / PDF / Word / TXT），自动整理每题答案和采分点；也能在下方逐题改。</small>
                  </div>
                </div>
                <button type="button" className="btn small primary-outline exam-template-btn" onClick={askAutoExtract} disabled={extracting || hasRunning}>
                  {extracting ? <><Loader2 size={14} className="exam-spin" /> 正在识别整理…</> : <><FileSearch size={14} /> 上传给分模板 / 标准答案</>}
                </button>
              </div>

              {setupOpen ? (
                <div className="exam-setup-body">
                  <div className="exam-bank-bar">
                    <div className="exam-bank-title">
                      <span className="exam-bank-icon"><Library size={15} /></span>
                      <div><b>题库模板</b><small>存一次，换班级或下次考试直接载入题目与规则</small></div>
                    </div>
                    <div className="exam-bank-ops">
                      <select className="input" aria-label="选择题库模板" value={bankId} onChange={(e) => setBankId(e.target.value)}>
                        <option value="">{banks.length ? `选择已保存的题库（${banks.length}）…` : "还没有保存的题库模板"}</option>
                        {banks.map((b) => <option key={b.id} value={b.id}>{b.name} · {b.questions.length} 题 · {fmtNum(b.total_score)} 分</option>)}
                      </select>
                      <button type="button" className="btn small" onClick={applyBank} disabled={!bankId}><Download size={14} /> 载入</button>
                      <button type="button" className="btn small primary-outline" onClick={openBankSave}><Save size={14} /> 存为模板</button>
                      {bankId && <button type="button" className="btn small ghost exam-icon-btn" onClick={() => void deleteBank()} title="删除这个题库模板" aria-label="删除题库模板"><Trash2 size={14} /></button>}
                    </div>
                  </div>
                  <div className="exam-meta-grid">
                    <div className="exam-form-section">基本信息</div>
                    <label className="exam-field exam-field-full"><span>考试名称</span><input className="input" value={form.title} placeholder="例如：高一数学 · 期中测验" onChange={(e) => patchForm({ title: e.target.value })} /></label>
                    <div className="exam-basic-three">
                      <label className="exam-field"><span>学科</span><input className="input" value={form.subject} placeholder="数学" onChange={(e) => patchForm({ subject: e.target.value })} /></label>
                      <label className="exam-field"><span>年级</span><input className="input" value={form.grade} placeholder="高一" onChange={(e) => patchForm({ grade: e.target.value })} /></label>
                      <label className="exam-field"><span>班级</span><input className="input" value={form.class_name} placeholder="1 班" onChange={(e) => patchForm({ class_name: e.target.value })} /></label>
                    </div>
                    <div className="exam-form-section">评分规则</div>
                    <div className="exam-field exam-field-full">
                      <span>批改规则（不懂就保持默认）</span>
                      <div className="exam-preset-pills" role="radiogroup" aria-label="批改规则">
                        {presets.map((p) => (
                          <button
                            key={p.id}
                            type="button"
                            role="radio"
                            aria-checked={form.preset === p.id}
                            className={`exam-preset-pill ${form.preset === p.id ? "active" : ""}`}
                            onClick={() => patchForm({ preset: p.id })}
                          >
                            {p.name}
                          </button>
                        ))}
                      </div>
                    </div>
                    <div className="exam-rule-two-col">
                      <div className="exam-field">
                        <span>学科批改模板（可选）</span>
                        <select className="input" value={form.subject_template || "general"} aria-label="学科批改模板" onChange={(e) => {
                          const id = e.target.value
                          const tpl = templates.find((t) => t.id === id)
                          patchForm({ subject_template: id, instructions: form.instructions.trim() ? form.instructions : (tpl?.instructions || form.instructions) })
                        }}>
                          {templates.map((t) => <option key={t.id} value={t.id}>{t.name}{t.subject ? ` · ${t.subject}` : ""}</option>)}
                        </select>
                        <span className="small muted exam-field-desc">{templates.find((t) => t.id === (form.subject_template || "general"))?.desc || "按通用步骤给分。"}</span>
                      </div>
                      <div className="exam-field">
                        <span>批改模型</span>
                        <select className="input" aria-label="批改模型" value={form.model || ""} onChange={(e) => patchForm({ model: e.target.value })}>
                          <option value="">自动选择（优先原生视觉模型）</option>
                          {modelOptions.map((m) => (
                            <option key={m.id} value={m.id} disabled={m.available === false}>
                              {m.name}{m.mine ? " · 我的模型" : ""}{m.vision ? " · 可看图" : " · 仅文本/OCR"}{m.available === false ? " · 暂不可用" : ""}
                            </option>
                          ))}
                        </select>
                        <span className="small muted exam-field-desc">
                          {form.model
                            ? (diffModel ? `将切换为「${modelOptions.find((m) => m.id === form.model)?.name || form.model}」，保存后生效` : `当前固定使用「${modelOptions.find((m) => m.id === form.model)?.name || form.model}」`)
                            : "自动挑一个当前可用的原生视觉模型；也可固定自己的模型（在设置里添加 Key）"}
                        </span>
                      </div>
                    </div>
                    <label className="exam-field exam-field-full"><span>补充要求（可选）</span><input className="input" value={form.instructions} placeholder="例如：计算题漏写单位扣 1 分；语文作文按三档评分" onChange={(e) => patchForm({ instructions: e.target.value })} /></label>
                  </div>
                  <div className="exam-preset-hint">
                    <Sparkles size={14} />
                    <span>{presets.find((p) => p.id === form.preset)?.desc || "老师不额外说明时，默认按标准考试评分规则批改。"} 保存时只重算受变更影响的题目，未改动的成绩会保留。</span>
                  </div>
                  <details className="exam-adv">
                    <summary><SlidersHorizontal size={14} /> 高级设置与隐私（等级线、匿名、保留期）</summary>
                    <div className="exam-adv-grid">
                      <label className="exam-field"><span>及格线（占满分 %）</span><input className="input" type="number" min={0} max={100} value={form.pass_line} onChange={(e) => patchForm({ pass_line: num(e.target.value) })} /></label>
                      <label className="exam-field"><span>优秀线（占满分 %）</span><input className="input" type="number" min={0} max={100} value={form.excellent_line} onChange={(e) => patchForm({ excellent_line: num(e.target.value) })} /></label>
                      <label className="exam-field"><span>复核截止时间（可选，到点提醒未复核）</span><input className="input" type="datetime-local" value={toDateTimeLocal(form.review_deadline)} onChange={(e) => { const t = e.target.value ? Math.floor(new Date(e.target.value).getTime() / 1000) : 0; patchForm({ review_deadline: Number.isFinite(t) ? t : 0 }) }} /></label>
                      <label className="exam-field"><span>原卷保留天数（到期自动清理原图，保留成绩）</span><input className="input" type="number" min={1} max={365} value={form.retention_days} onChange={(e) => patchForm({ retention_days: Math.round(num(e.target.value)) })} /></label>
                      <div className="exam-field"><span>自定义等级线（得分率 %）</span>
                        <div className="exam-band-row">
                          {form.grade_bands.map((b, bi) => (
                            <label key={b.label} className="exam-band-item"><em>{b.label}</em><input className="input" type="number" min={0} max={100} value={b.min_rate} onChange={(e) => patchForm({ grade_bands: form.grade_bands.map((x, xi) => xi === bi ? { ...x, min_rate: num(e.target.value) } : x) })} /></label>
                          ))}
                        </div>
                      </div>
                      <label className="exam-check"><input type="checkbox" checked={form.anonymous} onChange={(e) => patchForm({ anonymous: e.target.checked })} /><span>匿名阅卷：列表、报告与导出都显示「匿名考生-序号」，隐藏姓名学号</span></label>
                      <label className="exam-check"><input type="checkbox" checked={form.watermark} onChange={(e) => patchForm({ watermark: e.target.checked })} /><span>导出的 XLSX 加校名/考试名水印与页码</span></label>
                    </div>
                    <p className="small muted">匿名开启后请勿在页面中改写学生姓名；成绩与评语仍会保存，关闭匿名即可恢复显示。原卷到期清理只删除照片和 OCR 文本，分数、评语、报告不受影响。设置复核截止时间后，截止前 24 小时和逾期后会对仍未复核的试卷各发一次站内提醒；不设截止时间则批改完成超过 24 小时后每周提醒一次。</p>
                    {form.review_deadline > 0 && <div className="exam-deadline-chip"><History size={13} /> 复核截止：{new Date(form.review_deadline * 1000).toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" })}</div>}
                  </details>
                  <div className="exam-form-section exam-form-section-outside">题目与评分依据</div>
                  {extractNote && <div className="exam-extract-note" role="status"><Check size={14} /><span>{extractNote}</span><button type="button" className="btn ghost small" onClick={() => setExtractNote("")} aria-label="关闭提示"><X size={13} /></button></div>}

                  <div className="exam-q-list">
                    {form.questions.map((q, idx) => {
                      const isOpen = openQ[q.id] ?? (!q.title.trim() && !q.answer.trim() && form.questions.length === 1)
                      const typeLabel = QTYPES.find(([v]) => v === q.type)?.[1] || "其他"
                      return (
                        <div key={q.id} className={`exam-q-card ${isOpen ? "open" : ""}`}>
                          <div className="exam-q-head">
                            <span className="exam-q-index">第 {idx + 1} 题</span>
                            {isOpen ? (
                              <span className="small muted">题号、满分与评分依据会一起交给 AI 阅卷</span>
                            ) : (
                              <button type="button" className="exam-q-toggle" onClick={() => setOpenQ((m) => ({ ...m, [q.id]: true }))} aria-expanded={false}>
                                <b>{q.title || "未命名题目"}</b>
                                <small>{typeLabel} · 满分 {fmtNum(q.max_score)} 分 · {q.answer.trim() ? "已填标准答案" : "待补标准答案"}</small>
                              </button>
                            )}
                            <button type="button" className="btn small ghost" onClick={() => setOpenQ((m) => ({ ...m, [q.id]: !isOpen }))}>
                              {isOpen ? <><ChevronUp size={14} /> 收起</> : <><ChevronDown size={14} /> 修改</>}
                            </button>
                            <button type="button" className="btn ghost small exam-icon-btn" onClick={() => removeQuestion(q.id)} title="删除这道题" aria-label={`删除第 ${idx + 1} 题`} disabled={form.questions.length <= 1}><Trash2 size={14} /></button>
                          </div>
                          {isOpen ? (
                            <>
                              <div className="exam-q-row">
                                <label className="exam-field exam-field-no"><span>题号</span><input className="input" value={q.no} onChange={(e) => patchQuestion(q.id, { no: e.target.value })} /></label>
                                <label className="exam-field exam-field-grow"><span>题目名称</span><input className="input" value={q.title} placeholder="例如：选择题 / 第 17 题" onChange={(e) => patchQuestion(q.id, { title: e.target.value })} /></label>
                                <label className="exam-field exam-field-type"><span>题型</span>
                                  <select className="input" value={q.type} onChange={(e) => patchQuestion(q.id, { type: e.target.value })}>
                                    {QTYPES.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
                                  </select>
                                </label>
                                <label className="exam-field exam-field-score"><span>满分</span><input className="input" type="number" min={0} step={0.5} value={q.max_score} onChange={(e) => patchQuestion(q.id, { max_score: num(e.target.value) })} /></label>
                              </div>
                              <div className="exam-q-texts">
                                <label className="exam-field exam-field-span"><span>知识点（可选，用于班级报告的知识点掌握分析）</span><input className="input" value={q.knowledge || ""} placeholder="例如：二次函数最值" onChange={(e) => patchQuestion(q.id, { knowledge: e.target.value })} /></label>
                                <label className="exam-field"><span>标准答案（客观题填标准选项/答案，系统会按规则精确判分）</span><textarea className="input" rows={2} value={q.answer} placeholder="写下标准答案或关键步骤；选择题如 1.A 2.C 或 A|C|B|D" onChange={(e) => patchQuestion(q.id, { answer: e.target.value })} /></label>
                                <label className="exam-field"><span>评分细则 / 采分点（每行可写“分值 要点”，AI 会逐点给分）</span><textarea className="input" rows={2} value={q.rubric} placeholder="例如：4 列式正确\n4 过程完整\n2 结果正确" onChange={(e) => patchQuestion(q.id, { rubric: e.target.value })} /></label>
                              </div>
                            </>
                          ) : (
                            <div className="exam-q-snippet">
                              <span><strong>答案</strong>{q.answer.trim() ? truncateText(q.answer, 70) : "未填写（AI 将按学科知识判断并提示复核）"}</span>
                              <span><strong>细则</strong>{q.rubric.trim() ? truncateText(q.rubric, 70) : "未填写"}</span>
                            </div>
                          )}
                        </div>
                      )
                    })}
                  </div>

                  <div className="exam-setup-foot">
                    <div className="exam-setup-tools">
                      <button type="button" className="btn small" onClick={addQuestion}><Plus size={14} /> 添加一道题</button>
                      {form.questions.length <= 1 && <button type="button" className="btn small ghost" onClick={useSample}>填入示例试卷</button>}
                      {papers.length > 0 && <span className="small muted">保存后只重算受影响的题，其余成绩保留。</span>}
                    </div>
                    <button type="button" className="btn primary" onClick={() => void saveSetup()} disabled={savingSetup || !dirty}>
                      {savingSetup ? <><Loader2 size={15} className="exam-spin" /> 保存中…</> : dirty ? "保存试卷设置" : "已保存"}
                    </button>
                  </div>
                </div>
              ) : (
                <div className="exam-setup-summary">
                  <div>
                    <b>{batch.title || "未命名考试"}</b>
                    <span className="small muted">{[batch.subject, batch.grade, batch.class_name].filter(Boolean).join(" · ") || "未填写学科班级"} · {form.questions.length} 道题 · 满分 {fmtNum(batch.total_score)} · {presets.find((p) => p.id === (batch.preset || "standard"))?.name || "标准考试评分"}{batch.subject_template && batch.subject_template !== "general" ? ` · ${templates.find((t) => t.id === batch.subject_template)?.name || batch.subject_template}` : ""}{batch.anonymous ? " · 匿名阅卷" : ""} · 模型：{batch.model ? (modelOptions.find((m) => m.id === batch.model)?.name || batch.model) : "自动（优先视觉）"}</span>
                  </div>
                </div>
              )}
            </section>

            {/* 02 上传与批改 */}
            <section id="exam-upload" className="card exam-card">
              <div className="exam-card-head">
                <div>
                  <div className="exam-kicker">STEP 02 · 答题卡</div>
                  <h3>上传学生答题卡 <span className="exam-count">{papers.length} 份</span></h3>
                </div>
                <div className="exam-card-head-ops">
                  {hasRunning && <button type="button" className="btn small" onClick={() => void cancelJob()}><X size={14} /> 停止批改</button>}
                  {errorCount > 0 && !hasRunning && <button type="button" className="btn small" onClick={() => void startGrade(false, true)} disabled={startingGrade}><RefreshCw size={14} /> 重试失败 {errorCount}</button>}
                  {doneCount > 0 && !hasRunning && (
                    <button type="button" className="btn small ghost" onClick={async () => {
                      const ok = await uiConfirm({ title: "重新批改全部试卷？", description: "已有的逐题得分和老师复核结果会被新的批改结果覆盖。", confirmText: "全部重批" })
                      if (ok) void startGrade(true)
                    }}><RefreshCw size={14} /> 全部重批</button>
                  )}
                  <button type="button" className="btn small" onClick={() => void openAnswerSheet()} title="生成可打印的标准答题卡模板，统一题号框与姓名学号区，拍照识别更稳"><Printer size={14} /> 答题卡模板</button>
                  <button
                    type="button"
                    className="btn primary"
                    onClick={() => void startGrade(false)}
                    disabled={hasRunning || pendingCount === 0 || startingGrade}
                  >
                    {hasRunning || startingGrade
                      ? <><Loader2 size={15} className="exam-spin" /> 批改中{hasRunning && runningCount > 0 ? ` ${runningCount}` : ""}…</>
                      : pendingCount > 0 ? <>开始批改 · {pendingCount} 份</> : "全部已批改"}
                  </button>
                </div>
              </div>
              {papers.length === 0 && (
                <div className="exam-upload-tips">
                  <span><b>1</b> 文件名写学生姓名，如 张三.jpg</span>
                  <span><b>2</b> 支持一次多选、手机连拍、PDF 自动拆页</span>
                  <span><b>3</b> 上传后点「开始批改」，可离开页面</span>
                </div>
              )}
              {papers.length === 0 && (
                <div className="exam-quota-hint">每份试卷调用 1 次当前模型；视觉模型直接看原图批改，后台自动重试偶发失败。</div>
              )}
              {estimate && (estimate.pending > 0 || estimate.failed > 0) && (
                <div className="exam-estimate-line"><Info size={14} /> 预计批改 {estimate.pending + estimate.failed} 份 · 模型 {estimate.model_name || estimate.model}{estimate.vision ? "（原生视觉）" : "（文本）"} · 约 {estimate.estimated_minutes} 分钟{estimate.estimated_cost_micro > 0 ? ` · 预计约 ¥${(estimate.estimated_cost_micro / 1000000).toFixed(2)}` : ""}</div>
              )}
              {visionMissing ? (
                <div className="exam-estimate-warning exam-vision-warning" role="alert">
                  <AlertTriangle size={14} />
                  <span>已有 {imagePaperCount} 份图片答题卡，但当前模型只支持文本，直接批改会被拒绝。请先添加支持看图的模型。</span>
                  {onOpenSettings && <button type="button" className="btn small primary-outline" onClick={onOpenSettings}>去设置添加视觉模型</button>}
                </div>
              ) : estimate?.warning && (estimate.pending > 0 || estimate.failed > 0) && (
                <div className="exam-estimate-warning" role="alert"><AlertTriangle size={14} /> {estimate.warning}</div>
              )}
              {job && (job.status === "queued" || job.status === "running" || job.status === "canceled" || job.status === "failed" || job.status === "done") && (
                <div className={`exam-job-bar ${job.status === "failed" ? "err" : ""}`}>
                  <div className="exam-job-top">
                    <span><Loader2 size={14} className={job.status === "running" || job.status === "queued" ? "exam-spin" : ""} /> {job.kind === "partial" ? "局部重批" : "批改任务"} · {job.status === "queued" ? "排队中" : job.status === "running" ? "进行中" : job.status === "canceled" ? "已停止" : job.status === "done" ? "已完成" : "失败"}{job.cancel_requested ? "（正在停止）" : ""}</span>
                    <b>{job.done} / {job.total}{job.error_count > 0 ? ` · 失败 ${job.error_count}` : ""}</b>
                  </div>
                  <div className="exam-bar"><i style={{ width: `${job.total > 0 ? Math.min(100, (job.done / job.total) * 100) : 0}%` }} /></div>
                  {job.message && <span className="small muted">{job.message}</span>}
                </div>
              )}

              <div
                className={`exam-drop ${dragOver ? "over" : ""} ${uploading || hasRunning ? "disabled" : ""}`}
                role="button"
                tabIndex={0}
                onClick={() => { if (!uploading && !hasRunning) fileRef.current?.click() }}
                onKeyDown={(e) => { if ((e.key === "Enter" || e.key === " ") && !uploading && !hasRunning) { e.preventDefault(); fileRef.current?.click() } }}
                onDragOver={(e) => { e.preventDefault(); if (!uploading && !hasRunning) setDragOver(true) }}
                onDragLeave={() => setDragOver(false)}
                onDrop={onDrop}
              >
                <input ref={fileRef} type="file" multiple accept="image/png,image/jpeg,image/webp,image/gif,.pdf,.doc,.docx,.txt" onChange={onPickFiles} hidden />
                <input ref={cameraRef} type="file" multiple accept="image/*" capture="environment" onChange={onPickFiles} hidden />
                {uploading ? (
                  <>
                    <Loader2 size={24} className="exam-spin" />
                    <b>正在上传 {uploading.done + 1}/{uploading.total}：{uploading.name}</b>
                    <span className="small muted">大图片和 PDF 需要几秒，请不要关闭页面</span>
                  </>
                ) : (
                  <>
                    <span className="exam-drop-icon"><UploadCloud size={22} /></span>
                    <b>{hasRunning ? "正在批改中，请稍候…" : "点击这里选择答题卡，或把文件拖进来"}</b>
                    <span className="small muted">支持 JPG / PNG / WebP、扫描版 PDF（自动拆页）与 Word；手机可点下方「手机连拍」</span>
                  </>
                )}
              </div>
              <div className="exam-upload-actions">
                <button type="button" className="btn small" disabled={!!uploading || hasRunning} onClick={() => cameraRef.current?.click()}><Camera size={14} /> 手机连拍</button>
              </div>
              <details className="exam-upload-adv">
                <summary>上传选项 <span className="small muted">合卷 · PDF 拆页 · 照片优化（推荐已开启）</span></summary>
                <div className="exam-upload-opts">
                  <label className="exam-check"><input type="checkbox" checked={uploadOpts.onePaper} onChange={(e) => setUploadOpts((o) => ({ ...o, onePaper: e.target.checked }))} /><span>把本次选择的文件合成同一名学生的一份多页试卷</span></label>
                  <label className="exam-check"><input type="checkbox" checked={uploadOpts.splitPdf} disabled={uploadOpts.onePaper} onChange={(e) => setUploadOpts((o) => ({ ...o, splitPdf: e.target.checked }))} /><span>PDF 每页拆成一份试卷（扫描版 PDF 推荐）</span></label>
                  <label className="exam-check"><input type="checkbox" checked={uploadOpts.enhance} onChange={(e) => setUploadOpts((o) => ({ ...o, enhance: e.target.checked }))} /><span>自动优化照片（方向/亮度/纠偏/裁边/压缩），逐份给出画质评分与重拍提示</span></label>
                </div>
              </details>
              {(groupNote || blurWarnings.length > 0) && (
                <div className="exam-upload-note"><AlertTriangle size={14} /><span>{groupNote || blurWarnings.join("；")}</span><button type="button" className="btn ghost small" onClick={() => { setGroupNote(""); setBlurWarnings([]) }} aria-label="关闭上传提示"><X size={13} /></button></div>
              )}
              <div className="exam-roster-box">
                <div className="exam-roster-head">
                  <button type="button" className="exam-roster-toggle" onClick={() => setRosterOpen((v) => !v)}>
                    <Users size={15} /> 班级名单与核对 {rosterCheck ? <span className="badge ok">名单 {rosterCheck.roster_count} 人 · 已匹配 {rosterCheck.matched}</span> : <span className="small muted">导入后自动核对缺交 / 重复 / 不在名单</span>}
                    {rosterOpen ? <ChevronUp size={14} /> : <ChevronDown size={14} />}
                  </button>
                  <div className="exam-roster-ops">
                    <input ref={rosterFileRef} type="file" accept=".csv,.txt,.xlsx,.xls" hidden onChange={(e) => { const f = e.target.files?.[0]; if (f) void saveRoster({ file: f }); e.target.value = "" }} />
                    <button type="button" className="btn small ghost" disabled={rosterBusy} onClick={() => rosterFileRef.current?.click()}><ClipboardList size={14} /> 导入 CSV / Excel</button>
                    <button type="button" className="btn small ghost" disabled={groupBusy || hasRunning || doneCount > 0} onClick={() => void autoGroup()} title={doneCount > 0 ? "已有批改结果时不能重新合卷" : "识别每页姓名学号，把多页试卷合并为一份"}>{groupBusy ? <Loader2 size={14} className="exam-spin" /> : <Layers size={14} />} 智能合卷</button>
                  </div>
                </div>
                {rosterOpen && (
                  <div className="exam-roster-body">
                    <div className="exam-roster-paste">
                      <textarea className="input" rows={3} value={rosterText} placeholder={"每行一名学生：学号,姓名 或 姓名,学号\n例如：\n1001,张三\n1002,李四"} onChange={(e) => setRosterText(e.target.value)} />
                      <div className="exam-roster-paste-ops">
                        <button type="button" className="btn small primary-outline" disabled={rosterBusy || !rosterText.trim()} onClick={() => void saveRoster({ text: rosterText })}>{rosterBusy ? "保存中…" : "保存粘贴名单"}</button>
                        {rosterCheck && <button type="button" className="btn small ghost" onClick={() => void clearRoster()}><Trash2 size={14} /> 清空名单</button>}
                      </div>
                    </div>
                    {rosterCheck && (
                      <div className="exam-roster-check">
                        <div className="exam-roster-stats">
                          <span className="ok">已匹配 <b>{rosterCheck.matched}</b></span>
                          <span className={rosterCheck.missing > 0 ? "warn" : ""}>未交 <b>{rosterCheck.missing}</b></span>
                          <span className={rosterCheck.duplicate > 0 ? "warn" : ""}>重复 <b>{rosterCheck.duplicate}</b></span>
                          <span className={rosterCheck.extras.length > 0 ? "warn" : ""}>不在名单 <b>{rosterCheck.extras.length}</b></span>
                          <span className={rosterCheck.unassigned > 0 ? "warn" : ""}>待补姓名 <b>{rosterCheck.unassigned}</b></span>
                        </div>
                        {(rosterCheck.entries || []).filter((e) => e.status === "missing").length > 0 && (
                          <div className="exam-roster-list"><b>未交：</b>{(rosterCheck.entries || []).filter((e) => e.status === "missing").map((e) => `${e.student_no ? e.student_no + " " : ""}${e.name}`).join("、")}</div>
                        )}
                        {(rosterCheck.entries || []).filter((e) => e.status === "duplicate").length > 0 && (
                          <div className="exam-roster-list"><b>重复：</b>{(rosterCheck.entries || []).filter((e) => e.status === "duplicate").map((e) => `${e.student_no ? e.student_no + " " : ""}${e.name}（${e.paper_ids?.length || 0}份）`).join("、")}</div>
                        )}
                        {(rosterCheck.extras || []).length > 0 && (
                          <div className="exam-roster-list"><b>不在名单：</b>{(rosterCheck.extras || []).map((e) => `${e.student_no ? e.student_no + " " : ""}${e.name}（${e.paper_id.slice(-6)}）`).join("、")}</div>
                        )}
                      </div>
                    )}
                  </div>
                )}
              </div>

              {papers.length === 0 ? (
                <div className="exam-paper-empty">
                  <ClipboardCheck size={18} />
                  <span>还没有答题卡。上传后可以在这里改学生姓名和学号，再开始批改。</span>
                </div>
              ) : (
                <div className="exam-paper-list">
                  {papers.map((p) => {
                    const meta = statusMeta(p)
                    const pg = paperPages(p)
                    const thumb = pg[0]
                    const locked = hasRunning || batch?.anonymous
                    return (
                      <div key={p.id} className={`exam-paper-row ${detailId === p.id ? "on" : ""}`}>
                        <button type="button" className="exam-thumb" onClick={() => openDetail(p)} title="查看原卷与批改详情" aria-label={`查看 ${p.student_name || p.file_name}`}>
                          {thumb && isImageFile(thumb.name) ? (
                            <img src={`/api/files/${encodeURIComponent(thumb.file_id)}?inline=1`} alt="" loading="lazy" />
                          ) : (
                            <FileText size={19} />
                          )}
                          {pg.length > 1 && <span className="exam-thumb-pages">{pg.length}页</span>}
                        </button>
                        <div className="exam-paper-main">
                          <div className="exam-paper-fields">
                            <input
                              className="input exam-name-input"
                              value={p.student_name}
                              placeholder="学生姓名"
                              aria-label="学生姓名"
                              disabled={locked}
                              title={batch?.anonymous ? "匿名阅卷中，姓名已脱敏" : undefined}
                              onChange={(e) => setPapers((list) => list.map((x) => (x.id === p.id ? { ...x, student_name: e.target.value } : x)))}
                              onBlur={(e) => { if (!locked) void patchPaper(p, { student_name: e.target.value, student_no: p.student_no }) }}
                            />
                            <input
                              className="input exam-no-input"
                              value={p.student_no}
                              placeholder="学号（可选）"
                              aria-label="学号"
                              disabled={locked}
                              title={batch?.anonymous ? "匿名阅卷中，学号已隐藏" : undefined}
                              onChange={(e) => setPapers((list) => list.map((x) => (x.id === p.id ? { ...x, student_no: e.target.value } : x)))}
                              onBlur={(e) => { if (!locked) void patchPaper(p, { student_name: p.student_name, student_no: e.target.value }) }}
                            />
                            <span className={`badge ${meta.cls}`}>{meta.label}</span>
                          </div>
                          <div className="exam-paper-sub">
                            <span className="txt">{p.file_name}{pg.length > 1 ? ` · 共${pg.length}页` : ""}</span>
                            {p.status === "error" && <span className="exam-inline-err" title={p.error}>{p.error || statusText(p)}</span>}
                            {p.status === "done" && p.result?.reviewed && <span className="exam-inline-ok">已复核</span>}
                            {p.status === "done" && p.result?.special_status && <span className="exam-inline-err">{p.result.special_status === "absent" ? "缺考" : p.result.special_status === "deferred" ? "缓考" : "成绩无效"}</span>}
                            {p.status === "done" && p.result?.double_checked && <span className="exam-inline-ok">二次复核</span>}
                            {p.quality && (p.quality.warnings?.length || 0) > 0 && (
                              <span className={`exam-inline-warn exam-quality-pill ${p.quality.level}`} title={(p.quality.warnings || []).join("；")}>
                                <AlertTriangle size={12} /> 画质 {p.quality.score} · {qualityShortLabel(p.quality.warnings || [])}
                              </span>
                            )}
                          </div>
                        </div>
                        {p.status === "done" ? (
                          <div className="exam-paper-score">
                            <b>{fmtNum(p.total_score)}</b><span>/{fmtNum(batch.total_score)}</span>
                          </div>
                        ) : null}
                        <div className="exam-paper-acts">
                          <button type="button" className="btn small ghost" onClick={() => openDetail(p)}><Eye size={14} /> {p.status === "done" ? "复核" : "详情"}</button>
                          <button type="button" className="btn ghost small exam-icon-btn" onClick={() => void regradePaper(p)} disabled={hasRunning} title="重新批改这份" aria-label={`重新批改 ${p.student_name}`}><RefreshCw size={14} /></button>
                          <button type="button" className="btn ghost small exam-icon-btn" onClick={() => { setDeletePaperFiles(false); setDeletePaperTarget(p) }} disabled={hasRunning} title="移除这份答题卡" aria-label={`移除 ${p.student_name}`}><Trash2 size={14} /></button>
                        </div>
                      </div>
                    )
                  })}
                </div>
              )}
            </section>

            {/* 03 成绩 */}
            <section id="exam-results" className="card exam-card exam-results-card">
              <div className="exam-card-head">
                <div>
                  <div className="exam-kicker">STEP 03 · 出分</div>
                  <h3>班级成绩与逐题分析</h3>
                </div>
                <div className="exam-card-head-ops">
                  {doneCount > 0 && <button type="button" className="btn small ghost" onClick={() => openBatchScore()} disabled={hasRunning}><SlidersHorizontal size={14} /> 批量改分</button>}
                  <button type="button" className="btn small primary-outline" onClick={() => setSaveOpen(true)} disabled={papers.length === 0} title="下载成绩、工作簿和批注卷，或把报告/讲义/错题集存到资料库"><Download size={14} /> 导出 / 存到资料库</button>
                </div>
              </div>
              {exporting && (
                <div className="exam-export-progress" role="status">
                  <Loader2 size={14} className="exam-spin" />
                  <span>{exporting.label} {exporting.total > 1 ? `${exporting.done}/${exporting.total}` : ""}</span>
                  <div className="exam-bar"><i style={{ width: `${exporting.total > 0 ? Math.min(100, (exporting.done / exporting.total) * 100) : 0}%` }} /></div>
                </div>
              )}

              {doneCount === 0 ? (
                <div className="exam-results-empty">
                  <BarChart3 size={20} />
                  <span>{hasRunning ? "正在批改，出分后这里会自动生成班级统计与逐题分析。" : "完成批改后，这里会自动生成平均分、及格率、分数段和逐题得分率。"}</span>
                </div>
              ) : (
                <>
                  <div className="exam-stat-grid">
                    <div className="exam-stat"><span>有效出分</span><b>{report?.countable ?? doneCount}<small> / {papers.length} 人</small></b>{report && report.excluded > 0 && <em>已排除特殊状态 {report.excluded} 人</em>}</div>
                    <div className="exam-stat primary exam-stat-gauge">
                      <div><span>平均分</span><b>{fmtNum(report?.avg ?? stats.avg)}<small> / {fmtNum(batch.total_score)}</small></b></div>
                      <div className="exam-mini-gauge" style={{ background: `conic-gradient(#9a4d32 ${Math.max(0, Math.min(100, avgRate))}%, var(--line-soft) 0)` }} aria-label={`平均得分率 ${fmtNum(avgRate)}%`}>
                        <span>{fmtNum(avgRate)}%</span>
                      </div>
                    </div>
                    <div className="exam-stat"><span>最高 / 最低</span><b>{fmtNum(report?.max ?? stats.highest)}<small> / {fmtNum(report?.min ?? stats.lowest)}</small></b></div>
                    <div className="exam-stat"><span>及格率 <small className="muted">≥{(report?.pass_line ?? batch.pass_line ?? 60)}%</small></span><b>{fmtNum(report?.pass_rate ?? stats.passRate)}%</b></div>
                    <div className="exam-stat"><span>优秀率 <small className="muted">≥{(report?.excellent_line ?? batch.excellent_line ?? 85)}%</small></span><b>{fmtNum(report?.excellent_rate ?? stats.excellentRate)}%</b></div>
                    <div className="exam-stat"><span>中位数 / 标准差</span><b>{fmtNum(report?.median ?? 0)}<small> / ±{fmtNum(report?.std_dev ?? 0)}</small></b></div>
                  </div>

                  <div className="exam-analysis-grid">
                    <div className="exam-analysis-col">
                      <div className="exam-analysis-head"><h4>逐题得分率</h4><span className="exam-legend"><i className="low" />偏低 &lt;60%<i className="mid" />中等 60–79%<i className="high" />较好 ≥80%</span></div>
                      <div className="exam-qstats">
                        {stats.qstats.map((q) => {
                          const rateCls = q.rate < 60 ? "low" : q.rate < 80 ? "mid" : "high"
                          return (
                            <div key={q.id} className="exam-qstat-row">
                              <div className="exam-qstat-name"><b>第 {q.no} 题</b><span>{q.title || "未命名"}</span></div>
                              <div className={`exam-bar ${rateCls}`} aria-label={`得分率 ${fmtNum(q.rate)}%`}><i style={{ width: `${Math.max(0, Math.min(100, q.rate))}%` }} /></div>
                              <div className="exam-qstat-val">{fmtNum(q.avgScore)}/{fmtNum(q.max_score)} · {fmtNum(q.rate)}%{q.low > 0 && <em>{q.low} 份需复核</em>}</div>
                            </div>
                          )
                        })}
                      </div>
                    </div>
                    <div className="exam-analysis-col">
                      <h4>分数段分布</h4>
                      <div className="exam-dist">
                        {["<60%", "60–69%", "70–79%", "80–89%", "90–100%"].map((label, i) => {
                          const count = stats.buckets[i] || 0
                          const pct = doneCount ? (count / doneCount) * 100 : 0
                          return (
                            <div key={label} className="exam-dist-row">
                              <span>{label}</span>
                              <div className="exam-bar"><i style={{ width: `${pct}%` }} /></div>
                              <b>{count} 人</b>
                            </div>
                          )
                        })}
                      </div>
                      {gradeDistribution.some((g) => g.count > 0) && (
                        <div className="exam-grade-dist">
                          <h5>等级分布</h5>
                          <div className="exam-grade-grid">
                            {gradeDistribution.map((g) => (
                              <div key={g.grade} className={`exam-grade-cell grade-${g.grade.toLowerCase()}`}>
                                <span>{g.grade} 等</span><b>{g.count}</b><small>人</small>
                              </div>
                            ))}
                          </div>
                        </div>
                      )}
                      <div className="exam-reviewed-note">
                        <div className="exam-reviewed-headline">
                          <span>复核进度：<b>{reviewedCount}</b> / {doneCount}</span>
                          {reviewedCount < doneCount && <span className="small muted">点开学生成绩可以逐题改分并保存复核</span>}
                          {doneCount > 0 && reviewedCount === doneCount && <span className="exam-reviewed-done"><Check size={13} /> 全部复核完成</span>}
                        </div>
                        <div className="exam-progress exam-bar" aria-label={`复核进度 ${fmtNum(reviewRate)}%`}><i style={{ width: `${Math.max(0, Math.min(100, reviewRate))}%` }} /></div>
                      </div>
                    </div>
                  </div>

                  {report && (
                    <div className="exam-report-grid">
                      <div className="exam-report-card">
                        <h4>知识点掌握</h4>
                        {(report.knowledge || []).length === 0 ? <p className="small muted">题目还没有填写知识点；在「试卷设置」给题目补充知识点后，这里会按知识点汇总得分率。</p> : (
                          <div className="exam-know-list">
                            {(report.knowledge || []).map((k) => {
                              const cls = k.rate < 60 ? "low" : k.rate < 80 ? "mid" : "high"
                              return (
                                <div key={k.name} className="exam-know-row">
                                  <span title={`${k.question_count} 道题 · 满分 ${fmtNum(k.max_score)}`}>{k.name || "未标注"}</span>
                                  <div className={`exam-bar ${cls}`}><i style={{ width: `${Math.max(0, Math.min(100, k.rate))}%` }} /></div>
                                  <b>{fmtNum(k.rate)}%</b>
                                </div>
                              )
                            })}
                          </div>
                        )}
                      </div>
                      <div className="exam-report-card">
                        <h4>典型错误（按题）</h4>
                        {(report.typical_errors || []).length === 0 ? <p className="small muted">目前没有集中性错误记录；复核时填写评语会在下一版报告中沉淀。</p> : (
                          <ul className="exam-typical-list">
                            {(report.typical_errors || []).map((e, i) => (
                              <li key={i}><b>第 {e.no} 题 · {e.student_name}</b><span>{e.reason || e.evidence}</span></li>
                            ))}
                          </ul>
                        )}
                      </div>
                      <div className="exam-report-card">
                        <h4>报告说明</h4>
                        <ul className="exam-report-notes">
                          <li>统计口径：缺考、缓考、成绩无效不计入均分与得分率。</li>
                          <li>难度系数 = 该题平均得分率；区分度为前后 27% 学生得分率之差。</li>
                          <li>等级线：{activeBands.map((b) => `${b.label}≥${b.min_rate}%`).join(" · ")}</li>
                          <li>导出 XLSX 含：成绩总表、逐题明细、题目分析、班级报告、学生反馈 5 个工作表。</li>
                        </ul>
                      </div>
                    </div>
                  )}

                  <div className="exam-table-tools">
                    <h4>学生成绩</h4>
                    <div className="exam-seg" role="tablist" aria-label="筛选学生成绩">
                      <button type="button" role="tab" aria-selected={paperFilter === "all"} className={paperFilter === "all" ? "active" : ""} onClick={() => setPaperFilter("all")}>全部 {papers.length}</button>
                      <button type="button" role="tab" aria-selected={paperFilter === "review"} className={paperFilter === "review" ? "active" : ""} onClick={() => setPaperFilter("review")}>只看需复核 {flaggedCount}</button>
                    </div>
                  </div>
                  <div className="exam-table-wrap">
                    <table className="exam-table">
                      <thead>
                        <tr><th>排名</th><th>学生</th><th>总分</th><th>得分率</th><th>等级</th><th>状态</th><th /></tr>
                      </thead>
                      <tbody>
                        {tablePapers.length === 0 && (
                          <tr><td colSpan={7} className="exam-table-empty">没有需要重点复核的试卷；其他已批改试卷可以直接在「全部」里查看。</td></tr>
                        )}
                        {[...tablePapers].sort((a, b) => {
                          const ad = a.status === "done" ? 1 : 0, bd = b.status === "done" ? 1 : 0
                          if (ad !== bd) return bd - ad
                          if (ad && bd) return b.total_score - a.total_score
                          return a.created_at - b.created_at
                        }).map((p) => {
                          const doneList = papers.filter((x) => x.status === "done" && !x.result?.special_status).sort((a, b) => b.total_score - a.total_score)
                          const rank = p.status === "done" && !p.result?.special_status ? doneList.findIndex((x) => x.id === p.id) + 1 : 0
                          const meta = statusMeta(p)
                          const rate = batch.total_score > 0 ? (p.total_score / batch.total_score) * 100 : 0
                          return (
                            <tr key={p.id} onClick={() => openDetail(p)} className="exam-table-row">
                              <td className="exam-rank">{rank || "—"}</td>
                              <td><b>{p.student_name || "未命名"}</b>{p.student_no && <small>{p.student_no}</small>}</td>
                              <td className="exam-score-cell">{p.status === "done" ? <><b>{fmtNum(p.total_score)}</b><small>/{fmtNum(batch.total_score)}</small></> : <span className="muted">—</span>}</td>
                              <td>{p.status === "done" ? `${fmtNum(rate)}%` : <span className="muted">—</span>}</td>
                              <td>{p.status === "done" && p.result?.grade ? <span className={`exam-grade-badge grade-${p.result.grade.toLowerCase()}`}>{p.result.grade}</span> : <span className="muted">—</span>}</td>
                              <td><span className={`badge ${meta.cls}`}>{meta.label}</span></td>
                              <td className="exam-row-act"><button type="button" className="btn small ghost" onClick={(e) => { e.stopPropagation(); openDetail(p) }}>{p.status === "done" ? (p.result?.reviewed ? "查看" : "复核") : "详情"}</button></td>
                            </tr>
                          )
                        })}
                      </tbody>
                    </table>
                  </div>
                </>
              )}
            </section>
          </>
        )}
      </div>

      {/* 新建任务弹窗 */}
      {newOpen && (
        <div className="exam-modal-mask" onClick={() => !creating && setNewOpen(false)}>
          <div ref={newModalRef} className="exam-modal" role="dialog" aria-modal="true" aria-label="新建批改任务" onClick={(e) => e.stopPropagation()}>
            <div className="exam-modal-head">
              <div><div className="exam-kicker">新建批改任务</div><h3>这次批改什么试卷？</h3></div>
              <button type="button" className="btn ghost small exam-icon-btn" onClick={() => setNewOpen(false)} aria-label="关闭"><X size={16} /></button>
            </div>
            <div className="exam-modal-body">
              <div className="exam-intent-box">
                <label className="exam-field">
                  <span><Sparkles size={13} /> 一句话说需求（AI 自动识别）</span>
                  <textarea
                    className="input"
                    rows={2}
                    autoFocus
                    value={intentText}
                    placeholder="例如：帮我改高一数学期中试卷，按中考标准，步骤分严格一点，计算题漏单位扣 1 分"
                    onChange={(e) => setIntentText(e.target.value)}
                    onKeyDown={(e) => { if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) void parseIntent() }}
                  />
                </label>
                <div className="exam-intent-actions">
                  <span className="small muted">会识别考试名称、学科年级、批改规则和你的补充要求</span>
                  <button type="button" className="btn small" onClick={() => void parseIntent()} disabled={intentBusy || !intentText.trim()}>
                    {intentBusy ? <><Loader2 size={14} className="exam-spin" /> 识别中…</> : <><Sparkles size={14} /> 识别要求</>}
                  </button>
                </div>
                {intentInfo && <div className="exam-intent-result" role="status"><Check size={14} /> {intentInfo}</div>}
                {intentMissing.filter((x) => x !== "班级").length > 0 && (
                  <div className="exam-intent-missing"><Info size={14} /> 还需要补充：{intentMissing.filter((x) => x !== "班级").join("、")}。可以直接在下方字段补全，或再描述一句让 AI 识别。</div>
                )}
              </div>
              <label className="exam-field"><span>考试名称</span><input className="input" value={newDraft.title} placeholder="例如：高一数学 · 期中测验" onChange={(e) => setNewDraft({ ...newDraft, title: e.target.value })} /></label>
              <div className="exam-modal-grid">
                <label className="exam-field"><span>学科</span><input className="input" value={newDraft.subject} placeholder="数学" onChange={(e) => setNewDraft({ ...newDraft, subject: e.target.value })} /></label>
                <label className="exam-field"><span>年级</span><input className="input" value={newDraft.grade} placeholder="高一" onChange={(e) => setNewDraft({ ...newDraft, grade: e.target.value })} /></label>
                <label className="exam-field"><span>班级</span><input className="input" value={newDraft.class_name} placeholder="1 班" onChange={(e) => setNewDraft({ ...newDraft, class_name: e.target.value })} /></label>
              </div>
              <div className="exam-modal-grid exam-modal-grid-2">
                <label className="exam-field"><span>批改规则</span>
                  <select className="input" value={newDraft.preset} onChange={(e) => setNewDraft({ ...newDraft, preset: e.target.value })}>
                    {presets.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                  </select>
                </label>
                <label className="exam-field"><span>学科批改模板{intentTemplate && intentTemplate !== "general" ? "（AI 推荐）" : ""}</span>
                  <select className="input" value={newDraft.subject_template || "general"} onChange={(e) => { const id = e.target.value; const tpl = templates.find((t) => t.id === id); setNewDraft({ ...newDraft, subject_template: id, instructions: newDraft.instructions.trim() ? newDraft.instructions : (tpl?.instructions || newDraft.instructions) }) }}>
                    {templates.map((t) => <option key={t.id} value={t.id}>{t.name}{t.subject ? ` · ${t.subject}` : ""}</option>)}
                  </select>
                </label>
              </div>
              <label className="exam-field"><span>补充要求（可选）</span><input className="input" value={newDraft.instructions} placeholder="例如：作文按三档评分；计算题漏写单位扣 1 分" onChange={(e) => setNewDraft({ ...newDraft, instructions: e.target.value })} /></label>
              <div className="exam-modal-tip">{presets.find((p) => p.id === newDraft.preset)?.desc || "未说明规则时默认按标准考试评分。"} 创建后可以上传试卷/答案照片或 PDF 自动识别题目，再上传学生答题卡。</div>
              {newErr && <div className="exam-inline-alert"><AlertTriangle size={14} /> {newErr}</div>}
            </div>
            <div className="exam-modal-foot">
              <button type="button" className="btn ghost" onClick={() => setNewOpen(false)} disabled={creating}>取消</button>
              <div className="row">
                <button type="button" className="btn ghost" onClick={() => void createBatch(true)} disabled={creating}>用示例试卷创建</button>
                <button type="button" className="btn primary" onClick={() => void createBatch(false)} disabled={creating}>{creating ? <><Loader2 size={15} className="exam-spin" /> 创建中…</> : "创建任务"}</button>
              </div>
            </div>
          </div>
        </div>
      )}

      {/* 试卷详情 / 复核抽屉 */}
      {detailPaper && batch && (
        <div className="exam-drawer-mask" onClick={() => setDetailId("")}>
          <aside ref={detailRef} className="exam-drawer" role="dialog" aria-modal="true" aria-label="试卷批改详情" onClick={(e) => e.stopPropagation()}>
            <header className="exam-drawer-head">
              <div className="exam-drawer-title">
                <div className="exam-kicker">{batch.title}</div>
                <h3>{detailPaper.student_name || "未命名学生"} <span className={`badge ${statusMeta(detailPaper).cls}`}>{statusMeta(detailPaper).label}</span></h3>
                <span className="small muted">{detailPaper.student_no ? `学号 ${detailPaper.student_no} · ` : ""}{detailPaper.file_name}</span>
              </div>
              <div className="exam-drawer-head-ops">
                <div className="exam-detail-nav" role="group" aria-label="切换试卷">
                  <button type="button" className="btn ghost small exam-icon-btn" onClick={() => stepPaper(-1)} title="上一份（← / K）" aria-label="上一份试卷" disabled={papers.length <= 1}><ChevronLeft size={16} /></button>
                  <span className="exam-detail-pos">{papers.findIndex((p) => p.id === detailPaper.id) + 1}/{papers.length}</span>
                  <button type="button" className="btn ghost small exam-icon-btn" onClick={() => stepPaper(1)} title="下一份（→ / J）" aria-label="下一份试卷" disabled={papers.length <= 1}><ChevronRight size={16} /></button>
                </div>
                {detailPaper.status === "done" && <button type="button" className="btn small ghost" onClick={() => void openArchive(detailPaper)} title="查看该学生历次考试与知识点变化"><GraduationCap size={14} /> 学习档案</button>}
                {detailPaper.status === "done" && <button type="button" className="btn small ghost" onClick={() => void regradePaper(detailPaper)}><RefreshCw size={14} /> 重新批改</button>}
                <button type="button" className="btn ghost small exam-icon-btn" onClick={() => setDetailId("")} aria-label="关闭详情"><X size={17} /></button>
              </div>
            </header>

            <div className="exam-drawer-body">
              <div className="exam-source-pane">
                <div className="exam-pane-title"><span><ImageIcon size={14} /> 答题卡整卷{detailPages.length > 1 ? ` · 第 ${safePage + 1}/${detailPages.length} 页` : ""}</span><a href={`/api/files/${encodeURIComponent(activeFileId)}?inline=1`} target="_blank" rel="noreferrer" className="small">未处理原图</a></div>
                {detailPaper.quality && (
                  <div className={`exam-quality-card ${detailPaper.quality.level}`} title="系统在送交模型前自动校正图片方向、对比度与倾斜，并按清晰度/反光/分辨率评分">
                    <span className="exam-quality-head">画质评分 <b>{detailPaper.quality.score}</b> · {detailPaper.quality.level === "good" ? "清晰" : detailPaper.quality.level === "fair" ? "一般" : "偏差"}{detailPaper.quality.pages?.some((x) => x.corrected || x.cropped) ? " · 已自动校正" : ""}</span>
                    {(detailPaper.quality.warnings || []).length > 0 && <span className="exam-quality-warns">{detailPaper.quality.warnings!.join("；")}</span>}
                  </div>
                )}
                {detailPages.length > 0 && (
                  <>
                    <div className="exam-source-tools">
                      <div className="exam-tool-group">
                        <button type="button" className="exam-tool-btn" title="缩小" aria-label="缩小原卷" onClick={() => setViewZoom((z) => Math.max(0.5, Math.round((z - 0.15) * 100) / 100))} disabled={viewZoom <= 0.5}><ZoomOut size={15} /></button>
                        <span className="exam-zoom-val">{Math.round(viewZoom * 100)}%</span>
                        <button type="button" className="exam-tool-btn" title="放大" aria-label="放大原卷" onClick={() => setViewZoom((z) => Math.min(3, Math.round((z + 0.15) * 100) / 100))} disabled={viewZoom >= 3}><ZoomIn size={15} /></button>
                        <button type="button" className="exam-tool-btn" title="旋转 90°" aria-label="旋转原卷" onClick={() => { cancelDrawing(); setViewRotate((r) => (r + 90) % 360) }}><RotateCw size={15} /></button>
                        <button type="button" className="exam-tool-btn" title="重置缩放与旋转" aria-label="重置视图" onClick={() => { setViewZoom(1); setViewRotate(0); cancelDrawing() }}><RefreshCw size={14} /></button>
                      </div>
                      {detailPages.length > 1 && (
                        <div className="exam-tool-group">
                          <button type="button" className="exam-tool-btn" title="上一页" aria-label="上一页" onClick={() => goPage(safePage - 1)} disabled={safePage <= 0}><ChevronLeft size={15} /></button>
                          <span className="exam-zoom-val">{safePage + 1} / {detailPages.length}</span>
                          <button type="button" className="exam-tool-btn" title="下一页" aria-label="下一页" onClick={() => goPage(safePage + 1)} disabled={safePage >= detailPages.length - 1}><ChevronRight size={15} /></button>
                        </div>
                      )}
                    </div>
                    {detailPages.length > 1 && (
                      <div className="exam-page-tabs" role="tablist" aria-label="试卷页面">
                        {detailPages.map((pg, i) => (
                          <button key={pg.file_id + i} type="button" role="tab" aria-selected={i === safePage} className={i === safePage ? "active" : ""} onClick={() => goPage(i)}>第 {i + 1} 页</button>
                        ))}
                      </div>
                    )}
                    {isImageFile(activeFileName) && detailPaper.result && (
                      <>
                        <div className={`exam-annot-help ${drawingItemId || annotTool !== "select" ? "drawing" : ""} ${drawingItemId && drawPurpose === "crop" ? "crop-grade" : ""}`}>
                          <span className="exam-annot-count"><Layers size={13} /> 已标框 {boxedCount}/{detailItems.length} 题 · 批注 {annotations.length} 条</span>
                          {drawingItemId ? (
                            <span className="exam-annot-drawhint">
                              {drawPurpose === "crop"
                                ? <>正在为第 {detailItems.find((it) => it.question_id === drawingItemId)?.no || ""} 题框选作答区：在卷面上拖出一个框，松手后 AI 只批这一题</>
                                : <>正在为第 {detailItems.find((it) => it.question_id === drawingItemId)?.no || ""} 题框选：在卷面上拖出一个框</>}
                              <button type="button" className="exam-annot-cancel" onClick={() => { cancelDrawing() }}>取消</button>
                            </span>
                          ) : annotTool === "select" && (annotationsDirty || bboxDirty) ? (
                            <span className="exam-annot-dirty">{bboxDirty && annotationsDirty ? "题框和批注已调整" : bboxDirty ? "题框已调整" : "批注已调整"}，点右上角「保存复核」后落库</span>
                          ) : annotTool === "select" ? (
                            <span className="exam-annot-tip">{boxedCount === 0 ? "没有题框时可点右侧题目「手动框选」" : "点框看题，拖框移动"}；选红勾 / 红叉 / 文字 / 画笔可直接在卷面上批注</span>
                          ) : (
                            <span className="exam-annot-drawhint">
                              {annotTool === "check" ? "在卷面上点一下放红勾" : annotTool === "cross" ? "在卷面上点一下放红叉" : annotTool === "text" ? "在卷面上点一下输入文字批注" : "按住拖动书写红笔批注"}
                              <button type="button" className="exam-annot-cancel" onClick={() => chooseAnnotTool("select")}>完成</button>
                            </span>
                          )}
                        </div>
                        <div className="exam-annot-toolbar" role="toolbar" aria-label="整卷红笔批注工具">
                          <div className="exam-anno-tool-group">
                            <button type="button" className={`exam-anno-tool ${annotTool === "select" ? "on" : ""}`} onClick={() => chooseAnnotTool("select")} title="选择、拖动或删除已有批注">选择</button>
                            <button type="button" className={`exam-anno-tool ${annotTool === "check" ? "on" : ""}`} onClick={() => chooseAnnotTool("check")} title="在卷面上点一下放红勾">✓ 红勾</button>
                            <button type="button" className={`exam-anno-tool ${annotTool === "cross" ? "on" : ""}`} onClick={() => chooseAnnotTool("cross")} title="在卷面上点一下放红叉">✕ 红叉</button>
                            <button type="button" className={`exam-anno-tool ${annotTool === "text" ? "on" : ""}`} onClick={() => chooseAnnotTool("text")} title="在卷面上添加文字批注">文字</button>
                            <button type="button" className={`exam-anno-tool ${annotTool === "ink" ? "on" : ""}`} onClick={() => chooseAnnotTool("ink")} title="按住拖动写红笔批注">画笔</button>
                          </div>
                          <div className="exam-anno-color-group" role="group" aria-label="批注颜色">
                            {ANNOT_COLORS.map((c) => (
                              <button key={c.id} type="button" className={`exam-anno-color color-${c.id} ${annotColor === c.id ? "on" : ""}`} onClick={() => setAnnotColor(c.id)} title={`${c.label}色批注`} aria-label={`${c.label}色批注`} />
                            ))}
                          </div>
                          <div className="exam-anno-tool-group">
                            <button type="button" className="exam-anno-tool danger" onClick={deleteSelectedAnno} disabled={!selectedAnno} title="删除选中的批注">删除所选</button>
                          </div>
                          <div className="exam-anno-tool-group exam-anno-export-group">
                            <button type="button" className="exam-anno-tool" onClick={() => void exportCurrentPagePNG()} disabled={!!exporting} title="把当前页原图、题框、分数和批注合成为 PNG">本页 PNG</button>
                            <button type="button" className="exam-anno-tool primary" onClick={() => void exportPaperPDF(detailPaper, annotations, exportScoreOf)} disabled={!!exporting} title="导出这份试卷全部页面的带批注 PDF">整卷 PDF</button>
                          </div>
                        </div>
                      </>
                    )}
                    <div className="exam-source-stage">
                      {isImageFile(activeFileName) ? (
                        <div className="exam-sheet-shell">
                          <div
                            ref={sheetRef}
                            className={`exam-sheet ${drawingItemId ? "drawing" : ""} ${drawingItemId && drawPurpose === "crop" ? "crop-grading" : ""} ${annotTool !== "select" ? "annotating" : ""}`}
                            style={{ transform: `scale(${viewZoom}) rotate(${viewRotate}deg)` }}
                          >
                            <img
                              className="exam-sheet-img"
                              src={detailPaper.result?.vision ? `/api/specialties/exam-grader/papers/${encodeURIComponent(detailPaper.id)}/pages/${safePage}/image` : `/api/files/${encodeURIComponent(activeFileId)}?inline=1`}
                              alt={`${detailPaper.student_name} 的答题卡`}
                              draggable={false}
                            />
                            {detailPaper.result && (
                              <svg className="exam-annot-layer" viewBox="0 0 1000 1000" preserveAspectRatio="none" aria-label="题目作答区域与红笔批注层">
                                {pageBoxItems.map((it) => {
                                  const be = bboxEdits[it.question_id]
                                  if (!be || be.bbox.length !== 4) return null
                                  const [x1, y1, x2, y2] = be.bbox
                                  const sel = selectedItemId === it.question_id
                                  const tone = examScoreTone(liveItemScore(it), it.max_score)
                                  const corners: Array<[string, number, number]> = [
                                    ["nw", x1, y1], ["ne", x2, y1], ["sw", x1, y2], ["se", x2, y2],
                                  ]
                                  return (
                                    <g key={`box-${it.question_id}`}>
                                      <rect
                                        x={x1} y={y1} width={Math.max(2, x2 - x1)} height={Math.max(2, y2 - y1)}
                                        rx={6} ry={6}
                                        className={`exam-bbox ${tone} ${sel ? "selected" : ""}`}
                                        vectorEffect="non-scaling-stroke"
                                        data-qid={it.question_id}
                                        onPointerDown={(e) => onBoxPointerDown(e, it.question_id, "move")}
                                        onClick={(e) => { e.stopPropagation(); focusItemCard(it.question_id) }}
                                      />
                                      {sel && corners.map(([mode, cx, cy]) => (
                                        <g key={`${it.question_id}-${mode}`}>
                                          <circle
                                            cx={cx} cy={cy} r={26}
                                            className="exam-bbox-handle-hit"
                                            data-handle={mode}
                                            data-qid={it.question_id}
                                            onPointerDown={(e) => onBoxPointerDown(e, it.question_id, mode)}
                                          />
                                          <circle cx={cx} cy={cy} r={10} className="exam-bbox-handle-dot" vectorEffect="non-scaling-stroke" />
                                        </g>
                                      ))}
                                    </g>
                                  )
                                })}
                                {pageAnnos.map((an) => {
                                  const hex = an.color === "amber" ? "#d97706" : an.color === "blue" ? "#2563eb" : an.color === "green" ? "#16a34a" : "#dc2626"
                                  const sel = selectedAnnoId === an.id
                                  const x = Number(an.x) || 0
                                  const y = Number(an.y) || 0
                                  if (an.type === "ink") {
                                    const pts = (an.points || []).reduce<string[]>((acc, v, i) => {
                                      if (i % 2 === 0) acc.push(`${Math.round(v)},${Math.round(an.points![i + 1] ?? v)}`)
                                      return acc
                                    }, []).join(" ")
                                    const n = an.points?.length || 0
                                    const lx = n >= 2 ? Number(an.points![n - 2]) : 20
                                    const ly = n >= 2 ? Number(an.points![n - 1]) : 20
                                    return (
                                      <g key={an.id} className={`exam-anno ${sel ? "selected" : ""} ${annotTool === "select" ? "pick" : ""}`} onPointerDown={(e) => onAnnoPointerDown(e, an)}>
                                        {annotTool === "select" && !!pts && <polyline points={pts} fill="none" stroke="transparent" strokeWidth={40} strokeLinecap="round" strokeLinejoin="round" />}
                                        <polyline points={pts} fill="none" stroke={hex} strokeWidth={8} strokeLinecap="round" strokeLinejoin="round" />
                                        {sel && (
                                          <g className="exam-anno-del" transform={`translate(${clampNum(lx + 34, 24, 976)} ${clampNum(ly - 34, 24, 976)})`} onPointerDown={(e) => { e.preventDefault(); e.stopPropagation(); deleteAnno(an.id) }}>
                                            <circle r={32} /><path d="M -10 -10 L 10 10 M 10 -10 L -10 10" />
                                          </g>
                                        )}
                                      </g>
                                    )
                                  }
                                  if (an.type === "text") {
                                    const lines = splitAnnoLines(an.text || "输入批注…", 14)
                                    const w = Math.max(110, Math.max(...lines.map((l) => Array.from(l).length), 4) * 32 + 26)
                                    const h = lines.length * 40 + 18
                                    return (
                                      <g key={an.id} className={`exam-anno exam-anno-text ${sel ? "selected" : ""} ${annotTool === "select" ? "pick" : ""}`} transform={`translate(${x} ${y})`} onPointerDown={(e) => onAnnoPointerDown(e, an)} onDoubleClick={(e) => { if (annotTool === "select") { e.stopPropagation(); setSelectedAnnoId(an.id); setEditingAnnoId(an.id); setAnnotTool("select") } }}>
                                        <rect x={0} y={0} width={w} height={h} rx={7} ry={7} className="exam-anno-text-bg" stroke={hex} />
                                        {lines.map((line, i) => (
                                          <text key={i} x={13} y={36 + i * 40} fontSize={32} fill={hex} className="exam-anno-text-svg">{line}</text>
                                        ))}
                                        {sel && <rect x={-5} y={-5} width={w + 10} height={h + 10} rx={9} ry={9} className="exam-anno-ring" vectorEffect="non-scaling-stroke" />}
                                        {sel && (
                                          <g className="exam-anno-del" transform={`translate(${clampNum(w, 24, 976)} ${clampNum(-18, 24, 976)})`} onPointerDown={(e) => { e.preventDefault(); e.stopPropagation(); deleteAnno(an.id) }}>
                                            <circle r={32} /><path d="M -10 -10 L 10 10 M 10 -10 L -10 10" />
                                          </g>
                                        )}
                                      </g>
                                    )
                                  }
                                  const isCheck = an.type === "check"
                                  const path = isCheck ? `M ${x - 34} ${y - 2} L ${x - 9} ${y + 26} L ${x + 40} ${y - 32}` : `M ${x - 30} ${y - 30} L ${x + 30} ${y + 30} M ${x + 30} ${y - 30} L ${x - 30} ${y + 30}`
                                  return (
                                    <g key={an.id} className={`exam-anno exam-anno-stamp ${sel ? "selected" : ""} ${annotTool === "select" ? "pick" : ""}`} onPointerDown={(e) => onAnnoPointerDown(e, an)}>
                                      {annotTool === "select" && <circle cx={x} cy={y} r={46} fill="transparent" />}
                                      <path d={path} fill="none" stroke={hex} strokeWidth={9} strokeLinecap="round" strokeLinejoin="round" />
                                      {sel && <circle cx={x} cy={y} r={52} className="exam-anno-ring" vectorEffect="non-scaling-stroke" />}
                                      {sel && (
                                        <g className="exam-anno-del" transform={`translate(${clampNum(x + 42, 24, 976)} ${clampNum(y - 42, 24, 976)})`} onPointerDown={(e) => { e.preventDefault(); e.stopPropagation(); deleteAnno(an.id) }}>
                                          <circle r={32} /><path d="M -10 -10 L 10 10 M 10 -10 L -10 10" />
                                        </g>
                                      )}
                                    </g>
                                  )
                                })}
                                {drawPreview && (
                                  <rect
                                    x={drawPreview[0]} y={drawPreview[1]}
                                    width={Math.max(1, drawPreview[2] - drawPreview[0])}
                                    height={Math.max(1, drawPreview[3] - drawPreview[1])}
                                    rx={6} ry={6}
                                    className={`exam-bbox-draft ${drawPurpose === "crop" ? "crop-grade" : ""}`}
                                    vectorEffect="non-scaling-stroke"
                                  />
                                )}
                                {drawingItemId ? (
                                  <rect
                                    x={0} y={0} width={1000} height={1000}
                                    className="exam-draw-surface"
                                    onPointerDown={onDrawPointerDown}
                                  />
                                ) : (annotTool !== "select" && !editingAnnoId) ? (
                                  <rect
                                    x={0} y={0} width={1000} height={1000}
                                    className="exam-anno-surface"
                                    data-tool={annotTool}
                                    onPointerDown={onAnnoSurfacePointerDown}
                                  />
                                ) : null}
                              </svg>
                            )}
                            {editingAnno && (
                              <input
                                ref={annoInputRef}
                                className="exam-anno-text-input"
                                style={{ left: `${clampNum((Number(editingAnno.x) || 0) / 10, 0, 52)}%`, top: `${clampNum((Number(editingAnno.y) || 0) / 10, 0, 90)}%` }}
                                value={editingAnno.text || ""}
                                placeholder="输入批注，回车保存"
                                maxLength={120}
                                onChange={(e) => updateAnnoText(editingAnno.id, e.target.value)}
                                onBlur={() => commitAnnoText()}
                                onPointerDown={(e) => e.stopPropagation()}
                                onKeyDown={(e) => {
                                  e.stopPropagation()
                                  if (e.key === "Enter") { e.preventDefault(); commitAnnoText() }
                                  if (e.key === "Escape") { e.preventDefault(); deleteAnno(editingAnno.id); setAnnotTool("select") }
                                }}
                              />
                            )}
                            {detailPaper.result?.vision && pageBoxItems.map((it) => {
                              const be = bboxEdits[it.question_id]
                              if (!be || be.bbox.length !== 4) return null
                              const [x1, y1] = be.bbox
                              const sel = selectedItemId === it.question_id
                              const tone = examScoreTone(liveItemScore(it), it.max_score)
                              const inside = y1 < 45
                              return (
                                <button
                                  key={`badge-${it.question_id}`}
                                  type="button"
                                  className={`exam-bbox-badge ${tone} ${sel ? "selected" : ""} ${inside ? "inside" : ""}`}
                                  style={{ left: `${x1 / 10}%`, top: `${y1 / 10}%` }}
                                  onPointerDown={(e) => e.stopPropagation()}
                                  onClick={(e) => { e.stopPropagation(); focusItemCard(it.question_id) }}
                                >
                                  {it.no || "题"} · {fmtNum(liveItemScore(it))}/{fmtNum(it.max_score)}
                                </button>
                              )
                            })}
                          </div>
                          {detailPaper.result?.vision && detailPaper.quality?.pages?.some((x) => x.corrected || x.cropped) && (
                            <span className="exam-sheet-note">题框与分数对应批改时自动校正后的整页，未改动原图</span>
                          )}
                        </div>
                      ) : activeIsPdf ? (
                        <iframe className="exam-source-pdf" src={`/api/files/${encodeURIComponent(activeFileId)}?inline=1`} title="答题卡 PDF" />
                      ) : (
                        <div className="exam-source-doc"><FileText size={28} /><b>{activeFileName}</b><span className="small muted">已按上传时抽取的文字批改，可在右侧查看识别文本。</span></div>
                      )}
                    </div>
                  </>
                )}
              </div>

              <div className="exam-review-pane">
                {(detailPaper.status === "pending" || detailPaper.status === "ocr" || detailPaper.status === "grading") ? (
                  <div className="exam-detail-wait">
                    <span className="spinner" aria-hidden="true" />
                    <b>{statusText(detailPaper)}</b>
                    <span className="small muted">可以关闭抽屉，后台会继续批改；完成后回来就能看到分数。</span>
                  </div>
                ) : detailPaper.status === "error" ? (
                  <div className="exam-detail-error">
                    <div className="exam-alert-box danger"><AlertTriangle size={16} /><div><b>这份试卷批改失败</b><p>{detailPaper.error || "请稍后重试"}</p></div></div>
                    <label className="exam-field"><span>手动填写 / 粘贴识别文本（可选）</span><textarea className="input" rows={7} value={ocrDraft} placeholder="如果图片无法识别，可以在这里手动录入学生的作答内容，再重新批改。" onChange={(e) => setOcrDraft(e.target.value)} /></label>
                    <div className="row">
                      <button type="button" className="btn primary" onClick={() => void regradePaper(detailPaper, ocrDraft.trim() ? { ocr_text: ocrDraft } : { redo_ocr: true })}><RefreshCw size={15} /> {ocrDraft.trim() ? "用这份文字重新批改" : "重新批改"}</button>
                    </div>
                  </div>
                ) : detailPaper.result ? (
                  <>
                    <div className="exam-score-hero">
                      <div>
                        <div className="exam-score-big"><b>{fmtNum(editTotal)}</b><span>/ {fmtNum(batch.total_score)}</span></div>
                        <div className="exam-score-meta">
                          {detailPaper.result.grade && <span className={`exam-grade-badge grade-${detailPaper.result.grade.toLowerCase()}`}>等级 {detailPaper.result.grade}</span>}
                          <span>得分率 {fmtNum(batch.total_score > 0 ? (editTotal / batch.total_score) * 100 : 0)}%</span>
                          <span title="AI 对这份批改结果的把握程度，越低越建议人工复核">AI 把握度 {fmtNum(detailPaper.result.confidence * 100, 0)}%</span>
                          {detailPaper.result.vision && <span className="exam-vision-pill"><Eye size={12} /> 原图直批</span>}
                          {detailPaper.result.double_checked && <span className="exam-reviewed-pill"><Check size={12} /> 低置信二次复核</span>}
                          {detailPaper.result.reviewed && <span className="exam-reviewed-pill"><Check size={12} /> 老师已复核</span>}
                          {Number(adjustScore) !== 0 && <span className="exam-adjust-pill">调整分 {Number(adjustScore) > 0 ? "+" : ""}{fmtNum(Number(adjustScore))}</span>}
                        </div>
                      </div>
                      {!detailPaper.result.reviewed && (detailPaper.result.flags?.length || 0) > 0 && (
                        <span className="badge warn">有 {detailPaper.result.flags!.length} 处建议复核</span>
                      )}
                    </div>

                    {!detailPaper.result.reviewed && (detailPaper.result.flags?.length || 0) > 0 && (
                      <div className="exam-alert-box warn">
                        <AlertTriangle size={15} />
                        <div><b>建议重点复核</b><ul>{detailPaper.result.flags!.map((f, i) => <li key={i}>{f}</li>)}</ul></div>
                      </div>
                    )}

                    {imagePageActive && (
                      <section className="exam-crop-panel" id="exam-crop-panel" aria-label="单题框选打分">
                        <div className="exam-crop-head">
                          <div>
                            <div className="exam-crop-kicker"><Layers size={14} /> 单题框选打分</div>
                            <p>选好题 → 在左侧框出作答区，松手只批这一题；切下一题会自动换成下一题的标准。</p>
                          </div>
                          <button type="button" className="btn small primary exam-crop-start" onClick={() => { if (cropItem) startCropDrawing(cropItem) }} disabled={!cropItem || !!cropBusyId}>
                            {cropBusyId ? <><Loader2 size={14} className="exam-spin" /> AI 打分中…</> : <><Layers size={14} /> 框选本题并打分</>}
                          </button>
                        </div>
                        <div className="exam-crop-select-row">
                          <label className="exam-crop-select">
                            <span>当前题</span>
                            <select className="input" aria-label="选择要框选打分的题目" value={selectedItemId} onChange={(e) => selectCropItem(e.target.value)}>
                              {detailItems.map((it) => <option key={it.question_id} value={it.question_id}>第 {it.no} 题 · {fmtNum(liveItemScore(it))}/{fmtNum(it.max_score)} 分{bboxEdits[it.question_id]?.bbox?.length === 4 ? " · 已框选" : ""}</option>)}
                            </select>
                          </label>
                          <button type="button" className="btn small exam-crop-next" onClick={nextCropItem} title="切到下一题，自动沿用下一题的答案与给分标准">下一题 <ArrowRight size={14} /></button>
                          <span className={`exam-crop-status ${cropBusyId ? "busy" : cropLast ? "done" : ""}`} role="status">
                            {cropBusyId === cropItem?.question_id ? <><Loader2 size={13} className="exam-spin" /> AI 正在看框选区域打分…</> : cropLast ? <><Check size={13} /> {cropLast}</> : "点右上角按钮后在卷面上拖框"}
                          </span>
                        </div>
                        <div className={`exam-crop-stdbar ${cropStdDirty ? "dirty" : ""}`}>
                          <div className="exam-crop-stdtext">
                            <span className="exam-crop-stdlabel">当前标准{cropStdDirty ? " · 已修改（未保存）" : ""}</span>
                            <p>
                              <b>答案</b>{cropAnswer.trim() ? truncateText(cropAnswer.trim(), 56) : "未填写"}
                              <em>·</em>
                              <b>给分</b>{cropRubric.trim() ? truncateText(cropRubric.trim(), 56) : "未填写"}
                            </p>
                          </div>
                          <button type="button" className="btn small ghost exam-crop-std-toggle" onClick={() => setCropStdOpen((v) => !v)} aria-expanded={cropStdOpen}>
                            {cropStdOpen ? <><ChevronUp size={14} /> 收起</> : <><ChevronDown size={14} /> 改答案 / 给分标准</>}
                          </button>
                        </div>
                        {cropStdOpen && (
                          <>
                            <div className="exam-crop-fields">
                              <label className="exam-field exam-crop-title"><span>题目名称（可选）</span><input className="input" value={cropTitle} placeholder="例如：第 3 题 解答题" onChange={(e) => setCropTitle(e.target.value)} /></label>
                              <label className="exam-field exam-crop-max"><span>本题满分</span><input className="input" type="number" min={0} step={0.5} value={cropMax} onChange={(e) => setCropMax(e.target.value)} /></label>
                              <label className="exam-field exam-crop-answer"><span>标准答案</span><textarea className="input" rows={3} value={cropAnswer} placeholder="这道题的标准答案或关键步骤" onChange={(e) => setCropAnswer(e.target.value)} /></label>
                              <label className="exam-field exam-crop-rubric"><span>给分标准 / 评分细则</span><textarea className="input" rows={3} value={cropRubric} placeholder="例如：列式 4 分 / 过程 4 分 / 结果 2 分" onChange={(e) => setCropRubric(e.target.value)} /></label>
                            </div>
                            <div className="exam-crop-foot">
                              <button type="button" className="btn small primary-outline" onClick={() => void saveCropStandard()} disabled={cropSaving || !selectedItemId || !!cropBusyId}>
                                {cropSaving ? <><Loader2 size={14} className="exam-spin" /> 保存中…</> : <><Save size={14} /> 保存答案与给分标准</>}
                              </button>
                              <button type="button" className="btn small ghost" onClick={() => { setDetailId(""); askAutoExtract() }} disabled={extracting || hasRunning}><FileSearch size={14} /> 上传给分模板</button>
                              <span className="small muted">不单独保存、直接框选打分时也会按上面的修改执行。</span>
                            </div>
                          </>
                        )}
                        {cropItem && cropHasBox && cropBoxEdit && detailPaper && (() => {
                          const [x1, y1, x2, y2] = cropBoxEdit.bbox
                          const bw = Math.max(1, x2 - x1), bh = Math.max(1, y2 - y1)
                          const posX = bw >= 1000 ? 0 : (x1 / (1000 - bw)) * 100
                          const posY = bh >= 1000 ? 0 : (y1 / (1000 - bh)) * 100
                          return (
                            <div className="exam-crop-preview" aria-label={`第 ${cropItem.no} 题框选区域预览`}>
                              <div
                                className="exam-crop-preview-img"
                                style={{
                                  backgroundImage: `url(/api/specialties/exam-grader/papers/${encodeURIComponent(detailPaper.id)}/pages/${cropBoxEdit.page_index}/image)`,
                                  backgroundSize: `${100000 / bw}% ${100000 / bh}%`,
                                  backgroundPosition: `${posX}% ${posY}%`,
                                  aspectRatio: `${Math.max(0.8, Math.min(4, (bw / bh) * 0.72))}`,
                                }}
                              />
                              <div className="exam-crop-preview-meta">
                                <b>第 {cropItem.no} 题当前框选区域</b>
                                <span>第 {cropBoxEdit.page_index + 1} 页 · 当前 {fmtNum(liveItemScore(cropItem))}/{fmtNum(cropItem.max_score)} 分</span>
                                <small>切题后这里会自动预览该题框出的作答区；点「框选本题并打分」可在卷面上重新框。</small>
                              </div>
                            </div>
                          )
                        })()}
                      </section>
                    )}

                    <div className="exam-items">
                      {detailPaper.result.items.map((it) => {
                        const q = batch.questions.find((x) => x.id === it.question_id)
                        const be = bboxEdits[it.question_id]
                        const hasBox = !!be && be.bbox.length === 4
                        const boxOnOtherPage = hasBox && be!.page_index !== safePage
                        return (
                          <div
                            key={it.question_id}
                            ref={(el) => { itemRefs.current[it.question_id] = el }}
                            className={`exam-item-card ${selectedItemId === it.question_id ? "selected" : ""}`}
                            onClick={() => selectCropItem(it.question_id)}
                          >
                            <div className="exam-item-head">
                              <div className="exam-item-title"><b>第 {it.no} 题</b><span>{q?.title || ""}</span>{it.objective && <span className="exam-rule-pill">规则判分</span>}</div>
                              <div className="exam-item-score">
                                <input
                                  className="input"
                                  type="number"
                                  min={0}
                                  max={it.max_score}
                                  step={0.5}
                                  aria-label={`第 ${it.no} 题得分`}
                                  value={editScores[it.question_id] ?? String(it.score)}
                                  onChange={(e) => { setSelectedItemId(it.question_id); setEditScores((m) => ({ ...m, [it.question_id]: e.target.value })) }}
                                />
                                <span>/ {fmtNum(it.max_score)} 分</span>
                              </div>
                            </div>
                            <div className="exam-item-confidence">
                              <span className={it.confidence < 0.6 ? "low" : ""} title="AI 对这一题给分的把握程度；低于 60% 建议看一眼">把握度 {fmtNum(it.confidence * 100, 0)}%</span>
                              {it.flag && <em>{it.flag}</em>}
                              {imagePageActive && detailPaper.result?.vision && (
                                <span className="exam-bbox-actions" onClick={(e) => e.stopPropagation()}>
                                  <button type="button" className="exam-bbox-act" onClick={() => locateItem(it)}>
                                    {hasBox ? (boxOnOtherPage ? `第 ${be!.page_index + 1} 页定位` : "整卷定位") : "手动框选"}
                                  </button>
                                  {hasBox && <button type="button" className="exam-bbox-act" onClick={() => startDrawing(it)}>重框</button>}
                                  {hasBox && <button type="button" className="exam-bbox-act subtle" onClick={() => clearItemBox(it.question_id)}>清除</button>}
                                </span>
                              )}
                            </div>
                            <div className="exam-quick-scores" aria-label={`第 ${it.no} 题快速改分`}>
                              <span>一键改分</span>
                              <button type="button" onClick={() => setEditScores((m) => ({ ...m, [it.question_id]: String(it.max_score) }))}>满分 {fmtNum(it.max_score)}</button>
                              <button type="button" onClick={() => setEditScores((m) => ({ ...m, [it.question_id]: String(Math.round(it.max_score / 2 * 10) / 10) }))}>一半 {fmtNum(it.max_score / 2)}</button>
                              <button type="button" onClick={() => setEditScores((m) => ({ ...m, [it.question_id]: "0" }))}>0 分</button>
                            </div>
                            {it.student_answer && <blockquote className="exam-item-answer"><span>学生作答原文</span>{it.student_answer}</blockquote>}
                            {(it.point_hits || []).length > 0 && (
                              <ul className="exam-point-hits">
                                {(it.point_hits || []).map((pt, pi) => (
                                  <li key={pi} className={pt.hit ? "hit" : "miss"}>
                                    <span>{pt.hit ? <Check size={12} /> : <X size={12} />} {pt.hit ? "得分" : "未得"}{pt.hit ? ` ${fmtNum(pt.score)}` : ""}</span>
                                    <b>{pt.point}</b>
                                    {pt.note && <small>{pt.note}</small>}
                                  </li>
                                ))}
                              </ul>
                            )}
                            <p className="exam-item-reason">{it.reason}</p>
                            {it.evidence && <blockquote className="exam-item-evidence"><span>作答依据</span>{it.evidence}</blockquote>}
                          </div>
                        )
                      })}
                    </div>

                    <details className="exam-review-extra">
                      <summary>整体评语、调整分与特殊状态 <span className="small muted">可选，点开填写</span></summary>
                      <div className="exam-review-extra-body">
                        <div className="exam-review-setting-grid">
                          <label className="exam-field"><span>特殊状态（统计与排名中自动排除）</span>
                            <select className="input" value={specialStatus} onChange={(e) => setSpecialStatus(e.target.value)}>
                              <option value="">正常参加考试</option>
                              <option value="absent">缺考</option>
                              <option value="deferred">缓考</option>
                              <option value="invalid">成绩无效</option>
                            </select>
                          </label>
                          <label className="exam-field"><span>总分调整分（可负，用于卷面/平时分微调）</span>
                            <input className="input" type="number" step={0.5} value={adjustScore} onChange={(e) => setAdjustScore(e.target.value)} />
                          </label>
                          <label className="exam-field exam-field-span"><span>调整原因（写入修改历史，便于审计）</span>
                            <input className="input" value={adjustReason} placeholder="例如：卷面加分 / 扣卷面分 / 补改第 5 题" onChange={(e) => setAdjustReason(e.target.value)} />
                          </label>
                        </div>
                        <label className="exam-field"><span>整体评语（会导出到成绩单与家长版反馈）</span><textarea className="input" rows={2} value={editFeedback} onChange={(e) => setEditFeedback(e.target.value)} /></label>
                        <label className="exam-field"><span>教师备注（可选）</span><textarea className="input" rows={2} value={teacherNote} placeholder="例如：第 5 题步骤不规范，课后单独讲评" onChange={(e) => setTeacherNote(e.target.value)} /></label>
                      </div>
                    </details>

                    <div className="exam-review-actions">
                      <button type="button" className="btn ghost small exam-prev-paper" onClick={() => stepPaper(-1)} title="回到上一份试卷（←）"><ArrowLeft size={14} /> 上一份</button>
                      <button type="button" className="btn primary" onClick={() => void saveReview()} disabled={savingReview}>
                        {savingReview ? <><Loader2 size={15} className="exam-spin" /> 保存中…</> : <><Check size={15} /> 保存复核</>}
                      </button>
                      <button type="button" className="btn" onClick={() => void saveReview(true)} disabled={savingReview}><ArrowRight size={15} /> 保存并下一份</button>
                      <button type="button" className="btn ghost small" onClick={() => void undoLast()} disabled={!canUndo || savingReview} title="撤销上一步改分或调整"><Undo2 size={14} /> 撤销上一步</button>
                      <button type="button" className="btn ghost small" onClick={() => {
                        const m: Record<string, string> = {}
                        const bm: Record<string, BoxEdit> = {}
                        for (const it of detailPaper.result!.items) {
                          m[it.question_id] = String(it.score)
                          const bb = cleanBBox(it.bbox)
                          if (bb) bm[it.question_id] = { page_index: Math.max(0, Number(it.page_index) || 0), bbox: bb, bbox_status: it.bbox_status || "ai" }
                        }
                        setEditScores(m); setBboxEdits(bm); setBboxDirty(false); setDrawingItemId(""); setDrawPreview(null); drawPreviewRef.current = null; dragRef.current = null; drawRef.current = null
                        setAnnotations(cloneAnnotations(detailPaper.result!.annotations)); setAnnotationsDirty(false); setAnnotTool("select"); setSelectedAnnoId(""); setEditingAnnoId("")
                        setEditFeedback(detailPaper.result!.feedback || ""); setTeacherNote(detailPaper.result!.teacher_note || "")
                        setAdjustScore(String(detailPaper.result!.adjust_score || 0)); setAdjustReason(detailPaper.result!.adjust_reason || ""); setSpecialStatus(detailPaper.result!.special_status || "")
                      }}>还原修改</button>
                    </div>
                    <div className="exam-keyboard-hint"><span><kbd>←</kbd> <kbd>→</kbd> 切换试卷</span><span><kbd>S</kbd> 保存并下一份</span><span><kbd>Esc</kbd> 关闭</span><span>输入框内按键不会触发快捷键</span></div>

                    <div className="exam-parent-actions">
                      <button type="button" className="btn small ghost" onClick={() => void savePaperMistakes()}><ClipboardList size={14} /> 错题存笔记</button>
                      <button type="button" className="btn small ghost" onClick={() => void openShareModal()}><Eye size={14} /> 家长反馈链接</button>
                      <button type="button" className="btn small ghost" onClick={printFeedback}><Printer size={14} /> 打印 / 存为 PDF</button>
                      <details className="exam-parent-more">
                        <summary>更多反馈方式</summary>
                        <div className="exam-parent-more-menu">
                          <button type="button" className="btn small ghost" onClick={() => void copyParentFeedback()}><Copy size={14} /> 复制家长版反馈</button>
                          <button type="button" className="btn small ghost" onClick={() => void saveParentNote()}><Save size={14} /> 存为笔记</button>
                        </div>
                      </details>
                    </div>

                    <div className="exam-history">
                      <button type="button" className="exam-history-toggle" onClick={() => setShowHistory((v) => !v)} aria-expanded={showHistory}>
                        <History size={14} /> 修改历史（{audits.length}）{showHistory ? <ChevronUp size={14} /> : <ChevronDown size={14} />}
                      </button>
                      {showHistory && (
                        audits.length === 0 ? <p className="small muted">还没有修改记录；保存复核、局部重批或批量改分后会记录在这里。</p> : (
                          <ul className="exam-history-list">
                            {audits.map((a) => (
                              <li key={a.id} className={a.undone ? "undone" : ""}>
                                <span className="exam-history-time">{new Date(a.created_at * 1000).toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" })}</span>
                                <b>{a.action}</b>{a.detail && <span>{a.detail}</span>}{a.undone && <em>已撤销</em>}
                              </li>
                            ))}
                          </ul>
                        )
                      )}
                    </div>

                    <details className="exam-ocr-details">
                      <summary>查看 / 修改识别文本</summary>
                      <p className="small muted">{detailPaper.result.vision && !detailPaper.ocr_text
                        ? "本次由视觉模型直接读取原图批改，没有单独的 OCR 文本。如果老师想改成按文字批改，可以在下面粘贴学生作答，再点“按这份文本重新批改”。"
                        : "如果 OCR 把学生答案识别错了，可以先修正下面的文字，再按这份文字重新批改。"}</p>
                      <textarea className="input" rows={7} value={ocrDraft} placeholder={detailPaper.result.vision && !detailPaper.ocr_text ? "本次为原图直批；如需按文字重批，在这里粘贴学生作答" : ""} onChange={(e) => setOcrDraft(e.target.value)} />
                      <div className="row">
                        <button type="button" className="btn small" onClick={() => void regradePaper(detailPaper, { ocr_text: ocrDraft })} disabled={!ocrDraft.trim()}>
                          <RefreshCw size={14} /> 按这份文本重新批改
                        </button>
                      </div>
                    </details>
                  </>
                ) : (
                  <div className="exam-detail-wait"><span className="small muted">没有可展示的批改结果。</span></div>
                )}
              </div>
            </div>
          </aside>
        </div>
      )}

      {/* 导出与存到资料库弹窗 */}
      {saveOpen && batch && (
        <div className="exam-modal-mask" onClick={() => !saveBusy && setSaveOpen(false)}>
          <div ref={saveModalRef} className="exam-modal exam-modal-sm" role="dialog" aria-modal="true" aria-label="导出与存到资料库" onClick={(e) => e.stopPropagation()}>
            <div className="exam-modal-head">
              <div><div className="exam-kicker">导出与沉淀</div><h3>下载成绩或存到资料库</h3></div>
              <button type="button" className="btn ghost small exam-icon-btn" onClick={() => setSaveOpen(false)} aria-label="关闭" disabled={!!saveBusy}><X size={16} /></button>
            </div>
            <div className="exam-modal-body">
              <p className="small muted">要文件就点「下载到本地」；想以后在资料库里继续看或改，就点「存到资料库」，不用自己找文件夹。</p>
              <div className="exam-modal-section-title">下载到本地</div>
              <div className="exam-download-options">
                <button type="button" className="exam-download-option" disabled={papers.length === 0} onClick={() => { setSaveOpen(false); void exportCSV() }}>
                  <Download size={17} />
                  <span><b>成绩表（CSV）</b><small>最简单的成绩表，Excel / WPS 都能打开</small></span>
                </button>
                <button type="button" className="exam-download-option" disabled={doneCount === 0} onClick={() => { setSaveOpen(false); void exportXLSX() }}>
                  <FileSpreadsheet size={17} />
                  <span><b>成绩分析工作簿（.xlsx）</b><small>含成绩总表、逐题明细、题目分析、班级报告、学生反馈 5 个工作表</small></span>
                </button>
                <button type="button" className="exam-download-option" disabled={doneCount === 0 || !!exporting} onClick={() => { setSaveOpen(false); void exportBatchPDF() }}>
                  <ImageIcon size={17} />
                  <span><b>全班带批注整卷 PDF</b><small>按学生分页，带题框、分数和红笔批注</small></span>
                </button>
                <button type="button" className="exam-download-option" disabled={doneCount === 0} onClick={() => { setSaveOpen(false); openReviewHandout() }}>
                  <Lightbulb size={17} />
                  <span><b>讲评课讲义（打印）</b><small>重点讲评题目、典型错误与分层安排，打开后可直接打印或另存 PDF</small></span>
                </button>
              </div>
              <div className="exam-modal-section-title">存到资料库</div>
              <div className="exam-save-options">
                <button type="button" className="exam-save-option" disabled={!!saveBusy} onClick={() => void saveBatchAsset("xlsx")}>
                  <FileSpreadsheet size={18} />
                  <span><b>{saveBusy === "xlsx" ? "保存中…" : "成绩分析工作簿（.xlsx）"}</b><small>存到「我的文件 → 改试卷助手」，含 5 个工作表，可继续编辑</small></span>
                </button>
                <button type="button" className="exam-save-option" disabled={!!saveBusy} onClick={() => void saveBatchAsset("report")}>
                  <FileText size={18} />
                  <span><b>{saveBusy === "report" ? "保存中…" : "班级分析报告（Markdown）"}</b><small>存为「笔记」，同时保存一份到「我的文件」</small></span>
                </button>
                <button type="button" className="exam-save-option" disabled={!!saveBusy} onClick={() => void saveBatchAsset("handout")}>
                  <Lightbulb size={18} />
                  <span><b>{saveBusy === "handout" ? "保存中…" : "讲评课讲义（.html）"}</b><small>存到「我的文件」，可随时打开打印或另存 PDF</small></span>
                </button>
                <button type="button" className="exam-save-option" disabled={!!saveBusy} onClick={() => void saveBatchAsset("mistakes")}>
                  <ClipboardList size={18} />
                  <span><b>{saveBusy === "mistakes" ? "保存中…" : "错题集（Markdown）"}</b><small>按错误率整理高频错题、典型错答与学生错题清单，存为「笔记」并保存一份到「我的文件」</small></span>
                </button>
              </div>
            </div>
            <div className="exam-modal-foot">
              <button type="button" className="btn ghost" onClick={() => setSaveOpen(false)} disabled={!!saveBusy}>关闭</button>
            </div>
          </div>
        </div>
      )}

      {/* 家长版反馈链接弹窗 */}
      {shareOpen && detailPaper && batch && detailPaper.result && (
        <div className="exam-modal-mask" onClick={() => !shareBusy && setShareOpen(false)}>
          <div ref={shareModalRef} className="exam-modal exam-modal-sm" role="dialog" aria-modal="true" aria-label="家长版反馈链接" onClick={(e) => e.stopPropagation()}>
            <div className="exam-modal-head">
              <div><div className="exam-kicker">家长版反馈</div><h3>{detailPaper.student_name || "学生"} · 只读链接</h3></div>
              <button type="button" className="btn ghost small exam-icon-btn" onClick={() => setShareOpen(false)} aria-label="关闭" disabled={shareBusy}><X size={16} /></button>
            </div>
            <div className="exam-modal-body">
              <p className="small muted">只读页面包含总分、逐题得分、评语、建议和老师备注；不含原卷图片与其他学生信息。链接读取已保存的复核结果，修改成绩后请重新保存再分享。</p>
              <div className="exam-share-ttl" role="group" aria-label="链接有效期">
                <span>有效期</span>
                {[{ h: 24, label: "24 小时" }, { h: 168, label: "7 天" }, { h: 720, label: "30 天" }].map((x) => (
                  <button key={x.h} type="button" className={shareTtl === x.h ? "on" : ""} onClick={() => setShareTtl(x.h)}>{x.label}</button>
                ))}
              </div>
              {shareBusy && !shareInfo ? (
                <div className="exam-detail-wait"><Loader2 size={18} className="exam-spin" /><span>正在检查已有链接…</span></div>
              ) : shareInfo ? (
                <>
                  <div className="exam-share-url">
                    <input className="input" readOnly value={window.location.origin + shareInfo.path} aria-label="家长版反馈链接" onFocus={(e) => e.currentTarget.select()} />
                    <button type="button" className="btn small primary-outline" onClick={() => void copyShareLink()}><Copy size={14} /> 复制</button>
                  </div>
                  <p className="small muted">有效期至 {new Date(shareInfo.expires_at * 1000).toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" })}；重新生成会让旧链接立即失效。{batch.anonymous ? " 当前任务为匿名阅卷，页面显示「匿名考生」。" : ""}</p>
                  <div className="exam-share-actions">
                    <button type="button" className="btn small" onClick={() => void createShareLink()} disabled={shareBusy}>{shareBusy ? "生成中…" : "按所选有效期重新生成"}</button>
                    <button type="button" className="btn small ghost" onClick={() => void revokeShareLink()} disabled={shareBusy}><Trash2 size={14} /> 撤销链接</button>
                  </div>
                </>
              ) : (
                <>
                  <div className="exam-inline-alert"><Info size={14} /> 当前没有有效链接。{batch.anonymous ? "当前任务为匿名阅卷，页面会显示「匿名考生」。" : ""}</div>
                  <button type="button" className="btn primary" onClick={() => void createShareLink()} disabled={shareBusy}>{shareBusy ? <><Loader2 size={15} className="exam-spin" /> 生成中…</> : "生成家长版反馈链接"}</button>
                </>
              )}
            </div>
            <div className="exam-modal-foot">
              <button type="button" className="btn ghost" onClick={() => setShareOpen(false)} disabled={shareBusy}>关闭</button>
            </div>
          </div>
        </div>
      )}

      {/* 删除批次弹窗（可选同时删原卷） */}
      {deleteBatchOpen && batch && (
        <div className="exam-modal-mask" onClick={() => setDeleteBatchOpen(false)}>
          <div ref={deleteBatchModalRef} className="exam-modal exam-modal-sm" role="dialog" aria-modal="true" aria-label="删除批改任务" onClick={(e) => e.stopPropagation()}>
            <div className="exam-modal-head">
              <div><div className="exam-kicker">删除任务</div><h3>删除「{batch.title || "未命名考试"}」？</h3></div>
              <button type="button" className="btn ghost small exam-icon-btn" onClick={() => setDeleteBatchOpen(false)} aria-label="关闭"><X size={16} /></button>
            </div>
            <div className="exam-modal-body">
              <p className="small muted">批改任务、学生成绩、复核记录和分享链接会一起删除，无法恢复。</p>
              <label className="exam-check"><input type="checkbox" checked={deleteBatchFiles} onChange={(e) => setDeleteBatchFiles(e.target.checked)} /><span>同时删除这个批次已上传的原卷（含拆页），并从「我的文件」移除</span></label>
              {deleteBatchFiles && <div className="exam-inline-alert"><AlertTriangle size={14} /> 原卷文件会被永久删除；如果同一文件还在其他批次或聊天中使用，会先保留。</div>}
            </div>
            <div className="exam-modal-foot">
              <button type="button" className="btn ghost" onClick={() => setDeleteBatchOpen(false)}>取消</button>
              <button type="button" className="btn danger" onClick={() => void confirmDeleteBatch()}>确认删除</button>
            </div>
          </div>
        </div>
      )}

      {/* 移除单份试卷弹窗（可选同时删原卷） */}
      {deletePaperTarget && (
        <div className="exam-modal-mask" onClick={() => setDeletePaperTarget(null)}>
          <div ref={deletePaperModalRef} className="exam-modal exam-modal-sm" role="dialog" aria-modal="true" aria-label="移除试卷" onClick={(e) => e.stopPropagation()}>
            <div className="exam-modal-head">
              <div><div className="exam-kicker">移除试卷</div><h3>移除「{deletePaperTarget.student_name || deletePaperTarget.file_name}」？</h3></div>
              <button type="button" className="btn ghost small exam-icon-btn" onClick={() => setDeletePaperTarget(null)} aria-label="关闭"><X size={16} /></button>
            </div>
            <div className="exam-modal-body">
              <p className="small muted">这份答题卡的批改结果、复核记录和分享链接会一起删除，无法恢复。</p>
              <label className="exam-check"><input type="checkbox" checked={deletePaperFiles} onChange={(e) => setDeletePaperFiles(e.target.checked)} /><span>同时删除这份答题卡的原卷（含拆页），并从「我的文件」移除</span></label>
              {deletePaperFiles && <div className="exam-inline-alert"><AlertTriangle size={14} /> 原卷文件会被永久删除；如果同一文件还在其他试卷或聊天中使用，会先保留。</div>}
            </div>
            <div className="exam-modal-foot">
              <button type="button" className="btn ghost" onClick={() => setDeletePaperTarget(null)}>取消</button>
              <button type="button" className="btn danger" onClick={() => void confirmDeletePaper()}>确认移除</button>
            </div>
          </div>
        </div>
      )}

      {/* 学生学习档案弹窗 */}
      {archiveOpen && (
        <div className="exam-modal-mask" onClick={() => setArchiveOpen(false)}>
          <div ref={archiveModalRef} className="exam-modal exam-archive-modal" role="dialog" aria-modal="true" aria-label="学生学习档案" onClick={(e) => e.stopPropagation()}>
            <div className="exam-modal-head">
              <div><div className="exam-kicker">跨考试成长记录</div><h3>{archive?.name || detailPaper?.student_name || "学生"} · 学习档案 {archive?.student_no ? <small className="muted">学号 {archive.student_no}</small> : null}</h3></div>
              <button type="button" className="btn ghost small exam-icon-btn" onClick={() => setArchiveOpen(false)} aria-label="关闭学习档案"><X size={16} /></button>
            </div>
            <div className="exam-modal-body exam-archive-body">
              {archiveLoading && <div className="exam-detail-wait"><Loader2 size={20} className="exam-spin" /><span>正在汇总历次考试…</span></div>}
              {archiveErr && <div className="exam-alert-box err"><AlertTriangle size={15} /><span>{archiveErr}</span></div>}
              {!archiveLoading && archive && archive.records.length === 0 && (
                <div className="exam-detail-wait"><GraduationCap size={22} /><b>还没有历史记录</b><span className="small muted">这是该学生的第一场考试；以后再上传他的答题卡，就会自动汇总到这里。</span></div>
              )}
              {!archiveLoading && archive && archive.records.length > 0 && (
                <>
                  <div className="exam-archive-summary">
                    <span>共 <b>{archive.records.length}</b> 次考试</span>
                    <span>平均得分率 <b>{fmtNum(archive.avg_rate)}%</b></span>
                    {archive.trend === "up" && <span className="up">成绩上升 ↑</span>}
                    {archive.trend === "down" && <span className="down">成绩下滑 ↓</span>}
                    {archive.trend === "flat" && <span className="muted">成绩平稳</span>}
                  </div>
                  {archive.knowledge.length > 0 && (
                    <div className="exam-archive-section">
                      <h4>知识点掌握变化</h4>
                      <div className="exam-archive-kn">
                        {archive.knowledge.map((k) => (
                          <div key={k.name} className="exam-archive-kn-row">
                            <span className="name">{k.name}<small>{k.exams} 次</small></span>
                            <div className="bar"><i style={{ width: `${Math.max(0, Math.min(100, k.rate))}%` }} className={k.rate < 60 ? "low" : k.rate < 80 ? "mid" : ""} /></div>
                            <b>{fmtNum(k.rate)}%</b>
                            {k.exams > 1 && k.delta !== 0 && <em className={k.delta > 0 ? "up" : "down"}>{k.delta > 0 ? "+" : ""}{fmtNum(k.delta)}%</em>}
                          </div>
                        ))}
                      </div>
                    </div>
                  )}
                  <div className="exam-archive-section">
                    <h4>历次考试</h4>
                    <div className="exam-archive-timeline">
                      {archive.records.map((r) => (
                        <div key={r.paper_id} className="exam-archive-rec">
                          <div className="top">
                            <b>{r.title || "未命名考试"}</b>
                            <span className="score">{fmtNum(r.total_score)}<small> / {fmtNum(r.max_score)}</small></span>
                          </div>
                          <div className="sub">
                            <span>{new Date(r.created_at * 1000).toLocaleDateString("zh-CN")}</span>
                            <span>{r.subject}{r.class_name ? ` · ${r.class_name}` : ""}</span>
                            {r.grade_label && <span className="badge ok">{r.grade_label} 等</span>}
                            {r.countable > 0 && <span>班级第 {r.rank}/{r.countable}</span>}
                            <button type="button" className="link-btn" onClick={() => { setArchiveOpen(false); void selectBatch(r.batch_id) }}>打开这场考试</button>
                          </div>
                          {(r.weak_questions || []).length > 0 && (
                            <div className="weak">失分题：{(r.weak_questions || []).slice(0, 6).map((w) => `第${w.no}题`).join("、")}{(r.weak_questions || []).length > 6 ? ` 等 ${r.weak_questions!.length} 题` : ""}</div>
                          )}
                        </div>
                      ))}
                    </div>
                  </div>
                </>
              )}
            </div>
            <div className="exam-modal-foot">
              <button type="button" className="btn ghost" onClick={() => setArchiveOpen(false)}>关闭</button>
              <button type="button" className="btn primary-outline" onClick={() => void saveArchiveNote()} disabled={!archive || archive.records.length === 0}><Save size={14} /> 学情存为笔记</button>
            </div>
          </div>
        </div>
      )}

      {/* 存为题库模板弹窗 */}
      {bankSaveOpen && (
        <div className="exam-modal-mask" onClick={() => !bankSaving && setBankSaveOpen(false)}>
          <div ref={bankModalRef} className="exam-modal exam-modal-sm" role="dialog" aria-modal="true" aria-label="存为题库模板" onClick={(e) => e.stopPropagation()}>
            <div className="exam-modal-head">
              <div><div className="exam-kicker">题库模板</div><h3>把当前题目与规则存为模板</h3></div>
              <button type="button" className="btn ghost small exam-icon-btn" onClick={() => setBankSaveOpen(false)} aria-label="关闭存为模板" disabled={bankSaving}><X size={16} /></button>
            </div>
            <div className="exam-modal-body">
              <label className="exam-field"><span>模板名称</span><input className="input" autoFocus maxLength={60} value={bankName} placeholder="例如：高一数学 · 函数专题" onChange={(e) => setBankName(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); void saveBank() } }} /></label>
              <div className="exam-bank-preview">
                <span>{form.questions.length} 道题</span>
                <span>满分 {fmtNum(formTotal)}</span>
                <span>{presets.find((p) => p.id === form.preset)?.name || "标准考试评分"}</span>
                {form.subject_template && form.subject_template !== "general" && <span>{templates.find((t) => t.id === form.subject_template)?.name || form.subject_template}</span>}
              </div>
              <p className="small muted">保存的是当前编辑中的题目、标准答案、评分细则、学科模板、规则预设与等级线；学生名单、试卷和成绩不会存入模板。</p>
              {bankErr && <div className="exam-alert-box err" role="alert"><AlertTriangle size={15} /><span>{bankErr}</span></div>}
            </div>
            <div className="exam-modal-foot">
              <button type="button" className="btn" onClick={() => setBankSaveOpen(false)} disabled={bankSaving}>取消</button>
              <button type="button" className="btn primary" onClick={() => void saveBank()} disabled={bankSaving}>{bankSaving ? <><Loader2 size={15} className="exam-spin" /> 保存中…</> : <><Save size={15} /> 保存模板</>}</button>
            </div>
          </div>
        </div>
      )}

      {/* 班级批量改分弹窗 */}
      {batchScoreOpen && batch && (
        <div className="exam-modal-mask" onClick={() => !batchScoreBusy && setBatchScoreOpen(false)}>
          <div ref={batchScoreModalRef} className="exam-modal exam-modal-sm" role="dialog" aria-modal="true" aria-label="批量改分" onClick={(e) => e.stopPropagation()}>
            <div className="exam-modal-head">
              <div><div className="exam-kicker">批量调整</div><h3>给全班统一改分</h3></div>
              <button type="button" className="btn ghost small exam-icon-btn" onClick={() => setBatchScoreOpen(false)} aria-label="关闭"><X size={16} /></button>
            </div>
            <div className="exam-modal-body">
              <label className="exam-field"><span>调整方式</span>
                <select className="input" value={batchScoreMode} onChange={(e) => {
                  const m = e.target.value
                  setBatchScoreMode(m)
                  if (m === "total") setBatchScoreVal(String(batch.total_score))
                  else if (m === "add" || m === "sub") setBatchScoreVal("1")
                  else if (m === "score") setBatchScoreVal(String(batch.questions.find((x) => x.id === batchScoreQ)?.max_score || 1))
                }}>
                  <option value="score">把选中的题目统一设为指定分数</option>
                  <option value="full">把选中的题目统一设为满分</option>
                  <option value="zero">把所有已批改试卷的客观题统一清零</option>
                  <option value="total">把所有已批改试卷的总分统一设为指定值（慎用）</option>
                  <option value="add">所有已批改试卷每题加指定分</option>
                  <option value="sub">所有已批改试卷每题减指定分（从每题扣分）</option>
                </select>
              </label>
              {(batchScoreMode === "score" || batchScoreMode === "full") && (
                <label className="exam-field"><span>题目</span>
                  <select className="input" value={batchScoreQ} onChange={(e) => { setBatchScoreQ(e.target.value); const q = batch.questions.find((x) => x.id === e.target.value); if (q) setBatchScoreVal(String(q.max_score)) }}>
                    {batch.questions.map((q) => <option key={q.id} value={q.id}>第 {q.no} 题 · {q.title || "未命名"}（满分 {fmtNum(q.max_score)}）</option>)}
                  </select>
                </label>
              )}
              {(batchScoreMode === "score" || batchScoreMode === "total" || batchScoreMode === "add" || batchScoreMode === "sub") && (
                <label className="exam-field"><span>{batchScoreMode === "add" || batchScoreMode === "sub" ? (batchScoreMode === "add" ? "每题加分值" : "每题扣分值") : batchScoreMode === "total" ? "目标总分" : "目标分数"}</span>
                  <input className="input" type="number" step={0.5} min={0} value={batchScoreVal} onChange={(e) => setBatchScoreVal(e.target.value)} />
                </label>
              )}
              <label className="exam-check"><input type="checkbox" checked={batchScoreOnlyReview} onChange={(e) => setBatchScoreOnlyReview(e.target.checked)} /><span>只调整老师标记过「需要复核」或有异常标记的试卷</span></label>
              <div className="exam-inline-alert"><AlertTriangle size={14} /> 批量改分会覆盖这些题目已有分数与复核状态；每份试卷都会写入修改历史，可在详情里单独撤销。</div>
            </div>
            <div className="exam-modal-foot">
              <button type="button" className="btn ghost" onClick={() => setBatchScoreOpen(false)} disabled={batchScoreBusy}>取消</button>
              <button type="button" className="btn primary" onClick={() => void applyBatchScore()} disabled={batchScoreBusy}>{batchScoreBusy ? <><Loader2 size={15} className="exam-spin" /> 调整中…</> : "确认批量改分"}</button>
            </div>
          </div>
        </div>
      )}

      {/* 个人反馈单打印区域 */}
      {detailPaper && batch && detailPaper.result && (
        <div className="exam-print-sheet">
          <div className="exam-print-head">
            <span>学生个人成绩反馈单</span>
            <b>{batch.title || "本次测验"}</b>
          </div>
          <div className="exam-print-meta">
            <span>姓名：{detailPaper.student_name || "未命名"}</span>
            <span>学号：{detailPaper.student_no || "—"}</span>
            <span>班级：{[batch.grade, batch.class_name].filter(Boolean).join(" ") || "—"}</span>
            <span>总分：{fmtNum(detailPaper.result.total_score)} / {fmtNum(batch.total_score)}{detailPaper.result.grade ? `（${detailPaper.result.grade} 等）` : ""}</span>
          </div>
          <table className="exam-print-table">
            <thead><tr><th>题号</th><th>题目</th><th>得分</th><th>满分</th><th>评语 / 依据</th></tr></thead>
            <tbody>
              {detailPaper.result.items.map((it) => (
                <tr key={it.question_id}>
                  <td>第 {it.no} 题</td>
                  <td>{batch.questions.find((q) => q.id === it.question_id)?.title || "—"}</td>
                  <td>{fmtNum(it.score)}</td>
                  <td>{fmtNum(it.max_score)}</td>
                  <td>{it.reason}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {detailPaper.result.feedback && <p><b>老师评语：</b>{detailPaper.result.feedback}</p>}
          {detailPaper.result.teacher_note && <p><b>老师备注：</b>{detailPaper.result.teacher_note}</p>}
          {detailPaper.result.special_status && <p><b>特殊状态：</b>{detailPaper.result.special_status === "absent" ? "缺考" : detailPaper.result.special_status === "deferred" ? "缓考" : "成绩无效"}</p>}
          <div className="exam-print-sign"><span>任课教师签字：____________</span><span>家长签字：____________</span><span>日期：____________</span></div>
          {batch.watermark !== false && <div className="exam-print-watermark">{batch.title || "Badseed 改试卷助手"}</div>}
        </div>
      )}
    </div>
  )
}