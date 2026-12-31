// Package badseed 是 Badseed 的官方 Go 客户端 SDK。
// 使用个人访问令牌（在网页「设置 → API 令牌」中创建）即可从 CLI、脚本或自己的服务调用智能体与工作区能力。
package badseed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tmaxmax/go-sse"
)

const DefaultBaseURL = "https://bs.badhope.top"

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

func New(baseURL, token string) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{BaseURL: baseURL, Token: strings.TrimSpace(token), HTTP: &http.Client{Timeout: 60 * time.Second}}
}

type APIError struct {
	Status int
	Msg    string
}

func (e *APIError) Error() string { return fmt.Sprintf("badseed api %d: %s", e.Status, e.Msg) }

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		var eb struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &eb) == nil && eb.Error != "" {
			msg = eb.Error
		}
		if msg == "" {
			msg = resp.Status
		}
		return &APIError{Status: resp.StatusCode, Msg: msg}
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("解析响应失败: %w", err)
		}
	}
	return nil
}

type Health struct {
	OK      bool   `json:"ok"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Time    int64  `json:"time"`
}

type User struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Tier  string `json:"tier"`
}

// Me 对应 GET /api/me 的完整返回：账号信息在 user 字段内，同时带角色、余额与免费额度。
type Me struct {
	User          User    `json:"user"`
	Role          string  `json:"role"`
	IsAdmin       bool    `json:"is_admin"`
	BalanceYuan   float64 `json:"balance_yuan"`
	FreeDaily     int     `json:"free_daily"`
	FreeRemaining int     `json:"free_remaining"`
	IsGuest       bool    `json:"is_guest"`
}

type SessionSummary struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	TaskID    string `json:"task_id"`
	Prompt    string `json:"prompt"`
	Status    string `json:"status"`
	UpdatedAt int64  `json:"updated_at"`
}

type Event struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Name      string `json:"name"`
	Summary   string `json:"summary"`
	Input     string `json:"input,omitempty"`
	Output    string `json:"output,omitempty"`
	Status    string `json:"status"`
	Approval  string `json:"approval,omitempty"`
	CreatedAt int64  `json:"created_at"`
	DoneAt    int64  `json:"done_at,omitempty"`
}

type FileChange struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Before int    `json:"before,omitempty"`
	After  int    `json:"after,omitempty"`
}

type Task struct {
	ID             string       `json:"id"`
	SessionID      string       `json:"session_id"`
	Prompt         string       `json:"prompt"`
	Model          string       `json:"model"`
	ModelName      string       `json:"model_name,omitempty"`
	Status         string       `json:"status"`
	Result         string       `json:"result,omitempty"`
	Error          string       `json:"error,omitempty"`
	Rounds         int          `json:"rounds,omitempty"`
	PermissionMode string       `json:"permission_mode,omitempty"`
	RolledBack     bool         `json:"rolled_back,omitempty"`
	LiveText       string       `json:"live_text,omitempty"`
	ResumePrompt   string       `json:"resume_prompt,omitempty"`
	Changes        []FileChange `json:"changes,omitempty"`
	Events         []Event      `json:"events,omitempty"`
	Subtasks       []Subtask    `json:"subtasks,omitempty"`
	Runtime        string       `json:"runtime,omitempty"`
	RuntimeLabel   string       `json:"runtime_label,omitempty"`
	RemoteRoot     string       `json:"remote_root,omitempty"`
	CreatedAt      int64        `json:"created_at"`
	UpdatedAt      int64        `json:"updated_at"`
	FinishedAt     int64        `json:"finished_at,omitempty"`
}

// Subtask 是主任务通过 task 工具启动的子智能体任务，用于任务树与多任务面板展示。
type Subtask struct {
	ID          string `json:"id"`
	Description string `json:"description,omitempty"`
	Mode        string `json:"mode"`
	Model       string `json:"model,omitempty"`
	ModelName   string `json:"model_name,omitempty"`
	Status      string `json:"status"`
	Result      string `json:"result,omitempty"`
	Error       string `json:"error,omitempty"`
	Rounds      int    `json:"rounds,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	FinishedAt  int64  `json:"finished_at,omitempty"`
}

