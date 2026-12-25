package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func hostGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	base := []string{"-c", "user.name=Tester", "-c", "user.email=tester@example.com", "-c", "core.quotepath=false", "-c", "init.defaultBranch=main"}
	cmd := exec.Command("git", append(base, args...)...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseRemoteLocationProvidersAndCredentialStripping(t *testing.T) {
	cases := []struct {
		raw, host, owner, repo, projectPath, provider, webURL string
	}{
		{"https://user:super-secret@github.com/acme/demo.git", "github.com", "acme", "demo", "acme/demo", "github", "https://github.com/acme/demo"},
		{"git@gitlab.com:group/sub/demo.git", "gitlab.com", "group/sub", "demo", "group/sub/demo", "gitlab", "https://gitlab.com/group/sub/demo"},
		{"https://gitee.com/acme/demo.git", "gitee.com", "acme", "demo", "acme/demo", "gitee", "https://gitee.com/acme/demo"},
		{"https://gitcode.com/acme/demo.git", "gitcode.com", "acme", "demo", "acme/demo", "gitcode", "https://gitcode.com/acme/demo"},
		{"ssh://git@gitlab.example.com/team/repo.git", "gitlab.example.com", "team", "repo", "team/repo", "gitlab", "https://gitlab.example.com/team/repo"},
		{"/tmp/local-repo.git", "", "", "", "", "local", ""},
	}
	for _, c := range cases {
		host, owner, repo, projectPath, provider, webURL := parseRemoteLocation(c.raw)
		if host != c.host || owner != c.owner || repo != c.repo || projectPath != c.projectPath || provider != c.provider || webURL != c.webURL {
			t.Errorf("parseRemoteLocation(%q) = (%q,%q,%q,%q,%q,%q), want (%q,%q,%q,%q,%q,%q)",
				c.raw, host, owner, repo, projectPath, provider, webURL,
				c.host, c.owner, c.repo, c.projectPath, c.provider, c.webURL)
		}
		if strings.Contains(sanitizeRemoteURL(c.raw), "super-secret") {
			t.Errorf("token leaked from sanitizeRemoteURL(%q)", c.raw)
		}
	}
}

func TestGitRemoteFetchPullPushAndDivergedGuidance(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git not available")
	}
	ctx := context.Background()
	root := t.TempDir()
	bare := filepath.Join(root, ".badseed", "remotes", "origin.git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
		t.Fatal(err)
	}
	hostGit(t, root, "init", "--bare", bare)
	writeTestFile(t, filepath.Join(root, "README.md"), "base\n")
	if _, err := GitInit(root); err != nil {
		t.Fatal(err)
	}
	if _, err := GitCommit(root, "初始提交", true); err != nil {
		t.Fatal(err)
	}
	res := GitRun(ctx, root, 30*time.Second, "remote", "add", "origin", ".badseed/remotes/origin.git")
	if res.ExitCode != 0 {
		t.Fatalf("remote add failed: %s", res.Output)
	}
	remotes, err := GitRemotes(root)
	if err != nil || len(remotes) != 1 || remotes[0].Name != "origin" || remotes[0].Provider != "local" {
		t.Fatalf("remotes = %+v err=%v", remotes, err)
	}

	pushed, err := GitPush(ctx, root, "origin", "main", true)
	if err != nil || !pushed.OK {
		t.Fatalf("GitPush: %+v err=%v", pushed, err)
	}
	remoteMain := hostGit(t, root, "--git-dir", bare, "rev-parse", "--verify", "refs/heads/main")
	localMain := hostGit(t, root, "rev-parse", "HEAD")
	if remoteMain != localMain {
		t.Fatalf("remote main %s != local %s", remoteMain, localMain)
	}

	// 在同一个工作区内建立 peer 克隆（沙箱可访问），模拟另一台机器提交并推送。
	peer := filepath.Join(root, ".badseed", "remotes", "peer")
	hostGit(t, root, "clone", bare, peer)
	writeTestFile(t, filepath.Join(peer, "remote.txt"), "from peer\n")
	hostGit(t, peer, "add", "-A")
	hostGit(t, peer, "commit", "-m", "远程同事的改动")
	hostGit(t, peer, "push", "origin", "main")

	fetched, err := GitFetch(ctx, root, "origin")
	if err != nil || !fetched.OK {
		t.Fatalf("GitFetch: %+v err=%v", fetched, err)
	}
	remoteRef := hostGit(t, root, "rev-parse", "origin/main")
	if remoteRef != hostGit(t, peer, "rev-parse", "HEAD") {
		t.Fatalf("fetch did not update origin/main")
	}
	if _, err := os.Stat(filepath.Join(root, "remote.txt")); !os.IsNotExist(err) {
		t.Fatalf("fetch should not modify working tree")
	}

	pulled, err := GitPull(ctx, root, "origin", "main")
	if err != nil || !pulled.OK {
		t.Fatalf("GitPull: %+v err=%v", pulled, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "remote.txt")); err != nil || string(got) != "from peer\n" {
		t.Fatalf("pull did not update working tree: %q err=%v", got, err)
	}
	// 再拉一次应识别为已是最新。
	again, err := GitPull(ctx, root, "origin", "main")
	if err != nil || !again.UpToDate {
		t.Fatalf("second pull should be up-to-date: %+v err=%v", again, err)
	}

	// 制造分叉：本地提交 + peer 另一个提交，pull --ff-only 必须拒绝并提示分叉，不留下半合并状态。
	writeTestFile(t, filepath.Join(root, "local.txt"), "local\n")
	if _, err := GitCommit(root, "本地提交", true); err != nil {
		t.Fatal(err)
	}
	localHead := hostGit(t, root, "rev-parse", "HEAD")
	writeTestFile(t, filepath.Join(peer, "remote2.txt"), "remote2\n")
	hostGit(t, peer, "add", "-A")
	hostGit(t, peer, "commit", "-m", "远程第二个改动")
	hostGit(t, peer, "push", "origin", "main")

	if _, err := GitPull(ctx, root, "origin", "main"); err == nil || !strings.Contains(err.Error(), "分叉") {
		t.Fatalf("diverged pull should explain ff-only divergence, got %v", err)
	}
	if hostGit(t, root, "rev-parse", "HEAD") != localHead {
		t.Fatalf("diverged pull should leave local HEAD intact")
	}
	st := GitStatus(root)
	if len(st.Files) != 0 {
		t.Fatalf("diverged pull left dirty working tree: %+v", st.Files)
	}

	// 错误透传：没有远程时给出清晰指引。
	empty := t.TempDir()
	if _, err := GitInit(empty); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(empty, "a.txt"), "a\n")
	if _, err := GitCommit(empty, "init", true); err != nil {
		t.Fatal(err)
	}
	if _, err := GitFetch(ctx, empty, ""); err == nil || !strings.Contains(err.Error(), "还没有配置远程仓库") {
		t.Fatalf("fetch without remote error = %v", err)
	}
}

