package api

import (
	"fmt"
	"html"
	"math"
	"net/http"
	"sort"
	"strings"

	"badseed.local/internal/store"
)

type examArchivePoint struct {
	BatchID   string  `json:"batch_id"`
	Title     string  `json:"title"`
	CreatedAt int64   `json:"created_at"`
	Rate      float64 `json:"rate"`
}

type examArchiveKnowledge struct {
	Name      string             `json:"name"`
	Score     float64            `json:"score"`
	MaxScore  float64            `json:"max_score"`
	Rate      float64            `json:"rate"`
	FirstRate float64            `json:"first_rate"`
	LastRate  float64            `json:"last_rate"`
	Delta     float64            `json:"delta"`
	Exams     int                `json:"exams"`
	History   []examArchivePoint `json:"history"`
}

type examArchiveRecord struct {
	BatchID    string              `json:"batch_id"`
	PaperID    string              `json:"paper_id"`
	Title      string              `json:"title"`
	Subject    string              `json:"subject"`
	Grade      string              `json:"grade,omitempty"`
	ClassName  string              `json:"class_name,omitempty"`
	CreatedAt  int64               `json:"created_at"`
	TotalScore float64             `json:"total_score"`
	MaxScore   float64             `json:"max_score"`
	Rate       float64             `json:"rate"`
	PaperGrade string              `json:"grade_label,omitempty"`
	Rank       int                 `json:"rank"`
	Countable  int                 `json:"countable"`
	Knowledge  []examKnowledgeStat `json:"knowledge,omitempty"`
	WeakWrong  []examTypicalError  `json:"weak_questions,omitempty"`
}

type examStudentArchive struct {
	StudentNo string                 `json:"student_no"`
	Name      string                 `json:"name"`
	Records   []examArchiveRecord    `json:"records"`
	Knowledge []examArchiveKnowledge `json:"knowledge"`
	AvgRate   float64                `json:"avg_rate"`
	Trend     string                 `json:"trend,omitempty"` // up | down | flat | ""
}

