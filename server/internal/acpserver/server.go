// Package acpserver 通过 Agent Client Protocol（ACP）把 Badseed 智能体接入 Zed 等编辑器。
// 协议编解码、会话生命周期与取消语义由 github.com/coder/acp-go-sdk 处理；
// Badseed 会话、任务 SSE、工具审批与工作区能力全部复用现有官方 Go SDK/HTTP API，
// 不复制业务逻辑，也不手写 JSON-RPC 协议层。
package acpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	acp "github.com/coder/acp-go-sdk"

	"badseed.local/internal/version"
	sdk "badseed.local/sdk/badseed"
)

// Options 是 ACP 适配器的启动默认值；编辑器可在 session/new 与 session/set_mode 中覆盖模式。
type Options struct {
	// Project 是 Badseed 工作组 ID 或名称；留空、0、none、主工作区 表示主工作区。
	Project string
	// Model 是默认模型 ID；留空沿用 Badseed 默认模型。
	Model string
	// Mode 是默认权限模式：auto、confirm 或 plan。
	Mode string
	// Reasoning 是推理强度：low、medium、high 或留空。
	Reasoning string
	// Goal 为 true 时启用目标模式（拆解步骤并验收）。
	Goal bool
	// Offline 为 true 时在断网沙箱中执行任务。
	Offline bool
	// Cwd 是编辑器工作目录的兜底值；留空时取进程当前目录，用于 session/list 展示与 cwd 过滤。
	Cwd string
}

type agent struct {
	client       *sdk.Client
	opts         Options
	agentVersion string
	conn         atomic.Pointer[acp.AgentSideConnection]

	mu         sync.Mutex
	sessions   map[string]*sessionState
	clientCaps acp.ClientCapabilities
}

type sessionState struct {
	id           string
	cwd          string
	projectID    string
	model        string
	mode         string
	reasoning    string
	goal         bool
	offline      bool
	systemPrompt string // ACP session/systemPrompt append 模式内容；仅作为额外系统指令，不覆盖内置规则

	// sendMu 让同一会话的 session/update 通知按顺序写出（例如 load 回放不会与实时更新交错）。
	// 锁顺序：sendMu → agent.mu；持锁期间不调用需要等待客户端响应的 ACP 方法。
	sendMu sync.Mutex

	// 以下字段由 agent.mu 保护。
	turn          *turnState
	cancelTurn    context.CancelFunc
	cancelBackend func()
	taskID        string
}

var (
	_ acp.Agent       = (*agent)(nil)
	_ acp.AgentLoader = (*agent)(nil)
)

// Serve 在 stdin/stdout 上运行 ACP Agent，阻塞直到客户端断开（EOF）或 ctx 取消。
// stdout 只输出 ACP JSON-RPC 消息；诊断信息应由调用方写到 stderr。
func Serve(ctx context.Context, in io.Reader, out io.Writer, client *sdk.Client, opts Options) error {
	if client == nil {
		return errors.New("acpserver: 需要 Badseed SDK 客户端")
	}
	opts.Mode = normalizeMode(opts.Mode)
	if !validMode(opts.Mode) {
		return fmt.Errorf("acpserver: 不支持的权限模式 %q", opts.Mode)
	}
	opts.Reasoning = strings.ToLower(strings.TrimSpace(opts.Reasoning))
	if opts.Reasoning != "" && !validReasoning(opts.Reasoning) {
		return fmt.Errorf("acpserver: 不支持的推理强度 %q", opts.Reasoning)
	}
	opts.Cwd = strings.TrimSpace(opts.Cwd)
	if opts.Cwd == "" {
		if wd, err := os.Getwd(); err == nil {
			opts.Cwd = wd
		}
	}
	if opts.Cwd != "" && !filepath.IsAbs(opts.Cwd) {
		if abs, err := filepath.Abs(opts.Cwd); err == nil {
			opts.Cwd = abs
		}
	}
	a := &agent{
		client:       client,
		opts:         opts,
		agentVersion: version.Version,
		sessions:     map[string]*sessionState{},
	}
	// acp-go-sdk v0.20.0 的 NewAgentSideConnection 会在构造器中启动读取协程，而连接字段在构造器返回前才赋值；
	// 这里给入站流加一道门，等构造与 logger 设置完成后再放行，避免极快到达的 JSON-RPC 触发 SDK 内部竞态。
	gate := make(chan struct{})
	conn := acp.NewAgentSideConnection(a, out, &gatedReader{r: in, ready: gate})
	// stderr 只保留告警及以上，避免 SDK 的 INFO 日志干扰编辑器诊断面板。
	conn.SetLogger(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	a.conn.Store(conn)
	close(gate)
	select {
	case <-conn.Done():
		a.stopAllSessions()
		return nil
	case <-ctx.Done():
		a.stopAllSessions()
		return ctx.Err()
	}
}

type gatedReader struct {
	r     io.Reader
	ready chan struct{}
}

func (g *gatedReader) Read(p []byte) (int, error) {
	<-g.ready
	return g.r.Read(p)
}

func normalizeMode(mode string) string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		return "auto"
	}
	return mode
}