type Version struct {
	Seq       int    `json:"seq"`
	Label     string `json:"label"`
	CreatedAt int64  `json:"created_at"`
	Baseline  bool   `json:"baseline,omitempty"`
}

type FileEntry struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time,omitempty"`
	Preview bool   `json:"preview"`
	Ext     string `json:"ext,omitempty"`
}

type CreateTaskInput struct {
	SessionID      string `json:"session_id,omitempty"`
	Message        string `json:"message"`
	Model          string `json:"model,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	// ProjectID 可选：把任务放进某个工作组（多项目工作区）；留空沿用会话已绑定的项目。
	ProjectID string `json:"project_id,omitempty"`
	// Reasoning 可选：low / medium / high，推理强度提示。
	Reasoning string `json:"reasoning,omitempty"`
	// Goal 为 true 时启用目标模式：拆解步骤、逐步验收，结束后由独立验收员核验。
	Goal bool `json:"goal,omitempty"`
	// SandboxOffline 为 true 时在断网沙箱中执行任务。
	SandboxOffline bool `json:"sandbox_offline,omitempty"`
	// Isolated 为 true 时在独立 git worktree 中执行任务，便于并行开发与审阅合并。
	Isolated bool `json:"isolated,omitempty"`
	// CallbackURL 可选：任务完成/失败/取消后向这个公网地址 POST task.finished 事件（带 HMAC 签名）。
	CallbackURL string `json:"callback_url,omitempty"`
	// ExtraSystemPrompt 可选：追加到系统提示词末尾的额外指令（例如 ACP 编辑器 systemPrompt append 模式）。
	// 只能补充，不能覆盖内置安全规则与工具约束。
	ExtraSystemPrompt string `json:"extra_system_prompt,omitempty"`
}

func (c *Client) Health(ctx context.Context) (Health, error) {
	var out Health
	return out, c.do(ctx, http.MethodGet, "/api/health", nil, &out)
}

func (c *Client) Me(ctx context.Context) (Me, error) {
	var out Me
	return out, c.do(ctx, http.MethodGet, "/api/me", nil, &out)
}

func (c *Client) ListSessions(ctx context.Context) ([]SessionSummary, error) {
	return c.ListSessionsPage(ctx, 0, 0)
}

// ListSessionsPage 分页读取工作区会话摘要；limit<=100，offset 为结果偏移，0 表示由服务端默认。
func (c *Client) ListSessionsPage(ctx context.Context, limit, offset int) ([]SessionSummary, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	path := "/api/agent/sessions"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var out struct {
		Sessions []SessionSummary `json:"sessions"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Sessions, nil
}

