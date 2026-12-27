package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	sdk "badseed.local/sdk/badseed"
)

func tuiAssertViewFits(t *testing.T, m *tuiModel, w, h int) string {
	t.Helper()
	m.width, m.height = w, h
	m.resizeInput()
	view := m.View()
	lines := strings.Split(view, "\n")
	if len(lines) > h {
		t.Fatalf("%dx%d: view has %d lines, exceeds height\n%s", w, h, len(lines), view)
	}
	for i, line := range lines {
		if lw := lipgloss.Width(line); lw > w {
			t.Fatalf("%dx%d: line %d width %d exceeds width: %q", w, h, i, lw, line)
		}
	}
	return view
}

func tuiDemoFiles() []sdk.FileEntry {
	return []sdk.FileEntry{
		{Path: "server", Name: "server", IsDir: true},
		{Path: "server/cmd/badseed-cli", Name: "badseed-cli", IsDir: true},
		{Path: "server/cmd/badseed-cli/tui.go", Name: "tui.go", Size: 2048, Ext: "go"},
		{Path: "server/cmd/badseed-cli/tui_view.go", Name: "tui_view.go", Size: 1024, Ext: "go"},
		{Path: "docs/PRD.zh-CN.md", Name: "PRD.zh-CN.md", Size: 4096, Ext: "md"},
		{Path: "web/src/views/Chat.tsx", Name: "Chat.tsx", Size: 8192, Ext: "tsx"},
	}
}

func TestTUIFileCompletionAndLoading(t *testing.T) {
	m := tuiTestModel(sdk.New("http://example.test", "tok"))
	m.projectID = "proj_1"
	m.workspaceFiles = tuiDemoFiles()
	m.filesProject = "proj_1"
	m.filesLoaded = true

	tuiType(m, "检查 @tui")
	if !m.filePaletteVisible {
		t.Fatal("typing @tui should open file palette")
	}
	if len(m.filePalette) != 2 || m.filePalette[0].Name != "tui.go" {
		t.Fatalf("file palette = %+v", m.filePalette)
	}
	if !strings.Contains(m.View(), "Tab/Enter 补全") {
		t.Fatal("file palette should render completion hint")
	}
	// Tab 补全文件并追加空格，随后关闭补全
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := m.input.Value(); got != "检查 @server/cmd/badseed-cli/tui.go " {
		t.Fatalf("tab completion input = %q", got)
	}
	if m.filePaletteVisible {
		t.Fatal("palette should close after completing a file")
	}

	// 目录补全保留在目录内继续筛选
	m.input.SetValue("检查 @serve")
	m.syncPalette()
	if !m.filePaletteVisible || len(m.filePalette) == 0 || !m.filePalette[0].IsDir {
		t.Fatalf("dir palette = %+v", m.filePalette)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // Enter 有匹配项时先补全，不发送
	if got := m.input.Value(); got != "检查 @server/" {
		t.Fatalf("dir completion input = %q", got)
	}
	if !m.filePaletteVisible || len(m.filePalette) == 0 {
		t.Fatal("after completing a directory palette should list its contents")
	}
	if m.filePalette[0].Path != "server/cmd/badseed-cli" && !strings.HasPrefix(m.filePalette[0].Path, "server/") {
		t.Fatalf("dir children = %+v", m.filePalette)
	}
	// 下移选择并回车补全
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.HasPrefix(m.input.Value(), "检查 @server/") || strings.HasSuffix(m.input.Value(), "/") {
		t.Fatalf("down+enter completion input = %q", m.input.Value())
	}
	// 不允许越界
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.filePaletteIdx < 0 {
		t.Fatal("file palette index should stay clamped")
	}

	// Esc 关闭补全，输入变化后重新出现
	m.input.SetValue("检查 @docs")
	m.syncPalette()
	if !m.filePaletteVisible {
		t.Fatal("@docs should open palette")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.filePaletteVisible {
		t.Fatal("Esc should dismiss file palette")
	}
	m.Update(tuiRuneKey("x"))
	if !m.filePaletteVisible || m.filePaletteQuery != "docsx" {
		t.Fatalf("typing after dismiss should re-evaluate palette: visible=%v query=%q", m.filePaletteVisible, m.filePaletteQuery)
	}
	// 无匹配时 Enter 不发送半截 @ 引用
	before := len(m.blocks)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.blocks) != before || m.running {
		t.Fatal("enter with unmatched @ token should not send prompt")
	}

	// 邮箱等 token 内的 @ 不触发文件补全，避免误拦截正常发送
	mail := tuiTestModel(sdk.New("http://example.test", "tok"))
	mail.projectID = "proj_1"
	mail.workspaceFiles = tuiDemoFiles()
	mail.filesProject = "proj_1"
	mail.filesLoaded = true
	mail.input.SetValue("请发邮件给 me@example.com")
	mail.syncPalette()
	if mail.filePaletteVisible {
		t.Fatal("email address should not trigger file palette")
	}

	// 内置技能路径过滤与模糊匹配规则
	if !tuiBuiltinSkillPath("skills") || !tuiBuiltinSkillPath("skills/code-review/SKILL.md") || !tuiBuiltinSkillPath("projects/p1/skills/code-review/SKILL.md") || tuiBuiltinSkillPath("projects/p1/src/main.go") {
		t.Fatal("builtin skill path filter mismatch")
	}
	got := filterTUIFiles([]sdk.FileEntry{{Path: "projects/p1/skills/code-review/SKILL.md", Name: "SKILL.md"}}, "src", 10)
	if len(got) != 0 {
		t.Fatalf("unexpected fuzzy file match: %+v", got)
	}

	// 文件未加载时回车提示等待，不发送
	m2 := tuiTestModel(sdk.New("http://example.test", "tok"))
	m2.projectID = "proj_1"
	m2.input.SetValue("检查 @tui")
	m2.syncPalette()
	if !m2.filePaletteVisible || m2.filesLoaded {
		t.Fatalf("expected loading palette state")
	}
	before = len(m2.blocks)
	m2.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m2.blocks) != before || m2.running {
		t.Fatal("enter while files loading should not send")
	}
}

