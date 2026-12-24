// 本机离线缓存：把最近对话列表与会话正文存在浏览器 IndexedDB（使用轻量标准封装 idb）。
// 只用于断网时只读回看；不缓存 API Key、设置或游客身份令牌以外的敏感数据。
// 所有写入/读取失败都静默降级（隐私模式或存储已满时不影响在线聊天）。
import { openDB as openIDB, type DBSchema, type IDBPDatabase } from "idb"

const DB_NAME = "badseed-offline"
const DB_VERSION = 1
const STORE_SESSIONS = "sessions"
const STORE_MESSAGES = "messages"
const MAX_SESSIONS = 20
const MAX_MESSAGES = 200

type CachedSessions = { uid: string; sessions: any[]; updatedAt: number }
type CachedConversation = { key: string; uid: string; sid: string; session: any; messages: any[]; updatedAt: number }
type OfflineDB = DBSchema & {
  sessions: { key: string; value: CachedSessions }
  messages: { key: string; value: CachedConversation }
}

let dbPromise: Promise<IDBPDatabase<OfflineDB> | null> | null = null

function openDB(): Promise<IDBPDatabase<OfflineDB> | null> {
  if (dbPromise) return dbPromise
  dbPromise = (async () => {
    try {
      if (typeof indexedDB === "undefined") return null
      return await openIDB<OfflineDB>(DB_NAME, DB_VERSION, {
        upgrade(db) {
          if (!db.objectStoreNames.contains(STORE_SESSIONS)) db.createObjectStore(STORE_SESSIONS, { keyPath: "uid" })
          if (!db.objectStoreNames.contains(STORE_MESSAGES)) db.createObjectStore(STORE_MESSAGES, { keyPath: "key" })
        },
      })
    } catch {
      return null
    }
  })()
  return dbPromise
}

export async function saveCachedSessions(uid: string, sessions: any[]): Promise<void> {
  if (!uid) return
  const db = await openDB()
  if (!db) return
  try {
    const clean: CachedSessions = { uid, sessions: (sessions || []).slice(0, MAX_SESSIONS), updatedAt: Date.now() }
    await db.put(STORE_SESSIONS, clean)
  } catch { /* 忽略 */ }
}

export async function getCachedSessions(uid: string): Promise<any[]> {
  if (!uid) return []
  const db = await openDB()
  if (!db) return []
  try {
    const row = await db.get(STORE_SESSIONS, uid)
    return row?.sessions || []
  } catch {
    return []
  }
}

export async function saveCachedConversation(uid: string, session: any, messages: any[]): Promise<void> {
  if (!uid || !session?.id) return
  const db = await openDB()
  if (!db) return
  try {
    const sid = String(session.id)
    const clean: CachedConversation = {
      key: uid + "|" + sid,
      uid,
      sid,
      session: { id: sid, title: session.title || "新对话" },
      messages: (messages || []).slice(-MAX_MESSAGES),
      updatedAt: Date.now(),
    }
    await db.put(STORE_MESSAGES, clean)
    // 每个账号只保留最近 MAX_SESSIONS 个会话正文，避免长期占满本机存储。
    const all = await db.getAll(STORE_MESSAGES)
    const mine = all.filter((x) => x.uid === uid).sort((a, b) => b.updatedAt - a.updatedAt)
    if (mine.length > MAX_SESSIONS) {
      const tx = db.transaction(STORE_MESSAGES, "readwrite")
      await Promise.all(mine.slice(MAX_SESSIONS).map((x) => tx.store.delete(x.key)))
      await tx.done
    }
  } catch { /* 忽略 */ }
}

export async function getCachedConversation(uid: string, sid: string): Promise<{ session: any; messages: any[] } | null> {
  if (!uid || !sid) return null
  const db = await openDB()
  if (!db) return null
  try {
    const row = await db.get(STORE_MESSAGES, uid + "|" + sid)
    if (!row || !row.session || !Array.isArray(row.messages)) return null
    return { session: row.session, messages: row.messages }
  } catch {
    return null
  }
}

