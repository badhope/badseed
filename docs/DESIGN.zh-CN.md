# Badseed 视觉与交互设计（ZCode Neutral）

适用版本：v1.43.0 起
实现位置：`web/src/styles/core.css`（令牌与基础组件）、`styles/views.css` / `chat.css` / `mobile.css` / `zcode.css`（各区域布局）、`styles/a11y.css`（无障碍覆盖）、`web/src/styles.css`（汇总入口）。

## 1. 设计原则

1. **中性克制**：默认浅色 `#FAFAFA` 画布、白色卡片、10% 透明细边框、低圆角；深色主题使用中性灰阶。不使用旧版深林墨绿、暖米纸张、荧光嫩芽绿或植物纹理。
2. **内容优先**：对话、工作区、资料库、自动化、设置共用同一套页头、卡片、分段控件、输入框与弹窗；移动端优先内容区，工具收进右侧抽屉或隐藏，不保留底部常驻工具栏。
3. **信息密度可调**：默认「舒适」，可切「紧凑」压缩卡片、会话、文件、事件与设置目录间距。
4. **可访问性内建**：`:focus-visible` 2px 焦点环、`prefers-reduced-motion` 与手动「减少动效」、高对比度媒体查询、关键小标签 AA 对比度、移动端 40px 触控热区。
5. **单一来源**：主题、密度、减少动效统一由 `data-theme`、`data-density`、`data-reduce-motion` 驱动；页面切换由 `App.tsx` 路由表驱动，不保留旧路径外壳。

## 2. 令牌

| 语义 | 浅色 | 深色 |
| --- | --- | --- |
| 画布 `--bg` | `#FAFAFA` | `#0A0A0A` |
| 次级底 `--bg-soft` | `#F5F5F5` | `#171717` |
| 卡片 `--panel` | `#FFFFFF` | `#111111` |
| 主文字 `--ink` / 次文字 `--sub` | `#171717` / `#6B6B6B` | `#FAFAFA` / `#A3A3A3` |
| 边框 `--line` | `rgba(10,10,10,.10)` | `rgba(255,255,255,.12)` |
| 主按钮 | `#0A0A0A` 底 / `#FAFAFA` 字 | `#FAFAFA` 底 / `#0A0A0A` 字 |

字体使用系统无衬线字体栈（中文回退 PingFang SC / Microsoft YaHei / Noto Sans CJK SC）；代码、终端与索引标签使用等宽字体。PWA `manifest.webmanifest` 的 `background_color` / `theme_color` 与 `#FAFAFA` 对齐。

## 3. 信息架构

- **桌面**：左侧 264px 侧栏（可折叠）包含新对话、对话、资料库、自动化、工具、最近记录、账号与设置；主区使用独立路由 URL（`/`、`/agent`、`/library`、`/automation`、`/tools`、`/settings`、`/remote`、`/tasks`、`/help`）。
- **移动端（≤720px）**：首屏为任务/项目列表（`/` 带 `?s=` 时直接进会话）；对话页 44px 三段顶栏 + 底部 composer；工作区把产物/浏览器/仓库等工具收进右侧覆盖抽屉；非对话页统一返回条。
- **上下文条**：原「种子线」已重命名为中性的「上下文条」（`components/ContextBar.tsx`），默认折叠，可展开看统计与动作，状态按 `bs_*_context_open` 存储。
- **弹层与命令**：命令面板统一搜索动作、会话、资料与快捷键设置；自定义键位支持 6 个动作（命令面板、新对话、聚焦输入、侧栏、设置、工作区），带冲突检测与恢复默认。

## 4. 状态与反馈

- 空状态、错误、加载、保存反馈沿用统一按钮/卡片/徽标与 toast/notice；不使用 emoji 大图标或装饰性插画。
- 图片标注编辑器（`components/ImageAnnotator.tsx`）使用原生 Canvas：旋转 90°、裁剪、矩形/箭头/文字、4 色、撤销/清空；资料库保存为新附件，对话附件只回填待发送图片，均不覆盖原图。
- 所有公开分享/提示/打印/反馈/后台内嵌页面同样使用中性色，不再内嵌旧主题样式。

## 5. 验收

- 桌面 1440×900 与移动 390×844 页面无 pageerror、无横向溢出；重点截图见 `docs/assets/screenshots/`。
- `npm run typecheck`、`npm run lint`（0 warning）、`npm run build` 通过；无障碍细化见 `docs/ACCESSIBILITY-AUDIT.zh-CN.md`。
