package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	sdk "badseed.local/sdk/badseed"
)

var (
	tuiAccent = lipgloss.AdaptiveColor{Light: "#3f6b2f", Dark: "#c8f36a"}
	tuiText   = lipgloss.AdaptiveColor{Light: "#1c2a22", Dark: "#f3e9d2"}
	tuiSub    = lipgloss.AdaptiveColor{Light: "#4f6255", Dark: "#9eb4a6"}
	tuiFaint  = lipgloss.AdaptiveColor{Light: "#6c7d70", Dark: "#6b8172"}
	tuiErr    = lipgloss.AdaptiveColor{Light: "#a63a25", Dark: "#ff7a5c"}
	tuiWarn   = lipgloss.AdaptiveColor{Light: "#8a5a0a", Dark: "#f0b45a"}
	tuiGood   = lipgloss.AdaptiveColor{Light: "#2f6b3f", Dark: "#7fd99a"}
	tuiInfo   = lipgloss.AdaptiveColor{Light: "#256a66", Dark: "#7cc7c2"}
)

var tuiSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func tuiInputBaseStyle() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(tuiText)
}

func tuiInputTextStyle() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(tuiText)
}

func tuiInputPlaceholderStyle() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(tuiFaint)
}

func tuiErrorText(err error) string {
	if err == nil {
		return ""
	}
	var ae *sdk.APIError
	if errors.As(err, &ae) && strings.TrimSpace(ae.Msg) != "" {
		return ae.Msg
	}
	return err.Error()
}

func (m *tuiModel) spinner() string {
	frame := tuiSpinnerFrames[m.spinnerFrame%len(tuiSpinnerFrames)]
	return lipgloss.NewStyle().Foreground(tuiAccent).Render(frame)
}

func (m *tuiModel) modelLabel() string {
	if strings.TrimSpace(m.modelName) != "" {
		return m.modelName
	}
	if strings.TrimSpace(m.modelID) != "" {
		return m.modelID
	}
	if !m.loading && m.initErr == "" {
		return "自动选择"
	}
	return m.modelID
}

func modeLabel(mode string) string {
	switch mode {
	case "auto":
		return "auto · 自动"
	case "confirm":
		return "confirm · 确认"
	case "plan":
		return "plan · 规划"
	default:
		return mode
	}
}

// ---------- View 主入口 ----------

func (m *tuiModel) View() string {
	w, h := m.width, m.height
	if w < 40 {
		w = 40
	}
	if h < 12 {
		h = 12
	}
	if m.loading || (m.initErr != "" && len(m.blocks) == 0) {
		return m.renderSplash(w, h)
	}
	header := m.renderHeader(w)
	divider := lipgloss.NewStyle().Foreground(tuiFaint).Render(strings.Repeat("─", maxInt(1, w)))
	if m.tasksPanel != nil {
		bodyH := m.tasksBodyHeight()
		lines := m.tasksLines(w)
		visible := make([]string, 0, bodyH)
		for i := 0; i < bodyH; i++ {
			if i < len(lines) {
				visible = append(visible, lines[i])
			} else {
				visible = append(visible, "")
			}
		}
		return strings.Join([]string{header, divider, strings.Join(visible, "\n"), m.renderTasksFooter(w), m.renderTasksStatusLine(w)}, "\n")
	}
	if m.review != nil {
		bodyH := m.reviewBodyHeight()
		lines := m.reviewLines(w)
		maxScroll := len(lines) - bodyH
		if maxScroll < 0 {
			maxScroll = 0
		}
		scroll := m.review.scroll
		if scroll < 0 {
			scroll = 0
		}
		if scroll > maxScroll {
			scroll = maxScroll
		}
		m.review.scroll = scroll
		visible := make([]string, 0, bodyH)
		for i := 0; i < bodyH; i++ {
			idx := scroll + i
			if idx >= 0 && idx < len(lines) {
				visible = append(visible, lines[idx])
			} else {
				visible = append(visible, "")
			}
		}
		return strings.Join([]string{header, divider, strings.Join(visible, "\n"), m.renderReviewFooter(w), m.renderReviewStatusLine(w)}, "\n")
	}
	footer := m.renderFooter(w)
	vH := m.viewportHeight()
	if vH < 3 {
		vH = 3
	}
	lines := m.transcriptLines()
	maxScroll := len(lines) - vH
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := m.scroll
	if m.follow {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}
	if scroll > maxScroll {
		scroll = maxScroll
	}
	visible := make([]string, 0, vH)
	for i := 0; i < vH; i++ {
		idx := scroll + i
		if idx >= 0 && idx < len(lines) {
			visible = append(visible, lines[idx])
		} else {
			visible = append(visible, "")
		}
	}
	return strings.Join([]string{header, divider, strings.Join(visible, "\n"), footer}, "\n")
}

