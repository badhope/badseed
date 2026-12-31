# Badseed 公开接入示例

这里只依赖公开标准协议与官方 CLI/SDK，不放私有协议或私有 UI DSL：

- [`acp/`](acp/)：把 `badseed-cli acp` 配进支持 Agent Client Protocol 的编辑器（如 Zed）。
- [`app-server/`](app-server/)：用标准换行分隔 JSON-RPC 客户端驱动 `badseed-cli app-server`。
- [`plugin-market/`](plugin-market/)：Agent Plugins 1.0 目录源示例与本地验证方式。

详细协议说明见 [`docs/ACP.zh-CN.md`](../docs/ACP.zh-CN.md) 与 [`docs/PRD.zh-CN.md`](../docs/PRD.zh-CN.md)。
