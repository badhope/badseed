import { useCallback, useEffect, useRef, useState, type FormEvent } from "react"
import { AlertTriangle, ArrowLeft, Check, Download, ExternalLink, FileText, Folder, Lock, Pencil, Plus, QrCode, RefreshCw, Server, Smartphone, Terminal, Trash2, Upload, Wifi, WifiOff } from "lucide-react"
import QRCode from "qrcode"
import { api, ApiError } from "../api"
import { uiConfirm } from "../components/DialogHost"
import PtyTerminal from "../components/PtyTerminal"

type Connection = {
  id: string
  name: string
  protocol: string
  host: string
  port: number
  username: string
  auth_type: "password" | "key"
  has_secret: boolean
  has_passphrase: boolean
  host_key_fingerprint: string
  host_key_type: string
  runtime?: "host" | "docker" | "wsl"
  runtime_target?: string
  local_endpoint?: string
  default_root: string
  last_test_at?: number
  last_ok: boolean
  last_error?: string
  project_count?: number
  created_at: number
  updated_at: number
}

type Project = {
  id: string
  name: string
  dir?: string
  remote_connection_id?: string
  remote_root?: string
  remote_sync_at?: number
  threads?: number
}

type RemoteEntry = {
  name: string
  path: string
  is_dir: boolean
  size?: number
  mod_time?: number
  symlink?: boolean
}

type SyncConflict = { path: string; reason: string }
type SyncResult = {
  direction: "pull" | "push"
  dry_run: boolean
  changed: number
  skipped: number
  conflicts: SyncConflict[]
  bytes: number
  files?: string[]
  manifest_at?: number
}

type ExecResult = {
  stdout: string
  stderr: string
  exit_code: number
  timed_out?: boolean
  truncated?: boolean
  duration_ms: number
}

type ConnForm = {
  name: string
  protocol: "ssh" | "local"
  host: string
  port: string
  username: string
  auth_type: "password" | "key"
  secret: string
  passphrase: string
  host_key_fingerprint: string
  host_key_type: string
  runtime: "host" | "docker" | "wsl"
  runtime_target: string
  local_endpoint: string
  default_root: string
}

const EMPTY_FORM: ConnForm = {
  name: "", protocol: "ssh", host: "", port: "22", username: "", auth_type: "password", secret: "", passphrase: "",
  host_key_fingerprint: "", host_key_type: "", runtime: "host", runtime_target: "", local_endpoint: "", default_root: "",
}

function connSummary(c: Connection) {
  if (c.protocol === "local") {
    const env = c.runtime === "wsl" ? `本机 WSL ${c.runtime_target || ""}` : `本机 Docker ${c.runtime_target || ""}`
    return `${env}${c.runtime === "docker" && c.local_endpoint ? ` · ${c.local_endpoint}` : ""}`
  }
  const env = c.runtime === "docker" ? `Docker 容器 ${c.runtime_target}` : c.runtime === "wsl" ? `WSL ${c.runtime_target}` : "直接 SSH 主机"
  return `${c.username}@${c.host}:${c.port} · ${env} · ${c.auth_type === "key" ? "SSH 私钥" : "密码"} · ${c.has_secret ? "凭据已加密保存" : "缺少凭据"}`
}

