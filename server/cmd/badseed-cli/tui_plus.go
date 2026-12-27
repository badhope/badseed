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

// ---------- @ 工作区文件补全与 /files ----------

type filesLoadedMsg struct {
	projectID string
	files     []sdk.FileEntry
	err       error
}

func (m *tuiModel) loadFilesCmd() tea.Cmd {
	c := m.client
	projectID := m.projectID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		files, err := c.ListWorkspaceFiles(ctx, projectID)
		return filesLoadedMsg{projectID: projectID, files: files, err: err}
	}
}

func (m *tuiModel) maybeLoadFilesCmd() tea.Cmd {
	if m.filesLoading || (m.filesLoaded && m.filesProject == m.projectID) {
		return nil
	}
	m.filesLoading = true
	return m.loadFilesCmd()
}

func (m *tuiModel) forceLoadFilesCmd() tea.Cmd {
	if m.filesLoading {
		return nil
	}
	m.filesLoaded = false
	m.filesErr = ""
	m.filesLoading = true
	return m.loadFilesCmd()
}

func (m *tuiModel) resetFiles() {
	m.workspaceFiles = nil
	m.filesLoaded = false
	m.filesLoading = false
	m.filesErr = ""
	m.filesProject = ""
	m.filePaletteVisible = false
	m.filePalette = nil
	m.filePaletteIdx = 0
	m.filePaletteQuery = ""
	m.fileTokenStart = 0
	m.filePaletteDismiss = ""
	m.filesListRequested = false
	m.filesListQuery = ""
}

func (m *tuiModel) handleFilesLoaded(msg filesLoadedMsg) tea.Cmd {
	if msg.projectID != m.projectID {
		// 切换工作组后到达的旧响应直接丢弃，避免文件列表串项目。
		return nil
	}
	m.filesLoading = false
	m.filesLoaded = true
	m.filesProject = msg.projectID
	if msg.err != nil {
		m.workspaceFiles = nil
		m.filesErr = tuiErrorText(msg.err)
		if m.filesListRequested {
			q := m.filesListQuery
			m.filesListRequested = false
			m.filesListQuery = ""
			m.appendSystem("错误", "读取工作区文件失败（"+q+"）："+m.filesErr, true)
		}
	} else {
		m.filesErr = ""
		kept := make([]sdk.FileEntry, 0, len(msg.files))
		for _, f := range msg.files {
			if tuiBuiltinSkillPath(f.Path) {
				continue
			}
			if msg.projectID == "" && (f.Path == "projects" || strings.HasPrefix(f.Path, "projects/")) {
				continue
			}
			kept = append(kept, f)
		}
		m.workspaceFiles = kept
		if m.filesListRequested {
			q := m.filesListQuery
			m.filesListRequested = false
			m.filesListQuery = ""
			m.appendSystem("文件", m.formatFileList(q), false)
		}
	}
	m.syncFilePalette()
	return nil
}

func (m *tuiModel) syncFilePalette() {
	val := m.input.Value()
	if m.filePaletteDismiss != "" && val != m.filePaletteDismiss {
		m.filePaletteDismiss = ""
	}
	hide := func() {
		m.filePaletteVisible = false
		m.filePalette = nil
		m.filePaletteQuery = ""
		m.fileTokenStart = 0
	}
	if m.paletteVisible || m.loading || m.review != nil || val == m.filePaletteDismiss {
		hide()
		return
	}
	if strings.HasPrefix(strings.TrimSpace(val), "/") {
		hide()
		return
	}
	// 取最后一个空白分隔的输入片段，在其中找最后一个 @ 作为引用起点。
	tokStart := len(val)
	for tokStart > 0 {
		c := val[tokStart-1]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			break
		}
		tokStart--
	}
	at := strings.LastIndex(val[tokStart:], "@")
	if at < 0 {
		hide()
		return
	}
	start := tokStart + at
	if start > tokStart {
		// 邮箱等 token 内部的 @ 不触发文件补全；只在起点或中文等非 ASCII 字符之后识别引用。
		prev := val[start-1]
		if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') || prev == '_' || prev == '.' || prev == '-' {
			hide()
			return
		}
	}
	query := val[start+1:]
	if strings.ContainsAny(query, " \t\n\r") {
		hide()
		return
	}
	oldQuery := m.filePaletteQuery
	m.fileTokenStart = start
	m.filePaletteQuery = query
	if !m.filePaletteVisible || oldQuery != query {
		m.filePaletteIdx = 0
	}
	m.filePaletteVisible = true
	if !m.filesLoaded || m.filesProject != m.projectID {
		m.filePalette = nil
		return
	}
	m.filePalette = filterTUIFiles(m.workspaceFiles, query, 12)
	if m.filePaletteIdx >= len(m.filePalette) {
		m.filePaletteIdx = 0
	}
	if m.filePaletteIdx < 0 {
		m.filePaletteIdx = 0
	}
}