func (c *Client) ListTasks(ctx context.Context, sessionID string, limit int) ([]Task, error) {
	q := url.Values{}
	if sessionID != "" {
		q.Set("session_id", sessionID)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	path := "/api/agent/tasks"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var out struct {
		Tasks []Task `json:"tasks"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Tasks, nil
}

type CreateTaskResult struct {
	Task           Task   `json:"task"`
	SessionID      string `json:"session_id"`
	CallbackSecret string `json:"callback_secret,omitempty"`
}

func (c *Client) CreateTask(ctx context.Context, in CreateTaskInput) (CreateTaskResult, error) {
	var out CreateTaskResult
	return out, c.do(ctx, http.MethodPost, "/api/agent/tasks", in, &out)
}

func (c *Client) GetTask(ctx context.Context, id string) (Task, error) {
	var out struct {
		Task Task `json:"task"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/agent/tasks/"+url.PathEscape(id), nil, &out); err != nil {
		return Task{}, err
	}
	return out.Task, nil
}

func (c *Client) CancelTask(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/api/agent/tasks/"+url.PathEscape(id)+"/cancel", map[string]any{}, nil)
}

func (c *Client) Approve(ctx context.Context, taskID string, eventID int64, allow bool) error {
	decision := "deny"
	if allow {
		decision = "allow"
	}
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/api/agent/tasks/%s/events/%d/approval", url.PathEscape(taskID), eventID), map[string]any{"decision": decision}, nil)
}

func (c *Client) Versions(ctx context.Context, taskID string) ([]Version, error) {
	var out struct {
		Versions []Version `json:"versions"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/agent/tasks/"+url.PathEscape(taskID)+"/versions", nil, &out); err != nil {
		return nil, err
	}
	return out.Versions, nil
}

func (c *Client) RestoreVersion(ctx context.Context, taskID string, seq int) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/api/agent/tasks/%s/versions/%d/restore", url.PathEscape(taskID), seq), map[string]any{}, nil)
}

func (c *Client) ListFiles(ctx context.Context) ([]FileEntry, error) {
	var out struct {
		Files []FileEntry `json:"files"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/workspace/files", nil, &out); err != nil {
		return nil, err
	}
	return out.Files, nil
}

// WriteFile 写入或覆盖工作区文件（原始字节，最大 4MB；不能写 .badseed 保留目录）。
func (c *Client) WriteFile(ctx context.Context, path string, content []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.BaseURL+"/api/workspace/file?path="+url.QueryEscape(path), bytes.NewReader(content))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		var eb struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &eb) == nil && eb.Error != "" {
			msg = eb.Error
		}
		return &APIError{Status: resp.StatusCode, Msg: msg}
	}
	return nil
}

// DeleteFile 删除工作区里的单个文件。
func (c *Client) DeleteFile(ctx context.Context, path string) error {
	return c.do(ctx, http.MethodDelete, "/api/workspace/file?path="+url.QueryEscape(path), nil, nil)
}

// UploadFile 以 multipart 上传文件到工作区（最大 10MB）。targetPath 为空时用文件名，以 / 结尾表示目录。
func (c *Client) UploadFile(ctx context.Context, targetPath, filename string, data []byte) error {
	if filename == "" {
		filename = "file.bin"
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if targetPath != "" {
		_ = mw.WriteField("path", targetPath)
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return err
	}
	if _, err := fw.Write(data); err != nil {
		return err
	}
	_ = mw.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/workspace/upload", &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		var eb struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &eb) == nil && eb.Error != "" {
			msg = eb.Error
		}
		return &APIError{Status: resp.StatusCode, Msg: msg}
	}
	return nil
}

// ReadFile 读取工作区文本文件（该接口直接返回文件原文而不是 JSON）。
func (c *Client) ReadFile(ctx context.Context, path string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/workspace/file?path="+url.QueryEscape(path), nil)
	if err != nil {
		return "", err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		var eb struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &eb) == nil && eb.Error != "" {
			msg = eb.Error
		}
		return "", &APIError{Status: resp.StatusCode, Msg: msg}
	}
	return string(raw), nil
}

