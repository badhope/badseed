# Badseed 产品需求与架构说明

版本：v1.25.0（2026-12-27）
定位：轻量、开箱即用的个人 AI 助手与智能体工作台；对标 GPT / 豆包 / Codex / OpenCode 的核心体验，但只保留个人用户真正需要的能力，不堆叠重工程模块。

## 1. 产品原则

1. **打开即用**：访客可体验基础对话；登录（邮箱验证码）后解锁长期记忆、文件资料库、笔记、自动化、工作区智能体与管理功能。
2. **国内优先**：模型通道、搜索与语音服务优先接入国内可用服务，界面全中文；不依赖境外平台。
3. **克制但有底座**：前端保持 React SPA 与统一令牌；后端单 Go 二进制 + SQLite，降低部署与维护成本。
4. **真实可用**：每个界面与交互都要在桌面与移动端真实走通，空状态、校验、失败提示和移动端布局完整。

## 1.1 视觉系统（v1.23.0 Nocturne Seed）

- **方向**：暗夜种子图书馆 / Nocturne Seed——把个人 AI 工作台做成一本可交互的暗夜植物图鉴：深林墨绿底（`#07110D`）、暖米纸张内容面板（`#F3E9D2`）、唯一主强调荧光嫩芽绿（`#C8F36A`）、余烬橙只做提醒/危险；植物种子、根系与星轨细线蚀刻 + 纸感颗粒，宋体编辑式大标题 + 等宽索引标签。
- **统一范围**：登录品牌封面与纸张登录卡、对话首页与「今日花园」、纸张助手回答卡、深色玻璃输入区、工作区（右栏纸张产物面板）、资料库/笔记/记忆、自动化与工作流、工具/远程工作区、设置与能力页、任务中心、命令面板/历史抽屉/弹窗、`/try` `/privacy` `/terms` 与分享页、移动端所有页面与底部胶囊快捷栏、v1.22 新增的画图/实时语音界面。
- **主题**：默认「深林墨夜」，设置里可切「晨雾纸光」（深墨绿侧栏 + 暖纸主画布 + 深松绿强调）；PWA 图标、首帧主题脚本、`theme-color` 与 manifest 同步新品牌；规范详见 `docs/DESIGN.zh-CN.md`。
- **实现**：复用现有组件与语义类名，新增 `styles/nocturne.css` 统一覆盖令牌与组件样式、`nocturne-botanical.svg` / `nocturne-grain.svg` 本地素材，重写 `BrandMark` 并增加 `SeedOrb`；未改后端接口与既有业务流程。

### 1.2 高清贴图、动态背景与 3D 种子球（v1.25.0）

- **高清纹理**：`public/nocturne-botanical-hd.webp`（深林植物蚀刻 1920×1080）、`nocturne-seed-texture.webp`（种子外壳 1024×1024）、`nocturne-paper-hd.webp`（暖米纸纹 768×768）；主区域/登录背景叠高清植物蚀刻与可读性暗幕，卡片、回答卡、登录卡与产物栏叠真实纸纹，深浅主题同步。
- **动态环境层 `LivingBackdrop`**：Canvas 2D 孢子微粒 + 菌丝连线 + 缓慢林间微光；指针靠近产生斥力、按下产生切向旋涡，带惯性阻尼与越界回绕；离屏/后台暂停，移动端自动减量，`prefers-reduced-motion` 使用固定随机种子只绘制静态一帧。
- **真实 3D `SeedOrb3D`**：懒加载独立 chunk 的原始 WebGL 实现（不引入 three.js 依赖）：UV 球体 + 种子高清贴图 + 高光/菲涅尔/叶脉呼吸光照 + 3 层轨道环；拖拽带惯性、自动慢转、方向键微调；移动端媒体查询不挂载 WebGL，WebGL/贴图失败回退 `SeedOrb` SVG。登录页与首页「今日花园」接入，重排位置避免遮挡标题。

## 2. 信息架构

- **侧栏（桌面常驻 / 移动抽屉）**：新对话；四个一级入口——对话（普通问答与「工作区」执行模式共享会话历史，多模型对比在对话内打开）、资料库（资料 / 产物 / 笔记 / 关于我）、自动化（提醒与通知）、工具（助手与技能 / 专项工具 / 多模型对比）；最近记录统一列出对话与工作区任务（任务带徽标）；底部账号与设置、帮助。
- **移动端**：左上角悬浮菜单按钮打开同一套侧栏抽屉；页面顶部为内容留出安全间距，短屏与软键盘弹出时内容可滚动且不被裁切。
- **主视图**：对话、工作区、自动化、文件、笔记、关于我、对比、助手与技能、设置、帮助；/admin 为独立管理后台。

