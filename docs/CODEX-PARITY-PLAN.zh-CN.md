# Badseed 对标 Codex 路线（v1.45.0）

更新时间：2026-12-31  
基线版本：v1.45.0  
目标：把 Badseed 从“带智能体的自托管个人 AI 工作台”推进到“和 Codex 同级可用的工程智能体”，同时保留自托管、BYOK、国产模型与全场景优势。

## 先说结论

不追求把 Badseed 做成 Codex 的复制品，也不以代码行数或功能清单长度论高低。对个人和小团队来说，“达到 Codex 的程度”拆成五件具体的事：

1. 终端里可以连续干活，不必每次回到网页；
2. 编辑器 / IDE 能直接调用同一套任务与权限；
3. 任务能在云端或远程环境持续运行，换设备也能接着看、接着批；
4. 代码理解、修改、验证、审查形成闭环，且结果可核验；
5. 模型、工具、插件可以自由替换，不被单一厂商锁死。

截至 v1.45.0，第 1 件已有完整终端工作台（含多任务切换、子智能体树、审批完整 diff 预览与语法高亮）；第 2 件已有 ACP stdio 适配、VSCode 扩展壳与公开接入示例，并补齐 ACP `session/list|delete|resume`、模型/推理档位 config options 与客户端 `fs.readTextFile` 按需读取代理（真实 Zed v1.33.0 核心链路实机冒烟通过；客户端写入/terminal 代理仍按能力边界保留）；第 3 件具备自托管任务云核心链路（本机/工作树/远程运行环境、任务报告、移动端详情抽屉、审批与逐文件复核）；第 4 件补入 4 个真实仓库任务基准与确定性代码审查预检。下面的对照表用于排优先级，不用来凑功能数。

## 能力对照矩阵

状态：● 已可用且经实测，◐ 部分具备，○ 尚未具备。

| 维度 | Codex 当前形态 | Badseed v1.27.0 | 判断与下一步 |
|---|---|---|---|
| 终端交互 | Rust CLI/TUI，流式输出、审批、斜杠命令、会话恢复、模型切换 | `badseed-cli tui`：Bubble Tea 全屏终端工作台；流式任务与工具步骤、审批确认条 `y/n`、斜杠命令（`/help /model /mode /reasoning /goal /offline /project /files /new /sessions /resume /queue /diff /review /status /clear /cancel /quit`）、Tab 补全、历史输入、`PgUp/PgDn` 滚动；v1.27.0 新增 `@` 工作区文件补全、运行中输入排队自动续跑、会话关键词搜索/按标题恢复、`/review` 逐文件改动复核（接受/二次确认拒绝）；复用 Go SDK 与任务 SSE；v1.44.0 补齐 `/tasks` 多任务切换与子智能体树、`/rename` 会话重命名、审批完整 diff/写入预览（最多 60/40 行）、改动复核语法高亮 | ● Codex CLI 常用路径已对齐 |
| IDE / 协议接入 | IDE 扩展、MCP / app-server、多客户端共享会话 | `badseed-cli app-server`（stdio JSON-RPC `badseed.app-server.v1`）与 **`badseed-cli acp`（v1.28.0，ACP stdio 适配）**：基于 `github.com/coder/acp-go-sdk` v0.20.0，复用 Go SDK/SSE/审批/工作区；支持 `session/new|load|prompt|set_mode|close|cancel`、`text / resource_link / resource` 编辑器上下文、工具步骤流、`session/request_permission` 审批、历史回放与错误码映射；真实本地 Badseed + 假模型 + 独立 ACP 客户端联调通过；v1.42.0/1.43.0 新增 `extensions/vscode/` 轻量扩展壳（`client.js` + 假 app-server 测试）；v1.44.0 新增 `examples/acp`、`examples/app-server` 公开接入示例；v1.45.0 补 `session/list|delete|resume`、`model` / `reasoning` config options 与客户端 `fs.readTextFile` 资源读取代理；真实 Zed v1.33.0 核心链路冒烟通过（自定义 Agent 入口、配置项展示与推理档位切换、prompt 收发） | ● 协议适配、扩展壳与 ACP 会话/配置/读取代理完成；`fs.writeTextFile` 与 `terminal/*` 代理、VSCode 上架与宿主验收仍属边界（见 P2 收口说明） |
| 桌面端 | macOS 原生应用、Windows 应用，系统级集成 | Web/PWA 全功能；Windows 轻客户端 v1.0.3（WebView2、托盘、全局热键、未读、自启）；TUI 覆盖 macOS/Linux 终端 | ◐ Windows 已可用；macOS / Linux 原生桌面未做，先让 TUI + PWA 覆盖 |
| 远程 / 托管执行 | Codex Cloud 托管沙箱、并行任务、网页与移动端查看与审批 | 自托管单机；SSH / Docker / WSL 远程工作区与交互 PTY；工作流、任务队列与断点续跑；v1.44.0 任务云：任务创建可选 `local / worktree / remote`，`cloud_tasks` 记录项目/连接/远程根目录，远程任务自动注入执行约束（逐次审批、pull 回本地），新增任务报告 API（轮数/耗时/测试/审批/Token/费用/变更）与详情抽屉 | ● Phase 3 核心完成：旧任务默认本机兼容；远程长任务真实 SSH 端到端留待部署环境验收 |
| 代码理解与修改 | 代码库索引、语义检索、LSP、多文件补丁、测试验证 | tree-sitter 增量索引、混合语义搜索、repomap、LSP 全套、`apply_patch`、快照与逐 hunk 复核、工作树；Python/Go/TS 等实测 | ● 核心能力在；继续补更深的多文件重构编排与更多语言服务器的一键安装 |
| 并行与长程任务 | 多智能体、worktree、后台任务、goal 验收 | 并行子智能体与后台任务、任务树与独立预算、工作树、`goal` 目标模式与独立验收员；TUI 多任务切换与子智能体树视图 | ● 后端与 TUI 已齐 |
| 浏览器与电脑操作 | 内置浏览器、截图验收、云端浏览器 | 内置官方 Playwright MCP 浏览器（导航 / 点击 / 输入 / 快照 / 截图），截图落 `browser-output/`；无桌面级 CUA | ◐ 网页验收已可用；桌面级 computer use 暂不做 |
| 模型与成本 | 绑定 OpenAI 模型与订阅 | 任意 OpenAI 兼容端点、BYOK、国产模型预设、平台通道、图片/实时语音、自动路由、Token/费用预算 | ● Badseed 优势；保持不绑定单一模型 |
| 工作台与场景 | 偏纯编程与代码仓库 | 代码、资料库、笔记、记忆、工作流、自动化、改试卷、多模型对比、资金计费、运营后台 | ● Badseed 差异优势；不与 Codex 比纯编程入口的极简 |
| 质量与评测 | 大规模 SWE 基准与内部评测、代码审查 | `badseed-ops eval` 13 个确定性场景（9 个基础 + 4 个真实 Go 仓库任务：修 bug、补测试、拆文件、跨文件重命名，均跑真实 `go test ./...`，基线 13/13）、任务报告与确定性代码审查预检（风险分级/逐文件 findings/补丁建议/建议测试命令，`requires_human_merge=true`）、本地假模型全链路 E2E、视觉基线、`go test ./...`、`go vet`、race 关键包 | ● Phase 4 完成 |
| 生态与社区 | 官方插件、IDE 扩展、社区与云服务 | MIT 开源、三端仓库、MCP 客户端/服务端、Agent Plugins 1.0、Skills、13 个工作流模板；v1.44.0 新增 `examples/` 公开 ACP/app-server/插件目录示例 | ◐ 示例与开放标准接入补齐；社区规模仍小 |