func (m *tuiModel) dismissFilePalette() {
	m.filePaletteDismiss = m.input.Value()
	m.filePaletteVisible = false
	m.filePalette = nil
	m.filePaletteQuery = ""
	m.fileTokenStart = 0
}

func (m *tuiModel) applyFileCompletion() bool {
	if !m.filePaletteVisible || len(m.filePalette) == 0 {
		return false
	}
	idx := m.filePaletteIdx
	if idx < 0 || idx >= len(m.filePalette) {
		idx = 0
	}
	f := m.filePalette[idx]
	val := m.input.Value()
	if m.fileTokenStart < 0 || m.fileTokenStart > len(val) {
		return false
	}
	insert := "@" + f.Path
	if f.IsDir {
		insert += "/"
	} else {
		insert += " "
	}
	m.input.SetValue(val[:m.fileTokenStart] + insert)
	m.input.CursorEnd()
	m.filePaletteIdx = 0
	m.filePaletteDismiss = ""
	m.syncPalette()
	return true
}

func filterTUIFiles(files []sdk.FileEntry, query string, limit int) []sdk.FileEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	var prefix, sub, fuzzy []sdk.FileEntry
	for _, f := range files {
		if q == "" {
			prefix = append(prefix, f)
			continue
		}
		name := strings.ToLower(f.Name)
		p := strings.ToLower(f.Path)
		switch {
		case strings.HasPrefix(name, q) || strings.HasPrefix(p, q):
			prefix = append(prefix, f)
		case strings.Contains(name, q) || strings.Contains(p, q):
			sub = append(sub, f)
		case len(q) >= 2 && tuiSubsequence(q, name):
			fuzzy = append(fuzzy, f)
		}
	}
	out := make([]sdk.FileEntry, 0, len(prefix)+len(sub)+len(fuzzy))
	out = append(out, prefix...)
	out = append(out, sub...)
	out = append(out, fuzzy...)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func tuiSubsequence(needle, hay string) bool {
	if needle == "" {
		return true
	}
	qi := 0
	for i := 0; i < len(hay) && qi < len(needle); i++ {
		if hay[i] == needle[qi] {
			qi++
		}
	}
	return qi == len(needle)
}

func (m *tuiModel) renderFilePalette(w int) string {
	if !m.filePaletteVisible {
		return ""
	}
	if !m.filesLoaded || m.filesProject != m.projectID {
		return lipgloss.NewStyle().Foreground(tuiSub).Render(clipANSI("  @ 正在读取工作区文件…", w))
	}
	if m.filesErr != "" {
		return lipgloss.NewStyle().Foreground(tuiErr).Render(clipANSI("  ✗ 读取工作区文件失败："+m.filesErr+"（/files 重试）", w))
	}
	if len(m.filePalette) == 0 {
		hint := "没有匹配的工作区文件"
		if strings.TrimSpace(m.filePaletteQuery) != "" {
			hint = "没有匹配「" + clipPlain(m.filePaletteQuery, 32) + "」的工作区文件"
		}
		return lipgloss.NewStyle().Foreground(tuiSub).Render(clipANSI("  "+hint+" · 空格可结束引用", w))
	}
	idx := m.filePaletteIdx
	if idx < 0 || idx >= len(m.filePalette) {
		idx = 0
	}
	start := 0
	visible := 6
	if m.height < 24 {
		visible = 3
	}
	if idx >= visible {
		start = idx - visible + 1
	}
	end := start + visible
	if end > len(m.filePalette) {
		end = len(m.filePalette)
	}
	var b strings.Builder
	for i := start; i < end; i++ {
		f := m.filePalette[i]
		prefix := "  "
		pathStyle := lipgloss.NewStyle().Foreground(tuiSub)
		if i == idx {
			prefix = lipgloss.NewStyle().Foreground(tuiAccent).Render("▸ ")
			pathStyle = lipgloss.NewStyle().Foreground(tuiAccent).Bold(true)
		}
		path := "@" + f.Path
		meta := ""
		if f.IsDir {
			meta = "目录"
		} else if f.Ext != "" {
			meta = f.Ext + " · " + formatBytesTUI(f.Size)
		} else {
			meta = formatBytesTUI(f.Size)
		}
		line := prefix + pathStyle.Render(path) + lipgloss.NewStyle().Foreground(tuiFaint).Render("  "+meta)
		b.WriteString(clipANSI(line, w))
		b.WriteString("\n")
	}
	b.WriteString(lipgloss.NewStyle().Foreground(tuiFaint).Render("  Tab/Enter 补全 · ↑↓ 选择 · Esc 关闭"))
	return b.String()
}

