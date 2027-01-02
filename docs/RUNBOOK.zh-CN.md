# Badseed 运行手册（部署 · 升级 · 回滚 · 备份恢复 · 模型 · 插件 · 排查）

适用版本：`v1.48.0`（完结维护版；ZCode Neutral 中性主题，浅色 `#FAFAFA` 默认 + 中性深色，支持舒适/紧凑密度与减少动效）。本手册只写公开、可复现的操作；真实域名、服务器地址、密钥与账号一律放在你自己的私有环境或密钥管理器中，不进仓库。设计与收口记录见 `docs/DESIGN.zh-CN.md` 与 `docs/CLOSEOUT-AUDIT.zh-CN.md`。

## 1. 30 分钟本地启动与跑通测试

前置：Go 1.26+、Node.js 22+、gcc（tree-sitter 的 CGO 依赖）、python3（文档抽取与插件运行时）；Linux 建议安装 `bubblewrap`，没有时会降级为无沙箱执行（生产必须开启严格沙箱）。

```bash
git clone https://github.com/badhope/badseed.git
cd badseed

# 1. 前端
cd web
npm ci
npm run build
cd ..

# 2. 启动后端（开发模式，数据写入 server/data）
cd server
export BS_SECRET="$(openssl rand -hex 32)"
export BS_DEV=1
go run ./cmd/badseed
# 浏览器打开 http://127.0.0.1:4400
```

首次使用：

1. 站点注册或登录；需要管理后台时，在 `server/` 目录执行 `go run ./cmd/badseed promote you@example.com`。
2. 进入「设置 → 模型与能力」添加你的 OpenAI 兼容模型（/v1 地址、API Key、模型名），点击「能力自检」确认模型可用。
3. 进入工作区发起一个任务，验证文件读写、命令执行、任务事件流。

跑通测试（约 1 分钟）：

```bash
# 后端全量：vet + OpenAPI 漂移检查 + 单测/集成测试 + 黄金评测基线
cd server
go vet ./...
go run ./cmd/openapi -check
CGO_ENABLED=1 go test ./... -count=1
go run ./cmd/badseed-ops eval          # 13 个确定性黄金场景（9 基础 + 4 真实仓库任务）+ 基线比较

# 前端
cd ../web
npm run lint -- --quiet
npm run typecheck
npm run build

# 文档服务与离线文档站
cd ..
python3 docs_service/test_server.py
python3 deploy/build_docs_site.py --out docs-site --clean
```

> CI（`.github/workflows/ci.yml`）还会执行 `govulncheck`、`npm audit --omit=dev --audit-level=high`、生成 Go / npm CycloneDX SBOM、验证文档服务测试与静态文档站，并构建 server 与 docs 两个 Docker 镜像。依赖更新由 `.github/dependabot.yml` 每周检查。

## 2. 部署与升级

生产推荐：Linux + systemd + Nginx/Caddy 反向代理；数据目录建议独立磁盘并纳入备份。

```bash
# 发布机（需要免密 SSH 到目标服务器）
DEPLOY_HOST=root@your-server DEPLOY_DIR=/opt/badseed-v2 bash deploy/deploy.sh
```

`deploy/deploy.sh` 的流程：

1. 构建前端（`npm run build`）、离线文档站（`deploy/build_docs_site.py`）与三个 Linux 静态二进制：`badseed`、`badseed-cli`、`badseed-ops`。
2. 生成发布包并输出 SHA-256；包内附带 `SHA256SUMS`（三个二进制 + 前端入口 + 文档站入口 + 文档服务代码/依赖）以及 `web/`、`docs-site/`、`docs_service/`。远端解包前校验 `bsv2pkg.tgz.sha256` 与 `SHA256SUMS`，校验失败立即停止；上线完成后在发布目录按实际安装路径生成 `SHA256SUMS`，可在部署目录执行 `sha256sum -c releases/latest/SHA256SUMS` 复核。
3. 保存当前版本 `prev.tgz`（含二进制、前端与文档站）用于自动回滚，替换二进制、前端资源与文档站；历史带哈希的静态资源保留 45 天（最多 1200 个文件）。
4. 写入 systemd drop-in：`BS_SANDBOX_STRICT=1` 与 cgroup v2 `Delegate=yes`，重启 `badseed-v2`。
5. 健康检查：`/api/health` 必须返回期望版本号、`sandbox=bwrap`、`resources.available=true`；失败则自动恢复 `prev.tgz` 并重启。
6. 若已安装 `badseed-docs.service`，同步 `server.py` 与锁版本依赖（`docs_service/requirements.txt`）并验证 `:4501/health`，失败恢复旧 `server.py`。
7. 成功后把 `$DEPLOY_DIR/releases/<时间戳>/SHA256SUMS` 留存，清理其他旧发布目录与临时回滚包。

