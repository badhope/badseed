package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	sdk "badseed.local/sdk/badseed"
)

// tuiOptions 是 badseed-cli tui 的启动参数。
type tuiOptions struct {
	URL       string
	Token     string
	Model     string
	Mode      string
	Session   string
	Project   string
	Reasoning string
	Goal      bool
	Offline   bool
}

type tuiBlock struct {
	Kind      string // user / assistant / system / error / diff / welcome / help
	Title     string
	Text      string
	Time      time.Time
	Task      *sdk.Task
	Streaming bool
}

type tuiModel struct {
	client  *sdk.Client
	program *tea.Program
	opts    tuiOptions

	width, height int

	loading bool
	initErr string

	serverVersion string
	userEmail     string

	models   []sdk.ModelInfo
	projects []sdk.ProjectInfo
	sessions []sdk.SessionSummary

	modelID   string
	modelName string
	mode      string
	reasoning string
	goal      bool
	offline   bool

	projectID   string
	projectName string
	sessionID   string

	running          bool
	cancelling       bool
	taskID           string
	activeBlock      int
	pendingApproval  *sdk.Event
	approvalTaskID   string
	decidedApprovals map[int64]bool

	blocks []tuiBlock
	scroll int
	follow bool

	input          textarea.Model
	paletteVisible bool
	palette        []tuiSlash
	paletteIdx     int

	history      []string
	historyIdx   int
	historyDraft string

	spinnerFrame  int
	spinnerActive bool
	flash         string
	flashUntil    time.Time
}

type tuiSlash struct {
	Name string
	Desc string
	Arg  string
}

var tuiSlashCommands = []tuiSlash{
	{"/help", "查看命令与快捷键", ""},
	{"/model", "查看或切换模型", "[序号|模型]"},
	{"/mode", "切换权限模式 auto / confirm / plan", "[模式]"},
	{"/reasoning", "设置推理强度 low / medium / high", "[强度]"},
	{"/goal", "目标模式开关（拆解步骤并独立验收）", "[on|off]"},
	{"/offline", "断网沙箱开关", "[on|off]"},
	{"/project", "查看或切换工作组", "[序号|项目]"},
	{"/new", "开启新会话", ""},
	{"/sessions", "列出最近会话", ""},
	{"/resume", "恢复最近或指定会话", "[会话 ID]"},
	{"/diff", "查看工作区 Git 差异", ""},
	{"/status", "查看当前连接与配置", ""},
	{"/clear", "清空当前屏幕", ""},
	{"/cancel", "取消正在运行的任务", ""},
	{"/quit", "退出终端工作台", ""},
}

// ---------- Bubble Tea 消息 ----------

type spinnerTickMsg time.Time

type initLoadedMsg struct {
	health   sdk.Health
	me       sdk.Me
	models   []sdk.ModelInfo
	projects []sdk.ProjectInfo
	warn     string
	err      error
}

type taskStartedMsg struct{ res sdk.CreateTaskResult }
type taskUpdateMsg struct{ task sdk.Task }
type taskFinishedMsg struct {
	task sdk.Task
	err  error
}
type taskStartErrMsg struct{ err error }
type approvalResultMsg struct {
	eventID int64
	allow   bool
	name    string
	err     error
}
type sessionsLoadedMsg struct {
	list []sdk.SessionSummary
	err  error
}
type resumeLoadedMsg struct {
	detail sdk.SessionDetail
	err    error
}
type diffLoadedMsg struct {
	diff string
	err  error
}

func newTUIModel(c *sdk.Client, o tuiOptions) *tuiModel {
	ta := textarea.New()
	ta.Prompt = ""
	ta.Placeholder = "给 Badseed 下达任务…  /help 查看命令"
	ta.ShowLineNumbers = false
	ta.CharLimit = 24000
	ta.MaxHeight = 8
	ta.SetHeight(3)
	// Enter 发送；Ctrl+J / Alt+Enter 换行。
	ta.KeyMap.InsertNewline.SetKeys("ctrl+j", "alt+enter")
	ta.FocusedStyle.Base = tuiInputBaseStyle()
	ta.FocusedStyle.Text = tuiInputTextStyle()
	ta.FocusedStyle.CursorLine = tuiInputBaseStyle()
	ta.FocusedStyle.Placeholder = tuiInputPlaceholderStyle()
	ta.FocusedStyle.Prompt = tuiInputBaseStyle()
	ta.BlurredStyle = ta.FocusedStyle

	m := &tuiModel{
		client:           c,
		opts:             o,
		width:            110,
		height:           34,
		loading:          true,
		mode:             "auto",
		reasoning:        strings.ToLower(strings.TrimSpace(o.Reasoning)),
		goal:             o.Goal,
		offline:          o.Offline,
		modelID:          strings.TrimSpace(o.Model),
		sessionID:        strings.TrimSpace(o.Session),
		activeBlock:      -1,
		decidedApprovals: map[int64]bool{},
		follow:           true,
		input:            ta,
		historyIdx:       -1,
	}
	if o.Mode != "" && validTUIMode(o.Mode) {
		m.mode = o.Mode
	}
	if m.reasoning != "" && !validTUIReasoning(m.reasoning) {
		m.reasoning = ""
	}
	return m
}

func validTUIMode(v string) bool {
	return v == "auto" || v == "confirm" || v == "plan"
}

func validTUIReasoning(v string) bool {
	return v == "low" || v == "medium" || v == "high"
}

