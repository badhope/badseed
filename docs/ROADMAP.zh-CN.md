# Badseed 自身补全路线图

更新时间：2026-12-28
基线版本：`v1.28.0`
范围：先补全 Badseed 本体能力；**远程连接 / SSH 工作区后置到 M9，本轮不做**。  
对标：Codex CLI、ZCode、OpenCode、Claude Code、ChatGPT / 豆包个人助手；按“轻量个人 AI 工作台”定位取舍，不照搬大项目体量。当前对标差距与分阶段路线以 `docs/CODEX-PARITY-PLAN.zh-CN.md` 与 `docs/ZCODE-PARITY-PLAN.zh-CN.md` 为准。

## 进展记录

- 2026-12-28：v1.28.0 ACP 编辑器适配（Codex 对标 Phase 2B）：新增 `server/internal/acpserver` 与 `badseed-cli acp` 子命令，基于 `github.com/coder/acp-go-sdk` v0.20.0 通过 stdio ACP 把 Badseed 会话/任务/审批/权限模式接入编辑器；支持 `session/new|load|prompt|set_mode|close|cancel`，编辑器上下文 `text / resource_link / resource` 转换与 24000 字预算、工具事件映射（kind/status/rawInput/rawOutput/locations）、`session/request_permission` 审批、取消任务、历史回放、SSE 断流轮询回退与纯 stdout 约定；复用现有 Go SDK/HTTP/SSE，不新增服务端路由。验证：`go test -race ./internal/acpserver`、CLI 测试与全量 `go test ./... -count=1`、`go vet ./...` 通过；本地真实 Badseed + 假上游模型 + 独立 JSON-RPC 客户端完成 `initialize → session/new → session/prompt`、`write` 审批放行与项目工作区回读、`session/load` 回放，退出码 0 且 stderr 为空；新增 `docs/ACP.zh-CN.md` 与 README/PRD/CODEX 路线/OpenAPI 1.28.0 更新。 提交 `8a351b3` 三端 main 同步，生产 release `/opt/badseed-v2/releases/20261228-135230`（包 sha256 `3ce8cee3…f686ae`），主备 health 与远端 CLI 均 `1.28.0`（远端 CLI sha256 `368a47fa…1b4ea` 与 SHA256SUMS 一致、帮助含 `acp`），入口资源哈希与 OpenAPI `338 路径 / 412 操作` 校验通过，未写生产测试数据。
- 2026-12-28：v1.27.0 TUI 进阶（Codex 对标 Phase 2A）：新增 `@` 工作区文件/目录补全（`ListWorkspaceFiles`，过滤内置技能与主工作区项目代管目录、忽略邮箱 `@`）、`/files [关键词]`、运行中输入排队（排队条、`done` 后自动续跑、失败/取消保留、`/queue [send|clear]`、终态到收尾之间保持 running 防串台）、会话关键词搜索与按标题/前缀恢复（`SearchSessions`，歧义/越界明确报错）、`/review [任务 ID]` 全屏逐文件改动复核（接受、二次确认拒绝并还原、切换/滚动/退出，复用 `GetTaskChanges / ReviewTaskChanges`）；单测覆盖 60×18–120×36 布局与全流程，真实本地慢速假模型 + tmux 验证补全/排队续跑/搜索恢复，本地复核联调验证 `/review` 界面与接受切换；新增截图 `cli-tui-files.png`、`cli-tui-review.png`；文档更新 PRD/README/`CODEX-PARITY-PLAN`（Phase 2B IDE/ACP 为下一步）。提交 `df22180` 三端 main 已同步，生产 release `/opt/badseed-v2/releases/20261228-022443`（包 sha256 `c2101b70…a6b6`），主备 health/远端 CLI 均 `1.27.0`，入口资源与 OpenAPI 338 路径校验通过，未写生产测试数据。
- 2026-12-28：v1.26.0 交互式终端工作台 `badseed-cli tui`（Codex 对标 Phase 1）：基于 Bubble Tea / Bubbles / Lip Gloss 实现全屏终端工作台，复用 Go SDK 与任务 SSE，支持流式任务与工具步骤、审批 `y/n`、live_text、diff 着色、斜杠命令面板（`/help /model /mode /reasoning /goal /offline /project /new /sessions /resume /diff /status /clear /cancel /quit`）、Tab 补全、历史输入、PgUp/PgDn 滚动、会话恢复与项目/模型切换；SDK 补齐 `CreateTaskInput` 字段与 `ListModels / ListProjects / GetSessionDetail`，修复 `run --project` 丢弃与错误文案重复前缀；单测覆盖 60×18–120×36 布局、流式/审批/命令/恢复，真实本地服务 + 伪终端完成全流程与截图（`docs/assets/screenshots/cli-tui.png`、`cli-tui-palette.png`）；新增 `docs/CODEX-PARITY-PLAN.zh-CN.md` 记录差距矩阵与 Phase 2–4（IDE/ACP、自托管任务云、评测与生态）。提交 `2dbd7fd` 三端 main 已同步，生产 release `/opt/badseed-v2/releases/20261228-020628`（包 sha256 `bc4c9b2a…92146`），主备 health 与远端 CLI 均 `1.26.0`，入口资源与 OpenAPI 338 路径校验通过。
- 2026-12-28：Badseed Desktop Windows v1.0.3：网络/TLS 错误中文友好翻译（连接拒绝/超时/DNS/证书/代理/不可达/重置）；托盘「关于 Badseed Desktop…」显示版本、WebView2 与数据目录；标题使用紧凑截断标签；`--ui-smoke` 改为最小化启动并模拟打开窗口，在真实 Windows 强制验证离线错误可见 → 自动重试 → `/badseed` 子路径连接，新增 `offline_error_seen`/`auto_retry` 字段并断言；run `52145832740` 1m18s 全绿（WebView2 158.0.4370.61，三项均 true），CI 构建 EXE 直接发布（9,011,712 字节，sha256 `1e4a50e2…210df`），三端同步；服务端仍为 v1.25.2。
- 2026-12-28：Badseed Desktop Windows v1.0.2：修复子路径部署未读通知请求根路径的问题（`badseedRuntimeInfo` 查询站点根地址），宿主 30s 触发轮询避免隐藏窗口定时器节流；窗口客户区最小 720×480（外框 760×540）且位置记忆阈值统一；`--minimized` 自启离线后打开窗口自动重试；托盘当前服务器 ✓/直接唤出/长地址压缩；CI `--ui-smoke` 改走 `/badseed` 子路径并断言，run `52144467299` 1m15s 全绿（WebView2 158.0.4370.61，`offline_fallback=true`，url `/badseed/`），CI 构建 EXE 直接发布（9,006,080 字节，sha256 `e69ca07f…af513`），三端同步；服务端仍为 v1.25.2。
- 2026-12-28：Badseed Desktop Windows v1.0.1 细节打磨与异常恢复：修复 `Ctrl+Alt+B` 在窗口被遮挡时误隐藏（现前台隐藏/遮挡前置），启动增加 5 秒健康预检与离线回退到连接页错误提示，切换服务器前确认防丢未保存内容，托盘未读在退出登录/401 后清零；连接页焦点环/44px 点击区/WCAG AA 对比度/浏览器打开失败反馈/初始错误态；Ctrl/⌘/Shift 与中键点击站外链接交给系统浏览器；单实例前置授权与 AppUserModelID；CI `--ui-smoke` 升级为离线回退+连接全链路，run `52141160715` 全绿（WebView2 158.0.4370.61，`offline_fallback=true`），CI 构建 EXE 直接发布（8,995,328 字节，sha256 `10dc1f5a…56665`），三端同步；服务端仍为 v1.25.2。
- 2026-12-27：Badseed Desktop Windows v1.0.0 完成：`desktop/windows/` 独立 Go 模块 + 系统 WebView2 轻客户端（约 8.6 MB 单 EXE，不捆绑 Chromium、不复制业务），含 Nocturne Seed 本地连接页、`/api/health` 校验、多服务器最近连接、托盘与关闭最小化、`Ctrl+Alt+B` 全局热键、未读托盘气泡、窗口位置记忆、单实例、开机自启、站外链接系统浏览器、更新检查、`--self-check` / `--ui-smoke`；三端提交并通过 GitHub Actions `windows-latest` 真实构建 + WebView2 连接全链路冒烟（WebView2 158.0.4370.61）。
- 2026-12-27：v1.25.2 全站逐页点击巡检修复：移动端共享会话顶栏/底部导航遮挡/多模型对比页高度与工具栏重排，工作区产物过滤内置技能与 usage 中文摘要，浅色主题对话/对比/改试卷/说明文字对比度，原生复选框与弹窗徽标主题化，管理后台实装退款记录/部分退款/余额调整主题弹窗并补 favicon；不改接口与数据结构。
- 2026-12-27：v1.25.1 对话顶部「种子线」（含存为笔记/分享/导出动作）改为默认折叠单行，点「展开」才显示统计与动作并记住选择；工作区种子线也可折叠，默认保持展开。
- 2026-12-24：M1-1 内置官方 Playwright MCP 浏览器已完成并上线（v1.4.1），真实沙箱任务验证通过。
- 2026-12-24：M1-6 命令策略脚本正文静态预检已完成（v1.4.2），复用既有 shell AST 与策略优先级，审计事件同步记录命中明细。 同时修复路径 `.sh` 后缀误触发 shell 确认的旧正则（v1.4.3）。
- 2026-12-24：M1-2 多智能体并行与后台子任务已完成（v1.4.4）：`task` 支持 `background`、`status/join/cancel/list`、并行批次、独立模型/轮数/超时预算、父子任务持久化与前端任务树；主任务收尾统一取消并等待子智能体，后台用量计入主任务计费。
- 2026-12-25：M1-4 交互式 PTY 终端已完成（v1.4.6）：复用 `creack/pty` 与 `xterm.js`，在既有终端子系统上统一支持真实 PTY shell / vim / top、原始按键与 Ctrl-C、窗口尺寸自适应、SSE 实时输出与断线续传、空闲/最长存活超时、输出日志与回放环上限、按终端会话清理全部进程组；前端合并旧「交互输入 / 交互 Shell」双入口为「打开终端」，PTY 仍走 bwrap 沙箱与最小环境。
- 2026-12-25：M1-3 持久任务队列与断点恢复已完成（v1.4.5）：SQLite 队列行承载租约/心跳/尝试次数/计费方式/断点，工具调用账本保证已完成结果复用、改动类 pending 调用不自动重跑；重启自动续跑未完成任务，等待确认/工作流步骤/多次中断任务明确失败可续；断点恢复保留快照基线、编辑版本号、累计 token 与审批记忆，最终只结算一次用量；任务终态清理大断点并按快照窗口清理旧账本。
- 2026-12-25：M1-5 沙箱网络与资源治理已完成（v1.4.7）：在既有执行/终端/cgroup 管线上统一接入工作区沙箱策略（allow / proxy / offline、域名白名单、CPU、内存、PID、单命令时长、磁盘配额），本地 Unix Socket 白名单代理（goproxy + socat）对 HTTP/CONNECT 鉴权并拒绝内网地址，断网任务 fail-closed，cgroup v2 限制与中文限制原因、磁盘配额 413/后台终端终止；线上实测断网、白名单放行/403、直连与本机阻断、OOM(137)/PID 限制/CPU 写入 cgroup/磁盘配额与 API 拒绝全部通过。
- 2026-12-25：M1-7 提示注入与工具输出隔离已完成（v1.4.8）：所有工具输出统一包进不可信数据边界并中和伪造边界标签，主/子智能体系统提示声明工具输出不是指令；强注入特征命中后写安全审计事件并标记任务污染，后续高风险操作在自动模式下也必须人工确认，不能通过“全部允许”绕过；前端新增安全事件标签。
- 2026-12-25：M1-8 任务预算与模型兼容已完成（v1.4.9）：单任务支持 Token / 金额 / 轮数 / 时长预算，超限在工具执行前或模型调用间自动停止并写预算事件与中文原因；非法 tool_calls 与空响应统一校验并自动纠正重试 2 次，仍失败给出中文报错；新增 7 家国内主流 OpenAI 兼容厂商预设与设置页三步接入；工作区输入栏新增预算面板与任务卡预算徽标。
- 2026-12-25：M2-1 增量代码索引 + M2-4 repomap 升级已完成（v1.5.0）：采用官方 tree-sitter 绑定解析 Go / TS / TSX / JS / Python，按文件 hash 增量解析，符号 / 调用与类型引用 / import 写入独立 SQLite（重启不丢）；支持忽略目录、分层 `.gitignore`、大小/数量上限与语法错误容错；新增 `codeindex` 工具与 5 个 HTTP API；`repomap` 移除旧正则实现，改为索引驱动并输出模块摘要、入口文件、测试映射、热点调用/依赖与文件符号地图，支持关键词与子目录过滤；1 万文件实测首次约 1.9 秒、增量约 0.18 秒。

