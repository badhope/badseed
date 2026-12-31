package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	sdk "badseed.local/sdk/badseed"
)

// tuiTasksPanel 是多任务切换面板：列出最近任务、运行环境与子智能体树，Enter 切换到目标任务。
type tuiTasksPanel struct {
	tasks []sdk.Task
	idx   int
	err   string
	busy  bool
}

type tasksLoadedMsg struct {
	tasks []sdk.Task
	err   error
}

type taskAttachedMsg struct {
	task sdk.Task
	err  error
}

type sessionRenamedMsg struct {
	title string
	err   error
}

func (p *tuiTasksPanel) current() *sdk.Task {
	if p == nil || len(p.tasks) == 0 {
		return nil
	}
	if p.idx < 0 {
		p.idx = 0
	}
	if p.idx >= len(p.tasks) {
		p.idx = len(p.tasks) - 1
	}
	return &p.tasks[p.idx]
}

func (m *tuiModel) loadTasksCmd() tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		tasks, err := c.ListTasks(ctx, "", 20)
		return tasksLoadedMsg{tasks: tasks, err: err}
	}
}

func (m *tuiModel) attachTaskCmd(id string) tea.Cmd {
	c := m.client
	tid := id
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		t, err := c.GetTask(ctx, tid)
		return taskAttachedMsg{task: t, err: err}
	}
}

// streamExistingTaskCmd 订阅已存在任务的事件流，用于从任务面板切回运行中的任务。
func (m *tuiModel) streamExistingTaskCmd(id string) tea.Cmd {
	c := m.client
	p := m.program
	tid := id
	return func() tea.Msg {
		ctx := context.Background()
		lastSent := time.Time{}
		onUpdate := func(t sdk.Task) {
			now := time.Now()
			terminal := t.Status == "done" || t.Status == "error" || t.Status == "cancelled"
			if terminal || tuiWaitingEvent(t) != nil || now.Sub(lastSent) >= 80*time.Millisecond {
				lastSent = now
				p.Send(taskUpdateMsg{task: t})
			}
		}
		final, err := c.StreamTask(ctx, tid, onUpdate)
		if err != nil {
			final, err = c.WaitTask(ctx, tid, 2*time.Second, onUpdate)
		}
		return taskFinishedMsg{task: final, err: err}
	}
}

func (m *tuiModel) handleTasksRequest() tea.Cmd {
	m.tasksPanel = &tuiTasksPanel{busy: true}
	m.follow = true
	return m.loadTasksCmd()
}

func (m *tuiModel) handleTasksLoaded(msg tasksLoadedMsg) tea.Cmd {
	p := m.tasksPanel
	if p == nil {
		return nil
	}
	p.busy = false
	p.err = ""
	if msg.err != nil {
		p.err = "读取任务失败：" + tuiErrorText(msg.err)
		return nil
	}
	p.tasks = msg.tasks
	if p.idx >= len(p.tasks) {
		p.idx = len(p.tasks) - 1
	}
	if p.idx < 0 {
		p.idx = 0
	}
	return nil
}

func (m *tuiModel) handleTaskAttached(msg taskAttachedMsg) tea.Cmd {
	m.tasksPanel = nil
	if msg.err != nil {
		m.appendSystem("错误", "切换任务失败："+tuiErrorText(msg.err), true)
		m.follow = true
		return nil
	}
	t := msg.task
	if t.ID == "" {
		m.appendSystem("错误", "任务不存在或已被清理。", true)
		m.follow = true
		return nil
	}
	m.sessionID = t.SessionID
	m.taskID = t.ID
	m.pendingApproval = nil
	m.approvalTaskID = t.ID
	m.decidedApprovals = map[int64]bool{}
	terminal := t.Status == "done" || t.Status == "error" || t.Status == "cancelled"
	now := time.Now()
	if strings.TrimSpace(t.Prompt) != "" {
		m.blocks = append(m.blocks, tuiBlock{Kind: "user", Text: t.Prompt, Time: now})
	}
	cp := t
	m.blocks = append(m.blocks, tuiBlock{Kind: "assistant", Task: &cp, Streaming: !terminal, Time: now})
	m.activeBlock = len(m.blocks) - 1
	m.follow = true
	m.running = !terminal
	m.cancelling = false
	m.review = nil
	if terminal {
		m.appendSystem("任务", fmt.Sprintf("已切换到任务 %s（%s）。输入 /diff 查看工作区差异，/review %s 复核任务改动。", shortID(t.ID), t.Status, t.ID), false)
		return nil
	}
	if ev := tuiWaitingEvent(t); ev != nil {
		e := *ev
		m.pendingApproval = &e
	}
	m.appendSystem("任务", fmt.Sprintf("已切换到任务 %s，继续跟踪进度（%s）。Esc 取消任务，/tasks 再次切换。", shortID(t.ID), t.Status), false)
	m.follow = true
	return tea.Batch(m.streamExistingTaskCmd(t.ID), m.ensureSpinner())
}

