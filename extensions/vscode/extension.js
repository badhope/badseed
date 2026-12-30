// Badseed VSCode 轻量扩展壳：不复制 Agent runtime，只作为 badseed-cli app-server 的 JSON-RPC 客户端。
// 需要本机已安装支持 `badseed-cli app-server` 的 CLI（与网页共用同一套任务/审批/会话接口）。
const vscode = require("vscode")
const { spawn } = require("child_process")

class AppServerClient {
  constructor(cliPath, env) {
    this.proc = spawn(cliPath, ["app-server"], { env: { ...process.env, ...env }, stdio: ["pipe", "pipe", "pipe"] })
    this.nextId = 1
    this.pending = new Map()
    this.listeners = new Set()
    this.buf = ""
    this.stderr = ""
    this.exited = false
    this.proc.stdout.setEncoding("utf8")
    this.proc.stdout.on("data", (chunk) => {
      this.buf += chunk
      let idx
      while ((idx = this.buf.indexOf("\n")) >= 0) {
        const line = this.buf.slice(0, idx).trim()
        this.buf = this.buf.slice(idx + 1)
        if (!line) continue
        let msg
        try { msg = JSON.parse(line) } catch { continue }
        if (msg.id != null && this.pending.has(msg.id)) {
          const { resolve, reject } = this.pending.get(msg.id)
          this.pending.delete(msg.id)
          if (msg.error) reject(new Error(msg.error.message || "app-server 调用失败"))
          else resolve(msg.result || {})
        } else if (msg.method) {
          for (const fn of this.listeners) { try { fn(msg) } catch { /* 忽略监听器错误 */ } }
        }
      }
    })
    this.proc.stderr.setEncoding("utf8")
    this.proc.stderr.on("data", (d) => { this.stderr += d })
    this.proc.on("exit", (code) => {
      this.exited = true
      for (const { reject } of this.pending.values()) reject(new Error("app-server 已退出（" + code + "）"))
      this.pending.clear()
      for (const fn of this.listeners) { try { fn({ method: "$exit", params: { code } }) } catch { /* 忽略 */ } }
    })
    this.proc.on("error", (err) => {
      this.exited = true
      for (const { reject } of this.pending.values()) reject(new Error("无法启动 badseed-cli：" + err.message))
      this.pending.clear()
    })
  }

  onNotification(fn) { this.listeners.add(fn); return () => this.listeners.delete(fn) }

  request(method, params = {}) {
    if (this.exited) return Promise.reject(new Error("app-server 未连接"))
    const id = this.nextId++
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => { this.pending.delete(id); reject(new Error("请求超时：" + method)) }, 60000)
      this.pending.set(id, {
        resolve: (v) => { clearTimeout(timer); resolve(v) },
        reject: (e) => { clearTimeout(timer); reject(e) },
      })
      this.proc.stdin.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n")
    })
  }

  close() {
    if (this.exited) return
    try { this.proc.stdin.write(JSON.stringify({ jsonrpc: "2.0", id: this.nextId++, method: "shutdown", params: {} }) + "\n") } catch { /* 忽略 */ }
    setTimeout(() => { try { this.proc.kill() } catch { /* 忽略 */ } }, 300)
  }
}