// handleExamStudentArchive 聚合该用户所有考试中同一学生的成绩、知识点掌握与错题。
// GET /api/specialties/exam-grader/students?student_no=1001&name=张三
func (a *API) handleExamStudentArchive(w http.ResponseWriter, r *http.Request, u store.User) {
	noKey := normalizeStudentNo(r.URL.Query().Get("student_no"))
	nameKey := normalizePersonName(r.URL.Query().Get("name"))
	if noKey == "" && nameKey == "" {
		writeErr(w, 400, "请提供学号或学生姓名")
		return
	}
	batches, err := a.st.ListExamBatches(u.ID, 100)
	if err != nil {
		writeErr(w, 500, "读取学生档案失败")
		return
	}
	out := examStudentArchive{Knowledge: []examArchiveKnowledge{}, Records: []examArchiveRecord{}}
	knowAgg := map[string]*examArchiveKnowledge{}
	records := []examArchiveRecord{}
	for _, b := range batches {
		papers, perr := a.st.ListExamPapers(u.ID, b.ID)
		if perr != nil {
			continue
		}
		// 该场考试的有效人数与分数，用于计算排名
		validScores := []float64{}
		for _, p := range papers {
			if p.Status == examStatusDone && p.Result != nil && p.Result.SpecialStatus == "" {
				validScores = append(validScores, p.TotalScore)
			}
		}
		qmap := map[string]store.ExamQuestion{}
		for _, q := range b.Questions {
			qmap[q.ID] = q
		}
		for _, p := range papers {
			if p.Status != examStatusDone || p.Result == nil || p.Result.SpecialStatus != "" {
				continue
			}
			matched := false
			if noKey != "" {
				matched = normalizeStudentNo(p.StudentNo) == noKey
			}
			if !matched && noKey == "" && nameKey != "" {
				matched = normalizePersonName(p.StudentName) == nameKey
			}
			if !matched {
				continue
			}
			if out.StudentNo == "" {
				out.StudentNo = p.StudentNo
			}
			if out.Name == "" {
				out.Name = p.StudentName
			}
			maxScore := b.TotalScore
			if maxScore <= 0 {
				maxScore = examTotal(b.Questions)
			}
			rate := 0.0
			if maxScore > 0 {
				rate = round1(p.TotalScore / maxScore * 100)
			}
			rank, countable := 1, len(validScores)
			for _, s := range validScores {
				if s > p.TotalScore+0.001 {
					rank++
				}
			}
			rec := examArchiveRecord{
				BatchID: b.ID, PaperID: p.ID, Title: b.Title, Subject: b.Subject,
				Grade: b.Grade, ClassName: b.ClassName, CreatedAt: b.CreatedAt,
				TotalScore: p.TotalScore, MaxScore: maxScore, Rate: rate,
				PaperGrade: p.Result.Grade, Rank: rank, Countable: countable,
			}
			kMap := map[string]*examKnowledgeStat{}
			wrong := []examTypicalError{}
			for _, it := range p.Result.Items {
				q := qmap[it.QuestionID]
				kn := strings.TrimSpace(q.Knowledge)
				if kn == "" {
					kn = "未标注知识点"
				}
				mx := q.MaxScore
				if mx <= 0 {
					mx = it.MaxScore
				}
				if mx > 0 {
					ks := kMap[kn]
					if ks == nil {
						ks = &examKnowledgeStat{Name: kn}
						kMap[kn] = ks
					}
					ks.Count++
					ks.MaxScore += mx
					ks.Avg += it.Score
				}
				if mx > 0 && it.Score < mx-0.01 {
					wrong = append(wrong, examTypicalError{
						QuestionID: it.QuestionID, No: it.No,
						Reason: firstNonEmpty(it.Reason, "未拿满分"), Evidence: it.Evidence,
						StudentName: p.StudentName, Lost: mx - it.Score,
					})
				}
			}
			for _, ks := range kMap {
				if ks.MaxScore > 0 {
					ks.Rate = round1(ks.Avg / ks.MaxScore * 100)
					ks.Avg = round2(ks.Avg)
					rec.Knowledge = append(rec.Knowledge, *ks)
				}
				agg := knowAgg[ks.Name]
				if agg == nil {
					agg = &examArchiveKnowledge{Name: ks.Name, History: []examArchivePoint{}}
					knowAgg[ks.Name] = agg
				}
				agg.Score += ks.Avg
				if ks.MaxScore > 0 {
					agg.MaxScore += ks.MaxScore
				}
				agg.Exams++
				agg.History = append(agg.History, examArchivePoint{BatchID: b.ID, Title: b.Title, CreatedAt: b.CreatedAt, Rate: ks.Rate})
			}
			sort.Slice(rec.Knowledge, func(i, j int) bool {
				if rec.Knowledge[i].Rate != rec.Knowledge[j].Rate {
					return rec.Knowledge[i].Rate < rec.Knowledge[j].Rate
				}
				return rec.Knowledge[i].Name < rec.Knowledge[j].Name
			})
			if len(wrong) > 10 {
				// 优先保留失分最多的题
				sort.SliceStable(wrong, func(i, j int) bool {
					if wrong[i].Lost != wrong[j].Lost {
						return wrong[i].Lost > wrong[j].Lost
					}
					return wrong[i].No < wrong[j].No
				})
				wrong = wrong[:10]
			}
			rec.WeakWrong = wrong
			records = append(records, rec)
		}
	}
	sort.SliceStable(records, func(i, j int) bool {
		if records[i].CreatedAt != records[j].CreatedAt {
			return records[i].CreatedAt < records[j].CreatedAt
		}
		return records[i].PaperID < records[j].PaperID
	})
	// 按时间升序计算趋势，再倒序展示（最新在前）
	totalRate := 0.0
	for i := range records {
		totalRate += records[i].Rate
	}
	if len(records) > 0 {
		out.AvgRate = round1(totalRate / float64(len(records)))
	}
	if len(records) >= 2 {
		diff := records[len(records)-1].Rate - records[0].Rate
		switch {
		case diff >= 3:
			out.Trend = "up"
		case diff <= -3:
			out.Trend = "down"
		default:
			out.Trend = "flat"
		}
	}
	for _, agg := range knowAgg {
		if agg.MaxScore > 0 {
			agg.Rate = round1(agg.Score / agg.MaxScore * 100)
		}
		agg.Score = round2(agg.Score)
		agg.MaxScore = round2(agg.MaxScore)
		if len(agg.History) > 0 {
			agg.FirstRate = agg.History[0].Rate
			agg.LastRate = agg.History[len(agg.History)-1].Rate
			agg.Delta = round1(agg.LastRate - agg.FirstRate)
		}
		out.Knowledge = append(out.Knowledge, *agg)
	}
	sort.Slice(out.Knowledge, func(i, j int) bool {
		if out.Knowledge[i].Rate != out.Knowledge[j].Rate {
			return out.Knowledge[i].Rate < out.Knowledge[j].Rate
		}
		return out.Knowledge[i].Name < out.Knowledge[j].Name
	})
	for i := len(records) - 1; i >= 0; i-- {
		out.Records = append(out.Records, records[i])
	}
	writeJSON(w, 200, map[string]any{"archive": out})
}

