# Badseed 路线图

更新时间：2027-01-01

基线版本：`v1.47.4`

定位：轻量个人 AI 工作台；主线为 **维护收口、真实闭环验收、模块化与质量补强**，不堆叠重复壳层或多租户企业功能。

## 当前状态

- ZCode 全量对标计划（`docs/ZCODE-PARITY-PLAN.zh-CN.md`）全部复选框已清零；v1.43.0 完成全仓审计与清理（详见 `docs/MAINTENANCE-AUDIT.zh-CN.md`），v1.47.0 完成历史边界更正（移动远控配对持久化、VSCode 真实宿主、离线队列定位）。
- Codex 对标主线（`docs/CODEX-PARITY-PLAN.zh-CN.md`）已交付 CLI/TUI/ACP/app-server/OpenAPI；v1.47.0 收口剩余项：ACP `systemPrompt` append 模式、真实 SSH 长任务 + 移动端审批 E2E、VSCode 扩展真实宿主验收与 VSIX、部署脚本与离线文档站、黄金评测基线刷新。
- v1.47.1 完成服务器优化：每日备份改为本地 04:00 计划点 + 启动漏备补跑 + 失败每小时重试；Nginx `/assets/` 静态直出、安全头对齐 Go 端、`upstream` keepalive 复用，源机 443 路径静态资源 P95 1.881ms → 0.707ms；生产公网回源隧道落点切到 Nginx 回环 HTTP `127.0.0.1:4401`，公网静态资源实际经 Nginx 直出。
- v1.47.2 完成全仓开源替代审计：`gofeed` 替换 `watches.go` 与 `search.go` 两处手写 XML/RSS 解析并修复 Atom `<link href>` 读取；`excelize/v2` 替换花名册手写 OOXML 解析、`encoding/csv` 支持跨行引号；`Masterminds/semver/v3` 替换手写版本约束；`x/net/html` 替换预览 HTML 正则改写；`internal/shquote` 统一三处 shell 转义并复用 `mvdan.cc/sh/v3`。
- v1.47.4 保留项收口：`docs_service` 改用 Mistune AST 解析 Markdown 并随部署安装依赖；`appserver` 接入 `go.lsp.dev/jsonrpc2` 报文编解码并保留畸形 JSON 续跑；插件 ZIP 路径改用 `io/fs.ValidPath` 且修复顶层目录解包；`safehttp` 改用 `net/netip` 与集中保留网段表；`apply_patch` 强制 `Begin/End Patch`；易支付验签改常量时间比较。
- v1.47.3 复查补丁：代码审查 diff 解析改用 `go-gitdiff`（正确解析带空格路径、重命名/复制与行号）；`deploy.sh` 将 `docs_service/server.py` 纳入发布包、SHA256 校验、生产同步与 `badseed-docs` 重启/健康检查/失败恢复，修复生产 server.py 版本漂移（曾缺少 `.html` 正文抽取）。
- 剩余工作清单、逐项设计与验收结果见 `docs/REMAINING-WORK-PLAN.zh-CN.md`；交互式终端工作台截图保留在 `docs/assets/screenshots/cli-tui*.png`。

## 已完成里程碑（摘要）

- v1.44.0：自托管任务云（`local / worktree / remote`）、任务详情与移动端审批、确定性代码审查、13 场景真实仓库评测、TUI 进阶、生态示例。
- v1.45.0：ACP 会话管理（`list/delete/resume`）、`model/reasoning` 配置项、`fs.readTextFile` 读取代理、真实 Zed 冒烟。
- v1.46.0：GPT/豆包式对话首页与输入栏、侧栏分组、移动端 44px 触控与 `+` 能力菜单。
- v1.46.1：全仓缺陷清查、依赖升级（Vite 7 / esbuild / `pkg/sftp`）、手写 HTML 剥离/分享密码哈希/版本比较/diff 替换为成熟库、视觉回归基线冻结时钟。
- v1.47.1：服务器优化与每日备份调度修复（04:00 计划点、漏备立即补跑、失败每小时重试）、Nginx `/assets/` 静态直出与安全头对齐、upstream keepalive、公网回源隧道改接 Nginx 回环 HTTP 入口。
- v1.47.2：全仓开源替代（`gofeed` / `Masterminds/semver/v3` / 既有 `excelize/v2`、`x/net/html`、`mvdan.cc/sh/v3`），删除手写 RSS/Atom、XLSX OOXML、版本约束、预览 HTML 正则与重复 shell 转义实现，补对应回归测试并发布生产。
- v1.47.3：复查补丁（`go-gitdiff` 替换审查 diff 手写解析、`deploy.sh` 同源发布并同步/回滚 `docs_service/server.py`，生产文档服务 HTML 抽取实测恢复），发布生产。
- v1.47.4：保留项收口（Mistune Markdown AST、jsonrpc2 编解码、ZIP 路径标准校验、net/netip SSRF、apply_patch 边界、易支付常量时间验签），发布生产。
- v1.47.0：教学场景工作流模板、移动远控配对 SQLite 持久化、ACP `systemPrompt` append、真实 SSH 长任务 + 移动端审批 E2E（修复文件内容空白裁剪缺陷）、VSCode 真实宿主验收与 VSIX、systemd/Docker/文档站部署脚本。

## 后续方向

1. **维护与质量**：保持全量 Go/前端/移动 E2E 与安全扫描绿灯；新增接口同时补测试与 OpenAPI。
2. **体验一致性**：以 `docs/DESIGN.zh-CN.md` 的 ZCode Neutral 为唯一视觉基线，桌面与移动统一触控与无障碍标准。
3. **智能体可靠性**：继续补真实远程/沙箱/审批闭环与失败恢复测试，不伪造“看起来完成”的状态。

## 明确不做

- 团队成员模型、细粒度 RBAC、多租户企业云与计费平台堆叠（保留会话只读分享，可选密码与有效期）。
- 跨端 outbox 合并或把 Git 当图床/素材库/备份盘。
- macOS / Linux 原生桌面壳（TUI + PWA 已覆盖），ACP 客户端 `terminal/*` 与 `fs.writeTextFile` 代理（工具仍在服务端沙箱执行）。
- 不把评测写成营销数字，不用静态截图代替真实终端/浏览器测试。

历史版本与发布实收见 `docs/CHANGELOG.zh-CN.md`。