## Phase 1（v1.26.0，已完成）：交互式终端工作台

- 新增 `badseed-cli tui`（别名 `badseed-cli chat`），真实 PTY 启动 Bubble Tea 全屏界面，非交互终端给出中文提示并退出，不污染脚本输出。
- 同一套任务引擎与权限模型：首屏读取 `/api/health`、`/api/me`、`/api/models`、`/api/projects`，提交后 `CreateTask` + `StreamTask`（失败回退 `WaitTask`），审批走 `/api/agent/tasks/{id}/events/{event}/approval`，取消走既有取消接口。
- 流式展示：用户块、助手块（工具步骤状态、live_text 光标、错误输出折叠、变更文件 Δ）、完成/出错/已取消状态、审批 amber 确认条、系统消息与 Git diff 着色块。
- 交互：`Enter` 发送、`Ctrl+J` / `Alt+Enter` 换行、`Esc` 取消任务、`Ctrl+C` 取消/退出；`PgUp/PgDn` 滚动；输入框为空时 `↑` 调出历史；斜杠补全面板支持 `Tab` 补全与 `↑↓` 选择。
- 配置与会话：`--model` / `--mode auto|confirm|plan` / `--session` / `--project` / `--reasoning low|medium|high` / `--goal` / `--offline`；`/model`、`/mode`、`/reasoning`、`/goal`、`/offline`、`/project`、`/sessions`、`/resume`、`/diff`、`/status`、`/clear`、`/cancel`、`/new`、`/quit`。切换项目自动新开会话，恢复会话同步模型/模式/项目并渲染最近 24 条消息。
- 复用与修复：SDK `CreateTaskInput` 补齐 `project_id / reasoning / goal / sandbox_offline`，新增 `ListModels / ListProjects / GetSessionDetail`；修复 `badseed-cli run` 丢弃 `--project` 的问题并同步支持 `--reasoning/--goal/--offline`；隐藏 `usage` 元事件，不把 Token 汇总当工具步骤；错误文案解包 API 错误，去掉重复前缀。
- 依赖：直接使用成熟的 `charmbracelet/bubbletea`、`bubbles`、`lipgloss`，不手写终端输入循环与渲染器。
- 验证：TUI 模型与渲染单测覆盖 60×18 至 120×36 宽度不溢出、提交/流式/完成、审批允许/拒绝与去重、斜杠命令与配置、历史与会话恢复、启动错误页；真实本地 Badseed + 假模型 + tmux 伪终端完成首屏、单轮任务、续聊、`/sessions`、`/resume`、`/project`、`/mode`、`/diff`、`/model` 面板验证，并在本地临时实例抓屏留档（`docs/assets/screenshots/cli-tui.png`、`cli-tui-palette.png`）；截图仅用于文档展示，测试账号与临时实例不进入仓库。

