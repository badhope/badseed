package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	mcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"badseed.local/internal/store"
	"badseed.local/internal/version"
	"badseed.local/internal/workspace"
)

// Badseed 作为可选 MCP Server：外部客户端通过 Streamable HTTP（POST /api/mcp）连接，
// 复用现有 API 令牌鉴权与作用域；读工具允许 read/tasks/full，写工具只允许 full 并写入审计。
// 采用官方 MCP Go SDK 的无状态模式，每个请求都按当前令牌用户构造工具集，不跨用户复用会话。

type mcpAuthContextKey struct{}

type mcpRequestAuth struct {
	User  store.User
	Scope string
}

// 服务部署在反向代理后：本机监听 127.0.0.1，但外部 Host 是公网域名，SDK 默认的 localhost DNS rebinding 保护会误拒。
// 该入口已要求登录令牌/同源 Cookie，且由外层 CORS 与鉴权中间件保护，因此这里关闭内置 Host 检查。
var badseedMCPHandler = mcp.NewStreamableHTTPHandler(mcpServerForRequest, &mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true})

func (a *API) handleMCP(w http.ResponseWriter, r *http.Request, u store.User) {
	auth := mcpRequestAuth{User: u, Scope: requestTokenScope(r)}
	ctx := context.WithValue(r.Context(), mcpAuthContextKey{}, auth)
	ctx = context.WithValue(ctx, mcpAPIContextKey{}, a)
	badseedMCPHandler.ServeHTTP(w, r.WithContext(ctx))
}

func mcpServerForRequest(r *http.Request) *mcp.Server {
	auth, ok := r.Context().Value(mcpAuthContextKey{}).(mcpRequestAuth)
	if !ok {
		return nil
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "badseed", Version: version.Version}, nil)
	// 从请求上下文取回 API 实例，工具直接复用现有存储与工作区实现。
	if api, ok := r.Context().Value(mcpAPIContextKey{}).(*API); ok && api != nil {
		addBadseedMCPTools(srv, api, auth)
	} else {
		srv.AddTool(&mcp.Tool{
			Name: "ping", Description: "Badseed MCP 服务未正确初始化", InputSchema: mcpObjectSchema(map[string]any{}),
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return mcpError("服务初始化失败，请通过 /api/mcp 访问"), nil
		})
	}
	return srv
}

type mcpAPIContextKey struct{}

func mcpObjectSchema(props map[string]any, required ...string) map[string]any {
	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func mcpStringProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func mcpIntProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func mcpText(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func mcpError(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

func mcpJSON(v any) *mcp.CallToolResult {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return mcpError("结果序列化失败：" + err.Error())
	}
	return mcpText(string(raw))
}

func mcpArgs(req *mcp.CallToolRequest) map[string]any {
	if req == nil || req.Params == nil || len(req.Params.Arguments) == 0 {
		return map[string]any{}
	}
	var m map[string]any
	if json.Unmarshal(req.Params.Arguments, &m) == nil && m != nil {
		return m
	}
	return map[string]any{}
}

func mcpArgString(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return strings.TrimSpace(v)
}

func mcpArgInt(args map[string]any, key string, fallback int) int {
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n)
		}
	}
	return fallback
}

func (a *API) mcpRootForProject(userID int64, projectID string) (string, error) {
	mainRoot := workspace.Root(a.cfg.DataDir, userID)
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		_ = workspace.EnsureRoot(mainRoot)
		_ = workspace.SeedBuiltinSkills(mainRoot)
		return mainRoot, nil
	}
	p, err := a.st.GetProject(userID, projectID)
	if err != nil {
		return "", errors.New("项目不存在或已删除")
	}
	root := mainRoot
	if p.Dir != "" {
		root = projectDirRoot(mainRoot, p.Dir)
	}
	if err := workspace.EnsureRoot(root); err != nil {
		return "", fmt.Errorf("项目工作区不可用：%v", err)
	}
	_ = workspace.SeedBuiltinSkills(root)
	return root, nil
}

func (a *API) mcpScopeAllows(scope, tool string) bool {
	switch tool {
	case "workspace_list", "workspace_read", "task_list", "task_get", "skill_list":
		return scope == "" || scope == "full" || scope == "read" || scope == "tasks"
	case "workspace_write":
		return scope == "" || scope == "full"
	default:
		return false
	}
}