首次部署可用 `sudo bash deploy/install.sh systemd --domain <你的域名> --with-nginx` 一次完成：创建运行用户、安装 `bubblewrap`/`socat`/Python venv、部署 `badseed-v2.service` 与 `badseed-docs.service`、生成随机 `/etc/badseed-v2/badseed.env`、构建并复制离线文档站；也可按需手工准备这些步骤。`playwright-mcp` 与 Chromium 为浏览器工具可选依赖。

Nginx 参考 `deploy/nginx.badseed.conf`：`/assets/` 由 Nginx 直接从 `/opt/badseed-v2/web` 读盘（存在的哈希资源 200 `immutable`、缺失资源 404 `no-store`，并带与 Go 端一致的 CSP 等安全头），`/docs/` 从 `/opt/badseed-v2/docs-site` 提供离线文档站，`upstream badseed_app` 开启 `keepalive 32` 复用连接；若部署目录或静态目录不同，需同步修改模板中的 `root`/`alias` 路径（`install.sh` 会自动替换部署前缀）。

模板同时包含监听 `127.0.0.1:4401` 的回环 HTTP 入口，供外部 TLS 边缘（或反向 SSH 回源隧道）接入：边缘终止 TLS 后把 `Host` 与 `X-Forwarded-*` 头透传进来，Nginx 统一处理静态 `/assets/`、`/docs/` 文档站并把其余请求反代到 Go `127.0.0.1:4400`（SSE 不缓冲、WebSocket 升级参数与 443 入口一致）。如果站点经由回源隧道暴露到公网，隧道本地落点应指向 `127.0.0.1:4401` 而不是 Go 的 `4400`，否则公网请求会绕过 Nginx 静态层；切换前先在源机用 `curl -H "Host: <域名>" http://127.0.0.1:4401/api/health`、`/docs/` 与静态资源响应头确认，并保留原隧道单元备份以便回退。

### 手动回滚

`deploy.sh` 上线成功后会清理 `prev.tgz` 并只保留最新发布目录，因此不再提供会失效的独立回滚脚本。人工回滚请在发布机检出上一个已验证的提交或标签后重新执行发布：

```bash
# 在仓库中切换到上一个已验证版本，再重新发布
git checkout <上一个标签或提交>
DEPLOY_HOST=root@your-server DEPLOY_DIR=/opt/badseed-v2 bash deploy/deploy.sh
curl -fsS http://127.0.0.1:4400/api/health
```

发布失败但尚未清理 `prev.tgz` 时，`deploy.sh` 会先自动恢复上一版二进制、前端与文档站。人工回滚只替换程序、前端、文档站与文档服务，不动 `data/` 与数据库；若新版本包含迁移，旧二进制通常可读取新增列/表（SQLite 迁移均为增量 `ALTER TABLE ADD COLUMN` / `CREATE TABLE IF NOT EXISTS`），但仍建议回滚前先手动备份一次数据库。

## 3. 备份、恢复与演练

### 自动备份与保留

- 每日本地时间 04:00 执行自动备份：服务启动约 45 秒后检查最近一次应完成的 04:00 计划点——最新备份早于该时间点则立即补备，否则等到下一个 04:00；成功后睡到再下一个 04:00，失败每小时重试。备份内容为 `VACUUM INTO` 一致性快照 + gzip，目录 `data/backups/`，只保留最近 14 份（`store.PruneBackups`）。
- 每次备份后自动用 `store.VerifyBackupFile` 做 gzip 解压、`integrity_check`、`quick_check`、外键检查、核心表与抽样读取校验；失败会记录告警/日志。
- 每日自动执行 `backup-drill`（启动约 4 分钟后首次，之后每 24 小时）：校验最新备份、执行 AES-256-GCM 加密→解密回环并比较 SHA-256、清理超过 14 份的旧备份。配置了「外部服务 → 异地备份」口令时用真实异地口令验证，否则用临时口令验证算法链路。失败写入 `alert_events` 并通知管理员；可通过 `POST /api/admin/backups/drill` 手动触发，`GET /api/admin/backups` 查看最近结果。