func (m *tuiModel) renderSplash(w, h int) string {
	cardW := w - 8
	if cardW > 74 {
		cardW = 74
	}
	if cardW < 32 {
		cardW = 32
	}
	title := lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("◉ Badseed") +
		lipgloss.NewStyle().Foreground(tuiSub).Render("  ·  Codex 级终端工作台")
	var body strings.Builder
	body.WriteString(title + "\n\n")
	if m.initErr != "" {
		body.WriteString(lipgloss.NewStyle().Foreground(tuiErr).Bold(true).Render("✗ 无法启动工作台") + "\n\n")
		for _, line := range wrapPlainLines(m.initErr, cardW-4) {
			body.WriteString(lipgloss.NewStyle().Foreground(tuiText).Render(line) + "\n")
		}
		body.WriteString("\n")
		body.WriteString(lipgloss.NewStyle().Foreground(tuiSub).Render("请检查 BADSEED_URL、BADSEED_TOKEN 与网络后重试。") + "\n\n")
		body.WriteString(lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("r") + lipgloss.NewStyle().Foreground(tuiSub).Render(" 重试    ") +
			lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("q") + lipgloss.NewStyle().Foreground(tuiSub).Render(" 退出"))
	} else {
		body.WriteString(m.spinner() + lipgloss.NewStyle().Foreground(tuiText).Render(" 正在连接 Badseed…") + "\n\n")
		body.WriteString(lipgloss.NewStyle().Foreground(tuiSub).Render("服务地址："+m.client.BaseURL) + "\n")
		body.WriteString(lipgloss.NewStyle().Foreground(tuiFaint).Render("拉取账号、模型与工作组信息，马上开始。"))
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(tuiAccent).
		Padding(1, 2).
		Width(cardW - 2).
		Render(body.String())
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}

func (m *tuiModel) renderHeader(w int) string {
	mark := lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("◉ Badseed")
	sep := lipgloss.NewStyle().Foreground(tuiFaint).Render("  ·  ")

	modelName := m.modelLabel()
	if len([]rune(modelName)) > 24 {
		modelName = string([]rune(modelName)[:23]) + "…"
	}
	mode := lipgloss.NewStyle().Foreground(tuiAccent).Render("[" + modeLabel(m.mode) + "]")
	left := mark + sep + lipgloss.NewStyle().Foreground(tuiText).Render(modelName) + "  " + mode

	project := m.projectName
	if project == "" {
		project = "主工作区"
	}
	if w >= 96 {
		left += sep + lipgloss.NewStyle().Foreground(tuiSub).Render("项目 "+clipPlain(project, 20))
		if m.sessionID != "" {
			left += lipgloss.NewStyle().Foreground(tuiFaint).Render("  /  " + shortID(m.sessionID))
		}
	}

	state := "空闲"
	stateColor := tuiSub
	switch {
	case m.tasksPanel != nil:
		state = "切换任务"
		stateColor = tuiAccent
	case m.review != nil:
		state = "复核改动"
		stateColor = tuiWarn
	case m.pendingApproval != nil:
		state = m.spinner() + " 等待确认"
		stateColor = tuiWarn
	case m.running && m.cancelling:
		state = m.spinner() + " 正在取消"
		stateColor = tuiWarn
	case m.running:
		state = m.spinner() + " 执行中"
		stateColor = tuiAccent
	}
	right := lipgloss.NewStyle().Foreground(stateColor).Render(state)

	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		// 窄屏压缩：只保留品牌、模型、状态。
		left = mark + "  " + lipgloss.NewStyle().Foreground(tuiSub).Render(clipPlain(modelName, maxInt(8, w-24)))
		gap = w - lipgloss.Width(left) - lipgloss.Width(right)
	}
	if gap < 1 {
		gap = 1
	}
	line := left + strings.Repeat(" ", gap) + right
	if lipgloss.Width(line) > w {
		line = clipANSI(line, w)
	}
	return line
}

