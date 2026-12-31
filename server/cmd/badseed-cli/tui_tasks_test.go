package main

import (
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	sdk "badseed.local/sdk/badseed"
)

var tuiAnsiRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func tuiPlain(s string) string { return tuiAnsiRE.ReplaceAllString(s, "") }

func TestTasksPanelRendersRuntimeAndSubagentTree(t *testing.T) {
	m := tuiTestModel(&sdk.Client{BaseURL: "http://test"})
	m.tasksPanel = &tuiTasksPanel{tasks: []sdk.Task{
		{ID: "task-running-123456", Prompt: "修复远程构建", Status: "running", ModelName: "模型甲", Runtime: "remote", RuntimeLabel: "远程 SSH", RemoteRoot: "/srv/app",
			Subtasks: []sdk.Subtask{{ID: "sub-111111", Description: "检查依赖", Status: "done", Rounds: 2}, {ID: "sub-222222", Description: "跑测试", Status: "running"}}},
		{ID: "task-failed-654321", Prompt: "整理文档", Status: "error", ModelName: "模型乙", Error: "上游超时"},
	}}
	view := tuiAssertViewFits(t, m, 96, 30)
	plain := tuiPlain(view)
	for _, want := range []string{"多任务切换", "修复远程构建", "远程 SSH", "↳", "检查依赖", "跑测试", "2 轮"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("tasks panel missing %q:\n%s", want, plain)
		}
	}
	// 移动选择与 Esc 关闭
	mm, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	m = mm.(*tuiModel)
	if m.tasksPanel.idx != 1 {
		t.Fatalf("down should select second task, got idx=%d", m.tasksPanel.idx)
	}
	if plain2 := tuiPlain(tuiAssertViewFits(t, m, 96, 30)); !strings.Contains(plain2, "上游超时") {
		t.Fatalf("second task error detail missing:\n%s", plain2)
	}
	mm, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	m = mm.(*tuiModel)
	if m.tasksPanel != nil {
		t.Fatal("esc should close tasks panel")
	}
}

func TestTasksPanelSlashAndApprovalPreview(t *testing.T) {
	if cmd, ok, _ := resolveSlash("/tasks"); !ok || cmd.Name != "/tasks" {
		t.Fatalf("/tasks not registered: %+v %v", cmd, ok)
	}
	if cmd, ok, _ := resolveSlash("/rename 新标题"); !ok || cmd.Name != "/rename" {
		t.Fatalf("/rename not registered: %+v %v", cmd, ok)
	}
	ev := &sdk.Event{Name: "apply_patch", Input: `{"patch":"*** Begin Patch\n*** Update File: a.go\n@@\n-func old() {}\n+func new() {}\n*** End Patch"}`}
	preview := tuiPlain(strings.Join(tuiApprovalPreviewLines(ev, 80), "\n"))
	for _, want := range []string{"完整补丁预览", "*** Update File: a.go", "-func old() {}", "+func new() {}"} {
		if !strings.Contains(preview, want) {
			t.Fatalf("approval preview missing %q:\n%s", want, preview)
		}
	}
	writeEv := &sdk.Event{Name: "write", Input: `{"path":"notes/a.txt","content":"line1\nline2\n"}`}
	wp := tuiPlain(strings.Join(tuiApprovalPreviewLines(writeEv, 80), "\n"))
	if !strings.Contains(wp, "完整写入预览 notes/a.txt") || !strings.Contains(wp, "+ line1") {
		t.Fatalf("write preview mismatch:\n%s", wp)
	}
	code := `func main() { return "x" } // ok`
	if got := tuiPlain(tuiHighlightCode(code)); got != code {
		t.Fatalf("highlight changed text: %q != %q", got, code)
	}
}
