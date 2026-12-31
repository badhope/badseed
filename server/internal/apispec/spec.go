package apispec

import (
	"encoding/json"
	"strings"
	"sync"

	"badseed.local/internal/version"
)

type routeDoc struct {
	Summary     string
	Description string
	Tag         string
	Params      []map[string]any
	RequestBody any
	Responses   map[string]any
	SSE         bool
	Security    []any // nil 表示按 Route.Auth 推导；空切片表示显式公开
}

func ref(name string) map[string]any { return map[string]any{"$ref": "#/components/schemas/" + name} }

func jsonContent(schema any) map[string]any {
	return map[string]any{"application/json": map[string]any{"schema": schema}}
}

func errorResp(desc string) map[string]any {
	return map[string]any{"description": desc, "content": jsonContent(ref("Error"))}
}

func okResp(desc string, schema any) map[string]any {
	return map[string]any{"description": desc, "content": jsonContent(schema)}
}

func sseResp() map[string]any {
	return map[string]any{
		"description": "SSE 任务事件流。每帧为 `event: task` + `data: <Task JSON>` + 空行；15 秒无变化会发送注释心跳 `: ping`；任务进入 done/error/cancelled 后发送最后一条快照并关闭连接。",
		"headers": map[string]any{
			"X-Badseed-SSE-Schema": map[string]any{
				"description": "SSE 契约版本，固定为 badseed.sse.v1",
				"schema":      map[string]any{"type": "string", "const": TaskSSESchema},
			},
		},
		"content": map[string]any{
			"text/event-stream": map[string]any{
				"schema": map[string]any{
					"type":        "string",
					"description": "SSE 文本流：`event: task\\ndata: <Task JSON>\\n\\n`，Task 结构见 components.schemas.Task；可包含注释心跳 `: ping\\n\\n`。",
				},
				"example": "event: task\ndata: {\"id\":\"task_xxx\",\"session_id\":\"sess_xxx\",\"status\":\"running\",\"events\":[]}\n\n",
			},
		},
	}
}

func qParam(name, desc string) map[string]any {
	return map[string]any{"name": name, "in": "query", "required": false, "schema": map[string]any{"type": "string"}, "description": desc}
}

