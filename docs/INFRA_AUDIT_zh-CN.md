# Badseed 基础设施审核报告（v1.1.2）

更新时间：2026-12-24（北京时间）  
对照对象：`openai/codex`（`/home/user/refs/codex`，本地浅克隆）、`zai-org/ZCode`（`/home/user/refs/ZCode`，本地浅克隆）  
审核范围：智能体执行内核、工作区与命令沙箱、工具与权限、文件与附件、公开站点、模型通道与计费、任务可靠性、扩展（MCP / LSP / 插件 / 钩子 / Skills）、存储与恢复、客户端与 SDK、部署运维。

> **v1.2.0 追加（2026-12-24）**：Go 模块路径由 `badseed.local/v2` 统一为 `badseed.local`，`/api/health` 服务名改为 `badseed`，界面与构建产物不再出现品牌名带 `v2`；同时完成移动端侧栏单滚动、横滑条触控、安全区、动态视口与抽屉手势修复。

> **v1.1.2 追加（2026-12-24）**：智能体工具调用与 OCR 接入 `baseURLCandidates` 地址候选补全，修复自有模型地址漏写 `/v1` 或带 `/chat/completions` 时只有对话可用、工具调用 404/502/503 的问题，并补回归测试。

> **v1.1.1 追加（2026-12-24）**：主站 CSP 收紧为 `script-src 'self'` 且入口内联脚本全部外置，管理/刷新/打印/分享页各自显式 CSP；工作区 HTML 预览迁移到短期沙箱令牌地址（独立 CSP + 不透明源）。带 Cookie 的写请求新增同源 Origin 校验，`/api/*` 统一 `no-store`。PWA 增加安装事件捕获、快捷方式与 `focus-existing`。上传/导出/打印/语音/预览读取统一走 `api()/apiBlob()` 错误分类。已知单机边界（脚本正文静态分析、非 OpenAI tokenizer 近似、单进程事件总线、真实设备推送/外部 SMTP 收件）仍按原记录保留。

> **v1.1.0 追加（2026-12-24）**：补齐工作区任务/工作流完成通知与 Web Push 投递目标；订阅密钥格式校验与 400/404/410 失效清理；VAPID 联系地址配置（`BS_VAPID_SUBJECT`/`BS_PUBLIC_URL`）与管理后台密钥轮换；验证码随机失败关闭；未注册 API 统一 JSON 404；旧专项地址改为明确迁移页；新增真实 SMTP 协议级测试。单实例内存限流/事件总线与离线附件仍为当前单机部署的主动边界。

> **v1.0.0 追加（2026-12-24）**：版本改为严格语义化版本 `MAJOR.MINOR.PATCH`（当前 `1.0.0`，前后端同步校验）；删除旧 Cookie / `X-API-Key` / 同步提取接口 / 死路由；限流改用 `x/time/rate`、glob 改用 `doublestar/v4`、ICS 改用 `golang-ical`、前端 IndexedDB 改用 `idb`；新增标准 VAPID Web Push 后台通知链路（`webpush-go` + Push API + Service Worker），并沿用 SSRF 防护客户端。历史条目中的 `0.0.x` 版本号仅代表当时记录。

## 一、体量与结构对比

> 体量为源码行数统计口径（Go 非测试源码不含 `_test.go`；Codex / ZCode 含部分测试与生成文件，只用于量级参考，不是逐行等价比较）。

| 项目 | 内核与主要模块 | 体量量级 | 结构 |
|---|---|---|---|
| Codex | `core`、`tui`、`app-server`、`exec-server`、`rmcp-client`、`apply-patch`、`sandbox`/`exec`、`thread-store`、`skills`、`model-provider`、`config`、`protocol` | 115+ crates，核心 crate 单个体量数十万行 | 入口（cli/tui/exec/app-server）→ core 编排 → 工具/协议/状态/审批/沙箱 → provider / 存储 / 观测 |
| ZCode | `apps/zcode-cli/packages/core/src`（agent、compact、context、hooks、mcp、memory、permission、plugin、runtime、skills、subagent、tool、workflow）、`packages/services`、`desktop`、`server` | 单仓库核心数万行到十万行量级 | 桌面/CLI/Web 多端外壳 + 运行内核 + 会话/扩展服务 + RPC |
| Badseed | `server/internal/api`（编排、工具、改卷专项）、`workspace`、`store`、`lsp`、`router`、`search`、`mcpclient`、`config`、`safehttp`、`sdk/badseed`、`cmd/badseed-cli` | Go 非测试源码约 3.8 万行（api ~2.5 万、store ~6 千、workspace ~3.2 千），前端 `web/src` ~1.7 万行 | Go 单服务（REST + SSE）→ 任务状态机 → 工具循环 → 工作区/存储/模型通道；另有 SDK、CLI 与 React 前端 |

**结论**：Badseed 的「任务编排 + 工具循环 + 工作区 + 存储 + 前端」是完整自有实现，不是空壳；但 Codex/ZCode 把事件协议、审批策略、摘要压缩、Provider 能力等拆成了独立模块并做了更细的工程化，Badseed 在这些横切能力上有明确差距。本轮先把会造成安全与正确性问题的缺口修掉，并把剩余差距显式记录。

## 二、逐模块对照

