package api

import (
	"net/http"
	"os"
	"strconv"
	"strings"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func (a *API) handleAgentTaskVersions(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	task, err := a.st.GetAgentTask(u.ID, id)
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	root := agentTaskRoot(workspace.Root(a.cfg.DataDir, u.ID), task)
	versions := []workspace.VersionInfo{}
	snap := workspace.SnapshotDir(root, id)
	if _, err := os.Stat(snap); err == nil {
		created := task.CreatedAt
		versions = append(versions, workspace.VersionInfo{Seq: 0, Label: "任务开始前", CreatedAt: created, Baseline: true})
	}
	versions = append(versions, workspace.ListVersions(root, id)...)
	writeJSON(w, 200, map[string]any{"versions": versions})
}

func (a *API) handleAgentTaskVersionRestore(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	task, err := a.st.GetAgentTask(u.ID, id)
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	if task.Status == "queued" || task.Status == "running" || task.Status == "waiting" {
		writeErr(w, 400, "任务还在运行，等结束后才能恢复版本")
		return
	}
	seq, err := strconv.Atoi(strings.TrimSpace(r.PathValue("seq")))
	if err != nil || seq < 0 {
		writeErr(w, 400, "版本号不合法")
		return
	}
	if task.Worktree != "" && task.WorktreeMerged {
		writeErr(w, 400, "这个并行任务的工作树已合并到主工作区，不能再在任务里恢复版本，请直接在主工作区修改")
		return
	}
	if task.Worktree != "" && task.WorktreeDiscarded {
		writeErr(w, 400, "这个并行任务的工作树已丢弃，不能再在任务里恢复版本")
		return
	}
	root := agentTaskRoot(workspace.Root(a.cfg.DataDir, u.ID), task)
	// 与任务回滚一致：主工作区只允许恢复最近一次任务的版本；独立工作树里的并行任务互不影响。
	if task.Worktree == "" {
		if latestID := a.st.LatestMainAgentTaskID(u.ID, task.Workdir); latestID != "" && latestID != task.ID {
			writeErr(w, 400, "只能恢复最近一次主工作区任务的版本，请先处理更新的主任务")
			return
		}
	} else {
		if a.st.HasActiveAgentTaskInWorktree(u.ID, task.Workdir, task.Worktree) {
			writeErr(w, 409, "该工作树里还有任务正在运行，等结束后才能恢复版本")
			return
		}
		if latestID := a.st.LatestWorktreeTaskID(u.ID, task.Workdir, task.Worktree); latestID != "" && latestID != task.ID {
			writeErr(w, 400, "只能恢复该工作树里最近一次任务的版本，请先处理更新的任务")
			return
		}
	}
	if err := workspace.RestoreVersion(root, id, seq); err != nil {
		writeErr(w, 400, "恢复版本失败："+err.Error())
		return
	}
	_ = a.st.DeleteTaskReviews(u.ID, id)
	versions := workspace.ListVersions(root, id)
	writeJSON(w, 200, map[string]any{"ok": true, "restored": seq, "versions": versions})
}
