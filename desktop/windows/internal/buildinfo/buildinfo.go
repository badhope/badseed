// Package buildinfo 保存桌面端构建期注入的版本信息。
package buildinfo

// 以下变量可在构建时通过 -ldflags "-X ..." 覆盖，默认值与 VERSION 文件保持一致。
var (
	Version = "1.0.3"
	Commit  = "dev"
	BuiltAt = "unknown"
)

const AppName = "Badseed Desktop"
