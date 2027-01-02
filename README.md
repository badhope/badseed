<p align="center">
  <img src="web/public/icon.svg" width="88" alt="Badseed logo" />
</p>

<h1 align="center">Badseed</h1>
<p align="center"><strong>把想法种下的个人 AI 工作台</strong><br/>一个 Go 单二进制 + React SPA 的自托管 AI 助手，把对话、智能体、工作区、自动化与教学内容装进同一套轻量界面。</p>

<p align="center">
  <a href="https://bs.badhope.top"><img alt="Online" src="https://img.shields.io/badge/online-bs.badhope.top-1c3a2e?style=flat-square" /></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-MIT-c7502e?style=flat-square" /></a>
  <img alt="Go" src="https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white" />
  <img alt="React" src="https://img.shields.io/badge/React-18-149ECA?style=flat-square&logo=react&logoColor=white" />
  <a href="https://github.com/badhope/badseed/stargazers"><img alt="GitHub stars" src="https://img.shields.io/github/stars/badhope/badseed?style=flat-square&color=1c3a2e" /></a>
  <a href="https://github.com/badhope/badseed/issues"><img alt="Issues" src="https://img.shields.io/badge/PRs-welcome-c7502e?style=flat-square" /></a>
  <a href="https://starbridge.badhope.top/p/badhope/badseed"><img alt="StarBridge 星桥 · 本站帮点" src="https://starbridge.badhope.top/badge/2.svg" /></a>
</p>

<p align="center">
  <a href="https://bs.badhope.top"><strong>在线体验</strong></a> ·
  <a href="https://github.com/badhope/badseed">GitHub</a> ·
  <a href="https://gitee.com/badhope/badseed">Gitee</a> ·
  <a href="https://gitcode.com/badhope/badseed">GitCode</a> ·
  <a href="docs/ARCHITECTURE.zh-CN.md">架构说明</a> ·
  <a href="docs/DESIGN.zh-CN.md">视觉与设计</a> ·
  <a href="docs/CHANGELOG.zh-CN.md">变更记录</a> ·
  <a href="docs/RUNBOOK.zh-CN.md">运行手册</a> ·
  <a href="docs/MAINTENANCE-AUDIT.zh-CN.md">代码审计与清理</a> ·
  <a href="docs/CODEX-PARITY-PLAN.zh-CN.md">Codex 对标路线</a> ·
  <a href="docs/ZCODE-PARITY-PLAN.zh-CN.md">ZCode 全量对标计划</a> ·
  <a href="docs/ACP.zh-CN.md">ACP 编辑器接入</a> ·
  <a href="docs/DESKTOP-MOBILE-PWA.md">跨端形态评估</a> ·
  <a href="docs/ACCESSIBILITY-AUDIT.zh-CN.md">无障碍审计</a>
</p>

