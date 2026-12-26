# 前端冒烟回归（仓库内）

```bash
# 只跑公开页面（任意环境可运行）
python3 e2e/smoke.py

# 跑登录后的桌面 + 移动端主链路（不要把密码写进仓库）
BS_BASE_URL=https://bs.badhope.top \
BS_E2E_EMAIL=你的测试账号 \
BS_E2E_PASSWORD=测试账号密码 \
python3 e2e/smoke.py
```

或通过 npm：

```bash
npm run test:e2e
```

本地一键全链路（推荐，无需真实模型与线上账号）：

```bash
cd web && npm run test:e2e:local
```

它会启动 `e2e/mock_upstream.py`（OpenAI 兼容假上游）与临时数据目录的 Badseed，自动创建临时账号并种入测试资料、工作区产物、一条已完成的智能体任务和对话会话，再完整运行 `smoke.py` 的桌面、移动与横屏链路（当前 175 项检查，含 390px 连续旅程：侧栏切资料库→查看资料正文→笔记分区→工具页远程工作区→回对话），结束后清理临时数据；加 `-- --keep` 可保留日志，`-- --build` 会先构建前端。

视觉基线可直接在本地种子环境复现（不依赖线上账号）：

```bash
cd web && python3 e2e/local_e2e.py --visual --skip-smoke          # 对比已有 8 张基线（不覆盖）
cd web && python3 e2e/local_e2e.py --visual-update --skip-smoke   # 重拍 8 张基线并立即对比
```

环境变量：

- `BS_BASE_URL`：默认 `http://127.0.0.1:4400`
- `BS_E2E_EMAIL` / `BS_E2E_PASSWORD`：留空时只跑公开页面
- `BS_E2E_SCREENSHOT_DIR`：设置后保存关键截图
- `CHROMIUM_PATH`：默认 `/usr/local/bin/chromium`（存在则使用）

覆盖：公开页标题与运行时错误；登录表单；`/` 聚焦输入框；`Ctrl+K` 历史抽屉与 Esc；资料库 / 笔记 / 工具导航与标题（含 `/tools?tab=compare` 深链选中多模型对比）；设置页三档自动路由与模型来源文案、自动化通知中心筛选、工作区、任务中心、改试卷页可达及成绩趋势展开；任务中心概览/筛选 URL 同步；390px 主页面（含多模型对比、通知页）标题、横向溢出与 ≥44px 触控目标；移动端侧栏焦点圈闭与 Esc 收起；390px 连续旅程（侧栏切页、查看资料正文、笔记分区、远程工作区页签、回对话）。

# 视觉回归基线

基线由本地假模型种子环境生成，推荐用上面的 `local_e2e.py --visual --skip-smoke` / `--visual-update --skip-smoke` 对比与更新；也可以对指定环境（如 `dev.badhope.top` 测试账号）直接跑 `visual.py`：

```bash
# 对比 e2e/visual-baseline/ 中的 8 张基线（桌面 4 + 移动 4）
BS_BASE_URL=https://dev.badhope.top BS_E2E_EMAIL=... BS_E2E_PASSWORD=... npm run test:visual

# 确认是预期 UI 改动后更新基线
BS_BASE_URL=https://dev.badhope.top BS_E2E_EMAIL=... BS_E2E_PASSWORD=... npm run visual:update
```

注意：基线图片与种子数据内容相关；跨环境直接对比时，若页面数据不同会自然产生差异，请优先使用 `local_e2e.py` 的种子模式。

- 基线：`e2e/visual-baseline/`（`manifest.json` 记录视口、选择器与图片 sha256）
- 像素容差 `BS_VISUAL_PIXEL_TOLERANCE` 默认 18；差异占比阈值 `BS_VISUAL_MAX_DIFF_RATIO` 默认 0.0015（0.15%）
- 对比失败时差异图写入 `BS_VISUAL_DIFF_DIR`（默认 `/tmp/badseed-visual-diff/`），红色区域即回归位置
- 截图前会等待骨架屏退场、关闭动画、隐藏 toast/离线条，并把版本号文本替换为 `vX.Y.Z`，避免发版号导致误报
远程工作区浏览器验收可用 `cd server && go run ./cmd/badseed-sshtest -root /tmp/remote-demo -user deploy -password badseed-test` 启动仅监听 `127.0.0.1` 的假 SSH/SFTP/PTY 服务器（仅用于本地开发/E2E，不连接外网）；它支持密码/公钥认证、SFTP、exec、PTY/window-change 与 loopback `direct-tcpip` 端口转发，启动后会输出指纹、端口等信息。验收 Docker/WSL 运行环境时可把临时 bin 目录放到该进程的 `PATH` 前面，用只转发 `docker exec` / `wsl.exe -d ... -- sh -lc` 的假包装脚本驱动，不会调用真实 Docker 或 WSL。
