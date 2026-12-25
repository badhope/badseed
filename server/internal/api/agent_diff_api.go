package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func taskChangeContains(changes []workspace.Change, path string) (string, bool) {
	clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(strings.TrimSpace(path))), "./")
	if clean == "." || clean == "" {
		return "", false
	}
	for _, c := range changes {
		if c.Path == clean {
			return clean, true
		}
	}
	return clean, false
}

// handleAgentTaskDiff 返回任务某个改动文件的内联 unified diff，供前端做逐行着色与逐块还原。
func (a *API) handleAgentTaskDiff(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	task, err := a.st.GetAgentTask(u.ID, id)
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	root := agentTaskRoot(workspace.Root(a.cfg.DataDir, u.ID), task)
	snap := workspace.SnapshotDir(root, id)
	if _, err := os.Stat(snap); err != nil {
		writeErr(w, 400, "这次任务没有可查看的改动快照")
		return
	}
	changes, err := workspace.DiffSnapshot(root, snap)
	if err != nil {
		writeErr(w, 400, "读取任务改动失败："+err.Error())
		return
	}
	clean, ok := taskChangeContains(changes, r.URL.Query().Get("path"))
	if !ok {
		writeErr(w, 404, "这个文件当前没有未还原的改动")
		return
	}
	status, diff, err := workspace.TaskFileDiff(root, snap, clean)
	if err != nil {
		writeErr(w, 400, "生成差异失败："+err.Error())
		return
	}
	finished := task.Status == "done" || task.Status == "error" || task.Status == "cancelled"
	canRollback := false
	if task.Worktree != "" {
		alive := !task.WorktreeMerged && !task.WorktreeDiscarded
		latestHere := a.st.LatestWorktreeTaskID(u.ID, task.Workdir, task.Worktree) == task.ID
		canRollback = finished && !task.RolledBack && alive && latestHere && !a.st.HasActiveAgentTaskInWorktree(u.ID, task.Workdir, task.Worktree)
	} else {
		canRollback = a.st.LatestMainAgentTaskID(u.ID, task.Workdir) == task.ID && finished && !task.RolledBack
	}
	writeJSON(w, 200, map[string]any{
		"path":         clean,
		"status":       status,
		"diff":         diff,
		"can_rollback": canRollback,
		"can_hunk":     canRollback && status == "modified",
	})
}

// handleAgentTaskRevertHunk 还原一个差异块；成功后再返回该文件最新 diff 与任务剩余改动。
func (a *API) handleAgentTaskRevertHunk(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	task, err := a.st.GetAgentTask(u.ID, id)
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	if task.Status == "queued" || task.Status == "running" || task.Status == "waiting" {
		writeErr(w, 400, "任务还在运行，等结束后才能还原改动")
		return
	}
	if task.RolledBack {
		writeErr(w, 400, "这次任务已经撤销过了")
		return
	}
	if task.Worktree != "" && task.WorktreeMerged {
		writeErr(w, 400, "这个并行任务的工作树已合并到主工作区，不能再按块还原")
		return
	}
	if task.Worktree != "" && task.WorktreeDiscarded {
		writeErr(w, 400, "这个并行任务的工作树已丢弃，不能再按块还原")
		return
	}
	root := agentTaskRoot(workspace.Root(a.cfg.DataDir, u.ID), task)
	snap := workspace.SnapshotDir(root, id)
	if _, err := os.Stat(snap); err != nil {
		writeErr(w, 400, "这次任务没有可回滚的快照")
		return
	}
	if task.Worktree == "" {
		if latestID := a.st.LatestMainAgentTaskID(u.ID, task.Workdir); latestID != "" && latestID != task.ID {
			writeErr(w, 400, "只能还原最近一次主工作区任务的改动，请先处理更新的主任务")
			return
		}
	} else {
		if a.st.HasActiveAgentTaskInWorktree(u.ID, task.Workdir, task.Worktree) {
			writeErr(w, 409, "该工作树里还有任务正在运行，等结束后才能还原改动")
			return
		}
		if latestID := a.st.LatestWorktreeTaskID(u.ID, task.Workdir, task.Worktree); latestID != "" && latestID != task.ID {
			writeErr(w, 400, "只能还原该工作树里最近一次任务的改动，请先处理更新的任务")
			return
		}
	}
	var in struct {
		Path  string `json:"path"`
		Index int    `json:"index"`
	}
	if err := decodeBodyJSON(r, &in); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	changes, err := workspace.DiffSnapshot(root, snap)
	if err != nil {
		writeErr(w, 400, "读取任务改动失败："+err.Error())
		return
	}
	clean, ok := taskChangeContains(changes, in.Path)
	if !ok {
		writeErr(w, 400, "这个文件不在本次任务的未还原改动里")
		return
	}
	if err := workspace.RevertTaskHunk(root, snap, clean, in.Index); err != nil {
		msg := err.Error()
		if strings.Contains(msg, "已变化") || strings.Contains(msg, "不存在") {
			writeErr(w, 409, msg)
		} else {
			writeErr(w, 400, msg)
		}
		return
	}
	remain, _ := workspace.DiffSnapshot(root, snap)
	if len(remain) == 0 {
		_ = a.st.MarkAgentTaskRolledBack(u.ID, id)
		workspace.RemoveSnapshot(snap)
		writeJSON(w, 200, map[string]any{"ok": true, "path": clean, "remaining": []any{}, "rolled_back": true, "diff": ""})
		return
	}
	diff := ""
	for _, c := range remain {
		if c.Path == clean {
			_, d, derr := workspace.TaskFileDiff(root, snap, clean)
			if derr == nil {
				diff = d
			}
			break
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": clean, "remaining": remain, "rolled_back": false, "diff": diff})
}
