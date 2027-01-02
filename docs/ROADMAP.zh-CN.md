# Badseed 路线图

更新时间：2027-01-02

当前版本：`v1.48.0`（完结维护版）

## 状态

Badseed 的主线功能已经完成并进入**维护模式**：后续只做安全修复、真实缺陷修复、依赖升级、文档勘误与必要的兼容性维护；不再追加重复壳层、多租户企业功能或与个人 AI 工作台定位无关的大模块。

## 已完成主线（概要）

- **核心底座**：Go 单二进制 + SQLite/React SPA，多模型对话、SSE、上下文压缩、资料库 / 笔记 / 记忆与 BYOK 模型。
- **智能体与工作区**：多项目隔离、bwrap 严格沙箱、审批 / 先规划模式、子智能体、代码索引、LSP、Git 面板、快照与逐编辑回滚、Skills / 钩子 / Python 插件。
- **自动化与生态**：工作流 DAG、模板、Webhook、提醒 / 监控 / RSS、MCP 客户端与服务端、Agent Plugins 1.0 专项市场。
- **教学与交付**：改试卷助手、多模型对比、教学场景工作流、Windows WebView2 客户端、PWA、移动远控。
- **客户端与协议**：`badseed-cli`、TUI、ACP（`session/*` 会话管理、配置项、`systemPrompt` append）、app-server、VSCode 扩展、Go SDK、OpenAPI 3.1。
- **工程与运维**：观察性与告警、备份演练、资金与退款、管理后台、Docker Compose、systemd 安装、Nginx 模板、离线文档站、黄金评测 13 场景与 CI（含文档服务 / 文档站测试）。
- **完结收口（v1.48.0）**：构建 / 部署缺口修复、死代码与旧内容清理、文档和架构图更新、三端同步与生产验收。详见 [CLOSEOUT-AUDIT.zh-CN.md](CLOSEOUT-AUDIT.zh-CN.md) 与 [CHANGELOG.zh-CN.md](CHANGELOG.zh-CN.md)。

## 维护原则

1. 安全漏洞、数据损坏、构建 / 部署失败优先修复，并补可复现测试。
2. 依赖升级以通过全部测试与 CI 为准，不为了追新引入破坏性大版本。
3. 继续优先复用成熟开源库与标准协议，避免重新手写解析器、协议栈与通用算法。
4. 公开仓库只保留 `main` 与三端同步（GitHub / Gitee / GitCode）；密钥、备份、运维记录与私有配置不进公开仓。
5. 文档跟随代码同步更新，不保留过期审计、失效脚本或版本化旧截图文件名。

## 明确边界

- ACP 不代理客户端 `fs.writeTextFile` 与 `terminal/*`；`logout` 未声明 API 认证能力（返回 `-32601`）。
- macOS / Linux 以可安装 PWA 为主，不维护原生 Electron/Tauri 壳；Windows 保留 WebView2 轻客户端。
- VSCode 扩展与 Windows 客户端未上架 Marketplace / 应用商店，通过 VSIX / GitHub Releases 分发。
- 不提供团队 RBAC、跨端 outbox 合并、独立钱包账本（余额统一为 `users.balance_micro` + `balance_ledger`）。
- 浏览器 `isolate_tabs` 仅是标签页隔离/审计能力，不是安全沙箱；命令与插件执行边界由 `bwrap`、工作区权限与严格沙箱配置承担。
- 生产部署依赖目标机的 systemd / Docker、Nginx 与证书 / 域名配置；部署脚本不内置真实服务器地址或密钥。
