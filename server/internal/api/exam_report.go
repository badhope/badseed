package api

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"badseed.local/internal/store"
)

type examGradeDistItem struct {
	Label   string  `json:"label"`
	MinRate float64 `json:"min_rate"`
	Count   int     `json:"count"`
}

type examQuestionStat struct {
	QuestionID     string  `json:"question_id"`
	No             string  `json:"no"`
	Title          string  `json:"title"`
	Type           string  `json:"type"`
	Knowledge      string  `json:"knowledge"`
	MaxScore       float64 `json:"max_score"`
	Avg            float64 `json:"avg"`
	Rate           float64 `json:"rate"`
	FullRate       float64 `json:"full_rate"`
	ZeroRate       float64 `json:"zero_rate"`
	Difficulty     float64 `json:"difficulty"`
	Discrimination float64 `json:"discrimination"`
}

type examKnowledgeStat struct {
	Name     string  `json:"name"`
	Count    int     `json:"question_count"`
	MaxScore float64 `json:"max_score"`
	Avg      float64 `json:"avg"`
	Rate     float64 `json:"rate"`
}

type examTypicalError struct {
	QuestionID  string  `json:"question_id"`
	No          string  `json:"no"`
	Reason      string  `json:"reason"`
	Evidence    string  `json:"evidence"`
	StudentName string  `json:"student_name"`
	Lost        float64 `json:"-"`
}

