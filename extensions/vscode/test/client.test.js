const test = require("node:test")
const assert = require("node:assert/strict")
const path = require("node:path")
const { AppServerClient } = require("../client")

test("AppServerClient 走通初始化、任务创建、订阅、审批通知与退出", async () => {
  const fake = path.join(__dirname, "fake-app-server.js")
  const client = new AppServerClient(process.execPath, {}, [fake])
  const notes = []
  client.onNotification((m) => notes.push(m))
  const init = await client.request("initialize", { clientInfo: { name: "test" } })
  assert.equal(init.serverInfo.name, "fake")
  assert.deepEqual(await client.request("ping"), { pong: true })
  const created = await client.request("session.create", {})
  assert.equal(created.session.id, "sess_1")
  const task = await client.request("task.create", { session_id: created.session.id, message: "跑测试" })
  const sub = await client.request("task.subscribe", { task_id: task.task.id })
  assert.equal(sub.subscription_id, "sub_1")
  // 等待 task.update 等待审批通知
  await new Promise((resolve, reject) => {
    const t = setTimeout(() => reject(new Error("未收到等待审批通知")), 2000)
    client.onNotification((m) => {
      if (m.method === "task.update" && m.params.task.status === "waiting") { clearTimeout(t); resolve() }
    })
  })
  const waiting = notes.find((m) => m.method === "task.update" && m.params.task.status === "waiting")
  assert.equal(waiting.params.task.events[0].id, 7)
  const approved = await client.request("task.approve", { task_id: "task_1", event_id: 7, allow: true })
  assert.equal(approved.ok, true)
  await new Promise((resolve, reject) => {
    const t = setTimeout(() => reject(new Error("未收到完成通知")), 2000)
    client.onNotification((m) => {
      if (m.method === "task.update" && m.params.task.status === "done") { clearTimeout(t); resolve() }
    })
  })
  const done = notes.find((m) => m.method === "task.update" && m.params.task.status === "done")
  assert.equal(done.params.task.result, "已完成")
  client.close()
  await new Promise((resolve) => setTimeout(resolve, 60))
  assert.equal(client.exited, true)
})