func (m *tuiModel) Init() tea.Cmd {
	return tea.Batch(m.initCmd(), m.ensureSpinner())
}

func (m *tuiModel) ensureSpinner() tea.Cmd {
	if m.spinnerActive {
		return nil
	}
	m.spinnerActive = true
	return tea.Tick(120*time.Millisecond, func(t time.Time) tea.Msg { return spinnerTickMsg(t) })
}

func (m *tuiModel) initCmd() tea.Cmd {
	c := m.client
	sessionID := m.sessionID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		health, err := c.Health(ctx)
		if err != nil {
			return initLoadedMsg{err: fmt.Errorf("连接 Badseed 失败：%w", err)}
		}
		me, err := c.Me(ctx)
		if err != nil {
			if sdk.IsUnauthorized(err) || strings.Contains(err.Error(), "API 令牌") || strings.Contains(err.Error(), "令牌") {
				return initLoadedMsg{err: fmt.Errorf("令牌校验失败：%w", err)}
			}
			return initLoadedMsg{err: fmt.Errorf("读取账号信息失败：%w", err)}
		}
		out := initLoadedMsg{health: health, me: me}
		if models, err := c.ListModels(ctx); err == nil {
			out.models = models
		} else {
			out.warn = "模型列表不可用：" + err.Error()
		}
		if projects, err := c.ListProjects(ctx); err == nil {
			out.projects = projects
		}
		if sessionID != "" {
			// 会话恢复由 resumeCmd 统一处理，避免阻塞首屏初始化。
		}
		return out
	}
}

func (m *tuiModel) taskInput(text string) sdk.CreateTaskInput {
	return sdk.CreateTaskInput{
		SessionID:      m.sessionID,
		Message:        text,
		Model:          m.modelID,
		PermissionMode: m.mode,
		ProjectID:      m.projectID,
		Reasoning:      m.reasoning,
		Goal:           m.goal,
		SandboxOffline: m.offline,
	}
}

func (m *tuiModel) startTaskCmd(text string) tea.Cmd {
	in := m.taskInput(text)
	c := m.client
	p := m.program
	return func() tea.Msg {
		ctx := context.Background()
		res, err := c.CreateTask(ctx, in)
		if err != nil {
			return taskStartErrMsg{err: err}
		}
		p.Send(taskStartedMsg{res: res})
		lastSent := time.Time{}
		onUpdate := func(t sdk.Task) {
			now := time.Now()
			terminal := t.Status == "done" || t.Status == "error" || t.Status == "cancelled"
			if terminal || tuiWaitingEvent(t) != nil || now.Sub(lastSent) >= 80*time.Millisecond {
				lastSent = now
				p.Send(taskUpdateMsg{task: t})
			}
		}
		final, err := c.StreamTask(ctx, res.Task.ID, onUpdate)
		if err != nil {
			final, err = c.WaitTask(ctx, res.Task.ID, 2*time.Second, onUpdate)
		}
		return taskFinishedMsg{task: final, err: err}
	}
}

func tuiWaitingEvent(t sdk.Task) *sdk.Event {
	if t.Status == "done" || t.Status == "error" || t.Status == "cancelled" {
		return nil
	}
	for i := range t.Events {
		ev := &t.Events[i]
		if ev.Status == "waiting" && ev.Approval == "" {
			return ev
		}
	}
	return nil
}

func (m *tuiModel) cancelCmd() tea.Cmd {
	id := m.taskID
	c := m.client
	if id == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := c.CancelTask(ctx, id); err != nil {
			return taskStartErrMsg{err: fmt.Errorf("取消任务失败：%w", err)}
		}
		return nil
	}
}

func (m *tuiModel) approveCmd(taskID string, ev sdk.Event, allow bool) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := c.Approve(ctx, taskID, ev.ID, allow)
		return approvalResultMsg{eventID: ev.ID, allow: allow, name: ev.Name, err: err}
	}
}

func (m *tuiModel) loadSessionsCmd() tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		list, err := c.ListSessions(ctx)
		return sessionsLoadedMsg{list: list, err: err}
	}
}

func (m *tuiModel) resumeCmd(ref string) tea.Cmd {
	c := m.client
	cached := append([]sdk.SessionSummary(nil), m.sessions...)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		id := strings.TrimSpace(ref)
		pickLatest := id == "" || id == "last"
		if idx, err := strconv.Atoi(id); err == nil && idx >= 1 {
			if idx > len(cached) {
				if list, lerr := c.ListSessions(ctx); lerr == nil {
					cached = list
				}
			}
			if idx <= len(cached) {
				id = cached[idx-1].SessionID
				pickLatest = false
			}
		}
		if id != "" && id != "last" {
			matched := ""
			for _, s := range cached {
				if s.SessionID == id {
					matched = s.SessionID
					break
				}
				if strings.HasPrefix(s.SessionID, id) {
					if matched != "" {
						matched = ""
						break
					}
					matched = s.SessionID
				}
			}
			if matched != "" {
				id = matched
			}
		}
		if pickLatest || id == "last" {
			list, err := c.ListSessions(ctx)
			if err != nil {
				return resumeLoadedMsg{err: err}
			}
			if len(list) == 0 {
				return resumeLoadedMsg{err: errors.New("还没有可恢复的历史会话")}
			}
			id = list[0].SessionID
		}
		detail, err := c.GetSessionDetail(ctx, id)
		if err != nil && len(id) >= 4 {
			// 支持短前缀：列出会话再匹配一次。
			if list, lerr := c.ListSessions(ctx); lerr == nil {
				for _, s := range list {
					if strings.HasPrefix(s.SessionID, id) {
						detail, err = c.GetSessionDetail(ctx, s.SessionID)
						break
					}
				}
			}
		}
		return resumeLoadedMsg{detail: detail, err: err}
	}
}