## Phase 2A（v1.27.0，已完成）：TUI 进阶

- `@` 工作区文件/目录补全：复用 `/api/workspace/files` 与 Go SDK `ListWorkspaceFiles`，输入 `@` 后按前缀/路径包含/文件名模糊匹配，`Tab` 或 `Enter` 补全，目录补全后继续筛选；`/files [关键词]` 列出或搜索文件；沿用 Web 端口径过滤内置技能目录，忽略邮箱等 token 内部的 `@`；项目切换会清空并按新工作组重新拉取。
- 运行中输入排队：任务运行中回车把消息加入队列并显示排队条，当前任务完成且终态为 `done` 时自动按顺序发送队首（复用同一会话与当前配置），失败或取消时保留队列并提示，`/queue` 查看、`/queue send` 空闲时发送、`/queue clear` 清空；延迟清空运行状态到 `taskFinishedMsg`，避免终态与收尾之间提前放进新任务。
- 会话搜索与按标题恢复：复用 `/api/agent/sessions?q=` 与 Go SDK `SearchSessions`，`/sessions 关键词` 搜索；`/resume` 支持序号、ID/短前缀、唯一标题关键词，多匹配与序号越界给出明确提示，恢复时同步模型/工作组并清空旧队列/复核状态。
- `/review` 逐文件改动复核：复用 `/api/agent/tasks/{id}/changes` 与 `/review`（Go SDK `GetTaskChanges / ReviewTaskChanges`），全屏显示逐文件 unified diff、状态与已接受进度；`a` 接受当前文件，`r` 需二次确认后拒绝并还原文件，`←/→` 切换文件，`↑↓`/`PgUp/PgDn` 滚动，`Esc` 退出；服务端错误与冲突通过友好文案显示。
- 验证：TUI 单测覆盖 60×18 至 120×36 布局（含排队条/文件面板/复核界面）、文件加载与错误重试、目录/文件补全与邮箱排除、排队/自动续跑/失败保留/命令管理、会话关键词搜索/歧义/越界/按标题恢复、复核接受/二次确认拒绝/空改动/退出；真实本地 Badseed + 慢速假模型 + tmux 完成 `@` 补全、排队自动续跑、`/files`、`/sessions` 搜索、`/resume` 关键词恢复与 `/review` 界面/接受/切换验证；新增截图 `docs/assets/screenshots/cli-tui-files.png`、`cli-tui-review.png`。
- 有意留下：TUI 多任务切换、会话重命名、审批时完整 diff 预览、语法高亮、子智能体树视图。

## Phase 2B（v1.28.0，已完成）：IDE / ACP 适配与编辑器上下文

原则：复用 `app-server` 与 Go SDK，不复制 Agent 循环；不为每个编辑器写一套独立后端。