### 手动演练（人工复核）

```bash
# 1) 演练最新备份
badseed-ops backup-drill --dir /opt/badseed-v2/data/backups

# 2) 指定某份备份
badseed-ops backup-drill --file /opt/badseed-v2/data/backups/badseed-YYYYMMDD-HHMMSS.db.gz

# 3) 校验通过标志：ok=true，foreign_key_violations=0，tables/users/messages 非零
```

### 异地加密备份解密

异地备份由「外部服务 → 异地备份」WebDAV 配置上传，文件名 `<备份名>.enc`（AES-256-GCM，口令来自该服务配置）：

```bash
./badseed decrypt /path/to/badseed-YYYYMMDD-HHMMSS.db.gz.enc '<异地备份口令>' /tmp/restored.db.gz
badseed-ops backup-drill --file /tmp/restored.db.gz
```

### 人工恢复步骤（请在维护窗口执行）

1. 停止服务：`systemctl stop badseed-v2`，确认没有残留进程。
2. 备份当前数据库与 data 目录（即使当前库已损坏）：`cp -a data data.before-restore.$(date +%s)`。
3. 校验要恢复的备份：`badseed-ops backup-drill --file <备份文件>` 必须 `ok=true`。
4. 解压到临时目录并替换 `data/badseed.db`；同时删除 `badseed.db-wal`、`badseed.db-shm`（旧 WAL 会让恢复结果不一致）。
5. 可选：`badseed-ops db-audit --db data/badseed.db` 检查索引与核心查询计划。
6. 启动 `systemctl start badseed-v2`，检查 `/api/health`、管理后台概览、最近任务与文件下载。
7. 保留备份与旧库至少 7 天再清理。

## 4. 模型配置

- **BYOK（推荐）**：设置 → 模型与能力 → 添加模型来源，填写 OpenAI 兼容地址（通常以 `/v1` 结尾）、API Key、模型 ID；可设为文本/看图/embedding 用途。Key 按账号加密保存，页面只显示尾号，不写入日志。
- **平台渠道（可选）**：环境变量 `BS_UPSTREAM_BASE` / `BS_UPSTREAM_KEY`，并在设置里配置平台通道与价目表；`BS_BUILTIN_MODELS=on` 才启用内置模型列表，默认 off（纯 BYOK）。
- **健康与故障转移**：模型调用失败会写入模型健康/冷却；自动选择会绕开已确认额度耗尽/鉴权失败的通道。管理后台「模型通道」「调用日志」可查看用量与错误；日常排查看「可观测」里的模型错误率与平均耗时。
- **语音 / 搜索 / OCR**：设置页按能力分别配置；搜索默认免费必应兜底，也可配 SearXNG、博查等；OCR 走视觉模型。

## 5. 插件与技能开发

采用 Agent Plugins 1.0 标准包（ZIP）：

```text
my-plugin/
├─ plugin.json          # name, version, title, description, compatible_version, permissions, config_schema...
├─ skills/
│  └─ my-skill/SKILL.md # YAML frontmatter: name, description；正文为技能说明
└─ mcp.json             # 可选：{"mcpServers":{"server":{"type":"stdio|streamable-http|sse", ...}}}
```

- `permissions` 可选值：`mcp`、`network`、`files`、`scripts`；首次安装/升级权限变化时接口返回 409，需带 `confirm_permissions=true` 再次请求。
- `config_schema` 为标准 JSON Schema object，设置页自动渲染表单；`mcp.json` 中可用 `${config.key}` / `${CONFIG_KEY}` 占位符读取配置；`${PLUGIN_ROOT}`、`${PLUGIN_DATA}` 自动展开。
- 远程目录：`.badseed/plugin-market.json` 配置目录源，条目支持 `sha256:` checksum 与可选 Ed25519 签名；默认只允许公网地址并走 `safehttp`，本地调试可设 `BS_PLUGIN_MARKET_ALLOW_PRIVATE=1`（仅建议临时使用）。
- stdio MCP 命令在工作区 bwrap 沙箱内运行，只获得最小环境变量；远程 MCP 使用 streamable-http / sse 并支持自定义 headers。
- 工作区技能也可直接放到 `<工作区>/skills/<name>/SKILL.md`，或用 `POST /api/skills/import` 导入；项目级同名技能覆盖全局。
- 调试：管理后台 → 可观测 / 任务事件可看 MCP 初始化失败原因；`mcp__<server>__<tool>` 工具名超过 64 字符会被截断/替换非法字符，请保持短名。

