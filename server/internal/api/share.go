package api

import (
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/store"
)

// ---------- 分享对话（公开只读，可撤销） ----------

func (a *API) handleCreateShare(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	if _, err := a.st.GetSession(u.ID, id); err != nil {
		writeErr(w, 404, "会话不存在")
		return
	}
	var in struct {
		TTLHours int    `json:"ttl_hours"`
		Password string `json:"password"`
	}
	_ = readJSON(r, &in)
	if len(in.Password) > 64 {
		writeErr(w, 400, "密码太长")
		return
	}
	sh, err := a.st.CreateShare(u.ID, id, in.TTLHours, strings.TrimSpace(in.Password))
	if err != nil {
		writeErr(w, 500, "创建分享失败")
		return
	}
	writeJSON(w, 200, map[string]any{"share": map[string]any{"id": sh.ID, "path": "/s/" + sh.ID, "expires_at": sh.ExpiresAt, "has_password": sh.Password != ""}})
}

func (a *API) handleRevokeShare(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := a.st.RevokeShare(u.ID, r.PathValue("id")); err != nil {
		writeErr(w, 500, "撤销失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleGetShare(w http.ResponseWriter, r *http.Request) {
	if a.siteMaintenance() {
		writeErr(w, 503, "系统维护中，请稍后再试")
		return
	}
	if !limiter.allow("share:"+clientIP(r), 120, time.Minute) {
		rateLimited(w, "访问太频繁，请稍后再试")
		return
	}

	sh, err := a.st.GetShare(r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	if sh.Password != "" {
		pwd := strings.TrimSpace(r.URL.Query().Get("pwd"))
		if pwd == "" {
			pwd = strings.TrimSpace(r.Header.Get("X-Share-Password"))
		}
		if subtle.ConstantTimeCompare([]byte(store.HashSharePassword(pwd)), []byte(sh.Password)) != 1 {
			writeJSON(w, 401, map[string]any{"error": "该分享需要访问密码", "need_password": true})
			return
		}
	}
	sess, err := a.st.GetSession(sh.UserID, sh.SessionID)
	if err != nil {
		writeErr(w, 404, "会话不存在")
		return
	}
	msgs, _ := a.st.MessagesBySessionPublic(sh.SessionID)
	// 分享页不暴露内部 id / 用户
	type pubMsg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
		Model   string `json:"model,omitempty"`
	}
	out := make([]pubMsg, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, pubMsg{Role: m.Role, Content: m.Content, Model: m.Model})
	}
	writeJSON(w, 200, map[string]any{"title": sess.Title, "messages": out, "created_at": sh.CreatedAt, "model": sess.ModelID})
}

// ---------- 快捷指令库 ----------

func (a *API) handleListCommands(w http.ResponseWriter, r *http.Request, u store.User) {
	cmds, _ := a.st.ListCommands(u.ID)
	writeJSON(w, 200, map[string]any{"commands": cmds})
}

func (a *API) handleAddCommand(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Example string `json:"example"`
		Enabled *bool  `json:"enabled"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Content = strings.TrimSpace(in.Content)
	in.Example = strings.TrimSpace(in.Example)
	if in.Title == "" || in.Content == "" {
		writeErr(w, 400, "名称和内容都不能为空")
		return
	}
	if len([]rune(in.Title)) > 20 {
		writeErr(w, 400, "名称最多 20 个字")
		return
	}
	if len([]rune(in.Content)) > 2000 {
		writeErr(w, 400, "内容最多 2000 个字")
		return
	}
	if len([]rune(in.Example)) > 200 {
		writeErr(w, 400, "示例最多 200 个字")
		return
	}
	enabled := true
	if in.Enabled != nil { enabled = *in.Enabled }
	c, err := a.st.AddCommand(u.ID, in.Title, in.Content, in.Example, enabled)
	if err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"command": c})
}

func (a *API) handleUpdateCommand(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if id <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	var in struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Example string `json:"example"`
		Enabled *bool  `json:"enabled"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Content = strings.TrimSpace(in.Content)
	in.Example = strings.TrimSpace(in.Example)
	if in.Title == "" || in.Content == "" {
		writeErr(w, 400, "名称和内容都不能为空")
		return
	}
	if len([]rune(in.Title)) > 20 {
		writeErr(w, 400, "名称最多 20 个字")
		return
	}
	if len([]rune(in.Content)) > 2000 {
		writeErr(w, 400, "内容最多 2000 个字")
		return
	}
	if len([]rune(in.Example)) > 200 {
		writeErr(w, 400, "示例最多 200 个字")
		return
	}
	enabled := true
	if in.Enabled != nil { enabled = *in.Enabled }
	if err := a.st.UpdateCommand(u.ID, id, in.Title, in.Content, in.Example, enabled); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleDeleteCommand(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	_ = a.st.DeleteCommand(u.ID, id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleReorderCommands(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct { IDs []int64 `json:"ids"` }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if len(in.IDs) > 500 {
		writeErr(w, 400, "指令数量过多")
		return
	}
	if err := a.st.ReorderCommands(u.ID, in.IDs); err != nil {
		writeErr(w, 500, "保存排序失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleGetSessionShare 返回某会话当前有效的分享（前端打开会话时回显复制/撤销入口）。
func (a *API) handleGetSessionShare(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	if _, err := a.st.GetSession(u.ID, id); err != nil {
		writeErr(w, 404, "会话不存在")
		return
	}
	sh, err := a.st.GetActiveShare(u.ID, id)
	if err != nil {
		writeErr(w, 500, "读取分享失败")
		return
	}
	if sh == nil {
		writeJSON(w, 200, map[string]any{"share": nil})
		return
	}
	writeJSON(w, 200, map[string]any{"share": map[string]any{"id": sh.ID, "path": "/s/" + sh.ID, "expires_at": sh.ExpiresAt, "has_password": sh.Password != ""}})
}
