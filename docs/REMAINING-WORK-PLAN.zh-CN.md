# 剩余工作一次性收口计划与验收（v1.47.0）

更新时间：2026-12-31  
起点：`v1.46.1`（`f828098`）  
目标：把 Codex 对标计划、ZCode 对标计划、README 路线图与维护审计中尚未完成、仍标边界或表述过时的项目全部列出，逐项展开设计、实现、验证并完成一轮发布；无法做或按产品定位不做的项目明确列为“非目标/外部边界”，不伪装成已完成。

## 1. 清单来源与收口结论

| 编号 | 来源 | 原状态 | 本轮结果 |
|---|---|---|---|
| R-01 | `docs/CODEX-PARITY-PLAN.zh-CN.md` P2：ACP `systemPrompt` | ○ 未实现 | ● v1.47.0 完成 append 模式与服务端系统级注入 |
| R-02 | 同上：客户端 `terminal/*` 与 `fs.writeTextFile` 代理、`logout` | ○ 未实现 | 明确不做 / 不适用，写入边界；`fs.readTextFile` 保留 |
| R-03 | 同上：VS Code 扩展宿主验收与 Marketplace | ◐ 假服务端测试；未上架、未入真实宿主 | ● v1.47.0 真实 VSCode 1.151.1 宿主测试通过 + VSIX 打包/安装验证；Marketplace 需外部发布者账号，未发布 |
| R-04 | 同上 P0：真实 SSH 长任务 + 移动端审批 E2E | ○ 无远程环境，未实机执行 | ● v1.47.0 `web/e2e/remote_task_e2e.py` 实跑通过；顺带发现并修复文件内容空白裁剪缺陷 |
| R-05 | `docs/ZCODE-PARITY-PLAN.zh-CN.md`：移动远控配对持久化 | ◐ 内存 TTL，重启失效 | ● v1.47.0 SQLite `remote_pairings` 持久化，重启/过期/断开测试通过 |
| R-06 | README 路线图：教学场景工作流 | ○ 未做 | ● v1.47.0 新增 4 个 `teaching` 工作流模板 + 前端分类 |
| R-07 | README 路线图：部署方案与文档站 | ○ 仅基础 compose/nginx 模板 | ● v1.47.0 新增 systemd 单元、一键 `install.sh`（systemd/docker/docs）、离线静态文档站构建与 nginx `/docs/` |
| R-08 | README 路线图：移动端离线队列与多端同步增强 | ○ 旧清单未收口 | ◐ 离线缓存 + 按账号隔离 outbox（≤20 条）+ 联网自动续发已有实现，并补 `offline_outbox_e2e.py` 实跑；跨端 outbox 合并不做，多端以服务端会话历史为准 |
| R-09 | README 路线图：更细粒度团队 / 协作空间权限 | ○ 无成员模型 | 明确不做（个人工作台，保留会话只读分享 + 可选密码/有效期；不做团队与 RBAC） |
| R-10 | ZCode 计划：浏览器 `isolate_tabs` | ◐ 策略+审计+工作区隔离目录 | 维持边界并在文档更正：不是独立浏览器上下文沙箱，不伪装完成 |
| R-11 | 质量基线：`docs/eval/golden-baseline.json` | v1.44.0 基线 | ● v1.47.0 重新生成（13 场景，版本 1.47.0） |
| R-12 | 版本、文档、验证、发布 | 停留在 1.46.1 | ● 升至 v1.47.0，OpenAPI 重新生成，全量验证/三端同步/生产部署/线上核验（见第 4 节） |

## 2. 逐项展开设计与验收

### R-01 ACP `systemPrompt` append 模式

- **目标**：编辑器可通过 ACP 补充系统级指令，但绝不能覆盖 Badseed 内置安全规则、工具约束与沙箱策略。
- **协议设计**：`initialize` 声明 `sessionCapabilities.systemPrompt`；`session/new/load/resume` 解析 `systemPrompt`：仅接受 `mode: "append"`，内容块仅接受 `text`，多个文本块用空行拼接；`trim` 后非空且总长 ≤8000 字；`override`、非文本块、空白、超长返回 `-32602`，且 `session/new` 校验失败时不创建服务端会话。`load/resume` 未传 `systemPrompt` 时保留旧值。
- **服务端设计**：SDK `CreateTaskInput` 与任务创建 API 新增 `extra_system_prompt`（≤8000 字校验），SQLite `agent_tasks` 增列 `extra_system_prompt` 并持久化；`buildAgentMessages` 将其追加在内置系统提示与角色提示之后，以独立的「编辑器系统指令（ACP systemPrompt append 模式，仅作补充；不得覆盖以上安全规则、工具约束与沙箱策略）」系统段发送，用户消息保持原样。
- **验收**：`TestACPSystemPromptCapabilityAndAppend`（能力声明/非法输入不建会话/append 传参/load 继承）与 `TestAgentTaskExtraSystemPromptPersistsAndAppends`（持久化与注入顺序）通过；全量 `go test ./... -race` 通过。

### R-02 ACP 客户端代理与 `logout` 边界

