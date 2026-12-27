# Badseed 开发期计划与测试口径

更新时间：2026-12-26
当前版本：`v1.23.2`
当前阶段：**M8-2 多模态与 M9 本机直连已在 v1.22.0 收尾；v1.23.0 完成 Nocturne Seed（暗夜种子图书馆）全站视觉焕新，v1.23.1 完成纸张次级文字对比度打磨，v1.23.2 完成全仓代码审计收口（旧品牌/旧 API/死代码/旧令牌清理 + 非 Git 工作区请求修复 + 竞品能力地图更新）；后续按真实需求维护。**

## 一、当前阶段原则

- 测试跟着功能长：只给已确定的行为、修复过的 bug、数据安全相关逻辑补测试。
- UI 主链路已收口：本地假模型全链路 E2E（`local_e2e.py`）与 8 张视觉基线随真实界面改动更新，不依赖线上账号或生产数据。
- 不把覆盖率数字当开发期门槛；只给确定的行为、修复过的 bug 与高风险路径补测试。
- 保留快且稳定的护栏，完整验收按发版清单执行。

## 二、开发期护栏（现在执行）

| 场景 | 执行内容 | 不执行 |
| --- | --- | --- |
| 改后端逻辑 | 对应包单测 + `go vet`；新逻辑补小单测 | 不追全量覆盖率 |
| 改 Git 协作 | `CGO_ENABLED=1 go test ./internal/workspace ./internal/api -run 'TestGit|TestPRConnector|TestWorkspaceGitCollab|TestParseRemoteLocation'`；覆盖本地 bare 远程 fetch/pull/push/分叉、分支对比与草稿、四家 provider 假服务、gh CLI、断网拦截、push/pr 强制确认与项目隔离 | 不访问真实 GitHub/GitLab/Gitee/GitCode，不保存真实令牌；不用线上仓库做测试 |
| 构建/搜索代码索引 | CGO 编译 tree-sitter（需 gcc）；`CGO_ENABLED=1 go test ./internal/codeindex`（含 FTS5 关键词、中文分词与伪 embedder 混合检索测试）；1 万文件验收 `BADSEED_CI_PERF=1 ... -run TestLargeRepoPerformance`；LSP 改动跑 `go test ./internal/lsp ./internal/api -run 'TestLSP|TestFormat'`，真实服务器验收设 `BADSEED_REAL_LSP=1` 并保证 `gopls` / `typescript-language-server` 在 PATH | 不把 CGO 关掉，否则 tree-sitter 绑定无法编译；混合检索测试不访问真实模型，API 测试用本地假 `/embeddings` 服务；真实 LSP 测试默认跳过，不依赖线上环境 |
| 改前端页面/交互/视觉主题 | `npm run lint`（0 errors / 0 warnings）、`npm run typecheck`、`npm run build`；按改动跑本地完整 E2E（`python3 e2e/local_e2e.py --visual`，含 8 张视觉基线 + 175 项 smoke + 14 项多模态）或 390px 页面冒烟；涉及视觉改动先对比 8 张基线，确认是预期改动后用 `--visual-update --skip-smoke` 重拍并复验；Nocturne Seed 视觉规范见 `docs/DESIGN.zh-CN.md` | 不把真实账号/线上内容当视觉基线，不在未对比的情况下直接覆盖基线 |
| 改工作流 DAG | `CGO_ENABLED=1 go test ./internal/api -run 'TestWorkflow' -count=1`；前端 `npx tsc --noEmit && npm run build`；用临时数据目录启动本地服务做桌面与 390px 真实浏览器冒烟（依赖图预览、ID 重命名、Schema 拒绝、跳过/重试展示、暂停定时保留新字段） | 不用线上主工作区写测试工作流；不依赖真实模型跑 UI 冒烟（本地运行态用种子数据验证，调度/重试由假模型集成测试覆盖） |
| 改工作流触发器与调度 | `CGO_ENABLED=1 go test ./internal/workdays ./internal/store -run 'TestChinaOfficialCalendar|TestNextWorkflowRunTimezoneAndWorkday' -count=1`、`go test ./internal/api -run 'TestWorkflow' -count=1`；前端 `npx tsc --noEmit && npm run build`；本地临时数据目录做桌面与 390px 浏览器冒烟（触发面板、Webhook 签名与重复回调幂等、轮换、运行来源展示） | 不请求真实外部 Webhook/监控地址，不写入线上主工作区；节假日数据只来自内嵌官方年度安排，不猜未公布年份调休 |
| 改工作流运行观测/重跑/历史导出 | `CGO_ENABLED=1 go test ./internal/api -run 'TestWorkflow' -count=1`；前端 `npx tsc --noEmit && npm run build`；本地临时数据目录做桌面与 390px 浏览器冒烟（步骤日志与多次尝试、Token/费用统计、沿用上次与失败分支重跑、历史筛选与导出 CSV） | 不依赖真实模型跑 UI 冒烟（重跑集成由假模型测试覆盖），不写入线上主工作区 |
| 改工作流模板与导入导出 | `CGO_ENABLED=1 go test ./internal/api -run 'TestWorkflow' -count=1`（含模板目录校验、模板 API 创建并运行、JSON/YAML 导出导入往返、非法导入拒绝）；前端 `npx tsc --noEmit && npm run build`；用临时数据目录启动本地服务做桌面与 390px 真实浏览器冒烟（模板库搜索/分类与套用保存、导出 JSON/YAML、非法导入被拒、重名预览改名并导入、定时开关保留触发器） | 不把 Webhook 密钥/订阅绑定写进导出文件；不在线上主工作区写入测试流程；不引入新执行器或独立校验器 |
| 改知识库/混合检索/记忆治理 | `CGO_ENABLED=1 go test ./internal/store ./internal/api -run 'TestKnowledge|TestMemoryGovernance|TestChatSelectedFiles' -count=1`，`go vet ./...`；`cd docs_service && python3 -m unittest test_server.py`；前端 `npx tsc --noEmit && npm run build`；本地临时数据目录做桌面与 390px 浏览器冒烟（内容检索与高亮、索引状态/分块重建、批量标签/删除、选 3 文件带引用提问、项目/全局记忆范围、版本历史与重复建议） | 不依赖真实模型跑 UI（向量混合检索与失败回退用本地假 `/embeddings` 测试覆盖）；不把真实 embedding Key 或测试数据写进仓库/线上 |
| 改 CLI / OpenAPI / app-server / 前端工程 | `go test ./cmd/badseed-cli ./internal/apispec ./internal/appserver ./internal/api -run 'TestOpenAPI|TestGenerateDoc|TestAppServer|TestExitCode|TestParse|TestCompletion' -count=1`，`go run ./cmd/openapi -check`，`go vet ./...`；前端 `npm run lint`（0 errors）、`npx tsc --noEmit`、`npm run build`；本地假服务验 CLI 全流程与退出码；临时数据目录真实浏览器做桌面 1440 / 平板 768 / 移动 390 / 横屏 844×390 无溢出与焦点/离线队列验收 | 不把真实 API 令牌或线上数据写进测试；OpenAPI 与 CLI 测试不依赖公网；不手写重复的 HTTP/SSE 逻辑，只复用 SDK/API |
| 改远程工作区（SSH/SFTP/PTY/Docker/WSL/本机直连） | `go test ./internal/remote ./internal/api -run 'TestM9|TestSync|TestRemote|TestSecret|TestProbe|TestRuntimeDockerAndWSL|TestM9RemotePTY|TestM9DockerRuntime|TestLocal|TestNormalizeDockerEndpoint' -count=1`（进程内假 SSH/SFTP/PTY 服务器 + 假 docker/wsl 包装脚本，不连接真实服务器）；`go run ./cmd/badseed-sshtest` 仅本地监听 127.0.0.1 供浏览器验收；前端 `npm run typecheck && npm run build`；本地临时数据目录真实浏览器验证连接/绑定/文件编辑/拉取/推送/命令/预览/远程 PTY（桌面 1440 与移动 390 无溢出、控制台无错误） | 不使用生产服务器或真实 SSH 凭据做测试；Docker/WSL 测试只调用本地假包装脚本，不触发宿主机 Docker；不把密码/私钥/令牌写入仓库、响应或日志；不跳过主机指纹校验与推送确认 |
| 改可观测性/日志/告警/备份演练/上传清理 | `CGO_ENABLED=1 go test ./internal/observability ./internal/store ./internal/api -run 'TestRedact|TestRotating|TestInitLogging|TestRuntimeMetrics|TestContextWithTaskTrace|TestMigrationUpgrade|TestConcurrentObservability|TestBackupDrill|TestUploadCleanup|TestHealthProbes|TestObservabilityAdmin|TestAgentTaskTrace' -count=1`，`go run ./cmd/openapi -check`，`go vet ./...`；本地临时数据目录做管理后台「可观测」桌面/390px 真实浏览器验收（趋势、慢请求、trace 查询、探测告警、无横向溢出） | 不在线上主库写入测试数据；不探测真实生产入口（本地/测试用 httptest 健康服务）；日志与客户端事件测试必须验证令牌被脱敏且临时文件清理干净 |
| 改 Agent 黄金评测/供应链 | `CGO_ENABLED=1 go test ./internal/agenteval -count=1`、`go run ./cmd/badseed-ops eval`；需要更新基线时显式 `UPDATE_GOLDEN_BASELINE=1` 并检查 diff；CI 额外跑 `govulncheck@v1.11.0` 与 `npm audit --omit=dev --audit-level=high`、生成 SBOM；发布包必须带 SHA-256 校验 | 不把真实模型 Key 写进测试；真实模型回归只用临时数据目录；确定性基线不含随机 task_id/trace_id/耗时；SBOM/审计结果不提交到公开仓 |
| 改插件目录/包校验/配置表单/MCP | `CGO_ENABLED=1 go test ./internal/agentplugin ./internal/mcpclient ./internal/api -run 'TestPlugin|TestSkills|TestBadseedMCP|TestManifest' -count=1`，`go vet ./...`；前端 `npx tsc --noEmit && npm run build`；本地临时数据目录 + 本地目录源做桌面与 390px 冒烟（添加目录源、权限确认安装与升级、设置页配置表单校验与保存、角色模板/技能导入启用停用、MCP 接入卡无溢出） | 本地验收可显式设 `BS_PLUGIN_MARKET_ALLOW_PRIVATE=1` 指向本地目录，仅用于调试；不把真实目录源密钥/测试数据写入线上；MCP 写入只允许 full 令牌并记审计 |
| 改文件预览/差异复核/回收站 | `CGO_ENABLED=1 go test ./internal/workspace ./internal/api -run 'TestInspectFile|TestTrashFile|TestTaskFileReview|TestRevertTaskSelection|TestAgentTaskReview|TestWorkspaceFilePreviewStream' -count=1`；前端 `npx tsc --noEmit && npm run build`；用临时数据目录启动本地服务做桌面与 390px 真实浏览器冒烟（大文件截断/二进制 hex/图片尺寸/批量复核/冲突/回收站恢复） | 不写入线上主工作区，不把临时测试账号或数据提交进仓库 |
| 改数据库/迁移/备份/权限 | 立即补迁移、幂等、回滚或拒绝路径测试 | 不能只看编译通过 |
| 修 bug | 补一条能复现该 bug 的回归测试 | 不顺手扩成全量测试工程 |
| 合并/每日收尾 | `cd server && go vet ./... && go test ./... -count=1`（约 16 秒） | 不每次跑线上全量 E2E |
| 部署前 | 前端构建 + 受改动影响页面/接口的冒烟；发版跑本地完整 E2E、视觉基线与线上公开冒烟 | 不强制每次跑线上全量 E2E，不向生产写测试数据 |

