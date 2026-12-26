import { trackApiFailure } from "./telemetry"

export type ModelSource = {
  kind: "own" | "platform"
  label: string
  host?: string
  provider?: string
}

export type AutoModelItem = {
  id: string
  name: string
  vision: boolean
  ready: boolean
  source: ModelSource
  current?: boolean
}

export type AutoRouteItem = {
  task: "fast" | "smart" | "vision"
  label: string
  model_id?: string
  model_name?: string
  ready: boolean
  note: string
}

export type AutoModelInfo = {
  mode: "own" | "platform" | "none"
  label: string
  summary: string
  count: number
  text_model_id?: string
  vision_model_id?: string
  models: AutoModelItem[]
  routes?: AutoRouteItem[]
}

export type Model = {
  id: string
  name: string
  context: number
  vision: boolean
  price_per_k: number
  mine?: boolean
  available?: boolean
  unavailable_reason?: string
  source?: ModelSource
}

export type Me = {
  user: { id: number; email: string; tier: string }
  role: string
  is_admin: boolean
  balance_micro: number
  balance_yuan: number
  free_daily: number
  used_today: number
  free_remaining: number
  models_count: number
  is_guest?: boolean
  has_password?: boolean
}

export type Session = {
  id: string
  title: string
  model_id: string
  pinned?: boolean
  archived?: boolean
  tags?: string
  kind?: string
  created_at: number
  updated_at: number
}

export type StoredMessage = {
  id: number
  session_id: string
  role: "user" | "assistant"
  content: string
  model?: string
  created_at: number
  versions?: number
  version_index?: number
  version_total?: number
  vote?: number
  attachments?: { id: string; name: string; kind: string }[]
  sources?: Source[]
}

export type MessageHit = { session_id: string; session_title: string; message_id: number; role: string; snippet: string; created_at: number }

export type Source = { index: number; title: string; url: string; snippet: string }

export type FileRow = {
  id: string
  name: string
  kind: string
  size: number
  session_id?: string
  created_at: number
  text_len?: number
  tags?: string
  folder?: string
}

export type MemoryItem = {
  id: number
  user_id?: number
  kind: "long" | "temp"
  text: string
  source: string
  project_id?: string
  status?: "active" | "archived" | "trash"
  confidence?: number
  source_session_id?: string
  source_message_id?: number
  source_label?: string
  source_file_id?: string
  source_file_name?: string
  created_at: number
  expires_at: number
  updated_at?: number
  archived_at?: number
}

export type MemoryVersion = {
  id: number
  memory_id: number
  action: string
  kind: "long" | "temp"
  text: string
  source: string
  confidence: number
  created_at: number
}

export type KnowledgeHit = {
  source_type: "file" | "note" | "memory"
  source_id: string
  file_id?: string
  note_id?: number
  memory_id?: number
  title: string
  snippet: string
  offset: number
  score: number
  keyword_score?: number
  vector_score?: number
  source: string
  folder?: string
  tags?: string
  project_id?: string
  memory_kind?: string
}

export type ApiErrorKind = "http" | "timeout" | "offline" | "network" | "bad_response" | "aborted"

/** 结构化接口错误：保留状态码、错误类型与接口路径，供页面按真实原因提示，也便于问题反馈附带定位。 */
export class ApiError extends Error {
  status: number
  kind: ApiErrorKind
  path: string
  method: string
  payload: any
  loginRequired: boolean
  constructor(message: string, opts: { status?: number; kind?: ApiErrorKind; payload?: any; path?: string; method?: string } = {}) {
    super(message)
    this.name = opts.kind === "aborted" ? "AbortError" : "ApiError"
    this.status = opts.status ?? 0
    this.kind = opts.kind ?? "http"
    this.path = opts.path || ""
    this.method = opts.method || "GET"
    this.payload = opts.payload
    this.loginRequired = !!(opts.payload && (opts.payload as any).login_required) || this.status === 401
  }
}

function isAbortError(e: unknown): boolean {
  return !!e && typeof e === "object" && (e as any).name === "AbortError"
}

function isOffline(): boolean {
  return typeof navigator !== "undefined" && navigator.onLine === false
}