func (m *tuiModel) viewportHeight() int {
	w := m.width
	if w < 40 {
		w = 40
	}
	h := m.height
	if h < 12 {
		h = 12
	}
	headerH := lipgloss.Height(m.renderHeader(w)) + 1 // + divider
	footerH := lipgloss.Height(m.renderFooter(w))
	vh := h - headerH - footerH
	if vh < 3 {
		vh = 3
	}
	return vh
}

func (m *tuiModel) renderFooter(w int) string {
	var parts []string
	if bar := m.renderQueueBar(w); bar != "" {
		parts = append(parts, bar)
	}
	if m.pendingApproval != nil {
		parts = append(parts, m.renderApprovalBox(w))
	} else {
		border := tuiAccent
		if m.running {
			border = tuiFaint
		}
		box := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(border).
			Padding(0, 1).
			Render(m.input.View())
		parts = append(parts, box)
	}
	if m.paletteVisible && len(m.palette) > 0 && m.pendingApproval == nil {
		parts = append(parts, m.renderPalette(w))
	}
	if m.filePaletteVisible && m.pendingApproval == nil {
		parts = append(parts, m.renderFilePalette(w))
	}
	parts = append(parts, m.renderStatusLine(w))
	return strings.Join(parts, "\n")
}

func (m *tuiModel) renderPalette(w int) string {
	if len(m.palette) == 0 {
		return ""
	}
	idx := m.paletteIdx
	if idx < 0 || idx >= len(m.palette) {
		idx = 0
	}
	start := 0
	visible := 4
	if m.height < 24 {
		visible = 2
	}
	if idx >= visible {
		start = idx - visible + 1
	}
	end := start + visible
	if end > len(m.palette) {
		end = len(m.palette)
	}
	var b strings.Builder
	for i := start; i < end; i++ {
		s := m.palette[i]
		prefix := "  "
		nameStyle := lipgloss.NewStyle().Foreground(tuiSub)
		if i == idx {
			prefix = lipgloss.NewStyle().Foreground(tuiAccent).Render("▸ ")
			nameStyle = lipgloss.NewStyle().Foreground(tuiAccent).Bold(true)
		}
		arg := ""
		if s.Arg != "" {
			arg = " " + s.Arg
		}
		line := prefix + nameStyle.Render(s.Name+arg) + "  " + lipgloss.NewStyle().Foreground(tuiFaint).Render(s.Desc)
		b.WriteString(clipANSI(line, w))
		b.WriteString("\n")
	}
	hint := lipgloss.NewStyle().Foreground(tuiFaint).Render("  Tab 补全 · ↑↓ 选择 · Enter 执行 · Esc 取消")
	b.WriteString(hint)
	return b.String()
}

