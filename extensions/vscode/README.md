# Badseed for VSCode（轻量扩展壳）

不复制 Agent runtime，只作为本机 `badseed-cli app-server` 的轻量客户端：连接 Badseed 服务、创建任务、查看会话、在编辑器通知里审批工具调用、取消任务。也兼容 CLI 已提供的 `badseed-cli acp`（供 Zed 等 ACP 编辑器直接驱动）。

## 使用

1. 准备支持 `app-server` 的 `badseed-cli`，确保命令在 PATH 中（或在设置 `badseed.cliPath` 填写绝对路径）。
2. 在 Badseed 网页「设置 → API 令牌」创建个人令牌（`bsk_` 开头）。
3. VSCode 命令面板执行 `Badseed: 连接`，粘贴令牌；需要时在设置 `badseed.serverUrl` 指定自托管地址（默认 `https://bs.badhope.top`）。
4. 执行 `Badseed: 新建任务` 输入目标；运行中工具需要确认时会在右下角弹出「允许 / 拒绝」通知。
5. 其他命令：`Badseed: 查看会话列表`、`Badseed: 取消当前任务`、`Badseed: 断开连接`。

## 权限与安全

- 令牌只存 VSCode `SecretStorage`，不写 settings/工作区文件。
- 扩展只通过 stdio JSON-RPC 与 `badseed-cli app-server` 通信（`initialize/ping/session.list/session.create/task.create/task.subscribe/task.approve/task.cancel/task.unsubscribe`），所有任务执行与沙箱策略仍由 Badseed 服务端负责。
- 无原生依赖，`client.js`（AppServerClient 协议客户端）与 `extension.js`（VSCode 命令/通知壳）均为纯 CommonJS；打包可直接 `npx @vscode/vsce package`（发布前在扩展市场账号下配置 publisher）。

## 本地校验

```bash
node --check extensions/vscode/extension.js
node --check extensions/vscode/client.js
cd extensions/vscode && npm test   # 使用 test/fake-app-server.js 验证 initialize/session/task/subscribe/approve/通知/退出
```

`test/client.test.js` 通过假 app-server 走通完整 JSON-RPC 往返；真实 VSCode 环境仍建议在发布前实机验收。
