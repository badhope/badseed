package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/mcpclient"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func decodeBodyJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func lspToolStatus() map[string]any {
	catalog := lspCatalog()
	out := make([]map[string]any, 0, len(catalog))
	for _, e := range catalog {
		out = append(out, map[string]any{"key": e.Key, "name": e.Name, "installed": e.Installed, "path": e.Path})
	}
	return map[string]any{"tools": out}
}

func (a *API) handleWorkspaceRuntime(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	worktrees := []workspace.GitWorktree{}
	if st := workspace.GitStatus(root); st.IsRepo {
		if list, err := workspace.GitWorktreeList(root); err == nil {
			worktrees = list
		}
	}
	policy, _ := workspace.LoadSandboxPolicy(root)
	writeJSON(w, 200, map[string]any{
		"git":            workspace.GitStatus(root),
		"worktrees":      worktrees,
		"terminals":      workspace.TerminalList(root),
		"sandbox":        workspace.SandboxAvailable(),
		"sandbox_policy": policy,
		"resources":      workspace.SandboxStatusSnapshot(),
		"browser":        mcpclient.BrowserStatus(),
		"lsp":            lspToolStatus(),
	})
}

func (a *API) handleWorkspaceGitStatus(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	writeJSON(w, 200, workspace.GitStatus(root))
}

func (a *API) handleWorkspaceGitDiff(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	diff, err := workspace.GitDiff(root, r.URL.Query().Get("path"), r.URL.Query().Get("staged") == "1")
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"diff": diff})
}

func (a *API) handleWorkspaceGitLog(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	out, err := workspace.GitLog(root, limit)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"log": out})
}

func (a *API) handleWorkspaceGitGraph(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	commits, hasMore, err := workspace.GitGraph(root, limit, offset)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	branches, _ := workspace.GitBranchList(root)
	if branches == nil {
		branches = []string{}
	}
	if commits == nil {
		commits = []workspace.GitGraphCommit{}
	}
	writeJSON(w, 200, map[string]any{
		"commits": commits, "has_more": hasMore, "next_offset": offset + len(commits),
		"branches": branches, "current_branch": workspace.GitBranchCurrent(root),
	})
}

func (a *API) handleWorkspaceGitInit(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	msg, err := workspace.GitInit(root)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
}