type examReport struct {
	TotalPapers   int                 `json:"total_papers"`
	Countable     int                 `json:"countable"`
	Excluded      int                 `json:"excluded"`
	Avg           float64             `json:"avg"`
	Max           float64             `json:"max"`
	Min           float64             `json:"min"`
	Median        float64             `json:"median"`
	StdDev        float64             `json:"std_dev"`
	PassRate      float64             `json:"pass_rate"`
	ExcellentRate float64             `json:"excellent_rate"`
	PassLine      float64             `json:"pass_line"`
	ExcellentLine float64             `json:"excellent_line"`
	TotalScore    float64             `json:"total_score"`
	GradeDist     []examGradeDistItem `json:"grade_dist"`
	Questions     []examQuestionStat  `json:"questions"`
	Knowledge     []examKnowledgeStat `json:"knowledge"`
	TypicalErrors []examTypicalError  `json:"typical_errors"`
	Roster        examRosterCheck     `json:"roster"`
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round1(v float64) float64 { return math.Round(v*10) / 10 }

func buildExamReport(b store.ExamBatch, papers []store.ExamPaper) examReport {
	rep := examReport{TotalPapers: len(papers), PassLine: b.PassLine, ExcellentLine: b.ExcellentLine, TotalScore: b.TotalScore, GradeDist: []examGradeDistItem{}, Questions: []examQuestionStat{}, Knowledge: []examKnowledgeStat{}, TypicalErrors: []examTypicalError{}, Roster: buildRosterCheck(b, papers)}
	if rep.PassLine <= 0 {
		rep.PassLine = 60
	}
	if rep.ExcellentLine <= 0 {
		rep.ExcellentLine = 85
	}
	bands := normalizeExamGradeBands(b.GradeBands)
	countable := []store.ExamPaper{}
	for _, p := range papers {
		if isCountablePaper(p) {
			countable = append(countable, p)
		} else if p.Status == examStatusDone {
			rep.Excluded++
		}
	}
	rep.Countable = len(countable)
	scores := make([]float64, 0, len(countable))
	totalSum := 0.0
	for _, p := range countable {
		s := p.TotalScore
		scores = append(scores, s)
		totalSum += s
	}
	if len(scores) > 0 {
		rep.Avg = round2(totalSum / float64(len(scores)))
		rep.Max, rep.Min = scores[0], scores[0]
		variance := 0.0
		for _, s := range scores {
			if s > rep.Max {
				rep.Max = s
			}
			if s < rep.Min {
				rep.Min = s
			}
			variance += (s - rep.Avg) * (s - rep.Avg)
		}
		rep.StdDev = round2(math.Sqrt(variance / float64(len(scores))))
		sortedScores := append([]float64{}, scores...)
		sort.Float64s(sortedScores)
		mid := len(sortedScores) / 2
		if len(sortedScores)%2 == 0 {
			rep.Median = round2((sortedScores[mid-1] + sortedScores[mid]) / 2)
		} else {
			rep.Median = round2(sortedScores[mid])
		}
		if b.TotalScore > 0 {
			pass, excellent := 0, 0
			for _, s := range scores {
				rate := s / b.TotalScore * 100
				if rate >= rep.PassLine {
					pass++
				}
				if rate >= rep.ExcellentLine {
					excellent++
				}
			}
			rep.PassRate = round1(float64(pass) / float64(len(scores)) * 100)
			rep.ExcellentRate = round1(float64(excellent) / float64(len(scores)) * 100)
		}
	}
	// 等级分布
	for _, band := range bands {
		item := examGradeDistItem{Label: band.Label, MinRate: band.MinRate}
		if b.TotalScore > 0 {
			for _, s := range scores {
				if gradeForRate(bands, s/b.TotalScore*100) == band.Label {
					item.Count++
				}
			}
		}
		rep.GradeDist = append(rep.GradeDist, item)
	}
	// 题目统计与区分度（上下 27% 分组）
	topSet, bottomSet := map[string]bool{}, map[string]bool{}
	if len(countable) >= 4 {
		sorted := append([]store.ExamPaper{}, countable...)
		sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].TotalScore > sorted[j].TotalScore })
		k := int(math.Round(float64(len(sorted)) * 0.27))
		if k < 1 {
			k = 1
		}
		if k*2 > len(sorted) {
			k = len(sorted) / 2
		}
		for i := 0; i < k; i++ {
			topSet[sorted[i].ID] = true
			bottomSet[sorted[len(sorted)-1-i].ID] = true
		}
	}
	itemIndex := map[string]map[string]store.ExamItem{}
	for _, p := range countable {
		m := map[string]store.ExamItem{}
		for _, it := range p.Result.Items {
			m[it.QuestionID] = it
		}
		itemIndex[p.ID] = m
	}
	// 每一道题的统计
	knowAgg := map[string]*examKnowledgeStat{}
	knowOrder := []string{}
	for _, q := range b.Questions {
		stat := examQuestionStat{QuestionID: q.ID, No: q.No, Title: q.Title, Type: q.Type, Knowledge: strings.TrimSpace(q.Knowledge), MaxScore: q.MaxScore}
		if stat.Knowledge == "" {
			stat.Knowledge = "未标注"
		}
		var sum, topSum, bottomSum float64
		full, zero := 0, 0
		for _, p := range countable {
			it, ok := itemIndex[p.ID][q.ID]
			if !ok {
				continue
			}
			sum += it.Score
			if q.MaxScore > 0 && it.Score >= q.MaxScore-0.01 {
				full++
			}
			if it.Score <= 0.01 {
				zero++
			}
			if topSet[p.ID] {
				topSum += it.Score
			}
			if bottomSet[p.ID] {
				bottomSum += it.Score
			}
		}
		if len(countable) > 0 {
			stat.Avg = round2(sum / float64(len(countable)))
			if q.MaxScore > 0 {
				stat.Rate = round1(sum / float64(len(countable)) / q.MaxScore * 100)
				stat.Difficulty = round2(sum / float64(len(countable)) / q.MaxScore)
				stat.FullRate = round1(float64(full) / float64(len(countable)) * 100)
				stat.ZeroRate = round1(float64(zero) / float64(len(countable)) * 100)
			}
		}
		if len(topSet) > 0 && q.MaxScore > 0 {
			tk, bk := len(topSet), len(bottomSet)
			if tk > 0 && bk > 0 {
				stat.Discrimination = round2((topSum/float64(tk) - bottomSum/float64(bk)) / q.MaxScore)
			}
		}
		rep.Questions = append(rep.Questions, stat)
		ka := knowAgg[stat.Knowledge]
		if ka == nil {
			ka = &examKnowledgeStat{Name: stat.Knowledge}
			knowAgg[stat.Knowledge] = ka
			knowOrder = append(knowOrder, stat.Knowledge)
		}
		ka.Count++
		ka.MaxScore += q.MaxScore
		ka.Avg += stat.Avg
	}
	for _, name := range knowOrder {
		ka := knowAgg[name]
		if ka.MaxScore > 0 {
			ka.Rate = round1(ka.Avg / ka.MaxScore * 100)
		}
		ka.Avg = round2(ka.Avg)
		ka.MaxScore = round2(ka.MaxScore)
		rep.Knowledge = append(rep.Knowledge, *ka)
	}
	// 典型错误：每道题最多 3 条，优先低分题。
	for _, q := range b.Questions {
		count := 0
		for _, p := range countable {
			it, ok := itemIndex[p.ID][q.ID]
			if !ok || q.MaxScore <= 0 || it.Score > q.MaxScore*0.5 {
				continue
			}
			name := p.StudentName
			if b.Anonymous {
				name = "匿名考生"
			}
			rep.TypicalErrors = append(rep.TypicalErrors, examTypicalError{QuestionID: q.ID, No: q.No, Reason: it.Reason, Evidence: it.Evidence, StudentName: name})
			count++
			if count >= 3 {
				break
			}
		}
	}
	return rep
}

