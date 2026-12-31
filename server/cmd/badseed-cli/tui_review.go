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

type tuiReview struct {
	taskID        string
	data          sdk.TaskChanges
	idx           int
	scroll        int
	busy          bool
	confirmReject bool
}

type reviewLoadedMsg struct {
	taskID string
	data   sdk.TaskChanges
	err    error
}

type reviewActionResultMsg struct {
	action string
	path   string
	data   sdk.TaskChanges
	err    error
}

func (m *tuiModel) reviewLoadCmd(taskID string) tea.Cmd {
	c := m.client
	id := taskID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		data, err := c.GetTaskChanges(ctx, id)
		return reviewLoadedMsg{taskID: id, data: data, err: err}
	}
}

func (m *tuiModel) reviewActionCmd(taskID, action, path string) tea.Cmd {
	c := m.client
	id := taskID
	act := action
	p := path
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		data, err := c.ReviewTaskChanges(ctx, id, act, []sdk.ReviewTarget{{Path: p}}, false)
		return reviewActionResultMsg{action: act, path: p, data: data, err: err}
	}
}

func (m *tuiModel) handleReviewRequest(arg string) tea.Cmd {
	if m.review != nil {
		return nil
	}
	if m.running {
		m.appendSystem("提示", "任务运行中：等待完成或取消后再复核改动。", true)
		m.follow = true
		return nil
	}
	taskID := strings.TrimSpace(arg)
	if taskID == "" {
		taskID = m.taskID
	}
	if taskID == "" {
		m.appendSystem("复核", "当前没有可复核的任务；请先执行任务，或输入 /review <任务 ID>。", false)
		m.follow = true
		return nil
	}
	m.appendSystem("复核", "正在读取任务 "+shortID(taskID)+" 的改动…", false)
	m.follow = true
	return m.reviewLoadCmd(taskID)
}

func (m *tuiModel) handleReviewLoaded(msg reviewLoadedMsg) tea.Cmd {
	if msg.err != nil {
		m.appendSystem("错误", "读取任务改动失败："+tuiErrorText(msg.err), true)
		m.follow = true
		return nil
	}
	if len(msg.data.Changes) == 0 {
		text := "任务 " + shortID(msg.taskID) + " 没有可复核的改动（未修改工作区文件，或改动已全部还原）。"
		if msg.data.RolledBack {
			text = "任务 " + shortID(msg.taskID) + " 的改动已全部还原，任务已撤销。"
		}
		m.appendSystem("复核", text, false)
		m.follow = true
		return nil
	}
	m.review = &tuiReview{taskID: msg.taskID, data: msg.data}
	m.flashMsg("复核模式：a 接受当前文件 · r 拒绝并还原 · Esc 退出")
	return nil
}

func (m *tuiModel) handleReviewActionResult(msg reviewActionResultMsg) tea.Cmd {
	rev := m.review
	if rev == nil {
		return nil
	}
	rev.busy = false
	rev.confirmReject = false
	if msg.err != nil {
		m.flashMsg("复核失败：" + clipPlain(tuiErrorText(msg.err), 76))
		return nil
	}
	rev.data = msg.data
	rev.scroll = 0
	if len(msg.data.Changes) == 0 {
		m.review = nil
		if msg.action == "reject" {
			m.appendSystem("复核", fmt.Sprintf("已拒绝并还原 %s；任务改动已全部处理（任务已撤销）。", msg.path), false)
		} else {
			m.appendSystem("复核", "任务改动已全部处理。", false)
		}
		m.follow = true
		return nil
	}
	if rev.idx >= len(msg.data.Changes) {
		rev.idx = len(msg.data.Changes) - 1
	}
	if rev.idx < 0 {
		rev.idx = 0
	}
	if msg.action == "accept" {
		m.flashMsg("已接受 " + clipPlain(msg.path, 60))
	} else {
		m.flashMsg("已拒绝并还原 " + clipPlain(msg.path, 60))
	}
	return nil
}

func (r *tuiReview) current() *sdk.TaskChange {
	if r == nil || len(r.data.Changes) == 0 {
		return nil
	}
	if r.idx < 0 {
		r.idx = 0
	}
	if r.idx >= len(r.data.Changes) {
		r.idx = len(r.data.Changes) - 1
	}
	return &r.data.Changes[r.idx]
}

func reviewFileDone(ch sdk.TaskChange) bool {
	if ch.FileAccepted {
		return true
	}
	if ch.Status == "modified" && ch.TotalHunks > 0 {
		return ch.AcceptedHunks >= ch.TotalHunks
	}
	return false
}

func reviewDoneCount(changes []sdk.TaskChange) int {
	n := 0
	for _, ch := range changes {
		if reviewFileDone(ch) {
			n++
		}
	}
	return n
}

func (m *tuiModel) effectiveHeight() int {
	h := m.height
	if h < 12 {
		h = 12
	}
	return h
}