func validMode(mode string) bool {
	return mode == "auto" || mode == "confirm" || mode == "plan"
}

func validReasoning(v string) bool {
	return v == "low" || v == "medium" || v == "high"
}

func (a *agent) getSession(id string) *sessionState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[id]
}

func (a *agent) putSession(s *sessionState) *sessionState {
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.sessions[s.id]
	a.sessions[s.id] = s
	return old
}

func (a *agent) stopSessionTurn(s *sessionState) {
	if s == nil {
		return
	}
	a.mu.Lock()
	cancel := s.cancelTurn
	backend := s.cancelBackend
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if backend != nil {
		backend()
	}
}

func (a *agent) stopAllSessions() {
	a.mu.Lock()
	states := make([]*sessionState, 0, len(a.sessions))
	for _, s := range a.sessions {
		states = append(states, s)
	}
	a.sessions = map[string]*sessionState{}
	a.mu.Unlock()
	for _, s := range states {
		a.stopSessionTurn(s)
	}
}

func sessionNotFound(id acp.SessionId) error {
	return acp.NewRequestError(-32002, "Resource not found", map[string]any{"sessionId": string(id)})
}

func invalidParams(msg string) error {
	return acp.NewInvalidParams(map[string]any{"error": msg})
}

// mapErr 把 Badseed SDK/HTTP/上下文错误映射为 ACP JSON-RPC 错误。
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var re *acp.RequestError
	if errors.As(err, &re) {
		return re
	}
	var ae *sdk.APIError
	if errors.As(err, &ae) {
		data := map[string]any{"error": ae.Msg}
		switch ae.Status {
		case 400, 422:
			return acp.NewInvalidParams(data)
		case 401, 403:
			return acp.NewAuthRequired(map[string]any{"error": ae.Msg, "hint": "请检查 BADSEED_TOKEN / --token 是否有效"})
		case 404:
			return acp.NewRequestError(-32002, "Resource not found", data)
		case 409:
			return acp.NewRequestError(-32009, "Conflict", data)
		case 429:
			return acp.NewRequestError(-32029, "Rate limited", data)
		default:
			if ae.Status >= 500 {
				return acp.NewRequestError(-32000, "Badseed upstream error", data)
			}
		}
		return acp.NewRequestError(-32000, "Badseed request failed", data)
	}
	if errors.Is(err, context.Canceled) {
		return acp.NewRequestCancelled(map[string]any{"error": "request cancelled"})
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return acp.NewRequestError(-32000, "Request timed out", map[string]any{"error": err.Error()})
	}
	return acp.NewInternalError(map[string]any{"error": err.Error()})
}

func (a *agent) connection() (*acp.AgentSideConnection, error) {
	conn := a.conn.Load()
	if conn == nil {
		return nil, acp.NewInternalError(map[string]any{"error": "ACP 连接尚未就绪"})
	}
	return conn, nil
}

// sendUpdate 在会话的 sendMu 保护下发送一条 session/update 通知。
func (a *agent) sendUpdate(ctx context.Context, s *sessionState, update acp.SessionUpdate) error {
	if s == nil {
		return acp.NewInternalError(map[string]any{"error": "缺少会话"})
	}
	conn, err := a.connection()
	if err != nil {
		return err
	}
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	return conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: acp.SessionId(s.id),
		Update:    update,
	})
}

func modeState(mode string) *acp.SessionModeState {
	return &acp.SessionModeState{
		CurrentModeId: acp.SessionModeId(mode),
		AvailableModes: []acp.SessionMode{
			{
				Id:          acp.SessionModeId("auto"),
				Name:        "自动",
				Description: acp.Ptr("自动执行工具调用，无需逐次确认"),
			},
			{
				Id:          acp.SessionModeId("confirm"),
				Name:        "确认",
				Description: acp.Ptr("敏感工具调用前通过 ACP 权限请求确认"),
			},
			{
				Id:          acp.SessionModeId("plan"),
				Name:        "规划",
				Description: acp.Ptr("先分析并给出计划，不直接修改工作区"),
			},
		},
	}
}