var docs = map[string]routeDoc{
	"GET /api/openapi.json": {
		Summary: "获取 OpenAPI 3.1 契约", Description: "返回当前服务注册的 API 契约（与 docs/openapi.json 同源）。", Tag: "元数据",
		Security: []any{},
	},
	"GET /api/health": {
		Summary: "健康检查", Description: "服务存活、版本、时间与沙箱状态。公开接口。", Tag: "元数据",
		Security:  []any{},
		Responses: map[string]any{"200": okResp("服务状态", ref("Health"))},
	},
	"GET /api/site/status": {Summary: "站点公开状态", Description: "站点名称、维护模式与公开配置。", Tag: "元数据", Security: []any{}},
	"GET /api/session":     {Summary: "当前会话信息", Description: "返回当前登录用户（如已登录）与站点状态。", Tag: "认证"},
	"POST /api/auth/send-code": {
		Summary: "发送邮箱验证码", Tag: "认证", Security: []any{},
		RequestBody: map[string]any{"type": "object", "required": []string{"email"}, "properties": map[string]any{"email": map[string]any{"type": "string", "format": "email"}}},
	},
	"POST /api/auth/register": {
		Summary: "注册账号", Tag: "认证", Security: []any{},
		RequestBody: map[string]any{"type": "object", "required": []string{"email", "code", "password"}, "properties": map[string]any{"email": map[string]any{"type": "string"}, "code": map[string]any{"type": "string"}, "password": map[string]any{"type": "string"}}},
	},
	"POST /api/auth/login-password": {Summary: "密码登录", Tag: "认证", Security: []any{}},
	"POST /api/auth/reset-password": {Summary: "重置密码", Tag: "认证", Security: []any{}},
	"POST /api/auth/verify":         {Summary: "验证码 / magic 登录校验", Tag: "认证", Security: []any{}},
	"POST /api/auth/logout":         {Summary: "退出登录", Tag: "认证", Security: []any{}},
	"GET /api/me": {
		Summary: "当前账号信息", Description: "返回账号、角色、余额、免费额度与令牌 scope。", Tag: "认证",
		Responses: map[string]any{"200": okResp("当前账号", ref("Me"))},
	},
	"POST /api/sessions": {
		Summary: "创建会话", Description: "创建一个普通/智能体会话。", Tag: "智能体会话",
		RequestBody: map[string]any{"type": "object", "additionalProperties": true},
	},
	"GET /api/agent/sessions": {
		Summary: "列出智能体会话", Description: "列出当前账号的智能体会话摘要（标题、状态、最近任务）。", Tag: "智能体会话",
		Responses: map[string]any{"200": okResp("会话列表", map[string]any{"type": "object", "properties": map[string]any{"sessions": map[string]any{"type": "array", "items": ref("SessionSummary")}}})},
	},
	"GET /api/agent/tasks": {
		Summary: "列出任务", Tag: "智能体任务",
		Params: []map[string]any{
			qParam("session_id", "按会话过滤"),
			{"name": "limit", "in": "query", "required": false, "schema": map[string]any{"type": "integer", "minimum": 1}, "description": "返回数量上限"},
		},
		Responses: map[string]any{"200": okResp("任务列表", map[string]any{"type": "object", "properties": map[string]any{"tasks": map[string]any{"type": "array", "items": ref("Task")}}})},
	},
	"POST /api/agent/tasks": {
		Summary: "创建智能体任务", Description: "创建任务并启动后台智能体；不传 session_id 会自动创建会话。传 callback_url 时任务进入终态后会收到带 HMAC 签名的回调（见文档说明）。", Tag: "智能体任务",
		RequestBody: ref("CreateTaskRequest"),
		Responses: map[string]any{
			"200": okResp("任务已创建", ref("CreateTaskResponse")),
			"400": errorResp("参数错误"), "401": errorResp("未登录或令牌无效"), "403": errorResp("权限不足或内容被拦截"),
		},
	},
	"GET /api/agent/tasks/{id}": {
		Summary: "获取任务详情", Description: "返回任务快照、事件、改动文件；失败或已取消任务的响应包含 resume_prompt，可用于续做。", Tag: "智能体任务",
		Responses: map[string]any{
			"200": okResp("任务详情", map[string]any{"type": "object", "properties": map[string]any{"task": ref("Task")}}),
			"404": errorResp("任务不存在"),
		},
	},
	"GET /api/agent/tasks/{id}/events/stream": {
		Summary: "订阅任务事件流（SSE）", Description: "以 SSE 实时推送任务完整快照，包括工具事件、等待审批项、实时文本与终态结果。响应头 X-Badseed-SSE-Schema 固定为 badseed.sse.v1。", Tag: "智能体任务",
		SSE: true,
		Responses: map[string]any{
			"200": sseResp(),
			"404": errorResp("任务不存在"),
		},
	},
	"POST /api/agent/tasks/{id}/cancel": {Summary: "取消任务", Description: "请求取消运行中的任务。", Tag: "智能体任务"},
	"POST /api/agent/tasks/{id}/events/{eid}/approval": {
		Summary: "审批工具调用", Description: "批准或拒绝等待确认的工具调用。", Tag: "智能体任务",
		RequestBody: ref("ApprovalRequest"),
		Responses:   map[string]any{"200": okResp("已处理", map[string]any{"type": "object", "additionalProperties": true}), "404": errorResp("任务或事件不存在")},
	},
	"GET /api/agent/tasks/{id}/versions":                {Summary: "列出任务逐编辑版本", Tag: "智能体任务"},
	"POST /api/agent/tasks/{id}/versions/{seq}/restore": {Summary: "恢复工作区到指定版本", Description: "seq=0 为任务开始前的基线。", Tag: "智能体任务"},
	"POST /api/files/generate": {
		Summary: "生成文档文件（Word/PPT/Excel/PDF）", Description: "把结构化正文交给 docs_service 生成文档并写入工作区产物；智能体 generate_doc 工具复用同一实现。", Tag: "工作区",
		RequestBody: map[string]any{"type": "object", "required": []string{"kind", "content"}, "properties": map[string]any{
			"kind":  map[string]any{"type": "string", "enum": []string{"docx", "pptx", "xlsx", "pdf"}},
			"title": map[string]any{"type": "string"}, "content": map[string]any{"type": "string"},
		}},
	},
	"GET /api/workspace/files":   {Summary: "列出工作区文件", Tag: "工作区"},
	"GET /api/workspace/file":    {Summary: "读取工作区文件", Description: "通过 ?path= 指定工作区相对路径；直接返回文件内容（非 JSON）。", Tag: "工作区", Params: []map[string]any{qParam("path", "工作区内的相对路径")}},
	"PUT /api/workspace/file":    {Summary: "写入/覆盖工作区文件", Description: "?path= 指定路径，原始字节请求体最大 4MB；不能写 .badseed 保留目录。", Tag: "工作区"},
	"DELETE /api/workspace/file": {Summary: "删除工作区文件", Description: "?path= 指定路径。", Tag: "工作区", Params: []map[string]any{qParam("path", "工作区内的相对路径")}},
	"POST /api/workspace/upload": {Summary: "上传文件到工作区", Description: "multipart/form-data，字段 file（最大 10MB），可选 path。", Tag: "工作区",
		RequestBody: map[string]any{"required": true, "content": map[string]any{"multipart/form-data": map[string]any{"schema": map[string]any{"type": "object", "properties": map[string]any{"file": map[string]any{"type": "string", "format": "binary"}, "path": map[string]any{"type": "string"}}}}}},
	},
	"GET /api/workspace/git/status":  {Summary: "Git 仓库状态", Description: "返回是否仓库、当前分支、ahead/behind 与工作区文件变更。", Tag: "工作区 Git"},
	"GET /api/workspace/git/diff":    {Summary: "Git diff", Tag: "工作区 Git", Params: []map[string]any{qParam("path", "限定文件路径"), qParam("staged", "1 表示查看暂存区 diff")}},
	"GET /api/workspace/git/log":     {Summary: "Git 提交日志", Tag: "工作区 Git", Params: []map[string]any{qParam("limit", "返回条数")}},
	"GET /api/workspace/git/remotes": {Summary: "Git 远程列表", Description: "URL 中不包含凭据，附 provider 识别结果。", Tag: "工作区 Git"},
	"POST /api/workspace/git/push": {
		Summary: "推送工作区 Git 仓库", Description: "推送会更新远程仓库，必须显式传 confirm=true 才会执行。", Tag: "工作区 Git",
		RequestBody: map[string]any{"type": "object", "required": []string{"confirm"}, "properties": map[string]any{
			"remote": map[string]any{"type": "string", "default": "origin"}, "branch": map[string]any{"type": "string"},
			"set_upstream": map[string]any{"type": "boolean"}, "confirm": map[string]any{"type": "boolean", "const": true},
		}},
	},
	"GET /api/workflows":         {Summary: "列出工作流与最近运行", Tag: "工作流"},
	"POST /api/workflows":        {Summary: "创建工作流", Tag: "工作流"},
	"POST /api/workflows/import": {Summary: "导入工作流", Tag: "工作流"},
	"POST /api/workflows/{id}/run": {
		Summary: "手动触发工作流", Description: "触发一次工作流运行并返回运行记录与任务会话 id。", Tag: "工作流",
		RequestBody: map[string]any{"type": "object", "properties": map[string]any{"input": map[string]any{"type": "string", "maxLength": 4000}}},
		Responses:   map[string]any{"200": okResp("已触发", map[string]any{"type": "object", "properties": map[string]any{"run": ref("WorkflowRun"), "session_id": map[string]any{"type": "string"}}}), "409": errorResp("工作流当前不可触发或并发受限")},
	},
	"GET /api/workflow-runs": {Summary: "列出工作流运行记录", Tag: "工作流",
		Params:    []map[string]any{qParam("workflow_id", "按工作流过滤"), qParam("status", "按状态过滤"), qParam("limit", "返回数量上限"), qParam("format", "csv 时导出 CSV")},
		Responses: map[string]any{"200": okResp("运行记录", map[string]any{"type": "object", "properties": map[string]any{"runs": map[string]any{"type": "array", "items": ref("WorkflowRun")}, "count": map[string]any{"type": "integer"}}})},
	},
	"GET /api/workflow-runs/{id}": {Summary: "获取工作流运行详情", Tag: "工作流"},
	"GET /api/memory": {Summary: "获取记忆列表", Tag: "记忆", Params: []map[string]any{qParam("project_id", "按项目过滤")},
		Responses: map[string]any{"200": okResp("记忆视图", map[string]any{"type": "object", "properties": map[string]any{"active": map[string]any{"type": "array", "items": ref("MemoryItem")}, "archived": map[string]any{"type": "array", "items": ref("MemoryItem")}, "trash": map[string]any{"type": "array", "items": ref("MemoryItem")}}})},
	},
	"POST /api/memory/items": {
		Summary: "新增记忆", Tag: "记忆",
		RequestBody: map[string]any{"type": "object", "required": []string{"text"}, "properties": map[string]any{"kind": map[string]any{"type": "string"}, "text": map[string]any{"type": "string", "maxLength": 1000}, "project_id": map[string]any{"type": "string"}}},
	},
	"GET /api/memory/search":              {Summary: "搜索记忆", Tag: "记忆", Params: []map[string]any{qParam("q", "关键词"), qParam("project_id", "按项目过滤")}},
	"POST /api/memory/items/{id}/archive": {Summary: "归档记忆", Tag: "记忆"},
	"POST /api/memory/items/{id}/restore": {Summary: "恢复记忆", Tag: "记忆"},
	"GET /api/models":                     {Summary: "列出可用模型", Description: "返回平台模型与自有模型，含可用状态、价格与自动选择策略。", Tag: "模型"},
	"GET /api/plugin-market":              {Summary: "插件目录与已安装插件", Description: "返回插件目录源、可安装插件与本账号已安装列表。", Tag: "插件与技能"},
	"POST /api/plugin-market/install":     {Summary: "安装插件", Tag: "插件与技能"},
	"GET /api/plugin-configs":             {Summary: "列出插件配置", Tag: "插件与技能"},
	"PUT /api/plugin-configs/{name}":      {Summary: "保存插件配置", Description: "按插件 manifest 的 config schema 校验配置。", Tag: "插件与技能"},
	"GET /api/skills":                     {Summary: "列出技能与角色模板", Tag: "插件与技能"},
	"GET /api/mcp": {
		Summary: "MCP 入口（HTTP JSON-RPC）", Description: "Badseed 作为 MCP Server 的 HTTP 入口，支持 GET/POST/DELETE（JSON-RPC 2.0）；需要完整登录态或 API 令牌，令牌 scope 会二次校验工具权限。", Tag: "MCP",
	},
	"POST /api/mcp": {
		Summary: "MCP JSON-RPC 调用", Description: "通过 JSON-RPC 2.0 调用 tools/list、tools/call 等 MCP 方法。", Tag: "MCP",
		RequestBody: map[string]any{"type": "object", "required": []string{"jsonrpc", "method"}, "properties": map[string]any{"jsonrpc": map[string]any{"type": "string", "const": "2.0"}, "id": map[string]any{}, "method": map[string]any{"type": "string"}, "params": map[string]any{"type": "object", "additionalProperties": true}}},
	},
	"DELETE /api/mcp": {Summary: "MCP 会话关闭请求", Description: "按 MCP Streamable HTTP 语义处理会话关闭。", Tag: "MCP"},
}

