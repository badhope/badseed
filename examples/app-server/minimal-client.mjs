#!/usr/bin/env node
// 最小 badseed.app-server.v1 客户端：启动 CLI、发 initialize、列出会话、创建任务并打印通知。
// 用法：BADSEED_URL=... BADSEED_TOKEN=... node minimal-client.mjs "帮我总结工作区状态"
import { spawn } from "node:child_process"
import readline from "node:readline"

const prompt = process.argv[2] || "请简要说明当前工作区里有什么"
const cli = process.env.BADSEED_CLI || "badseed-cli"
const child = spawn(cli, ["app-server"], {
  env: { ...process.env },
  stdio: ["pipe", "pipe", "inherit"],
})
const rl = readline.createInterface({ input: child.stdout })
let seq = 0
const pending = new Map()

function send(method, params = {}) {
  const id = ++seq
  child.stdin.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n")
  return new Promise((resolve, reject) => pending.set(id, { resolve, reject }))
}

rl.on("line", (line) => {
  let msg
  try { msg = JSON.parse(line) } catch { return }
  if (msg.id && pending.has(msg.id)) {
    const { resolve, reject } = pending.get(msg.id)
    pending.delete(msg.id)
    if (msg.error) reject(new Error(`${msg.error.code}: ${msg.error.message}`))
    else resolve(msg.result)
    return
  }
  if (msg.method === "task.update") {
    const t = msg.params?.task || msg.params || {}
    console.error(`[task] ${t.status || "update"} ${(t.live_text || t.result || "").slice(0, 80)}`)
  }
  if (msg.method === "task.finished") console.error("[task] finished")
})

try {
  const init = await send("initialize")
  console.error("initialized:", JSON.stringify(init).slice(0, 160))
  const created = await send("task.create", { message: prompt, permission_mode: "confirm" })
  const taskId = created?.task?.id
  console.error("created task:", taskId)
  if (!taskId) throw new Error("task.create 没有返回 task.id")
  const got = await send("task.get", { task_id: taskId })
  console.log(JSON.stringify(got, null, 2))
  await send("shutdown").catch(() => {})
  child.stdin.end()
} catch (err) {
  console.error("client error:", err.message)
  process.exitCode = 1
  child.kill()
} finally {
  rl.close()
}
