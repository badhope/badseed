import { useEffect, useRef, useState } from "react"
import { api, apiBlob, type Model } from "../api"
import { Markdown } from "../components/Markdown"
import { IconBack, IconClose, IconDownload, IconExpand, IconExternal, IconFolder, IconGlobe, IconPencil, IconPin, IconPlus, IconRefresh, IconSearch, IconSend, IconStop, IconTerminal, IconTrash } from "../components/Icons"
import { copyText, fmtDateTime, fmtSize } from "../utils"
import { uiConfirm, uiPrompt } from "../components/DialogHost"
import { useLeaveGuard } from "../hooks/useLeaveGuard"
import { SeedLine, type SeedStat, type SeedAction } from "../components/SeedLine"
import PtyTerminal from "../components/PtyTerminal"
import { BrowserPanel } from "../components/BrowserPanel"
import { usePagedList } from "../hooks/usePagedList"
import { ListLoadMore } from "../components/PageState"

type AgentEvent = {
  id: number
  task_id: string
  type: string
  name: string
  summary: string
  input?: string
  output?: string
  status: "waiting" | "approved" | "running" | "done" | "error" | "denied" | "cancelled"
  approval?: string
  created_at: number
  done_at?: number
}

type AgentChange = {
  path: string
  status: "added" | "modified" | "deleted"
}

type AgentSubtask = {
  id: string
  parent_task_id: string
  description?: string
  mode: "read" | "write"
  model?: string
  model_name?: string
  max_rounds?: number
  status: "queued" | "running" | "done" | "error" | "cancelled"
  result?: string
  error?: string
  rounds?: number
  prompt_tokens?: number
  completion_tokens?: number
  created_at: number
  finished_at?: number
}

type AgentTask = {
  id: string
  session_id: string
  prompt: string
  model: string
  model_name?: string
  status: "queued" | "running" | "waiting" | "done" | "error" | "cancelled"
  permission_mode?: "auto" | "confirm" | "plan"
  reasoning?: string
  goal?: boolean
  sandbox_offline?: boolean
  budget_tokens?: number
  budget_cost_micro?: number
  budget_rounds?: number
  budget_seconds?: number
  role?: string
  rolled_back?: boolean
  snapshot_ready?: boolean
  can_rollback?: boolean
  worktree?: string
  worktree_merged?: boolean
  worktree_discarded?: boolean
  can_merge_worktree?: boolean
  can_discard_worktree?: boolean
  changes?: AgentChange[]
  live_text?: string
  result?: string
  error?: string
  rounds?: number
  created_at: number
  updated_at: number
  finished_at?: number
  events?: AgentEvent[]
  subtasks?: AgentSubtask[]
}

type TaskCheckpoint = { key: string; label: string; state: "done" | "active" | "wait" | "stopped"; hint: string }

/** 从持久化的任务状态与工具事件推导四个阶段检查点，刷新 / 重开任务后仍能看出上次做到哪。 */
function taskCheckpoints(t: AgentTask): TaskCheckpoint[] {
  const evs = t.events || []
  const hasWork = evs.some((e) => e.type === "tool" || e.name !== "goal_check") || (t.changes?.length || 0) > 0 || !!t.result
  const hasVerify = evs.some((e) => ["bash", "diagnose", "format", "lsp", "goal_check"].includes(e.name) && e.status === "done") || evs.some((e) => e.name === "goal_check")
  const stopped = t.status === "error" || t.status === "cancelled"
  const running = t.status === "queued" || t.status === "running" || t.status === "waiting"
  const done = t.status === "done"
  return [
    { key: "understand", label: "理解", state: t.status === "queued" ? "active" : "done", hint: "已收到任务描述并明确目标" },
    { key: "execute", label: "执行", state: t.status === "queued" ? "wait" : running ? "active" : stopped ? (hasWork ? "done" : "stopped") : done ? "done" : "wait", hint: hasWork ? `已执行 ${evs.length} 个步骤` : "等待开始读写文件或运行命令" },
    { key: "verify", label: "验证", state: hasVerify ? (stopped && !done ? "stopped" : "done") : done ? "done" : running && hasWork ? "wait" : stopped ? "stopped" : "wait", hint: hasVerify ? "已运行测试/诊断或收敛检查" : "等待验证步骤" },
    { key: "deliver", label: "交付", state: done ? "done" : stopped ? "stopped" : running && hasWork ? "active" : "wait", hint: done ? (t.changes?.length ? `已交付 ${t.changes.length} 个文件改动` : "任务已完成") : "完成后可下载或预览产物" },
  ]
}

function checkpointResumeText(t: AgentTask, stages: TaskCheckpoint[]): string {
  const doneCount = stages.filter((s) => s.state === "done").length
  const where = stages.find((s) => s.state === "active" || s.state === "stopped")?.label || "执行"
  const evs = t.events || []
  return `继续上次未完成的任务，先检查当前工作区状态和已完成内容，不要重复已经做过的工作。\n\n【原任务】\n${t.prompt}\n\n${t.error ? `【上次出错】\n${t.error}\n\n` : ""}【上次进度】\n停在「${where}」阶段，已完成 ${doneCount} / ${stages.length} 个阶段${evs.length ? `，记录 ${evs.length} 个执行步骤` : ""}${t.changes?.length ? `，已改动 ${t.changes.length} 个文件` : ""}。\n\n【接下来】\n`
}

type Project = {
  id: string
  name: string
  dir?: string
  threads: number
}

// 当前工作区项目上下文：服务端优先读 project_id 参数，未显式传参的原始链接 / iframe / EventSource 靠这个同源 Cookie 识别项目目录。
const WORKSPACE_PROJECT_COOKIE = "bs_ws_project"
function setWorkspaceProjectCookie(projectId: string) {
  if (typeof document === "undefined") return
  if (projectId) document.cookie = `${WORKSPACE_PROJECT_COOKIE}=${encodeURIComponent(projectId)}; path=/; max-age=2592000; SameSite=Lax`
  else document.cookie = `${WORKSPACE_PROJECT_COOKIE}=; path=/; max-age=0; SameSite=Lax`
}
function readWorkspaceProjectCookie(): string {
  if (typeof document === "undefined") return ""
  try {
    const m = document.cookie.match(new RegExp("(?:^|;\\s*)" + WORKSPACE_PROJECT_COOKIE + "=([^;]+)"))
    return m ? decodeURIComponent(m[1]) : ""
  } catch { return "" }
}

type AgentRole = {
  id: string
  name: string
  description: string
}

type TaskHunkInfo = {
  index: number
  key: string
  header: string
  added: number
  removed: number
  accepted: boolean
}

type TaskChangeDetail = {
  path: string
  status: "added" | "modified" | "deleted" | ""
  diff: string
  can_rollback: boolean
  can_hunk: boolean
  hunks: TaskHunkInfo[]
  file_accepted: boolean
  accepted_hunks: number
  total_hunks: number
}

type TaskReviewState = {
  task: string
  changes: TaskChangeDetail[]
  can_rollback: boolean
  rolled_back: boolean
}

type ReviewTarget = { path: string; hunk_key: string }

type WFilePreview = {
  path: string
  name: string
  size: number
  mod_time: number
  kind: "text" | "html" | "image" | "pdf" | "binary" | string
  mime: string
  binary: boolean
  preview?: string
  hex_dump?: string[]
  truncated: boolean
  preview_bytes: number
  limit_bytes: number
  line_count?: number
}

type TrashEntry = {
  id: string
  path: string
  name: string
  size: number
  deleted_at: number
}

type PreviewState = {
  path: string
  kind: string
  text?: string
  html?: string
  url?: string
  mode?: "preview" | "source"
  loading?: boolean
  error?: string
  meta?: WFilePreview
  dims?: { w: number; h: number }
}

function reviewItemKey(path: string, key: string) { return path + "\u0000" + key }

function previewKindLabel(kind: string): string {
  if (kind === "html") return "沙箱预览"
  if (kind === "text") return "文本"
  if (kind === "image") return "图片"
  if (kind === "pdf") return "PDF"
  if (kind === "binary") return "二进制"
  if (kind === "live") return "实时"
  return "文件"
}

type DiffLineView = { kind: "add" | "del" | "ctx" | "meta"; text: string; oldNo?: number; newNo?: number; side?: "new" | "old" }

type DiffHunkView = {
  header: string
  lines: DiffLineView[]
}

type DiffComment = {
  id: number
  task_id: string
  path: string
  side: "new" | "old"
  line: number
  body: string
  resolved: boolean
  created_at: number
}

function parseUnifiedDiff(diff: string): DiffHunkView[] {
  const hunks: DiffHunkView[] = []
  let cur: DiffHunkView | null = null
  let oldNo = 0
  let newNo = 0
  for (const raw of (diff || "").replace(/\n+$/, "").split("\n")) {
    if (raw.startsWith("@@")) {
      const m = raw.match(/^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/)
      oldNo = m ? Number(m[1]) : 1
      newNo = m ? Number(m[2]) : 1
      cur = { header: raw, lines: [] }
      hunks.push(cur)
      continue
    }
    if (!cur) continue
    if (raw.startsWith("diff --git") || raw.startsWith("index ") || raw.startsWith("--- ") || raw.startsWith("+++ ")) continue
    if (raw.startsWith("\\ No newline")) {
      cur.lines.push({ kind: "meta", text: raw })
      continue
    }
    if (raw.startsWith("+")) cur.lines.push({ kind: "add", text: raw.slice(1), newNo: newNo++, side: "new" })
    else if (raw.startsWith("-")) cur.lines.push({ kind: "del", text: raw.slice(1), oldNo: oldNo++, side: "old" })
    else if (raw.startsWith(" ")) cur.lines.push({ kind: "ctx", text: raw.slice(1), oldNo: oldNo++, newNo: newNo++, side: "new" })
    else if (raw === "") cur.lines.push({ kind: "ctx", text: "", oldNo: oldNo++, newNo: newNo++, side: "new" })
  }
  return hunks
}

type AgentSession = {
  session_id: string
  title: string
  task_id: string
  prompt: string
  status: string
  updated_at: number
  pinned?: boolean
  archived?: boolean
  tags?: string
  project_id?: string
}

type SiteItem = { id: string; slug: string; title: string; path: string; created_at: number; updated_at: number }

type WFile = {
  path: string
  name: string
  is_dir: boolean
  size: number
  mod_time: number
  preview: boolean
  ext?: string
}

type AgentVersion = { seq: number; label: string; created_at: number; baseline?: boolean }

type GitFileStatus = { path: string; index: string; worktree: string; label: string }
type GitRepoState = { is_repo: boolean; branch: string; upstream?: string; ahead: number; behind: number; files: GitFileStatus[]; clean: boolean; git_ok: boolean; sandbox: boolean }
type TerminalInfo = { id: string; command: string; pgid: number; running: boolean; interactive?: boolean; pty?: boolean; cols?: number; rows?: number; exit_code: number; started_at: string; log_size: number; log: string; preview_port?: number; network?: string; limit_reason?: string }
type LSPTool = { key: string; name: string; installed: boolean; path: string }
type GitWorktree = { path: string; branch: string; head: string; main: boolean; status?: string; changed?: number; ahead?: number; behind?: number }
type GitGraphCommit = { hash: string; short: string; parents: string[]; refs: string[]; author: string; date: string; subject: string }
type SandboxStatus = {
  sandbox: boolean; strict: boolean; sandbox_mode: string
  cgroup: { available: boolean; backend: string; reason?: string }
  proxy: { available: boolean; socat: boolean; reason?: string }
}
type RuntimeInfo = { git: GitRepoState; worktrees?: GitWorktree[]; terminals: TerminalInfo[]; sandbox: boolean; sandbox_policy?: { network?: string }; resources?: SandboxStatus; browser?: { enabled: boolean; available: boolean; command?: string; error?: string }; lsp: { tools: LSPTool[] } }

type GitRemoteInfo = {
  name: string
  url: string
  push_url?: string
  host?: string
  owner?: string
  repo?: string
  project_path?: string
  provider: string
  web_url?: string
}

type GitProviderInfo = {
  provider: string
  host?: string
  owner?: string
  repo?: string
  remote?: string
  remote_url?: string
  web_url?: string
  cli?: string
  cli_installed?: boolean
  cli_authenticated?: boolean
  token_env?: string
  available?: boolean
  method?: string
  guidance?: string
}

type GitCommitInfo = { hash: string; subject: string; author: string; date: string }
type GitFileStat = { path: string; additions: number; deletions: number; binary?: boolean }

type GitCompareInfo = {
  base: string
  head: string
  base_ref: string
  head_ref: string
  merge_base?: string
  ahead: number
  behind: number
  commits: GitCommitInfo[]
  files: GitFileStat[]
  additions: number
  deletions: number
  diff?: string
  diff_truncated?: boolean
  files_truncated?: boolean
  message?: string
}

type GitPRDraftInfo = {
  title: string
  body: string
  base: string
  head: string
  remote?: string
  provider: GitProviderInfo
  compare: GitCompareInfo
}

function gitProviderLabel(provider?: string): string {
  switch (provider) {
    case "github": return "GitHub"
    case "gitlab": return "GitLab"
    case "gitee": return "Gitee"
    case "gitcode": return "GitCode"
    case "local": return "本地"
    case "none": return "未配置远程"
    case "unknown": return "其他平台"
    default: return provider || "未知"
  }
}

const STATUS_LABEL: Record<string, string> = {
  queued: "排队中", running: "运行中", waiting: "等待确认", done: "已完成", error: "失败", cancelled: "已取消",
}

const TOOL_LABEL: Record<string, string> = {
  ls: "浏览目录", read: "读取文件", write: "写入文件", edit: "编辑文件", apply_patch: "应用补丁", todowrite: "更新待办",
  grep: "搜索", glob: "查找文件", bash: "运行命令", webfetch: "抓取网页", diagnose: "项目诊断", lsp: "LSP 查询", format: "自动格式化", task: "子智能体",
  skill: "加载技能", hook: "工作区钩子", plugin: "工作区插件", context: "上下文压缩", mcp: "MCP", recover: "断点恢复",
  websearch: "联网搜索", repomap: "代码地图", git_read: "Git 查询", git_write: "Git 操作", terminal: "后台终端",
  goal_check: "目标验收检查", prompt_guard: "提示注入防护", security: "安全防护", budget: "任务预算", model_compat: "模型兼容",
  usage: "用量统计",
}

const CHANGE_LABEL: Record<string, string> = { added: "新增", modified: "修改", deleted: "删除" }

const AGENT_COMMANDS = [
  { cmd: "plan", desc: "先只读规划，不改文件", role: "general", mode: "plan" as const },
  { cmd: "engineer", desc: "全栈工程实现与验证", role: "engineer" },
  { cmd: "frontend", desc: "前端设计、响应式与浏览器验收", role: "frontend" },
  { cmd: "debug", desc: "调试排错：复现、根因、最小修复", role: "debugger" },
  { cmd: "review", desc: "代码审查（只读）", role: "reviewer", mode: "plan" as const },
  { cmd: "test", desc: "测试工程：设计矩阵并实际运行", role: "tester" },
  { cmd: "security", desc: "安全审计（只读）", role: "security", mode: "plan" as const },
  { cmd: "design", desc: "架构与方案权衡（先调研）", role: "architect", mode: "plan" as const },
]

const EXAMPLES = [
  "在当前工作区做一个待办事项网页，包含新增/完成/删除，并用命令验证文件正常",
  "写一个 Python 数据清洗脚本，生成示例 CSV 并运行它，把统计结果保存成报告",
  "查看工作区现有文件，修掉其中的报错并跑测试验证",
  "给当前工作区做一次项目体检：识别技术栈与入口，运行只读诊断和现有测试/构建，按 P0/P1/P2 列出风险并生成 checkup-report.md，不修改业务代码",
]

function fileKind(f: WFile) {
  const ext = (f.ext || "").toLowerCase()
  if (["png", "jpg", "jpeg", "webp", "gif", "svg"].includes(ext)) return "image"
  if (ext === "pdf") return "pdf"
  if (ext === "html" || ext === "htm") return "html"
  return f.preview ? "text" : "binary"
}

type FileTreeEntry = { type: "dir" | "file"; path: string; name: string; depth: number; file?: WFile }

function buildFileTreeEntries(items: WFile[], collapsed: Set<string>): FileTreeEntry[] {
  type Node = { dirs: Map<string, Node>; files: WFile[] }
  const root: Node = { dirs: new Map(), files: [] }
  for (const f of items) {
    const parts = f.path.split("/").filter(Boolean)
    let node = root
    for (let i = 0; i < parts.length - 1; i++) {
      const seg = parts[i]
      if (!node.dirs.has(seg)) node.dirs.set(seg, { dirs: new Map(), files: [] })
      node = node.dirs.get(seg)!
    }
    node.files.push(f)
  }
  const out: FileTreeEntry[] = []
  const walk = (node: Node, depth: number, prefix: string) => {
    const dirNames = Array.from(node.dirs.keys()).sort((a, b) => a.localeCompare(b, "zh-CN"))
    for (const d of dirNames) {
      const path = prefix ? `${prefix}/${d}` : d
      out.push({ type: "dir", path, name: d, depth })
      if (!collapsed.has(path)) walk(node.dirs.get(d)!, depth + 1, path)
    }
    const sorted = [...node.files].sort((a, b) => a.name.localeCompare(b.name, "zh-CN"))
    for (const f of sorted) out.push({ type: "file", path: f.path, name: f.name, depth, file: f })
  }
  walk(root, 0, "")
  return out
}

/** 内置技能目录属于工作区基础设施，不当作任务产物展示。 */
function isBuiltinSkillPath(path: string): boolean {
  return path === "skills" || path.startsWith("skills/") || /^projects\/[^/]+\/skills(\/|$)/.test(path)
}

/** 把后端 usage 事件里的 JSON 统计转成一行可读摘要，避免原始 JSON 直接铺在时间线上。 */
function usageSummary(raw?: string): string | null {
  if (!raw) return null
  try {
    const u = JSON.parse(raw) as Record<string, unknown>
    const num = (k: string) => (typeof u[k] === "number" && Number.isFinite(u[k] as number) ? (u[k] as number) : 0)
    const p = num("prompt_tokens"), c = num("completion_tokens")
    const parts = [`输入 ${p} tokens`, `输出 ${c} tokens`, `共 ${p + c} tokens`]
    if (num("rounds") > 0) parts.push(`${num("rounds")} 轮`)
    const src = String(u.token_source || "")
    if (src === "estimated") parts.push("估算用量")
    else if (src === "mixed") parts.push("部分估算")
    else if (src === "actual") parts.push("实际用量")
    if (typeof u.model === "string" && u.model) parts.push(`模型 ${u.model}`)
    return parts.join(" · ")
  } catch {
    return null
  }
}