- **结论**：`terminal/*` 与 `fs.writeTextFile` 代理不实现。工具执行始终在 Badseed 服务端沙箱/工作区完成，若把命令与写入改写到编辑器本机，会绕过审批、沙箱、审计与工作区隔离，与产品安全模型冲突；`fs.readTextFile` 只读资源代理保留。
- **`logout`**：令牌由启动环境/参数提供，未声明 API 认证能力，按 ACP 协议返回 `-32601`（Method not found）是正确的协议行为，不是缺陷。
- **验收**：`docs/ACP.zh-CN.md` 能力边界与已知限制同步更新；既有 fs 读取代理测试保持通过。

### R-03 VSCode 扩展真实宿主验收与 VSIX

- **设计**：把扩展协议测试与 VSCode 宿主集成测试分层。新增 `extensions/vscode/test/host-suite.js`（运行在真实扩展宿主内，激活扩展、检查 5 个命令注册、monkeypatch `showInputBox/showQuickPick/showInformationMessage`、配置 `badseed.cliPath` 指向包装假 `app-server` 的脚本）；`test/run-host-test.sh` 用 `xvfb-run` 启动真实 VS Code `--extensionDevelopmentPath --extensionTestsPath` 并强制校验 `[host-test]` 输出；假 `app-server` 支持可选 `BADSEED_FAKE_LOG` 记录 RPC 供断言。
- **流程**：`badseed.connect`（SecretStorage 存令牌 + 配置读取 + initialize/ping）→ `badseed.sessions`（session.list + QuickPick）→ `badseed.newTask`（session.create/task.create/task.subscribe + 通知审批 + task.approve）→ `badseed.disconnect`（shutdown）；断言覆盖 `initialize, ping, session.list, session.create, task.create, task.subscribe, task.approve, task.unsubscribe, shutdown`。
- **打包**：扩展版本升 `0.2.0`，使用 `@vscode/vsce package --no-dependencies` 生成 VSIX，并用真实 VS Code `--install-extension` 安装、`--list-extensions --show-versions` 回读 `badhope.badseed-vscode@0.2.0`。
- **边界**：Marketplace 上架需要发布者账号与市场审核，本轮不发布，明确记为外部步骤。

### R-04 真实 SSH 长任务 + 移动端浏览器审批 E2E

- **设计**：新增 `web/e2e/remote_task_e2e.py`。启动本地假模型上游（`mock_upstream.py` 对含 `E2E_REMOTE_TASK` 的对话脚本化返回 OpenAI 流式/非流式 `tool_calls`：第 1 轮 `remote write` 写 `e2e-remote-proof.txt`，第 2 轮 `remote exec cat` 核验，之后返回含 `E2E_REMOTE_DONE` 的最终文本）、临时 Badseed、真实 SSH/SFTP 测试服务器（`cmd/badseed-sshtest`）；经 API 完成无指纹 409 探测 → 带指纹保存连接 → 新建独立项目并绑定远程根目录 → 创建 `runtime=remote, permission_mode=confirm` 任务；用 Playwright 390×844 登录进入任务中心，点击「去确认」，在任务详情抽屉里两次点击「允许执行」，最后校验远程根目录文件逐字节内容与 API 任务最终状态。
- **验收**：实跑通过（两次批准：`远程写入 e2e-remote-proof.txt` 与 `远程执行 cat e2e-remote-proof.txt`；SSH 远程文件内容 = `E2E_REMOTE_MARKER_20261231\n`；任务结果含 `E2E_REMOTE_DONE`）；移动端截图存 `/tmp/bs-remote-e2e/`（验收临时产物，不入库）。
- **顺带缺陷**：脚本首跑发现远程文件末尾换行丢失，定位到 `argStr` 做 `TrimSpace` 而被用于文件内容；修复为新增 `argRawStr`，并将本地 `write` 内容、`edit` 的 old/new、`apply_patch` 的 patch 与远程 `remote write` 一并改为保留原始空白，新增 `agent_tool_content_test.go` 回归；同时为 `remote` 工具补充审批摘要（远程写入/远程执行）与提示文案，任务详情显示「远程工作区」。

### R-05 移动远控配对 SQLite 持久化

- **设计**：`store.RemotePairing` + `remote_pairings` 表（`token` 主键、`code`、`user_id`、`workspace`、`device_name`、`status`、`created_at`、`expires_at`）；`CreateRemotePairing` 事务内清理过期配对与同用户旧未批准项；`api/remote_pairing.go` 在 store 可用时持久化 request/approve/reject/查询，`remotePairGet` 清理过期；连接断开删除对应配对；保留无 store 的内存回退以兼容既有单测。
- **验收**：`remote_pairing_persist_test.go` 覆盖重启后 requested/approved 均保留、过期清理、断开删除；原 3 个配对测试保持通过（`go test ./internal/api -run TestRemotePairing`）。

### R-06 教学场景工作流模板

- **设计**：`server/internal/api/workflow_templates.go` 新增 4 个 `Category: "teaching"` 模板：`lesson-plan`（备课与教案：analyze → design → polish）、`exam-review`（试卷讲评：diagnose → plan → handout）、`mistake-coach`（错题巩固教练：classify → practice → coach）、`class-analysis`（班级成绩分析：stats → analyze → communicate，明确禁止编造数据）；均为 `schedule: none`、`enabled: true`、2–3 步、带输入/输出 Schema。前端 `Workflows.tsx` 增加「教学场景」分类与筛选。
- **验收**：`TestWorkflowTemplateCatalogValid`（白名单、required、步骤与模板目录校验）通过；前端 typecheck/lint/build 通过。

