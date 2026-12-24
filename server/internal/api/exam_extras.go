package api

import (
	"bytes"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"badseed.local/internal/store"
)

func safeExamFileName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		s = "考试"
	}
	return strings.NewReplacer("/", "_", "\\", "_", "\n", " ", "\r", " ", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_").Replace(s)
}

func examShareInfo(sh *store.ExamShare) map[string]any {
	if sh == nil {
		return nil
	}
	return map[string]any{"id": sh.ID, "path": "/exam-share/" + sh.ID, "expires_at": sh.ExpiresAt, "created_at": sh.CreatedAt}
}

// handleExamBatchSave 把成绩分析工作簿、班级报告、讲评讲义沉淀到「我的文件 / 笔记」。
func (a *API) handleExamBatchSave(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	var in struct {
		Kind string `json:"kind"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	papers, _ := a.st.ListExamPapers(u.ID, b.ID)
	rep := buildExamReport(b, papers)
	title := safeExamFileName(b.Title)
	switch kind {
	case "xlsx":
		watermark := "Badseed 阅卷导出"
		if b.Watermark {
			watermark += " · " + timeNowLabel() + " · " + u.Email
		}
		var buf bytes.Buffer
		if err := writeExamXLSX(&buf, b, papers, rep, watermark); err != nil {
			writeErr(w, 500, "生成 Excel 失败")
			return
		}
		f, err := a.saveUserFile(u, title+"-成绩分析工作簿.xlsx", "", buf.Bytes())
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		_ = a.st.UpdateFileMeta(u.ID, f.ID, "改试卷助手", "改试卷助手/"+safeFolderName(b.Title))
		writeJSON(w, 200, map[string]any{"ok": true, "kind": kind, "file": f})
	case "report":
		md := buildExamReportMarkdown(b, rep)
		note, err := a.st.AddNote(u.ID, "《"+strings.TrimSpace(b.Title)+"》班级分析报告", md, "", 0)
		if err != nil {
			writeErr(w, 500, "保存笔记失败")
			return
		}
		f, ferr := a.saveUserFile(u, title+"-班级分析报告.md", "", []byte(md))
		if ferr == nil {
			_ = a.st.UpdateFileMeta(u.ID, f.ID, "改试卷助手", "改试卷助手/"+safeFolderName(b.Title))
		}
		resp := map[string]any{"ok": true, "kind": kind, "note": note}
		if ferr == nil {
			resp["file"] = f
		}
		writeJSON(w, 200, resp)
	case "mistakes":
		md := buildExamMistakesMarkdown(b, papers)
		note, err := a.st.AddNote(u.ID, "《"+strings.TrimSpace(b.Title)+"》错题集", md, "", 0)
		if err != nil {
			writeErr(w, 500, "保存错题集失败")
			return
		}
		f, ferr := a.saveUserFile(u, title+"-错题集.md", "", []byte(md))
		if ferr == nil {
			_ = a.st.UpdateFileMeta(u.ID, f.ID, "改试卷助手", "改试卷助手/"+safeFolderName(b.Title))
		}
		resp := map[string]any{"ok": true, "kind": kind, "note": note}
		if ferr == nil {
			resp["file"] = f
		}
		writeJSON(w, 200, resp)
	case "handout":
		req := httptest.NewRequest("GET", "/api/specialties/exam-grader/batches/"+b.ID+"/review-handout", nil)
		req.SetPathValue("id", b.ID)
		rec := httptest.NewRecorder()
		a.handleExamReviewHandout(rec, req, u)
		if rec.Code != 200 || rec.Body.Len() == 0 {
			writeErr(w, 500, "生成讲评课讲义失败")
			return
		}
		f, err := a.saveUserFile(u, title+"-讲评课讲义.html", "", rec.Body.Bytes())
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		_ = a.st.UpdateFileMeta(u.ID, f.ID, "改试卷助手", "改试卷助手/"+safeFolderName(b.Title))
		writeJSON(w, 200, map[string]any{"ok": true, "kind": kind, "file": f})
	default:
		writeErr(w, 400, "不支持的保存类型")
	}
}

func safeFolderName(s string) string {
	s = safeExamFileName(s)
	rs := []rune(s)
	if len(rs) > 30 {
		s = string(rs[:30])
	}
	return s
}

func buildExamReportMarkdown(b store.ExamBatch, rep examReport) string {
	var sb strings.Builder
	title := strings.TrimSpace(b.Title)
	if title == "" {
		title = "本次测验"
	}
	sb.WriteString("# 《" + title + "》班级分析报告\n\n")
	meta := []string{}
	for _, v := range []string{b.Subject, b.Grade, b.ClassName} {
		if strings.TrimSpace(v) != "" {
			meta = append(meta, strings.TrimSpace(v))
		}
	}
	meta = append(meta, fmt.Sprintf("满分 %s 分", trimNum(rep.TotalScore)))
	sb.WriteString("- " + strings.Join(meta, " · ") + "\n")
	sb.WriteString(fmt.Sprintf("- 有效出分：%d 人（共 %d 份，排除特殊状态 %d 人）\n", rep.Countable, rep.TotalPapers, rep.Excluded))
	sb.WriteString(fmt.Sprintf("- 平均分：%s（%.1f%%） · 最高 %s · 最低 %s · 中位数 %s · 标准差 %s\n", trimNum(rep.Avg), examPct(rep.Avg, rep.TotalScore), trimNum(rep.Max), trimNum(rep.Min), trimNum(rep.Median), trimNum(rep.StdDev)))
	sb.WriteString(fmt.Sprintf("- 及格率：%.1f%%（≥%s%%） · 优秀率：%.1f%%（≥%s%%）\n\n", rep.PassRate, trimNum(rep.PassLine), rep.ExcellentRate, trimNum(rep.ExcellentLine)))
	if len(rep.GradeDist) > 0 {
		sb.WriteString("## 等级分布\n\n| 等级 | 人数 |\n| --- | --- |\n")
		for _, g := range rep.GradeDist {
			sb.WriteString(fmt.Sprintf("| %s | %d |\n", g.Label, g.Count))
		}
		sb.WriteString("\n")
	}
	if len(rep.Questions) > 0 {
		sb.WriteString("## 逐题得分\n\n| 题号 | 知识点 | 均分 / 满分 | 得分率 | 满分率 | 零分率 |\n| --- | --- | --- | --- | --- | --- |\n")
		for _, q := range rep.Questions {
			sb.WriteString(fmt.Sprintf("| 第%s题 | %s | %s / %s | %.1f%% | %.1f%% | %.1f%% |\n", q.No, q.Knowledge, trimNum(q.Avg), trimNum(q.MaxScore), q.Rate, q.FullRate, q.ZeroRate))
		}
		sb.WriteString("\n")
	}
	if len(rep.Knowledge) > 0 {
		sb.WriteString("## 知识点掌握\n\n| 知识点 | 题数 | 均分 / 满分 | 掌握率 |\n| --- | --- | --- | --- |\n")
		for _, k := range rep.Knowledge {
			sb.WriteString(fmt.Sprintf("| %s | %d | %s / %s | %.1f%% |\n", k.Name, k.Count, trimNum(k.Avg), trimNum(k.MaxScore), k.Rate))
		}
		sb.WriteString("\n")
	}
	if len(rep.TypicalErrors) > 0 {
		sb.WriteString("## 典型错误\n\n")
		for i, e := range rep.TypicalErrors {
			if i >= 12 {
				break
			}
			sb.WriteString(fmt.Sprintf("- 第%s题（%s）：%s", e.No, e.StudentName, strings.TrimSpace(e.Reason)))
			if strings.TrimSpace(e.Evidence) != "" {
				sb.WriteString("；依据：" + strings.TrimSpace(e.Evidence))
			}
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}
	sb.WriteString("---\n由 Badseed 改试卷助手生成\n")
	return sb.String()
}

// ---------- 家长版反馈过期链接 ----------

func (a *API) handleExamPaperShareGet(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := a.st.GetExamPaper(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "试卷不存在")
		return
	}
	sh, _ := a.st.GetActiveExamShare(u.ID, p.ID)
	writeJSON(w, 200, map[string]any{"share": examShareInfo(sh)})
}

func (a *API) handleExamPaperShareCreate(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := a.st.GetExamPaper(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "试卷不存在")
		return
	}
	if p.Status != examStatusDone || p.Result == nil {
		writeErr(w, 400, "这份试卷还没有完成批改，不能生成反馈链接")
		return
	}
	var in struct {
		TTLHours int `json:"ttl_hours"`
	}
	_ = readJSON(r, &in)
	if in.TTLHours <= 0 {
		in.TTLHours = 168
	}
	if in.TTLHours > 720 {
		in.TTLHours = 720
	}
	sh, err := a.st.CreateExamShare(u.ID, p.ID, in.TTLHours)
	if err != nil {
		writeErr(w, 500, "生成分享链接失败")
		return
	}
	writeJSON(w, 200, map[string]any{"share": examShareInfo(&sh)})
}

func (a *API) handleExamPaperShareRevoke(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := a.st.GetExamPaper(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "试卷不存在")
		return
	}
	if err := a.st.RevokeExamShares(u.ID, p.ID); err != nil {
		writeErr(w, 500, "撤销链接失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleExamSharePage 是公开只读的家长版反馈页：不含原卷图片、其他学生或内部 ID。
func (a *API) handleExamSharePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
	if a.siteMaintenance() {
		w.WriteHeader(503)
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>系统维护中</title><p style="font-family:sans-serif;padding:32px">系统维护中，请稍后再试。</p>`))
		return
	}
	if !limiter.allow("exam-share:"+clientIP(r), 120, time.Minute) {
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>访问太频繁</title><p style="font-family:sans-serif;padding:32px">访问太频繁，请稍后再试。</p>`))
		return
	}
	sh, err := a.st.GetExamShare(r.PathValue("id"))
	if err != nil {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>链接已失效</title><div style="font-family:-apple-system,BlinkMacSystemFont,'PingFang SC','Microsoft YaHei',sans-serif;max-width:520px;margin:18vh auto;padding:24px;text-align:center"><h1 style="font-size:20px">这个反馈链接已失效</h1><p style="color:#666">链接可能已过期或被老师撤销，请联系任课老师重新获取。</p></div>`))
		return
	}
	p, err := a.st.GetExamPaper(sh.UserID, sh.PaperID)
	if err != nil || p.Result == nil {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>反馈不存在</title><p style="font-family:sans-serif;padding:32px">反馈记录不存在。</p>`))
		return
	}
	b, err := a.st.GetExamBatch(sh.UserID, p.BatchID)
	if err != nil {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>反馈不存在</title><p style="font-family:sans-serif;padding:32px">反馈记录不存在。</p>`))
		return
	}
	_, _ = w.Write([]byte(renderExamShareHTML(b, p, sh.ExpiresAt)))
}