func (m *tuiModel) diffCmd() tea.Cmd {
	c := m.client
	path := "/api/workspace/git/diff"
	if m.projectID != "" {
		path += "?project_id=" + urlQueryTUI(m.projectID)
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var out struct {
			Diff string `json:"diff"`
		}
		if err := c.Do(ctx, "GET", path, nil, &out); err != nil {
			return diffLoadedMsg{err: err}
		}
		return diffLoadedMsg{diff: out.Diff}
	}
}

func urlQueryTUI(v string) string {
	r := strings.NewReplacer("%", "%25", "&", "%26", "?", "%3F", "=", "%3D", "+", "%2B", " ", "%20", "#", "%23", "/", "%2F")
	return r.Replace(v)
}

// ---------- Update ----------

func (m *tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resizeInput()
		return m, nil

	case spinnerTickMsg:
		if m.running || m.loading || m.pendingApproval != nil {
			m.spinnerFrame++
			m.spinnerActive = true
			return m, tea.Tick(120*time.Millisecond, func(t time.Time) tea.Msg { return spinnerTickMsg(t) })
		}
		m.spinnerActive = false
		return m, nil

	case initLoadedMsg:
		m.loading = false
		if msg.err != nil {
			m.initErr = msg.err.Error()
			return m, nil
		}
		m.initErr = ""
		m.serverVersion = msg.health.Version
		m.userEmail = msg.me.User.Email
		m.models = msg.models
		m.projects = msg.projects
		m.applyInitialConfig()
		m.blocks = nil
		m.appendWelcome()
		if msg.warn != "" {
			m.appendSystem("提示", msg.warn, false)
		}
		m.follow = true
		m.scroll = 0
		m.input.Focus()
		cmds := []tea.Cmd{m.ensureSpinner()}
		if m.opts.Session != "" {
			cmds = append(cmds, m.resumeCmd(m.opts.Session))
		}
		return m, tea.Batch(cmds...)

	case taskStartedMsg:
		m.running = true
		m.cancelling = false
		m.taskID = msg.res.Task.ID
		m.sessionID = msg.res.SessionID
		if m.activeBlock >= 0 && m.activeBlock < len(m.blocks) {
			t := msg.res.Task
			m.blocks[m.activeBlock].Task = &t
			m.blocks[m.activeBlock].Streaming = true
		}
		m.follow = true
		return m, m.ensureSpinner()

	case taskUpdateMsg:
		m.handleTaskUpdate(msg.task)
		return m, m.ensureSpinner()

	case taskFinishedMsg:
		m.handleTaskFinished(msg.task, msg.err)
		return m, nil

	case taskStartErrMsg:
		m.running = false
		m.cancelling = false
		if msg.err != nil && strings.HasPrefix(msg.err.Error(), "取消任务失败") {
			m.appendSystem("错误", msg.err.Error(), true)
			return m, nil
		}
		if m.activeBlock >= 0 && m.activeBlock < len(m.blocks) {
			m.blocks[m.activeBlock].Kind = "error"
			m.blocks[m.activeBlock].Streaming = false
			m.blocks[m.activeBlock].Text = "无法创建任务：" + tuiErrorText(msg.err)
			m.blocks[m.activeBlock].Task = nil
		} else {
			m.appendSystem("错误", "无法创建任务："+tuiErrorText(msg.err), true)
		}
		m.pendingApproval = nil
		m.follow = true
		return m, nil

	case approvalResultMsg:
		if msg.err != nil {
			delete(m.decidedApprovals, msg.eventID)
			m.appendSystem("错误", fmt.Sprintf("提交确认失败（工具 %s）：%s", msg.name, tuiErrorText(msg.err)), true)
			// 若任务仍在等待同一个确认，重新弹出面板方便重试。
			if m.running && m.activeBlock >= 0 && m.activeBlock < len(m.blocks) && m.blocks[m.activeBlock].Task != nil {
				if ev := tuiWaitingEvent(*m.blocks[m.activeBlock].Task); ev != nil && ev.ID == msg.eventID {
					cp := *ev
					m.pendingApproval = &cp
					m.approvalTaskID = m.taskID
				}
			}
			return m, m.ensureSpinner()
		}
		m.decidedApprovals[msg.eventID] = true
		if m.pendingApproval != nil && m.pendingApproval.ID == msg.eventID {
			m.pendingApproval = nil
		}
		if msg.allow {
			m.appendSystem("确认", fmt.Sprintf("已允许工具 %s，任务继续执行。", msg.name), false)
		} else {
			m.appendSystem("确认", fmt.Sprintf("已拒绝工具 %s，等待模型调整方案。", msg.name), false)
		}
		m.follow = true
		return m, m.ensureSpinner()

	case sessionsLoadedMsg:
		if msg.err != nil {
			m.appendSystem("错误", "读取会话失败："+tuiErrorText(msg.err), true)
			return m, nil
		}
		m.sessions = msg.list
		m.appendSystem("会话", m.formatSessionList(), false)
		m.follow = true
		return m, nil

	case resumeLoadedMsg:
		if msg.err != nil {
			m.appendSystem("错误", "恢复会话失败："+tuiErrorText(msg.err), true)
			return m, nil
		}
		m.applyResume(msg.detail)
		return m, nil

	case diffLoadedMsg:
		if msg.err != nil {
			m.appendSystem("错误", "读取 Git 差异失败："+tuiErrorText(msg.err), true)
		} else if strings.TrimSpace(msg.diff) == "" {
			m.appendSystem("Git", "当前工作区没有未提交的 Git 改动。", false)
		} else {
			m.blocks = append(m.blocks, tuiBlock{Kind: "diff", Title: "git diff", Text: msg.diff, Time: time.Now()})
		}
		m.follow = true
		return m, nil
	}

	if key, ok := msg.(tea.KeyMsg); ok {
		return m.handleKey(key)
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.syncPalette()
	return m, cmd
}