### R-07 部署脚本与离线文档站

- **设计**：
  - `deploy/badseed-v2.service`：`bsv2` 用户、`/opt/badseed-v2`、`EnvironmentFile=-/etc/badseed-v2/badseed.env`、`ReadWritePaths=/var/lib/badseed`、`ProtectSystem=full`、`Delegate=yes` / `DelegateSubgroup=app`。
  - `deploy/install.sh`：`systemd [--domain <域名>] [--with-nginx] [--skip-build]` 构建前端/Go、创建用户和目录、首次生成含随机 `BS_SECRET` 的环境文件、安装单元并启用、可选生成 nginx 配置；`docker` 复用 compose 并生成 `deploy/.env`；`docs` 生成静态文档站。
  - `deploy/build_docs_site.py`：基于 Python `markdown` 把 README 与 docs 页面生成扁平静态站到 `docs-site/`，内置 CSS/离线筛选 JS、复制 `docs/assets`、改写文档内相对链接与图片路径；不依赖外部 CDN。
  - `deploy/nginx.badseed.conf`：增加 `/docs` → `/docs/` 与 `/docs/` 静态 alias 到 `/opt/badseed-v2/docs-site/`。
- **验收**：`bash -n deploy/install.sh` 通过；`python3 deploy/build_docs_site.py --out docs-site --clean` 成功生成全部页面（含本计划页）；用临时自签证书与临时端口替换后 `nginx -t` 配置语法通过；`install.sh --help` 可用。**边界**：当前云主机无 `systemd` 运行环境与 `docker` 可执行，systemd/docker 模式只完成脚本语法与逻辑审阅，真实安装需在目标主机执行；文档中已如注明。

### R-08 移动端离线队列与多端同步

- **现状复核**：前端已有 IndexedDB 离线会话缓存（`offlineCache.ts`）、断网身份/模型快照、按账号隔离的 `bs_outbox_v1_<uid>` localStorage 待发队列（仅文字、最多 20 条）、断网发送入队与联网 `online` 事件自动逐条续发；带附件或工作区任务不入队并保留输入框草稿。
- **本轮补强**：新增 `web/e2e/offline_outbox_e2e.py`，在本地真实 Badseed + 假上游上以 390×844 移动视口实测：断网后发送进入 `.outbox-bar` 且写入按账号隔离的 localStorage → 恢复联网自动发出并收到假模型回答 → outbox 清空、无存储残留。
- **边界**：不新增服务端 outbox/claim/ack 或跨端 outbox 合并；多端同步以服务端会话历史为唯一真相源，避免重复发送与凭据放大面。README 路线图已按此收口。

### R-09 团队 / 协作空间权限

- **结论**：不做团队成员、RBAC、租户与细粒度协作空间；`docs/CODEX-PARITY-PLAN.zh-CN.md`「不做什么」已明确不做多租户大型企业云功能堆叠。现有协作边界为会话只读分享（可撤销、可选访问密码、可选有效期），无写权限共享。README 路线图从“待办”改为明确不做，避免悬空条目。

### R-10 浏览器 `isolate_tabs` 边界确认

- **结论**：`isolate_tabs` 是策略开关 + 审计日志（`.badseed/browser-audit.jsonl`）+ 按工作区隔离截图/下载目录，不是独立浏览器上下文沙箱；不夸大为多上下文隔离，在 ZCode 计划与本节保留真实描述。

### R-11 黄金评测基线刷新

- **设计/验收**：版本升至 `1.47.0` 后执行 `cd server && go run ./cmd/badseed-ops eval --update-baseline`，重新写入 `docs/eval/golden-baseline.json`（13 场景，version 1.47.0），再执行 `go run ./cmd/badseed-ops eval` 与基线比较通过。

### R-12 文档、版本与发布

- 新建本文件；更新 `docs/CODEX-PARITY-PLAN.zh-CN.md`、`docs/ZCODE-PARITY-PLAN.zh-CN.md`、`docs/ACP.zh-CN.md`、`docs/ROADMAP.zh-CN.md`、`README.md`、`docs/CHANGELOG.zh-CN.md`。
- 版本号同步 `server/internal/version/version.go`、`web/package.json`、`web/package-lock.json`；`cd server && go run ./cmd/openapi` 重新生成 `docs/openapi.json` 并 `-check`；VSCode 扩展升 `0.2.0`。
- 全量验证后提交 main、三端（GitHub/Gitee/GitCode）推送、按 `deploy/deploy.sh` 发布生产，线上核验版本/资源哈希/核心页面。

## 3. 明确非目标 / 外部边界

- 不做：ACP 客户端 `terminal/*` 与 `fs.writeTextFile` 代理；`logout` 保持 `-32601`。
- 不做：macOS / Linux 原生桌面壳；VSCode Marketplace 上架（需外部发布者账号与审核）；团队/RBAC/多租户；跨端 outbox 合并。
- 不伪装：浏览器 `isolate_tabs` 不是独立上下文沙箱；`docs-site/` 是本地构建产物，不提交 Git；systemd/docker 安装模式未在本轮无 systemd/docker 云主机上实际运行服务，只验证脚本与配置语法。

## 4. 验证记录

最终验证与发布实收（2026-12-31）：

