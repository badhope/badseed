# Badseed × ZCode 全量对标计划与自主待办队列

> 目标：以 ZCode 为唯一前端与交互参照，把 ZCode 已有的核心体验逐模块学过来、搬进 Badseed 的真实页面与接口，并保持 Badseed 已有且 ZCode 没有的能力（自托管、BYOK、资料库/记忆、专项工具、工作流、远程工作区、多模型对比、计费后台、离线队列、Windows 客户端等）。
> 原则：**只比 ZCode 多，不比 ZCode 少；学做法不复制代码；不堆边缘业务；每项都必须落真实页面/API、真实浏览器截图验收、上线可见。**
> 自主推进：后续无需用户反复回复“继续”，直接按本文件「自主执行队列」从 P0 未勾选项依次取任务；完成一项立即勾选并写清版本、提交、发布目录与验收结果。

## 1. 参考基线（已真实克隆核对）

| 项 | 值 |
| --- | --- |
| 参考仓库 | `zai-org/ZCode`（Apache-2.0） |
| 本地克隆 | `/home/user/refs/ZCode`（`git log -1`: `82a618d4 chore: sync ZCode source v4.2.0`） |
| 前端体积口径 | `packages/ui/src` 共 **219 个目录、2265 个文件**；其中 `settings/` 225、`project-sidebar/` 95、`app-shell/` 72、`plugin-ui/` 73、`browser-use/` 31、`mentions/` 24、`workspace-file-tree/` 22、`workspace-file-search/` 6、`git-graph/` 6、`remote/` 4 + `remote-connection/` 12、`shortcuts/` 9、`image-preview-editor/` 11、`selection-comment/` 11、`voice-input/` 11、`terminal/` 8、`command-center/` 2 |
| ZCode 后端/多端参考 | `packages/` 66 个目录；`apps/zcode-cli/packages` 33 个包（core/runtime/tool/subagent/workflow/plugin/skills/mcp/compact/context/memory/permission 等）；`packages/ui/src/browser-use` + `zcode-cua` 插件；`remote`/`desktop`/`android`/CLI/TUI |
| Badseed 当前 | `web/src` 约 67 个文件（React 18 + TS + Vite 5，无路由库/CSS 框架）；后端 `server/internal` 24 个领域包；`desktop/windows` 轻客户端；当前版本 v1.31.0 |

> 说明：Badseed 的文件数远少于 ZCode（单文件承载多个弹窗/分区），所以对照以「组件职责与交互闭环」为准，不以文件数复制。此前已按目录逐项核对 ZCode 的 `app-shell`、`project-sidebar`、`settings`、`command-center`、`v4` 等核心交互；本文件把剩余差距全部显式排入可执行队列。

## 2. 能力覆盖矩阵（ZCode → Badseed）

图例：✅ 已具备且体验达标；🟡 部分具备/有差距；❌ 尚未具备；🚀 Badseed 超出 ZCode 的能力。