/** 把 HTTP 状态码翻译成用户能看懂、能采取行动的原因，而不是一律“网络错误”。 */
export function describeHttpFailure(status: number, serverMessage?: unknown, statusText?: string): string {
  const own = typeof serverMessage === "string" ? serverMessage.trim() : ""
  if (own) {
    if (status === 401) return own.includes("重新登录") ? own : `${own}，请重新登录（HTTP 401）`
    if (status >= 500) return `${own}（HTTP ${status}）`
    if (status === 403 || status === 404 || status === 409 || status === 413 || status === 429) return `${own}（HTTP ${status}）`
    return own
  }
  if (status === 400) return "请求参数有误（HTTP 400），请检查填写内容后重试"
  if (status === 401) return "登录状态已过期，请重新登录（HTTP 401）"
  if (status === 403) return "没有权限执行这个操作（HTTP 403）"
  if (status === 404) return "请求的内容不存在或已被删除（HTTP 404）"
  if (status === 408) return "服务器等待请求超时（HTTP 408），请稍后重试"
  if (status === 409) return "内容已被其他操作修改，请刷新后重试（HTTP 409）"
  if (status === 413) return "提交的内容或文件太大（HTTP 413），请压缩或拆分后重试"
  if (status === 429) return "操作太频繁，请稍后再试（HTTP 429）"
  if (status === 502) return "站点网关异常（HTTP 502），可能正在更新或后端暂时不可达，请稍后重试"
  if (status === 503) return "服务暂时不可用（HTTP 503），请稍后重试"
  if (status === 504) return "站点响应超时（HTTP 504），请稍后重试"
  if (status >= 500) return `服务器处理失败（HTTP ${status}），请稍后重试`
  const tail = statusText ? ` ${statusText}` : ""
  return `请求未被接受（HTTP ${status}${tail}）`
}

async function readResponsePayload(r: Response): Promise<{ data: any; isJSON: boolean; text: string }> {
  let text = ""
  try { text = await r.text() } catch { return { data: {}, isJSON: true, text: "" } }
  if (!text.trim()) return { data: {}, isJSON: true, text: "" }
  try {
    return { data: JSON.parse(text), isJSON: true, text }
  } catch {
    return { data: null, isJSON: false, text }
  }
}

/** 统一请求封装：明确区分离线/超时/网络不可达/网关/登录失效/限流/服务端错误；幂等 GET 才自动重试。 */
export async function api<T = any>(path: string, opts: RequestInit & { timeoutMs?: number; noRetry?: boolean } = {}): Promise<T> {
  const { timeoutMs = 45000, noRetry, ...init } = opts
  const method = (init.method || "GET").toUpperCase()
  const attempts = method === "GET" && !noRetry ? 2 : 1
  const timeoutSec = Math.max(1, Math.round(timeoutMs / 1000))
  let lastErr: unknown
  for (let i = 0; i < attempts; i++) {
    const ctrl = new AbortController()
    const timer = setTimeout(() => ctrl.abort(), timeoutMs)
    const onAbort = () => ctrl.abort()
    if (init.signal) {
      if (init.signal.aborted) ctrl.abort()
      else init.signal.addEventListener("abort", onAbort, { once: true })
    }
    try {
      const headers: Record<string, string> = { Accept: "application/json", ...(init.headers as Record<string, string> | undefined) }
      if (init.body && typeof init.body === "string") headers["Content-Type"] = "application/json"
      const r = await fetch(path, { credentials: "same-origin", ...init, headers, signal: ctrl.signal })
      const parsed = await readResponsePayload(r)
      if (!r.ok) {
        const msg = describeHttpFailure(r.status, (parsed.data as any)?.error, r.statusText)
        const err = new ApiError(msg, { status: r.status, kind: "http", payload: parsed.data, path, method })
        if (method === "GET" && i < attempts - 1 && !init.signal?.aborted && [502, 503, 504].includes(r.status)) {
          await new Promise((res) => setTimeout(res, 450))
          continue
        }
        if (r.status >= 500) trackApiFailure(path, "HTTP " + r.status)
        throw err
      }
      if (!parsed.isJSON) {
        trackApiFailure(path, "bad_response")
        throw new ApiError("接口返回了异常内容（可能是旧页面缓存、登录跳转或网关拦截），请刷新页面后重试", {
          status: r.status, kind: "bad_response", payload: { sample: parsed.text.slice(0, 120) }, path, method,
        })
      }
      return parsed.data as T
    } catch (e: any) {
      if (e instanceof ApiError) throw e
      lastErr = e
      if (init.signal?.aborted) {
        // 调用方主动取消（如切换会话/离开页面）：统一抛出 AbortError，不记失败、不显示红色报错。
        if (isAbortError(e)) throw e
        const cancelled = new Error("请求已取消")
        cancelled.name = "AbortError"
        throw cancelled
      }
      const aborted = isAbortError(e)
      if (aborted) {
        if (i === attempts - 1) trackApiFailure(path, "timeout")
        throw new ApiError(`请求超时（${timeoutSec} 秒内服务器没有响应），请稍后重试`, { kind: "timeout", path, method })
      }
      const offline = isOffline()
      if (offline) {
        if (i === attempts - 1) trackApiFailure(path, "offline")
        throw new ApiError("当前设备处于离线状态，请联网后重试", { kind: "offline", path, method })
      }
      if (i < attempts - 1) {
        await new Promise((res) => setTimeout(res, 350))
        continue
      }
      trackApiFailure(path, "network: " + (e?.message || "fetch failed"))
      throw new ApiError("网络请求没有到达服务器（可能网络中断、切换网络或服务暂时不可达），已重试，请稍后再试", { kind: "network", path, method })
    } finally {
      clearTimeout(timer)
      init.signal?.removeEventListener("abort", onAbort)
    }
  }
  throw lastErr instanceof Error ? lastErr : new ApiError("请求没有完成，请稍后重试", { kind: "network", path, method })
}

