export type Keymap = Record<string, string>

export type KeyActionDef = { id: string; label: string; hint: string; group: string; def: string }

export const KEY_ACTIONS: KeyActionDef[] = [
  { id: "open-palette", label: "打开搜索与命令面板", hint: "任意登录页面可用", group: "全局", def: "mod+k" },
  { id: "new-chat", label: "新建对话", hint: "回到对话页开始新对话", group: "全局", def: "mod+shift+o" },
  { id: "focus-composer", label: "聚焦输入框", hint: "页面不在输入状态时生效", group: "对话", def: "/" },
  { id: "toggle-sidebar", label: "显示 / 收起侧栏", hint: "桌面端切换左侧导航栏", group: "界面", def: "mod+b" },
  { id: "open-settings", label: "打开设置", hint: "进入设置独立页面", group: "导航", def: "mod+," },
  { id: "open-workspace", label: "打开工作区", hint: "进入工作区 Agent 页面", group: "导航", def: "mod+shift+e" },
]

export const KEYMAP_STORAGE = "bs_keymap"
export const KEYMAP_EVENT = "bs:keymap-changed"

export function defaultKeymap(): Keymap {
  const m: Keymap = {}
  for (const a of KEY_ACTIONS) m[a.id] = a.def
  return m
}

export function loadKeymap(): Keymap {
  const base = defaultKeymap()
  try {
    const raw = JSON.parse(localStorage.getItem(KEYMAP_STORAGE) || "{}")
    if (raw && typeof raw === "object") {
      for (const a of KEY_ACTIONS) {
        if (typeof raw[a.id] === "string" && raw[a.id].trim()) base[a.id] = raw[a.id].trim()
      }
    }
  } catch { /* 忽略损坏数据 */ }
  return base
}

export function saveKeymap(m: Keymap) {
  try { localStorage.setItem(KEYMAP_STORAGE, JSON.stringify(m)) } catch { /* 忽略 */ }
  try { window.dispatchEvent(new CustomEvent(KEYMAP_EVENT, { detail: m })) } catch { /* 忽略 */ }
}

export function resetKeymap(): Keymap {
  const d = defaultKeymap()
  saveKeymap(d)
  return d
}

const KEY_LABEL: Record<string, string> = {
  arrowup: "↑", arrowdown: "↓", arrowleft: "←", arrowright: "→",
  escape: "Esc", enter: "Enter", tab: "Tab", backspace: "Backspace", delete: "Delete",
  " ": "Space", space: "Space",
}

/** 把键盘事件规范化为组合键字符串：mod 同时代表 Ctrl 与 ⌘。 */
export function comboFromEvent(e: Pick<KeyboardEvent, "key" | "ctrlKey" | "metaKey" | "altKey" | "shiftKey">): string {
  const lower = (e.key || "").toLowerCase()
  if (["control", "meta", "shift", "alt", "os", "capslock"].includes(lower)) return ""
  if (lower === "escape") return ""
  const parts: string[] = []
  if (e.ctrlKey || e.metaKey) parts.push("mod")
  if (e.altKey) parts.push("alt")
  if (e.shiftKey) parts.push("shift")
  let key = lower
  if (key === " ") key = "space"
  parts.push(key)
  return parts.join("+")
}

export function comboLabel(combo: string): string {
  if (!combo) return "未设置"
  return combo.split("+").map((part) => {
    if (part === "mod") return "Ctrl / ⌘"
    if (part === "shift") return "Shift"
    if (part === "alt") return "Alt"
    return KEY_LABEL[part] || (part.length === 1 ? part.toUpperCase() : part[0].toUpperCase() + part.slice(1))
  }).join(" + ")
}

export function matchCombo(e: KeyboardEvent, combo: string): boolean {
  if (!combo) return false
  const norm = comboFromEvent(e)
  if (!norm) return false
  // 单独 "/" 不应匹配 Ctrl+/ 或 ⌘/；其它带修饰键的按完整组合精确匹配。
  return norm === combo
}

export function findKeyConflicts(m: Keymap): Record<string, string> {
  const byCombo = new Map<string, string[]>()
  for (const a of KEY_ACTIONS) {
    const c = (m[a.id] || "").trim()
    if (!c) continue
    byCombo.set(c, [...(byCombo.get(c) || []), a.id])
  }
  const conflicts: Record<string, string> = {}
  for (const a of KEY_ACTIONS) {
    const c = (m[a.id] || "").trim()
    const list = c ? (byCombo.get(c) || []) : []
    if (list.length > 1) {
      const other = list.find((id) => id !== a.id)
      const otherLabel = KEY_ACTIONS.find((x) => x.id === other)?.label || other || ""
      conflicts[a.id] = `与「${otherLabel}」冲突`
    }
  }
  return conflicts
}