func renderExamShareHTML(b store.ExamBatch, p store.ExamPaper, expiresAt int64) string {
	esc := html.EscapeString
	r := p.Result
	title := strings.TrimSpace(b.Title)
	if title == "" {
		title = "本次测验"
	}
	student := strings.TrimSpace(p.StudentName)
	if b.Anonymous || student == "" {
		student = "匿名考生"
	}
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex,nofollow"><title>`)
	sb.WriteString(esc(title))
	sb.WriteString(` · 成绩反馈</title><style>
*{box-sizing:border-box}body{margin:0;background:#f4f3ef;color:#1b1a18;font-family:-apple-system,BlinkMacSystemFont,"PingFang SC","Microsoft YaHei","Noto Sans CJK SC",sans-serif;font-size:15px;line-height:1.65}
.wrap{max-width:720px;margin:0 auto;padding:22px 14px 48px}
.sheet{background:#fff;border:1px solid #e6e2da;border-radius:16px;padding:24px 22px;box-shadow:0 10px 30px rgba(35,26,18,.06)}
.kicker{font-size:12px;letter-spacing:.08em;color:#9a4d32;font-weight:700}
h1{margin:6px 0 2px;font-size:23px;line-height:1.3}h2{font-size:15px;margin:22px 0 8px;padding-left:9px;border-left:3px solid #9a4d32}
.meta{color:#6d685f;font-size:13px}.score{display:flex;align-items:baseline;gap:8px;margin:16px 0 4px}.score b{font-size:40px;line-height:1;color:#9a4d32}.score span{color:#7a746b}
.chips{display:flex;flex-wrap:wrap;gap:8px;margin:10px 0 0}.chip{font-size:12px;padding:4px 9px;border-radius:999px;background:#f7f3ed;border:1px solid #eadfd4;color:#5c4a3c}
.box{margin-top:14px;padding:12px 14px;border-radius:10px;background:#faf8f4;border:1px solid #eee6dc}.box b{display:block;font-size:12px;color:#7a6a5a;margin-bottom:4px}
ul{margin:0;padding-left:19px}li{margin:4px 0}
.q{display:flex;justify-content:space-between;gap:12px;padding:10px 0;border-bottom:1px dashed #e8e2d8}.q:last-child{border-bottom:0}.q-no{font-weight:600;white-space:nowrap}.q-score{font-weight:700;color:#9a4d32;white-space:nowrap}.q-reason{font-size:13px;color:#5d584f;margin-top:2px}
.foot{margin-top:20px;padding-top:14px;border-top:1px solid #eee7dd;color:#8a8378;font-size:12px;display:flex;flex-wrap:wrap;justify-content:space-between;gap:8px}
button{border:0;border-radius:10px;background:#9a4d32;color:#fff;padding:10px 16px;font-size:14px;font-weight:600;cursor:pointer;margin-top:16px}
@media print{body{background:#fff}.wrap{padding:0;max-width:none}.sheet{border:0;box-shadow:none;padding:0}button{display:none}}
</style></head><body><div class="wrap"><div class="sheet"><div class="kicker">成绩反馈 · 家长版</div><h1>`)
	sb.WriteString(esc(title))
	sb.WriteString(`</h1><div class="meta">`)
	bits := []string{esc(student) + " 同学"}
	for _, v := range []string{b.Subject, b.Grade, b.ClassName} {
		if strings.TrimSpace(v) != "" {
			bits = append(bits, esc(v))
		}
	}
	sb.WriteString(strings.Join(bits, " · "))
	sb.WriteString(`</div>`)
	status := ""
	switch r.SpecialStatus {
	case "absent":
		status = "缺考"
	case "deferred":
		status = "缓考"
	case "invalid":
		status = "成绩无效"
	}
	sb.WriteString(fmt.Sprintf(`<div class="score"><b>%s</b><span>/ %s 分</span></div><div class="chips">`, trimNum(r.TotalScore), trimNum(b.TotalScore)))
	if r.Grade != "" {
		sb.WriteString(`<span class="chip">等级 ` + esc(r.Grade) + `</span>`)
	}
	if b.TotalScore > 0 {
		sb.WriteString(fmt.Sprintf(`<span class="chip">得分率 %.1f%%</span>`, r.TotalScore/b.TotalScore*100))
	}
	if status != "" {
		sb.WriteString(`<span class="chip">` + esc(status) + `</span>`)
	}
	if r.Reviewed {
		sb.WriteString(`<span class="chip">老师已复核</span>`)
	}
	sb.WriteString(`</div>`)
	if len(r.Strengths) > 0 {
		sb.WriteString(`<h2>做得好的地方</h2><div class="box"><ul>`)
		for _, x := range r.Strengths {
			sb.WriteString(`<li>` + esc(x) + `</li>`)
		}
		sb.WriteString(`</ul></div>`)
	}
	if len(r.Improvements) > 0 {
		sb.WriteString(`<h2>下一步建议</h2><div class="box"><ul>`)
		for _, x := range r.Improvements {
			sb.WriteString(`<li>` + esc(x) + `</li>`)
		}
		sb.WriteString(`</ul></div>`)
	}
	if strings.TrimSpace(r.Feedback) != "" {
		sb.WriteString(`<h2>老师评语</h2><div class="box"><b>整体评语</b><div>` + esc(r.Feedback) + `</div></div>`)
	}
	if strings.TrimSpace(r.TeacherNote) != "" {
		sb.WriteString(`<h2>老师备注</h2><div class="box">` + esc(r.TeacherNote) + `</div>`)
	}
	if len(r.Items) > 0 {
		sb.WriteString(`<h2>逐题情况</h2><div class="box">`)
		for _, it := range r.Items {
			sb.WriteString(`<div class="q"><div><div class="q-no">第 ` + esc(it.No) + ` 题</div>`)
			if strings.TrimSpace(it.Reason) != "" {
				sb.WriteString(`<div class="q-reason">` + esc(it.Reason) + `</div>`)
			}
			sb.WriteString(`</div><div class="q-score">` + trimNum(it.Score) + ` / ` + trimNum(it.MaxScore) + `</div></div>`)
		}
		sb.WriteString(`</div>`)
	}
	sb.WriteString(`<button onclick="window.print()">打印 / 存为 PDF</button><div class="foot"><span>此页面为只读反馈，不含原卷图片与其他同学信息</span><span>有效期至 `)
	sb.WriteString(esc(time.Unix(expiresAt, 0).Format("2006-01-02 15:04")))
	sb.WriteString(`</span></div></div></div></body></html>`)
	return sb.String()
}

