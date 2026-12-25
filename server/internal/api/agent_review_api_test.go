package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

type testChangeResp struct {
	Path          string                   `json:"path"`
	Status        string                   `json:"status"`
	CanHunk       bool                     `json:"can_hunk"`
	CanRollback   bool                     `json:"can_rollback"`
	Hunks         []workspace.DiffHunkInfo `json:"hunks"`
	FileAccepted  bool                     `json:"file_accepted"`
	AcceptedHunks int                      `json:"accepted_hunks"`
	TotalHunks    int                      `json:"total_hunks"`
}

type testChangesResp struct {
	Changes     []testChangeResp `json:"changes"`
	CanRollback bool             `json:"can_rollback"`
	RolledBack  bool             `json:"rolled_back"`
}

type testReviewResp struct {
	OK       bool             `json:"ok"`
	Action   string           `json:"action"`
	Accepted int              `json:"accepted"`
	Rolled   bool             `json:"rolled_back"`
	Changes  []testChangeResp `json:"changes"`
	Error    string           `json:"error"`
	Code     string           `json:"code"`
	Conflict json.RawMessage  `json:"conflict"`
	CanRoll  bool             `json:"can_rollback"`
}

func setupTaskReviewFixture(t *testing.T, a *API, u store.User) (store.AgentTask, string, string) {
	t.Helper()
	sess, err := a.st.CreateSession(u.ID, "mock")
	if err != nil {
		t.Fatal(err)
	}
	task, err := a.st.CreateAgentTask(u.ID, sess.ID, "改几个文件", "mock", "Mock", "auto")
	if err != nil {
		t.Fatal(err)
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	snap := workspace.SnapshotDir(root, task.ID)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	oldA := "a1\na2\na3\na4\na5\na6\na7\na8\na9\na10\na11\na12\na13\na14\n"
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(oldA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("old-b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "gone.txt"), []byte("deleted-origin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := workspace.Snapshot(root, snap); err != nil {
		t.Fatal(err)
	}
	// 任务改动：a 两处修改、b 修改、new 新增、gone 删除。
	newA := "a1-new\na2\na3\na4\na5\na6\na7\na8\na9\na10\na11\na12\na13\na14-new\n"
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte(newA), 0o644)
	_ = os.WriteFile(filepath.Join(root, "b.txt"), []byte("new-b\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "new.txt"), []byte("new-file\n"), 0o644)
	_ = os.Remove(filepath.Join(root, "gone.txt"))
	if err := a.st.UpdateAgentTaskStatus(task.ID, "done", "改好了", "", 1); err != nil {
		t.Fatal(err)
	}
	task, _ = a.st.GetAgentTask(u.ID, task.ID)
	return task, root, snap
}

func callTaskChanges(t *testing.T, a *API, u store.User, taskID string) testChangesResp {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/agent/tasks/"+taskID+"/changes", nil)
	req.SetPathValue("id", taskID)
	rec := httptest.NewRecorder()
	a.handleAgentTaskChanges(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("changes: %d %s", rec.Code, rec.Body.String())
	}
	var out testChangesResp
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func callTaskReview(t *testing.T, a *API, u store.User, taskID string, body map[string]any) (int, testReviewResp) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/agent/tasks/"+taskID+"/review", bytes.NewReader(raw))
	req.SetPathValue("id", taskID)
	rec := httptest.NewRecorder()
	a.handleAgentTaskReview(rec, req, u)
	var out testReviewResp
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
	}
	return rec.Code, out
}

func TestAgentTaskReviewBatchAcceptRejectConflictAndDeleteRestore(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	task, root, snap := setupTaskReviewFixture(t, a, u)

	resp := callTaskChanges(t, a, u, task.ID)
	if len(resp.Changes) != 4 || !resp.CanRollback {
		t.Fatalf("expected 4 changes and rollback, got %+v", resp)
	}
	byPath := map[string]testChangeResp{}
	for _, c := range resp.Changes {
		byPath[c.Path] = c
	}
	aFile := byPath["a.txt"]
	if aFile.Status != "modified" || !aFile.CanHunk || len(aFile.Hunks) != 2 {
		t.Fatalf("unexpected a.txt change: %+v", aFile)
	}
	gone := byPath["gone.txt"]
	if gone.Status != "deleted" || gone.CanHunk || len(gone.Hunks) == 0 {
		t.Fatalf("unexpected gone.txt change: %+v", gone)
	}
	key0, key1 := aFile.Hunks[0].Key, aFile.Hunks[1].Key

	// 接受一个差异块：保留改动并持久化状态。
	code, rr := callTaskReview(t, a, u, task.ID, map[string]any{
		"action": "accept",
		"items":  []map[string]any{{"path": "a.txt", "hunk_key": key0}},
	})
	if code != 200 || !rr.OK || rr.Accepted != 1 {
		t.Fatalf("accept hunk failed: %d %+v", code, rr)
	}
	resp = callTaskChanges(t, a, u, task.ID)
	for _, c := range resp.Changes {
		if c.Path == "a.txt" && (c.AcceptedHunks != 1 || !c.Hunks[0].Accepted || c.Hunks[1].Accepted) {
			t.Fatalf("accept state not persisted: %+v", c)
		}
	}

	// 删除文件恢复：拒绝整个 deleted 文件，从快照恢复内容且其余改动保留。
	code, rr = callTaskReview(t, a, u, task.ID, map[string]any{
		"action": "reject",
		"items":  []map[string]any{{"path": "gone.txt", "hunk_key": workspace.FileReviewKey}},
	})
	if code != 200 || rr.Rolled {
		t.Fatalf("restore deleted file failed: %d %+v", code, rr)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "gone.txt")); err != nil || string(raw) != "deleted-origin\n" {
		t.Fatalf("deleted file not restored: %q err=%v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); err != nil {
		t.Fatalf("unrelated added file should remain: %v", err)
	}

	// 冲突：外部改动覆盖了 a.txt 的第二个差异块，再用旧 key 批量拒绝（连带 b.txt），整个批次必须原子失败。
	broken := "a1-new\na2\na3\na4\na5\na6\na7\na8\na9\na10\na11\na12\na13\na14-other\n"
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	code, rr = callTaskReview(t, a, u, task.ID, map[string]any{
		"action": "reject",
		"items": []map[string]any{
			{"path": "a.txt", "hunk_key": key1},
			{"path": "b.txt", "hunk_key": workspace.FileReviewKey},
		},
	})
	if code != 409 || rr.Code != "conflict" || !strings.Contains(rr.Error, "冲突") || len(rr.Conflict) == 0 {
		t.Fatalf("expected 409 conflict, got %d %+v", code, rr)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(raw) != "new-b\n" {
		t.Fatalf("atomic batch must not touch b.txt on conflict: %q", raw)
	}
	if len(rr.Changes) == 0 {
		t.Fatal("conflict response should include fresh changes")
	}

	// 整批接受：a、b、新增文件全部标记已接受。
	code, rr = callTaskReview(t, a, u, task.ID, map[string]any{"action": "accept", "all": true})
	if code != 200 || !rr.OK {
		t.Fatalf("accept all failed: %d %+v", code, rr)
	}
	for _, c := range rr.Changes {
		if c.Status == "modified" && c.AcceptedHunks != c.TotalHunks {
			t.Fatalf("all hunks should be accepted: %+v", c)
		}
		if c.Status != "modified" && !c.FileAccepted {
			t.Fatalf("file-level change should be accepted: %+v", c)
		}
	}

	// 一键全部拒绝：工作区恢复到任务开始前，任务标记已撤销，快照移除。
	code, rr = callTaskReview(t, a, u, task.ID, map[string]any{"action": "reject", "all": true})
	if code != 200 || !rr.Rolled || len(rr.Changes) != 0 {
		t.Fatalf("reject all failed: %d %+v", code, rr)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "a.txt")); !strings.HasPrefix(string(raw), "a1\na2\n") || strings.Contains(string(raw), "a14-new") {
		t.Fatalf("a.txt not restored: %q", raw)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(raw) != "old-b\n" {
		t.Fatalf("b.txt not restored: %q", raw)
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("added file should be removed: %v", err)
	}
	if _, err := os.Stat(snap); !os.IsNotExist(err) {
		t.Fatalf("snapshot should be removed after all rejected: %v", err)
	}
	got, _ := a.st.GetAgentTask(u.ID, task.ID)
	if !got.RolledBack {
		t.Fatalf("task should be marked rolled back: %+v", got)
	}
	if code, _ := callTaskReview(t, a, u, task.ID, map[string]any{"action": "accept", "all": true}); code != 400 {
		t.Fatalf("rolled back task should reject further review actions, got %d", code)
	}
}

func TestWorkspaceFilePreviewStreamTrashAndProjectScope(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	full := makeToken(t, st, u, "full")

	// 大文本：预览截断到 256KB，原始读取仍可拿到完整内容并支持 Range。
	huge := bytes.Repeat([]byte("0123456789abcdef"), 200_000) // 3.2MB
	if rec := reqToken(a, http.MethodPut, "/api/workspace/file?path=big.txt", full, bytes.NewReader(huge), "text/plain"); rec.Code != 200 {
		t.Fatalf("write big: %d %s", rec.Code, rec.Body.String())
	}
	rec := reqToken(a, http.MethodGet, "/api/workspace/file/preview?path=big.txt", full, nil, "")
	if rec.Code != 200 {
		t.Fatalf("preview big: %d %s", rec.Code, rec.Body.String())
	}
	var meta workspace.FilePreview
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Kind != "text" || !meta.Truncated || meta.Size != int64(len(huge)) || len(meta.Preview) > workspace.PreviewTextLimit || meta.PreviewBytes == 0 {
		t.Fatalf("unexpected big preview meta: kind=%s truncated=%v size=%d len=%d", meta.Kind, meta.Truncated, meta.Size, len(meta.Preview))
	}
	req := httptest.NewRequest(http.MethodGet, "/api/workspace/file?path=big.txt", nil)
	req.Header.Set("Range", "bytes=0-15")
	req.Header.Set("Authorization", "Bearer "+full)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "0123456789abcdef" || !strings.HasPrefix(rec.Header().Get("Content-Range"), "bytes 0-15/") {
		t.Fatalf("range streaming failed: %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}

	// 二进制预览：十六进制摘要 + 元信息。
	bin := append([]byte{0, 1, 2, 'A', 'B', 255}, bytes.Repeat([]byte{0}, 300)...)
	if rec := reqToken(a, http.MethodPut, "/api/workspace/file?path=blob.bin", full, bytes.NewReader(bin), "application/octet-stream"); rec.Code != 200 {
		t.Fatalf("write bin: %d", rec.Code)
	}
	rec = reqToken(a, http.MethodGet, "/api/workspace/file/preview?path=blob.bin", full, nil, "")
	var binMeta workspace.FilePreview
	_ = json.Unmarshal(rec.Body.Bytes(), &binMeta)
	if rec.Code != 200 || binMeta.Kind != "binary" || len(binMeta.HexDump) == 0 || !binMeta.Truncated {
		t.Fatalf("unexpected binary preview: %d %+v", rec.Code, binMeta)
	}

	// 图片预览元信息，原始接口返回图片类型。
	png := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, make([]byte, 32)...)
	if rec := reqToken(a, http.MethodPut, "/api/workspace/file?path=pic.png", full, bytes.NewReader(png), "application/octet-stream"); rec.Code != 200 {
		t.Fatalf("write png: %d", rec.Code)
	}
	rec = reqToken(a, http.MethodGet, "/api/workspace/file/preview?path=pic.png", full, nil, "")
	var imgMeta workspace.FilePreview
	_ = json.Unmarshal(rec.Body.Bytes(), &imgMeta)
	if rec.Code != 200 || imgMeta.Kind != "image" || imgMeta.MIME != "image/png" {
		t.Fatalf("unexpected image preview: %d %+v", rec.Code, imgMeta)
	}
	if rec := reqToken(a, http.MethodGet, "/api/workspace/file?path=pic.png", full, nil, ""); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), png) {
		t.Fatalf("image raw read mismatch: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	// 删除进入最近删除，可列出并恢复；原位置冲突时 409 且保留回收站副本。
	if rec := reqToken(a, http.MethodPut, "/api/workspace/file?path=notes%2Fdraft.md", full, strings.NewReader("keep me"), "text/plain"); rec.Code != 200 {
		t.Fatalf("write draft: %d", rec.Code)
	}
	rec = reqToken(a, http.MethodDelete, "/api/workspace/file?path=notes%2Fdraft.md", full, nil, "")
	if rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	var del struct {
		Trash workspace.TrashEntry `json:"trash"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &del)
	if del.Trash.ID == "" || del.Trash.Path != "notes/draft.md" {
		t.Fatalf("delete should return trash entry: %s", rec.Body.String())
	}
	rec = reqToken(a, http.MethodGet, "/api/workspace/trash", full, nil, "")
	var list struct {
		Entries []workspace.TrashEntry `json:"entries"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if rec.Code != 200 || len(list.Entries) != 1 || list.Entries[0].ID != del.Trash.ID {
		t.Fatalf("trash list mismatch: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqToken(a, http.MethodPost, "/api/workspace/trash/restore", full, strings.NewReader(`{"id":"`+del.Trash.ID+`"}`), "application/json"); rec.Code != 200 {
		t.Fatalf("restore trash: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqToken(a, http.MethodGet, "/api/workspace/file?path=notes%2Fdraft.md", full, nil, ""); rec.Code != 200 || rec.Body.String() != "keep me" {
		t.Fatalf("restored file mismatch: %d %q", rec.Code, rec.Body.String())
	}

	// 原位置冲突。
	rec = reqToken(a, http.MethodDelete, "/api/workspace/file?path=notes%2Fdraft.md", full, nil, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &del)
	if rec := reqToken(a, http.MethodPut, "/api/workspace/file?path=notes%2Fdraft.md", full, strings.NewReader("new one"), "text/plain"); rec.Code != 200 {
		t.Fatalf("write replacement: %d", rec.Code)
	}
	rec = reqToken(a, http.MethodPost, "/api/workspace/trash/restore", full, strings.NewReader(`{"id":"`+del.Trash.ID+`"}`), "application/json")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), `"code":"conflict"`) {
		t.Fatalf("expected restore conflict 409: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqToken(a, http.MethodGet, "/api/workspace/file?path=notes%2Fdraft.md", full, nil, ""); rec.Code != 200 || rec.Body.String() != "new one" {
		t.Fatalf("conflict must not overwrite existing file: %d %q", rec.Code, rec.Body.String())
	}

	// 最近删除按项目工作区隔离：A 项目删除的文件不出现在主工作区列表。
	pA := createProjectForTest(t, a, u, "回收站隔离")
	req = httptest.NewRequest(http.MethodPut, "/api/workspace/file?path=a-only.txt&project_id="+pA.ID, strings.NewReader("alpha"))
	req.Header.Set("Authorization", "Bearer "+full)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("write project file: %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodDelete, "/api/workspace/file?path=a-only.txt&project_id="+pA.ID, nil)
	req.Header.Set("Authorization", "Bearer "+full)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("delete project file: %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/workspace/trash?project_id="+pA.ID, nil)
	req.Header.Set("Authorization", "Bearer "+full)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	var projList struct {
		Entries []workspace.TrashEntry `json:"entries"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &projList)
	if rec.Code != 200 || len(projList.Entries) != 1 || projList.Entries[0].Path != "a-only.txt" {
		t.Fatalf("project trash mismatch: %d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodGet, "/api/workspace/trash", full, nil, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	for _, e := range list.Entries {
		if e.Path == "a-only.txt" {
			t.Fatalf("project trash leaked into main workspace: %+v", list.Entries)
		}
	}
}