## 3. 十大能力引擎

| 引擎 | 关键能力 |
| --- | --- |
| 模型与供应商 | 平台多渠道池与回退、用户自定义模型、模型健康探测（额度 / 鉴权 / 限流）、上下文与视觉属性、按模型单价计费 |
| 会话与消息 | SSE 流式输出、停止、错误重试、版本回退、分支、置顶 / 归档 / 标签、全历史搜索、批量管理、分享、导出、对比 |
| 上下文 | 系统与助手提示词、工具白名单、`AGENTS.md`、资料库 RAG（资料/笔记/记忆 FTS5 + 可选 BYOK embedding 混合检索、引用偏移与高亮，v1.15.0）、个人资料与相关记忆（项目级与全局隔离）、附件 OCR、长上下文自动压缩与超长重试 |
| 工具引擎 | 智能体工具 `ls / read / write / edit / grep / glob / bash / webfetch / skill / lsp / format / todowrite / apply_patch / diagnose / generate_doc / task / mcp__*`；`task` 支持同步/后台并行子智能体、独立模型与轮数/超时预算、`status/join/cancel/list` 与父子任务树；参数校验、输出截断、超时、只读与写操作审批分级；工作区沙箱网络（允许 / 白名单代理 / 断网）与 cgroup v2 CPU、内存、PID、命令超时、磁盘配额治理；工具输出统一标记为不可信数据并隔离提示注入，疑似注入后高风险操作强制人工确认；单任务 Token / 金额 / 轮数 / 时长预算与超限停止、模型非法工具调用与空响应自动重试及中文报错；国内主流 OpenAI 兼容厂商接入预设；LSP 查询与自动格式化（诊断缓存、workspace/document symbols、跨文件 rename、codeAction 预览/应用、批量 references，配置向导与安装指引；`format` 优先 LSP edits，LSP 不可用时符号/大纲回退 codeindex）；基于 tree-sitter 的增量代码索引 `codeindex`（Go/TS/TSX/JS/Python 的符号、调用/类型引用、import，按文件 hash 增量，独立 SQLite 持久化，忽略规则与 2 万文件上限）与索引驱动的 `repomap`（模块摘要、入口文件、测试映射、热点调用/依赖、文件符号地图）；代码语义搜索 `codeindex search`（默认本地 SQLite FTS5 + 中英文分词，支持自然语言/关键词并返回文件、行号、符号与片段；用户可在设置里用自带 embedding 模型开启关键词 + 向量混合检索，BYOK、隐私优先、可关闭，关闭或失败自动退回关键词）；文档生成 `generate_doc` 复用 docs_service 直接生成 docx / pptx / xlsx / pdf 到工作区 `outputs/` 或自定义路径并出现在产物列表（v1.17.0）；Git 工具 `git_read`（status / diff / log / branch_list / worktree_list / branch_diff / remote_list / pr_draft）与 `git_write`（init / commit / branch_create / branch_switch / worktree_add / worktree_remove / fetch / pull / push / pr_create），push 与 pr_create 在任何模式都强制人工确认且不能被“记住允许”绕过 |
| 智能体与权限 | 多轮 tool loop（最多 24 轮）、后台任务、取消、审批等待、拒绝后换方案、先规划只读模式、子智能体委派与后台并行（任务树、聚合、取消、独立预算）、任务级快照与逐文件 / 逐编辑版本回滚、工作区 Skills / 钩子 / Python 插件 |
| 工作区与产物 | 每用户隔离、路径逃逸防护、实时事件流、产物列表 / 预览 / 下载；**多项目工作区**（项目 = 独立目录，独立 `AGENTS.md` / 策略 / hooks / 技能 / LSP / 索引 / 产物 / 站点发布；工作区项目切换器与当前目录提示；项目任务持久化 `workdir`，并行任务、快照回滚与版本按项目隔离；旧项目兼容主工作区；删除项目保护用户文件）；**Git 与协作闭环**（fetch --prune、仅快进的 pull、普通 push、三点分支对比、确定性 PR/MR 草稿与仓库面板协作区；GitHub/GitLab 用 `gh`/`glab` 登录态或环境变量令牌，Gitee/GitCode 用环境变量令牌 API；不在服务端保存或回显明文凭据，无凭据给配置指引，push 和创建草稿 PR/MR 必须显式确认）；**文件与差异体验**（大文件/二进制/图片预览：文本/HTML 最多 256KB 截断提示下载，二进制前 256 字节十六进制摘要，图片类型与像素尺寸，PDF/文件流式读取支持 Range；任务改动按文件折叠复核、逐 hunk/整文件/全选批量接受与拒绝、冲突刷新提示；删除文件进入最近删除并可恢复） |
| 远程工作区（v1.20.0 / v1.21.0） | **SSH 远程连接**：远程连接管理（密码/SSH 私钥）、AES-256-GCM 凭据加密、主机指纹探测与固定校验（防 MITM/主机变更）、云元数据地址阻断；**运行环境**（v1.21.0）：`host` 直接 SSH 主机、`docker` 经 SSH 宿主机用 `docker exec` 进入容器、`wsl` 经 SSH 到 Windows OpenSSH 宿主用 `wsl.exe` 进入发行版，命令/文件/同步/PTY 均在目标环境执行；项目绑定远程根目录；**SFTP / 执行模式文件**：目录浏览、文本读取（1MB）/在线保存（2MB，原子写）、路径与符号链接逃逸防护（Docker/WSL 走 `sh` 脚本与相同约束）；**同步**：`.badseed/remote-manifest.json` 双向同步、先演练后确认、冲突跳过/强制覆盖、自动排除 `.git/.badseed/node_modules` 与未修改内置技能；**远程命令、端口预览与交互 PTY**：30s 默认超时、1MB 输出，SSH `direct-tcpip` 端口转发代理且剥离 Cookie；`/remote/terminals` 真实 PTY 会话（xterm.js，SSE 256KB 回放与 `since` 断线续传，write/resize/stop，每项目最多 6 个会话，输出日志 8MB 上限与审计）；**智能体 `remote` 工具**：status/list/read/write/exec/pull/push，写/执行/实际同步强制人工确认与审计；拉取文件进入项目工作区后复用本地索引、检索、LSP、终端与统一会话；**本机直连协议**（v1.22.0）：`protocol=local` 复用同一套连接/项目绑定/文件/同步/PTY/智能体工具，`docker` 直接调用本机 Docker Engine API（unix socket 或 127.0.0.1 回环 TCP，校验容器存在且运行中），`wsl` 直接调用本机 `wsl.exe -d <发行版>`；默认仅管理员，服务端显式 `BS_ALLOW_LOCAL_RUNTIME=1` 才允许非管理员 |
| 多模态（v1.22.0） | **图片生成**：`image` 能力（BYOK 或平台外部服务）接入 OpenAI 兼容 `/images/generations`，对话 `/image`（兼容 `/img`、`/画图` 等）与 `POST /api/images/generate` 共用生成链路，支持 b64_json / data URL / 上游 URL 下载、1–4 张、尺寸校验、每用户限流，生成结果通过既有文件库入库并在消息里用 Markdown 图片展示；**实时语音对话**：`realtime` 能力（BYOK 或平台外部服务）通过同源 WebSocket 代理 `/api/voice/realtime` 透传 Realtime 事件，浏览器采集 24kHz PCM16、排队播放回答音频与转写，支持打断与文字回写 `/api/sessions/{id}/voice-messages`；未配置或连接失败继续使用原语音识别 + 合成轮次通话；Key 不下发浏览器 |
| 记忆与个人化 | 自我介绍、自动记忆提取三档（自动 / 确认 / 关闭）、候选确认、检索、合并、删除（软删除进回收站）、全量清空、隐私模式；归档 / 恢复 / 回收站、版本历史与回退、来源对话/文件链接、置信度、重复合并建议、项目级与全局记忆隔离（v1.15.0） |
| 知识库与资料 | 资料/笔记/记忆统一知识索引（`knowledge_chunks` + SQLite FTS5 + 可选 BYOK embedding + 同义词召回）；上传 / OCR / 重新解析 / 删除 / 笔记与记忆变更自动增量更新；索引状态、分块大小配置、重建与向量生成；文件夹/标签批量整理、多选删除、选 3 个文件带引用提问；HTML / MD / PDF / DOCX / XLSX / PPTX 正文抽取（v1.15.0） |
| 扩展生态与 MCP | **Agent Plugins 1.0 专项市场与远程目录**：`.badseed/plugin-market.json` 目录源与安装来源、`GET /api/plugin-market`、`POST/DELETE /api/plugin-market/sources`、`POST /api/plugin-market/install`；目录条目含名称/描述/作者/版本/兼容版本/分类/标签/截图/主页/下载地址/checksum/可选 Ed25519 签名/权限声明；校验 ZIP 路径、大小、重复条目、manifest、SKILL.md、mcp.json 与 checksum/签名；`permissions`（mcp/network/files/scripts）与包内检测取并集，安装或升级权限变化需二次确认；删除目录源不卸载已安装插件；默认 `safehttp` 防 SSRF，`BS_PLUGIN_MARKET_ALLOW_PRIVATE=1` 显式允许本地/内网自建目录。**配置表单**：`plugin.json` 的 `config_schema`（JSON Schema object）在设置页自动渲染并保存到插件数据目录，`mcp.json` 支持 `${config.key}` 占位符。**Skills / 角色库**：内置 16 个技能、4 个角色模板，标准 `SKILL.md` 导入、启用/禁用、项目级覆盖。**Badseed MCP Server**：`/api/mcp` 使用官方 MCP Go SDK Streamable HTTP，无状态、令牌作用域（read/tasks/full）与写入审计，暴露 `workspace_list / workspace_read / workspace_write / task_list / task_get / skill_list`（v1.16.0） |
| 自动化与连接器 | 定时提醒与重复规则、AI 定时简报、网页变化监控、RSS 订阅、**工作流 DAG**（依赖图、并行分支、条件跳过、失败重试、单步超时、输入/输出 JSON Schema、独立步骤上下文与 `{{steps.id.output}}` 引用，v1.11.0；起步模板与运行进度体验 v1.11.1；Webhook 入站验签/幂等、RSS/网页监控与任务完成触发、每流程时区与中国法定工作日历，v1.12.0；步骤独立执行日志与模型/耗时/Token/费用观测、失败分支重跑并沿用已完成步骤、历史运行筛选与 CSV 导出，v1.13.0；13 个内置模板与 `badseed.workflow/v1` 可移植文档、搜索/分类模板库、JSON/YAML 导入导出、导入预览与重名建议、导出不含凭据，v1.14.0）、站内通知（未读筛选、按天分组、单条/全部标为已读与角标同步，v1.19.0）、飞书 / 钉钉 / 企业微信 Webhook、`.ics` 导出、MCP |
| 客户端与交付 | 响应式 Web + 可安装 PWA（桌面 / 移动外壳）、**Windows 轻客户端 Badseed Desktop**（`desktop/windows/`，独立版本线，WebView2，v1.0.3）、**交互式终端工作台 `badseed-cli tui`**（v1.26.0：Bubble Tea 全屏界面、流式任务与工具步骤、审批 `y/n`、斜杠命令、会话恢复、模型/模式/项目切换，与 `run` 共用 Go SDK/SSE）、主题切换、快捷键（Ctrl/⌘+K、/）、移动端抽屉与安全区、文件资料库、笔记与 PDF、只读分享、助手与技能中心、API 令牌（full / tasks / read 作用域）+ Go SDK + `badseed-cli` 无头客户端（`run/watch/task/resume/cancel/approve`、`workspace/git/workflow/memory/models`、`completion`、`app-server`，统一 `--json` 错误对象与退出码 0–7）、**OpenAPI 3.1 契约**（`GET /api/openapi.json` 与 `docs/openapi.json` 同源，SSE `X-Badseed-SSE-Schema: badseed.sse.v1`、回调 HMAC 签名、鉴权与错误码写入契约）、**stdio JSON-RPC app-server**（`badseed.app-server.v1`，复用 Go SDK 与 SSE）、前端长列表分页与离线待发回队重试（v1.17.0） |
| 教学与对比（v1.19.0） | 改试卷助手：题库模板 JSON 导出/导入共享（`badseed.exam-bank/v1`）、班级/学科跨考试趋势（平均得分率、及格率、优秀率、首末变化，可折叠趋势卡，点击考试切换）；多模型对比：对比记录保存/历史/删除、72 小时只读公开分享与撤回、输入成本粗估；设置页展示快速/深度/看图三档自动路由规则；现有快捷键与逐生档案继续复用 |
| 资金与计费（v1.24.0 / v1.25.0） | **退款二期**（v1.25.0）：`pay_orders.refunded_micro` + `pay_refunds` 明细支持多次部分退款（金额/原因/是否扣回余额），扣回写退款流水、余额不足整笔回滚，退完转 `refunded`、未退完 `partially_refunded`；后台可查看退款记录，汇总展示部分退款笔数与累计已退。**资金汇总与导出**（v1.25.0）：`/api/billing/summary` 汇总累计入账/消耗/退款/近 30 天消耗/流水与订单数；用户流水、后台流水、后台订单支持 CSV 导出（UTF-8 BOM、筛选、最多 5000 条）；余额被平台模型扣至 0 时发一次站内提醒。**余额账本**：`balance_ledger` 记录 `recharge/redeem/admin_adjust/consume/refund` 五类流水（变动额、变动后余额、关联与备注），余额与流水同事务；`DebitBalance` 按余额上限扣费不扣成负数，平台模型/对话/改试卷/OCR/专项计费统一走 `chargePlatformUsage`。**在线充值**：易支付兼容网关、后台可配充值档位（1–20 个 1–100000 整数元）、渠道开关；待支付订单 24h 有效，可续付/取消、过期关闭后网关确认支付仍可补入账；管理员可向网关主动查单补入账、关闭订单、退款（扣回余额并写 `refund` 流水，余额不足整体回滚；或仅登记退款并通知），全流程审计；支付未配置时回调拒绝，严格金额解析与 `pid` 校验。**兑换码**：后台生成支持有效期天数与备注，未用可停用/恢复，核销校验已用/停用/过期。**账单与对账**：用户设置页查看余额、订单状态（待支付/已到账/已关闭/已退款）、待支付有效期与资金明细分页；管理后台支付订单按状态/邮箱/订单号/流水号筛选分页与金额笔数汇总，新增「资金流水」全站查询 |
| 治理与运维 | 邮箱登录与访客、每日免费额度、**资金与计费**（见下）、管理后台 13 模块（含「资金流水」与「可观测」）、备份恢复、2FA、审计、用户数据导出、工作区沙箱策略与资源状态自检、健康检查与版本 |
| 可观测与评测（v1.18.0） | OpenTelemetry Go SDK + Prometheus `/metrics`（管理员保护，HTTP/SSE/任务/模型/工具/探测指标）、`X-Trace-Id` 与任务 `trace_id` 贯穿、span 环形查询、SQLite 分钟趋势；JSON 结构化日志自动脱敏与滚动文件、慢请求/5xx/客户端错误滚动持久化；外部健康入口与备份定时探测、告警历史与复用通知渠道；每日自动备份演练（可恢复校验 + AES-256-GCM 加密回环 + 旧备份清理）；上传配额与孤儿清理；Agent 黄金评测 9 场景基线（CI 假模型 + `badseed-ops eval -real` 真实模型回归）、`govulncheck`/`npm audit`/Dependabot/SBOM/固定摘要镜像/发布包 SHA-256 |

