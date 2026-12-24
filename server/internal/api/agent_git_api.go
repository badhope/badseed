package api

import (
	"context"
	"encoding/json"
	"errors"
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
	tools := []struct {
		Key  string   `json:"key"`
		Name string   `json:"name"`
		Bins []string `json:"bins"`
	}{
		{"go", "Go (gopls)", []string{"gopls"}},
		{"typescript", "TypeScript / JavaScript", []string{"typescript-language-server"}},
		{"python", "Python (pyright)", []string{"pyright-langserver", "pyright-langserver.py"}},
		{"cpp", "C / C++ (clangd)", []string{"clangd"}},
		{"rust", "Rust (rust-analyzer)", []string{"rust-analyzer"}},
	}
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		found := ""
		for _, b := range t.Bins {
			if p, err := exec.LookPath(b); err == nil {
				found = p
				break
			}
		}
		out = append(out, map[string]any{"key": t.Key, "name": t.Name, "installed": found != "", "path": found})
	}
	return map[string]any{"tools": out}
}

func (a *API) handleWorkspaceRuntime(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	worktrees := []workspace.GitWorktree{}
	if st := workspace.GitStatus(root); st.IsRepo {
		if list, err := workspace.GitWorktreeList(root); err == nil {
			worktrees = list
		}
	}
	writeJSON(w, 200, map[string]any{
		"git":       workspace.GitStatus(root),
		"worktrees": worktrees,
		"terminals": workspace.TerminalList(root),
		"sandbox":   workspace.SandboxAvailable(),
		"browser":   mcpclient.BrowserStatus(),
		"lsp":       lspToolStatus(),
	})
}

func (a *API) handleWorkspaceGitStatus(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	writeJSON(w, 200, workspace.GitStatus(root))
}

func (a *API) handleWorkspaceGitDiff(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	diff, err := workspace.GitDiff(root, r.URL.Query().Get("path"), r.URL.Query().Get("staged") == "1")
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"diff": diff})
}

func (a *API) handleWorkspaceGitLog(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	out, err := workspace.GitLog(root, limit)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"log": out})
}

func (a *API) handleWorkspaceGitInit(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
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
	root := workspace.Root(a.cfg.DataDir, u.ID)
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
	root := workspace.Root(a.cfg.DataDir, u.ID)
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
	root := workspace.Root(a.cfg.DataDir, u.ID)
	if body.Action == "remove" {
		rel := ".badseed/worktrees/" + strings.TrimSpace(body.Name)
		if a.st.HasActiveAgentTaskInWorktree(u.ID, rel) {
			writeErr(w, 409, "有任务正在使用这个工作树，请先停止或等待任务结束")
			return
		}
		msg, err := workspace.GitWorktreeRemove(root, body.Name)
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

func (a *API) handleWorkspaceTerminalsList(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	writeJSON(w, 200, map[string]any{"terminals": workspace.TerminalList(root)})
}

func (a *API) handleWorkspaceTerminalStart(w http.ResponseWriter, r *http.Request, u store.User) {
	var body struct {
		Command     string `json:"command"`
		Interactive bool   `json:"interactive"`
	}
	if err := decodeBodyJSON(r, &body); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	info, err := workspace.TerminalStartOpts(root, strings.TrimSpace(body.Command), body.Interactive)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "terminal": info})
}

func (a *API) handleWorkspaceTerminalOutput(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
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
	root := workspace.Root(a.cfg.DataDir, u.ID)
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
	root := workspace.Root(a.cfg.DataDir, u.ID)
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
	return map[string]lspInstallPlan{
		"go":         {"gopls", goSteps},
		"typescript": {"typescript-language-server", tsSteps},
		"python":     {"pyright-langserver", pythonSteps},
		"cpp":        {"clangd", cppSteps},
		"c":          {"clangd", cppSteps},
		"rust":       {"rust-analyzer", rustSteps},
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
	type plan struct {
		check string
		steps [][]string
	}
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
			lastErr = "安装后仍未找到 " + p.check
		}
		writeJSON(w, 200, map[string]any{"ok": false, "installed": false, "message": "安装未完成：" + lastErr, "output": msg})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "installed": true, "message": p.check + " 安装完成", "output": msg})
}