func TestGitCompareBranchesAndPRDraft(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git not available")
	}
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "one\n")
	if _, err := GitInit(root); err != nil {
		t.Fatal(err)
	}
	if _, err := GitCommit(root, "初始提交", true); err != nil {
		t.Fatal(err)
	}
	if _, err := GitBranchCreate(root, "feature"); err != nil {
		t.Fatal(err)
	}
	if _, err := GitBranchSwitch(root, "feature", false); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "a.txt"), "one\ntwo\n")
	writeTestFile(t, filepath.Join(root, "b.txt"), "new\n")
	if _, err := GitCommit(root, "add feature b", true); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "b.txt"), "new\nrefined\n")
	if _, err := GitCommit(root, "refine feature", true); err != nil {
		t.Fatal(err)
	}
	// main 上再加一个提交，验证 behind 统计。
	if _, err := GitBranchSwitch(root, "main", false); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "c.txt"), "main only\n")
	if _, err := GitCommit(root, "main only commit", true); err != nil {
		t.Fatal(err)
	}
	if _, err := GitBranchSwitch(root, "feature", false); err != nil {
		t.Fatal(err)
	}

	// 留空 base/head：自动检测 main，head 取当前分支 feature。
	cmp, err := GitCompareBranches(root, "", "", "")
	if err != nil {
		t.Fatalf("GitCompareBranches: %v", err)
	}
	if cmp.BaseRef != "main" || cmp.HeadRef != "feature" {
		t.Fatalf("auto refs = base %q head %q", cmp.BaseRef, cmp.HeadRef)
	}
	if cmp.Ahead != 2 || cmp.Behind != 1 {
		t.Fatalf("ahead/behind = %d/%d, want 2/1", cmp.Ahead, cmp.Behind)
	}
	if len(cmp.Commits) != 2 || cmp.Commits[0].Subject != "refine feature" {
		t.Fatalf("commits = %+v", cmp.Commits)
	}
	files := map[string]GitFileDiffStat{}
	for _, f := range cmp.Files {
		files[f.Path] = f
	}
	if files["a.txt"].Additions != 1 || files["b.txt"].Additions != 2 {
		t.Fatalf("file stats unexpected: %+v", cmp.Files)
	}
	if cmp.Additions != 3 || cmp.Deletions != 0 {
		t.Fatalf("totals additions=%d deletions=%d", cmp.Additions, cmp.Deletions)
	}
	if !strings.Contains(cmp.Diff, "+two") || !strings.Contains(cmp.Diff, "+refined") {
		t.Fatalf("diff missing feature changes: %s", cmp.Diff)
	}

	draft, err := GeneratePRDraft(root, GitPRDraftOptions{Base: "main", Head: "feature"})
	if err != nil {
		t.Fatalf("GeneratePRDraft: %v", err)
	}
	if draft.Title != "refine feature" {
		t.Fatalf("draft title = %q", draft.Title)
	}
	for _, want := range []string{"## 变更摘要", "refine feature", "`b.txt`", "领先 2 个提交", "## 验证建议"} {
		if !strings.Contains(draft.Body, want) {
			t.Fatalf("draft body missing %q:\n%s", want, draft.Body)
		}
	}
	if draft.Provider.Provider != "none" || draft.Provider.Available || !strings.Contains(draft.Provider.Guidance, "远程仓库") {
		t.Fatalf("provider without remote = %+v", draft.Provider)
	}

	// 自定义标题和正文应被保留。
	custom, err := GeneratePRDraft(root, GitPRDraftOptions{Base: "main", Head: "feature", Title: "自定义标题", Body: "自定义正文"})
	if err != nil || custom.Title != "自定义标题" || custom.Body != "自定义正文" {
		t.Fatalf("custom draft = %+v err=%v", custom, err)
	}
	// 没有新提交时拒绝生成。
	if _, err := GeneratePRDraft(root, GitPRDraftOptions{Base: "feature", Head: "feature"}); err == nil || !strings.Contains(err.Error(), "没有新提交") {
		t.Fatalf("same branch draft error = %v", err)
	}
	if _, err := GitCompareBranches(root, "no-such-base", "feature", ""); err == nil || !strings.Contains(err.Error(), "找不到基线分支") {
		t.Fatalf("missing base error = %v", err)
	}
	if _, err := GitCompareBranches(root, "main", "no-such-head", ""); err == nil || !strings.Contains(err.Error(), "找不到对比分支") {
		t.Fatalf("missing head error = %v", err)
	}
	if got := FormatBranchCompare(cmp); !strings.Contains(got, "分支对比：main（基线）← feature（分支）") || !strings.Contains(got, "领先 2 个提交") {
		t.Fatalf("FormatBranchCompare = %s", got)
	}
}