// tuiApprovalPreviewLines 为审批条生成预览：apply_patch 显示完整补丁，write 显示写入内容，其余显示参数摘要。
func tuiApprovalPreviewLines(ev *sdk.Event, inner int) []string {
	raw := strings.TrimSpace(ev.Input)
	var args map[string]any
	_ = json.Unmarshal([]byte(raw), &args)
	strField := func(key string) string {
		if args == nil {
			return ""
		}
		if v, ok := args[key].(string); ok {
			return v
		}
		return ""
	}
	out := make([]string, 0, 24)
	sub := lipgloss.NewStyle().Foreground(tuiSub)
	faint := lipgloss.NewStyle().Foreground(tuiFaint)
	if patch := strField("patch"); patch != "" {
		plines := strings.Split(strings.TrimRight(patch, "\n"), "\n")
		out = append(out, faint.Render(fmt.Sprintf("完整补丁预览（%d 行）", len(plines))))
		limit := len(plines)
		if limit > 60 {
			limit = 60
		}
		for i := 0; i < limit; i++ {
			l := clipPlain(strings.ReplaceAll(plines[i], "\t", "  "), maxInt(10, inner))
			switch {
			case strings.HasPrefix(plines[i], "***"):
				out = append(out, lipgloss.NewStyle().Foreground(tuiInfo).Bold(true).Render(l))
			case strings.HasPrefix(plines[i], "+") && len(l) > 1:
				out = append(out, lipgloss.NewStyle().Foreground(tuiGood).Render("+")+tuiHighlightCode(clipPlain(plines[i][1:], maxInt(10, inner-1))))
			case strings.HasPrefix(plines[i], "-") && len(l) > 1:
				out = append(out, lipgloss.NewStyle().Foreground(tuiErr).Render("-")+tuiHighlightCode(clipPlain(plines[i][1:], maxInt(10, inner-1))))
			case strings.HasPrefix(plines[i], "+"):
				out = append(out, lipgloss.NewStyle().Foreground(tuiGood).Render(l))
			case strings.HasPrefix(plines[i], "-"):
				out = append(out, lipgloss.NewStyle().Foreground(tuiErr).Render(l))
			case strings.HasPrefix(plines[i], "@@"):
				out = append(out, lipgloss.NewStyle().Foreground(tuiWarn).Render(l))
			default:
				out = append(out, sub.Render(l))
			}
		}
		if limit < len(plines) {
			out = append(out, faint.Render(fmt.Sprintf("… 余下 %d 行请见任务详情", len(plines)-limit)))
		}
		return out
	}
	if content, ok := args["content"].(string); ok && strField("path") != "" {
		clines := strings.Split(strings.TrimRight(content, "\n"), "\n")
		out = append(out, faint.Render(fmt.Sprintf("完整写入预览 %s（%d 行）", strField("path"), len(clines))))
		limit := len(clines)
		if limit > 40 {
			limit = 40
		}
		for i := 0; i < limit; i++ {
			l := clipPlain("+ "+strings.ReplaceAll(clines[i], "\t", "  "), maxInt(10, inner))
			out = append(out, lipgloss.NewStyle().Foreground(tuiGood).Render(l))
		}
		if limit < len(clines) {
			out = append(out, faint.Render(fmt.Sprintf("… 余下 %d 行请见任务详情", len(clines)-limit)))
		}
		return out
	}
	inLines := wrapPlainLines(raw, inner)
	max := 8
	for i, l := range inLines {
		if i >= max {
			out = append(out, faint.Render("…（输入较长，完整内容见任务详情）"))
			break
		}
		out = append(out, sub.Render(l))
	}
	return out
}

func (m *tuiModel) renderApprovalBox(w int) string {
	ev := m.pendingApproval
	if ev == nil {
		return ""
	}
	boxW := w - 2
	if boxW < 30 {
		boxW = 30
	}
	inner := boxW - 4
	title := lipgloss.NewStyle().Foreground(tuiWarn).Bold(true).Render("⚠ 需要确认  ") +
		lipgloss.NewStyle().Foreground(tuiText).Bold(true).Render(ev.Name) +
		lipgloss.NewStyle().Foreground(tuiSub).Render("  ·  "+ev.Summary)
	var lines []string
	lines = append(lines, clipANSI(title, boxW-2))
	if strings.TrimSpace(ev.Input) != "" && strings.TrimSpace(ev.Input) != "{}" {
		lines = append(lines, tuiApprovalPreviewLines(ev, inner)...)
	}
	hint := lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("y") + lipgloss.NewStyle().Foreground(tuiSub).Render(" 允许  ") +
		lipgloss.NewStyle().Foreground(tuiErr).Bold(true).Render("n") + lipgloss.NewStyle().Foreground(tuiSub).Render(" 拒绝  ") +
		lipgloss.NewStyle().Foreground(tuiFaint).Render("（Esc 也可拒绝）")
	lines = append(lines, hint)
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(tuiWarn).
		Padding(0, 1).
		Width(boxW - 2).
		Render(strings.Join(lines, "\n"))
}

