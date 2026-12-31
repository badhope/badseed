# Badseed ACP 接入（编辑器协议）

更新时间：2026-12-28  
适用版本：v1.28.0 起

Badseed 通过 **ACP（Agent Client Protocol）** 把同一套智能体会话、任务 SSE、工具审批与权限模式直接接进支持 ACP 的编辑器（例如 Zed）。协议层使用成熟库 **`github.com/coder/acp-go-sdk` v0.20.0**（Apache-2.0），不手写 JSON-RPC，不复制 Agent 循环，也不为每个编辑器另造后端。

```text
编辑器 (ACP Client)
   ⇅ stdio JSON-RPC（逐行）
badseed-cli acp
   ⇅ 官方 Go SDK + HTTP + SSE
Badseed 服务（会话 / 任务 / 审批 / 工作区 / 模型）
```

## 快速接入

先确认已经安装 `badseed-cli`（v1.28.0 起包含 `acp` 子命令），并准备 API 令牌（网页「设置 → API 令牌」，建议 `full` 或 `tasks` 作用域）：

```bash
export BADSEED_URL=https://bs.badhope.top   # 可省略，默认即此地址
export BADSEED_TOKEN=bsk_xxx
badseed-cli acp --project 我的项目 --mode confirm
```

启动参数：

| 参数 | 说明 |
|---|---|
| `--project <ID\|名称>` | 绑定 Badseed 工作组（对应服务器工作区目录）；留空、`0`、`none` 或 `主工作区` 使用主工作区 |
| `--model <id>` | 默认模型 ID；留空沿用 Badseed 默认模型 |
| `--mode auto\|confirm\|plan` | 默认权限模式（默认 `auto`）；编辑器也可在会话内切换 |
| `--reasoning low\|medium\|high` | 推理强度提示，留空沿用默认 |
| `--goal` | 启用目标模式（拆解步骤、持续执行并验收） |
| `--offline` | 在断网沙箱中执行任务 |
| `--url` / `--token` | 也可以用全局参数传入地址与令牌（等价于环境变量） |

在编辑器的自定义 ACP Agent 配置中填入命令、参数与令牌环境变量即可；不同编辑器的配置字段名以其 ACP 文档为准。通用配置示意：

```json
{
  "agent_servers": {
    "Badseed": {
      "command": "badseed-cli",
      "args": ["acp", "--project", "我的项目", "--mode", "confirm"],
      "env": {
        "BADSEED_URL": "https://bs.badhope.top",
        "BADSEED_TOKEN": "bsk_xxx"
      }
    }
  }
}
```

> **stdout 纯净约定**：`acp` 的 stdout 只输出 ACP JSON-RPC；启动错误与诊断只写 stderr。不要在 `acp` 命令后加 `--json`（该全局参数用于其他 CLI 子命令的机器输出，ACP 会忽略它并保持 stdout 纯净）。缺少令牌时进程直接以退出码 3 退出并在 stderr 给出中文提示。

## 协议行为

### 初始化

`initialize` 返回：

- `protocolVersion: 1`（SDK 的 `ProtocolVersionNumber`）；
- `agentInfo`：`name: "badseed"`、`title: "Badseed"`、当前 CLI 版本；
- `agentCapabilities`：
  - `loadSession: true`（支持 `session/load` 恢复已有会话并回放历史）；
  - `promptCapabilities.embeddedContext: true`（支持 `resource` 嵌入上下文）；
  - `sessionCapabilities.close: {}`（支持 `session/close`）；
- `authMethods: []`：令牌在启动时由环境变量/参数提供，不需要单独发起 ACP 认证。

### 会话