func (a *agent) Initialize(ctx context.Context, params acp.InitializeRequest) (acp.InitializeResponse, error) {
	a.mu.Lock()
	a.clientCaps = params.ClientCapabilities
	a.mu.Unlock()
	return acp.InitializeResponse{
		ProtocolVersion: acp.ProtocolVersionNumber,
		AgentInfo: &acp.Implementation{
			Name:    "badseed",
			Title:   acp.Ptr("Badseed"),
			Version: a.agentVersion,
		},
		AgentCapabilities: acp.AgentCapabilities{
			LoadSession: true,
			PromptCapabilities: acp.PromptCapabilities{
				EmbeddedContext: true,
			},
			SessionCapabilities: acp.SessionCapabilities{
				Close:        &acp.SessionCloseCapabilities{},
				List:         &acp.SessionListCapabilities{},
				Delete:       &acp.SessionDeleteCapabilities{},
				Resume:       &acp.SessionResumeCapabilities{},
				Options:      &acp.SessionOptionsCapabilities{},
				SystemPrompt: &acp.SessionSystemPromptCapabilities{},
			},
		},
		AuthMethods: []acp.AuthMethod{},
	}, nil
}

func (a *agent) Authenticate(ctx context.Context, params acp.AuthenticateRequest) (acp.AuthenticateResponse, error) {
	return acp.AuthenticateResponse{}, nil
}

func (a *agent) Logout(ctx context.Context, params acp.LogoutRequest) (acp.LogoutResponse, error) {
	return acp.LogoutResponse{}, acp.NewMethodNotFound("logout")
}

func (a *agent) NewSession(ctx context.Context, params acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	systemPrompt, err := parseSystemPrompt(params.SystemPrompt)
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	projectID, err := a.resolveProject(ctx, a.opts.Project)
	if err != nil {
		return acp.NewSessionResponse{}, mapErr(err)
	}
	var out struct {
		Session struct {
			ID string `json:"id"`
		} `json:"session"`
	}
	if err := a.client.Do(ctx, "POST", "/api/sessions", map[string]any{}, &out); err != nil {
		return acp.NewSessionResponse{}, mapErr(err)
	}
	if strings.TrimSpace(out.Session.ID) == "" {
		return acp.NewSessionResponse{}, acp.NewInternalError(map[string]any{"error": "Badseed 创建会话未返回 session id"})
	}
	s := &sessionState{
		id:           out.Session.ID,
		cwd:          params.Cwd,
		projectID:    projectID,
		model:        a.opts.Model,
		mode:         a.opts.Mode,
		reasoning:    a.opts.Reasoning,
		goal:         a.opts.Goal,
		offline:      a.opts.Offline,
		systemPrompt: systemPrompt,
	}
	// sessionCapabilities.options：初始配置项按顺序应用，未知 id/类型或不合法值按规范忽略。
	a.applyConfigOptions(ctx, s, params.ConfigOptions)
	if old := a.putSession(s); old != nil {
		a.stopSessionTurn(old)
	}
	return acp.NewSessionResponse{
		SessionId:     acp.SessionId(s.id),
		Modes:         modeState(s.mode),
		ConfigOptions: a.buildConfigOptions(ctx, s),
	}, nil
}

// LoadSession 接入 Badseed 已有会话，并按 ACP 要求先回放历史消息再返回。
func (a *agent) LoadSession(ctx context.Context, params acp.LoadSessionRequest) (acp.LoadSessionResponse, error) {
	id := strings.TrimSpace(string(params.SessionId))
	if id == "" {
		return acp.LoadSessionResponse{}, invalidParams("缺少 sessionId")
	}
	systemPrompt, err := parseSystemPrompt(params.SystemPrompt)
	if err != nil {
		return acp.LoadSessionResponse{}, err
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
		var ae *sdk.APIError
		if errors.As(err, &ae) && ae.Status == 404 {
			return acp.LoadSessionResponse{}, sessionNotFound(params.SessionId)
		}
		return acp.LoadSessionResponse{}, mapErr(err)
	}
	projectID := strings.TrimSpace(detail.Session.ProjectID)
	if projectID == "" {
		projectID, err = a.resolveProject(ctx, a.opts.Project)
		if err != nil {
			return acp.LoadSessionResponse{}, mapErr(err)
		}
	}
	model := strings.TrimSpace(a.opts.Model)
	if model == "" {
		model = strings.TrimSpace(detail.Session.ModelID)
	}
	s := &sessionState{
		id:           id,
		cwd:          params.Cwd,
		projectID:    projectID,
		model:        model,
		mode:         a.opts.Mode,
		reasoning:    a.opts.Reasoning,
		goal:         a.opts.Goal,
		offline:      a.opts.Offline,
		systemPrompt: systemPrompt,
	}

	// 回放期间持有 sendMu，保证历史消息与后续实时更新不会交错。
	if old := a.getSession(id); old != nil {
		a.stopSessionTurn(old)
	}
	conn, err := a.connection()
	if err != nil {
		return acp.LoadSessionResponse{}, err
	}
	s.sendMu.Lock()
	for _, m := range detail.Messages {
		text := m.Content
		if strings.TrimSpace(text) == "" {
			continue
		}
		var update acp.SessionUpdate
		switch strings.ToLower(strings.TrimSpace(m.Role)) {
		case "user":
			update = acp.UpdateUserMessageText(text)
		case "assistant", "agent":
			update = acp.UpdateAgentMessageText(text)
		default:
			continue
		}
		if err := conn.SessionUpdate(ctx, acp.SessionNotification{
			SessionId: params.SessionId,
			Update:    update,
		}); err != nil {
			s.sendMu.Unlock()
			return acp.LoadSessionResponse{}, err
		}
	}
	s.sendMu.Unlock()

	if old := a.putSession(s); old != nil {
		a.stopSessionTurn(old)
	}
	return acp.LoadSessionResponse{Modes: modeState(s.mode), ConfigOptions: a.buildConfigOptions(ctx, s)}, nil
}