func TestTUIWorkspaceFilesLoadFlow(t *testing.T) {
	var gotProject string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/workspace/files" {
			http.NotFound(w, r)
			return
		}
		gotProject = r.URL.Query().Get("project_id")
		_ = json.NewEncoder(w).Encode(map[string]any{"files": []sdk.FileEntry{
			{Path: "server/main.go", Name: "main.go", Size: 100, Ext: "go"},
			{Path: "README.md", Name: "README.md", Size: 200, Ext: "md"},
		}})
	}))
	defer srv.Close()

	m := tuiTestModel(sdk.New(srv.URL, "bsk_test"))
	m.projectID = "proj_42"
	m.filesLoaded = false
	m.filesProject = ""
	cmd := m.maybeLoadFilesCmd()
	if cmd == nil {
		t.Fatal("expected files load command")
	}
	// 重复调用不应重复触发加载
	if m.maybeLoadFilesCmd() != nil {
		t.Fatal("filesLoading should prevent duplicate loads")
	}
	m.Update(cmd())
	if gotProject != "proj_42" || !m.filesLoaded || len(m.workspaceFiles) != 2 || m.filesProject != "proj_42" {
		t.Fatalf("files load state: project=%q loaded=%v files=%+v", gotProject, m.filesLoaded, m.workspaceFiles)
	}
	if !strings.Contains(m.formatFileList(""), "README.md") || !strings.Contains(m.formatFileList("main"), "共 2 个文件") {
		t.Fatalf("formatFileList output: %s", m.formatFileList("main"))
	}
	// 旧项目的延迟响应应被丢弃
	m.projectID = "proj_other"
	m.Update(filesLoadedMsg{projectID: "proj_42", files: []sdk.FileEntry{{Path: "wrong.go"}}})
	if len(m.workspaceFiles) != 2 || m.filesProject != "proj_42" {
		t.Fatal("stale project files response should be ignored")
	}

	// 错误响应进入 filesErr，/files 可重试
	m2 := tuiTestModel(sdk.New(srv.URL, "bsk_test"))
	m2.projectID = "proj_err"
	m2.filesLoading = true
	m2.Update(filesLoadedMsg{projectID: "proj_err", err: &sdk.APIError{Status: 500, Msg: "读取工作区失败"}})
	if m2.filesErr != "读取工作区失败" || !m2.filesLoaded {
		t.Fatalf("filesErr = %q loaded=%v", m2.filesErr, m2.filesLoaded)
	}
}

