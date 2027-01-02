# Badseed 架构说明

![架构总览](assets/architecture.svg)

## 1. 总体形态

Badseed 是一个**单仓库、单后端二进制、前后端同源部署**的自托管 AI 工作台：

- 前端：React 18 + TypeScript + Vite 构建为静态资源（`web/dist`），由 Go 服务端直接托管。
- 后端：Go 程序（`server/`），负责 HTTP API、SSE 流、账号与计费、智能体运行、工作区沙箱、自动化、改试卷、文件与笔记等能力。
- 文档服务：独立的 Python 进程（`docs_service/`）负责 docx / pptx / xlsx / pdf 生成与正文抽取，Markdown 使用 Mistune AST 解析，依赖通过 `docs_service/requirements.txt` 锁版本。
- 数据：SQLite（WAL 模式）保存结构化数据；用户工作区、附件、产物与备份保存在 `BS_DATA_DIR`。
- 外部能力：模型、搜索、语音、SMTP、Web Push 与 MCP 服务均由配置或用户自带 Key 接入，可替换。

## 2. 请求链路

```mermaid
sequenceDiagram
    participant U as 浏览器 / PWA
    participant G as Go HTTP API
    participant R as Agent Runtime
    participant W as Workspace (bwrap)
    participant M as 模型 / MCP / 搜索
    participant D as SQLite

    U->>G: POST /api/chat（Cookie 或 Bearer Token）
    G->>D: 校验账号、额度与模型配置
    G->>M: 转发对话请求（流式）
    M-->>G: SSE token / tool_calls
    alt 需要工具
        G->>R: 创建或继续任务
        R->>W: 读写文件 / 执行命令（沙箱）
        R->>M: 调用 MCP 或外部服务
        R-->>G: 事件、审批请求、产物
        G-->>U: SSE 事件流
    end
    G-->>U: 最终回答 / 用量结算
```

## 3. 模块边界

| 目录 | 职责 | 关键约束 |
| --- | --- | --- |
| `server/internal/api` | 路由、鉴权、对话、智能体、自动化、改试卷、管理后台 | 所有 `/api/*` 默认 `no-store`；写请求做同源校验；统一 JSON 错误 |
| `server/internal/workspace` | 工作区文件、Skills、插件、快照、逐编辑版本、LSP 配置 | 每用户独立目录；命令与插件优先走 bwrap 隔离 |
| `server/internal/mcpclient` | MCP 客户端 | 使用官方 Go SDK；远程传输走 `safehttp` 防 SSRF |
| `server/internal/safehttp` | 外网访问安全校验 | 拒绝本机、内网、保留地址与不合法的重定向 |
| `server/internal/search` | 联网搜索 | 支持必应 / SearXNG / 博查，用户可自带 Key |
| `server/internal/store` | SQLite 存储与迁移 | 单文件数据库；备份与加密归档由数据目录管理 |
| `web/src/views` | 页面级视图 | 统一 `api()/apiBlob()` 处理超时与错误；移动端独立适配 |
| `web/src/components` | 品牌、图标、Markdown、弹层、错误边界 | 复用设计令牌，不引入通用 AI 风格模板 |
| `docs_service` | 文档生成与抽取服务 | Mistune AST + docx / pptx / xlsx / pdf；systemd 由 `badseed-docs.service` 独立运行，Docker Compose 以 docs 健康检查依赖启动 |

## 4. 智能体执行模型

1. 用户在对话或工作区提交任务；后端创建一个 `AgentTask`。
2. Runtime 按模式（自动 / 确认 / 先规划）决定是否允许写操作与命令执行。
3. 工具调用在用户工作区内执行；命令、插件与 LSP 进程通过 `bubblewrap` 做文件系统与密钥隔离。
4. 每次编辑写入版本历史；任务结束形成快照，支持回滚到单文件或任务前状态。
5. 任务事件通过 SSE 实时推送到前端；需要人工确认时暂停并等待确认，超时或取消会收尾并写通知。
6. 长上下文自动压缩；系统提示、`AGENTS.md`、助手提示词、记忆与资料库片段共同组成上下文。

## 5. 账号与密钥

- 用户模型、搜索、语音配置按账号保存；Key 加密后落库，接口只返回尾号。
- 平台环境变量只作为可选兜底；未配置平台渠道时，系统只使用当前账号自己的连接。
- API Token 支持 `full` / `tasks` / `read` 权限范围，可被 CLI 与 Go SDK 使用。
- 管理后台与普通用户接口分离；管理员操作写入审计日志。

## 6. 数据与备份

- SQLite 数据库、上传附件、工作区与产物全部位于 `BS_DATA_DIR`。
- 每日自动备份数据库到 `backups/`；异地加密备份可通过 `badseed decrypt` 恢复。
- 公开仓库不包含任何生产数据；生产地址、运维记录与私密配置放在独立私有仓库。

## 7. 部署形态

- **systemd**：构建二进制与前端后，由 `badseed-v2.service` 与 `badseed-docs.service` 启动；`deploy/install.sh systemd` 安装文档服务 venv、生成配置并可选写入 Nginx，`deploy/deploy.sh` 提供带健康检查与自动回滚的模板，需自行设置 `DEPLOY_HOST`。
- **Docker Compose**：`deploy/docker-compose.yml` 构建服务端与文档服务；默认只绑定 `127.0.0.1:4400`，由外层 Nginx / Caddy 反代 HTTPS。
- **反向代理**：`deploy/nginx.badseed.conf` 提供安全头、`/assets/` 静态直出、`/docs/` 离线文档站与反代模板（443 与 4401 回源入口一致），替换示例域名和部署前缀后使用。