// StreamTask 通过 SSE 实时订阅任务（工具事件、审批等待、实时文本、终态结果），收到终态后返回。
// SSE 帧解析交给 go-sse，不再手写 data:/event:/空行状态机。
func (c *Client) StreamTask(ctx context.Context, id string, onUpdate func(Task)) (Task, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(runCtx, http.MethodGet, c.BaseURL+"/api/agent/tasks/"+url.PathEscape(id)+"/events/stream", nil)
	if err != nil {
		return Task{}, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	hc := &http.Client{}
	if c.HTTP != nil {
		hc.Transport = c.HTTP.Transport
	}
	validator := func(resp *http.Response) error {
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return nil
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		msg := strings.TrimSpace(string(raw))
		var eb struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &eb) == nil && eb.Error != "" {
			msg = eb.Error
		}
		return &APIError{Status: resp.StatusCode, Msg: msg}
	}
	conn := (&sse.Client{HTTPClient: hc, ResponseValidator: validator}).NewConnection(req)
	conn.Buffer(make([]byte, 0, 64<<10), 1<<20)
	var last Task
	terminal := false
	conn.SubscribeToAll(func(ev sse.Event) {
		if ev.Type != "" && ev.Type != "task" {
			return
		}
		var t Task
		if json.Unmarshal([]byte(ev.Data), &t) != nil {
			return
		}
		last = t
		if onUpdate != nil {
			onUpdate(t)
		}
		if t.Status == "done" || t.Status == "error" || t.Status == "cancelled" {
			terminal = true
			cancel()
		}
	})
	err = conn.Connect()
	if terminal {
		return last, nil
	}
	if err != nil {
		if last.Status == "" {
			return last, err
		}
		return last, nil
	}
	if last.Status == "" {
		return last, io.EOF
	}
	return last, nil
}

// WaitTask 轮询任务直到结束（done / error / cancelled），onUpdate 可为 nil。
func (c *Client) WaitTask(ctx context.Context, id string, interval time.Duration, onUpdate func(Task)) (Task, error) {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	last := ""
	for {
		t, err := c.GetTask(ctx, id)
		if err != nil {
			return t, err
		}
		key := t.Status + "|" + strconv.Itoa(len(t.Events)) + "|" + t.LiveText
		if onUpdate != nil && key != last {
			onUpdate(t)
			last = key
		}
		switch t.Status {
		case "done", "error", "cancelled":
			return t, nil
		}
		select {
		case <-ctx.Done():
			return t, ctx.Err()
		case <-ticker.C:
		}
	}
}

func IsUnauthorized(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusUnauthorized
}

// ModelInfo 是 /api/models 返回的可用模型（平台模型与自有模型）。
type ModelInfo struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Available         bool    `json:"available"`
	Mine              bool    `json:"mine,omitempty"`
	UnavailableReason string  `json:"unavailable_reason,omitempty"`
	PricePerK         float64 `json:"price_per_k"`
	Context           int     `json:"context,omitempty"`
}

// ListModels 列出当前账号可用模型（平台与自有）。
func (c *Client) ListModels(ctx context.Context) ([]ModelInfo, error) {
	var out struct {
		Models []ModelInfo `json:"models"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/models", nil, &out); err != nil {
		return nil, err
	}
	return out.Models, nil
}

// ProjectInfo 是工作组（多项目工作区）摘要。
type ProjectInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Dir       string `json:"dir,omitempty"`
	Threads   int    `json:"threads,omitempty"`
	UpdatedAt int64  `json:"updated_at,omitempty"`
}

// ListProjects 列出当前账号的工作组项目。
func (c *Client) ListProjects(ctx context.Context) ([]ProjectInfo, error) {
	var out struct {
		Projects []ProjectInfo `json:"projects"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/projects", nil, &out); err != nil {
		return nil, err
	}
	return out.Projects, nil
}

// SessionDetail 是会话详情与历史消息，用于交互式终端的 /resume。
type SessionDetail struct {
	Session struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		ModelID   string `json:"model_id"`
		ProjectID string `json:"project_id,omitempty"`
		Kind      string `json:"kind,omitempty"`
	} `json:"session"`
	Messages []struct {
		ID        int64  `json:"id"`
		Role      string `json:"role"`
		Content   string `json:"content"`
		Model     string `json:"model,omitempty"`
		CreatedAt int64  `json:"created_at"`
	} `json:"messages"`
}

// RenameSession 重命名一个会话。
func (c *Client) RenameSession(ctx context.Context, id, title string) error {
	return c.do(ctx, http.MethodPatch, "/api/sessions/"+url.PathEscape(id), map[string]any{"title": title}, nil)
}

// DeleteSession 删除一个会话及其消息历史。
func (c *Client) DeleteSession(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/sessions/"+url.PathEscape(id), nil, nil)
}