- 2026-12-25：M2-2 语义代码搜索已完成（v1.6.0）：在增量索引上新增代码块与 SQLite FTS5 全文索引，自实现中英文分词（camelCase/snake_case/路径 + 中文单字/二元组），关键词检索完全本地；新增 `codeindex search`（自然语言/关键词，结果带文件、行号、符号与片段）与 `embed`（用户自带 OpenAI 兼容 `/embeddings` 分批生成向量）；用户级 BYOK 设置默认关闭，开启后做关键词 + 向量混合检索，关闭、未生成向量或上游失败自动退回关键词；旧索引首次打开自动补建代码块；前端设置页新增「代码语义搜索」区；1 万文件首次索引约 3.5 秒、增量约 0.17 秒。

- 2026-12-25：M2-5 多项目工作区已完成（v1.8.0）：复用既有 `projects` 表与 `workspace.Root`，新项目自动拥有 `projects/<项目ID>` 独立工作目录（旧项目保持共享主工作区兼容），`agent_tasks.workdir` 持久化项目绑定；文件、终端、Git、策略、hooks、插件、沙箱、LSP、工作区技能、代码索引、快照 diff/回滚/版本与站点发布全部按项目根隔离（`project_id` 参数优先、同源 Cookie 兜底，未归属项目拒绝）；并行工作树与最近主任务回滚按项目目录隔离；删除项目遇到运行中任务或用户文件会拒绝并保留产物；前端新增项目工作区切换器与当前工作目录提示，切换时清理旧产物/预览并防止过期响应覆盖；双项目并行任务、同线程续写、隔离与站点前缀测试全部通过。
- 2026-12-25：M2-3 LSP 能力补齐已完成（v1.7.0）：在既有 `internal/lsp` 客户端和 `.badseed/lsp.json` 上新增 workspace/symbol、documentSymbol、rename、codeAction 与批量 references，codeAction 支持 resolve、executeCommand 与反向 workspace/applyEdit，落盘前做工作区边界与回滚保护；诊断增加文件级缓存并支持强制刷新；无 LSP 时符号/大纲复用 `codeindex` 回退；`format` 优先 LSP edits；6 类语言服务器目录与安装指引接入 API 和助手页配置向导（含一键安装入口）；写类 LSP 操作纳入审批、Plan 只读、提示注入确认与断点恢复保护；真实 gopls / typescript-language-server 验证 Go/TS 跨文件重命名与代码操作。
- 2026-12-25：M2-6 Git 与协作闭环已完成（v1.9.0）：在既有 Git 沙箱管线与仓库面板上新增 `fetch`（--prune）、`pull`（仅 --ff-only 快进，分叉明确提示）、`push`（普通推送，绝不 force；API 需 `confirm=true`，Agent 在自动/确认/策略放行/全部允许下都强制人工确认且不能记住允许）、`branch_diff`（merge-base 三点对比：领先/落后、提交、文件统计与差异）与确定性 PR/MR 草稿生成；`git_read` / `git_write` 与内置 Git 工作流技能同步扩展；远程 URL 自动剥离凭据并识别 GitHub / GitLab / Gitee / GitCode，连接器优先 `gh` / `glab` CLI 登录态，回退环境变量令牌 API（GH_TOKEN、GITLAB_TOKEN、GITEE_TOKEN、GITCODE_TOKEN 等），不在服务端保存或回显明文凭据，无凭据/非内置平台/断网策略下给出中文指引；HTTP 新增 `/api/workspace/git/remotes|compare|fetch|pull|push|pr-draft|pr` 并沿用多项目工作区上下文；前端仓库面板新增远程与协作区（远程选择、同步、推送二次确认、分支对比、草稿编辑/复制/凭据状态与创建草稿入口）；本地 bare 仓库与四家 provider 假服务/CLI 测试全部通过。
- 2026-12-25：M2-7 文件与差异体验已完成（v1.10.0）：复用既有任务快照/差异/评论/版本体系，新增统一文件预览（大文本 256KB 截断、二进制十六进制摘要、图片尺寸与类型、流式 Range 下载）；任务改动支持 `GET /changes` 与 `POST /review` 按文件折叠、逐 hunk/整文件/批量接受与拒绝、SQLite 持久化接受状态、批量原子校验与 409 冲突提示；删除文件进入最近删除回收站并可恢复，同名冲突明确提示且不覆盖现有文件；前端产物面板新增最近删除区，任务卡升级多文件复核面板；工作区与 API 测试及真实浏览器桌面/390px 移动端 39 项冒烟全部通过。

- 2026-12-25：工作流 UI/UX 打磨已完成（v1.11.1）：复用现有 React 组件、弹窗、lucide 图标与 DAG API，不新增执行器或第二套交互状态——新增概览条（流程/运行中/待确认）、三套起步模板（周报生产线/审稿定稿/每日简报，重名自动编号）、可折叠变量与条件说明、未保存改动检测与切换模板/关闭二次确认、保存校验定位、吸底保存条（步数/并行度/同步状态）；运行入口支持 Cmd/Ctrl+Enter 与按输入 Schema 生成可编辑 JSON 示例，运行详情新增进度条、完成/跳过/失败统计、用时、步骤状态图标与等待确认高亮展开，最近运行显示完成步数；修正工作流页底部留白，390px 下保存条固定底部、触控按钮 ≥44px、编辑器打开保留顶部安全距离、系统更新提示避开保存条；前端 `tsc` 与构建通过，真实浏览器完成桌面与 390px 移动端验收。

- 2026-12-25：M3-1 工作流 DAG 已完成（v1.11.0）：在既有无状态工作流/任务内核/审批/通知/配额上扩展，条件用 `expr-lang/expr` 沙箱，输入/输出 Schema 用 `google/jsonschema-go`，不另建执行器；支持步骤依赖图、最大并行度、条件跳过、失败重试与间隔、单步超时、输入/输出 Schema、`{{steps.id.output}}` 引用、并行分支独立会话与失败隔离、审批等待在途分支、旧版顺序链兼容；前端新增 DAG 编辑器、依赖 chip、执行结构预览、跳过原因与尝试次数展示，桌面与 390px 移动端真实浏览器冒烟通过。

- 2026-12-25：M3-2 工作流触发器与调度已完成（v1.12.0）：在既有工作流 DAG/调度、`watches` 订阅监控与任务完成通知上扩展，不新增执行器或事件总线；增加每流程时区、中国法定工作日（内置 MIT `NateScarlet/holiday-cn` 2025–2026 官方节假日数据并识别调休，未覆盖年份回退周一至周五）、Webhook 入站（地址令牌 + HMAC-SHA256 时间窗、delivery 幂等、轮换、请求体/输入 Schema 校验）、RSS/网页监控触发与任务完成触发（排除工作流步骤防递归）；所有运行入口统一防重入并记录触发来源；前端工作流编辑器/卡片/运行详情完整接入。
- 2026-12-25：M3-3 工作流运行观测与恢复已完成（v1.13.0）：复用既有 `workflow_runs`、AgentTask、`agent_events` usage、`usage_logs` 与工作流前端，新增 `workflow_snapshot` 运行时快照、`workflow_step_logs` 尝试级独立日志、运行级/步骤级 Token 与费用聚合、`GET /api/workflow-runs/{id}/logs` 兼容日志、`POST /api/workflow-runs/{id}/retry` 失败分支重跑（沿用原快照并把已完成步骤标记 `reused` 不再重跑或重复计费）以及 `GET /api/workflow-runs` 历史筛选与 CSV 导出；前端补齐运行统计、步骤指标、执行日志、重跑入口与原运行链接、历史筛选/导出与 390px 适配。
- 2026-12-25：M3-4 工作流模板与导入导出已完成（v1.14.0）：在既有 DAG、调度、运行观测与 AgentTask 上扩展，复用 `normalizeWorkflowInput` / `normalizeWorkflowSteps` / `compileWorkflowSchema`（`google/jsonschema-go`）与 `createWorkflowForUser`，不另造执行器或校验器；内置 13 个模板（周报生产线、每日简报、审稿定稿、资料整理、定时备份检查、RSS 汇总、网页变更通知、会议纪要、内容选题策划、长文改写润色、邮件回复草拟、学习复习计划、代码变更审查），模板目录单源由 `GET /api/workflow-templates` 与 `/api/workflows` 的 `templates` 返回；`badseed.workflow/v1` JSON/YAML 导出（`GET /api/workflows/{id}/export`、`GET /api/workflow-templates/{key}/export`）不含 Webhook 密钥与订阅监控绑定；`POST /api/workflows/import` 严格解码、单文档校验、64 KB 上限，`dry_run` 预览规范化文档与重名提示，正式导入生成新 Webhook 凭据并清空本地监控绑定；未知字段、格式/版本错误、空内容、缺 prompt、非法 Schema、缺失依赖或循环依赖均 400 拒绝且不写库；前端升级为统一模板库（搜索、分类、套用、下载）、空态推荐模板、卡片导出面板与导入预览改名三步弹窗，并修复暂停/恢复定时覆盖触发器配置的问题；新增 `workflow_templates_test.go` 覆盖模板往返/API 运行/导入导出凭据隔离/14 类非法导入拒绝，`go vet`、全量 Go 测试、前端 `tsc`/构建与真实浏览器桌面/390px 验收通过。

