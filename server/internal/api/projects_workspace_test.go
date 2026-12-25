package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func createProjectForTest(t *testing.T, a *API, u store.User, name string) store.Project {
	t.Helper()
	var body bytes.Buffer
	_ = json.NewEncoder(&body).Encode(map[string]any{"name": name})
	rec := httptest.NewRecorder()
	a.handleCreateProject(rec, httptest.NewRequest(http.MethodPost, "/api/projects", &body), u)
	if rec.Code != 200 {
		t.Fatalf("create project %s: %d %s", name, rec.Code, rec.Body.String())
	}
	var out struct {
		Project store.Project `json:"project"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Project
}

func workspaceRootReq(method, target, projectID, body string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	if projectID != "" && strings.Contains(target, "{{pid}}") {
		r.URL.RawQuery = strings.ReplaceAll(r.URL.RawQuery, "{{pid}}", projectID)
	}
	return r
}

func TestProjectCreatesIndependentDirectoryAndScopesWorkspaceAPI(t *testing.T) {
	a, u, dataDir := newAgentTestAPI(t)
	mainRoot := workspace.Root(dataDir, u.ID)
	pA := createProjectForTest(t, a, u, "项目甲")
	pB := createProjectForTest(t, a, u, "项目乙")
	if pA.Dir == "" || pB.Dir == "" || pA.Dir == pB.Dir {
		t.Fatalf("projects should own distinct dirs: %+v %+v", pA, pB)
	}
	rootA := projectDirRoot(mainRoot, pA.Dir)
	rootB := projectDirRoot(mainRoot, pB.Dir)
	for _, root := range []string{rootA, rootB} {
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			t.Fatalf("project dir missing: %s err=%v", root, err)
		}
	}

	// 通过 Cookie 切换项目上下文写入/读取：A 项目的文件只落在 A 目录，B 与主工作区看不到。
	req := httptest.NewRequest(http.MethodPut, "/api/workspace/file?path=notes%2Fa.md", strings.NewReader("alpha"))
	req.AddCookie(&http.Cookie{Name: workspaceProjectCookie, Value: pA.ID})
	rec := httptest.NewRecorder()
	a.handleWorkspaceFileWrite(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("write project A file: %d %s", rec.Code, rec.Body.String())
	}
	if raw, err := os.ReadFile(filepath.Join(rootA, "notes", "a.md")); err != nil || string(raw) != "alpha" {
		t.Fatalf("project A file mismatch: %q err=%v", string(raw), err)
	}
	if _, err := os.Stat(filepath.Join(mainRoot, "notes", "a.md")); !os.IsNotExist(err) {
		t.Fatalf("project file leaked to main root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootB, "notes", "a.md")); !os.IsNotExist(err) {
		t.Fatalf("project A file leaked to project B: %v", err)
	}

	list := func(r *http.Request) []workspace.Entry {
		rec := httptest.NewRecorder()
		a.handleWorkspaceFiles(rec, r, u)
		if rec.Code != 200 {
			t.Fatalf("list files: %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Files []workspace.Entry `json:"files"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.Files
	}
	hasPath := func(list []workspace.Entry, p string) bool {
		for _, f := range list {
			if f.Path == p {
				return true
			}
		}
		return false
	}
	rA := httptest.NewRequest(http.MethodGet, "/api/workspace/files", nil)
	rA.AddCookie(&http.Cookie{Name: workspaceProjectCookie, Value: pA.ID})
	if !hasPath(list(rA), "notes/a.md") {
		t.Fatalf("project A list missing file")
	}
	rB := httptest.NewRequest(http.MethodGet, "/api/workspace/files", nil)
	rB.AddCookie(&http.Cookie{Name: workspaceProjectCookie, Value: pB.ID})
	if hasPath(list(rB), "notes/a.md") {
		t.Fatalf("project B list should not contain A's file")
	}
	if hasPath(list(httptest.NewRequest(http.MethodGet, "/api/workspace/files", nil)), "notes/a.md") {
		t.Fatalf("main workspace list should not contain A's file")
	}

	// 显式 project_id 参数优先于 Cookie，防止浏览器旧 Cookie 把写入带错目录。
	req = httptest.NewRequest(http.MethodPut, "/api/workspace/file?path=b.md&project_id="+pB.ID, strings.NewReader("beta"))
	req.AddCookie(&http.Cookie{Name: workspaceProjectCookie, Value: pA.ID})
	rec = httptest.NewRecorder()
	a.handleWorkspaceFileWrite(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("write project B by query: %d %s", rec.Code, rec.Body.String())
	}
	if raw, err := os.ReadFile(filepath.Join(rootB, "b.md")); err != nil || string(raw) != "beta" {
		t.Fatalf("query project_id should override cookie: %q err=%v", string(raw), err)
	}
	if _, err := os.Stat(filepath.Join(rootA, "b.md")); !os.IsNotExist(err) {
		t.Fatalf("query project B write leaked to project A")
	}

	// 未知项目必须报错，不能悄悄回落到主工作区。
	badReq := httptest.NewRequest(http.MethodGet, "/api/workspace/files", nil)
	badReq.AddCookie(&http.Cookie{Name: workspaceProjectCookie, Value: "no-such-project"})
	badRec := httptest.NewRecorder()
	a.handleWorkspaceFiles(badRec, badReq, u)
	if badRec.Code != 400 {
		t.Fatalf("unknown project should be rejected, got %d %s", badRec.Code, badRec.Body.String())
	}
}

