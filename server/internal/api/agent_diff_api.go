package api

import (
	"encoding/json"
	"errors"
	"io"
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

// taskReviewCanRollback 与原有 can_rollback 口径一致：只允许最近一次任务按文件/差异块复核与还原。
func (a *API) taskReviewCanRollback(u store.User, task store.AgentTask) bool {
	finished := task.Status == "done" || task.Status == "error" || task.Status == "cancelled"
	if !finished || task.RolledBack {
		return false
	}
	if task.Worktree != "" {
		alive := !task.WorktreeMerged && !task.WorktreeDiscarded
		latestHere := a.st.LatestWorktreeTaskID(u.ID, task.Workdir, task.Worktree) == task.ID
		return alive && latestHere && !a.st.HasActiveAgentTaskInWorktree(u.ID, task.Workdir, task.Worktree)
	}
	return a.st.LatestMainAgentTaskID(u.ID, task.Workdir) == task.ID
}

// taskReviewGuard 校验当前任务是否允许还原/接受差异；返回任务根目录与快照目录。
func (a *API) taskReviewGuard(u store.User, task store.AgentTask) (root, snap string, code int, msg string) {
	if task.Status == "queued" || task.Status == "running" || task.Status == "waiting" {
		return "", "", 400, "任务还在运行，等结束后才能处理改动"
	}
	if task.RolledBack {
		return "", "", 400, "这次任务已经撤销过了"
	}
	if task.Worktree != "" && task.WorktreeMerged {
		return "", "", 400, "这个并行任务的工作树已合并到主工作区，不能再按块还原，请在主工作区调整或还原版本"
	}
	if task.Worktree != "" && task.WorktreeDiscarded {
		return "", "", 400, "这个并行任务的工作树已丢弃，不能再按块还原"
	}
	root = agentTaskRoot(workspace.Root(a.cfg.DataDir, u.ID), task)
	snap = workspace.SnapshotDir(root, task.ID)
	if _, err := os.Stat(snap); err != nil {
		return "", "", 400, "这次任务没有可还原的快照"
	}
	if task.Worktree == "" {
		if latestID := a.st.LatestMainAgentTaskID(u.ID, task.Workdir); latestID != "" && latestID != task.ID {
			return "", "", 400, "只能处理最近一次主工作区任务的改动，请先处理更新的主任务"
		}
	} else {
		if a.st.HasActiveAgentTaskInWorktree(u.ID, task.Workdir, task.Worktree) {
			return "", "", 409, "该工作树里还有任务正在运行，等结束后才能处理改动"
		}
		if latestID := a.st.LatestWorktreeTaskID(u.ID, task.Workdir, task.Worktree); latestID != "" && latestID != task.ID {
			return "", "", 400, "只能处理该工作树里最近一次任务的改动，请先处理更新的任务"
		}
	}
	return root, snap, 0, ""
}

type apiTaskChange struct {
	Path          string                   `json:"path"`
	Status        string                   `json:"status"`
	Diff          string                   `json:"diff"`
	CanRollback   bool                     `json:"can_rollback"`
	CanHunk       bool                     `json:"can_hunk"`
	Hunks         []workspace.DiffHunkInfo `json:"hunks"`
	FileAccepted  bool                     `json:"file_accepted"`
	AcceptedHunks int                      `json:"accepted_hunks"`
	TotalHunks    int                      `json:"total_hunks"`
}

func (a *API) buildTaskChangeDetails(root, snap string, canRollback bool, changes []workspace.Change, accepted map[string]map[string]bool) []apiTaskChange {
	out := make([]apiTaskChange, 0, len(changes))
	for _, c := range changes {
		item := apiTaskChange{Path: c.Path, Status: c.Status, CanRollback: canRollback, Hunks: []workspace.DiffHunkInfo{}}
		st, diff, hunks, err := workspace.TaskFileReview(root, snap, c.Path, accepted[c.Path])
		if err != nil {
			out = append(out, item)
			continue
		}
		item.Status = st
		item.Diff = diff
		item.CanHunk = canRollback && st == "modified"
		item.Hunks = hunks
		item.TotalHunks = len(hunks)
		item.FileAccepted = accepted[c.Path][workspace.FileReviewKey]
		if st != "modified" {
			// 新增/删除文件没有独立差异块，按整个文件作为一个复核项。
			if item.FileAccepted {
				item.AcceptedHunks = 1
			}
		} else {
			for _, h := range hunks {
				if h.Accepted {
					item.AcceptedHunks++
				}
			}
		}
		out = append(out, item)
	}
	return out
}

func (a *API) taskReviewAccepted(u store.User, taskID string) map[string]map[string]bool {
	accepted, err := a.st.ListTaskReviews(u.ID, taskID)
	if err != nil || accepted == nil {
		return map[string]map[string]bool{}
	}
	return accepted
}

// handleAgentTaskChanges 一次返回任务全部待复核文件（按文件折叠展示 + 逐文件/逐块接受拒绝）。
func (a *API) handleAgentTaskChanges(w http.ResponseWriter, r *http.Request, u store.User) {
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
	canRollback := a.taskReviewCanRollback(u, task)
	details := a.buildTaskChangeDetails(root, snap, canRollback, changes, a.taskReviewAccepted(u, id))
	writeJSON(w, 200, map[string]any{"changes": details, "can_rollback": canRollback, "rolled_back": task.RolledBack})
}

// handleAgentTaskDiff 返回任务某个改动文件的内联 unified diff、差异块复核状态，供前端逐行着色、评论与逐块处理。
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
	accepted := a.taskReviewAccepted(u, id)
	status, diff, hunks, err := workspace.TaskFileReview(root, snap, clean, accepted[clean])
	if err != nil {
		writeErr(w, 400, "生成差异失败："+err.Error())
		return
	}
	canRollback := a.taskReviewCanRollback(u, task)
	writeJSON(w, 200, map[string]any{
		"path":          clean,
		"status":        status,
		"diff":          diff,
		"can_rollback":  canRollback,
		"can_hunk":      canRollback && status == "modified",
		"hunks":         hunks,
		"file_accepted": accepted[clean][workspace.FileReviewKey],
	})
}

