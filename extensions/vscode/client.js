// app-server JSON-RPC 客户端：只依赖 Node 标准库，供扩展与测试共用。
const { spawn } = require("child_process")

class AppServerClient {
  constructor(cliPath, env = {}, args = ["app-server"]) {
    this.proc = spawn(cliPath, args, { env: { ...process.env, ...env }, stdio: ["pipe", "pipe", "pipe"] })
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


module.exports = { AppServerClient }