func (m *tuiModel) renderStatusLine(w int) string {
	var leftParts []string
	leftParts = append(leftParts, lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render(modeLabel(m.mode)))
	if m.reasoning != "" {
		leftParts = append(leftParts, lipgloss.NewStyle().Foreground(tuiSub).Render("推理 "+m.reasoning))
	}
	if m.goal {
		leftParts = append(leftParts, lipgloss.NewStyle().Foreground(tuiInfo).Render("目标模式"))
	}
	if m.offline {
		leftParts = append(leftParts, lipgloss.NewStyle().Foreground(tuiWarn).Render("断网"))
	}
	if m.projectName != "" {
		leftParts = append(leftParts, lipgloss.NewStyle().Foreground(tuiSub).Render("项目 "+clipPlain(m.projectName, 16)))
	}
	left := " " + strings.Join(leftParts, lipgloss.NewStyle().Foreground(tuiFaint).Render(" · "))

	var right string
	now := time.Now()
	switch {
	case m.flash != "" && now.Before(m.flashUntil):
		right = lipgloss.NewStyle().Foreground(tuiWarn).Render(m.flash)
	case m.pendingApproval != nil:
		right = lipgloss.NewStyle().Foreground(tuiWarn).Render("等待你确认工具调用")
	case m.running:
		right = lipgloss.NewStyle().Foreground(tuiSub).Render("Esc 取消 · 输入后 Enter 排队")
	case m.input.Value() != "":
		right = lipgloss.NewStyle().Foreground(tuiFaint).Render("Enter 发送 · @ 引用文件 · Ctrl+J 换行")
	case len(m.queue) > 0:
		right = lipgloss.NewStyle().Foreground(tuiFaint).Render("Enter 发送 · /queue 查看队列 · PgUp/PgDn 翻阅")
	default:
		right = lipgloss.NewStyle().Foreground(tuiFaint).Render("Enter 发送 · /help 命令 · PgUp/PgDn 翻阅")
	}
	right = " " + right + " "
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		// 只保留右侧提示
		if lipgloss.Width(right) > w {
			return clipANSI(right, w)
		}
		return strings.Repeat(" ", maxInt(0, w-lipgloss.Width(right))) + right
	}
	return left + strings.Repeat(" ", gap) + right
}

// ---------- 对话记录渲染 ----------

func (m *tuiModel) transcriptLines() []string {
	w := m.width
	if w < 40 {
		w = 40
	}
	rendered := m.renderTranscript(w)
	if strings.TrimSpace(rendered) == "" {
		return nil
	}
	rendered = strings.TrimRight(rendered, "\n")
	return strings.Split(rendered, "\n")
}

func (m *tuiModel) renderTranscript(w int) string {
	var parts []string
	for i := range m.blocks {
		b := renderBlock(m.blocks[i], w, i == m.activeBlock && m.running)
		if b != "" {
			parts = append(parts, b)
		}
	}
	return strings.Join(parts, "\n\n")
}