| 模块 | Codex | ZCode | Badseed 现状 | 判定与处理 |
|---|---|---|---|---|
| 智能体主循环 | `core` 中 turn loop、tool router、预算与取消，事件流驱动 | `core/agent` + `runtime`，多轮工具与子代理 | `agent.go`：OpenAI 兼容原生工具循环，轮数/时间预算、取消、SSE 事件落库、失败计费 | **已具备**；本轮修 panic 恢复、统一计费、maxRounds 文案 |
| 工具系统 | 工具注册、JSON schema、apply_patch、shell 等独立 crate | `core/tool` 统一注册与参数校验 | 工具定义集中在 `agent.go`，含读写/编辑/补丁/搜索/bash/终端/git/web/诊断/LSP/MCP | **已具备**；`task` 子代理写模式审批漏洞已修 |
| 工作区文件边界 | 沙箱内 cwd 约束、补丁只作用工作区 | 工作区路径与权限上下文 | `internal/workspace`：`Resolve` 逐段校验；本轮补符号链接与 `.badseed` 保留目录防护 | **本轮补齐**：越界/悬空/内部 symlink 全部校验，Tree/Glob/Grep 跳过 symlink，中文截断按 rune |
| 命令沙箱 | macOS Seatbelt / Linux Landlock+seccomp，系统级强制 | 权限确认 + 受控执行 | 依赖 `bubblewrap`：只读系统目录、可写工作区与 `/tmp`、清空环境、可断网；v0.0.198 生产开启 `BS_SANDBOX_STRICT=1`，bwrap 不可用时 `SandboxedCommand` 返回固定报错退出 126 且不执行用户命令，健康接口暴露 `sandbox` 与 `sandbox_strict`，部署健康检查要求 `sandbox=bwrap*` | **v0.0.198 补齐严格阻断**；有 bwrap 时系统级隔离，无 bwrap 时不静默降级；本地开发仍可显式关闭严格模式 |
| 权限与审批 | 命令级 allow/deny/ask 策略、只读命令判定、审批记忆 | `core/permission` 权限模式与会话级授权 | 三种模式 + `internal/execpolicy`：内置 deny/ask/allow，支持 `.badseed/policy.json` 与 `/api/policy`；bash/terminal 接入，deny 阻断、ask 在自动模式也确认、allow 在确认模式免确认；记住 ask 只记精确命令；v0.0.198 改用 `mvdan.cc/sh/v3/syntax` 完整 bash AST，解析所有 `CallExpr`、重定向、子 shell、命令替换、控制结构与语法错误；动态命令名、`bash script.sh`/`sh -c`/`source`/`eval`/`alias` 默认 ask | **已具备完整语法级策略**；脚本文件内部命令不展开分析（默认要求确认，运行时由 bwrap 兜底） |
| 用户自带模型网络访问 | 可配置 provider + 网络代理/限制 | `model-provider` 适配层 | own 通道生产走 `safehttp`（连接与重定向逐次解析，封禁内网/保留地址），平台通道共享 `platHTTP`；工具 endpoint 同样标记 `Safe`；v0.0.199 新增 API 级测试：保存与测试连接双入口拒绝本机地址且零请求 | **SSRF 面与回归测试已补齐**；模型能力矩阵见 `internal/modelcaps` |
| 模型输出截断与上下文压缩 | 模型摘要压缩 + token 预算统计 | `core/compact` + `core/context` | 工具输出 UTF-8 安全截断并保留头尾；智能体上下文优先调用当前模型生成摘要，失败回退确定性摘要；`usage` 事件记录实际/估算 tokens、轮数、`token_source`；v0.0.199 新增 `internal/tokenizer` 内置 `cl100k_base`/`o200k_base` 纯 Go 词表，按模型族选择，聊天/智能体计费与估算接入，`usage` 增加 `est_tokenizer` | **已补齐词表级计数**；Qwen/DeepSeek 等非 OpenAI 模型使用 cl100k 近似（非厂商官方 tokenizer） |
| 事件协议与流式输出 | 独立协议 crate + app-server JSON-RPC 事件流 | RPC / session-control 事件推送 | v0.0.196 新增进程内 `agentEventBus`：存储层任务/事件写入与实时文本追加唤醒对应 SSE 连接，80ms 合并刷新、1 秒兜底、15 秒心跳；数据库仍是唯一事实来源 | **已从固定轮询升级为事件驱动**；跨进程/多实例推送仍需外部消息总线（当前单实例部署） |
| 任务可靠性与恢复 | 线程/会话持久化、恢复 | session 持久化与中断恢复 | 任务状态机 + 事件恢复；本轮 `RecoverInterruptedAgentTasks` 同时收尾 `waiting` 事件；`runAgentTask` 加 panic recover；失败/超时/取消统一计费一次 | **已补齐关键可靠性** |
| 计费 | token 用量统计 | 会话用量 | 平台模型按主回答 + 原生工具调用 usage 合并计费；主回答失败时工具用量仍记账；上游未回 usage 用估算；BYOK 不扣平台额度 | **本轮补齐漏洞** |
| 附件与下载 | 沙箱内文件访问 | 文件服务 | 上传名清洗（去路径/控制字符/限长）、`session_id` 归属校验；`inline=1` 仅图片与 PDF，其余强制下载 | **本轮补齐** |
| 公开静态站点 | 无同类功能 | 无同类功能 | `/sites/{slug}`：发布与每次访问都重新校验真实工作区内文件；响应加 CSP `sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads; frame-ancestors 'none'` 与 `ACAO:*` | **已补齐**：用户发布页面处于不透明源，不能读 Cookie、调用同源 `/api/*` 或被第三方页面嵌入，也不能借 symlink 读取工作区外文件 |
| 扩展：MCP / LSP / 插件 / 钩子 / Skills | MCP client、skills、插件 | `core/mcp`、`hooks`、`plugin-reference`、`skills` | 均已有自有实现：`.mcp.json`、`.badseed/lsp.json`、`.badseed/plugins/*.py`、`.badseed/hooks.json`、`.badseed/skills` | **已加固且有测试**：MCP Server、LSP、Python 插件全部走 `SandboxedCommand`，不继承服务端环境变量；插件 payload 用 base64 环境变量；v0.0.199 新增假 MCP Server 协议/工具/最小环境测试与符号链接配置忽略测试，沙箱环境剥离测试 |
| 前端工作区与专项 | TUI/桌面 | 桌面/CLI/Web | React 前端：对话、工作区、预览、改试卷助手（v0.0.194 完成精简） | **已具备**；本轮无前端改动 |
| 存储与备份 | thread-store、state | session/store | SQLite + store 层，带顺序迁移、备份任务、文件存储；v0.0.196 补齐高频索引；v0.0.197 备份自动解压校验 `integrity_check` 与核心表行数并新增管理员校验接口；v0.0.198 校验增加 `quick_check`、外键检查、核心表主键抽样与 exam/memories 行数，新增 `badseed-ops backup-drill` 与 `db-audit`，单测覆盖 7 条热查询执行计划 | **备份可恢复校验 + 真实恢复演练 + 查询计划审计均已补齐**；线上实测 quick_check/外键全部通过、7 条热查询全部走索引 |
| 部署与运维 | 发布工程 | 桌面打包/CLI 分发 | `deploy.sh` 远端构建、替换、重启、健康检查与回滚；健康接口返回版本、严格沙箱状态；v0.0.200 版本号统一到 `internal/version`，CLI/CLI-ops/MCP/部署脚本共用；请求指标记录请求总数、状态码分布与平均耗时并进入管理员 overview；SQLite 退出时优雅关闭 | **发布工程与可观测性补齐**；`http.Server` 已设置 `ReadHeaderTimeout=10s`、`IdleTimeout=120s`、`MaxHeaderBytes=1MB`，请求体按接口限制并统一 4MB JSON 上限 |
| SDK / CLI | app-server 协议、CLI | zcode-cli | `sdk/badseed` 与 `cmd/badseed-cli` 自有实现 | 基础具备，未在本轮扩展 |

## 三、本轮修复清单（代码级）

1. **工作区边界**（`server/internal/workspace/workspace.go`）
   - `Resolve` 逐段 `Lstat`：符号链接必须 `EvalSymlinks` 且仍在工作区真实根内；悬空、越界、指向 `.badseed` 均拒绝；返回真实路径 + 规范相对路径。
   - 新增 `ResolveInternal` / `WriteInternal` 仅供服务端写 `.badseed` 内部配置（LSP/插件/钩子），同样校验工作区内的符号链接；`hooks.go`、`agent_lsp.go`、`agent_plugins.go` 已切换。
   - `Tree` / `Glob` / `Grep` 跳过符号链接；`Glob` 只拒绝 `..` 路径段；`Grep` 行截断按 rune，不再切坏中文。
   - 新增 `internal/workspace/symlink_test.go` 覆盖越界/悬空/内外 symlink、`.badseed` 直访与经 symlink、Tree/Grep/Glob 不泄漏、内部 symlink 允许、中文截断。
2. **UTF-8 安全截断**（`workspace.go`）
   - 新增 `ClipUTF8`、`ClipHeadTailUTF8`；`limitedBuffer` 同时保留头尾并记录省略字节；`ExecEnv` 超 16KB 保留头尾并标注省略；read 工具改 30000 rune 截断。