- **版本与契约**：`server/internal/version/version.go`、`web/package.json`、`web/package-lock.json` 为 `1.47.0`；VSCode 扩展 `0.2.0`；`docs/openapi.json` 为 `1.47.0`（353 paths / 429 operations），`CreateTaskRequest` 补 `runtime` 与 `extra_system_prompt`；`go run ./cmd/openapi -check` 通过；`docs/eval/golden-baseline.json` 刷新为 `1.47.0`（13/13），无更新参数重跑 `badseed-ops eval` 比较通过（平均 2.67 轮，20 次工具调用 / 18 成功）。
- **Go 服务端**：`go.mod` 升至 `go 1.26.12`（修复 Go 1.26.10 标准库 6 个漏洞）；`gofmt -w .`、`go vet ./...` 通过；`go test ./... -count=1` 全过；`go test -race ./...` 全过；`staticcheck ./...` 0 告警；`govulncheck ./...` 0 漏洞。同步修正旧 ACP 用例：`append` 已受支持，改为断言 `override` 返回 `-32602`。
- **Windows 桌面模块**：`desktop/windows/go.mod` 升至 `go 1.26.12`；`go vet ./...`、`go test ./... -count=1`、`GOOS=windows GOARCH=amd64 go build ./...` 通过；`govulncheck ./...` 0 漏洞。
- **前端与端到端**：`npm run typecheck && npm run lint && npm run build` 通过；`local_e2e.py` smoke 175 通过 / 0 失败，多模态 14 通过 / 0 失败；视觉回归 8 张基线差异全部 0.000%；`remote_task_e2e.py` 通过（真实 SSH/SFTP：409 指纹探测 → 保存连接 → 项目绑定 → `runtime=remote/confirm` → 390×844 移动端两次批准 → 远程文件内容 `E2E_REMOTE_MARKER_20261231\n` 末尾换行保留 → 任务完成含 `E2E_REMOTE_DONE`）；`offline_outbox_e2e.py` 通过（断网入队、localStorage 账号隔离、恢复联网自动发出并清空）。
- **VSCode 扩展**：`npm test` 1/1 通过；`bash test/run-host-test.sh` 在真实 VS Code 1.151.1（Linux x64 + Xvfb）扩展宿主返回 `[host-test] VSCode extension host OK: initialize, ping, session.list, session.create, task.create, task.subscribe, task.approve, task.unsubscribe, shutdown`；`npx --yes @vscode/vsce package --no-dependencies` 生成 `/tmp/badseed-vscode-0.2.0.vsix`，并用真实 `code --install-extension` 安装后回读 `badhope.badseed-vscode@0.2.0`。
- **部署与文档站**：`bash -n deploy/install.sh` 与 `bash deploy/install.sh --help` 通过；`python3 deploy/build_docs_site.py --out docs-site --clean` 生成 15 个页面（含本计划与架构说明）、站点本地链接断链 0、资源与图标齐全（修复了 Markdown 实例误用 `.markdown()` 导致构建失败的问题）；临时自签证书与高位端口下 `nginx -t` 语法通过（`listen 443 ssl http2` 兼容 Nginx 1.18）；`docs-site/` 与 `*.vsix` 已加入 `.gitignore`，不提交。
- **发布实收**：功能提交 `3c36bd5` 已推送 GitHub/Gitee/GitCode 三端 main（本文件与 CHANGELOG 的实收回填为紧随其后的文档提交并同步三端）；生产 release `/opt/badseed-v2/releases/20261231-193125`（仅此一个 release，`systemd is-active badseed-v2` = active，`badseed-cli`/`badseed-ops` 版本 1.47.0），发布包 sha256 `84cd4584ecd3beb4fa921e5a1bb55d741b9c0551153b69ac7161a08375548a3b`；`https://bs.badhope.top` 与 `https://dev.badhope.top` 的 `/api/health` 均为 `1.47.0`（`ok=true`、`sandbox=bwrap`、`sandbox_strict=true`、`resources.available=true`/`backend=cgroup-v2`、`proxy.available=true`/`socat=true`）；线上 OpenAPI 为 `1.47.0`（353 paths / 429 operations，含 `extra_system_prompt`）；线上入口 `assets/index-CAQbgg40.js`（sha256 `28a2dc76c1f5114c7b6551c12e7b6fb09a60ac93969c59c6bdd261db839fb509`）与 `assets/index-BwVWKsES.css`（sha256 `1ffb89d74557210e1d67de64fe08a9d29f048a343d57f489f9416da5854378bc`）与本地构建一致；匿名 Playwright 实测线上桌面 1440×900、移动 390×844 与 `/?login=1` 登录卡，均无 pageerror、无横向溢出，`/api/health` 返回 `1.47.0`，截图 `/tmp/bs-online-v147/`。
- **边界与未做**：同上第 3 节；`systemd`/`docker` 安装模式未在真实带 systemd/docker 的目标机执行；VSCode Marketplace 未上架；未修改生产业务数据，仅只读验收。

## 5. v1.47.1 服务器优化补记（2027-01-01）

v1.47.0 收口上线后，按用户「继续，还有服务器优化」追加一轮仅命中 Badseed 资源的服务器端优化。

