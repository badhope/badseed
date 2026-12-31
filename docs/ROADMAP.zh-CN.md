# Badseed 路线图

更新时间：2026-12-31
基线版本：`v1.43.0`
定位：轻量个人 AI 工作台；近期主线为 **维护收口、旧内容清理、模块化与质量补强**，不再堆叠重复壳层。

## 当前状态

- ZCode 全量对标计划（`docs/ZCODE-PARITY-PLAN.zh-CN.md`）全部复选框已清零，v1.43.0 完成全仓审计与清理（详见 `docs/MAINTENANCE-AUDIT.zh-CN.md`）。
- Codex 对标主线（`docs/CODEX-PARITY-PLAN.zh-CN.md`）已交付 CLI/TUI/ACP/app-server/OpenAPI；剩余方向按该文档的后续阶段推进。
- 交互式终端工作台截图保留在 `docs/assets/screenshots/cli-tui*.png`。

## 后续方向

1. **维护与质量**：继续补关键接口回归测试（导入、远控、浏览器审计、Git 高级操作）、清理旧样式与死代码、保持大组件可拆分。
2. **体验一致性**：以 `docs/DESIGN.zh-CN.md` 的 ZCode Neutral 为唯一视觉基线，后台/分享/打印/客户端连接页共用中性色令牌。
3. **智能体可靠性**：子智能体预算联动、真实浏览器回放与审计、移动远控从配对扩展为更完整的跨端会话接管。
4. **客户端**：VSCode 扩展壳已有假服务端协议测试，后续在真实 VSCode 环境验收并评估上架；Windows 桌面连接页已改为中性主题。

历史版本与发布实收见 `docs/CHANGELOG.zh-CN.md`，不再在路线图中堆积过时计划。