3. **公开站点隔离**（`server/internal/api/workspace_sites.go`）
   - 发布与访问时用 `workspace.Resolve` 校验目标在真实工作区内；每次请求重解析、阻止发布后替换为 symlink；只允许常规文件；加 CSP 沙箱与跨域头；移除无效 `siteRootDir`。
4. **附件安全**（`server/internal/api/files.go`）
   - `cleanUploadName` 清洗上传名；`session_id` 不属于当前用户时清空；`inline=1` 只对 image / pdf 生效。
5. **模型 SSRF 与 HTTP 客户端**（`api.go`、`chat.go`、`tools.go`、`agent.go`、`ocr.go`、`usermodels.go`、`memory.go`）
   - `API` 新增 `ownHTTP`（`safehttp.NewClient(0)`）与 `platHTTP`（带 `ResponseHeaderTimeout` / `TLSHandshakeTimeout`）。
   - 用户自带模型在流式、非流式、OCR、模型发现/测试、记忆抽取及原生工具端点统一走安全客户端；平台通道走共享 `platHTTP`。
6. **计费与可靠性**（`agent.go`、`tools.go`、`chat.go`、`internal/store/agent.go`）
   - `runAgentTask` 统一 `defer billUsage()`：成功/失败/超时/最大轮次/取消只在平台模型且模型有响应/用量时结算一次，上游未回 usage 用估算。
   - 加 `defer recover()`：panic 写日志与堆栈、任务标为 error、保留可回滚改动；最大轮次文案用实际 `maxRounds`。
   - `runAssistantTools` 修复纯 BYOK 时 `cfg.Models[0]` 可能 panic；原生与回退工具调用 usage 合并进主回答计费；主回答失败时工具用量单独记账（route `chat_tool`）。
   - `RecoverInterruptedAgentTasks` 收尾 `running` 与 `waiting` 两类事件。
7. **子进程隔离**（`workspace/sandbox.go`、`agent_plugins.go`、`lsp/client.go`、`mcpclient/mcpclient.go`）
   - 新增 `SandboxedCommand` 统一构造 bwrap 命令或最小环境直连；`SandboxMode()` 供健康检查。
   - Python 插件不再 `os.Environ()`，走 bwrap/最小环境，payload 用 base64 环境变量传入并限制嵌套体积；stdout/stderr 合并解析最后一行 JSON。
   - LSP 语言服务器改走 `SandboxedCommand`，不再继承服务端密钥。
   - MCP Server 改走 `SandboxedCommand`，只传最小环境 + 配置中的 env；配置读取拒绝符号链接；保留 `Setpgid` 便于整组回收。
   - 沙箱系统只读绑定补 `/etc/alternatives`、`/etc/ld.so.cache`、`/etc/ld.so.conf`、`/etc/ld.so.conf.d`。
8. **审批绕过**（`agent.go`）
   - 新增 `toolNeedsApprovalForArgs`：确认模式下 `task` 且 `mode=write` 必须审批；只读 `task` 不审批；`runAgentTask` 改用该函数。
9. **部署与诊断**（`deploy/deploy.sh`、`deploy/Dockerfile.server`、`api.go`）
   - 部署前检测并尝试安装 `bubblewrap`；Docker 镜像安装 bubblewrap；启动日志与 `/api/health` 返回沙箱模式（`bwrap-net-isolated` / `bwrap` / `degraded-no-bwrap` / `disabled-by-env`）。
10. **回归测试**
    - `internal/api/infra_security_test.go`：确认模式 `task(mode=write)` 审批、只读 task 豁免；Python 插件在最小环境下运行且拿不到服务端环境变量，只拿到 base64 载荷与工作区路径。
    - 原有全部后端测试通过。

## 四、验证记录

- `cd server && gofmt -l ./internal ./cmd ./sdk`：无输出。
- `go vet ./...`：通过。
- `go test ./... -count=1`：api / config / lsp / router / safehttp / search / store / workspace / sdk 全部 ok。
- 前端本轮未改动，沿用 v0.0.194 通过状态（`npx tsc --noEmit`、`npm run build`）。
- 部署后需核对线上 `/api/health` 返回 `version=0.0.195` 与 `sandbox` 字段，并确认线上 `/api/health` 不再是 `degraded-no-bwrap`。

## 五、v0.0.196 追加修复

1. **命令执行策略引擎**（`server/internal/execpolicy/`、`server/internal/api/agent.go`、`agent_policy.go`、`api.go`）
   - 内置 deny：rm -rf 根/家目录、mkfs、关机重启、dd 写磁盘、fork 炸弹、chmod 000 /、写裸盘设备。
   - 内置 ask：sudo、git push、git reset --hard、git clean -fd、npm/pnpm/yarn publish、cargo publish、twine upload、docker/podman push、gh release create、kubectl delete、terraform destroy、下载脚本管道执行、rm -rf、shred、base64|sh、eval 中 rm/curl/wget。
   - 内置 allow：单条只读命令（pwd/ls/cat/head/tail/wc/grep/rg/echo/printf/which/whoami/uname/date/env/id/type、git status/diff/log/show/blame/rev-parse/ls-files/describe、git remote -v、git branch 列表、go version/env/list 等）；内置白名单命中但含控制符 `;&|$<>()\n\r`、重定向或 `--output/-o` 时不自动放行。
   - 工作区 `.badseed/policy.json` 追加正则规则；拒绝符号链接、过大文件、非法正则；优先级 deny > ask > allow > 默认权限模式。
   - 智能体 bash / terminal(start) 接入：deny 直接记 error 事件并阻止；ask 在 auto 模式也进入等待确认，选择记住时只记住当前精确命令；allow 在 confirm 模式免审批。
   - 新增 `GET /api/policy`（返回用户规则与内置规则说明）和 `PUT /api/policy`（校验并保存）。
2. **智能体模型摘要压缩与 Token 统计**（`server/internal/api/agent_compact.go`、`agent.go`）
   - 上下文超过窗口 60% 时先把较早记录整理为转录文本交给当前模型生成摘要（最多约 14000 字符输入、600–3000 字符摘要），保留第一条用户目标与最近消息；模型失败或为空回退原确定性摘要。
   - 摘要调用 Token 累加进任务总用量参与计费；任务结束写 `usage` 事件（model、own、实际/估算 prompt/completion tokens、rounds）。
   - 新增 `agent_compact_test.go` 覆盖转录保留工具调用、摘要消息结构、无模型回退。
3. **SSE 事件总线**（`server/internal/store/agent_hooks.go`、`server/internal/api/agent_bus.go`、`agent_stream.go`、`agent.go`）
   - 存储层任务状态/事件新增/完成/摘要更新/等待审批/审批结果/取消/回滚后调用进程内钩子；实时文本 append 也唤醒订阅者。
   - SSE 订阅对应任务的总线通道，80ms 合并刷新，1 秒兜底检查未走钩子的文件系统变化，15 秒心跳。
4. **模型能力矩阵**（`server/internal/modelcaps/caps.go`、`server/internal/api/api.go`、`agent.go`）
   - 识别 chat / embedding / image / audio；输出 tools、vision、streaming、reasoning、max_context；`/api/models` 每项带 `capabilities`。
   - 智能体自动选模优先健康、非视觉、支持工具调用的聊天模型；纯 BYOK 回落也会跳过嵌入/生图/音频模型。
   - 新增 `caps_test.go`。