function activate(context) {
  const out = vscode.window.createOutputChannel("Badseed")
  const status = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 40)
  status.text = "$(plug) Badseed"
  status.tooltip = "点击连接 Badseed"
  status.command = "badseed.connect"
  status.show()
  context.subscriptions.push(out, status)

  let client = null
  let currentTaskId = ""
  let unsubscribe = null
  let promptedApprovals = new Set()
  let subscriptionID = ""

  const log = (s) => out.appendLine("[" + new Date().toLocaleTimeString("zh-CN") + "] " + s)
  const setStatus = (text, tip, cmd) => { status.text = text; status.tooltip = tip || text; status.command = cmd || "badseed.connect" }

  async function ensureClient() {
    if (client && !client.exited) return client
    const cfg = vscode.workspace.getConfiguration("badseed")
    const token = await context.secrets.get("badseed.token")
    if (!token) {
      const ok = await vscode.window.showWarningMessage("尚未保存 Badseed API 令牌，请先在网页「设置 → API 令牌」创建个人令牌。", "现在连接")
      if (ok) await vscode.commands.executeCommand("badseed.connect")
      return null
    }
    const env = { BADSEED_TOKEN: token }
    const url = (cfg.get("serverUrl") || "").trim()
    if (url) env.BADSEED_URL = url
    client = new AppServerClient(cfg.get("cliPath") || "badseed-cli", env)
    client.onNotification((msg) => void onNotification(msg))
    await client.request("initialize", { clientInfo: { name: "badseed-vscode", version: "0.1.0" } })
    await client.request("ping")
    setStatus("$(plug) Badseed 已连接", "Badseed app-server 已连接")
    log("已连接 app-server" + (url ? " → " + url : ""))
    return client
  }

  async function onNotification(msg) {
    if (msg.method === "$exit") {
      if (client) log("app-server 已退出，退出码 " + msg.params.code)
      client = null
      setStatus("$(plug) Badseed", "点击重新连接 Badseed")
      return
    }
    if (msg.method === "task.update") {
      const p = msg.params || {}
      const t = p.task || {}
      if (p.subscription_id) subscriptionID = p.subscription_id
      log(`任务 ${t.id || p.task_id} · ${t.status || "更新"}${t.live_text ? " · " + String(t.live_text).slice(0, 120) : ""}`)
      for (const ev of t.events || []) {
        if (ev.status !== "waiting") continue
        const key = (t.id || p.task_id) + ":" + ev.id
        if (promptedApprovals.has(key)) continue
        promptedApprovals.add(key)
        setStatus("$(bell-dot) Badseed 等待确认", "任务 " + (t.id || p.task_id) + " 需要审批", "badseed.newTask")
        const pick = await vscode.window.showInformationMessage(
          "Badseed 请求确认：" + (ev.summary || ev.name || "工具调用"),
          { modal: false },
          "允许", "拒绝"
        )
        if (pick) {
          try {
            await client.request("task.approve", { task_id: t.id || p.task_id, event_id: ev.id, allow: pick === "允许" })
            log(`已${pick}：${ev.name || ev.id}`)
          } catch (e) { vscode.window.showErrorMessage("审批失败：" + e.message) }
        }
      }
      if (t.status === "done" || t.status === "completed" || t.status === "failed" || t.status === "cancelled" || t.status === "error") {
        log("任务结束：" + (t.result || t.error || t.status))
        setStatus("$(plug) Badseed 已连接", "上一个任务 " + (t.status || "结束"))
      }
    } else if (msg.method === "task.error") {
      log("任务订阅出错：" + ((msg.params || {}).error || "未知错误"))
    }
  }

  context.subscriptions.push(vscode.commands.registerCommand("badseed.connect", async () => {
    const token = await vscode.window.showInputBox({
      title: "Badseed API 令牌",
      prompt: "在 Badseed 网页「设置 → API 令牌」创建个人令牌（bsk_ 开头）",
      password: true,
      ignoreFocusOut: true,
    })
    if (!token || !token.trim()) return
    await context.secrets.store("badseed.token", token.trim())
    if (client) { unsubscribe && unsubscribe(); client.close(); client = null }
    try {
      await ensureClient()
      vscode.window.showInformationMessage("Badseed 已连接")
    } catch (e) {
      setStatus("$(plug) Badseed", "连接失败")
      vscode.window.showErrorMessage("Badseed 连接失败：" + e.message)
    }
  }))

  context.subscriptions.push(vscode.commands.registerCommand("badseed.newTask", async () => {
    let c
    try { c = await ensureClient() } catch (e) { vscode.window.showErrorMessage("Badseed 连接失败：" + e.message); return }
    if (!c) return
    const message = await vscode.window.showInputBox({ title: "新建 Badseed 任务", prompt: "描述要做的事（任务在 Badseed 服务端工作区执行）", ignoreFocusOut: true })
    if (!message || !message.trim()) return
    try {
      const created = await c.request("session.create", {})
      const sessionId = (created.session && created.session.id) || created.session_id || ""
      const mode = vscode.workspace.getConfiguration("badseed").get("permissionMode") || "confirm"
      const res = await c.request("task.create", { session_id: sessionId, message: message.trim(), permission_mode: mode })
      const task = res.task || res
      currentTaskId = task.id || res.id || res.task_id || ""
      promptedApprovals = new Set()
      log("已创建任务 " + currentTaskId + "（会话 " + sessionId + "）")
      if (currentTaskId) {
        const sub = await c.request("task.subscribe", { task_id: currentTaskId })
        subscriptionID = sub.subscription_id || subscriptionID
        setStatus("$(sync~spin) Badseed 任务运行中", "任务 " + currentTaskId, "badseed.cancelTask")
      }
      out.show(true)
    } catch (e) { vscode.window.showErrorMessage("创建任务失败：" + e.message) }
  }))

  context.subscriptions.push(vscode.commands.registerCommand("badseed.sessions", async () => {
    let c
    try { c = await ensureClient() } catch (e) { vscode.window.showErrorMessage("Badseed 连接失败：" + e.message); return }
    if (!c) return
    try {
      const d = await c.request("session.list", {})
      const list = d.sessions || []
      if (list.length === 0) { vscode.window.showInformationMessage("还没有会话"); return }
      const pick = await vscode.window.showQuickPick(list.slice(0, 50).map((s) => ({ label: s.title || (s.id || "").slice(0, 12), description: s.id || "", detail: s.updated_at ? new Date(s.updated_at * 1000).toLocaleString("zh-CN") : "" })), { title: "Badseed 会话" })
      if (pick) log("会话：" + pick.label + " · " + pick.description)
    } catch (e) { vscode.window.showErrorMessage("加载会话失败：" + e.message) }
  }))

  context.subscriptions.push(vscode.commands.registerCommand("badseed.cancelTask", async () => {
    if (!client || !currentTaskId) { vscode.window.showInformationMessage("当前没有由本窗口创建的运行中任务"); return }
    try { await client.request("task.cancel", { task_id: currentTaskId }); vscode.window.showInformationMessage("已请求取消任务 " + currentTaskId) }
    catch (e) { vscode.window.showErrorMessage("取消失败：" + e.message) }
  }))

  context.subscriptions.push(vscode.commands.registerCommand("badseed.disconnect", async () => {
    if (subscriptionID && client && !client.exited) { try { await client.request("task.unsubscribe", { subscription_id: subscriptionID }) } catch { /* 忽略 */ } }
    if (client) { client.close(); client = null }
    currentTaskId = ""; subscriptionID = ""
    setStatus("$(plug) Badseed", "点击连接 Badseed")
    vscode.window.showInformationMessage("已断开 Badseed 连接")
  }))
}

function deactivate() {}

module.exports = { activate, deactivate }