func renderBlock(b tuiBlock, w int, active bool) string {
	inner := w - 4
	if inner < 20 {
		inner = 20
	}
	switch b.Kind {
	case "welcome":
		title := lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("◉ Badseed") +
			lipgloss.NewStyle().Foreground(tuiSub).Render("  /  TERMINAL WORKBENCH")
		body := wrapAndStyle(b.Text, inner-2, lipgloss.NewStyle().Foreground(tuiSub))
		return lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(tuiFaint).
			Padding(1, 2).
			Width(inner).
			Render(title + "\n\n" + body)
	case "user":
		header := lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("› 你") + blockTime(b.Time)
		body := wrapPlainLines(b.Text, inner-2)
		styled := make([]string, 0, len(body))
		for _, l := range body {
			styled = append(styled, lipgloss.NewStyle().Foreground(tuiText).Render(l))
		}
		box := lipgloss.NewStyle().
			Border(lipgloss.ThickBorder(), false, false, false, true).
			BorderForeground(tuiAccent).
			PaddingLeft(1).
			Render(strings.Join(styled, "\n"))
		return header + "\n" + box
	case "assistant":
		return renderAssistantBlock(b, inner, active)
	case "diff":
		header := lipgloss.NewStyle().Foreground(tuiInfo).Bold(true).Render("◇ git diff") + blockTime(b.Time)
		var lines []string
		for _, raw := range strings.Split(strings.TrimRight(b.Text, "\n"), "\n") {
			for _, l := range wrapPlainLines(raw, inner) {
				st := lipgloss.NewStyle().Foreground(tuiSub)
				switch {
				case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"), strings.HasPrefix(l, "diff --git"), strings.HasPrefix(l, "index "):
					st = lipgloss.NewStyle().Foreground(tuiFaint)
				case strings.HasPrefix(l, "+"):
					st = lipgloss.NewStyle().Foreground(tuiGood)
				case strings.HasPrefix(l, "-"):
					st = lipgloss.NewStyle().Foreground(tuiErr)
				case strings.HasPrefix(l, "@@"):
					st = lipgloss.NewStyle().Foreground(tuiInfo)
				}
				lines = append(lines, st.Render(l))
			}
		}
		return header + "\n" + strings.Join(lines, "\n")
	case "error":
		title := lipgloss.NewStyle().Foreground(tuiErr).Bold(true).Render("✗ "+titleOr(b.Title, "错误")) + blockTime(b.Time)
		body := wrapAndStyle(b.Text, inner, lipgloss.NewStyle().Foreground(tuiErr))
		return title + "\n" + body
	default:
		title := lipgloss.NewStyle().Foreground(tuiSub).Bold(true).Render("· "+titleOr(b.Title, "提示")) + blockTime(b.Time)
		body := wrapAndStyle(b.Text, inner, lipgloss.NewStyle().Foreground(tuiSub))
		return title + "\n" + body
	}
}

