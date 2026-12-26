package api

import (
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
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

// handleExamQuestionBankExport 导出单个题库模板为可读 JSON 文件，方便同事之间传递或留档。
// 导出内容只包含题库本身，不带账号、内部 ID 或任何用户信息。
func (a *API) handleExamQuestionBankExport(w http.ResponseWriter, r *http.Request, u store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	b, err := a.st.GetExamQuestionBank(u.ID, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, 404, "题库模板不存在或已删除")
			return
		}
		writeErr(w, 500, "读取题库模板失败")
		return
	}
	payload := map[string]any{
		"format":           "badseed.exam-bank/v1",
		"exported_at":      time.Now().Unix(),
		"name":             b.Name,
		"subject":          b.Subject,
		"grade":            b.Grade,
		"preset":           b.Preset,
		"instructions":     b.Instructions,
		"subject_template": b.SubjectTemplate,
		"questions":        b.Questions,
		"total_score":      b.TotalScore,
		"pass_line":        b.PassLine,
		"excellent_line":   b.ExcellentLine,
		"grade_bands":      b.GradeBands,
	}
	w.Header().Set("Content-Disposition", `attachment; filename="badseed-exam-bank.json"`)
	writeJSON(w, 200, payload)
}

// handleExamQuestionBankImport 导入题库模板 JSON；导入后归属当前账号，可自由改删。
func (a *API) handleExamQuestionBankImport(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Format          string                `json:"format"`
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
	if err := readJSONChecked(w, r, &in, 512<<10); err != nil {
		writeErr(w, 400, "导入文件不是有效的题库 JSON，或文件过大")
		return
	}
	if strings.TrimSpace(in.Format) != "badseed.exam-bank/v1" {
		writeErr(w, 400, "不支持的题库文件格式：请选择由 Badseed 导出的题库 JSON")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "导入的题库"
	}
	if utf8.RuneCountInString(name) > 60 {
		writeErr(w, 400, "题库模板名称请控制在 60 个字以内")
		return
	}
	q, err := normalizeExamQuestions(in.Questions)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if existing, _ := a.st.ListExamQuestionBanks(u.ID, 100); len(existing) > 0 {
		for _, b := range existing {
			if b.Name == name {
				suffix := "（导入）"
				if utf8.RuneCountInString(name)+utf8.RuneCountInString(suffix) > 60 {
					name = string([]rune(name)[:60-utf8.RuneCountInString(suffix)]) + suffix
				} else {
					name += suffix
				}
				break
			}
		}
	}
	pass, excellent, bands, _, template := sanitizeExamSettings(in.PassLine, in.ExcellentLine, in.GradeBands, 30, in.SubjectTemplate)
	b, err := a.st.CreateExamQuestionBank(store.ExamQuestionBank{
		UserID: u.ID, Name: name, Subject: strings.TrimSpace(in.Subject), Grade: strings.TrimSpace(in.Grade),
		Preset: normalizeExamPreset(in.Preset), Instructions: strings.TrimSpace(in.Instructions),
		SubjectTemplate: template, Questions: q, TotalScore: examTotal(q),
		PassLine: pass, ExcellentLine: excellent, GradeBands: bands,
	})
	if err != nil {
		writeErr(w, 500, "导入题库模板失败")
		return
	}
	writeJSON(w, 200, map[string]any{"template": b})
}

type examTrendPoint struct {
	BatchID       string  `json:"batch_id"`
	Title         string  `json:"title"`
	Subject       string  `json:"subject"`
	Grade         string  `json:"grade"`
	ClassName     string  `json:"class_name"`
	CreatedAt     int64   `json:"created_at"`
	PaperCount    int     `json:"paper_count"`
	ValidCount    int     `json:"valid_count"`
	AvgRate       float64 `json:"avg_rate"`
	PassRate      float64 `json:"pass_rate"`
	ExcellentRate float64 `json:"excellent_rate"`
	TotalScore    float64 `json:"total_score"`
	PassLine      float64 `json:"pass_line"`
	ExcellentLine float64 `json:"excellent_line"`
}

