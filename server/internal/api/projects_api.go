package api

import (
	"errors"
	"net/http"
	"os"
	"path"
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

const workspaceProjectCookie = "bs_ws_project"

// cleanProjectRelDir 校验项目目录必须是用户工作区内的安全相对路径（不允许绝对路径、.. 或 .badseed）。
func cleanProjectRelDir(raw string) (string, bool) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if raw == "" || strings.HasPrefix(raw, "/") {
		return "", false
	}
	c := path.Clean(raw)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") || c == ".badseed" || strings.HasPrefix(c, ".badseed/") {
		return "", false
	}
	return filepath.ToSlash(c), true
}

// projectDirRoot 把项目目录解析为用户工作区根下的实际目录；非法或为空时回退主工作区（兼容旧项目）。
func projectDirRoot(mainRoot, dir string) string {
	c, ok := cleanProjectRelDir(dir)
	if !ok {
		return mainRoot
	}
	return filepath.Join(mainRoot, filepath.FromSlash(c))
}

// workdirForRoot 把实际工作区根反推为项目相对目录（主工作区返回空字符串）。
func workdirForRoot(mainRoot, root string) string {
	if filepath.Clean(root) == filepath.Clean(mainRoot) {
		return ""
	}
	rel, err := filepath.Rel(mainRoot, root)
	if err != nil {
		return ""
	}
	c, ok := cleanProjectRelDir(filepath.ToSlash(rel))
	if !ok {
		return ""
	}
	return c
}

// requestProjectID 从请求中取项目上下文：显式 project_id 参数优先，其次工作区页写入的 bs_ws_project Cookie。
func requestProjectID(r *http.Request) string {
	if r == nil {
		return ""
	}
	if r.URL != nil {
		if v := strings.TrimSpace(r.URL.Query().Get("project_id")); v != "" {
			return v
		}
	}
	if c, err := r.Cookie(workspaceProjectCookie); err == nil {
		return strings.TrimSpace(c.Value)
	}
	return ""
}

// workspaceRootForRequest 返回请求对应的项目工作区根目录；空项目返回主工作区，未知项目报错避免误写到主目录。
func (a *API) workspaceRootForRequest(r *http.Request, u store.User) (string, error) {
	mainRoot := workspace.Root(a.cfg.DataDir, u.ID)
	pid := requestProjectID(r)
	if pid == "" {
		return mainRoot, nil
	}
	p, err := a.st.GetProject(u.ID, pid)
	if err != nil {
		return "", errors.New("项目不存在或已删除，请刷新项目列表后重试")
	}
	if p.Dir == "" {
		return mainRoot, nil
	}
	return projectDirRoot(mainRoot, p.Dir), nil
}

// requestWorkspaceRoot 是 handler 里的便捷封装：项目无效时直接写 400 并返回 false。
func (a *API) requestWorkspaceRoot(w http.ResponseWriter, r *http.Request, u store.User) (string, bool) {
	root, err := a.workspaceRootForRequest(r, u)
	if err != nil {
		writeErr(w, 400, err.Error())
		return "", false
	}
	return root, true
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
	// 新项目立即准备独立工作目录与内置技能，创建后即可在项目目录里读写、建索引与运行任务。
	root := projectDirRoot(workspace.Root(a.cfg.DataDir, u.ID), p.Dir)
	if err := workspace.EnsureRoot(root); err != nil {
		_ = a.st.DeleteProject(u.ID, p.ID)
		writeErr(w, 500, "创建项目目录失败："+err.Error())
		return
	}
	_ = workspace.SeedBuiltinSkills(root)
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
	id := r.PathValue("id")
	p, err := a.st.GetProject(u.ID, id)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if p.Dir != "" {
		if a.st.HasActiveAgentTaskInWorkdir(u.ID, p.Dir) {
			writeErr(w, 409, "项目里还有任务正在运行，等结束后才能删除项目")
			return
		}
		root := projectDirRoot(workspace.Root(a.cfg.DataDir, u.ID), p.Dir)
		if st, serr := os.Stat(root); serr == nil && st.IsDir() {
			// 目录里已有用户文件时拒绝删除，避免把产物和代码一起清掉；请先清空或在主工作区保留项目。
			files, terr := workspace.Tree(root, 20)
			if terr != nil {
				writeErr(w, 500, "检查项目目录失败："+terr.Error())
				return
			}
			userFiles := 0
			for _, f := range files {
				// skills/ 是创建项目时自动种下的内置技能，不算用户产物；有它仍可删除空项目。
				if f.Path == "skills" || strings.HasPrefix(f.Path, "skills/") {
					continue
				}
				userFiles++
			}
			if userFiles > 0 {
				writeErr(w, 409, "项目目录里还有文件，先清空或保留项目；删除项目不会自动清理已有产物")
				return
			}
			a.remotePTYManager().removeProject(u.ID, id)
			if err := os.RemoveAll(root); err != nil {
				writeErr(w, 500, "清理项目空目录失败："+err.Error())
				return
			}
		}
	}
	if err := a.st.DeleteProject(u.ID, id); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- 并行工作树 ----------

// agentTaskBaseRoot 返回任务所属代码目录：项目任务为项目独立目录，普通任务/旧任务为主工作区。
func agentTaskBaseRoot(mainRoot string, t store.AgentTask) string {
	return projectDirRoot(mainRoot, t.Workdir)
}

// agentTaskRoot 返回任务实际执行的工作区根目录：普通任务为项目目录（或主工作区），并行任务为其中的隔离工作树。
func agentTaskRoot(mainRoot string, t store.AgentTask) string {
	base := agentTaskBaseRoot(mainRoot, t)
	rel := strings.TrimSpace(t.Worktree)
	if rel == "" {
		return base
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	if !strings.HasPrefix(clean, ".badseed/worktrees/") {
		return base
	}
	return filepath.Join(base, filepath.FromSlash(clean))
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
	if a.st.HasActiveAgentTaskInWorktree(u.ID, t.Workdir, t.Worktree) {
		writeErr(w, 409, "该工作树里还有任务正在运行，完成后才能合并")
		return
	}
	name := worktreeBranchName(t.Worktree)
	if name == "" {
		writeErr(w, 400, "工作树路径不合法")
		return
	}
	root := agentTaskBaseRoot(workspace.Root(a.cfg.DataDir, u.ID), t)
	msg, err := workspace.GitWorktreeMerge(root, name)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	_ = a.st.MarkWorktreeMerged(u.ID, t.Workdir, t.Worktree)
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
	if a.st.HasActiveAgentTaskInWorktree(u.ID, t.Workdir, t.Worktree) {
		writeErr(w, 409, "该工作树里还有任务正在运行，请先停止或等待完成后再丢弃工作树")
		return
	}
	name := worktreeBranchName(t.Worktree)
	if name == "" {
		writeErr(w, 400, "工作树路径不合法")
		return
	}
	root := agentTaskBaseRoot(workspace.Root(a.cfg.DataDir, u.ID), t)
	msg, err := workspace.GitWorktreeRemove(root, name)
	if err != nil {
		writeErr(w, 500, "丢弃工作树失败："+err.Error())
		return
	}
	_ = a.st.MarkWorktreeDiscarded(u.ID, t.Workdir, t.Worktree)
	workspace.PruneSnapshots(agentTaskRoot(root, t), map[string]bool{})
	if fresh, err := a.st.GetAgentTask(u.ID, t.ID); err == nil {
		t = fresh
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg + "，改动已丢弃，主工作区不受影响", "task": t})
}
