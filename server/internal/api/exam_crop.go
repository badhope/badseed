package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"badseed.local/internal/store"
)

type examCropGradeIn struct {
	QuestionID string    `json:"question_id"`
	PageIndex  int       `json:"page_index"`
	BBox       []float64 `json:"bbox"`
	Answer     *string   `json:"answer"`
	Rubric     *string   `json:"rubric"`
	Title      *string   `json:"title"`
	MaxScore   *float64  `json:"max_score"`
	Model      string    `json:"model"`
	SaveOnly   bool      `json:"save_only"`
}

func (a *API) examPaperPagesList(p store.ExamPaper) []store.ExamPage {
	if len(p.Pages) > 0 {
		return p.Pages
	}
	if p.FileID != "" {
		return []store.ExamPage{{FileID: p.FileID, Name: p.FileName}}
	}
	return nil
}

// cropExamPage 按 0-1000 归一化坐标从预处理后的整页图裁出单题作答区，返回 JPEG 字节。
func (a *API) cropExamPage(u store.User, p store.ExamPaper, pageIndex int, bbox []float64) ([]byte, error) {
	pages := a.examPaperPagesList(p)
	if pageIndex < 0 || pageIndex >= len(pages) {
		return nil, fmt.Errorf("框选页码超出范围")
	}
	f, err := a.st.GetFile(u.ID, pages[pageIndex].FileID)
	if err != nil {
		return nil, fmt.Errorf("找不到这份答题卡的原图")
	}
	if f.Kind != "image" {
		return nil, fmt.Errorf("只有图片答题卡支持框选单题批改，PDF 请先拆成图片")
	}
	raw, err := os.ReadFile(filepath.Join(a.cfg.DataDir, "files", f.RelPath))
	if err != nil {
		return nil, fmt.Errorf("读取答题卡原图失败")
	}
	imgBytes := raw
	if processed, perr := a.processedExamImage(u.ID, f.ID, raw); perr == nil && len(processed) > 0 {
		imgBytes = processed
	}
	img, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return nil, fmt.Errorf("答题卡图片格式暂时无法裁剪：%v", err)
	}
	if bbox[2]-bbox[0] < 25 || bbox[3]-bbox[1] < 25 {
		return nil, fmt.Errorf("框选范围太小，请框住整道题的作答区")
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w < 2 || h < 2 {
		return nil, fmt.Errorf("答题卡图片尺寸异常")
	}
	x1 := bounds.Min.X + int(math.Round(bbox[0]/1000*float64(w)))
	y1 := bounds.Min.Y + int(math.Round(bbox[1]/1000*float64(h)))
	x2 := bounds.Min.X + int(math.Round(bbox[2]/1000*float64(w)))
	y2 := bounds.Min.Y + int(math.Round(bbox[3]/1000*float64(h)))
	// 留出少量边缘，避免把紧贴框线的手写作答裁掉。
	padX := maxInt(6, w*2/100)
	padY := maxInt(6, h*2/100)
	x1, y1 = maxInt(bounds.Min.X, x1-padX), maxInt(bounds.Min.Y, y1-padY)
	x2, y2 = minInt(bounds.Max.X, x2+padX), minInt(bounds.Max.Y, y2+padY)
	if x2-x1 < 12 || y2-y1 < 12 {
		return nil, fmt.Errorf("框选范围太小，请重新框选整道题的作答区")
	}
	crop := image.NewRGBA(image.Rect(0, 0, x2-x1, y2-y1))
	draw.Draw(crop, crop.Bounds(), img, image.Pt(x1, y1), draw.Src)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, crop, &jpeg.Options{Quality: 88}); err != nil {
		return nil, fmt.Errorf("裁剪图片失败")
	}
	return out.Bytes(), nil
}

