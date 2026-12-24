import { api } from "./api"

export type PushStatus = {
  public_key: string
  count: number
  subscribed: boolean
  max: number
  subject_configured?: boolean
  subject?: string
}

/** 浏览器是否具备标准 Push API + Service Worker + Notification 能力。 */
export function pushSupported(): boolean {
  return typeof window !== "undefined" && "serviceWorker" in navigator && "PushManager" in window && "Notification" in window
}

/** Web Push applicationServerKey 需要 Uint8Array（base64url）。 */
function urlBase64ToUint8Array(base64String: string): Uint8Array<ArrayBuffer> {
  const padding = "=".repeat((4 - (base64String.length % 4)) % 4)
  const base64 = (base64String + padding).replace(/-/g, "+").replace(/_/g, "/")
  const raw = atob(base64)
  const bytes = new Uint8Array(raw.length)
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i)
  return bytes
}

function sameKey(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) return false
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false
  return true
}

export function getPushStatus(): Promise<PushStatus> {
  return api<PushStatus>("/api/push/status")
}

/** 申请通知权限并向浏览器订阅 Web Push，再把标准 PushSubscription 交给服务端保存。 */
export async function enablePush(publicKey: string): Promise<PushStatus> {
  if (!pushSupported()) throw new Error("当前浏览器不支持后台推送；请用最新版 Chrome / Edge，iPhone 需先「添加到主屏幕」")
  const permission = await Notification.requestPermission()
  if (permission !== "granted") throw new Error("浏览器没有允许通知，请在站点权限里允许通知后重试")
  const reg = await navigator.serviceWorker.ready
  const wantKey = urlBase64ToUint8Array(publicKey)
  let sub = await reg.pushManager.getSubscription()
  // 服务端轮换 VAPID 密钥后，浏览器里旧订阅仍绑定旧公钥；先退订再按新公钥重新订阅。
  if (sub) {
    const cur = sub.options.applicationServerKey
    if (!cur || !sameKey(new Uint8Array(cur as ArrayBuffer), wantKey)) {
      await sub.unsubscribe().catch(() => { /* 忽略 */ })
      sub = null
    }
  }
  if (!sub) {
    sub = await reg.pushManager.subscribe({
      userVisibleOnly: true,
      applicationServerKey: wantKey,
    })
  }
  const raw = sub.toJSON()
  await api("/api/push/subscribe", {
    method: "POST",
    body: JSON.stringify({ endpoint: raw.endpoint, keys: raw.keys || {}, ua: navigator.userAgent }),
  })
  return getPushStatus()
}

/** 在当前设备取消浏览器订阅并从服务端移除；即使服务端失败也继续本地退订。 */
export async function disablePush(): Promise<PushStatus> {
  if (!pushSupported()) return getPushStatus()
  const reg = await navigator.serviceWorker.ready
  const sub = await reg.pushManager.getSubscription()
  if (sub) {
    await api("/api/push/subscribe", { method: "DELETE", body: JSON.stringify({ endpoint: sub.endpoint }) }).catch(() => { /* 本地退订仍继续 */ })
    await sub.unsubscribe().catch(() => { /* 忽略 */ })
  }
  return getPushStatus()
}
