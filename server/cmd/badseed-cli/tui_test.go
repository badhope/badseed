package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	sdk "badseed.local/sdk/badseed"
)

func tuiTestModel(c *sdk.Client) *tuiModel {
	m := newTUIModel(c, tuiOptions{Mode: "auto"})
	m.width, m.height = 110, 34
	m.loading = false
	m.serverVersion = "1.25.2"
	m.userEmail = "dev@example.com"
	m.models = []sdk.ModelInfo{
		{ID: "mock-fast", Name: "Mock Fast", Available: true},
		{ID: "mock-deep", Name: "Mock Deep", Available: true},
	}
	m.projects = []sdk.ProjectInfo{
		{ID: "proj_1", Name: "Badseed", Dir: "projects/proj_1"},
		{ID: "proj_2", Name: "AquaPilot", Dir: "projects/proj_2"},
	}
	m.modelID = "mock-fast"
	m.modelName = "Mock Fast"
	m.input.Focus()
	m.resizeInput()
	m.appendWelcome()
	return m
}

func tuiRuneKey(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func tuiType(m *tuiModel, text string) {
	for _, r := range text {
		if r == '\n' {
			m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			continue
		}
		if r == ' ' {
			m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
			continue
		}
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func TestTUIViewFitsTerminal(t *testing.T) {
	m := tuiTestModel(sdk.New("http://example.test", "tok"))
	task := sdk.Task{
		ID:        "task_1234567890",
		SessionID: "sess_1234567890",
		Status:    "done",
		Result:    "已完成修改，并通过了 go test ./... 验证。",
		Events: []sdk.Event{
			{ID: 1, Name: "read", Summary: "读取 main.go", Status: "done"},
			{ID: 2, Name: "apply_patch", Summary: "更新入口逻辑", Status: "done"},
			{ID: 3, Name: "bash", Summary: "运行 go test ./...", Status: "done"},
		},
		Changes: []sdk.FileChange{{Path: "cmd/main.go", Status: "modified", Before: 20, After: 32}},
	}
	m.blocks = append(m.blocks,
		tuiBlock{Kind: "user", Title: "你", Text: "修复登录页在移动端的溢出问题，并补充测试。", Time: time.Now()},
		tuiBlock{Kind: "assistant", Title: "Badseed", Task: &task, Time: time.Now()},
		tuiBlock{Kind: "system", Title: "会话", Text: "已恢复会话 sess_1234567890 · 登录页修复（12 条消息）", Time: time.Now()},
		tuiBlock{Kind: "diff", Title: "git diff", Text: "diff --git a/a.go b/a.go\n@@ -1,2 +1,3 @@\n-old\n+new line", Time: time.Now()},
	)
	for _, sz := range []struct{ w, h int }{{120, 36}, {100, 30}, {80, 24}, {60, 18}} {
		m.width, m.height = sz.w, sz.h
		m.resizeInput()
		view := m.View()
		lines := strings.Split(view, "\n")
		if len(lines) > sz.h {
			t.Fatalf("%dx%d: view has %d lines, exceeds height", sz.w, sz.h, len(lines))
		}
		for i, line := range lines {
			if lw := lipgloss.Width(line); lw > sz.w {
				t.Fatalf("%dx%d: line %d width %d exceeds width: %q", sz.w, sz.h, i, lw, line)
			}
		}
	}
}

func TestTUISubmitAndStreamingFlow(t *testing.T) {
	m := tuiTestModel(sdk.New("http://example.test", "tok"))
	before := len(m.blocks)
	_, cmd := m.Update(tuiKeyMsgEnter())
	if cmd != nil {
		t.Fatal("empty enter should not return a command")
	}
	if len(m.blocks) != before {
		t.Fatal("empty enter should not append blocks")
	}
	tuiType(m, "修复构建失败")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.running || m.activeBlock < 0 {
		t.Fatalf("submit should mark running, running=%v active=%d", m.running, m.activeBlock)
	}
	if got := m.input.Value(); got != "" {
		t.Fatalf("input should reset after submit, got %q", got)
	}
	m.Update(taskStartedMsg{res: sdk.CreateTaskResult{Task: sdk.Task{ID: "task_abc123", SessionID: "sess_abc123", Status: "running"}, SessionID: "sess_abc123"}})
	if m.taskID != "task_abc123" || m.sessionID != "sess_abc123" {
		t.Fatalf("task/session not tracked: %q %q", m.taskID, m.sessionID)
	}
	m.Update(taskUpdateMsg{task: sdk.Task{
		ID: "task_abc123", SessionID: "sess_abc123", Status: "running", LiveText: "正在检查工作区…",
		Events: []sdk.Event{{ID: 1, Name: "read", Summary: "读取 main.go", Status: "done"}, {ID: 2, Name: "bash", Summary: "运行测试", Status: "running"}},
	}})
	view := m.View()
	for _, want := range []string{"修复构建失败", "正在检查工作区", "read", "运行测试", "执行中"} {
		if !strings.Contains(view, want) {
			t.Fatalf("streaming view missing %q", want)
		}
	}
	final := sdk.Task{
		ID: "task_abc123", SessionID: "sess_abc123", Status: "done",
		Result:  "已修复 main.go 的构建错误，go test ./... 通过。",
		Events:  []sdk.Event{{ID: 1, Name: "read", Summary: "读取 main.go", Status: "done"}, {ID: 2, Name: "bash", Summary: "运行测试", Status: "done"}},
		Changes: []sdk.FileChange{{Path: "main.go", Status: "modified", Before: 10, After: 12}},
	}
	m.Update(taskFinishedMsg{task: final})
	if m.running {
		t.Fatal("finished task should stop running state")
	}
	view = m.View()
	for _, want := range []string{"已修复 main.go", "go test ./... 通过", "main.go", "完成"} {
		if !strings.Contains(view, want) {
			t.Fatalf("final view missing %q", want)
		}
	}
}

func tuiKeyMsgEnter() tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyEnter}
}

func TestTUIApprovalFlow(t *testing.T) {
	approvals := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/approval") {
			approvals++
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	m := tuiTestModel(sdk.New(srv.URL, "tok"))
	tuiType(m, "运行测试")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(taskStartedMsg{res: sdk.CreateTaskResult{Task: sdk.Task{ID: "task_confirm"}, SessionID: "sess_confirm"}})
	m.Update(taskUpdateMsg{task: sdk.Task{
		ID: "task_confirm", SessionID: "sess_confirm", Status: "running",
		Events: []sdk.Event{{ID: 7, Name: "bash", Summary: "运行 go test ./...", Input: `{"command":"go test ./..."}`, Status: "waiting"}},
	}})
	if m.pendingApproval == nil || m.pendingApproval.ID != 7 {
		t.Fatalf("waiting event should prompt approval, got %+v", m.pendingApproval)
	}
	view := m.View()
	for _, want := range []string{"需要确认", "bash", "go test", "y", "n"} {
		if !strings.Contains(view, want) {
			t.Fatalf("approval view missing %q", want)
		}
	}
	// 等待确认时普通文本不应写入输入框
	m.Update(tuiRuneKey("x"))
	if m.input.Value() != "" {
		t.Fatalf("input should be ignored during approval, got %q", m.input.Value())
	}
	_, cmd := m.Update(tuiRuneKey("y"))
	if cmd == nil {
		t.Fatal("y should return approval command")
	}
	if m.pendingApproval != nil {
		t.Fatal("pending approval should clear after decision")
	}
	msg := cmd()
	if _, ok := msg.(approvalResultMsg); !ok {
		t.Fatalf("unexpected approval cmd msg %T", msg)
	}
	m.Update(msg)
	if approvals != 1 {
		t.Fatalf("approval endpoint calls = %d, want 1", approvals)
	}
	if m.decidedApprovals[7] != true {
		t.Fatal("approved event should be recorded")
	}
	if !strings.Contains(m.View(), "已允许工具 bash") {
		t.Fatal("approval confirmation should appear in transcript")
	}
	// 已决定的 waiting 事件再次到来不应重复弹出
	m.Update(taskUpdateMsg{task: sdk.Task{ID: "task_confirm", Status: "running", Events: []sdk.Event{{ID: 7, Name: "bash", Status: "waiting"}}}})
	if m.pendingApproval != nil {
		t.Fatal("already decided event should not re-prompt")
	}
}

func TestTUISlashCommandsAndConfig(t *testing.T) {
	m := tuiTestModel(sdk.New("http://example.test", "tok"))
	// palette 过滤
	tuiType(m, "/mo")
	if !m.paletteVisible || len(m.palette) != 2 {
		t.Fatalf("palette for /mo = %+v visible=%v", m.palette, m.paletteVisible)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := strings.TrimSpace(m.input.Value()); got != "/mode" && got != "/model" {
		t.Fatalf("tab completion got %q", got)
	}
	// 执行 /model 2（表单清空后执行命令）
	m.input.Reset()
	tuiType(m, "/model 2")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.modelID != "mock-deep" || m.modelName != "Mock Deep" {
		t.Fatalf("model switch failed: %q %q", m.modelID, m.modelName)
	}
	// /mode 循环 auto -> confirm -> plan -> auto
	m.input.Reset()
	tuiType(m, "/mode")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != "confirm" {
		t.Fatalf("mode cycle = %q, want confirm", m.mode)
	}
	m.input.Reset()
	tuiType(m, "/mode invalid")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != "confirm" {
		t.Fatalf("invalid mode should not change state, got %q", m.mode)
	}
	// /reasoning 与开关
	m.input.Reset()
	tuiType(m, "/reasoning high")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.reasoning != "high" {
		t.Fatalf("reasoning = %q", m.reasoning)
	}
	m.input.Reset()
	tuiType(m, "/goal on")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.goal {
		t.Fatal("goal should be enabled")
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // 空输入
	if cmd != nil {
		t.Fatal("empty enter should not return command")
	}
	m.input.Reset()
	tuiType(m, "/offline")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.offline {
		t.Fatal("offline should toggle on")
	}
	// /project 1 切换并重置会话
	m.sessionID = "sess_old"
	m.input.Reset()
	tuiType(m, "/project 1")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.projectID != "proj_1" || m.projectName != "Badseed" {
		t.Fatalf("project switch failed: %q %q", m.projectID, m.projectName)
	}
	if m.sessionID != "" {
		t.Fatal("switching project should start a new session")
	}
	// taskInput 携带全部设置
	in := m.taskInput("继续")
	if in.ProjectID != "proj_1" || in.PermissionMode != "confirm" || in.Reasoning != "high" || !in.Goal || !in.SandboxOffline {
		t.Fatalf("taskInput did not carry options: %+v", in)
	}
	// /help 与 /status
	m.input.Reset()
	tuiType(m, "/help")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.blocks[len(m.blocks)-1].Text, "/resume") {
		t.Fatal("help output missing /resume")
	}
	m.input.Reset()
	tuiType(m, "/status")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.blocks[len(m.blocks)-1].Text, "mock-deep") {
		t.Fatal("status output missing current model")
	}
	// 未知命令
	m.input.Reset()
	tuiType(m, "/nope")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.blocks[len(m.blocks)-1].Title != "命令" {
		t.Fatal("unknown command should append command error")
	}
}

func TestTUIResumeAndHistory(t *testing.T) {
	m := tuiTestModel(sdk.New("http://example.test", "tok"))
	m.mode = "auto"
	// 历史输入：仅当输入为空时 ↑ 调出
	tuiType(m, "第一条任务")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(taskFinishedMsg{task: sdk.Task{ID: "t1", SessionID: "s1", Status: "done", Result: "完成"}})
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if got := m.input.Value(); got != "第一条任务" {
		t.Fatalf("history up = %q", got)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if got := m.input.Value(); got != "" {
		t.Fatalf("history down should restore draft, got %q", got)
	}
	// 恢复会话
	m.applyResume(sdk.SessionDetail{
		Session: struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			ModelID   string `json:"model_id"`
			ProjectID string `json:"project_id,omitempty"`
			Kind      string `json:"kind,omitempty"`
		}{ID: "sess_restore", Title: "登录页修复", ModelID: "mock-deep", ProjectID: "proj_1"},
		Messages: []struct {
			ID        int64  `json:"id"`
			Role      string `json:"role"`
			Content   string `json:"content"`
			Model     string `json:"model,omitempty"`
			CreatedAt int64  `json:"created_at"`
		}{
			{ID: 1, Role: "user", Content: "修复登录页", CreatedAt: time.Now().Unix()},
			{ID: 2, Role: "assistant", Content: "已修复并验证。", CreatedAt: time.Now().Unix()},
		},
	})
	if m.sessionID != "sess_restore" || m.modelID != "mock-deep" || m.projectID != "proj_1" || m.projectName != "Badseed" {
		t.Fatalf("resume state not applied: %+v", m)
	}
	view := m.View()
	for _, want := range []string{"修复登录页", "已修复并验证", "已恢复会话"} {
		if !strings.Contains(view, want) {
			t.Fatalf("resume view missing %q", want)
		}
	}
}

func TestTUIInitErrorAndSplashFit(t *testing.T) {
	m := newTUIModel(sdk.New("https://bs.badhope.top", "tok"), tuiOptions{})
	m.width, m.height = 80, 24
	view := m.View()
	if !strings.Contains(view, "正在连接 Badseed") {
		t.Fatal("loading view should show connecting state")
	}
	if lines := strings.Split(view, "\n"); len(lines) > 24 {
		t.Fatalf("splash height %d > 24", len(lines))
	}
	m.loading = false
	m.initErr = "连接 Badseed 失败：dial tcp: connection refused"
	view = m.View()
	for _, want := range []string{"无法启动工作台", "r 重试", "q 退出"} {
		if !strings.Contains(view, want) {
			t.Fatalf("error view missing %q", want)
		}
	}
}

func TestTUIWrapAndClip(t *testing.T) {
	lines := wrapPlainLines("这是一段比较长的中文任务描述，需要在终端里自动换行并且每一行不超过给定宽度。", 16)
	if len(lines) < 2 {
		t.Fatalf("expected wrapped lines, got %v", lines)
	}
	for _, l := range lines {
		if w := lipgloss.Width(l); w > 16 {
			t.Fatalf("wrapped line width %d > 16: %q", w, l)
		}
	}
	lines = wrapPlainLines("hello world this is a long english sentence", 12)
	for _, l := range lines {
		if w := lipgloss.Width(l); w > 12 {
			t.Fatalf("english wrapped line width %d > 12: %q", w, l)
		}
	}
	if got := clipPlain("abcdefghij", 5); got != "abcd…" {
		t.Fatalf("clipPlain = %q", got)
	}
	st := lipgloss.NewStyle().Foreground(lipgloss.Color("#c8f36a")).Bold(true).Render("hello world")
	clipped := clipANSI(st, 8)
	if w := lipgloss.Width(clipped); w > 8 {
		t.Fatalf("clipANSI width=%d > 8: %q", w, clipped)
	}
}