func TestTUIQueueWhileRunningAndSlash(t *testing.T) {
	m := tuiTestModel(sdk.New("http://example.test", "tok"))
	tuiType(m, "第一条任务")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.running {
		t.Fatal("first prompt should start running")
	}
	blocksBefore := len(m.blocks)
	// 运行中空回车只提示，不提交
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.queue) != 0 {
		t.Fatal("empty enter should not queue")
	}
	// 运行中输入并回车进入队列
	tuiType(m, "第二条排队任务")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.running || len(m.queue) != 1 || m.queue[0] != "第二条排队任务" {
		t.Fatalf("queue state: running=%v queue=%+v", m.running, m.queue)
	}
	if strings.TrimSpace(m.input.Value()) != "" {
		t.Fatal("input should clear after queueing")
	}
	if len(m.blocks) != blocksBefore {
		t.Fatalf("queueing should not append new task blocks yet, got %d vs %d", len(m.blocks), blocksBefore)
	}
	view := m.View()
	for _, want := range []string{"排队 1 条", "第二条排队任务", "任务结束后自动发送"} {
		if !strings.Contains(view, want) {
			t.Fatalf("queue view missing %q", want)
		}
	}

	// 再排一条并用 /queue 查看
	tuiType(m, "第三条排队任务")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.queue) != 2 {
		t.Fatalf("queue len = %d, want 2", len(m.queue))
	}
	tuiType(m, "/queue")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.blocks[len(m.blocks)-1].Text, "第三条排队任务") || !strings.Contains(m.blocks[len(m.blocks)-1].Text, "/queue clear") {
		t.Fatalf("queue output = %q", m.blocks[len(m.blocks)-1].Text)
	}

	// 终态 update 先到但 finished 未到：仍保持运行态，避免提前放进新任务
	m.Update(taskUpdateMsg{task: sdk.Task{ID: "t1", SessionID: "s1", Status: "done", Result: "第一次完成"}})
	if !m.running {
		t.Fatal("terminal task update must wait for taskFinishedMsg before clearing running")
	}

	// 收尾：自动发送队首
	cmd := m.handleTaskFinished(sdk.Task{ID: "t1", SessionID: "s1", Status: "done", Result: "第一次完成"}, nil)
	if cmd == nil {
		t.Fatal("finished done task with queue should return next submit command")
	}
	if !m.running || len(m.queue) != 1 || m.queue[0] != "第三条排队任务" {
		t.Fatalf("after flush queue: running=%v queue=%+v", m.running, m.queue)
	}
	var lastUser string
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].Kind == "user" {
			lastUser = m.blocks[i].Text
			break
		}
	}
	if lastUser != "第二条排队任务" {
		t.Fatalf("auto-sent user block = %q", lastUser)
	}

	// 失败/取消时保留队列，不自动发送
	m.Update(taskFinishedMsg{task: sdk.Task{ID: "t2", Status: "error", Error: "boom"}, err: nil})
	m.running = false
	m.queue = []string{"保留一", "保留二"}
	finishCmd := m.handleTaskFinished(sdk.Task{ID: "t2", Status: "error", Error: "boom"}, nil)
	if finishCmd != nil || len(m.queue) != 2 {
		t.Fatalf("error finish should keep queue: cmd=%v queue=%+v", finishCmd, m.queue)
	}
	if !strings.Contains(m.blocks[len(m.blocks)-1].Text, "保留 2 条排队消息") {
		t.Fatalf("queue retained notice = %q", m.blocks[len(m.blocks)-1].Text)
	}
	// 运行中 /queue send 提示等待，/queue clear 清空
	m.running = true
	m.handleQueueSlash("send")
	if !strings.Contains(m.blocks[len(m.blocks)-1].Text, "任务运行中") {
		t.Fatal("/queue send while running should explain waiting")
	}
	m.handleQueueSlash("clear")
	if len(m.queue) != 0 {
		t.Fatal("/queue clear should empty queue")
	}
	// 空闲时 /queue send 立即发送队首
	m.running = false
	m.queue = []string{"立即一", "立即二"}
	cmd = m.handleQueueSlash("send")
	if cmd == nil || !m.running || len(m.queue) != 1 || m.queue[0] != "立即二" {
		t.Fatalf("idle /queue send: cmd=%v running=%v queue=%+v", cmd, m.running, m.queue)
	}
	// taskStartErrMsg 保留队列并提示
	m.running = true
	m.queue = []string{"待定"}
	m.activeBlock = len(m.blocks)
	m.blocks = append(m.blocks, tuiBlock{Kind: "assistant", Streaming: true})
	m.Update(taskStartErrMsg{err: &sdk.APIError{Status: 500, Msg: "服务暂不可用"}})
	if m.running || len(m.queue) != 1 || !strings.Contains(m.blocks[len(m.blocks)-1].Text, "保留 1 条排队消息") {
		t.Fatalf("taskStartErr queue notice: running=%v queue=%+v last=%q", m.running, m.queue, m.blocks[len(m.blocks)-1].Text)
	}
}