## 6. 可观测性、日志与告警

### 指标（Prometheus）

- 端点：`GET /metrics`，需要管理员权限：`Authorization: Bearer <管理员 API 令牌>`（或管理员登录 Cookie）。建议仅在内网/监控网段抓取。
- 核心指标：
  - `badseed_http_requests_total{method,route,status}`、`badseed_http_request_duration_seconds{method,route}`、`badseed_http_in_flight`
  - `badseed_sse_connections{stream}`、`badseed_sse_connections_total{stream}`
  - `badseed_agent_tasks_total{status,model}`、`badseed_agent_task_duration_seconds{status,model}`
  - `badseed_model_requests_total{provider,model,status}`、`badseed_model_duration_seconds{provider,model}`、`badseed_model_ttft_seconds{model}`
  - `badseed_agent_tool_calls_total{tool,status}`、`badseed_agent_tool_duration_seconds{tool}`
  - `badseed_backup_last_success_timestamp_seconds`、`badseed_backup_failures_total`、`badseed_probe_up{target}`、`badseed_probe_failures_total{target}`
  - Go 运行时与进程指标（`go_*`、`process_*`）
- Prometheus 抓取示例（令牌放在抓取配置或 secret 中，不要提交到仓库）：

```yaml
scrape_configs:
  - job_name: badseed
    metrics_path: /metrics
    static_configs:
      - targets: ["127.0.0.1:4400"]
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/badseed-token
```

### 链路追踪（OpenTelemetry）

- 使用 OpenTelemetry Go SDK，进程内保存最近 4000 条 span（重启清空），无需外部 collector 即可在管理后台排查；HTTP 响应带 `X-Trace-Id`。
- trace 贯穿：HTTP 请求 → 智能体任务（`agent.task`）→ 模型调用（`agentComplete`/`completeNative`/流式与一次性补全）→ 工具调用（`agent.tool.<name>`）→ SSE 任务流；任务创建时把请求 trace id 持久化到 `agent_tasks.trace_id`，重启后仍可按任务关联。
- 管理后台 → 「可观测」：实时指标卡、分钟级请求/错误趋势、慢请求与 5xx 列表（可点击「查链路」）、最近 trace、按 `trace_id` 或 `task_id` 查询 span 树、外部探测与告警历史、客户端错误/Web Vitals。
- 任务 JSON 带 `trace_id`；失败任务可复制 trace id 到「可观测 → 链路追踪」定位到具体模型/工具耗时与错误。

### 结构化日志与持久化

- 服务器模式启动后统一输出 JSON 行日志（标准库 `log/slog`，原有 `log.Printf` 自动桥接），同时写 stdout 与 `<数据目录>/logs/badseed.jsonl`（10MB 滚动，保留 5 份）。
- 自动脱敏：`Authorization`、`token`/`api_key`/`password`/`secret`/`cookie` 等字段值、`bsk_*`、`sk-*`、`Bearer` 令牌、URL 中的 `t=`/`token=` 查询参数统一替换为 `[REDACTED]`。
- 慢请求阈值默认 800ms（`BS_SLOW_REQUEST_MS`）：慢请求与 5xx 同时追加到 `<数据目录>/logs/slow-requests.jsonl`（5MB 滚动保留 3 份）并输出 `slow_request` / `http_request_failed` 结构化日志；前端上报的 `js_error` / `api_error` 落 `<数据目录>/logs/client-events.jsonl`。
- 日志排查常用命令：`jq 'select(.trace_id=="<id>")' data/logs/badseed.jsonl`、`jq 'select(.msg=="slow_request")' data/logs/badseed.jsonl`。

### 外部探测与告警