| 模块 | ZCode 参考 | Badseed 现状（v1.31.0） | 差距与处理 | 状态 |
| --- | --- | --- | --- | --- |
| 设计令牌/中性主题 | `DESIGN.md` 中性浅色/深色 | v1.29.0 ZCode Neutral 浅色默认 + 中性深色，删除 Nocturne 全套素材与 3D/粒子 | 已完成对齐 | ✅ |
| 应用壳与一级侧栏 | `app-shell/WorkspaceShellLayout.tsx`、折叠侧栏、brand | `App.tsx` rail（新对话/功能/最近对话/命令/反馈/账户），可折叠、移动端抽屉 | 一级结构已对齐；缺项目分组与全局项目切换（见 ZC-01） | 🟡 |
| 项目/工作区侧栏 | `project-sidebar/`（95 文件：项目创建/编辑/删除、归档管理、分组任务、信任确认、hover 卡） | 项目 API `/api/projects` + `Agent.tsx` 内项目切换/新建/重命名/删除/移动会话；全局侧栏不显示项目 | 提取全局侧栏项目区与新建/切换入口 | 🟡 ZC-01 |
| 对话空态 | `ConversationDraftEmptyState.tsx` | 品牌标 + “有什么可以帮你？”+ composer + 建议卡 | 已对齐，保留 Badseed 建议刷新 | ✅ |
| 对话输入区/工具栏 | `ConversationComposer`、`chat-input-toolbar`、`composer-toolbar-layout`、`composer-edit-mode` | 附件（图/文档）、资料库、助手、语音/实时语音、听写、联网、工作区、对比、润色、模型选择、斜杠指令、编辑重发、分支、重答/版本 | 缺运行中排队（已完成 v1.30.0）；缺 `@` 工作区文件提及、引用选区回复、图片编辑；composer 移动端密度继续收敛 | 🟡 ZC-04/05 |
| 运行中排队 | `ConversationQueuePanel` | v1.30.0 `.run-queue`：排队/自动续发/失败保留/发送下一条/清空 | 已完成；后续可选：排队消息编辑与排序拖拽 | ✅ |
| 工作区执行模式 | 权限模式、Goal（`Goal 目标模式`） | v1.30.0 Chat 内执行选项条：自动/确认/只读计划 + 目标模式，持久化并传 `permission_mode`/`goal` | 已完成；Agent 页原有模式/目标继续保留 | ✅ |
| 消息操作 | 编辑、重试、分支、复制、分享、导出 | 编辑重发、重答保留旧版本、分支对话、复制、分享、导出、存笔记、多版本切换 | 已对齐；可补「引用回复/选区评论」（ZC-05） | ✅/🟡 |
| 命令中心 | `command-center/CommandCenterDialog.tsx` + 搜索历史 | `CommandPalette.tsx`（Ctrl/⌘+K 搜会话/消息/笔记/资料 + 全站操作 + 键盘导航） | 缺搜索历史、快捷命令自定义、快捷键帮助面板 | 🟡 ZC-05 |
| 设置中心 | `settings/` 225 文件 + `settings-search/` + 左侧分区与独立页面 | `Settings.tsx` 四分区（账户/模型/偏好/帮助），v1.31.0 起独立 URL `/settings/account|models|prefs|support`，支持旧 `?tab=cap`；单页内容较长 | 下一步：左侧独立设置目录 + 设置项搜索 + 子分区拆分；缺浏览器/电脑控制/命令设置 UI | 🟡 ZC-02 |
| 右侧工作面板/侧栏 | `app-shell/SidePane*`（72 文件：文件/tab 概览、计划详情、子智能体目录、工作流运行/产物、终端、浏览器标签、选区侧聊） | `Agent.tsx` 内有文件/产物/终端/LSP/Git/预览抽屉；Chat 开启工作区后直接切到 Agent 任务线程 | 缺统一的 Chat 右侧/全屏工作面板、Chat 内联任务时间线与产物预览 | ❌ ZC-03 |
| 文件树/文件搜索 | `workspace-file-tree/` 22、`workspace-file-search/` 6 | Agent 工作区文件列表、代码索引搜索、`@` 文件提及（Agent 输入区） | Chat composer 缺 `@` 提及；文件树搜索/过滤与键盘导航可继续对标 | 🟡 ZC-04 |
| 终端/后台命令 | `terminal/` 8、`app-shell/AnimatedTerminalPanel`、`BackgroundBashOutputSidePane` | Agent 页 PTY 终端、远程工作区 PTY、任务事件列表 | 终端已具备；缺侧栏式后台 bash 输出面板与一键查看产物 | 🟡 ZC-06 |
| 浏览器/电脑控制 | `browser-use/` 31、`cua-permission`、playwright MCP、桌面浏览器标签 | 后端内置官方 Playwright MCP（`mcp__browser__*`，导航/点击/输入/截图落盘），环境有浏览器可用状态字段 | 后端已有；缺独立浏览器侧栏/Tab、权限弹窗与实时截图预览；电脑控制（CUA）未做 | 🟡 ZC-07（P2） |
| Git/分支/工作树 | `GitPane/`、`git-graph/`、`git-branch-switcher/`、`managed-worktrees/` | 仓库状态/分支/提交/远程同步/分支对比/PR 草稿/变更复核/独立工作树合并丢弃（Agent 页） | 功能齐全；缺提交图（git graph）、分支切换器快捷入口与工作树独立管理页 | 🟡 ZC-08 |
| 子智能体协作 | `SubagentDirectorySidePane`、`SubagentSessionSidePane` | 后端三路并行 read 子任务 + 并行写子任务 + 任务事件持久化；Agent 任务事件展示 | 缺子智能体目录侧栏与单独会话/日志查看 | 🟡 ZC-09 |
| 自动化/工作流 | `AutomationEditView`、`workflow-timeline/`、`workflow-graph/`、`WorkflowRunSidePane` | Automation 五页签（提醒/简报/监控/工作流/通知）、DAG 编辑器、运行详情/重跑/导出、模板库 | Badseed 能力接近超集；补工作流运行侧栏与图形化运行时间线 | 🟡 ZC-10 |
| 插件/技能/市场 | `plugin-ui/` 73、`settings` 市场源管理、`plugin-api` | 助手/技能/Python 事件插件/Agent Plugins 1.0 目录源与校验/权限清单/配置表单/MCP Server | 市场管理 UI 可向 ZCode 学习（搜索、来源管理、安装/升级差异确认、导出导入） | 🟡 ZC-11 |
| 远程/移动远控 | `remote/`、`remote-connection/`、`remote-connection-flow`、`mobile-ui` | 远程工作区（SSH/Docker/WSL/PTY/文件同步/端口预览）+ 移动纯对话、抽屉、底栏 | 缺类似 ZCode Remote 的手机端二维码/设备配对与远程电脑状态页；移动端工作区面板改全屏抽屉继续打磨 | 🟡 ZC-12 |
| 移动端对话 | `mobile-ui` + ZCode Remote（选择电脑/任务首页/新任务检查） | 390px 下纯对话、汉堡抽屉、输入区附件/工具折叠；页面底栏 4 项 | 已大幅对齐；继续：工具区更紧凑、任务运行态用全屏抽屉、底部安全区与键盘避让回归 | 🟡 ZC-13 |
| 图片/附件预览编辑 | `attachment-preview/`、`image-preview-editor/` | 图片上传/预览/资料库文件预览/下载/大文本截断/二进制 hex | 缺图片裁剪/旋转/标注编辑器；附件预览器可统一 | ❌ ZC-14（P2） |
| 语音输入 | `voice-input/` 11 | 单次听写 + 连续语音对话 + 实时语音（低延迟可打断） | 已超出 ZCode 常见能力 | 🚀 |
| 快捷键/新手引导 | `shortcuts/` 9、`onboarding/`、`new-tab-launcher` | 快捷键提示、Ctrl/⌘+K 命令面板、Chat 建议卡、引导步骤 1-3 | 缺独立「键盘快捷键」帮助弹窗与设置页可自定义快捷键 | 🟡 ZC-15 |
| 模型/Provider 能力 | `provider/`、`provider-node/`、模型能力与自动路由 | BYOK OpenAI 兼容模型、7 家平台预设、自动/快速/深度/看图路由、模型能力标签、语音/图像/搜索/实时语音配置、逐项自检 | 已对齐并更偏国内模型；补自动路由可视化说明与设置搜索 | ✅/🟡 |
| 会话/历史/归档 | ProjectSidebar 归档管理、会话列表 | 会话搜索/置顶/标签/归档/管理全部对话/分支/历史搜索 | 缺归档管理独立页与项目维度分组（并入 ZC-01） | 🟡 ZC-01 |
| 分享/反馈/通知 | `web-share/`、`share-ui/`、`feedback/`、`global-notice` | 会话只读分享/密码/撤回、对比 72h 分享、笔记分享、反馈弹窗、站内通知中心、PWA 更新提示 | 已对齐；补分享访问统计/有效期展示（低优先级） | ✅ |
| 设置各子功能 | 浏览器设置、电脑控制、Commands、外部 Agent 导入、快捷键、数据目录、动态工作流 | 账户安全/密码/TOTP/API 令牌/通知推送/数据导出/余额流水/模型与能力/偏好与提醒/帮助反馈 | 缺 Commands 管理页、快捷键设置、浏览器/CUA 设置、外部 Agent 导入 | 🟡 ZC-02/15 |
| CLI/TUI/IDE 协议 | `zcode-cli`、TUI、ACP、app-server | `badseed-cli run/watch/tui/acp/app-server`、Go SDK、ACP v0.20.0、stdio JSON-RPC | 已对齐/超出；缺 VSCode 扩展壳（ZCode 也依赖外部编辑器，P2 可按需） | 🚀/🟡 |
| 桌面端 | `packages/desktop` Electron、Android | `desktop/windows` WebView2 轻客户端（单 EXE、托盘/热键/未读/自启/离线重试） | Windows 已可用；Linux/macOS 桌面与 Android 未做（P2，按需） | 🟡 ZC-16（P2） |
| 审批/权限/安全沙箱 | `request-security-edition`、`cua-permission`、permission 包 | bwrap 严格沙箱、cgroup 资源限制、网络白名单代理、命令 AST 预检、审批/计划模式、提示注入隔离、审计 | 超出 ZCode 常见本地能力；浏览器/CUA 权限需接入现有审批 | 🚀 |
| 观测/评测/备份/计费 | telemetry、eval | OTel/Prometheus、慢请求、黄金评测 9 场景、备份告警、余额账本/订单/退款/兑换码/CSV/管理后台 | 超出 ZCode 常见能力 | 🚀 |
| 资料库/笔记/记忆/专项工具/多模型对比/在线画布 | 无直接对应 | 资料库四页签、笔记、记忆治理、改试卷/项目体检/资料调研/自定义专项、多模型对比 | 超出 ZCode 范围，持续保留优势 | 🚀 |