var tagOrder = []struct{ Name, Desc string }{
	{"元数据", "健康检查、OpenAPI 与站点状态"},
	{"认证", "登录注册、账号与令牌"},
	{"智能体会话", "智能体会话与任务历史"},
	{"智能体任务", "任务创建、SSE 事件流、审批、版本与续做"},
	{"工作区", "文件、文档生成与上传"},
	{"工作区 Git", "工作区 Git 仓库查询与推送"},
	{"工作流", "工作流定义、运行与观测"},
	{"记忆", "长期记忆检索、添加与治理"},
	{"模型", "模型目录与自有模型"},
	{"插件与技能", "插件市场、配置、技能与角色模板"},
	{"MCP", "Badseed MCP Server"},
	{"其他", "其他业务接口（自动生成的契约条目）"},
}

var tagByPrefix = []struct{ Prefix, Tag string }{
	{"/api/workspace/git/", "工作区 Git"}, {"/api/workspace/", "工作区"},
	{"/api/agent/", "智能体任务"}, {"/api/files/", "工作区"},
	{"/api/workflows", "工作流"}, {"/api/workflow-runs", "工作流"}, {"/api/workflow-hooks", "工作流"},
	{"/api/memory", "记忆"}, {"/api/models", "模型"},
	{"/api/plugin-market", "插件与技能"}, {"/api/plugin-configs", "插件与技能"}, {"/api/skills", "插件与技能"}, {"/api/specialty-market", "插件与技能"},
	{"/api/mcp", "MCP"},
}