// buildExamCropMessages 构造单题框选批改消息：只附裁剪后的这一题作答图，并要求只返回这一题。
func buildExamCropMessages(b store.ExamBatch, q store.ExamQuestion, qIndex int, cropJPEG []byte) []map[string]any {
	sys := systemExamPrompt + "\n\n本次批改规则（必须遵守）：\n" + examPresetPrompt(b.Preset)
	if t := examTemplateDefByID(b.SubjectTemplate); t.Instructions != "" {
		sys += "\n\n学科模板（" + t.Name + "）：" + t.Instructions
	}
	qj, _ := json.MarshalIndent([]store.ExamQuestion{q}, "", "  ")
	body := strings.Builder{}
	body.WriteString("老师已经在学生答题卡上框选了下面这道题的作答区域，附图就是该题作答区的裁剪图。\n")
	body.WriteString("请只批改这一道题，严格使用下面这道题当前的标准答案和评分细则（即使老师刚刚改过，也以这里为准）：\n")
	body.WriteString("- 考试：" + strings.TrimSpace(b.Title) + "\n")
	if b.Subject != "" {
		body.WriteString("- 学科：" + b.Subject + "\n")
	}
	if b.Grade != "" {
		body.WriteString("- 年级：" + b.Grade + "\n")
	}
	body.WriteString(fmt.Sprintf("- 本题：第%s题%s，满分 %s 分\n", q.No, func() string {
		if strings.TrimSpace(q.Title) != "" {
			return " · " + strings.TrimSpace(q.Title)
		}
		return ""
	}(), trimNum(q.MaxScore)))
	if strings.TrimSpace(b.Instructions) != "" {
		body.WriteString("- 老师补充要求（优先遵守）：" + b.Instructions + "\n")
	}
	body.WriteString("\n题目与评分细则（JSON）：\n")
	body.Write(qj)
	body.WriteString(fmt.Sprintf("\n\n硬性要求：\n1. items 只能返回 1 条，question_id 必须是 %q，no 必须是 %q。\n2. 只根据附图里这一道题的作答给分；图里没有出现的其他题不要猜、不要输出。\n3. student_answer 写图中学生实际写的内容（看不清就如实说明）；reason 写清得分或扣分依据；confidence 是 0-1 的把握度。\n4. 只返回规定的 JSON，不要输出 Markdown 代码块或额外解释。\n", q.ID, q.No))
	parts := []any{map[string]any{"type": "text", "text": body.String()}, map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(cropJPEG)}}}
	return []map[string]any{{"role": "system", "content": sys}, {"role": "user", "content": parts}}
}

