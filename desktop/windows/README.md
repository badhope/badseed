# Badseed Desktop（Windows）

Badseed 的 Windows 轻客户端：**一个约 8 MB 的单 EXE**，使用系统自带的 Microsoft Edge WebView2 加载你的 Badseed 实例。它不是第二套前端，也不复制业务逻辑——登录态、对话、工作区、资料库、自动化与更新全部复用现有 Badseed 服务端。

- 当前版本：`v1.0.3`
- 支持系统：Windows 10 / 11 x64
- 运行依赖：Microsoft Edge WebView2 Runtime（Windows 11 通常已内置；缺失时客户端会提示并给出微软官方下载入口）
- 开源许可：与仓库一致（MIT）

![Badseed Desktop 本地连接页](docs/connect.png)

## 特性

- **连接自托管实例**：首启显示 Nocturne Seed 风格的本地连接页；默认 `https://bs.badhope.top`，可填写任意官方或自建地址（支持子路径与局域网 `http://`）。连接前请求 `/api/health`，确认对方确实是 Badseed 并显示服务版本。
- **启动预检与离线回退**：已有服务器时启动先做 5 秒带超时的健康检查；不可达时不落入 WebView2 空白错误页，而是回到本地连接页并显示原因（拒绝连接/超时/域名解析失败/HTTPS 证书异常/代理失败等中文可行动提示），可直接重试或更换地址。
- **多服务器与最近连接**：自动保存最近 6 个服务器地址；托盘菜单「最近服务器」以 `host + path` 紧凑显示并标记当前站点 ✓，点击当前服务器直接唤出窗口，切换其他服务器前会确认，避免误丢当前页面未保存内容；WebView2 登录态按站点保存在本机。
- **托盘常驻**：关闭按钮默认收进系统托盘，不退出；右键托盘菜单可显示主窗口、切换服务器、在浏览器打开、开关功能、检查更新、查看「关于」（版本/提交/WebView2/数据目录）与退出。Explorer 重启后自动恢复托盘图标。
- **全局快捷键**：`Ctrl+Alt+B` 在窗口位于前台时隐藏、在其他程序遮挡或最小化时前置唤出，可在托盘菜单关闭或重新启用（若被其他程序占用会明确提示）。
- **桌面通知**：复用当前站点的 `/api/notifications` 读取未读数（向桌面端查询站点根地址，兼容 `https://example.com/badseed` 这类子路径部署）；宿主每 30 秒主动触发页面轮询，绕过隐藏窗口的后台定时器节流；有新通知时弹出托盘气泡并更新托盘提示，不读取、不展示通知正文。退出登录或会话失效后清空托盘未读数；可在托盘菜单关闭。
- **窗口记忆与单实例**：保存窗口位置、大小、最大化状态；窗口客户区最小约 720×480（低于则回到 760×540 外框），保存的小窗口重启后保持尺寸；多显示器变化时自动避免窗口跑到屏幕外；重复启动会授权前置并唤醒已有窗口；显式 AppUserModelID 改善任务栏分组。
- **开机自启**：托盘菜单可开启 / 关闭，写入当前用户 `Run` 注册表项并以最小化到托盘方式启动（无需管理员权限）。若自启早于网络就绪而离线，稍后打开窗口时会自动重试一次连接。
- **站内 / 站外链接处理**：站外 `http(s)` 与 `mailto:` / `tel:` 链接交给系统默认浏览器（包括 Ctrl/⌘/Shift 点击与中键点击）；同源链接（文件下载、大图、预览、打印页）保留在 WebView2 内，共享登录态并支持默认弹窗。
- **检查更新**：托盘菜单或启动 6 秒后静默查询 GitHub Releases 的 `desktop-v*` 正式版本；发现新版本可打开下载页（不静默替换 EXE）。遇到 GitHub API 403 限流会给出友好提示。
- **本机数据位置**：
  - 配置：`%APPDATA%\Badseed Desktop\config.json`
  - WebView2 用户数据（Cookie / 缓存）：`%LOCALAPPDATA%\Badseed Desktop\WebView2`
  - 图标缓存：`%LOCALAPPDATA%\Badseed Desktop\badseed.ico`

## 下载与使用