func setupCollabRepo(t *testing.T, remoteURL string) string {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "main.txt"), "base\n")
	if _, err := GitInit(root); err != nil {
		t.Fatal(err)
	}
	if _, err := GitCommit(root, "初始提交", true); err != nil {
		t.Fatal(err)
	}
	if _, err := GitBranchSwitch(root, "feature", true); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "feature.txt"), "feature\n")
	if _, err := GitCommit(root, "add feature", true); err != nil {
		t.Fatal(err)
	}
	res := GitRun(context.Background(), root, 30*time.Second, "remote", "add", "origin", remoteURL)
	if res.ExitCode != 0 {
		t.Fatalf("remote add: %s", res.Output)
	}
	return root
}

func clearProviderTokenEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GITLAB_TOKEN", "GLAB_TOKEN", "GITEE_TOKEN", "GITEE_ACCESS_TOKEN", "GITCODE_TOKEN", "GITCODE_ACCESS_TOKEN"} {
		t.Setenv(k, "")
	}
}

func TestPRConnectorStatusGuidanceAndNetworkPolicy(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git not available")
	}
	origLookPath := providerLookPath
	providerLookPath = func(string) (string, error) { return "", errors.New("no cli") }
	defer func() { providerLookPath = origLookPath }()
	clearProviderTokenEnv(t)

	root := setupCollabRepo(t, "https://github.com/acme/demo.git")
	draft, err := GeneratePRDraft(root, GitPRDraftOptions{})
	if err != nil {
		t.Fatalf("GeneratePRDraft: %v", err)
	}
	if draft.Provider.Provider != "github" || draft.Provider.Owner != "acme" || draft.Provider.Repo != "demo" {
		t.Fatalf("provider info = %+v", draft.Provider)
	}
	if draft.Provider.Available || draft.Provider.Method != "" || !strings.Contains(draft.Provider.Guidance, "gh auth login") || !strings.Contains(draft.Provider.Guidance, "GH_TOKEN") {
		t.Fatalf("no-credential guidance = %+v", draft.Provider)
	}
	if _, err := GitCreateDraftPR(context.Background(), root, GitPRDraftOptions{}); err == nil || !strings.Contains(err.Error(), "gh auth login") {
		t.Fatalf("create without credentials error should guide: %v", err)
	}

	// 有令牌但任务处于断网严格模式时，连接器必须拒绝联网创建（只收紧不放宽）。
	t.Setenv("GITHUB_TOKEN", "test-token")
	offlineCtx := WithSandboxOffline(context.Background())
	if _, err := GitCreateDraftPR(offlineCtx, root, GitPRDraftOptions{}); err == nil || !strings.Contains(err.Error(), "网络策略") {
		t.Fatalf("offline ctx should block connector: %v", err)
	}
}