func (m *tuiModel) formatFileList(query string) string {
	if len(m.workspaceFiles) == 0 {
		return "当前工作区还没有文件。"
	}
	limit := 40
	matches := filterTUIFiles(m.workspaceFiles, query, limit)
	var b strings.Builder
	if strings.TrimSpace(query) == "" {
		fmt.Fprintf(&b, "工作区文件（共 %d 个，最多显示 %d 个）：\n", len(m.workspaceFiles), limit)
	} else {
		fmt.Fprintf(&b, "匹配「%s」的工作区文件（%d 个，最多显示 %d 个；共 %d 个文件）：\n", strings.TrimSpace(query), len(matches), limit, len(m.workspaceFiles))
	}
	if len(matches) == 0 {
		b.WriteString("  （没有匹配项）\n")
	}
	for _, f := range matches {
		if f.IsDir {
			b.WriteString("  " + padRightPlain(f.Path+"/", 48) + " 目录\n")
		} else {
			b.WriteString("  " + padRightPlain(f.Path, 48) + " " + formatBytesTUI(f.Size) + "\n")
		}
	}
	b.WriteString("\n在输入中使用 @ 文件名 触发补全并引用工作区路径。")
	return strings.TrimRight(b.String(), "\n")
}

func formatBytesTUI(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%dB", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1fKB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1fMB", float64(n)/(1024*1024))
}

func padRightPlain(s string, width int) string {
	pad := width - lipgloss.Width(s)
	if pad <= 0 {
		return s
	}
	return s + strings.Repeat(" ", pad)
}

// ---------- 运行中输入排队 ----------

func (m *tuiModel) queuePrompt(text string) {
	m.queue = append(m.queue, text)
	m.flashMsg(fmt.Sprintf("已排队第 %d 条，任务结束后自动发送", len(m.queue)))
}

func (m *tuiModel) handleQueueSlash(arg string) tea.Cmd {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "":
		m.appendSystem("队列", m.formatQueue(), false)
	case "clear":
		n := len(m.queue)
		m.queue = nil
		if n == 0 {
			m.appendSystem("队列", "队列原本就是空的。", false)
		} else {
			m.appendSystem("队列", fmt.Sprintf("已清空 %d 条排队消息。", n), false)
		}
	case "send":
		if len(m.queue) == 0 {
			m.appendSystem("队列", "队列为空。", false)
		} else if m.running {
			m.appendSystem("队列", "任务运行中：当前任务完成后会自动发送队首消息，无需手动发送。", false)
		} else {
			next := m.queue[0]
			m.queue = m.queue[1:]
			m.appendSystem("队列", "立即发送排队消息："+clipPlain(oneLineTUI(next), 60), false)
			return m.submitPrompt(next)
		}
	default:
		m.appendSystem("命令", "用法：/queue 查看 · /queue send 发送队首 · /queue clear 清空。", true)
	}
	return nil
}

func (m *tuiModel) formatQueue() string {
	if len(m.queue) == 0 {
		return "当前没有排队消息。任务运行中按 Enter 可把下一条任务加入队列，当前任务结束后自动发送。"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "排队消息（%d 条，任务完成后自动发送队首）：\n", len(m.queue))
	limit := len(m.queue)
	if limit > 10 {
		limit = 10
	}
	for i := 0; i < limit; i++ {
		fmt.Fprintf(&b, "  %2d. %s\n", i+1, oneLineTUI(m.queue[i]))
	}
	if len(m.queue) > limit {
		fmt.Fprintf(&b, "  …另有 %d 条\n", len(m.queue)-limit)
	}
	b.WriteString("\n/queue send 立即发送队首（空闲时）· /queue clear 清空")
	return strings.TrimRight(b.String(), "\n")
}

func (m *tuiModel) renderQueueBar(w int) string {
	if len(m.queue) == 0 {
		return ""
	}
	label := lipgloss.NewStyle().Foreground(tuiWarn).Bold(true).Render(fmt.Sprintf("⏳ 排队 %d 条", len(m.queue)))
	parts := []string{label}
	for i := 0; i < len(m.queue) && i < 2; i++ {
		parts = append(parts, lipgloss.NewStyle().Foreground(tuiSub).Render(fmt.Sprintf("%d) %s", i+1, clipPlain(oneLineTUI(m.queue[i]), 28))))
	}
	if len(m.queue) > 2 {
		parts = append(parts, lipgloss.NewStyle().Foreground(tuiFaint).Render("…"))
	}
	parts = append(parts, lipgloss.NewStyle().Foreground(tuiFaint).Render("任务结束后自动发送 · /queue 管理"))
	line := " " + strings.Join(parts, lipgloss.NewStyle().Foreground(tuiFaint).Render("  ·  "))
	return clipANSI(line, w)
}

func oneLineTUI(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// tuiBuiltinSkillPath 与 Web 端 Agent 页保持同一口径：内置技能目录属于工作区基础设施，不进入 @ 文件候选。
func tuiBuiltinSkillPath(path string) bool {
	if path == "skills" || strings.HasPrefix(path, "skills/") {
		return true
	}
	if strings.HasPrefix(path, "projects/") {
		rest := strings.TrimPrefix(path, "projects/")
		if i := strings.Index(rest, "/"); i >= 0 {
			tail := rest[i+1:]
			return tail == "skills" || strings.HasPrefix(tail, "skills/")
		}
	}
	return false
}