func TestProjectIsolatesPolicyAgentsSkillsAndCodeIndex(t *testing.T) {
	a, u, dataDir := newAgentTestAPI(t)
	mainRoot := workspace.Root(dataDir, u.ID)
	pA := createProjectForTest(t, a, u, "隔离甲")
	pB := createProjectForTest(t, a, u, "隔离乙")
	rootA := projectDirRoot(mainRoot, pA.Dir)
	rootB := projectDirRoot(mainRoot, pB.Dir)

	// AGENTS.md 只进入所属项目的系统提示
	writeReq := httptest.NewRequest(http.MethodPut, "/api/workspace/file?path=AGENTS.md", strings.NewReader("甲项目的约定：只用中文注释"))
	writeReq.AddCookie(&http.Cookie{Name: workspaceProjectCookie, Value: pA.ID})
	rec := httptest.NewRecorder()
	a.handleWorkspaceFileWrite(rec, writeReq, u)
	if rec.Code != 200 {
		t.Fatalf("write AGENTS: %d %s", rec.Code, rec.Body.String())
	}
	msgsA := a.buildAgentMessages(u, "", "hi", "general", "auto", false, false, rootA)
	msgsB := a.buildAgentMessages(u, "", "hi", "general", "auto", false, false, rootB)
	if !strings.Contains(toString(msgsA[0]["content"]), "只用中文注释") {
		t.Fatalf("project A system prompt missing its AGENTS.md")
	}
	if strings.Contains(toString(msgsB[0]["content"]), "只用中文注释") {
		t.Fatalf("project B system prompt leaked A's AGENTS.md")
	}

	// 策略按项目独立保存
	putPolicy := httptest.NewRequest(http.MethodPut, "/api/policy?project_id="+pA.ID, strings.NewReader(`{"policy":{"deny":["curl .*evil"]}}`))
	rec = httptest.NewRecorder()
	a.handlePutPolicy(rec, putPolicy, u)
	if rec.Code != 200 {
		t.Fatalf("put policy A: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(rootA, ".badseed", "policy.json")); err != nil {
		t.Fatalf("policy not saved in A: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootB, ".badseed", "policy.json")); !os.IsNotExist(err) {
		t.Fatalf("policy leaked into B")
	}

	// 工作区技能按项目独立：在 A 新建技能，B 的技能列表不应包含
	saveSkill := httptest.NewRequest(http.MethodPut, "/api/skills/demo-skill?project_id="+pA.ID, strings.NewReader(`{"content":"---\nname: demo-skill\ndescription: 演示\n---\n步骤"}`))
	saveSkill.SetPathValue("name", "demo-skill")
	rec = httptest.NewRecorder()
	a.handleSaveSkill(rec, saveSkill, u)
	if rec.Code != 200 {
		t.Fatalf("save project skill: %d %s", rec.Code, rec.Body.String())
	}
	listSkills := func(pid string) string {
		r := httptest.NewRequest(http.MethodGet, "/api/skills?project_id="+pid, nil)
		rec := httptest.NewRecorder()
		a.handleListSkills(rec, r, u)
		if rec.Code != 200 {
			t.Fatalf("list skills: %d %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	if !strings.Contains(listSkills(pA.ID), "demo-skill") {
		t.Fatalf("project A skills missing demo-skill")
	}
	if strings.Contains(listSkills(pB.ID), "demo-skill") {
		t.Fatalf("project B skills leaked demo-skill")
	}

	// 代码索引按项目 root 隔离：A 的 Go 文件只进入 A 的索引
	if err := os.MkdirAll(filepath.Join(rootA, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootA, "pkg", "main.go"), []byte("package pkg\n\nfunc AlphaOnly() int { return 42 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buildReq := httptest.NewRequest(http.MethodPost, "/api/code-index/build?project_id="+pA.ID, nil)
	rec = httptest.NewRecorder()
	a.handleCodeIndexBuild(rec, buildReq, u)
	if rec.Code != 200 {
		t.Fatalf("build project index: %d %s", rec.Code, rec.Body.String())
	}
	statusOf := func(pid string) int {
		r := httptest.NewRequest(http.MethodGet, "/api/code-index/status?project_id="+pid, nil)
		rec := httptest.NewRecorder()
		a.handleCodeIndexStatus(rec, r, u)
		if rec.Code != 200 {
			t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Status struct {
				Files int `json:"files"`
			} `json:"status"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.Status.Files
	}
	if statusOf(pA.ID) == 0 {
		t.Fatalf("project A index should contain files")
	}
	if statusOf(pB.ID) != 0 || statusOf("") != 0 {
		t.Fatalf("project index leaked into B/main: A=%d B=%d main=%d", statusOf(pA.ID), statusOf(pB.ID), statusOf(""))
	}
}

func TestProjectDeleteProtectsUserFilesAndAllowsEmptyProject(t *testing.T) {
	a, u, dataDir := newAgentTestAPI(t)
	mainRoot := workspace.Root(dataDir, u.ID)
	p := createProjectForTest(t, a, u, "待删项目")
	root := projectDirRoot(mainRoot, p.Dir)
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("important"), 0o644); err != nil {
		t.Fatal(err)
	}
	del := func(id string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodDelete, "/api/projects/"+id, nil)
		req.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		a.handleDeleteProject(rec, req, u)
		return rec
	}
	if rec := del(p.ID); rec.Code != 409 {
		t.Fatalf("non-empty project delete should be rejected, got %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "keep.txt")); err != nil {
		t.Fatalf("delete guard should keep files: %v", err)
	}
	if err := os.Remove(filepath.Join(root, "keep.txt")); err != nil {
		t.Fatal(err)
	}
	if rec := del(p.ID); rec.Code != 200 {
		t.Fatalf("empty project should delete, got %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("empty project dir should be removed, err=%v", err)
	}
}

func TestProjectTasksRunConcurrentlyWithoutCrossWriting(t *testing.T) {
	a, u, dataDir := newAgentTestAPI(t)
	mainRoot := workspace.Root(dataDir, u.ID)
	pA := createProjectForTest(t, a, u, "并行甲")
	pB := createProjectForTest(t, a, u, "并行乙")
	rootA := projectDirRoot(mainRoot, pA.Dir)
	rootB := projectDirRoot(mainRoot, pB.Dir)

	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	go func() {
		<-arrived
		<-arrived
		close(release)
	}()
	mock := func(call int, filename, content string) map[string]any {
		if call == 1 {
			arrived <- struct{}{}
			<-release
			return map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"content": "",
				"tool_calls": []any{map[string]any{
					"id": "call_1", "type": "function",
					"function": map[string]any{"name": "write", "arguments": `{"path":"` + filename + `","content":"` + content + `"}`},
				}},
			}}}}
		}
		return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "done"}}}}
	}
	var mu sync.Mutex
	callA, callB := 0, 0
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		callA++
		n := callA
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(mock(n, "a.txt", "from A"))
	}))
	defer srvA.Close()
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		callB++
		n := callB
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(mock(n, "b.txt", "from B"))
	}))
	defer srvB.Close()

	makeTask := func(title, dir string) (store.Session, store.AgentTask) {
		sess, err := a.st.CreateSession(u.ID, title)
		if err != nil {
			t.Fatal(err)
		}
		task, err := a.st.CreateAgentTask(u.ID, sess.ID, "写文件", "mock", "Mock", "auto")
		if err != nil {
			t.Fatal(err)
		}
		if err := a.st.SetAgentTaskWorkdir(task.ID, dir); err != nil {
			t.Fatal(err)
		}
		task.Workdir = dir
		return sess, task
	}
	_, taskA := makeTask("甲线程", pA.Dir)
	_, taskB := makeTask("乙线程", pB.Dir)
	amA := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srvA.URL, Key: "test"}
	amB := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srvB.URL, Key: "test"}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); a.runAgentTask(u, taskA, amA, false) }()
	go func() { defer wg.Done(); a.runAgentTask(u, taskB, amB, false) }()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("concurrent project tasks timed out")
	}

	gotA, err := a.st.GetAgentTask(u.ID, taskA.ID)
	if err != nil || gotA.Status != "done" {
		t.Fatalf("task A not done: %+v err=%v", gotA, err)
	}
	gotB, err := a.st.GetAgentTask(u.ID, taskB.ID)
	if err != nil || gotB.Status != "done" {
		t.Fatalf("task B not done: %+v err=%v", gotB, err)
	}
	if raw, err := os.ReadFile(filepath.Join(rootA, "a.txt")); err != nil || string(raw) != "from A" {
		t.Fatalf("project A file mismatch: %q err=%v", string(raw), err)
	}
	if raw, err := os.ReadFile(filepath.Join(rootB, "b.txt")); err != nil || string(raw) != "from B" {
		t.Fatalf("project B file mismatch: %q err=%v", string(raw), err)
	}
	for _, leaked := range []string{filepath.Join(rootA, "b.txt"), filepath.Join(rootB, "a.txt"), filepath.Join(mainRoot, "a.txt"), filepath.Join(mainRoot, "b.txt")} {
		if _, err := os.Stat(leaked); !os.IsNotExist(err) {
			t.Fatalf("file leaked across project roots: %s", leaked)
		}
	}
	if a.st.LatestMainAgentTaskID(u.ID, pA.Dir) != taskA.ID || a.st.LatestMainAgentTaskID(u.ID, pB.Dir) != taskB.ID {
		t.Fatalf("latest task should be scoped per project")
	}
	if a.st.LatestMainAgentTaskID(u.ID, "") == taskA.ID || a.st.LatestMainAgentTaskID(u.ID, "") == taskB.ID {
		t.Fatalf("project task should not block main workspace rollback")
	}
}

func TestAgentTaskCreateBindsProjectWorkdirAndContinuesInProject(t *testing.T) {
	a, u, dataDir := newAgentTestAPI(t)
	mainRoot := workspace.Root(dataDir, u.ID)
	p := createProjectForTest(t, a, u, "绑定项目")
	root := projectDirRoot(mainRoot, p.Dir)

	var mu sync.Mutex
	call := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		call++
		n := call
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		var msg map[string]any
		if n%2 == 1 {
			filename := "first.txt"
			if n > 2 {
				filename = "second.txt"
			}
			msg = map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"content": "",
				"tool_calls": []any{map[string]any{
					"id": "call_1", "type": "function",
					"function": map[string]any{"name": "write", "arguments": `{"path":"` + filename + `","content":"` + filename + `"}`},
				}},
			}}}}
		} else {
			msg = map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "完成"}}}}
		}
		_ = json.NewEncoder(w).Encode(msg)
	}))
	defer srv.Close()
	um, err := a.st.AddUserModel(store.UserModel{UserID: u.ID, Name: "绑定模型", BaseURL: srv.URL, Key: "k", Model: "mock", Context: 64000})
	if err != nil {
		t.Fatal(err)
	}

	createTask := func(body map[string]any) store.AgentTask {
		buf, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/agent/tasks", bytes.NewReader(buf))
		rec := httptest.NewRecorder()
		a.handleAgentTaskCreate(rec, req, u)
		if rec.Code != 200 {
			t.Fatalf("create task: %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Task store.AgentTask `json:"task"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			cur, err := a.st.GetAgentTask(u.ID, out.Task.ID)
			if err == nil && cur.Status != "queued" && cur.Status != "running" && cur.Status != "waiting" {
				if cur.Status != "done" {
					t.Fatalf("task finished with %s: %s", cur.Status, cur.Error)
				}
				return cur
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal("task did not finish in time")
		return store.AgentTask{}
	}

	first := createTask(map[string]any{"message": "写第一个文件", "model": um.ID, "project_id": p.ID, "permission_mode": "auto"})
	if first.Workdir != p.Dir {
		t.Fatalf("task should persist project workdir %q, got %q", p.Dir, first.Workdir)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "first.txt")); err != nil || string(raw) != "first.txt" {
		t.Fatalf("first project task wrote wrong place: %q err=%v", string(raw), err)
	}

	// 同一线程续写时请求不再显式传 project_id，也必须继续落在原项目目录，而不是主工作区。
	second := createTask(map[string]any{"message": "接着写第二个文件", "model": um.ID, "session_id": first.SessionID, "permission_mode": "auto"})
	if second.Workdir != p.Dir {
		t.Fatalf("continued task should inherit session project workdir %q, got %q", p.Dir, second.Workdir)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "second.txt")); err != nil || string(raw) != "second.txt" {
		t.Fatalf("continued project task wrote wrong place: %q err=%v", string(raw), err)
	}
	if _, err := os.Stat(filepath.Join(mainRoot, "first.txt")); !os.IsNotExist(err) {
		t.Fatalf("project task leaked first.txt to main workspace")
	}
	if _, err := os.Stat(filepath.Join(mainRoot, "second.txt")); !os.IsNotExist(err) {
		t.Fatalf("project task leaked second.txt to main workspace")
	}
}

func TestProjectSitePublishUsesProjectPrefixedPath(t *testing.T) {
	a, u, dataDir := newAgentTestAPI(t)
	mainRoot := workspace.Root(dataDir, u.ID)
	p := createProjectForTest(t, a, u, "站点项目")
	root := projectDirRoot(mainRoot, p.Dir)
	if err := os.MkdirAll(filepath.Join(root, "site"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "site", "index.html"), []byte("<h1>project site</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/sites?project_id="+p.ID, strings.NewReader(`{"path":"site","title":"项目站"}`))
	rec := httptest.NewRecorder()
	a.handlePublishWorkspaceSite(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("publish project site: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Site store.WorkspaceSite `json:"site"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.ToSlash(filepath.Join(p.Dir, "site"))
	if out.Site.Path != wantPath {
		t.Fatalf("published site path should be %q, got %q", wantPath, out.Site.Path)
	}
	page := httptest.NewRequest(http.MethodGet, "/sites/"+out.Site.Slug+"/", nil)
	page.SetPathValue("slug", out.Site.Slug)
	page.SetPathValue("path", "")
	pageRec := httptest.NewRecorder()
	a.handleWorkspaceSitePage(pageRec, page)
	if pageRec.Code != 200 || !strings.Contains(pageRec.Body.String(), "project site") {
		t.Fatalf("published project site not served: %d %s", pageRec.Code, pageRec.Body.String())
	}
}
