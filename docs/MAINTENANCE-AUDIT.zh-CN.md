# v1.43.0 维护审计：完成情况核查、缺陷修复、清理与模块化

审计时间：2026-12-31
基线：`v1.42.0`（`7d62823`，ZCode 计划复选框已清零）
范围：`server/`、`web/src` 与样式、`extensions/vscode/`、`desktop/windows/`、`docs/` 与 README。

## 1. 结论

计划书本身已无未完成项，但「计划勾完」不等于「代码与资产都干净」。本轮按真实代码逐块检查，确认并修复以下真实问题：

| # | 类型 | 发现 | 处理 |
| --- | --- | --- | --- |
| 1 | 后端缺陷 | `agent_import.go` 用 `workspace.Read(root,"AGENTS.md",4,1<<20)` 追加导入，把第 3 个参数当起始行号，导致从第 4 行开始读且可能被行数上限截断，已有内容会丢失 | 改为 `os.Stat + os.ReadFile` 读取完整文件；超过 4MB 返回 413 且不覆盖；新增 `sanitizeImportSource`（≤40 字、仅字母数字与 `._- `、防 HTML 注释闭合/换行注入）和 `validImportSkillName`（禁止路径分隔符、隐藏目录、超长名称） |
| 2 | 测试缺口 | 移动远控配对为内存状态机但没有回归测试 | 新增 `remote_pairing_test.go`，覆盖发起/查询/审批/拒绝、跨账号隔离、过期与重复审批 |
| 3 | 扩展质量 | VSCode 扩展把 JSON-RPC 客户端与 VSCode 壳混在 `extension.js`，没有可运行测试 | 拆出 `client.js`（`AppServerClient`），新增 `test/fake-app-server.js` 与 `test/client.test.js`，覆盖 initialize/ping/session.create/task.create/subscribe/审批/done/close |
| 4 | 能力缺口 | 图片标注仅在资料库可用，对话待发送图片不能标注 | `ImageAnnotator` 抽出统一绘制并新增 `persist`/`onSaved`；Chat 附件 chip 增加「标注」入口，保存后回填待发送图片（不写资料库、不覆盖原图） |
| 5 | 交互缺口 | 自定义快捷键实际只有 3 个动作，设置与工作区未接入 | `keymap.ts` 扩为 6 个动作（命令面板/新对话/聚焦输入/切换侧栏/打开设置/打开工作区），`App.tsx` 全局接线并排除输入法与公开只读页，命令面板快捷键帮助改为动态渲染 |
| 6 | 旧命名/旧壳 | 对话/工作区仍保留「种子线」命名与组件 | 删除 `SeedLine.tsx`，新增中性的 `ContextBar.tsx`（`ContextBar/ContextStat/ContextAction`，`.context-bar/.context-chip`，存储键改 `bs_*_context_open`）并同步 Chat/Agent/样式/E2E |
| 7 | 旧视觉残留 | `admin.html` 仍内嵌整套 Nocturne CSS；`public_notice.go`、`workspace_preview_doc.go`、`web.go`、`security.go`、`compare.go`、`exam_answersheet.go`、`exam_archive.go`、`exam_extras.go`、Windows 连接页、终端组件、移动/远程终端样式仍硬编码旧墨绿/暖米/嫩芽绿 | 全部替换为中性色（`#FAFAFA/#FFFFFF/#171717/#6B6B6B` 与中性深色终端 `#0A0A0A/#FAFAFA`）；Windows 连接页保留 44px 触控高度与可访问性断言，更新 `connectpage_test.go` |
| 8 | 大组件 | `Agent.tsx` 3460 行，文件树/Git 图/工作树/子智能体弹窗与主文件耦合 | 拆为 `views/agent/fileTree.ts`、`GitGraphPanel.tsx`、`WorktreePanel.tsx`、`SubagentModal.tsx`，主文件降至约 3359 行 |
| 9 | 过时文档/资产 | README 仍链接已删除/过期的 `DEV_PLAN`、`FRONTEND_STRATEGY`、`badseed-v2-opencode-mindmap.html`；README/PRD/ROADMAP/DESIGN/RUNBOOK 仍描述旧主题与旧版本；7MB 旧 Nocturne 截图与 `connect.png` 仍在仓库 | 删除过时文档、旧截图与旧截图模型；重写 `DESIGN`、`ROADMAP`、`RUNBOOK` 适用说明、`PRD` 视觉与近期能力、README 预览/导航；VSCode/桌面 README 同步 |

## 2. 修改地图

- 后端：`server/internal/api/{agent_import.go,agent_import_test.go,remote_pairing_test.go,admin.html,public_notice.go,workspace_preview_doc.go,web.go,security.go,compare.go,exam_answersheet.go,exam_archive.go,exam_extras.go}`。
- 前端：`web/src/components/{ContextBar.tsx,ImageAnnotator.tsx,PtyTerminal.tsx,Brand.tsx}`、`web/src/views/Chat.tsx`、`web/src/views/Agent.tsx` 与 `web/src/views/agent/*`、`web/src/{App.tsx,keymap.ts,ux.ts}`、`web/src/components/CommandPalette.tsx`、`web/src/styles/{chat.css,views.css,mobile.css,remote.css,tokens.css,zcode.css}`、`web/e2e/smoke.py`。
- 扩展：`extensions/vscode/{client.js,extension.js,package.json,test/*,README.md}`。
- 桌面：`desktop/windows/internal/desktop/{connectpage.go,connectpage_test.go}`、`desktop/windows/README.md`。
- 文档：`README.md`、`docs/{DESIGN.zh-CN.md,ROADMAP.zh-CN.md,PRD.zh-CN.md,RUNBOOK.zh-CN.md,CHANGELOG.zh-CN.md,ZCODE-PARITY-PLAN.zh-CN.md}`，删除 `docs/{DEV_PLAN_zh-CN.md,FRONTEND_STRATEGY_zh-CN.md,badseed-v2-opencode-mindmap.html}` 与旧截图。

## 3. 验证记录

- 后端：`go test ./...` 全过（含新增导入/远控测试）；`go vet ./...` 通过；`go run ./cmd/openapi` 与 `go run ./cmd/openapi -check` 通过（1.43.0，425 条路由）。
- 桌面：`go test ./internal/desktop/...` 通过；`GOOS=windows GOARCH=amd64 go build ./...` 通过。
- 前端：`npm run typecheck`、`npm run lint`（0 warning）、`npm run build` 通过。
- VSCode 扩展：`node --check extension.js`、`node --check client.js`、`npm test`（1/1）通过。
- 浏览器与线上发布实收见 `docs/CHANGELOG.zh-CN.md` 的 v1.43.0 与 `docs/ZCODE-PARITY-PLAN.zh-CN.md` 第 8 节。

## 4. 未改动边界

- 本轮不新增业务路由，不改变认证/计费/沙箱/远控协议；OpenAPI 仅版本号变化。
- VSCode 扩展仍只有假服务端协议测试，未上架市场、未在真实 VSCode 内实机走完整流程。
- Windows 桌面本轮仅改连接页视觉与测试，未重新发布桌面 EXE。
- 旧版历史记录保留在 CHANGELOG 中，不在 README/设计/路线图中继续引用。