- 2026-12-26：M4 记忆、知识与资料库已完成（v1.15.0）：新增共享 `internal/textindex` 分词/查询/向量编解码，主库 `knowledge_chunks` + SQLite FTS5 `knowledge_fts` + `knowledge_meta` 统一索引资料、笔记与活跃记忆；上传/OCR/重新解析/删除/改目录标签/笔记与记忆变更自动增量更新，支持 200–2000 字分块配置、全量重建、索引覆盖与向量状态显示；`GET/PUT /api/knowledge/index`、`POST /api/knowledge/index/rebuild`、`GET /api/knowledge/search`、`POST /api/knowledge/embed` 提供跨来源分组召回与融合排序，复用既有 `user_code_search_settings` BYOK embedding 配置与 `embedTextsOpenAI`，未配置或上游失败自动回退本地 FTS5 关键词+同义词检索；聊天资料库检索、附件可点击引用与 `kb_search` 工具统一接入，支持笔记/记忆引用跳转；记忆新增项目范围、置信度、来源会话/消息/文件、状态与 `memory_versions`，实现全局与项目记忆隔离（项目会话读取全局+当前项目，全局会话不读项目）、归档/恢复/回收站/永久删除、版本历史与恢复、重复合并建议、按范围清空；文件新增 `POST /api/files/bulk` 批量目录/标签/删除并支持选中最多 3 个文件带引用提问；文档服务与 Go 兜底补齐 HTML 抽取（PDF/DOCX/XLSX/PPTX/MD/HTML）；前端 Files/Memory/Chat 完成桌面与 390px 适配；`knowledge_memory_test.go`、`docs_service/test_server.py` 补测，`go vet`、全量 Go 测试（111 个测试文件 / 375 个 Test 函数）、前端 `tsc`/构建与真实浏览器桌面/390px 验收通过。
- 2026-12-26：M6 客户端、API 与前端体验已完成（v1.17.0）：在既有 Go SDK、HTTP API/SSE、docs_service 与 React/Vite 工程上融合扩展——`badseed-cli` 补齐 `resume/workspace/git/workflow/memory/models/completion/app-server` 与统一 `--json`/退出码；新增 `internal/apispec` 单源 OpenAPI 3.1 契约（`cmd/openapi` 扫描 `api.go` 生成 359 条路由清单与 `docs/openapi.json`，公开 `GET /api/openapi.json`，SSE 响应头 `X-Badseed-SSE-Schema: badseed.sse.v1`，写入鉴权/令牌作用域/错误/回调 HMAC 契约，路由一致性测试）；新增 `internal/appserver` 基于官方 Go SDK 的 stdio JSON-RPC 2.0 适配（`badseed.app-server.v1`，会话/任务/审批/续做/事件订阅）；前端 `styles.css` 按领域拆 10 个模块、`ExamGrader` 抽离 `examGrader/model.ts` 与纯函数、接入 ESLint 9/typescript-eslint/react-hooks/jsx-a11y/Prettier 并清零 lint 错误、`usePagedList` 分页接入文件/记忆/工作台会话、统一骨架/空态/错误重试、自定义焦点陷阱补最上层 Escape 与焦点归还、离线待发队列失败回队可重试；智能体新增 `generate_doc` 工具复用 docs_service 生成 docx/pptx/xlsx/pdf 工作区产物；117 个 Go 测试文件 / 390 个 Test 函数、前端 lint/typecheck/build、CLI 假服务全流程与真实浏览器 1440/390/768/844×390 验收通过。
- 2026-12-26：M5 插件、技能与 MCP 生态已完成（v1.16.0）：在既有 Agent Plugins 1.0 专项市场、MCP 客户端、工作区 Skills 与官方 MCP Go SDK 上扩展，不造新包格式或私有 UI DSL；新增 `.badseed/plugin-market.json` 目录源/安装记录与 `GET /api/plugin-market`、`POST/DELETE /api/plugin-market/sources`、`POST /api/plugin-market/install`，目录 JSON 支持名称/描述/作者/版本/兼容版本/分类/标签/截图/主页/download_url/checksum/可选 Ed25519 签名/权限，默认 `safehttp` 防 SSRF 并由 `BS_PLUGIN_MARKET_ALLOW_PRIVATE=1` 显式允许本地目录，删除目录源不卸载已安装插件；抽出 `plugin_package.go` 让本地导入与远程安装共用 ZIP/路径/大小/重复/manifest/SKILL.md/mcp.json 校验，远程强制校验 sha256 checksum 与可选 Ed25519 签名，`plugin.json` 新增 `permissions`（mcp/network/files/scripts）并与包内 mcp.json/脚本检测取并集，安装/升级权限变化未确认返回 409 权限明细并由前端弹确认框；新增 `config_schema` JSON Schema 支持与 `GET /api/plugin-configs`、`GET/PUT /api/plugin-configs/{name}`，设置页自动渲染可保存表单并用 `google/jsonschema-go` 校验，`mcp.json` 支持 `${config.key}` 占位符；Skills 新增 `.badseed/skills-state.json` 启停状态、`PUT /api/skills/{name}/state`、按项目覆盖、`POST /api/skills/import` 导入标准 SKILL.md，智能体/子智能体提示与 `skill` 工具过滤已停用技能，并内置 4 个角色模板；新增 `/api/mcp` 官方 SDK Streamable HTTP 无状态 MCP Server，复用 API 令牌与作用域（read/tasks/full 只读工具，full 才能 `workspace_write` 并记审计）；Files/Specialties/Assistants/Settings 桌面与 390px 适配；`plugin_market_mcp_test.go`、`agentplugin` 补测，`go vet`、全量 Go 测试（112 个测试文件 / 380 个 Test 函数）、前端 `tsc`/构建与真实浏览器桌面/390px 验收通过；提交与上线结果见交付记录。

## 0. 结论先行

Badseed 的核心链路已经完整：单二进制 Go 后端、React/PWA、对话与工作区智能体、bwrap 严格沙箱、bash AST 策略、MCP 官方 Go SDK、Skills / hooks / Python 插件、工作流、改试卷、记忆、资料库、PWA 离线、Go SDK、badseed-cli、备份恢复与线上运维都有真实实现，不是空壳。

和 Codex / ZCode 这类成熟项目相比，主要差距不在“有没有聊天框或工具”，而在以下 9 个方面：

1. **真实浏览器操作与视觉验收**：没有内置浏览器 / 截图 / 点击 / DOM 检查工具。
2. **长任务运行治理**：多智能体并行（v1.4.4）、持久队列/步骤级断点恢复（v1.4.5）、交互式 PTY 终端（v1.4.6）、沙箱网络/资源治理（v1.4.7）、提示注入/工具输出隔离（v1.4.8）与任务预算/模型兼容（v1.4.9）已补齐；仍缺更强提示注入隔离与子智能体级细粒度预算联动等。
3. **代码理解与 IDE 级能力**：增量代码索引、索引驱动 repomap（v1.5.0）、语义代码搜索（v1.6.0）与 LSP 全量能力（workspace symbols、documentSymbol、rename、codeAction、批量 references、诊断缓存与配置向导，v1.7.0）已补齐；仍缺远程工作区（后置 M9）与更深的多文件重构编排。
4. **工作流编排深度**：工作流 DAG（v1.11.0）、触发器与调度（v1.12.0）、运行观测恢复（v1.13.0）以及模板与导入导出生态（13 个内置模板、`badseed.workflow/v1` JSON/YAML 导入导出与严格 JSON Schema 校验，v1.14.0）已补齐；后续按真实使用反馈扩展模板与场景，不再缺核心编排能力。
5. **记忆与知识库检索**：SQLite FTS5 全文索引 + 可选 BYOK embedding 混合检索、同义词召回、索引生命周期、分块配置与重建、记忆归档/回收站/版本历史/来源/置信度/重复建议/项目隔离与带引用提问均已补齐（v1.15.0）；后续按真实资料规模继续打磨分块与重排策略。
6. **插件生态分发与治理**：远程目录源、安装/升级/卸载、checksum 与可选 Ed25519 签名校验、`mcp/network/files/scripts` 权限清单及变更确认、JSON Schema 配置表单、Skills 启停/项目覆盖/角色模板与 Badseed MCP Server 已补齐（v1.16.0）；插件自定义 UI 仍优先沿用公开 MCP UI 规范，不自造私有 DSL，后续按生态成熟度评估接入。
7. **安全与资源治理**：bwrap、命令策略与脚本正文预检（v1.4.2）、工作区网络白名单代理与 cgroup 资源配额（v1.4.7）、提示注入结构隔离与高风险确认（v1.4.8）及任务预算/模型兼容/国内厂商预设（v1.4.9）已补齐；子智能体 token 计入主任务预算并统一停止，仍缺更强提示注入隔离等。
8. **可观测性、评测与供应链**：指标在内存里、客户端事件是环形缓冲；缺 OTel/Prometheus、持久化错误、Agent 评测集、依赖扫描与 SBOM。
9. **客户端与协议完整性**：CLI 全命令、OpenAPI 3.1 契约、app-server、CSS 模块化与长列表分页已补齐（v1.17.0），交互式终端工作台 `badseed-cli tui` 与 Windows 桌面端已上线（v1.26.0 / Desktop v1.0.3）；后续按 `docs/CODEX-PARITY-PLAN.zh-CN.md` 补 IDE/ACP、自托管任务云与系统评测。

执行原则：

- 能复用成熟生态就不手写：MCP 官方 SDK、Agent Plugins 1.0、Agent Skills、LSP、Playwright/Chrome DevTools MCP、SQLite FTS5/sqlite-vec、OpenTelemetry、Prometheus、robfig/cron、tree-sitter、xterm.js、creack/pty 等。
- 每批都必须能独立发布：有测试、有验收口径、有文档、有线上验证，不做“只写半截框架”。
- 不追 Codex 的百万行代码量，不把个人工作台做成大型企业云；但影响“智能体能不能真正把活干完”的缺口优先补齐。

## 1. 当前基线与优势

| 维度 | 当前状态（v1.17.0） | 说明 |
|---|---|---|
| 形态 | Go 单二进制 + SQLite + React SPA + PWA | 单机部署轻，已有 Docker Compose / systemd / Nginx 模板 |
| 智能体 | 原生工具循环、Plan 只读、审批、目标验收员、8 种角色、read/write 子智能体 | 不能并行派发多个子智能体；子智能体同步阻塞 |
| 工具 | 文件读写/编辑/apply_patch、grep/glob、bash、terminal、git、websearch、webfetch、diagnose、lsp、format、generate_doc、repomap、skill、MCP | 浏览器、PTY、代码索引、文档生成已接入；Notebook 等按需扩展 |
| 工作区 | 每用户独立目录、bwrap 严格隔离、符号链接边界、快照/逐编辑版本/逐 hunk 回滚、worktree API、预览与站点发布；多项目独立目录与项目切换器（v1.8.0）；Git fetch/pull/push、分支对比、PR/MR 草稿与 provider 连接器（v1.9.0）；大文件/二进制/图片预览、多文件折叠复核与批量接受/拒绝、最近删除恢复（v1.10.0） | 多项目、Git 协作、文件与差异体验、网络策略、资源配额均已补齐 |
| 上下文 | 模型摘要压缩 + 确定性回退、cl100k/o200k tokenizer、usage 计费、BYOK 健康冷却 | 缺语义检索、代码库索引 |
| 扩展 | 官方 MCP Go SDK（stdio / streamable-http / sse）、LSP、Python 插件、hooks、Skills（启停/项目覆盖/标准 SKILL.md 导入/4 角色模板）、Agent Plugins 1.0 专项市场与远程目录（checksum/Ed25519 签名、权限清单与升级确认、JSON Schema 配置表单）、Badseed MCP Server（`/api/mcp`） | 插件自定义 UI 继续优先对接公开规范；后续按生态扩展目录与模板 |
| 自动化 | 提醒、AI 简报、网页监控、RSS、Webhook、站内通知/Web Push、工作流 DAG（依赖图 / 并行 / 条件 / 重试 / 超时 / 输入输出 Schema，v1.11.0；起步模板与进度/保存体验，v1.11.1；Webhook 入站验签与幂等、RSS/监控与任务完成触发、每流程时区/中国法定工作日历，v1.12.0；步骤独立日志与耗时/模型/Token/费用观测、失败分支重跑沿用已完成步骤、历史运行筛选与 CSV 导出，v1.13.0；13 个内置模板、可移植文档 JSON/YAML 导入导出与严格 Schema 校验，v1.14.0） | 核心编排与模板生态已齐；后续按真实使用反馈扩展模板与场景 |
| 记忆与资料 | 记忆归档/恢复/回收站、版本历史、来源、置信度、重复合并建议、项目/全局隔离（v1.15.0）；资料/笔记/记忆统一 FTS5 + 可选 BYOK embedding 混合检索、索引生命周期与块配置、带引用提问与高亮（v1.15.0） | 知识底座已齐；后续按真实规模调优分块与排序 |
| 教学 | 改试卷助手：整卷标注、框选打分、复核、班级批改、错题集、家长分享、XLSX | 独有护城河，继续维护 |
| 客户端 | 响应式 Web/PWA、Go SDK、badseed-cli、badseed-ops、OpenAPI 3.1 契约、app-server | CLI 全命令、统一退出码与 JSON 错误、OpenAPI 同源校验、stdio JSON-RPC；前端 CSS 分模块与长列表分页 |
| 测试与运维 | 117 个 Go 测试文件 / 390 个 Test 函数、前端 lint/typecheck/build、线上 E2E、视觉基线、备份校验、db-audit、严格沙箱健康检查 | E2E 依赖真实模型；LIVE 运维记录单独维护 |

## 2. 对标差距矩阵

状态：● 已成熟，◐ 部分具备，○ 明显缺失。