func (a *API) handleWorkspaceGitCommit(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		Message string `json:"message"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	msg, err := workspace.GitCommit(root, body.Message, true)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
}

func (a *API) handleWorkspaceGitBranch(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		Action string `json:"action"` // create | switch
		Name   string `json:"name"`
		Create bool   `json:"create"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	var msg string
	var err error
	if body.Action == "switch" {
		msg, err = workspace.GitBranchSwitch(root, body.Name, body.Create)
	} else {
		msg, err = workspace.GitBranchCreate(root, body.Name)
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
}

func (a *API) handleWorkspaceGitWorktree(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		Action string `json:"action"` // add | remove
		Name   string `json:"name"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	if body.Action == "remove" || body.Action == "merge" || body.Action == "discard" {
		rel := ".badseed/worktrees/" + strings.TrimSpace(body.Name)
		if a.st.HasActiveAgentTaskInWorktree(u.ID, workdirForRoot(workspace.Root(a.cfg.DataDir, u.ID), root), rel) {
			writeErr(w, 409, "有任务正在使用这个工作树，请先停止或等待任务结束")
			return
		}
		var msg string
		var err error
		switch body.Action {
		case "merge":
			msg, err = workspace.GitWorktreeMerge(root, body.Name)
		case "discard":
			msg, err = workspace.GitWorktreeDiscard(root, body.Name)
		default:
			msg, err = workspace.GitWorktreeRemove(root, body.Name)
		}
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
		return
	}
	wt, err := workspace.GitWorktreeAdd(root, body.Name)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "worktree": wt})
}

// handleWorkspaceGitRemotes 列出远程仓库与 provider 识别结果（URL 中不包含凭据）。
func (a *API) handleWorkspaceGitRemotes(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	if !workspace.GitStatus(root).IsRepo {
		// 未初始化 Git 的工作区是正常状态：返回空列表而不是 400，避免页面挂载时刷控制台错误。
		writeJSON(w, 200, map[string]any{"remotes": []workspace.GitRemote{}, "is_repo": false})
		return
	}
	remotes, err := workspace.GitRemotes(root)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"remotes": remotes, "is_repo": true})
}

// handleWorkspaceGitCompare 对比两个分支的提交、文件统计与差异（三点 merge-base）。
func (a *API) handleWorkspaceGitCompare(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	q := r.URL.Query()
	cmp, err := workspace.GitCompareBranches(root, q.Get("base"), q.Get("head"), q.Get("remote"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, cmp)
}

// handleWorkspaceGitFetch 获取远程引用（--prune），不修改工作区文件。
func (a *API) handleWorkspaceGitFetch(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		Remote string `json:"remote"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	res, err := workspace.GitFetch(r.Context(), root, body.Remote)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": res.Message, "result": res})
}

// handleWorkspaceGitPull 只做快进拉取。
func (a *API) handleWorkspaceGitPull(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		Remote string `json:"remote"`
		Branch string `json:"branch"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	res, err := workspace.GitPull(r.Context(), root, body.Remote, body.Branch)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": res.Message, "result": res})
}

// handleWorkspaceGitPush 执行普通推送；必须由用户显式确认（confirm=true），API 不接受自动确认。
func (a *API) handleWorkspaceGitPush(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		Remote      string `json:"remote"`
		Branch      string `json:"branch"`
		SetUpstream *bool  `json:"set_upstream"`
		Confirm     bool   `json:"confirm"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	if !body.Confirm {
		writeErr(w, 400, "推送会更新远程仓库，必须显式确认（confirm=true）后才能执行")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	setUpstream := true
	if body.SetUpstream != nil {
		setUpstream = *body.SetUpstream
	}
	res, err := workspace.GitPush(r.Context(), root, body.Remote, body.Branch, setUpstream)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": res.Message, "result": res})
}

// handleWorkspaceGitPRDraft 生成 PR/MR 草稿文本与 provider 状态；不调用外部写接口。
func (a *API) handleWorkspaceGitPRDraft(w http.ResponseWriter, r *http.Request, u store.User) {
	var body workspace.GitPRDraftOptions
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	draft, err := workspace.GeneratePRDraft(root, body)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, draft)
}

// handleWorkspaceGitPRCreate 通过 provider CLI/API 创建草稿 PR/MR；无凭据时返回配置指引。
func (a *API) handleWorkspaceGitPRCreate(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		workspace.GitPRDraftOptions
		Confirm bool `json:"confirm"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	if !body.Confirm {
		writeErr(w, 400, "创建草稿 PR/MR 会在代码托管平台写入内容，必须显式确认（confirm=true）")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	res, err := workspace.GitCreateDraftPR(r.Context(), root, body.GitPRDraftOptions)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "created": res.Created, "message": res.Message, "url": res.URL,
		"number": res.Number, "provider": res.Provider, "method": res.Method, "result": res,
	})
}

func (a *API) handleWorkspaceTerminalsList(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]any{"terminals": workspace.TerminalList(root)})
}

func (a *API) handleWorkspaceTerminalStart(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		Command     string `json:"command"`
		Interactive bool   `json:"interactive"`
		PTY         bool   `json:"pty"`
		Cols        int    `json:"cols"`
		Rows        int    `json:"rows"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	var (
		info workspace.TerminalInfo
		err  error
	)
	if body.PTY {
		info, err = workspace.TerminalStartPTY(root, strings.TrimSpace(body.Command), body.Cols, body.Rows)
	} else {
		info, err = workspace.TerminalStartOpts(root, strings.TrimSpace(body.Command), body.Interactive)
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "terminal": info})
}

