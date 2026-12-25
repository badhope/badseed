package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/codeindex"
	"badseed.local/internal/workspace"
)

func TestRepoMapFindsSymbols(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\ntype Engine struct{}\n\nfunc RunServer() {\n\tprintln(\"needle\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app.ts"), []byte("export function renderApp() {\n  return 'needle';\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	db := codeindex.DBPath(t.TempDir())
	out, err := codeindex.RepoMap(context.Background(), db, root, "", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"main.go", "func RunServer", "app.ts", "function renderApp", "入口文件", "测试映射"} {
		if !strings.Contains(out, want) {
			t.Fatalf("repomap missing %q:\n%s", want, out)
		}
	}
	filtered, err := codeindex.RepoMap(context.Background(), db, root, "needle", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filtered, "println") || !strings.Contains(filtered, "return 'needle'") {
		t.Fatalf("repomap query filter failed:\n%s", filtered)
	}
}

func TestGitWorkflowInWorkspace(t *testing.T) {
	if !workspace.GitAvailable() {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	msg, err := workspace.GitInit(root)
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	if !strings.Contains(msg, "main") && !strings.Contains(msg, "初始化") {
		t.Fatalf("unexpected init message: %s", msg)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := workspace.GitStatus(root)
	if !st.IsRepo || st.Clean || len(st.Files) == 0 {
		t.Fatalf("expected dirty repo, got %+v", st)
	}
	diff, err := workspace.GitDiff(root, "", false)
	if err != nil || !strings.Contains(diff, "hello") {
		t.Fatalf("diff err=%v out=%s", err, diff)
	}
	diffPath, err := workspace.GitDiff(root, "a.txt", false)
	if err != nil || !strings.Contains(diffPath, "hello") {
		t.Fatalf("diff by path err=%v out=%s", err, diffPath)
	}
	if _, err := workspace.GitCommit(root, "first commit", true); err != nil {
		t.Fatalf("commit: %v", err)
	}
	st = workspace.GitStatus(root)
	if !st.Clean {
		t.Fatalf("expected clean after commit, got %+v", st)
	}
	log, err := workspace.GitLog(root, 5)
	if err != nil || !strings.Contains(log, "first commit") {
		t.Fatalf("log err=%v out=%s", err, log)
	}
	if _, err := workspace.GitBranchCreate(root, "feature-a"); err != nil {
		t.Fatalf("branch create: %v", err)
	}
	if _, err := workspace.GitBranchSwitch(root, "feature-a", false); err != nil {
		t.Fatalf("branch switch: %v", err)
	}
	if st = workspace.GitStatus(root); st.Branch != "feature-a" {
		t.Fatalf("expected branch feature-a, got %s", st.Branch)
	}
	wt, err := workspace.GitWorktreeAdd(root, "demo")
	if err != nil {
		t.Fatalf("worktree add: %v", err)
	}
	if wt.Path != ".badseed/worktrees/demo" {
		t.Fatalf("unexpected worktree path: %+v", wt)
	}
	list, err := workspace.GitWorktreeList(root)
	if err != nil || len(list) < 2 {
		t.Fatalf("worktree list err=%v list=%+v", err, list)
	}
	if _, err := workspace.GitWorktreeRemove(root, "demo"); err != nil {
		t.Fatalf("worktree remove: %v", err)
	}
}

func TestTerminalBackground(t *testing.T) {
	root := t.TempDir()
	info, err := workspace.TerminalStart(root, "echo badseed-terminal-ok; sleep 2")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var text string
	for time.Now().Before(deadline) {
		_, out, _, err := workspace.TerminalOutput(root, info.ID, -1)
		if err != nil {
			t.Fatalf("output: %v", err)
		}
		text = out
		if strings.Contains(out, "badseed-terminal-ok") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(text, "badseed-terminal-ok") {
		t.Fatalf("terminal output missing echo: %q", text)
	}
	if list := workspace.TerminalList(root); len(list) == 0 {
		t.Fatalf("terminal list empty")
	}
	if _, err := workspace.TerminalStop(root, info.ID); err != nil {
		t.Fatalf("stop: %v", err)
	}
}

func TestFoundationToolsRegistered(t *testing.T) {
	a := &API{}
	defs := a.agentToolDefsFor(false, true)
	have := map[string]bool{}
	for _, d := range defs {
		n, _ := d.Function["name"].(string)
		have[n] = true
	}
	for _, name := range []string{"terminal", "git_read", "git_write", "repomap", "task", "websearch"} {
		if !have[name] {
			t.Fatalf("tool def missing %s", name)
		}
	}
	if planReadOnlyTools["git_write"] || planReadOnlyTools["terminal"] {
		t.Fatalf("git_write/terminal must not be read-only")
	}
	if !planReadOnlyTools["git_read"] || !planReadOnlyTools["repomap"] {
		t.Fatalf("git_read/repomap should be read-only")
	}
	if writableSubagentTools["bash"] || writableSubagentTools["git_write"] || writableSubagentTools["terminal"] || writableSubagentTools["task"] {
		t.Fatalf("writable subagent must not get shell/git_write/terminal/task")
	}
	if !writableSubagentTools["write"] || !writableSubagentTools["edit"] {
		t.Fatalf("writable subagent should get write tools")
	}
	if !toolNeedsApproval("confirm", "git_write") || !toolNeedsApproval("confirm", "terminal") {
		t.Fatalf("git_write/terminal must need approval in confirm mode")
	}
	if toolNeedsApproval("confirm", "git_read") || toolNeedsApproval("confirm", "repomap") {
		t.Fatalf("read-only tools must not need approval")
	}
}

func TestExecEnvDoesNotLeakSecrets(t *testing.T) {
	t.Setenv("BADSEED_TEST_SECRET", "top-secret-value")
	root := t.TempDir()
	res := workspace.ExecEnv(context.Background(), root, `echo "env=${BADSEED_TEST_SECRET:-none}"`, 10*time.Second, nil)
	if res.ExitCode != 0 {
		t.Fatalf("exec failed: %+v", res)
	}
	if strings.Contains(res.Output, "top-secret-value") {
		t.Fatalf("secret leaked into sandbox env: %s", res.Output)
	}
	if !strings.Contains(res.Output, "env=none") {
		t.Fatalf("unexpected output: %s", res.Output)
	}
}

func TestSandboxHidesHostPaths(t *testing.T) {
	if !workspace.SandboxAvailable() {
		t.Skip("bwrap sandbox not available")
	}
	root := t.TempDir()
	res := workspace.ExecEnv(context.Background(), root, `if [ -e /home ]; then echo LEAK_HOME; fi; if [ -e /opt ]; then echo LEAK_OPT; fi; touch /root-probe 2>/dev/null && echo ROOT_WRITABLE || echo ROOT_RO; touch ws-ok.txt && echo WS_OK`, 10*time.Second, nil)
	if strings.Contains(res.Output, "LEAK_") || strings.Contains(res.Output, "ROOT_WRITABLE") {
		t.Fatalf("sandbox leaked host filesystem: %s", res.Output)
	}
	if !strings.Contains(res.Output, "ROOT_RO") || !strings.Contains(res.Output, "WS_OK") {
		t.Fatalf("unexpected sandbox result: %+v", res)
	}
}

func TestSpecialtyPluginContract(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range specialtyManifests {
		seen[m.ID] = true
		if m.Engine == "" || len(m.BaseCapabilities) == 0 || len(m.Permissions) == 0 || len(m.Artifacts) == 0 {
			t.Fatalf("specialty %s missing plugin contract fields", m.ID)
		}
	}
	if !seen["exam-grader"] {
		t.Fatalf("exam-grader manifest missing")
	}
	out := runWorkspaceLSP(context.Background(), t.TempDir(), "", map[string]any{"action": "status"})
	if out.IsError || !strings.Contains(out.Output, "已安装语言服务器") {
		t.Fatalf("lsp status failed: %+v", out)
	}
}

func TestLSPInstallPlansWhitelisted(t *testing.T) {
	plans := lspInstallPlans()
	for _, lang := range []string{"go", "typescript", "python", "cpp", "rust"} {
		p, ok := plans[lang]
		if !ok || p.check == "" {
			t.Fatalf("missing install plan for %s", lang)
		}
	}
}

func TestSandboxNetworkIsolatedFlag(t *testing.T) {
	t.Setenv("BS_SANDBOX_NET", "isolated")
	if !workspace.SandboxAvailable() {
		t.Skip("bwrap sandbox not available")
	}
	root := t.TempDir()
	res := workspace.ExecEnv(context.Background(), root, `(curl --max-time 2 -fsS https://example.com >/dev/null 2>&1 && echo NET_OK) || echo NET_BLOCKED`, 8*time.Second, nil)
	if !strings.Contains(res.Output, "NET_BLOCKED") || strings.Contains(res.Output, "NET_OK") {
		t.Fatalf("expected isolated network, got: %+v", res)
	}
}

func TestSpecialtyRunPromptBuilders(t *testing.T) {
	title, prompt, errText := buildSpecialtyRunPrompt("project-checkup", specialtyRunInput{Categories: []string{"tests", "config"}, Focus: "关注鉴权"})
	if errText != "" || title != "项目体检" || !strings.Contains(prompt, "测试覆盖") || !strings.Contains(prompt, "关注鉴权") || !strings.Contains(prompt, "checkup-report.md") {
		t.Fatalf("bad checkup prompt: title=%q err=%q prompt=%s", title, errText, prompt)
	}
	title, prompt, errText = buildSpecialtyRunPrompt("material-research", specialtyRunInput{Topic: "AI 编程助手市场", Depth: "deep"})
	if errText != "" || !strings.Contains(title, "资料调研") || !strings.Contains(prompt, "AI 编程助手市场") || !strings.Contains(prompt, "research-report.md") {
		t.Fatalf("bad research prompt: title=%q err=%q prompt=%s", title, errText, prompt)
	}
	if _, _, e := buildSpecialtyRunPrompt("material-research", specialtyRunInput{}); e == "" {
		t.Fatalf("expected empty topic error")
	}
	if _, _, e := buildSpecialtyRunPrompt("unknown", specialtyRunInput{}); e == "" {
		t.Fatalf("expected unknown kind error")
	}
}