| 项 | 问题 | 修复与设计 | 验收 |
|---|---|---|---|
| S-01 每日备份调度 | 生产 2027-01-01 07:22/07:57 连续告警：最新备份 `badseed-20261231-012221.db.gz` 超过 30h；原逻辑只看“今天日期文件名”跳过，随后 24h ticker 从启动时刻计，部署重启可造成整天空窗且失败不重试 | `autoBackupCutoff`（本地 04:00 计划点）、`autoBackupNeeded`（最新 mtime 与计划点比较）、`nextAutoBackupAt`（下一个 04:00）；启动 45s 后漏备立即补跑，成功后睡到下一个 04:00，失败每小时重试 | `backup_schedule_test.go` 覆盖无备份/04:00 边界/跨日/多备份取最新；生产部署后 45s 自动生成 `badseed-20270101-082447.db.gz` 并通过校验（75 表 / 13 用户 / 275 消息） |
| S-02 静态资源与 upstream | `/assets/` 全部经 Go 端代理；上游连接每次新建，缺少复用；非升级请求携带 `Connection: close` | Nginx `/assets/` 从 `/opt/badseed-v2/web` 直出 + `open_file_cache`；200 immutable、缺失 404 no-store；补齐 CSP/COOP/CORP/Permissions-Policy/Referrer-Policy/X-Content-Type-Options/X-Frame-Options/X-Permitted-Cross-Domain-Policies/HSTS；`upstream badseed_app keepalive 32` + `map` 空值空串；SSE/WebSocket 保持 | 本地与生产 `nginx -t` 通过；源机 443 路径 60 次 keepalive 静态资源 avg 1.380 → 0.684ms、p95 1.881 → 0.707ms；`/api/health` 经 Nginx avg 0.544ms；`ss` 确认 upstream 连接复用；线上匿名桌面/移动 Playwright 0 错误、0 溢出、资源 200 immutable + 安全头齐全 |
| S-03 静态路径边界 | Go `handleWeb` 对 `/assets`、`/assets/` 目录会回落 index.html（200），与静态资源语义不符 | `isAssetPath` 把目录本身纳入静态资源，找不到/是目录返回 404 no-store | `web_test.go` 新增 `/assets/`、`/assets` 404 断言；`go test ./... -count=1` 全过 |
| S-04 告警重启恢复 | 服务重启后内存态 `probeResults` 为空，数据库里最后一条备份告警仍是 firing/still_failing，首次健康探测不会补发 resolved，管理后台停在未恢复 | 新增 `Store.LatestAlertEvent`；`runObservabilityProbes` 在 `!hadOld` 且最新告警为 firing/still_failing 时补发 resolved 并通知，重复探测不重复写 | `TestHealthProbeResolvesStaleAlertAfterRestart` 覆盖重启补发 resolved 与再次探测不重复；生产重启后首次探测（08:32:49）补发 `alert_resolved`（alert_id 17，75 表校验通过） |
| S-05 公网回源绕过 Nginx | 公网 `bs.badhope.top` 经香港入口与 `badseed-hk-tunnel.service` 回源隧道直连源机 Go `127.0.0.1:4400`，源机 Nginx 的静态直出与 keepalive 优化未作用于公网请求 | Nginx 模板与生产配置新增 `127.0.0.1:4401` 回环 HTTP 入口（同样的 `/assets/` 直出、安全头、反代与 SSE/WebSocket 参数，透传边缘 Host/X-Forwarded-*，`X-Forwarded-Proto` 固定 https）；备份原 systemd 单元后把隧道本地目标改为 `127.0.0.1:4401`，仅改动 Badseed 专用资源 | `nginx -t`/reload 通过；源机回环 4401 的 health/静态 200/缺失 404/安全头验证通过；切换后公网静态资源 `content-type: application/javascript`、无 Go `x-trace-id`，缺失资源 404 no-store，`/api/health` 1.47.1；公网匿名 Playwright 桌面/移动复测 0 错误、0 溢出、全部资源 200 immutable+CSP+nosniff；截图 `/tmp/bs-online-v1471-onnginx/` |
- **版本与文档**：`server/internal/version/version.go`、`web/package.json`、`web/package-lock.json` 升 `1.47.1`；`docs/openapi.json` 重新生成（353 paths / 429 operations）；`docs/eval/golden-baseline.json` 刷新（13/13，version 1.47.1）；CHANGELOG/ROADMAP/RUNBOOK/README 同步。
- **生产发布**：release `/opt/badseed-v2/releases/20270101-083126`，包 sha256 `3d195fc36e61bdb119d30bd173a31c4478e875de2319a70c7f42684102f87d46`；主/备 `/api/health` 均为 `1.47.1`；生产 Nginx 改前配置已备份（`/root/badseed-nginx.conf.bak-20270101-083654-pre-internal` 等），新增 127.0.0.1:4401 回环入口并 reload；`badseed-hk-tunnel.service` 原单元备份为 `/root/badseed-hk-tunnel.service.bak-20270101-083703` 并切到 4401，入口 Envoy/DNS 与其它实例未动；`db-audit` 为 `ok=true`。
- **边界**：未改动 LightClaw ACE 或其它实例的资源；未改全局 `nginx.conf` 与证书；未引入新依赖；运行数据仅由既有 idle guest 清理在备份时清理 26 个 30 天未活跃游客账号。

## 6. v1.47.2 全仓开源替代审计补记（2027-01-01）

按用户「部署，还有检查全部代码，看看有没有可以用开源替代的更好的？有没有什么值得引进来的？」执行全仓扫描与开源替代，原则与 v1.46.1 一致：能用成熟库直接替换的手写实现立即替换，安全/协议边界与高迁移风险项如实保留。