## 3. 自主执行队列（Backlog）

> 规则：按 P0 → P1 → P2 顺序推进；每项独立可验收、独立发布；不依赖用户重复确认。完成一项把 `[ ]` 改为 `[x]`，并在该项后追加版本、提交、线上验收证据。

### P0：核心界面与工作流对齐（优先做完）

- [x] **ZC-01a 中性主题与首页/登录/后台重构** — v1.29.0（提交 `fa49272`，线上 1.29.0，入口 `index-B15PiTTw.js` + `index-DlYg-wi1.css`）
- [x] **ZC-01b 运行中排队 + 工作区执行模式/Goal** — v1.30.0（提交 `4686b5e`，线上 1.30.0，入口 `index-NUoWMPRV.js`）
- [x] **ZC-02a 设置独立 URL 子页面**（`/settings/account|models|prefs|support`、旧 `?tab=cap` 兼容）— v1.31.0（本版）
- [x] **ZC-01 全局项目/工作区侧栏** — v1.32.0（本版）：左侧 rail 新增「项目」区：主工作区 + `/api/projects` 项目列表（名/任务数）、新建项目、项目行内「更多」菜单重命名/删除、当前项目标记（`当前：xxx`）、按当前项目过滤最近对话（普通对话保留，项目任务按 `project_id` 过滤）；切换写入 `bs_ws_project` Cookie 并广播 `bs:project-switch`，Agent 页监听同步筛选器/目录/清理旧会话，Agent 新建/改名/删除广播 `bs:projects-changed` 让侧栏即时刷新；Agent 挂载优先尊重当前项目 Cookie，删除/不存在自动回退主工作区；折叠侧栏自动隐藏项目区，移动端抽屉同步。
  - 验收：Playwright 模拟登录用户验证项目区渲染（主工作区/论文项目/工具站）、点击切换 Cookie 变为 `p1`、最近对话按项目过滤、点 + 新建项目后列表出现「新项目测试」且 Cookie 变 `p3`、无 pageerror；390×844 移动抽屉可见项目区且 `scrollWidth===innerWidth`；桌面截图 `/tmp/bs-zcode/rail-projects.png`、移动截图 `/tmp/bs-zcode/rail-projects-mobile.png`。
- [x] **ZC-02b 设置中心 ZCode 式独立页布局 + 设置搜索** — v1.33.0（本版）：桌面左侧 220px 设置目录（标题/说明/搜索/四个分区）右侧内容区，移动端折叠为顶部 2×2 分区；新增设置项搜索（账户/密码/导出、余额/充值/订单/流水、能力自检、模型/语音/图像/搜索 Key、主题、快捷指令、推送、反馈、帮助共 9 组关键词），输入即出结果，Enter/点击跳转对应分区并滚动到卡片高亮 1.3s，刷新/前进后退保持 URL 分区；设置内已有快捷指令 CRUD 与帮助/快捷键入口；同时把旧主题按钮文案改为「浅色（中性）/ 深色（中性）」。
  - 验收：Playwright 实测 `/settings/models` 左侧目录布局 `grid-template-columns: 220px ...`；搜索“主题”命中「外观与主题」，点击后 URL 变 `/settings/prefs`、分区切到「偏好与提醒」、目标卡片出现 `.settings-flash` 高亮；桌面与 390×844 移动端均无横向溢出、无 pageerror（截图 `/tmp/bs-zcode/settings-search.png`、`settings-mobile.png`）。
