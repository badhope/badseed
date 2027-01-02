# ACP 编辑器接入示例

1. 安装 `badseed-cli`（v1.28.0+），在网页「设置 → API 令牌」创建 `full` 或 `tasks` 作用域令牌。
2. 设置环境变量：

```bash
export BADSEED_URL="https://bs.badhope.top"
export BADSEED_TOKEN="bsk_..."
```

3. 先手工确认协议能启动（stdout 只输出 ACP JSON-RPC，诊断写 stderr）：

```bash
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}' \
  | badseed-cli acp --project "我的项目" --mode confirm
```

4. 把 [`zed-settings.json`](zed-settings.json) 里的 `agent_servers.Badseed` 合并到编辑器设置，重启编辑器后选择 Badseed。把示例令牌换成自己的，密钥不要提交到仓库。

当前 ACP 能力（v1.48.0）：`initialize / session/new / session/load / session/resume / session/list / session/delete / session/prompt / session/set_mode / session/set_config_option / session/close / session/cancel`，支持文本与嵌入资源上下文、工具步骤流、`session/request_permission` 审批、历史回放、模型与推理档位配置项；声明 `fs.readTextFile` 的客户端会让 `file://` 资源链接通过 `fs/read_text_file` 按需读取上下文；`session/new|load|resume` 支持 `systemPrompt` 的 `append` 模式（仅追加、≤8000 字、系统级注入）。`fs.writeTextFile`、`terminal/*` 与 `logout` 不在当前声明能力内。
