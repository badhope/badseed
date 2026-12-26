package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/workspace"
)

func gitCollabTestRequest(method, target, body string, projectID string) *http.Request {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	if projectID != "" {
		r.AddCookie(&http.Cookie{Name: workspaceProjectCookie, Value: projectID})
	}
	return r
}

func setupFeatureRepoForTest(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.GitInit(root); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.GitCommit(root, "初始提交", true); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.GitBranchSwitch(root, "feature", true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app.txt"), []byte("base\nfeature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.GitCommit(root, "add feature line", true); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceGitCollabAPIAndProjectScope(t *testing.T) {
	a, u, dataDir := newAgentTestAPI(t)
	mainRoot := workspace.Root(dataDir, u.ID)
	p := createProjectForTest(t, a, u, "协作项目")
	root := projectDirRoot(mainRoot, p.Dir)
	setupFeatureRepoForTest(t, root)

	// 项目 Cookie 上下文：分支对比、PR 草稿应读取项目仓库。
	rec := httptest.NewRecorder()
	a.handleWorkspaceGitCompare(rec, gitCollabTestRequest(http.MethodGet, "/api/workspace/git/compare?base=main&head=feature", "", p.ID), u)
	if rec.Code != 200 {
		t.Fatalf("compare project repo: %d %s", rec.Code, rec.Body.String())
	}
	var cmp workspace.GitBranchCompare
	if err := json.Unmarshal(rec.Body.Bytes(), &cmp); err != nil {
		t.Fatal(err)
	}
	if cmp.Ahead != 1 || cmp.BaseRef != "main" || cmp.HeadRef != "feature" || !strings.Contains(cmp.Diff, "+feature") {
		t.Fatalf("compare result = %+v", cmp)
	}

	// 不带项目 Cookie 落到主工作区（未初始化 Git），应报错而不是串到项目仓库。
	mainRec := httptest.NewRecorder()
	a.handleWorkspaceGitCompare(mainRec, gitCollabTestRequest(http.MethodGet, "/api/workspace/git/compare?base=main&head=feature", "", ""), u)
	if mainRec.Code != 400 {
		t.Fatalf("main workspace should not see project repo: %d %s", mainRec.Code, mainRec.Body.String())
	}

	// 未初始化 Git 的主工作区：远程列表接口应返回 200 空列表，而不是 400 刷控制台错误。
	mainRemRec := httptest.NewRecorder()
	a.handleWorkspaceGitRemotes(mainRemRec, gitCollabTestRequest(http.MethodGet, "/api/workspace/git/remotes", "", ""), u)
	if mainRemRec.Code != 200 || !strings.Contains(mainRemRec.Body.String(), `"is_repo":false`) {
		t.Fatalf("non-git main workspace remotes should be 200 empty: %d %s", mainRemRec.Code, mainRemRec.Body.String())
	}

	// 远程列表与 provider 识别；URL 中的凭据必须被剥离。
	res := workspace.GitRun(context.Background(), root, 20*time.Second, "remote", "add", "origin", "https://user:secret@github.com/acme/demo.git")
	if res.ExitCode != 0 {
		t.Fatalf("remote add: %s", res.Output)
	}
	rec = httptest.NewRecorder()
	a.handleWorkspaceGitRemotes(rec, gitCollabTestRequest(http.MethodGet, "/api/workspace/git/remotes", "", p.ID), u)
	if rec.Code != 200 {
		t.Fatalf("remotes: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("remote response leaked credentials: %s", rec.Body.String())
	}
	var remotesOut struct {
		Remotes []workspace.GitRemote `json:"remotes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &remotesOut)
	if len(remotesOut.Remotes) != 1 || remotesOut.Remotes[0].Provider != "github" || remotesOut.Remotes[0].Owner != "acme" {
		t.Fatalf("remotes = %+v", remotesOut.Remotes)
	}

	// PR 草稿生成：返回可复制标题/正文和 provider 状态。
	for _, kv := range [][2]string{{"GH_TOKEN", ""}, {"GITHUB_TOKEN", ""}, {"GITLAB_TOKEN", ""}, {"GLAB_TOKEN", ""}, {"GITEE_TOKEN", ""}, {"GITEE_ACCESS_TOKEN", ""}, {"GITCODE_TOKEN", ""}, {"GITCODE_ACCESS_TOKEN", ""}} {
		t.Setenv(kv[0], kv[1])
	}
	rec = httptest.NewRecorder()
	a.handleWorkspaceGitPRDraft(rec, gitCollabTestRequest(http.MethodPost, "/api/workspace/git/pr-draft", `{"base":"main","head":"feature","remote":"origin"}`, p.ID), u)
	if rec.Code != 200 {
		t.Fatalf("pr draft: %d %s", rec.Code, rec.Body.String())
	}
	var draft workspace.GitPRDraft
	if err := json.Unmarshal(rec.Body.Bytes(), &draft); err != nil {
		t.Fatal(err)
	}
	if draft.Title != "add feature line" || !strings.Contains(draft.Body, "`app.txt`") || draft.Provider.Provider != "github" {
		t.Fatalf("draft = %+v", draft)
	}
	if !draft.Provider.Available && !strings.Contains(draft.Provider.Guidance, "gh auth login") {
		t.Fatalf("missing credential guidance: %+v", draft.Provider)
	}

	// push 缺少显式确认必须被拒绝。
	rec = httptest.NewRecorder()
	a.handleWorkspaceGitPush(rec, gitCollabTestRequest(http.MethodPost, "/api/workspace/git/push", `{"remote":"origin","confirm":false}`, p.ID), u)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "必须显式确认") {
		t.Fatalf("push without confirm: %d %s", rec.Code, rec.Body.String())
	}
	// pr_create 缺少确认也必须被拒绝。
	rec = httptest.NewRecorder()
	a.handleWorkspaceGitPRCreate(rec, gitCollabTestRequest(http.MethodPost, "/api/workspace/git/pr", `{"base":"main","head":"feature","confirm":false}`, p.ID), u)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "必须显式确认") {
		t.Fatalf("pr create without confirm: %d %s", rec.Code, rec.Body.String())
	}

	// 配置项目内的本地 bare 远程，确认 push 后远端真正收到提交。
	if err := os.MkdirAll(filepath.Join(root, ".badseed", "remotes"), 0o755); err != nil {
		t.Fatal(err)
	}
	res = workspace.GitRun(context.Background(), root, 30*time.Second, "init", "--bare", ".badseed/remotes/origin.git")
	if res.ExitCode != 0 {
		t.Fatalf("init bare: %s", res.Output)
	}
	res = workspace.GitRun(context.Background(), root, 20*time.Second, "remote", "set-url", "origin", ".badseed/remotes/origin.git")
	if res.ExitCode != 0 {
		t.Fatalf("set-url: %s", res.Output)
	}
	rec = httptest.NewRecorder()
	a.handleWorkspaceGitPush(rec, gitCollabTestRequest(http.MethodPost, "/api/workspace/git/push", `{"remote":"origin","branch":"feature","confirm":true}`, p.ID), u)
	if rec.Code != 200 {
		t.Fatalf("push with confirm: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "已推送 feature") {
		t.Fatalf("push response = %s", rec.Body.String())
	}
	if ver := workspace.GitRun(context.Background(), root, 20*time.Second, "rev-parse", "origin/feature"); ver.ExitCode != 0 {
		t.Fatalf("remote tracking branch missing: %s", ver.Output)
	}

	// 本地远程不属于内置 provider：创建草稿 PR 时应给出“无法自动创建”和手动指引。
	rec = httptest.NewRecorder()
	a.handleWorkspaceGitPRCreate(rec, gitCollabTestRequest(http.MethodPost, "/api/workspace/git/pr", `{"base":"main","head":"feature","confirm":true}`, p.ID), u)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "无法自动创建") {
		t.Fatalf("pr create local remote: %d %s", rec.Code, rec.Body.String())
	}

	// fetch/pull 在项目内本地远程也可工作：创建新提交到 bare 后，fetch 能看到 origin/feature。
	res = workspace.GitRun(context.Background(), root, 20*time.Second, "push", "origin", "main")
	if res.ExitCode != 0 {
		t.Fatalf("push main: %s", res.Output)
	}
	rec = httptest.NewRecorder()
	a.handleWorkspaceGitFetch(rec, gitCollabTestRequest(http.MethodPost, "/api/workspace/git/fetch", `{"remote":"origin"}`, p.ID), u)
	if rec.Code != 200 {
		t.Fatalf("fetch: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	a.handleWorkspaceGitPull(rec, gitCollabTestRequest(http.MethodPost, "/api/workspace/git/pull", `{"remote":"origin","branch":"feature"}`, p.ID), u)
	if rec.Code != 200 {
		t.Fatalf("pull: %d %s", rec.Code, rec.Body.String())
	}
}

func TestGitCollabAgentToolsAndApproval(t *testing.T) {
	a, _, _ := newAgentTestAPI(t)
	_ = a

	// push 与 pr_create 在任何模式、任何“记住允许/策略放行”下都必须人工确认。
	for _, act := range []string{"push", "pr_create"} {
		args := map[string]any{"action": act}
		if !toolAlwaysNeedsApproval("git_write", args) || !toolNeedsApprovalForArgs("auto", "git_write", args) || !toolNeedsApprovalForArgs("confirm", "git_write", args) {
			t.Fatalf("%s must always need approval", act)
		}
	}
	// fetch/pull 属于写类：auto 可执行，confirm 模式仍走人工确认；只读工具不受影响。
	for _, act := range []string{"fetch", "pull"} {
		args := map[string]any{"action": act}
		if toolAlwaysNeedsApproval("git_write", args) || toolNeedsApprovalForArgs("auto", "git_write", args) || !toolNeedsApprovalForArgs("confirm", "git_write", args) {
			t.Fatalf("%s approval semantics wrong", act)
		}
	}
	if toolNeedsApprovalForArgs("auto", "git_read", map[string]any{"action": "branch_diff"}) || toolNeedsApprovalForArgs("confirm", "git_read", map[string]any{"action": "pr_draft"}) {
		t.Fatalf("git_read new actions must remain read-only")
	}

	// 工具 schema 暴露新动作与参数。
	defs := a.agentToolDefsFor(false, true)
	found := map[string]map[string]any{}
	for _, d := range defs {
		if name, _ := d.Function["name"].(string); name == "git_read" || name == "git_write" {
			found[name], _ = d.Function["parameters"].(map[string]any)
		}
	}
	enumOf := func(params map[string]any) map[string]bool {
		out := map[string]bool{}
		props, _ := params["properties"].(map[string]any)
		act, _ := props["action"].(map[string]any)
		arr, _ := act["enum"].([]string)
		for _, v := range arr {
			out[v] = true
		}
		return out
	}
	readEnum := enumOf(found["git_read"])
	for _, act := range []string{"branch_diff", "remote_list", "pr_draft"} {
		if !readEnum[act] {
			t.Fatalf("git_read missing action %s: %v", act, readEnum)
		}
	}
	writeEnum := enumOf(found["git_write"])
	for _, act := range []string{"fetch", "pull", "push", "pr_create"} {
		if !writeEnum[act] {
			t.Fatalf("git_write missing action %s: %v", act, writeEnum)
		}
	}
	// git_read 仍属于 Plan 只读工具，git_write 仍不属于只读/可写子智能体工具。
	if !planReadOnlyTools["git_read"] || planReadOnlyTools["git_write"] {
		t.Fatalf("planReadOnlyTools classification wrong")
	}
	if writableSubagentTools["git_write"] {
		t.Fatalf("git_write must not be writable subagent tool")
	}
	if !injectionHighRiskTool("git_write", false, map[string]any{"action": "push"}) {
		t.Fatalf("git_write must remain high-risk for injection hold")
	}
	if injectionHighRiskTool("git_read", false, map[string]any{"action": "branch_diff"}) {
		t.Fatalf("git_read must remain read-only safe")
	}

	// 摘要函数能体现 push 目标。
	if got := agentToolSummary("git_write", map[string]any{"action": "push", "remote": "origin", "branch": "feature"}); !strings.Contains(got, "推送") || !strings.Contains(got, "origin feature") {
		t.Fatalf("push summary = %q", got)
	}
	if got := agentToolSummary("git_read", map[string]any{"action": "branch_diff"}); !strings.Contains(got, "分支对比") {
		t.Fatalf("branch_diff summary = %q", got)
	}
}