- [x] **ZC-03 Chat 统一工作面板/任务侧栏（核心版）** — v1.34.0（本版）：新增 `components/WorkPanel.tsx`，Chat 内开启「工作区」或 `/code` 创建任务后不再整页跳走，右侧滑出任务面板（桌面 440px，移动端全屏）：概览（任务描述、模型、执行方式/目标模式、轮数、实时输出/交付结果/错误）、步骤时间线（持久化事件状态：完成/执行中/等待确认/出错/拒绝，等待审批可直接允许/拒绝并复用 `/api/agent/tasks/{id}/events/{ev}/approval`）、改动列表（新增/修改/删除文件路径，跳完整工作区复核）；面板关闭后保留顶部「查看进度」条；保留「在完整工作区打开」按钮跳 Agent 页；每 1.3s 轮询 `/api/agent/tasks?session_id=`，页面隐藏时暂停。
  - 验收：Playwright 模拟任务流验证：Chat 发送工作区任务后不跳页、面板自动打开并显示任务描述，切「步骤」显示 3 个事件与「允许/拒绝」审批按钮，切「改动」显示 1 个修改文件，无 pageerror；桌面截图 `/tmp/bs-zcode/work-panel.png`。事件审批路径与 Agent 页既有逻辑一致。
- [x] **ZC-04 Chat `@` 工作区文件/技能提及** — v1.35.0（本版）：`Chat.tsx` 输入框输入 `@` / `$` 时懒加载 `/api/workspace/files` 并解析工作区文件与 `skills/<名>/SKILL.md` 技能列表；浮层 `.chat-mention-menu` 实时筛选（最多 8 项，显示文件大小/工作区技能），支持 ↑↓ 选择、Enter/Tab 插入、Esc 关闭、鼠标悬停/点击；插入为 `@路径 ` / `$技能 ` 文本进入消息上下文；无结果/未登录/加载失败显示中文提示；输入框 title 与首页快捷键提示补 `@`/`$` 说明。
  - 验收：Playwright 模拟工作区文件列表验证输入 `请参考 @App` 出现 `@src/App.tsx · 1.2 KB`，Enter 插入为 `请参考 @src/App.tsx `；输入 `用 $check` 命中工作区技能并插入 `$check `；无 pageerror；截图 `/tmp/bs-zcode/chat-mention.png`。
- [x] **ZC-05 选区引用/消息快捷操作增强** — v1.35.0（本版）：回答/用户消息选中文本后浮出 `.sel-quote-bar`「引用回复 / 复制」工具条；引用回复把选中文本转成 Markdown `> ` 引用块填入 composer 并聚焦，可继续补充问题；复制调用 `copyText`；滚动或打开命令面板自动收起。Command Center 新增最近搜索（localStorage `bs_cmd_history`，去重保留最近 8 条，空查询显示 chips 可点击复搜、支持清除）与「快捷键」帮助视图（9 条快捷键：Ctrl/⌘+K、Ctrl/⌘+Shift+O、/、@、$、Enter、Shift+Enter、↑↓、Esc，可返回搜索）。
  - 验收：Playwright 实测选中回答出现「引用回复 | 复制」，点击引用后输入框得到 `> 这是一段可被选中的回答内容，用来验证引用回复。`；命令面板执行「设置」后重开显示「最近搜索 · 设置 · 清除」；快捷键视图显示 9 行；无 pageerror（截图 `/tmp/bs-zcode/shortcuts.png`）。
- [x] **ZC-06 移动端纯对话与全屏抽屉精修** — v1.36.0（本版）：390×844 逐页截图巡检对话/资料库/工具/自动化/设置/任务中心，发现并修复全局移动端按钮裁切：`views.css` 的 `button{min-width:44px!important}` 使 `.row` 内中文长按钮（访客门禁「登录 / 注册，解锁完整功能」、设置账户登录按钮）被 flex 压缩溢出，新增移动端规则允许按钮换行、`flex:0 0 auto`、`height:auto;min-height:38px`；首页建议卡移动端只展示前 2 条（其余渐进披露），空态间距收紧；`.chat-mention-menu` 弹出间距、`.work-panel-reopen` 宽度适配 390；全屏工作面板（ZC-03 WorkPanel）≤720px 已有 `width:100%;border-left:0;box-shadow:none` 与顶部安全区。
  - 验收：Playwright 390×844 实测 `/`、`/library`、`/tools`、`/automation`、`/settings/account`、`/tasks` 均 `scrollWidth===innerWidth`、无 pageerror；修复后所有 `.btn` 无横向文字溢出（`scrollWidth <= clientWidth+2`）；设置/自动化/对话截图 `/tmp/bs-mobile/settings-fixed.png`、`automation-fixed.png`、`chat-fixed.png` 复核按钮完整换行显示。

- [x] **ZC-24 应用壳层整体对齐（用户返工专项）** — v1.39.0（本版）：对照 `/home/user/refs/ZCode` 的 `project-sidebar/index.tsx`、`ProjectSidebarNavigation.tsx`、`NewTaskButtonGroup.tsx`、`ProjectSidebarListHeader.tsx`、`WorkspaceHeader.tsx`、`ConversationDraftEmptyState.tsx` 重做 Badseed 壳层，不再保留旧 rail 的视觉结构：264px 侧栏 = 48px 品牌栏 + 透明 ghost「新对话」行（含 `Ctrl+Shift+O` 快捷键）+ 32px ghost 主导航（去掉黑底按钮/左黑条/功能分组标题）+ `任务` 列表头（搜索/新建图标）+ 可折叠 `项目` 段 + 紧凑 `对话` 列表 + 紧凑头像/设置齿轮底栏；折叠为 56px 图标栏；主区增加始终显示的 48px 顶栏（标题/分享导出/对比/工作区），移动端让位左上菜单；首页改为 ZCode 六档时间问候 + 水印 Brand（无营销大标题、无引导卡、无绿色径向背景）+ 16px 圆角 composer + 紧凑建议行。文件：`web/src/App.tsx`、`web/src/views/Chat.tsx`、`web/src/styles/zcode.css`、`web/src/styles/mobile.css`。
  - 验收：typecheck、lint 0 警告、build 通过；Playwright 模拟登录用户走通首页、折叠、命令面板、设置、项目切换（Cookie `p1`）、会话打开、工作区、移动抽屉，无 pageerror；截图 `/tmp/bs-zcode-shell/desktop.png`、`collapsed.png`、`mobile.png`、`mobile-rail.png`、`settings.png`、`agent.png`。

