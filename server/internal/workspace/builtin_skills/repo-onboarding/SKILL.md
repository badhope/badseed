---
name: repo-onboarding
description: 仓库上手：用代码地图、目录与关键配置快速理解陌生项目结构、入口、技术栈和运行方式。
---
# 仓库上手

1. **总览**：先用 `repomap` 看文件、行数与顶层符号；文件很多时用 `query` 或 `path` 缩小范围。
2. **关键配置**：读 README、AGENTS.md、依赖与构建配置（如 `package.json`、`go.mod`、`pyproject.toml`、`Makefile`、`docker-compose.yml`），确认语言、框架、脚本和入口。
3. **入口与调用链**：从入口文件（main / server / app / index）出发，用 `read`、`grep` 与 `lsp`（definition / references）沿调用链理解核心模块。
4. **数据与状态**：找模型定义、数据库迁移、状态管理或 API 路由表，弄清数据流和主要副作用。
5. **测试与运行**：确认测试框架和运行命令，优先跑受影响的最小测试；不要一上来全量重装依赖。
6. **输出**：给出一页式摘要：技术栈、目录职责、启动与测试命令、关键入口、风险或待确认项，并附关键文件路径。