命令：

```bash
cd server && go vet ./... && go test ./... -count=1
cd ../web && npm run build
```

## 三、当前联调阻塞（已解除）

| 项目 | 状态 | 处理结果 |
| --- | --- | --- |
| 测试账号模型来源旧域名下线 | 已解决 | 测试账号模型切到当前可用的中转入口，具体地址只记录在私有仓库 |
| 工作流 E2E 因模型不可用停在等待确认前 | 已复验通过 | 2026-12-24 重跑线上 E2E：**143 项通过，0 项失败** |

说明：这次只调整了测试账号自己的模型配置，没有给平台内置模型，也没有向其他账号提供或代配模型来源。

## 四、功能封板后硬化清单（v1.21.1 已收尾）

- [x] 给浏览器 E2E 配稳定测试模型（本地假模型服务）并全量跑通主链路（v1.19.2：`web/e2e/mock_upstream.py` + `local_e2e.py` / `npm run test:e2e:local`，桌面 + 移动 158 项全过；含移动侧栏 Esc 双重后退修复）。
- [x] 全量本地 E2E（175 项，含移动端连续旅程）与 8 张视觉基线集中更新并全部通过（v1.21.1：`local_e2e.py --visual-update --skip-smoke` 重拍 8 张基线，随后在全新种子环境执行 `--visual --skip-smoke` 8/8 差异 0.000% 通过；原 142 项线上口径已由本地假模型全链路 E2E 取代）。
- [x] 为 `store` 补迁移、事务回滚、并发写入、备份恢复测试（v1.18.0：旧库升级幂等、并发聚合、任务事务回滚、备份加密错口令/篡改检测；覆盖率继续按高风险路径补）。
- [x] 自动备份演练（可恢复校验 + 加密回环 + 旧备份清理）与管理员告警已实现（v1.18.0）；异地 WebDAV 实际口令由部署环境「外部服务 → 异地备份」配置，首次配置后仍需人工执行一次真实恢复演练。
- [x] 外部定时探测主入口/备用入口/隧道与备份状态、告警与恢复通知已实现（v1.18.0，通过 `BS_ALERT_PROBE_URLS` / `BS_TUNNEL_URL` 配置，具体生产地址见私有环境）。
- [x] 错误率、慢请求、SSE/任务/模型/工具指标、trace 查询与探测告警面板已上线（v1.18.0，管理后台「可观测」与受保护 `/metrics`）。
- [x] 拆分改试卷等大页面与 CSS，做前端体积与维护性优化（v1.17.0：styles.css 拆 10 个模块、ExamGrader 抽离 model.ts 与纯函数、长列表分页与 ESLint/Prettier；组件 JSX 可按需继续细分）。
- [x] ESLint 警告清零与可访问性语义收尾（v1.21.1：93 条警告清零，0 errors / 0 warnings；弹窗遮罩改用 `role="presentation"` + 仅点击遮罩自身关闭，可点击题卡/会话行/笔记行补 `role="button"`、`tabIndex` 与 Enter/Space，题框操作按钮自行阻止冒泡；hooks 清理 ref cleanup、拆分复杂依赖并标注挂载加载；`npm run lint` / `typecheck` / `build` 通过）。
- [x] 多模型对比保存/分享/路由可视化与成本预估、改试卷题库导出导入/成绩趋势、通知中心筛选与单条已读已上线（v1.19.0，M8 核心项完成）；M8-2 多模态已在 v1.22.0 补齐：BYOK 图片生成接入对话 `/image` 与文件库，Realtime WebSocket 低延迟语音对话保留轮次通话兜底，均由本地假上游 + 真实浏览器验收（14 项多模态断言通过）。
- [x] SSH 远程工作区主链路已上线（v1.20.0：凭据 AES-256-GCM 加密、主机指纹校验、SFTP 文件/同步冲突保护、远程端口预览、远程命令、智能体 `remote` 工具与统一项目会话）。
- [x] Docker/WSL 运行环境与远程交互 PTY 已上线（v1.21.0：经 SSH 宿主机 `docker exec` / `wsl.exe` 执行命令、文件与同步；远程 PTY 终端 SSE 回放/重连/调整/停止、日志与审计；桌面与 390px 移动端真实浏览器验收）。
- [x] README、运行手册、PRD、路线图、变更记录、OpenAPI 与版本号已同步（v1.22.0；v1.21.1 为前端硬化版本）。
- [x] M9 可选后续：本机 Docker Engine API 直连（unix/回环 TCP）与本机 WSL 传输已落地（v1.22.0，复用 `protocol=local` 与既有远程工作区/智能体工具，默认仅管理员），本机 WSL 与假 Docker Engine API 的列表/读写/命令/PTY 测试通过。
- [x] 深挖一致性收口（v1.23.3）：支付入账/兑换码核销改为单事务（并发回调只入账一次、失败回滚、回调失败触发重试）并把公开回调体限制在 64KB；修复 `obsRuntime` `sync.Once` 懒初始化数据竞争（并行工作流首次并发启动）；补齐技能/插件 multipart 请求体上限、公开事件与 OG 图限频、分享密码常数时间比较；删除零调用 `SearchFiles`/`MemoryForPromptWithQuery` 旧包装；分享 OG、`/fresh`、预览过期页、公开维护/限流/失效提示、答题卡/讲评讲义/成绩反馈外壳统一 Nocturne 主题；修复 PTY/并行子智能体/40 份压测在高负载与 `-race` 下的测试假失败。
- [x] 代码审计收口（v1.23.2）：静态分析（`go vet`、staticcheck、deadcode、tsc 严格未使用检查）与 1440/390 全路由真实浏览器巡检；修复未初始化 Git 的 `/api/workspace/git/remotes` 返回 400 的页面控制台错误（改为 200 空列表并补回归测试；会话列表补 `created_at/rowid` 稳定次级排序）；移除旧品牌种子/管理后台占位、旧 `revert-hunk` 接口与死 helper、10+ 处死函数/字段/测试遗留、已弃用 OTel `.Emit()`、`legacy_health` 死字段；令牌合并进 `tokens.css` 单一口径（视觉基线 0.000% 一致）、PTY 与专项/分享/打印页旧陶土色改为 Nocturne；删除旧截图目录与过期 v0.0.98 能力地图，重写为当前竞品对照版。
- [x] 视觉可读性与刷新（v1.23.1）：纸张 `--paper-sub` 由 `#6D7B6E` 加深为 `#556558`（对暖米纸对比度从 3.69:1 提升到 5.13:1，对 `--paper-2` 从 3.41:1 提升到 4.73:1，统一覆盖卡片/登录/回答/笔记弹窗/对比页/法务页与管理后台），同步重拍视觉基线、刷新线上构建与截图并复验全部 E2E。
- [x] 全站视觉焕新 Nocturne Seed（v1.23.0）：按 9 张确认概念图完成登录/对话/工作区/资料库/自动化/远程/设置/移动端全部界面与公开页、PWA 图标与主题；新增 `styles/nocturne.css`、植物蚀刻与颗粒素材、新 `BrandMark`/`SeedOrb`；本地 `--visual` 8/8 基线通过、smoke 175 项 + 多模态 14 项全过、lint/typecheck/build 通过；线上实拍与 README 截图同步刷新。
- [x] 再做一轮真实移动端长流程体验与品牌细节打磨（v1.21.1：390px 连续旅程经侧栏切换资料库→查看种子资料正文→笔记分区→工具页远程工作区页签→回到对话输入框，6 项新增断言通过；页面无横向溢出、触控目标 ≥44px、无控制台错误）。