// ---------- 错题回流：错题集与个人错题本 ----------

type examMistakeStat struct {
	No        string
	Title     string
	Knowledge string
	Type      string
	MaxScore  float64
	Attempted int
	Wrong     int
	Samples   []string
	Reasons   []string
}

func buildExamMistakeStats(b store.ExamBatch, papers []store.ExamPaper) []examMistakeStat {
	qByID := map[string]store.ExamQuestion{}
	for _, q := range b.Questions {
		qByID[q.ID] = q
	}
	stats := map[string]*examMistakeStat{}
	order := []string{}
	for _, q := range b.Questions {
		stats[q.ID] = &examMistakeStat{No: q.No, Title: q.Title, Knowledge: q.Knowledge, Type: q.Type, MaxScore: q.MaxScore}
		order = append(order, q.ID)
	}
	for _, p := range papers {
		if p.Status != examStatusDone || p.Result == nil || strings.TrimSpace(p.Result.SpecialStatus) != "" {
			continue
		}
		for _, it := range p.Result.Items {
			st := stats[it.QuestionID]
			if st == nil {
				continue
			}
			st.Attempted++
			if it.Score >= it.MaxScore-0.01 {
				continue
			}
			st.Wrong++
			if it.MaxScore > 0 && it.MaxScore != st.MaxScore {
				st.MaxScore = it.MaxScore
			}
			ans := strings.TrimSpace(it.StudentAnswer)
			if ans == "" {
				ans = "未作答或未识别"
			}
			if r := []rune(ans); len(r) > 48 {
				ans = string(r[:48]) + "…"
			}
			if ans != "" && len(st.Samples) < 4 && !containsExamString(st.Samples, ans) {
				st.Samples = append(st.Samples, ans)
			}
			reason := strings.TrimSpace(it.Reason)
			if r := []rune(reason); len(r) > 80 {
				reason = string(r[:80]) + "…"
			}
			if reason != "" && len(st.Reasons) < 3 && !containsExamString(st.Reasons, reason) {
				st.Reasons = append(st.Reasons, reason)
			}
		}
	}
	out := []examMistakeStat{}
	for _, id := range order {
		if st := stats[id]; st != nil && st.Attempted > 0 && st.Wrong > 0 {
			out = append(out, *st)
		}
	}
	return out
}