5. **存储索引**（`server/internal/store/indexes.go`、`store.go`）
   - 启动迁移补齐 memories(user_id, created_at)、pending_tool_actions(user_id, status, id)、feedback(status, created_at)、sessions(user_id, project_id, updated_at)、exam_reminders(user_id, batch_id) 索引；`go test ./internal/store` 通过。

## 五之二、v0.0.197 追加修复

1. **策略 shell 分段分析**（`server/internal/execpolicy/shell.go`、`policy.go`）：引号感知拆分 `; && || | &` 与换行，标记重定向、子 shell，递归提取 `$(...)` 与反引号替换；复合命令逐段判定，allow 需每段均允许且无重定向/子 shell；新增 `TestCompoundAndNestedCommands`。
2. **前端策略编辑**（`web/src/views/Assistants.tsx`）：助手页新增「命令执行策略」区块，三类规则每行一条正则，保存调用 `PUT /api/policy` 并回填规范化结果，可展开查看内置规则；响应式三列适配移动端。
3. **备份可恢复校验**（`server/internal/store/backup_verify.go`、`server/internal/api/backup.go`）：自动与手动备份后校验 `PRAGMA integrity_check`、核心表与行数；新增 `POST /api/admin/backups/{name}/verify`；损坏备份返回失败；新增备份/损坏备份单测。
4. **Token 来源标注**（`server/internal/api/agent.go`）：`usage` 事件增加 `token_source`。
5. **测试补充**（`server/internal/api/infra_policy_api_test.go`）：策略接口往返与非法正则 400、事件总线合并退订、存储写入唤醒订阅者。

## 五之三、v0.0.198 追加修复

1. **完整 bash AST 策略解析**（`server/internal/execpolicy/shell.go`、`policy.go`、`policy_test.go`）
   - 引入 `mvdan.cc/sh/v3/syntax`，解析 bash 语法树并遍历所有 `CallExpr`，把简单命令还原为去引号文本供内置/自定义正则匹配；引号内高危字样仍保守拦截。
   - 精确识别重定向、子 shell、`$()` / 反引号 / 进程替换、控制结构（if/for/while/case/块/函数/算术/测试/声明/let/time/coproc/try/repeat）、后台执行与语法解析失败；任一存在即禁止 `allow` 自动放行。
   - 命令名含变量展开/命令替换/算术展开时返回 `ask`（规则 `shell-dynamic-command`），防止 `FOO=rm; $FOO -rf /` 之类绕过。
   - 内置 ask 增加：`bash script.sh` / `sh -c` 等带参数 shell（保留 `--version`、`-n` 不询问）、裸 shell、`source`/`.`、`eval`、`alias`。
   - 内置规则编译失败改为 panic，避免此前非法正则在 `Default()` 中被静默丢弃。
   - 新增 `TestShellASTAnalysis` 覆盖管道、子 shell、后台、控制结构、脚本执行、动态命令名、引号去引号拦截、语法错误与赋值前缀。
2. **生产严格沙箱**（`server/internal/workspace/sandbox.go`、`sandbox_test.go`、`api/api.go`、`deploy/deploy.sh`）
   - 新增 `BS_SANDBOX_STRICT=1`：bwrap 不可用（或 `BS_SANDBOX=off`）时 `SandboxedCommand` 返回只输出固定错误并以 126 退出的命令，不执行用户命令；bash/终端/插件/LSP/MCP 全部统一阻断。
   - `SandboxMode()` 在严格模式且无 bwrap 时返回 `blocked-no-bwrap`；`/api/health` 增加 `sandbox_strict`；启动日志明确提示阻断状态。
   - 部署脚本写入 `/etc/systemd/system/badseed-v2.service.d/sandbox-strict.conf` 开启严格模式；健康检查同时要求版本匹配且 `sandbox` 为 `bwrap*`，否则视为发布失败并回滚。
   - 新增 `TestStrictSandboxBlocksWithoutBubblewrap`。
3. **备份恢复演练与校验增强**（`server/internal/store/backup_verify.go`、`backup_verify_test.go`）
   - `BackupVerifyFile` 增加 `PRAGMA quick_check`、`PRAGMA foreign_key_check`、`exam_batches` 核心表校验、`exam_batches`/`memories` 行数，以及 users/sessions/messages/agent_tasks/exam_batches 主键抽样读取。
4. **运维 CLI**（`server/cmd/badseed-ops/main.go`，随部署安装为 `/usr/local/bin/badseed-ops`）
   - `badseed-ops backup-drill [-dir|--file]`：调用 `VerifyBackupFile` 对最新/指定备份做完整恢复演练，输出 JSON，失败退出 1。
   - `badseed-ops db-audit [-db]`：只读打开 SQLite，执行 `quick_check`、外键检查、7 个高频索引存在性核对，以及 7 条热查询 `EXPLAIN QUERY PLAN`（要求出现 `USING INDEX` / `USING COVERING INDEX`）。
   - 新增 `internal/store/query_plan_test.go` 的 `TestHotQueriesUseIndexes` 作为回归测试。
5. **站点 CSP 与界面文案**
   - 公开站点 CSP 追加 `frame-ancestors 'none'`。
   - 助手页策略说明更新为 bash 语法树与默认确认场景。

### v0.0.198 线上验证记录

- 部署：v0.0.198，release `/opt/badseed-v2/releases/20261221-103313`；`BS_SANDBOX_STRICT=1` 已写入 systemd drop-in 且进程环境生效。
- 两个入口 `/api/health` 均返回 `version=0.0.198, sandbox=bwrap, sandbox_strict=true`；首页资源哈希均为 `assets/index-BdvrWToJ.js`（与本地构建一致）。
- `badseed-ops backup-drill` 演练最新备份 `badseed-20261221-001725.db.gz`：`ok=true`、`integrity=ok`、`quick_check=ok`、`foreign_key_violations=0`、49 张表、10 用户、26 会话、241 消息、6 任务、2 考试批次、9 条记忆。
- `badseed-ops db-audit`：`ok=true`，7 个高频索引全部存在，7 条热查询全部命中索引（memories/pending_tool_actions/feedback/messages/exam_reminders 为覆盖索引，sessions 两条为 `idx_sessions_project` / `idx_sessions_user`）。
- v0.0.197 策略编辑界面已在桌面 1440×1000 与移动 390×844 用 Playwright 实测通过 9 项：出现编辑区、内置规则可展开且含 mkfs、非法正则显示校验错误、保存提示、刷新后规则保留、移动端三文本域均在屏宽内且可用不重叠；测试后自定义策略已恢复为空。
- 后端：`gofmt -l ./internal ./cmd ./sdk` 无输出、`go vet ./...` 通过、`go test ./... -count=1` 全部通过；前端 `npx tsc --noEmit` 与 `npm run build` 通过。

## 五之四、v0.0.199 追加修复