func (m *tuiModel) handleKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := key.String()

	// 加载/错误屏
	if m.loading {
		switch k {
		case "ctrl+c", "q", "esc":
			return m, tea.Quit
		}
		return m, nil
	}
	if m.initErr != "" && len(m.blocks) == 0 {
		switch k {
		case "ctrl+c", "q", "esc":
			return m, tea.Quit
		case "r":
			m.loading = true
			m.initErr = ""
			return m, tea.Batch(m.initCmd(), m.ensureSpinner())
		}
		return m, nil
	}

	// 等待确认时只响应确认键与退出键
	if m.pendingApproval != nil {
		switch k {
		case "y", "Y":
			if m.approvalTaskID == "" {
				return m, nil
			}
			ev := *m.pendingApproval
			m.decidedApprovals[ev.ID] = true
			m.pendingApproval = nil
			m.appendSystem("确认", fmt.Sprintf("正在允许工具 %s…", ev.Name), false)
			m.follow = true
			return m, m.approveCmd(m.approvalTaskID, ev, true)
		case "n", "N", "esc":
			if m.approvalTaskID == "" {
				return m, nil
			}
			ev := *m.pendingApproval
			m.decidedApprovals[ev.ID] = true
			m.pendingApproval = nil
			m.appendSystem("确认", fmt.Sprintf("正在拒绝工具 %s…", ev.Name), false)
			m.follow = true
			return m, m.approveCmd(m.approvalTaskID, ev, false)
		case "ctrl+c":
			if m.running {
				m.requestCancel()
				return m, m.cancelCmd()
			}
			return m, tea.Quit
		case "pgup":
			m.scrollBy(-m.viewportHeight())
			return m, nil
		case "pgdown":
			m.scrollBy(m.viewportHeight())
			return m, nil
		}
		return m, nil
	}

	switch k {
	case "ctrl+c":
		if m.running {
			m.requestCancel()
			return m, m.cancelCmd()
		}
		return m, tea.Quit
	case "esc":
		if m.running {
			m.requestCancel()
			return m, m.cancelCmd()
		}
		return m, nil
	case "pgup":
		m.scrollBy(-m.viewportHeight())
		return m, nil
	case "pgdown":
		m.scrollBy(m.viewportHeight())
		return m, nil
	case "end":
		if m.input.Value() == "" {
			m.follow = true
			return m, nil
		}
	case "tab":
		if m.paletteVisible && len(m.palette) > 0 {
			cmd := m.palette[m.paletteIdx%len(m.palette)].Name
			m.input.SetValue(cmd + " ")
			m.syncPalette()
			return m, nil
		}
	case "up":
		if m.paletteVisible && len(m.palette) > 0 && !strings.Contains(m.input.Value(), "\n") {
			m.paletteIdx = (m.paletteIdx - 1 + len(m.palette)) % len(m.palette)
			return m, nil
		}
		if !m.paletteVisible && !strings.Contains(m.input.Value(), "\n") && (m.input.Value() == "" || m.historyIdx >= 0) {
			if m.historyPrev() {
				m.syncPalette()
				return m, nil
			}
		}
	case "down":
		if m.paletteVisible && len(m.palette) > 0 && !strings.Contains(m.input.Value(), "\n") {
			m.paletteIdx = (m.paletteIdx + 1) % len(m.palette)
			return m, nil
		}
		if !m.paletteVisible && !strings.Contains(m.input.Value(), "\n") && m.historyIdx >= 0 {
			if m.historyNext() {
				m.syncPalette()
				return m, nil
			}
		}
	case "enter":
		if m.running {
			m.flashMsg("任务运行中：按 Esc 取消后再发送下一条")
			return m, nil
		}
		text := strings.TrimSpace(m.input.Value())
		if text == "" {
			return m, nil
		}
		m.input.Reset()
		m.input.SetHeight(3)
		m.syncPalette()
		m.historyIdx = -1
		m.historyDraft = ""
		m.pushHistory(text)
		if strings.HasPrefix(text, "/") {
			return m, m.executeSlash(text)
		}
		return m, m.submitPrompt(text)
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(key)
	m.syncPalette()
	return m, cmd
}

func (m *tuiModel) requestCancel() {
	if !m.running || m.cancelling {
		return
	}
	m.cancelling = true
	m.flashMsg("已请求取消任务，等待服务器确认…")
}

