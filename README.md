<div align="center">
  <img src="web/public/icon.svg" width="84" height="84" alt="Badseed logo" />
  <h1>Badseed</h1>
  <p><strong>把想法种下的个人 AI 工作台</strong><br/>对话、智能体工作区、资料库、自动化与教学工具，收进一个可自托管的单二进制服务。</p>
  <p>
    <a href="https://bs.badhope.top">在线体验</a> ·
    <a href="https://github.com/badhope/badseed">GitHub</a> ·
    <a href="https://gitee.com/badhope/badseed">Gitee</a> ·
    <a href="https://gitcode.com/badhope/badseed">GitCode</a> ·
    <a href="docs/RUNBOOK.zh-CN.md">运行手册</a>
  </p>
  <p><code>v1.48.0</code> · 完结维护版 · MIT · Go 1.26 + React 18 + SQLite</p>
</div>

Badseed 面向个人自托管与轻团队场景：前端是 React SPA / PWA，后端是单个 Go 二进制 + SQLite，模型、搜索、语音、邮件均可自带 Key 或接入平台通道。国内可用优先，界面全中文，部署只需一个可写数据目录。

## 核心能力

- **GPT / 豆包式对话**：大圆角单卡输入栏、常驻「+ / 深度思考 / 联网搜索 / 工作区」、多模型流式输出、附件与图片、联网检索、消息分支 / 回退 / 分享 / 导出，以及语音输入与低延迟实时语音。
- **智能体工作区**：多项目隔离、bwrap 严格沙箱、审批式工具调用、子智能体、任务快照与逐编辑回滚、Skills / 钩子 / Python 插件、Git 面板与改动复核。
- **代码理解与编辑器接入**：tree-sitter 增量代码索引、LSP 诊断 / 重构 / 格式化、`badseed-cli tui` 终端工作台、`badseed-cli acp`（Zed 等）、`badseed-cli app-server`、VSCode 扩展与 Go SDK。
- **资料、记忆与知识库**：资料 / 笔记 / 记忆统一 FTS5 检索，可选 BYOK embedding 混合检索，引用偏移、OCR、自动记忆提取与版本回收站。
- **自动化与扩展**：提醒、AI 简报、网页监控、RSS、工作流 DAG / 模板 / Webhook、站内通知与飞书 / 钉钉 / 企微 Webhook、Agent Plugins 1.0 专项市场、MCP 客户端与服务端。
- **教学与专项工具**：改试卷助手（题框、标准、复核、趋势、导出）、多模型对比、备课 / 讲评 / 错题 / 成绩分析工作流。
- **运维底座**：管理后台、OpenTelemetry / Prometheus、日志脱敏、备份演练与异地加密备份、计费退款与兑换码、API Token 作用域、OpenAPI 3.1 契约与完整测试。
- **多端交付**：响应式 Web / PWA、Windows WebView2 轻客户端、Docker Compose、systemd 一键安装、Nginx 模板与离线静态文档站。

## 架构

![Badseed 架构总览](docs/assets/architecture.svg)

一个 Go 进程负责 HTTP API、SSE、Agent Runtime、沙箱、自动化、计费等业务；独立的 Python 文档服务负责 docx / pptx / xlsx / pdf 生成与正文抽取（Markdown 使用 Mistune AST）；所有结构化数据落在 SQLite（WAL），文件与备份落在数据目录。详见 [docs/ARCHITECTURE.zh-CN.md](docs/ARCHITECTURE.zh-CN.md)。

## 界面预览

| 桌面首页 | 移动首页 |
| --- | --- |
| ![桌面首页](docs/assets/screenshots/home-desktop.png) | ![移动首页](docs/assets/screenshots/home-mobile.png) |
| 输入栏「+」能力菜单 | 设置 · 外观与无障碍 |
| ![能力菜单](docs/assets/screenshots/chat-more-menu.png) | ![设置页](docs/assets/screenshots/settings-desktop.png) |
| 任务中心 | 移动端任务详情 |
| ![任务中心](docs/assets/screenshots/tasks-desktop.png) | ![移动端任务详情](docs/assets/screenshots/task-detail-mobile.png) |
| 终端工作台 `badseed-cli tui` | Zed 中的 ACP 会话 |
| ![终端工作台](docs/assets/screenshots/cli-tui.png) | ![Zed ACP](docs/assets/screenshots/zed-acp.png) |

更多界面与接入说明见 [docs/ACP.zh-CN.md](docs/ACP.zh-CN.md)、[docs/DESIGN.zh-CN.md](docs/DESIGN.zh-CN.md) 与 [docs/DESKTOP-MOBILE-PWA.md](docs/DESKTOP-MOBILE-PWA.md)。

## 快速开始

### 本地运行

前置：Go 1.26+、Node.js 22+、gcc（tree-sitter CGO）、Python 3.12+（文档服务）、Linux 建议安装 `bubblewrap` 与 `socat`。

```bash
# 1. 前端
cd web && npm ci && npm run build && cd ..

# 2. 文档服务（可选，另开终端）
python3 -m venv .local/docs-venv
.local/docs-venv/bin/pip install -r docs_service/requirements.txt
HOST=127.0.0.1 PORT=4501 .local/docs-venv/bin/python docs_service/server.py

# 3. 后端（开发模式，数据写入 server/data）
cd server
export BS_SECRET="$(openssl rand -hex 32)"
export BS_DEV=1
go run ./cmd/badseed
# 打开 http://127.0.0.1:4400；管理后台：go run ./cmd/badseed promote you@example.com
```

### Docker Compose