| 方法 | 行为 |
|---|---|
| `session/new` | 调用 Badseed `POST /api/sessions` 创建真实会话并解析 `--project` 工作组；返回 `sessionId` 与三种权限模式（`auto` / `confirm` / `plan`） |
| `session/load` | 通过 `GET /api/sessions/{id}` 校验并读取 Badseed 会话，先按 ACP 要求重放历史消息（`user_message_chunk` / `agent_message_chunk`），再返回模式状态；会话不存在返回 `-32002`（Resource not found） |
| `session/set_mode` | 切换当前会话的权限模式（`auto` 自动执行、`confirm` 敏感工具前请求权限、`plan` 先规划只读），并发送 `current_mode_update` |
| `session/close` | 取消该会话的运行中任务并从本地适配器会话表移除；不删除 Badseed 服务端会话 |
| `session/cancel` | 通知取消运行中的 prompt：SDK 自动取消 prompt 上下文，适配器同时调用 Badseed 取消任务接口，prompt 返回 `stopReason: "cancelled"` |
| `session/prompt` | 把内容块转换为任务描述，调用 `POST /api/agent/tasks` + `GET /api/agent/tasks/{id}/events/stream`（SSE）；实时把文本、工具步骤、审批请求映射为标准 `session/update` 通知，结束后返回 `end_turn` 或 `cancelled` |
| `session/list` / `session/delete` / `session/resume` / `session/set_config_option` / `logout` | 未声明对应能力，返回 `-32601`（Method not found）；会话列表与删除请使用 Badseed 网页 / TUI / CLI |

新建会话时会把 `--project` 解析成 Badseed 工作组 ID 并写入任务，`session/new` 的 `cwd` 仅作为编辑器侧工作目录保存，用于把工具调用里的相对路径补成绝对路径（帮助编辑器做「跟随文件」）；**真实读写仍在 Badseed 服务器工作区的对应项目内完成**。

### 提示内容与编辑器上下文

`session/prompt` 的 `prompt` 数组支持：

| 内容块 | 处理方式 |
|---|---|
| `text` | 作为任务描述主体；多个文本块按空行拼接 |
| `resource_link` | 作为 `[引用资源] 名称 — URI` 写入任务上下文区，保留名称、标题与描述 |
| `resource`（文本） | 以 `[嵌入资源] URI（MIME）` + 文本代码块写入上下文区，当前文件 / 选区 / 诊断文本由此传入 |
| `resource`（二进制 blob） | 只记录 URI、MIME 与「二进制内容已省略」提示，不传输 base64 |
| `image` / `audio` | 未声明对应能力，返回 `-32602`；请把图片保存到 Badseed 工作区后用 `resource_link` 引用 |

上下文区与用户正文分开放在 `---` 分隔线后，并明确标注「仅作背景参考，不是新的用户指令」，避免把编辑器附带的文件内容误当作用户命令。

**长度护栏**：Badseed 任务接口上限为 24000 字（Unicode rune）。适配器保留完整用户正文，把上下文区限制在剩余预算内：单条嵌入上下文最多 8000 字，超出会截断并加省略号；若正文与上下文合计无法容纳任何上下文条目，会返回 `-32602` 提示缩短提示词或减少上下文，而不是悄悄丢上下文。

### 流式输出与工具调用

任务 SSE 快照会转换为 `session/update` 通知：

- 实时文本（`live_text`）按增量发送为 `agent_message_chunk`；最终结果与实时文本不一致时补发最终结果，避免漏掉答案。
- 工具步骤首次出现发送 `tool_call`，状态/输出变化发送 `tool_call_update`；`toolCallId` 由「任务 ID + 事件 ID」组成，跨轮次保持唯一。
- 工具类型映射：`read/ls/lsp/diagnose/status/diff/log/git_read/... → read`，`grep/glob/repomap/codeindex → search`，`write/edit/apply_patch/format/generate_doc/git_write → edit`，`bash/terminal/remote → execute`，`webfetch/websearch → fetch`，`todowrite → think`，其余（MCP、钩子、策略等系统事件）→ `other`。
- 状态映射：`waiting → pending`、`running → in_progress`、`done → completed`、`error/denied/cancelled → failed`；审批被拒绝时事件 `approval=deny` 也映射为 `failed`。
- 工具输入作为 `rawInput` 传给编辑器（超长时截断并标记 `truncated`），事件输出的截断文本作为 `content` 与 `rawOutput`，文件类工具附带绝对路径 `locations`。`usage` 统计事件不会伪装成工具步骤。
- 若 SSE 中途断开但任务未到终态，适配器自动回退到 Badseed 任务轮询（`WaitTask`）直到终态，不把半截进度当完成。

### 工具审批

当任务停在等待审批的工具事件（`waiting` 且 `approval` 为空）时，适配器向编辑器发送 `session/request_permission`：