func (m *tuiModel) handleRenameSlash(arg string) tea.Cmd {
	title := strings.TrimSpace(arg)
	if title == "" {
		m.appendSystem("会话", "用法：/rename <新标题>", false)
		m.follow = true
		return nil
	}
	if m.sessionID == "" {
		m.appendSystem("提示", "当前还没有会话，先发一条任务再重命名。", true)
		m.follow = true
		return nil
	}
	c := m.client
	id := m.sessionID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := c.RenameSession(ctx, id, title)
		return sessionRenamedMsg{title: title, err: err}
	}
}

func (m *tuiModel) handleTasksKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := m.tasksPanel
	if p == nil {
		return m, nil
	}
	k := key.String()
	if p.busy {
		if k == "esc" || k == "q" || k == "ctrl+c" {
			m.tasksPanel = nil
		}
		return m, nil
	}
	switch k {
	case "esc", "q", "ctrl+c":
		m.tasksPanel = nil
		m.follow = true
		return m, nil
	case "up", "k":
		if p.idx > 0 {
			p.idx--
		}
		return m, nil
	case "down", "j":
		if p.idx < len(p.tasks)-1 {
			p.idx++
		}
		return m, nil
	case "r":
		p.busy = true
		p.err = ""
		return m, m.loadTasksCmd()
	case "enter":
		t := p.current()
		if t == nil {
			return m, nil
		}
		if m.running && t.ID != m.taskID {
			m.flashMsg("当前任务运行中：先按 Esc 取消，再切换其他任务")
			return m, nil
		}
		p.busy = true
		return m, m.attachTaskCmd(t.ID)
	}
	return m, nil
}

func tuiStatusLabel(status string) string {
	switch status {
	case "queued":
		return "排队中"
	case "running":
		return "执行中"
	case "waiting", "waiting_approval":
		return "等待确认"
	case "done":
		return "完成"
	case "error":
		return "失败"
	case "cancelled":
		return "已取消"
	}
	if status == "" {
		return "未知"
	}
	return status
}

func tuiStatusStyle(status string) lipgloss.Style {
	switch status {
	case "done":
		return lipgloss.NewStyle().Foreground(tuiGood)
	case "error":
		return lipgloss.NewStyle().Foreground(tuiErr)
	case "waiting", "waiting_approval":
		return lipgloss.NewStyle().Foreground(tuiWarn)
	case "running":
		return lipgloss.NewStyle().Foreground(tuiAccent)
	default:
		return lipgloss.NewStyle().Foreground(tuiSub)
	}
}

func (m *tuiModel) tasksBodyHeight() int {
	h := m.effectiveHeight() - 4
	if h < 3 {
		h = 3
	}
	return h
}