func (m *tuiModel) reviewBodyHeight() int {
	h := m.effectiveHeight() - 4
	if h < 3 {
		h = 3
	}
	return h
}

func (m *tuiModel) handleReviewKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	rev := m.review
	if rev == nil {
		return m, nil
	}
	k := key.String()
	if rev.busy {
		return m, nil
	}
	if rev.confirmReject {
		if k == "r" {
			ch := rev.current()
			rev.confirmReject = false
			if ch == nil {
				return m, nil
			}
			rev.busy = true
			path := ch.Path
			m.flashMsg("正在拒绝并还原 " + clipPlain(path, 56) + "…")
			return m, m.reviewActionCmd(rev.taskID, "reject", path)
		}
		rev.confirmReject = false
		m.flashMsg("已取消拒绝操作")
		return m, nil
	}
	lineStep := 1
	switch k {
	case "esc", "q", "ctrl+c":
		m.review = nil
		m.flashMsg("已退出改动复核")
		return m, nil
	case "left", "h":
		if rev.idx > 0 {
			rev.idx--
			rev.scroll = 0
		}
		return m, nil
	case "right", "l":
		if rev.idx < len(rev.data.Changes)-1 {
			rev.idx++
			rev.scroll = 0
		}
		return m, nil
	case "up", "k":
		if rev.scroll > lineStep {
			rev.scroll -= lineStep
		} else {
			rev.scroll = 0
		}
		return m, nil
	case "down", "j":
		rev.scroll += lineStep
		return m, nil
	case "pgup":
		step := m.reviewBodyHeight() - 2
		if step < 1 {
			step = 1
		}
		rev.scroll -= step
		if rev.scroll < 0 {
			rev.scroll = 0
		}
		return m, nil
	case "pgdown":
		step := m.reviewBodyHeight() - 2
		if step < 1 {
			step = 1
		}
		rev.scroll += step
		return m, nil
	case "a":
		ch := rev.current()
		if ch == nil {
			return m, nil
		}
		if reviewFileDone(*ch) {
			m.flashMsg(clipPlain(ch.Path, 60) + " 已接受")
			return m, nil
		}
		rev.busy = true
		path := ch.Path
		m.flashMsg("正在接受 " + clipPlain(path, 60) + "…")
		return m, m.reviewActionCmd(rev.taskID, "accept", path)
	case "r":
		ch := rev.current()
		if ch == nil {
			return m, nil
		}
		rev.confirmReject = true
		return m, nil
	}
	return m, nil
}

// reviewDiffLine 把一行 unified diff 着成适合终端的颜色。
func reviewDiffLine(line string, width int) string {
	clean := strings.ReplaceAll(line, "\t", "  ")
	if width < 4 {
		width = 4
	}
	text := clipPlain(clean, width-2)
	var style lipgloss.Style
	switch {
	case strings.HasPrefix(clean, "+++") || strings.HasPrefix(clean, "---") || strings.HasPrefix(clean, "diff ") || strings.HasPrefix(clean, "index "):
		style = lipgloss.NewStyle().Foreground(tuiFaint)
	case strings.HasPrefix(clean, "@@"):
		style = lipgloss.NewStyle().Foreground(tuiWarn).Bold(true)
	case strings.HasPrefix(clean, "+") && len(clean) > 1:
		// 增行：符号与代码语法分别着色。
		return "  " + lipgloss.NewStyle().Foreground(tuiGood).Render("+") + tuiHighlightCode(clipPlain(clean[1:], width-3))
	case strings.HasPrefix(clean, "-") && len(clean) > 1:
		return "  " + lipgloss.NewStyle().Foreground(tuiErr).Render("-") + tuiHighlightCode(clipPlain(clean[1:], width-3))
	case strings.HasPrefix(clean, "+"):
		style = lipgloss.NewStyle().Foreground(tuiGood)
	case strings.HasPrefix(clean, "-"):
		style = lipgloss.NewStyle().Foreground(tuiErr)
	default:
		style = lipgloss.NewStyle().Foreground(tuiText)
	}
	return "  " + style.Render(text)
}

