package api

import (
	"net/http"
	"strings"

	"badseed.local/internal/router"
	"badseed.local/internal/store"
)

// handleIntent 暴露意图识别结果，便于前端预判、CLI/SDK 与自动化流程复用同一套规则。
func (a *API) handleIntent(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Text          string   `json:"text"`
		HasImages     bool     `json:"has_images"`
		HasFiles      bool     `json:"has_files"`
		Web           bool     `json:"web"`
		UseFiles      bool     `json:"use_files"`
		WebExplicit   bool     `json:"web_explicit"`
		FilesExplicit bool     `json:"use_files_explicit"`
		ForceIntent   string   `json:"force_intent"`
		SessionID     string   `json:"session_id"`
		FileNames     []string `json:"file_names"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		writeErr(w, 400, "text 不能为空")
		return
	}
	var hist []store.Message
	if in.SessionID != "" {
		if sess, err := a.st.GetSession(u.ID, in.SessionID); err == nil {
			hist, _ = a.st.ListMessages(u.ID, sess.ID)
		}
	}
	res := a.analyzeIntent(r.Context(), u, text, router.IntentOptions{
		HasImages: in.HasImages, HasFiles: in.HasFiles, WebOn: in.Web, FilesOn: in.UseFiles,
		WebExplicit: in.WebExplicit, FilesExplicit: in.FilesExplicit, Force: in.ForceIntent,
		FileNames: in.FileNames,
	}, hist)
	writeJSON(w, 200, res)
}