func (m *tuiModel) tasksLines(width int) []string {
	p := m.tasksPanel
	if p == nil {
		return nil
	}
	w := width
	if w < 40 {
		w = 40
	}
	lines := make([]string, 0, 32)
	header := lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("☰ 多任务切换") +
		lipgloss.NewStyle().Foreground(tuiFaint).Render("  ·  ") +
		lipgloss.NewStyle().Foreground(tuiSub).Render(fmt.Sprintf("最近任务 %d 个", len(p.tasks)))
	lines = append(lines, clipANSI(header, w))
	if p.err != "" {
		lines = append(lines, lipgloss.NewStyle().Foreground(tuiErr).Render("  "+p.err))
		return lines
	}
	if p.busy && len(p.tasks) == 0 {
		lines = append(lines, lipgloss.NewStyle().Foreground(tuiSub).Render("  "+m.spinner()+" 正在读取任务…"))
		return lines
	}
	if len(p.tasks) == 0 {
		lines = append(lines, lipgloss.NewStyle().Foreground(tuiFaint).Render("  还没有任务。输入一条需求开始第一个任务。"))
		return lines
	}
	for i := range p.tasks {
		t := &p.tasks[i]
		cur := i == p.idx
		mark := "  "
		if cur {
			mark = lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("▸ ")
		}
		id := shortID(t.ID)
		if t.ID == m.taskID {
			id += " · 当前"
		}
		runtime := t.RuntimeLabel
		if runtime == "" {
			runtime = "本机"
		}
		prompt := clipPlain(oneLineTUI(t.Prompt), maxInt(12, w-42))
		line := mark + lipgloss.NewStyle().Foreground(tuiSub).Render(id) + "  " +
			tuiStatusStyle(t.Status).Bold(cur).Render(tuiStatusLabel(t.Status)) + "  " +
			lipgloss.NewStyle().Foreground(tuiText).Render(prompt) + "  " +
			lipgloss.NewStyle().Foreground(tuiFaint).Render("["+runtime+"]")
		lines = append(lines, clipANSI(line, w))
		// 子智能体树：在主任务行下缩进展示，随任务列表刷新。
		for _, st := range t.Subtasks {
			desc := strings.TrimSpace(st.Description)
			if desc == "" {
				desc = st.ID
			}
			if st.ID != "" {
				desc = shortID(st.ID) + " " + desc
			}
			sub := "    ↳ " + clipPlain(desc, maxInt(10, w-36)) + "  " +
				tuiStatusStyle(st.Status).Render(tuiStatusLabel(st.Status))
			if st.Rounds > 0 {
				sub += lipgloss.NewStyle().Foreground(tuiFaint).Render(fmt.Sprintf(" · %d 轮", st.Rounds))
			}
			lines = append(lines, clipANSI(sub, w))
		}
	}
	if cur := p.current(); cur != nil {
		lines = append(lines, lipgloss.NewStyle().Foreground(tuiFaint).Render(strings.Repeat("─", maxInt(1, w-2))))
		detail := fmt.Sprintf("任务 %s · 模型 %s · 运行环境 %s", cur.ID, cur.ModelName, cur.RuntimeLabel)
		if cur.ModelName == "" {
			detail = fmt.Sprintf("任务 %s · 模型 %s · 运行环境 %s", cur.ID, cur.Model, cur.RuntimeLabel)
		}
		if cur.RuntimeLabel == "" {
			detail = strings.Replace(detail, "运行环境 ", "运行环境 本机", 1)
		}
		lines = append(lines, clipANSI(" "+lipgloss.NewStyle().Foreground(tuiSub).Render(detail), w))
		if cur.RemoteRoot != "" {
			lines = append(lines, clipANSI(" 远程根目录 "+lipgloss.NewStyle().Foreground(tuiSub).Render(cur.RemoteRoot), w))
		}
		if cur.Error != "" {
			lines = append(lines, clipANSI(" "+lipgloss.NewStyle().Foreground(tuiErr).Render(clipPlain(oneLineTUI(cur.Error), maxInt(10, w-4))), w))
		} else if cur.Result != "" {
			rendered := wrapAndStyle(clipPlain(cur.Result, maxInt(40, w*2)), maxInt(10, w-2), lipgloss.NewStyle().Foreground(tuiSub))
			lines = append(lines, strings.Split(rendered, "\n")...)
		}
	}
	return lines
}

func (m *tuiModel) renderTasksFooter(w int) string {
	p := m.tasksPanel
	if p == nil {
		return ""
	}
	if p.busy {
		return " " + m.spinner() + lipgloss.NewStyle().Foreground(tuiSub).Render(" 正在读取任务…")
	}
	line := " " + lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("↑↓") +
		lipgloss.NewStyle().Foreground(tuiSub).Render(" 选择  ") +
		lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("Enter") +
		lipgloss.NewStyle().Foreground(tuiSub).Render(" 切换并继续跟踪  ") +
		lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("r") +
		lipgloss.NewStyle().Foreground(tuiSub).Render(" 刷新  ") +
		lipgloss.NewStyle().Foreground(tuiErr).Bold(true).Render("Esc") +
		lipgloss.NewStyle().Foreground(tuiSub).Render(" 关闭")
	return clipANSI(line, w)
}

func (m *tuiModel) renderTasksStatusLine(w int) string {
	left := " " + lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("多任务") +
		lipgloss.NewStyle().Foreground(tuiFaint).Render("  ·  ") +
		lipgloss.NewStyle().Foreground(tuiSub).Render("切换任务不会撤销原任务")
	var right string
	now := time.Now()
	if m.flash != "" && now.Before(m.flashUntil) {
		right = lipgloss.NewStyle().Foreground(tuiWarn).Render(clipPlain(m.flash, maxInt(10, w/2)))
	} else if m.running {
		right = lipgloss.NewStyle().Foreground(tuiWarn).Render("当前任务运行中，先取消再切换")
	} else {
		right = lipgloss.NewStyle().Foreground(tuiFaint).Render("子智能体以 ↳ 缩进展示")
	}
	right = " " + right + " "
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return clipANSI(right, w)
	}
	return left + strings.Repeat(" ", gap) + right
}