- [x] **ZC-25 移动端壳层整体对齐 ZCode Remote（用户返工专项）** — v1.40.0（本版）：对照 `/home/user/refs/ZCode` 的 `WebRemoteControlMobileShell.tsx`（44px 聊天顶栏：返回箭头 + 标题 + 主题菜单；Home/Chat 双页状态与 history）、`WebRemoteControlDeviceHeader.tsx`（设备行）、`WorkspaceShellLayout.tsx`（移动端 renderTaskHome=项目侧栏、chatHeader=compact WorkspaceHeader）重做 Badseed 移动端：删除旧 `.mobile-nav-btn` 悬浮胶囊、`.mobile-nav-mask`、`.mobile-dock` 底栏和侧滑抽屉；手机首屏为全屏任务/项目首页（顶部设备行 + 新对话 + 工作台导航 + 任务/项目/对话 + 底部账户/设置）；聊天页 = 44px 返回/标题/主题顶栏 + 34px 工作区上下文条 + 对话区 + 底部 composer（空态去掉建议/模板/快捷键，隐藏种子线）；非对话页用统一 44px 返回条返回首页并去掉重复标题。文件：`web/src/App.tsx`、`web/src/views/Chat.tsx`、`web/src/styles/zcode.css`。
  - 验收：typecheck、lint 0 警告、build 通过；Playwright 390×844 走通首页→新对话→返回→项目切换→资料库/自动化/工具/设置→最近会话→深色主题，无 pageerror、无横向溢出；截图 `/tmp/bs-mobile2/home.png`、`chat-empty.png`、`chat-session.png`、`library.png`、`settings.png`、`chat-dark.png`；1440×900 桌面回归正常。

- [x] **ZC-26 工作区 Agent 移动端打磨（GPT/豆包式简洁布局 + 右侧工具抽屉）** — v1.41.0（本版）：修复用户实拍反馈的旧移动工作区问题（底部常驻工具页签、超大顶栏按钮、底部「最近删除」栏、横向溢出）。`Agent.tsx`：移动顶栏 = 44px「← 工作区 + 面板图标 + ＋图标」+ 34px 历史任务 select 上下文条；项目筛选条移入抽屉；工具面板 `.agent-files` 在 ≤720px 改为右侧覆盖抽屉 `min(92vw,420px)`（带遮罩，`.mobile-open` 滑入），5 个页签（产物/预览/仓库/终端/浏览器）等宽全部可见，创建/收起/刷新在第二行；隐藏旧底部把手、底部抽屉样式与「最近删除」栏；工作区空态去掉大图标与示例卡；输入区改为与对话页一致的 16px 圆角单卡 composer + 紧凑执行设置胶囊；预览保持全屏。文件：`web/src/views/Agent.tsx`、`web/src/styles/zcode.css`。
  - 验收：typecheck、lint 0 警告、build 通过；390×844 `/agent` 无横向溢出、无 pageerror；右侧抽屉宽 359px 开合正常，五个页签完整可见，仓库/浏览器/产物面板与项目筛选正常；桌面 1440×900 回归不变；截图 `/tmp/bs-agent-mobile/agent.png`、`drawer-files.png`、`drawer-repo.png`、`drawer-browser.png`、`desktop-agent.png`。

### P1：工作区/自动化/生态补齐

- [x] **ZC-03b Chat 工作面板进阶 Tab** — v1.37.0（本版）：`WorkPanel.tsx` 新增三个 Tab：**产物**（读 `/api/workspace/files`，过滤交付格式与 skills/projects/.badseed/browser-output，按任务改动优先+修改时间排序，图片缩略图点击开面板内全屏预览/原图，文档显示文件行直达 `/api/workspace/file`，支持刷新与跳完整工作区）；**终端**（读 `/api/workspace/runtime` 终端列表、select 切换、`/api/workspace/terminals/output?id=&offset=-1` 每 2s 刷新输出，PTY 提示到完整工作区操作）；**浏览器**（筛选 `browser-output/` 图片画廊，缩略图点击预览原图，无截图时中文引导 Playwright MCP；支持刷新）；tabs 横向可滚动适配移动端；预览层 .work-preview 带原图/关闭按钮。
  - 验收：Playwright 模拟任务流验证 6 个 tabs（概览/步骤/改动/产物/终端/浏览器），产物页显示 1 个文档行 + 1 个图片缩略图，终端页显示 mock 输出，浏览器页显示 1 张 `browser-output/home.png` 缩略图，无 pageerror；截图 `/tmp/bs-zcode/work-panel-tabs.png`。
- [x] **ZC-07 浏览器侧栏与站点白名单（CUA 留 P2）** — v1.38.0（本版）：**后端**：新增 `workspace.BrowserPolicy`（`.badseed/browser.json`，默认不限制；`whitelist_only + allowed_hosts` 支持域名/完整 URL/通配符 `*.domain`，规范化去重、最多 50、非法域名报中文错误）；新增 `GET/PUT /api/browser/policy`（登录用户，按当前项目工作区根目录读写）；`execMCPTool` 对内置 `browser_navigate` 调用前执行 `BrowserURLAllowed`，命中白名单外返回中文拦截原因并标记工具失败，策略损坏拒绝放行；新增 `browser_policy_test.go` 覆盖默认放行/去重/通配符/拦截/非 http/非法域名/损坏文件拒绝。**前端**：新增 `components/BrowserPanel.tsx`（`BrowserPanel` + `BrowserPolicyCard`）：Agent 侧栏新增「浏览器」Tab，显示 Playwright MCP 可用状态、`browser-output/` 验收截图缩略图画廊（点击面板内预览/原图）、站点白名单卡片（关闭时「允许任意站点」，开启前弹 `uiConfirm` 确认，textarea 填域名/URL/通配符，保存后中文状态反馈）；Chat WorkPanel 浏览器 Tab 补可折叠「站点白名单与浏览器权限」；修复 Agent 5 个侧栏 Tab 与右上操作按钮重叠（Tab 行自动换行缩窄）。CUA 桌面控制按计划仍在 ZC-22 评估，不在本项范围内。
  - 验收：`go test ./internal/workspace -run TestBrowserPolicy -count=1`、`go test ./internal/api -run 'TestHealth|TestSandbox'` 通过；Playwright 模拟登录工作区验证「浏览器」Tab 可点击、截图 1 张、白名单卡片渲染、点击开启弹出确认弹窗、确认后保存 `whitelist_only:true` 与 `['example.com','*.badhope.top']`、无 pageerror；截图 `/tmp/bs-zcode/browser-panel.png`。