func TestPRConnectorAPIsForProviders(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git not available")
	}
	origLookPath := providerLookPath
	providerLookPath = func(string) (string, error) { return "", errors.New("no cli") }
	defer func() { providerLookPath = origLookPath }()

	type captured struct {
		path      string
		rawQuery  string
		auth      string
		priToken  string
		payload   map[string]any
		accept    string
		userAgent string
	}
	var mu sync.Mutex
	var reqs []captured
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		mu.Lock()
		reqs = append(reqs, captured{
			path: r.URL.Path, rawQuery: r.URL.RawQuery, auth: r.Header.Get("Authorization"),
			priToken: r.Header.Get("PRIVATE-TOKEN"), payload: payload,
			accept: r.Header.Get("Accept"), userAgent: r.Header.Get("User-Agent"),
		})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "merge_requests") {
			_ = json.NewEncoder(w).Encode(map[string]any{"web_url": "https://gitlab.test/group/sub/demo/-/merge_requests/7", "iid": 7})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"html_url": "https://example.test/pr/7", "number": 7})
	}))
	defer server.Close()

	origGH, origGL, origGitee, origGC := githubAPIBase, gitlabAPIBase, giteeAPIBase, gitcodeAPIBase
	githubAPIBase, gitlabAPIBase, giteeAPIBase, gitcodeAPIBase = server.URL, server.URL, server.URL, server.URL
	defer func() {
		githubAPIBase, gitlabAPIBase, giteeAPIBase, gitcodeAPIBase = origGH, origGL, origGitee, origGC
	}()

	cases := []struct {
		name      string
		remoteURL string
		envKey    string
		envVal    string
		provider  string
		check     func(t *testing.T, c captured)
	}{
		{
			name: "github", remoteURL: "https://github.com/acme/demo.git", envKey: "GITHUB_TOKEN", envVal: "gh-token", provider: "github",
			check: func(t *testing.T, c captured) {
				if c.path != "/repos/acme/demo/pulls" || c.auth != "Bearer gh-token" || c.accept != "application/vnd.github+json" {
					t.Fatalf("github request = %+v", c)
				}
				if c.payload["draft"] != true || c.payload["base"] != "main" || c.payload["head"] != "feature" {
					t.Fatalf("github payload = %+v", c.payload)
				}
			},
		},
		{
			name: "gitlab", remoteURL: "https://gitlab.com/group/sub/demo.git", envKey: "GITLAB_TOKEN", envVal: "gl-token", provider: "gitlab",
			check: func(t *testing.T, c captured) {
				if c.path != "/api/v4/projects/group/sub/demo/merge_requests" || c.priToken != "gl-token" {
					t.Fatalf("gitlab request = %+v", c)
				}
				if title, _ := c.payload["title"].(string); !strings.HasPrefix(title, "Draft: ") {
					t.Fatalf("gitlab title should be draft: %+v", c.payload)
				}
				if c.payload["source_branch"] != "feature" || c.payload["target_branch"] != "main" {
					t.Fatalf("gitlab payload = %+v", c.payload)
				}
			},
		},
		{
			name: "gitee", remoteURL: "https://gitee.com/acme/demo.git", envKey: "GITEE_TOKEN", envVal: "gitee-token", provider: "gitee",
			check: func(t *testing.T, c captured) {
				if c.path != "/api/v5/repos/acme/demo/pulls" || c.payload["access_token"] != "gitee-token" {
					t.Fatalf("gitee request = %+v", c)
				}
				if c.payload["draft"] != true || c.payload["base"] != "main" || c.payload["head"] != "feature" {
					t.Fatalf("gitee payload = %+v", c.payload)
				}
			},
		},
		{
			name: "gitcode", remoteURL: "https://gitcode.com/acme/demo.git", envKey: "GITCODE_TOKEN", envVal: "gc-token", provider: "gitcode",
			check: func(t *testing.T, c captured) {
				if c.path != "/api/v5/repos/acme/demo/pulls" || !strings.Contains(c.rawQuery, "access_token=gc-token") {
					t.Fatalf("gitcode request = %+v", c)
				}
				if c.payload["draft"] != true || c.payload["base"] != "main" || c.payload["head"] != "feature" {
					t.Fatalf("gitcode payload = %+v", c.payload)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearProviderTokenEnv(t)
			t.Setenv(tc.envKey, tc.envVal)
			root := setupCollabRepo(t, tc.remoteURL)
			before := len(reqs)
			res, err := GitCreateDraftPR(context.Background(), root, GitPRDraftOptions{Title: "add feature", Body: "test body"})
			if err != nil {
				t.Fatalf("GitCreateDraftPR: %v", err)
			}
			if !res.Created || res.Provider != tc.provider || res.Method != "api" || res.URL == "" {
				t.Fatalf("result = %+v", res)
			}
			if strings.Contains(res.Message+res.URL, tc.envVal) {
				t.Fatalf("token leaked in response: %+v", res)
			}
			mu.Lock()
			if len(reqs) != before+1 {
				mu.Unlock()
				t.Fatalf("request count = %d, want %d", len(reqs), before+1)
			}
			got := reqs[len(reqs)-1]
			mu.Unlock()
			tc.check(t, got)
		})
	}
}