## 4. 对照 OpenCode 的边界

本地 v0.0.98 已对齐：模型与供应商抽象、会话与分享、工具调用、MCP、`AGENTS.md`、Skills、上下文压缩、权限审批（自动 / 确认 / 先规划只读）、子智能体委派、`todowrite`、`apply_patch`、`diagnose`、工作区快照回滚、长任务后台运行、`glob`、`webfetch`（SSRF 防护）、工作区 Skills 可视化管理、完整 LSP 查询、重构（rename / codeAction）与自动格式化、Python 工作区插件 SDK、逐编辑版本历史、多端外壳与客户端 SDK（PWA、API 令牌、Go SDK、CLI）。

产品形态上的主动取舍（不是能力缺口）：

- 终端形态：提供 `badseed-cli` 无头客户端、Go SDK 与 Go 实现的**交互式终端工作台 `badseed-cli tui`**（v1.26.0，`/chat` 别名；复用同一套 API / SDK / 任务内核，不复制业务），交互主入口仍是 Web / PWA 与桌面客户端；对标 Codex 的分阶段路线见 `docs/CODEX-PARITY-PLAN.zh-CN.md`。
- 版本与分支：用逐编辑版本历史 + 任务基线 + 逐文件快照覆盖回退需求，不把个人工作区做成大型 Git 客户端；同时保留轻量 Git 仓库面板与工具（分支、工作树、fetch / 快进 pull / 确认式 push、分支对比、PR/MR 草稿与 provider 连接器）。
- LSP 语言服务器本体由运行环境安装；未安装时 `lsp`、`GET /api/lsp` catalog 与助手页配置向导给出对应语言的手动安装命令与一键安装入口，`workspace_symbol` / `document_symbols` 自动回退 codeindex，`format` 回退内置 JSON / gofmt / ruff / black / prettier / 基础整理。
- 插件运行时采用 Python（宿主 `python3`，15 秒超时），不引入 Node/JS 运行时与 JS 进程内事件总线。
- Plan 只读模式跳过 MCP 初始化；需要 MCP 时切回自动或确认模式。