func (m *tuiModel) submitPrompt(text string) tea.Cmd {
	m.blocks = append(m.blocks, tuiBlock{Kind: "user", Title: "你", Text: text, Time: time.Now()})
	m.activeBlock = len(m.blocks)
	m.blocks = append(m.blocks, tuiBlock{Kind: "assistant", Title: "Badseed", Time: time.Now(), Streaming: true})
	m.running = true
	m.cancelling = false
	m.taskID = ""
	m.pendingApproval = nil
	m.follow = true
	return tea.Batch(m.startTaskCmd(text), m.ensureSpinner())
}

func (m *tuiModel) handleTaskUpdate(t sdk.Task) {
	if t.ID != "" && m.taskID == "" {
		m.taskID = t.ID
	}
	if t.SessionID != "" && m.sessionID == "" {
		m.sessionID = t.SessionID
	}
	if m.activeBlock >= 0 && m.activeBlock < len(m.blocks) {
		cp := t
		m.blocks[m.activeBlock].Task = &cp
		if t.Status == "done" || t.Status == "error" || t.Status == "cancelled" {
			m.blocks[m.activeBlock].Streaming = false
		}
	}
	terminal := t.Status == "done" || t.Status == "error" || t.Status == "cancelled"
	if terminal {
		m.running = false
		m.cancelling = false
		m.pendingApproval = nil
		m.follow = true
		return
	}
	if ev := tuiWaitingEvent(t); ev != nil && !m.decidedApprovals[ev.ID] {
		if m.pendingApproval == nil || m.pendingApproval.ID != ev.ID {
			cp := *ev
			m.pendingApproval = &cp
			m.approvalTaskID = t.ID
			m.follow = true
		}
		return
	}
	if m.pendingApproval != nil {
		if cur := tuiWaitingEvent(t); cur == nil || cur.ID != m.pendingApproval.ID {
			m.pendingApproval = nil
		}
	}
}

func (m *tuiModel) handleTaskFinished(final sdk.Task, err error) {
	m.running = false
	m.cancelling = false
	m.pendingApproval = nil
	if final.ID != "" {
		m.taskID = final.ID
	}
	if final.SessionID != "" {
		m.sessionID = final.SessionID
	}
	if m.activeBlock >= 0 && m.activeBlock < len(m.blocks) {
		m.blocks[m.activeBlock].Streaming = false
		if final.ID != "" || final.Status != "" || final.Result != "" || final.Error != "" {
			cp := final
			m.blocks[m.activeBlock].Task = &cp
		}
		if err != nil && final.Status == "" {
			m.blocks[m.activeBlock].Kind = "error"
			m.blocks[m.activeBlock].Task = nil
			m.blocks[m.activeBlock].Text = "任务事件流中断：" + tuiErrorText(err)
		}
	}
	if err != nil && final.Status != "" {
		m.appendSystem("提示", "事件流中断，已切换为轮询："+tuiErrorText(err), false)
	}
	if final.Status == "cancelled" || final.Status == "error" {
		m.appendSystem("任务", fmt.Sprintf("任务 %s 已结束：%s", shortID(final.ID), final.Status), final.Status == "error")
	}
	if !m.input.Focused() {
		m.input.Focus()
	}
	m.follow = true
	m.spinnerActive = false
}

func (m *tuiModel) applyInitialConfig() {
	if m.modelID == "" {
		for _, mo := range m.models {
			if mo.Available {
				m.modelID = mo.ID
				m.modelName = mo.Name
				break
			}
		}
		if m.modelID == "" && len(m.models) > 0 {
			m.modelID = m.models[0].ID
			m.modelName = m.models[0].Name
		}
	} else if m.modelName == "" {
		m.modelName = m.lookupModelName(m.modelID)
	}
	if p := strings.TrimSpace(m.opts.Project); p != "" {
		if id, name, ok := m.resolveProject(p); ok {
			m.projectID, m.projectName = id, name
		} else {
			m.appendSystem("提示", "未找到项目 "+p+"，将使用主工作区；可用 /project 查看。", false)
		}
	}
}

func (m *tuiModel) lookupModelName(id string) string {
	for _, mo := range m.models {
		if mo.ID == id {
			if mo.Name != "" {
				return mo.Name
			}
			return mo.ID
		}
	}
	return id
}

func (m *tuiModel) resolveProject(ref string) (id, name string, ok bool) {
	ref = strings.TrimSpace(ref)
	if ref == "0" || strings.EqualFold(ref, "none") || ref == "主工作区" {
		return "", "", true
	}
	if idx, err := strconv.Atoi(ref); err == nil && idx >= 1 && idx <= len(m.projects) {
		p := m.projects[idx-1]
		return p.ID, p.Name, true
	}
	for _, p := range m.projects {
		if p.ID == ref || strings.EqualFold(p.Name, ref) {
			return p.ID, p.Name, true
		}
	}
	for _, p := range m.projects {
		if strings.HasPrefix(p.ID, ref) || strings.Contains(strings.ToLower(p.Name), strings.ToLower(ref)) {
			return p.ID, p.Name, true
		}
	}
	return "", "", false
}