func tagFor(r Route) string {
	if d, ok := docs[fmtRoute(r)]; ok && d.Tag != "" {
		return d.Tag
	}
	if strings.HasPrefix(r.Path, "/api/agent/sessions") {
		return "智能体会话"
	}
	for _, pt := range tagByPrefix {
		if strings.HasPrefix(r.Path, pt.Prefix) {
			return pt.Tag
		}
	}
	if strings.HasPrefix(r.Path, "/api/auth") || strings.HasPrefix(r.Path, "/api/me") || strings.HasPrefix(r.Path, "/api/session") {
		return "认证"
	}
	return "其他"
}

func securityFor(r Route, d routeDoc) []any {
	if d.Security != nil {
		return d.Security
	}
	switch r.Auth {
	case "public":
		return []any{}
	default:
		return []any{
			map[string]any{"cookieAuth": []any{}},
			map[string]any{"bearerAuth": []any{}},
		}
	}
}

func buildOperation(r Route) map[string]any {
	d := docs[fmtRoute(r)]
	summary := d.Summary
	if summary == "" {
		summary = r.Method + " " + r.Path
	}
	op := map[string]any{
		"summary":        summary,
		"operationId":    operationID(r.Method, r.Path),
		"tags":           []string{tagFor(r)},
		"security":       securityFor(r, d),
		"x-badseed-auth": r.Auth,
		"responses":      map[string]any{},
	}
	if d.Description != "" {
		op["description"] = d.Description
	}
	params := append([]map[string]any{}, pathParams(r.Path)...)
	params = append(params, d.Params...)
	if len(params) > 0 {
		op["parameters"] = params
	}
	if d.RequestBody != nil {
		op["requestBody"] = map[string]any{"required": r.Method == "POST" || r.Method == "PUT" || r.Method == "PATCH", "content": jsonContent(d.RequestBody)}
	} else if r.Method == "POST" || r.Method == "PUT" || r.Method == "PATCH" {
		op["requestBody"] = map[string]any{"required": false, "content": jsonContent(map[string]any{"type": "object", "additionalProperties": true, "description": "JSON 请求体，字段见该接口实现或前端调用"})}
	}
	responses := map[string]any{}
	for code, resp := range d.Responses {
		responses[code] = resp
	}
	if d.SSE {
		op["x-badseed-sse-schema"] = TaskSSESchema
		if _, ok := responses["200"]; !ok {
			responses["200"] = sseResp()
		}
	} else if _, ok := responses["200"]; !ok {
		responses["200"] = okResp("成功", map[string]any{"type": "object", "additionalProperties": true})
	}
	if r.Auth != "public" {
		if _, ok := responses["401"]; !ok {
			responses["401"] = errorResp("未登录或令牌无效")
		}
		if _, ok := responses["403"]; !ok {
			responses["403"] = errorResp("权限不足")
		}
	}
	if (r.Method == "POST" || r.Method == "PUT" || r.Method == "PATCH") && r.Path != "/api/mcp" {
		if _, ok := responses["400"]; !ok {
			responses["400"] = errorResp("请求参数错误")
		}
	}
	if _, ok := responses["default"]; !ok {
		responses["default"] = errorResp("统一错误响应 {\"error\": \"...\"}")
	}
	op["responses"] = responses
	return op
}

