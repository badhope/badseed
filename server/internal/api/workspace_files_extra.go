package api

import (
	"errors"
	"net/http"
	"strings"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// handleWorkspaceFilePreview 返回文本截断预览、二进制十六进制摘要或图片/PDF 元信息。
func (a *API) handleWorkspaceFilePreview(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	meta, err := workspace.InspectFile(root, r.URL.Query().Get("path"), 0)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "不存在") {
			writeErr(w, 404, msg)
		} else {
			writeErr(w, 400, msg)
		}
		return
	}
	writeJSON(w, 200, meta)
}

func (a *API) handleWorkspaceTrashList(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]any{"entries": workspace.ListTrash(root)})
}

func (a *API) handleWorkspaceTrashRestore(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := decodeBodyJSON(r, &in); err != nil {
		writeErr(w, 400, "请求格式不正确")
		return
	}
	entry, err := workspace.RestoreTrash(root, strings.TrimSpace(in.ID))
	if err != nil {
		if errors.Is(err, workspace.ErrTrashConflict) {
			writeJSON(w, 409, map[string]any{"error": err.Error(), "code": "conflict", "entry": entry})
			return
		}
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "entry": entry})
}