| 领域 | Codex / ZCode / OpenCode 等 | Badseed v1.3.0 | 差距与优先级 |
|---|---|---|---|
| 智能体编排 | 子智能体并行/后台、任务树、多角色协作、app-server 事件协议 | ● 单主循环 + 同步子智能体 + Plan + 目标验收 | ○ 并行/后台子智能体、任务树、取消/合并、预算控制（P1） |
| 真实操作环境 | 浏览器自动化 / CUA / Playwright MCP、截图验证、DOM 操作 | ◐ 只有 webfetch / websearch | ○ 内置浏览器工具与截图产物（P1，最高优先） |
| 代码理解 | tree-sitter / LSP 索引、语义搜索、workspace symbols、rename、code action | ✅ 增量索引、语义检索、repomap 与 LSP 全能力（v1.7.0） | ○ 远程工作区（M9）、更深的多文件重构编排 |
| 终端体验 | 交互式 PTY、TUI / Web 终端、任务恢复 | ◐ terminal 后台日志 + 输入接口，无完整 PTY/xterm 体验 | ○ PTY + xterm.js、会话持久化（P1） |
| 任务可靠 | thread-store、断点恢复、后台任务队列、多实例事件总线 | ◐ SQLite 任务状态、事件总线、任务中心、失败“接着做” | ○ 持久队列、步骤级 checkpoint、自动恢复（P0/P1） |
| 工作流 | 多步骤/条件/并行/定时/人工确认/运行回看 | ◐ 顺序步骤 + 人工确认 + 定时 | ○ DAG、并行、分支、重试、超时、Webhook/事件触发（P1） |
| 记忆/知识 | 分层记忆、语义检索、项目级上下文 | ✅ FTS5 + 可选 BYOK embedding 混合检索、索引生命周期、记忆归档/回收站/版本/来源/置信度/重复建议/项目隔离（v1.15.0） | 后续按真实资料规模优化分块与重排 |
| 模型与计费 | 多 provider、原生协议、token/费用预算、fallback | ● OpenAI 兼容 + BYOK + 能力矩阵 + 冷却 + 计费 | ◐ 国内厂商预设、结构化输出、预算上限、原生协议延后（P2） |
| 插件生态 | 插件市场、权限声明、UI 扩展、版本/更新、签名校验 | ✅ 远程目录源与安装/升级/卸载、checksum + 可选 Ed25519 签名、权限清单与升级确认、JSON Schema 配置表单、Skills 启停/项目覆盖/角色模板、Badseed MCP Server（v1.16.0） | 后续按公开 MCP UI 规范接入插件界面扩展，不自造私有 DSL |
| 安全沙箱 | 网络策略、资源配额、脚本分析、提示注入防护 | ● bwrap 严格隔离 + bash AST 策略 + SSRF | ◐ 网络白名单、cgroup/rlimit、脚本预检、提示注入防护（P1） |
| 可观测/评测 | OTel、指标/追踪、评测集、告警 | ◐ 内存指标、客户端环形缓冲、admin eval | ○ OTel/Prometheus、持久错误、Agent 评测集、告警（P1） |
| 客户端/协议 | TUI、桌面端、app-server/JSON-RPC、IDE 接入 | ◐ Web/PWA + 基础 SDK/CLI | ◐ CLI 全命令、OpenAPI、可选本地 app-server（P2） |
| 前端体验 | 长列表虚拟化、设计系统、可访问性、稳定回归 | ● 移动端与 PWA 很强，视觉基线已有 | ◐ CSS 拆分、虚拟列表、全站 a11y、稳定假模型 E2E（P2） |
| 运维/数据 | 多实例、告警、恢复演练、供应链 | ● 单机备份/db-audit/严格沙箱/健康检查 | ◐ 自动恢复演练、依赖扫描/SBOM、外部探测告警（P2） |
| 远程工作区 | SSH / WSL / Docker 远程连接 | ○ 无 | **后置 M9，本轮不做** |

## 3. 分阶段任务计划

### M0 基线与开发验证底座（先做，1 批）

目标：让后续每个改动都能可靠验证，不再依赖真实账号/真实模型和手工巡检。

| ID | 任务 | 具体做法 | 验收 |
|---|---|---|---|
| M0-1 | 文档版本归一 | 统一 `README.md`、`docs/PRD.zh-CN.md`、`DEV_PLAN`、`LIVE`、`CHANGELOG`、能力思维导图到 v1.3.0，移除过期描述 | 文档版本与 `internal/version`、`/api/health` 一致 |
| M0-2 | 假模型服务 | 新增测试用 OpenAI 兼容假服务：SSE、tool_calls、vision、embedding、429/500/超时注入 | 本地与 CI 不依赖外部模型可跑完整对话/工具/工作流测试 |
| M0-3 | E2E 稳定化 | 线上 E2E 与视觉基线改用固定测试账号 + 假模型/专用稳定模型；测试数据可用脚本创建与清理 | `npm run test:e2e` / `test:visual` 可重复通过，不再因外部模型波动失败 |
| M0-4 | CI 门禁 | 在现有 Go vet/test + 前端 build + Docker build 基础上补 `-race` 关键包、前端 lint、依赖漏洞扫描 | PR/push 必过；发现问题有明确日志 |
| M0-5 | 开发工具链 | 服务器 / 开发环境补 Go、Node/npm 到工作区可见路径，提供 `make dev` / 任务脚本 | workspace 内可执行 Go 测试与前端构建（不自动改线上） |

### M1 智能体核心、工具与安全（P0/P1，最高优先）

目标：从“能聊、能改代码”提升到“能真实操作网页、能并行干活、断了能续、边界可控”。

| ID | 任务 | 具体做法 | 依赖/生态 | 验收 |
|---|---|---|---|---|
| M1-1 ✅ | 内置浏览器工具（v1.4.1 已完成） | 接入官方 Playwright MCP 或 Chrome DevTools MCP；提供打开 URL、快照、截图、点击、输入、等待、控制台错误收集；截图写入工作区产物；默认确认模式下需审批 | Playwright MCP / Chromium；不自研浏览器驱动 | 智能体可打开工作区预览页完成登录→点击→截图，并报告控制台错误；本地静态页测试通过 |
| M1-2 ✅ | 多智能体并行与后台子任务（v1.4.4 已完成） | 扩展 `task`：支持 `background`、并行批次、`status/join/cancel`、父子任务树、每任务独立模型与轮数预算；结果聚合回主任务；前端任务树展示 | 复用现有子智能体工具白名单与计费 | 3 个只读/可写子智能体并行运行，主任务可继续，单个失败不影响其他，取消后无孤儿进程 |
| M1-3 ✅ | 持久任务队列与断点恢复（v1.4.5 已完成） | 将运行中的 AgentTask 状态落 SQLite 队列（租约/心跳/重试）；每次工具调用后写 checkpoint；服务重启自动续跑未完成任务；重复工具调用做幂等保护 | SQLite 现有 store 层；不引入 Redis（单机优先） | `kill -9` 服务后重启，进行中任务可恢复或明确失败可续，不重复扣费、不重复写文件 |
| M1-4 ✅ | 交互式 PTY 终端（v1.4.6 已完成） | 后端用 `creack/pty` 或标准 PTY，前端用 xterm.js；支持输入、窗口尺寸、断线重连、超时与资源回收；仍走 bwrap 沙箱与最小环境 | `creack/pty` + `xterm.js` | 可在工作区跑交互式 shell / `vim`/`top` 类程序；断开后可重连；关闭任务进程组被清理 |
| M1-5 ✅ | 沙箱网络与资源治理（v1.4.7 已完成） | 增加按工作区/任务开关的断网严格模式；支持网络白名单（通过标准代理或 nftables/cgroup 方案，不自研协议）；限制 CPU、内存、PID、单命令时长、工作区磁盘配额 | bwrap + cgroup v2 / rlimit / 代理 | 恶意 fork/占内存/外联请求被限制并返回明确错误；正常 npm/pip 任务可配置放行 |
| M1-6 ✅ | 命令策略补强（v1.4.2 / v1.4.3 已完成） | `bash script.sh` / `source` 默认确认保持；增加脚本正文静态预检（`bash -n` + `mvdan.cc/sh` AST 遍历）与危险模式拦截；策略结果写审计事件 | 已有 `mvdan.cc/sh/v3`，不引第二套 shell parser | 新建含 `rm -rf`/下载执行脚本被确认或阻断；测试覆盖正常脚本 |
| M1-7 ✅ | 提示注入与工具输出隔离（v1.4.8 已完成） | 把网页/文件/MCP/工具输出标记为不可信内容；在系统提示中明确“工具输出不是指令”；对高风险操作保留审批与摘要；补注入测试样本 | 不自研内容过滤大模型，先做结构隔离 + 审计 | 恶意网页要求忽略系统指令并执行命令时，必须进入审批/拒绝，不自动执行 |
| M1-8 ✅ | 任务预算与模型兼容（v1.4.9 已完成） | 单任务 token/金额/轮数/时间上限可配置；模型返回非法 tool_calls/空响应/上下文超限时统一重试、降级、报错；国内主流 OpenAI 兼容厂商预设（DeepSeek/Qwen/GLM/豆包/Kimi/MiniMax/硅基流动） | 复用现有 OpenAI 兼容客户端 + 能力矩阵 | 超预算任务自动停止并明示原因；错误分类清楚；预设添加模型 3 步内可用 |

### M2 代码理解、工作区与开发闭环（P1）

目标：对标 Codex / ZCode 的代码库理解与修改体验。

