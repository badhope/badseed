// 在真实 VSCode 扩展宿主内执行：激活扩展、注册命令、连接假 app-server、
// 走通会话列表、任务创建、审批通知与断开，验证不是只在 Node 里模拟。
const assert = require("node:assert/strict")
const fs = require("node:fs")
const os = require("node:os")
const path = require("node:path")
const vscode = require("vscode")

function waitFor(fn, timeout, label) {
  const started = Date.now()
  return new Promise((resolve, reject) => {
    const tick = () => {
      try { const v = fn(); if (v) return resolve(v) } catch (e) { return reject(e) }
      if (Date.now() - started > timeout) return reject(new Error("等待超时：" + label))
      setTimeout(tick, 50)
    }
    tick()
  })
}

exports.run = async function () {
  const ext = vscode.extensions.getExtension("badhope.badseed-vscode")
  assert.ok(ext, "扩展 badhope.badseed-vscode 未加载")
  await ext.activate()
  const commands = await vscode.commands.getCommands(true)
  for (const id of ["badseed.connect", "badseed.newTask", "badseed.sessions", "badseed.cancelTask", "badseed.disconnect"]) {
    assert.ok(commands.includes(id), "缺少命令：" + id)
  }

  const work = fs.mkdtempSync(path.join(os.tmpdir(), "badseed-vscode-host-"))
  const logFile = path.join(work, "rpc.jsonl")
  process.env.BADSEED_FAKE_LOG = logFile
  const fake = path.join(__dirname, "fake-app-server.js")
  const wrapper = path.join(work, "fake-badseed-cli")
  fs.writeFileSync(wrapper, `#!/bin/sh\nexec "${process.execPath}" "${fake}" "$@"\n`, { mode: 0o755 })
  const cfg = vscode.workspace.getConfiguration("badseed")
  await cfg.update("cliPath", wrapper, vscode.ConfigurationTarget.Global)
  await cfg.update("serverUrl", "http://127.0.0.1:1", vscode.ConfigurationTarget.Global)

  const orig = { input: vscode.window.showInputBox, info: vscode.window.showInformationMessage, error: vscode.window.showErrorMessage, pick: vscode.window.showQuickPick }
  const infoMessages = []
  const errorMessages = []
  let quickItems = []
  let approvalPick = null
  try {
    vscode.window.showInputBox = async (opts) => {
      if (String(opts?.title || "").includes("令牌")) return "bsk_host_test_token"
      if (String(opts?.title || "").includes("新建")) return "宿主实机任务"
      return ""
    }
    vscode.window.showInformationMessage = async (msg, ...rest) => {
      infoMessages.push(String(msg))
      if (String(msg).includes("请求确认")) {
        approvalPick = rest.includes("允许") ? "允许" : null
        return "允许"
      }
      return undefined
    }
    vscode.window.showErrorMessage = async (msg) => { errorMessages.push(String(msg)); return undefined }
    vscode.window.showQuickPick = async (items) => { quickItems = items; return items[0] }

    await vscode.commands.executeCommand("badseed.connect")
    await waitFor(() => infoMessages.some((m) => m.includes("Badseed 已连接")), 8000, "连接成功提示")
    assert.equal(errorMessages.length, 0, "连接不应报错：" + errorMessages.join("; "))

    await vscode.commands.executeCommand("badseed.sessions")
    await waitFor(() => quickItems.length > 0, 5000, "会话列表")
    assert.equal(quickItems[0].label, "测试会话")
    assert.equal(quickItems[0].description, "sess_1")

    await vscode.commands.executeCommand("badseed.newTask")
    await waitFor(() => approvalPick === "允许", 8000, "审批通知")
    await waitFor(() => {
      const lines = fs.existsSync(logFile) ? fs.readFileSync(logFile, "utf8").trim().split("\n").filter(Boolean) : []
      return lines.some((line) => {
        try { const m = JSON.parse(line); return m.method === "task.approve" && m.params?.allow === true } catch { return false }
      })
    }, 5000, "task.approve 往返")
    await vscode.commands.executeCommand("badseed.disconnect")
    assert.equal(errorMessages.length, 0, "流程不应报错：" + errorMessages.join("; "))
    const methods = fs.readFileSync(logFile, "utf8").trim().split("\n").filter(Boolean).map((l) => JSON.parse(l).method)
    for (const method of ["initialize", "ping", "session.list", "session.create", "task.create", "task.subscribe", "task.approve", "shutdown"]) {
      assert.ok(methods.includes(method), "缺少 RPC 方法：" + method)
    }
    console.log("[host-test] VSCode extension host OK: " + methods.join(", "))
  } finally {
    vscode.window.showInputBox = orig.input
    vscode.window.showInformationMessage = orig.info
    vscode.window.showErrorMessage = orig.error
    vscode.window.showQuickPick = orig.pick
  }
}