func parentFeedbackText(b store.ExamBatch, p store.ExamPaper) string {
	if p.Result == nil {
		return ""
	}
	r := p.Result
	var sb strings.Builder
	title := b.Title
	if title == "" {
		title = "本次测验"
	}
	sb.WriteString("【" + title + "】" + p.StudentName + "同学成绩反馈\n")
	status := ""
	switch r.SpecialStatus {
	case "absent":
		status = "（缺考）"
	case "deferred":
		status = "（缓考）"
	case "invalid":
		status = "（成绩无效）"
	}
	sb.WriteString(fmt.Sprintf("总分：%s / %s%s", trimNum(r.TotalScore), trimNum(b.TotalScore), status))
	if r.Grade != "" {
		sb.WriteString("，等级：" + r.Grade)
	}
	sb.WriteString("\n")
	if len(r.Strengths) > 0 {
		sb.WriteString("做得好的地方：" + strings.Join(r.Strengths, "；") + "\n")
	}
	if len(r.Improvements) > 0 {
		sb.WriteString("下一步建议：" + strings.Join(r.Improvements, "；") + "\n")
	}
	if strings.TrimSpace(r.Feedback) != "" {
		sb.WriteString("老师评语：" + r.Feedback + "\n")
	}
	if len(r.Items) > 0 {
		sb.WriteString("逐题情况：")
		parts := make([]string, 0, len(r.Items))
		for _, it := range r.Items {
			parts = append(parts, fmt.Sprintf("%s题 %s/%s分", it.No, trimNum(it.Score), trimNum(it.MaxScore)))
		}
		sb.WriteString(strings.Join(parts, "，") + "\n")
	}
	if strings.TrimSpace(r.TeacherNote) != "" {
		sb.WriteString("老师备注：" + r.TeacherNote + "\n")
	}
	return strings.TrimSpace(sb.String())
}

// ---------- XLSX 报表生成（excelize，标准 Office Open XML） ----------

type xlsxCell struct {
	v   string
	num bool
}

func xc(v string) xlsxCell  { return xlsxCell{v: v} }
func xn(v float64) xlsxCell { return xlsxCell{v: trimNum(v), num: true} }
func xcBool(b bool) xlsxCell {
	if b {
		return xc("是")
	}
	return xc("否")
}

type xlsxSheet struct {
	Name   string
	Rows   [][]xlsxCell
	Header bool
}