function workspaceAsset(dir: string, ref: string): string | null {
  const r = (ref || "").trim()
  if (!r || r.startsWith("#") || /^(https?:|data:|blob:|\/\/|\/)/i.test(r)) return null
  const clean = r.split("#")[0].split("?")[0]
  const raw = (dir + clean).replace(/^\.\//, "")
  const out: string[] = []
  for (const seg of raw.split("/")) {
    if (!seg || seg === ".") continue
    if (seg === "..") { out.pop(); continue }
    out.push(seg)
  }
  return out.length ? out.join("/") : null
}

// 把工作区里的 HTML 连同同目录 CSS/JS 内联成沙箱 srcdoc，像成品一样直接预览，不执行同源脚本。
async function buildHtmlPreview(raw: string, path: string): Promise<string> {
  const doc = new DOMParser().parseFromString(raw, "text/html")
  const dir = path.includes("/") ? path.slice(0, path.lastIndexOf("/") + 1) : ""
  const readAsset = async (ref: string) => {
    const asset = workspaceAsset(dir, ref)
    if (!asset) return null
    try {
      return await (await apiBlob(`/api/workspace/file?path=${encodeURIComponent(asset)}`, { timeoutMs: 60000 })).text()
    } catch { return null }
  }
  for (const link of Array.from(doc.querySelectorAll('link[rel~="stylesheet"][href]'))) {
    const css = await readAsset(link.getAttribute("href") || "")
    if (css === null) continue
    const style = doc.createElement("style")
    style.textContent = css
    link.replaceWith(style)
  }
  for (const script of Array.from(doc.querySelectorAll("script[src]"))) {
    const js = await readAsset(script.getAttribute("src") || "")
    if (js === null) continue
    const next = doc.createElement("script")
    const type = script.getAttribute("type")
    if (type) next.setAttribute("type", type)
    next.textContent = js
    script.replaceWith(next)
  }
  const shim = doc.createElement("script")
  shim.textContent = "(function(){try{window.localStorage.getItem('__bs')}catch(e){var m={};try{Object.defineProperty(window,'localStorage',{value:{getItem:function(k){return Object.prototype.hasOwnProperty.call(m,k)?m[k]:null},setItem:function(k,v){m[k]=String(v)},removeItem:function(k){delete m[k]},clear:function(){m={}}}})}catch(_){}}})();"
  const csp = doc.createElement("meta")
  csp.setAttribute("http-equiv", "Content-Security-Policy")
  csp.setAttribute("content", "default-src 'none'; style-src 'unsafe-inline' https: data:; script-src 'unsafe-inline' 'unsafe-eval' https: blob:; img-src * data: blob:; font-src * data:; media-src * data: blob:; connect-src https: http:")
  const picker = doc.createElement("script")
  picker.textContent = `(function(){
    var on=false, hoverEl=null;
    function sel(el){
      if(!(el&&el.nodeType===1)) return '';
      if(el.id) return '#'+el.id;
      var parts=[];
      while(el&&el.nodeType===1&&el.tagName.toLowerCase()!=='html'){
        var tag=el.tagName.toLowerCase();
        if(el.id){ parts.unshift('#'+el.id); break; }
        var n=1, sib=el;
        while((sib=sib.previousElementSibling)){ if(sib.tagName===el.tagName) n++; }
        parts.unshift(tag+':nth-of-type('+n+')');
        el=el.parentElement;
      }
      return parts.join(' > ');
    }
    function clearHover(){ if(hoverEl){ hoverEl.style.outline=''; hoverEl.style.outlineOffset=''; hoverEl=null; } }
    function setOn(v){
      on=!!v; clearHover();
      document.documentElement.style.cursor=on?'crosshair':'';
      document.body.style.cursor=on?'crosshair':'';
      try{ window.parent.postMessage({__bsPickState:on}, '*'); }catch(e){}
    }
    window.addEventListener('message', function(e){ if(e.data&&Object.prototype.hasOwnProperty.call(e.data,'__bsPickOn')) setOn(e.data.__bsPickOn); });
    document.addEventListener('mouseover', function(e){
      if(!on) return; clearHover();
      var t=e.target; if(t&&t.nodeType===1&&t!==document.documentElement&&t!==document.body){ hoverEl=t; t.style.outline='2px solid #4f7cff'; t.style.outlineOffset='2px'; }
    }, true);
    document.addEventListener('mouseout', function(){ if(on) clearHover(); }, true);
    document.addEventListener('click', function(e){
      if(!on) return;
      e.preventDefault(); e.stopPropagation();
      var t=e.target; if(!t||t.nodeType!==1) return;
      var txt='';
      try{ txt=(t.innerText||t.getAttribute('aria-label')||t.getAttribute('placeholder')||t.getAttribute('alt')||'').replace(/\\s+/g,' ').trim().slice(0,120); }catch(_){}
      try{ window.parent.postMessage({__bsPicked:true, selector:sel(t), text:txt, tag:t.tagName.toLowerCase()}, '*'); }catch(_){}
      setOn(false);
    }, true);
  })();`
  doc.head.insertBefore(shim, doc.head.firstChild)
  doc.head.insertBefore(picker, doc.head.firstChild)
  doc.head.insertBefore(csp, doc.head.firstChild)
  return "<!doctype html>\n" + doc.documentElement.outerHTML
}

export function Agent({ models, initialSessionId, onInitialSessionConsumed, onBack }: { models: Model[]; initialSessionId?: string; onInitialSessionConsumed?: () => void; onBack?: () => void }) {
  const [sessions, setSessions] = useState<AgentSession[]>([])
  const [sessionId, setSessionId] = useState("")
  const [sessQ, setSessQ] = useState("")
  const [sessView, setSessView] = useState<"active" | "archived">("active")
  const [batchSess, setBatchSess] = useState(false)
  const [selectedSess, setSelectedSess] = useState<Set<string>>(() => new Set())
  const [batchBusy, setBatchBusy] = useState(false)
  const [renamingSess, setRenamingSess] = useState("")
  const [renameVal, setRenameVal] = useState("")
  const [projects, setProjects] = useState<Project[]>([])
  const [projectFilter, setProjectFilter] = useState<"all" | "__none__" | string>("all")
  const pagedSessions = usePagedList(sessions, { pageSize: 30, resetKey: sessQ + "|" + sessView + "|" + projectFilter })
  // 真正生效的“当前工作区目录”：具体项目 id，或空字符串表示主工作区。
  const [activeProjectId, setActiveProjectId] = useState("")
  const [isolated, setIsolated] = useState(false)
  const [mergeBusy, setMergeBusy] = useState("")
  const [discardBusy, setDiscardBusy] = useState("")
  const [cancelingSubtask, setCancelingSubtask] = useState("")
  const [notice, setNotice] = useState("")
  const [tasks, setTasks] = useState<AgentTask[]>([])
  const [input, setInput] = useState("")
  const [model, setModel] = useState("auto")
  const [permissionMode, setPermissionMode] = useState<"auto" | "confirm" | "plan">("auto")
  const [reasoning, setReasoning] = useState<"auto" | "low" | "medium" | "high">("auto")
  const [goal, setGoal] = useState(false)
  const [offlineTask, setOfflineTask] = useState(false)
  const [budgetOpen, setBudgetOpen] = useState(false)
  const [budgetTokens, setBudgetTokens] = useState("")
  const [budgetCostYuan, setBudgetCostYuan] = useState("")
  const [budgetRounds, setBudgetRounds] = useState("")
  const [budgetSeconds, setBudgetSeconds] = useState("")
  const budgetActive = !!(parseInt(budgetTokens) > 0 || Number(budgetCostYuan) > 0 || parseInt(budgetRounds) > 0 || parseInt(budgetSeconds) > 0)
  const [roles, setRoles] = useState<AgentRole[]>([])
  const [role, setRole] = useState("general")
  const [deciding, setDeciding] = useState("")
  const [err, setErr] = useState("")
  const [versionsTask, setVersionsTask] = useState("")
  const [versions, setVersions] = useState<AgentVersion[]>([])
  const [versionsErr, setVersionsErr] = useState("")
  const [versionsLoading, setVersionsLoading] = useState(false)
  const [files, setFiles] = useState<WFile[]>([])
  const [fileSearch, setFileSearch] = useState("")
  const [fileView, setFileView] = useState<"tree" | "flat">("tree")
  const [collapsedDirs, setCollapsedDirs] = useState<Set<string>>(() => new Set())
  const [fileHits, setFileHits] = useState<{ path: string; line?: number; snippet: string }[]>([])
  const [fileHitsBusy, setFileHitsBusy] = useState(false)
  const [fileHitsMsg, setFileHitsMsg] = useState("")
  const [workspaceSkills, setWorkspaceSkills] = useState<string[]>([])
  const [mention, setMention] = useState<{ kind: "@" | "$"; q: string } | null>(null)
  const [preview, setPreview] = useState<PreviewState | null>(null)
  const previewPath = preview?.path
  const previewKind = preview?.kind
  const previewDims = preview?.dims
  const [previewFile, setPreviewFile] = useState<WFile | null>(null)
  const [previewWidth, setPreviewWidth] = useState<"auto" | "mobile" | "tablet" | "desktop">("auto")
  const [picking, setPicking] = useState(false)
  const [previewWide, setPreviewWide] = useState(false)
  const [mobileExecOpen, setMobileExecOpen] = useState(false)
  const [mobileProjectsOpen, setMobileProjectsOpen] = useState(false)
  const [mobilePanelOpen, setMobilePanelOpen] = useState(false)
  const [splitTerm, setSplitTerm] = useState(false)
  const [diffComments, setDiffComments] = useState<DiffComment[]>([])
  const [commentDraft, setCommentDraft] = useState<{ path: string; line: number; side: "new" | "old"; body: string } | null>(null)
  const [commentBusy, setCommentBusy] = useState(false)
  const previewFrameRef = useRef<HTMLIFrameElement | null>(null)
  const previewImgRef = useRef<HTMLImageElement | null>(null)
  const [sending, setSending] = useState(false)
  const [sideTab, setSideTab] = useState<"files" | "preview" | "git" | "terminal" | "browser" | "subagents">("files")
  const [subDir, setSubDir] = useState<{ task: AgentTask; sub: AgentSubtask } | null>(null)
  const [rt, setRt] = useState<RuntimeInfo | null>(null)
  const [rtBusy, setRtBusy] = useState(false)
  const [rtMsg, setRtMsg] = useState("")
  const [commitMsg, setCommitMsg] = useState("")
  const [branchName, setBranchName] = useState("")
  const [diffPath, setDiffPath] = useState("")
  const [diffText, setDiffText] = useState("")
  const [taskReview, setTaskReview] = useState<TaskReviewState | null>(null)
  const [reviewExpanded, setReviewExpanded] = useState<Record<string, boolean>>({})
  const [reviewSelected, setReviewSelected] = useState<Record<string, boolean>>({})
  const [reviewBusy, setReviewBusy] = useState(false)
  const [reviewLoading, setReviewLoading] = useState(false)
  const [reviewErr, setReviewErr] = useState("")
  const [reviewConflict, setReviewConflict] = useState("")
  const [trash, setTrash] = useState<TrashEntry[]>([])
  const [trashOpen, setTrashOpen] = useState(false)
  const [trashBusy, setTrashBusy] = useState("")
  const [trashErr, setTrashErr] = useState("")
  const [logText, setLogText] = useState("")
  const [gitGraph, setGitGraph] = useState<GitGraphCommit[]>([])
  const [gitGraphMore, setGitGraphMore] = useState(false)
  const [gitGraphOffset, setGitGraphOffset] = useState(0)
  const [gitGraphBranches, setGitGraphBranches] = useState<string[]>([])
  const [gitGraphCurrent, setGitGraphCurrent] = useState("")
  const [gitGraphBusy, setGitGraphBusy] = useState(false)
  const [gitGraphErr, setGitGraphErr] = useState("")
  const [gitRemotes, setGitRemotes] = useState<GitRemoteInfo[]>([])
  const [gitRemoteName, setGitRemoteName] = useState("origin")
  const [gitBase, setGitBase] = useState("main")
  const [gitHead, setGitHead] = useState("")
  const [gitCompare, setGitCompare] = useState<GitCompareInfo | null>(null)
  const [gitCompareBusy, setGitCompareBusy] = useState(false)
  const [gitDraft, setGitDraft] = useState<GitPRDraftInfo | null>(null)
  const [gitDraftTitle, setGitDraftTitle] = useState("")
  const [gitDraftBody, setGitDraftBody] = useState("")
  const [gitDraftBusy, setGitDraftBusy] = useState(false)
  const [gitPRBusy, setGitPRBusy] = useState(false)
  const [gitPRUrl, setGitPRUrl] = useState("")
  const [gitCollabMsg, setGitCollabMsg] = useState("")
  const [termCmd, setTermCmd] = useState("")
  const [termOut, setTermOut] = useState<Record<string, string>>({})
  const [livePort, setLivePort] = useState<number | null>(null)
  const [liveTick, setLiveTick] = useState(0)
  const [lspBusy, setLspBusy] = useState("")
  const [sites, setSites] = useState<SiteItem[]>([])
  const [siteBusy, setSiteBusy] = useState(false)
  const [dragOver, setDragOver] = useState(false)
  const [dropBusy, setDropBusy] = useState(false)
  const threadRef = useRef<HTMLDivElement | null>(null)
  const agentTaRef = useRef<HTMLTextAreaElement | null>(null)
  const sheetDragYRef = useRef<number | null>(null)
  const filesSigRef = useRef("")
  const filesReqSeqRef = useRef(0)
  const trashReqSeqRef = useRef(0)
  const runtimeReqSeqRef = useRef(0)
  const statusSigRef = useRef("")
  const agentDraftLoadedRef = useRef(false)

  const runningTask = tasks.find((t) => t.status === "queued" || t.status === "running" || t.status === "waiting")
  const visibleFiles = files.filter((f) => !isBuiltinSkillPath(f.path))
  const previewableFiles = visibleFiles.filter((f) => !f.is_dir && !f.path.split("/").some((p) => p.startsWith(".")))
  const busy = sending || (!!runningTask && !isolated)
  useLeaveGuard(busy, "工作区任务还在运行，刷新或关闭后需要重新发起。确定离开吗？")

  useEffect(() => {
    if (!taskReview?.task) { setDiffComments([]); setCommentDraft(null); return }
    let stop = false
    api<{ comments: DiffComment[] }>(`/api/agent/tasks/${taskReview.task}/comments`)
      .then((d) => { if (!stop) setDiffComments(d.comments || []) })
      .catch(() => { if (!stop) setDiffComments([]) })
    return () => { stop = true }
  }, [taskReview?.task])

  function clearTaskReview() {
    setTaskReview(null); setReviewExpanded({}); setReviewSelected({}); setReviewErr(""); setReviewConflict(""); setReviewLoading(false); setCommentDraft(null)
  }

  useEffect(() => {
    const onMsg = (e: MessageEvent) => {
      const d = e.data
      if (!d || d.__bsPicked !== true || !previewPath) return
      const snippet = String(d.text || "").replace(/\s+/g, " ").slice(0, 80)
      const line = `[页面元素] ${previewPath} 中的 ${d.selector}${snippet ? `（文字：${snippet}）` : ""}`
      setInput((v) => (v ? v.trimEnd() + "\n" : "") + line)
      setPicking(false)
      setNotice("已选取页面元素并加入任务描述，可继续补充要求后发送")
    }
    window.addEventListener("message", onMsg)
    return () => window.removeEventListener("message", onMsg)
  }, [previewPath])

  useEffect(() => {
    if (!previewWide) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") { setPreviewWide(false); setPicking(false) }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [previewWide])

  // 图片很小或命中缓存时 load 事件可能早于 React 监听触发；在 DOM 挂载后再主动补一次尺寸读取。
  useEffect(() => {
    if (!previewPath || previewKind !== "image" || previewDims) return
    const img = previewImgRef.current
    if (!img) return
    let stop = false
    const apply = () => {
      if (stop || !img.naturalWidth || !img.naturalHeight) return
      const w = img.naturalWidth, h = img.naturalHeight, path = previewPath
      setPreview((prev) => prev && prev.path === path ? { ...prev, dims: { w, h } } : prev)
    }
    if (img.complete) apply()
    img.addEventListener("load", apply)
    return () => { stop = true; img.removeEventListener("load", apply) }
  }, [previewPath, previewKind, previewDims])

  async function loadProjects() {
    try {
      const d = await api<{ projects: Project[] }>("/api/projects")
      const list = d.projects || []
      setProjects(list)
      return list
    } catch { return [] }
  }

  async function loadSessions(q: string = sessQ, view: "active" | "archived" = sessView, project: string = projectFilter) {
    try {
      const params = new URLSearchParams()
      if (q.trim()) params.set("q", q.trim())
      params.set("archived", view === "archived" ? "1" : "0")
      if (project !== "all") params.set("project_id", project)
      const d = await api<{ sessions: AgentSession[] }>(`/api/agent/sessions?${params.toString()}`)
      const list = d.sessions || []
      setSessions(list)
      return list
    } catch { return [] }
  }

  function selectSession(sid: string) {
    setSessionId(sid); setPreview(null); setPreviewFile(null); setLivePort(null); setPreviewWide(false); setPicking(false); setMobileExecOpen(false); setMobileProjectsOpen(false); setMobilePanelOpen(false); setErr(""); setNotice(""); clearTaskReview(); setTrash([]); setTrashOpen(false); setTrashErr("")
    const s = sessions.find((x) => x.session_id === sid)
    if (s) {
      const target = s.project_id || ""
      if (target !== activeProjectId) setActiveProjectId(target)
    }
  }

  // 项目切换器：切项目即切工作区根目录；当前会话不属于新目录时退出会话，避免把 A 项目的线程状态带进 B 项目。
  function switchProject(value: string) {
    setNotice(""); setMobileProjectsOpen(false)
    setProjectFilter(value)
    const target = value === "all" || value === "__none__" ? "" : value
    setActiveProjectId(target)
    const cur = sessions.find((x) => x.session_id === sessionId)
    const curProj = cur?.project_id || ""
    if (sessionId && curProj !== target) {
      setSessionId(""); setTasks([]); statusSigRef.current = ""
      clearTaskReview(); setErr("")
    }
  }

  // 全局侧栏切换项目：同步筛选器/目录并退出旧项目会话，避免把 A 项目状态带进 B 项目。
  useEffect(() => {
    const onGlobalSwitch = (e: Event) => {
      const id = ((e as CustomEvent<{ id?: string }>).detail?.id) || ""
      setProjectFilter(id || "__none__")
      setActiveProjectId(id)
      setSessionId(""); setTasks([]); statusSigRef.current = ""
      setErr(""); setNotice("")
      void loadProjects()
    }
    window.addEventListener("bs:project-switch", onGlobalSwitch)
    return () => window.removeEventListener("bs:project-switch", onGlobalSwitch)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  async function createProject() {
    const name = (await uiPrompt({ title: "新建项目", description: "每个项目有独立工作目录、AGENTS.md、策略、索引、技能与产物；创建后下方项目切换器会切到新项目。并行工作树仍由「并行」开关单独控制。", placeholder: "项目名称", confirmText: "创建" }))?.trim()
    if (!name) return
    setErr(""); setNotice("")
    try {
      const d = await api<{ project: Project }>("/api/projects", { method: "POST", body: JSON.stringify({ name }) })
      await loadProjects()
      setWorkspaceProjectCookie(d.project.id)
      setActiveProjectId(d.project.id)
      setProjectFilter(d.project.id)
      setSessionId(""); setTasks([]); statusSigRef.current = ""
      await loadSessions(sessQ, sessView, d.project.id)
      window.dispatchEvent(new Event("bs:projects-changed"))
      setNotice(`已创建项目「${d.project.name}」，已进入项目独立工作目录`)
    } catch (e: any) { setErr(e.message || "创建项目失败") }
  }

  async function renameProject() {
    if (projectFilter === "all" || projectFilter === "__none__") return
    const cur = projects.find((p) => p.id === projectFilter)
    if (!cur) return
    const name = (await uiPrompt({ title: "重命名项目", defaultValue: cur.name, confirmText: "保存" }))?.trim()
    if (!name || name === cur.name) return
    setErr(""); setNotice("")
    try {
      await api(`/api/projects/${cur.id}`, { method: "PATCH", body: JSON.stringify({ name }) })
      await Promise.all([loadProjects(), loadSessions()])
      window.dispatchEvent(new Event("bs:projects-changed"))
      setNotice(`项目已重命名为「${name}」`)
    } catch (e: any) { setErr(e.message || "重命名项目失败") }
  }

  async function deleteProject() {
    if (projectFilter === "all" || projectFilter === "__none__") return
    const cur = projects.find((p) => p.id === projectFilter)
    if (!cur) return
    if (!(await uiConfirm({ title: `删除项目「${cur.name}」？`, description: "项目里的任务不会被删除，会回到「未分组」。", confirmText: "删除项目", danger: true }))) return
    setErr(""); setNotice("")
    try {
      await api(`/api/projects/${cur.id}`, { method: "DELETE" })
      setWorkspaceProjectCookie("")
      if (activeProjectId === cur.id) { setActiveProjectId(""); setSessionId(""); setTasks([]); statusSigRef.current = "" }
      setProjectFilter("all")
      await Promise.all([loadProjects(), loadSessions(sessQ, sessView, "all")])
      window.dispatchEvent(new Event("bs:projects-changed"))
      setNotice(`已删除项目「${cur.name}」，其中的任务已回到未分组`)
    } catch (e: any) { setErr(e.message || "删除项目失败") }
  }

  async function moveCurrentToProject() {
    if (!sessionId) return
    const cur = sessions.find((x) => x.session_id === sessionId)
    await moveSessionToProject(cur || { session_id: sessionId, title: "", task_id: "", prompt: "", status: "", updated_at: 0 })
  }

  async function moveSessionToProject(s: AgentSession) {
    const cur = projects.find((p) => p.id === s.project_id)
    const name = (await uiPrompt({ title: "移动到项目", description: "输入项目名称；项目不存在会自动创建。留空则移出项目，回到「未分组」。", defaultValue: cur?.name || "", placeholder: "项目名称（留空 = 未分组）", confirmText: "移动" }))
    if (name === null) return
    const target = name.trim()
    setErr(""); setNotice("")
    try {
      let pid = ""
      if (target) {
        const hit = projects.find((p) => p.name.toLowerCase() === target.toLowerCase())
        if (hit) pid = hit.id
        else {
          const d = await api<{ project: Project }>("/api/projects", { method: "POST", body: JSON.stringify({ name: target }) })
          pid = d.project.id
        }
      }
      await api(`/api/sessions/${s.session_id}`, { method: "PATCH", body: JSON.stringify({ project_id: pid }) })
      await Promise.all([loadProjects(), loadSessions()])
      setNotice(target ? `已移动到项目「${target}」` : "已移出项目（未分组）")
    } catch (e: any) { setErr(e.message || "移动任务失败") }
  }

  async function toggleSessPin(s: AgentSession) {
    const next = !s.pinned
    setSessions((prev) => prev.map((x) => x.session_id === s.session_id ? { ...x, pinned: next } : x).sort((a, b) => Number(!!b.pinned) - Number(!!a.pinned)))
    try {
      await api(`/api/sessions/${s.session_id}`, { method: "PATCH", body: JSON.stringify({ pinned: next }) })
    } catch (e: any) {
      setErr(e?.message || "置顶失败")
      void loadSessions()
    }
  }

  async function toggleSessArchive(s: AgentSession) {
    const next = !s.archived
    try {
      await api(`/api/sessions/${s.session_id}`, { method: "PATCH", body: JSON.stringify({ archived: next }) })
      const list = await loadSessions(sessQ, sessView)
      if (sessionId === s.session_id && !list.some((x) => x.session_id === sessionId)) {
        selectSession(list[0]?.session_id || "")
      }
    } catch (e: any) {
      setErr(e?.message || (next ? "归档失败" : "恢复失败"))
    }
  }

  function toggleSelectSess(id: string) {
    setSelectedSess((prev) => { const next = new Set(prev); if (next.has(id)) next.delete(id); else next.add(id); return next })
  }

  async function batchPatchSess(payload: Record<string, unknown>, doneText: string) {
    const ids = Array.from(selectedSess)
    if (ids.length === 0) return
    setBatchBusy(true); setErr(""); setNotice("")
    try {
      await Promise.all(ids.map((id) => api(`/api/sessions/${id}`, { method: "PATCH", body: JSON.stringify(payload) })))
      setSelectedSess(new Set()); setBatchSess(false)
      await Promise.all([loadSessions(sessQ, sessView, projectFilter), loadProjects()])
      setNotice(`${doneText}（${ids.length} 个任务）`)
    } catch (e: any) { setErr(e?.message || "批量操作失败") }
    finally { setBatchBusy(false) }
  }

  async function batchMoveSess() {
    const ids = Array.from(selectedSess)
    if (ids.length === 0) return
    const name = await uiPrompt({ title: `把 ${ids.length} 个任务移动到项目`, description: "输入项目名称；留空表示移出项目（未分组）", placeholder: "例如：Badseed", confirmText: "移动" })
    if (name === null) return
    const target = name.trim()
    setBatchBusy(true); setErr(""); setNotice("")
    try {
      let pid = ""
      if (target) {
        const hit = projects.find((p) => p.name.toLowerCase() === target.toLowerCase())
        if (hit) pid = hit.id
        else { const d = await api<{ project: Project }>("/api/projects", { method: "POST", body: JSON.stringify({ name: target }) }); pid = d.project.id }
      }
      await Promise.all(ids.map((id) => api(`/api/sessions/${id}`, { method: "PATCH", body: JSON.stringify({ project_id: pid }) })))
      setSelectedSess(new Set()); setBatchSess(false)
      await Promise.all([loadProjects(), loadSessions(sessQ, sessView, projectFilter)])
      setNotice(target ? `已把 ${ids.length} 个任务移动到项目「${target}」` : `已把 ${ids.length} 个任务移出项目`)
    } catch (e: any) { setErr(e?.message || "批量移动失败") }
    finally { setBatchBusy(false) }
  }

  function startRenameSess(s: AgentSession) {
    setRenamingSess(s.session_id)
    setRenameVal(s.title || s.prompt.slice(0, 24))
  }

  async function commitRenameSess(s: AgentSession) {
    const t = renameVal.trim()
    setRenamingSess("")
    if (!t || t === (s.title || "")) return
    try {
      await api(`/api/sessions/${s.session_id}`, { method: "PATCH", body: JSON.stringify({ title: t }) })
      setSessions((prev) => prev.map((x) => x.session_id === s.session_id ? { ...x, title: t } : x))
    } catch (e: any) {
      setErr(e?.message || "重命名失败")
    }
  }

  async function loadTasks(sid: string) {
    if (!sid) { setTasks([]); return }
    try {
      const d = await api<{ tasks: AgentTask[] }>(`/api/agent/tasks?session_id=${encodeURIComponent(sid)}`)
      setTasks(d.tasks || [])
    } catch (e: any) {
      setErr(e.message || "读取任务失败")
    }
  }

  async function loadFiles(force = false) {
    const seq = ++filesReqSeqRef.current
    try {
      const d = await api<{ files: WFile[] }>("/api/workspace/files")
      if (seq !== filesReqSeqRef.current) return // 丢弃切换项目前发出的旧目录响应，避免文件列表串项目
      const allFiles = d.files || []
      const skills = Array.from(new Set(allFiles.map((f) => {
        const m = f.path.match(/^skills\/([^/]+)\/SKILL\.md$/)
        return m ? m[1] : ""
      }).filter(Boolean))).sort()
      setWorkspaceSkills(skills)
      // skills/ 是系统给智能体预装的技能说明，不属于用户产物；不混进产物列表，避免把内部说明当成交付文件。
      const list = allFiles.filter((f) => f.path !== "skills" && !f.path.startsWith("skills/"))
      const sig = list.map((f) => `${f.path}:${f.size}:${f.mod_time}`).join("|")
      if (force || sig !== filesSigRef.current) {
        filesSigRef.current = sig
        setFiles(list)
        if (preview && !list.some((f) => f.path === preview.path)) { setPreview(null); setPreviewFile(null); setPreviewWide(false) }
      }
    } catch { /* 忽略 */ }
  }
  async function loadSites() {
    try {
      const d = await api<{ sites: SiteItem[] }>("/api/sites")
      setSites(d.sites || [])
    } catch { /* 忽略 */ }
  }

  async function createWorkspaceFile() {
    const ans = await uiPrompt({
      title: "新建文件",
      description: "输入工作区内的相对路径，例如 notes/待办.md 或 site/about.html；不存在的目录会自动创建。",
      placeholder: "例如 notes/待办.md",
      confirmText: "创建",
    })
    if (ans === null) return
    const path = ans.trim().replace(/^\/+/, "")
    if (!path) { setErr("文件路径不能为空"); return }
    if (path.includes("..") || path.split("/").some((seg) => seg === ".badseed")) { setErr("路径不能包含 .. 或 .badseed"); return }
    if (files.some((f) => f.path === path)) {
      if (!(await uiConfirm({ title: `覆盖「${path}」？`, description: "同名文件已存在，继续会把原内容覆盖为空文件。", confirmText: "覆盖", danger: true }))) return
    }
    setErr(""); setNotice("")
    try {
      await api("/api/workspace/file", { method: "PUT", body: JSON.stringify({ path, content: "" }) })
      await loadFiles(true)
      setPreview({ path, kind: "text", text: "", mode: "source" })
      setPreviewFile({ path, name: path.split("/").pop() || path, is_dir: false, size: 0, mod_time: 0, preview: true })
      setSideTab("preview")
      setNotice(`已新建文件：${path}（可用 @${path} 让智能体直接编辑）`)
    } catch (e: any) { setErr(e.message || "新建文件失败") }
  }

  async function loadTrash() {
    const seq = ++trashReqSeqRef.current
    try {
      const d = await api<{ entries: TrashEntry[] }>("/api/workspace/trash")
      if (seq === trashReqSeqRef.current) setTrash(d.entries || [])
    } catch {
      if (seq === trashReqSeqRef.current) setTrash([])
    }
  }

  async function restoreTrash(e: TrashEntry) {
    if (trashBusy) return
    setTrashBusy(e.id); setTrashErr(""); setErr("")
    try {
      await api("/api/workspace/trash/restore", { method: "POST", body: JSON.stringify({ id: e.id }) })
      await Promise.all([loadFiles(true), loadTrash()])
      setNotice(`已恢复文件：${e.path}`)
    } catch (err: any) {
      const p = err?.payload
      setTrashErr(p?.error || err?.message || "恢复文件失败")
      if (err?.status === 409 || p?.code === "conflict") void loadTrash()
    } finally {
      setTrashBusy("")
    }
  }

  async function deleteWorkspaceFile(f: WFile) {
    if (!(await uiConfirm({ title: `删除「${f.path}」？`, description: "文件会移入「最近删除」，可在产物面板底部恢复；如果已发布为网站，公开页面的对应文件也会立即失效。", confirmText: "移入最近删除", danger: true }))) return
    setErr(""); setNotice(""); setTrashErr("")
    try {
      await api(`/api/workspace/file?path=${encodeURIComponent(f.path)}`, { method: "DELETE" })
      if (preview?.path === f.path) { setPreview(null); setPreviewFile(null); setPreviewWide(false) }
      await Promise.all([loadFiles(true), loadTrash()])
      setTrashOpen(true)
      setNotice(`已移入最近删除：${f.path}，可在产物面板恢复`)
    } catch (e: any) { setErr(e.message || "删除文件失败") }
  }


  useEffect(() => {
    void (async () => {
      try {
        const d = await api<{ roles: AgentRole[] }>("/api/agent/roles")
        setRoles(d.roles || [])
      } catch { /* 忽略 */ }
    })()
  }, [])

  useEffect(() => {
    const t = setTimeout(() => { void loadSessions(sessQ, sessView, projectFilter) }, 260)
    return () => clearTimeout(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 只随搜索词/视图/项目筛选防抖刷新会话；loadSessions 只读取最新状态
  }, [sessQ, sessView, projectFilter])

  useEffect(() => {
    if (model === "auto") return
    const cur = models.find((m) => m.id === model)
    if (cur && cur.available === false) setModel("auto")
  }, [models, model])

  useEffect(() => {
    void (async () => {
      let seed = ""
      let draft = ""
      let resume = ""
      try {
        seed = localStorage.getItem("bs_agent_seed") || ""
        draft = localStorage.getItem("bs_agent_draft") || ""
        resume = localStorage.getItem("bs_agent_resume") || ""
        if (seed) localStorage.removeItem("bs_agent_seed")
        if (resume) localStorage.removeItem("bs_agent_resume")
      } catch { /* 忽略 */ }
      const [list, projList] = await Promise.all([loadSessions(), loadProjects()])
      const wantSession = (initialSessionId || "").trim()
      const cookieProj = readWorkspaceProjectCookie()
      const validCookie = cookieProj && projList.some((p) => p.id === cookieProj) ? cookieProj : ""
      const firstProject = list.find((x) => x.session_id === wantSession)?.project_id || list[0]?.project_id || ""
      if (validCookie && !wantSession) {
        setActiveProjectId(validCookie)
        setProjectFilter(validCookie)
        void loadSessions("", "active", validCookie)
      } else if (firstProject) setActiveProjectId(firstProject)
      if (wantSession) {
        setSessionId(wantSession)
        if (resume) {
          setInput(resume)
          setNotice("已把上次任务的进度和出错信息带入输入框，确认后发送即可接着做")
          setTimeout(() => { const el = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="描述工作区任务"]'); el?.focus() }, 80)
        }
        onInitialSessionConsumed?.()
      } else if (resume) {
        setSessionId("")
        setInput(resume)
        setNotice("已把上次任务的进度和出错信息带入输入框，确认后发送即可接着做")
        setTimeout(() => { const el = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="描述工作区任务"]'); el?.focus() }, 80)
      } else if (seed) {
        setSessionId("")
        setInput(seed)
        setTimeout(() => { const el = document.querySelector<HTMLTextAreaElement>('textarea[placeholder*="描述你想完成的任务"]'); el?.focus() }, 60)
      } else if (draft) {
        setInput(draft)
        setTimeout(() => { const el = document.querySelector<HTMLTextAreaElement>('textarea[placeholder*="描述你想完成的任务"]'); el?.focus() }, 60)
      } else if (list.length > 0) {
        setSessionId(list[0].session_id)
      }
      agentDraftLoadedRef.current = true
    })()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 仅挂载时恢复草稿/种子/续跑并读取一次会话；初始会话参数只消费一次
  }, [])

  // 切换项目目录：同步 Cookie，清空上一个项目的文件/预览/差异，重新读取新目录的产物与运行状态。
  useEffect(() => {
    setWorkspaceProjectCookie(activeProjectId)
    filesSigRef.current = ""
    setFiles([]); setWorkspaceSkills([])
    setPreview(null); setPreviewFile(null); setPreviewWide(false); setPicking(false); setLivePort(null)
    clearTaskReview()
    setTrash([]); setTrashOpen(false); setTrashBusy(""); setTrashErr(""); trashReqSeqRef.current++
    setGitRemotes([]); setGitRemoteName("origin"); setGitBase("main"); setGitHead("")
    setGitCompare(null); setGitDraft(null); setGitDraftTitle(""); setGitDraftBody("")
    setGitPRUrl(""); setGitCollabMsg("")
    void loadFiles(true)
    void loadTrash()
    void loadRuntime()
    void loadGitRemotes()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 切换项目目录时重新读取该目录的文件/回收站/运行时与 Git 远端
  }, [activeProjectId])

  // 工作区任务描述草稿：长任务写一半刷新 / 误关页面后自动恢复。
  useEffect(() => {
    if (!agentDraftLoadedRef.current) return
    const t = setTimeout(() => {
      try {
        if (input.trim()) localStorage.setItem("bs_agent_draft", input)
        else localStorage.removeItem("bs_agent_draft")
      } catch { /* 忽略 */ }
    }, 280)
    return () => clearTimeout(t)
  }, [input])

  useEffect(() => {
    if (!sessionId) { setTasks([]); return }
    let stop = false
    const tick = async () => {
      if (stop || document.visibilityState === "hidden") return
      try {
        const d = await api<{ tasks: AgentTask[] }>(`/api/agent/tasks?session_id=${encodeURIComponent(sessionId)}`)
        if (stop) return
        const list = d.tasks || []
        setTasks(list)
        const sig = list.map((t) => `${t.id}:${t.status}`).join(",")
        if (sig !== statusSigRef.current) {
          statusSigRef.current = sig
          void loadSessions()
        }
      } catch { /* 静默轮询 */ }
      if (!stop) await loadFiles()
    }
    void tick()
    const iv = setInterval(() => { void tick() }, 600)
    return () => { stop = true; clearInterval(iv) }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 只随当前会话启动/停止任务轮询；loadSessions/loadFiles 只读取最新状态
  }, [sessionId])

  const taskEventCount = tasks.reduce((n, t) => n + (t.events?.length || 0), 0)
  useEffect(() => {
    const el = threadRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [tasks.length, runningTask?.id, taskEventCount])

  async function startNew() {
    setSessionId("")
    setTasks([])
    statusSigRef.current = ""
    setPreview(null)
    setPreviewFile(null)
    setPreviewWide(false)
    setMobileExecOpen(false)
    setMobileProjectsOpen(false)
    setMobilePanelOpen(false)
    setErr("")
  }

  async function send(textArg?: string) {
    let text = (textArg ?? input).trim()
    if (!text || sending || (!!runningTask && !isolated)) return
    if (typeof navigator !== "undefined" && navigator.onLine === false) {
      if (textArg && !input.trim()) setInput(textArg)
      setErr("当前网络已断开，任务描述已经保存在输入框草稿里；恢复联网后再发送即可。")
      return
    }
    let useRole = role
    let useMode = permissionMode
    const m = text.match(/^\/([a-z-]+)(?:\s+([\s\S]*))?$/)
    if (m) {
      const hit = AGENT_COMMANDS.find((c) => c.cmd === m[1])
      if (hit) {
        text = (m[2] || "").trim()
        if (!text) {
          setErr(`请在 /${hit.cmd} 后面写下任务内容，例如：/${hit.cmd} 检查当前工作区的登录流程`)
          setInput(`/${hit.cmd} `)
          return
        }
        useRole = hit.role
        if (hit.mode) useMode = hit.mode
        setRole(hit.role)
        setPermissionMode(useMode)
      }
    }
    setSending(true)
    setMobileExecOpen(false)
    setErr(""); setNotice("")
    try {
      const projectId = activeProjectId
      const d = await api<{ task: AgentTask; session_id: string }>("/api/agent/tasks", {
        method: "POST",
        body: JSON.stringify({
          message: text, model, permission_mode: useMode, reasoning, goal, sandbox_offline: offlineTask, role: useRole,
          budget_tokens: Math.max(0, parseInt(budgetTokens) || 0),
          budget_cost_yuan: Math.max(0, Number(budgetCostYuan) || 0),
          budget_rounds: Math.max(0, parseInt(budgetRounds) || 0),
          budget_seconds: Math.max(0, parseInt(budgetSeconds) || 0),
          ...(sessionId ? { session_id: sessionId } : {}), ...(projectId ? { project_id: projectId } : {}), ...(isolated ? { isolated: true } : {}),
        }),
      })
      if (!textArg) {
        setInput("")
        try { localStorage.removeItem("bs_agent_draft") } catch { /* 忽略 */ }
      }
      setSessionId(d.session_id)
      setTasks((prev) => (sessionId === d.session_id ? [...prev, d.task] : [d.task]))
      await Promise.all([loadTasks(d.session_id), loadSessions(), loadProjects(), loadFiles(true)])
    } catch (e: any) {
      setErr(e.message || "任务创建失败")
    } finally {
      setSending(false)
    }
  }

  function resumeTask(t: AgentTask) {
    const stages = taskCheckpoints(t)
    const text = checkpointResumeText(t, stages)
    setInput(text)
    setErr(""); setNotice(`已带入「${stages.find((s) => s.state === "stopped" || s.state === "active")?.label || "执行"}」阶段的进度与续接要求，确认后发送即可接着做`)
    setMobileExecOpen(false)
    setTimeout(() => { const el = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="描述工作区任务"]'); el?.focus(); try { el?.scrollIntoView({ block: "center" }) } catch { /* 忽略 */ } }, 50)
  }

  async function cancelTask(id: string) {
    try {
      await api(`/api/agent/tasks/${id}/cancel`, { method: "POST", body: "{}" })
      await loadTasks(sessionId)
    } catch (e: any) {
      setErr(e.message || "取消失败")
    }
  }

  async function cancelSubtask(taskId: string, subId: string) {
    if (cancelingSubtask) return
    setCancelingSubtask(subId)
    setErr("")
    try {
      await api(`/api/agent/tasks/${taskId}/subtasks/${subId}/cancel`, { method: "POST", body: "{}" })
      await loadTasks(sessionId)
    } catch (e: any) {
      setErr(e.message || "取消子智能体失败")
    } finally {
      setCancelingSubtask("")
    }
  }

  async function decide(taskId: string, evId: number, decision: "allow" | "deny", remember = false) {
    const key = `${taskId}:${evId}`
    if (deciding) return
    setDeciding(key)
    setErr("")
    try {
      await api(`/api/agent/tasks/${taskId}/events/${evId}/approval`, { method: "POST", body: JSON.stringify({ decision, remember: decision === "allow" ? remember : false }) })
      await loadTasks(sessionId)
    } catch (e: any) {
      setErr(e.message || "确认失败，可能已过期")
    } finally {
      setDeciding("")
    }
  }

  function taskChangeFullyAccepted(c: TaskChangeDetail) {
    return c.status === "modified" ? (c.total_hunks > 0 ? c.accepted_hunks >= c.total_hunks : c.file_accepted) : c.file_accepted
  }

  async function openTaskReview(id: string, focusPath?: string) {
    if (!focusPath && taskReview?.task === id) { clearTaskReview(); return }
    setTaskReview({ task: id, changes: [], can_rollback: false, rolled_back: false })
    setReviewSelected({}); setReviewErr(""); setReviewConflict(""); setReviewLoading(true)
    try {
      const d = await api<{ changes: TaskChangeDetail[]; can_rollback: boolean; rolled_back: boolean }>(`/api/agent/tasks/${id}/changes`)
      const list = d.changes || []
      setTaskReview({ task: id, changes: list, can_rollback: !!d.can_rollback, rolled_back: !!d.rolled_back })
      if (focusPath) setReviewExpanded({ [focusPath]: true })
      else setReviewExpanded(list.length === 1 ? { [list[0].path]: true } : {})
      if (focusPath) setTimeout(() => { document.getElementById(`review-file-${focusPath}`)?.scrollIntoView({ block: "nearest", behavior: "smooth" }) }, 120)
    } catch (e: any) {
      setReviewErr(e.message || "加载任务改动失败")
    } finally {
      setReviewLoading(false)
    }
  }

  async function refreshTaskReview(clearSelection = true, showLoading = false) {
    if (!taskReview) return
    const id = taskReview.task
    if (showLoading) setReviewLoading(true)
    setReviewErr(""); setReviewConflict("")
    try {
      const d = await api<{ changes: TaskChangeDetail[]; can_rollback: boolean; rolled_back: boolean }>(`/api/agent/tasks/${id}/changes`)
      if (d.rolled_back) { clearTaskReview() }
      else {
        setTaskReview({ task: id, changes: d.changes || [], can_rollback: !!d.can_rollback, rolled_back: false })
        if (clearSelection) setReviewSelected({})
      }
      await Promise.all([loadTasks(sessionId), loadFiles(true)])
    } catch (e: any) {
      setReviewErr(e.message || "刷新改动失败")
    } finally {
      if (showLoading) setReviewLoading(false)
    }
  }

  async function submitTaskReview(action: "accept" | "reject", payload: { items?: ReviewTarget[]; all?: boolean }) {
    if (!taskReview || reviewBusy) return
    const id = taskReview.task
    setReviewBusy(true); setReviewErr(""); setReviewConflict("")
    try {
      const d = await api<{ ok: boolean; rolled_back: boolean; changes?: TaskChangeDetail[]; can_rollback?: boolean }>(`/api/agent/tasks/${id}/review`, {
        method: "POST",
        body: JSON.stringify({ action, ...payload }),
      })
      if (d.rolled_back) {
        clearTaskReview()
        setNotice(action === "reject" ? "已还原全部改动，文件恢复到任务开始前" : "已处理全部改动")
      } else {
        setTaskReview((prev) => prev && prev.task === id ? { ...prev, changes: d.changes || [], can_rollback: !!d.can_rollback, rolled_back: false } : prev)
        setReviewSelected({})
        setNotice(action === "accept" ? "已接受所选改动" : "已拒绝并还原所选改动")
      }
      await Promise.all([loadTasks(sessionId), loadFiles(true), loadSessions()])
    } catch (e: any) {
      const p = e?.payload
      if (e?.status === 409 && p?.code === "conflict") {
        setReviewConflict(p.error || e.message || "差异已变化，请刷新后重试")
        if (Array.isArray(p.changes)) {
          setTaskReview((prev) => prev && prev.task === id ? { ...prev, changes: p.changes } : prev)
        }
        setReviewSelected({})
        await Promise.all([loadTasks(sessionId), loadFiles(true)])
      } else {
        setReviewErr(e.message || "处理改动失败")
      }
    } finally {
      setReviewBusy(false)
    }
  }

  function selectedReviewTargets(): ReviewTarget[] {
    if (!taskReview) return []
    const out: ReviewTarget[] = []
    const fileSelected = new Set<string>()
    for (const c of taskReview.changes) {
      if (reviewSelected[reviewItemKey(c.path, "file")]) {
        out.push({ path: c.path, hunk_key: "file" })
        fileSelected.add(c.path)
      }
    }
    for (const c of taskReview.changes) {
      if (fileSelected.has(c.path)) continue
      for (const h of c.hunks || []) {
        if (reviewSelected[reviewItemKey(c.path, h.key)]) out.push({ path: c.path, hunk_key: h.key })
      }
    }
    return out
  }

  function toggleReviewFile(path: string) {
    if (reviewSelected[reviewItemKey(path, "file")]) {
      setReviewSelected((prev) => {
        const next = { ...prev }; delete next[reviewItemKey(path, "file")]; return next
      })
      return
    }
    setReviewSelected((prev) => {
      const next = { ...prev }
      for (const k of Object.keys(next)) if (k.startsWith(path + "\u0000")) delete next[k]
      next[reviewItemKey(path, "file")] = true
      return next
    })
  }

  function toggleReviewHunk(path: string, key: string) {
    const id = reviewItemKey(path, key)
    setReviewSelected((prev) => {
      const next = { ...prev }
      if (next[id]) delete next[id]; else next[id] = true
      return next
    })
  }

  function toggleReviewAll() {
    if (!taskReview) return
    const allSelected = taskReview.changes.length > 0 && taskReview.changes.every((c) => reviewSelected[reviewItemKey(c.path, "file")])
    if (allSelected) { setReviewSelected({}); return }
    const next: Record<string, boolean> = {}
    for (const c of taskReview.changes) next[reviewItemKey(c.path, "file")] = true
    setReviewSelected(next)
  }

  async function acceptHunk(path: string, key: string) {
    await submitTaskReview("accept", { items: [{ path, hunk_key: key }] })
  }

  async function acceptTaskFile(path: string) {
    await submitTaskReview("accept", { items: [{ path, hunk_key: "file" }] })
  }

  async function rejectHunk(path: string, key: string) {
    if (!(await uiConfirm({ title: "拒绝并还原这一块改动？", description: `会把 ${path} 的这一块差异恢复到任务开始前，该文件其他差异块保留；如果内容已被其他修改覆盖，会提示冲突且不写入。`, confirmText: "还原此块", danger: true }))) return
    await submitTaskReview("reject", { items: [{ path, hunk_key: key }] })
  }

  async function rejectTaskFile(c: TaskChangeDetail) {
    const desc = c.status === "added"
      ? "这个新增文件会从工作区删除，其他文件的改动保留。"
      : c.status === "deleted"
        ? "这个被删除的文件会从任务快照恢复到工作区，其他文件的改动保留。"
        : "整个文件会恢复到任务开始前，这个文件的所有差异块都会还原，其他文件保留。"
    if (!(await uiConfirm({ title: `拒绝并还原 ${c.path}？`, description: desc, confirmText: c.status === "added" ? "删除并还原" : "还原文件", danger: true }))) return
    await submitTaskReview("reject", { items: [{ path: c.path, hunk_key: "file" }] })
  }

  async function acceptSelectedReview() {
    const items = selectedReviewTargets()
    if (!items.length || reviewBusy) return
    await submitTaskReview("accept", { items })
  }

  async function rejectSelectedReview() {
    const items = selectedReviewTargets()
    if (!items.length || reviewBusy) return
    if (!(await uiConfirm({ title: `拒绝并还原所选的 ${items.length} 项改动？`, description: "选中的差异块或文件会恢复到任务开始前；只要其中一项内容已变化，整批都不会写入，并提示刷新差异。", confirmText: "拒绝并还原", danger: true }))) return
    await submitTaskReview("reject", { items })
  }

  async function acceptAllReview() {
    if (!taskReview || reviewBusy) return
    await submitTaskReview("accept", { all: true })
  }

  async function rejectAllReview() {
    if (!taskReview || reviewBusy) return
    if (!(await uiConfirm({ title: "拒绝并还原全部改动？", description: "本次任务对工作区的所有新增、修改和删除都会恢复到任务开始前，任务会标记为已撤销。", confirmText: "全部还原", danger: true }))) return
    await submitTaskReview("reject", { all: true })
  }

  async function addDiffComment() {
    if (!taskReview || !commentDraft || commentBusy) return
    const body = commentDraft.body.trim()
    if (!body) return
    setCommentBusy(true); setReviewErr("")
    try {
      const d = await api<{ comment: DiffComment }>(`/api/agent/tasks/${taskReview.task}/comments`, {
        method: "POST",
        body: JSON.stringify({ path: commentDraft.path, line: commentDraft.line, side: commentDraft.side, body }),
      })
      setDiffComments((prev) => [...prev, d.comment].sort((a, b) => a.path.localeCompare(b.path) || a.line - b.line || a.id - b.id))
      setCommentDraft(null)
    } catch (e: any) { setReviewErr(e.message || "添加审查意见失败") }
    finally { setCommentBusy(false) }
  }

  async function toggleCommentResolved(c: DiffComment) {
    if (!taskReview || commentBusy) return
    setCommentBusy(true); setReviewErr("")
    try {
      const d = await api<{ comment: DiffComment }>(`/api/agent/tasks/${taskReview.task}/comments/${c.id}`, { method: "PATCH", body: JSON.stringify({ resolved: !c.resolved }) })
      setDiffComments((prev) => prev.map((x) => x.id === c.id ? d.comment : x))
    } catch (e: any) { setReviewErr(e.message || "更新审查意见失败") }
    finally { setCommentBusy(false) }
  }

  async function deleteDiffComment(c: DiffComment) {
    if (!taskReview || commentBusy) return
    setCommentBusy(true); setReviewErr("")
    try {
      await api(`/api/agent/tasks/${taskReview.task}/comments/${c.id}`, { method: "DELETE" })
      setDiffComments((prev) => prev.filter((x) => x.id !== c.id))
    } catch (e: any) { setReviewErr(e.message || "删除审查意见失败") }
    finally { setCommentBusy(false) }
  }

  function sendCommentsToComposer() {
    if (!taskReview) return
    const open = diffComments.filter((c) => !c.resolved)
    if (!open.length) return
    const lines = open.map((c) => `- ${c.path}:${c.line} ${c.body}`)
    setInput(`请按下面的代码审查意见修改当前工作区，改完逐个验证：\n${lines.join("\n")}`)
    setNotice(`已把 ${open.length} 条未解决审查意见填入任务描述，检查后发送即可`)
    const target = tasks.find((t) => t.id === taskReview.task)
    if (target?.worktree && !target.worktree_merged && !target.worktree_discarded) setIsolated(true)
  }

  async function toggleSplitTerm() {
    const next = !splitTerm
    setSplitTerm(next)
    if (next && !rt) await loadRuntime()
  }

  async function mergeWorktree(id: string, worktree: string) {
    if (mergeBusy) return
    if (!(await uiConfirm({ title: "合并到主工作区？", description: `会把独立工作树 ${worktree} 里的改动提交并合并回主工作区分支。主工作区未提交的改动会先自动提交；如果发生冲突会自动中止合并，不会留下半合并状态。`, confirmText: "合并到主工作区" }))) return
    setMergeBusy(id); setErr(""); setNotice("")
    try {
      const d = await api<{ ok: boolean; message?: string }>(`/api/agent/tasks/${id}/merge-worktree`, { method: "POST", body: "{}" })
      setNotice(d.message || "已合并到主工作区")
      await Promise.all([loadTasks(sessionId), loadFiles(true), loadSessions()])
      if (sideTab === "git") await loadRuntime()
    } catch (e: any) { setErr(e.message || "合并工作树失败") }
    finally { setMergeBusy("") }
  }

  async function discardWorktree(id: string, worktree: string) {
    if (discardBusy) return
    if (!(await uiConfirm({ title: "丢弃这个独立工作树？", description: `工作树 ${worktree} 里尚未合并的改动会被删除，主工作区不受影响；任务记录会保留并标记为「已丢弃」。`, confirmText: "丢弃工作树", danger: true }))) return
    setDiscardBusy(id); setErr(""); setNotice("")
    try {
      const d = await api<{ ok: boolean; message?: string }>(`/api/agent/tasks/${id}/discard-worktree`, { method: "POST", body: "{}" })
      setNotice(d.message || "工作树已丢弃")
      await Promise.all([loadTasks(sessionId), loadFiles(true), loadSessions()])
      if (sideTab === "git") await loadRuntime()
    } catch (e: any) { setErr(e.message || "丢弃工作树失败") }
    finally { setDiscardBusy("") }
  }

  async function rollbackTask(id: string) {
    if (!(await uiConfirm({ title: "撤销这次任务的全部改动？", description: "会恢复这个任务对工作区文件的所有新增、修改和删除。", confirmText: "撤销改动", danger: true }))) return
    setErr("")
    try {
      await api(`/api/agent/tasks/${id}/rollback`, { method: "POST", body: "{}" })
      clearTaskReview()
      await Promise.all([loadTasks(sessionId), loadFiles(true), loadSessions()])
    } catch (e: any) {
      setErr(e.message || "撤销失败")
    }
  }

  async function rollbackFile(id: string, path: string) {
    if (!(await uiConfirm({ title: `只还原 ${path}？`, description: "这个文件会恢复到任务开始前，本次任务对其他文件的改动会保留。", confirmText: "还原文件", danger: true }))) return
    setErr("")
    try {
      await api(`/api/agent/tasks/${id}/rollback`, { method: "POST", body: JSON.stringify({ path }) })
      clearTaskReview()
      await Promise.all([loadTasks(sessionId), loadFiles(true), loadSessions()])
    } catch (e: any) {
      setErr(e.message || "还原文件失败")
    }
  }

  async function openVersions(id: string) {
    if (versionsTask === id) { setVersionsTask(""); return }
    setVersionsTask(id); setVersionsErr(""); setVersionsLoading(true); setVersions([])
    try {
      const d = await api<{ versions: AgentVersion[] }>(`/api/agent/tasks/${id}/versions`)
      setVersions(d.versions || [])
    } catch (e: any) { setVersionsErr(e.message || "加载版本历史失败") }
    finally { setVersionsLoading(false) }
  }

  async function restoreVersion(id: string, seq: number, label: string) {
    if (!(await uiConfirm({ title: seq === 0 ? "恢复到任务开始前？" : `恢复到版本 ${seq}？`, description: `工作区会回到「${label}」时的状态，之后的改动会被覆盖；历史版本仍会保留，可以再次恢复。`, confirmText: "恢复这个版本", danger: true }))) return
    setVersionsErr(""); setVersionsLoading(true)
    try {
      await api(`/api/agent/tasks/${id}/versions/${seq}/restore`, { method: "POST", body: "{}" })
      clearTaskReview()
      await Promise.all([loadTasks(sessionId), loadFiles(true), loadSessions()])
      const d = await api<{ versions: AgentVersion[] }>(`/api/agent/tasks/${id}/versions`)
      setVersions(d.versions || [])
    } catch (e: any) { setVersionsErr(e.message || "恢复版本失败") }
    finally { setVersionsLoading(false) }
  }

  async function openPreview(f: WFile, keepView = false) {
    if (f.is_dir) return
    setPreviewFile(f)
    setLivePort(null)
    if (!keepView) {
      setSideTab("preview")
      setPreviewWide(false)
      setPreviewWidth("auto")
      setMobilePanelOpen(false)
      setMobileExecOpen(false)
    }
    setPicking(false)
    const guess = fileKind(f)
    setPreview({ path: f.path, kind: guess, loading: true, mode: guess === "html" ? "preview" : undefined })
    try {
      const meta = await api<WFilePreview>(`/api/workspace/file/preview?path=${encodeURIComponent(f.path)}`)
      const kind = meta.kind === "html" || meta.kind === "image" || meta.kind === "pdf" || meta.kind === "binary" ? meta.kind : "text"
      if (kind === "image" || kind === "pdf" || kind === "binary") {
        setPreview({ path: f.path, kind, meta })
        return
      }
      const text = meta.preview || ""
      const html = kind === "html" ? await buildHtmlPreview(text, f.path) : undefined
      // HTML 预览交给服务端签发短期沙箱地址：主站保持严格 CSP，预览里的用户脚本在独立不透明源中运行。
      const doc = html !== undefined ? await api<{ url: string }>("/api/workspace/preview-doc", { method: "POST", body: JSON.stringify({ html }) }) : null
      setPreview({ path: f.path, kind, text, html, url: doc?.url, meta, mode: kind === "html" ? "preview" : undefined })
    } catch (e: any) {
      setPreview({ path: f.path, kind: guess, error: e.message || "读取失败" })
    }
  }

  async function loadRuntime() {
    const seq = ++runtimeReqSeqRef.current
    try {
      const d = await api<RuntimeInfo>("/api/workspace/runtime")
      if (seq !== runtimeReqSeqRef.current) return // 丢弃切换项目前发出的旧目录状态
      setRt(d)
    } catch (e: any) {
      if (seq === runtimeReqSeqRef.current) setRtMsg(e?.message || "读取工作区运行状态失败")
    }
  }

  function togglePicking() {
    if (!preview || preview.kind !== "html") return
    const next = !picking
    setPicking(next)
    if (preview.mode === "source") setPreview({ ...preview, mode: "preview" })
    setTimeout(() => { previewFrameRef.current?.contentWindow?.postMessage({ __bsPickOn: next }, "*") }, 60)
  }

  // 发布当前预览 HTML 所在目录为公开静态网站（目录需含 index.html；后续文件修改即时生效）
  async function publishPreviewSite() {
    if (!previewFile) return
    const p = previewFile.path
    const dir = p.includes("/") ? p.slice(0, p.lastIndexOf("/")) : "."
    const ans = await uiPrompt({
      title: "发布为网站",
      description: `会把工作区「${dir === "." ? "根目录" : dir + "/"}」发布成公开链接（需要该目录里有 index.html）。发布不会复制文件，之后目录里的更新会立即生效，可随时在「仓库 → 已发布网站」取消发布。`,
      defaultValue: dir === "." ? "我的网站" : (dir.split("/").pop() || "我的网站"),
      placeholder: "网站名称",
      confirmText: "发布",
    })
    if (ans === null) return
    const title = ans.trim()
    if (!title) { setErr("网站名称不能为空"); return }
    setSiteBusy(true); setErr(""); setNotice("")
    try {
      const d = await api<{ site: SiteItem; url: string }>("/api/sites", { method: "POST", body: JSON.stringify({ path: dir, title }) })
      setNotice(`已发布为网站：${window.location.origin}${d.url}（目录更新会即时生效，可在「仓库」页管理）`)
      await loadSites()
    } catch (e: any) { setErr(e.message || "发布失败") } finally { setSiteBusy(false) }
  }

  async function renameSite(s: SiteItem) {
    const ans = await uiPrompt({ title: "重命名网站", defaultValue: s.title, placeholder: "网站名称", confirmText: "保存" })
    if (ans === null) return
    const title = ans.trim()
    if (!title || title === s.title) return
    try {
      await api(`/api/sites/${s.id}`, { method: "PATCH", body: JSON.stringify({ title }) })
      await loadSites()
      setNotice(`网站已重命名为「${title}」`)
    } catch (e: any) { setErr(e.message || "重命名失败") }
  }

  async function unpublishSite(s: SiteItem) {
    if (!(await uiConfirm({ title: `取消发布「${s.title}」？`, description: "取消后公开链接会立即失效，工作区里的文件不会被删除，之后可以重新发布。", confirmText: "取消发布", danger: true }))) return
    try {
      await api(`/api/sites/${s.id}`, { method: "DELETE" })
      await loadSites()
      setNotice(`已取消发布「${s.title}」`)
    } catch (e: any) { setErr(e.message || "取消发布失败") }
  }

  async function copySiteLink(s: SiteItem) {
    const url = `${window.location.origin}/sites/${s.slug}/`
    const ok = await copyText(url)
    setNotice(ok ? "已复制网站链接：" + url : "网站链接：" + url)
  }

  // 把拖入的本地文件（或整个文件夹）上传到工作区 uploads/，并把 @路径 引用自动追加到任务描述。
  async function collectDropItems(dt: DataTransfer | null): Promise<{ file: File; rel: string }[]> {
    if (!dt) return []
    const out: { file: File; rel: string }[] = []
    const entries: any[] = []
    for (const item of Array.from(dt.items || [])) {
      const getter = (item as any).webkitGetAsEntry
      if (typeof getter === "function") {
        const en = getter.call(item)
        if (en) entries.push(en)
      }
    }
    const walk = async (en: any, prefix: string): Promise<void> => {
      if (en.isFile) {
        const f: File = await new Promise((resolve, reject) => en.file(resolve, reject))
        out.push({ file: f, rel: prefix + f.name })
      } else if (en.isDirectory) {
        const reader = en.createReader()
        for (;;) {
          const batch: any[] = await new Promise((resolve, reject) => reader.readEntries(resolve, reject))
          if (!batch.length) break
          for (const child of batch) await walk(child, prefix + en.name + "/")
        }
      }
    }
    try {
      for (const en of entries) await walk(en, "")
    } catch { /* 回退到普通文件列表 */ }
    if (out.length > 0) return out
    return Array.from(dt.files || []).map((f) => ({ file: f, rel: f.name }))
  }

  async function handleDropFiles(e: React.DragEvent) {
    e.preventDefault()
    setDragOver(false)
    if (dropBusy) return
    const items = await collectDropItems(e.dataTransfer)
    if (items.length === 0) return
    setDropBusy(true); setErr(""); setNotice(`正在上传 ${items.length} 个文件到工作区…`)
    const okPaths: string[] = []
    const fails: string[] = []
    for (const it of items) {
      if (it.file.size > 10 * 1024 * 1024) { fails.push(it.rel + "（超过 10MB）"); continue }
      const rel = it.rel.replace(/^\/+/, "").replace(/\\/g, "/")
      const target = "uploads/" + rel
      const fd = new FormData()
      fd.append("file", it.file, it.file.name)
      fd.append("path", target)
      try {
        const d = await api<{ path?: string }>("/api/workspace/upload", { method: "POST", body: fd, timeoutMs: 120000 })
        if (!d.path) throw new Error("上传成功但服务端没有返回文件路径")
        okPaths.push(d.path)
      } catch (err: any) { fails.push(it.rel + "（" + (err?.message || "上传失败") + "）") }
    }
    await loadFiles(true)
    if (okPaths.length > 0) {
      setSideTab("files")
      setInput((prev) => (prev.trim() ? prev.trimEnd() + "\n" : "") + okPaths.map((p) => "@" + p).join("\n") + "\n")
      setNotice(`已上传 ${okPaths.length} 个文件到工作区并自动用 @ 引用加入任务描述，可继续补充要求后发送`)
    }
    if (fails.length > 0) setErr(`部分文件未上传：${fails.slice(0, 3).join("、")}${fails.length > 3 ? " 等" : ""}`)
    setDropBusy(false)
  }

  async function loadGitRemotes() {
    try {
      const d = await api<{ remotes: GitRemoteInfo[] }>("/api/workspace/git/remotes")
      const list = d.remotes || []
      setGitRemotes(list)
      if (list.length === 0) setGitRemoteName("origin")
      else if (!list.some((r) => r.name === gitRemoteName)) setGitRemoteName(list[0].name)
    } catch {
      setGitRemotes([])
    }
  }

  async function loadGitCompare() {
    if (gitCompareBusy) return
    setGitCompareBusy(true)
    setGitCollabMsg("")
    try {
      const qs = new URLSearchParams()
      if (gitBase.trim()) qs.set("base", gitBase.trim())
      if (gitHead.trim()) qs.set("head", gitHead.trim())
      if (gitRemoteName) qs.set("remote", gitRemoteName)
      const d = await api<GitCompareInfo>(`/api/workspace/git/compare?${qs.toString()}`)
      setGitCompare(d)
    } catch (e: any) {
      setGitCompare(null)
      setGitCollabMsg(e?.message || "分支对比失败")
    } finally {
      setGitCompareBusy(false)
    }
  }

  async function generateGitDraft() {
    if (gitDraftBusy) return
    setGitDraftBusy(true)
    setGitCollabMsg("")
    setGitPRUrl("")
    try {
      const d = await api<GitPRDraftInfo>("/api/workspace/git/pr-draft", {
        method: "POST",
        body: JSON.stringify({ base: gitBase.trim(), head: gitHead.trim(), remote: gitRemoteName }),
      })
      setGitDraft(d)
      setGitDraftTitle(d.title || "")
      setGitDraftBody(d.body || "")
      if (d.compare) setGitCompare(d.compare)
    } catch (e: any) {
      setGitDraft(null)
      setGitCollabMsg(e?.message || "生成 PR/MR 草稿失败")
    } finally {
      setGitDraftBusy(false)
    }
  }

  async function runGitRemoteAction(action: "fetch" | "pull" | "push") {
    if (rtBusy || !rt?.git.is_repo) return
    if (action === "push") {
      const branch = rt.git.branch || "当前分支"
      const ok = await uiConfirm({
        title: `推送 ${branch} 到 ${gitRemoteName}？`,
        description: `将把 ${branch} 普通推送到远程 ${gitRemoteName}（不会强制推送）。推送会更新远程仓库，请确认后继续。`,
        confirmText: "确认推送",
      })
      if (!ok) return
    }
    setRtBusy(true)
    setRtMsg("")
    setGitCollabMsg("")
    try {
      const body: any = { remote: gitRemoteName }
      if (action === "push") body.confirm = true
      const d = await api<{ message?: string; ok?: boolean }>(`/api/workspace/git/${action}`, { method: "POST", body: JSON.stringify(body) })
      setRtMsg(d.message || "操作成功")
      await Promise.all([loadRuntime(), loadFiles(true), loadGitRemotes()])
    } catch (e: any) {
      setRtMsg(e?.message || "远程操作失败")
    } finally {
      setRtBusy(false)
    }
  }

  async function createGitPR() {
    if (!gitDraft || gitPRBusy || !gitDraft.provider.available) return
    const ok = await uiConfirm({
      title: `创建草稿 PR/MR？`,
      description: `会在 ${gitProviderLabel(gitDraft.provider.provider)} 上从 ${gitDraft.head} 合并到 ${gitDraft.base} 创建草稿，请确认该分支已经推送到远程。创建前会再次由你确认，不会自动合并或发布。`,
      confirmText: "创建草稿",
    })
    if (!ok) return
    setGitPRBusy(true)
    setGitCollabMsg("")
    setGitPRUrl("")
    try {
      const d = await api<{ ok: boolean; created: boolean; message?: string; url?: string }>("/api/workspace/git/pr", {
        method: "POST",
        body: JSON.stringify({ base: gitDraft.base, head: gitDraft.head, remote: gitDraft.remote, title: gitDraftTitle.trim(), body: gitDraftBody.trim(), confirm: true }),
      })
      setGitCollabMsg(d.message || "已创建草稿 PR/MR")
      setGitPRUrl(d.url || "")
    } catch (e: any) {
      setGitCollabMsg(e?.message || "创建草稿 PR/MR 失败")
    } finally {
      setGitPRBusy(false)
    }
  }

  async function copyGitDraft() {
    const text = `${gitDraftTitle.trim()}\n\n${gitDraftBody.trim()}`.trim()
    const ok = await copyText(text)
    setGitCollabMsg(ok ? "已复制 PR/MR 草稿标题与正文" : "复制失败，请手动选中文本复制")
  }

  async function copyGitPRLink() {
    if (!gitPRUrl) return
    const ok = await copyText(gitPRUrl)
    setGitCollabMsg(ok ? "已复制 PR/MR 链接" : "复制失败，请手动复制链接")
  }

  async function openSideTab(tab: "files" | "preview" | "git" | "terminal" | "browser" | "subagents") {
    setSideTab(tab)
    setRtMsg("")
    setMobileExecOpen(false)
    if (typeof window !== "undefined" && window.matchMedia("(max-width: 720px)").matches) setMobilePanelOpen(true)
    if (tab === "files") { await Promise.all([loadFiles(true), loadTrash()]); return }
    if (tab === "preview") return
    if (tab === "subagents") { await loadTasks(sessionId); return }
    if (tab === "git") await Promise.all([loadRuntime(), loadSites(), loadGitRemotes(), loadGitGraph(true)])
    else await loadRuntime()
  }

  async function gitPost(path: string, body: any, okMsg: string) {
    setRtBusy(true)
    setRtMsg("")
    try {
      const d = await api<{ message?: string; ok?: boolean }>(path, { method: "POST", body: JSON.stringify(body || {}) })
      setRtMsg(d.message || okMsg)
      await loadRuntime()
      await loadFiles(true)
      if (sideTab === "git") void loadGitRemotes()
    } catch (e: any) {
      setRtMsg(e?.message || "操作失败")
    } finally {
      setRtBusy(false)
    }
  }

  async function loadDiff(path: string) {
    setDiffPath(path)
    setDiffText("读取差异中…")
    try {
      const d = await api<{ diff: string }>(`/api/workspace/git/diff?path=${encodeURIComponent(path)}`)
      setDiffText(d.diff || "这个文件没有可显示的差异。")
    } catch (e: any) {
      setDiffText(e?.message || "读取差异失败")
    }
  }

  async function loadGitLog() {
    if (logText) { setLogText(""); return }
    try {
      const d = await api<{ log: string }>("/api/workspace/git/log?limit=8")
      setLogText(d.log || "还没有提交记录。")
    } catch (e: any) {
      setLogText(e?.message || "读取提交记录失败")
    }
  }

  async function loadGitGraph(reset = true) {
    setGitGraphBusy(true); setGitGraphErr("")
    const offset = reset ? 0 : gitGraphOffset
    try {
      const d = await api<{ commits: GitGraphCommit[]; has_more: boolean; next_offset: number; branches?: string[]; current_branch?: string }>(`/api/workspace/git/graph?limit=12&offset=${offset}`)
      const commits = d.commits || []
      setGitGraph((prev) => (reset ? commits : [...prev, ...commits]))
      setGitGraphMore(!!d.has_more); setGitGraphOffset(d.next_offset || offset + commits.length)
      setGitGraphBranches(d.branches || []); setGitGraphCurrent(d.current_branch || "")
    } catch (e: any) {
      setGitGraphErr(e?.message || "读取提交图失败")
      if (reset) { setGitGraph([]); setGitGraphMore(false); setGitGraphOffset(0) }
    } finally { setGitGraphBusy(false) }
  }

  async function switchRepoBranch(name: string) {
    if (!name || name === gitGraphCurrent || rtBusy) return
    if (!(await uiConfirm({ title: `切换到分支 ${name}？`, description: "会切换主工作区当前分支；如果工作区有未提交改动，git 可能拒绝切换，请先提交或暂存。", confirmText: `切换到 ${name}` }))) return
    setRtBusy(true); setRtMsg("")
    try {
      const d = await api<{ message?: string }>("/api/workspace/git/branch", { method: "POST", body: JSON.stringify({ action: "switch", name }) })
      setRtMsg(d.message || `已切换到分支 ${name}`)
      await loadRuntime(); await loadGitGraph(true); void loadGitRemotes()
    } catch (e: any) { setRtMsg(e?.message || "切换分支失败") }
    finally { setRtBusy(false) }
  }

  async function worktreeAction(name: string, action: "merge" | "remove" | "discard") {
    if (rtBusy) return
    const conf = action === "merge"
      ? { title: `合并工作树 ${name}？`, description: "会把工作树里的改动提交并合并回主工作区当前分支；主工作区未提交的改动会先自动提交，发生冲突会自动中止。", confirmText: "合并到主工作区", danger: false }
      : action === "discard"
        ? { title: `丢弃工作树 ${name}？`, description: "会强制移除工作树目录并删除对应分支，工作树里未合并的改动将无法恢复；主工作区不受影响。", confirmText: "丢弃工作树", danger: true }
        : { title: `移除工作树 ${name}？`, description: "会移除工作树目录；未提交的改动会一并删除（普通工作树保留分支，自包含克隆工作树同时清理分支）。", confirmText: "移除工作树", danger: true }
    if (!(await uiConfirm(conf))) return
    setRtBusy(true); setRtMsg(""); setErr("")
    try {
      const d = await api<{ message?: string }>("/api/workspace/git/worktree", { method: "POST", body: JSON.stringify({ action, name }) })
      setRtMsg(d.message || "操作完成")
      await Promise.all([loadRuntime(), loadGitGraph(true), loadTasks(sessionId)])
      if (sideTab === "git") void loadGitRemotes()
    } catch (e: any) { setErr(e?.message || "工作树操作失败") }
    finally { setRtBusy(false) }
  }

  async function openWorktreeInTerminal(name: string) {
    if (rtBusy) return
    setRtBusy(true); setRtMsg(""); setErr("")
    try {
      await api("/api/workspace/terminals", { method: "POST", body: JSON.stringify({ command: `cd .badseed/worktrees/${name} && pwd && exec sh` }) })
      setRtMsg(`已在主工作区终端打开工作树 ${name}`)
      setSideTab("terminal")
      await loadRuntime()
    } catch (e: any) { setErr(e?.message || "打开工作树终端失败") }
    finally { setRtBusy(false) }
  }

  async function searchFileContent() {
    const q = fileSearch.trim()
    if (!q) { setFileHits([]); setFileHitsMsg(""); return }
    setFileHitsBusy(true); setFileHitsMsg("")
    try {
      const d = await api<{ results?: { path: string; line?: number; start_line?: number; snippet?: string }[] }>(`/api/code-index/search?q=${encodeURIComponent(q)}&limit=12&mode=keyword`)
      const hits = (d.results || []).map((r) => ({ path: r.path, line: r.line || r.start_line, snippet: (r.snippet || "").trim().slice(0, 180) }))
      setFileHits(hits)
      if (hits.length === 0) setFileHitsMsg("内容中没有匹配结果；可以按文件名搜索或换个关键词。")
    } catch (e: any) {
      setFileHits([]); setFileHitsMsg(e?.message || "内容搜索失败（可先让工作区构建代码索引）")
    } finally { setFileHitsBusy(false) }
  }

  function toggleDir(path: string) {
    setCollapsedDirs((prev) => { const next = new Set(prev); if (next.has(path)) next.delete(path); else next.add(path); return next })
  }

  function onFileListKey(e: React.KeyboardEvent, path?: string) {
    const list = Array.from(document.querySelectorAll<HTMLElement>(".agent-file-list .agent-file-main, .agent-file-list .agent-tree-dir"))
    const idx = list.indexOf(e.currentTarget as HTMLElement)
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault(); const next = list[idx + (e.key === "ArrowDown" ? 1 : -1)]; if (next) next.focus()
    } else if (e.key === "ArrowRight" && path && collapsedDirs.has(path)) { e.preventDefault(); toggleDir(path) }
    else if (e.key === "ArrowLeft" && path && !collapsedDirs.has(path)) { e.preventDefault(); toggleDir(path) }
  }

  async function startTerminal() {
    if (!termCmd.trim()) return
    setRtBusy(true)
    setRtMsg("")
    try {
      await api("/api/workspace/terminals", { method: "POST", body: JSON.stringify({ command: termCmd.trim() }) })
      setTermCmd("")
      await loadRuntime()
    } catch (e: any) {
      setRtMsg(e?.message || "启动失败")
    } finally {
      setRtBusy(false)
    }
  }

  async function stopTerminal(id: string) {
    try {
      await api("/api/workspace/terminals/stop", { method: "POST", body: JSON.stringify({ id }) })
      await loadRuntime()
    } catch (e: any) {
      setRtMsg(e?.message || "停止失败")
    }
  }

  async function installLSP(key: string) {
    if (lspBusy) return
    setLspBusy(key)
    setRtMsg(`正在安装 ${key} 语言服务器…可能需要几十秒`)
    try {
      const d = await api<{ message?: string }>("/api/workspace/lsp/install", { method: "POST", body: JSON.stringify({ language: key }) })
      setRtMsg(d.message || "安装完成")
      await loadRuntime()
    } catch (e: any) {
      setRtMsg(e?.message || "安装失败")
    } finally {
      setLspBusy("")
    }
  }

  async function readTerminal(id: string) {
    try {
      const d = await api<{ output: string; next: number }>(`/api/workspace/terminals/output?id=${encodeURIComponent(id)}&offset=-1`)
      setTermOut((prev) => ({ ...prev, [id]: d.output || "" }))
    } catch { /* 任务日志尚未生成时忽略 */ }
  }

  async function startInteractiveShell() {
    if (rtBusy) return
    setRtBusy(true); setRtMsg("")
    try {
      await api("/api/workspace/terminals", { method: "POST", body: JSON.stringify({ command: "bash", pty: true, cols: 100, rows: 28 }) })
      await loadRuntime()
    } catch (e: any) { setRtMsg(e?.message || "打开终端失败") } finally { setRtBusy(false) }
  }

  function openLivePreview(port: number) {
    setPreview({ path: `localhost:${port}/`, kind: "live", mode: "preview" })
    setPreviewFile(null)
    setLivePort(port)
    setLiveTick((t) => t + 1)
    setPicking(false)
    setPreviewWide(false)
    setSideTab("preview")
    void loadRuntime()
  }

  function closePreview() {
    setPreview(null); setPreviewFile(null); setLivePort(null); setPicking(false); setPreviewWide(false)
    if (typeof window !== "undefined" && window.matchMedia("(max-width: 720px)").matches) { setSideTab("files"); setMobilePanelOpen(false) }
  }

  function openPreviewInNewWindow() {
    if (!preview) return
    if (preview.kind === "live" && livePort !== null) {
      window.open(`/api/workspace/preview/${livePort}/`, "_blank", "noopener,noreferrer")
      return
    }
    if (preview.kind === "html" && preview.url) {
      window.open(preview.url, "_blank", "noopener,noreferrer")
      return
    }
    if (preview.path) window.open(`/api/workspace/file?path=${encodeURIComponent(preview.path)}`, "_blank", "noopener,noreferrer")
  }

  useEffect(() => {
    if (sideTab !== "terminal" && !splitTerm) return
    let alive = true
    const tick = async () => {
      if (document.visibilityState === "hidden") return
      try {
        const d = await api<RuntimeInfo>("/api/workspace/runtime")
        if (!alive) return
        setRt(d)
        for (const t of d.terminals || []) {
          if (t.pty) continue // PTY 走 SSE 实时流，不再轮询日志
          try {
            const o = await api<{ output: string; next: number }>(`/api/workspace/terminals/output?id=${encodeURIComponent(t.id)}&offset=-1`)
            if (alive) setTermOut((prev) => ({ ...prev, [t.id]: o.output || "" }))
          } catch { /* ignore */ }
        }
      } catch { /* ignore */ }
    }
    void tick()
    const iv = setInterval(() => { void tick() }, 2000)
    return () => { alive = false; clearInterval(iv) }
  }, [sideTab, splitTerm])

  function onInputChange(v: string) {
    setInput(v)
    const m = v.match(/([@$])([^\s@$]*)$/)
    setMention(m ? { kind: m[1] as "@" | "$", q: m[2] } : null)
  }

  // 输入框随内容自适应高度（手机端最多约 4 行），长任务描述不会被压在两行里反复内部滚动。
  useEffect(() => {
    const ta = agentTaRef.current
    if (!ta) return
    ta.style.height = "auto"
    ta.style.height = Math.min(140, Math.max(44, ta.scrollHeight)) + "px"
  }, [input])

  const mentionItems = mention
    ? mention.kind === "@"
      ? files.filter((f) => !f.is_dir && !isBuiltinSkillPath(f.path) && f.path.toLowerCase().includes(mention.q.toLowerCase())).slice(0, 8).map((f) => ({ value: f.path, meta: fmtSize(f.size) }))
      : workspaceSkills.filter((name) => name.toLowerCase().includes(mention.q.toLowerCase())).slice(0, 8).map((name) => ({ value: name, meta: "工作区技能" }))
    : []

  function insertMention(value: string) {
    if (!mention) return
    const token = mention.kind === "@" ? "@" + value + " " : "$" + value + " "
    setInput((prev) => prev.replace(/[@$][^\s@$]*$/, token))
    setMention(null)
    setTimeout(() => { const el = document.querySelector<HTMLTextAreaElement>('textarea[placeholder*="描述你想完成的任务"]'); el?.focus() }, 0)
  }

  function onKeyDown(e: React.KeyboardEvent<HTMLTextAreaElement>) {
    if (mention && mentionItems.length > 0 && (e.key === "Enter" || e.key === "Tab") && !e.nativeEvent.isComposing) {
      e.preventDefault()
      insertMention(mentionItems[0].value)
      return
    }
    if (e.key === "Escape" && mention) { setMention(null); return }
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      void send()
    }
  }

  function terminalCard(t: TerminalInfo) {
    return (
      <div className={`term-card${t.pty ? " pty" : ""}`} key={t.id}>
        <div className="term-head">
          <span className="term-id">{t.id}</span>
          <span className={`term-state ${t.running ? "on" : "off"}`}>{t.running ? "运行中" : `已结束(${t.exit_code})`}</span>
          {t.pty && <span className="badge accent" title="真实 PTY 终端：支持 vim/top、方向键、Ctrl-C、窗口自适应与断线重连">PTY 终端</span>}
          {t.network && <span className={`badge${t.network !== "allow" ? " accent" : ""}`} title={t.network === "offline" ? "断网严格模式：独立网络命名空间，不能访问外网或宿主机本地端口" : t.network === "proxy" ? "白名单代理：只能通过内置代理访问白名单域名，无法访问内网与本机端口" : "允许联网：遵循工作区默认网络策略"}>{t.network === "offline" ? "断网" : t.network === "proxy" ? "白名单" : "联网"}</span>}
          {!t.pty && t.interactive && <span className="badge" title="旧版逐行交互任务">交互</span>}
          {!!t.preview_port && (
            <button type="button" className="btn small primary" onClick={() => openLivePreview(t.preview_port!)} title={`在右侧实时预览本地端口 ${t.preview_port}（代理到 /api/workspace/preview/${t.preview_port}/）`}>实时预览 :{t.preview_port}</button>
          )}
          {!t.pty && <button className="btn ghost small" onClick={() => void readTerminal(t.id)}>刷新</button>}
          {t.running && <button className="btn ghost small" onClick={() => void stopTerminal(t.id)}>停止</button>}
        </div>
        <div className="term-cmd small">{t.command}</div>
        {t.limit_reason && <div className="small" style={{ margin: "6px 0", padding: "7px 9px", borderRadius: 8, background: "var(--warn-bg, rgba(217,119,6,.12))", color: "var(--warn, #b45309)" }} role="status">限制原因：{t.limit_reason}</div>}
        {t.pty ? <PtyTerminal id={t.id} running={t.running} /> : <pre className="term-out">{termOut[t.id] ?? "（点刷新读取输出）"}</pre>}
      </div>
    )
  }

  const subagentEntries = tasks.flatMap((t) => (t.subtasks || []).map((sub) => ({ task: t, sub })))

  return (
    <div className="agent">
      <div className="agent-head">
        <div className="agent-head-title">
          <span className="agent-head-icon"><IconTerminal size={17} /></span>
          <div>
            <b>工作区</b>
            <span className="small muted">智能体在真实目录里读写文件、运行命令，成果可直接查看和下载</span>
          </div>
        </div>
        <div className="agent-head-ops">
          {onBack && <button type="button" className="btn ghost small agent-back" onClick={onBack} title="返回对话" aria-label="返回对话"><IconBack size={14} /><span>对话</span></button>}
          <span className="agent-mobile-title">工作区</span>
          <select className="input agent-sel agent-task-jump" value={sessionId} onChange={(e) => selectSession(e.target.value)} title="切换历史任务" aria-label="切换历史任务">
            <option value="">选择历史任务…</option>
            {sessions.map((s) => <option key={s.session_id} value={s.session_id}>{s.title || s.prompt.slice(0, 18)}</option>)}
          </select>
          <button type="button" className="btn ghost small agent-projects-toggle" onClick={() => setMobileProjectsOpen((v) => !v)} aria-label="项目筛选与整理" aria-expanded={mobileProjectsOpen} title="项目筛选与整理"><IconFolder size={14} /></button>
          <button type="button" className="btn ghost small agent-panel-toggle" onClick={() => setMobilePanelOpen(true)} aria-label="打开产物、仓库、终端与浏览器面板" title="打开面板"><IconFolder size={15} /><span>面板</span></button>
          <button className="btn small agent-new-task" onClick={() => void startNew()}>＋<span className="agent-new-label"> 新任务</span></button>
        </div>
      </div>

      {tasks.length > 0 && (
        <SeedLine
          hint="这个工作区线程的进度"
          defaultOpen
          storageKey="bs_agent_seedline_open"
          stats={(() => {
            const last = tasks[tasks.length - 1]
            const changed = tasks.reduce((n, t) => n + (t.changes?.length || 0), 0)
            const list: SeedStat[] = [
              { label: "任务", value: `${tasks.length} 个` },
              { label: "当前", value: STATUS_LABEL[last.status] || last.status },
              { label: "改动", value: `${changed} 个文件` },
            ]
            const listed = visibleFiles.filter((f) => !f.is_dir && !f.path.split("/").some((p) => p.startsWith("."))).length
            if (listed > 0) list.push({ label: "产物", value: `${listed} 个` })
            return list
          })()}
          actions={[
            { label: "看产物", onClick: () => void openSideTab("files"), title: "打开右侧产物列表" },
            { label: "刷新", onClick: () => { void loadTasks(sessionId); void loadFiles(true) }, title: "刷新当前任务进度与产物" },
          ] satisfies SeedAction[]}
        />
      )}
      <div className={`agent-layout ${sideTab === "preview" && preview && !previewWide ? "preview-side" : ""} ${previewWide && preview ? "preview-wide" : ""} ${splitTerm && preview && sideTab === "preview" ? "split-term" : ""}`}>
        <aside className="agent-side">
          <div className="agent-side-head">
            <b>任务记录</b>
            <button className="btn ghost small" onClick={() => void loadSessions()} title="刷新任务记录"><IconRefresh size={13} /></button>
          </div>
          <div className="agent-side-projects">
            <select className="agent-ctl agent-proj-sel" value={projectFilter} onChange={(e) => switchProject(e.target.value)} aria-label="切换项目工作区" title="切换项目工作区">
              <option value="all">全部任务 · 主工作区</option>
              <option value="__none__">未分组 · 主工作区</option>
              {projects.map((p) => <option key={p.id} value={p.id}>项目目录：{p.name}（{p.threads}）</option>)}
            </select>
            <button type="button" className="sess-act" onClick={() => void createProject()} title="新建项目" aria-label="新建项目"><IconPlus size={12} /></button>
            {projectFilter !== "all" && projectFilter !== "__none__" && (
              <>
                <button type="button" className="sess-act" onClick={() => void renameProject()} title="重命名项目" aria-label="重命名项目"><IconPencil size={12} /></button>
                <button type="button" className="sess-act" onClick={() => void deleteProject()} title="删除项目" aria-label="删除项目"><IconTrash size={12} /></button>
              </>
            )}
          </div>
          <div className="agent-side-proj-now small muted" title="智能体的读写、终端、索引与策略都限定在当前目录内">
            当前工作目录：<b>{activeProjectId ? (projects.find((p) => p.id === activeProjectId)?.name || "项目目录") : "主工作区"}</b>
            {activeProjectId && <span> · {projects.find((p) => p.id === activeProjectId)?.dir || "独立目录"}</span>}
          </div>
          <div className="agent-side-search">
            <IconSearch size={13} />
            <input value={sessQ} onChange={(e) => setSessQ(e.target.value)} placeholder="搜索任务" aria-label="搜索任务" />
            {sessQ && <button type="button" onClick={() => setSessQ("")} title="清空搜索" aria-label="清空搜索"><IconClose size={11} /></button>}
          </div>
          <div className="agent-side-filter" role="tablist" aria-label="任务范围">
            <button type="button" className={sessView === "active" ? "on" : ""} onClick={() => setSessView("active")}>任务</button>
            <button type="button" className={sessView === "archived" ? "on" : ""} onClick={() => setSessView("archived")}>已归档</button>
            <button type="button" className="agent-batch-toggle" onClick={() => { setBatchSess((v) => !v); setSelectedSess(new Set()) }} title="批量归档、恢复或移动任务">{batchSess ? "完成" : "批量管理"}</button>
          </div>
          {batchSess && (
            <div className="agent-batch-bar" role="group" aria-label="批量会话管理">
              <label className="agent-batch-all">
                <input
                  type="checkbox"
                  checked={sessions.length > 0 && sessions.every((x) => selectedSess.has(x.session_id))}
                  onChange={(e) => setSelectedSess(e.target.checked ? new Set(sessions.map((x) => x.session_id)) : new Set())}
                />
                <span>全选</span>
              </label>
              <span className="small muted">已选 {selectedSess.size} 个</span>
              <div className="agent-batch-ops">
                <button type="button" className="btn small" disabled={batchBusy || selectedSess.size === 0} onClick={() => void batchPatchSess({ archived: true }, "已归档")}>{batchBusy ? "处理中…" : "归档"}</button>
                <button type="button" className="btn small ghost" disabled={batchBusy || selectedSess.size === 0} onClick={() => void batchPatchSess({ archived: false }, "已恢复")}>恢复</button>
                <button type="button" className="btn small ghost" disabled={batchBusy || selectedSess.size === 0} onClick={() => void batchMoveSess()}>移到项目</button>
              </div>
            </div>
          )}
          <div className="agent-sess-scroll">
            {sessions.length === 0 && <div className="empty">{sessView === "archived" ? (sessQ ? "没有匹配的已归档任务" : "还没有归档的任务") : (sessQ ? "没有匹配的任务" : "还没有任务。\n在右侧写下要做的事开始。")}</div>}
            {pagedSessions.visible.map((s) => (
              <div key={s.session_id} className={`agent-sess ${sessionId === s.session_id ? "on" : ""}`}>
                {batchSess && (
                  <input
                    type="checkbox"
                    className="agent-sess-check"
                    checked={selectedSess.has(s.session_id)}
                    onChange={() => toggleSelectSess(s.session_id)}
                    aria-label={`选择任务 ${s.title || s.prompt.slice(0, 20)}`}
                  />
                )}
                {renamingSess === s.session_id ? (
                  <input
                    className="agent-sess-rename"
                    value={renameVal}
                    autoFocus
                    onChange={(e) => setRenameVal(e.target.value)}
                    onBlur={() => void commitRenameSess(s)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") { e.preventDefault(); (e.target as HTMLInputElement).blur() }
                      if (e.key === "Escape") { setRenamingSess(""); setRenameVal("") }
                    }}
                    aria-label="重命名任务"
                  />
                ) : (
                  <button type="button" className="agent-sess-main" onClick={() => selectSession(s.session_id)} onDoubleClick={() => startRenameSess(s)} title={s.prompt}>
                    <span className="t">{s.title || s.prompt.slice(0, 24)}{s.pinned && <span className="pin-tag">置顶</span>}{s.project_id && <span className="pin-tag proj-tag">{projects.find((p) => p.id === s.project_id)?.name || "项目"}</span>}</span>
                    <span className="p">{s.prompt}</span>
                    <span className="m">
                      <span className={`agent-status ${s.status}`}>{STATUS_LABEL[s.status] || s.status}</span>
                      <span>{fmtDateTime(s.updated_at)}</span>
                    </span>
                  </button>
                )}
                <div className="agent-sess-actions">
                  {!s.archived && (
                    <button type="button" className={`sess-act ${s.pinned ? "on" : ""}`} onClick={(e) => { e.stopPropagation(); void toggleSessPin(s) }} title={s.pinned ? "取消置顶" : "置顶"} aria-label={s.pinned ? "取消置顶" : "置顶"}><IconPin size={12} /></button>
                  )}
                  <button type="button" className="sess-act" onClick={(e) => { e.stopPropagation(); startRenameSess(s) }} title="重命名" aria-label="重命名任务"><IconPencil size={12} /></button>
                  <button type="button" className="sess-act" onClick={(e) => { e.stopPropagation(); void moveSessionToProject(s) }} title={s.project_id ? "移动到其他项目 / 未分组" : "移动到项目"} aria-label="移动到项目"><IconFolder size={12} /></button>
                  <button type="button" className="sess-act sess-act-text" onClick={(e) => { e.stopPropagation(); void toggleSessArchive(s) }} title={s.archived ? "恢复到任务列表" : "归档（从任务列表收起）"} aria-label={s.archived ? "恢复任务" : "归档任务"}>{s.archived ? "恢复" : "归档"}</button>
                </div>
              </div>
            ))}
            <ListLoadMore hidden={pagedSessions.hidden} total={pagedSessions.total} onMore={pagedSessions.loadMore} />
          </div>
        </aside>

        {/* eslint-disable-next-line jsx-a11y/no-static-element-interactions -- 拖放上传/内容是文件选择按钮的补充，键盘用户走文件操作按钮 */}
        <section
          className={`agent-main ${dragOver ? "drag-over" : ""}`}
          onDragOver={(e) => {
            if (Array.from(e.dataTransfer?.types || []).includes("Files")) {
              e.preventDefault()
              e.dataTransfer.dropEffect = "copy"
              if (!dragOver) setDragOver(true)
            }
          }}
          onDragLeave={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragOver(false)
          }}
          onDrop={(e) => void handleDropFiles(e)}
        >
          {dragOver && (
            <div className="agent-drop-mask" role="status">
              <div>
                <b>松开即可上传到工作区</b>
                <span>文件会保存到 uploads/ 并自动用 @ 引用加入任务描述 · 支持拖入整个文件夹（单文件不超过 10MB）</span>
              </div>
            </div>
          )}
          <div className="agent-thread" ref={threadRef}>
            {tasks.length === 0 && (
              <div className="agent-welcome">
                <div className="agent-welcome-icon"><IconTerminal size={26} /></div>
                <h2>在工作区里直接做事</h2>
                <p className="muted">它可以浏览文件、写文件、改代码、跑命令；遇到长任务会在后台继续执行，刷新页面也能回来查看进度。</p>
                <div className="agent-examples">
                  {EXAMPLES.map((ex) => (
                    <button key={ex} className="agent-example" onClick={() => void send(ex)} disabled={busy}>
                      <span>{ex}</span><span className="arrow">→</span>
                    </button>
                  ))}
                </div>
              </div>
            )}
            {tasks.map((t) => {
              const isRunning = t.status === "queued" || t.status === "running" || t.status === "waiting"
              return (
                <div className="agent-task" key={t.id}>
                  <div className="agent-user"><div className="bubble">{t.prompt}</div></div>
                  <div className="agent-run">
                    <div className="agent-run-head">
                      <span className={`agent-status ${t.status}`}>{STATUS_LABEL[t.status] || t.status}</span>
                      {t.worktree && t.worktree_discarded && <span className="badge" title="工作树已丢弃清理，主工作区不受影响">已丢弃</span>}
                      {t.worktree && !t.worktree_merged && !t.worktree_discarded && <span className="badge accent" title={`独立工作树：${t.worktree}，不影响主工作区`}>独立工作树</span>}
                      {t.worktree && t.worktree_merged && <span className="badge ok" title="已合并回主工作区">已合并</span>}
                      {t.goal && <span className="badge accent" title="目标模式：持续执行到验收完成">目标</span>}
                      {t.sandbox_offline && <span className="badge accent" title="断网严格模式：命令与终端不能访问外网、本机服务，联网工具已禁用">断网</span>}
                      {(!!t.budget_tokens || !!t.budget_cost_micro || !!t.budget_rounds || !!t.budget_seconds) && (
                        <span className="badge" title={`任务预算：${[
                          t.budget_tokens ? `Token ≤ ${t.budget_tokens}` : "",
                          t.budget_cost_micro ? `金额 ≤ ¥${(t.budget_cost_micro / 1e6).toFixed(2)}` : "",
                          t.budget_rounds ? `轮数 ≤ ${t.budget_rounds}` : "",
                          t.budget_seconds ? `时长 ≤ ${t.budget_seconds} 秒` : "",
                        ].filter(Boolean).join(" · ")}`}>预算</span>
                      )}
                      {t.reasoning && t.reasoning !== "auto" && <span className="badge" title={`推理强度：${t.reasoning === "high" ? "高" : t.reasoning === "medium" ? "中" : "低"}`}>推理{t.reasoning === "high" ? "高" : t.reasoning === "medium" ? "中" : "低"}</span>}
                      <span className="small muted">{t.model_name || t.model}{t.rounds ? ` · ${t.rounds} 轮` : ""} · {fmtDateTime(t.created_at)}</span>
                      {t.can_merge_worktree && (
                        <button className="btn small" disabled={mergeBusy === t.id || discardBusy === t.id} onClick={() => void mergeWorktree(t.id, t.worktree || "")}>{mergeBusy === t.id ? "合并中…" : "合并到主工作区"}</button>
                      )}
                      {t.can_discard_worktree && (
                        <button className="btn small ghost" disabled={mergeBusy === t.id || discardBusy === t.id} onClick={() => void discardWorktree(t.id, t.worktree || "")} title="丢弃这个独立工作树里未合并的改动">{discardBusy === t.id ? "丢弃中…" : "丢弃工作树"}</button>
                      )}
                      {isRunning && <button className="btn small ghost" onClick={() => void cancelTask(t.id)}><IconStop size={13} /> 停止</button>}
                      {!isRunning && !t.worktree_discarded && <button className="btn small ghost" onClick={() => void openVersions(t.id)}>{versionsTask === t.id ? "收起版本" : "版本历史"}</button>}
                    </div>
                    {(() => {
                      const stages = taskCheckpoints(t)
                      const stopped = t.status === "error" || t.status === "cancelled"
                      return (
                        <div className="agent-checkpoints" aria-label="任务阶段检查点">
                          {stages.map((st, i) => (
                            <span className={`agent-cp ${st.state}`} key={st.key} title={st.hint}>
                              <i aria-hidden="true">{st.state === "done" ? "✓" : st.state === "stopped" ? "!" : i + 1}</i>
                              <b>{st.label}</b>
                            </span>
                          ))}
                          {stopped && <button type="button" className="btn small agent-resume" onClick={() => resumeTask(t)} title="把原任务、出错原因和上次进度填入输入框，确认后从断点继续">接着上次继续</button>}
                        </div>
                      )
                    })()}
                    {(t.subtasks?.length || 0) > 0 && (
                      <div className="agent-subtasks" aria-label="子智能体任务树">
                        <div className="agent-subtasks-head">
                          <b>子智能体任务 {t.subtasks!.length}</b>
                          <span className="small muted">并行 / 后台委派，随主任务展示</span>
                        </div>
                        {t.subtasks!.map((sub) => {
                          const subActive = sub.status === "queued" || sub.status === "running"
                          const subRounds = sub.rounds ? `${sub.rounds}${sub.max_rounds ? `/${sub.max_rounds}` : ""} 轮` : (sub.max_rounds ? `最多 ${sub.max_rounds} 轮` : "")
                          return (
                            <div className={`agent-subtask ${sub.status}`} key={sub.id}>
                              <div className="agent-subtask-head">
                                <span className="agent-subtask-dot" aria-hidden="true" />
                                <span className="agent-subtask-desc">{sub.description || "子任务"}</span>
                                <span className={`agent-status ${sub.status}`}>{STATUS_LABEL[sub.status] || sub.status}</span>
                                <span className="small muted">
                                  {sub.mode === "write" ? "可写" : "只读"}
                                  {sub.model_name ? ` · ${sub.model_name}` : ""}
                                  {subRounds ? ` · ${subRounds}` : ""}
                                  {(sub.prompt_tokens || sub.completion_tokens) ? ` · tokens ${sub.prompt_tokens || 0}/${sub.completion_tokens || 0}` : ""}
                                </span>
                                <button className="btn small ghost" onClick={() => setSubDir({ task: t, sub })}>事件与结果</button>
                                {subActive && (
                                  <button className="btn small ghost" disabled={cancelingSubtask === sub.id} onClick={() => void cancelSubtask(t.id, sub.id)}>
                                    {cancelingSubtask === sub.id ? "取消中…" : "取消"}
                                  </button>
                                )}
                              </div>
                              {sub.status === "done" && sub.result && (
                                <details className="agent-subtask-details">
                                  <summary>查看子智能体结果</summary>
                                  <pre className="agent-subtask-out">{sub.result}</pre>
                                </details>
                              )}
                              {sub.status !== "done" && (sub.error || (sub.status === "cancelled" && sub.result)) && (
                                <pre className="agent-subtask-out error">{sub.error || sub.result}</pre>
                              )}
                            </div>
                          )
                        })}
                      </div>
                    )}
                    {(t.events || []).map((ev) => (
                      <div className={`agent-ev ${ev.status}`} key={ev.id}>
                        <div className="agent-ev-head">
                          <span className="agent-ev-name">{TOOL_LABEL[ev.name] || ev.name}</span>
                          {ev.name !== "usage" && <span className="agent-ev-sum">{ev.summary}</span>}
                          <span className="agent-ev-state">
                            {ev.status === "waiting" ? "等待确认" : ev.status === "approved" ? "已允许" : ev.status === "running" ? "执行中…" : ev.status === "error" ? (ev.name === "goal_check" ? "需继续" : ev.name === "prompt_guard" ? "风险提示" : "有问题") : ev.status === "denied" ? "已拒绝" : ev.status === "cancelled" ? "未执行" : "完成"}
                          </span>
                        </div>
                        {ev.input && ev.status === "waiting" && <pre className="agent-ev-out">{ev.input}</pre>}
                        {ev.status === "waiting" && ev.type === "tool" && (
                          <div className="agent-approval">
                            <span className="small muted">这个操作会改动工作区或运行命令，确认后才会执行。</span>
                            <button className="btn small" disabled={!!deciding} onClick={() => void decide(t.id, ev.id, "allow")}>允许执行</button>
                            <button className="btn small ghost" disabled={!!deciding} onClick={() => void decide(t.id, ev.id, "allow", true)} title={`本任务内后续再调用「${TOOL_LABEL[ev.name] || ev.name}」时不再逐次确认`}>本任务内允许同类</button>
                            <button className="btn small ghost" disabled={!!deciding} onClick={() => void decide(t.id, ev.id, "deny")}>拒绝</button>
                          </div>
                        )}
                        {ev.output && ev.status !== "waiting" && (() => {
                          const usage = ev.name === "usage" ? usageSummary(ev.output) : null
                          return usage ? <div className="agent-ev-usage">{usage}</div> : <pre className="agent-ev-out">{ev.output}</pre>
                        })()}
                      </div>
                    ))}
                    {t.status === "running" && t.live_text && (
                      <div className="agent-live"><span className="agent-live-tag">实时输出</span>{t.live_text}<span className="agent-live-caret" /></div>
                    )}
                    {t.status === "waiting" && <div className="agent-thinking waiting"><span className="thinking-orb" aria-hidden="true" />等待你确认下一步操作…</div>}
                    {(t.status === "queued" || t.status === "running") && <div className="agent-thinking"><span className="thinking-orb" aria-hidden="true" />智能体正在思考和执行工具…</div>}
                    {t.changes && t.changes.length > 0 && !t.rolled_back && (() => {
                      const activeReview = taskReview?.task === t.id ? taskReview : null
                      const reviewChanges = activeReview?.changes || []
                      const totalItems = reviewChanges.reduce((n, c) => n + (c.status === "modified" ? Math.max(c.total_hunks, (c.hunks || []).length) : 1), 0)
                      const acceptedItems = reviewChanges.reduce((n, c) => n + (c.status === "modified" ? c.accepted_hunks : (c.file_accepted ? 1 : 0)), 0)
                      const unresolved = diffComments.filter((c) => !c.resolved).length
                      const selectedTargets = activeReview ? selectedReviewTargets() : []
                      const allSelected = reviewChanges.length > 0 && reviewChanges.every((c) => reviewSelected[reviewItemKey(c.path, "file")])
                      const allExpanded = reviewChanges.length > 0 && reviewChanges.every((c) => !!reviewExpanded[c.path])
                      return (
                        <div className="agent-changes">
                          <div className="agent-changes-head">
                            <b>本次改动 {t.changes.length} 个文件</b>
                            {t.can_rollback && (
                              <button className="btn small" onClick={() => void openTaskReview(t.id)} title="展开全部文件差异，可按文件折叠并批量接受或拒绝">{activeReview ? "收起复核" : "复核改动"}</button>
                            )}
                            {t.can_rollback && (
                              <button className="btn small ghost" onClick={() => void rollbackTask(t.id)}>撤销本次改动</button>
                            )}
                            {!isRunning && t.snapshot_ready && !t.can_rollback && t.worktree && t.worktree_merged && (
                              <span className="small muted">工作树已合并，请在主工作区调整</span>
                            )}
                            {!isRunning && t.snapshot_ready && !t.can_rollback && !t.worktree && (
                              <span className="small muted">仅最近一次任务可撤销</span>
                            )}
                          </div>
                          <div className="agent-changes-list">
                            {t.changes.map((c) => (
                              <span className={`agent-change ${c.status} ${activeReview ? "open" : ""}`} key={c.path}>
                                <button type="button" className="agent-change-open" onClick={() => void openTaskReview(t.id, c.path)} title="查看逐行差异并逐文件复核">
                                  {CHANGE_LABEL[c.status] || c.status} {c.path}
                                </button>
                                {t.can_rollback && (
                                  <button type="button" className="agent-change-restore" onClick={() => void rollbackFile(t.id, c.path)} title={`只还原 ${c.path}`}>还原</button>
                                )}
                              </span>
                            ))}
                          </div>
                          {activeReview && (
                            <div className="agent-diff" aria-label="任务改动复核">
                              <div className="agent-diff-head">
                                <span className="agent-diff-title">改动复核</span>
                                <span className="small muted">已接受 {acceptedItems} / {totalItems}</span>
                                {unresolved > 0 && <span className="badge accent" title="还有未解决的审查意见">{unresolved} 条待处理</span>}
                                {unresolved > 0 && <button type="button" className="btn small" onClick={sendCommentsToComposer} title="把未解决的审查意见整理进任务描述">按评论修改</button>}
                                <button type="button" className="btn ghost small" disabled={reviewBusy} onClick={() => void refreshTaskReview(true, true)} title="刷新改动与冲突状态"><IconRefresh size={12} /></button>
                                <button type="button" className="btn ghost small" onClick={clearTaskReview} title="关闭复核"><IconClose size={12} /></button>
                              </div>
                              <div className="agent-review-toolbar">
                                <label className="review-check review-check-all" title="选择全部文件">
                                  <input type="checkbox" checked={allSelected} disabled={reviewBusy || reviewChanges.length === 0} onChange={toggleReviewAll} /> 全选
                                </label>
                                {selectedTargets.length > 0 && <span className="small muted">已选 {selectedTargets.length} 项</span>}
                                <span className="agent-review-spacer" />
                                <button type="button" className="btn small" disabled={reviewBusy || selectedTargets.length === 0} onClick={() => void acceptSelectedReview()}>接受所选</button>
                                <button type="button" className="btn small ghost" disabled={reviewBusy || selectedTargets.length === 0} onClick={() => void rejectSelectedReview()}>拒绝所选</button>
                                <button type="button" className="btn small ghost" disabled={reviewBusy} onClick={() => void acceptAllReview()}>全部接受</button>
                                <button type="button" className="btn small ghost danger" disabled={reviewBusy} onClick={() => void rejectAllReview()}>全部拒绝</button>
                                <button type="button" className="btn ghost small" disabled={reviewBusy || reviewChanges.length === 0} onClick={() => {
                                  const next: Record<string, boolean> = {}
                                  if (!allExpanded) for (const c of reviewChanges) next[c.path] = true
                                  setReviewExpanded(next)
                                }}>{allExpanded ? "收起全部" : "展开全部"}</button>
                              </div>
                              {reviewConflict && (
                                <div className="agent-diff-conflict" role="alert">
                                  <span><b>差异冲突：</b>{reviewConflict.replace(/^差异冲突：/, "")}</span>
                                  <button type="button" className="btn small" disabled={reviewBusy} onClick={() => void refreshTaskReview(true, true)}>刷新差异</button>
                                </div>
                              )}
                              {reviewErr && <div className="agent-diff-err">{reviewErr}</div>}
                              {reviewLoading && reviewChanges.length === 0 && <div className="small muted" style={{ padding: "8px 9px" }}>加载改动中…</div>}
                              {!reviewLoading && !reviewErr && reviewChanges.length === 0 && <div className="small muted" style={{ padding: "8px 9px" }}>这个任务已经没有未还原的改动。</div>}
                              {reviewChanges.map((c) => {
                                const expanded = !!reviewExpanded[c.path]
                                const fullyAccepted = taskChangeFullyAccepted(c)
                                const fileChecked = !!reviewSelected[reviewItemKey(c.path, "file")]
                                const isMod = c.status === "modified"
                                const hunkAdd = (c.hunks || []).reduce((n, h) => n + h.added, 0)
                                const hunkDel = (c.hunks || []).reduce((n, h) => n + h.removed, 0)
                                const hunkViews = parseUnifiedDiff(c.diff)
                                return (
                                  <div className={`agent-diff-file ${fullyAccepted ? "accepted" : ""}`} id={`review-file-${c.path}`} key={c.path}>
                                    <div className="agent-diff-file-head">
                                      <input type="checkbox" className="review-check" checked={fileChecked} disabled={reviewBusy} onChange={() => toggleReviewFile(c.path)} aria-label={`选择整个文件 ${c.path}`} title="选择整个文件" />
                                      <button type="button" className="agent-diff-file-toggle" aria-expanded={expanded} onClick={() => setReviewExpanded((prev) => ({ ...prev, [c.path]: !expanded }))}>
                                        <span className="agent-diff-caret" aria-hidden="true">{expanded ? "▾" : "▸"}</span>
                                        <span className={`badge ${c.status === "added" ? "ok" : c.status === "deleted" ? "danger" : "warn"}`}>{CHANGE_LABEL[c.status] || c.status}</span>
                                        <span className="agent-diff-file-path" title={c.path}>{c.path}</span>
                                        {isMod && c.total_hunks > 0 && <span className="small muted">已接受 {c.accepted_hunks}/{c.total_hunks}</span>}
                                        {!isMod && fullyAccepted && <span className="badge ok">已接受</span>}
                                        <span className="agent-diff-stat add">+{hunkAdd}</span>
                                        <span className="agent-diff-stat del">−{hunkDel}</span>
                                      </button>
                                      <div className="agent-diff-file-acts">
                                        <button type="button" className="btn small" disabled={reviewBusy || fullyAccepted} onClick={() => void acceptTaskFile(c.path)} title="接受整个文件（保留改动）">{fullyAccepted ? "已接受" : "接受文件"}</button>
                                        <button type="button" className="btn small ghost" disabled={reviewBusy} onClick={() => void rejectTaskFile(c)} title={c.status === "deleted" ? "从任务快照恢复文件" : c.status === "added" ? "删除新增文件" : "还原整个文件"}>{c.status === "deleted" ? "恢复文件" : c.status === "added" ? "拒绝并删除" : "拒绝文件"}</button>
                                      </div>
                                    </div>
                                    {expanded && (
                                      <div className="agent-diff-file-body">
                                        {!isMod && (
                                          <div className="small muted agent-diff-note">
                                            {c.status === "deleted" ? "这个文件被本次任务删除，可按整个文件从任务快照恢复。" : "这是本次任务新增的文件，可按整个文件接受，或拒绝并从工作区删除。"}
                                          </div>
                                        )}
                                        {hunkViews.length === 0 && <div className="small muted" style={{ padding: "8px 9px" }}>暂无可显示的逐行差异。</div>}
                                        {hunkViews.map((h, hi) => {
                                          const info = isMod ? (c.hunks || [])[hi] : undefined
                                          const hAdded = h.lines.filter((l: DiffLineView) => l.kind === "add").length
                                          const hRemoved = h.lines.filter((l: DiffLineView) => l.kind === "del").length
                                          const hAccepted = !!info?.accepted
                                          const hChecked = !!info && !fileChecked && !!reviewSelected[reviewItemKey(c.path, info.key)]
                                          return (
                                            <div className={`agent-diff-hunk ${hAccepted ? "accepted" : ""}`} key={info?.key || hi}>
                                              <div className="agent-diff-hunk-head">
                                                {info && (
                                                  <input type="checkbox" className="review-check" checked={fileChecked || hChecked} disabled={reviewBusy || fileChecked} onChange={() => toggleReviewHunk(c.path, info.key)} aria-label={`选择差异块 ${hi + 1}`} title={fileChecked ? "已选择整个文件" : "选择这一块差异"} />
                                                )}
                                                <code>{h.header}</code>
                                                <span className="small muted agent-diff-hunk-stat">+{info?.added ?? hAdded} −{info?.removed ?? hRemoved}</span>
                                                {hAccepted && <span className="badge ok">已接受</span>}
                                                {info && (
                                                  <span className="agent-diff-hunk-acts">
                                                    <button type="button" className="btn small" disabled={reviewBusy || hAccepted} onClick={() => void acceptHunk(c.path, info.key)} title="接受这一块改动（保留内容）">{hAccepted ? "已接受" : "接受"}</button>
                                                    <button type="button" className="btn ghost small" disabled={reviewBusy} onClick={() => void rejectHunk(c.path, info.key)} title="只还原这一块改动">拒绝</button>
                                                  </span>
                                                )}
                                              </div>
                                              <div className="agent-diff-lines">
                                                {h.lines.map((ln: DiffLineView, li: number) => {
                                                  const lineNo = ln.side === "old" ? ln.oldNo : ln.newNo
                                                  const lineComments = ln.kind !== "meta" && lineNo ? diffComments.filter((cc) => cc.path === c.path && cc.line === lineNo && cc.side === (ln.side || "new")) : []
                                                  const draftOpen = !!commentDraft && commentDraft.path === c.path && commentDraft.line === lineNo && commentDraft.side === (ln.side || "new")
                                                  return (
                                                    <div className="agent-diff-row" key={li}>
                                                      <div className={`agent-diff-line ${ln.kind}`}>
                                                        <span className="agent-diff-ln">{ln.kind === "del" ? (ln.oldNo ?? "") : (ln.newNo ?? ln.oldNo ?? "")}</span>
                                                        <span className="agent-diff-gutter">{ln.kind === "add" ? "+" : ln.kind === "del" ? "−" : ln.kind === "ctx" ? " " : "\u200b"}</span>
                                                        <span className="agent-diff-text">{ln.text || " "}</span>
                                                        {ln.kind !== "meta" && lineNo ? (
                                                          <button type="button" className="agent-diff-note-btn" aria-label="添加行内评论" title="添加行内审查意见" onClick={() => setCommentDraft(draftOpen ? null : { path: c.path, line: lineNo, side: ln.side || "new", body: "" })}>＋</button>
                                                        ) : null}
                                                      </div>
                                                      {lineComments.map((cc) => (
                                                        <div className={`agent-diff-comment ${cc.resolved ? "resolved" : ""}`} key={cc.id}>
                                                          <div className="agent-diff-comment-meta"><span>第 {cc.line} 行审查意见</span><span>{cc.resolved ? "已解决" : "待处理"}</span></div>
                                                          <div className="agent-diff-comment-body">{cc.body}</div>
                                                          <div className="agent-diff-comment-act">
                                                            <button type="button" disabled={commentBusy} onClick={() => void toggleCommentResolved(cc)}>{cc.resolved ? "重新打开" : "标为已解决"}</button>
                                                            <button type="button" disabled={commentBusy} onClick={() => void deleteDiffComment(cc)}>删除</button>
                                                          </div>
                                                        </div>
                                                      ))}
                                                      {draftOpen && commentDraft && (
                                                        <div className="agent-diff-comment-edit">
                                                          <textarea className="input" rows={2} autoFocus placeholder={`写下第 ${commentDraft.line} 行的修改意见…`} value={commentDraft.body} onChange={(e) => setCommentDraft({ ...commentDraft, body: e.target.value })} />
                                                          <div className="agent-diff-comment-act">
                                                            <button type="button" className="btn small primary" disabled={commentBusy || !commentDraft.body.trim()} onClick={() => void addDiffComment()}>添加评论</button>
                                                            <button type="button" className="btn small ghost" onClick={() => setCommentDraft(null)}>取消</button>
                                                          </div>
                                                        </div>
                                                      )}
                                                    </div>
                                                  )
                                                })}
                                              </div>
                                            </div>
                                          )
                                        })}
                                      </div>
                                    )}
                                  </div>
                                )
                              })}
                            </div>
                          )}
                        </div>
                      )
                    })()}
                    {t.rolled_back && <div className="agent-changes rolled"><span className="small muted">本次任务对工作区的改动已撤销，文件已恢复到任务开始前。</span></div>}
                    {versionsTask === t.id && (
                      <div className="agent-versions">
                        <div className="agent-versions-head"><b>版本历史</b><span className="small muted">每次文件改动自动保存，可逐次恢复</span></div>
                        {versionsLoading && <div className="small muted">加载版本中…</div>}
                        {versionsErr && <div className="small" style={{ color: "var(--danger)" }}>{versionsErr}</div>}
                        {!versionsLoading && versions.length === 0 && <div className="small muted">还没有保存任何版本（任务还没有改动文件）。</div>}
                        {versions.map((v) => (
                          <div className="agent-version-row" key={v.seq}>
                            <span className={`badge ${v.baseline ? "" : "accent"}`}>{v.baseline ? "基线" : `版本 ${v.seq}`}</span>
                            <span className="txt small" style={{ minWidth: 0 }}>{v.label}</span>
                            <span className="small muted">{fmtDateTime(v.created_at)}</span>
                            <button className="btn small ghost" disabled={versionsLoading} onClick={() => void restoreVersion(t.id, v.seq, v.label)}>恢复</button>
                          </div>
                        ))}
                      </div>
                    )}
                    {t.status === "done" && t.result && (
                      <div className="agent-result"><Markdown text={t.result} /></div>
                    )}
                    {t.status === "error" && <div className="agent-error">任务失败：{t.error || "未知错误"}</div>}
                    {t.status === "cancelled" && <div className="agent-cancelled">任务已停止。</div>}
                  </div>
                </div>
              )
            })}
          </div>
          <div className="agent-composer">
            {mention && mentionItems.length > 0 && (
              <div className="agent-slash agent-mention" role="listbox" aria-label={mention.kind === "@" ? "引用工作区文件" : "调用工作区技能"}>
                <div className="agent-slash-title">{mention.kind === "@" ? "@ 引用工作区文件作为上下文" : "$ 选择要调用的工作区技能"}</div>
                {mentionItems.map((it) => (
                  <button type="button" role="option" aria-selected={false} key={it.value} className="agent-slash-item" onMouseDown={(e) => { e.preventDefault(); insertMention(it.value) }}>
                    <b>{mention.kind === "@" ? "@" + it.value : "$" + it.value}</b><span>{it.meta}</span>
                  </button>
                ))}
              </div>
            )}
            {input.startsWith("/") && !input.includes(" ") && !input.includes("\n") && (
              <div className="agent-slash" role="listbox" aria-label="快捷指令">
                <div className="agent-slash-title">工作区快捷指令 · 选择后补上任务内容</div>
                {AGENT_COMMANDS.filter((c) => ("/" + c.cmd).includes(input.toLowerCase())).map((c) => (
                  <button type="button" key={c.cmd} className="agent-slash-item" onClick={() => setInput(`/${c.cmd} `)}>
                    <b>/{c.cmd}</b><span>{c.desc}</span>
                  </button>
                ))}
                {AGENT_COMMANDS.filter((c) => ("/" + c.cmd).includes(input.toLowerCase())).length === 0 && (
                  <div className="small muted agent-slash-empty">没有匹配的指令</div>
                )}
              </div>
            )}
            <div className="composer agent-composer-box">
              <textarea
                ref={agentTaRef}
                value={input}
                aria-label="描述工作区任务"
                onChange={(e) => onInputChange(e.target.value)}
                onKeyDown={onKeyDown}
                placeholder={runningTask && !isolated ? "当前任务正在运行，可以等待完成、先停止，或打开「并行」再提交一个独立工作树任务…" : isolated ? "并行模式：同一线程会沿用未合并的独立工作树继续写，完成后可合并到主工作区…" : "描述你想完成的任务，例如：做一个番茄钟网页并验证…（Enter 发送，Shift+Enter 换行）"}
                rows={2}
                disabled={sending || (!!runningTask && !isolated)}
              />
              <div className="composer-bar agent-composer-bar">
                <button type="button" className={`agent-exec-toggle ${mobileExecOpen ? "on" : ""}`} onClick={() => setMobileExecOpen((v) => !v)} aria-expanded={mobileExecOpen} aria-controls="agent-exec-controls" title="展开执行设置：确认方式、模型、角色、推理、目标与并行">
                  <span>{mobileExecOpen ? "收起设置" : "执行设置"}</span>
                  <em>{permissionMode === "plan" ? "只读" : permissionMode === "confirm" ? "确认" : offlineTask ? "断网" : budgetActive ? "预算" : goal ? "目标" : isolated ? "并行" : reasoning !== "auto" ? "推理" : "自动"}</em>
                </button>
                <div id="agent-exec-controls" className={`agent-ctl-row ${mobileExecOpen ? "open" : ""}`}>
                  <select className="agent-ctl" value={permissionMode} onChange={(e) => setPermissionMode(e.target.value as "auto" | "confirm" | "plan")} title="执行前确认方式" aria-label="执行前确认方式">
                    <option value="auto">自动执行</option>
                    <option value="confirm">写文件/命令前确认</option>
                    <option value="plan">先规划（只读）</option>
                  </select>
                  <select className="agent-ctl" value={model} onChange={(e) => setModel(e.target.value)} title="执行模型" aria-label="执行模型">
                    <option value="auto">自动选模型</option>
                    {models.map((m) => <option key={m.id} value={m.id} disabled={m.available === false}>{m.name}{m.available === false ? `（${m.unavailable_reason || "暂不可用"}）` : m.mine ? "（我的）" : ""}</option>)}
                  </select>
                  <select className="agent-ctl" value={role} onChange={(e) => setRole(e.target.value)} title="智能体角色" aria-label="智能体角色">
                    {(roles.length ? roles : [{ id: "general", name: "通用助手", description: "" }]).map((r) => <option key={r.id} value={r.id} title={r.description}>{r.name}</option>)}
                  </select>
                  <select className="agent-ctl" value={reasoning} onChange={(e) => setReasoning(e.target.value as "auto" | "low" | "medium" | "high")} title="推理强度：低更快，高会先调研、考虑边界并做完整验证" aria-label="推理强度">
                    <option value="auto">推理·自动</option>
                    <option value="low">推理·低</option>
                    <option value="medium">推理·中</option>
                    <option value="high">推理·高</option>
                  </select>
                  <button type="button" className={`agent-ctl-toggle ${goal ? "on" : ""}`} aria-pressed={goal} aria-label="目标模式" title="目标模式：围绕一个需要持续完成到验收的目标，先拆待办，逐步执行并验证，最多 40 轮，未完成不中途中止" onClick={() => setGoal((v) => !v)}>
                    {goal ? "目标 ✓" : "目标"}
                  </button>
                  <button type="button" className={`agent-ctl-toggle ${isolated ? "on" : ""}`} aria-pressed={isolated} aria-label="并行工作树执行" title="并行：在独立 Git 工作树中运行，不影响主工作区；同一线程续写会沿用未合并的工作树并保留之前改动，新线程会新建工作树；完成后可合并回主工作区" onClick={() => setIsolated((v) => !v)}>
                    {isolated ? "并行 ✓" : "并行"}
                  </button>
                  <button type="button" className={`agent-ctl-toggle ${offlineTask ? "on" : ""}`} aria-pressed={offlineTask} aria-label="断网严格模式" title="断网严格模式：本次任务的命令与终端在独立网络命名空间中运行，禁止外网与本地端口访问，websearch/webfetch/浏览器 MCP 等联网工具不可用；只收紧不放宽工作区策略" onClick={() => setOfflineTask((v) => !v)}>
                    {offlineTask ? "断网 ✓" : "断网"}
                  </button>
                  <button type="button" className={`agent-ctl-toggle ${budgetOpen || budgetActive ? "on" : ""}`} aria-pressed={budgetOpen} aria-label="任务预算设置" title="任务预算：为本次任务设置 Token、金额（平台计费模型）、轮数与运行时长上限，用完后自动停止并说明原因；0 或留空表示不限" onClick={() => setBudgetOpen((v) => !v)}>
                    {budgetActive ? "预算 ✓" : "预算"}
                  </button>
                </div>
                {budgetOpen && (
                  <div className="agent-budget-row" id="agent-budget-controls" aria-label="任务预算">
                    <label>Token 上限<input className="input" inputMode="numeric" placeholder="不限" value={budgetTokens} onChange={(e) => setBudgetTokens(e.target.value.replace(/[^0-9]/g, ""))} aria-label="Token 预算" /></label>
                    <label>金额上限（元）<input className="input" inputMode="decimal" placeholder="不限" value={budgetCostYuan} onChange={(e) => setBudgetCostYuan(e.target.value.replace(/[^0-9.]/g, ""))} aria-label="金额预算（元）" /></label>
                    <label>轮数上限<input className="input" inputMode="numeric" placeholder="不限" value={budgetRounds} onChange={(e) => setBudgetRounds(e.target.value.replace(/[^0-9]/g, ""))} aria-label="轮数预算" /></label>
                    <label>时长上限（秒）<input className="input" inputMode="numeric" placeholder="不限" value={budgetSeconds} onChange={(e) => setBudgetSeconds(e.target.value.replace(/[^0-9]/g, ""))} aria-label="时长预算（秒）" /></label>
                    <span className="small muted">0 或留空 = 不限。Token 含主任务与子智能体；金额仅对平台计费模型生效，自带 Key 按你自己的账单结算。</span>
                  </div>
                )}
                {runningTask && !isolated ? (
                  <button className="chip send" onClick={() => void cancelTask(runningTask.id)} title="停止任务"><IconStop /></button>
                ) : (
                  <button className="chip send" onClick={() => void send()} disabled={!input.trim() || sending} title={isolated ? "在独立工作树中发送并行任务" : "发送任务"}><IconSend /></button>
                )}
              </div>
              <div className="small muted agent-underbar">Enter 发送 · @ 引用文件 · $ 调用技能 · / 快捷指令 · 目标 = 持续到验收 · 并行 = 独立工作树 · 断网 = 禁用联网工具与网络</div>
            </div>
            {notice && <div className="agent-notice">{notice}</div>}
            {err && <div className="error-bar" role="alert">{err}</div>}
          </div>
        </section>

        {mobilePanelOpen && !(sideTab === "preview" && preview) && <button type="button" className="agent-panel-mask" aria-label="收起底部面板" onClick={() => setMobilePanelOpen(false)} />}
        <aside className={`agent-files ${sideTab === "preview" && preview ? "has-preview" : ""} ${splitTerm && preview && sideTab === "preview" ? "split" : ""} ${mobilePanelOpen ? "mobile-open" : ""}`}>
          <button
            type="button"
            className="agent-sheet-grabber"
            aria-label="下滑或点击收起底部面板"
            title="收起面板"
            onClick={() => setMobilePanelOpen(false)}
            onTouchStart={(e) => { sheetDragYRef.current = e.touches[0]?.clientY ?? null }}
            onTouchEnd={(e) => {
              const start = sheetDragYRef.current
              sheetDragYRef.current = null
              const end = e.changedTouches[0]?.clientY
              if (start != null && end != null && end - start > 34) setMobilePanelOpen(false)
            }}
          ><i aria-hidden="true" /></button>
          <div className={`agent-mobile-projbar ${mobileProjectsOpen ? "open" : ""}`}>
            <select className="input agent-sel agent-proj-jump" value={projectFilter} onChange={(e) => switchProject(e.target.value)} aria-label="切换项目工作区（移动端）" title="切换项目工作区">
              <option value="all">全部任务 · 主工作区</option>
              <option value="__none__">未分组 · 主工作区</option>
              {projects.map((p) => <option key={p.id} value={p.id}>项目目录：{p.name}（{p.threads}）</option>)}
            </select>
            <button type="button" className="btn ghost small" onClick={() => void createProject()} aria-label="新建项目（移动端）" title="新建项目"><IconPlus size={13} /></button>
            {projectFilter !== "all" && projectFilter !== "__none__" && (
              <>
                <button type="button" className="btn ghost small" onClick={() => void renameProject()} aria-label="重命名项目（移动端）" title="重命名项目"><IconPencil size={12} /></button>
                <button type="button" className="btn ghost small" onClick={() => void deleteProject()} aria-label="删除项目（移动端）" title="删除项目"><IconTrash size={12} /></button>
              </>
            )}
            {sessionId && <button type="button" className="btn ghost small" onClick={() => void moveCurrentToProject()} aria-label="移动当前任务到项目" title="把当前任务移动到项目">移到项目</button>}
          </div>
          <div className="agent-side-head agent-side-tabs">
            <div className="side-tab-row">
              <button className={sideTab === "files" ? "on" : ""} onClick={() => void openSideTab("files")}>产物</button>
              <button className={sideTab === "preview" ? "on" : ""} onClick={() => void openSideTab("preview")} title="内置浏览器预览"><IconGlobe size={12} /> 预览{preview && <span className="preview-live-dot" aria-hidden="true" />}</button>
              <button className={sideTab === "git" ? "on" : ""} onClick={() => void openSideTab("git")}>仓库</button>
              <button className={sideTab === "terminal" ? "on" : ""} onClick={() => void openSideTab("terminal")}>终端</button>
              <button className={sideTab === "browser" ? "on" : ""} onClick={() => void openSideTab("browser")} title="内置浏览器截图与站点白名单"><IconGlobe size={12} /> 浏览器</button>
              <button className={sideTab === "subagents" ? "on" : ""} onClick={() => void openSideTab("subagents")} title="并行子智能体目录">子智能体{subagentEntries.length > 0 ? ` ${subagentEntries.length}` : ""}</button>
            </div>
            <div className="row">
              {sideTab === "files" && (
                <button className="btn ghost small" onClick={() => void createWorkspaceFile()} title="新建文件" aria-label="新建文件"><IconPlus size={13} /></button>
              )}
              <button type="button" className="btn ghost small agent-panel-collapse" onClick={() => setMobilePanelOpen(false)} title="收起面板" aria-label="收起底部面板">收起</button>
              <button className="btn ghost small" onClick={() => {
                if (sideTab === "files") void Promise.all([loadFiles(true), loadTrash()])
                else if (sideTab === "preview") {
                  if (previewFile) void openPreview(previewFile, true)
                  else if (preview?.kind === "live") setLiveTick((t) => t + 1)
                  else void loadFiles(true)
                }
                else if (sideTab === "git") void Promise.all([loadRuntime(), loadSites(), loadGitRemotes(), loadGitGraph(true)])
                else void loadRuntime()
              }} title="刷新" aria-label="刷新产物或仓库"><IconRefresh size={13} /></button>
            </div>
          </div>
          {sideTab === "files" && (
            <div className="agent-files-pane">
              {(() => {
                const allFiles = visibleFiles.filter((f) => !f.is_dir && !f.path.split("/").some((p) => p.startsWith(".")))
                const q = fileSearch.trim().toLowerCase()
                const filtered = q ? allFiles.filter((f) => f.path.toLowerCase().includes(q)) : allFiles
                const treeRows = fileView === "tree" ? buildFileTreeEntries(filtered, collapsedDirs) : []
                const flatRows = filtered
                const renderFileRow = (f: WFile) => {
                  const kind = fileKind(f)
                  return (
                    <div className={`agent-file ${preview?.path === f.path ? "on" : ""}`} key={f.path}>
                      <button type="button" className="agent-file-main" onClick={() => void openPreview(f)} onKeyDown={(e) => onFileListKey(e)} title={`${f.path} · ${fmtSize(f.size)}（点击预览）`}>
                        <span className="agent-file-top">
                          <span className="agent-file-name">{f.name}</span>
                          {kind === "html" && <span className="agent-file-kind">HTML</span>}
                          {kind === "image" && <span className="agent-file-kind">图片</span>}
                          {kind === "pdf" && <span className="agent-file-kind">PDF</span>}
                          <span className="agent-file-size">{fmtSize(f.size)}</span>
                        </span>
                        <span className="agent-file-path">{f.path}</span>
                      </button>
                      <button type="button" className="agent-file-preview-btn" onClick={() => void openPreview(f)} title={`在线预览 ${f.path}`} aria-label={`预览 ${f.path}`}>预览</button>
                      <a className="agent-file-dl" href={`/api/workspace/file?path=${encodeURIComponent(f.path)}&download=1`} download={f.name} title="下载"><IconDownload size={14} /></a>
                      <button type="button" className="agent-file-dl agent-file-del" onClick={() => void deleteWorkspaceFile(f)} title="移入最近删除" aria-label={`删除 ${f.path}`}><IconTrash size={13} /></button>
                    </div>
                  )
                }
                return (
                  <>
                    <div className="agent-file-tools">
                      <div className="wf-search-box agent-file-search">
                        <IconSearch size={13} aria-hidden="true" />
                        <input
                          className="input"
                          value={fileSearch}
                          onChange={(e) => { setFileSearch(e.target.value); if (!e.target.value.trim()) { setFileHits([]); setFileHitsMsg("") } }}
                          onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); void searchFileContent() } }}
                          placeholder="搜索文件名，回车搜内容…"
                          aria-label="搜索工作区文件与内容"
                        />
                      </div>
                      <button type="button" className="btn ghost small" disabled={fileHitsBusy} onClick={() => void searchFileContent()} title="按文件内容搜索（使用代码索引）">{fileHitsBusy ? "搜索中…" : "搜内容"}</button>
                      <button type="button" className="btn ghost small" onClick={() => setFileView((v) => (v === "tree" ? "flat" : "tree"))} title={fileView === "tree" ? "切换为平铺列表" : "切换为目录树"}>{fileView === "tree" ? "平铺" : "目录"}</button>
                    </div>
                    {(fileHitsMsg || fileHits.length > 0) && (
                      <div className="agent-file-hits" aria-label="内容搜索结果">
                        <div className="agent-file-hits-head"><b>内容匹配</b><span className="small muted">{fileHitsBusy ? "搜索中…" : `${fileHits.length} 条`}</span><button type="button" className="btn ghost small" onClick={() => { setFileHits([]); setFileHitsMsg("") }}>清除</button></div>
                        {fileHitsMsg && <div className="small muted">{fileHitsMsg}</div>}
                        {fileHits.map((h, i) => (
                          <button type="button" className="agent-file-hit" key={`${h.path}:${h.line || 0}:${i}`} onClick={() => { const target = allFiles.find((f) => f.path === h.path) || { path: h.path, name: h.path.split("/").pop() || h.path, is_dir: false, size: 0, mod_time: 0, preview: true } as WFile; void openPreview(target) }}>
                            <span className="agent-file-hit-path">{h.path}{h.line ? `:${h.line}` : ""}</span>
                            <span className="agent-file-hit-snippet">{h.snippet || "（无摘要）"}</span>
                          </button>
                        ))}
                      </div>
                    )}
                    {files.length === 0 && <div className="empty">工作区还是空的。<br />任务生成的代码、文档和页面会出现在这里。</div>}
                    {files.length > 0 && filtered.length === 0 && <div className="small muted agent-file-none">没有匹配「{fileSearch}」的文件；按回车或点「搜内容」可搜索文件内容。</div>}
                    {fileView === "tree" ? treeRows.map((en) => en.type === "dir" ? (
                      <button
                        type="button"
                        key={"dir:" + en.path}
                        className="agent-tree-dir"
                        style={{ paddingLeft: 6 + en.depth * 14 }}
                        aria-expanded={!collapsedDirs.has(en.path)}
                        onClick={() => toggleDir(en.path)}
                        onKeyDown={(e) => onFileListKey(e, en.path)}
                        title={en.path}
                      >
                        <span className="agent-tree-caret" aria-hidden="true">{collapsedDirs.has(en.path) ? "▸" : "▾"}</span>
                        <IconFolder size={13} aria-hidden="true" />
                        <span className="agent-tree-name">{en.name}</span>
                        <span className="small muted">{filtered.filter((f) => f.path.startsWith(en.path + "/")).length}</span>
                      </button>
                    ) : (
                      <div className="agent-tree-file" key={en.path} style={{ paddingLeft: en.depth * 14 }}>{renderFileRow(en.file!)}</div>
                    )) : flatRows.map((f) => renderFileRow(f))}
                  </>
                )
              })()}
              <div className="agent-trash">
                <button type="button" className="agent-trash-toggle" aria-expanded={trashOpen} onClick={() => { const next = !trashOpen; setTrashOpen(next); if (next) void loadTrash() }}>
                  <span><IconTrash size={12} /> 最近删除{trash.length > 0 ? `（${trash.length}）` : ""}</span>
                  <span className="small muted">{trashOpen ? "收起" : "恢复误删文件"}</span>
                </button>
                {trashOpen && (
                  <div className="agent-trash-body">
                    {trashErr && <div className="agent-trash-err" role="alert">{trashErr}</div>}
                    {trash.length === 0 && <div className="small muted agent-trash-empty">最近删除里没有文件。删除的产物会暂存在这里，可随时恢复。</div>}
                    {trash.map((e) => (
                      <div className="agent-trash-row" key={e.id}>
                        <div className="agent-trash-main">
                          <span className="agent-trash-path" title={e.path}>{e.path}</span>
                          <span className="agent-trash-meta">{fmtDateTime(e.deleted_at)} · {fmtSize(e.size)}</span>
                        </div>
                        <button type="button" className="btn small" disabled={trashBusy === e.id} onClick={() => void restoreTrash(e)}>{trashBusy === e.id ? "恢复中…" : "恢复"}</button>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </div>
          )}
          {sideTab === "preview" && !preview && (
            <div className="agent-preview-empty">
              <div className="agent-preview-empty-mock" aria-hidden="true">
                <div className="agent-browser-dots"><i /><i /><i /></div>
                <div className="mock-address"><IconGlobe size={12} /> 内置浏览器</div>
              </div>
              <div className="agent-preview-empty-icon"><IconGlobe size={22} /></div>
              <b>内置浏览器预览</b>
              <p>打开 HTML、图片、PDF、大文本或二进制文件，直接在这里渲染或查看摘要，不用另开标签页；大文本超过 256KB 会截断并支持原文件下载，二进制文件展示前 256 字节的十六进制摘要。</p>
              {previewableFiles.length > 0 ? (
                <div className="agent-preview-quick">
                  <span className="small muted">从产物打开</span>
                  {previewableFiles.slice(0, 8).map((f) => (
                    <button key={f.path} type="button" onClick={() => void openPreview(f)} title={f.path}>
                      {fileKind(f) === "html" ? <IconGlobe size={12} /> : <IconFolder size={12} />}
                      <span>{f.name}</span>
                    </button>
                  ))}
                </div>
              ) : <span className="small muted agent-preview-empty-tip">还没有可预览的产物，先让智能体生成一个网页。</span>}
            </div>
          )}
          {sideTab === "preview" && preview && (
            <div className={`agent-preview-shell ${splitTerm ? "split" : ""}`}>
              <div className="agent-preview">
                <div className="agent-browser-bar">
                  <span className="agent-browser-dots" aria-hidden="true"><i /><i /><i /></span>
                  <div className="agent-browser-address" title={preview.kind === "live" && livePort !== null ? `http://localhost:${livePort}/` : `badseed://workspace/${preview.path}`}>
                    <IconGlobe size={12} />
                    <span>{preview.kind === "live" && livePort !== null ? `localhost:${livePort}/` : `badseed://workspace/${preview.path}`}</span>
                    <em>{previewKindLabel(preview.kind)}</em>
                  </div>
                  <div className="agent-browser-ops">
                    <button type="button" className="agent-browser-icon" onClick={() => { if (preview.kind === "live") setLiveTick((t) => t + 1); else if (previewFile) void openPreview(previewFile, true) }} title="刷新预览" aria-label="刷新预览"><IconRefresh size={13} /></button>
                    <button type="button" className="agent-browser-icon" onClick={openPreviewInNewWindow} title="在新标签页打开" aria-label="在新标签页打开"><IconExternal size={13} /></button>
                    <button type="button" className={`agent-browser-icon ${previewWide ? "on" : ""}`} aria-pressed={previewWide} onClick={() => setPreviewWide((v) => !v)} title={previewWide ? "还原分栏" : "放大预览"} aria-label={previewWide ? "还原分栏" : "放大预览"}><IconExpand size={13} /></button>
                    <button type="button" className="agent-browser-icon" onClick={closePreview} title="关闭预览" aria-label="关闭预览"><IconClose size={13} /></button>
                  </div>
                </div>
                <div className="agent-preview-head">
                  <span className="t" title={preview.path}>{preview.kind === "live" ? "实时预览 · " : ""}{preview.path}</span>
                  {preview.meta && preview.kind !== "live" && (
                    <span className="small muted agent-preview-filemeta">
                      {fmtSize(preview.meta.size)}
                      {preview.kind === "image" && preview.dims ? ` · ${preview.dims.w}×${preview.dims.h}` : ""}
                      {preview.meta.mime ? ` · ${preview.meta.mime}` : ""}
                    </span>
                  )}
                  {preview.kind === "html" && (
                    <div className="agent-preview-tabs">
                      <button className={preview.mode !== "source" ? "on" : ""} onClick={() => { setPreview({ ...preview, mode: "preview" }); setPicking(false) }}>预览</button>
                      <button className={preview.mode === "source" ? "on" : ""} onClick={() => { setPreview({ ...preview, mode: "source" }); setPicking(false) }}>源码</button>
                    </div>
                  )}
                  {preview.kind === "html" && preview.mode !== "source" && (
                    <button type="button" className={`btn ghost small ${picking ? "on" : ""}`} aria-pressed={picking} aria-label="选取页面元素" title="点击后到页面上点一个元素，自动把元素位置和文字加入任务描述" onClick={togglePicking}>{picking ? "取消选取" : "选元素"}</button>
                  )}
                  {preview.kind === "html" && preview.mode !== "source" && previewFile && (
                    <button type="button" className="btn ghost small" disabled={siteBusy} onClick={() => void publishPreviewSite()} aria-label="发布为网站" title="把当前 HTML 所在目录（需包含 index.html）发布成公开链接">发布网站</button>
                  )}
                  <button type="button" className={`btn ghost small ${splitTerm ? "on" : ""}`} aria-pressed={splitTerm} aria-label="终端与预览分屏" title="终端和预览并排显示，边运行命令边看页面效果" onClick={() => void toggleSplitTerm()}>{splitTerm ? "收起终端" : "分屏终端"}</button>
                  {preview.kind !== "live" && <a className="btn ghost small" href={`/api/workspace/file?path=${encodeURIComponent(preview.path)}&download=1`} download title="下载"><IconDownload size={13} /></a>}
                </div>
                {(preview.kind === "live" || (preview.kind === "html" && preview.mode !== "source" && preview.url !== undefined)) && (
                  <div className="agent-preview-devices" role="group" aria-label="预览设备尺寸">
                    <span className="agent-preview-devices-label">视口</span>
                    {([["auto", "适应"], ["mobile", "手机 390"], ["tablet", "平板 768"], ["desktop", "桌面 1100"]] as const).map(([w, label]) => (
                      <button key={w} type="button" className={previewWidth === w ? "on" : ""} aria-pressed={previewWidth === w} onClick={() => setPreviewWidth(w)}>{label}</button>
                    ))}
                  </div>
                )}
                <div className={`agent-preview-body ${(preview.kind === "live" || (preview.kind === "html" && preview.mode !== "source")) ? "has-html" : ""}`}>
                  {preview.loading && <div className="muted small agent-preview-loading">读取中…</div>}
                  {preview.error && <div className="muted small agent-preview-error">{preview.error}</div>}
                  {preview.meta?.truncated && preview.kind !== "binary" && preview.kind !== "image" && preview.kind !== "pdf" && (
                    <div className="agent-preview-truncated" role="status">
                      <span>文件共 {fmtSize(preview.meta.size)}，{preview.kind === "html" && preview.mode !== "source" ? "页面只渲染了开头部分" : `在线预览仅显示前 ${fmtSize(preview.meta.preview_bytes)}（约 ${preview.meta.line_count || 0} 行）`}，完整内容请下载查看。</span>
                      <a className="btn ghost small" href={`/api/workspace/file?path=${encodeURIComponent(preview.path)}&download=1`} download>下载完整文件</a>
                    </div>
                  )}
                  {preview.kind === "image" && (
                    // eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- onLoad 只读取图片尺寸，不是用户交互
                    <img
                      ref={previewImgRef}
                      data-path={preview.path}
                      src={`/api/workspace/file?path=${encodeURIComponent(preview.path)}`}
                      alt={preview.path}
                      decoding="async"
                      onLoad={(e) => {
                        const img = e.currentTarget
                        const w = img.naturalWidth, h = img.naturalHeight
                        if (!w || !h) return
                        setPreview((prev) => prev && prev.path === img.dataset.path ? { ...prev, dims: { w, h } } : prev)
                      }}
                    />
                  )}
                  {preview.kind === "pdf" && <iframe src={`/api/workspace/file?path=${encodeURIComponent(preview.path)}`} title={preview.path} />}
                  {preview.kind === "binary" && preview.meta && (
                    <div className="agent-preview-binary">
                      <div className="agent-preview-binary-meta">
                        二进制文件 · {fmtSize(preview.meta.size)} · {preview.meta.mime || "未知类型"} · {preview.meta.truncated ? `仅显示前 ${preview.meta.preview_bytes} 字节` : `共 ${preview.meta.preview_bytes} 字节`}，完整内容请下载
                      </div>
                      <pre className="agent-preview-hex">{preview.meta.hex_dump && preview.meta.hex_dump.length ? preview.meta.hex_dump.join("\n") : "（空文件）"}</pre>
                    </div>
                  )}
                  {preview.kind === "html" && preview.url !== undefined && preview.mode !== "source" && (
                    <div className={`html-stage w-${previewWidth}`}>
                      {/* eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- onLoad 只向沙箱 iframe 发送框选开关，不是用户交互 */}
                      <iframe ref={previewFrameRef} className="html-frame" sandbox="allow-scripts allow-modals allow-forms allow-popups" src={preview.url} title={preview.path} onLoad={() => { if (picking) previewFrameRef.current?.contentWindow?.postMessage({ __bsPickOn: true }, "*") }} />
                    </div>
                  )}
                  {preview.kind === "live" && livePort !== null && (
                    <div className={`html-stage w-${previewWidth}`}>
                      <iframe key={`live-${livePort}-${liveTick}`} className="html-frame live-frame" sandbox="allow-scripts allow-same-origin allow-modals allow-forms allow-popups" src={`/api/workspace/preview/${livePort}/?t=${liveTick}`} title={`实时预览 ${preview.path}`} />
                    </div>
                  )}
                  {(preview.kind === "text" || (preview.kind === "html" && preview.mode === "source")) && preview.text !== undefined && <pre>{preview.text}</pre>}
                </div>
              </div>
              {splitTerm && (
                <div className="agent-term-dock" aria-label="分屏终端">
                  <div className="agent-side-head"><b>终端</b><button className="btn ghost small" onClick={() => void loadRuntime()} title="刷新终端"><IconRefresh size={13} /></button></div>
                  <div className="repo-form term-dock-form">
                    <input className="input" value={termCmd} onChange={(e) => setTermCmd(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter") void startTerminal() }} placeholder="后台运行命令，例如 npm run dev" />
                    <button className="btn small primary" disabled={rtBusy || !termCmd.trim()} onClick={() => void startTerminal()}>启动</button>
                    <button className="btn small" disabled={rtBusy} onClick={() => void startInteractiveShell()} title="打开一个支持 vim/top 的交互式 PTY 终端">打开终端</button>
                  </div>
                  {rtMsg && <div className="repo-msg small">{rtMsg}</div>}
                  <div className="term-dock-list">
                    {(!rt?.terminals || rt.terminals.length === 0) && <div className="empty small">还没有后台任务或终端。<br />打开交互终端，或启动命令边看预览边调试。</div>}
                    {(rt?.terminals || []).map((t) => terminalCard(t))}
                  </div>
                </div>
              )}
            </div>
          )}
          {sideTab === "git" && (
            <div className="agent-pane repo-pane">
              {!rt && <div className="small muted">读取仓库状态…</div>}
              {rt && !rt.git.git_ok && <div className="empty">当前环境没有安装 git。</div>}
              {rt && rt.git.git_ok && !rt.git.is_repo && (
                <div className="agent-pane-empty">
                  <b>工作区还不是 Git 仓库</b>
                  <p className="small muted">初始化后可以跟踪改动、提交快照、创建分支与工作树。</p>
                  <button className="btn small" disabled={rtBusy} onClick={() => void gitPost("/api/workspace/git/init", {}, "已初始化仓库")}>初始化 Git 仓库</button>
                </div>
              )}
              {rt && rt.git.is_repo && (
                <>
                  <div className="repo-head">
                    <span className="badge accent">{rt.git.branch || "main"}</span>
                    <span className={`repo-state ${rt.git.clean ? "clean" : "dirty"}`}>{rt.git.clean ? "工作区干净" : `${rt.git.files.length} 项改动`}</span>
                    <span className="badge" title="沙箱隔离：命令只看到工作区和系统只读目录">沙箱 {rt.sandbox ? "已启用" : "降级"}</span>
                    {rt.sandbox_policy?.network && <span className={`badge${rt.sandbox_policy.network !== "allow" ? " accent" : ""}`} title={rt.sandbox_policy.network === "offline" ? "工作区网络策略：断网严格模式（本地端口预览不可用）" : rt.sandbox_policy.network === "proxy" ? "工作区网络策略：白名单代理（本地端口预览不可用）；可在「助手 → 沙箱与资源限制」调整" : "工作区网络策略：允许联网（可在助手 → 沙箱与资源限制中改为断网或白名单）"}>网络 {rt.sandbox_policy.network === "offline" ? "断网" : rt.sandbox_policy.network === "proxy" ? "白名单" : "允许"}</span>}
                    {rt.sandbox_policy?.network === "proxy" && rt.resources && (!rt.resources.proxy.available || !rt.resources.proxy.socat) && <span className="badge" style={{ color: "var(--danger)" }} title={rt.resources.proxy.reason || "白名单代理暂不可用，proxy 模式下命令会被拒绝"}>代理不可用</span>}
                    {rt.browser && <span className={`badge${rt.browser.available ? " accent" : ""}`} title={rt.browser.error || "内置 Playwright MCP：智能体可真实打开网页、点击并截图验收"}>浏览器 {rt.browser.available ? "可用" : "未安装"}</span>}
                  </div>
                  <div className="repo-graph">
                    <div className="repo-graph-head">
                      <span className="repo-section-title">提交图</span>
                      <span className="small muted">当前 {gitGraphCurrent || rt.git.branch || "main"}</span>
                      <button className="btn ghost small" disabled={gitGraphBusy} onClick={() => void loadGitGraph(true)} title="刷新提交图与分支">{gitGraphBusy ? "读取中…" : "刷新"}</button>
                    </div>
                    {gitGraphBranches.length > 0 && (
                      <div className="repo-branch-chips" role="group" aria-label="切换分支">
                        {gitGraphBranches.map((b) => (
                          <button key={b} type="button" className={`repo-branch-chip${b === (gitGraphCurrent || rt.git.branch) ? " on" : ""}`} disabled={rtBusy || b === (gitGraphCurrent || rt.git.branch)} onClick={() => void switchRepoBranch(b)} title={b === (gitGraphCurrent || rt.git.branch) ? "当前分支" : `切换到分支 ${b}`}>{b}</button>
                        ))}
                      </div>
                    )}
                    {gitGraphErr && <div className="small repo-err">{gitGraphErr}</div>}
                    {!gitGraphBusy && !gitGraphErr && gitGraph.length === 0 && <div className="small muted repo-graph-empty">还没有提交记录。提交一次改动后，这里会出现提交图和分支引用。</div>}
                    {gitGraph.length > 0 && (
                      <div className="repo-graph-list">
                        {gitGraph.map((c) => (
                          <div className={`repo-graph-row${c.parents.length > 1 ? " merge" : ""}`} key={c.hash}>
                            <span className="repo-graph-node" aria-hidden="true"><i /></span>
                            <div className="repo-graph-main">
                              <div className="repo-graph-subject">
                                {c.refs.map((r) => <span key={r} className={`repo-ref-tag${r.includes("HEAD") ? " head" : ""}`}>{r.replace("HEAD -> ", "")}</span>)}
                                <span>{c.subject}</span>
                              </div>
                              <div className="small muted repo-graph-meta">{c.author} · {c.date} · <code>{c.short}</code>{c.parents.length > 1 ? " · 合并提交" : ""}</div>
                            </div>
                          </div>
                        ))}
                      </div>
                    )}
                    {gitGraphMore && <button className="btn ghost small" disabled={gitGraphBusy} onClick={() => void loadGitGraph(false)}>{gitGraphBusy ? "加载中…" : "加载更多提交"}</button>}
                  </div>
                  <div className="repo-worktrees">
                    <div className="repo-graph-head"><span className="repo-section-title">工作树</span><span className="small muted">{(rt.worktrees || []).filter((w) => !w.main).length} 个独立工作树</span></div>
                    {(rt.worktrees || []).filter((w) => !w.main).length === 0 ? (
                      <div className="small muted repo-graph-empty">还没有独立工作树。在下方输入名称并点「工作树」即可创建；并行任务也会自动创建独立工作树。</div>
                    ) : (
                      (rt.worktrees || []).filter((w) => !w.main).map((w) => {
                        const name = w.path.replace(/^\.badseed\/worktrees\//, "")
                        const statusLabel = w.status === "dirty" ? `${w.changed || 1} 项改动` : w.status === "missing" ? "目录缺失" : "干净"
                        return (
                          <div className="repo-worktree-row" key={w.path}>
                            <div className="repo-wt-main">
                              <span className="repo-wt-name" title={w.path}>{name}</span>
                              <span className="small muted repo-wt-branch" title={w.branch}>{w.branch}</span>
                              <span className={`badge${w.status === "dirty" ? " accent" : ""}`}>{statusLabel}</span>
                              {(w.ahead || 0) > 0 && <span className="badge" title="相对主分支的新提交">领先 {w.ahead}</span>}
                              {(w.behind || 0) > 0 && <span className="badge" title="落后主分支的提交">落后 {w.behind}</span>}
                            </div>
                            <div className="repo-wt-actions">
                              <button className="btn small" disabled={rtBusy} onClick={() => void worktreeAction(name, "merge")} title="提交并合并回主工作区当前分支">合并</button>
                              <button className="btn ghost small" disabled={rtBusy} onClick={() => void openWorktreeInTerminal(name)} title="在主工作区的终端里打开这个工作树">在主工作区打开</button>
                              <button className="btn ghost small" disabled={rtBusy} onClick={() => void worktreeAction(name, "remove")} title="移除工作树目录">移除</button>
                              <button className="btn ghost small repo-danger" disabled={rtBusy} onClick={() => void worktreeAction(name, "discard")} title="丢弃工作树并删除分支">丢弃</button>
                            </div>
                          </div>
                        )
                      })
                    )}
                  </div>
                  {rt.git.files.length > 0 && (
                    <div className="repo-files">
                      {rt.git.files.map((f) => (
                        <button key={f.path} className={`repo-file ${diffPath === f.path ? "on" : ""}`} onClick={() => void loadDiff(f.path)} title="查看差异">
                          <span className="repo-file-tag">{f.label}</span><span className="repo-file-path">{f.path}</span>
                        </button>
                      ))}
                    </div>
                  )}
                  {diffPath && (
                    <div className="repo-diff">
                      <div className="repo-diff-head"><span>差异 · {diffPath}</span><button className="btn ghost small" onClick={() => { setDiffPath(""); setDiffText("") }}><IconClose size={12} /></button></div>
                      <pre>{diffText}</pre>
                    </div>
                  )}
                  <div className="repo-form">
                    <input className="input" value={commitMsg} onChange={(e) => setCommitMsg(e.target.value)} placeholder="提交说明，例如：完成首页改版" />
                    <button className="btn small primary" disabled={rtBusy || !commitMsg.trim()} onClick={() => { const m = commitMsg.trim(); setCommitMsg(""); void gitPost("/api/workspace/git/commit", { message: m }, "已提交") }}>提交全部改动</button>
                  </div>
                  <div className="repo-form">
                    <input className="input" value={branchName} onChange={(e) => setBranchName(e.target.value)} placeholder="分支或工作树名称，例如 feature-a" />
                    <div className="repo-btn-row">
                      <button className="btn small" disabled={rtBusy || !branchName.trim()} onClick={() => { const n = branchName.trim(); void gitPost("/api/workspace/git/branch", { action: "create", name: n }, `已创建分支 ${n}`) }}>新建分支</button>
                      <button className="btn small" disabled={rtBusy || !branchName.trim()} onClick={() => { const n = branchName.trim(); void gitPost("/api/workspace/git/branch", { action: "switch", name: n, create: true }, `已切换到 ${n}`) }}>切换/新建并切换</button>
                      <button className="btn small" disabled={rtBusy || !branchName.trim()} onClick={() => { const n = branchName.trim(); void gitPost("/api/workspace/git/worktree", { action: "add", name: n }, "已创建工作树") }}>工作树</button>
                    </div>
                  </div>
                  <button className="btn small ghost" onClick={() => void loadGitLog()}>{logText ? "收起提交记录" : "查看提交记录"}</button>
                  {logText && <pre className="repo-log">{logText}</pre>}
                  <div className="repo-collab">
                    <div className="repo-collab-title">远程与协作</div>
                    {gitRemotes.length === 0 ? (
                      <div className="small muted">还没有配置远程仓库。可在终端执行 <code>git remote add origin &lt;仓库地址&gt;</code> 后刷新；仍可生成并复制 PR/MR 草稿。</div>
                    ) : (
                      <div className="repo-btn-row">
                        <select
                          className="input repo-collab-select"
                          value={gitRemoteName}
                          onChange={(e) => { setGitRemoteName(e.target.value); setGitCompare(null); setGitDraft(null); setGitPRUrl(""); setGitCollabMsg("") }}
                          aria-label="远程仓库"
                        >
                          {gitRemotes.map((r) => (
                            <option key={r.name} value={r.name}>{r.name} · {gitProviderLabel(r.provider)}{r.host ? ` · ${r.host}` : ""}</option>
                          ))}
                        </select>
                        <button className="btn small" disabled={rtBusy} onClick={() => void runGitRemoteAction("fetch")} title="获取远程引用并清理已删除的远程分支，不修改工作区文件">获取更新</button>
                        <button className="btn small" disabled={rtBusy} onClick={() => void runGitRemoteAction("pull")} title="只做快进拉取，分叉时不会自动合并">拉取（快进）</button>
                        <button className="btn small" disabled={rtBusy} onClick={() => void runGitRemoteAction("push")} title="推送前会二次确认，不会强制推送">推送…</button>
                      </div>
                    )}
                    {gitCollabMsg && (
                      <div className="small repo-collab-msg">
                        {gitCollabMsg}
                        {gitPRUrl && <a href={gitPRUrl} target="_blank" rel="noopener noreferrer"> 打开 PR/MR</a>}
                      </div>
                    )}
                    <div className="repo-btn-row">
                      <input
                        className="input repo-collab-branch"
                        value={gitBase}
                        onChange={(e) => { setGitBase(e.target.value); setGitCompare(null); setGitDraft(null); setGitPRUrl("") }}
                        placeholder="基线分支（留空自动检测，如 main）"
                        aria-label="对比基线分支"
                      />
                      <input
                        className="input repo-collab-branch"
                        value={gitHead}
                        onChange={(e) => { setGitHead(e.target.value); setGitCompare(null); setGitDraft(null); setGitPRUrl("") }}
                        placeholder="对比分支（留空=当前分支）"
                        aria-label="对比分支"
                      />
                    </div>
                    <div className="repo-btn-row">
                      <button className="btn small" disabled={gitCompareBusy || rtBusy} onClick={() => void loadGitCompare()}>{gitCompareBusy ? "对比中…" : "对比分支"}</button>
                      <button className="btn small" disabled={gitDraftBusy || rtBusy} onClick={() => void generateGitDraft()}>{gitDraftBusy ? "生成中…" : "生成 PR/MR 草稿"}</button>
                      {gitPRUrl && <button className="btn ghost small" onClick={() => void copyGitPRLink()}>复制 PR 链接</button>}
                    </div>
                    {gitCompare && (
                      <div className="repo-compare">
                        <div className="small"><b>{gitCompare.base_ref}</b> ← <b>{gitCompare.head_ref}</b> · 领先 {gitCompare.ahead}、落后 {gitCompare.behind} · {gitCompare.files.length} 个文件（+{gitCompare.additions} / -{gitCompare.deletions}）</div>
                        {gitCompare.commits.length > 0 && (
                          <ul className="repo-compare-list">
                            {gitCompare.commits.slice(0, 8).map((c) => (
                              <li key={c.hash}><code>{c.hash}</code> {c.subject}</li>
                            ))}
                            {gitCompare.commits.length > 8 && <li className="muted">…等共 {gitCompare.commits.length} 个提交</li>}
                          </ul>
                        )}
                        {gitCompare.files.length > 0 && (
                          <div className="repo-compare-files">
                            {gitCompare.files.slice(0, 16).map((f) => (
                              <div key={f.path} className="repo-compare-file">
                                <span className="repo-file-path">{f.path}</span>
                                <span className="small muted">{f.binary ? "二进制" : `+${f.additions} / -${f.deletions}`}</span>
                              </div>
                            ))}
                            {gitCompare.files.length > 16 && <div className="small muted">…还有 {gitCompare.files.length - 16} 个文件</div>}
                          </div>
                        )}
                        {gitCompare.diff && (
                          <details className="repo-compare-diff">
                            <summary>查看分支差异</summary>
                            <pre>{gitCompare.diff}</pre>
                          </details>
                        )}
                      </div>
                    )}
                    {gitDraft && (
                      <div className="repo-draft">
                        <div className="small repo-draft-head">
                          <span className={`badge${gitDraft.provider.available ? " accent" : ""}`}>{gitProviderLabel(gitDraft.provider.provider)}</span>
                          <span className="muted">
                            {gitDraft.provider.available
                              ? `凭据已就绪（${gitDraft.provider.method === "cli" ? `${gitDraft.provider.cli || "CLI"} CLI` : `环境变量 ${gitDraft.provider.token_env || "令牌"}`}）`
                              : "未检测到凭据，可先复制草稿"}
                          </span>
                        </div>
                        <input
                          className="input"
                          value={gitDraftTitle}
                          onChange={(e) => setGitDraftTitle(e.target.value)}
                          placeholder="PR/MR 标题"
                          aria-label="PR/MR 标题"
                        />
                        <textarea
                          className="input repo-draft-body"
                          rows={7}
                          value={gitDraftBody}
                          onChange={(e) => setGitDraftBody(e.target.value)}
                          placeholder="PR/MR 正文"
                          aria-label="PR/MR 正文"
                        />
                        {!gitDraft.provider.available && gitDraft.provider.guidance && (
                          <div className="small repo-guide">{gitDraft.provider.guidance}</div>
                        )}
                        <div className="repo-btn-row">
                          <button className="btn small" disabled={!gitDraftTitle.trim() && !gitDraftBody.trim()} onClick={() => void copyGitDraft()}>复制草稿</button>
                          <button
                            className="btn small primary"
                            disabled={gitPRBusy || !gitDraft.provider.available || !gitDraftTitle.trim() || !!gitPRUrl}
                            onClick={() => void createGitPR()}
                            title={!gitDraft.provider.available ? "需要先配置 provider 凭据" : "创建草稿 PR/MR 前会再次确认"}
                          >
                            {gitPRUrl ? "已创建草稿 PR/MR" : gitPRBusy ? "创建中…" : "创建草稿 PR/MR"}
                          </button>
                        </div>
                        {!gitDraft.provider.available && (
                          <div className="small muted">配置凭据并重启服务后，刷新本页并重新生成草稿即可一键创建；创建前请先用「推送」把分支推到远程。</div>
                        )}
                      </div>
                    )}
                  </div>
                  <div className="repo-lsp">
                    <span className="small muted">语言服务器：</span>
                    {(rt.lsp?.tools || []).map((t) => t.installed ? (
                      <span key={t.key} className="lsp-chip on" title={t.path}>{t.name.split(" ")[0]}</span>
                    ) : (
                      <button key={t.key} type="button" className="lsp-chip off" disabled={!!lspBusy} onClick={() => void installLSP(t.key)} title={`未安装 ${t.name}，点击一键安装`}>
                        {t.name.split(" ")[0]} · {lspBusy === t.key ? "安装中…" : "安装"}
                      </button>
                    ))}
                  </div>
                </>
              )}
              <div className="repo-sites">
                <div className="small muted repo-wt-title">已发布网站（{sites.length}）</div>
                {sites.length === 0 && <div className="small muted">在左侧打开 HTML 预览后点「发布网站」，即可生成公开链接；目录更新会即时生效。</div>}
                {sites.map((s) => (
                  <div className="repo-site-row" key={s.id}>
                    <div className="repo-site-main">
                      <b title={s.title}>{s.title}</b>
                      <a href={`/sites/${s.slug}/`} target="_blank" rel="noopener noreferrer" title="打开公开页面">{window.location.origin}/sites/{s.slug}/</a>
                      <span className="small muted">目录：{s.path === "." ? "根目录" : s.path + "/"}</span>
                    </div>
                    <div className="repo-site-actions">
                      <a className="btn ghost small" href={`/sites/${s.slug}/`} target="_blank" rel="noopener noreferrer">打开</a>
                      <button type="button" className="btn ghost small" onClick={() => void copySiteLink(s)} title="复制公开链接">复制链接</button>
                      <button type="button" className="btn ghost small" onClick={() => void renameSite(s)} title="修改网站名称">改名</button>
                      <button type="button" className="btn ghost small" onClick={() => void unpublishSite(s)} title="取消发布，公开链接立即失效">取消发布</button>
                    </div>
                  </div>
                ))}
              </div>
              {rtMsg && <div className="repo-msg small">{rtMsg}</div>}
            </div>
          )}
          {sideTab === "terminal" && (
            <div className="agent-pane term-pane">
              {preview && (
                <div className="term-split-hint">
                  <span className="small muted">已打开预览：{preview.path}</span>
                  <button className="btn ghost small" onClick={() => { setSideTab("files"); if (!splitTerm) void toggleSplitTerm() }}>与预览并排</button>
                </div>
              )}
              <div className="repo-form">
                <input className="input" value={termCmd} onChange={(e) => setTermCmd(e.target.value)} onKeyDown={(e) => { if (e.key === "Enter") void startTerminal() }} placeholder="后台运行命令，例如 npm run dev" />
                <button className="btn small primary" disabled={rtBusy || !termCmd.trim()} onClick={() => void startTerminal()}>启动</button>
                <button type="button" className="btn small" aria-label="打开交互终端" disabled={rtBusy} onClick={() => void startInteractiveShell()} title="打开一个支持 vim/top、方向键、Ctrl-C、断线重连的交互式 bash 终端">打开终端</button>
              </div>
              <p className="small muted term-tip">「打开终端」是真实 PTY，可在里面跑 shell、vim、top；后台命令适合 dev server、watch 与长构建，检测到本地端口会显示「实时预览」。</p>
              {rtMsg && <div className="repo-msg small">{rtMsg}</div>}
              {(!rt?.terminals || rt.terminals.length === 0) && <div className="empty">还没有后台任务或终端。<br />点「打开终端」开始，或启动一个长命令。</div>}
              {(rt?.terminals || []).map((t) => terminalCard(t))}
            </div>
          )}
          {sideTab === "browser" && (
            <div className="agent-pane browser-pane">
              <BrowserPanel />
            </div>
          )}
          {sideTab === "subagents" && (
            <div className="agent-pane subagent-pane">
              <div className="repo-graph-head"><span className="repo-section-title">子智能体目录</span><span className="small muted">{subagentEntries.length} 个子任务</span><button className="btn ghost small" onClick={() => void loadTasks(sessionId)}>刷新</button></div>
              {subagentEntries.length === 0 ? (
                <div className="empty">还没有并行子智能体。<br />主智能体在复杂任务中会通过 task 工具拆出并行子任务；这里会列出角色、状态、轮次、token 用量与结果。</div>
              ) : subagentEntries.map(({ task, sub }) => (
                <button type="button" className={`subagent-dir-row ${sub.status}`} key={sub.id} onClick={() => setSubDir({ task, sub })}>
                  <span className="agent-subtask-dot" aria-hidden="true" />
                  <span className="subagent-dir-main">
                    <b>{sub.description || "子任务"}</b>
                    <span className="small muted">{sub.mode === "write" ? "可写角色" : "只读角色"}{sub.model_name ? ` · ${sub.model_name}` : ""} · 轮次 {sub.rounds || 0}{sub.max_rounds ? `/${sub.max_rounds}` : ""} · tokens {(sub.prompt_tokens || 0) + (sub.completion_tokens || 0)}</span>
                    <span className="small muted">所属任务：{task.prompt.slice(0, 42)}{task.prompt.length > 42 ? "…" : ""}</span>
                  </span>
                  <span className={`agent-status ${sub.status}`}>{STATUS_LABEL[sub.status] || sub.status}</span>
                </button>
              ))}
            </div>
          )}
        </aside>
      </div>
      {subDir && (
        <div className="subagent-modal-mask" role="button" tabIndex={-1} aria-label="关闭子智能体详情" onClick={(e) => { if (e.target === e.currentTarget) setSubDir(null) }} onKeyDown={(e) => { if (e.key === "Escape" || e.key === "Enter") setSubDir(null) }}>
          <div className="subagent-modal" role="dialog" aria-modal="true" aria-label="子智能体详情">
            <div className="subagent-modal-head">
              <div className="subagent-modal-title">
                <span className="agent-subtask-dot" aria-hidden="true" />
                <b>{subDir.sub.description || "子任务"}</b>
                <span className={`agent-status ${subDir.sub.status}`}>{STATUS_LABEL[subDir.sub.status] || subDir.sub.status}</span>
              </div>
              <button type="button" className="btn ghost small" onClick={() => setSubDir(null)} aria-label="关闭子智能体详情"><IconClose size={14} /></button>
            </div>
            <div className="subagent-meta-grid">
              <div><span className="muted">角色</span><b>{subDir.sub.mode === "write" ? "可写子智能体" : "只读子智能体"}</b></div>
              <div><span className="muted">模型</span><b>{subDir.sub.model_name || subDir.sub.model || "自动"}</b></div>
              <div><span className="muted">轮次</span><b>{subDir.sub.rounds || 0}{subDir.sub.max_rounds ? ` / ${subDir.sub.max_rounds}` : ""}</b></div>
              <div><span className="muted">Tokens</span><b>输入 {subDir.sub.prompt_tokens || 0} · 输出 {subDir.sub.completion_tokens || 0}</b></div>
              <div><span className="muted">创建</span><b>{subDir.sub.created_at ? new Date(subDir.sub.created_at * 1000).toLocaleString("zh-CN") : "—"}</b></div>
              <div><span className="muted">结束</span><b>{subDir.sub.finished_at ? new Date(subDir.sub.finished_at * 1000).toLocaleString("zh-CN") : "进行中"}</b></div>
            </div>
            {subDir.sub.error && <pre className="agent-subtask-out error">{subDir.sub.error}</pre>}
            <div className="subagent-section-title">结果</div>
            <pre className="agent-subtask-out">{subDir.sub.result || (subDir.sub.status === "queued" || subDir.sub.status === "running" ? "子智能体仍在执行中，完成后会在这里显示结果。" : "没有返回文本结果。")}</pre>
            <div className="subagent-section-title">事件（来自所属任务持久化记录）</div>
            {(() => {
              const evs = (subDir.task.events || []).filter((ev) => ev.name === "task" || (subDir.sub.description && (ev.summary || "").includes(subDir.sub.description)) || (ev.input || "").includes(subDir.sub.id))
              return evs.length === 0 ? <div className="small muted">没有匹配到独立的子智能体事件；子智能体的调用记录在所属任务的 task 工具事件中，结果以上方为准。</div> : evs.slice(-12).map((ev) => (
                <div className={`subagent-ev ${ev.status}`} key={ev.id}>
                  <div className="small"><b>{TOOL_LABEL[ev.name] || ev.name}</b> · {ev.summary} <span className="muted">{ev.status}</span></div>
                  {ev.output && <pre className="agent-subtask-out">{ev.output}</pre>}
                </div>
              ))
            })()}
            <div className="subagent-modal-foot">
              <button type="button" className="btn small" onClick={() => { setSubDir(null); void cancelSubtask(subDir.task.id, subDir.sub.id) }} disabled={!(subDir.sub.status === "queued" || subDir.sub.status === "running") || cancelingSubtask === subDir.sub.id}>{cancelingSubtask === subDir.sub.id ? "取消中…" : "取消子智能体"}</button>
              <button type="button" className="btn small" onClick={() => setSubDir(null)}>关闭</button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}