// handleWorkspaceTerminalWrite 向 PTY 写入原始按键/粘贴内容（不自动补换行，支持 Ctrl-C、方向键等）。
func (a *API) handleWorkspaceTerminalWrite(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		ID   string `json:"id"`
		Data string `json:"data"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	if strings.TrimSpace(body.ID) == "" {
		writeErr(w, 400, "缺少终端任务 id")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	info, err := workspace.TerminalWrite(root, strings.TrimSpace(body.ID), body.Data)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "terminal": info})
}

// handleWorkspaceTerminalResize 调整 PTY 窗口尺寸。
func (a *API) handleWorkspaceTerminalResize(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		ID   string `json:"id"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	if strings.TrimSpace(body.ID) == "" {
		writeErr(w, 400, "缺少终端任务 id")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	info, err := workspace.TerminalResize(root, strings.TrimSpace(body.ID), body.Cols, body.Rows)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "terminal": info})
}

// handleWorkspaceTerminalStream 用 SSE 实时推送 PTY 输出；支持 Last-Event 式 since 续传与断线重连。
func (a *API) handleWorkspaceTerminalStream(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	since := int64(-1)
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeErr(w, 400, "since 参数格式不正确")
			return
		}
		since = v
	}
	st, err := workspace.TerminalPTYSubscribe(root, id, since)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	defer st.Close()
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "当前服务不支持流式响应")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	writeStatus := func(exitCode int) {
		payload, _ := json.Marshal(map[string]any{"running": false, "exit_code": exitCode})
		_, _ = fmt.Fprintf(w, "event: status\ndata: %s\n\n", payload)
		flusher.Flush()
	}
	writeChunk := func(ch workspace.TerminalPTYChunk) bool {
		if ch.Closed {
			writeStatus(ch.ExitCode)
			return false
		}
		payload, _ := json.Marshal(map[string]any{
			"seq":  ch.Seq,
			"data": base64.StdEncoding.EncodeToString(ch.Data),
		})
		_, _ = fmt.Fprintf(w, "event: output\ndata: %s\n\n", payload)
		flusher.Flush()
		return true
	}
	if st.Reset {
		_, _ = io.WriteString(w, "event: reset\ndata: {}\n\n")
		flusher.Flush()
	}
	for _, ch := range st.Replay {
		if !writeChunk(ch) {
			return
		}
	}
	if st.Closed {
		writeStatus(st.ExitCode)
		return
	}
	if st.C == nil {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-st.Done:
			return
		case ch := <-st.C:
			if !writeChunk(ch) {
				return
			}
		case <-ticker.C:
			_, _ = io.WriteString(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (a *API) handleWorkspaceTerminalOutput(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	id := r.URL.Query().Get("id")
	off, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if off == 0 && r.URL.Query().Get("offset") == "" {
		off = -1
	}
	info, text, next, err := workspace.TerminalOutput(root, id, off)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"terminal": info, "output": text, "next": next})
}

func (a *API) handleWorkspaceTerminalInput(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		ID    string `json:"id"`
		Input string `json:"input"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	if strings.TrimSpace(body.ID) == "" {
		writeErr(w, 400, "缺少终端任务 id")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	info, err := workspace.TerminalInput(root, strings.TrimSpace(body.ID), body.Input)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "terminal": info})
}

func (a *API) handleWorkspaceTerminalStop(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		ID string `json:"id"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	info, err := workspace.TerminalStop(root, body.ID)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "terminal": info})
}

type lspInstallPlan struct {
	check string
	steps [][]string
	hint  string
}