- [x] **ZC-08 Git 提交图与工作树管理**：v1.42.0：后端 `workspace.GitGraph`/`GitBranchCurrent`/`GitWorktreeStatus`/`GitWorktreeDiscard` + `GET /api/workspace/git/graph`、工作树 `merge/discard`（活动任务返回 409），单测 `TestGitGraph*`；Agent 仓库面板新增提交图分页、分支切换确认、工作树状态/领先落后/合并/在主工作区打开/移除/丢弃（写操作均确认）。
- [x] **ZC-09 子智能体目录侧栏**：v1.42.0：Agent 侧栏新增「子智能体」页签聚合任务子智能体（角色/模型/状态/轮数/tokens），点击「事件与结果」打开详情弹窗查看结果、匹配事件并可取消运行中子任务；复用持久化任务事件。
- [x] **ZC-10 工作流运行侧栏/时间线**：v1.42.0：Workflows 运行详情新增图形化阶段时间线（点击阶段展开步骤结果）、两次运行对比（步骤状态/耗时/tokens 差异高亮）与步骤产物卡/复制。
- [x] **ZC-11 插件/技能市场管理 UI 对齐**：v1.42.0：Specialties 插件市场新增搜索过滤（名称/描述/作者/分类）、已安装插件与 MCP 状态折叠区（版本/权限清单/可更新），保留来源管理、安装/升级确认、导出/导入与专项编辑。
- [x] **ZC-12 远程连接/移动远控**：v1.42.0：后端新增内存短期配对（`POST /api/remote/pairing`、GET/request/approve/reject，10 分钟 TTL、同账号校验、电脑端审批）；远程工作区新增连接健康/延迟/当前目录卡片与扫码二维码（qrcode 生成 `/remote?pair=`）；新增 `/remote` 移动三段式页（选择电脑→等待电脑确认→已连接进入任务首页）。
- [x] **ZC-15 快捷键中心（部分完成）**：v1.42.0：新增 `web/src/keymap.ts`，命令面板快捷键帮助新增「自定义键位」编辑器（点击捕获按键、Backspace 清空、冲突检测高亮、恢复默认），localStorage `bs_keymap` 持久化并接入全局 Ctrl/⌘+K、新对话与 `/` 聚焦输入。
- [x] **ZC-17 设置 Commands 管理**：v1.42.0：`quick_commands` 增 `example/enabled/sort_order` 与 `POST /api/commands/reorder`；设置页支持创建/编辑/删除、示例与变量提示（{{date}}/{{time}}/{{weekday}}）、上移下移排序、启用/禁用；Chat `/` 菜单跳过禁用项、显示示例并展开日期变量。
- [x] **ZC-18 图片附件预览编辑器**：v1.42.0：新增 Canvas 原生 `ImageAnnotator`（旋转 90°、裁剪选区、矩形/箭头/文字标注、4 色、撤销/清空、Esc 关闭），保存为新 PNG 附件（POST /api/files，不覆盖原图）；资料库图片行新增「编辑图片」入口。
- [x] **ZC-19 文件树/搜索侧栏**：v1.42.0：Agent 产物页签新增目录树（按目录折叠/展开、隐藏内置技能/隐藏目录）、树/平铺切换、文件名即时过滤 + 回车调用 `/api/code-index/search` 搜内容并显示摘要、↑↓/←→/Enter 键盘导航。
- [x] **ZC-20 会话归档管理与项目分组**：v1.42.0：复用会话 `archived` 字段与 PATCH；Agent 会话侧栏新增「批量管理」模式（全选、已选计数、批量归档/恢复、批量移到项目，结果经 role=status 提示），原归档视图/项目标签/单条归档保留。

### P2：多端与长期能力

- [x] **ZC-14 Linux/macOS 桌面与 Android**：v1.42.0：评估结论 `docs/DESKTOP-MOBILE-PWA.md`——macOS/Linux/Android/iOS 统一复用 Web/PWA（独立窗口、离线壳、通知/Web Push），不新增 Electron/Tauri 壳；`manifest` 配色修正为中性 `#FAFAFA`，设置页新增五平台安装指引；Windows 轻客户端保持不动。
- [x] **ZC-16 VSCode 扩展壳**：v1.42.0：新增 `extensions/vscode/` 纯 JS 轻量扩展（无运行时依赖）：以 `badseed-cli app-server` JSON-RPC 连接，令牌存 SecretStorage，提供连接、新建任务、会话列表、取消任务、断开与任务等待审批通知「允许/拒绝」；不复制 Agent runtime；`node --check` 通过，未上架市场。
- [x] **ZC-21 外部 Agent 导入/同步**：v1.42.0：新增 `POST /api/agent/import` 与设置页「外部 Agent 配置导入」：选择配置文件夹/文件或粘贴，识别 ZCode/Codex/Claude 风格 AGENTS.md/CLAUDE.md（追加到项目 AGENTS.md，保留原内容并带来源标记）、`skills/<名>/SKILL.md`（写入当前项目技能目录）、`commands/*.md`（保存为快捷指令）；只读文本不执行脚本。
- [x] **ZC-22 浏览器/Computer Use 深度能力**：v1.42.0：BrowserPolicy 新增 `deep_enabled`/`isolate_tabs`（默认关闭，开启前确认）；开启后 Playwright MCP 浏览器调用写入 `.badseed/browser-audit.jsonl`（导航/点击/标签/下载，白名单拦截也记录），新增 `/api/browser/audit` 读取/清空与 `/api/browser/download` 删除（只允许 browser-output/downloads 内）；浏览器侧栏新增点击流逐步回放（播放/暂停/滑杆/步骤列表）与下载管理；CUA 仍走原有逐次审批与沙箱，不新增绕过。
- [x] **ZC-23 主题/密度/无障碍收口**：v1.42.0：新增 `styles/a11y.css` 与 `docs/ACCESSIBILITY-AUDIT.zh-CN.md`：全局 `:focus-visible` 2px 高对比焦点环（覆盖输入框 outline:none）、全局 prefers-reduced-motion 与设置「减少动效」开关、高对比度媒体查询增强、设置「舒适/紧凑」密度持久化、小标签对比度提升到 AA、移动端新控件 40px 触控热区；修正设置页默认主题错误（dark→light）。