func containsExamString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// buildExamMistakesMarkdown 生成班级层面的错题集：按错误率排序，含典型错答与常见问题。
func buildExamMistakesMarkdown(b store.ExamBatch, papers []store.ExamPaper) string {
	title := strings.TrimSpace(b.Title)
	if title == "" {
		title = "本次测验"
	}
	stats := buildExamMistakeStats(b, papers)
	studentWrong := 0
	studentTotal := 0
	for _, p := range papers {
		if p.Status != examStatusDone || p.Result == nil || strings.TrimSpace(p.Result.SpecialStatus) != "" {
			continue
		}
		studentTotal++
		if examPaperWrongNumbers(p.Result) != "" {
			studentWrong++
		}
	}
	var sb strings.Builder
	sb.WriteString("# 《" + title + "》错题集\n\n")
	meta := []string{}
	for _, v := range []string{b.Subject, b.Grade, b.ClassName} {
		if strings.TrimSpace(v) != "" {
			meta = append(meta, strings.TrimSpace(v))
		}
	}
	if len(meta) > 0 {
		sb.WriteString("- " + strings.Join(meta, " · ") + "\n")
	}
	sb.WriteString(fmt.Sprintf("- 参与统计：%d 名学生；错题覆盖 %d 道题；涉及 %d 名学生\n", studentTotal, len(stats), studentWrong))
	if len(stats) == 0 {
		sb.WriteString("\n本次没有错题，全部学生均已拿到满分。\n")
		return sb.String()
	}
	sb.WriteString("\n## 高频错题（按错误率排序）\n\n")
	for i := 1; i < len(stats); i++ {
		for j := i; j > 0 && stats[j].Wrong*stats[j-1].Attempted > stats[j-1].Wrong*stats[j].Attempted; j-- {
			stats[j], stats[j-1] = stats[j-1], stats[j]
		}
	}
	for _, st := range stats {
		rate := float64(st.Wrong) * 100 / float64(st.Attempted)
		kn := st.Knowledge
		if kn == "" {
			kn = "未标注"
		}
		titleText := strings.TrimSpace(st.Title)
		if titleText != "" {
			titleText = " · " + titleText
		}
		sb.WriteString(fmt.Sprintf("### 第%s题%s（满分 %s）｜错误率 %.1f%%（%d/%d）｜知识点：%s\n\n", st.No, titleText, trimNum(st.MaxScore), rate, st.Wrong, st.Attempted, kn))
		if len(st.Samples) > 0 {
			sb.WriteString("- 典型错答：" + strings.Join(st.Samples, "；") + "\n")
		}
		if len(st.Reasons) > 0 {
			sb.WriteString("- 常见问题：" + strings.Join(st.Reasons, "；") + "\n")
		}
		sb.WriteString("\n")
	}
	sb.WriteString("## 学生错题清单\n\n| 学生 | 错题 | 总分 |\n| --- | --- | --- |\n")
	for i, p := range papers {
		if p.Status != examStatusDone || p.Result == nil {
			continue
		}
		v := examPaperView(b, p, i)
		name := strings.TrimSpace(v.StudentName)
		if name == "" {
			name = "未命名"
		}
		wrong := examPaperWrongNumbers(p.Result)
		if wrong == "" {
			wrong = "无"
		}
		sb.WriteString(fmt.Sprintf("| %s | %s | %s |\n", name, wrong, trimNum(p.TotalScore)))
	}
	sb.WriteString("\n## 复习建议\n\n")
	top := stats[:minInt(3, len(stats))]
	for idx, st := range top {
		kn := st.Knowledge
		if kn == "" {
			kn = "第" + st.No + "题"
		}
		sb.WriteString(fmt.Sprintf("%d. 优先回炉「%s」相关题型（第%s题错误率 %.0f%%），先讲典型错因，再安排同类变式练习。\n", idx+1, kn, st.No, float64(st.Wrong)*100/float64(st.Attempted)))
	}
	return sb.String()
}