func writeExamXLSX(w io.Writer, b store.ExamBatch, papers []store.ExamPaper, rep examReport, watermark string) error {
	sheets := []xlsxSheet{}

	// 1) 成绩总表
	head := []xlsxCell{xc("学号"), xc("姓名"), xc("状态"), xc("总分"), xc("满分"), xc("得分率"), xc("等级"), xc("原始分"), xc("调整分"), xc("调整原因"), xc("置信度"), xc("已复核"), xc("特殊状态"), xc("评语"), xc("教师备注")}
	for _, q := range b.Questions {
		head = append(head, xc(fmt.Sprintf("第%s题(%s分)", q.No, trimNum(q.MaxScore))))
	}
	rows := [][]xlsxCell{head}
	for _, p := range papers {
		statusLabel := "待批改"
		switch p.Status {
		case examStatusDone:
			statusLabel = "已批改"
		case examStatusError:
			statusLabel = "批改失败"
		case examStatusOCR:
			statusLabel = "识别中"
		case examStatusGrading:
			statusLabel = "批改中"
		}
		total, rate, grade, raw, adjust, adjustReason, conf, reviewed, special, feedback, note := 0.0, 0.0, "", 0.0, 0.0, "", 0.0, false, "", "", ""
		scoreMap := map[string]float64{}
		if p.Result != nil {
			total = p.Result.TotalScore
			raw = p.Result.RawScore
			if raw == 0 {
				raw = p.Result.TotalScore - p.Result.AdjustScore
			}
			adjust = p.Result.AdjustScore
			adjustReason = p.Result.AdjustReason
			grade = p.Result.Grade
			conf = p.Result.Confidence
			reviewed = p.Result.Reviewed
			special = specialStatusLabel(p.Result.SpecialStatus)
			feedback = p.Result.Feedback
			note = p.Result.TeacherNote
			if p.Result.Reviewed {
				statusLabel = "已复核"
			}
			for _, it := range p.Result.Items {
				scoreMap[it.QuestionID] = it.Score
			}
		}
		if p.Status != examStatusDone {
			feedback = p.Error
		}
		if b.TotalScore > 0 {
			rate = total / b.TotalScore * 100
		}
		row := []xlsxCell{xc(p.StudentNo), xc(p.StudentName), xc(statusLabel), xn(total), xn(b.TotalScore), xn(rate), xc(grade), xn(raw), xn(adjust), xc(adjustReason), xn(conf * 100), xcBool(reviewed), xc(special), xc(feedback), xc(note)}
		for _, q := range b.Questions {
			if p.Status == examStatusDone {
				row = append(row, xn(scoreMap[q.ID]))
			} else {
				row = append(row, xc(""))
			}
		}
		rows = append(rows, row)
	}
	sheets = append(sheets, xlsxSheet{Name: "成绩总表", Rows: rows, Header: true})

	// 2) 逐题明细
	detail := [][]xlsxCell{{xc("学号"), xc("姓名"), xc("题号"), xc("题目"), xc("题型"), xc("知识点"), xc("得分"), xc("满分"), xc("得分率"), xc("规则判分"), xc("学生作答"), xc("给分理由"), xc("证据"), xc("置信度"), xc("标记"), xc("采分点命中")}}
	for _, p := range papers {
		if p.Result == nil {
			continue
		}
		qmap := map[string]store.ExamQuestion{}
		for _, q := range b.Questions {
			qmap[q.ID] = q
		}
		for _, it := range p.Result.Items {
			q := qmap[it.QuestionID]
			rate := 0.0
			if it.MaxScore > 0 {
				rate = it.Score / it.MaxScore * 100
			}
			ph := []string{}
			for _, x := range it.PointHits {
				mark := "未命中"
				if x.Hit {
					mark = "命中"
				}
				ph = append(ph, fmt.Sprintf("%s %s（%s分）%s", x.Point, mark, trimNum(x.Score), x.Note))
			}
			detail = append(detail, []xlsxCell{xc(p.StudentNo), xc(p.StudentName), xc(it.No), xc(q.Title), xc(q.Type), xc(q.Knowledge), xn(it.Score), xn(it.MaxScore), xn(rate), xcBool(it.Objective), xc(it.StudentAnswer), xc(it.Reason), xc(it.Evidence), xn(it.Confidence * 100), xc(it.Flag), xc(strings.Join(ph, "；"))})
		}
	}
	sheets = append(sheets, xlsxSheet{Name: "逐题明细", Rows: detail, Header: true})

	// 3) 题目分析
	qrows := [][]xlsxCell{{xc("题号"), xc("题目"), xc("知识点"), xc("满分"), xc("平均分"), xc("得分率%"), xc("满分率%"), xc("零分率%"), xc("难度"), xc("区分度")}}
	for _, q := range rep.Questions {
		qrows = append(qrows, []xlsxCell{xc(q.No), xc(q.Title), xc(q.Knowledge), xn(q.MaxScore), xn(q.Avg), xn(q.Rate), xn(q.FullRate), xn(q.ZeroRate), xn(q.Difficulty), xn(q.Discrimination)})
	}
	sheets = append(sheets, xlsxSheet{Name: "题目分析", Rows: qrows, Header: true})

	// 4) 班级报告
	rrows := [][]xlsxCell{
		{xc("指标"), xc("数值")},
		{xc("考试"), xc(b.Title)},
		{xc("有效人数"), xn(float64(rep.Countable))},
		{xc("排除人数"), xn(float64(rep.Excluded))},
		{xc("平均分"), xn(rep.Avg)},
		{xc("最高分"), xn(rep.Max)},
		{xc("最低分"), xn(rep.Min)},
		{xc("中位数"), xn(rep.Median)},
		{xc("标准差"), xn(rep.StdDev)},
		{xc(fmt.Sprintf("及格率(≥%s%%)", trimNum(rep.PassLine))), xn(rep.PassRate)},
		{xc(fmt.Sprintf("优秀率(≥%s%%)", trimNum(rep.ExcellentLine))), xn(rep.ExcellentRate)},
		{xc("名单缺失"), xn(float64(rep.Roster.Missing))},
		{xc("名单重复"), xn(float64(rep.Roster.Duplicate))},
		{xc("名单外试卷"), xn(float64(len(rep.Roster.Extras)))},
		{},
		{xc("等级分布"), xc("人数")},
	}
	for _, g := range rep.GradeDist {
		rrows = append(rrows, []xlsxCell{xc(fmt.Sprintf("%s（≥%s%%）", g.Label, trimNum(g.MinRate))), xn(float64(g.Count))})
	}
	rrows = append(rrows, []xlsxCell{}, []xlsxCell{xc("知识点"), xc("题数"), xc("满分"), xc("平均分"), xc("得分率%")})
	for _, k := range rep.Knowledge {
		rrows = append(rrows, []xlsxCell{xc(k.Name), xn(float64(k.Count)), xn(k.MaxScore), xn(k.Avg), xn(k.Rate)})
	}
	sheets = append(sheets, xlsxSheet{Name: "班级报告", Rows: rrows, Header: false})

	// 5) 学生反馈
	frows := [][]xlsxCell{{xc("学号"), xc("姓名"), xc("总分"), xc("等级"), xc("优势"), xc("改进建议"), xc("老师评语"), xc("老师备注"), xc("可发给家长的反馈")}}
	for _, p := range papers {
		if p.Result == nil {
			continue
		}
		frows = append(frows, []xlsxCell{xc(p.StudentNo), xc(p.StudentName), xn(p.Result.TotalScore), xc(p.Result.Grade), xc(strings.Join(p.Result.Strengths, "；")), xc(strings.Join(p.Result.Improvements, "；")), xc(p.Result.Feedback), xc(p.Result.TeacherNote), xc(parentFeedbackText(b, p))})
	}
	sheets = append(sheets, xlsxSheet{Name: "学生反馈", Rows: frows, Header: true})

	f := excelize.NewFile()
	defer f.Close()
	bodyStyle, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Family: "Microsoft YaHei", Size: 11},
		Border: []excelize.Border{
			{Type: "left", Color: "D8D0C4", Style: 1}, {Type: "right", Color: "D8D0C4", Style: 1},
			{Type: "top", Color: "D8D0C4", Style: 1}, {Type: "bottom", Color: "D8D0C4", Style: 1},
		},
		Alignment: &excelize.Alignment{Vertical: "center", WrapText: true},
	})
	if err != nil {
		return err
	}
	headerStyle, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Family: "Microsoft YaHei", Size: 11, Bold: true},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"#EDE6DC"}, Pattern: 1},
		Border: []excelize.Border{
			{Type: "left", Color: "D8D0C4", Style: 1}, {Type: "right", Color: "D8D0C4", Style: 1},
			{Type: "top", Color: "D8D0C4", Style: 1}, {Type: "bottom", Color: "D8D0C4", Style: 1},
		},
		Alignment: &excelize.Alignment{Vertical: "center", WrapText: true},
	})
	if err != nil {
		return err
	}
	wm := strings.TrimSpace(watermark)
	if wm == "" {
		wm = "Badseed 阅卷导出"
	}
	wm = strings.ReplaceAll(wm, "&", "&&")
	defaultSheet := f.GetSheetName(0)
	for i, sh := range sheets {
		if i == 0 {
			if err := f.SetSheetName(defaultSheet, sh.Name); err != nil {
				return err
			}
		} else if _, err := f.NewSheet(sh.Name); err != nil {
			return err
		}
		maxCol := 0
		for r, row := range sh.Rows {
			if len(row) > maxCol {
				maxCol = len(row)
			}
			for c, cell := range row {
				axis, cerr := excelize.CoordinatesToCellName(c+1, r+1)
				if cerr != nil {
					return cerr
				}
				if cell.num {
					if v, perr := strconv.ParseFloat(cell.v, 64); perr == nil {
						if err := f.SetCellValue(sh.Name, axis, v); err != nil {
							return err
						}
						continue
					}
				}
				if err := f.SetCellValue(sh.Name, axis, cell.v); err != nil {
					return err
				}
			}
		}
		if maxCol > 0 && len(sh.Rows) > 0 {
			lastCol, _ := excelize.ColumnNumberToName(maxCol)
			lastAxis := fmt.Sprintf("%s%d", lastCol, len(sh.Rows))
			if err := f.SetCellStyle(sh.Name, "A1", lastAxis, bodyStyle); err != nil {
				return err
			}
			if sh.Header {
				headerAxis := fmt.Sprintf("%s1", lastCol)
				if err := f.SetCellStyle(sh.Name, "A1", headerAxis, headerStyle); err != nil {
					return err
				}
				if err := f.SetPanes(sh.Name, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
					return err
				}
			}
		}
		if err := f.SetColWidth(sh.Name, "A", "AD", 18); err != nil {
			return err
		}
		if err := f.SetHeaderFooter(sh.Name, &excelize.HeaderFooterOptions{
			OddHeader: `&C&"Microsoft YaHei,Bold"&10 ` + wm,
			OddFooter: "&C第 &P 页，共 &N 页",
		}); err != nil {
			return err
		}
	}
	return f.Write(w)
}