// lspInstallPlans 按当前机器的包管理器生成白名单语言服务器的安装步骤（支持 Debian 系 apt-get 与 RHEL/OpenCloudOS 系 dnf）。
func lspInstallPlans() map[string]lspInstallPlan {
	has := func(bin string) bool { _, err := exec.LookPath(bin); return err == nil }
	// 包管理器相关步骤
	pkgSteps := func(aptPkg, dnfPkg string) [][]string {
		if has("apt-get") {
			return [][]string{{"apt-get", "update"}, {"apt-get", "install", "-y", aptPkg}}
		}
		if has("dnf") {
			return [][]string{{"dnf", "install", "-y", dnfPkg}}
		}
		if has("yum") {
			return [][]string{{"yum", "install", "-y", dnfPkg}}
		}
		return nil
	}
	cppSteps := pkgSteps("clangd", "clang-tools-extra")
	rustSteps := pkgSteps("rust-analyzer", "rust-analyzer")
	pythonSteps := [][]string{}
	if has("pipx") {
		pythonSteps = append(pythonSteps, []string{"pipx", "install", "pyright"})
	}
	if has("pip3") {
		pythonSteps = append(pythonSteps, []string{"pip3", "install", "--break-system-packages", "pyright"}, []string{"pip3", "install", "pyright"})
	}
	if has("npm") {
		pythonSteps = append(pythonSteps, []string{"npm", "install", "-g", "pyright"})
	}
	goSteps := [][]string{}
	if has("go") {
		goSteps = append(goSteps, []string{"go", "install", "golang.org/x/tools/gopls@latest"})
	}
	tsSteps := [][]string{}
	if has("npm") {
		tsSteps = append(tsSteps, []string{"npm", "install", "-g", "typescript", "typescript-language-server"})
	}
	jsonSteps := [][]string{}
	if has("npm") {
		jsonSteps = append(jsonSteps, []string{"npm", "install", "-g", "vscode-langservers-extracted"})
	}
	return map[string]lspInstallPlan{
		"go":         {"gopls", goSteps, lspInstallHintByKey("go")},
		"typescript": {"typescript-language-server", tsSteps, lspInstallHintByKey("typescript")},
		"python":     {"pyright-langserver", pythonSteps, lspInstallHintByKey("python")},
		"cpp":        {"clangd", cppSteps, lspInstallHintByKey("cpp")},
		"c":          {"clangd", cppSteps, lspInstallHintByKey("cpp")},
		"rust":       {"rust-analyzer", rustSteps, lspInstallHintByKey("rust")},
		"json":       {"vscode-json-language-server", jsonSteps, lspInstallHintByKey("json")},
	}
}

// handleWorkspaceLSPInstall 一键安装常用语言服务器（仅白名单语言，不接受任意命令）。
func (a *API) handleWorkspaceLSPInstall(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		Language string `json:"language"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	lang := strings.ToLower(strings.TrimSpace(body.Language))
	plans := lspInstallPlans()
	p, ok := plans[lang]
	if !ok {
		writeErr(w, 400, "暂不支持自动安装该语言，可手动安装或在 .badseed/lsp.json 配置")
		return
	}
	if _, err := exec.LookPath(p.check); err == nil {
		writeJSON(w, 200, map[string]any{"ok": true, "installed": true, "message": p.check + " 已安装"})
		return
	}
	var logs strings.Builder
	installed := false
	var lastErr string
	for _, argv := range p.steps {
		if len(argv) == 0 {
			continue
		}
		if _, err := exec.LookPath(argv[0]); err != nil {
			lastErr = "缺少命令：" + argv[0]
			continue
		}
		ctx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		out, err := cmd.CombinedOutput()
		cancel()
		logs.Write(out)
		logs.WriteString("\n")
		if err != nil {
			lastErr = err.Error()
			continue
		}
		if _, err := exec.LookPath(p.check); err == nil {
			installed = true
			break
		}
	}
	msg := strings.TrimSpace(logs.String())
	if len(msg) > 1200 {
		msg = msg[len(msg)-1200:]
	}
	if !installed {
		if lastErr == "" {
			lastErr = "安装后仍未找到 " + p.check + "（可能安装目录不在服务 PATH 中）"
		}
		message := "安装未完成：" + lastErr
		if p.hint != "" {
			message += "。手动安装方式：" + p.hint
		}
		writeJSON(w, 200, map[string]any{"ok": false, "installed": false, "message": message, "output": msg})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "installed": true, "message": p.check + " 安装完成", "output": msg})
}