func schemas() map[string]any {
	return map[string]any{
		"Error": map[string]any{
			"type": "object", "required": []string{"error"},
			"properties": map[string]any{
				"error":          map[string]any{"type": "string"},
				"login_required": map[string]any{"type": "boolean", "description": "需要登录时出现"},
			},
		},
		"Health": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"ok": map[string]any{"type": "boolean"}, "name": map[string]any{"type": "string"},
				"version": map[string]any{"type": "string"}, "time": map[string]any{"type": "integer"},
				"sandbox": map[string]any{"type": "string", "description": "沙箱实现，如 bwrap"},
			},
		},
		"User": map[string]any{
			"type":       "object",
			"properties": map[string]any{"id": map[string]any{"type": "integer"}, "email": map[string]any{"type": "string"}, "tier": map[string]any{"type": "string"}},
		},
		"Me": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"user": ref("User"), "role": map[string]any{"type": "string"}, "is_admin": map[string]any{"type": "boolean"},
				"balance_yuan": map[string]any{"type": "number"}, "free_daily": map[string]any{"type": "integer"},
				"free_remaining": map[string]any{"type": "integer"}, "is_guest": map[string]any{"type": "boolean"},
			},
		},
		"SessionSummary": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"}, "title": map[string]any{"type": "string"},
				"task_id": map[string]any{"type": "string"}, "prompt": map[string]any{"type": "string"},
				"status": map[string]any{"type": "string"}, "updated_at": map[string]any{"type": "integer"},
			},
		},
		"TaskEvent": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{"type": "integer"}, "type": map[string]any{"type": "string"},
				"name": map[string]any{"type": "string"}, "summary": map[string]any{"type": "string"},
				"input": map[string]any{"type": "string"}, "output": map[string]any{"type": "string"},
				"status": map[string]any{"type": "string"}, "approval": map[string]any{"type": "string"},
				"created_at": map[string]any{"type": "integer"}, "done_at": map[string]any{"type": "integer"},
			},
		},
		"FileChange": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"},
				"before": map[string]any{"type": "integer"}, "after": map[string]any{"type": "integer"},
			},
		},
		"Task": map[string]any{
			"type":     "object",
			"required": []string{"id", "status"},
			"properties": map[string]any{
				"id": map[string]any{"type": "string"}, "session_id": map[string]any{"type": "string"},
				"prompt": map[string]any{"type": "string"}, "model": map[string]any{"type": "string"},
				"model_name": map[string]any{"type": "string"}, "status": map[string]any{"type": "string", "description": "running / waiting / done / error / cancelled 等"},
				"result": map[string]any{"type": "string"}, "error": map[string]any{"type": "string"},
				"rounds": map[string]any{"type": "integer"}, "permission_mode": map[string]any{"type": "string"},
				"rolled_back": map[string]any{"type": "boolean"}, "live_text": map[string]any{"type": "string"},
				"resume_prompt": map[string]any{"type": "string", "description": "失败或已取消任务返回的续做提示词"},
				"changes":       map[string]any{"type": "array", "items": ref("FileChange")},
				"events":        map[string]any{"type": "array", "items": ref("TaskEvent")},
			},
		},
		"CreateTaskRequest": map[string]any{
			"type": "object", "required": []string{"message"},
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string"}, "message": map[string]any{"type": "string", "maxLength": 24000},
				"model": map[string]any{"type": "string"}, "permission_mode": map[string]any{"type": "string", "enum": []string{"auto", "confirm", "plan"}},
				"reasoning": map[string]any{"type": "string", "enum": []string{"auto", "low", "medium", "high"}},
				"goal":      map[string]any{"type": "boolean"}, "sandbox_offline": map[string]any{"type": "boolean"},
				"budget_tokens": map[string]any{"type": "integer"}, "budget_cost_yuan": map[string]any{"type": "number"},
				"budget_rounds": map[string]any{"type": "integer"}, "budget_seconds": map[string]any{"type": "integer"},
				"role": map[string]any{"type": "string"}, "callback_url": map[string]any{"type": "string", "format": "uri"},
				"project_id": map[string]any{"type": "string"}, "isolated": map[string]any{"type": "boolean"},
				"runtime":             map[string]any{"type": "string", "enum": []string{"local", "worktree", "remote"}, "description": "执行环境；remote 需项目已绑定远程工作区"},
				"extra_system_prompt": map[string]any{"type": "string", "maxLength": 8000, "description": "额外系统指令（ACP systemPrompt append 等来源），追加在内置/角色提示之后，不得覆盖安全规则"},
			},
		},
		"CreateTaskResponse": map[string]any{
			"type": "object", "required": []string{"task", "session_id"},
			"properties": map[string]any{
				"task": ref("Task"), "session_id": map[string]any{"type": "string"},
				"callback_secret": map[string]any{"type": "string", "description": "仅创建时返回一次；用于校验回调 HMAC 签名"},
			},
		},
		"ApprovalRequest": map[string]any{
			"type": "object", "required": []string{"decision"},
			"properties": map[string]any{"decision": map[string]any{"type": "string", "enum": []string{"allow", "deny"}}},
		},
		"TaskCallbackPayload": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"event":        map[string]any{"type": "string", "const": "task.finished"},
				"delivered_at": map[string]any{"type": "integer"}, "task": ref("Task"),
			},
		},
		"WorkflowRun": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{"type": "integer"}, "workflow_id": map[string]any{"type": "integer"},
				"workflow_name": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"},
				"trigger_source": map[string]any{"type": "string"}, "session_id": map[string]any{"type": "string"},
				"output": map[string]any{"type": "string"},
			},
		},
		"MemoryItem": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{"type": "integer"}, "kind": map[string]any{"type": "string"},
				"text": map[string]any{"type": "string"}, "status": map[string]any{"type": "string"},
				"project_id": map[string]any{"type": "string"}, "source": map[string]any{"type": "string"},
			},
		},
	}
}

