# Badseed v1.48.0 完结收口审计

审计日期：2027-01-02
适用版本：v1.48.0（完结维护版）
范围：仓库全部受跟踪代码、配置、部署脚本、CI、Docker、文档与素材；本地工具链验证与生产上线核验。

## 1. 结论

v1.48.0 是一次**只修缺陷、清残留、补部署、对齐文档**的收口版本，不新增产品功能，也不改变既有 HTTP / ACP / App Server 协议契约。收口后仓库可以干净 clone 构建，生产主站与离线文档站随同一次 `deploy/deploy.sh` 发布。

## 2. 修复的真实缺陷

| 问题 | 影响 | 修复 |
| --- | --- | --- |
| `server/internal/workdays/data/*.json` 被 `.gitignore` 的 `data/` 忽略且未入库，但 `workdays.go` 使用 `//go:embed data/*.json` | 干净 clone / CI 构建直接失败 | `.gitignore` 放行 `server/internal/workdays/data/` 及子文件，并将 2025 / 2026 节假日数据、来源与 MIT 许可证入库 |
| `Dockerfile.server` 使用 `golang:1.26.10-alpine`，与 `go.mod` 的 `go 1.26.12` 漂移 | 镜像构建依赖旧工具链 | 固定为 `golang:1.26.12-alpine@sha256:4d2cf55d…` 摘要 |
| `Dockerfile.docs` 只手工安装 5 个包且缺少 Mistune，与生产 venv 漂移 | 容器内文档服务缺解析器 / 版本不一致 | 改为 `COPY requirements.txt` + `pip install -r`，锁 `mistune==3.4.0`、`python-docx==1.2.0`、`python-pptx==1.0.2`、`openpyxl==3.1.5`、`reportlab==5.1.3`、`pymupdf==2.2`；`server.py` 改用 `import pymupdf` |
| 文档站未随 `deploy.sh` 发布，生产无 `/opt/badseed-v2/docs-site`，Nginx 无 `/docs/` 路由 | `https://<域名>/docs/` 落到 SPA `index.html`，离线文档站实际不可用 | `deploy.sh` 构建并打包 `docs-site/`，校验、替换、回滚均覆盖文档站；`nginx.badseed.conf` 的 443 与 4401 两个 server 块都加入 `/docs/` 静态 alias |
| `deploy/rollback.sh` 依赖 `latest/prev.tgz`，而 `deploy.sh` 成功后即删除该文件 | 回滚脚本必然失效 | 删除脚本，RUNBOOK 改为“检出上一版本重新执行 `deploy.sh`”，并保留发布失败时的自动回滚 |
| `install.sh systemd` 不安装文档服务，unit 写死路径 | 一键安装在自定义目录 / 无文档服务时不可用 | 新增 `deploy/badseed-docs.service`，安装 `server.py` / requirements / venv，渲染实际前缀与数据目录，同时启用两个服务并生成 `BS_DOCS_URL` |
| Docker Compose 只透传少数环境变量 | `.env.example` 中大部分配置在容器内被忽略 | 改为 `env_file: .env` + 必要项显式覆盖，docs 增加 healthcheck，`badseed` 等待 docs 健康后启动；补根 `.dockerignore` |
| CI 未覆盖文档服务 / 文档站；Windows 桌面工作流写死 Go 1.23 | 文档回归无自动检查，桌面构建工具链过期 | `ci.yml` 新增 `docs` job（锁版本依赖、文档服务 8 项测试、文档站构建）；桌面工作流改用 `go-version-file` |
| VSCode 扩展 `initialize` 的 `clientInfo.version` 硬编码 `0.1.0` | 与实际扩展版本 0.2.0 不一致 | 改为读取 `package.json` 的 `EXTENSION_VERSION` |

## 3. 清理的旧代码与残留

- **Go 死代码**：删除 `codeindex.SupportedLanguages`、`lsp.Client.Stderr`、`observability.LogHandle.Writer`、`observability.SpanIDFromContext`、`router.Intent`、`search.SearchCached` 及不再被读取的 `search.Configure` 全局状态 / `applySearchRuntime` 调用（搜索统一走按用户配置的显式入口）。
- **前端死代码**：删除未引用 Hook `useMediaQuery.ts`、未使用工具 `fmtDate`；去掉仅内部使用的导出（`api.ts`、`BrowserPanel.tsx`、`ExternalAgentImport.tsx`、`keymap.ts`、`ux.ts`、`realtimeVoice.ts`、`views/agent/fileTree.ts`、`views/examGrader/model.ts`）；保留被 `index.html` / Service Worker 直接引用的 `public` 脚本不删。
- **旧主题残留**：从 `web/src/styles/tokens.css` 删除 15 个全站无引用的旧令牌定义（`--lime*`、`--ember`、`--forest`、`--paper*`、`--radius`、`--shadow-paper`）；管理后台 `.spark` 类名改为 `.brand-mark`。
- **失效脚本**：删除 `deploy/rollback.sh`。
- **旧文档**：删除 `docs/INFRA_AUDIT_zh-CN.md`、`docs/MAINTENANCE-AUDIT.zh-CN.md`、`docs/CODEX-PARITY-PLAN.zh-CN.md`、`docs/ZCODE-PARITY-PLAN.zh-CN.md`、`docs/REMAINING-WORK-PLAN.zh-CN.md`；其有效结论已并入本文件、`ROADMAP` 与 `RUNBOOK`。
- **素材命名**：`chat-more-menu-v1.46.0.png` → `chat-more-menu.png`，`zed-acp-v1.45.0.png` → `zed-acp.png`，同步更新文档引用。
- **示例修正**：`examples/app-server/minimal-client.mjs` 顶部去掉不实的“列出会话”说明。