func (m *tuiModel) reviewLines(width int) []string {
	rev := m.review
	if rev == nil {
		return nil
	}
	w := width
	if w < 40 {
		w = 40
	}
	lines := make([]string, 0, 64)
	header := lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("◈ 任务改动复核") +
		lipgloss.NewStyle().Foreground(tuiFaint).Render("  ·  ") +
		lipgloss.NewStyle().Foreground(tuiSub).Render("任务 "+shortID(rev.taskID)) +
		lipgloss.NewStyle().Foreground(tuiFaint).Render(fmt.Sprintf("  ·  文件 %d/%d", rev.idx+1, len(rev.data.Changes))) +
		lipgloss.NewStyle().Foreground(tuiFaint).Render(fmt.Sprintf("  ·  已处理 %d/%d", reviewDoneCount(rev.data.Changes), len(rev.data.Changes)))
	lines = append(lines, clipANSI(header, w))
	ch := rev.current()
	if ch == nil {
		return lines
	}
	var badge string
	switch {
	case reviewFileDone(*ch):
		badge = lipgloss.NewStyle().Foreground(tuiGood).Bold(true).Render("已接受")
	case ch.Status == "modified" && ch.TotalHunks > 0 && ch.AcceptedHunks > 0:
		badge = lipgloss.NewStyle().Foreground(tuiWarn).Bold(true).Render(fmt.Sprintf("部分接受 %d/%d", ch.AcceptedHunks, ch.TotalHunks))
	default:
		badge = lipgloss.NewStyle().Foreground(tuiWarn).Bold(true).Render("待复核")
	}
	counts := ""
	if ch.TotalHunks > 0 {
		counts = fmt.Sprintf("  ·  %d 个差异块 · +%d/-%d", ch.TotalHunks, hunkAdded(*ch), hunkRemoved(*ch))
	}
	fileLine := lipgloss.NewStyle().Foreground(tuiText).Bold(true).Render("▸ "+ch.Path) + "  " +
		lipgloss.NewStyle().Foreground(tuiSub).Render("["+changeLabel(ch.Status)+"]") + "  " + badge +
		lipgloss.NewStyle().Foreground(tuiFaint).Render(counts)
	lines = append(lines, clipANSI(" "+fileLine, w))
	lines = append(lines, lipgloss.NewStyle().Foreground(tuiFaint).Render(strings.Repeat("─", maxInt(1, w-2))))
	diff := strings.TrimRight(ch.Diff, "\n")
	if strings.TrimSpace(diff) == "" {
		lines = append(lines, lipgloss.NewStyle().Foreground(tuiFaint).Render("  （没有差异文本）"))
	} else {
		for _, dl := range strings.Split(diff, "\n") {
			lines = append(lines, reviewDiffLine(dl, w))
		}
	}
	if !rev.data.CanRollback {
		lines = append(lines, "", lipgloss.NewStyle().Foreground(tuiFaint).Render("  当前任务已不可回滚（可能已完成复核或被其他任务改动影响）。"))
	}
	return lines
}

func hunkAdded(ch sdk.TaskChange) int {
	n := 0
	for _, h := range ch.Hunks {
		n += h.Added
	}
	return n
}

func hunkRemoved(ch sdk.TaskChange) int {
	n := 0
	for _, h := range ch.Hunks {
		n += h.Removed
	}
	return n
}

func (m *tuiModel) renderReviewFooter(w int) string {
	rev := m.review
	if rev == nil {
		return ""
	}
	var line string
	switch {
	case rev.busy:
		line = " " + m.spinner() + lipgloss.NewStyle().Foreground(tuiSub).Render(" 正在提交复核，请稍候…")
	case rev.confirmReject:
		ch := rev.current()
		path := ""
		if ch != nil {
			path = clipPlain(ch.Path, 40)
		}
		line = " " + lipgloss.NewStyle().Foreground(tuiErr).Bold(true).Render("再按 r 确认拒绝并还原 "+path) +
			lipgloss.NewStyle().Foreground(tuiFaint).Render("  ·  其他键取消")
	default:
		line = " " + lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("a") +
			lipgloss.NewStyle().Foreground(tuiSub).Render(" 接受当前文件  ") +
			lipgloss.NewStyle().Foreground(tuiErr).Bold(true).Render("r") +
			lipgloss.NewStyle().Foreground(tuiSub).Render(" 拒绝并还原  ") +
			lipgloss.NewStyle().Foreground(tuiSub).Render("←/→ 切换文件  ↑↓/PgUp PgDn 滚动  ") +
			lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("Esc") +
			lipgloss.NewStyle().Foreground(tuiSub).Render(" 退出")
	}
	return clipANSI(line, w)
}

func (m *tuiModel) renderReviewStatusLine(w int) string {
	rev := m.review
	if rev == nil {
		return ""
	}
	left := " " + lipgloss.NewStyle().Foreground(tuiWarn).Bold(true).Render("复核改动") +
		lipgloss.NewStyle().Foreground(tuiFaint).Render("  ·  ") +
		lipgloss.NewStyle().Foreground(tuiSub).Render("任务 "+shortID(rev.taskID))
	var right string
	now := time.Now()
	if m.flash != "" && now.Before(m.flashUntil) {
		right = lipgloss.NewStyle().Foreground(tuiWarn).Render(clipPlain(m.flash, maxInt(10, w/2)))
	} else if rev.confirmReject {
		right = lipgloss.NewStyle().Foreground(tuiErr).Render("拒绝会立即还原该文件")
	} else if !rev.data.CanRollback {
		right = lipgloss.NewStyle().Foreground(tuiFaint).Render("当前不可回滚")
	} else {
		right = lipgloss.NewStyle().Foreground(tuiFaint).Render("接受只标记状态 · 拒绝会还原文件")
	}
	right = " " + right + " "
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return clipANSI(left+" "+right, w)
	}
	return left + strings.Repeat(" ", gap) + right
}