// handleExamReviewHandout 生成可打印的讲评课讲义（A4 HTML，可打印或另存 PDF）。
func (a *API) handleExamReviewHandout(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	papers, _ := a.st.ListExamPapers(u.ID, b.ID)
	rep := buildExamReport(b, papers)
	esc := html.EscapeString
	title := strings.TrimSpace(b.Title)
	if title == "" {
		title = "本次测验"
	}
	qs := append([]examQuestionStat(nil), rep.Questions...)
	sort.Slice(qs, func(i, j int) bool { return qs[i].Rate < qs[j].Rate })
	if len(qs) > 6 {
		qs = qs[:6]
	}
	know := append([]examKnowledgeStat(nil), rep.Knowledge...)
	sort.Slice(know, func(i, j int) bool { return know[i].Rate < know[j].Rate })
	if len(know) > 8 {
		know = know[:8]
	}
	errByQ := map[string][]examTypicalError{}
	for _, e := range rep.TypicalErrors {
		errByQ[e.QuestionID] = append(errByQ[e.QuestionID], e)
	}
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>`)
	sb.WriteString(esc(title))
	sb.WriteString(` · 讲评课讲义</title><style>
@page { size: A4; margin: 14mm; }
* { box-sizing: border-box; }
body { margin: 0; background: #F5F5F5; color: #171717; font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", "Noto Sans CJK SC", sans-serif; font-size: 13px; line-height: 1.65; }
.toolbar { position: sticky; top: 0; z-index: 2; display: flex; justify-content: space-between; align-items: center; gap: 12px; padding: 10px 16px; background: #FFFFFF; color: #171717; border-bottom: 1px solid rgba(10,10,10,.10); }
.toolbar span { font-size: 12px; opacity: .78; }
.toolbar button { border: 0; border-radius: 8px; padding: 8px 16px; background: #0A0A0A; color: #FAFAFA; font-weight: 700; cursor: pointer; }
.sheet { width: 210mm; max-width: 100%; margin: 16px auto; padding: 14mm 14mm 12mm; background: #fff; color: #171717; border-radius: 4px; box-shadow: 0 4px 18px rgba(0,0,0,.08); }
h1 { margin: 0 0 4px; font-size: 23px; letter-spacing: .03em; }
.sub { color: #555; font-size: 12px; margin-bottom: 14px; }
h2 { margin: 18px 0 8px; font-size: 15px; border-left: 4px solid #171717; padding-left: 8px; }
.stats { display: grid; grid-template-columns: repeat(4, 1fr); gap: 8px; }
.stat { border: 1px solid #ddd; border-radius: 8px; padding: 8px 10px; }
.stat span { display: block; color: #666; font-size: 11px; }
.stat b { font-size: 18px; }
table { width: 100%; border-collapse: collapse; margin-top: 6px; font-size: 12px; }
th, td { border: 1px solid #d8d8d8; padding: 6px 8px; text-align: left; vertical-align: top; }
th { background: #f6f5f2; }
.rate-low { color: #b42318; font-weight: 700; }
.rate-mid { color: #b45309; font-weight: 600; }
.q-card { border: 1px solid #ddd; border-left: 4px solid #171717; border-radius: 6px; padding: 8px 11px; margin: 8px 0; page-break-inside: avoid; }
.q-card b { font-size: 13px; }
.q-card .meta { color: #666; font-size: 11.5px; margin-left: 8px; }
.q-card ul { margin: 5px 0 0; padding-left: 18px; }
.advice { background: #FAFAFA; border: 1px solid rgba(10,10,10,.08); border-radius: 8px; padding: 10px 12px; margin-top: 8px; }
.layers { display: grid; grid-template-columns: repeat(3, 1fr); gap: 8px; margin-top: 8px; }
.layer { border: 1px dashed #bbb; border-radius: 6px; padding: 8px 10px; font-size: 12px; }
.layer b { display: block; margin-bottom: 3px; }
.sign { margin-top: 22px; display: flex; justify-content: space-between; color: #666; font-size: 12px; }
.foot { text-align: right; color: #888; font-size: 11px; margin-top: 14px; }
@media print { body { background: #fff; } .toolbar { display: none !important; } .sheet { width: auto; max-width: none; margin: 0; padding: 0; box-shadow: none; } }
</style></head><body>
<div class="toolbar"><span>讲评课讲义 · 浏览器打印或另存为 PDF（A4）</span><button onclick="window.print()">打印 / 另存 PDF</button></div>
<div class="sheet"><h1>`)
	sb.WriteString(esc(title))
	sb.WriteString(` · 讲评课讲义</h1><div class="sub">`)
	bits := []string{}
	for _, v := range []string{b.Subject, b.Grade, b.ClassName} {
		if strings.TrimSpace(v) != "" {
			bits = append(bits, esc(v))
		}
	}
	bits = append(bits, fmt.Sprintf("有效出分 %d 人", rep.Countable))
	sb.WriteString(strings.Join(bits, " · "))
	sb.WriteString(`</div>`)
	// 整体情况
	sb.WriteString(`<h2>一、整体情况</h2><div class="stats">`)
	sb.WriteString(fmt.Sprintf(`<div class="stat"><span>平均分</span><b>%s</b><small> / %s（%.1f%%）</small></div>`, trimNum(rep.Avg), trimNum(rep.TotalScore), examPct(rep.Avg, rep.TotalScore)))
	sb.WriteString(fmt.Sprintf(`<div class="stat"><span>最高 / 最低</span><b>%s / %s</b></div>`, trimNum(rep.Max), trimNum(rep.Min)))
	sb.WriteString(fmt.Sprintf(`<div class="stat"><span>及格率（≥%s%%）</span><b>%.1f%%</b></div>`, trimNum(rep.PassLine), rep.PassRate))
	sb.WriteString(fmt.Sprintf(`<div class="stat"><span>优秀率（≥%s%%）</span><b>%.1f%%</b></div>`, trimNum(rep.ExcellentLine), rep.ExcellentRate))
	sb.WriteString(`</div>`)
	// 等级分布
	if len(rep.GradeDist) > 0 {
		sb.WriteString(`<div class="advice"><b>等级分布：</b>`)
		parts := []string{}
		for _, g := range rep.GradeDist {
			parts = append(parts, fmt.Sprintf("%s 等 %d 人", esc(g.Label), g.Count))
		}
		sb.WriteString(strings.Join(parts, " · "))
		sb.WriteString(`</div>`)
	}
	// 重点讲评题目
	sb.WriteString(`<h2>二、重点讲评题目（按得分率从低到高）</h2>`)
	if len(qs) == 0 {
		sb.WriteString(`<p class="sub">暂无逐题数据。</p>`)
	}
	for _, q := range qs {
		cls := "rate-low"
		if q.Rate >= 80 {
			cls = ""
		} else if q.Rate >= 60 {
			cls = "rate-mid"
		}
		sb.WriteString(`<div class="q-card"><b>第 `)
		sb.WriteString(esc(firstNonEmpty(q.No, q.QuestionID)))
		sb.WriteString(` 题`)
		if strings.TrimSpace(q.Title) != "" {
			sb.WriteString(` · ` + esc(q.Title))
		}
		sb.WriteString(`</b><span class="meta">`)
		if q.Knowledge != "" {
			sb.WriteString(`知识点：` + esc(q.Knowledge) + ` · `)
		}
		sb.WriteString(fmt.Sprintf(`班级均分 %s / %s · <span class="%s">得分率 %.1f%%</span> · 满分率 %.1f%%</span>`, trimNum(q.Avg), trimNum(q.MaxScore), cls, q.Rate, q.FullRate))
		if errs := errByQ[q.QuestionID]; len(errs) > 0 {
			sb.WriteString(`<ul>`)
			seen := map[string]bool{}
			for _, e := range errs {
				key := e.Reason + "|" + e.Evidence
				if seen[key] {
					continue
				}
				seen[key] = true
				line := strings.TrimSpace(e.Reason)
				if strings.TrimSpace(e.Evidence) != "" {
					line += `（学生作答：` + strings.TrimSpace(e.Evidence) + `）`
				}
				if line != "" {
					sb.WriteString(`<li>` + esc(line) + `</li>`)
				}
			}
			sb.WriteString(`</ul>`)
		}
		advice := "掌握较好，可安排变式拓展。"
		if q.Rate < 60 {
			advice = "得分率偏低：先回到概念与基础例题，课堂上重新讲清关键步骤，再安排同类基础题当堂巩固。"
		} else if q.Rate < 80 {
			advice = "中等水平：重点讲易错步骤、审题与检验，配 1–2 道变式题当堂检测。"
		}
		sb.WriteString(`<div class="advice"><b>讲评建议：</b>` + advice + `</div></div>`)
	}
	// 薄弱知识点
	if len(know) > 0 {
		sb.WriteString(`<h2>三、薄弱知识点</h2><table><thead><tr><th>知识点</th><th>题数</th><th>均分 / 满分</th><th>掌握率</th></tr></thead><tbody>`)
		for _, k := range know {
			sb.WriteString(fmt.Sprintf(`<tr><td>%s</td><td>%d</td><td>%s / %s</td><td>%.1f%%</td></tr>`, esc(k.Name), k.Count, trimNum(k.Avg), trimNum(k.MaxScore), k.Rate))
		}
		sb.WriteString(`</tbody></table>`)
	}
	// 分层练习建议
	sb.WriteString(`<h2>四、课后分层安排建议</h2><div class="layers">`)
	weakN, midN, goodN := 0, 0, 0
	for _, p := range papers {
		if p.Status != examStatusDone || p.Result == nil || p.Result.SpecialStatus != "" {
			continue
		}
		rate := 0.0
		if rep.TotalScore > 0 {
			rate = p.TotalScore / rep.TotalScore * 100
		}
		if rate < rep.PassLine {
			weakN++
		} else if rate < rep.ExcellentLine {
			midN++
		} else {
			goodN++
		}
	}
	sb.WriteString(fmt.Sprintf(`<div class="layer"><b>基础巩固（%d 人）</b>重做错题，完成对应知识点的课本例题与基础变式，安排同伴互助或面批。</div>`, weakN))
	sb.WriteString(fmt.Sprintf(`<div class="layer"><b>提升训练（%d 人）</b>订正错题并写清错因，完成 2–3 道中等变式题，重点训练审题与步骤完整。</div>`, midN))
	sb.WriteString(fmt.Sprintf(`<div class="layer"><b>拓展拔高（%d 人）</b>完成综合题或开放题，鼓励一题多解，并尝试给同学讲题。</div>`, goodN))
	sb.WriteString(`</div><div class="sign"><span>任课教师：____________</span><span>讲评日期：____________</span></div><div class="foot">由 Badseed 改试卷助手生成</div></div></body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
	_, _ = w.Write([]byte(sb.String()))
}

func examPct(v, total float64) float64 {
	if total <= 0 {
		return 0
	}
	return math.Round(v/total*1000) / 10
}