func renderAssistantBlock(b tuiBlock, inner int, active bool) string {
	label := lipgloss.NewStyle().Foreground(tuiAccent).Bold(true).Render("◉ Badseed")
	status := ""
	statusColor := tuiSub
	if b.Task != nil {
		switch b.Task.Status {
		case "done":
			status = "完成"
			statusColor = tuiGood
		case "error":
			status = "出错"
			statusColor = tuiErr
		case "cancelled":
			status = "已取消"
			statusColor = tuiWarn
		case "waiting_approval":
			status = "等待确认"
			statusColor = tuiWarn
		default:
			if b.Streaming {
				status = "执行中"
				statusColor = tuiAccent
			}
		}
	} else if b.Streaming {
		status = "执行中"
		statusColor = tuiAccent
	}
	header := label + blockTime(b.Time)
	if status != "" {
		header += lipgloss.NewStyle().Foreground(statusColor).Render("  ·  " + status)
	}
	var lines []string
	lines = append(lines, header)
	bodyLines := 0

	appendBody := func(text string, style lipgloss.Style) {
		for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
			for _, wl := range wrapPlainLines(l, inner-2) {
				lines = append(lines, " "+style.Render(wl))
				bodyLines++
			}
		}
	}

	if b.Task != nil {
		// 工具步骤（usage 等元事件不当作工具步骤展示）
		for _, ev := range b.Task.Events {
			if ev.Name == "usage" || ev.Type == "usage" {
				continue
			}
			icon, iconStyle := eventIcon(ev.Status)
			name := ev.Name
			if strings.TrimSpace(name) == "" {
				name = ev.Type
			}
			summary := strings.TrimSpace(ev.Summary)
			line := " " + iconStyle.Render(icon) + " " + lipgloss.NewStyle().Foreground(tuiText).Bold(true).Render(name)
			if summary != "" {
				line += lipgloss.NewStyle().Foreground(tuiSub).Render(" · " + clipPlain(summary, maxInt(10, inner-20)))
			}
			if ev.Status == "waiting" && ev.Approval == "" {
				line += lipgloss.NewStyle().Foreground(tuiWarn).Render("  ⚠ 等待确认")
			}
			lines = append(lines, line)
			bodyLines++
			if ev.Status == "error" && strings.TrimSpace(ev.Output) != "" {
				outLines := wrapPlainLines(strings.TrimSpace(ev.Output), inner-4)
				max := 4
				for i, ol := range outLines {
					if i >= max {
						lines = append(lines, lipgloss.NewStyle().Foreground(tuiFaint).Render("    …（输出已折叠）"))
						break
					}
					lines = append(lines, lipgloss.NewStyle().Foreground(tuiErr).Render("    "+ol))
				}
				bodyLines++
			}
		}
	}

	text := assistantText(b.Task, b.Text, b.Streaming)
	if text == "" {
		if b.Streaming || active {
			text = "正在思考…"
		} else if b.Task != nil && b.Task.Status == "cancelled" {
			text = "任务已取消。可继续输入，或用 /resume 恢复历史会话。"
		} else if b.Task != nil && b.Task.Status == "done" {
			text = "任务完成（没有文本回复）。"
		}
	}
	if text != "" {
		style := lipgloss.NewStyle().Foreground(tuiText)
		if b.Task != nil && b.Task.Status == "error" && b.Task.Result == "" && b.Task.LiveText == "" {
			style = lipgloss.NewStyle().Foreground(tuiErr)
		}
		appendBody(text, style)
		if b.Streaming {
			// 在最后一行追加光标
			if len(lines) > 0 {
				lines[len(lines)-1] += lipgloss.NewStyle().Foreground(tuiAccent).Render("▍")
			}
		}
	}
	if b.Task != nil && b.Task.Error != "" && b.Task.Status != "done" {
		appendBody(b.Task.Error, lipgloss.NewStyle().Foreground(tuiErr))
	}
	if b.Task != nil && len(b.Task.Changes) > 0 {
		for _, ch := range b.Task.Changes {
			label := changeLabel(ch.Status)
			extra := ""
			if ch.Before > 0 || ch.After > 0 {
				extra = fmt.Sprintf("  (%d → %d 行)", ch.Before, ch.After)
			}
			lines = append(lines, lipgloss.NewStyle().Foreground(tuiSub).Render(fmt.Sprintf(" Δ %s %s%s", label, ch.Path, extra)))
		}
		bodyLines++
	}
	return strings.Join(lines, "\n")
}

func assistantText(t *sdk.Task, fallback string, streaming bool) string {
	if t != nil {
		if t.Result != "" && !streaming {
			return strings.TrimSpace(t.Result)
		}
		if strings.TrimSpace(t.LiveText) != "" {
			return strings.TrimSpace(t.LiveText)
		}
		if t.Result != "" {
			return strings.TrimSpace(t.Result)
		}
		if t.Error != "" && t.Status == "error" {
			return strings.TrimSpace(t.Error)
		}
		return ""
	}
	return fallback
}

func changeLabel(status string) string {
	switch status {
	case "added", "add", "created":
		return "新增"
	case "deleted", "delete", "removed":
		return "删除"
	case "renamed":
		return "重命名"
	default:
		return "修改"
	}
}

