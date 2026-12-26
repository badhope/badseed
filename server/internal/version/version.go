// Package version 是服务端、CLI、MCP 客户端、前端包与部署脚本共用的唯一版本号来源。
package version

// Version 平台版本号，遵循语义化版本 MAJOR.MINOR.PATCH。
// 不兼容的接口/数据清理升 MAJOR，新增向后兼容能力升 MINOR，常规修复升 PATCH。
const Version = "1.19.2"
