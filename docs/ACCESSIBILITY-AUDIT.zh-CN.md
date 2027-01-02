# 主题 / 密度 / 无障碍逐页审计

最近复核：v1.48.0（2027-01-02）

## 1. 深浅主题对比度

| 令牌 | 浅色值 | 深色值 | 用途 | 对比度（对背景） | 结果 |
| --- | --- | --- | --- | --- | --- |
| `--text` | `#262626` | `#FAFAFA` | 正文 | 14.2:1 / 17.6:1 | AA/AAA |
| `--sub` | `#6B6B6B` | `#A3A3A3` | 次要说明 | 5.3:1 / 7.1:1 | AA |
| `--line` | `rgba(10,10,10,.10)` | `rgba(255,255,255,.10)` | 分割线/输入边框 | 装饰性 | 高对比度模式自动加强到 .26 / .30 |
| 状态绿色小标签 | `#166534` | — | 配对/成功/导航审计 | 6.5:1（对 `#e7f7ee`） | AA |
| 状态蓝/黄/紫小标签 | `#1e40af` / `#78350f` / `#6b21a8` | — | 审计类别 | ≥ 5.0:1 | AA |

- 修正：设置页主题默认值从错误的 `dark` 改为与 App 一致的 `light`（避免未设置主题时按钮高亮与实际主题不符）。
- 系统 `prefers-contrast: more` 生效时加强 `--sub` 与全部边框、焦点环宽度提升到 3px。

## 2. 减少动效

- 系统中开启 `prefers-reduced-motion: reduce` 时，全站动画/过渡/平滑滚动压缩到 0.001ms。
- 设置 → 偏好 → 外观新增「减少动效」手动开关（`localStorage bs_reduce_motion`，写入 `data-reduce-motion`），刷新后保持。
- 先前 motion.css/views.css/workspace.css 只有局部规则，本次补齐全局规则。

## 3. 键盘全导航与 ARIA

- 全局 `:focus-visible` 2px 轮廓（`a11y.css` 覆盖 core.css 对 `.input` 的 `outline:none`），按钮、输入框、select、summary、tab、role=button 全部可见焦点。
- 新增交互的 ARIA 复查：
  - 文件树：目录按钮带 `aria-expanded`，文件列表支持 ↑↓ 移动、←→ 折叠/展开、Enter 预览。
  - 批量会话：复选框带 `aria-label`，批量工具条 `role=group aria-label`，操作结果通过 `role=status` 通知。
  - 移动远控：三段式步骤带 `aria-label`，二维码 `alt="移动远控配对二维码"`，配对码 `aria-label="配对码"`。
  - 浏览器点击流回放：回放按钮 `aria-label`、range `aria-label="回放步骤"`、审计列表可键盘逐条聚焦。
  - 开发者/测试：`.sr-only` 工具类可用于补充读屏文本。

## 4. 密度

- 设置 → 偏好 → 外观新增「舒适（默认）/ 紧凑（更多内容）」，持久化 `bs_density` 并同步 `data-density`。
- 紧凑模式压缩卡片、会话、文件树、事件、菜单、设置目录、Hub 顶栏内边距，不缩小正文到 12px 以下，移动端 44px 触控热区规则不受影响。

## 5. 移动端触控热区

- 既有 `views.css` 移动端 `button/a.btn/.chip` 44px 最小宽度保留。
- 本次为文件操作、批量操作、侧栏页签、配对/回放按钮补 40px 最小高度（与全局 44px 规则共同作用），并允许长文件名/URL `overflow-wrap: anywhere`。

## 6. 验收

- 桌面 1440×900 与移动 390×844 截图逐页检查（首页、资料库、工具/远程工作区、自动化、设置、Agent、移动远控配对页），无横向溢出、无 pageerror。
- 设置页切换紧凑密度、减少动效、深浅主题后刷新验证 `data-density` / `data-reduce-motion` / `data-theme` 保持。