> **在线站点**：<https://bs.badhope.top>（免登录可直接试用；正式使用建议注册并接入自己的模型 / 搜索 / 语音服务）
> **代码仓库**：GitHub 主库 [badhope/badseed](https://github.com/badhope/badseed)，同步镜像到 [Gitee](https://gitee.com/badhope/badseed) 与 [GitCode](https://gitcode.com/badhope/badseed)
> **当前版本**：`v1.47.4`，可在 `GET /api/health` 查看

## 为什么是 Badseed

大多数“AI 助手”停留在聊天框：回答完就结束，文件、任务、资料和提醒散落在不同页面。Badseed 把「一次对话」继续推进成「可执行的工作」：

- **对话不是终点**：回答可以存进笔记、带进工作区继续执行、分享成只读页、导出，或作为上下文继续追问。
- **智能体真的能动手**：受控工作区里读写文件、运行命令、调用技能 / MCP / LSP、编辑补丁；**自托管任务云**（v1.44.0：任务可选本机 / 并行工作树 / 远程 SSH 运行环境，远程任务带逐次审批约束并产出测试、Token、费用、审批与改动报告；任务中心详情抽屉在手机和桌面都能看步骤、批一次工具调用、逐文件复核与触发代码审查预检）；**远程工作区**通过 SSH 接入服务器目录（AES-256-GCM 加密凭据、主机指纹固定校验、SFTP 浏览/编辑/拉取推送、冲突保护、远程命令、交互式 PTY 终端与端口预览），支持直接 SSH 主机、经 SSH 宿主接入的 Docker 容器与 WSL 发行版，并可用本机 Docker Engine API 直连（unix socket / 127.0.0.1 回环）或本机 WSL 传输（仅管理员或显式开关，复用同一套连接/绑定/文件/同步/PTY/智能体 `remote` 工具）；拉取后复用本地索引、检索与统一会话；内置官方 Playwright MCP 浏览器，可真实打开网页、点击并截图验收；命令策略会对脚本正文做 AST 预检；支持 Plan 只读模式、审批、快照与逐文件回滚。
- **自带 Key，按你的方式用模型**：不绑定单一厂商；文本模型、看图模型、联网搜索、语音识别与语音合成、图片生成（`/images/generations`）与实时语音对话（Realtime WebSocket）都可以接自己的 OpenAI 兼容服务。Key 只属于当前账号，服务端加密保存、页面只显示尾号。
- **教学场景不是外挂**：改试卷助手支持整卷原图、题框定位、标准答案 / 评分标准、逐题复核、批量班级批改与 XLSX 导出。
- **看上去也像一件作品**：全站采用 **ZCode Neutral 中性视觉系统**——浅色 `#FAFAFA` 默认 + 中性深色主题，细边框、低圆角、无纹理/3D 装饰；侧栏、对话、工作区、资料库、自动化、远程工作区、设置、登录与后台统一，并提供「舒适 / 紧凑」密度与「减少动效」无障碍偏好。
- **手机、电脑和终端都当主力**：响应式布局、抽屉导航、胶囊快捷底栏、44px 触控目标、PWA 离线阅读最近对话与断网补发队列；另有 **Badseed Desktop Windows 轻客户端**（约 8 MB 单 EXE，使用系统 WebView2，托盘常驻 / 全局热键 / 桌面通知 / 开机自启，复用同一套服务端，`desktop/windows/`）、**`badseed-cli tui` 终端工作台**（流式任务、审批、斜杠命令与会话恢复，适合 macOS / Linux / 服务器终端）、**`badseed-cli acp` 编辑器协议适配**（用 ACP 把同一套智能体接入 Zed 等支持 ACP 的编辑器）与 **VSCode 轻量扩展壳**（`extensions/vscode/`，复用 `badseed-cli app-server` JSON-RPC，连接/任务/会话/审批）。
- **开源自托管**：Go + SQLite 单二进制，前端静态构建，一个数据目录就能跑；适合放到自己的服务器或 NAS。

## 功能总览

| 模块 | 你能做什么 |
| --- | --- |
| 💬 对话 | **GPT / 豆包式对话首页与输入栏（v1.46.0）**：品牌标 + 问候空态、大圆角单卡输入栏、常驻「+ / 深度思考 / 联网搜索 / 工作区」开关、模型选择与发送靠右；上传 / 资料库 / 助手 / 润色 / 多模型对比 / AI 绘图 / 语音等能力收进「+」双列菜单；消息操作图标化（复制 / 朗读 / 重答 / 赞 / 踩）并把分支 / 存笔记 / 导出收进更多菜单；侧栏「最近」按置顶 / 今天 / 昨天 / 7 天内 / 更早分组；多模型流式对话、附件与图片、联网搜索、资料 / 笔记 / 记忆统一检索与可点击引用、助手、语音输入 / 语音对话（低延迟 Realtime WebSocket，自动回退轮次通话）、`/image` 图片生成、消息分支 / 回退 / 分享 / 导出、对话内润色 |
| 🧰 工作区 · 智能体 | 每用户隔离目录，**多项目工作区**（每个项目独立目录、`AGENTS.md`、策略、hooks、插件、技能、LSP 配置、索引、快照与产物；工作区项目切换器，旧项目兼容主工作区）；`ls / read / write / edit / grep / glob / bash / webfetch / skill / lsp / format / todowrite / apply_patch / diagnose / generate_doc / task / repomap / codeindex / MCP`；**基于 tree-sitter 的增量代码索引**（Go / TypeScript / TSX / JavaScript / Python，按文件 hash 只解析变化文件，符号 / 调用与类型引用 / import 入独立 SQLite，忽略规则与 2 万文件上限，重启不丢）；`codeindex search` 支持自然语言/关键词代码搜索（默认本地 SQLite FTS5 + 中文二元分词，结果带文件、行号、符号与片段；用户可在设置里用自带 embedding 模型开启关键词 + 向量混合检索，关闭或失败自动退回关键词，代码块只发给用户自己的模型地址）；`repomap` 已升级为索引驱动，输出模块摘要、入口文件、测试映射、热点调用/依赖与文件符号地图；**LSP 能力补齐**（v1.7.0：诊断缓存、workspace/document symbols、跨文件 rename、codeAction 预览/应用、批量 references，6 类语言服务器配置向导与安装指引；`format` 优先 LSP edits，无 LSP 时符号/大纲回退 codeindex）；内置官方 Playwright MCP 浏览器（`mcp__browser__*`，支持导航 / 点击 / 输入 / 快照 / 截图，截图落到 `browser-output/`）；**Git 与协作闭环**（v1.9.0：复用现有 Git 沙箱与仓库面板，新增 fetch / 快进 pull / 普通 push，push 必须人工确认且自动模式、策略放行和“全部允许”都不能绕过；分支对比显示领先/落后、提交、文件统计与差异；确定性生成可编辑的 PR/MR 草稿；GitHub 支持 `gh auth login` / `GH_TOKEN`，GitLab 支持 `glab auth login` / `GITLAB_TOKEN`，Gitee / GitCode 支持环境变量令牌 API；不在服务端保存明文密码，无凭据时给出中文配置指引）；**按工作区配置沙箱网络（允许 / 白名单代理 / 断网）与 CPU、内存、PID、命令超时、磁盘配额**，cgroup v2 限制并返回中文限制原因；**工具输出统一标记为不可信数据并隔离提示注入**，疑似注入后高风险操作强制人工确认；**单任务可设 Token / 金额 / 轮数 / 时长预算**，超预算自动停止并说明原因；模型返回非法工具调用或空响应自动纠正重试，仍失败给出中文报错；**文件与差异体验**（v1.10.0：大文本超过 256KB 截断预览并可下载原文件，二进制文件展示前 256 字节十六进制摘要，图片显示类型与像素尺寸，HTML/PDF 流式预览；任务改动按文件折叠、逐文件与逐差块接受/拒绝、全选批量处理与冲突提示；删除文件进入最近删除回收站，可恢复并提示同名冲突）；自动 / 确认 / 先规划模式；后台任务、实时事件、超时取消、快照回滚、逐编辑版本历史、产物预览下载 |
| 🛰️ 任务云 · 代码审查 | 任务创建支持 `local / worktree / remote`，远程任务复用 SSH/Docker/WSL 连接与审计并自动注入远程执行守则；`GET /api/agent/tasks/{id}/report` 汇总轮数、耗时、测试/构建检查、审批、Token、预算费用与改动；任务详情抽屉展示待确认审批、步骤日志、子智能体、逐文件 diff 复核；`POST /api/agent/tasks/{id}/review/analyze`、`/api/review/analyze`、`/api/projects/{id}/review/analyze` 做确定性风险分级、逐文件 findings、补丁建议与建议测试命令（始终 `requires_human_merge=true`，不替代人工合并） |
| 🧠 上下文与记忆 | 系统提示、`AGENTS.md`、助手提示词、个人资料、自动记忆提取、**记忆治理**（归档 / 恢复 / 回收站、版本历史与回退、来源对话/文件链接、置信度、重复合并建议、项目级与全局隔离，v1.15.0）、**知识库混合检索**（资料 / 笔记 / 记忆统一 SQLite FTS5 关键词 + 可选 BYOK embedding 向量 + 同义词召回，引用带偏移 / 片段并可定位高亮；上传 / 重新解析 / 删除 / 笔记与记忆变更自动增量更新，索引状态、分块配置、重建与向量生成，v1.15.0）、资料库 RAG、长上下文自动压缩 |
| 🧩 助手 · 技能 · 插件 | 官方与自建助手、**4 个内置角色模板**；工作区 Skills（16 个内置技能、标准 `SKILL.md` 导入、启用/禁用、项目级覆盖，v1.16.0）、Python 事件插件（`.badseed/plugins/*.py`）、事件钩子、LSP 配置可视化与安装向导；**Agent Plugins 1.0 专项市场与远程目录**（目录源管理、checksum + 可选 Ed25519 签名校验、`mcp/network/files/scripts` 权限清单与实际检测、安装/升级权限变化确认、JSON Schema 配置表单与 `${config.key}` 占位符、导出/导入，v1.16.0）；**Badseed 作为 MCP Server**（`/api/mcp`，官方 MCP Go SDK、Streamable HTTP、令牌作用域与写入审计，v1.16.0） |
| 📚 我的文件与笔记 | 上传、OCR 抽取、正文预览、重新解析、下载；文件夹与标签批量整理、多选删除、从资料库选中最多 3 个文件直接「带引用提问」；资料 / 笔记 / 记忆统一引用，HTML / MD / PDF / DOCX / XLSX / PPTX 正文抽取，v1.15.0；回答存为笔记、编辑、导出 PDF、继续发给助手 |
| ⏰ 自动化 | 定时提醒 / 重复规则 / `.ics` 导出、AI 定时简报、网页变化监控、RSS 订阅、**工作流 DAG**（依赖图、并行分支、条件跳过、失败重试、单步超时、启动输入与输出 JSON Schema、独立步骤上下文、`{{steps.id.output}}` 引用、人工确认、定时 / Webhook 入站 / RSS 与网页监控 / 任务完成触发、每流程时区与中国法定工作日历、步骤独立执行日志与耗时/模型/Token/费用统计、失败分支重跑并沿用已完成步骤、历史运行筛选与 CSV 导出，v1.13.0；13 个内置模板与可移植文档（badseed.workflow/v1 JSON/YAML 导入导出、搜索与分类模板库、导入预览/重名建议、导出不含凭据，v1.14.0））、站内通知（未读筛选、按天分组、单条/全部标为已读、角标同步，v1.19.0）、Web Push、Webhook |
| 🧪 改试卷助手 | 整卷原图、手动画题框或 AI 框选、标准答案与评分标准模板、逐题打分与评语、复核抽屉（←/→、j/k、S、Esc 快捷键）、批量班级批改、XLSX 导出、家长分享；**题库模板 JSON 导出/导入共享**（`badseed.exam-bank/v1`，导入校验与重名后缀，导出不含账号信息）与**班级/学科跨考试成绩趋势**（平均得分率、及格率、优秀率、首末变化，按学科/班级筛选，点击柱子切换考试，v1.19.0） |
| ⚖️ 多模型对比 | 同一问题并排问两个模型，支持交换、评判；不可用模型明确禁用并引导到设置添加；**对比记录保存/历史/删除、72 小时只读公开分享与撤回、按输入字数与模型单价的成本粗估**（v1.19.0）；设置页展示快速/深度/看图三档自动路由规则与实际模型 |
| ⚙️ 设置与能力 | **ZCode Neutral 中性主题**（浅色 `#FAFAFA` 默认 + 中性深色，设置页可切界面密度「舒适 / 紧凑」与「减少动效」，PWA manifest 同步中性色）、**自定义快捷键**（6 个动作、按键捕获、冲突检测、恢复默认）、**快捷指令管理**（示例/变量、排序、启用禁用）、**外部 Agent 配置导入**（AGENTS.md / skills / commands 粘贴或选文件，不执行脚本）、账号、**余额与充值**（动态档位/渠道、待支付订单续付与取消/过期时间、已退款原因、部分退款进度、**资金汇总**（累计入账/消耗/近 30 天）、**资金明细流水**分页与变动后余额、账单 CSV 导出，v1.25.0）、API 令牌（CLI / SDK）、通知推送、问题反馈、数据导出、快捷指令、模型 / 语音 / 图像 / 实时语音 / 搜索配置、**逐项真实能力自检**、**快速/深度/看图三档自动路由可视化**（v1.19.0）、PWA 安装 |
| 🪟 Windows 桌面端 | **Badseed Desktop v1.0.3**（`desktop/windows/`，GitHub Release `desktop-v1.0.3`）：约 8 MB 单 EXE + 系统 WebView2，不捆绑 Chromium、不复制前端；连接页 `/api/health` 校验与最近服务器、启动预检与离线回退、中文友好网络/证书错误、切换服务器确认、子路径部署未读通知与隐藏窗口宿主动轮询、窗口最小尺寸与位置记忆、托盘当前站点标记/长地址压缩/关于对话框、托盘常驻、`Ctrl+Alt+B` 全局热键（前台隐藏/遮挡前置）、未读托盘气泡与退出清未读、单实例前置、开机自启与离线自动重试、站外链接交给系统浏览器、GitHub Releases 更新检查、`--self-check` / `--ui-smoke`（真实 Windows 覆盖离线回退、自动重试与 `/badseed` 子路径）|
| 🔌 客户端与开发接入 | `badseed-cli`（任务 `run/watch/task/resume/cancel/approve`、工作区 `workspace/git`、`workflow/memory/models`、`completion`、`app-server`、`acp`，统一 `--json` 与 0–7 退出码）、**交互式终端工作台 `badseed-cli tui`**（v1.26.0 起，v1.27.0 进阶：Bubble Tea 全屏界面、流式任务与工具步骤、审批 `y/n`、斜杠命令、会话恢复、模型/模式/项目切换；`@` 工作区文件补全、运行中输入排队并自动续跑、会话关键词搜索与按标题恢复、`/review` 逐文件改动复核；v1.44.0 补 `/tasks` 多任务切换与子智能体树、`/rename` 会话重命名、审批完整 diff/写入预览、复核语法高亮；截图见下）、**ACP 编辑器接入 `badseed-cli acp`**（v1.28.0：基于 `github.com/coder/acp-go-sdk` v0.20.0 的 stdio Agent，支持 `initialize / session/new|load|prompt|set_mode|close|cancel`、文本与嵌入上下文、工具步骤流、`session/request_permission` 审批、权限模式与历史回放；v1.45.0 补 `session/list|delete|resume`、`model` / `reasoning` config options 与客户端 `fs.readTextFile` 资源读取代理，v1.47.0 支持 `systemPrompt` append 模式（仅追加、≤8000 字、系统级注入），复用 Go SDK/SSE/审批/工作区，详见 [docs/ACP.zh-CN.md](docs/ACP.zh-CN.md)）、Go SDK、**OpenAPI 3.1 契约**（`GET /api/openapi.json` / `docs/openapi.json`，SSE 版本头 `X-Badseed-SSE-Schema: badseed.sse.v1`、回调签名与令牌作用域写入文档）、stdio JSON-RPC app-server（`badseed.app-server.v1`）、智能体 `generate_doc` 文档生成工具（Word / PPT / Excel / PDF，v1.17.0）；对标 Codex 的分阶段路线见 [docs/CODEX-PARITY-PLAN.zh-CN.md](docs/CODEX-PARITY-PLAN.zh-CN.md)，对标 ZCode 的全量能力矩阵与自主待办队列见 [docs/ZCODE-PARITY-PLAN.zh-CN.md](docs/ZCODE-PARITY-PLAN.zh-CN.md) |
| 🛡️ 管理后台 `/admin` | 概览、**可观测性**（实时指标、分钟趋势、慢请求/5xx、trace 查询、外部探测与告警、客户端错误/Web Vitals、备份演练与上传清理状态）、邀请发码、用户、模型通道、外部服务、价目表、**兑换码**（有效期/备注/停用恢复）、**支付订单**（动态充值档位、状态/邮箱/订单号筛选分页、金额笔数汇总、网关查单补入账、关闭、多次部分退款扣回/仅登记、退款记录、CSV 导出）、**资金流水**（全站五类流水与搜索分页、CSV 导出）、调用日志、站点与反馈、审计日志 |
| 📈 可观测性与运维 | OpenTelemetry Go SDK + Prometheus `/metrics`（管理员令牌保护）：HTTP 请求/延迟/错误率、SSE 连接、任务时长、模型耗时/首字延迟、工具失败率；`X-Trace-Id` 贯穿请求→任务→工具/模型调用，`agent_tasks.trace_id` 持久化，管理后台按 trace id / 任务 ID 查 span 树；JSON 结构化日志（`log/slog` 自动脱敏令牌/Key/密码，10MB 滚动保留 5 份）；慢请求与 5xx 滚动持久化（`logs/slow-requests.jsonl`），客户端错误持久化（`logs/client-events.jsonl`）；外部健康入口/隧道/备份定时探测，状态变化与持续失败通过站内通知/Webhook/Web Push/邮件告警；每日自动备份演练（可恢复校验 + AES-256-GCM 加密回环 + 旧备份清理）；孤儿上传清理策略与可配置配额；Agent 黄金评测集 13 场景基线（9 个基础 + 4 个真实 Go 仓库任务，均执行真实 `go test ./...`；`badseed-ops eval` / `docs/eval/golden-baseline.json`）；`govulncheck`、`npm audit`、Dependabot、固定摘要基础镜像、Go/npm CycloneDX SBOM 与发布包 SHA-256 校验（v1.18.0） |

## 界面预览

> 截图取自线上真实界面（ZCode Neutral 中性主题）：桌面首页、手机首屏与输入栏「+」菜单为 v1.46.0 打磨后界面，其余沿用 v1.44.0 线上界面；图片位于 [`docs/assets/screenshots/`](docs/assets/screenshots/)。

| 桌面首页 | 手机首屏 |
| --- | --- |
| ![桌面首页](docs/assets/screenshots/home-desktop.png) | ![手机首屏](docs/assets/screenshots/home-mobile.png) |

| 输入栏「+」能力菜单（v1.46.0） | 设置页 · 外观与无障碍 |
| --- | --- |
| ![输入栏能力菜单](docs/assets/screenshots/chat-more-menu-v1.46.0.png) | ![设置页](docs/assets/screenshots/settings-desktop.png) |

| 管理后台 · 登录页 | 任务中心 · 桌面 |
| --- | --- |
| ![管理后台](docs/assets/screenshots/admin-login.png) | ![任务中心](docs/assets/screenshots/tasks-desktop.png) |

| 任务详情 · 移动端 | 任务详情 · 桌面抽屉 |
| --- | --- |
| ![任务详情](docs/assets/screenshots/task-detail-mobile.png) | ![任务详情](docs/assets/screenshots/task-detail-desktop.png) |

| 代码审查预检（真实任务） |
| --- |
| ![代码审查预检](docs/assets/screenshots/task-review-desktop.png) |

## 架构

![Badseed 架构总览](docs/assets/architecture.svg)

```mermaid
flowchart LR
    B[浏览器 / PWA<br/>React + Vite] -->|REST + SSE| API[Go HTTP API<br/>鉴权 / 限流 / 计费]
    API --> R[Agent Runtime<br/>Plan / 工具 / 审批]
    R --> W[Workspace<br/>bwrap 沙箱 / 快照 / 版本]
    R --> M[MCP Client<br/>官方 Go SDK]
    R --> P[模型通道<br/>自带 Key / 平台渠道]
    API --> DB[(SQLite)]
    API --> SVC[搜索 / 语音 / SMTP / Web Push]
    API --> EX[改试卷 / 自动化 / 文件 / 笔记]
```

- **前端**：React 18 + TypeScript + Vite，SPA；`web/src/views/` 按功能分视图，`web/src/api.ts` 统一请求、超时与错误分类。
- **后端**：Go 单二进制；`server/internal/api` 提供 REST + SSE；`workspace` 管理工作区与沙箱；`remote` 基于 `golang.org/x/crypto/ssh` 与 `github.com/pkg/sftp` 管理 SSH/SFTP 远程工作区；`mcpclient` 使用官方 MCP Go SDK；`safehttp` 负责外网访问的 SSRF 防护。
- **数据**：SQLite（WAL）+ 用户工作区目录；备份位于数据目录下 `backups/`。
- 详见 [docs/ARCHITECTURE.zh-CN.md](docs/ARCHITECTURE.zh-CN.md)、[docs/DESIGN.zh-CN.md](docs/DESIGN.zh-CN.md) 与 [docs/MAINTENANCE-AUDIT.zh-CN.md](docs/MAINTENANCE-AUDIT.zh-CN.md)。

## 快速开始

### 方式一：本地运行

前置：Go 1.26+、Node.js 22+、C 编译器（如 gcc，tree-sitter 代码索引为 CGO 依赖，只在构建时需要）；Linux 上建议安装 `bubblewrap` 以启用严格工作区隔离（没有也能运行，会降级）。

```bash
git clone https://github.com/badhope/badseed.git
cd badseed

# 1. 构建前端
cd web && npm ci && npm run build && cd ..

# 2. 启动服务（开发模式，数据写到 server/data）
cd server
export BS_SECRET="$(openssl rand -hex 32)"
export BS_DEV=1
go run ./cmd/badseed
# 打开 http://127.0.0.1:4400
# 需要管理后台：另开终端在 server/ 下执行 go run ./cmd/badseed promote you@example.com
```

完整部署、升级回滚、备份恢复、模型配置、插件开发与排查步骤见 [docs/RUNBOOK.zh-CN.md](docs/RUNBOOK.zh-CN.md)。

生产构建：

```bash
cd server
CGO_ENABLED=1 go build -trimpath -tags "netgo,osusergo" -ldflags="-s -w -linkmode external -extldflags '-static'" -o ../badseed ./cmd/badseed
cd ..
BS_SECRET="$(openssl rand -hex 32)" BS_DEV=0 BS_ADDR=127.0.0.1:4400 BS_WEB_DIR=./web/dist BS_DATA_DIR=./data ./badseed
```

### 方式二：Docker Compose

```bash
cp deploy/.env.example deploy/.env
# 编辑 deploy/.env，至少设置 BS_SECRET（随机长字符串）
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d --build
# 默认只监听 127.0.0.1:4400，由外层 Nginx / Caddy 负责 HTTPS
```

`deploy/nginx.badseed.conf` 提供反向代理与安全响应头模板，部署前请将其中的 `badseed.example.com` 换成你的域名。

### 方式三：一键安装脚本与离线文档站

```bash
# systemd 主机安装（自动生成 /etc/badseed-v2/badseed.env 随机密钥；可选同时写入 Nginx 配置）
sudo bash deploy/install.sh systemd --domain badseed.example.com --with-nginx
# 已有 Docker Engine 的主机（生成 deploy/.env 后 compose 构建启动）
bash deploy/install.sh docker
# 仅构建离线静态文档站到 docs-site/（无外部 CDN，需 Python markdown 包）
python3 deploy/build_docs_site.py --out docs-site --clean
```

`deploy/install.sh` 只含通用部署步骤，不包含任何服务器地址或密钥；`deploy/badseed-v2.service` 为最小权限 systemd 单元（`bsv2` 用户、`ReadWritePaths=/var/lib/badseed`、cgroup v2 委派），`deploy/nginx.badseed.conf` 含 `/docs/` 静态站点 alias。systemd 模式需在目标主机以 root 执行。

### 方式四：Windows 桌面客户端

从 GitHub Releases 下载 `BadseedDesktop-windows-amd64.exe`（标签 `desktop-v1.0.3`），校验 SHA-256 后双击运行即可，无需安装。客户端使用 Windows 自带的 WebView2，首启会显示连接页，输入官方地址或你的自托管实例地址并确认 `/api/health` 即可进入；若上次服务器暂不可达会自动回到连接页显示原因。源码、构建脚本与详细说明见 [`desktop/windows/README.md`](desktop/windows/README.md)。

### 首次使用

1. 打开站点，注册账号或使用免登录访客模式（访客数据只保留在当前浏览器会话）。
2. 进入 **设置 → 模型与能力**，添加你的模型服务（OpenAI 兼容 `/v1` 地址、API Key、模型名）。
3. 在「能力自检」点 **模型 / 联网搜索 / 语音** 等任意一项，确认接口真的可用；未配置的项会直接带你去对应配置。
4. 回到首页开始对话，或把回答带进 **工作区** 交给智能体继续执行。

## 配置

后端从环境变量读取配置；完整示例见 [`deploy/.env.example`](deploy/.env.example)。

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `BS_SECRET` | 开发默认值（生产会拒绝启动） | 会话与密钥加密主密钥，必须使用高强度随机串 |
| `BS_ADDR` | `127.0.0.1:4400` | 监听地址；容器内为 `0.0.0.0:4400` |
| `BS_DATA_DIR` | `./data` | SQLite、附件、工作区与备份目录 |
| `BS_WEB_DIR` | `../web/dist` | 前端构建产物目录 |
| `BS_DEV` | `1` | 生产必须设为 `0` |
| `BS_DEV_ECHO` | `0` | 仅本地开发：登录验证码回显到浏览器 |
| `BS_INVITE_ONLY` | `0` | 设为 `1` 时仅允许受邀邮箱登录 |
| `BS_PUBLIC_URL` | 空 | 对外访问地址，用于生成邮件链接与 VAPID |
| `BS_MAX_UPLOAD_MB` | `20` | 单文件上传上限 |
| `BS_FREE_DAILY` | `20` | 每日免费对话次数（访客 / 免费额度） |
| `BS_STT_BASE` / `BS_STT_KEY` / `BS_STT_MODEL` | 空 / 空 / `whisper-1` | 平台语音识别（OpenAI 兼容） |
| `BS_TTS_BASE` / `BS_TTS_KEY` / `BS_TTS_MODEL` / `BS_TTS_VOICE` | 空 / 空 / `tts-1` / `alloy` | 平台语音合成（OpenAI 兼容） |
| `BS_SEARCH_PROVIDER` | 空 | `bing` / `searx` / `bocha` |
| `BS_SMTP_HOST` / `BS_SMTP_PORT` / `BS_SMTP_USER` / `BS_SMTP_PASS` / `BS_SMTP_FROM` | 空 | 登录验证码与通知邮件 |
| `BS_VAPID_SUBJECT` | 空 | Web Push 联系邮箱（`mailto:`） |
| `BS_BROWSER_MCP` | 自动 | 内置官方 Playwright MCP 浏览器开关；设为 `off` 关闭 |
| `BS_BROWSER_MCP_COMMAND` | `playwright-mcp` | 浏览器 MCP 可执行文件路径（默认从 PATH 查找） |
| `BS_PLAYWRIGHT_BROWSERS_PATH` | `/usr/local/share/ms-playwright` | Playwright Chromium 安装目录，需在 bwrap 沙箱可见的只读系统路径下 |
| `BS_SANDBOX_STRICT` | `0` | 设为 `1` 时 bwrap 不可用直接拒绝执行命令；生产由 systemd drop-in 开启，断网/白名单模式也始终 fail-closed |
| `BS_SLOW_REQUEST_MS` | `800` | 慢请求阈值（毫秒）；超过阈值的请求写入 `logs/slow-requests.jsonl` 并输出结构化日志 |
| `BS_ALERT_PROBE_URLS` / `BS_TUNNEL_URL` / `BS_PUBLIC_URL` | 空 | 外部健康探测地址（逗号分隔，可写主入口/隧道；不写路径自动补 `/api/health`）；都不填则只检查备份状态 |
| `BS_HEALTH_PROBE_INTERVAL_SEC` | `300` | 外部探测与备份检查间隔（秒），设为 0 关闭定时探测（仍可手动触发） |
| `BS_ALERT_EMAIL` | 空 | 告警接收管理员邮箱；空则取首个未禁用管理员。告警通过站内通知/Webhook/Web Push/邮件发送 |
| `BS_ALERT_COOLDOWN_SEC` | `1800` | 同一目标持续失败时重复告警的冷却时间（秒） |
| `BS_BACKUP_MAX_AGE_HOURS` | `30` | 最新备份超过该小时数视为备份异常并告警 |
| `BS_ALLOW_LOCAL_RUNTIME` | `0` | 设为 `1` 时允许非管理员创建本机 Docker / WSL 连接（默认仅管理员；本机连接只允许 Docker 或 WSL） |
| `BS_DEV_ALLOW_PRIVATE_MODELS` | `0` | 仅当 `BS_DEV=1` 时生效的本地调试/E2E 开关：允许把回环地址配置为模型/能力地址；生产必须关闭 |
| `BS_FILE_QUOTA_MB` | `1024` | 每个用户的上传空间配额（MB） |
| `BS_UPLOAD_RETENTION_DAYS` | `30` | 未被聊天消息/知识库/试卷/记忆引用的上传文件自动清理天数；0 关闭自动清理 |

> **沙箱依赖准备**（自托管服务器，一次性）：安装 `bubblewrap` 与 `socat`；资源限制需要 cgroup v2 且 systemd 服务开启 `Delegate=yes`（`deploy/deploy.sh` 会自动写入 drop-in 并安装依赖）。工作区网络策略在「助手与技能 → 沙箱与资源限制」或 `GET/PUT /api/sandbox` 配置。
>
> **浏览器依赖准备**（自托管服务器，一次性）：安装 Node.js 20+ 与 `@playwright/mcp`，再执行 `npx playwright install --with-deps chromium`（确保 `chromium-<build>/chrome-linux64/chrome` 完整存在；只有 `chromium_headless_shell-*` 时官方 MCP 会报 chrome-for-testing 未安装），并把 `playwright-mcp` 可执行文件加入 PATH。


> 模型、搜索、语音优先支持用户在页面中按账号自带 Key；平台环境变量只是可选的兜底渠道。**不要把真实 `.env`、数据库、备份、SMTP 授权码或服务器地址提交到公开仓库。**

## 开发与测试

```bash
# 后端
cd server
go vet ./...
go run ./cmd/openapi -check
CGO_ENABLED=1 go test ./... -count=1
go run ./cmd/badseed-ops eval                # 13 个 Agent 黄金场景 + 基线比较
go run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.12.0 mod -json -output /tmp/go-sbom.cdx.json .

# 前端
cd ../web
npm ci
npm run lint -- --quiet
npm run typecheck
npm run build
npm audit --omit=dev --audit-level=high --registry=https://registry.npmjs.org

# 端到端（需先启动服务；真实账号 E2E 会读取 BS_E2E_* 环境变量）
python3 web/e2e/smoke.py
# 本地全链路（假上游 + 临时 Badseed，不写线上；含 smoke / 多模态 / 视觉）
python3 web/e2e/local_e2e.py
# 真实 SSH 长任务 + 390×844 移动端两次审批 E2E
python3 web/e2e/remote_task_e2e.py
```

VSCode 扩展（独立模块，真实宿主验收）：

```bash
cd extensions/vscode
npm test                                     # 假 app-server 协议往返
npm run test:host                            # 真实 VSCode 扩展宿主（默认 /tmp/vscode/code，可用 VSCODE_BIN 指定）
npx --yes @vscode/vsce package --no-dependencies -o badseed-vscode.vsix
```

运维与排查（部署、升级、回滚、备份恢复、模型、插件、可观测性、告警、故障处理）见 [docs/RUNBOOK.zh-CN.md](docs/RUNBOOK.zh-CN.md)。

仓库内还包含：

- `server/sdk/badseed/`：官方 Go SDK（令牌鉴权、任务、事件、版本、工作区）
- `server/cmd/badseed-cli/`：命令行客户端
- `web/e2e/visual.py`：桌面与移动端视觉回归基线
- `docs_service/`：docx / pptx / xlsx / pdf 文档生成微服务

### CLI 示例

```bash
cd server
go build -o badseed-cli ./cmd/badseed-cli
export BADSEED_TOKEN=bsk_xxx   # 网页「设置 → API 令牌」创建
./badseed-cli run "检查项目结构" --mode plan
./badseed-cli versions <task-id>
```

### 交互式终端工作台（`badseed-cli tui`）

`tui`（别名 `chat`）把同一套任务引擎搬进全屏终端：左上是模型、权限模式、项目与会话，中间流式显示用户消息、工具步骤、实时文本与结果，底部是输入框；高风险工具会弹出 `y/n` 确认条。支持 `--model / --mode / --session / --project / --reasoning / --goal / --offline` 启动参数。

```bash
export BADSEED_TOKEN=bsk_xxx
./badseed-cli tui
./badseed-cli tui --mode confirm --reasoning high --goal
```

常用斜杠命令：`/help`、`/model [序号|模型]`、`/mode [auto|confirm|plan]`、`/reasoning [low|medium|high]`、`/goal [on|off]`、`/offline [on|off]`、`/project [序号|项目]`、`/files [关键词]`、`/new`、`/sessions [关键词]`、`/resume [序号|ID|标题]`、`/queue [send|clear]`、`/diff`、`/review [任务 ID]`、`/status`、`/clear`、`/cancel`、`/quit`；输入 `/` 即出现补全面板，`Tab` 补全、`↑↓` 选择。

- **`@` 引用工作区文件**：输入 `@` 触发文件/目录补全（前缀、路径包含与文件名模糊匹配），`Tab` 或 `Enter` 补全，目录补全后继续筛选，`Esc` 关闭补全；`/files [关键词]` 列出或搜索工作区文件。内置技能目录与其他项目目录不会混进候选。
- **运行中输入排队**：任务执行中继续输入并回车会把消息加入队列，顶部显示排队条；当前任务完成后自动发送队首（下一轮沿用同一会话），失败或取消时保留队列并提示，用 `/queue` 查看、`/queue send` 手动发送、`/queue clear` 清空。
- **会话搜索与按标题恢复**：`/sessions 关键词` 调 `/api/agent/sessions?q=` 搜索；`/resume` 支持序号、会话 ID/短前缀、唯一标题关键词，匹配多个会要求先用 `/sessions` 确认，不会乱挑。
- **`/review` 改动复核**：对当前/指定任务进入全屏复核，查看逐文件 unified diff 与已接受进度，`a` 接受当前文件，`r` 需二次确认后拒绝并还原文件，`←/→` 切换文件，`↑↓` / `PgUp/PgDn` 滚动，`Esc` 退出。

`Enter` 发送任务，`Ctrl+J` / `Alt+Enter` 换行，`Esc` 关闭补全或取消运行中的任务，`PgUp/PgDn` 翻阅记录；输入框为空时按 `↑` 调出历史输入。单测覆盖 60×18 至 120×36 终端尺寸及审批、恢复、斜杠命令、文件补全、排队、搜索、复核流程，详见 `server/cmd/badseed-cli/tui_test.go` 与 `tui_plus_test.go`。

| 终端工作台 | 斜杠命令补全 |
| --- | --- |
| ![终端工作台](docs/assets/screenshots/cli-tui.png) | ![斜杠命令](docs/assets/screenshots/cli-tui-palette.png) |

| `@` 工作区文件补全 | 任务改动复核（`/review`） |
| --- | --- |
| ![文件补全](docs/assets/screenshots/cli-tui-files.png) | ![改动复核](docs/assets/screenshots/cli-tui-review.png) |

### 编辑器接入（`badseed-cli acp`）

`acp` 把同一套 Badseed 智能体通过 **Agent Client Protocol（ACP，stdio JSON-RPC）** 接进 Zed 等支持 ACP 的编辑器：协议编解码与取消语义使用成熟的 `github.com/coder/acp-go-sdk` v0.20.0，会话、任务 SSE、工具审批、工作组与工作区全部复用现有 Go SDK/API，不复制 Agent 循环。

```bash
export BADSEED_URL=https://bs.badhope.top
export BADSEED_TOKEN=bsk_xxx
badseed-cli acp --project 我的项目 --mode confirm --model <可选模型 ID>
```

- 支持 `initialize`、`session/new`、`session/load`（重放已有会话历史）、`session/resume`（无回放恢复）、`session/list`、`session/delete`、`session/prompt`、`session/set_mode`（`auto / confirm / plan`）、`session/set_config_option`、`session/close`、`session/cancel`。
- 会话级配置项（v1.45.0）：`model`（自动 + 账号可用模型）与 `reasoning`（`auto / low / medium / high`），支持新建/恢复初始值、更新通知 `config_option_update` 与后续任务生效。
- 编辑器上下文：`text`、`resource_link` 与嵌入文本 `resource`（当前文件/选区/诊断）合并到任务上下文区，保留 24000 字护栏并明确标注「仅背景参考」；客户端声明 `fs.readTextFile` 时本地 `file://` 资源链接通过 `fs/read_text_file` 按需读取；图片/音频内容块返回明确错误。
- 工具步骤映射为 ACP `tool_call` / `tool_call_update`（kind、status、rawInput、rawOutput、绝对路径 locations）；实时文本按 `agent_message_chunk` 增量推送；SSE 断流自动回退轮询。
- `confirm` 模式下等待审批的工具调用会触发 `session/request_permission`，允许/拒绝走现有审批接口；`session/cancel` 同时取消后端任务。
- stdout 只写 ACP JSON-RPC，诊断只写 stderr；真实 Zed v1.33.0 已完成自定义 Agent 入口、配置项展示/切换与 prompt 收发实机冒烟（截图见 [docs/ACP.zh-CN.md](docs/ACP.zh-CN.md)）；详细协议行为、能力边界与验证记录见该文档。

![Zed 中通过 Badseed ACP 对话](docs/assets/screenshots/zed-acp-v1.45.0.png)

## 项目结构

```text
badseed/
├─ web/                  React 18 + TypeScript + Vite SPA
│  ├─ src/views/         对话 / 工作区 / 自动化 / 文件 / 笔记 / 记忆 / 对比 / 助手 / 设置 / 帮助 / 改试卷
│  ├─ src/components/     Icons / Markdown / DialogHost / ErrorBoundary / Brand
│  ├─ src/styles.css      设计令牌与响应式样式
│  └─ e2e/                端到端与视觉回归脚本
├─ server/               Go 单二进制
│  ├─ cmd/                badseed / badseed-cli / badseed-ops
│  ├─ sdk/badseed/        官方 Go SDK
│  └─ internal/           api / store / workspace / mcpclient / safehttp / search / router / acpserver / appserver / ...
├─ docs_service/         Python 文档生成服务
├─ desktop/windows/      Windows 桌面客户端（Go + 系统 WebView2，约 8 MB 单 EXE）
├─ deploy/               Docker、Nginx、systemd 部署模板
├─ docs/                 架构、PRD、设计、对标计划、维护审计与截图
└─ .github/              CI、Issue 模板与 PR 模板
```

## 安全与隐私

- 账号之间隔离模型 Key、工作区、文件与对话；Key 仅在服务端保存，接口只返回尾号。
- 工作区命令与插件默认通过 `bubblewrap` 做文件系统与密钥隔离；远程 MCP / 网页抓取统一走 SSRF 防护。
- 登录 Cookie 写请求做同源校验；主站启用严格 CSP；`/api/*` 响应默认 `no-store`。
- 生产数据、服务器地址、运维记录与真实备份放在独立的私有仓库，不进入公开仓库。
- 发现安全问题请按 [SECURITY.md](SECURITY.md) 私下报告，不要在公开 Issue 中贴出密钥或用户数据。

## 路线图

- [x] 更多开箱即用的专项模板与教学场景工作流（v1.47.0：备课教案 / 试卷讲评 / 错题巩固 / 班级成绩分析 4 个教学模板）
- [x] 移动端离线阅读与待发队列（v1.47.0 复核：IndexedDB 离线缓存 + 按账号隔离的 localStorage outbox，最多 20 条，联网自动续发；多端以服务端会话历史为准，不做跨端 outbox 合并）
- [x] 文档站与部署方案（v1.47.0：systemd / Docker / 静态文档站一键脚本与 Nginx `/docs/` 配置）
- [x] 服务器优化与备份调度（v1.47.1：每日备份按本地 04:00 计划点调度，启动漏备立即补跑、失败每小时重试；Nginx `/assets/` 直接读盘、安全头与 Go 端对齐、upstream keepalive；生产公网回源隧道改接源机 Nginx 内部 HTTP 入口 `127.0.0.1:4401`，公网静态资源实际经 Nginx 直出）
- [x] 全仓开源替代与手写解析清理（v1.47.2：RSS/Atom/JSON Feed 改用 `gofeed` 并修复 Atom `<link href>` 指纹丢失；花名册 XLSX 改用既有 `excelize/v2`、CSV 整段解析支持引号跨行；插件版本约束改用 `Masterminds/semver/v3` 支持复合约束；实时预览 HTML 改用 `x/net/html` DOM 改写避免误改脚本/注释；三处重复 shell 转义统一为 `internal/shquote` 复用 `mvdan.cc/sh/v3`）
- [x] 复查补丁（v1.47.3：代码审查预检的 git diff 拆分/新增行解析改用 `go-gitdiff`，修复带空格路径与重命名误判；`deploy.sh` 将 `docs_service/server.py` 纳入发布包与校验和并同步生产、重启 `badseed-docs` 做健康检查与失败恢复，修复生产文档服务长期停留在旧版缺少 HTML 正文抽取的问题）
- [x] 保留项收口（v1.47.4：`docs_service` Markdown 解析改用 `mistune` AST 并通过 `docs_service/requirements.txt` 随发布安装；`appserver` JSON-RPC 2.0 报文模型/校验/编解码迁移到 `go.lsp.dev/jsonrpc2` 且保留畸形 JSON `-32700` 续跑契约；插件 ZIP 路径校验改用 `io/fs.ValidPath` 并修复顶层目录解包；`safehttp` SSRF 地址判定迁移 `net/netip` 与集中保留网段表；`apply_patch` 强制起止标记；易支付验签改常量时间比较）
- [x] 官方插件市场与 MCP 目录浏览
- 明确不做：团队成员与细粒度 RBAC / 多租户企业云（个人工作台定位；协作保留会话只读分享，可选密码与有效期）

剩余工作清单、逐项设计与验收结果见 [docs/REMAINING-WORK-PLAN.zh-CN.md](docs/REMAINING-WORK-PLAN.zh-CN.md)；版本记录见 [docs/CHANGELOG.zh-CN.md](docs/CHANGELOG.zh-CN.md)，维护审计见 [docs/MAINTENANCE-AUDIT.zh-CN.md](docs/MAINTENANCE-AUDIT.zh-CN.md)。

## 参与贡献

欢迎提交 Issue、文档修订与 PR。开始之前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。如果是较大的功能或架构调整，建议先开 Issue 对齐边界与验收方式，避免重复实现。

## 许可证

本项目基于 [MIT License](LICENSE) 开源。

如果 Badseed 对你有帮助，欢迎在 [GitHub](https://github.com/badhope/badseed) 点一个 **Star**，也欢迎提 Issue 或 PR，让这个项目继续长下去。