// handleExamCropGrade 老师为某一题框选作答范围：可按新标准保存，或只把这块裁剪图交给视觉模型单题打分。
func (a *API) handleExamCropGrade(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := a.st.GetExamPaper(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "试卷不存在")
		return
	}
	if p.Result == nil || p.Status != examStatusDone {
		writeErr(w, 400, "这份试卷还没有完成整卷批改，不能单题框选打分")
		return
	}
	var in examCropGradeIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	b, err := a.st.GetExamBatch(u.ID, p.BatchID)
	if err != nil {
		writeErr(w, 404, "批改任务不存在")
		return
	}
	if a.examBusy(b.ID) {
		writeErr(w, 409, "正在批量批改中，稍后再单题框选打分")
		return
	}
	qIndex := -1
	for i, q := range b.Questions {
		if q.ID == in.QuestionID {
			qIndex = i
			break
		}
	}
	if qIndex < 0 {
		writeErr(w, 400, "找不到这道题")
		return
	}
	q := b.Questions[qIndex]
	standardChanged := false
	if in.Title != nil {
		v := strings.TrimSpace(*in.Title)
		if v != q.Title {
			q.Title = v
			standardChanged = true
		}
	}
	if in.Answer != nil {
		v := strings.TrimSpace(*in.Answer)
		if v != q.Answer {
			q.Answer = v
			standardChanged = true
		}
	}
	if in.Rubric != nil {
		v := strings.TrimSpace(*in.Rubric)
		if v != q.Rubric {
			q.Rubric = v
			standardChanged = true
		}
	}
	if in.MaxScore != nil && !math.IsNaN(*in.MaxScore) && !math.IsInf(*in.MaxScore, 0) && *in.MaxScore > 0 {
		v := math.Round(*in.MaxScore*100) / 100
		if v > 1000 {
			v = 1000
		}
		if math.Abs(v-q.MaxScore) > 0.001 {
			q.MaxScore = v
			standardChanged = true
		}
	}
	if standardChanged {
		b.Questions[qIndex] = q
		b.TotalScore = examTotal(b.Questions)
		if err := a.st.UpdateExamBatch(u.ID, b); err != nil {
			writeErr(w, 500, "保存题目给分标准失败")
			return
		}
	}
	// 标准答案或满分变化时同步当前试卷的题目满分，保证总分口径一致。
	for i := range p.Result.Items {
		if p.Result.Items[i].QuestionID == q.ID {
			p.Result.Items[i].MaxScore = q.MaxScore
			break
		}
	}
	if in.SaveOnly {
		if standardChanged {
			before := snapshotResult(p.Result)
			a.recomputeExamPaperTotals(b, &p)
			_ = a.st.UpdateExamPaper(u.ID, p)
			a.recordExamAudit(u, p, "给分标准", fmt.Sprintf("更新第%s题的答案/给分标准", q.No), before, snapshotResult(p.Result))
		}
		writeJSON(w, 200, map[string]any{"ok": true, "batch": b, "question": q, "paper": p})
		return
	}
	bbox := normalizeExamBBox(in.BBox)
	if bbox == nil {
		writeErr(w, 400, "请先在答题卡上框出这道题的作答范围")
		return
	}
	pageCount := examPaperPageCount(&p)
	if in.PageIndex < 0 || in.PageIndex >= pageCount {
		writeErr(w, 400, "框选页码超出范围")
		return
	}
	modelID := strings.TrimSpace(in.Model)
	if modelID == "" {
		modelID = b.Model
	}
	am, err := a.resolveExamModel(u, modelID)
	if err != nil {
		writeErr(w, 409, "模型不可用："+err.Error())
		return
	}
	if !am.Vision {
		writeErr(w, 400, "框选单题打分需要支持看图的视觉模型，请先到「设置 → 模型与能力」添加或切换视觉模型")
		return
	}
	cropBytes, err := a.cropExamPage(u, p, in.PageIndex, bbox)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	paying, releaseQuota := false, func() {}
	if !am.Own {
		rel, pay, qmsg := a.reservePlatformQuota(u, a.quoteHoldMicro(am.ID, 1500))
		if qmsg != "" {
			writeErr(w, 402, qmsg)
			return
		}
		paying, releaseQuota = pay, rel
	}
	defer releaseQuota()
	msgs := buildExamCropMessages(b, q, qIndex, cropBytes)
	content, _, usage, provID, err := a.agentComplete(context.Background(), am, msgs, nil, nil)
	if err != nil {
		writeErr(w, 502, a.examModelFailMsg(am, err))
		return
	}
	newRes, err := parseExamAIResult(content, []store.ExamQuestion{q}, am.ID, b.Preset)
	if err != nil || len(newRes.Items) == 0 {
		writeErr(w, 502, "模型没有返回可解析的单题评分，请重新框选或稍后再试")
		return
	}
	it := newRes.Items[0]
	it.QuestionID = q.ID
	it.No = q.No
	it.MaxScore = q.MaxScore
	it.Score = math.Round(math.Max(0, math.Min(q.MaxScore, it.Score))*100) / 100
	if it.No == "" {
		it.No = q.No
	}
	it.PageIndex = in.PageIndex
	it.BBox = bbox
	it.BBoxStatus = "confirmed"
	it.Flag = ""
	before := snapshotResult(p.Result)
	oldScore := 0.0
	found := false
	for i := range p.Result.Items {
		if p.Result.Items[i].QuestionID == q.ID {
			oldScore = p.Result.Items[i].Score
			p.Result.Items[i] = it
			found = true
			break
		}
	}
	if !found {
		p.Result.Items = append(p.Result.Items, it)
	}
	// 保持题目顺序与批改任务一致，避免单题结果跑到最后。
	ordered := make([]store.ExamItem, 0, len(p.Result.Items))
	used := map[string]bool{}
	for _, qq := range b.Questions {
		for _, x := range p.Result.Items {
			if !used[x.QuestionID] && x.QuestionID == qq.ID {
				ordered = append(ordered, x)
				used[x.QuestionID] = true
			}
		}
	}
	for _, x := range p.Result.Items {
		if !used[x.QuestionID] {
			ordered = append(ordered, x)
		}
	}
	p.Result.Items = ordered
	a.recomputeExamPaperTotals(b, &p)
	if err := a.st.UpdateExamPaper(u.ID, p); err != nil {
		writeErr(w, 500, "保存单题批改结果失败")
		return
	}
	detail := fmt.Sprintf("单题框选批改：第%s题 %s→%s", q.No, trimNum(oldScore), trimNum(it.Score))
	if standardChanged {
		detail += "（使用更新后的答案/给分标准）"
	}
	a.recordExamAudit(u, p, "单题框选批改", detail, before, snapshotResult(p.Result))
	// 记账与整卷批改同口径。
	pt, ct := usage.PromptTokens, usage.CompletionTokens
	if pt == 0 {
		pt = estTokens(strings.Join([]string{systemExamPrompt, string(cropBytes)}, "\n"))
	}
	if ct == 0 {
		ct = estTokens(content)
	}
	cost := int64(pt+ct) * a.st.GetPrice(am.ID) / 1000
	if cost < 0 {
		cost = 0
	}
	if paying && cost > 0 {
		a.chargePlatformUsage(u.ID, cost, "exam:"+p.ID, am.ID)
	}
	_ = a.st.AddUsageLog(store.UsageLog{UserID: u.ID, SessionID: "", ModelID: am.ID, ProviderID: provID, PromptTokens: pt, CompletionTokens: ct, CostMicro: cost, Route: "exam-grader-crop"})
	_ = a.st.IncrUsage(u.ID)
	writeJSON(w, 200, map[string]any{"ok": true, "paper": p, "item": it, "batch": b, "question": q, "old_score": oldScore, "standard_updated": standardChanged})
}