| 项 | 手写实现 / 问题 | 开源替代与改动 | 验收 |
|---|---|---|---|
| A-01 RSS/Atom 订阅解析 | `api/watches.go` 用 `encoding/xml` 手写 `rssFeed`/`atomFeed`，Atom `<link href="...">` 实际取不到、只支持 RSS 2.0/Atom 有限字段；`search/search.go` 另有一套 `bingRSSDoc` 手写解析 | 引入 `github.com/mmcdole/gofeed v1.7.0` 统一解析 RSS 1.0/2.0、Atom、JSON Feed、编码与 CDATA，复用 `safehttp` 客户端与 2MB 上限；两个文件删除手写结构 | `watches_test.go` 覆盖 RSS、Atom href、Atom 仅 link 回退、空 feed 与非 feed；`go test ./internal/search` RSS 用例通过 |
| A-02 花名册 XLSX/CSV | `exam_roster.go` 用 `archive/zip` + `encoding/xml` 手写 sharedStrings/worksheet 解析（约 180 行）；CSV 逐行 `csv.Read` 遇到引号跨行字段会拆坏 | 改用已有 `excelize/v2.OpenReader`（64MB 解压 / 16MB 单表 XML 限制，读取首个工作表）；CSV 整段 `encoding/csv` 解析，保留 TSV 与空白分列兜底 | 新增 `exam_roster_test.go`：引号逗号/跨行 CSV、TSV、空白名单、excelize 生成 XLSX、损坏文件 |
| A-03 插件版本约束 | `plugin_market.go` 手写单运算符 `parseVersion/pluginCompatible`，不支持复合区间 | 引入 `github.com/Masterminds/semver/v3 v3.5.0`，支持复合区间、逻辑或、`~`、`^`、通配；保留裸版本号=最低版本兼容语义；版本比较继续用 `x/mod/semver` | `plugin_market_semver_test.go` 增复合区间、裸版本、`^`/`~`、`||`、非法约束用例 |
| A-04 实时预览 HTML 改写 | `workspace_preview.go` 用正则改写属性、字符串查找注入 `<base>`，会误改脚本/注释内 `href`，对单引号/无引号属性与实体不稳健 | 改用已有 `golang.org/x/net/html` 解析 DOM 改写 `src/href/action` 并注入 `<base>`；CSS `url()` 保留 `previewRewriteCSS` | `workspace_preview_test.go` 增脚本/注释不改写、片段注入 base、协议相对 URL 不改写断言 |
| A-05 shell 转义重复 | `api/agent_diagnose.go`、`remote/client.go`、`workspace/git.go` 三份相同手写 `shellQuote` | 新增 `internal/shquote`，`Quote/Join` 基于已有 `mvdan.cc/sh/v3/syntax.Quote` POSIX 模式并保留兜底；替换全部调用点 | `shquote_test.go` 用真实 `sh -c` 对空格、单引号、换行、`$`/反引号、中文与空串往返验证 |
| A-06 评估未替代 | `docs_service/server.py` 轻量 Markdown 块解析、`appserver` JSON-RPC 2.0 适配、`safehttp` SSRF 校验、插件 ZIP 路径校验、`apply_patch` 解析、易支付 MD5 签名 | ● v1.47.4 全量收口：Mistune AST + requirements 随部署安装；jsonrpc2 报文体编解码且保留 `-32700` 续跑；ZIP 路径改 `io/fs.ValidPath` 并修顶层目录解包；safehttp 改 `net/netip` 保留网段表；apply_patch 强制 Begin/End；易支付保留协议 MD5并改常量时间验签（详见第 8 节） | 各包新增回归用例与全量 `go test ./...`、`docs_service/test_server.py` 通过 |

- **版本与依赖**：`server/internal/version/version.go`、`web/package.json`、`web/package-lock.json` 升 `1.47.2`；`server/go.mod` 新增 `github.com/mmcdole/gofeed v1.7.0`、`github.com/Masterminds/semver/v3 v3.5.0` 与间接依赖 `github.com/mmcdole/goxpp/v2 v2.0.0`，`go mod tidy` 后构建通过；`docs/openapi.json` 重新生成（1.47.2，353 paths / 429 operations）；`docs/eval/golden-baseline.json` 刷新（13/13，version 1.47.2）。
- **验证**：`gofmt`、`go vet ./...`、`go test ./... -count=1` 全过；`go test -race ./internal/api -run 'TestFetchFeed|TestParseRoster|TestPreviewRewriteAndBase|TestPluginCompatibleSemver'` 与 `go test -race ./internal/search ./internal/shquote ./internal/workspace ./internal/remote -count=1` 通过；`go run ./cmd/openapi -check` 通过；前端 `npm run typecheck && npm run lint && npm run build` 通过；文档站重建 15 页。
- **生产发布**：release `/opt/badseed-v2/releases/20270101-090029`，发布包 sha256 `aff44c24c00c7a77825d58f63f8cb3b2535cc26fe3372fee514713d702553dcd`；主/备 `/api/health` 均返回 `1.47.2`，`badseed-cli`/`badseed-ops` 1.47.2；线上 OpenAPI 1.47.2（353 paths / 429 operations）；`badseed-v2`/`nginx`/`badseed-hk-tunnel`/`badseed-docs` 均 active；`db-audit` 为 `ok=true`、`quick_check=ok`、外键违规 0；最新备份 `badseed-20270101-082447.db.gz` 保留；公网静态 `assets/index-CAQbgg40.js` 200 `application/javascript` + `immutable` + CSP + `nosniff`，缺失资源 404 `no-store`；匿名 Playwright 桌面/移动/登录卡 0 pageerror、0 失败资源、0 横向溢出，截图 `/tmp/bs-online-v1472/`。
- **边界**：本轮只替换服务端手写解析/转义并部署，未改前端源码（入口哈希与 v1.47.1 相同）；未触碰 LightClaw ACE、其它实例、全局 Nginx/证书/DNS/入口 Envoy；未修改生产业务数据；`docs_service/server.py` 的 Markdown 解析替换与 `appserver` 协议库替换留待后续按需评估。

