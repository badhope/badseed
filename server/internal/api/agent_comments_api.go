package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"badseed.local/internal/store"
)

func (a *API) handleAgentTaskCommentsList(w http.ResponseWriter, r *http.Request, u store.User) {
	task, err := a.st.GetAgentTask(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	comments, err := a.st.ListDiffComments(u.ID, task.ID, strings.TrimSpace(r.URL.Query().Get("path")))
	if err != nil {
		writeErr(w, 500, "读取审查意见失败")
		return
	}
	writeJSON(w, 200, map[string]any{"comments": comments})
}

func (a *API) handleAgentTaskCommentCreate(w http.ResponseWriter, r *http.Request, u store.User) {
	task, err := a.st.GetAgentTask(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	var in struct {
		Path string `json:"path"`
		Side string `json:"side"`
		Line int    `json:"line"`
		Body string `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.Path = strings.TrimSpace(in.Path)
	in.Body = strings.TrimSpace(in.Body)
	in.Side = strings.ToLower(strings.TrimSpace(in.Side))
	if in.Side == "" {
		in.Side = "new"
	}
	if in.Path == "" || len(in.Path) > 500 || strings.HasPrefix(in.Path, "/") || strings.Contains(in.Path, "..") {
		writeErr(w, 400, "文件路径无效")
		return
	}
	if in.Side != "new" && in.Side != "old" {
		writeErr(w, 400, "side 只能是 new 或 old")
		return
	}
	if in.Line < 1 {
		writeErr(w, 400, "行号必须从 1 开始")
		return
	}
	if in.Body == "" || utf8.RuneCountInString(in.Body) > 2000 {
		writeErr(w, 400, "评论内容不能为空，且不能超过 2000 字")
		return
	}
	c, err := a.st.CreateDiffComment(u.ID, task.ID, in.Path, in.Side, in.Line, in.Body)
	if err != nil {
		writeErr(w, 500, "添加审查意见失败")
		return
	}
	writeJSON(w, 200, map[string]any{"comment": c})
}

func (a *API) handleAgentTaskCommentUpdate(w http.ResponseWriter, r *http.Request, u store.User) {
	task, err := a.st.GetAgentTask(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	cid, err := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	if err != nil || cid <= 0 {
		writeErr(w, 400, "审查意见编号无效")
		return
	}
	var in struct {
		Body     *string `json:"body"`
		Resolved *bool   `json:"resolved"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if in.Body == nil && in.Resolved == nil {
		writeErr(w, 400, "请至少修改 body 或 resolved 之一")
		return
	}
	if in.Body != nil {
		b := strings.TrimSpace(*in.Body)
		if b == "" || utf8.RuneCountInString(b) > 2000 {
			writeErr(w, 400, "评论内容不能为空，且不能超过 2000 字")
			return
		}
		in.Body = &b
	}
	c, err := a.st.UpdateDiffComment(u.ID, task.ID, cid, in.Body, in.Resolved)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"comment": c})
}

func (a *API) handleAgentTaskCommentDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	task, err := a.st.GetAgentTask(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	cid, err := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	if err != nil || cid <= 0 {
		writeErr(w, 400, "审查意见编号无效")
		return
	}
	if err := a.st.DeleteDiffComment(u.ID, task.ID, cid); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