## 4. Badseed 已有优势（不能因学 ZCode 丢掉）

自托管单二进制 + bwrap/cgroup 严格沙箱 + BYOK 国产模型/自动路由；资料库/笔记/记忆治理/专项工具（改试卷/项目体检/资料调研/自定义插件）；多模型对比/保存分享/成本粗估；自动化五页签 + DAG 工作流/模板/重跑；远程工作区 SSH/Docker/WSL/PTY；离线缓存与待发队列；余额账本/订单/退款/兑换码/后台管理；OTel/Prometheus/评测/备份告警；Windows 轻客户端、CLI TUI、ACP 与 stdio app-server。

## 5. 验收与发布 SOP（每项必做）

1. 改前读本文件与相关代码，确认不与现有能力重复造轮子；优先复用已有 API/组件/生态库。
2. `cd web && npm run typecheck && npm run lint && npm run build`；后端/契约变更加 `go test ./...` 与 `go run ./cmd/openapi -check`。
3. 本地真实浏览器验证（桌面 1440×900 + 移动 390×844）：点击主流程、检查 console pageerror/4xx/5xx、无横向溢出，截图存 `/tmp` 验收。
4. 版本号同步：`server/internal/version/version.go`、`web/package.json`、`web/package-lock.json`、`docs/openapi.json`（重新生成）、`README.md`、`docs/CHANGELOG.zh-CN.md`、本文件勾选。
5. 提交并三端推送 `origin`(GitHub)/`gitee`/`gitcode` main。
6. 部署：`rm -f /tmp/bs2ssh.sock && DEPLOY_HOST=root@115.159.196.200 DEPLOY_DIR=/opt/badseed-v2 bash deploy/deploy.sh`（注意 `astra-trial-sh` 无写权限，必须 root + 清理 ControlMaster）。
7. 线上回读：`bs.badhope.top` 与 `dev.badhope.top` `/api/health` 版本一致、入口 JS/CSS 哈希与本地 `web/dist` 一致、线上真实截图验收；更新 `memory-hub/projects/badseed.md`。

## 6. 当前进度

- 已完成：v1.42.0 一次性收口剩余全部 ZC 项（详见第 0 节）；v1.29.0 ZCode Neutral 全站主题（含登录/首页/后台/清理旧素材）；v1.30.0 运行中排队 + 工作区执行模式/Goal；v1.31.0 设置独立 URL 子页面 + 本计划书；v1.32.0 全局项目/工作区侧栏（ZC-01）；v1.33.0 设置中心左侧目录布局与设置搜索（ZC-02b）；v1.34.0 Chat 内嵌工作区任务面板核心版（ZC-03）；v1.35.0 Chat `@`/`$` 提及 + 选区引用/命令搜索历史/快捷键帮助（ZC-04、ZC-05）；v1.36.0 移动端长按钮裁切修复与首页卡片密度优化（ZC-06）；v1.37.0 WorkPanel 产物/终端/浏览器截图 Tab（ZC-03b）；v1.38.0 Agent 浏览器侧栏、Playwright 截图画廊与站点白名单后端拦截（ZC-07）；v1.39.0 重做整条应用壳层：project-sidebar 结构、48px 顶栏、ZCode 时间问候水印空态（ZC-24）；v1.39.1 访客登录 CTA 下移修复；v1.40.0 移动端按 ZCode Remote 重做全屏任务首页/44px 聊天顶栏/返回条（ZC-25）；v1.41.0 工作区 Agent 移动端改动：44px 顶栏、右侧工具抽屉、干净 composer（ZC-26）。
- v1.42.0（2026-12-31）一次性收口：ZC-08/09/10/11/12/15/17/18/19/20 + P2 ZC-14/16/21/22/23 全部落地（见第 0 节一次性收口计划与第 3 节各项验收记录），计划书复选框清零。
- v1.47.0：完成移动远控配对 SQLite 持久化、VSCode 扩展真实宿主验收与 VSIX、教学场景工作流模板、部署脚本与离线文档站；历史边界更正见第 9 节。
- 下一步：无未勾选计划项；后续按维护/缺陷修复处理，继续遵守「只比 ZCode 多、不比 ZCode 少」与每轮真实截图验收。

## 7. v1.42.0 一次性收口发布实收（2026-12-31）