func (m *tuiModel) applyResume(d sdk.SessionDetail) {
	if d.Session.ID == "" {
		m.appendSystem("错误", "恢复会话失败：返回数据缺少会话 ID", true)
		return
	}
	m.sessionID = d.Session.ID
	if d.Session.ModelID != "" {
		m.modelID = d.Session.ModelID
		m.modelName = m.lookupModelName(d.Session.ModelID)
	}
	if d.Session.ProjectID != "" {
		m.projectID = d.Session.ProjectID
		m.projectName = d.Session.ProjectID
		for _, p := range m.projects {
			if p.ID == d.Session.ProjectID {
				m.projectName = p.Name
				break
			}
		}
	}
	m.blocks = nil
	start := 0
	if len(d.Messages) > 24 {
		start = len(d.Messages) - 24
	}
	for _, msg := range d.Messages[start:] {
		content := strings.TrimSpace(msg.Content)
		if content == "" {
			continue
		}
		ts := time.Unix(msg.CreatedAt, 0)
		switch msg.Role {
		case "user":
			m.blocks = append(m.blocks, tuiBlock{Kind: "user", Title: "你", Text: content, Time: ts})
		case "assistant":
			m.blocks = append(m.blocks, tuiBlock{Kind: "assistant", Title: "Badseed", Text: content, Time: ts})
		}
	}
	if len(m.blocks) == 0 {
		m.appendWelcome()
	}
	title := strings.TrimSpace(d.Session.Title)
	if title == "" {
		title = "未命名会话"
	}
	m.appendSystem("会话", fmt.Sprintf("已恢复会话 %s · %s（%d 条消息）", shortID(d.Session.ID), title, len(d.Messages)), false)
	m.running = false
	m.cancelling = false
	m.taskID = ""
	m.pendingApproval = nil
	m.follow = true
	m.scroll = 0
}

func (m *tuiModel) formatSessionList() string {
	if len(m.sessions) == 0 {
		return "还没有历史会话。直接输入任务即可开始第一段对话。"
	}
	var b strings.Builder
	b.WriteString("最近会话（用 /resume <序号或 ID> 恢复）：\n")
	limit := len(m.sessions)
	if limit > 12 {
		limit = 12
	}
	for i := 0; i < limit; i++ {
		s := m.sessions[i]
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = "未命名会话"
		}
		status := s.Status
		if status == "" {
			status = "—"
		}
		fmt.Fprintf(&b, "  %2d. %-10s  %-8s  %s\n", i+1, shortID(s.SessionID), status, title)
	}
	return strings.TrimRight(b.String(), "\n")
}

func shortID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > 10 {
		return id[:10]
	}
	return id
}

func (m *tuiModel) appendSystem(title, text string, isErr bool) {
	kind := "system"
	if isErr {
		kind = "error"
	}
	m.blocks = append(m.blocks, tuiBlock{Kind: kind, Title: title, Text: text, Time: time.Now()})
}

func (m *tuiModel) appendWelcome() {
	user := m.userEmail
	if user == "" {
		user = "已认证账号"
	}
	text := fmt.Sprintf("连接：%s  ·  服务 v%s  ·  %s\n当前模型：%s  ·  权限模式：%s\n直接输入任务开始；/help 查看命令，Tab 补全斜杠命令，PgUp/PgDn 翻阅记录。", m.client.BaseURL, m.serverVersion, user, m.modelLabel(), modeLabel(m.mode))
	m.blocks = append(m.blocks, tuiBlock{Kind: "welcome", Title: "Badseed", Text: text, Time: time.Now()})
}

func (m *tuiModel) pushHistory(text string) {
	if len(m.history) > 0 && m.history[len(m.history)-1] == text {
		return
	}
	m.history = append(m.history, text)
	if len(m.history) > 100 {
		m.history = m.history[len(m.history)-100:]
	}
}

func (m *tuiModel) historyPrev() bool {
	if len(m.history) == 0 {
		return false
	}
	if m.historyIdx == -1 {
		m.historyDraft = m.input.Value()
		m.historyIdx = len(m.history) - 1
	} else if m.historyIdx > 0 {
		m.historyIdx--
	}
	m.input.SetValue(m.history[m.historyIdx])
	m.input.CursorEnd()
	return true
}

func (m *tuiModel) historyNext() bool {
	if m.historyIdx == -1 {
		return false
	}
	if m.historyIdx < len(m.history)-1 {
		m.historyIdx++
		m.input.SetValue(m.history[m.historyIdx])
	} else {
		m.historyIdx = -1
		m.input.SetValue(m.historyDraft)
		m.historyDraft = ""
	}
	m.input.CursorEnd()
	return true
}

func (m *tuiModel) syncPalette() {
	val := m.input.Value()
	trimmed := strings.TrimSpace(val)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/") || strings.ContainsAny(trimmed, " \n\t") {
		m.paletteVisible = false
		m.palette = nil
		return
	}
	var out []tuiSlash
	for _, s := range tuiSlashCommands {
		if strings.HasPrefix(s.Name, trimmed) {
			out = append(out, s)
		}
	}
	m.palette = out
	m.paletteVisible = len(out) > 0
	if m.paletteIdx >= len(out) {
		m.paletteIdx = 0
	}
}

func (m *tuiModel) resizeInput() {
	w := m.width - 6
	if w < 20 {
		w = 20
	}
	m.input.SetWidth(w)
}

func (m *tuiModel) flashMsg(text string) {
	m.flash = text
	m.flashUntil = time.Now().Add(4 * time.Second)
}

func (m *tuiModel) scrollBy(delta int) {
	h := m.viewportHeight()
	if h < 1 {
		h = 1
	}
	total := len(m.transcriptLines())
	maxScroll := total - h
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.follow {
		m.scroll = maxScroll
		m.follow = false
	}
	m.scroll += delta
	if m.scroll < 0 {
		m.scroll = 0
	}
	if m.scroll >= maxScroll {
		m.scroll = maxScroll
		m.follow = true
	}
}