export async function deleteCachedConversation(uid: string, sid: string): Promise<void> {
  if (!uid || !sid) return
  const db = await openDB()
  if (!db) return
  try {
    await db.delete(STORE_MESSAGES, uid + "|" + sid)
  } catch { /* 忽略 */ }
}

export async function deleteCachedSessionAnyUid(sid: string): Promise<void> {
  if (!sid) return
  const db = await openDB()
  if (!db) return
  try {
    const all = await db.getAll(STORE_MESSAGES)
    const hits = all.filter((x) => x.sid === sid)
    if (!hits.length) return
    const tx = db.transaction(STORE_MESSAGES, "readwrite")
    await Promise.all(hits.map((x) => tx.store.delete(x.key)))
    await tx.done
  } catch { /* 忽略 */ }
}

/** 是否属于断网/连不上服务器的失败（区别于 404/500 等服务端明确响应）。 */
export function isOfflineFailure(e: any): boolean {
  const kind = e?.kind
  if (kind === "offline" || kind === "network" || kind === "timeout") return true
  if (typeof navigator !== "undefined" && navigator.onLine === false) return true
  const msg = String(e?.message || "")
  return /离线|断网|网络|连不上|无法连接|Failed to fetch|NetworkError|Load failed/i.test(msg)
}
// 离线启动身份快照：仅用于断网刷新时继续显示已登录界面与最近记录；
// 不保存登录令牌（令牌仍在 HttpOnly Cookie），联网后以服务器 /api/session 为准。
const ME_KEY = "bs_me_cache_v1"
const ME_TTL = 7 * 24 * 3600 * 1000
export function saveCachedMe(me: any): void {
  try {
    if (!me || !me.user) return
    localStorage.setItem(ME_KEY, JSON.stringify({ me, at: Date.now() }))
  } catch { /* 忽略 */ }
}
export function readCachedMe(): any | null {
  try {
    const raw = localStorage.getItem(ME_KEY)
    if (!raw) return null
    const d = JSON.parse(raw)
    if (!d?.me?.user || Date.now() - Number(d.at || 0) > ME_TTL) return null
    return d.me
  } catch {
    return null
  }
}
export function clearCachedMe(): void {
  try { localStorage.removeItem(ME_KEY) } catch { /* 忽略 */ }
}

// 模型列表快照：离线打开缓存对话时仍能显示模型名与来源，不显示成内部 ID。
const MODELS_KEY = "bs_models_cache_v1"
export function saveCachedModels(models: any[], auto: any): void {
  try { localStorage.setItem(MODELS_KEY, JSON.stringify({ models: models || [], auto: auto || null, at: Date.now() })) } catch { /* 忽略 */ }
}
export function readCachedModels(): { models: any[]; auto: any } | null {
  try {
    const raw = localStorage.getItem(MODELS_KEY)
    if (!raw) return null
    const d = JSON.parse(raw)
    if (!Array.isArray(d?.models)) return null
    if (Date.now() - Number(d.at || 0) > 7 * 24 * 3600 * 1000) return null
    return { models: d.models, auto: d.auto || null }
  } catch { return null }
}

// 断网待发送队列：只存文字消息，按账号隔离保存在 localStorage（最多 20 条）。
export type OutboxItem = { id: string; sessionId: string | null; text: string; createdAt: number }
const outboxKey = (uid: string) => "bs_outbox_v1_" + uid
export function readOutbox(uid: string): OutboxItem[] {
  if (!uid) return []
  try {
    const raw = localStorage.getItem(outboxKey(uid))
    const arr = raw ? JSON.parse(raw) : []
    if (!Array.isArray(arr)) return []
    return arr.filter((x) => x && typeof x.text === "string" && x.text.trim()).slice(-20)
  } catch { return [] }
}
export function writeOutbox(uid: string, list: OutboxItem[]): void {
  if (!uid) return
  try {
    const clean = (list || []).filter((x) => x && x.text?.trim()).slice(-20)
    if (clean.length) localStorage.setItem(outboxKey(uid), JSON.stringify(clean))
    else localStorage.removeItem(outboxKey(uid))
  } catch { /* 忽略 */ }
}
