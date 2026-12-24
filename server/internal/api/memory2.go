package api

import (
	"net/http"
	"strconv"
	"strings"

	"badseed.local/internal/store"
)

func (a *API) handleUpdateMemoryItem(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	var in struct{ Kind, Text string }
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
		writeErr(w, 400, "内容不能为空")
		return
	}
	m, err := a.st.UpdateMemory(u.ID, id, in.Kind, strings.TrimSpace(in.Text))
	if err != nil {
		writeErr(w, 404, "记忆不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"item": m})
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
		writeErr(w, 500, "合并失败")
		return
	}
	writeJSON(w, 200, map[string]any{"item": m})
}

func (a *API) handleClearMemories(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := a.st.ClearMemories(u.ID); err != nil {
		writeErr(w, 500, "清空失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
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
	items, _ := a.st.RelevantMemories(u.ID, q, 50)
	if q != "" {
		low := strings.ToLower(q)
		filtered := items[:0]
		for _, it := range items {
			if strings.Contains(strings.ToLower(it.Text), low) {
				filtered = append(filtered, it)
			}
		}
		// 若直接子串命中为空，则保留相关度召回的条目
		if len(filtered) > 0 {
			items = filtered
		}
	}
	writeJSON(w, 200, map[string]any{"items": items, "privacy": a.st.PrivacyMode(u.ID)})
}