func specialStatusLabel(s string) string {
	switch s {
	case "absent":
		return "缺考"
	case "deferred":
		return "缓考"
	case "invalid":
		return "成绩无效"
	}
	return ""
}

// ---------- 新报表与导出接口 ----------

func (a *API) handleExamReport(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	papers, _ := a.st.ListExamPapers(u.ID, b.ID)
	rep := buildExamReport(b, papers)
	writeJSON(w, 200, map[string]any{"report": rep})
}

func (a *API) handleExamExportXLSX(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	papers, _ := a.st.ListExamPapers(u.ID, b.ID)
	rep := buildExamReport(b, papers)
	name := strings.TrimSpace(b.Title)
	if name == "" {
		name = "成绩单"
	}
	name = strings.NewReplacer("/", "_", "\\", "_", "\n", " ").Replace(name) + "-成绩报告.xlsx"
	watermark := "Badseed 阅卷导出"
	if b.Watermark {
		watermark += " · " + timeNowLabel() + " · " + u.Email
	}
	var buf bytes.Buffer
	if err := writeExamXLSX(&buf, b, papers, rep, watermark); err != nil {
		writeErr(w, 500, "生成 Excel 失败")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+urlPathEscape(name))
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(200)
	_, _ = w.Write(buf.Bytes())
}

func timeNowLabel() string          { return time.Now().Format("2006-01-02 15:04") }
func urlPathEscape(s string) string { return url.PathEscape(s) }