// ---------- 斜杠命令 ----------

func resolveSlash(input string) (tuiSlash, bool, []string) {
	token := strings.Fields(input)[0]
	if !strings.HasPrefix(token, "/") {
		return tuiSlash{}, false, nil
	}
	var matches []tuiSlash
	for _, s := range tuiSlashCommands {
		if s.Name == token {
			return s, true, nil
		}
		if strings.HasPrefix(s.Name, token) {
			matches = append(matches, s)
		}
	}
	if len(matches) == 1 {
		return matches[0], true, nil
	}
	var names []string
	for _, s := range matches {
		names = append(names, s.Name)
	}
	return tuiSlash{}, false, names
}

func (m *tuiModel) executeSlash(text string) tea.Cmd {
	fields := strings.Fields(text)
	cmd, ok, amb := resolveSlash(text)
	if !ok {
		if len(amb) > 0 {
			m.appendSystem("命令", "命令不明确，可能是："+strings.Join(amb, "、"), true)
		} else {
			m.appendSystem("命令", "未知命令 "+fields[0]+"，输入 /help 查看全部命令。", true)
		}
		m.follow = true
		return nil
	}
	arg := ""
	if len(fields) > 1 {
		arg = strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
	}
	name := strings.TrimPrefix(cmd.Name, "/")
	switch name {
	case "quit":
		if m.running {
			return tea.Sequence(m.cancelCmd(), tea.Quit)
		}
		return tea.Quit
	case "help":
		m.appendHelp()
	case "status":
		m.appendStatus()
	case "clear":
		m.blocks = nil
		m.appendWelcome()
		m.follow = true
	case "new":
		if m.running {
			m.appendSystem("提示", "任务运行中：先按 Esc 取消，再开启新会话。", true)
			break
		}
		m.sessionID = ""
		m.taskID = ""
		m.pendingApproval = nil
		m.blocks = nil
		m.appendWelcome()
		m.appendSystem("会话", "已开启新会话（沿用当前模型、模式与工作组）。", false)
		m.follow = true
	case "model":
		m.handleModelSlash(arg)
	case "mode":
		m.handleModeSlash(arg)
	case "reasoning":
		m.handleReasoningSlash(arg)
	case "goal":
		m.handleToggleSlash("goal", arg)
	case "offline":
		m.handleToggleSlash("offline", arg)
	case "project":
		m.handleProjectSlash(arg)
	case "sessions":
		m.appendSystem("会话", "正在读取最近会话…", false)
		return m.loadSessionsCmd()
	case "resume":
		if m.running {
			m.appendSystem("提示", "任务运行中：先按 Esc 取消，再恢复其他会话。", true)
			break
		}
		m.appendSystem("会话", "正在读取会话…", false)
		return m.resumeCmd(arg)
	case "diff":
		m.appendSystem("Git", "正在读取工作区差异…", false)
		return m.diffCmd()
	case "cancel":
		if m.running {
			m.requestCancel()
			return m.cancelCmd()
		}
		m.appendSystem("任务", "当前没有运行中的任务。", false)
	}
	m.follow = true
	return nil
}

func (m *tuiModel) appendHelp() {
	var b strings.Builder
	b.WriteString("斜杠命令（Tab 补全，↑↓ 选择）：\n")
	for _, s := range tuiSlashCommands {
		cmdCell := s.Name
		if s.Arg != "" {
			cmdCell += " " + s.Arg
		}
		pad := 28 - lipgloss.Width(cmdCell)
		if pad < 2 {
			pad = 2
		}
		b.WriteString("  " + cmdCell + strings.Repeat(" ", pad) + s.Desc + "\n")
	}
	b.WriteString("\n快捷键：\n")
	b.WriteString("  Enter 发送任务 · Ctrl+J / Alt+Enter 换行 · Esc 取消任务 · Ctrl+C 取消/退出\n")
	b.WriteString("  PgUp / PgDn 滚动记录 · ↑ 调出历史输入（输入框为空时）· Tab 补全命令\n")
	b.WriteString("\n任务运行中遇到高风险工具会弹出确认条：y 允许，n 拒绝。")
	m.appendSystem("帮助", b.String(), false)
}

func (m *tuiModel) appendStatus() {
	goal := "关"
	if m.goal {
		goal = "开"
	}
	offline := "关"
	if m.offline {
		offline = "开"
	}
	reasoning := m.reasoning
	if reasoning == "" {
		reasoning = "默认"
	}
	project := m.projectName
	if project == "" {
		project = "主工作区"
	}
	session := m.sessionID
	if session == "" {
		session = "新会话（尚未创建）"
	}
	task := m.taskID
	if task == "" {
		task = "—"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "服务：%s（v%s）\n账号：%s\n", m.client.BaseURL, m.serverVersion, m.userEmail)
	fmt.Fprintf(&b, "模型：%s（%s）\n权限模式：%s\n推理强度：%s\n目标模式：%s · 断网沙箱：%s\n", m.modelLabel(), m.modelID, modeLabel(m.mode), reasoning, goal, offline)
	fmt.Fprintf(&b, "工作组：%s%s\n会话：%s\n当前任务：%s\n", project, projectIDText(m.projectID), session, task)
	m.appendSystem("状态", b.String(), false)
}

func projectIDText(id string) string {
	if id == "" {
		return ""
	}
	return "（" + id + "）"
}