func Build() map[string]any { return BuildFrom(scannedRoutes) }

// BuildFrom 用给定路由清单构建契约；生成器在写出 routes_gen.go 前用它生成 docs/openapi.json。
func BuildFrom(routes []Route) map[string]any {
	tags := make([]map[string]any, 0, len(tagOrder))
	for _, t := range tagOrder {
		tags = append(tags, map[string]any{"name": t.Name, "description": t.Desc})
	}
	paths := map[string]any{}
	for _, r := range routes {
		p := openAPIPath(r.Path)
		item, _ := paths[p].(map[string]any)
		if item == nil {
			item = map[string]any{}
			paths[p] = item
		}
		item[strings.ToLower(r.Method)] = buildOperation(r)
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":   "Badseed API",
			"version": version.Version,
			"description": strings.Join([]string{
				"Badseed 工作台 HTTP API。" + "本文档由 internal/api/api.go 的 mux 注册扫描生成，与 docs/openapi.json 同源。",
				"鉴权：浏览器登录使用 HttpOnly Cookie `bs_v2`；脚本与集成使用 API 令牌 `Authorization: Bearer bsk_...`。令牌 scope 分 `full`、`tasks`、`read`：read 仅 GET/HEAD；tasks 仅智能体任务/审批/版本/取消与工作区只读、/api/me、/api/models；full 等同账号身份。管理员接口还要求管理员账号。",
				"错误响应：统一为 JSON `{\"error\": \"说明\"}`（需要登录时可能附带 `login_required: true`），并使用 HTTP 400/401/403/404/409/429/5xx 状态码。",
				"任务 SSE 契约（" + TaskSSESchema + "）：`GET /api/agent/tasks/{id}/events/stream`，响应头 `X-Badseed-SSE-Schema: " + TaskSSESchema + "`；每帧 `event: task\\ndata: <Task JSON>\\n\\n`；15 秒无变化发送注释心跳 `: ping`；任务终态（done/error/cancelled）发送最后一条快照后关闭。",
				"任务完成回调：创建任务时传 `callback_url` 会获得一次性 `callback_secret`；终态后 POST 到该地址，请求头 `X-Badseed-Event: task.finished`、`X-Badseed-Task: <task_id>`、`X-Badseed-Signature: sha256=<hex(HMAC-SHA256(callback_secret, raw_body))>`；负载为 `{event, delivered_at, task}`；最多尝试 3 次（失败后间隔 1s、3s 重试）。",
				"App Server 协议：`badseed-cli app-server` 提供 stdio 换行分隔 JSON-RPC 2.0 适配层（协议版本 badseed.app-server.v1），复用同一套 API 与 SSE。",
			}, "\n\n"),
		},
		"servers": []map[string]any{
			{"url": "https://bs.badhope.top", "description": "生产环境"},
			{"url": "http://127.0.0.1:8080", "description": "本地开发"},
		},
		"security": []any{
			map[string]any{"cookieAuth": []any{}},
			map[string]any{"bearerAuth": []any{}},
		},
		"tags":  tags,
		"paths": paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"cookieAuth": map[string]any{"type": "apiKey", "in": "cookie", "name": "bs_v2", "description": "网页登录会话 Cookie（HttpOnly）"},
				"bearerAuth": map[string]any{"type": "http", "scheme": "bearer", "bearerFormat": "bsk_ API token", "description": "API 令牌：full / tasks / read"},
			},
			"schemas": schemas(),
		},
		"x-badseed-sse-schema":          TaskSSESchema,
		"x-badseed-app-server-protocol": "badseed.app-server.v1",
		"x-badseed-task-callback": map[string]any{
			"event": "task.finished", "headers": []string{"X-Badseed-Event", "X-Badseed-Task", "X-Badseed-Signature"},
			"signature":      "sha256=hex(HMAC-SHA256(callback_secret, raw_request_body))",
			"payload_schema": map[string]any{"$ref": "#/components/schemas/TaskCallbackPayload"},
			"retries":        2, "retry_delays_seconds": []int{1, 3},
		},
	}
}

var (
	specOnce sync.Once
	specJSON []byte
	specErr  error
)

// SpecJSON 返回格式化后的 OpenAPI 3.1 JSON（进程内缓存）。调用方不应修改返回切片。
func SpecJSON() ([]byte, error) {
	specOnce.Do(func() {
		specJSON, specErr = json.MarshalIndent(Build(), "", "  ")
		if specErr == nil {
			specJSON = append(specJSON, '\n')
		}
	})
	return specJSON, specErr
}