/** 统一二进制/文本下载请求：复用超时、离线/网络/HTTP 错误分类，导出失败不再只给笼统提示。 */
export async function apiBlob(path: string, opts: RequestInit & { timeoutMs?: number } = {}): Promise<Blob> {
  const { timeoutMs = 120000, ...init } = opts
  const method = (init.method || "GET").toUpperCase()
  const timeoutSec = Math.max(1, Math.round(timeoutMs / 1000))
  const ctrl = new AbortController()
  const timer = setTimeout(() => ctrl.abort(), timeoutMs)
  const onAbort = () => ctrl.abort()
  if (init.signal) {
    if (init.signal.aborted) ctrl.abort()
    else init.signal.addEventListener("abort", onAbort, { once: true })
  }
  try {
    const headers: Record<string, string> = { ...(init.headers as Record<string, string> | undefined) }
    if (init.body && typeof init.body === "string") headers["Content-Type"] = "application/json"
    const r = await fetch(path, { credentials: "same-origin", ...init, headers, signal: ctrl.signal })
    if (!r.ok) {
      const parsed = await readResponsePayload(r)
      const msg = describeHttpFailure(r.status, (parsed.data as any)?.error, r.statusText)
      if (r.status >= 500) trackApiFailure(path, "HTTP " + r.status)
      throw new ApiError(msg, { status: r.status, kind: "http", payload: parsed.data, path, method })
    }
    return await r.blob()
  } catch (e: any) {
    if (e instanceof ApiError) throw e
    if (init.signal?.aborted) {
      if (isAbortError(e)) throw e
      const cancelled = new Error("请求已取消")
      cancelled.name = "AbortError"
      throw cancelled
    }
    if (isAbortError(e)) {
      trackApiFailure(path, "timeout")
      throw new ApiError(`请求超时（${timeoutSec} 秒内服务器没有响应），请稍后重试`, { kind: "timeout", path, method })
    }
    if (isOffline()) {
      trackApiFailure(path, "offline")
      throw new ApiError("当前设备处于离线状态，请联网后重试", { kind: "offline", path, method })
    }
    trackApiFailure(path, "network: " + (e?.message || "fetch failed"))
    throw new ApiError("网络请求没有到达服务器（可能网络中断、切换网络或服务暂时不可达），请稍后再试", { kind: "network", path, method })
  } finally {
    clearTimeout(timer)
    init.signal?.removeEventListener("abort", onAbort)
  }
}

