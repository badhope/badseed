package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"badseed.local/internal/store"
)

// handleExamQuestionBanks 列出/保存教师个人题库模板。模板只属于创建者本人，不跨账号共享。
func (a *API) handleExamQuestionBanks(w http.ResponseWriter, r *http.Request, u store.User) {
	switch r.Method {
	case http.MethodGet:
		list, err := a.st.ListExamQuestionBanks(u.ID, 50)
		if err != nil {
			writeErr(w, 500, "读取题库模板失败")
			return
		}
		writeJSON(w, 200, map[string]any{"templates": list})
	case http.MethodPost:
		var in struct {
			Name            string                `json:"name"`
			Subject         string                `json:"subject"`
			Grade           string                `json:"grade"`
			Preset          string                `json:"preset"`
			Instructions    string                `json:"instructions"`
			SubjectTemplate string                `json:"subject_template"`
			Questions       []store.ExamQuestion  `json:"questions"`
			PassLine        float64               `json:"pass_line"`
			ExcellentLine   float64               `json:"excellent_line"`
			GradeBands      []store.ExamGradeBand `json:"grade_bands"`
		}
		if err := readJSON(r, &in); err != nil {
			writeErr(w, 400, "参数错误")
			return
		}
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" {
			writeErr(w, 400, "给题库模板起个名字，方便下次找到")
			return
		}
		if utf8.RuneCountInString(in.Name) > 60 {
			writeErr(w, 400, "题库模板名称请控制在 60 个字以内")
			return
		}
		q, err := normalizeExamQuestions(in.Questions)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		pass, excellent, bands, _, template := sanitizeExamSettings(in.PassLine, in.ExcellentLine, in.GradeBands, 30, in.SubjectTemplate)
		b, err := a.st.CreateExamQuestionBank(store.ExamQuestionBank{
			UserID: u.ID, Name: in.Name, Subject: strings.TrimSpace(in.Subject), Grade: strings.TrimSpace(in.Grade),
			Preset: normalizeExamPreset(in.Preset), Instructions: strings.TrimSpace(in.Instructions),
			SubjectTemplate: template, Questions: q, TotalScore: examTotal(q),
			PassLine: pass, ExcellentLine: excellent, GradeBands: bands,
		})
		if err != nil {
			writeErr(w, 500, "保存题库模板失败")
			return
		}
		writeJSON(w, 200, map[string]any{"template": b})
	default:
		writeErr(w, 405, "不支持的请求方法")
	}
}

func (a *API) handleExamQuestionBankDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, 400, "缺少题库模板编号")
		return
	}
	if err := a.st.DeleteExamQuestionBank(u.ID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, 404, "题库模板不存在或已删除")
			return
		}
		writeErr(w, 500, "删除题库模板失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