- **ACP stdio 适配层**：新增 `server/internal/acpserver` 与 `badseed-cli acp` 子命令，协议编解码、取消语义与 JSON-RPC 生命周期使用成熟的 **`github.com/coder/acp-go-sdk` v0.20.0**（Apache-2.0），不手写协议。
- **会话与工作区映射**：`session/new` 复用 `POST /api/sessions` 创建真实 Badseed 会话，`--project <ID|名称>` 解析为工作组并随任务传入；`session/load` 复用 `GET /api/sessions/{id}` 并按 ACP 要求重放 user / assistant 历史；`session/close` 取消运行中任务并移出本地会话表；会话仍可在 Web / TUI / CLI 查看。
- **编辑器上下文**：`session/prompt` 支持 `text`、`resource_link`、嵌入文本 `resource`（文件 / 选区 / 诊断）与二进制资源提示；上下文与用户正文用分隔线隔离并标注「仅背景参考」；保留 Badseed 任务 24000 字上限，单条嵌入上下文最多 8000 字、超出截断，无法容纳时明确报错；图片/音频块返回 `-32602`。`cwd` 用于工具调用绝对路径定位，真实读写仍在 Badseed 工作组内完成。
- **流式与工具映射**：复用任务 SSE（断流自动回退 `WaitTask` 轮询），`live_text` 增量转 `agent_message_chunk`，任务事件转 `tool_call / tool_call_update`（read/edit/search/execute/fetch/think/other、状态映射、rawInput/rawOutput、绝对路径 locations、超长截断），忽略 `usage` 元事件；最终结果与实时文本不一致时补发避免漏答。
- **审批与取消**：`confirm` 模式等待审批的工具事件转 `session/request_permission`（`allow_once` / `reject_once`），决定复用 `POST /api/agent/tasks/{task}/events/{event}/approval`；重复快照只询问一次；`session/cancel` 与 `session/close` 同时取消后端任务，prompt 返回 `cancelled`；客户端无法交互时自动拒绝避免卡死。
- **权限模式**：`session/new` 与 `session/load` 返回 `auto / confirm / plan` 三种模式，`session/set_mode` 切换并发送 `current_mode_update`；启动继续支持 `--model / --reasoning / --goal / --offline`。
- **纯 stdout 约定**：`acp` 只向 stdout 写 JSON-RPC，启动错误、参数错误与 SDK 告警只写 stderr；缺少令牌退出码 3，不输出 `--json` 错误对象污染协议。
- **未做 / 后续（v1.28.0 当时）**：VS Code 扩展壳、真实 Zed GUI 截图验收、客户端 fs/terminal 代理、`session/list|delete|resume`、config options 模型面板与 ACP systemPrompt；其中 VS Code 扩展壳在 v1.42/v1.43 补出，ACP 会话/配置/文件读取代理在 v1.45.0 补出。
- **验证**：新增 `internal/acpserver` 单测与 `-race`（初始化能力、会话创建/项目解析、上下文预算与截断、工具映射、权限允许/拒绝、取消挂起审批、加载回放、错误码、SSE 断流回退、CLI stdout 纯净）；`go vet ./...`、全量 `go test ./... -count=1` 通过；真实本地 Badseed + 假上游模型 + 独立 JSON-RPC 客户端驱动编译出的 `badseed-cli acp` 完成 `initialize → session/new → session/prompt`、`write` 审批放行并写入项目工作区（API 回读一致）、`session/load` 回放、退出码 0 且 stderr 为空。

## Phase 2C（v1.45.0，已完成）：ACP 会话管理与客户端文件读取代理

- **会话管理**：`session/list` 先通过 `GET /api/agent/sessions?limit=100&offset=n` 拉取全部工作区会话摘要，再在适配器内按 cwd 过滤并以 50 条分页返回 `nextCursor`；活动会话记录创建/加载/恢复时的 cwd，历史会话回落到适配器启动目录；支持绝对路径校验与非法 cursor `-32602`。`session/delete` 调用 `DELETE /api/sessions/{id}` 删除服务端历史并清理本地会话与运行中任务；`session/resume` 读取会话详情恢复模型/项目、不回放历史，支持 ACP 初始配置项（重复/畸形 `-32602`，未知/非法值忽略）。
- **配置项**：`session/new`、`session/load`、`session/resume`、`session/set_config_option` 返回 `model`（`auto` + `/api/models` 可用模型）与 `reasoning`（`auto/low/medium/high`）两个选择型配置项；`session/set_config_option` 校验后更新当前会话后续任务参数，发送 `config_option_update` 通知并在未知会话/配置项/非法值分别返回 `-32002` / `-32602`；`session/new` 初始配置项按顺序应用并忽略未知项。
- **客户端文件读取代理**：初始化时记录客户端 `clientCapabilities`；当声明 `fs.readTextFile` 时，`session/prompt` 里的本地 `file://` `resource_link` 通过 ACP `fs/read_text_file`（1 行起最多 400 行）读取并嵌入上下文（仍受单条 8000 字与总 24000 字护栏），失败/无能力回退普通链接。`fs.writeTextFile` 与 `terminal/*` 不代理，所有读写和执行仍在服务端沙箱。
- **后端与 SDK**：`GET /api/agent/sessions` 支持 `limit`（默认 50、上限 100）/ `offset` 分页（`store.ListAgentSessionsPage`，旧 `ListAgentSessionsFiltered` 保持 offset=0 兼容）；Go SDK 新增 `ListSessionsPage` 与 `DeleteSession`。
- **真实 Zed GUI 实机冒烟**：在 Linux 云主机用 Xvfb 软件渲染运行 Zed v1.33.0，自定义 `agent_servers` 指向本地编译的 `badseed-cli acp`，对接本地 Badseed v1.45.0 与本地假模型；验证 `+` 菜单「External Agents → Badseed」入口、新建 Badseed 线程、底部展示模型「本地假模型 Zed」与推理档位「自动 / 低 / 中 / 高」并在界面切换到「高」、发送 prompt 收到完整助手回复（`end_turn`）。截图 `docs/assets/screenshots/zed-acp-v1.45.0.png`。`session/list|delete|resume` 与客户端 `fs.readTextFile` 由单测、独立 JSON-RPC 客户端冒烟与真实后端覆盖，未在 Zed 界面逐项点击验证。
- **边界**：`systemPrompt` 与 `logout` 仍未支持；`fs.writeTextFile` / `terminal/*` 不代理；VSCode 扩展壳未上架 Marketplace、未入真实宿主验收；不改写服务端工具执行链路，因此不代理客户端终端。

