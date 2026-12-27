# Badseed 对标 Codex 路线（v1.27.0）

更新时间：2026-12-28  
基线版本：v1.27.0  
目标：把 Badseed 从“带智能体的自托管个人 AI 工作台”推进到“和 Codex 同级可用的工程智能体”，同时保留自托管、BYOK、国产模型与全场景优势。

## 先说结论

不追求把 Badseed 做成 Codex 的复制品，也不以代码行数或功能清单长度论高低。对个人和小团队来说，“达到 Codex 的程度”拆成五件具体的事：

1. 终端里可以连续干活，不必每次回到网页；
2. 编辑器 / IDE 能直接调用同一套任务与权限；
3. 任务能在云端或远程环境持续运行，换设备也能接着看、接着批；
4. 代码理解、修改、验证、审查形成闭环，且结果可核验；
5. 模型、工具、插件可以自由替换，不被单一厂商锁死。

截至 v1.27.0，第 1 件已经具备完整核心交互（流式任务、审批、`@` 文件补全、输入排队、会话搜索与改动复核）；第 2–4 件仍与 Codex 有明显差距。下面的对照表用于排优先级，不用来凑功能数。

## 能力对照矩阵

状态：● 已可用且经实测，◐ 部分具备，○ 尚未具备。

| 维度 | Codex 当前形态 | Badseed v1.27.0 | 判断与下一步 |
|---|---|---|---|
| 终端交互 | Rust CLI/TUI，流式输出、审批、斜杠命令、会话恢复、模型切换 | `badseed-cli tui`：Bubble Tea 全屏终端工作台；流式任务与工具步骤、审批确认条 `y/n`、斜杠命令（`/help /model /mode /reasoning /goal /offline /project /files /new /sessions /resume /queue /diff /review /status /clear /cancel /quit`）、Tab 补全、历史输入、`PgUp/PgDn` 滚动；v1.27.0 新增 `@` 工作区文件补全、运行中输入排队自动续跑、会话关键词搜索/按标题恢复、`/review` 逐文件改动复核（接受/二次确认拒绝）；复用 Go SDK 与任务 SSE | ● Codex CLI 常用路径已对齐；后续补语法高亮、子智能体树视图、多任务切换与审批完整 diff 预览 |
| IDE / 协议接入 | IDE 扩展、MCP / app-server、多客户端共享会话 | 已有 `badseed-cli app-server`（stdio JSON-RPC `badseed.app-server.v1`，复用 SDK 与 SSE）；尚无 IDE 扩展与 ACP 适配 | ◐ Phase 2B 优先：以 ACP / app-server 对接 Zed、VS Code，不重写业务循环 |
| 桌面端 | macOS 原生应用、Windows 应用，系统级集成 | Web/PWA 全功能；Windows 轻客户端 v1.0.3（WebView2、托盘、全局热键、未读、自启）；TUI 覆盖 macOS/Linux 终端 | ◐ Windows 已可用；macOS / Linux 原生桌面未做，先让 TUI + PWA 覆盖 |
| 远程 / 托管执行 | Codex Cloud 托管沙箱、并行任务、网页与移动端查看与审批 | 自托管单机；SSH / Docker / WSL 远程工作区与交互 PTY；工作流、任务队列与断点续跑；无跨设备托管任务云 | ○ Phase 3：基于现有任务队列 + 远程运行环境做“自托管任务云”，不另造执行器 |
| 代码理解与修改 | 代码库索引、语义检索、LSP、多文件补丁、测试验证 | tree-sitter 增量索引、混合语义搜索、repomap、LSP 全套、`apply_patch`、快照与逐 hunk 复核、工作树；Python/Go/TS 等实测 | ● 核心能力在；继续补更深的多文件重构编排与更多语言服务器的一键安装 |
| 并行与长程任务 | 多智能体、worktree、后台任务、goal 验收 | 并行子智能体与后台任务、任务树与独立预算、工作树、`goal` 目标模式与独立验收员 | ● 后端已齐；TUI 后续补子任务视图与切换 |
| 浏览器与电脑操作 | 内置浏览器、截图验收、云端浏览器 | 内置官方 Playwright MCP 浏览器（导航 / 点击 / 输入 / 快照 / 截图），截图落 `browser-output/`；无桌面级 CUA | ◐ 网页验收已可用；桌面级 computer use 暂不做 |
| 模型与成本 | 绑定 OpenAI 模型与订阅 | 任意 OpenAI 兼容端点、BYOK、国产模型预设、平台通道、图片/实时语音、自动路由、Token/费用预算 | ● Badseed 优势；保持不绑定单一模型 |
| 工作台与场景 | 偏纯编程与代码仓库 | 代码、资料库、笔记、记忆、工作流、自动化、改试卷、多模型对比、资金计费、运营后台 | ● Badseed 差异优势；不与 Codex 比纯编程入口的极简 |
| 质量与评测 | 大规模 SWE 基准与内部评测、代码审查 | `badseed-ops eval` 9 个确定性场景（通过率 9/9）、本地假模型全链路 E2E、视觉基线、`go test ./...`、`go vet`、race 关键包 | ◐ Phase 4：补真实仓库任务基准、代码审查子智能体流程与回归集 |
| 生态与社区 | 官方插件、IDE 扩展、社区与云服务 | MIT 开源、三端仓库、MCP 客户端/服务端、Agent Plugins 1.0、Skills、工作流模板；社区规模小 | ◐ 先做 ACP / MCP 等开放接入，再逐步补目录与示例 |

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