1. **内置词表 Token 计数**（`server/internal/tokenizer/tokenizer.go`、`tokenizer_test.go`、`internal/api/chat.go`、`agent.go`、`context_test.go`）
   - 引入 `github.com/tiktoken-go/tokenizer` 的纯 Go 内置词表（不联网下载），直接使用 `cl100k_base` 与 `o200k_base` codec（避免链接其它词表）。
   - `EncodingForModel`：GPT-4o/chatgpt-4o/GPT-4.1/GPT-4.5/GPT-5/gpt-oss/o1/o3/o4 选 `o200k_base`；其余模型回退 `cl100k_base` 近似。
   - `Count` / `Estimate` 对空串返回 0；非 UTF-8（如二进制切片）、编码器异常回退保守启发式；不会 panic。
   - `estTokens` 改为内置 cl100k 词表精确计数；`estTokensFor(model, s)` 按模型选择 o200k/cl100k。聊天计费估算与智能体 `estPrompt`/`estCompletion` 改为模型感知；`usage` 事件新增 `est_tokenizer`。
   - 更新 `TestEstTokensConservative` 为词表实际值（cl100k “你好世界” 5 tokens、400 个 `a` 50 tokens；o200k “你好世界” 2 tokens）；新增 tokenizer 单测覆盖模型选择、已知 token、无效 UTF-8 回退与长文本。
2. **API 级集成测试**（`server/internal/api/infra_runtime_test.go`）
   - `TestOwnModelPrivateAddressRejectedBeforeConnect`：关闭测试私网白名单并启用 `safehttp` 后，POST `/api/user-models` 保存本机地址返回 400；绕过入口直接落库后调用 `/api/user-models/{id}/test` 也返回 400，且本机 httptest 服务收到 0 次请求。
   - `TestAgentTaskSSEDeliveredByEventBus`：真实 `httptest` 服务 + Bearer 令牌读取 `/api/agent/tasks/{id}/events/stream`；收到初始快照后在存储层写任务事件，SSE 在 900ms 内收到含该事件的快照（实测约 0.1–0.2s），验证事件总线而非 1 秒兜底。
3. **沙箱与 MCP 测试**
   - `internal/workspace/sandbox_test.go` 新增 `TestSandboxedCommandStripsServerEnv`：服务端密钥不继承、配置 env 与 `BADSEED_WORKSPACE` 正常传入；有/无 bwrap 环境均成立。
   - 新增 `internal/mcpclient/mcpclient_test.go`：Python 假 MCP Server 验证 `initialize`、`tools/list`、`tools/call`、配置 env 生效、服务端密钥不泄漏、`HOME` 指向工作区；符号链接 `.mcp.json` 被忽略。

### v0.0.199 验证记录

- 后端：`gofmt -l ./internal ./cmd ./sdk` 无输出、`go vet ./...` 通过、`go test ./... -count=1` 全部通过（含新增 tokenizer、MCP、SSE、SSRF、沙箱环境测试）；本地 Linux 静态二进制约 25MB。
- 前端本轮无改动，沿用 v0.0.198 通过状态（`tsc` / `npm run build` 通过，构建哈希 `assets/index-BdvrWToJ.js`）。
- 线上部署：release `/opt/badseed-v2/releases/20261221-135716`；两个入口 `/api/health` 均返回 `version=0.0.199, sandbox=bwrap, sandbox_strict=true`，首页资源哈希均为 `assets/index-BdvrWToJ.js`；线上 `/opt/badseed-v2/badseed` 25MB，`badseed-ops` 6.7MB，服务 active。

## 五之五、v0.0.200 追加修复

1. **版本号单一来源**（`server/internal/version/version.go`、`version_test.go`、`internal/api/metrics.go`、`cmd/badseed-cli/main.go`、`cmd/badseed-ops/main.go`、`internal/mcpclient/mcpclient.go`、`deploy/deploy.sh`）
   - 新增 `internal/version` 常量包并测试 `0.0.x` 格式；`api.Version` 保留为兼容别名。
   - `badseed-cli version` 从遗留 `0.0.98` 修正为共享版本；MCP `clientInfo.version` 同步为真实版本；`badseed-ops` 新增 `version` 子命令；部署脚本从新路径读取版本号。
2. **令牌接口请求体上限**（`internal/api/tokens.go`、`infra_runtime_test.go`）
   - `handleCreateToken` 改用 `readJSON`（内部 `io.LimitReader(r.Body, 4<<20)`），非法或超过 4MB 的请求返回 400；新增测试发送 5MB 填充 JSON，确认返回 400 且令牌数量不变。
3. **SQLite 优雅关闭**（`internal/store/store.go`、`cmd/badseed/main.go`）
   - `Store.Close()` 关闭连接；`main` 在打开后 `defer st.Close()`。
4. **请求指标**（`internal/api/api.go`、`metrics.go`、`infra_runtime_test.go`）
   - `statusWriter` 记录最终状态码；`Handler()` 对 `/api/*` 请求统计总数、2xx/3xx/4xx/5xx 与累计耗时，panic 被恢复为 500 后也会按 500 计入。
   - `Metrics.Snapshot()` 增加 `requests_total`、`requests_2xx`、`requests_3xx`、`requests_4xx`、`requests_5xx`、`request_avg_ms`；管理员 `/api/admin/overview` 的 `health` 直接可见；新增 `TestMetricsRecordAPIRequests`。
5. **测试补强**
   - `backup_verify_test.go` 断言 `quick_check=ok`、`foreign_key_violations=0` 与 exam/memories 字段。

### v0.0.200 验证记录

- 后端：`gofmt -l ./internal ./cmd ./sdk` 无输出、`go vet ./...` 通过、`go test ./... -count=1` 全部通过（含版本格式、令牌超限、请求指标、备份校验增强测试）；`badseed-cli version` / `badseed-ops version` 均输出 `0.0.200`。
- 前端本轮无改动，沿用 v0.0.198 通过状态（`tsc` / `npm run build` 通过，构建哈希 `assets/index-BdvrWToJ.js`）。

## 五之六、v0.0.201 问题反馈通道

1. **数据层**（`server/internal/store/site.go`、`admin.go`）
   - `feedback` 表扩展到分类、联系方式、来源页面、管理员回复、回复时间、更新时间；旧库启动时自动 `ALTER TABLE` 补列并建 `idx_feedback_user`。
   - 新增 `ListFeedbackByUser(userID, limit)` 返回含回复的反馈列表；新增 `ReplyFeedback(id, reply)` 写入回复并置为 `done`；`Stats()` 增加 `FeedbackOpen`。
2. **接口层**（`server/internal/api/site.go`、`api.go`、`admin.html`）
   - `POST /api/feedback`：分类白名单兜底为“其他”，内容 2–1000 字，联系方式最多 100 字、来源页面最多 200 字；按用户 5 次/小时与 IP 12 次/小时限流。
   - `GET /api/feedback/mine`：当前账号最近 20 条反馈与回复。
   - `POST /api/admin/feedback/{id}/reply`：管理员回复（1–1000 字）并标为已处理，记录审计；`done` 接口同样记录审计。
   - 管理后台概览显示“待处理反馈”，站点与反馈页新增类型、联系方式、来源页面和回复输入框。
3. **前端**（`web/src/components/FeedbackDialog.tsx`、`Icons.tsx`、`App.tsx`、`Settings.tsx`、`Help.tsx`、`styles.css`）
   - 新增全局问题反馈面板（桌面/移动端适配），侧栏底部与账号菜单常驻入口，设置和帮助页均有快捷入口。
   - 面板支持类型选择、字数统计、联系方式、页面路径附带、提交反馈和“我提交过的反馈”回复查看。