## Phase 2A 补完（v1.44.0，已完成）：TUI 高频细节

- **多任务切换**：新增 `/tasks` 面板，调用 Go SDK `ListTasks / GetTask` 列出最近 20 条任务，显示状态、截断 ID、当前任务标记、模型、运行环境、错误/结果、步骤详情与子智能体树；`↑↓` 选择、`r` 刷新、`Enter` 切换、`Esc` 关闭；运行中禁止切换（需先取消），终态任务直接展示结果，运行态复用 SSE + `WaitTask` 回退并重新绑定等待审批。
- **子智能体树**：任务映射带出 `Subtasks`（描述/状态/轮数），在 `/tasks` 面板以 `↳` 缩进展示。
- **会话重命名**：新增 `/rename <新标题>`，调用 Go SDK `RenameSession`（PATCH `/api/sessions/{id}`）。
- **审批完整预览**：`apply_patch` 审批框显示完整补丁预览（最多 60 行，按 `+/-/@@/***` 着色），`write` 显示完整写入预览（最多 40 行），其余参数摘要放宽至 8 行；改动复核的 `+/-` 行叠加轻量语法高亮（Go/JS/Python/Java 关键字、字符串、注释，不改变文本与宽度）。
- **验证**：`cmd/badseed-cli` 新增 `tui_tasks_test.go`（任务面板、子智能体树、斜杠解析、完整预览、高亮不改文本），全量 `go test ./...`、`go vet ./...` 与关键用例 `-race` 通过。

## Phase 3（v1.44.0，已完成）：自托管任务云

目标不是复制 Codex 的托管基础设施，而是让自托管实例也能“提交后关机走人，换设备接着看”。

- **运行环境**：`POST /api/agent/tasks` 新增 `runtime: local | worktree | remote`；缺省兼容旧逻辑（`isolated=true` 视为工作树，否则本机）；非法 runtime 返回 400；`worktree` 强制独立工作树；`remote` 与 `isolated` 互斥且要求项目已绑定远程连接与远程根目录，否则 400 并提示先绑定远程工作区。
- **任务云持久化**：新增独立表 `cloud_tasks`（任务 ID、用户、目标、项目、远程连接、远程根目录、时间），不改 `agent_tasks` 既有查询列；旧任务或缺失记录默认 `local`；任务接口与任务中心列表返回 `runtime / runtime_label / remote_root`。
- **远程执行约束**：远程任务在系统提示追加远程执行守则：先 status/list/read 查看，用 remote write/push 修改，exec 验证，write/exec/pull/push 必须人工审批不得绕过，完成后 `remote pull` 回本地供快照/diff/合并，并汇报测试命令与结果；复用既有 SSH/Docker/WSL 远程工作区、凭据加密、主机指纹与审计，不造第二套执行器。
- **任务报告 API**：新增 `GET /api/agent/tasks/{id}/report`，汇总运行环境、项目/远程目录、工作树、轮数/耗时、结果/错误、测试与构建检查（从 `bash`/`remote exec`/`terminal` 命令识别成功与失败）、改动文件、审批总数/已允许/待确认、Token 用量与预算费用。
- **确定性代码审查**：新增 `POST /api/agent/tasks/{id}/review/analyze`、`POST /api/review/analyze`、`POST /api/projects/{id}/review/analyze`；按敏感路径、依赖配置、改动规模、动态执行、凭据日志、SQL 拼接、危险权限/递归删除、XSS sink、无超时 HTTP、空 catch、TODO 等规则打分分级，输出逐文件 findings、补丁建议与建议验证命令，始终 `requires_human_merge=true`，不替代人工合并。
- **Web / 移动端任务详情**：任务中心点击任务打开右侧详情抽屉（移动端全屏），展示状态/运行环境/远程目录/模型/轮数/耗时/Token/费用/审批/结果；待确认事件直接允许/拒绝；展示测试列表、子智能体、步骤日志（参数与输出可折叠）、逐文件 diff 与接受/拒绝；可触发代码审查预检并查看风险 badge/findings/补丁建议；运行中每 4 秒轮询，支持 Esc 关闭与 `bs:tasks-changed` 刷新。
- **工作区 Agent 远程模式**：工具栏新增「远程」开关（无项目或项目未绑定远程时禁用并提示），开启后发送 `runtime:"remote"`，自动关闭并行工作树/断网选项，输入区与按钮状态同步提示。
- **验证边界**：后端单测覆盖任务报告/任务中心 runtime、任务审查路由、审查规则与 diff 拆分、远程提示注入；前端 typecheck/lint/build 通过；真实线上界面见截图验收。v1.44.0 时未执行真实 SSH 长任务 + 真机手机审批的端到端验收；**v1.47.0 已补**：`web/e2e/remote_task_e2e.py` 用真实 SSH/SFTP 测试服务器（`cmd/badseed-sshtest`）+ 本地 Badseed + 假模型脚本化 `remote write/exec` + 390×844 移动浏览器任务中心两次「允许执行」走通，校验远程文件内容与任务结果一致。

