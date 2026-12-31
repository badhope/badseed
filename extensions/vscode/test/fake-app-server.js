// 供 node:test 使用的假 app-server：按行 JSON-RPC，验证客户端解析、通知与审批往返。
const fs = require("fs")
const readline = require("readline")
const LOG = process.env.BADSEED_FAKE_LOG || ""
const rl = readline.createInterface({ input: process.stdin })
let subscribed = ""
rl.on("line", (line) => {
  if (!line.trim()) return
  const msg = JSON.parse(line)
  if (LOG) { try { fs.appendFileSync(LOG, JSON.stringify(msg) + "\n") } catch { /* 忽略 */ } }
  const send = (obj) => process.stdout.write(JSON.stringify(obj) + "\n")
  if (msg.method === "initialize") return send({ jsonrpc: "2.0", id: msg.id, result: { serverInfo: { name: "fake" } } })
  if (msg.method === "ping") return send({ jsonrpc: "2.0", id: msg.id, result: { pong: true } })
  if (msg.method === "session.create") return send({ jsonrpc: "2.0", id: msg.id, result: { session: { id: "sess_1", title: "测试会话" } } })
  if (msg.method === "session.list") return send({ jsonrpc: "2.0", id: msg.id, result: { sessions: [{ id: "sess_1", title: "测试会话" }] } })
  if (msg.method === "task.create") {
    send({ jsonrpc: "2.0", id: msg.id, result: { task: { id: "task_1", status: "running" } } })
    setTimeout(() => {
      send({ jsonrpc: "2.0", method: "task.update", params: { subscription_id: subscribed || "sub_1", task: { id: "task_1", status: "waiting", events: [{ id: 7, name: "bash", summary: "运行测试", status: "waiting" }] } } })
    }, 20)
    return
  }
  if (msg.method === "task.subscribe") { subscribed = "sub_1"; return send({ jsonrpc: "2.0", id: msg.id, result: { subscription_id: subscribed } }) }
  if (msg.method === "task.approve") {
    const ok = msg.params && msg.params.allow === true && msg.params.event_id === 7
    send({ jsonrpc: "2.0", id: msg.id, result: { ok } })
    setTimeout(() => send({ jsonrpc: "2.0", method: "task.update", params: { subscription_id: subscribed, task: { id: "task_1", status: "done", result: ok ? "已完成" : "已拒绝" } } }), 10)
    return
  }
  if (msg.method === "shutdown") { send({ jsonrpc: "2.0", id: msg.id, result: {} }); setTimeout(() => process.exit(0), 10); return }
  send({ jsonrpc: "2.0", id: msg.id, error: { message: "unknown method " + msg.method } })
})