```bash
cd deploy
cp .env.example .env
# 编辑 .env：至少设置 BS_SECRET（openssl rand -hex 32），按需填写模型 / 搜索 / 语音 / SMTP
docker compose --env-file .env up -d --build
```

服务默认只监听 `127.0.0.1:4400`，由外层 Nginx / Caddy 负责 HTTPS；`docs` 容器通过健康检查后主服务才启动。所有 `.env` 配置都会传入容器。

### systemd 一键安装

```bash
sudo bash deploy/install.sh systemd --domain example.com --with-nginx
# 仅构建离线静态文档站：
python3 deploy/build_docs_site.py --out docs-site --clean
```

脚本会构建前端与 Go 服务、安装 Python 文档服务独立 venv 与 `badseed-docs.service`、生成随机 `/etc/badseed-v2/badseed.env`、复制文档站并（可选）写入 Nginx 配置。自定义路径可用 `BADSEED_PREFIX` / `BADSEED_DATA_DIR`。

### Windows 桌面客户端

从 GitHub Releases 下载 `BadseedDesktop-windows-amd64.exe`（单 EXE，依赖系统 WebView2）；构建与校验见 [desktop/windows/README.md](desktop/windows/README.md)。

## 关键配置

完整配置说明见 [docs/RUNBOOK.zh-CN.md](docs/RUNBOOK.zh-CN.md) 与 [deploy/.env.example](deploy/.env.example)。

| 变量 | 说明 |
| --- | --- |
| `BS_SECRET` | 生产必填；随机长字符串，用于会话与敏感配置加密 |
| `BS_DEV` | 生产必须为 `0`；开发模式为 `1` |
| `BS_DATA_DIR` | 数据目录（SQLite、工作区、上传、日志、备份） |
| `BS_WEB_DIR` | 前端静态资源目录 |
| `BS_PUBLIC_URL` | 对外访问地址，用于邮件、回调和探测 |
| `BS_DOCS_URL` | 文档服务地址，默认 `http://127.0.0.1:4501` |
| `BS_UPSTREAM_*` / `BS_MODEL_*` | 可选平台模型通道；个人使用可直接在页面 BYOK |
| `BS_SMTP_*` / `BS_STT_*` / `BS_TTS_*` | 可选邮件与语音能力；不配置时由用户各自填写 |

## 项目结构

```text
server/          Go 服务端：api / store / workspace / agent / mcpclient / acp / TUI / CLI / ops
web/             React 18 + TypeScript + Vite 前端（含 PWA、8 张视觉回归基线）
docs_service/    Python 文档生成与抽取服务（Mistune AST + docx/pptx/xlsx/pdf）
deploy/          Dockerfile、Compose、systemd、Nginx、install.sh、deploy.sh、文档站脚本
desktop/windows/ Windows WebView2 轻客户端（独立版本线 v1.0.3）
extensions/      VSCode 扩展（app-server 客户端）与测试
examples/        ACP、app-server、Plugin Market 公开接入示例
docs/            运行手册、架构、设计、PRD、ACP、审计与 CHANGELOG
```

## 开发与测试

```bash
# 后端：vet + 单测/集成测试 + OpenAPI 漂移检查 + 黄金评测基线（13 场景）
cd server
go vet ./...
go run ./cmd/openapi -check
CGO_ENABLED=1 go test ./... -count=1
go run ./cmd/badseed-ops eval

# 前端
cd ../web
npm run lint -- --quiet && npm run typecheck && npm run build

# 文档服务与离线文档站
python3 docs_service/test_server.py
python3 deploy/build_docs_site.py --out docs-site --clean
```

CI 还会执行 `govulncheck`、`npm audit`、Go / npm CycloneDX SBOM，构建 server 与 docs 镜像，并验证文档服务测试与静态文档站。贡献约定见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 完结状态与边界

项目已完成 v1.48.0 全仓收口审计：修复构建 / 部署缺口（内嵌节假日数据入库、Docker 引擎与依赖版本、文档站随发布上线、systemd 文档服务安装），清理死代码、未使用导出、旧设计令牌、过期审计与对标计划文档，并更新运行手册与文档站。审计记录见 [docs/CLOSEOUT-AUDIT.zh-CN.md](docs/CLOSEOUT-AUDIT.zh-CN.md)，版本记录见 [docs/CHANGELOG.zh-CN.md](docs/CHANGELOG.zh-CN.md)，后续维护范围见 [docs/ROADMAP.zh-CN.md](docs/ROADMAP.zh-CN.md)。

明确边界：ACP 不代理 `fs.writeTextFile` 与 `terminal/*`，`logout` 未声明；macOS / Linux 以 PWA 为主，不维护原生壳；Windows 客户端与 VSCode 扩展未上架 Marketplace；不提供团队 RBAC、跨端 outbox 合并与独立计费账本；`isolate_tabs` 不是安全沙箱；生产部署依赖目标机的 systemd / Docker 环境与证书、域名配置。

## 安全与许可

- 不把 `.env`、数据库、备份、真实密钥、账号或服务器地址提交到公开仓库；漏洞披露见 [SECURITY.md](SECURITY.md)。
- 自托管生产请设置高强度 `BS_SECRET`、`BS_DEV=0`、反向代理 HTTPS，并启用 `BS_SANDBOX_STRICT=1`、`bubblewrap` 与定期备份演练。
- 项目使用 [MIT License](LICENSE)。内嵌中国法定节假日数据来自 [NateScarlet/holiday-cn](https://github.com/NateScarlet/holiday-cn)（MIT，见 `server/internal/workdays/data/LICENSE.holiday-cn`）。