// handleAgentTaskRevertHunk 还原一个差异块（保留旧接口兼容；新面板走 /review 批量接口）。
func (a *API) handleAgentTaskRevertHunk(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	task, err := a.st.GetAgentTask(u.ID, id)
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	root, snap, code, msg := a.taskReviewGuard(u, task)
	if code != 0 {
		writeErr(w, code, msg)
		return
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
	_ = a.st.DeleteTaskReviewPath(u.ID, id, clean)
	remain, _ := workspace.DiffSnapshot(root, snap)
	if len(remain) == 0 {
		_ = a.st.MarkAgentTaskRolledBack(u.ID, id)
		workspace.RemoveSnapshot(snap)
		_ = a.st.DeleteTaskReviews(u.ID, id)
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

func reviewPathMap(changes []workspace.Change) map[string]string {
	out := make(map[string]string, len(changes))
	for _, c := range changes {
		out[c.Path] = c.Status
	}
	return out
}

// normalizeReviewTargets 校验请求里的文件路径/差异块 key 是否仍存在，并补全为稳定 key（新增/删除文件统一用 FileReviewKey）。
func normalizeReviewTargets(changes []workspace.Change, all bool, items []workspace.ReviewTarget, hunksByPath map[string][]workspace.DiffHunkInfo) ([]workspace.ReviewTarget, int, string) {
	statusByPath := reviewPathMap(changes)
	out := make([]workspace.ReviewTarget, 0, len(items))
	seen := map[string]bool{}
	add := func(path, key string) {
		id := path + "\x00" + key
		if seen[id] {
			return
		}
		seen[id] = true
		out = append(out, workspace.ReviewTarget{Path: path, HunkKey: key})
	}
	if all {
		for _, c := range changes {
			if c.Status == "modified" && len(hunksByPath[c.Path]) > 0 {
				for _, h := range hunksByPath[c.Path] {
					add(c.Path, h.Key)
				}
			} else {
				add(c.Path, workspace.FileReviewKey)
			}
		}
		return out, 0, ""
	}
	for _, it := range items {
		clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(strings.TrimSpace(it.Path))), "./")
		status, ok := statusByPath[clean]
		if !ok {
			return nil, 400, "这个文件不在本次任务的未还原改动里：" + clean
		}
		key := strings.TrimSpace(it.HunkKey)
		if status != "modified" {
			key = workspace.FileReviewKey
		} else if key == "" || key == workspace.FileReviewKey {
			key = workspace.FileReviewKey
		} else {
			found := false
			for _, h := range hunksByPath[clean] {
				if h.Key == key {
					found = true
					break
				}
			}
			if !found {
				return nil, 409, "文件 " + clean + " 的差异块已变化或已被还原，请刷新差异后重试"
			}
		}
		add(clean, key)
	}
	if len(out) == 0 {
		return nil, 400, "请选择要处理的文件或差异块"
	}
	return out, 0, ""
}

// handleAgentTaskReview 批量接受（保留改动并标记已复核）或拒绝（还原差异块/文件）。
// 拒绝会先校验全部目标再落盘，冲突时返回 409 + code=conflict，不产生部分还原。
func (a *API) handleAgentTaskReview(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	task, err := a.st.GetAgentTask(u.ID, id)
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	var in struct {
		Action string                   `json:"action"`
		Items  []workspace.ReviewTarget `json:"items"`
		All    bool                     `json:"all"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	in.Action = strings.ToLower(strings.TrimSpace(in.Action))
	if in.Action != "accept" && in.Action != "reject" {
		writeErr(w, 400, "action 只能是 accept 或 reject")
		return
	}
	root, snap, code, msg := a.taskReviewGuard(u, task)
	if code != 0 {
		writeErr(w, code, msg)
		return
	}
	changes, err := workspace.DiffSnapshot(root, snap)
	if err != nil {
		writeErr(w, 400, "读取任务改动失败："+err.Error())
		return
	}
	if len(changes) == 0 {
		writeErr(w, 400, "这次任务已经没有待处理的改动")
		return
	}
	hunksByPath := make(map[string][]workspace.DiffHunkInfo, len(changes))
	for _, c := range changes {
		_, _, hunks, herr := workspace.TaskFileReview(root, snap, c.Path, nil)
		if herr == nil {
			hunksByPath[c.Path] = hunks
		}
	}
	targets, code, msg := normalizeReviewTargets(changes, in.All, in.Items, hunksByPath)
	if code != 0 {
		if code == 409 {
			changesNow := a.buildTaskChangeDetails(root, snap, a.taskReviewCanRollback(u, task), changes, a.taskReviewAccepted(u, id))
			conflict := map[string]any{}
			if len(in.Items) > 0 {
				conflict["path"] = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(strings.TrimSpace(in.Items[0].Path))), "./")
				conflict["hunk_key"] = strings.TrimSpace(in.Items[0].HunkKey)
			}
			writeJSON(w, 409, map[string]any{"error": "差异冲突：" + msg, "code": "conflict", "conflict": conflict, "changes": changesNow})
			return
		}
		writeErr(w, code, msg)
		return
	}
	canRollback := a.taskReviewCanRollback(u, task)

	if in.Action == "accept" {
		statusByPath := reviewPathMap(changes)
		storeItems := make([]store.TaskReviewItem, 0, len(targets))
		for _, t := range targets {
			if statusByPath[t.Path] == "modified" && t.HunkKey == workspace.FileReviewKey {
				// 修改文件按整个文件接受时展开成每个当前差异块，避免后续拒绝某块时误把其余块仍视为已接受。
				for _, h := range hunksByPath[t.Path] {
					storeItems = append(storeItems, store.TaskReviewItem{Path: t.Path, HunkKey: h.Key})
				}
				continue
			}
			storeItems = append(storeItems, store.TaskReviewItem{Path: t.Path, HunkKey: t.HunkKey})
		}
		if err := a.st.AcceptTaskReviews(u.ID, id, storeItems); err != nil {
			writeErr(w, 500, "保存复核状态失败")
			return
		}
		details := a.buildTaskChangeDetails(root, snap, canRollback, changes, a.taskReviewAccepted(u, id))
		writeJSON(w, 200, map[string]any{"ok": true, "action": "accept", "accepted": len(storeItems), "changes": details, "can_rollback": canRollback, "rolled_back": false})
		return
	}

	// reject：先整体校验与还原，发生冲突时不写入任何文件。
	if err := workspace.RevertTaskSelection(root, snap, targets); err != nil {
		var ce *workspace.ReviewConflictError
		if errors.As(err, &ce) || strings.Contains(err.Error(), "已变化") {
			payload := map[string]any{"error": err.Error(), "code": "conflict"}
			if ce != nil {
				payload["conflict"] = ce
			}
			fresh, _ := workspace.DiffSnapshot(root, snap)
			payload["changes"] = a.buildTaskChangeDetails(root, snap, canRollback, fresh, a.taskReviewAccepted(u, id))
			writeJSON(w, 409, payload)
			return
		}
		writeErr(w, 400, err.Error())
		return
	}
	// 清掉被拒绝目标的复核记录：整文件拒绝清该文件全部记录，差异块拒绝只清对应块。
	for _, t := range targets {
		if t.HunkKey == workspace.FileReviewKey {
			_ = a.st.DeleteTaskReviewPath(u.ID, id, t.Path)
		} else {
			_ = a.st.DeleteTaskReviewItems(u.ID, id, []store.TaskReviewItem{{Path: t.Path, HunkKey: t.HunkKey}})
		}
	}
	remain, _ := workspace.DiffSnapshot(root, snap)
	if len(remain) == 0 {
		_ = a.st.MarkAgentTaskRolledBack(u.ID, id)
		workspace.RemoveSnapshot(snap)
		_ = a.st.DeleteTaskReviews(u.ID, id)
		writeJSON(w, 200, map[string]any{"ok": true, "action": "reject", "remaining": []any{}, "rolled_back": true, "changes": []apiTaskChange{}, "can_rollback": false})
		return
	}
	details := a.buildTaskChangeDetails(root, snap, canRollback, remain, a.taskReviewAccepted(u, id))
	writeJSON(w, 200, map[string]any{"ok": true, "action": "reject", "remaining": remain, "rolled_back": false, "changes": details, "can_rollback": canRollback})
}
