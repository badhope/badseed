# 跨端形态评估：Web/PWA、Windows 轻客户端、macOS/Linux 与 Android

> 对应计划项 ZC-14。结论：**统一以 Web/PWA 作为 macOS、Linux、Android 与 iOS 的主形态，不再为每个桌面系统单独维护 Electron/Tauri 壳；Windows 保留现有 WebView2 轻客户端并保持能力不退化。**

## 1. 现状盘点

- **Web/PWA 已具备**：`manifest.webmanifest`（standalone、shortcuts、icons、window-controls-overlay）、`sw.js` 离线壳与版本更新提示、`beforeinstallprompt` 安装入口（设置 → 偏好 → 安装到桌面 / 主屏幕）、Web Push、本地待发队列。
- **Windows**：`desktop/windows` WebView2 单 EXE，托盘/热键/未读/自启/离线重试；保留不动。
- **macOS/Linux**：当前无原生壳；PWA 在 Chrome/Edge 中可安装为独立窗口应用，支持桌面图标、离线壳、通知与快捷键。
- **Android**：PWA 通过 Chrome「安装应用 / 添加到主屏幕」即可获得独立窗口、离线壳与 Web Push。
- **iOS**：Safari「添加到主屏幕」获得 standalone 与 Web Push。

## 2. 方案对比

| 方案 | macOS | Linux | Android | 维护成本 | 结论 |
| --- | --- | --- | --- | --- | --- |
| 复用 Web/PWA | 独立窗口、离线壳、通知、更新随服务端即时生效 | 同 macOS | 主屏幕安装、Web Push、无 APK 审核 | 最低（与 Web 共用一套代码） | **采用** |
| Tauri 轻壳 | 需要分别签名/分发/自动更新 | 需要 WebKitGTK 依赖与多发行版打包 | 不支持 | 高 | 仅在需要系统级能力（全局热键、本地文件监听）时再评估 |
| Electron | 可用 | 可用 | 不适用 | 最高（体积/内存/安全更新） | 不采用 |
| 原生 Android APK | — | — | 需要商店/签名/推送通道 | 高 | 当前 PWA 已满足，暂不做 |

## 3. 落地改动

- `manifest.webmanifest` 的 `background_color` / `theme_color` 从旧暗绿 `#07110D` 改为中性主题 `#FAFAFA`，避免安装启动闪屏与当前中性主题不一致。
- 设置 → 偏好新增「各平台安装方式」折叠指引（Windows/macOS/Linux/Android/iOS + 手机远控配对入口），并保留原有 `beforeinstallprompt` 一键安装按钮与已安装状态提示。
- 移动远控链路（ZC-12）为手机访问电脑提供 `/remote?pair=` 三段式配对页，PWA 安装后同样可用。

## 4. 验收

- 浏览器可读取 `/manifest.webmanifest` 且 `theme_color=#FAFAFA`；设置页展开跨端安装指引显示五平台说明，桌面/移动端无横向溢出、无 pageerror。
- 不修改 `desktop/windows`，Windows 轻客户端既有能力保持不变。