func addBadseedMCPTools(srv *mcp.Server, a *API, auth mcpRequestAuth) {
	wrap := func(tool string, fn func(args map[string]any) *mcp.CallToolResult) mcp.ToolHandler {
		return func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if !a.mcpScopeAllows(auth.Scope, tool) {
				return mcpError(fmt.Sprintf("当前令牌权限不足（scope=%s）：工具 %s 需要更高权限；只读令牌可调用 workspace_list / workspace_read / task_list / task_get / skill_list，写入工作区需要 full 令牌", auth.Scope, tool)), nil
			}
			return fn(mcpArgs(req)), nil
		}
	}

	srv.AddTool(&mcp.Tool{
		Name:        "workspace_list",
		Description: "列出 Badseed 工作区内的文件与目录（相对路径、大小等）；可传 project_id 访问某个项目工作区。",
		InputSchema: mcpObjectSchema(map[string]any{
			"project_id": mcpStringProp("可选，项目 ID；不传则访问主工作区"),
			"path":       mcpStringProp("可选，只返回某个子目录/路径前缀下的文件"),
		}),
	}, wrap("workspace_list", func(args map[string]any) *mcp.CallToolResult {
		root, err := a.mcpRootForProject(auth.User.ID, mcpArgString(args, "project_id"))
		if err != nil {
			return mcpError(err.Error())
		}
		entries, err := workspace.Tree(root, 600)
		if err != nil {
			return mcpError("读取工作区失败：" + err.Error())
		}
		if prefix := strings.Trim(strings.TrimSpace(mcpArgString(args, "path")), "/"); prefix != "" {
			if prefix == ".." || strings.HasPrefix(prefix, "../") || strings.Contains(prefix, "/../") {
				return mcpError("路径不合法")
			}
			filtered := make([]workspace.Entry, 0, len(entries))
			for _, e := range entries {
				if e.Path == prefix || strings.HasPrefix(e.Path, prefix+"/") {
					filtered = append(filtered, e)
				}
			}
			entries = filtered
		}
		return mcpJSON(map[string]any{"files": entries, "count": len(entries)})
	}))

	srv.AddTool(&mcp.Tool{
		Name:        "workspace_read",
		Description: "读取 Badseed 工作区里的文本文件内容，支持按行 offset/limit 分页。",
		InputSchema: mcpObjectSchema(map[string]any{
			"path":       mcpStringProp("工作区内的相对文件路径"),
			"project_id": mcpStringProp("可选，项目 ID；不传则访问主工作区"),
			"offset":     mcpIntProp("可选，起始行（从 1 开始），默认 1"),
			"limit":      mcpIntProp("可选，最多读取行数，默认 200，最大 500"),
		}, "path"),
	}, wrap("workspace_read", func(args map[string]any) *mcp.CallToolResult {
		rel := mcpArgString(args, "path")
		if rel == "" {
			return mcpError("缺少 path")
		}
		root, err := a.mcpRootForProject(auth.User.ID, mcpArgString(args, "project_id"))
		if err != nil {
			return mcpError(err.Error())
		}
		offset := mcpArgInt(args, "offset", 1)
		limit := mcpArgInt(args, "limit", 200)
		if offset < 1 {
			offset = 1
		}
		if limit < 1 || limit > 500 {
			limit = 200
		}
		text, err := workspace.Read(root, rel, offset, limit)
		if err != nil {
			return mcpError(err.Error())
		}
		_, clean, _ := workspace.Resolve(root, rel)
		return mcpJSON(map[string]any{"path": clean, "content": text, "offset": offset, "limit": limit})
	}))

	srv.AddTool(&mcp.Tool{
		Name:        "workspace_write",
		Description: "写入或覆盖 Badseed 工作区文件。需要 full 权限令牌，写入会记录审计；尝试写 .badseed 保留目录会被拒绝。",
		InputSchema: mcpObjectSchema(map[string]any{
			"path":       mcpStringProp("工作区内的相对文件路径"),
			"content":    mcpStringProp("要写入的完整文本内容，最大 1MB"),
			"project_id": mcpStringProp("可选，项目 ID；不传则写入主工作区"),
		}, "path", "content"),
	}, wrap("workspace_write", func(args map[string]any) *mcp.CallToolResult {
		rel := mcpArgString(args, "path")
		content, _ := args["content"].(string)
		if rel == "" {
			return mcpError("缺少 path")
		}
		if len(content) > 1<<20 {
			return mcpError("写入内容超过 1MB")
		}
		root, err := a.mcpRootForProject(auth.User.ID, mcpArgString(args, "project_id"))
		if err != nil {
			return mcpError(err.Error())
		}
		full, clean, err := a.workspaceWriteTarget(root, rel)
		if err != nil {
			return mcpError(err.Error())
		}
		if st, e := os.Stat(full); e == nil && st.IsDir() {
			return mcpError("目标是一个目录，不能当文件写入")
		}
		if err := workspace.CheckWriteQuota(root, full, len(content)); err != nil {
			return mcpError(err.Error())
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return mcpError("创建目录失败")
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return mcpError("写入失败")
		}
		a.audit(auth.User, "MCP 写入工作区文件", clean, fmt.Sprintf("scope=%s size=%d", auth.Scope, len(content)))
		return mcpJSON(map[string]any{"ok": true, "path": clean, "size": len(content)})
	}))

	srv.AddTool(&mcp.Tool{
		Name:        "task_list",
		Description: "查询当前账号最近的 Badseed 智能体任务列表（只读）。",
		InputSchema: mcpObjectSchema(map[string]any{
			"limit":  mcpIntProp("可选，返回数量，默认 20，最大 50"),
			"status": mcpStringProp("可选，按状态过滤：queued/running/done/error/cancelled/waiting"),
		}),
	}, wrap("task_list", func(args map[string]any) *mcp.CallToolResult {
		limit := mcpArgInt(args, "limit", 20)
		if limit < 1 || limit > 50 {
			limit = 20
		}
		tasks, err := a.st.ListAgentTasks(auth.User.ID, "", limit, false)
		if err != nil {
			return mcpError("读取任务列表失败")
		}
		status := strings.TrimSpace(mcpArgString(args, "status"))
		out := make([]map[string]any, 0, len(tasks))
		for _, t := range tasks {
			if status != "" && t.Status != status {
				continue
			}
			out = append(out, map[string]any{
				"id": t.ID, "session_id": t.SessionID, "status": t.Status, "model": t.Model, "model_name": t.ModelName,
				"prompt": truncRunes(t.Prompt, 500), "result": truncRunes(t.Result, 1500), "error": truncRunes(t.Error, 500),
				"rounds": t.Rounds, "permission_mode": t.PermissionMode, "created_at": t.CreatedAt,
				"updated_at": t.UpdatedAt, "finished_at": t.FinishedAt,
			})
		}
		return mcpJSON(map[string]any{"tasks": out, "count": len(out)})
	}))

	srv.AddTool(&mcp.Tool{
		Name:        "task_get",
		Description: "查看某个 Badseed 智能体任务的状态、结果与最近工具事件（只读）。",
		InputSchema: mcpObjectSchema(map[string]any{
			"id": mcpStringProp("智能体任务 ID"),
		}, "id"),
	}, wrap("task_get", func(args map[string]any) *mcp.CallToolResult {
		id := mcpArgString(args, "id")
		if id == "" {
			return mcpError("缺少 id")
		}
		t, err := a.st.GetAgentTask(auth.User.ID, id)
		if err != nil {
			return mcpError("任务不存在或无权限访问")
		}
		events := t.Events
		if len(events) > 30 {
			events = events[len(events)-30:]
		}
		evOut := make([]map[string]any, 0, len(events))
		for _, ev := range events {
			evOut = append(evOut, map[string]any{
				"id": ev.ID, "type": ev.Type, "name": ev.Name, "summary": truncRunes(ev.Summary, 300),
				"status": ev.Status, "approval": ev.Approval, "input": truncRunes(ev.Input, 1000),
				"output": truncRunes(ev.Output, 2000), "created_at": ev.CreatedAt, "done_at": ev.DoneAt,
			})
		}
		return mcpJSON(map[string]any{
			"id": t.ID, "session_id": t.SessionID, "status": t.Status, "model": t.Model, "model_name": t.ModelName,
			"prompt": t.Prompt, "result": truncRunes(t.Result, 8000), "error": truncRunes(t.Error, 2000),
			"rounds": t.Rounds, "permission_mode": t.PermissionMode, "created_at": t.CreatedAt,
			"updated_at": t.UpdatedAt, "finished_at": t.FinishedAt, "events": evOut,
		})
	}))

	srv.AddTool(&mcp.Tool{
		Name:        "skill_list",
		Description: "列出 Badseed 工作区当前启用的 Agent Skills 及其描述（只读）。",
		InputSchema: mcpObjectSchema(map[string]any{
			"project_id": mcpStringProp("可选，项目 ID；不传则列出主工作区技能"),
		}),
	}, wrap("skill_list", func(args map[string]any) *mcp.CallToolResult {
		root, err := a.mcpRootForProject(auth.User.ID, mcpArgString(args, "project_id"))
		if err != nil {
			return mcpError(err.Error())
		}
		skills := workspace.EnabledSkills(root)
		return mcpJSON(map[string]any{"skills": skills, "count": len(skills)})
	}))
}