## Phase 4（v1.44.0，已完成）：质量基准、代码审查与生态

- **真实仓库任务基准**：`internal/agenteval` 黄金集由 9 个扩到 13 个，新增 4 个 `category=repo` 场景：`repo_bugfix`（修 `calc.Add` 并跑测试）、`repo_add_test`（为 `stringsutil.Reverse` 补空串/ASCII/中文测试）、`repo_split_file`（拆分 `billing/billing.go` 为 `tax.go` 与 `discount.go`）、`repo_rename_symbol`（跨 `store/repo.go` 与 `store/service.go` 重命名 `OldRepo → Repository`）；每个场景由脚本化假模型调用读写工具并执行真实 `go test ./...` 验证；修复假模型连通性 ping 消费脚本回复的问题；重写 `docs/eval/golden-baseline.json`（13/13，平均 2.67 轮，可由 `badseed-ops eval` 对比）。
- **代码审查闭环**：确定性预检 API 见 Phase 3，可与既有 `code-review` 工作流模板（triage → 风险检查 → JSON verdict/findings）及任务逐文件复核组合使用；审查输出固定要求人工合并决定。
- **生态接入示例**：新增 `examples/README.md`、`examples/acp/`（编辑器配置与手测命令）、`examples/app-server/minimal-client.mjs`（换行分隔 JSON-RPC 最小 Node 客户端）、`examples/plugin-market/`（Agent Plugins 1.0 目录 `catalog.json` 与本地调试说明）。
- **工程门禁**：`badseed-cli` 新命令已有假服务/单测覆盖；Windows 桌面端在 `desktop/windows/` 独立 Go 模块独立版本线（v1.0.3），测试与交叉构建单独执行；VSCode 扩展 `npm test` 通过；OpenAPI 单源重新生成（v1.44.0，429 条路由）并通过 `-check`。

## P2 收口说明（v1.45.0）

| 项 | 状态 | 说明 / 边界 |
|---|---|---|
| ACP `session/list|delete|resume` | ● v1.45.0 完成 | 后端分页拉取 + cwd 过滤 + 50 条游标分页；删除同步清理服务端历史与本地活动会话；resume 无回放恢复并支持初始配置项；单测覆盖错误码与分页 |
| ACP config options | ● v1.45.0 完成 | 会话级 `model` / `reasoning` 选择项；支持新建初始值、设置更新、`config_option_update` 通知、后续任务生效与非法值校验 |
| 客户端 fs 读取代理 | ● v1.45.0 完成（读取） | 声明 `fs.readTextFile` 时 `file://` 资源链接走客户端读取并嵌入上下文；失败/无能力回退链接；不代理写入 |
| ACP `systemPrompt` append 模式 | ● v1.47.0 完成 | 仅接受 `append` + 文本块（≤8000 字），追加为系统级额外指令，不覆盖内置规则/工具约束/沙箱策略；`session/new/load/resume` 生效，持久化到任务 `extra_system_prompt`；`override`/非法内容返回 `-32602` 且不创建会话 |
| 客户端 terminal 代理与 `fs.writeTextFile` 代理 | ○ 评估后不做 | 任务工具由 Badseed 服务端沙箱与工作区执行，无法安全改写到编辑器终端/文件；保留 `fs.readTextFile` 只读资源代理，读写与命令执行边界清晰 |
| ACP `logout` | ○ 不适用 | 令牌在启动时由环境变量/参数提供，未声明 API 认证能力，按协议返回 `-32601` |
| 真实 Zed GUI 验收 | ◐ v1.45.0 核心链路实机通过 | Xvfb 软件渲染 + Zed v1.33.0 + 本地 Badseed + 本地假模型：自定义 Badseed Agent 入口、新建线程、模型/推理配置项展示与切换到「高」、prompt 收发通过；截图 `docs/assets/screenshots/zed-acp-v1.45.0.png`；`session/list|delete|resume` 与 fs 读取代理未在界面逐项点击，由协议测试覆盖 |
| VS Code 扩展壳 | ● v1.47.0 完成（真实宿主 + VSIX） | `extensions/vscode/` v0.2.0 假 app-server 协议测试 + 真实 VSCode 1.151.1（Xvfb）扩展宿主测试通过（连接、会话、新建任务、审批通知、`task.approve`、断开）；VSIX 打包并验证 `code --install-extension` 安装成功；Marketplace 上架需外部发布者账号，未发布 |
| macOS / Linux 原生桌面壳 | ○ 评估后不做 | TUI 覆盖终端，PWA 覆盖浏览器与安装场景，当前不是瓶颈；不新增维护面 |

## P2 收口说明（v1.44.0，历史）