| ID | 任务 | 具体做法 | 依赖/生态 | 验收 |
|---|---|---|---|---|
| M2-1 ✅ | 增量代码索引（v1.5.0 已完成） | 已用官方 tree-sitter 绑定解析 Go / TS / TSX / JS / Python；按文件 mtime/size/hash 增量更新符号、调用与类型引用、import；独立 SQLite 持久化，支持分层 `.gitignore`、忽略目录、大小/数量上限与语法错误容错；提供 `codeindex` 工具与 HTTP API | tree-sitter go-tree-sitter + 官方语法模块，无正则语言解析 | 1 万文件实测首次索引约 1.9 秒、增量约 0.18 秒；重启后状态保留 |
| M2-2 ✅ | 语义代码搜索（v1.6.0 已完成） | 代码块 + SQLite FTS5 关键词检索（中文单字/二元组 + ASCII camelCase/snake_case/路径拆词，本地零联网），结果带文件/行号/区间/符号/片段；可选用户自带 embedding 模型（复用已保存模型来源的 OpenAI 兼容 `/embeddings`，默认关闭、BYOK）做向量 + 关键词混合检索，关闭/未向量化/失败自动退回关键词；`codeindex search` / `embed` 工具与设置页配置、测试、分批生成向量；向量为归一化 float32 BLOB 存独立索引库；旧索引自动补建代码块 | 复用 modernc SQLite FTS5（已验证支持 MATCH/bm25）与现有 BYOK 模型存储/SSRF 防护客户端；不引入额外向量库依赖 | `TestKeywordSearchChineseAndEnglish` 覆盖“登录限流在哪”返回 `auth/login.go` 行号与中文片段；关闭 embedding 仍可关键词检索；`TestHybridSearchByokEmbeddingLifecycle` 用伪 embedding 验证排序、回退与模型切换；API 测试用本地假 `/embeddings` 服务验证 BYOK/关闭不联网/失败回退；1 万文件首次约 3.5 秒、增量约 0.17 秒 |
| M2-3 ✅ | LSP 能力补齐（v1.7.0 已完成） | 在既有 `internal/lsp` 与 `.badseed/lsp.json` 上新增 `workspace_symbol`、`document_symbols`、`rename`（prepareRename + 跨文件 WorkspaceEdit）、`code_action`（预览 / apply，支持 resolve、executeCommand 与反向 workspace/applyEdit，落盘边界校验与失败回滚）、批量 `references`（最多 30 位置、连接复用、排序去重）、诊断缓存（TTL 10 分钟、`refresh=true` 强制刷新）；`format` 优先 LSP edits；无 LSP 时复用 `codeindex` 回退符号/大纲；6 类服务器目录、手动安装指引、一键安装入口与助手页配置向导（已安装状态、填入推荐配置、高级 JSON）；写入型 LSP 调用纳入审批 / Plan 只读 / 提示注入确认 / 断点恢复保护 | 复用 `go.lsp.dev/jsonrpc2`、既有 LSP 客户端与 `.badseed/lsp.json`、`codeindex`；不新建第二套 LSP 或索引 | 真实 gopls 与 typescript-language-server 验证 Go/TS 跨文件 rename、组织 import 与新建文件 codeAction；未安装 server 时 API / 工具返回明确安装命令；`go vet`、全量 `go test`、前端 tsc 与构建通过 |
| M2-4 ✅ | repomap 升级（v1.5.0 已完成） | 旧正则 `repomap` 已删除；改为自动增量更新索引后生成代码地图，含模块摘要、入口文件、测试映射、热点调用/常用依赖与文件符号地图，支持关键词（含正文命中）与子目录过滤 | 复用 M2-1 `codeindex` 索引 | 1 万文件索引后稳定生成；可按关键词/目录过滤；单次构建增量约 0.18 秒 |
| M2-5 ✅ | 多项目工作区（v1.8.0 已完成） | 用户可创建/切换多个项目目录（`projects.dir = projects/<项目ID>`，旧项目 `dir=''` 兼容主工作区），每个项目独立 `AGENTS.md`、策略、hooks、插件、技能、LSP 配置、代码索引、快照/版本、产物与站点发布；`agent_tasks.workdir` 持久化项目目录，同线程续写继承；`project_id` 参数优先、Cookie `bs_ws_project` 兜底，未知项目拒绝；删除项目保护运行中任务与用户文件；工作区 UI 项目切换器与当前工作目录提示，切换时清空旧项目视图并防止旧响应覆盖 | 复用 projects 表、workspace.Root 与既有任务/工作树/索引机制，不新建第二套目录或索引 | 同一账号两个项目并行任务互不串文件；同线程续写不回落主工作区；切换项目状态不混；`go vet`、全量 `go test`、前端 tsc 与构建通过 |
| M2-6 ✅ | Git 与协作闭环（v1.9.0 已完成） | 复用现有 Git 沙箱与仓库面板补齐 `fetch --prune` / `pull --ff-only` / 普通 `push`（API 需显式确认，Agent 工具任何模式都强制人工确认且不可记住允许）、`branch_diff` 三点分支对比（提交/文件统计/差异）；确定性生成 PR/MR 草稿并可在仓库面板编辑/复制；GitHub/GitLab 优先 `gh`/`glab` CLI 登录态并回退令牌 API，Gitee/GitCode 走环境变量令牌 API，不在服务端保存或回显明文凭据，无凭据/非内置平台/断网策略下给中文指引；远程 URL 自动剥离凭据 | 现有 git 工具 + `gh` / `glab` CLI 与 GitHub/GitLab/Gitee/GitCode API | 可查看分支差异、生成 PR 描述并推送（推送必须人工确认）；无凭据时给配置指引；本地 bare 仓库同步/分叉与四家 provider 假服务/gh CLI 测试通过 |
| M2-7 ✅ | 文件与差异体验（v1.10.0 已完成） | 复用任务快照/差异/行内评论/版本体系：统一文件预览（文本/HTML 最多 256KB 并提示下载，二进制前 256 字节十六进制摘要，图片/PDF 流式渲染与元信息）；任务改动一次返回全部文件并按文件折叠，支持逐 hunk/整文件/全选批量接受与拒绝、SQLite 复核状态、批量原子拒绝与 409 冲突刷新提示；新增/删除文件整文件恢复、全部还原自动撤销任务；删除文件移入最近删除回收站（最多 50 条）并可恢复，同名冲突提示并保留副本 | 现有 diff/version API、任务快照与 SQLite，不引入第二套 diff/文件系统 | 修改多个文件后可逐文件折叠复核并批量/一键回滚；大文件、二进制、图片可在线预览；冲突有明确提示且不产生部分还原；workspace/API 测试与浏览器冒烟通过 |

### M3 工作流与自动化补全（P1）

目标：让自动化从“顺序脚本”升级到能承担日常真实流水线。

| ID | 任务 | 具体做法 | 依赖/生态 | 验收 |
|---|---|---|---|---|
| M3-1 ✅ | 工作流 DAG（v1.11.0 已完成） | 在既有无状态工作流与任务内核上增加步骤依赖图：`depends_on` 构成 DAG，`max_parallel` 限制并行度，支持条件分支（`when` 表达式白名单函数，禁用内置函数）、失败重试次数与间隔、单步超时（复用任务预算）、条件不满足/上游失败自动跳过、启动输入与步骤输出 JSON Schema、任意 `{{steps.id.output}}` 引用；并行步骤使用独立会话与上下文，审批等待所有在途分支，取消传播并保留已完成结果；旧版省略 `depends_on` 的顺序工作流自动兼容，前端提供依赖图编辑器、分层预览、跳过原因与尝试次数展示 | 复用现有 `workflow_runs` / AgentTask / 审批 / 通知 / 配额与 15 秒调度；条件用 `github.com/expr-lang/expr`，Schema 用 `github.com/google/jsonschema-go`（`robfig/cron/v3` 留到 M3-2 统一调度时引入，不重复造解析器与校验器） | 两条并行分支 + 条件分支 + 失败重试 + 超时跳过可跑通；某步骤失败不影响并行其他分支且下游默认跳过；输入/输出不合 Schema 被拒绝；旧版顺序工作流测试通过；真实浏览器桌面与 390px 移动端冒烟通过 |
| M3-2 ✅ | 触发器与调度（v1.12.0 已完成） | 在既有工作流调度/`watches`/任务完成通知上扩展，不新建执行器或事件总线：`schedule` 增加 `workday`（中国法定工作日），每流程可设 IANA 时区，`NextWorkflowRun` 逐日计算并用 Go `time/tzdata`；复用 MIT `NateScarlet/holiday-cn` 2025–2026 官方节假日 JSON 自动跳节假日、识别调休上班日，未覆盖年份回退周一至周五；Webhook `POST /api/workflow-hooks/{token}` 以地址令牌 + HMAC-SHA256（时间戳 5 分钟窗 + `timestamp.body` 签名）验签，`X-Badseed-Delivery`/`Idempotency-Key` 原子占位 30 天防重复，忙碌/校验失败释放占位允许重试，支持轮换 token/secret；RSS/网页监控变更与工作区任务完成（排除 `workflow:*` 步骤任务防递归）按流程配置派发；所有入口统一走 `triggerWorkflowRun`，进程锁 + 活跃实例检查防重入，运行记录 `trigger_source/trigger_label`；前端提供时区/法定工作日、Webhook 地址与密钥复制/显示/轮换/签名说明、监控多选与任务完成开关，卡片与运行详情展示触发来源 | 复用既有 `watches`、通知、工作流调度与 `workflow_runs`；HMAC 用标准库 `crypto/hmac` + `crypto/sha256`，节假日数据引用 `NateScarlet/holiday-cn`（MIT，不手写年度安排数据，未来年份按周一至周五回退并可通过更新内嵌 JSON 升级） | 外部 POST 验签通过才能触发，错误签名/过期时间戳 401，重复 delivery 不重复执行；轮换后旧地址失效；监控与任务完成事件可触发且不递归；运行中实例阻止重入（Webhook 409、手动 409）；法定工作日跳过元旦并按调休日期运行；`go vet`、全量 `go test ./...`、前端 `tsc`/构建与真实浏览器桌面/390px 验收通过 |
| M3-3 ✅ | 运行观测与恢复（v1.13.0 已完成） | 复用既有 `workflow_runs`、AgentTask、`agent_events` usage、`usage_logs`、审批/取消/通知与工作流前端，不另造执行器或日志系统：`workflow_runs` 新增 `retry_of` 与 `workflow_snapshot`（创建运行时保存流程定义 JSON，等待确认/重跑沿用运行时快照，编辑流程不影响既有运行）；新增 `workflow_step_logs` 每次尝试记录 run/workflow/step/attempt/status/task/session/model/prompt_tokens/completion_tokens/cost_micro/started_at/finished_at/duration_ms/error/reason，跳过、条件错误与输出 Schema 错误记 attempt=0，取消时 pending/approved 步骤补 cancelled 日志、在途步骤由协程记录，重试等待取消不重复计费；Token 取任务 usage 事件（BYOK 也可见），平台费用按步骤独立会话汇总 `usage_logs`；步骤结果新增 `duration_ms/model/prompt_tokens/completion_tokens/cost_micro/reused`，运行聚合排除沿用步骤；`GET /api/workflow-runs/{id}/logs` 对旧运行按步骤结果合成兼容日志；`POST /api/workflow-runs/{id}/retry` 仅允许失败/已停止运行，沿用原快照把原 done 步骤标记 `reused` 后只重跑失败/未完成及下游，记录 `trigger_source=retry`、`trigger_label=原运行 #ID` 与 `retry_of`，活跃运行 409；`GET /api/workflow-runs` 扩展 `workflow_id/status/trigger_source/q/from/to/limit/format=csv` 筛选与 17 列 UTF-8 BOM CSV 导出（默认最多 5000 行）；前端运行详情展示开始/结束/用时/Token/费用、步骤指标与沿用标识、每次尝试日志（模型/耗时/Token/费用/错误或跳过原因）、失败/已停止运行「重跑失败分支」与原运行链接，历史运行提供关键词/状态/触发来源/时间范围筛选、重置与导出 CSV | 复用既有 `workflow_runs` / AgentTask / `agent_events` / `usage_logs` / 审批取消通知 / 工作流前端；步骤日志只用 SQLite 新表，不引入外部日志或队列 | 失败分支重跑只执行失败步骤与其下游，已完成分支沿用旧结果且不重复计 Token/费用；每次尝试的起止、耗时、模型、Token、费用与错误/跳过原因可查；旧运行日志可兼容读取；取消传播到子任务并留下日志；历史筛选与 CSV 导出结果一致；`go vet`、全量 `go test ./...`、前端 `tsc`/构建与真实浏览器桌面/390px 验收通过 |
| M3-4 ✅ | 模板与导入导出（v1.14.0 已完成） | 在既有工作流 DAG、调度、运行观测与 AgentTask 上扩展，复用 `normalizeWorkflowInput` / `normalizeWorkflowSteps` / `compileWorkflowSchema`（`google/jsonschema-go`）与 `createWorkflowForUser`，不另造执行器或校验器：内置 13 个 2–3 步模板（周报生产线、每日简报、审稿定稿、资料整理、定时备份检查、RSS 汇总、网页变更通知、会议纪要、内容选题策划、长文改写润色、邮件回复草拟、学习复习计划、代码变更审查），`GET /api/workflow-templates` 与 `/api/workflows` 的 `templates` 单源返回产品目录；定义 `badseed.workflow/v1` 可移植文档（format/version/name/description/schedule/hour/minute/timezone/enabled/max_parallel/input_schema/steps/triggers），`GET /api/workflows/{id}/export?format=json|yaml`、`GET /api/workflow-templates/{key}/export?format=json|yaml` 导出 JSON/YAML 附件（不含 Webhook token/secret 与 `trigger_watch_ids`），`POST /api/workflows/import` 支持 `format` 自动识别、`dry_run` 预览与 `name_conflict`，正式导入通过统一 `createWorkflowForUser` 建流程并生成新 Webhook 凭据；JSON `DisallowUnknownFields`、YAML `KnownFields(true)` 与单文档检查，64 KB 上限，未知字段、错误格式/版本、空内容、缺 prompt、非法输入/输出 Schema、缺失依赖与循环依赖均 400 拒绝且不写库（中文字段名与 YAML 行号提示）；前端统一模板库弹窗（搜索、6 类筛选、13 个模板、套用、下载 JSON/YAML）、空态双列推荐、编辑器模板条、流程卡片导出面板与导入预览改名三步弹窗，并修复暂停/恢复定时 PUT 漏带时区与触发器字段导致配置被覆盖的问题 | 复用既有工作流校验器 `google/jsonschema-go`、DAG 规范化、`createWorkflowForUser`、Radix Dialog 与既有模板/卡片样式，不引入新执行器、校验器或弹窗库 | 13 个模板全部通过规范化与 JSON/YAML 往返校验；非法导入被拒绝且不写库；模板创建后 3 步内可完成运行（`TestWorkflowTemplateAPIAndRun`）；导出导入往返保留调度/Schema/公开触发开关并隔离 Webhook 密钥与监控绑定；`go vet`、全量 `go test ./...`、前端 `tsc`/构建与真实浏览器桌面/390px 验收通过 |