## 五、版本与文档同步

- 版本单一来源：`server/internal/version/version.go`；同步 `web/package.json` 与 `web/package-lock.json`。
- 文档版本漂移在发版前统一检查，不作为开发中途的阻塞项。
- [x] 资金与计费模块补齐（v1.24.0）：新增 `balance_ledger` 资金流水表与单事务余额/扣费入口，所有充值、兑换码、管理员调账、平台模型消耗与退款扣回统一写流水并移除旧 `AddBalance`；订单扩展有效期/关闭/退款并支持续付、取消、过期关闭后仍可补入账、网关查单补入账、管理员退款（扣回余额/仅登记）、筛选分页与汇总；充值档位后台可配、金额严格解析、支付未配置回调 503 防空 key 伪造；兑换码支持有效期/备注/停用恢复；设置页与管理后台资金面板、流水页签及移动端布局同步升级；单测、全量 Go、race、OpenAPI（410 路由/336 路径）、黄金评测、前端 lint/tsc/build、本地 E2E 与真实浏览器验收全部通过。
- [x] 资金计费二期与视觉交互升级（v1.25.0）：资金模块新增多次部分退款与 `pay_refunds` 记录、用户资金汇总、用户/后台订单/后台流水 CSV 导出、余额归零提醒，后台表格加横向滚动并修复列宽挤压；视觉新增高清植物/种子/纸纹 WebP 贴图、`LivingBackdrop` 孢子菌丝动态背景与指针物理、真实 WebGL `SeedOrb3D`（种子贴图、轨道环、拖拽惯性与键盘旋转，移动端不加载 WebGL、不可用回退 SVG），全站 103 项真实浏览器巡检与 45 张截图通过，视觉基线更新并稳定 0.000%。