- 环境变量 `BS_ALERT_PROBE_URLS`（逗号分隔，可写主入口、备用入口/隧道健康地址；不写路径时自动补 `/api/health`），或 `BS_TUNNEL_URL` / `BS_PUBLIC_URL` 兜底。每 `BS_HEALTH_PROBE_INTERVAL_SEC`（默认 300 秒）探测一次，同时检查备份是否存在、是否超过 `BS_BACKUP_MAX_AGE_HOURS`（默认 30 小时）且可恢复校验通过。
- 状态变化（正常→异常、异常→恢复）以及持续失败超过 `BS_ALERT_COOLDOWN_SEC`（默认 1800 秒）时，写入 `alert_events` 并通过现有通知渠道（站内通知 / Webhook / Web Push / 邮件，邮件需配置 SMTP）通知管理员（`BS_ALERT_EMAIL` 指定管理员邮箱，否则取首个管理员）。
- 管理后台「可观测」可点「立即探测」手动触发，`POST /api/admin/observability/probe-now` 等价；`POST /api/admin/backups/drill` 手动执行备份演练。
- 建议监控：`badseed_probe_up == 0`、`badseed_backup_last_success_timestamp_seconds` 超过 36 小时、任务/模型错误率骤升、`badseed_sse_connections` 长时间为 0（若预期有活跃流）。

### 上传配额与孤儿清理

- 单用户配额由 `BS_FILE_QUOTA_MB` 控制（默认 1024MB），单文件上限 `BS_MAX_UPLOAD_MB`（默认 20MB）。
- 每日自动清理超过 `BS_UPLOAD_RETENTION_DAYS`（默认 30 天，设为 0 关闭）且**未被任何聊天消息、知识库索引、试卷、记忆引用**的上传文件；单次最多 500 个。二进制/图片等未进入知识索引且无业务引用的旧文件会被清理。
- 管理接口 `POST /api/admin/uploads/cleanup`（管理员）：默认 `dry_run=true` 只预览，传 `{"retention_days":30,"dry_run":false}` 才真正删除；`GET /api/files` 返回当前配额、保留天数与最近清理结果。

## 7. 黄金评测（Agent Eval）

- 用例：9 个基础场景 `file_modify`、`apply_patch`、`grep`、`bash_policy`、`browser_click`（stdin MCP 模拟浏览器点击）、`tool_approval`（确认模式+审批放行）、`workflow`、`memory_retrieval`、`fault_recovery`，加 4 个真实仓库任务基准 `repo_bugfix`、`repo_add_test`、`repo_split_file`、`repo_rename_symbol`（修复 bug / 补测试 / 拆分文件 / 跨文件重命名）；全部通过真实 HTTP API 与任务引擎执行，脚本化模型只负责给出确定性回复，不绕过任何工具/审批/工作流代码。
- 基线：`docs/eval/golden-baseline.json` 记录通过率（13/13）、工具成功率（含策略拒绝与故意读取失败的 2 个预期失败调用）、平均轮数与失败原因分布；`go test ./internal/agenteval` 会运行并比较基线，CI 每次 push/PR 自动执行。
- 更新基线（确认是有意变更后）：`cd server && UPDATE_GOLDEN_BASELINE=1 go test ./internal/agenteval -run TestGoldenEvalBaseline -count=1`，再提交 `docs/eval/golden-baseline.json`。
- 命令行：`badseed-ops eval`（确定性 + 基线比较，失败退出码 1）；`badseed-ops eval -update-baseline` 更新基线；`badseed-ops eval -real -base-url https://your-upstream/v1 -api-key "$KEY" -model your-model` 用真实上游模型跑轻量回归（file_modify / apply_patch / grep / memory_retrieval / fault_recovery 5 项，临时数据目录，不碰生产数据；也可通过 `BS_EVAL_BASE_URL` / `BS_EVAL_API_KEY` / `BS_EVAL_MODEL` 提供）。

## 8. 常见故障排查

