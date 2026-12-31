package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func TestCloudTaskReportAndTaskCenterRuntime(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	sess, _ := st.CreateSession(u.ID, "mock")
	task, err := st.CreateAgentTask(u.ID, sess.ID, "修复远程测试", "m1", "模型甲", "auto")
	if err != nil {
		t.Fatal(err)
	}
	proj, _ := st.CreateProject(u.ID, "远程项目")
	if err := st.SetCloudTask(store.CloudTask{TaskID: task.ID, UserID: u.ID, Target: "remote", ProjectID: proj.ID, ConnectionID: "conn-1", RemoteRoot: "/srv/app"}); err != nil {
		t.Fatal(err)
	}
	// 一条已完成的测试命令
	evID, _ := st.AddAgentEvent(task.ID, "tool", "remote", "远程执行", `{"action":"exec","command":"go test ./..."}`)
	if err := st.FinishAgentEvent(evID, "ok  \tbadseed.local/pkg\t0.1s", "done"); err != nil {
		t.Fatal(err)
	}
	// 一条已审批的远程写操作
	ev2, _ := st.AddAgentEventWaiting(task.ID, "tool", "remote", "写入远程文件", `{"action":"write","path":"a.go"}`)
	if err := st.SetAgentEventApproval(task.ID, ev2, "allow"); err != nil {
		t.Fatal(err)
	}
	_ = st.FinishAgentEvent(ev2, "已写入", "done")
	// 一条等待审批的远程命令
	if _, err := st.AddAgentEventWaiting(task.ID, "tool", "remote", "远程执行 go vet", `{"action":"exec","command":"go vet ./..."}`); err != nil {
		t.Fatal(err)
	}
	_ = st.UpdateAgentTaskStatus(task.ID, "waiting", "", "", 2)

	rec := reqToken(a, http.MethodGet, "/api/agent/tasks/"+task.ID+"/report", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("report: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Report taskReport `json:"report"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	rep := out.Report
	if rep.Runtime != "remote" || rep.RuntimeLabel != "远程 SSH" || rep.RemoteRoot != "/srv/app" || rep.ProjectID != proj.ID {
		t.Fatalf("runtime metadata missing: %+v", rep)
	}
	if len(rep.Tests) != 1 || rep.Tests[0].Command != "go test ./..." || !rep.Tests[0].Passed || rep.Tests[0].Kind != "test" {
		t.Fatalf("test command result mismatch: %+v", rep.Tests)
	}
	if len(rep.PendingApprovals) != 1 || rep.PendingApprovals[0].Summary != "远程执行 go vet" {
		t.Fatalf("pending approvals mismatch: %+v", rep.PendingApprovals)
	}
	if rep.ApprovalsTotal != 1 || rep.ApprovalsAllowed != 1 {
		t.Fatalf("approval counters mismatch: %+v", rep)
	}

	rec = reqToken(a, http.MethodGet, "/api/task-center", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("task center: %d", rec.Code)
	}
	var tc struct {
		Tasks []taskCenterItem `json:"tasks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tc); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range tc.Tasks {
		if it.ID == "agent:"+task.ID {
			found = true
			if it.Runtime != "remote" || it.RuntimeLabel != "远程 SSH" || it.RemoteRoot != "/srv/app" {
				t.Fatalf("task center runtime missing: %+v", it)
			}
		}
	}
	if !found {
		t.Fatal("task missing from task center")
	}
}

func TestTaskReviewAnalyzeRouteAndAnalyzer(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	task, _ := st.CreateAgentTask(u.ID, "", "修改登录", "m1", "模型甲", "auto")
	root := agentTaskRoot(workspace.Root(a.cfg.DataDir, u.ID), task)
	snap := workspace.SnapshotDir(root, task.ID)
	if err := os.MkdirAll(filepath.Join(root, "web", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "web", "src", "login.ts"), []byte("export function login() { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Snapshot(root, snap); err != nil {
		t.Fatal(err)
	}
	changed := "export function login(u) {\n  const token = u.token\n  console.log(token)\n  eval(u.code)\n  return 1\n}\n"
	if err := os.WriteFile(filepath.Join(root, "web", "src", "login.ts"), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := reqToken(a, http.MethodPost, "/api/agent/tasks/"+task.ID+"/review/analyze", tok, strings.NewReader(`{}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("review analyze: %d %s", rec.Code, rec.Body.String())
	}
	var rep reviewReport
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Risk != "high" || !rep.RequiresHumanMerge || rep.Summary.FindingsHigh < 2 {
		t.Fatalf("expected high risk with findings: %+v", rep)
	}
	codes := map[string]bool{}
	for _, f := range rep.Findings {
		codes[f.Code] = true
	}
	if !codes["secret-log"] || !codes["dynamic-eval"] {
		t.Fatalf("missing expected findings: %+v", rep.Findings)
	}
	if len(rep.Files) != 1 || len(rep.Files[0].PatchSuggestions) == 0 || rep.Files[0].Risk != "high" {
		t.Fatalf("per-file review missing suggestions: %+v", rep.Files)
	}
	if len(rep.TestCommands) == 0 || rep.TestCommands[0] != "npm run typecheck" {
		t.Fatalf("expected npm test commands, got %+v", rep.TestCommands)
	}
}

func TestAnalyzeReviewDiffsLowRiskAndSplit(t *testing.T) {
	rep := analyzeReviewDiffs("project", "p1", []reviewDiffInput{{
		Path: "README.md", Status: "modified",
		Diff: "diff --git a/README.md b/README.md\n@@ -1 +1,2 @@\n hello\n+world\n",
	}})
	if rep.Risk != "low" || rep.Summary.Files != 1 || rep.Summary.Additions != 1 {
		t.Fatalf("low risk doc mismatch: %+v", rep)
	}
	full := "diff --git a/a.go b/a.go\nnew file mode 100644\n@@ -0,0 +1 @@\n+package a\n" +
		"diff --git a/b.go b/b.go\ndeleted file mode 100644\n@@ -1 +0,0 @@\n-package b\n"
	files := splitGitDiffByFile(full)
	if len(files) != 2 || files[0].Path != "a.go" || files[0].Status != "added" || files[1].Path != "b.go" || files[1].Status != "deleted" {
		t.Fatalf("split mismatch: %+v", files)
	}
}

func TestAppendRemoteCloudPrompt(t *testing.T) {
	msgs := []map[string]any{{"role": "system", "content": "base"}}
	appendRemoteCloudPrompt(msgs, store.CloudTask{Target: "remote", ProjectID: "p1", RemoteRoot: "/srv/app"}, "演示项目")
	sys := msgs[0]["content"].(string)
	for _, want := range []string{"任务云 · 远程执行环境", "演示项目", "/srv/app", "remote write", "人工审批", "remote pull"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("remote prompt missing %q:\n%s", want, sys)
		}
	}
	local := []map[string]any{{"role": "system", "content": "base"}}
	appendRemoteCloudPrompt(local, store.CloudTask{Target: "local"}, "")
	if local[0]["content"].(string) != "base" {
		t.Fatal("local task prompt must not change")
	}
}
