# 参与 Badseed

感谢你愿意改进 Badseed。这个项目优先保证**可运行、可验证、可维护**，比起大而全的改动，我们更欢迎边界清晰、带测试和说明的小步提交。

## 开始之前

1. 先搜索 Issue，避免重复实现；较大的功能 / 架构调整请先开 Issue 对齐目标与验收方式。
2. 本地跑通构建与测试（见 [README](README.md#开发与测试)）。
3. 不把真实 `.env`、数据库、备份、账号、SMTP / API Key、服务器地址写进代码、文档或截图。

## 提交规范

- 分支建议：`feat/xxx`、`fix/xxx`、`docs/xxx`。
- 提交信息简洁说明「改了什么 / 为什么」，避免只写 `update`。
- 一个 PR 只做一件事；UI 改动请附桌面与 390px 移动端截图。
- 后端改动需补对应单元测试；涉及接口 / 配置 / 数据迁移时同步更新文档与 `.env.example`。

## 本地检查清单

```bash
cd server && gofmt -w . && go vet ./... && CGO_ENABLED=1 go test ./... -count=1
cd ../web && npm run lint -- --quiet && npm run typecheck && npm run build
python3 docs_service/test_server.py
python3 deploy/build_docs_site.py --out docs-site --clean
# 可选：启动服务后跑端到端
python3 web/e2e/smoke.py
```

## 设计约定

- 界面遵循 ZCode Neutral 中性主题：浅色 `#FAFAFA` 画布、白色卡片、10% 透明细边与低圆角，搭配中性深色主题；避免蓝紫渐变、玻璃拟态堆叠与旧版暖纸 / 墨绿装饰。具体令牌与组件见 `docs/DESIGN.zh-CN.md`。
- 移动端优先保证触控命中区、滚动容器与安全区，不能把桌面布局简单压缩。
- 新能力优先复用标准协议与成熟库（MCP、OpenAPI 风格、标准 Web API），不要在已有标准的地方自造协议。
- 报错必须说明真实原因与可执行的下一步，不用统一的「网络错误」掩盖问题。
- 不保留无用的旧兼容层、死路由与废弃文件；升级时直接清理并更新文档。

## 报告问题

使用 Issue 模板提供复现步骤、期望结果、实际结果、浏览器 / 设备信息与相关日志（先脱敏）。安全问题请走 [SECURITY.md](SECURITY.md)。