| 现象 | 排查与处理 |
| --- | --- |
| 启动报 `生产模式必须设置高强度 BS_SECRET` | 设置随机 32 字节以上 `BS_SECRET`，不要用默认值 |
| `/api/health` 版本正确但命令全被拒绝 | 检查 `sandbox=bwrap` 与 `BS_SANDBOX_STRICT=1`；安装 `bubblewrap`（Debian/Ubuntu：`apt-get install bubblewrap`）并确认服务用户可访问 `/dev`、数据目录 |
| 管理员接口 403「当前 IP 不在管理员白名单内」 | 管理后台「站点与反馈」里配置管理员 IP 白名单，或在受信网络/反代后访问并传入真实客户端 IP |
| 模型调用全部失败 | 设置 → 能力自检；核对地址（通常以 `/v1` 结尾）、Key 额度/权限、模型 ID；查看「可观测」模型错误率与最近 trace 的 `model.*` span 错误信息 |
| 工作流卡在等待确认 | 自动化 → 工作流运行详情点击确认；或 `POST /api/workflow-runs/{id}/approve` |
| 智能体任务长时间 running / waiting | 查看任务事件与「可观测 → 链路追踪」；重启后任务会从断点恢复，断点损坏会标为 error 并保留工作区 |
| 慢请求/错误找不到原因 | 响应头 `X-Trace-Id` → 管理后台「可观测 → 链路追踪」；或 `jq 'select(.trace_id=="...")' data/logs/badseed.jsonl` |
| 备份探测告警 | `ls data/backups`、`badseed-ops backup-drill` 人工核验；检查磁盘空间与 `BS_BACKUP_MAX_AGE_HOURS`；查看 `alert_events` 与 `logs/badseed.jsonl` |
| 备份演练失败 | 看 `GET /api/admin/backups` 的 `drill.last.error`；确认最新 `.db.gz` 完整、磁盘可写、异地备份口令可用；必要时手动跑 `badseed-ops backup-drill` |
| SQLite `database is locked` / 写入超时 | 确认只运行一个 badseed 实例；检查磁盘与 WAL 目录权限；`badseed-ops db-audit --db data/badseed.db` 检查热点查询计划 |
| 上传空间不足 | 检查 `GET /api/files` 的 `used_bytes/quota_bytes`；删除不需要文件或调整 `BS_FILE_QUOTA_MB`；预览清理 `POST /api/admin/uploads/cleanup` |
| MCP / 插件安装失败 | 管理后台「可观测」与任务事件里看 MCP 初始化错误；本地 stdio 命令需在沙箱内可执行；远程 MCP 地址必须是公网 https，本地调试用 `BS_PLUGIN_MARKET_ALLOW_PRIVATE=1` 仅限目录源 |
| 前端构建/CI 失败 | 本地跑 `npm run lint -- --quiet`、`npm run typecheck`、`npm run build`；Go 侧 `CGO_ENABLED=1 go test ./... -count=1`、`go run ./cmd/openapi -check`；CI 还有 `govulncheck` 与 `npm audit` |
| 发布包校验失败 | 重新执行 `deploy/deploy.sh`；远端 `/tmp/bsv2pkg.tgz.sha256` 与包不一致说明传输损坏；旧版本仍在 `releases/` 中可手动回滚 |

## 9. 发版检查清单

- [ ] 版本号同步：`server/internal/version/version.go`、`web/package.json`、`web/package-lock.json`、`docs/openapi.json`、`docs/eval/golden-baseline.json`。
- [ ] `go vet ./...`、`go run ./cmd/openapi -check`、`CGO_ENABLED=1 go test ./... -count=1` 全部通过。
- [ ] `go run ./cmd/badseed-ops eval` 通过（13/13）且基线无意外回退。
- [ ] `npm run lint -- --quiet`、`npm run typecheck`、`npm run build` 通过。
- [ ] `python3 docs_service/test_server.py` 与 `python3 deploy/build_docs_site.py --out docs-site --clean` 通过。
- [ ] `docs/CHANGELOG.zh-CN.md`、`README.md`、路线图与 PRD 已更新；公开文档不含密钥、真实服务器/邮箱/私有仓信息。
- [ ] `DEPLOY_HOST=... bash deploy/deploy.sh` 成功并保留 `SHA256SUMS`；`docs-site/` 已上线且 `/docs/` 不是 SPA 回退页。
- [ ] 线上 `/api/health` 版本、沙箱状态与文档服务 `/health`（Mistune）正确；`/metrics` 鉴权抓取有数据；管理后台「可观测」可看趋势与 trace；备份演练有记录。
- [ ] 三端同步（GitHub / Gitee / GitCode）仅 `main`，无凭据/临时数据进入提交。