4. **验证**：`TestFeedbackChannelSubmitReplyAndMine` 通过；后端全量 `gofmt` / `go vet` / `go test ./...` 通过；前端 `tsc --noEmit` / `npm run build` 通过（构建哈希 `assets/index-CfA7R8Xv.js`）；线上桌面/移动端 Playwright 验证提交、后台回复、用户侧查看回复。

## 五之七、v0.0.202 使用体验巡检

- **巡检范围**：游客/登录态桌面 1440×1000 与移动端 390×844 共 25 个页面/状态截图，页面横向溢出 0、控制台错误 0；检查移动端可点击区域与小于 11px 文本。
- **修复项**：
  1. `FeedbackDialog.tsx` 增加草稿持久化（`bs_feedback_draft`），关闭/刷新可恢复，提交成功清除；首页来源显示“首页”；联系方式占位文案缩短适配窄屏。
  2. `Help.tsx` 目录新增“遇到问题”锚点。
  3. `styles.css`：移动端历史搜索按钮 34×34、卡片内协议链接最小高度 32px；`.exam-kicker` 11px。
- **验证**：`tsc`/构建通过（`assets/index-CEIIIhNJ.js`），线上 Playwright 复核草稿/锚点/触控尺寸通过。

## 五之八、v0.0.203 品牌焕新与首页细节

- **品牌单一来源**：新增 `web/src/components/Brand.tsx`（`BrandMark` 种子印记 + `BrandWord` 字标）；`web/public/icon.svg` 与 192/512/apple-touch PNG 重绘为同一枚标识；移除全部品牌入口对 `IconSpark` 的使用（`Icons.tsx` 保留导出未删，避免外部引用破裂），“对话”导航换用新 `IconChat`。
- **设计令牌**：`styles.css` 浅/深两套 `--bg/--panel/--rail/--ink/--sub/--line/--accent` 改为暖纸 + 陶土体系；删除旧 `.login-brand svg`、`.home-greet .spark`、`.msg-head .spark`、`.compare-empty .spark` 等星芒容器样式，新增 `.brand-word/.brand-dot/.brand-mark-sm/.home-mark/.compare-mark`；改试卷选中框与规则标签里的蓝色硬编码改用 accent 令牌。
- **首页细节**：`Chat.tsx` 示例问题改为 `SUGGESTION_SETS` 三组轮换，新增「换一批」按钮、桌面键盘提示与 Ctrl/⌘+Shift+O 新对话快捷键；`Login.tsx`、`index.html`、`manifest.webmanifest` 品牌/摘要/主题色同步。
- **验证**：`gofmt`/`go vet`/`go test ./...` 通过；前端 `tsc --noEmit`/`npm run build` 通过；部署后线上桌面 1440 与移动 390 检查新标识、色彩、文案、换一批、深色模式与无横向溢出。

## 五之九、v0.0.204 使用细节打磨（润色 / 导航 / 资料库）

- **润色接口**：`server/internal/api/polish.go` 注册 `POST /api/polish`（`a.auth`）；`polishCandidates` 在自动模式下按用户自带模型顺序 + 平台 `fast` 候选排队，显式模型不做静默替换；`handlePolish` 总超时 50 秒，靠前候选 28 秒，失败自动换下一个候选并统一映射友好错误；平台候选使用 `reservePlatformQuota` 预占并在每次尝试后释放；`cleanPolished` 去除代码围栏与整段包裹引号，UTF-8 按字节长度切片。
- **推理模型首字看门狗**：`completeForUser` 给 `streamOrComplete` 传入非 nil 的 reasoning 回调（不收集内容），避免推理模型先输出思考内容时被误判成上游无响应。
- **前端润色**：`Chat.tsx` 增加 `polish` 菜单类型、五档模式、模型说明、进行中禁用、点击外部关闭、失败错误条、结果提示条与撤销；`send()`/`newChat()` 清空润色状态；`styles.css` 增加桌面/移动端菜单与提示条样式。
- **导航调整**：`Automation.tsx` 改为受控 `tab/onTab` 四分区，`App.tsx` 增加 `autoTab`、铃铛按未读落入通知/提醒；`Agent.tsx` 增加可选 `onBack` 并在顶栏渲染返回对话；`.auto-tabs` 窄屏全宽横向滚动，不撑破页面。
- **资料库与移动端**：`Files.tsx` 复用 `uploadList`、页面级拖拽事件与 `.files-drop` 蒙层、筛选清空按钮与 Esc；`Notes.tsx` 增加标题/正文搜索与无结果提示；移动端 `.msg-edit` 常显、触控区 32px，文件/笔记搜索框占满一行。
- **帮助与文档**：`Help.tsx` 补充润色五档/撤销、快捷键、工作区「← 对话」、自动化四分区与铃铛落点；`README.md`、`LIVE.zh-CN.md` 与本报告同步到 v0.0.204。
- **验证**：后端全量测试通过，新增 `TestPolishFallsBackToNextOwnModel` 等 4 项润色单测；线上 52 项桌面/移动 Playwright 全部 PASS、0 控制台错误。

## 六、仍存差距与后续优先级

| 优先级 | 差距 | 建议方案 |
|---|---|---|
| P0 | 生产 `sandbox`：v0.0.195 部署后 `/api/health` 已返回 `bwrap`，但需持续观察宿主内核/容器权限变更后是否仍可用 | 监控 `/api/health.sandbox` 与启动日志；降级为 `degraded-no-bwrap` 时告警并阻断或提示高风险操作 |
| P1 | 命令策略已用完整 bash AST，但 `bash script.sh` / `source script.sh` 的脚本正文仍不展开分析（已默认要求确认，bwrap 兜底） | 如需更强可对脚本文件做静态预检或直接拒绝未审核脚本；保持默认 ask |
| P2 | 非 OpenAI 模型（Qwen/DeepSeek/GLM 等）暂无厂商官方 tokenizer，当前用内置 cl100k 近似 | 如需计费绝对精确可接入各厂商 tokenizer 服务或在模型配置里允许指定编码；当前 `usage.est_tokenizer` 已明示所用词表 |
| P2 | 事件总线为单进程内存实现，多实例部署时 SSE 无法跨实例通知 | 若未来横向扩展，改用 Redis Pub/Sub 或 Postgres LISTEN/NOTIFY；单实例继续用当前实现并保留 1 秒兜底 |
| P2 | 公开站点与主站仍同域（已用 CSP `sandbox` 不透明源 + `frame-ancestors 'none'` 隔离） | 评估公开站点独立子域；本地预览继续隔离端口/路径 |
| P3 | 新安全/基础设施特性缺更多 API 级集成测试 | 已补 SSE 时延、own 模型私网拒绝、沙箱环境剥离、MCP 协议/环境测试；仍可补严格沙箱下真实 HTTP 工具链端到端阻断测试 |

## 五之十、v0.0.205 真实用户路径排障（额度误报 / 视觉超时 / 大图附件）

用普通注册账号走真实界面测试复杂文件时发现三处会影响真实用户的问题并修复：

