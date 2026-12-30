package api

import (
	"net/http"
	"strconv"
	"strings"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// handleBrowserAudit 浏览器深度能力：返回点击流审计事件、下载列表与当前开关状态。
func (a *API) handleBrowserAudit(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		policy, _ := workspace.LoadBrowserPolicy(root)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 80
		}
		events, err := workspace.ReadBrowserAudit(root, limit)
		if err != nil {
			writeErr(w, 500, "读取浏览器审计失败："+err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{
			"deep_enabled": policy.DeepEnabled,
			"isolate_tabs": policy.IsolateTabs,
			"events":       events,
			"downloads":    workspace.ListBrowserDownloads(root),
		})
	case http.MethodDelete:
		if err := workspace.ClearBrowserAudit(root); err != nil {
			writeErr(w, 500, "清空浏览器审计失败："+err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		writeErr(w, 405, "不支持的请求方法")
	}
}

// handleBrowserDownload 删除 browser-output/downloads 下的单个下载文件。
func (a *API) handleBrowserDownload(w http.ResponseWriter, r *http.Request, u store.User) {
	if r.Method != http.MethodDelete {
		writeErr(w, 405, "不支持的请求方法")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if err := workspace.DeleteBrowserDownload(root, rel); err != nil {
		if err == workspace.ErrBrowserDownloadInvalid {
			writeErr(w, 400, err.Error())
		} else {
			writeErr(w, 500, "删除下载文件失败："+err.Error())
		}
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": rel})
}