## 4.1 开发接入 API

- 任务：`POST /api/agent/tasks`（可带 `callback_url`）、`GET /api/agent/tasks` / `GET /api/agent/tasks/{id}`（含 `subtasks` 父子任务树）、`GET /api/agent/tasks/{id}/events/stream`（SSE 实时快照，终态自动结束）、取消、审批（`{"decision":"allow|deny"}`）、子智能体取消（`POST /api/agent/tasks/{id}/subtasks/{sid}/cancel`）、回滚、版本列表与恢复；任务队列、租约心跳与每次工具调用断点落 SQLite，服务重启自动续跑未完成任务，改动类未决调用不自动重跑。
- 工作区：`GET /api/workspace/files`、`GET /api/workspace/file?path=`、`PUT /api/workspace/file`（原始字节或 JSON）、`DELETE /api/workspace/file?path=`、`POST /api/workspace/upload`（multipart，10MB）；禁止 `.badseed` 与路径逃逸。Git 协作：`GET /api/workspace/git/remotes`、`GET /api/workspace/git/compare?base=&head=&remote=`、`POST /api/workspace/git/fetch`、`POST /api/workspace/git/pull`、`POST /api/workspace/git/push`（必须 `confirm=true`）、`POST /api/workspace/git/pr-draft`（仅生成草稿与凭据指引）、`POST /api/workspace/git/pr`（必须 `confirm=true`；无凭据返回指引）；均支持 `project_id` / `bs_ws_project` 项目上下文。
- 教学、对比与通知（v1.19.0）：`GET/POST /api/compare/records`、`GET/DELETE /api/compare/records/{id}`、`POST/DELETE /api/compare/records/{id}/share`、公开只读 `GET /compare-share/{token}`；`GET /api/specialties/exam-grader/question-banks/{id}/export`、`POST /api/specialties/exam-grader/question-banks/import`、`GET /api/specialties/exam-grader/trends?subject=&class_name=&limit=`；`POST /api/notifications/{id}/read`；`/api/models` 的 `auto.routes` 返回快速/深度/看图三档模型与可用状态。
- 远程工作区（v1.20.0 / v1.21.0）：连接创建/更新支持 `runtime`（host/docker/wsl）与 `runtime_target`；新增 `GET/POST /api/projects/{id}/remote/terminals`、`GET .../terminals/stream?id=&since=`（SSE `event: output|reset|status`，`X-Badseed-SSE-Schema: badseed.remote-pty.v1`）、`POST .../terminals/write|resize|stop`；`GET/POST /api/remote/connections`、`POST /api/remote/connections/probe`、`PUT/DELETE /api/remote/connections/{id}`、`POST /api/remote/connections/{id}/test`；`PUT /api/projects/{id}/remote` 绑定/解除；`GET /api/projects/{id}/remote/files`、`GET/PUT /api/projects/{id}/remote/file`、`POST /api/projects/{id}/remote/exec`、`POST /api/projects/{id}/remote/pull`、`POST /api/projects/{id}/remote/push`（`dry_run` 默认预览，`dry_run=false` 必须 `confirm=true`）；`GET/POST /api/projects/{id}/remote/preview/{port}/...`（登录态代理远程端口）。
- 可观测性（v1.18.0）：`GET /metrics`（Prometheus 文本格式，管理员令牌/Cookie 鉴权，建议仅内网抓取）；`GET /api/admin/observability?hours=24`（摘要、趋势、慢请求、5xx、最近 trace、探测、告警、备份演练、上传清理）；`GET /api/admin/traces?trace_id=|<task_id>`；`POST /api/admin/observability/probe-now`；`POST /api/admin/backups/drill`；`POST /api/admin/uploads/cleanup`（默认 `dry_run=true`）；所有 API 响应带 `X-Trace-Id`，任务 JSON 带 `trace_id`。
- 客户端与契约（v1.17.0 / v1.26.0）：`GET /api/openapi.json` 与 `docs/openapi.json` 提供 OpenAPI 3.1 契约（由 `internal/api/api.go` 路由扫描生成，测试校验一致）；任务 SSE 响应头 `X-Badseed-SSE-Schema: badseed.sse.v1`，`event: task` 推送完整任务快照；`GET /api/agent/tasks/{id}` 对失败/取消任务返回 `resume_prompt` 供 CLI `resume` 与 app-server `task.resume` 复用；`POST /api/files/generate` 与智能体 `generate_doc` 共用文档生成实现；`badseed-cli app-server` 通过 stdio 行分隔 JSON-RPC 2.0 提供 `initialize / session.list|create / task.create|get|cancel|approve|resume|subscribe|unsubscribe / shutdown` 与 `task.update|finished|error` 通知（无新增服务端接口）；`badseed-cli tui` 复用 `/api/health`、`/api/me`、`/api/models`、`/api/projects`、`/api/sessions/{id}` 与任务创建/SSE/审批/取消接口，Go SDK 补齐任务创建字段 `project_id / reasoning / goal / sandbox_offline` 以及 `ListModels / ListProjects / GetSessionDetail`。
- 插件生态与 MCP（v1.16.0）：`GET /api/plugin-market`（目录源、目录插件与已安装状态）、`POST /api/plugin-market/sources`、`DELETE /api/plugin-market/sources/{id}`、`POST /api/plugin-market/install`（`{source_id,name,confirm_permissions}`；权限变化未确认返回 409 与权限明细）；`GET /api/plugin-configs`、`GET/PUT /api/plugin-configs/{name}`（JSON Schema 校验与保存）；`POST /api/skills/import`、`PUT /api/skills/{name}/state`、`GET /api/skills` 返回启用状态/来源/角色模板；`GET/POST/DELETE /api/mcp`（Streamable HTTP MCP Server，Bearer API 令牌鉴权，工具级作用域校验）。
- 知识库与记忆治理（v1.15.0）：`GET /api/knowledge/index`（索引状态与共享 embedding 状态，不含密钥）、`PUT /api/knowledge/index`（分块 200–2000 字并重建）、`POST /api/knowledge/index/rebuild`、`GET /api/knowledge/search?q=&types=file,note,memory&mode=auto|keyword|hybrid&limit=&project_id=`（跨资料/笔记/记忆分组与融合结果，带来源/偏移/片段/分数）、`POST /api/knowledge/embed`（用已开启的 BYOK embedding 生成待处理向量，失败自动回退关键词）；`POST /api/files/bulk`（批量目录/标签/删除）；记忆 `GET /api/memory?project_id=`、`POST /api/memory/items`（支持 project_id/confidence/来源字段）、`POST /api/memory/items/{id}/archive|restore`、`DELETE /api/memory/trash/{id}`、`GET /api/memory/items/{id}/versions` 与 `POST .../versions/{version_id}/restore`，删除默认移入回收站。
- 工作流：工作流定义与运行沿用 `/api/workflows`；新增 `GET /api/workflow-runs/{id}/logs`（步骤级尝试日志，旧运行自动从步骤结果合成）、`POST /api/workflow-runs/{id}/retry`（仅失败/已停止运行可按原运行快照重跑，已完成步骤沿用结果，活跃运行 409）与 `GET /api/workflow-runs` 的 `workflow_id/status/trigger_source/q/from/to/limit/format=csv` 筛选与 CSV 导出。模板与导入导出：`GET /api/workflow-templates`、`GET /api/workflow-templates/{key}/export?format=json|yaml`、`GET /api/workflows/{id}/export?format=json|yaml`、`POST /api/workflows/import`（JSON 包装 `{format:"json"|"yaml"|"",content,dry_run}`，严格字段/单文档/64 KB 上限并复用现有步骤与 JSON Schema 校验；导出不含 Webhook 密钥与订阅监控绑定，预览返回 `name_conflict` 与规范化文档）。
- 完成回调：创建任务时传公网 `callback_url`，响应返回一次性 `callback_secret`；终态后 POST `task.finished`，头含 `X-Badseed-Event` / `X-Badseed-Task` / `X-Badseed-Signature: sha256=HMAC(secret, body)`，失败重试 2 次，只投递一次。
- 令牌作用域：`full` 全部接口；`tasks` 智能体任务写操作 + 工作区只读 + `me`/`models`；`read` 仅 GET/HEAD。仅支持 `Authorization: Bearer`（旧 `X-API-Key` 已移除）。

