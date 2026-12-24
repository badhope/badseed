package api

import (
	"net/http"
	"strconv"

	"badseed.local/internal/store"
)

func (a *API) handleMemoryConfirmPref(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Confirm bool   `json:"confirm"`
		Mode    string `json:"mode"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	v := "0"
	if in.Confirm {
		v = "1"
	}
	if in.Mode == "0" || in.Mode == "1" || in.Mode == "2" {
		v = in.Mode
	}
	if err := a.st.SetPref(u.ID, "mem_confirm", v); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "confirm": v == "1", "mode": v})
}

func (a *API) handleAcceptMemoryCandidate(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	c, err := a.st.GetMemoryCandidate(u.ID, id)
	if err != nil {
		writeErr(w, 404, "候选不存在")
		return
	}
	if _, err := a.st.AddMemory(u.ID, c.Kind, c.Text, "auto"); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	_ = a.st.DeleteMemoryCandidate(u.ID, id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleDeleteMemoryCandidate(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	_ = a.st.DeleteMemoryCandidate(u.ID, id)
	writeJSON(w, 200, map[string]any{"ok": true})
}