## 4. 更新清单

- **版本号统一为 1.48.0**：`server/internal/version/version.go`、`web/package.json`、`web/package-lock.json`、重新生成的 `docs/openapi.json` 与 `docs/eval/golden-baseline.json`。
- **部署**：`deploy/deploy.sh`、`deploy/install.sh`、`deploy/nginx.badseed.conf`、`deploy/docker-compose.yml`、`deploy/.env.example`、`deploy/Dockerfile.server`、`deploy/Dockerfile.docs`、新增 `deploy/badseed-docs.service` 与 `.dockerignore`。
- **文档**：重写 `README.md` 为精简品牌首页；重写 `docs/ROADMAP.zh-CN.md` 为完结维护版；重绘中性色 `docs/assets/architecture.svg`；更新 `docs/PRD.zh-CN.md`、`docs/RUNBOOK.zh-CN.md`、`docs/ARCHITECTURE.zh-CN.md`、`docs/DESIGN.zh-CN.md`、`docs/ACP.zh-CN.md`、`docs/ACCESSIBILITY-AUDIT.zh-CN.md`、`docs/DESKTOP-MOBILE-PWA.md`、`docs/CHANGELOG.zh-CN.md`、`CONTRIBUTING.md`、`examples/acp/README.md`、`extensions/vscode/README.md`、`desktop/windows/README.md`。
- **离线文档站**：`deploy/build_docs_site.py` 固定生成 11 页（首页、运行手册、本审计、ACP、桌面/移动/PWA、设计、架构、PRD、路线图、无障碍、变更记录）。

## 5. 验证记录

本地验证（2027-01-02）：

- `gofmt`、`go vet ./...` 通过；`go run ./cmd/openapi -check` 通过（1.48.0，429 条路由）。
- `CGO_ENABLED=1 go test ./... -count=1` 全部通过。
- `go run ./cmd/badseed-ops eval -update-baseline` 通过，基线更新为 1.48.0，13/13（9 个基础场景 + 4 个真实仓库任务）。
- `npm run typecheck`、`npm run lint -- --quiet`、`npm run build` 通过。
- `python3 docs_service/test_server.py`：8 项全部通过。
- `python3 deploy/build_docs_site.py --out docs-site --clean`：11 页构建成功。
- `bash -n deploy/*.sh`、`node --check` 扩展与示例脚本通过；CI YAML 可解析。
生产发布后核验（2027-01-02）：

- `/api/health`、Nginx 回源 `/api/health` 与公网 `https://bs.badhope.top/api/health` 均返回 `1.48.0`，`sandbox=bwrap`、`sandbox_strict=true`、`resources.available=true`；`badseed-v2`、`badseed-docs`、`nginx` 三个服务均 active。
- `/docs/` 返回真正的离线文档站 `index.html`（标题「文档首页 · Badseed 文档」），`/docs/closeout.html` 可访问，缺失文档页返回 404；发布包与发布目录 `SHA256SUMS` 全部校验通过（在部署目录执行 `sha256sum -c releases/latest/SHA256SUMS`）。
- `/api/openapi.json` 为 `1.48.0 / 353 paths`；文档服务 `/health` 返回 `{"ok":true,"service":"badseed-docs","parser":"mistune"}`。
- 生产数据库 `quick_check=ok`（用户 / 会话 / 消息表均正常读取）；`badseed-ops backup-drill` 解密校验最新备份通过，`badseed-ops db-audit` 索引与查询计划检查通过。
- 匿名真实浏览器验收：桌面 1440×900 首页、移动 390×844 首页、`/?login=1` 登录卡及文档站桌面页均为 HTTP 200、无横向溢出；生产 `web/index.html` 与本地构建 SHA-256 一致。

## 6. 明确边界

- 本版本为完结维护版：不再规划新功能或新的大型重构，路线图见 `docs/ROADMAP.zh-CN.md`。
- 不恢复到已被替换的手写实现：Markdown 解析用 Mistune AST，JSON-RPC 用 `go.lsp.dev/jsonrpc2`，RSS / Atom 用 `gofeed`，版本比较用 `semver/v3`，补丁 diff 用 `go-gitdiff`，文档格式解析用 python-docx / python-pptx / openpyxl / pymupdf，均保留既有回归测试。
- ACP 不代理 `fs.writeTextFile`、`terminal/*`，`logout` 未声明能力；详见 `docs/ACP.zh-CN.md`。
- 文档服务依赖以 `docs_service/requirements.txt` 锁定的版本为准；本地系统 Python 版本差异不影响容器 / CI / 生产 venv。
- 生产 Nginx 仅调整本应用的 `badseed.conf`，不修改全局 Nginx、证书、DNS 或其它实例；具体环境地址、密钥与账号不进入公开仓库。