func examPaperWrongNumbers(res *store.ExamResult) string {
	if res == nil {
		return ""
	}
	nos := []string{}
	for _, it := range res.Items {
		if it.Score < it.MaxScore-0.01 {
			nos = append(nos, "第"+it.No+"题")
		}
	}
	return strings.Join(nos, "、")
}

func buildStudentMistakesMarkdown(b store.ExamBatch, p store.ExamPaper) (string, int) {
	title := strings.TrimSpace(b.Title)
	if title == "" {
		title = "本次测验"
	}
	name := strings.TrimSpace(p.StudentName)
	if name == "" {
		name = "学生"
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# 《%s》· %s · 错题本\n\n", title, name))
	if p.Result == nil {
		return sb.String(), 0
	}
	qByID := map[string]store.ExamQuestion{}
	for _, q := range b.Questions {
		qByID[q.ID] = q
	}
	count := 0
	for _, it := range p.Result.Items {
		if it.Score >= it.MaxScore-0.01 {
			continue
		}
		count++
		q := qByID[it.QuestionID]
		kn := q.Knowledge
		if kn == "" {
			kn = "未标注"
		}
		sb.WriteString(fmt.Sprintf("## 第%s题 · %s\n\n", it.No, strings.TrimSpace(q.Title)))
		sb.WriteString(fmt.Sprintf("- 得分：%s / %s · 知识点：%s\n", trimNum(it.Score), trimNum(it.MaxScore), kn))
		if ans := strings.TrimSpace(it.StudentAnswer); ans != "" {
			sb.WriteString("- 学生作答：" + ans + "\n")
		}
		if strings.TrimSpace(it.Reason) != "" {
			sb.WriteString("- 失分原因：" + strings.TrimSpace(it.Reason) + "\n")
		}
		if strings.TrimSpace(q.Answer) != "" {
			sb.WriteString("- 参考答案：" + strings.TrimSpace(q.Answer) + "\n")
		}
		if strings.TrimSpace(q.Rubric) != "" {
			sb.WriteString("- 评分要点：" + strings.TrimSpace(q.Rubric) + "\n")
		}
		sb.WriteString("\n")
	}
	if count == 0 {
		sb.WriteString("本次没有错题，继续保持。\n")
	}
	return sb.String(), count
}

// handleExamPaperMistakesNote 把单个学生的错题整理成笔记，便于后续复习和二次练习。
func (a *API) handleExamPaperMistakesNote(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := a.st.GetExamPaper(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "试卷不存在")
		return
	}
	if p.Result == nil || p.Status != examStatusDone {
		writeErr(w, 400, "这份试卷还没有完成批改")
		return
	}
	b, err := a.st.GetExamBatch(u.ID, p.BatchID)
	if err != nil {
		writeErr(w, 404, "批改任务不存在")
		return
	}
	md, count := buildStudentMistakesMarkdown(b, p)
	noteTitle := fmt.Sprintf("《%s》· %s · 错题本", strings.TrimSpace(b.Title), strings.TrimSpace(p.StudentName))
	if strings.TrimSpace(p.StudentName) == "" {
		noteTitle = fmt.Sprintf("《%s》· 学生 · 错题本", strings.TrimSpace(b.Title))
	}
	note, err := a.st.AddNote(u.ID, noteTitle, md, p.ID, 0)
	if err != nil {
		writeErr(w, 500, "保存错题本失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "note": note, "wrong_count": count})
}