1. **403 额度不足被误报「鉴权失败」**：`server/internal/api/byok.go` 中额度/限流关键词（`insufficient_quota`、`quota`、`额度`、`余额`、429/402）提前到 401/403 鉴权判定之前；`v133_byok_fallback_test.go` 增加 403+额度→额度不足、403+forbidden→鉴权失败两组断言。
2. **整卷试卷图片在慢视觉模型上 90 秒超时**：`chat.go` 自带模型首字看门狗 90s→180s，`completeOnceAt` 180s→240s，`completeForUser` 自带模型同步 180s；超时文案去掉“90 秒”，说明已改用非流式重试仍超时。
3. **自带模型客户端响应头超时写死 10 秒**：`safehttp.NewClient` 的 `ResponseHeaderTimeout` 固定 10s，视觉模型首字要 17-30 秒、在发响应头前就被应用自己取消（线上表现为 22 秒报「长时间没有返回内容」）。新增 `safehttp.NewModelClient` 响应头超时 180s，`API.ownHTTP` 改用它；`NewClient(timeout)` 的响应头超时改为跟随 timeout（≤0 兜底 10s），不再误伤 20-45 秒的 TTS/工具调用。
4. **大图原样 base64 上传**：`web/src/views/Chat.tsx` 新增 `fileToChatDataURL`，超过 300KB 的图片用 Canvas 压到长边 ≤1500px、≤230KB 的 JPEG（白底，质量 0.82 起逐级降到 0.52，必要时再缩尺寸），压缩后更大则保留原图；不改变小图与资料库上传。直连实测整卷试卷 345KB 时中转网关 31 秒后 503 断连，压到 146KB 后 17.5 秒首字、准确读出姓名/学号/第 3 题 7.6。

验证：`gofmt` 干净、`go vet ./...`、`go test ./...`（含新增断言）通过；`tsc --noEmit` 与 `npm run build` 通过；线上用普通用户账号复测复杂文件链路。

## 五之十一、v0.0.206 用户自带模型健康冷却

真实普通账号同时配置了额度耗尽的 gemini 与正常的 gpt 视觉模型时，对话「自动选择」和改试卷自动模式都反复挑到排在最前但已额度耗尽的 gemini，导致连续失败和提取题目失败。修复：

- `ownmodel_health.go`：`markOwnModelDown(id, err)` 只对额度耗尽/鉴权失败/模型不存在/限流等明确故障记 10 分钟冷却，`ownModelHealthy(id)` 到期自动恢复；网络超时不记。
- `completeForUser`、对话流式、`agentComplete`、`callOCRWithOwn` 在自带模型失败时调用记录；`pickAutoUserModel` / `preferredBackgroundModel` / `resolveExamModel` 自动选择时用 `pickHealthyUserModel` 跳过冷却模型。
- `resolveExamModel(auto)` 改为先选用户健康视觉模型，再选平台健康视觉模型，最后才退回通用文本模型。
- `examSimpleModelCall`（提取题目、意图识别）与 `examVisionSimpleCall`（视觉短任务）在首个自带模型明确故障后自动换下一个健康模型重试（最多 3 次）。
- 单测 `TestAutoSelectionSkipsUnhealthyUserModel` 覆盖跳过坏模型、显式超时不冷却，并断言 BYOK 自动、改试卷自动选择结果。

## 五之十二、v0.0.207 纯文本辅助任务绕开外部 30 秒网关超时

- 现象：普通账号先提取 DOCX 答案时，`extract-key` 约 27-30 秒才返回；超过 30 秒的请求会被最外层网关直接 503 断连（响应体是 envoy 的 `upstream connect error...`，不是应用 JSON，所以前端只显示「请求失败（HTTP 503）」）。
- 原因：`preferredBackgroundModel(u,"",false)` 按添加时间倒序取第一个健康自带模型，排在前面的 gpt 视觉模型虽然能看图但文本抽取也要 27 秒；真正的纯文本模型 DeepSeek 排第三没被选到。
- 修复：`needVision=false` 时先挑健康的非视觉自带模型，再回落视觉模型；`needVision=true`（OCR、图片/scanned PDF）保持原逻辑。

## 五之十三、v0.0.208 改试卷提取异步任务

`extract-key` 同步等待模型返回时，只要总耗时超过 30 秒就会被最外层 Envoy 网关断连（503 纯文本，不是应用错误），即便偏好纯文本模型也会在生成 8 题 JSON 时触及上限；图片 OCR 更慢。改为 `extract-key-jobs` 上传即返回 + 轮询，耗时不再受网关非流式超时影响，且任务不随页面断开取消。`buildExamExtractResult` 抽出供同步/异步共用，`exam_extract_jobs.go` 负责 30 分钟内存 TTL 的 job 状态；前端 `extractKey()` 轮询 1.5 秒、超时 5 分钟并显示后台真实错误。

## 五之十四、v0.0.209 批改任务自动切换健康模型

实测改试卷任务在服务重启后自动选中额度耗尽的 gemini 视觉模型导致失败。`gradeOneExamPaperWithRetry` 增加模型级重试：单份试卷失败为额度/鉴权/模型不存在且当前为自带模型时，用 `resolveExamModel(auto)` 取下一个健康视觉模型继续同一任务（最多 3 个），无需用户手动换模型重批。


## 七、v0.0.227 对照复核（2026-12-23）

> 口径说明：仅统计源码行数，不含第三方依赖与构建产物；Codex 排除 `tests.rs`、`*_tests.rs` 和 `tests/` 目录，ZCode 排除 `node_modules`、`dist`、`*.test.ts`、`*.spec.ts`，Badseed 排除 `*_test.go`。行数只反映工程量级，不等价于功能优劣。

### 7.1 最新体量

| 项目 | 模块/文件规模 | 非测试源码行数 | 关键模块体量 |
|---|---|---|---|
| Codex | `codex-rs` 132 个 crate | Rust 约 134.7 万行（全部 `.rs` 约 272.8 万行） | `core` 31.6 万、`tui` 54.8 万、`app-server` 8.2 万、`protocol` 4.4 万、`exec` 0.9 万、`linux-sandbox` 1.3 万 |
| ZCode | `apps/zcode-cli/packages` 33 个包 | 核心 `core/src` 12.3 万行；全部包 109.5 万行 | `runtime` 4.97 万、`tool` 4.15 万、`subagent` 0.57 万、`workflow` 0.53 万、`agent` 0.33 万、`hooks` 0.30 万、`memory` 0.17 万、`context` 0.17 万、`mcp` 0.15 万、`permission` 0.12 万、`compact` 0.09 万 |
| Badseed | Go 135 个文件 + 前端 40 个源文件 | Go 4.09 万 + 前端 2.01 万 = 约 6.10 万行；另有 Go 测试 0.84 万行、E2E/视觉脚本 750 行 | 后端 `api` 2.64 万、`store` 0.63 万、`workspace` 0.34 万；前端 `ExamGrader` 0.39 万、`Chat` 0.25 万、`Agent` 0.21 万、`Settings` 0.12 万 |

**结论**：Badseed 的体量约为 Codex 的 1/22、ZCode 全部包的 1/18、ZCode 核心的 1/2。它不是一个“缩小版复刻”，而是围绕单用户、移动端优先的工作台做的自有实现：核心运行链路齐全，没有为了对齐大仓库而堆模块。

### 7.2 当前模块对照

