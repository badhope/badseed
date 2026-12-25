package api

import (
	"net/http"
	"strconv"
	"strings"

	"badseed.local/internal/store"
)

func memoryPathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

func (a *API) handleUpdateMemoryItem(w http.ResponseWriter, r *http.Request, u store.User) {
	id, ok := memoryPathID(r, "id")
	if !ok {
		writeErr(w, 400, "参数错误")
		return
	}
	var in struct {
		Kind       string   `json:"kind"`
		Text       string   `json:"text"`
		Confidence *float64 `json:"confidence"`
	}
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
		writeErr(w, 400, "内容不能为空")
		return
	}
	m, err := a.st.UpdateMemoryWithMeta(u.ID, id, in.Kind, strings.TrimSpace(in.Text), in.Confidence)
	if err != nil {
		if err.Error() == "记忆不存在" {
			writeErr(w, 404, err.Error())
			return
		}
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"item": a.enrichMemoryFile(u.ID, m)})
}

func (a *API) handleMergeMemories(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		IDs  []int64 `json:"ids"`
		Text string  `json:"text"`
	}
	if err := readJSON(r, &in); err != nil || len(in.IDs) < 2 {
		writeErr(w, 400, "至少选择两条记忆")
		return
	}
	m, err := a.st.MergeMemories(u.ID, in.IDs, strings.TrimSpace(in.Text))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"item": a.enrichMemoryFile(u.ID, m)})
}

func (a *API) handleClearMemories(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		ProjectID *string `json:"project_id"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			writeErr(w, 400, "参数错误")
			return
		}
	}
	if in.ProjectID != nil {
		pid := strings.TrimSpace(*in.ProjectID)
		if pid != "" {
			if _, err := a.st.GetProject(u.ID, pid); err != nil {
				writeErr(w, 404, "项目不存在")
				return
			}
		}
		in.ProjectID = &pid
	}
	n, err := a.st.ClearMemoriesInScope(u.ID, in.ProjectID)
	if err != nil {
		writeErr(w, 500, "清空失败")
		return
	}
	if in.ProjectID == nil {
		_ = a.st.ClearMemories(u.ID)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "trashed": n})
}

func (a *API) handleMemoryPrivacy(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.SetPrivacyMode(u.ID, in.Enabled); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "privacy": in.Enabled})
}

func (a *API) handleSearchMemories(w http.ResponseWriter, r *http.Request, u store.User) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	if projectID != "" {
		if _, err := a.st.GetProject(u.ID, projectID); err != nil {
			writeErr(w, 404, "项目不存在")
			return
		}
	}
	items, err := a.st.SearchMemoriesInScope(u.ID, q, projectID, 50)
	if err != nil {
		writeErr(w, 500, "搜索失败")
		return
	}
	for i := range items {
		items[i] = a.enrichMemoryFile(u.ID, items[i])
	}
	writeJSON(w, 200, map[string]any{"items": items, "privacy": a.st.PrivacyMode(u.ID), "project_id": projectID})
}

func (a *API) handleArchiveMemoryItem(w http.ResponseWriter, r *http.Request, u store.User) {
	id, ok := memoryPathID(r, "id")
	if !ok {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.ArchiveMemory(u.ID, id); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleRestoreMemoryItem(w http.ResponseWriter, r *http.Request, u store.User) {
	id, ok := memoryPathID(r, "id")
	if !ok {
		writeErr(w, 400, "参数错误")
		return
	}
	m, err := a.st.RestoreMemory(u.ID, id)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"item": a.enrichMemoryFile(u.ID, m)})
}

func (a *API) handlePurgeMemoryItem(w http.ResponseWriter, r *http.Request, u store.User) {
	id, ok := memoryPathID(r, "id")
	if !ok {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.PurgeMemory(u.ID, id); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleMemoryVersions(w http.ResponseWriter, r *http.Request, u store.User) {
	id, ok := memoryPathID(r, "id")
	if !ok {
		writeErr(w, 400, "参数错误")
		return
	}
	versions, err := a.st.MemoryVersions(u.ID, id)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"versions": versions})
}

func (a *API) handleRestoreMemoryVersion(w http.ResponseWriter, r *http.Request, u store.User) {
	id, ok := memoryPathID(r, "id")
	versionID, vok := memoryPathID(r, "version_id")
	if !ok || !vok {
		writeErr(w, 400, "参数错误")
		return
	}
	m, err := a.st.RestoreMemoryVersion(u.ID, id, versionID)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"item": a.enrichMemoryFile(u.ID, m)})
}

func (a *API) enrichMemoryFile(userID int64, m store.Memory) store.Memory {
	if strings.TrimSpace(m.SourceFileID) == "" {
		return m
	}
	if f, err := a.st.GetFile(userID, m.SourceFileID); err == nil {
		m.SourceFileName = f.Name
	}
	return m
}
