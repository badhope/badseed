package api

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

var errWorktreeCreate = errors.New("无法创建工作树")

// ---------- 项目 / 工作组 ----------

func (a *API) handleListProjects(w http.ResponseWriter, r *http.Request, u store.User) {
	ps, err := a.st.ListProjects(u.ID)
	if err != nil {
		writeErr(w, 500, "加载项目失败")
		return
	}
	writeJSON(w, 200, map[string]any{"projects": ps})
}

func (a *API) handleCreateProject(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	p, err := a.st.CreateProject(u.ID, in.Name)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"project": p})
}

func (a *API) handleRenameProject(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	id := r.PathValue("id")
	if err := a.st.RenameProject(u.ID, id, in.Name); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p, _ := a.st.GetProject(u.ID, id)
	writeJSON(w, 200, map[string]any{"project": p})
}

func (a *API) handleDeleteProject(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := a.st.DeleteProject(u.ID, r.PathValue("id")); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- 并行工作树 ----------

// agentTaskRoot 返回任务实际执行的工作区根目录：普通任务为主工作区，并行任务为对应的工作树目录。
func agentTaskRoot(mainRoot string, t store.AgentTask) string {
	rel := strings.TrimSpace(t.Worktree)
	if rel == "" {
		return mainRoot
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	if !strings.HasPrefix(clean, ".badseed/worktrees/") {
		return mainRoot
	}
	return filepath.Join(mainRoot, filepath.FromSlash(clean))
}

// worktreeBranchName 从任务记录的工作树路径提取名称（.badseed/worktrees/<name> → <name>）。
func worktreeBranchName(rel string) string {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return ""
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	if !strings.HasPrefix(clean, ".badseed/worktrees/") {
		return ""
	}
	name := strings.TrimPrefix(clean, ".badseed/worktrees/")
	if name == "" || strings.Contains(name, "/") {
		return ""
	}
	return name
}

func (a *API) handleAgentTaskMergeWorktree(w http.ResponseWriter, r *http.Request, u store.User) {
	t, err := a.st.GetAgentTask(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	if t.Worktree == "" {
		writeErr(w, 400, "该任务不在独立工作树中运行，无需合并")
		return
	}
	if t.WorktreeMerged {
		writeJSON(w, 200, map[string]any{"ok": true, "message": "该工作树已经合并过了", "task": t})
		return
	}
	if t.WorktreeDiscarded {
		writeErr(w, 400, "该工作树已丢弃，无法再合并")
		return
	}
	if a.st.HasActiveAgentTaskInWorktree(u.ID, t.Worktree) {
		writeErr(w, 409, "该工作树里还有任务正在运行，完成后才能合并")
		return
	}
	name := worktreeBranchName(t.Worktree)
	if name == "" {
		writeErr(w, 400, "工作树路径不合法")
		return
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	msg, err := workspace.GitWorktreeMerge(root, name)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	_ = a.st.MarkWorktreeMerged(u.ID, t.Worktree)
	if fresh, err := a.st.GetAgentTask(u.ID, t.ID); err == nil {
		t = fresh
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "task": t})
}

// createParallelWorktree 在独立工作树里为并行任务准备一份隔离副本，返回相对主工作区的路径。
func (a *API) createParallelWorktree(mainRoot, taskID string) (string, error) {
	if err := workspace.EnsureParallelBase(mainRoot); err != nil {
		return "", err
	}
	seed := strings.ToLower(strings.TrimSpace(taskID))
	seed = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, seed)
	if len(seed) < 6 {
		seed = "task" + seed
	}
	var lastErr error
	for i := 0; i < 6; i++ {
		short := seed
		if len(short) > 8 {
			short = short[:8]
		}
		name := "parallel-" + short
		if i > 0 {
			name = "parallel-" + short + "-" + string(rune('a'+i))
		}
		wt, err := workspace.GitParallelClone(mainRoot, name)
		if err == nil {
			return wt.Path, nil
		}
		lastErr = err
		if !strings.Contains(err.Error(), "已存在") {
			break
		}
	}
	if lastErr == nil {
		lastErr = errWorktreeCreate
	}
	return "", lastErr
}

func (a *API) handleAgentTaskDiscardWorktree(w http.ResponseWriter, r *http.Request, u store.User) {
	t, err := a.st.GetAgentTask(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	if t.Worktree == "" {
		writeErr(w, 400, "该任务不在独立工作树中运行，无需丢弃")
		return
	}
	if t.WorktreeMerged {
		writeErr(w, 400, "该工作树已合并到主工作区，无法再丢弃")
		return
	}
	if t.WorktreeDiscarded {
		writeJSON(w, 200, map[string]any{"ok": true, "message": "该工作树已经丢弃过了", "task": t})
		return
	}
	if a.st.HasActiveAgentTaskInWorktree(u.ID, t.Worktree) {
		writeErr(w, 409, "该工作树里还有任务正在运行，请先停止或等待完成后再丢弃工作树")
		return
	}
	name := worktreeBranchName(t.Worktree)
	if name == "" {
		writeErr(w, 400, "工作树路径不合法")
		return
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	msg, err := workspace.GitWorktreeRemove(root, name)
	if err != nil {
		writeErr(w, 500, "丢弃工作树失败："+err.Error())
		return
	}
	_ = a.st.MarkWorktreeDiscarded(u.ID, t.Worktree)
	workspace.PruneSnapshots(agentTaskRoot(root, t), map[string]bool{})
	if fresh, err := a.st.GetAgentTask(u.ID, t.ID); err == nil {
		t = fresh
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg + "，改动已丢弃，主工作区不受影响", "task": t})
}