## 7. v1.47.3 复查补记（2027-01-01）

用户翻阅上线结果后要求「再看看」，对仓库与生产做二次复查，发现并修复两处遗留。

| 项 | 复查发现 | 修复与验收 |
|---|---|---|
| B-01 审查 diff 手写解析 | `review_workflow.go` 仍按空格拆 `diff --git` 头、按 `@@` 字符串切分新增行，带空格/中文引号路径与重命名会取错路径/状态 | 引入 `github.com/bluekeyes/go-gitdiff v0.9.0` 替换 `parseUnifiedAddedLines` 与 `splitGitDiffByFile`；新增 `review_diff_test.go` 覆盖带空格新增文件、重命名、删除文件与任务快照 diff 行号，`go test ./...` 全过 |
| B-02 文档服务部署漂移 | `deploy.sh` 只发布 Go/前端，生产 `/opt/badseed-v2/server.py` 仍是 2026-12-16 旧版（12007 字节），缺少仓库已测试的 HTML 正文抽取；`.html/.htm` 文档抽取在生产会返回不支持 | `deploy.sh` 将 `docs_service/server.py` 纳入发布包与 `SHA256SUMS`，远端备份旧文件、主服务健康后安装并重启 `badseed-docs`、轮询 `/health` 12 秒，失败恢复旧文件；生产同步后 sha256 与仓库一致，`POST /extract?name=probe.html` 返回 `T\nHello\nWorld & more` |
| B-03 版本与文档 | — | `server/internal/version/version.go`、`web/package.json`、`web/package-lock.json` 升 `1.47.3`；`docs/openapi.json` 刷新（1.47.3，353 paths / 429 operations）；`docs/eval/golden-baseline.json` 13/13；README/CHANGELOG/ROADMAP 更新；文档站重建 15 页 |

- **验证**：`bash -n deploy/deploy.sh`；`gofmt`、`go vet ./...`、`go test ./... -count=1`；`go test -race ./internal/api -run 'TestSplitGitDiffByFile|TestParseUnifiedAddedLines|TestAnalyzeReviewDiffs|TestReview'`；`go run ./cmd/openapi -check`；前端 `npm run typecheck && npm run lint && npm run build`；`python3 docs_service/test_server.py` 7 项通过。
- **生产发布**：release `/opt/badseed-v2/releases/20270101-094700`，包 sha256 `6bbf6fa94778c62468286a896393af46c19e1c9924577e8cfe5c75b47162d3a2`；主/备 `/api/health` 均 1.47.2 → 1.47.3，`badseed-cli`/`badseed-ops` 1.47.3；线上 OpenAPI 1.47.3（353/429）；四个服务 active；`db-audit` `ok=true`、`quick_check=ok`、外键违规 0；备份保留；部署日志确认「文档服务已同步并通过健康检查」；公网入口仍 `assets/index-CAQbgg40.js` 200 immutable+CSP+nosniff；无错误日志。
- **边界**：本轮不改前端源码；`docs_service` 的轻量 Markdown 块解析仍保留（生产 venv 未引入 markdown-it/mistune），只同步已有 HTML 抽取等修复；未触碰其它实例、全局 Nginx/证书/DNS/入口 Envoy，未改生产业务数据。


## 8. v1.47.4 保留项收口补记（2027-01-02）

按用户「把保留项全部给做完」将 v1.47.2/v1.47.3 审计列为保留或后续评估的 6 项一次性处理完毕。