## 5. 质量与验收要求

- 后端：`go test ./...`、`go vet ./...` 必须通过；关键链路具备单元或集成测试（模型健康、上下文压缩、工具流、工作区、技能、智能体执行与审批、快照回滚、LSP / 格式化、Python 插件、逐编辑版本、API 令牌、Go SDK）。
- 知识库与记忆治理：资料/笔记/记忆 FTS5 关键词检索、可选 BYOK embedding 混合检索与失败回退；索引增量更新与删除清理、分块配置与重建；记忆版本/归档/回收站/来源/置信度/重复建议与项目隔离。
- 插件生态与 MCP：目录源防 SSRF、checksum/签名校验与篡改拒绝、权限变更 409 确认、目录源删除不卸载、离线可用；配置 Schema 校验与占位符展开；技能启停/项目覆盖/导入与角色模板；MCP 工具列表、只读/写入作用域与审计日志。
- 教学、对比与通知（v1.19.0）：对比记录保存/历史/公开只读分享（HTML 转义、noindex、过期与撤回失效、跨用户隔离）；题库 JSON 导出不含账号信息、导入校验格式/大小/重名；趋势聚合沿用可计分试卷口径并按学科/班级筛选；通知单条已读只影响本人；三档自动路由与实际模型选择一致。
- 远程工作区（v1.20.0 / v1.21.0）：凭据密文不落明文且错密钥/篡改解密失败；主机指纹错配拒绝连接；SFTP 与 Docker/WSL 执行模式路径穿越/符号链接逃逸/超大文件拒绝；拉取/推送冲突跳过与 `force` 覆盖；推送未确认 400；远程预览不泄露 Badseed Cookie 与远端 Set-Cookie；远程 PTY 输入/输出/调整/停止、SSE 回放与 `since` 续传、跨用户隔离与审计；Docker/WSL 包装命令经假 docker/wsl 脚本验证确实在目标运行环境内执行；智能体 remote 写操作强制审批；跨用户连接/项目隔离与审计记录；真实浏览器桌面/移动端验收。
- 可观测性与运维（v1.18.0）：`/metrics` 鉴权与关键指标族存在；HTTP 响应 `X-Trace-Id` 可查 span 树；任务/工具/模型 span 同 trace 且 `trace_id` 落库；日志脱敏与滚动文件、慢请求/5xx/客户端错误持久化；外部探测与备份检查告警/冷却/恢复通知；备份演练加密回环、旧备份保留 14 份、失败告警；上传清理仅命中未引用旧文件且默认 dry-run；旧库升级幂等、并发聚合与事务回滚测试通过；黄金评测 9 场景全部通过且 CI 与基线比较；`govulncheck`、`npm audit` 无高危，SBOM 与发布包 SHA-256 可追溯。
- 客户端与契约：OpenAPI 路由扫描与运行期契约一致测试通过；CLI 退出码/JSON 错误分类/全命令假服务验收通过；`tui` 单测覆盖 60×18 至 120×36 布局、提交/流式/完成、审批允许/拒绝去重、斜杠命令与配置、历史与恢复，真实本地服务 + 伪终端完成首屏/任务/续聊/会话恢复/项目与模式切换/`/model` 补全验证；app-server 核心方法与任务流订阅测试通过；`generate_doc` 工作区产物测试通过。
- 前端（v1.21.1 硬化）：`npm run lint` 0 errors / 0 warnings、`npx tsc --noEmit`、`npm run build` 通过；弹窗遮罩、可点击卡片/会话行与批注按钮具备可访问性语义和键盘操作；8 张视觉回归基线可在本地假模型种子环境通过 `local_e2e.py --visual --skip-smoke` 复现（差异 0.000%）；桌面（1440×900）、平板（768×1024）、移动端（390×844）与横屏（844×390）逐页检查无横向溢出、无控制台错误；自定义弹层焦点圈闭与 Escape 关闭、离线队列失败回队重试验收通过。
- 发布：按语义化版本递增 `MAJOR.MINOR.PATCH` 版本号，`bash deploy/deploy.sh` 上线后检查 `/api/health` 版本并做线上真实点击验证。