## Phase 2B（下一步，未开始）：IDE / ACP 适配

原则：复用 `app-server` 与 Go SDK，不复制 Agent 循环；不为每个编辑器写一套独立后端。

- ACP（Agent Client Protocol）适配层：在 `internal/appserver` 旁新增 ACP stdio 入口，映射会话、任务、审批、取消、文件改动通知，优先对接支持 ACP 的编辑器与 Zed；VS Code 走 MCP / 扩展壳。
- 编辑器上下文：把当前文件/选区/诊断作为任务上下文传入（复用工作区文件与 LSP API），编辑器内直接展示审批与结果；不另存一份工作区。
- TUI 继续深化：多任务切换、审批时完整 diff 预览、子智能体树视图、语法高亮。

验收口径：在 Zed 或 VS Code 中安装接入后，能新建/恢复会话、流式看到工具步骤、在编辑器内完成一次审批并看到改动；`go test ./...`、`go vet ./...` 与现有 app-server 测试全过。

## Phase 3（未开始）：自托管任务云（对标 Codex Cloud 的核心体验）

目标不是复制 Codex 的托管基础设施，而是让自托管实例也能“提交后关机走人，换设备接着看”。

- 复用现有持久任务队列、断点续跑、工作流调度、任务中心与通知，不新建第二套执行器。
- 服务端任务调度：提交时选择本机/远程 SSH/Docker/WSL 运行环境（复用 `remote` 连接与项目绑定），任务独立分支/worktree，完成后产出 diff 与测试报告。
- 移动端 / Web 任务详情：状态、步骤日志、token/费用、审批入口、产物与变更逐文件复核；离线或网络切换后能继续查看与审批。
- 安全边界：远程执行继续走既有主机指纹、凭据加密、确认式推送与审计；不允许客户端绕过审批。

验收口径：提交任务后关闭客户端，任务在远程环境继续执行并落结果；手机端登录可查看进度、审批一次工具调用、查看 diff；断点恢复后不重复执行已完成工具调用。

## Phase 4（未开始）：质量基准、代码审查与生态

- 评测：在现有 9 个确定性场景外补真实仓库任务基准（修复 bug、补测试、拆分文件、跨文件重命名），记录通过率、工具成功率、轮数与费用；不伪造跑分，结果写入 `docs/eval/` 并随版本对比。
- 代码审查：把 review 做成可复用工作流（PR diff → 风险分级 → 逐文件评论 → 建议补丁），复用 `git` 工具与任务 diff 复核；不替代人工合并决定。
- 生态：公开 ACP/app-server 接入示例、插件目录与模板扩充；继续只依赖公开标准（MCP、ACP、Agent Plugins、Agent Skills），不自造私有 UI DSL。
- 工程门禁：`badseed-cli` 新命令纳入假服务测试与 CLI 冒烟；Windows 桌面端继续独立版本线，不与服务端版本混用。

## 不做什么

- 不做多租户大型企业云与计费平台以外的企业功能堆叠；
- 不为了“看起来像 Codex”复制其界面或把 Web 工作台删掉；
- 不让 TUI 绕过审批、沙箱和审计，也不在客户端保存服务端密钥；
- 不把评测写成营销数字，不用静态截图代替真实终端测试。

## 当前优先级

| 优先级 | 事项 | 理由 |
|---|---|---|
| P0 | Phase 2B ACP 适配 + 编辑器上下文 | 直接补齐“编辑器里干活”的缺口，且可复用现有 API |
| P0 | Phase 3 任务详情移动端审批与远程执行串联 | 把已有远程工作区、任务队列、通知串成 Codex Cloud 式体验 |
| P1 | TUI 多任务切换、审批 diff 预览、子智能体树视图、语法高亮 | 日常高频，继续打磨终端体验 |
| P1 | 真实仓库任务评测与代码审查工作流 | 用于判断升级是否真的更强，防止自说自话 |
| P2 | macOS / Linux 原生桌面壳 | TUI 与 PWA 已覆盖主要场景，非当前瓶颈 |

## 复用清单

- 终端 UI：`github.com/charmbracelet/bubbletea`、`bubbles`、`lipgloss`（TUI）；`xterm.js`（Web 终端，已存在）；
- 任务与协议：`server/sdk/badseed`、`server/internal/appserver`、任务 SSE `badseed.sse.v1`、OpenAPI 3.1 单源；
- 远程执行：`internal/remote`（SSH / Docker / WSL / 本机 Docker Engine API）、项目绑定与同步清单；
- 变更复核：`/api/agent/tasks/{id}/changes`、`/review`、`/versions`、工作树与快照；
- 评测与测试：`internal/agenteval`、`web/e2e/mock_upstream.py`、`web/e2e/local_e2e.py`、Playwright。