| 项 | 原保留原因 | 收口实现 | 验收 |
|---|---|---|---|
| C-01 文档服务 Markdown 块解析 | 生产 venv 无 Markdown 库，避免额外依赖 | `docs_service/server.py` 改用 `mistune 3.4.0` AST（`table` 插件）并映射为 h1–h3/para/bullet/table；新增 `docs_service/requirements.txt`，`deploy.sh` 打包并校验该文件、缺依赖自动 `pip install`，健康检查失败回滚旧 `server.py`；`/health` 返回 `parser:"mistune"` | `python3 docs_service/test_server.py` 8 项通过（新增 AST 边界用例）；生产安装 Mistune 后 `/health` 与 `/generate` 实测 |
| C-02 appserver JSON-RPC 2.0 适配 | 直接换 Conn 会把畸形 JSON 当作连接终止，破坏 `-32700` 后继续处理现有契约 | 使用 `go.lsp.dev/jsonrpc2` 的 `DecodeMessage/EncodeMessage/NewResponse/NewNotification/NewError` 替换手写报文体/错误码/JSON 编解码；保留逐行扫描传输，畸形 JSON 回复 `-32700` 后继续，版本非 2.0 回复 `-32600` 并回显 id | `TestAppServerCoreMethods`、`TestAppServerTaskSubscribeStreamsUpdates`、新增 `TestAppServerJSONRPCErrorRecovery`（`-race` 通过） |
| C-03 插件 ZIP 路径校验 | 属安全边界，原手写 clean 校验 | 改用标准库 `io/fs.ValidPath` + `path.Clean` 严格拒绝 `../`、绝对路径、反斜杠穿越、空段、NUL 与 `.badseed`；修复自动剥除顶层公共目录时 `ok` 变量遮蔽导致合法包误报缺少 `plugin.json` 的真实缺陷 | 新增 `plugin_package_test.go` 覆盖带顶层目录合法包与 7 类非法路径；专项市场测试通过 |
| C-04 safehttp SSRF 校验 | 属安全边界，需要与协议/重定向策略一致 | 改用 `net/netip`：`Unmap()` 归一 IPv4-mapped IPv6、拒绝带 zone 地址、`IsGlobalUnicast` 基础判断 + 集中 IANA 特殊用途前缀表（CGNAT/文档/基准/CGNAT/NAT64/6to4/保留段）；`DialPublic` 用 `LookupNetIP` 逐地址校验 | `go test ./internal/safehttp` 通过（新增 192.88.99.1、2002::、带 zone 链路本地断言） |
| C-05 apply_patch 解析 | Codex 专用文本补丁格式，无成熟 Go 开源等价库 | 保留自有解析器并修复缺少 `*** End Patch` 仍被接受的真实边界缺陷，强制 `*** Begin Patch` 与 `*** End Patch` 成对 | 新增 `TestParsePatchRequiresBeginAndEnd`（缺开始/缺结束/CRLF），`go test ./internal/workspace` 通过 |
| C-06 易支付 MD5 签名 | 易支付上游协议固定 MD5 拼接规则，无外部库可替代 | 保留协议签名算法；验签改为小写归一后 `crypto/subtle.ConstantTimeCompare` 常量时间比较 | 支付回调既有测试通过 |

- **版本与契约**：`server/internal/version/version.go`、`web/package.json`、`web/package-lock.json` 升 `1.47.4`；`docs/openapi.json` 重新生成（1.47.4，353 paths / 429 operations）；`docs/eval/golden-baseline.json` 刷新（13/13，version 1.47.4）。
- **编译与测试**：`gofmt`、`go vet ./...`、`go test ./... -count=1` 全过；`go test -race ./internal/appserver ./internal/safehttp ./internal/workspace` 与 `./internal/api` 支付/插件相关用例通过；前端 `npm run typecheck && npm run lint && npm run build`；文档站重建 15 页。
- **生产发布**：release `/opt/badseed-v2/releases/20270102-131550`（仅保留该 release 与 `latest` 链接），发布包 sha256 `ec605f79afb1984a1a93fdf97fc092ef2ca20d3333860689fd31f77893fe09ef`；`deploy/deploy.sh` 输出「文档服务已同步并通过健康检查」并成功上线 v1.47.4；生产 venv（Python 3.12.3）已安装 `mistune 3.4.0`，`/opt/badseed-v2/server.py` sha256 `d307b8d924334fbbb85e7b17b9e1e9e10edca9c644e117d4182710048851cb03` 与仓库 `docs_service/server.py` 一致；`GET http://127.0.0.1:4501/health` 返回 `{"ok":true,"service":"badseed-docs","parser":"mistune"}`，`POST /generate` 分别以 `kind=xlsx`、`kind=docx` 自检均 200：XLSX 为合法 ZIP（9 项）且 `xl/worksheets/sheet1.xml` 含标题/mistune 文本，DOCX 为合法 ZIP（17 项）且 `word/document.xml` 含标题文本；`badseed-cli`/`badseed-ops` 1.47.4；主备 `/api/health`（`bs.badhope.top`、`dev.badhope.top`）均 1.47.4（`ok=true`、`sandbox=bwrap`、`sandbox_strict=true`、`resources.available=true/backend=cgroup-v2`、`proxy.available=true/socat=true`）；线上 OpenAPI 1.47.4（353 paths / 429 operations）；四个服务 `badseed-v2`/`nginx`/`badseed-hk-tunnel`/`badseed-docs` 均 active；`badseed-ops db-audit` `ok=true`、`quick_check=ok`、外键违规 0、7 个索引存在且 7 条查询计划命中索引；备份 `badseed-20270102-040000.db.gz` 保留；近 5 分钟 `journalctl -p err` 无条目；公网入口 `assets/index-CAQbgg40.js` 200 `application/javascript`、`immutable`、CSP、`nosniff`，`assets/index-BwVWKsES.css` 与本地一致；匿名 Playwright 桌面 1440×900、移动 390×844 与 `/?login=1` 均 0 页面异常/控制台错误、0 失败资源、无横向溢出，截图 `/tmp/bs-online-v1474/`。
- **边界**：未改前端业务源码；未触碰 LightClaw ACE、其它实例、全局 Nginx/证书/DNS/入口 Envoy；未改生产业务数据；生产文档服务新增 `mistune==3.4.0` 依赖（通过部署脚本自动安装与校验）。