// GetSessionDetail 读取会话摘要与历史消息。
func (c *Client) GetSessionDetail(ctx context.Context, id string) (SessionDetail, error) {
	var out SessionDetail
	return out, c.do(ctx, http.MethodGet, "/api/sessions/"+url.PathEscape(id), nil, &out)
}

// SearchSessions 按关键词与可选工作组筛选当前账号的智能体会话（GET /api/agent/sessions?q=&project_id=）。
func (c *Client) SearchSessions(ctx context.Context, q, projectID string) ([]SessionSummary, error) {
	vals := url.Values{}
	if s := strings.TrimSpace(q); s != "" {
		vals.Set("q", s)
	}
	if p := strings.TrimSpace(projectID); p != "" {
		vals.Set("project_id", p)
	}
	path := "/api/agent/sessions"
	if enc := vals.Encode(); enc != "" {
		path += "?" + enc
	}
	var out struct {
		Sessions []SessionSummary `json:"sessions"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Sessions, nil
}

// ListWorkspaceFiles 列出当前账号工作区（或指定工作组）里可引用的文件与目录。
func (c *Client) ListWorkspaceFiles(ctx context.Context, projectID string) ([]FileEntry, error) {
	vals := url.Values{}
	if p := strings.TrimSpace(projectID); p != "" {
		vals.Set("project_id", p)
	}
	path := "/api/workspace/files"
	if enc := vals.Encode(); enc != "" {
		path += "?" + enc
	}
	var out struct {
		Files []FileEntry `json:"files"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Files, nil
}

// TaskChangeHunk 是任务改动文件内的一个可独立复核的差异块。
type TaskChangeHunk struct {
	Index    int    `json:"index"`
	Key      string `json:"key"`
	Header   string `json:"header"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
	Accepted bool   `json:"accepted"`
}

// TaskChange 是某个任务相对快照的一个文件改动及复核状态。
type TaskChange struct {
	Path          string           `json:"path"`
	Status        string           `json:"status"`
	Diff          string           `json:"diff"`
	CanRollback   bool             `json:"can_rollback"`
	CanHunk       bool             `json:"can_hunk"`
	Hunks         []TaskChangeHunk `json:"hunks"`
	FileAccepted  bool             `json:"file_accepted"`
	AcceptedHunks int              `json:"accepted_hunks"`
	TotalHunks    int              `json:"total_hunks"`
}

// TaskChanges 是任务改动复核列表与是否可回滚的汇总。
type TaskChanges struct {
	Changes     []TaskChange `json:"changes"`
	CanRollback bool         `json:"can_rollback"`
	RolledBack  bool         `json:"rolled_back"`
}

// ReviewTarget 指定一次接受或拒绝的目标；HunkKey 留空表示整个文件。
type ReviewTarget struct {
	Path    string `json:"path"`
	HunkKey string `json:"hunk_key,omitempty"`
}

// GetTaskChanges 读取任务改动文件与复核状态（GET /api/agent/tasks/{id}/changes）。
func (c *Client) GetTaskChanges(ctx context.Context, taskID string) (TaskChanges, error) {
	var out TaskChanges
	err := c.do(ctx, http.MethodGet, "/api/agent/tasks/"+url.PathEscape(taskID)+"/changes", nil, &out)
	return out, err
}

// ReviewTaskChanges 接受或拒绝任务改动（POST /api/agent/tasks/{id}/review）。
// all=true 时对全部改动执行同一动作；items 非空时只处理指定文件或差异块。
func (c *Client) ReviewTaskChanges(ctx context.Context, taskID, action string, items []ReviewTarget, all bool) (TaskChanges, error) {
	body := map[string]any{"action": action, "all": all}
	if len(items) > 0 {
		body["items"] = items
	}
	var out TaskChanges
	err := c.do(ctx, http.MethodPost, "/api/agent/tasks/"+url.PathEscape(taskID)+"/review", body, &out)
	return out, err
}