func (a *agent) SetSessionMode(ctx context.Context, params acp.SetSessionModeRequest) (acp.SetSessionModeResponse, error) {
	s := a.getSession(string(params.SessionId))
	if s == nil {
		return acp.SetSessionModeResponse{}, sessionNotFound(params.SessionId)
	}
	mode := strings.ToLower(strings.TrimSpace(string(params.ModeId)))
	if !validMode(mode) {
		return acp.SetSessionModeResponse{}, invalidParams("modeId 只能是 auto、confirm 或 plan")
	}
	a.mu.Lock()
	s.mode = mode
	a.mu.Unlock()
	update := acp.SessionUpdate{
		CurrentModeUpdate: &acp.SessionCurrentModeUpdate{CurrentModeId: acp.SessionModeId(mode)},
	}
	if err := a.sendUpdate(ctx, s, update); err != nil {
		return acp.SetSessionModeResponse{}, mapErr(err)
	}
	return acp.SetSessionModeResponse{}, nil
}

func (a *agent) Cancel(ctx context.Context, params acp.CancelNotification) error {
	s := a.getSession(string(params.SessionId))
	if s == nil {
		return nil
	}
	a.mu.Lock()
	backend := s.cancelBackend
	a.mu.Unlock()
	if backend != nil {
		backend()
	}
	return nil
}

func (a *agent) CloseSession(ctx context.Context, params acp.CloseSessionRequest) (acp.CloseSessionResponse, error) {
	id := string(params.SessionId)
	a.mu.Lock()
	s := a.sessions[id]
	delete(a.sessions, id)
	a.mu.Unlock()
	a.stopSessionTurn(s)
	return acp.CloseSessionResponse{}, nil
}

// resolveProject 把工作组 ID/名称解析为 Badseed 项目 ID；空值表示主工作区。
func (a *agent) resolveProject(ctx context.Context, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || ref == "0" || strings.EqualFold(ref, "none") || ref == "主工作区" {
		return "", nil
	}
	projects, err := a.client.ListProjects(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range projects {
		if p.ID == ref || strings.EqualFold(p.Name, ref) {
			return p.ID, nil
		}
	}
	for _, p := range projects {
		if strings.HasPrefix(p.ID, ref) || strings.Contains(strings.ToLower(p.Name), strings.ToLower(ref)) {
			return p.ID, nil
		}
	}
	return "", invalidParams("项目不存在：" + ref)
}

// mapState 复制会话当前配置，供任务创建使用，避免长时间持锁。
func (a *agent) sessionTaskConfig(s *sessionState) (projectID, model, mode, reasoning string, goal, offline bool, systemPrompt string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return s.projectID, s.model, s.mode, s.reasoning, s.goal, s.offline, s.systemPrompt
}

func (a *agent) setSessionTurn(s *sessionState, turn *turnState, cancel context.CancelFunc, backend func(), taskID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s.turn = turn
	s.cancelTurn = cancel
	s.cancelBackend = backend
	s.taskID = taskID
}

func (a *agent) clearSessionTurn(s *sessionState, turn *turnState) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s.turn == turn {
		s.turn = nil
		s.cancelTurn = nil
		s.cancelBackend = nil
		s.taskID = ""
	}
}

func (a *agent) sessionCwd(s *sessionState) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return s.cwd
}

// cancelTaskFunc 返回幂等的后台取消函数，用独立上下文避免被已取消的任务上下文拖死。
func (a *agent) cancelTaskFunc(taskID string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			if strings.TrimSpace(taskID) == "" || a.client == nil {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = a.client.CancelTask(ctx, taskID)
		})
	}
}

// defaultCwd 返回 session/list 中历史会话的兜底工作目录。
func (a *agent) defaultCwd() string {
	if a.opts.Cwd != "" {
		return a.opts.Cwd
	}
	return "/"
}