- 代码提交：`435f160`（main，功能与文档一体提交；三端 main 同步）。
- 计划与范围：按用户要求将剩余全部 ZC 项（ZC-08/09/10/11/12/15/17/18/19/20 + P2 ZC-14/16/21/22/23）合并为一轮收口，第 0 节批次 A–E 与第 3 节全部勾选，计划书无未勾选项。
- 测试与契约：`cd server && go test ./...` 退出码 0；`go run ./cmd/openapi` 重新生成（425 条路由，`docs/openapi.json` 1.42.0）且 `go run ./cmd/openapi -check` 通过；`cd web && npm run typecheck && npm run lint && npm run build` 全部通过（lint 0 error 0 warning）。
- 前端构建入口：`assets/index-fuTg7ETi.js`、`assets/index-CC4oAhf7.css`。
- 发布：`DEPLOY_HOST=root@115.159.196.200 DEPLOY_DIR=/opt/badseed-v2 DEPLOY_PROXY_JUMP=hk2 bash deploy/deploy.sh` 成功；release 目录 `/opt/badseed-v2/releases/20261231-012128`（仅保留 1 个 release，`latest` 指向该目录），发布包 sha256 `80b479799548920d51409b249d52b097cd88831fbd250a7c1267734d9a1dce6c`，systemd `badseed-v2` active。
- 线上回读：`https://bs.badhope.top/api/health` 与 `https://dev.badhope.top/api/health` 均返回 `version=1.42.0, ok=true`；两端首页入口均为 `index-fuTg7ETi.js` + `index-CC4oAhf7.css`，线上与本地 sha256 一致（JS `f1646b4ff96a534f…`，CSS `ffc81f41dcf7ef10…`）。
- 真实截图验收：本地 Playwright 桌面 1440×900 / 移动 390×844 覆盖设置密度与减少动效、五平台 PWA 指引、外部 Agent 粘贴导入（成功提示）、工作区文件树与内容搜索、会话批量管理、Git 提交图与工作树、子智能体详情、浏览器点击流回放与下载管理、远程工作区二维码与健康卡片、移动远控三步流程、资料库图片标注编辑器；线上真实截图 `/tmp/bs-v142/online-home.png`、`online-mobile.png`、`online-settings.png` 无 pageerror、无横向溢出。全部截图在 `/tmp/bs-v142/`。
- 未上架/边界：VSCode 扩展壳 `extensions/vscode/` 仅通过 `node --check` 与结构核对，未上架市场、未在 VSCode 内实机跑；移动远控配对为内存态 10 分钟 TTL（重启失效）；浏览器 `isolate_tabs` 目前是策略开关+审计+按工作区隔离截图/下载目录，不是独立浏览器上下文沙箱；资料库已接图片标注编辑器，Chat 附件入口暂未接入。

## 8. v1.43.0 维护审计收口与发布实收（2026-12-31）

- 计划状态：全部复选框保持已勾选，无新增 ZC 需求项；本轮是 v1.42.0 收口后的维护审计，完整问题清单/处理/边界见 `docs/MAINTENANCE-AUDIT.zh-CN.md`。
- 真实缺陷：外部 Agent 导入追加 AGENTS.md 误把行号当偏移导致截断/丢内容，改为完整读取 + 4MB 上限 + 输入/技能名清洗校验并补测试；移动远控配对补生命周期与跨账号隔离测试。
- 清理与模块化：删除 `SeedLine.tsx` 改为中性 `ContextBar.tsx`；Agent 拆出 `views/agent/*`；VSCode 扩展拆出 `client.js` 并加假服务端协议测试；Chat 待发送图片接入标注；快捷键扩为 6 个动作；后台/公开页/Windows 连接页/终端统一中性色；删除过时文档与旧截图，重写设计/路线图/PRD/README/RUNBOOK。
- 验证：`go test ./...`、`go vet ./...`、桌面单测与 Windows 交叉编译、OpenAPI `-check`（1.43.0 / 425 条路由）、前端 typecheck/lint 0 警告/build、VSCode `npm test` 全过；真实线上登录会话 Playwright 桌面/移动验收无 pageerror、无横向溢出。
- 提交与发布：功能提交 `1e930ed` 三端 main 同步；release `/opt/badseed-v2/releases/20261231-092455`，包 sha256 `b078f43b6cd32816f184fd161d4530e265584b4b4ad15231d02c08761f2e2f2c`；主备 `/api/health` 均 `1.43.0` 且 `ok=true`；入口 `index-iuVMNBVK.js` / `index-B5blNzmj.css` 与本地 sha256 一致；
文档与线上真实截图在后续 docs 提交（`docs: v1.43.0 线上截图与发布实收`）。


## 9. v1.47.0 对历史边界的收口与更正

- **VSCode 扩展**：v1.42.0 记录「仅 `node --check`、未在 VSCode 内实机跑」已过时——v1.43.0 拆出 `client.js` 并补假 app-server 协议测试；v1.47.0 新增真实 VSCode 1.151.1（Linux x64、Xvfb）扩展宿主测试 `extensions/vscode/test/host-suite.js` / `run-host-test.sh`，在宿主内激活扩展并走通连接、会话列表、新建任务、通知审批、`task.approve` 与断开；打包 v0.2.0 VSIX 并验证 `code --install-extension` 安装成功。Marketplace 发布仍需外部发布者账号，未上架。
- **移动远控配对持久化**：v1.42.0 的「内存态 10 分钟 TTL（重启失效）」已在 v1.47.0 改为 SQLite `remote_pairings` 表（`store/remote_pairing.go` + `api/remote_pairing.go`），重启后保留待批准/已批准配对，过期自动清理，断开连接删除；新增 `remote_pairing_persist_test.go`，保留无 store 单测的内存回退。
- **浏览器 `isolate_tabs`**：仍为策略开关 + 审计（`.badseed/browser-audit.jsonl`）+ 按工作区隔离截图/下载目录，不是独立浏览器上下文沙箱；本项维持明确边界，不伪装成浏览器多上下文隔离。
- **Chat 附件标注**：v1.42.0 的「Chat 附件入口暂未接入」已在 v1.43.0 修复（`ImageAnnotator` 抽为可复用标注器，Chat 待发送图片新增「标注」并回填待发送 Blob，不写资料库、不覆盖原图）；本处更正旧记录。
- **真实 SSH 长任务与移动审批 E2E**：新增 `web/e2e/remote_task_e2e.py`，使用真实 SSH/SFTP 测试服务器与 390×844 移动端浏览器走通两次「允许执行」审批，核验远程文件内容；同时修复 `write/edit/apply_patch/remote write` 内容被 `TrimSpace` 裁剪的缺陷（`argRawStr`）。