func eventIcon(status string) (string, lipgloss.Style) {
	switch status {
	case "done", "ok", "success", "completed":
		return "✓", lipgloss.NewStyle().Foreground(tuiGood)
	case "error", "failed":
		return "✗", lipgloss.NewStyle().Foreground(tuiErr)
	case "waiting":
		return "⚠", lipgloss.NewStyle().Foreground(tuiWarn)
	case "running", "in_progress":
		return "…", lipgloss.NewStyle().Foreground(tuiInfo)
	case "skipped":
		return "↷", lipgloss.NewStyle().Foreground(tuiFaint)
	default:
		return "·", lipgloss.NewStyle().Foreground(tuiSub)
	}
}

func blockTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return lipgloss.NewStyle().Foreground(tuiFaint).Render("  " + t.Local().Format("15:04"))
}

func titleOr(v, fallback string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return fallback
	}
	return v
}

// ---------- 文本宽度与换行 ----------

func wrapAndStyle(text string, width int, style lipgloss.Style) string {
	lines := wrapPlainLines(text, width)
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, style.Render(l))
	}
	return strings.Join(out, "\n")
}

// wrapPlainLines 按终端显示宽度换行（中文等宽字符按 2 列计算），保留原有换行与缩进。
func wrapPlainLines(text string, width int) []string {
	if width < 4 {
		width = 4
	}
	rawLines := strings.Split(text, "\n")
	var out []string
	for _, raw := range rawLines {
		raw = strings.TrimRight(raw, "\r")
		if raw == "" {
			out = append(out, "")
			continue
		}
		out = append(out, wrapOneLine(raw, width)...)
	}
	if len(out) == 0 {
		out = []string{""}
	}
	return out
}

func wrapOneLine(s string, width int) []string {
	if runewidth.StringWidth(s) <= width {
		return []string{s}
	}
	var lines []string
	var cur []rune
	curW := 0
	lastSpace := -1
	flush := func(breakAtSpace bool) {
		if len(cur) == 0 {
			return
		}
		if breakAtSpace && lastSpace > 0 && lastSpace < len(cur)-1 {
			lines = append(lines, strings.TrimRight(string(cur[:lastSpace]), " "))
			cur = append([]rune{}, []rune(strings.TrimLeft(string(cur[lastSpace+1:]), " "))...)
			curW = runewidth.StringWidth(string(cur))
		} else {
			lines = append(lines, string(cur))
			cur = nil
			curW = 0
		}
		lastSpace = -1
		for i, r := range cur {
			if r == ' ' {
				lastSpace = i
			}
		}
	}
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if curW+rw > width && len(cur) > 0 {
			flush(true)
			if r == ' ' && len(cur) == 0 {
				continue
			}
		}
		cur = append(cur, r)
		curW += rw
		if r == ' ' {
			lastSpace = len(cur) - 1
		}
	}
	if len(cur) > 0 {
		lines = append(lines, string(cur))
	}
	if len(lines) == 0 {
		return []string{s}
	}
	return lines
}

func clipPlain(s string, maxW int) string {
	if maxW <= 0 || runewidth.StringWidth(s) <= maxW {
		return s
	}
	if maxW == 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if w+rw > maxW-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String() + "…"
}

// clipANSI 按显示宽度裁剪带 ANSI 样式的字符串。
func clipANSI(s string, maxW int) string {
	if maxW <= 0 || lipgloss.Width(s) <= maxW {
		return s
	}
	// 简化处理：仅在需要裁剪时按可见宽度逐段保留 ANSI 序列。
	var b strings.Builder
	w := 0
	inEsc := false
	escBuf := strings.Builder{}
	for _, r := range s {
		if inEsc {
			escBuf.WriteRune(r)
			if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
				b.WriteString(escBuf.String())
				escBuf.Reset()
				inEsc = false
			}
			continue
		}
		if r == '\x1b' {
			inEsc = true
			escBuf.Reset()
			escBuf.WriteRune(r)
			continue
		}
		rw := runewidth.RuneWidth(r)
		if w+rw > maxW-1 {
			b.WriteString("…")
			break
		}
		b.WriteRune(r)
		w += rw
	}
	// 关闭可能遗留的样式
	b.WriteString("\x1b[0m")
	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