function fmtTime(ts?: number) {
  if (!ts) return ""
  try {
    return new Date(ts * 1000).toLocaleString("zh-CN", { hour12: false, month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" })
  } catch { return "" }
}

function fmtBytes(n?: number) {
  if (!n) return "0 B"
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(2)} MB`
}

function errText(e: unknown) {
  return e instanceof Error ? e.message : String(e)
}

function SyncSummary({ result }: { result: SyncResult }) {
  const files = result.files || []
  return (
    <div className="remote-sync-result" role="status">
      <div className="remote-sync-head">
        <strong>{result.direction === "pull" ? "拉取结果" : "推送结果"}</strong>
        <span className={`badge ${result.dry_run ? "" : "ok"}`}>{result.dry_run ? "演练，未写入" : "已写入"}</span>
      </div>
      <div className="remote-stats">
        <span>{result.dry_run ? "计划" : "写入"} <b>{result.changed}</b> 个</span>
        <span>跳过 <b>{result.skipped}</b> 个</span>
        <span>冲突 <b>{result.conflicts.length}</b> 个</span>
        <span>{fmtBytes(result.bytes)}</span>
      </div>
      {result.conflicts.length > 0 && (
        <div className="remote-conflicts">
          <div className="remote-conflicts-title"><AlertTriangle size={14} /> 以下文件默认未覆盖</div>
          {result.conflicts.map((c) => (
            <div className="remote-conflict-row" key={c.path}>
              <code>{c.path}</code>
              <span className="muted">{c.reason}</span>
            </div>
          ))}
        </div>
      )}
      {files.length > 0 && (
        <details className="remote-files-details">
          <summary>{result.dry_run ? "将写入" : "已写入"}的文件（{files.length}）</summary>
          <ul>
            {files.slice(0, 60).map((f) => <li key={f}><code>{f}</code></li>)}
            {files.length > 60 && <li className="muted">…另有 {files.length - 60} 个文件</li>}
          </ul>
        </details>
      )}
    </div>
  )
}

export function RemoteWorkspace() {
  const [connections, setConnections] = useState<Connection[]>([])
  const [localEnabled, setLocalEnabled] = useState(false)
  const [projects, setProjects] = useState<Project[]>([])
  const [loading, setLoading] = useState(true)
  const [pageError, setPageError] = useState("")
  const [notice, setNotice] = useState("")
  const [selectedProjectId, setSelectedProjectId] = useState(() => {
    try { return localStorage.getItem("bs_remote_project") || "" } catch { return "" }
  })

  const [health, setHealth] = useState<{ ok: boolean; ms: number; at: number } | null>(null)
  const [pairing, setPairing] = useState<{ token: string; code: string; workspace: string; status: string; device_name?: string; expires_at: number } | null>(null)
  const [pairingQr, setPairingQr] = useState("")
  const [pairingBusy, setPairingBusy] = useState(false)
  const [pairingErr, setPairingErr] = useState("")

  const [formOpen, setFormOpen] = useState(false)
  const [editingId, setEditingId] = useState("")
  const [form, setForm] = useState<ConnForm>(EMPTY_FORM)
  const [formError, setFormError] = useState("")
  const [probeHint, setProbeHint] = useState("")
  const [formBusy, setFormBusy] = useState<"" | "probe" | "save">("")
  const [connBusy, setConnBusy] = useState("")
  const [connTestMsg, setConnTestMsg] = useState<Record<string, string>>({})

  const [bindOpen, setBindOpen] = useState(false)
  const [bindConnId, setBindConnId] = useState("")
  const [bindRoot, setBindRoot] = useState("")
  const [bindBusy, setBindBusy] = useState(false)

  const [workspaceError, setWorkspaceError] = useState("")
  const [filePath, setFilePath] = useState("")
  const [entries, setEntries] = useState<RemoteEntry[]>([])
  const [filesLoading, setFilesLoading] = useState(false)
  const [fileTruncated, setFileTruncated] = useState(false)
  const [editPath, setEditPath] = useState("")
  const [fileContent, setFileContent] = useState("")
  const [fileDirty, setFileDirty] = useState(false)
  const [fileBusy, setFileBusy] = useState<"" | "open" | "save">("")

  const [forceSync, setForceSync] = useState(false)
  const [syncBusy, setSyncBusy] = useState<"" | "pull" | "push-preview" | "push">("")
  const [syncResult, setSyncResult] = useState<SyncResult | null>(null)

  const [command, setCommand] = useState("")
  const [execBusy, setExecBusy] = useState(false)
  const [execResult, setExecResult] = useState<ExecResult | null>(null)
  const [previewPort, setPreviewPort] = useState("8000")
  const [previewUrl, setPreviewUrl] = useState("")
  const [remoteTermId, setRemoteTermId] = useState("")
  const [remoteTermRunning, setRemoteTermRunning] = useState(false)
  const [remoteTermBusy, setRemoteTermBusy] = useState(false)
  const [remoteTermErr, setRemoteTermErr] = useState("")
  const termStopRef = useRef<{ projectId: string; id: string } | null>(null)

  const measureHealth = useCallback(async () => {
    const t0 = performance.now()
    try {
      const r = await fetch("/api/health", { cache: "no-store" })
      setHealth({ ok: r.ok, ms: Math.round(performance.now() - t0), at: Math.floor(Date.now() / 1000) })
    } catch {
      setHealth({ ok: false, ms: Math.round(performance.now() - t0), at: Math.floor(Date.now() / 1000) })
    }
  }, [])

  useEffect(() => {
    void measureHealth()
    const t = window.setInterval(() => { void measureHealth() }, 15000)
    return () => window.clearInterval(t)
  }, [measureHealth])

  const loadAll = useCallback(async () => {
    setLoading(true)
    setPageError("")
    try {
      const [c, p] = await Promise.all([
        api<{ connections: Connection[]; local_enabled?: boolean }>("/api/remote/connections"),
        api<{ projects: Project[] }>("/api/projects"),
      ])
      const conns = c.connections || []
      const projs = p.projects || []
      setConnections(conns)
      setLocalEnabled(!!c.local_enabled)
      setProjects(projs)
      setSelectedProjectId((prev) => {
        const next = projs.some((x) => x.id === prev) ? prev : (projs.find((x) => x.remote_connection_id)?.id || projs[0]?.id || "")
        try {
          if (next) localStorage.setItem("bs_remote_project", next)
          else localStorage.removeItem("bs_remote_project")
        } catch { /* 忽略 */ }
        return next
      })
    } catch (e) {
      setPageError(errText(e))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => { void loadAll() }, [loadAll])

  const selectedProject = projects.find((p) => p.id === selectedProjectId) || null
  const selectedConn = selectedProject?.remote_connection_id ? connections.find((c) => c.id === selectedProject.remote_connection_id) || null : null
  const isBound = !!(selectedProject?.remote_connection_id && selectedProject.remote_root)

  const selectProject = (id: string) => {
    setSelectedProjectId(id)
    setBindOpen(false)
    setNotice("")
    setWorkspaceError("")
    try {
      if (id) localStorage.setItem("bs_remote_project", id)
      else localStorage.removeItem("bs_remote_project")
    } catch { /* 忽略 */ }
  }

  const refreshFiles = useCallback(async (path: string, projectId: string) => {
    if (!projectId) return
    setFilesLoading(true)
    setWorkspaceError("")
    try {
      const d = await api<{ path: string; entries: RemoteEntry[]; truncated: boolean }>(`/api/projects/${projectId}/remote/files?path=${encodeURIComponent(path)}`)
      setFilePath(d.path || "")
      setEntries(d.entries || [])
      setFileTruncated(!!d.truncated)
    } catch (e) {
      setWorkspaceError(errText(e))
      setEntries([])
    } finally {
      setFilesLoading(false)
    }
  }, [])

  const boundProjectId = isBound ? selectedProject?.id || "" : ""
  const boundRoot = selectedProject?.remote_root || ""

  // 切换项目或离开页面时，关闭该页面上次打开的远程终端会话，避免后台悬挂。
  useEffect(() => {
    return () => {
      const cur = termStopRef.current
      if (!cur) return
      termStopRef.current = null
      void api(`/api/projects/${cur.projectId}/remote/terminals/stop`, { method: "POST", body: JSON.stringify({ id: cur.id }) }).catch(() => { /* 忽略清理失败 */ })
    }
  }, [selectedProjectId])

  // 切换项目/绑定后清空该项目的远程工作面板，再加载远程根目录。
  useEffect(() => {
    setFilePath("")
    setEntries([])
    setEditPath("")
    setFileContent("")
    setFileDirty(false)
    setSyncResult(null)
    setExecResult(null)
    setPreviewUrl("")
    setWorkspaceError("")
    setRemoteTermId("")
    setRemoteTermRunning(false)
    setRemoteTermErr("")
    if (boundProjectId) void refreshFiles("", boundProjectId)
  }, [boundProjectId, boundRoot, refreshFiles])

  const refreshConnections = async () => {
    try {
      const c = await api<{ connections: Connection[]; local_enabled?: boolean }>("/api/remote/connections")
      setConnections(c.connections || [])
      setLocalEnabled(!!c.local_enabled)
    } catch { /* 保留旧列表 */ }
  }
  const refreshProjects = async (preferId?: string) => {
    const p = await api<{ projects: Project[] }>("/api/projects")
    const projs = p.projects || []
    setProjects(projs)
    if (preferId && projs.some((x) => x.id === preferId)) selectProject(preferId)
    else if (!projs.some((x) => x.id === selectedProjectId)) selectProject(projs[0]?.id || "")
  }

  const openNewConn = () => {
    setEditingId("")
    setForm(EMPTY_FORM)
    setFormError("")
    setProbeHint("")
    setFormOpen(true)
  }

  const openEditConn = (c: Connection) => {
    setEditingId(c.id)
    const isLocal = c.protocol === "local"
    setForm({
      name: c.name, protocol: isLocal ? "local" : "ssh", host: c.host, port: String(c.port || 22), username: c.username, auth_type: c.auth_type,
      secret: "", passphrase: "", host_key_fingerprint: c.host_key_fingerprint, host_key_type: c.host_key_type,
      runtime: isLocal ? (c.runtime === "wsl" ? "wsl" : "docker") : (c.runtime || "host"),
      runtime_target: c.runtime_target || "", local_endpoint: c.local_endpoint || "", default_root: c.default_root || "",
    })
    setFormError("")
    setProbeHint(isLocal ? "" : "已载入已保存的主机指纹；如更换了主机地址/端口/用户，请重新探测指纹。凭据留空表示沿用已保存值。")
    setFormOpen(true)
  }

  const probeHost = async () => {
    setFormError("")
    setProbeHint("")
    if (!form.host.trim()) { setFormError("请先填写主机地址"); return }
    const port = Number(form.port || "22")
    if (!Number.isInteger(port) || port < 1 || port > 65535) { setFormError("端口必须在 1-65535 之间"); return }
    setFormBusy("probe")
    try {
      const d = await api<{ host_key_fingerprint: string; host_key_type: string }>("/api/remote/connections/probe", {
        method: "POST", body: JSON.stringify({ host: form.host.trim(), port }),
      })
      setForm((f) => ({ ...f, host_key_fingerprint: d.host_key_fingerprint, host_key_type: d.host_key_type || "" }))
      setProbeHint(`已探测到主机指纹：${d.host_key_fingerprint}（${d.host_key_type || "未知类型"}）。请与服务器管理员核对后再保存。`)
    } catch (e) {
      setFormError(errText(e))
    } finally {
      setFormBusy("")
    }
  }

  const saveConn = async (e: FormEvent) => {
    e.preventDefault()
    setFormError("")
    const isLocal = form.protocol === "local"
    let body: Record<string, unknown>
    if (isLocal) {
      if (!localEnabled) { setFormError("当前账号未开启本机 Docker / WSL 传输权限，请由管理员账号或服务端开启 BS_ALLOW_LOCAL_RUNTIME=1 后使用"); return }
      if (form.runtime === "host") { setFormError("本机连接只支持 Docker 容器或 WSL 运行环境"); return }
      if (!form.runtime_target.trim()) {
        setFormError(form.runtime === "docker" ? "请填写 Docker 容器名" : "请填写 WSL 发行版名称")
        return
      }
      body = {
        name: form.name.trim(), protocol: "local", runtime: form.runtime, runtime_target: form.runtime_target.trim(),
        local_endpoint: form.runtime === "docker" ? form.local_endpoint.trim() : "", default_root: form.default_root.trim(),
      }
    } else {
      if (!form.host.trim()) { setFormError("请填写主机地址"); return }
      if (!form.username.trim()) { setFormError("请填写 SSH 用户名"); return }
      if (!editingId && !form.secret.trim()) { setFormError(form.auth_type === "key" ? "请填写 SSH 私钥" : "请填写 SSH 密码"); return }
      const port = Number(form.port || "22")
      if (!Number.isInteger(port) || port < 1 || port > 65535) { setFormError("端口必须在 1-65535 之间"); return }
      if (form.runtime !== "host" && !form.runtime_target.trim()) {
        setFormError(form.runtime === "docker" ? "请填写 Docker 容器名" : "请填写 WSL 发行版名称")
        return
      }
      body = {
        name: form.name.trim() || form.host.trim(), protocol: "ssh", host: form.host.trim(), port, username: form.username.trim(),
        auth_type: form.auth_type, secret: form.secret, passphrase: form.passphrase,
        host_key_fingerprint: form.host_key_fingerprint.trim(), host_key_type: form.host_key_type,
        runtime: form.runtime, runtime_target: form.runtime === "host" ? "" : form.runtime_target.trim(),
        default_root: form.default_root.trim(),
      }
    }
    setFormBusy("save")
    try {
      const d = editingId
        ? await api<{ connection: Connection }>(`/api/remote/connections/${editingId}`, { method: "PUT", body: JSON.stringify(body) })
        : await api<{ connection: Connection }>("/api/remote/connections", { method: "POST", body: JSON.stringify(body) })
      await refreshConnections()
      setFormOpen(false)
      setNotice(`已${editingId ? "更新" : "保存"}${d.connection.protocol === "local" ? "本机" : "远程"}连接「${d.connection.name}」，并验证连接成功`)
      setEditingId("")
      setForm(EMPTY_FORM)
    } catch (e) {
      if (e instanceof ApiError && e.status === 409 && e.payload?.code === "host_key_required" && e.payload?.host_key_fingerprint) {
        setForm((f) => ({ ...f, host_key_fingerprint: e.payload.host_key_fingerprint, host_key_type: e.payload.host_key_type || "" }))
        setProbeHint(`已自动探测到主机指纹：${e.payload.host_key_fingerprint}。请核对无误后再次点击保存。`)
        setFormError("需要先确认主机指纹，已填入探测结果；请核对后重新保存")
      } else {
        setFormError(errText(e))
      }
    } finally {
      setFormBusy("")
    }
  }

  const testConn = async (c: Connection) => {
    setConnBusy(c.id)
    setNotice("")
    try {
      const d = await api<{ latency_ms: number; connection: Connection }>(`/api/remote/connections/${c.id}/test`, { method: "POST" })
      setConnections((list) => list.map((x) => x.id === c.id ? d.connection : x))
      setConnTestMsg((m) => ({ ...m, [c.id]: `连接成功，${d.latency_ms}ms` }))
    } catch (e) {
      setConnTestMsg((m) => ({ ...m, [c.id]: errText(e) }))
      await refreshConnections()
    } finally {
      setConnBusy("")
    }
  }

  const deleteConn = async (c: Connection) => {
    const ok = await uiConfirm({
      title: `删除远程连接「${c.name}」？`,
      description: "删除后服务器上保存的加密凭据也会一并清除；仍被项目绑定时需要先解除绑定。",
      confirmText: "删除连接", danger: true,
    })
    if (!ok) return
    setPageError("")
    try {
      await api(`/api/remote/connections/${c.id}`, { method: "DELETE" })
      await loadAll()
      setNotice(`已删除远程连接「${c.name}」`)
    } catch (e) {
      setPageError(errText(e))
    }
  }

  const startBind = () => {
    if (!selectedProject) return
    const cid = selectedProject.remote_connection_id || connections[0]?.id || ""
    const conn = connections.find((c) => c.id === cid)
    setBindConnId(cid)
    setBindRoot(selectedProject.remote_root || conn?.default_root || "")
    setBindOpen(true)
  }

  const saveBinding = async () => {
    if (!selectedProject) return
    if (!bindConnId) { setWorkspaceError("请先选择一台远程连接"); return }
    if (!bindRoot.trim()) { setWorkspaceError("请填写远程根目录（绝对路径）"); return }
    setBindBusy(true)
    setWorkspaceError("")
    try {
      await api(`/api/projects/${selectedProject.id}/remote`, {
        method: "PUT", body: JSON.stringify({ connection_id: bindConnId, remote_root: bindRoot.trim() }),
      })
      await refreshProjects(selectedProject.id)
      setBindOpen(false)
      setNotice(`项目「${selectedProject.name}」已绑定远程目录 ${bindRoot.trim()}`)
    } catch (e) {
      setWorkspaceError(errText(e))
    } finally {
      setBindBusy(false)
    }
  }

  const unbindProject = async () => {
    if (!selectedProject) return
    const ok = await uiConfirm({
      title: `解除「${selectedProject.name}」的远程绑定？`,
      description: "本地项目工作区与已同步的文件会保留；之后无法再通过该项目访问远程目录。",
      confirmText: "解除绑定", danger: true,
    })
    if (!ok) return
    setBindBusy(true)
    setWorkspaceError("")
    try {
      await api(`/api/projects/${selectedProject.id}/remote`, { method: "PUT", body: JSON.stringify({ connection_id: "", remote_root: "" }) })
      await refreshProjects(selectedProject.id)
      setNotice("已解除远程绑定")
    } catch (e) {
      setWorkspaceError(errText(e))
    } finally {
      setBindBusy(false)
    }
  }

  const openEntry = async (entry: RemoteEntry) => {
    if (!selectedProject) return
    if (entry.is_dir) {
      await refreshFiles(entry.path, selectedProject.id)
      return
    }
    if (fileDirty) {
      const ok = await uiConfirm({ title: "放弃未保存的远程文件修改？", description: `当前文件 ${editPath} 有未保存改动，打开新文件会丢弃这些改动。`, confirmText: "放弃并打开", danger: true })
      if (!ok) return
    }
    setFileBusy("open")
    setWorkspaceError("")
    try {
      const d = await api<{ path: string; content: string }>(`/api/projects/${selectedProject.id}/remote/file?path=${encodeURIComponent(entry.path)}`)
      setEditPath(d.path)
      setFileContent(d.content)
      setFileDirty(false)
    } catch (e) {
      setWorkspaceError(errText(e))
    } finally {
      setFileBusy("")
    }
  }

  const goUp = async () => {
    if (!selectedProject || !filePath) return
    const parent = filePath.split("/").slice(0, -1).join("/")
    setEditPath("")
    setFileContent("")
    setFileDirty(false)
    await refreshFiles(parent, selectedProject.id)
  }

  const closeEditor = async () => {
    if (fileDirty) {
      const ok = await uiConfirm({ title: "放弃未保存的修改？", description: `文件 ${editPath} 的改动尚未保存到远程。`, confirmText: "放弃修改", danger: true })
      if (!ok) return
    }
    setEditPath("")
    setFileContent("")
    setFileDirty(false)
  }

  const saveFile = async () => {
    if (!selectedProject || !editPath) return
    setFileBusy("save")
    setWorkspaceError("")
    try {
      await api(`/api/projects/${selectedProject.id}/remote/file`, {
        method: "PUT", body: JSON.stringify({ path: editPath, content: fileContent }),
      })
      setFileDirty(false)
      setNotice(`已保存远程文件 ${editPath}`)
    } catch (e) {
      setWorkspaceError(errText(e))
    } finally {
      setFileBusy("")
    }
  }

  const pullRemote = async () => {
    if (!selectedProject) return
    const ok = await uiConfirm({
      title: "把远程目录拉取到本地项目工作区？",
      description: forceSync
        ? "已勾选强制覆盖：双方都修改的文件会被远程版本覆盖，本地未同步修改将丢失。"
        : "只写入远程新增或变更且本地未冲突的文件；本地有未同步修改的冲突文件会跳过并列出，不会删除本地多余文件。",
      confirmText: "开始拉取",
    })
    if (!ok) return
    setSyncBusy("pull")
    setWorkspaceError("")
    try {
      const d = await api<{ result: SyncResult }>(`/api/projects/${selectedProject.id}/remote/pull`, {
        method: "POST", body: JSON.stringify({ dry_run: false, force: forceSync }),
      })
      setSyncResult(d.result)
      await refreshProjects(selectedProject.id)
      setNotice(`已拉取 ${d.result.changed} 个远程文件到本地工作区`)
    } catch (e) {
      setWorkspaceError(errText(e))
    } finally {
      setSyncBusy("")
    }
  }

  const previewPush = async () => {
    if (!selectedProject) return
    setSyncBusy("push-preview")
    setWorkspaceError("")
    try {
      const d = await api<{ result: SyncResult }>(`/api/projects/${selectedProject.id}/remote/push`, {
        method: "POST", body: JSON.stringify({ dry_run: true, force: forceSync }),
      })
      setSyncResult(d.result)
    } catch (e) {
      setWorkspaceError(errText(e))
    } finally {
      setSyncBusy("")
    }
  }

  const confirmPush = async () => {
    if (!selectedProject || !syncResult) return
    const ok = await uiConfirm({
      title: `推送 ${syncResult.changed} 个文件到远程？`,
      description: forceSync
        ? "已勾选强制覆盖：将覆盖远程文件，包括清单中记录的冲突文件。"
        : "只上传本地有改动且远程未冲突的文件；冲突文件会跳过并列出。推送不会删除远程多余文件。",
      confirmText: "确认推送", danger: forceSync,
    })
    if (!ok) return
    setSyncBusy("push")
    setWorkspaceError("")
    try {
      const d = await api<{ result: SyncResult }>(`/api/projects/${selectedProject.id}/remote/push`, {
        method: "POST", body: JSON.stringify({ dry_run: false, confirm: true, force: forceSync }),
      })
      setSyncResult(d.result)
      await refreshProjects(selectedProject.id)
      setNotice(`已推送 ${d.result.changed} 个文件到远程`)
    } catch (e) {
      setWorkspaceError(errText(e))
    } finally {
      setSyncBusy("")
    }
  }

  const runExec = async () => {
    if (!selectedProject) return
    if (!command.trim()) { setWorkspaceError("请输入要执行的远程命令"); return }
    setExecBusy(true)
    setWorkspaceError("")
    try {
      const d = await api<{ result: ExecResult }>(`/api/projects/${selectedProject.id}/remote/exec`, {
        method: "POST", body: JSON.stringify({ command: command.trim(), timeout_seconds: 30 }),
      })
      setExecResult(d.result)
    } catch (e) {
      setWorkspaceError(errText(e))
    } finally {
      setExecBusy(false)
    }
  }

  const startRemoteTerminal = async () => {
    if (!selectedProject) return
    setRemoteTermBusy(true)
    setRemoteTermErr("")
    try {
      const d = await api<{ terminal: { id: string } }>(`/api/projects/${selectedProject.id}/remote/terminals`, {
        method: "POST", body: JSON.stringify({ cols: 100, rows: 28 }),
      })
      setRemoteTermId(d.terminal.id)
      setRemoteTermRunning(true)
      termStopRef.current = { projectId: selectedProject.id, id: d.terminal.id }
    } catch (e) {
      setRemoteTermErr(errText(e))
    } finally {
      setRemoteTermBusy(false)
    }
  }

  const stopRemoteTerminal = async (closePanel: boolean, silent = false) => {
    const cur = termStopRef.current
    termStopRef.current = null
    setRemoteTermRunning(false)
    if (closePanel) setRemoteTermId("")
    if (!cur) return
    try {
      await api(`/api/projects/${cur.projectId}/remote/terminals/stop`, { method: "POST", body: JSON.stringify({ id: cur.id }) })
    } catch (e) {
      if (!silent) setRemoteTermErr(errText(e))
    }
  }

  const generatePreview = () => {
    if (!selectedProject) return
    const port = Number(previewPort)
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      setWorkspaceError("端口必须在 1-65535 之间")
      return
    }
    setWorkspaceError("")
    setPreviewUrl(`/api/projects/${selectedProject.id}/remote/preview/${port}/`)
  }

  const pairPollToken = pairing?.token || ""
  const pairPollStatus = pairing?.status || ""
  useEffect(() => {
    if (!pairPollToken || pairPollStatus === "approved" || pairPollStatus === "rejected") return
    const token = pairPollToken
    const t = window.setInterval(async () => {
      try {
        const d = await api<{ pairing: { token: string; code: string; workspace: string; status: string; device_name?: string; expires_at: number } }>(`/api/remote/pairing/${encodeURIComponent(token)}`)
        setPairing((prev) => (prev && prev.token === token ? { ...prev, ...d.pairing } : prev))
      } catch (e: unknown) {
        setPairing((prev) => (prev && prev.token === token ? { ...prev, status: "expired" } : prev))
        setPairingErr(errText(e))
      }
    }, 2000)
    return () => window.clearInterval(t)
  }, [pairPollToken, pairPollStatus])

  const currentWorkspaceLabel = selectedProject
    ? `${selectedProject.name}${selectedProject.remote_root ? " · " + selectedProject.remote_root : ""}`
    : "主工作区"

  const startPairing = async () => {
    setPairingBusy(true); setPairingErr(""); setPairingQr("")
    try {
      const d = await api<{ pairing: { token: string; code: string; workspace: string; status: string; expires_at: number } }>("/api/remote/pairing", { method: "POST", body: JSON.stringify({ workspace: currentWorkspaceLabel }) })
      setPairing(d.pairing)
      const url = `${window.location.origin}/remote?pair=${encodeURIComponent(d.pairing.token)}`
      const qr = await QRCode.toDataURL(url, { margin: 1, width: 320, errorCorrectionLevel: "M", color: { dark: "#111827", light: "#ffffff" } })
      setPairingQr(qr)
    } catch (e: unknown) { setPairingErr(errText(e)) }
    finally { setPairingBusy(false) }
  }

  const decidePairing = async (action: "approve" | "reject") => {
    if (!pairing) return
    setPairingBusy(true); setPairingErr("")
    try {
      const d = await api<{ pairing: { token: string; code: string; workspace: string; status: string; device_name?: string; expires_at: number } }>(`/api/remote/pairing/${encodeURIComponent(pairing.token)}/${action}`, { method: "POST", body: "{}" })
      if (action === "reject") { setPairing(null); setPairingQr(""); setNotice("已拒绝本次移动远控连接") }
      else { setPairing((prev) => (prev ? { ...prev, ...d.pairing } : prev)); setNotice("已允许移动设备连接") }
    } catch (e: unknown) { setPairingErr(errText(e)) }
    finally { setPairingBusy(false) }
  }

  return (
    <div className="page remote-wrap">
      <div className="page-col remote-col">
        <div className="remote-intro">
          <div>
            <h2>远程工作区</h2>
            <p className="lead">通过 SSH 把远程服务器目录接入项目：加密托管凭据、固定主机指纹、SFTP 文件同步、远程命令与端口预览；拉取到本地后，现有索引、检索和智能体会话直接复用。</p>
          </div>
          <div className="remote-intro-badge"><Lock size={14} /> SSH 指纹校验 · 凭据加密</div>
        </div>

        <div className="card remote-control-card">
          <div className="card-head">
            <h3>移动远控</h3>
            <div className="remote-pair-health" aria-label="连接健康">
              <span className={`pill ${health ? (health.ok ? "ok" : "bad") : ""}`}>{health ? (health.ok ? <><Wifi size={11} /> 在线 · {health.ms} ms</> : <><WifiOff size={11} /> 离线</>) : "检测中…"}</span>
              <span className="pill" title={currentWorkspaceLabel}>当前目录：{currentWorkspaceLabel}</span>
            </div>
          </div>
          <p className="small muted">手机扫码后选择这台电脑并发起绑定请求，电脑端点击「允许连接」才会建立远控；配对令牌 10 分钟有效，仅保存在内存中。</p>
          {pairingErr && <div className="error-bar" role="alert">{pairingErr}</div>}
          {!pairing && (
            <div className="remote-pair-qr-actions">
              <button type="button" className="btn primary" disabled={pairingBusy} onClick={() => void startPairing()}><QrCode size={14} /> {pairingBusy ? "正在生成…" : "生成扫码配对"}</button>
              <button type="button" className="btn ghost" onClick={() => void measureHealth()}><RefreshCw size={13} /> 重新测速</button>
            </div>
          )}
          {pairing && (
            <div className="remote-pair-qr">
              {pairingQr ? <img src={pairingQr} alt="移动远控配对二维码" /> : <div className="remote-pair-icon"><QrCode size={22} /></div>}
              <div className="remote-pair-qr-info">
                {pairing.status === "waiting" && <><b>等待手机扫码</b><span className="muted">用手机扫码，或在已登录同一账号的手机打开配对链接。</span></>}
                {pairing.status === "requested" && <><b><Smartphone size={13} /> 手机请求连接</b><span className="muted">设备：{pairing.device_name || "移动设备"} · 工作区：{pairing.workspace}</span></>}
                {pairing.status === "approved" && <><b><Check size={13} /> 已允许连接</b><span className="muted">设备 {pairing.device_name || "移动设备"} 已可在手机上进入任务首页并继续会话。</span></>}
                {pairing.status === "expired" && <><b>二维码已过期</b><span className="muted">请重新生成扫码配对。</span></>}
                <span className="remote-pair-qr-code" aria-label="配对码">{pairing.code}</span>
                <span className="small muted">有效期至 {new Date(pairing.expires_at * 1000).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" })}</span>
                {pairing.status === "requested" && (
                  <div className="remote-pair-request">
                    手机正在请求绑定到「{pairing.workspace}」。
                    <div className="row">
                      <button type="button" className="btn small primary" disabled={pairingBusy} onClick={() => void decidePairing("approve")}>允许连接</button>
                      <button type="button" className="btn small ghost" disabled={pairingBusy} onClick={() => void decidePairing("reject")}>拒绝</button>
                    </div>
                  </div>
                )}
                <div className="remote-pair-qr-actions">
                  {pairing.status !== "approved" && (
                    <button type="button" className="btn small" disabled={pairingBusy} onClick={() => void startPairing()}><RefreshCw size={12} /> 重新生成</button>
                  )}
                  <button type="button" className="btn small ghost" disabled={pairingBusy} onClick={() => void decidePairing("reject")}>{pairing.status === "approved" ? "断开并作废" : "取消"}</button>
                </div>
              </div>
            </div>
          )}
        </div>

        {pageError && <div className="error-bar remote-gap" role="alert">{pageError}</div>}
        {notice && <div className="remote-notice remote-gap" role="status"><Check size={14} /> {notice}</div>}
        {loading && <div className="empty">正在加载远程连接与项目…</div>}

        {!loading && (
          <>
            <div className="card">
              <div className="card-head">
                <h3>远程连接</h3>
                <button type="button" className="btn small" onClick={openNewConn}><Plus size={14} /> 新建连接</button>
              </div>
              {formOpen && (
                <form className="remote-form" onSubmit={(e) => void saveConn(e)}>
                  <div className="spread remote-form-head">
                    <strong>{editingId ? (form.protocol === "local" ? "编辑本机运行环境" : "编辑 SSH 连接") : (form.protocol === "local" ? "新建本机运行环境" : "新建 SSH 连接")}</strong>
                    <button type="button" className="btn small ghost" onClick={() => { setFormOpen(false); setFormError(""); setProbeHint("") }}>收起</button>
                  </div>
                  {formError && <div className="error-bar" role="alert">{formError}</div>}
                  <div className="remote-form-grid">
                    <div className="field">
                      <label htmlFor="rc-protocol">连接方式</label>
                      <select id="rc-protocol" className="input" value={form.protocol} onChange={(e) => {
                        const protocol = e.target.value as "ssh" | "local"
                        setFormError("")
                        setProbeHint("")
                        if (protocol === "local") {
                          setForm((f) => ({ ...f, protocol, runtime: f.runtime === "host" ? "docker" : f.runtime, host_key_fingerprint: "", host_key_type: "" }))
                        } else {
                          setForm((f) => ({ ...f, protocol, runtime: "host", runtime_target: "" }))
                        }
                      }}>
                        <option value="ssh">SSH 远程主机</option>
                        <option value="local" disabled={!localEnabled}>本机 Docker / WSL{localEnabled ? "" : "（需管理员权限）"}</option>
                      </select>
                    </div>
                    <div className="field">
                      <label htmlFor="rc-name">名称</label>
                      <input id="rc-name" className="input" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder={form.protocol === "local" ? "例如 本机 Docker 项目" : "例如 我的云服务器"} maxLength={40} />
                    </div>
                    {form.protocol === "local" && (
                      <>
                        <div className="field">
                          <label htmlFor="rc-runtime">本机运行环境</label>
                          <select id="rc-runtime" className="input" value={form.runtime === "wsl" ? "wsl" : "docker"} onChange={(e) => setForm({ ...form, runtime: e.target.value as "docker" | "wsl", runtime_target: "", local_endpoint: e.target.value === "docker" ? form.local_endpoint : "" })}>
                            <option value="docker">Docker 容器（本机 Docker Engine）</option>
                            <option value="wsl">WSL 发行版（本机 wsl.exe）</option>
                          </select>
                        </div>
                        <div className="field">
                          <label htmlFor="rc-runtime-target">{form.runtime === "wsl" ? "WSL 发行版名称" : "Docker 容器名或 ID"}</label>
                          <input id="rc-runtime-target" className="input" value={form.runtime_target} onChange={(e) => setForm({ ...form, runtime_target: e.target.value })} placeholder={form.runtime === "wsl" ? "例如 Ubuntu-22.04" : "例如 my-app"} spellCheck={false} />
                        </div>
                        {form.runtime === "docker" && (
                          <div className="field remote-span-2">
                            <label htmlFor="rc-local-endpoint">Docker Engine 地址（可选）</label>
                            <input id="rc-local-endpoint" className="input" value={form.local_endpoint} onChange={(e) => setForm({ ...form, local_endpoint: e.target.value })} placeholder="留空用 unix:///var/run/docker.sock，或 tcp://127.0.0.1:2375" spellCheck={false} />
                          </div>
                        )}
                        <div className="field">
                          <label htmlFor="rc-root">{form.runtime === "docker" ? "容器内默认根目录（可选）" : "WSL 内默认根目录（可选）"}</label>
                          <input id="rc-root" className="input" value={form.default_root} onChange={(e) => setForm({ ...form, default_root: e.target.value })} placeholder="/home/user/app" />
                        </div>
                        <div className="small muted remote-span-2 remote-runtime-hint">
                          <strong>本机直连：</strong>{form.runtime === "docker" ? "直接调用本机 Docker Engine API 在容器内执行命令、读写文件、开终端与同步；地址仅允许 unix socket 或 127.0.0.1 回环 TCP。" : "直接通过本机 wsl.exe 在指定发行版内执行命令、读写文件、开终端与同步，不需要开启 SSH 服务。"}
                          {" "}命令在 Badseed 所在机器执行，目前仅管理员可使用；保存前会真实验证容器/发行版是否存在。
                        </div>
                        {!localEnabled && <div className="small remote-span-2 remote-err-line">当前账号没有本机运行权限；请使用管理员账号，或由服务端设置 BS_ALLOW_LOCAL_RUNTIME=1。</div>}
                      </>
                    )}
                    {form.protocol === "ssh" && (
                      <>
                    <div className="field">
                      <label htmlFor="rc-host">主机地址</label>
                      <input id="rc-host" className="input" value={form.host} onChange={(e) => setForm({ ...form, host: e.target.value, host_key_fingerprint: editingId ? form.host_key_fingerprint : "", host_key_type: editingId ? form.host_key_type : "" })} placeholder="IP 或域名" autoComplete="off" />
                    </div>
                    <div className="field">
                      <label htmlFor="rc-port">端口</label>
                      <input id="rc-port" className="input" inputMode="numeric" value={form.port} onChange={(e) => setForm({ ...form, port: e.target.value.replace(/[^0-9]/g, "") })} placeholder="22" />
                    </div>
                    <div className="field">
                      <label htmlFor="rc-user">用户名</label>
                      <input id="rc-user" className="input" value={form.username} onChange={(e) => setForm({ ...form, username: e.target.value })} placeholder="例如 root / ubuntu" autoComplete="username" />
                    </div>
                    <div className="field">
                      <label htmlFor="rc-auth">认证方式</label>
                      <select id="rc-auth" className="input" value={form.auth_type} onChange={(e) => setForm({ ...form, auth_type: e.target.value as "password" | "key" })}>
                        <option value="password">密码</option>
                        <option value="key">SSH 私钥</option>
                      </select>
                    </div>
                    <div className="field">
                      <label htmlFor="rc-runtime">运行环境</label>
                      <select id="rc-runtime" className="input" value={form.runtime} onChange={(e) => setForm({ ...form, runtime: e.target.value as "host" | "docker" | "wsl", runtime_target: e.target.value === "host" ? "" : form.runtime_target })}>
                        <option value="host">直接 SSH 主机</option>
                        <option value="docker">Docker 容器（经 SSH 宿主机）</option>
                        <option value="wsl">WSL 发行版（经 SSH 到 Windows 宿主）</option>
                      </select>
                    </div>
                    {form.runtime !== "host" && (
                      <div className="field">
                        <label htmlFor="rc-runtime-target">{form.runtime === "docker" ? "Docker 容器名" : "WSL 发行版名称"}</label>
                        <input id="rc-runtime-target" className="input" value={form.runtime_target} onChange={(e) => setForm({ ...form, runtime_target: e.target.value })} placeholder={form.runtime === "docker" ? "例如 my-app / 容器 ID" : "例如 Ubuntu-22.04"} spellCheck={false} />
                      </div>
                    )}
                    <div className="field">
                      <label htmlFor="rc-root">{form.runtime === "host" ? "默认远程根目录（可选）" : form.runtime === "docker" ? "容器内默认根目录（可选）" : "WSL 内默认根目录（可选）"}</label>
                      <input id="rc-root" className="input" value={form.default_root} onChange={(e) => setForm({ ...form, default_root: e.target.value })} placeholder="/home/user/app" />
                    </div>
                    {form.runtime !== "host" && (
                      <div className="small muted remote-span-2 remote-runtime-hint">
                        {form.runtime === "docker"
                          ? "通过 SSH 连到 Docker 宿主机后，在指定容器内执行命令、读写文件与同步；端口预览访问宿主机上已发布的 127.0.0.1 端口。"
                          : "通过 SSH 连到 Windows 主机的 OpenSSH 服务后，通过 wsl.exe 在指定发行版内执行命令、读写文件与同步；端口预览访问 Windows 宿主转发到 127.0.0.1 的端口。"}
                      </div>
                    )}
                    <div className="field remote-span-2">
                      <label htmlFor="rc-secret">{form.auth_type === "key" ? "SSH 私钥" : "SSH 密码"}</label>
                      {form.auth_type === "key" ? (
                        <textarea id="rc-secret" className="input remote-key-area" value={form.secret} onChange={(e) => setForm({ ...form, secret: e.target.value })} placeholder={editingId ? "留空沿用已保存的私钥" : "-----BEGIN OPENSSH PRIVATE KEY-----"} spellCheck={false} />
                      ) : (
                        <input id="rc-secret" className="input" type="password" value={form.secret} onChange={(e) => setForm({ ...form, secret: e.target.value })} placeholder={editingId ? "留空沿用已保存的密码" : "SSH 登录密码"} autoComplete="new-password" />
                      )}
                      <p className="small muted remote-hint">凭据使用服务端主密钥派生的 AES-256-GCM 加密保存，保存后不会回显。</p>
                    </div>
                    {form.auth_type === "key" && (
                      <div className="field">
                        <label htmlFor="rc-passphrase">私钥口令（可选）</label>
                        <input id="rc-passphrase" className="input" type="password" value={form.passphrase} onChange={(e) => setForm({ ...form, passphrase: e.target.value })} placeholder={editingId ? "留空沿用已保存口令" : "没有口令可留空"} autoComplete="new-password" />
                      </div>
                    )}
                    <div className="field remote-span-2">
                      <label htmlFor="rc-fp">主机指纹（SHA256）</label>
                      <div className="code-row">
                        <input id="rc-fp" className="input" value={form.host_key_fingerprint} onChange={(e) => setForm({ ...form, host_key_fingerprint: e.target.value })} placeholder="点击右侧探测，或保存时自动探测" spellCheck={false} />
                        <button type="button" className="btn" onClick={() => void probeHost()} disabled={formBusy === "probe"}><RefreshCw size={14} /> {formBusy === "probe" ? "探测中…" : "探测指纹"}</button>
                      </div>
                      {probeHint && <p className="small remote-probe-hint">{probeHint}</p>}
                      <p className="small muted remote-hint">首次必须核对指纹后才允许保存；以后每次连接都会严格比对，主机变化会直接中止。</p>
                    </div>
                      </>
                    )}
                  </div>
                  <div className="row">
                    <button type="submit" className="btn primary" disabled={formBusy === "save"}><Check size={14} /> {formBusy === "save" ? "验证连接中…" : "保存并测试连接"}</button>
                    <button type="button" className="btn" onClick={() => { setFormOpen(false); setFormError(""); setProbeHint("") }}>取消</button>
                  </div>
                </form>
              )}

              {connections.length === 0 ? (
                <div className="empty">还没有远程连接。点击「新建连接」填写 SSH 主机信息（或使用管理员账号添加本机 Docker / WSL 运行环境），验证通过后即可保存。</div>
              ) : (
                <div className="remote-conn-list">
                  {connections.map((c) => (
                    <div className="remote-conn-item" key={c.id} data-conn-id={c.id}>
                      <div className="remote-conn-main">
                        <div className="remote-conn-title">
                          <span className="remote-conn-icon"><Server size={15} /></span>
                          <strong>{c.name}</strong>
                          <span className={`badge ${c.last_ok ? "ok" : ""}`}>{c.last_ok ? "连接正常" : c.last_error ? "上次失败" : "未测试"}</span>
                          {!!c.project_count && <span className="badge">{c.project_count} 个项目</span>}
                        </div>
                        <div className="small muted remote-conn-meta">
                          {connSummary(c)}
                        </div>
                        {c.protocol === "local"
                          ? <div className="small muted remote-conn-fp">本机直连 · 命令在 Badseed 所在机器执行 · 无需 SSH 凭据</div>
                          : <div className="small muted remote-conn-fp" title={c.host_key_fingerprint}>指纹 {c.host_key_fingerprint}</div>}
                        {c.last_error && <div className="small remote-err-line">{c.last_error}</div>}
                        {connTestMsg[c.id] && <div className="small remote-test-msg">{connTestMsg[c.id]}</div>}
                      </div>
                      <div className="row remote-conn-actions">
                        <button type="button" className="btn small" onClick={() => void testConn(c)} disabled={connBusy === c.id}><RefreshCw size={13} /> {connBusy === c.id ? "测试中…" : "测试"}</button>
                        <button type="button" className="btn small" onClick={() => openEditConn(c)}><Pencil size={13} /> 编辑</button>
                        <button type="button" className="btn small ghost remote-del-btn" onClick={() => void deleteConn(c)} aria-label={`删除连接 ${c.name}`}><Trash2 size={13} /> 删除</button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>

            <div className="card">
              <div className="card-head">
                <h3>项目绑定</h3>
                <span className="small muted">绑定后智能体可通过 remote 工具操作；拉取后的文件可被本地索引与检索</span>
              </div>
              {projects.length === 0 ? (
                <div className="empty">还没有项目。请先到「工作区」新建一个项目，再回来绑定远程目录。</div>
              ) : (
                <>
                  <div className="field">
                    <label htmlFor="remote-project">选择项目</label>
                    <select id="remote-project" className="input" value={selectedProjectId} onChange={(e) => selectProject(e.target.value)}>
                      {projects.map((p) => (
                        <option key={p.id} value={p.id}>{p.name}{p.remote_connection_id ? "（已绑定远程）" : ""}</option>
                      ))}
                    </select>
                  </div>
                  {selectedProject && !bindOpen && (
                    isBound ? (
                      <div className="remote-bound-box">
                        <div className="remote-bound-head">
                          <span className="remote-bound-icon"><Check size={14} /></span>
                          <div className="remote-bound-info">
                            <strong>{selectedConn ? selectedConn.name : "连接已删除"}</strong>
                            <span className="small muted">{selectedConn ? (selectedConn.protocol === "local" ? connSummary(selectedConn) : `${selectedConn.username}@${selectedConn.host}:${selectedConn.port}`) : ""}</span>
                          </div>
                          <div className="row">
                            <button type="button" className="btn small" onClick={startBind}><Pencil size={13} /> 修改绑定</button>
                            <button type="button" className="btn small ghost" onClick={() => void unbindProject()} disabled={bindBusy}>解除绑定</button>
                          </div>
                        </div>
                        <div className="small remote-bound-root"><span className="muted">远程根目录</span> <code>{selectedProject.remote_root}</code></div>
                        <div className="small muted">最近同步：{selectedProject.remote_sync_at ? fmtTime(selectedProject.remote_sync_at) : "尚未同步"}{selectedConn && !selectedConn.last_ok && selectedConn.last_error ? ` · 连接注意：${selectedConn.last_error}` : ""}</div>
                      </div>
                    ) : (
                      <div className="remote-unbound-row">
                        <span className="small muted">该项目尚未绑定远程目录。</span>
                        {connections.length === 0
                          ? <span className="small muted">请先新建远程连接。</span>
                          : <button type="button" className="btn" onClick={startBind}><Server size={14} /> 绑定远程目录</button>}
                      </div>
                    )
                  )}
                  {selectedProject && bindOpen && (
                    <div className="remote-bind-form">
                      <div className="remote-form-grid">
                        <div className="field">
                          <label htmlFor="bind-conn">远程连接</label>
                          <select id="bind-conn" className="input" value={bindConnId} onChange={(e) => {
                            const id = e.target.value
                            setBindConnId(id)
                            const c = connections.find((x) => x.id === id)
                            if (c?.default_root) setBindRoot(c.default_root)
                          }}>
                            <option value="">请选择连接</option>
                            {connections.map((c) => <option key={c.id} value={c.id}>{c.name}（{c.protocol === "local" ? connSummary(c) : c.host}）</option>)}
                          </select>
                        </div>
                        <div className="field">
                          <label htmlFor="bind-root">远程根目录</label>
                          <input id="bind-root" className="input" value={bindRoot} onChange={(e) => setBindRoot(e.target.value)} placeholder="/home/user/app" spellCheck={false} />
                        </div>
                      </div>
                      <div className="row">
                        <button type="button" className="btn primary" onClick={() => void saveBinding()} disabled={bindBusy}><Check size={14} /> {bindBusy ? "保存中…" : "保存绑定"}</button>
                        <button type="button" className="btn" onClick={() => setBindOpen(false)}>取消</button>
                      </div>
                      <p className="small muted remote-hint">远程根目录必须是绝对路径；同步与命令都被限制在这个目录内。</p>
                    </div>
                  )}
                  {workspaceError && !isBound && <div className="error-bar remote-gap">{workspaceError}</div>}
                </>
              )}
            </div>

            {isBound && selectedProject && (
              <div className="remote-work">
                {workspaceError && <div className="error-bar remote-gap" role="alert">{workspaceError}</div>}

                <div className="card">
                  <div className="card-head">
                    <h3>远程文件</h3>
                    <button type="button" className="btn small" onClick={() => void refreshFiles(filePath, selectedProject.id)} disabled={filesLoading}><RefreshCw size={13} /> {filesLoading ? "加载中…" : "刷新"}</button>
                  </div>
                  <div className="remote-path-bar">
                    <button type="button" className="btn small" onClick={() => void goUp()} disabled={!filePath}><ArrowLeft size={13} /> 上一级</button>
                    <code className="remote-path-code">/{filePath}</code>
                  </div>
                  {entries.length === 0 ? (
                    <div className="empty">{filesLoading ? "正在读取远程目录…" : "目录为空"}</div>
                  ) : (
                    <div className="remote-file-list">
                      {entries.map((e) => (
                        <button type="button" className="remote-file-row" key={e.path} onClick={() => void openEntry(e)} disabled={fileBusy === "open"} title={e.path}>
                          {e.is_dir ? <Folder size={15} /> : <FileText size={15} />}
                          <span className="remote-file-name">{e.name}</span>
                          {!e.is_dir && <span className="small muted">{fmtBytes(e.size)}</span>}
                          {e.symlink && <span className="badge">符号链接</span>}
                        </button>
                      ))}
                    </div>
                  )}
                  {fileTruncated && <p className="small muted remote-hint">条目超过 500 个，仅显示前 500 项；请用同步拉取完整目录。</p>}

                  {editPath && (
                    <div className="remote-editor">
                      <div className="spread remote-editor-head">
                        <strong className="remote-editor-path">{editPath}</strong>
                        <span className="small muted">{fileDirty ? "有未保存改动" : "已加载"}</span>
                      </div>
                      <textarea
                        className="input remote-editor-area"
                        aria-label={`远程文件 ${editPath} 内容`}
                        value={fileContent}
                        onChange={(e) => { setFileContent(e.target.value); setFileDirty(true) }}
                        spellCheck={false}
                      />
                      <div className="row">
                        <button type="button" className="btn primary" onClick={() => void saveFile()} disabled={!fileDirty || fileBusy === "save"}><Upload size={14} /> {fileBusy === "save" ? "保存中…" : "保存到远程"}</button>
                        <button type="button" className="btn" onClick={() => void closeEditor()}>关闭</button>
                        <span className="small muted">在线编辑上限 2MB；二进制文件请用下方同步。</span>
                      </div>
                    </div>
                  )}
                </div>

                <div className="card">
                  <div className="card-head">
                    <h3>同步到本地工作区</h3>
                    <span className="small muted">本地项目目录即镜像</span>
                  </div>
                  <p className="small muted remote-sync-tip">拉取会把远程变更写入本地项目工作区，现有索引、检索、终端与智能体会话直接复用；推送前先预览，默认跳过冲突文件，不会删除双方多余文件。</p>
                  <label className="remote-check">
                    <input type="checkbox" checked={forceSync} onChange={(e) => setForceSync(e.target.checked)} />
                    <span>强制覆盖冲突文件（危险：会用当前方向覆盖对方修改）</span>
                  </label>
                  <div className="row remote-sync-actions">
                    <button type="button" className="btn" onClick={() => void pullRemote()} disabled={!!syncBusy}><Download size={14} /> {syncBusy === "pull" ? "拉取中…" : "拉取到本地"}</button>
                    <button type="button" className="btn" onClick={() => void previewPush()} disabled={!!syncBusy}><Upload size={14} /> {syncBusy === "push-preview" ? "预览中…" : "预览推送"}</button>
                    {syncResult?.direction === "push" && syncResult.dry_run && (
                      <button type="button" className="btn primary" onClick={() => void confirmPush()} disabled={!!syncBusy || syncResult.changed === 0}>
                        <Check size={14} /> {syncBusy === "push" ? "推送中…" : `确认推送（${syncResult.changed} 个）`}
                      </button>
                    )}
                  </div>
                  {syncResult && <SyncSummary result={syncResult} />}
                </div>

                <div className="card">
                  <div className="card-head">
                    <h3>远程命令与端口预览</h3>
                    <span className="small muted">命令在远程根目录执行</span>
                  </div>
                  <div className="field">
                    <label htmlFor="remote-command">远程命令（默认超时 30 秒）</label>
                    <div className="remote-exec-row">
                      <input id="remote-command" className="input" value={command} onChange={(e) => setCommand(e.target.value)} placeholder="例如 npm test / ls -la / docker compose ps" spellCheck={false} onKeyDown={(e) => { if (e.key === "Enter" && !e.nativeEvent.isComposing) { e.preventDefault(); void runExec() } }} />
                      <button type="button" className="btn primary" onClick={() => void runExec()} disabled={execBusy}><Terminal size={14} /> {execBusy ? "执行中…" : "执行"}</button>
                    </div>
                  </div>
                  {execResult && (
                    <div className="remote-exec-result" aria-live="polite">
                      <div className="small remote-exec-meta">
                        <span className={`badge ${execResult.exit_code === 0 && !execResult.timed_out ? "ok" : ""}`}>{execResult.timed_out ? "已超时" : `退出码 ${execResult.exit_code}`}</span>
                        <span className="muted">{execResult.duration_ms}ms{execResult.truncated ? " · 输出已截断" : ""}</span>
                      </div>
                      <pre className="remote-output">{execResult.stdout || "（无 stdout）"}{execResult.stderr ? `\n[stderr]\n${execResult.stderr}` : ""}</pre>
                    </div>
                  )}
                  <div className="remote-pty-block">
                    <div className="spread remote-pty-head">
                      <strong>交互式远程终端（PTY）</strong>
                      <div className="row">
                        {!remoteTermId
                          ? <button type="button" className="btn" onClick={() => void startRemoteTerminal()} disabled={remoteTermBusy}><Terminal size={14} /> {remoteTermBusy ? "连接中…" : "打开远程终端"}</button>
                          : (
                            <>
                              <button type="button" className="btn" onClick={() => void stopRemoteTerminal(false)} disabled={!remoteTermRunning}><Check size={14} /> 结束终端</button>
                              <button type="button" className="btn ghost" onClick={() => void stopRemoteTerminal(true)}>关闭面板</button>
                            </>
                          )}
                      </div>
                    </div>
                    <p className="small muted remote-hint">真实 SSH PTY 会话：支持 vim / top 等全屏程序、窗口自适应与服务端 256KB 回放；网络断开后自动重连到同一会话。</p>
                    {remoteTermErr && <div className="error-bar remote-gap">{remoteTermErr}</div>}
                    {remoteTermId && (
                      <div className="remote-pty-box">
                        <PtyTerminal key={remoteTermId} id={remoteTermId} running={remoteTermRunning} basePath={`/api/projects/${selectedProject.id}/remote/terminals`} />
                      </div>
                    )}
                  </div>
                  <div className="remote-preview-row">
                    <div className="field remote-port-field">
                      <label htmlFor="remote-port">远程端口</label>
                      <input id="remote-port" className="input" inputMode="numeric" value={previewPort} onChange={(e) => setPreviewPort(e.target.value.replace(/[^0-9]/g, ""))} placeholder="8000" />
                    </div>
                    <button type="button" className="btn" onClick={generatePreview}><ExternalLink size={14} /> 生成预览地址</button>
                    {previewUrl && <a className="btn primary" href={previewUrl} target="_blank" rel="noreferrer">打开远程预览</a>}
                  </div>
                  <p className="small muted remote-hint">预览通过 SSH 端口转发访问远程 127.0.0.1:端口，不转发 Badseed 登录 Cookie，也不透传远端 Set-Cookie；适合相对路径页面和接口调试。</p>
                </div>
              </div>
            )}

            <div className="remote-notes">
              <p><strong>使用提示</strong></p>
              <ul>
                <li>首次连接必须先「探测指纹」并核对（或保存时自动探测后二次确认），主机指纹变化会直接中止连接。</li>
                <li>远程凭据只保存 AES-256-GCM 密文，任何接口都不会回显明文；删除连接前需先解除项目绑定。</li>
                <li>在「工作区」选择已绑定项目后，智能体可使用 <code>remote</code> 工具查看状态、列目录、读写、拉取/推送和执行远程命令；写入、执行和实际同步都会请求人工确认并写入审计。</li>
                <li>运行环境支持直接 SSH 主机、Docker 容器（经 SSH 宿主机 <code>docker exec</code>）与 WSL 发行版（经 SSH 到 Windows 宿主 <code>wsl.exe</code>）；Docker/WSL 模式的文件、同步与交互终端均在目标容器/发行版内执行。</li>
              </ul>
            </div>
          </>
        )}
      </div>
    </div>
  )
}
