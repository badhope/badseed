package acpserver

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coder/acp-go-sdk"

	sdk "badseed.local/sdk/badseed"
)

const (
	sessionListPageSize    = 50
	sessionBackendPageSize = 100
	sessionBackendMaxPages = 50
)

// ListSessions 把 Badseed 历史会话以 ACP session/list 暴露。
// 会话的工作目录在 ACP 适配器内存中记录；未在本进程加载过的历史会话使用适配器启动目录，
// 从而让编辑器打开同一工作区时可以直接看到并 resume/load 这些会话。
func (a *agent) ListSessions(ctx context.Context, params acp.ListSessionsRequest) (acp.ListSessionsResponse, error) {
	filterCwd := ""
	if params.Cwd != nil {
		filterCwd = strings.TrimSpace(*params.Cwd)
		if filterCwd != "" && !filepath.IsAbs(filterCwd) {
			return acp.ListSessionsResponse{}, acp.NewInvalidParams("cwd 必须是绝对路径")
		}
	}
	offset := 0
	if params.Cursor != nil && strings.TrimSpace(*params.Cursor) != "" {
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(*params.Cursor))
		if err != nil {
			return acp.ListSessionsResponse{}, acp.NewInvalidParams("无效的 cursor")
		}
		n, err := strconv.Atoi(string(raw))
		if err != nil || n < 0 {
			return acp.ListSessionsResponse{}, acp.NewInvalidParams("无效的 cursor")
		}
		offset = n
	}

	summaries := make([]sdk.SessionSummary, 0, sessionListPageSize)
	for page := 0; page < sessionBackendMaxPages; page++ {
		batch, err := a.client.ListSessionsPage(ctx, sessionBackendPageSize, page*sessionBackendPageSize)
		if err != nil {
			return acp.ListSessionsResponse{}, mapErr(err)
		}
		summaries = append(summaries, batch...)
		if len(batch) < sessionBackendPageSize {
			break
		}
	}
	type candidate struct {
		info  acp.SessionInfo
		order int
	}
	candidates := make([]candidate, 0, len(summaries))
	for i, sum := range summaries {
		id := strings.TrimSpace(sum.SessionID)
		if id == "" {
			continue
		}
		cwd := a.sessionCwdByID(id)
		if filterCwd != "" && cwd != filepath.Clean(filterCwd) {
			continue
		}
		info := acp.SessionInfo{
			SessionId: acp.SessionId(id),
			Cwd:       cwd,
		}
		if title := strings.TrimSpace(sum.Title); title != "" {
			info.Title = acp.Ptr(title)
		} else if prompt := singleLineTitle(sum.Prompt); prompt != "" {
			info.Title = acp.Ptr(prompt)
		}
		if sum.UpdatedAt > 0 {
			info.UpdatedAt = acp.Ptr(time.Unix(sum.UpdatedAt, 0).UTC().Format(time.RFC3339))
		}
		candidates = append(candidates, candidate{info: info, order: i})
	}

	if offset > len(candidates) {
		offset = len(candidates)
	}
	end := offset + sessionListPageSize
	if end > len(candidates) {
		end = len(candidates)
	}
	page := make([]acp.SessionInfo, 0, end-offset)
	for _, c := range candidates[offset:end] {
		page = append(page, c.info)
	}
	resp := acp.ListSessionsResponse{Sessions: page}
	if end < len(candidates) {
		cursor := base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(end)))
		resp.NextCursor = &cursor
	}
	return resp, nil
}

// DeleteSession 删除 Badseed 中的会话历史，并清理本地活动会话状态。
func (a *agent) DeleteSession(ctx context.Context, params acp.DeleteSessionRequest) (acp.DeleteSessionResponse, error) {
	id := strings.TrimSpace(string(params.SessionId))
	if id == "" {
		return acp.DeleteSessionResponse{}, acp.NewInvalidParams("sessionId 不能为空")
	}
	if err := a.client.DeleteSession(ctx, id); err != nil {
		return acp.DeleteSessionResponse{}, mapErr(err)
	}
	a.mu.Lock()
	s := a.sessions[id]
	delete(a.sessions, id)
	a.mu.Unlock()
	a.stopSessionTurn(s)
	return acp.DeleteSessionResponse{}, nil
}

// ResumeSession 恢复已有会话但不回放历史消息，可同时应用初始配置项。
func (a *agent) ResumeSession(ctx context.Context, params acp.ResumeSessionRequest) (acp.ResumeSessionResponse, error) {
	id := strings.TrimSpace(string(params.SessionId))
	cwd := strings.TrimSpace(params.Cwd)
	if id == "" {
		return acp.ResumeSessionResponse{}, acp.NewInvalidParams("sessionId 不能为空")
	}
	if cwd == "" || !filepath.IsAbs(cwd) {
		return acp.ResumeSessionResponse{}, acp.NewInvalidParams("cwd 必须是绝对路径")
	}
	if err := validateInitialConfigOptions(params.ConfigOptions); err != nil {
		return acp.ResumeSessionResponse{}, err
	}
	systemPrompt, err := parseSystemPrompt(params.SystemPrompt)
	if err != nil {
		return acp.ResumeSessionResponse{}, err
	}
	if params.SystemPrompt == nil {
		if old := a.getSession(id); old != nil {
			a.mu.Lock()
			systemPrompt = old.systemPrompt
			a.mu.Unlock()
		}
	}
	detail, err := a.client.GetSessionDetail(ctx, id)
	if err != nil {
		return acp.ResumeSessionResponse{}, mapErr(err)
	}
	s := &sessionState{
		id:           detail.Session.ID,
		cwd:          filepath.Clean(cwd),
		projectID:    strings.TrimSpace(detail.Session.ProjectID),
		model:        strings.TrimSpace(detail.Session.ModelID),
		mode:         a.opts.Mode,
		reasoning:    a.opts.Reasoning,
		goal:         a.opts.Goal,
		offline:      a.opts.Offline,
		systemPrompt: systemPrompt,
	}
	if s.id == "" {
		s.id = id
	}
	a.applyConfigOptions(ctx, s, params.ConfigOptions)
	if old := a.putSession(s); old != nil {
		a.stopSessionTurn(old)
	}
	return acp.ResumeSessionResponse{
		Modes:         modeState(s.mode),
		ConfigOptions: a.buildConfigOptions(ctx, s),
	}, nil
}

// validateInitialConfigOptions 检查恢复会话时携带的初始配置项是否畸形或重复。
func validateInitialConfigOptions(options []acp.InitialSessionConfigOption) error {
	seen := map[string]bool{}
	for _, opt := range options {
		var configID string
		switch {
		case opt.ValueId != nil:
			configID = strings.TrimSpace(string(opt.ValueId.ConfigId))
		case opt.Boolean != nil:
			configID = strings.TrimSpace(string(opt.Boolean.ConfigId))
		}
		if configID == "" {
			return acp.NewInvalidParams("配置项缺少 configId")
		}
		if seen[configID] {
			return acp.NewInvalidParams("配置项重复：" + configID)
		}
		seen[configID] = true
	}
	return nil
}

// sessionCwd 返回活动会话记录的工作目录，历史会话回落到适配器启动目录。
func (a *agent) sessionCwdByID(id string) string {
	a.mu.Lock()
	s := a.sessions[id]
	cwd := ""
	if s != nil {
		cwd = s.cwd
	}
	a.mu.Unlock()
	if cwd == "" {
		return a.defaultCwd()
	}
	return cwd
}

func singleLineTitle(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > 60 {
		return string(runes[:60]) + "…"
	}
	return text
}