func TestPRConnectorUsesGitHubCLIWhenAuthenticated(t *testing.T) {
	if !GitAvailable() {
		t.Skip("git not available")
	}
	clearProviderTokenEnv(t)
	root := setupCollabRepo(t, "https://github.com/acme/demo.git")
	bin := t.TempDir()
	argsLog := filepath.Join(bin, "gh-args.log")
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
if [ "$1" = "auth" ]; then exit 0; fi
if [ "$1" = "pr" ]; then echo "https://github.com/acme/demo/pull/42"; exit 0; fi
exit 1
`, argsLog)
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	status, err := GitConnectorStatus(root, "origin")
	if err != nil {
		t.Fatal(err)
	}
	if !status.Available || status.Method != "cli" || status.CLI != "gh" || !status.CLIAuthenticated {
		t.Fatalf("status = %+v", status)
	}
	res, err := GitCreateDraftPR(context.Background(), root, GitPRDraftOptions{Title: "通过 CLI 创建", Body: "正文"})
	if err != nil {
		t.Fatalf("GitCreateDraftPR: %v", err)
	}
	if !res.Created || res.Method != "cli" || res.URL != "https://github.com/acme/demo/pull/42" {
		t.Fatalf("cli result = %+v", res)
	}
	args, _ := os.ReadFile(argsLog)
	if !strings.Contains(string(args), "pr create --draft --base main --head feature --title 通过 CLI 创建 --body 正文") {
		t.Fatalf("gh args = %q", string(args))
	}
	args2, _ := os.ReadFile(argsLog)
	if len(args2) == 0 || !strings.Contains(string(args2), "auth status") {
		t.Fatalf("gh auth status not called: %q", string(args2))
	}
}
