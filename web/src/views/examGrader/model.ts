// 改试卷助手的领域模型、常量、纯函数与上传前图像预处理；从 ExamGrader 拆出便于复用与单测。
export type Question = {
  id: string
  no: string
  title: string
  type: string
  knowledge?: string
  max_score: number
  answer: string
  rubric: string
}

export type GradeBand = { label: string; min_rate: number }
export type RosterStudent = { student_no: string; name: string }
export type PageRef = { file_id: string; name: string }

export type Batch = {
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

export type PointHit = { point: string; hit: boolean; score: number; note?: string }

export type Item = {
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

export type Annotation = {
  id: string
  page_index: number
  type: "check" | "cross" | "text" | "ink" | string
  x?: number
  y?: number
  text?: string
  color?: string
  points?: number[]
}

export type ExamShare = { id: string; path: string; expires_at: number; created_at: number }

export type Result = {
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

export type PageQuality = { page?: number; score: number; level: string; warnings?: string[]; width?: number; height?: number; blur?: number; skew?: number; brightness?: number; contrast?: number; corrected?: boolean; cropped?: boolean }
export type PaperQuality = { score: number; level: string; warnings?: string[]; pages?: PageQuality[] }

export type Paper = {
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

export type FormState = {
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

export type NewDraft = { title: string; subject: string; grade: string; class_name: string; preset: string; instructions: string; subject_template: string }

export type PresetDef = { id: string; name: string; desc: string }
export type TemplateDef = { id: string; name: string; subject: string; desc: string; instructions: string }
export type ModelOption = { id: string; name: string; vision: boolean; mine?: boolean; available?: boolean; unavailable_reason?: string }
export type Job = { id: string; kind: string; model?: string; status: string; total: number; done: number; error_count: number; cancel_requested?: boolean; message?: string; created_at: number; updated_at: number }
export type RosterEntry = { student_no: string; name: string; status: string; paper_ids: string[] }
export type RosterCheck = { roster_count: number; paper_count: number; matched: number; missing: number; duplicate: number; unassigned: number; entries: RosterEntry[]; extras: { paper_id: string; student_no: string; name: string }[]; duplicates: string[] }
export type Estimate = { pending: number; failed: number; done: number; target: number; model: string; model_name?: string; vision: boolean; warning?: string; tokens_per_paper: number; estimated_cost_micro: number; estimated_minutes: number; concurrency: number }
export type Audit = { id: string; action: string; detail: string; undone: boolean; created_at: number }
export type QuestionStat = { question_id: string; no: string; title: string; type: string; knowledge: string; max_score: number; avg: number; rate: number; full_rate: number; zero_rate: number; difficulty: number; discrimination: number }
export type KnowledgeStat = { name: string; question_count: number; max_score: number; avg: number; rate: number }
export type TypicalError = { question_id: string; no: string; reason: string; evidence: string; student_name: string }
export type ArchivePoint = { batch_id: string; title: string; created_at: number; rate: number }
export type ArchiveKnowledge = { name: string; score: number; max_score: number; rate: number; first_rate: number; last_rate: number; delta: number; exams: number; history: ArchivePoint[] }
export type ArchiveRecord = { batch_id: string; paper_id: string; title: string; subject: string; grade?: string; class_name?: string; created_at: number; total_score: number; max_score: number; rate: number; grade_label?: string; rank: number; countable: number; knowledge?: KnowledgeStat[]; weak_questions?: TypicalError[] }
export type StudentArchive = { student_no: string; name: string; records: ArchiveRecord[]; knowledge: ArchiveKnowledge[]; avg_rate: number; trend?: string }
export type QuestionBank = { id: string; name: string; subject?: string; grade?: string; preset?: string; instructions?: string; subject_template?: string; questions: Question[]; total_score: number; pass_line?: number; excellent_line?: number; grade_bands?: GradeBand[]; created_at: number; updated_at?: number }

export type Report = {
  total_papers: number; countable: number; excluded: number; avg: number; max: number; min: number; median: number; std_dev: number;
  pass_rate: number; excellent_rate: number; pass_line: number; excellent_line: number; total_score: number;
  grade_dist: { label: string; min_rate: number; count: number }[];
  questions: QuestionStat[]; knowledge: KnowledgeStat[]; typical_errors: TypicalError[]; roster: RosterCheck
}

export const DEFAULT_PRESETS: PresetDef[] = [
  { id: "standard", name: "标准考试评分", desc: "默认规则：按采分点和步骤给分，0.5 分粒度，严格但不过度扣格式分。" },
  { id: "strict", name: "升学/大考标准", desc: "参照中考、高考阅卷：采分点严格、不重复扣分、字迹不清保守给分并降低置信度。" },
  { id: "homework", name: "日常作业批改", desc: "重思路与订正：过程分宽松，评语以鼓励和指出错因为主，适合每天批作业。" },
  { id: "right_wrong", name: "只判对错", desc: "快速判卷：每题只记全对、半对或错误，不细扣步骤。" },
  { id: "level", name: "等级评价", desc: "逐题仍给分，总评按得分率换算 A/B/C/D 等级，评语面向学生成长。" },
]

export const DEFAULT_TEMPLATES: TemplateDef[] = [
  { id: "general", name: "通用模板", subject: "", desc: "适合大多数笔试科目与常规题型。", instructions: "" },
  { id: "math_steps", name: "数学步骤分", subject: "数学", desc: "按列式、推导、结果、答句给分步骤分，同一错误不重复扣。", instructions: "" },
  { id: "chinese_essay", name: "语文作文", subject: "语文", desc: "内容、结构、语言、书写分维度评价。", instructions: "" },
  { id: "english_essay", name: "英语作文", subject: "英语", desc: "内容要点、语法词汇、连贯衔接、分项给分。", instructions: "" },
]
export const DEFAULT_BANDS: GradeBand[] = [{ label: "A", min_rate: 90 }, { label: "B", min_rate: 80 }, { label: "C", min_rate: 60 }, { label: "D", min_rate: 0 }]

export function qualityShortLabel(warnings: string[]): string {
  const t = warnings.join("；")
  if (/模糊|清晰度/.test(t)) return "清晰度一般"
  if (/反光|过曝|偏白/.test(t)) return "可能反光"
  if (/偏暗/.test(t)) return "光线偏暗"
  if (/分辨率/.test(t)) return "分辨率偏低"
  if (/倾斜|纠偏/.test(t)) return "已自动纠偏"
  if (/对比度/.test(t)) return "对比度偏低"
  return "建议查看"
}

export const QTYPES: [string, string][] = [
  ["choice", "选择题"],
  ["judgment", "判断题"],
  ["fill", "填空题"],
  ["calculation", "计算题"],
  ["experiment", "实验题"],
  ["essay", "解答/论述题"],
  ["other", "其他"],
]

export const SAMPLE_QUESTIONS: Question[] = [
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

export function newQuestion(no: number): Question {
  return {
    id: "q_" + Math.random().toString(36).slice(2, 8),
    knowledge: "",
    no: String(no), title: "", type: "essay", max_score: 10, answer: "", rubric: "",
  }
}

export function formFromBatch(b: Batch): FormState {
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

export function toDateTimeLocal(ts: number): string {
  if (!ts) return ""
  const d = new Date(ts * 1000)
  const p = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`
}

export function num(v: unknown): number {
  const n = typeof v === "number" ? v : parseFloat(String(v ?? ""))
  return Number.isFinite(n) ? n : 0
}

export function truncateText(v: string, max: number): string {
  const t = (v || "").replace(/\s+/g, " ").trim()
  return t.length > max ? t.slice(0, max) + "…" : t
}

export function fmtNum(v: number, digits = 1): string {
  if (!Number.isFinite(v)) return "0"
  if (Math.abs(v - Math.round(v)) < 0.0001) return String(Math.round(v))
  return v.toFixed(digits).replace(/\.?0+$/, "")
}

export function totalOf(qs: Question[]): number {
  return Math.round(qs.reduce((s, q) => s + num(q.max_score), 0) * 100) / 100
}

export function isImageFile(name: string): boolean {
  return /\.(png|jpe?g|webp|gif)$/i.test(name || "")
}

export function statusMeta(p: Paper) {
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

export function statusText(p: Paper): string {
  switch (p.status) {
    case "pending": return "等待开始批改"
    case "ocr": return "正在识别答题卡文字…"
    case "grading": return "AI 正在逐题批改…"
    case "done": return p.result?.reviewed ? "老师已复核" : "批改完成，可点开复核"
    case "error": return p.error || "批改失败"
    default: return p.status
  }
}

export function parentText(batch: Batch, p: Paper): string {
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

export function paperPages(p: Paper): PageRef[] {
  if (p.pages && p.pages.length) return p.pages
  return p.file_id ? [{ file_id: p.file_id, name: p.file_name }] : []
}

export type BoxEdit = { page_index: number; bbox: number[]; bbox_status: string }

export function cleanBBox(b?: number[] | null): number[] | null {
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

export function clampNum(v: number, lo: number, hi: number): number {
  return Math.max(lo, Math.min(hi, v))
}

export const ANNOT_COLORS: Array<{ id: string; label: string }> = [
  { id: "red", label: "红" }, { id: "amber", label: "橙" }, { id: "blue", label: "蓝" }, { id: "green", label: "绿" },
]

export function cloneAnnotations(list?: Annotation[] | null): Annotation[] {
  return (list || []).map((a) => ({ ...a, points: Array.isArray(a.points) ? [...a.points] : undefined }))
}

export function makeAnnoId(): string {
  return "an-" + Math.random().toString(36).slice(2, 9) + Date.now().toString(36).slice(-4)
}

export function splitAnnoLines(text: string, maxChars = 14): string[] {
  const out: string[] = []
  for (const para of String(text || "").split(/\n/)) {
    const chars = Array.from(para)
    for (let i = 0; i < chars.length; i += maxChars) out.push(chars.slice(i, i + maxChars).join(""))
  }
  return out.length ? out.slice(0, 6) : [""]
}

export function examScoreTone(score: number, max: number): "full" | "partial" | "zero" {
  if (max <= 0) return "zero"
  const rate = score / max
  if (rate >= 0.999) return "full"
  if (rate <= 0.001) return "zero"
  return "partial"
}

// 浏览器端上传前优化：等比缩小、EXIF 方向校正、自动色阶，并用拉普拉斯方差估计清晰度。
export async function prepareImageFile(file: File, enhance: boolean): Promise<{ file: File; warning?: string }> {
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

export function computeStats(papers: Paper[], batch: Batch | null) {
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

