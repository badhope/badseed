// Package assets 内嵌 Windows 桌面端运行所需的品牌与资源文件。
package assets

import _ "embed"

// Icon 是 Badseed 多尺寸 ICO 应用图标，用于托盘、任务栏窗口与安装说明。
//
//go:embed badseed.ico
var Icon []byte