func (m *tuiModel) handleModelSlash(arg string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		var b strings.Builder
		b.WriteString("可用模型（/model <序号或模型 ID> 切换）：\n")
		if len(m.models) == 0 {
			b.WriteString("  服务端没有返回模型列表；仍可直接填写模型 ID。")
		}
		for i, mo := range m.models {
			mark := " "
			if mo.ID == m.modelID {
				mark = "●"
			}
			avail := ""
			if !mo.Available {
				avail = "（不可用：" + mo.UnavailableReason + "）"
			}
			if mo.Mine {
				avail += " [自有]"
			}
			name := mo.Name
			if name == "" {
				name = mo.ID
			}
			fmt.Fprintf(&b, " %s %2d. %-28s %s%s\n", mark, i+1, mo.ID, name, avail)
		}
		m.appendSystem("模型", strings.TrimRight(b.String(), "\n"), false)
		return
	}
	chosen := ""
	if idx, err := strconv.Atoi(arg); err == nil {
		if idx >= 1 && idx <= len(m.models) {
			chosen = m.models[idx-1].ID
		}
	}
	if chosen == "" {
		for _, mo := range m.models {
			if mo.ID == arg || strings.EqualFold(mo.Name, arg) || strings.HasPrefix(mo.ID, arg) {
				chosen = mo.ID
				break
			}
		}
	}
	if chosen == "" {
		if len(m.models) == 0 {
			chosen = arg
		} else {
			m.appendSystem("模型", "未找到模型 "+arg+"；输入 /model 查看可用列表。", true)
			return
		}
	}
	m.modelID = chosen
	m.modelName = m.lookupModelName(chosen)
	note := ""
	for _, mo := range m.models {
		if mo.ID == chosen && !mo.Available {
			note = "（注意：当前不可用：" + mo.UnavailableReason + "）"
		}
	}
	m.appendSystem("模型", fmt.Sprintf("已切换为 %s（%s）%s；下一轮任务生效。", m.modelLabel(), chosen, note), false)
}

func (m *tuiModel) handleModeSlash(arg string) {
	arg = strings.ToLower(strings.TrimSpace(arg))
	if arg == "" {
		switch m.mode {
		case "auto":
			arg = "confirm"
		case "confirm":
			arg = "plan"
		default:
			arg = "auto"
		}
	}
	if !validTUIMode(arg) {
		m.appendSystem("模式", "权限模式只能是 auto、confirm 或 plan。", true)
		return
	}
	m.mode = arg
	m.appendSystem("模式", "权限模式已切换为 "+modeLabel(m.mode)+"；下一轮任务生效。", false)
}

func (m *tuiModel) handleReasoningSlash(arg string) {
	arg = strings.ToLower(strings.TrimSpace(arg))
	if arg == "" || arg == "default" || arg == "off" {
		m.reasoning = ""
	} else if validTUIReasoning(arg) {
		m.reasoning = arg
	} else {
		m.appendSystem("推理", "推理强度只能是 low、medium、high 或 default。", true)
		return
	}
	label := m.reasoning
	if label == "" {
		label = "默认"
	}
	m.appendSystem("推理", "推理强度已设为 "+label+"；下一轮任务生效。", false)
}

func (m *tuiModel) handleToggleSlash(which, arg string) {
	arg = strings.ToLower(strings.TrimSpace(arg))
	cur := m.goal
	label := "目标模式"
	if which == "offline" {
		cur = m.offline
		label = "断网沙箱"
	}
	switch arg {
	case "":
		cur = !cur
	case "on", "true", "1", "开":
		cur = true
	case "off", "false", "0", "关":
		cur = false
	default:
		m.appendSystem("设置", "用法：/"+which+" [on|off]", true)
		return
	}
	if which == "goal" {
		m.goal = cur
	} else {
		m.offline = cur
	}
	state := "已关闭"
	if cur {
		state = "已开启"
	}
	m.appendSystem("设置", label+state+"；下一轮任务生效。", false)
}

func (m *tuiModel) handleProjectSlash(arg string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		var b strings.Builder
		b.WriteString("工作组（/project <序号|项目名|ID|0> 切换；切换会开启新会话）：\n")
		mark := " "
		if m.projectID == "" {
			mark = "●"
		}
		fmt.Fprintf(&b, " %s  0. 主工作区\n", mark)
		if len(m.projects) == 0 {
			b.WriteString("   （没有更多项目）")
		}
		for i, p := range m.projects {
			mark := " "
			if p.ID == m.projectID {
				mark = "●"
			}
			dir := p.Dir
			if dir == "" {
				dir = "共享主工作区"
			}
			fmt.Fprintf(&b, " %s %2d. %-24s %s · %s\n", mark, i+1, p.Name, p.ID, dir)
		}
		m.appendSystem("工作组", strings.TrimRight(b.String(), "\n"), false)
		return
	}
	if m.running {
		m.appendSystem("提示", "任务运行中：不能切换工作组。", true)
		return
	}
	id, name, ok := m.resolveProject(arg)
	if !ok {
		m.appendSystem("工作组", "未找到项目 "+arg+"；输入 /project 查看列表。", true)
		return
	}
	m.projectID, m.projectName = id, name
	m.sessionID = ""
	m.taskID = ""
	m.pendingApproval = nil
	if id == "" {
		m.appendSystem("工作组", "已切换到主工作区，并开启新会话。", false)
	} else {
		m.appendSystem("工作组", fmt.Sprintf("已切换工作组「%s」（%s），并开启新会话。", name, id), false)
	}
}