| 维度 | Codex | ZCode | Badseed（v0.0.227） | 判定 |
|---|---|---|---|---|
| 智能体主循环 | `core` 回合制循环、工具路由、子智能体、多角色协作与消息板 | `runtime` + `agent` + `subagent` + `workflow` | `agent.go` 原生工具循环、轮数/时间预算、SSE 事件持久化、任务取消/重试/续接、目标验收员、8 种角色预设、只读/可写子智能体 | 单机单用户闭环完整；**缺** Codex/ZCode 那种并行多智能体协同和可编排工作流 |
| 长任务与恢复 | `thread-store`、cloud tasks、app-server 远程客户端 | `runtime-task`、session 持久化、workflow | 跨会话任务中心（v0.0.227）、10 秒自动刷新、全局角标、断网补发队列（v0.0.224）、失败/取消一键“接着做”、批改任务后台 job | **本场景最强项之一**；比两者更贴合手机端连续使用 |
| 沙箱与权限 | Linux Landlock/seccomp、macOS Seatbelt、Windows sandbox、网络策略代理、`execpolicy` | `permission` 权限引擎与确认流 | bwrap 严格阻断（`BS_SANDBOX_STRICT=1`，无 bwrap 返回 126）、完整 bash AST 策略、三档权限、工作区符号链接边界、MCP/LSP/插件统一走沙箱 | 服务端 Linux 隔离达到同级；**缺** macOS/Windows 本机沙箱（当前是 Linux 单机部署，不影响线上） |
| 工具系统 | `apply-patch`、`exec`、skills、code-mode、MCP、hooks、plugins | `tool` 4.15 万行、MCP、hooks、skills、plugin-reference、workflow | 读写/编辑/补丁/搜索/bash/终端/git/web/诊断/LSP/MCP、Python 插件、hooks、Skills、LSP | 日常开发工具面完整；**缺** code-mode/REPL、插件 UI 面板与插件市场 |
| 上下文与计费 | compaction、rollout、context-fragments、memories | `compact`、`context`、`memory`、`session-context` | 模型摘要压缩 + 确定性回退、内置 cl100k/o200k tokenizer、usage 事件与计费、BYOK 健康冷却 | 够用；非 OpenAI 模型 tokenizer 仍是近似值 |
| 模型通道 | 独立 `model-provider`、Ollama/LMStudio、realtime/websocket、AWS 认证等 | `model` 适配层与多 provider | OpenAI 兼容协议 + 账号级 BYOK、自动选模来源记录、能力矩阵 `modelcaps`、`safehttp` 防 SSRF、健康冷却 | 面向国内中转/自带模型足够；原生协议种类少于两者 |
| 扩展生态 | 132 个 crate、官方插件/技能仓库、app-server 外部协议 | 33 个包、桌面/CLI/插件插件生态、browser-use/CUA、Office 系列插件 | MCP、LSP、hooks、Python 插件、Skills、Go SDK、badseed-cli | **主要差距**：生态数量与第三方扩展入口，不在核心能力 |
| 客户端 | TUI + CLI + app-server | 桌面 + CLI + 多端外壳 | React 响应式 Web + PWA 离线阅读、44px 触控标准、移动端 390px 回归、视觉回归基线 8 张、命令面板、润色、问题反馈 | 单用户手机+电脑场景更完整；**缺**桌面端与外部 app-server 协议 |
| 专项能力 | 无改试卷/教学场景 | 无改试卷专项 | 改试卷助手（整卷标注、按题框选、班级/题库/报告/家长分享、批改任务队列） | **独有优势，三者中只有 Badseed 有** |
| 运维与验证 | OTel、云后端、CI | 桌面打包、测试体系 | 单二进制部署与回滚、健康检查（版本+sandbox）、备份演练 `backup-drill`、`db-audit`、请求指标、222 个 Go 测试、109 项线上 E2E、8 张视觉基线 | 单机部署运维和回归测试扎实；跨区域云服务能力不在目标内 |

### 7.3 仍存差距（按真实影响排序）

| 优先级 | 差距 | 影响 | 建议 |
|---|---|---|---|
| P1 | 没有可视化的多步骤工作流编排（节点依赖、人工确认节点、失败分支） | 复杂任务仍需人在对话里逐步推动；ZCode `workflow`、Codex 多智能体协作已覆盖 | 若用户需要“每天自动抓取→整理→发布”类流水线，再补轻量工作流，不照搬两者的大型 runtime |
| P1 | `bash script.sh` / `source script.sh` 不展开脚本正文分析 | 策略只能看到脚本文件名，靠默认 ask + bwrap 兜底 | 保持默认确认即可；如要更严可加脚本静态预检 |
| P2 | 没有桌面应用与稳定的外部 app-server 协议 | 第三方客户端/远程 IDE 接入弱于 Codex | 当前 Web/PWA + CLI + SDK 已覆盖自用，暂不投入 |
| P2 | 模型协议只覆盖 OpenAI 兼容 | 原生 Anthropic/Gemini 等专有协议不能直连，只能走兼容网关 | 国内使用场景下优先级低 |
| P2 | 插件没有 UI 扩展点和安装市场 | 扩展只能写 Python 脚本或配置 MCP/LSP，弱于 ZCode 插件生态 | 按需补“插件面板”即可，不做市场 |
| P2 | 事件总线是单进程内存实现 | 多实例部署时 SSE 不跨进程 | 单实例部署无影响；横向扩展时再换外部消息总线 |
| P3 | 非 OpenAI 模型 tokenizer 用 cl100k 近似 | 计费估算可能有偏差 | 已在 `usage.est_tokenizer` 明示；暂不接厂商 tokenizer |
| P3 | 公开站点与主站同域 | 已用 CSP sandbox + `frame-ancestors 'none'` 隔离 | 有余力时迁独立子域 |

### 7.4 总结

- **和 Codex 比**：Codex 是 132 个 crate 的通用开发者代理平台，强在跨平台沙箱、app-server 协议、多智能体协作、模型 provider 矩阵与云服务；Badseed 在单人工作台的核心能力上没有断链，且多了改试卷、移动端体验、任务中心这些自用向能力。
- **和 ZCode 比**：ZCode 是 33 个包的多端代理产品，强在 runtime/workflow/插件生态/桌面端；Badseed 核心体量约其一半，但把“对话—工作区—专项—自动化—任务中心—移动端”收进了一个单二进制里，部署和手机使用更轻。
- **不建议追平行数**：Badseed 的差距主要在上层生态和工作流编排，不在基础功能；继续盲目扩模块会违背“轻量、开箱即用”的定位。下一步若要继续补，优先做轻量工作流与插件 UI，不再堆底层基础设施。
- **v0.0.231 已补**：清掉剩余手写底层协议/格式——LSP JSON-RPC、PBKDF2、TOTP、SMTP/MIME、SSE、网页 HTML 解析、XLSX 报表、EXIF 方向与图片缩放全部改用标准库或成熟开源库，并保留存量数据格式兼容测试。
- **v0.0.230 已补**：MCP 客户端已从手写 JSON-RPC 切换到官方 Go SDK（`github.com/modelcontextprotocol/go-sdk v1.9.1`），新增公网 `streamable-http` / `sse` 与 `headers` 支持，远程地址走 `safehttp` SSRF 防护；专项市场与插件加载共用同一配置校验。
- **v0.0.228 已补**：轻量工作流（自动化「工作流」，顺序步骤、人工确认、定时、取消、结果回看）与专项市场（采用 Agent Plugins 1.0 + Agent Skills + MCP 标准，支持创建/编辑/导入导出/运行自定义专项，工作区自动发现插件技能与 MCP 服务），不新增私有插件格式。