// handleExamTrends 按学科/班级聚合跨考试的平均得分率、及格率与优秀率，供教师看长期走势。
func (a *API) handleExamTrends(w http.ResponseWriter, r *http.Request, u store.User) {
	q := r.URL.Query()
	subjectFilter := strings.TrimSpace(q.Get("subject"))
	classFilter := strings.TrimSpace(q.Get("class_name"))
	limit := 20
	if raw := q.Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 50 {
			limit = n
		}
	}
	batches, err := a.st.ListExamBatches(u.ID, 100)
	if err != nil {
		writeErr(w, 500, "读取考试批次失败")
		return
	}
	// 选项列表来自全部批次，保证筛选后仍能切回其它学科/班级。
	subjects, classes := map[string]bool{}, map[string]bool{}
	for _, b := range batches {
		if v := strings.TrimSpace(b.Subject); v != "" {
			subjects[v] = true
		}
		if v := strings.TrimSpace(b.ClassName); v != "" {
			classes[v] = true
		}
	}
	points := []examTrendPoint{}
	for _, b := range batches {
		if subjectFilter != "" && strings.TrimSpace(b.Subject) != subjectFilter {
			continue
		}
		if classFilter != "" && strings.TrimSpace(b.ClassName) != classFilter {
			continue
		}
		papers, err := a.st.ListExamPapers(u.ID, b.ID)
		if err != nil {
			continue
		}
		total := b.TotalScore
		if total <= 0 {
			total = examTotal(b.Questions)
		}
		if total <= 0 {
			continue
		}
		passLine, excellentLine := b.PassLine, b.ExcellentLine
		if passLine <= 0 {
			passLine = 60
		}
		if excellentLine <= 0 {
			excellentLine = 85
		}
		var valid int
		var sumRate, passN, excellentN float64
		for _, p := range papers {
			if !isCountablePaper(p) {
				continue
			}
			rate := p.TotalScore / total * 100
			valid++
			sumRate += rate
			if rate >= passLine {
				passN++
			}
			if rate >= excellentLine {
				excellentN++
			}
		}
		if valid == 0 {
			continue
		}
		pt := examTrendPoint{
			BatchID: b.ID, Title: b.Title, Subject: b.Subject, Grade: b.Grade, ClassName: b.ClassName,
			CreatedAt: b.CreatedAt, PaperCount: len(papers), ValidCount: valid, TotalScore: total,
			PassLine: passLine, ExcellentLine: excellentLine,
			AvgRate: round1(sumRate / float64(valid)), PassRate: round1(passN / float64(valid) * 100), ExcellentRate: round1(excellentN / float64(valid) * 100),
		}
		points = append(points, pt)
	}
	// 按考试创建时间正序，趋势从左到右。
	sort.SliceStable(points, func(i, j int) bool {
		if points[i].CreatedAt == points[j].CreatedAt {
			return points[i].BatchID < points[j].BatchID
		}
		return points[i].CreatedAt < points[j].CreatedAt
	})
	if len(points) > limit {
		points = points[len(points)-limit:]
	}
	trend := "none"
	delta := 0.0
	if len(points) >= 2 {
		delta = round1(points[len(points)-1].AvgRate - points[0].AvgRate)
		if delta > 1.5 {
			trend = "up"
		} else if delta < -1.5 {
			trend = "down"
		} else {
			trend = "flat"
		}
	}
	var overall float64
	if len(points) > 0 {
		sum := 0.0
		for _, p := range points {
			sum += p.AvgRate
		}
		overall = round1(sum / float64(len(points)))
	}
	writeJSON(w, 200, map[string]any{
		"points":           points,
		"trend":            trend,
		"delta_rate":       delta,
		"overall_avg_rate": overall,
		"subjects":         sortedKeys(subjects),
		"classes":          sortedKeys(classes),
	})
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