从 GitHub Release [`desktop-v1.0.3`](https://github.com/badhope/badseed/releases/tag/desktop-v1.0.3) 下载：

- [`BadseedDesktop-windows-amd64.exe`](https://github.com/badhope/badseed/releases/download/desktop-v1.0.3/BadseedDesktop-windows-amd64.exe)（9,011,712 字节，SHA-256 `1e4a50e21c1e831ba24e08ac7cc6bb4af8b27ced942c1ad0616e9a76023210df`）
- [`BadseedDesktop-windows-amd64.exe.sha256`](https://github.com/badhope/badseed/releases/download/desktop-v1.0.3/BadseedDesktop-windows-amd64.exe.sha256)

PowerShell 校验：

```powershell
Get-FileHash .\BadseedDesktop-windows-amd64.exe -Algorithm SHA256
Get-Content .\BadseedDesktop-windows-amd64.exe.sha256
```

双击 EXE 即可，不需要安装器：

1. 首次打开展示连接页，确认服务器地址（默认官方站），点击「测试并连接 →」。
2. 在 WebView2 内登录 Badseed（登录态持久化，下次直接进入）。
3. 关闭窗口默认收进托盘；按 `Ctrl+Alt+B` 或点托盘图标重新显示；右键托盘图标选择「退出 Badseed Desktop」彻底退出。
4. 若上次连接的服务器暂时不可达，会回到连接页并显示具体错误；检查网络后重新点击「测试并连接 →」，或从托盘菜单切换服务器。
5. 如未检测到 WebView2 Runtime，客户端会弹窗说明并提供微软官方下载入口。

> EXE 未做商业代码签名，Windows SmartScreen 可能提示「更多信息 → 仍要运行」。请以 Release 中的 SHA-256 为准。企业分发可自行签名。

## 自检与诊断

```powershell
# 写入本机自检报告（版本、路径、WebView2 Runtime 版本等），不打开窗口
.\BadseedDesktop-windows-amd64.exe --self-check .\selfcheck.json

# 自动跑完整连接链路（本地假 Badseed 服务 → 连接页 → /api/health → 跳转 → 桥接回调 → 退出）
.\BadseedDesktop-windows-amd64.exe --ui-smoke .\ui-smoke.json

# 查看版本
.\BadseedDesktop-windows-amd64.exe --version
```

`--ui-smoke` 用于 CI 在真实 Windows + WebView2 环境验证窗口创建、WebView2 初始化、最小化启动的离线回退（上次服务器不可达 → 连接页错误提示 → 宿主模拟用户打开窗口触发自动重试）、本地连接页 `window.badseedConnect` 绑定、`/badseed` 子路径上的 HTTP 健康检查与页面跳转、JS 回调桥接，不会访问外网或写入真实用户配置。

## 构建

要求：Go 1.23+、[`rsrc`](https://github.com/akavel/rsrc)（构建脚本会自动安装 `v0.10.2`）。Windows 下打开 PowerShell：

```powershell
cd desktop\windows
.\build.ps1
```

Linux / macOS / WSL / Git Bash 可交叉编译：

```bash
cd desktop/windows
./build.sh
```

产物：`dist/BadseedDesktop-windows-amd64.exe`（约 8 MB，`-H=windowsgui`，已嵌入图标与 DPI / 长路径 manifest）及 `.sha256`。

- 使用纯 Go 的 [`github.com/jchv/go-webview2`](https://github.com/jchv/go-webview2) 绑定系统 WebView2，`CGO_ENABLED=0` 交叉编译即可，无需 Electron / Chromium / Rust。
- Win32 托盘、全局热键、窗口位置、注册表自启通过 `golang.org/x/sys/windows` 与系统 DLL 调用实现。
- 图标与清单源文件在 `assets/`；生成资源 `cmd/badseed-desktop/rsrc_windows_amd64.syso` 与 `dist/` 不入库。

### 代码结构

| 路径 | 说明 |
|---|---|
| `cmd/badseed-desktop/` | Windows 入口（非 Windows 为提示 stub） |
| `internal/desktop/` | 平台无关核心：配置读写、地址规范化、`/api/health` 探测、更新检查、连接页模板、Win32 结构体布局断言；可直接在 Linux/Windows `go test` |
| `internal/winclient/` | WebView2 窗口、托盘菜单、全局热键、窗口子类化、JS 桥接、未读轮询脚本、通知气泡、开机自启、自检与 UI 冒烟 |
| `assets/` | `badseed.ico`、`app.manifest` 与内嵌 Go 包 |
| `VERSION` | 桌面端独立语义化版本，当前 `1.0.3` |

## 测试

```bash
cd desktop/windows
go test ./internal/desktop -count=1
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
```

GitHub Actions 的 `Windows Desktop` 工作流会在 `windows-latest` 上构建 EXE、运行 `--self-check` 并执行 `--ui-smoke`。v1.0.3 已在 `windows-latest` 实测通过（run 52145832740，1m18s）：WebView2 Runtime `158.0.4370.61`，`--ui-smoke` 以最小化启动，完整走通「上次服务器不可达 → 本地连接页错误提示（离线回退）→ 宿主模拟托盘打开窗口触发自动重试 → `/badseed` 子路径 `badseedConnect` 桥接 → `/badseed/api/health` 探测 → 跳转 `/badseed/` → 注入脚本与未读通知桥接 → 退出」，且窗口句柄、托盘图标注册、`Ctrl+Alt+B` 热键注册、配置与最近服务器落盘、严格 CSP 下的未读通知桥接、`offline_fallback`、`offline_error_seen` 与 `auto_retry` 均为 `true`。

发布用 EXE 直接取自该次 CI 构建产物，下载回读 SHA-256 与 Release `.sha256` 一致。

## 安全边界

- 未写协议时，本机与内网地址补 `http://`，其余补 `https://`；也允许显式填写的 `http://` 自建地址。拒绝 URL 中的账号密码、查询串与片段；站外链接只通过系统默认程序打开 `http(s)` / `mailto:` / `tel:`，不执行任意协议。
- 不保存账号密码；Cookie / 登录态由 WebView2 用户数据目录管理。配置保存为 `0600`（Windows 当前用户目录）。
- 未实现静默自替换更新；检查更新只查询公开 GitHub Releases 并由用户确认打开下载页。
- 同源弹窗（如预览、打印页）由 WebView2 默认弹窗承载，共享当前环境与登录态；如遇到权限提示（麦克风等）由 WebView2 处理。
- 当前只发布 x64（amd64）；原生 ARM64 / Linux / macOS 客户端不在 v1.0.3 范围内。

## 更新日志

- **v1.0.3**（2026-12-28）：网络错误中文可行动提示（拒绝连接/超时/域名解析/证书/代理/网络不可达/连接重置等，不再直接展示 Windows 原始 dial/connectex 错误）；托盘新增「关于 Badseed Desktop…」显示版本、提交、WebView2 Runtime、配置/数据目录与默认站点；窗口标题使用紧凑 `host + path` 标签；`--ui-smoke` 改为最小化启动并模拟用户打开窗口，在真实 Windows 上强制验证「离线回退错误可见 → 自动重试 → `/badseed` 子路径连接」，新增 `offline_error_seen`、`auto_retry` 报告字段并断言。CI 实测 WebView2 `158.0.4370.61` 全绿。
- **v1.0.2**（2026-12-28）：子路径部署与窗口/托盘细节修复。`/api/notifications` 不再硬编码根路径，改为向桌面端查询站点根地址，`https://example.com/badseed` 子路径部署可正确读取未读；宿主每 30 秒主动触发页面轮询，避免隐藏窗口后台定时器节流导致通知延迟；窗口客户区最小约 720×480（钳制到 760×540 外框，最大化不干预），位置记忆阈值同步统一；`--minimized` 自启离线后，用户打开窗口会自动重试一次连接；托盘最近服务器当前项加 ✓、点击当前服务器直接唤出窗口、长地址压缩显示；`--ui-smoke` 改走 `/badseed` 子路径并断言跳转 URL。CI 实测 WebView2 `158.0.4370.61`，离线回退、子路径连接、托盘、热键与未读桥接全通过。
- **v1.0.1**（2026-12-28）：细节打磨与异常恢复。修复 `Ctrl+Alt+B` 在窗口被其他程序遮挡时误隐藏（现为前置唤出）；新增启动 5 秒健康预检与离线回退到连接页并显示原因；切换服务器/最近服务器前确认防丢未保存内容；连接页增加初始错误态、浏览器打开失败反馈、键盘焦点样式、44px 最近服务器点击高度、WCAG AA 对比度、减少动效偏好与页脚排版收紧；退出登录/会话失效时清空托盘未读数；Ctrl/⌘/Shift 与中键点击站外链接同样交给系统浏览器；单实例授权前置已有窗口并设置 AppUserModelID；GitHub API 403 限流友好提示；构建脚本优先复用 GOPATH 下 `rsrc`；`--ui-smoke` 增加离线回退实测。CI 实测 WebView2 `158.0.4370.61`，`offline_fallback`、托盘、热键、未读桥接与配置落盘全通过。
- **v1.0.0**（2026-12-27）：首个 Windows 轻客户端。单 EXE + 系统 WebView2；连接页与 `/api/health` 校验、最近服务器、托盘菜单与关闭到托盘、`Ctrl+Alt+B` 全局热键、未读托盘气泡通知、窗口位置记忆与单实例、开机自启、站外链接系统浏览器打开、更新检查、`--self-check` / `--ui-smoke` 自检与 Windows CI。