export type ChatEvent =
  | { type: "meta"; session_id: string; user_message_id?: number; model: string; model_name: string; route: string }
  | {
      type: "intent"; primary: string; label: string; confidence: number; source: string; signals?: string[]
      auto_web?: boolean; auto_files?: boolean; need_web?: boolean; need_files?: boolean; ambiguous?: boolean; clarify?: string; deep?: boolean
      normalized?: string; was_incomplete?: boolean; completion_notes?: string[]; clarity?: string; is_followup?: boolean
      subtasks?: { goal: string; type: string; needs?: string[] }[]
    }
  | { type: "context"; compacted: boolean; dropped: number; kept: number; summary_chars?: number }
  | { type: "sources"; items: Source[] }
  | { type: "web_status"; state?: "searching" | "done"; ok: boolean; count?: number; message?: string }
  | { type: "kb"; items: { file_id: string; name: string; snippet: string; offset?: number }[] }
  | { type: "think_start"; at: number }
  | { type: "reasoning"; text: string }
  | { type: "delta"; text: string }
  | { type: "tool"; name: string; summary: string }
  | { type: "tool_confirm"; id: number; name: string; summary: string }
  | { type: "done"; message_id: number; content: string; model: string; cost_micro: number; charged: boolean; thought_ms?: number }
  | { type: "error"; message: string }
  | { type: "route"; target: "agent"; session_id?: string; message: string; original?: string; reason?: string }

export async function* chatStream(body: Record<string, any>, signal?: AbortSignal): AsyncGenerator<ChatEvent> {
  let r: Response
  try {
    r = await fetch("/api/chat", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
      signal,
    })
  } catch (e: any) {
    if (e?.name === "AbortError") throw e
    if (isOffline()) {
      trackApiFailure("/api/chat", "offline")
      throw new Error("当前设备处于离线状态，刚才的消息还没发出去；恢复联网后再点「发送」即可")
    }
    trackApiFailure("/api/chat", "network: " + (e?.message || "fetch failed"))
    throw new Error("聊天请求没有连上服务器（可能网络刚切换或站点正在更新）；输入还在，稍等几秒再点「发送」或「重试」")
  }
  if (!r.ok || !r.body) {
    const parsed = await readResponsePayload(r)
    const msg = describeHttpFailure(r.status || 500, (parsed.data as any)?.error, r.statusText)
    if ((r.status || 0) >= 500) trackApiFailure("/api/chat", "HTTP " + r.status)
    throw new Error(msg)
  }
  const ct = (r.headers.get("content-type") || "").toLowerCase()
  if (!ct.includes("text/event-stream")) {
    const parsed = await readResponsePayload(r)
    const sample = parsed.text.replace(/<[^>]+>/g, " ").replace(/\s+/g, " ").trim().slice(0, 80)
    trackApiFailure("/api/chat", "bad_response")
    throw new Error("聊天接口返回的不是流式数据，可能页面缓存过期或登录已失效；请刷新页面后再试" + (sample ? `（返回内容：${sample}）` : ""))
  }
  const reader = r.body.getReader()
  const dec = new TextDecoder()
  let buf = ""
  for (;;) {
    let chunk: ReadableStreamReadResult<Uint8Array>
    try {
      chunk = await reader.read()
    } catch (e: any) {
      if (e?.name === "AbortError") throw e
      trackApiFailure("/api/chat", "stream: " + (e?.message || "interrupted"))
      throw new Error("回答传到一半连接断了（可能切换了网络）；已经生成的内容会保留，可以点「重试」或稍后再试")
    }
    const { value, done } = chunk
    if (done) break
    buf += dec.decode(value, { stream: true })
    let idx
    while ((idx = buf.indexOf("\n\n")) >= 0) {
      const chunk = buf.slice(0, idx)
      buf = buf.slice(idx + 2)
      for (const line of chunk.split("\n")) {
        if (!line.startsWith("data:")) continue
        try {
          yield JSON.parse(line.slice(5).trim()) as ChatEvent
        } catch {
          /* 忽略坏块 */
        }
      }
    }
  }
}