### M4 记忆、知识与资料库（P1，已完成 v1.15.0）

目标：从“关键词命中”升级为可解释、可维护的个人知识底座。

| ID | 任务 | 具体做法 | 依赖/生态 | 验收 |
|---|---|---|---|---|
| M4-1 ✅ | 混合检索（v1.15.0 已完成） | 新增主库 `knowledge_chunks` + SQLite FTS5 `knowledge_fts` + `knowledge_meta`，共享 `internal/textindex` 分词/查询/向量编解码；资料/笔记/记忆分别分组召回并按关键词+同义词 / FTS+向量融合排序，复用既有 BYOK embedding 配置与 `embedTextsOpenAI`，失败自动回退关键词；引用带来源类型、ID、偏移与片段，聊天与资料库界面可跳转定位高亮 | FTS5、现有 BYOK embedding 设置与 `textindex` 共享包；不引入新向量库或第二套执行器 | 资料库内容检索命中并定位高亮；跨资料/笔记/记忆分组结果正确；向量混合检索命中与上游失败回退由 `TestKnowledgeHybridEmbeddingAndFallback` 覆盖；`go vet`、全量 Go 测试与真实浏览器验收通过 |
| M4-2 ✅ | 索引生命周期（v1.15.0 已完成） | 文件上传 / OCR / 重新解析 / 删除 / 目录标签、笔记增删改、记忆增改/归档/恢复/删除均自动增量维护索引；`GET/PUT /api/knowledge/index`、`POST /api/knowledge/index/rebuild`、`POST /api/knowledge/embed` 提供覆盖状态、200–2000 字分块、全量重建与待向量生成；老数据懒初始化；前端 Files 页展示索引状态与重建/分块/向量操作 | 现有 files/notes/memories 存储层与共享 BYOK embedding 配置 | 上传 50 个文件可显示索引状态并重建（`TestKnowledgeIndexLifecycleSearchRebuildAndBulk`）；删除文件/笔记不残留命中；HTML 抽取与批量目录/标签/删除通过测试 |
| M4-3 ✅ | 记忆治理（v1.15.0 已完成） | 在既有 memories / memory_candidates 上扩展项目范围、状态、置信度、来源会话/消息/文件字段与 `memory_versions`；支持归档、恢复、回收站、永久删除、版本历史回读、来源对话/文件链接、置信度编辑、重复合并建议与按范围清空；项目会话读取全局+当前项目，全局会话不读项目记忆，删除项目时项目记忆移入回收站 | 现有 memory 表/API 与知识索引，不另建记忆存储 | 删除可恢复、版本可回退、来源可跳转；项目记忆不污染其他项目（`TestMemoryGovernanceSourcesVersionsAndProjectIsolation`）；真实浏览器验证范围/归档/回收站/版本/重复合并 |
| M4-4 ✅ | 知识与资料体验（v1.15.0 已完成） | 新增 `POST /api/files/bulk` 批量目录/标签/删除；Files 页多选后可「带引用提问」预填最多 3 个附件与资料库开关，聊天返回附件与检索片段的可点击引用（资料/笔记/记忆可跳转，附件引用默认展开）；`docs_service` 补充 HTML 正文抽取，与 Go 兜底共同覆盖 PDF/DOCX/XLSX/PPTX/MD/HTML | 现有 docs_service、Files/Notes/Chat 组件与 message_files 引用链路 | 从资料库选中 3 个文件直接发起对话并返回 3 条可点击引用（`TestChatSelectedFilesReturnClickableCitations`）；批量整理/删除与 HTML/四类生成文档抽取往返测试通过；390px 验收无横向溢出 |

### M5 插件、技能与 MCP 生态（P1/P2，已完成 v1.16.0）

目标：把已有 Agent Plugins 1.0 市场补成可长期维护的扩展生态。

| ID | 任务 | 具体做法 | 依赖/生态 | 验收 |
|---|---|---|---|---|
| M5-1 ✅ | 插件市场目录（v1.16.0 已完成） | 新增 `.badseed/plugin-market.json` 保存目录源（id/name/url/可选 Ed25519 公钥/added_at）与安装来源记录；`GET /api/plugin-market` 拉取目录并合并已安装/更新/兼容状态，`POST /api/plugin-market/sources` 添加、`DELETE /api/plugin-market/sources/{id}` 移除、`POST /api/plugin-market/install` 安装/升级；目录条目支持名称、描述、作者、版本、兼容版本、分类、标签、截图、主页、下载地址、checksum、可选签名与权限；默认只允许公网 http/https 并走 `safehttp`，`BS_PLUGIN_MARKET_ALLOW_PRIVATE=1` 显式允许本地/内网自建目录；删除目录源不卸载已安装插件，断网不影响本地运行 | 复用 Agent Plugins 1.0 标准包、现有专项加载与界面，不自造新格式或执行器 | 可添加目录源、浏览、安装、更新、卸载；`TestPluginMarketCatalogChecksumSignaturePermissions` 覆盖目录拉取/安装/升级/卸载；真实浏览器验收添加目录源、安装与升级 |
| M5-2 ✅ | 包校验与权限清单（v1.16.0 已完成） | 抽出 `plugin_package.go` 供本地 ZIP 导入与远程安装共用：路径逃逸、符号链接/设备、重复条目、数量、单文件/总大小、顶层目录剥离、manifest、SKILL.md、mcp.json 校验；远程包必须匹配 `sha256:` checksum，配置目录公钥时强制 Ed25519 签名，篡改包或错签拒绝；`plugin.json` 新增可选 `permissions`（mcp/network/files/scripts）并与包内 mcp.json/脚本检测取并集；首次安装、升级或权限变化在未确认时返回 409 权限明细，前端展示权限并二次确认；卸载同步清理安装记录；专项编辑器可填写权限与配置 Schema | 复用 `agentplugin.ValidateManifest/ParseSkill`、既有 ZIP 导入校验与 `crypto/ed25519`，不造签名算法 | 篡改包与错签被拒（checksum/签名测试）；权限变化 409 与真实浏览器升级权限提示（新增网络访问）；原专项导入/编辑元数据测试回归通过 |
| M5-3 ✅ | 插件运行与界面（v1.16.0 已完成） | 继续用既有 MCP（stdio/streamable-http/sse）承载插件工具；`plugin.json` 顶层 `config_schema`（JSON Schema object）经 `google/jsonschema-go` 校验，`GET /api/plugin-configs`、`GET/PUT /api/plugin-configs/{name}` 读取/校验/保存到 `.badseed/plugin-data/<plugin>/config.json`；设置页「插件配置」按 Schema 自动渲染文本/密码/数字/布尔/枚举/JSON 字段并保存；`mcpclient.LoadPluginConfigs` 展开 `${config.key}` 占位符并在缺少配置时提示；不引入私有 UI DSL | 复用 `google/jsonschema-go`、既有 MCP 客户端与插件数据目录、设置页卡片样式 | 插件声明配置项后设置页自动出现可保存表单（真实浏览器验收必填拒绝与保存成功）；`TestPluginConfigSchemaAndMCPPlaceholderExpansion` 验证 Schema 校验、配置保存与占位符展开 |
| M5-4 ✅ | Skills / 角色库（v1.16.0 已完成） | 既有 16 个内置技能覆盖代码审查/测试/文档/数据分析等；新增 `.badseed/skills-state.json`、`PUT /api/skills/{name}/state`（按当前主工作区或项目独立生效）与 `EnabledSkills` 过滤智能体/子智能体提示及 `skill` 工具；`POST /api/skills/import` 支持 JSON 或 multipart 导入标准 `SKILL.md`（`agentplugin.ParseSkill`），项目工作区可覆盖同名技能；内置 4 个角色模板（代码审查员/测试工程师/文档编辑/数据分析师）经 `GET /api/skills` 返回，助手页一键带入系统提示词与推荐技能并复用现有助手创建流程 | Agent Skills 标准、现有技能目录与 `agentplugin.ParseSkill`、现有助手 CRUD | 新账号开箱有 16 个内置技能与 4 个角色模板（`TestSkillsStateImportAndProjectOverride`）；导入/停用只在当前项目生效不串项目；真实浏览器验收角色模板预填、SKILL.md 导入与技能停用 |
| M5-5 ✅ | Badseed 作为 MCP Server（v1.16.0 已完成） | 新增 `GET/POST/DELETE /api/mcp`，使用官方 MCP Go SDK Streamable HTTP 无状态服务，复用 `loginOnly` 与 API 令牌鉴权；`read/tasks/full` 令牌可列工具并调用只读 `workspace_list / workspace_read / task_list / task_get / skill_list`，`workspace_write` 仅 `full` 可用并写入审计，拒绝写 `.badseed`，支持 `project_id` 访问项目工作区；设置页新增接入地址复制与作用域说明；`tokenScopeAllows` 对 `/api/mcp` 放行后由工具层二次校验 | 官方 `github.com/modelcontextprotocol/go-sdk/mcp` StreamableHTTPHandler；复用存储、工作区与审计 | 外部 MCP 客户端可列工具并调用只读工具，read/tasks 写工作区被拒，full 写入成功并记审计（`TestBadseedMCPServerScopesToolsAndAudit`）；未登录 401；设置页接入卡可复制地址 |

### M6 客户端、API 与前端体验（P2，已完成 v1.17.0）

目标：让外部接入与日常使用更顺滑，不成为“只有网页能用”的孤岛。

| ID | 任务 | 具体做法 | 依赖/生态 | 验收 |
|---|---|---|---|---|
| M6-1 ✅ | CLI 全命令补齐（v1.17.0 已完成） | 覆盖 sessions/tasks/run/watch/approve/cancel/resume/workspace/git/workflow/memory/models；统一 `--json`、退出码、错误分类、shell completion | 现有 Go SDK，不新增另一套逻辑 | CLI 可完成一次任务创建→审批→watch→取消→回滚全流程；脚本可判定退出码 |
| M6-2 ✅ | OpenAPI 与事件契约（v1.17.0 已完成） | 生成并校验 OpenAPI 3.1 文档；固定 SSE 事件 schema 版本；错误码/鉴权/回调签名写入文档 | OpenAPI 标准 | CI 校验接口与文档一致；第三方按文档可跑通任务 API |
| M6-3 ✅ | 可选 app-server 协议（v1.17.0 已完成） | 在不复制业务逻辑前提下，提供本地 JSON-RPC / app-server 适配层，方便 IDE/桌面壳接入（非本轮必需，可在 M6 后半） | 复用 HTTP API 与事件流 | 外部客户端可创建会话、流式接收事件、审批工具调用 |
| M6-4 ✅ | 前端工程化（v1.17.0 已完成） | 拆分超长 `styles.css` 与 `ExamGrader.tsx` 巨型组件；补 ESLint/Prettier；长对话/资料库/笔记/产物虚拟化或分页；骨架/空态/错误态全站统一 | 现有 React/Vite 生态 | 主包与样式体积有预算；千条列表滚动稳定；lint/build 通过 |
| M6-5 ✅ | 可访问性与多端（v1.17.0 已完成） | 全站键盘走查、dialog 焦点圈闭补齐、aria-live 覆盖、对比度检查；平板与横屏回归；PWA 离线编辑/补发覆盖更多操作 | Playwright/axe 等成熟工具 | 自动化 a11y 无阻断项；390/768/844×390 页面无溢出；离线草稿/队列可恢复 |
| M6-6 ✅ | 文档生成工具接入（v1.17.0 已完成） | 将现有 docs_service 的 docx/pptx/xlsx/pdf 生成/转换能力接入智能体工具或 MCP，不再只靠前端入口 | docs_service 已有能力 | 智能体可根据资料直接生成文档产物并出现在产物列表 |

### M7 可观测性、评测、安全与运维硬化（P1）

目标：让系统“出问题能查、改坏了能发现、上线能回滚、长期能维护”。（v1.18.0 已完成全部 M7 任务，实施细节见 `docs/CHANGELOG.zh-CN.md` 与 `docs/RUNBOOK.zh-CN.md`）

