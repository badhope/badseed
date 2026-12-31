# Agent Plugins 1.0 目录源示例

[`catalog.json`](catalog.json) 演示 `GET /api/plugin-market` 读取的目录结构。实际使用前把 `download_url`、`checksum` 与 `permissions` 改成你自己的真实值；校验格式是 `sha256:<64位十六进制>`。

本地调试可在设置里把目录 JSON 放到 `.badseed/plugin-market.json`（参考 `docs/RUNBOOK.zh-CN.md`），插件包使用标准 `plugin.json` + `SKILL.md`（可选 `mcp.json` 与脚本），安装时平台会校验 ZIP 路径、权限并展示二次确认。示例里的占位地址不要用于生产。
