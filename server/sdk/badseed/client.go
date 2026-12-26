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
	CreatedAt      int64        `json:"created_at"`
	UpdatedAt      int64        `json:"updated_at"`
	FinishedAt     int64        `json:"finished_at,omitempty"`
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
	Preview bool   `json:"preview"`
	Ext     string `json:"ext,omitempty"`
}

type CreateTaskInput struct {
	SessionID      string `json:"session_id,omitempty"`
	Message        string `json:"message"`
	Model          string `json:"model,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	// CallbackURL 可选：任务完成/失败/取消后向这个公网地址 POST task.finished 事件（带 HMAC 签名）。
	CallbackURL string `json:"callback_url,omitempty"`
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
	var out struct {
		Sessions []SessionSummary `json:"sessions"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/agent/sessions", nil, &out); err != nil {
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