| 项 | 状态 | 说明 / 边界 |
|---|---|---|
| VS Code 扩展壳 | ◐ 代码与测试完成 | `extensions/vscode/` 已拆出 `client.js`，用假 app-server 覆盖 initialize/session/task/审批/关闭，`npm test` 通过；未上架 Marketplace、未入真实 VSCode 宿主实机验收 |
| 真实 Zed GUI 验收 | ○ 未完成 | 当前执行环境无图形桌面与 Zed，仅保留协议单测、独立 JSON-RPC 客户端联调及 `examples/acp` 接入说明；不伪造截图 |
| ACP config options / 客户端 fs/terminal 代理 / `session/list|delete|resume` | ○ 未纳入本轮声明能力 | v1.45.0 已补会话管理、配置项与客户端读取代理；terminal 代理仍不实现 |
| macOS / Linux 原生桌面壳 | ○ 评估后不做 | TUI 覆盖终端，PWA 覆盖浏览器与安装场景，当前不是瓶颈；不新增维护面 |

## 当前优先级

| 优先级 | 事项 | 状态 |
|---|---|---|
| P0 | Phase 3 自托管任务云：移动端详情与审批、远程运行环境串联 | ● v1.44.0 完成代码与线上界面验收；v1.47.0 完成真实 SSH 长任务 + 移动端浏览器两次审批端到端（`web/e2e/remote_task_e2e.py`） |
| P1 | TUI 多任务切换、会话重命名、审批完整 diff 预览、子智能体树视图、语法高亮 | ● v1.44.0 完成 |
| P1 | 真实仓库任务评测与代码审查工作流 | ● v1.44.0 完成（13 场景 + 4 条审查 API） |
| P2 | ACP 会话管理 / config options / 客户端 fs 读取代理 | ● v1.45.0 完成（见 Phase 2C） |
| P2 | 编辑器深化（真实 Zed GUI 核心链路已实机通过；VSCode 真实宿主验收与 VSIX；ACP systemPrompt） | ● v1.45.0 真实 Zed 冒烟，v1.47.0 完成 ACP systemPrompt append、VSCode 真实宿主与 VSIX；terminal/fs 写入代理不做，Marketplace 发布需外部账号 |
| P2 | macOS / Linux 原生桌面壳 | ○ 评估后不做 |

## v1.45.0 验证与发布实收

- 服务端 `go test ./... -count=1`、`go test -race ./internal/acpserver -count=1`、`go vet ./...`、`go run ./cmd/openapi -check` 全部通过；新增 `sessions_test.go`（105 条会话三页游标、cwd 过滤、初始配置项、resume 无回放与错误码、`config_option_update`、删除与 fs 读取代理）与 `agent_sessions_page_test.go`。
- 前端 `typecheck / lint / build`、Windows 桌面独立模块测试与 `GOOS=windows GOARCH=amd64` 交叉构建、VSCode 扩展 `npm test` 通过。
- 真实 Zed v1.33.0 实机冒烟（Xvfb 软件渲染 + 本地 Badseed v1.45.0 + 本地假模型）：自定义 Badseed Agent 入口、新建线程、模型/推理配置项展示与推理档位切换到「高」、prompt 收发通过；截图 `docs/assets/screenshots/zed-acp-v1.45.0.png`。`session/list|delete|resume` 与 fs 读取代理由协议测试与独立 JSON-RPC 客户端冒烟覆盖，未在 Zed 界面逐项点击。
- 线上 `https://bs.badhope.top` 与 `https://dev.badhope.top` 的 `/api/health` 均为 `1.45.0`（`ok=true`、`sandbox=bwrap`、`resources=cgroup-v2`）；生产唯一 release `/opt/badseed-v2/releases/20261231-111134`，发布包 sha256 `45d89df3b892f7a657dd0357d95412ff979ac79bee6a4dbb3071101ec79c3671`；OpenAPI `1.45.0`（353 paths / 429 operations），线上入口 `assets/index-MbOm_w_R.js` sha256 与本地构建一致（`6fe1071d…`）。

## v1.44.0 验证与发布实收

- `go test ./... -count=1`、`go vet ./...`、新增关键测试 `-race`、`go run ./cmd/openapi -check`、前端 `typecheck / lint / build`、Windows 桌面独立模块测试与交叉构建、VSCode 扩展 `npm test` 全部通过。
- 线上 `https://bs.badhope.top` 与 `https://dev.badhope.top` 均为 `1.44.0`（`ok=true`、`sandbox=bwrap`、`resources=cgroup-v2`）；生产唯一 release `/opt/badseed-v2/releases/20261231-100612`，发布包 sha256 `9fdc22d548c028ef532c8d56a484b4e9e86f3138c5cef82d33ec1b2d22c3d863`；入口 JS/CSS 哈希与本地构建一致。
- 真实登录会话验收桌面/移动首页、设置、任务中心、真实失败与已完成任务详情抽屉、代码审查预检（线上真实任务返回 200，展示高风险与 findings）；截图 `docs/assets/screenshots/tasks-desktop.png`、`task-detail-desktop.png`、`task-detail-mobile.png`、`task-review-desktop.png`，无 pageerror、无横向溢出；账号邮箱已隐藏。验收中发现并修复移动端概览网格截断（`grid-auto-rows: max-content`）。