func TestTUISessionSearchAndResumeByKeyword(t *testing.T) {
	var lastQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/agent/sessions":
			lastQuery = r.URL.Query().Get("q")
			switch lastQuery {
			case "登录页":
				_, _ = w.Write([]byte(`{"sessions":[{"session_id":"sess_login","title":"登录页修复","status":"done"}]}`))
			case "重复":
				_, _ = w.Write([]byte(`{"sessions":[{"session_id":"sess_a","title":"重复一"},{"session_id":"sess_b","title":"重复二"}]}`))
			default:
				_, _ = w.Write([]byte(`{"sessions":[{"session_id":"sess_login","title":"登录页修复","status":"done"},{"session_id":"sess_other","title":"其他任务","status":"done"}]}`))
			}
		case "/api/sessions/sess_login":
			_, _ = w.Write([]byte(`{"session":{"id":"sess_login","title":"登录页修复","model_id":"mock-deep","project_id":"proj_1"},"messages":[{"id":1,"role":"user","content":"修复登录页","created_at":1798390000},{"id":2,"role":"assistant","content":"已修复并补充测试。","created_at":1798390100}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	m := tuiTestModel(sdk.New(srv.URL, "bsk_test"))
	cmd := m.loadSessionsCmd("登录页")
	if cmd == nil {
		t.Fatal("loadSessionsCmd should return command")
	}
	msg := cmd()
	if got, ok := msg.(sessionsLoadedMsg); !ok || got.query != "登录页" || lastQuery != "登录页" {
		t.Fatalf("search sessions message = %+v lastQuery=%q", msg, lastQuery)
	}
	m.Update(cmd())
	last := m.blocks[len(m.blocks)-1]
	if !strings.Contains(last.Text, "搜索「登录页」") || !strings.Contains(last.Text, "sess_login") || !strings.Contains(last.Text, "登录页修复") {
		t.Fatalf("session search output = %q", last.Text)
	}
	if !strings.Contains(m.formatSessionList("登录页"), "搜索「登录页」") {
		t.Fatalf("formatSessionList with query = %q", m.formatSessionList("登录页"))
	}
	saved := m.sessions
	m.sessions = nil
	if !strings.Contains(m.formatSessionList("不存在"), "没有找到") {
		t.Fatal("empty search message missing")
	}
	m.sessions = saved

	// 按标题/关键词恢复：/resume 登录页 应匹配唯一会话
	res := m.resumeCmd("登录页")()
	rm, ok := res.(resumeLoadedMsg)
	if !ok || rm.err != nil || rm.detail.Session.ID != "sess_login" {
		t.Fatalf("resume by keyword: %+v", res)
	}
	m.Update(rm)
	if m.sessionID != "sess_login" || m.modelID != "mock-deep" || m.modelName != "Mock Deep" || m.projectID != "proj_1" {
		t.Fatalf("resume state: session=%q model=%q/%q project=%q", m.sessionID, m.modelID, m.modelName, m.projectID)
	}
	if !strings.Contains(m.View(), "已修复并补充测试") {
		t.Fatal("resumed messages should render")
	}

	// 多个匹配：给出明确错误，不随便挑一个
	amb := m.resumeCmd("重复")().(resumeLoadedMsg)
	if amb.err == nil || !strings.Contains(amb.err.Error(), "找到 2 个匹配") {
		t.Fatalf("ambiguous resume err = %v", amb.err)
	}
	// 序号越界
	out := m.resumeCmd("99")().(resumeLoadedMsg)
	if out.err == nil || !strings.Contains(out.err.Error(), "超出范围") {
		t.Fatalf("index out of range err = %v", out.err)
	}
	// /resume 带数字仍按序号恢复
	numeric := m.resumeCmd("1")().(resumeLoadedMsg)
	if numeric.err != nil || numeric.detail.Session.ID != "sess_login" {
		t.Fatalf("resume numeric: %+v", numeric)
	}
}

func TestTUIReviewFlowAndLayout(t *testing.T) {
	reviewCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/agent/tasks/task_r/changes":
			_, _ = w.Write([]byte(`{"changes":[
				{"path":"a.go","status":"modified","diff":"@@ -1 +1 @@\n-old\n+new","can_rollback":true,"can_hunk":true,"total_hunks":1,"hunks":[{"index":0,"key":"h1","added":1,"removed":1}]},
				{"path":"docs/new.md","status":"added","diff":"@@ -0,0 +1 @@\n+# 新文档","can_rollback":true,"total_hunks":0,"hunks":[]}
			],"can_rollback":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/agent/tasks/task_r/review":
			var body struct {
				Action string             `json:"action"`
				Items  []sdk.ReviewTarget `json:"items"`
				All    bool               `json:"all"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			reviewCalls++
			if len(body.Items) != 1 || body.All {
				t.Errorf("unexpected review body: %+v", body)
			}
			path := body.Items[0].Path
			if body.Action == "accept" && path == "a.go" {
				_, _ = w.Write([]byte(`{"ok":true,"action":"accept","can_rollback":true,"changes":[
					{"path":"a.go","status":"modified","diff":"@@ -1 +1 @@\n-old\n+new","total_hunks":1,"accepted_hunks":1,"file_accepted":true,"hunks":[{"index":0,"key":"h1","added":1,"removed":1,"accepted":true}]},
					{"path":"docs/new.md","status":"added","diff":"@@ -0,0 +1 @@\n+# 新文档","total_hunks":0,"hunks":[]}
				]}`))
				return
			}
			if body.Action == "reject" && path == "docs/new.md" {
				_, _ = w.Write([]byte(`{"ok":true,"action":"reject","rolled_back":true,"can_rollback":false,"changes":[]}`))
				return
			}
			http.Error(w, `{"error":"unexpected review action"}`, 400)
		case r.Method == http.MethodGet && r.URL.Path == "/api/agent/tasks/task_bad/changes":
			http.Error(w, `{"error":"这次任务没有可查看的改动快照"}`, 400)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	m := tuiTestModel(sdk.New(srv.URL, "bsk_test"))
	// 没有任务时 /review 给提示
	m.executeSlash("/review")
	if !strings.Contains(m.blocks[len(m.blocks)-1].Text, "当前没有可复核的任务") {
		t.Fatalf("no-task review msg = %q", m.blocks[len(m.blocks)-1].Text)
	}
	// 服务端错误友好展示
	cmd := m.executeSlash("/review task_bad")
	if cmd == nil {
		t.Fatal("review command should return loader")
	}
	m.Update(cmd())
	if !strings.Contains(m.blocks[len(m.blocks)-1].Text, "没有可查看的改动快照") {
		t.Fatalf("review error msg = %q", m.blocks[len(m.blocks)-1].Text)
	}

	// 正常进入复核
	m.taskID = "task_r"
	cmd = m.executeSlash("/review")
	if cmd == nil {
		t.Fatal("/review should load changes")
	}
	m.Update(cmd())
	if m.review == nil {
		t.Fatal("review mode should be active")
	}
	view := m.View()
	for _, want := range []string{"任务改动复核", "a.go", "-old", "+new", "a 接受当前文件"} {
		if !strings.Contains(view, want) {
			t.Fatalf("review view missing %q:\n%s", want, view)
		}
	}
	// 复核界面在多种终端尺寸下不溢出
	for _, sz := range []struct{ w, h int }{{120, 36}, {80, 24}, {60, 18}} {
		v := tuiAssertViewFits(t, m, sz.w, sz.h)
		if !strings.Contains(v, "任务改动复核") {
			t.Fatalf("%dx%d review view lost title", sz.w, sz.h)
		}
	}
	m.width, m.height = 100, 30
	m.resizeInput()

	// → 切到第二个文件，← 切回
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if m.review.idx != 1 || !strings.Contains(m.View(), "docs/new.md") {
		t.Fatalf("right key did not switch file: idx=%d", m.review.idx)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.review.idx != 0 {
		t.Fatalf("left key did not switch back: idx=%d", m.review.idx)
	}
	// 滚动位置在可接受范围
	m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if m.review.scroll < 0 {
		t.Fatal("review scroll should not be negative")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyPgUp})

	// a 接受当前文件
	_, acceptCmd := m.Update(tuiRuneKey("a"))
	if acceptCmd == nil || !m.review.busy {
		t.Fatalf("accept should issue review command, cmd=%v busy=%v", acceptCmd, m.review.busy)
	}
	// busy 时忽略按键
	_, ignored := m.Update(tuiRuneKey("r"))
	if ignored != nil || m.review.confirmReject {
		t.Fatal("keys should be ignored while review action is busy")
	}
	m.Update(acceptCmd())
	if m.review == nil || !reviewFileDone(m.review.data.Changes[0]) || reviewFileDone(m.review.data.Changes[1]) {
		t.Fatalf("accept result: %+v", m.review)
	}
	if !strings.Contains(m.View(), "已接受 a.go") && m.flash != "已接受 a.go" {
		t.Fatalf("accept flash = %q", m.flash)
	}
	// a 再按一次不重复请求
	callsBefore := reviewCalls
	_, cmd = m.Update(tuiRuneKey("a"))
	if cmd != nil || reviewCalls != callsBefore {
		t.Fatal("already accepted file should not issue another request")
	}

	// 切到第二个文件并拒绝：需要二次确认
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m.Update(tuiRuneKey("r"))
	if !m.review.confirmReject {
		t.Fatal("first r should ask for confirmation")
	}
	if !strings.Contains(m.View(), "再按 r 确认拒绝并还原") {
		t.Fatal("confirm reject hint missing")
	}
	m.Update(tuiRuneKey("x"))
	if m.review.confirmReject {
		t.Fatal("other key should cancel reject confirmation")
	}
	m.Update(tuiRuneKey("r"))
	_, cmd = m.Update(tuiRuneKey("r"))
	if cmd == nil {
		t.Fatal("confirmed reject should issue review command")
	}
	m.Update(cmd())
	if m.review != nil {
		t.Fatal("review should end after all changes processed")
	}
	last := m.blocks[len(m.blocks)-1]
	if last.Kind != "system" || !strings.Contains(last.Text, "已拒绝并还原 docs/new.md") || !strings.Contains(last.Text, "全部处理") {
		t.Fatalf("review completion block = %+v", last)
	}
	if reviewCalls != 2 {
		t.Fatalf("review calls = %d, want 2", reviewCalls)
	}

	// Esc 退出复核且不改动
	m2 := tuiTestModel(sdk.New(srv.URL, "bsk_test"))
	m2.review = &tuiReview{taskID: "task_r", data: sdk.TaskChanges{Changes: []sdk.TaskChange{{Path: "a.go", Status: "modified", Diff: "@@ -1 +1 @@\n-old\n+new"}}}}
	m2.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m2.review != nil {
		t.Fatal("Esc should exit review mode")
	}
	// 已全部还原 / 无改动提示
	m3 := tuiTestModel(sdk.New(srv.URL, "bsk_test"))
	m3.handleReviewLoaded(reviewLoadedMsg{taskID: "task_x", data: sdk.TaskChanges{RolledBack: true}})
	if !strings.Contains(m3.blocks[len(m3.blocks)-1].Text, "全部还原") {
		t.Fatalf("rolled back notice = %q", m3.blocks[len(m3.blocks)-1].Text)
	}
}

func TestTUIAdvancedLayoutWithQueueAndFilePalette(t *testing.T) {
	m := tuiTestModel(sdk.New("http://example.test", "tok"))
	m.projectID = "proj_1"
	m.workspaceFiles = tuiDemoFiles()
	m.filesProject = "proj_1"
	m.filesLoaded = true
	m.running = true
	m.queue = []string{"后续排队任务一", "后续排队任务二"}
	m.input.SetValue("继续检查 @tui")
	m.syncPalette()
	if !m.filePaletteVisible {
		t.Fatal("expected file palette")
	}
	for _, sz := range []struct{ w, h int }{{120, 36}, {80, 24}, {60, 18}} {
		tuiAssertViewFits(t, m, sz.w, sz.h)
	}
	// slash 补全面板同样不溢出
	m.input.SetValue("/")
	m.syncPalette()
	for _, sz := range []struct{ w, h int }{{120, 36}, {80, 24}, {60, 18}} {
		tuiAssertViewFits(t, m, sz.w, sz.h)
	}
}