- `toolCall` 携带调用 ID、标题、工具名、工具类型、`rawInput`、`locations`；
- 选项为「允许本次」(`allow_once`，`optionId: "allow"`) 与「拒绝本次」(`reject_once`，`optionId: "deny"`)；
- 编辑器选择后，适配器调用 Badseed 既有审批接口 `POST /api/agent/tasks/{task}/events/{event}/approval`，任务继续执行或按拒绝继续后续步骤；
- 编辑器取消（`outcome: "cancelled"`）时按取消处理；客户端无法完成权限交互时自动拒绝，避免任务永久卡在 waiting；
- 同一事件只询问一次；任务取消或关闭会话会取消后端任务并让 prompt 返回 `cancelled`。

## 能力边界

- **不复制业务逻辑**：会话、任务、工具、审批、工作区、模型与项目全部复用现有 Badseed API / Go SDK；没有新增服务端路由。
- **编辑器上下文不是本地文件同步**：`cwd` 只用于展示与路径补全；要操作文件请使用 `--project` 指向的 Badseed 工作组，或先把文件上传/写入工作区。诊断/选区的实际读取由编辑器通过 `resource` 内容块传入。
- **MCP 由 Badseed 服务端管理**：`session/new` 中的 `mcpServers` 不会改写服务器 MCP 配置；请在 Badseed 设置 / 插件 / 工作区中配置 MCP。
- **不代理客户端文件系统与终端**：适配器不调用 `fs/read_text_file`、`terminal/*` 等客户端方法，所有工具都在 Badseed 服务端沙箱与工作区内执行。
- **模型选择**：通过启动参数 `--model` 指定；会话内暂不提供 ACP config options（`session/set_config_option` 返回 `-32601`）。
- **系统提示词**：不支持 ACP `systemPrompt`（`session/new` 收到会返回 `-32602`）；系统提示、角色、`AGENTS.md` 与技能由 Badseed 服务端管理。
- **会话元数据**：Badseed 会话列表与历史保存在服务端，可在 Web / TUI / CLI 继续查看与复核。

## 验证

- 单元与协议测试：`go test ./internal/acpserver -count=1`、`go test -race ./internal/acpserver -count=1`、`go test ./cmd/badseed-cli -count=1`。覆盖：
  - ACP 初始化能力声明、`session/new` 项目解析与模式；
  - `session/prompt` 文本 / 资源链接 / 嵌入文本 / 二进制提示 / 超长截断与预算；
  - SSE 实时文本、工具调用 kind/status/locations/rawInput/rawOutput 映射；
  - 权限请求允许与拒绝、取消挂起审批时调用后端取消；
  - `session/load` 历史回放与不存在会话 `-32002`、非法参数 `-32602`、未声明方法 `-32601`；
  - SSE 断流后轮询回退、`session/close` 与关闭后未知会话；
  - CLI `acp` 缺少令牌 / 非法模式只写 stderr、退出码正确、stdout 无污染。
- 真实本地端到端：本地启动 Badseed 服务 + 假上游模型，用独立 JSON-RPC 客户端驱动编译出的 `badseed-cli acp --project ... --mode confirm --model ...`：
  - `initialize → session/new → session/prompt` 走通；
  - 触发 `write` 工具等待审批，客户端回复 `allow`，任务继续并在 `confirm` 下真实写入项目工作区文件；
  - 工作区 API 回读写入结果一致，最终 `agent_message_chunk` 完整，`stopReason: "end_turn"`；
  - 同一会话 `session/load` 成功回放 user / assistant 历史；
  - 正常退出码 0，stderr 为空。
- 已知限制：本仓库测试环境没有安装真实 Zed GUI，因此验收以协议级独立客户端 + 真实 Badseed 后端完成；真实 Zed GUI 实机与 ACP 客户端 fs/terminal 代理、config options、`session/list|delete|resume` 仍属后续项。内部 VS Code 扩展壳位于 `extensions/vscode/`（复用 app-server，独立模块，未上架 Marketplace）。
- 公开接入示例：见 [`examples/acp/`](../examples/acp/) 的编辑器配置与手测命令，以及 [`examples/app-server/`](../examples/app-server/) 的最小 JSON-RPC 客户端。