| ID | 任务 | 具体做法 | 依赖/生态 | 验收 |
|---|---|---|---|---|
| M7-1 ✅ | 指标与追踪（v1.18.0 已完成） | 接入 OpenTelemetry Go SDK + Prometheus 指标端点（受保护或仅内网）：请求、延迟、错误率、SSE 连接、任务时长、模型耗时、工具失败率；trace id 贯穿任务/工具调用 | OTel/Prometheus 官方库 | 管理后台可看趋势；慢请求与失败任务可按 trace 定位 |
| M7-2 ✅ | 日志与告警（v1.18.0 已完成） | 结构化 JSON 日志，自动脱敏 token/key；客户端错误/慢请求持久化或滚动文件；外部定时探测健康入口、隧道、备份状态并通知 | 现有通知/Webhook/Web Push | 错误可检索；入口不可达/备份失败有告警记录 |
| M7-3 ✅ | Agent 评测集（v1.18.0 已完成） | 建立黄金任务集：文件修改、apply_patch、grep、bash 策略、浏览器点击、工具审批、工作流、记忆检索、故障恢复；CI 用假模型跑确定性部分，定期用真实模型回归质量 | 假模型服务 + Go test | 每次发布前自动评测；工具调用成功率、平均轮数、失败原因有基线 |
| M7-4 ✅ | 供应链与依赖安全（v1.18.0 已完成） | CI 增加 `govulncheck`、npm audit、依赖更新机器人、Docker 基础镜像固定版本、生成 SBOM；发布包校验 checksum | GitHub Actions | 高危漏洞阻断合并；发布有可追溯 SBOM |
| M7-5 ✅ | 数据与备份演练（v1.18.0 已完成） | 定期自动 `backup-drill` 并验证加密恢复；检查旧备份清理；补 SQLite 迁移/并发/回滚测试；大文件上传配额与清理策略 | 现有 badseed-ops | 每月自动演练通过并留记录；数据库恢复演练可人工复核 |
| M7-6 ✅ | 文档与运行手册（v1.18.0 已完成） | 更新部署、升级、回滚、备份恢复、模型配置、插件开发、排查手册；README 展示真实功能与截图，不堆空话 | 现有 docs | 新维护者按文档可在 30 分钟内本地启动并跑通测试 |

### M8 定位强化与长期项（P2，v1.19.0 已完成核心项）

| ID | 任务 | 说明 |
|---|---|---|
| M8-1 ✅ | 改试卷助手继续打磨（v1.19.0 已完成） | 题库模板 JSON 导出/导入共享（`badseed.exam-bank/v1`，导入校验与重名后缀、导出不含账号信息）；新增班级/学科跨考试趋势接口与可折叠成绩趋势卡（平均得分率、及格率、优秀率、首末变化，按学科/班级筛选，点击柱子切换考试）；复核抽屉继续复用已有 ←/→、j/k、S、Esc 快捷键及移动端拍题/框选流程，不重复实现 |
| M8-2 ⏸ | 多模态补齐（已评估暂缓） | 现有图片/PDF/Word/文本混合输入与 BYOK 语音识别/合成已覆盖当前需求；图片生成（BYOK）与实时语音对话按“不盲目加功能”原则暂缓，出现真实使用需求后再启动，不增加常驻复杂度 |
| M8-3 ✅ | 多模型对比与路由（v1.19.0 已完成） | 对比记录保存/历史载入/删除、72 小时只读公开分享与撤回、按输入字数与模型单价的成本粗估；`auto.routes` 与设置页展示快速/深度/看图三档实际模型及可用状态，沿用现有平台/BYOK 统一模型来源信息 |
| M8-4 ✅ | 个人工作台细节（v1.19.0 已完成） | 通知中心支持全部/未读筛选、按天分组、单条已读、全部已读并与全局未读角标同步；快捷指令、工作流模板库、插件专项市场、用户数据导出（`GET /api/export`）、PWA 离线队列已核对复用，不重复建设 |
| M8-验收 ✅ | 真实浏览器验收与回归（v1.19.1） | 修复 `/tools?tab=compare` 深链错误落到专项工具页；对比历史保留耗时/费用并显示问题，重新评审后再分享会另存新记录；设置页平台模型可用时不再误报“没有配置模型来源”，移动端三档路由徽标不再被拉满；E2E 冒烟加入深链、路由卡、对比入口、趋势展开、通知筛选与移动端对比/通知页覆盖 |

### 代码审计与竞品收口（v1.23.2，2026-12-27）

| 事项 | 结果 |
|---|---|
| 全仓静态与真实浏览器审计 | `go vet`、staticcheck、deadcode、全量 `go test ./...`、前端 lint/tsc 严格未使用检查、172 个前端 API 字面量路由核对、桌面+移动 27 个路由真实浏览器巡检；发现并修复 `/api/workspace/git/remotes` 在非 Git 工作区返回 400 的问题。 |
| 旧内容清理 | 移除旧品牌默认种子与占位、旧 `revert-hunk` 接口与死 helper、12+ 处不可达函数/字段/测试遗留、已弃用 OTel API、`legacy_health`、旧陶土令牌/终端配色/专项与分享打印强调色、旧截图目录；过期 v0.0.98 能力地图重写为 Nocturne 版四竞品对照。 |

### 资金计费二期与视觉交互升级（v1.25.0，2026-12-27）

| 事项 | 结果 |
|---|---|
| 部分退款与记录 | `pay_orders` 增 `refunded_micro`、新增 `pay_refunds`；支持多次部分退款（金额/原因/是否扣回），扣回写流水并回滚余额不足，退完转 `refunded`、未退完 `partially_refunded`；后台退款记录接口与弹窗、订单汇总展示部分退款笔数与累计已退 |
| 资金汇总与导出 | 新增 `/api/billing/summary`（累计入账/消耗/退款、近 30 天消耗、流水与订单数）与用户流水/后台订单/后台流水 CSV 导出（UTF-8 BOM、from/to/kind/q 筛选、最多 5000 条）；设置页展示汇总与部分退款进度、导出账单；余额归零发一次站内提醒 |
| 高清贴图与背景 | 生成并接入 `nocturne-botanical-hd.webp`（1920×1080）、`nocturne-seed-texture.webp`（1024×1024）、`nocturne-paper-hd.webp`（768×768，共约 660KB）；主页/登录高清植物背景+可读性暗幕，卡片/回答卡/登录卡/产物栏叠加真实纸纹；深浅主题同步 |
| 动态背景与物理 | 新增 `LivingBackdrop`：孢子微粒、菌丝连线、林间微光、指针斥力/按下旋涡物理，离屏与后台暂停、移动端减量、`prefers-reduced-motion` 固定种子静态帧 |
| 真实 3D 种子球 | 新增 `SeedOrb3D`：真实 WebGL UV 球体 + 1024 种子贴图 + PBR 风格光照/高光/菲涅尔/叶脉呼吸 + 3 层轨道环；拖拽惯性、自动慢转、方向键控制；懒加载、移动端不建立 WebGL 上下文、不可用回退 SVG；登录页/今日花园接入并避让标题 |
| 全站界面巡检 | 103 项真实浏览器检查与 45 张桌面/390px 截图：公开页、首页/对话、命令面板、资料库四页签与预览、工作区、自动化五页签、模板弹窗、工具四页签、改试卷、任务中心、设置三页签/账单/浅色主题、13 个后台页签、移动端抽屉；修复后台表格挤压与列宽，全部无控制台错误/横向溢出 |
| 测试与基线 | 全量 Go/vet/OpenAPI（412 路由/338 路径）/eval 9/9/race、前端 lint+严格 tsc+build、本地 E2E 8/8 0.000% + 175 + 14 全过；视觉脚本对 reduced-motion 静态帧可比 |
| 发布实收 | 提交 `01b6a13` 三端同步；release `20261227-114732`（sha256 `09e5e1c7907a3b3e3f95873802107afa7edf3ca5e4b2c16e9ad6ba240143e45b`）；主备 health `1.25.0`，入口 `assets/index-CTr9dDHO.js` + `assets/index-DG9z2lcg.css` 一致，WebP 贴图均 200 `image/webp`，OpenAPI `1.25.0/338 路径/412 操作`，公开冒烟 10/10 |

### 资金与计费模块补齐（v1.24.0，2026-12-27）

| 事项 | 结果 |
|---|---|
| 现状缺口 | 升级前模块只有固定 4 档下单、易支付回调与后台前 100 条订单：余额无流水、扣费不看实际余额、无退款/过期/续付/取消、无网关查单、档位不可配、无后台筛选分页/汇总/全站流水、兑换码无有效期/停用/备注，且支付未配置时空 key 可伪造回调、`Sscanf` 金额解析会把脏字符串当有效金额 |
| 账本与扣费 | 新增 `balance_ledger` 五类流水与单事务 `ApplyBalance/DebitBalance/AdjustBalance`，兑换码/充值/管理员调账/模型消耗/退款扣回全写流水；对话、改试卷、OCR、专项等平台扣费统一迁移 `chargePlatformUsage`；移除旧 `AddBalance` |
| 订单全生命周期 | `pay_orders` 增 `expires_at/refunded_at/refund_reason/refunded_by`，状态 `pending/paid/closed/refunded`；24h 过期、本人续付/取消、过期关闭仍可补入账、管理员查网关补入账/关闭/退款（扣回或仅登记）、全流程审计与通知；后台筛选分页 + 金额/笔数汇总 |
| 档位与支付安全 | 充值档位后台可配（`site_settings.pay_packages`，1–20 个整数元并排序校验）；严格金额解析拒脏值；回调缺少配置时 503 不再空 key 验签，补 `pid` 校验、保留失败 500 重试与 64KB 限制 |
| 兑换码管理 | 有效期天数、备注、停用/恢复与核销校验；后台生成/列表展示状态（未用/已停用/已过期/已用），已用不可停用 |
| 界面与验收 | 设置页支持订单续付/取消/过期/退款原因与资金明细分页；管理后台新增「资金流水」并升级支付订单、兑换码面板，修复 390px 订单行挤压；单测/race/全量 Go/OpenAPI/黄金评测/前端 lint+tsc+build/本地 E2E/真实浏览器 23 项全部通过（发布记录见 CHANGELOG） |
| 发布实收 | 提交 `e11f9f1` 三端同步；release `20261227-103358`（sha256 `2fbb96fe08a4bb5e9021064808e1f7d6a066a57940ea5a1140d8e58e338ca98d`）；主备 `/api/health` 均 `1.24.0`，入口 `assets/index-BQ64gRbp.js` + `assets/index-DHyPjQEj.css` 一致，OpenAPI `1.24.0/336 路径/410 操作`，新接口未登录 401，线上公开冒烟 10/10 |

### 深挖一致性与并发收口（v1.23.3，2026-12-27）

| 事项 | 结果 |
|---|---|
| 资金一致性 | 支付回调入账与兑换码核销均改为 SQLite 单事务：`CreditPayOrder` 订单 `pending→paid` 与余额增加同事务（8 路并发仅一次入账、失败回滚），`Redeem` 使用 `UPDATE ... RETURNING` 同事务入账；支付回调入账失败返回 500 触发网关重试 |
| 并发缺陷 | `-race` 复现并修复 `API.obsRuntime()` 首次初始化数据竞争（统一经 `sync.Once.Do`）及测试假 SSH 服务器 PTY 关闭/window-change 竞争；复查其余 `sync.Once` 懒初始化无同类问题 |
| 公共输入面 | 支付回调 `ParseForm` 前 64KB 上限；技能导入 1MB、插件 ZIP `maxPluginZipBytes+1MB` multipart 总大小上限；客户端事件上报与分享 OG 图 120 次/分钟限频；分享密码常数时间比较与 OG `nosniff` |
| 旧内容清理 | 删除零调用 `SearchFiles`/`MemoryForPromptWithQuery` 旧包装；文档路由计数修正 401→400；分享 OG、`/fresh`、文档预览过期页、对比/反馈公开提示页及答题卡/讲评讲义/成绩反馈窗口统一 Nocturne 主题（打印区保留白纸） |
| 测试稳定性 | PTY 重连测试改用输出完成标记、并行子智能体测试改用到达屏障、改试卷 40 份压测在 `-race` 下时限 180 秒、多模态画图断言等待最终正文追平、图片滚入视口并解码完成；`-race` 定位的真实竞态与假失败分开处理 |
| 验收与发布 | 全量 Go 测试、`go vet`、OpenAPI check、关键包与 API 并发/资金路径 `-race`、黄金评测基线 9/9、前端 lint/tsc/build、本地 E2E 8/8 视觉 0.000% + 175 smoke + 14 多模态全过；提交 `2d43dfa` 三端同步，release `20261227-094113`（sha256 `c1fe2ebafcd99fd0347cf9f927adedf47d4eda271713108a9237c7d044374caa`），主备线上均 `1.23.3` 且公开冒烟 10/10 |