## v1.47.0 剩余工作一次性收口（2026-12-31）

- **剩余清单权威文档**：新增 [`docs/REMAINING-WORK-PLAN.zh-CN.md`](REMAINING-WORK-PLAN.zh-CN.md)，汇总 Codex/ZCode 计划、README 路线图、维护审计与部署/文档站边界中尚未完成或需收口的全部项目，逐项给出设计、验收标准与结果。
- **ACP systemPrompt append**：`sessionCapabilities.systemPrompt` 声明；`session/new/load/resume` 解析 `append` 文本块（≤8000 字），`override`/非文本/空白/超长返回 `-32602` 且不创建服务端会话；任务请求带 `extra_system_prompt`，服务端持久化并在内置/角色提示后追加为系统级额外指令；新增 `systemprompt_test.go` 与 `agent_extra_prompt_test.go`。
- **移动远控配对持久化**：新增 `store.RemotePairing` 与 `remote_pairings` SQLite 表；配对创建、审批、拒绝、查询走持久化，过期清理、断开删除与重启保留均有测试（`remote_pairing_persist_test.go`），消除 v1.42.0「重启失效」边界。
- **教学场景工作流模板**：`workflow_templates.go` 新增 `lesson-plan`（备课与教案）、`exam-review`（试卷讲评）、`mistake-coach`（错题巩固教练）、`class-analysis`（班级成绩分析）4 个 `teaching` 分类模板，前端 Workflows 分类与筛选同步；模板目录校验测试通过。
- **真实 SSH 长任务 + 移动审批 E2E**：新增 `web/e2e/remote_task_e2e.py` 并增强 `mock_upstream.py` 流式/非流式 tool_calls 脚本；实测 409 主机指纹探测 → 保存连接 → 绑定项目 → `runtime=remote` 任务 → 390×844 移动端任务中心两次「允许执行」→ 远程文件内容核验通过。同时暴露并修复真实缺陷：`argStr` 的 `TrimSpace` 会裁剪 `write/edit/apply_patch/remote write` 文件内容首尾空白，新增 `argRawStr` 保留原始内容并补回归测试；远程审批摘要与说明文案改为可读、避免误写成 Git 推送。
- **VSCode 扩展真实宿主验收**：新增 `extensions/vscode/test/host-suite.js` 与 `test/run-host-test.sh`，在真实 VSCode 1.151.1（Linux x64、Xvfb）扩展宿主内激活并走通连接、会话列表、新建任务、通知审批、`task.approve`、断开；`@vscode/vsce` 打包 v0.2.0 VSIX 并验证 `code --install-extension` 安装成功。Marketplace 发布需外部发布者账号，不在本轮冒充完成。
- **部署脚本与离线文档站**：新增 `deploy/badseed-v2.service`、`deploy/install.sh`（systemd / docker / docs 三模式）、`deploy/build_docs_site.py`（生成 `docs-site/` 静态站）；`deploy/nginx.badseed.conf` 增加 `/docs/` 静态 alias；本轮在无 systemd/docker 的云主机上验证脚本语法、docs 模式生成产物与 nginx 配置语法，真实 systemd/docker 安装仍需在目标主机运行（文档已注明）。
- **版本/基线与发布**：版本升至 `1.47.0`，OpenAPI 重新生成，黄金评测基线刷新为 1.47.0；详见本文件发布记录与 `docs/CHANGELOG.zh-CN.md`。

## 不做什么

- 不做多租户大型企业云与计费平台以外的企业功能堆叠；
- 不为了“看起来像 Codex”复制其界面或把 Web 工作台删掉；
- 不让 TUI 绕过审批、沙箱和审计，也不在客户端保存服务端密钥；
- 不把评测写成营销数字，不用静态截图代替真实终端测试。
## 复用清单

- 终端 UI：`github.com/charmbracelet/bubbletea`、`bubbles`、`lipgloss`（TUI）；`xterm.js`（Web 终端，已存在）；
- 任务与协议：`server/sdk/badseed`、`server/internal/appserver`、`server/internal/acpserver`、`github.com/coder/acp-go-sdk` v0.20.0（ACP）、任务 SSE `badseed.sse.v1`、OpenAPI 3.1 单源；
- 远程执行：`internal/remote`（SSH / Docker / WSL / 本机 Docker Engine API）、项目绑定与同步清单；
- 变更复核：`/api/agent/tasks/{id}/changes`、`/review`、`/versions`、工作树与快照；
- 评测与测试：`internal/agenteval`、`web/e2e/mock_upstream.py`、`web/e2e/local_e2e.py`、Playwright。