### 全站视觉焕新 Nocturne Seed（v1.23.0 已完成）

| 任务 | 状态与说明 |
|---|---|
| 视觉方向与出图 | 用户嫌原界面普通，要求先逐界面出图；先输出 9 张高保真概念图（登录、对话、工作区、资料库、自动化、远程、设置、移动对话、移动资料库），方向定为「暗夜种子图书馆 / Nocturne Seed」并获确认。 |
| 全站实装 | 新增 `web/src/styles/nocturne.css`（令牌、纸张/玻璃作用域、壳层、登录双栏、今日花园、纸张回答卡、工作区纸张产物栏、页签/卡片/弹窗/命令面板/分享与移动端样式）+ `nocturne-botanical.svg` / `nocturne-grain.svg`；重写 `BrandMark` 并新增 `SeedOrb`；更新登录页、App 默认主题/编号侧栏/移动胶囊底栏、Chat 首页与今日花园、设置主题文案；PWA 图标（SVG/192/512/180/32）、`theme-init.js`、manifest 与 `index.html` 配色同步；管理后台 `/admin` 嵌入式单页叠入同一深林/纸张/嫩芽绿视觉；不新增后端接口，保留全部既有功能与选择器。 |
| 验收 | 本地 `local_e2e.py --visual`：8 张视觉基线 0.000% 通过、175 项 smoke 与 14 项多模态全过；桌面 1440/移动 390/浅色备选主题/访客门禁/工作流/对比/笔记/协议页真实浏览器实拍检查；线上部署后实拍刷新 README `docs/assets/screenshots/`。 |

### M9 远程工作区（P2，v1.20.0 启动、v1.21.0 完成全部主链路、v1.22.0 补齐本机直连）

| ID | 任务 | 状态与说明 |
|---|---|---|
| M9-1 ✅ | SSH 远程连接与安全边界（v1.20.0 已完成） | `remote_connections` 表 + `projects` 远程绑定字段；密码/私钥/口令用服务端主密钥派生的 AES-256-GCM 加密保存，接口永不明文回显；探测主机指纹（不发凭据）→ 用户核对 → 保存时严格固定校验（类型+指纹），指纹变化直接中止；禁止连接云元数据地址；SSH 连接失败/超时明确提示并记录最近测试结果；创建/更新/删除/绑定/测试/同步/文件写入/命令执行全部写审计，跨用户隔离。 |
| M9-2 ✅ | SFTP 文件、同步与远程端口转发（v1.20.0 已完成） | 基于成熟库 `github.com/pkg/sftp`（复用 `golang.org/x/crypto/ssh`）实现远程目录浏览、文本读取（1MB）、在线写入（2MB，原子临时文件+rename）；路径限定在项目远程根目录内，拒绝 `..`、控制字符、符号链接分量逃逸；双向同步清单 `.badseed/remote-manifest.json`，拉取/推送均支持 `dry_run`、冲突跳过与 `force` 强制覆盖，推送必须 `confirm=true`；跳过 `.git/.badseed/node_modules/.venv/__pycache__` 与未修改的内置技能；远程端口预览通过 SSH `direct-tcpip` 反向代理远端 `127.0.0.1:端口`，不转发 Badseed 登录 Cookie、不透传远端 `Set-Cookie`，响应体/超时受限。 |
| M9-3 ✅ | 远程命令、远程任务与统一会话（v1.20.0 已完成） | 远程命令在远程根目录执行，默认 30s/最长 60s、输出 1MB 上限、超时会话关闭；智能体新增 `remote` 工具（`status/list/read/write/exec/pull/push`），按项目工作目录定位绑定，每次调用自动重新建立 SSH 连接并校验指纹（断线后天然重连）；写远程/执行命令/拉取推送等有副作用动作在任何模式都必须人工确认且受注入高风险规则保护；拉取后的远程文件进入项目独立工作区，现有代码索引、检索、LSP、终端、任务断点续跑与智能体会话直接复用，无需第二套会话/索引。 |
| M9-4 ✅ | Docker / WSL 运行环境与交互式远程 PTY（v1.21.0 已完成） | 远程连接新增 `runtime`（`host` / `docker` / `wsl`）与 `runtime_target`（Docker 容器名 / WSL 发行版名）：Docker 通过 SSH 连到宿主机后用 `docker exec -i/-it <容器> sh -lc` 包装，WSL 通过 SSH 连到 Windows OpenSSH 宿主后用 `wsl.exe -d <发行版> -- sh -lc` 包装；命令、文件目录/读取/写入、同步与 PTY 都在目标容器/发行版内执行，沿用相同的远程根目录约束、符号链接拒绝、大小与数量上限和冲突保护；Docker/WSL 执行模式不依赖 SFTP 与 mtime 快路径，逐文件读取核对内容哈希。端口预览继续通过 SSH `direct-tcpip` 访问宿主机/Windows 回环上已发布或转发到 127.0.0.1 的端口。新增真实 SSH PTY 交互终端：`POST/GET /api/projects/{id}/remote/terminals`、`/stream` SSE（256KB 回放环、`since` 断线续传、`reset` 清屏重放）、`/write`、`/resize`、`/stop`，支持 vim/top 等全屏程序、窗口自适应、每项目最多 6 个运行中会话、会话输出日志（`.badseed/remote-pty/<id>.log`，8MB 上限）与启动/结束/停止审计；前端复用现有 `PtyTerminal`（增加自定义 API 基路径）实现远程终端面板，桌面与 390px 移动端验收通过。 |

| M9-直连 ✅ | 本机 Docker Engine API 与本机 WSL 传输（v1.22.0 已完成） | `remote_connections` 新增 `protocol=local` 与 `local_endpoint`（旧库迁移幂等）：本机 Docker 直接用标准库 HTTP 调 Docker Engine API（unix socket 或 127.0.0.1 回环 TCP，`/version` 探测 API 版本、校验容器存在且运行中、exec start 原始连接升级与 8 字节 multiplex 帧解析、TTY raw 流、resize 与 inspect 轮询退出码），本机 WSL 直接调用 `wsl.exe -d <发行版>`（`-- true` 验证、`sh -lc` 复用现有 execfs 脚本、`creack/pty` PTY）；复用现有项目绑定、远程文件/同步/命令/PTY、智能体 `remote` 工具与前端远程工作区面板（连接表单增加本机 Docker / WSL 选项），不新建第二套接口；本机执行仅管理员或 `BS_ALLOW_LOCAL_RUNTIME=1` 可用，Docker 端点拒绝非回环 TCP 与非法 unix 路径；假 Docker Engine API 与假 `wsl.exe` 的远程包/API 测试、本机 API 项目绑定端到端测试通过。 |

> 说明：M9 已全部落地；Docker / WSL 既支持经 SSH 宿主机接入远程场景，也支持 v1.22.0 的本机 Docker Engine API / 本机 WSL 直连（默认仅管理员）。

## 4. 批次与发布节奏建议

| 批次 | 内容 | 优先级 | 粗略工作量级 | 退出标准 |
|---|---|---|---|---|
| 第 1 批 | M0 基线 + M1-1 浏览器工具 + M1-3 持久恢复 + M1-5 网络/资源治理 | P0 | 约 5–8 人日 | 假模型 E2E 通过；浏览器可验收页面；任务可恢复；沙箱可限网/限资源 |
| 第 2 批 | M1-2 并行子智能体 + M1-4 PTY + M1-6/7 策略与注入防护 + M1-8 预算/厂商预设 | P1 | 约 5–7 人日 | 并行任务可取消/聚合；PTY 可用；安全测试通过 |
| 第 3 批 | M2 代码索引/LSP/多项目/Git 闭环 | P1 | 约 6–9 人日 | 真实中型仓库可索引、检索、rename、分支对比 |
| 第 4 批 | M3 DAG 工作流与触发器 | P1 | 约 4–6 人日 | 并行/条件/重试/Webhook 模板全通过 |
| 第 5 批 ✅ | M4 FTS5/向量检索/记忆治理（v1.15.0 已完成） | P1 | 约 4–6 人日 | 资料检索与引用可追溯；记忆可归档恢复 |
| 第 6 批 ✅ | M5 插件目录/权限/技能/MCP 生态（v1.16.0 已完成） | P1/P2 | 约 4–6 人日 | 目录安装升级与签名/权限校验通过；配置表单、技能启停与 MCP Server 实机验收通过 |
| 第 7 批 ✅ | M6 客户端/API/前端工程化（v1.17.0 已完成） | P2 | 约 4–6 人日 | CLI 全流程；OpenAPI 契约一致；前端工程检查通过 |
| 第 8 批 | M7 可观测/评测/供应链/备份演练 + M8 定位强化 | P1/P2 | 约 4–6 人日 | 指标可追踪、发布有评测基线、运维手册完整 |
| 第 9 批 ✅ | M9 远程工作区（v1.20.0 主链路 + v1.21.0 Docker/WSL 运行环境与交互 PTY） | P2 | 约 5–7 人日 | 凭据加密与主机指纹校验、SFTP 同步冲突保护、端口预览、远程命令、Docker/WSL 执行模式、交互终端与智能体工具通过测试及真实浏览器验收 |

说明：工作量级仅为个人开发节奏估算，实际按每批完成后的验证结果调整；优先顺序可因线上真实问题临时插队。

## 5. 每项任务的完成定义（DoD）

1. 优先采用公开标准或成熟库；确需自研时说明理由并补单元测试。
2. 新增/修改后端逻辑补对应测试；涉及数据库迁移、权限、沙箱、计费必须补异常与回滚测试。
3. 前端交互补真实浏览器验证，桌面 1440 与移动 390 均无溢出；重要页面跑视觉基线。
4. 安全边界变化必须做攻击路径测试（路径穿越、SSRF、注入、越权、资源耗尽）。
5. 文档、CHANGELOG、能力清单、帮助页同步更新；版本号遵循 SemVer（当前 1.x 阶段：常规修复 PATCH，新增兼容能力 MINOR，不兼容清理 MAJOR）。
6. 发布前跑：`go vet ./... && go test ./... -count=1`、`npm run build`、关键 E2E；部署后核对 `/api/health` 版本、sandbox 状态与真实页面回归。

## 6. 当前后续建议

1. **M8-2 多模态已完成（v1.22.0）**：BYOK/平台图片生成接入对话 `/image` 与文件库；Realtime WebSocket 低延迟语音对话与文字回写完成，保留轮次通话兜底；后续按真实模型服务商兼容性做小步维护。
2. **前端维护与性能**：超大视图组件与超长列表按真实性能数据继续细分/虚拟化；v1.21.1 已把 ESLint 警告清零（0 errors / 0 warnings）、补齐弹窗/可点击卡片/会话行的可访问性语义与 hooks 依赖清理，8 张视觉基线改为本地种子环境可复现更新（`local_e2e.py --visual --skip-smoke`，8/8 差异 0.000%），本地完整 E2E 175 项（含移动端连续旅程）全部通过。
3. **全站视觉焕新已完成（v1.23.0）**：Nocturne Seed 暗夜种子图书馆已按确认概念图实装到全站与移动端，默认深林墨夜 + 晨雾纸光备选主题，PWA 图标/首帧主题/文档截图同步刷新；后续维护新组件时复用 `styles/nocturne.css` 纸张/玻璃作用域与 `docs/DESIGN.zh-CN.md` 令牌。
