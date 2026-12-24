package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"badseed.local/internal/store"
)

var (
	examJobCancelMu sync.Mutex
	examJobCanceled = map[string]bool{}
)

func examJobCanceledNow(id string) bool {
	examJobCancelMu.Lock()
	defer examJobCancelMu.Unlock()
	return examJobCanceled[id]
}

func markExamJobCanceled(id string) {
	examJobCancelMu.Lock()
	examJobCanceled[id] = true
	examJobCancelMu.Unlock()
}

func clearExamJobCanceled(id string) {
	examJobCancelMu.Lock()
	delete(examJobCanceled, id)
	examJobCancelMu.Unlock()
}

func (a *API) examUserByID(id int64) (store.User, error) {
	row, err := a.st.GetUserByID(id)
	if err != nil {
		return store.User{}, err
	}
	return store.User{ID: row.ID, Email: row.Email, Tier: row.Tier}, nil
}

func (a *API) examBusy(batchID string) bool {
	if a.examKeyRunning("batch:" + batchID) {
		return true
	}
	if j, _ := a.st.ActiveExamJob(batchID); j != nil {
		return true
	}
	return false
}

// enqueueExamJob 创建持久化任务并异步执行；同批次已有进行中的任务时返回错误。
func (a *API) enqueueExamJob(u store.User, b store.ExamBatch, papers []store.ExamPaper, questionIDs []string, modelID string, redoOCR bool, kind string) (store.ExamJob, error) {
	if a.examBusy(b.ID) {
		return store.ExamJob{}, errors.New("正在批改中，请等这一轮结束或先停止当前任务")
	}
	if len(papers) == 0 {
		return store.ExamJob{}, errors.New("没有需要批改的答题卡")
	}
	am, merr := a.resolveExamModel(u, modelID)
	if merr != nil {
		return store.ExamJob{}, errors.New("批改模型不可用：" + merr.Error())
	}
	needVision := false
	for _, p := range papers {
		if p.OCRText != "" {
			continue
		}
		pages := p.Pages
		if len(pages) == 0 && p.FileName != "" {
			pages = []store.ExamPage{store.ExamPage{Name: p.FileName}}
		}
		for _, pg := range pages {
			if kindOf(pg.Name) == "image" {
				needVision = true
				break
			}
		}
		if needVision {
			break
		}
	}
	if needVision && !am.Vision {
		return store.ExamJob{}, errors.New("当前没有可用的视觉模型，图片答题卡无法自动识别；请在「设置 → 模型与能力」添加支持看图的模型（自带 Key）后重试，或改用 PDF/文本答题卡")
	}
	ids := make([]string, 0, len(papers))
	for _, p := range papers {
		ids = append(ids, p.ID)
	}
	job, err := a.st.CreateExamJob(store.ExamJob{
		BatchID: b.ID, UserID: u.ID, Kind: kind, PaperIDs: ids, QuestionIDs: questionIDs,
		Model: strings.TrimSpace(modelID), RedoOCR: redoOCR, Status: "queued", Total: len(ids),
	})
	if err != nil {
		return store.ExamJob{}, err
	}
	examRunMu.Lock()
	examRunning["batch:"+b.ID] = true
	examRunMu.Unlock()
	go a.runExamJob(job.ID)
	return job, nil
}

func (a *API) runExamJob(jobID string) {
	job, err := a.st.GetExamJob(jobID)
	if err != nil {
		return
	}
	if job.Status == "done" || job.Status == "canceled" {
		return
	}
	job.Status = "running"
	job.Message = ""
	_ = a.st.UpdateExamJob(job)
	examRunMu.Lock()
	examRunning["batch:"+job.BatchID] = true
	examRunMu.Unlock()
	defer func() {
		clearExamJobCanceled(job.ID)
		examRunMu.Lock()
		delete(examRunning, "batch:"+job.BatchID)
		examRunMu.Unlock()
		_ = a.refreshExamBatchStatus(job.UserID, job.BatchID)
	}()

	batchTitle := "改试卷任务"
	finishJob := func(status, msg string) {
		j, err := a.st.GetExamJob(job.ID)
		if err == nil {
			j.Status = status
			j.Message = msg
			j.CancelRequest = false
			_ = a.st.UpdateExamJob(j)
			title := strings.TrimSpace(batchTitle)
			if title == "" {
				title = "改试卷任务"
			}
			var note string
			switch status {
			case "done":
				if j.ErrorCount > 0 {
					note = fmt.Sprintf("改试卷助手 ·《%s》批改完成：%d 份成功，%d 份失败。到「工具 → 改试卷助手」查看、重试失败卷并复核。", title, j.Done-j.ErrorCount, j.ErrorCount)
				} else {
					note = fmt.Sprintf("改试卷助手 ·《%s》已批改完成：共 %d 份，可去复核并导出成绩。", title, j.Done)
				}
			case "canceled":
				note = fmt.Sprintf("改试卷助手 ·《%s》已停止：已完成 %d/%d 份，可回任务继续批改。", title, j.Done, j.Total)
			case "error":
				note = fmt.Sprintf("改试卷助手 ·《%s》批改失败：%s", title, msg)
			}
			if note != "" {
				a.notifyUser(job.UserID, note, false)
			}
		}
	}
	u, err := a.examUserByID(job.UserID)
	if err != nil {
		finishJob("error", "找不到任务所属用户")
		return
	}
	b, err := a.st.GetExamBatch(u.ID, job.BatchID)
	if err != nil {
		finishJob("error", "批改任务已删除")
		return
	}
	batchTitle = b.Title
	am, err := a.resolveExamModel(u, job.Model)
	if err != nil {
		msg := "模型不可用：" + err.Error()
		for _, pid := range job.PaperIDs {
			if p, perr := a.st.GetExamPaper(u.ID, pid); perr == nil {
				p.Status = examStatusError
				p.Error = msg
				_ = a.st.UpdateExamPaper(u.ID, p)
			}
		}
		finishJob("error", msg)
		return
	}

	var mu sync.Mutex
	processed, errCount := 0, 0
	var wg sync.WaitGroup
	for _, pid := range job.PaperIDs {
		if examJobCanceledNow(job.ID) {
			break
		}
		wg.Add(1)
		go func(pid string) {
			defer wg.Done()
			select {
			case a.examSem <- struct{}{}:
				defer func() { <-a.examSem }()
			default:
				a.examSem <- struct{}{}
				defer func() { <-a.examSem }()
			}
			if examJobCanceledNow(job.ID) {
				return
			}
			p, err := a.st.GetExamPaper(u.ID, pid)
			if err != nil {
				mu.Lock()
				processed++
				errCount++
				mu.Unlock()
				return
			}
			if job.Kind == "partial" {
				if p.Status != examStatusDone || p.Result == nil {
					mu.Lock()
					processed++
					errCount++
					mu.Unlock()
					return
				}
				a.partialRegradePaperWithRetry(u, b, &p, am, job.QuestionIDs, job.RedoOCR, job.ID)
				if p.Result != nil {
					hasErr := false
					for _, f := range p.Result.Flags {
						if strings.HasPrefix(f, "局部重批失败") {
							hasErr = true
							break
						}
					}
					mu.Lock()
					processed++
					if hasErr {
						errCount++
					}
					mu.Unlock()
				}
			} else {
				if p.Status == examStatusDone && p.Result != nil {
					mu.Lock()
					processed++
					mu.Unlock()
					return
				}
				a.gradeOneExamPaperWithRetry(u, b, &p, am, job.RedoOCR, job.ID)
				mu.Lock()
				processed++
				if p.Status == examStatusError {
					errCount++
				}
				mu.Unlock()
			}
			mu.Lock()
			j, jerr := a.st.GetExamJob(job.ID)
			if jerr == nil {
				j.Done = processed
				j.ErrorCount = errCount
				_ = a.st.UpdateExamJob(j)
			}
			mu.Unlock()
		}(pid)
	}
	wg.Wait()

	j, _ := a.st.GetExamJob(job.ID)
	// 若有未执行的剩余 pending，任务被停止或提前退出。
	j.Done = processed
	j.ErrorCount = errCount
	_ = a.st.UpdateExamJob(j)
	if j.CancelRequest {
		finishJob("canceled", fmt.Sprintf("已停止，已完成 %d 份；未完成的试卷可点「继续批改」接着批。", processed))
	} else if errCount > 0 {
		finishJob("done", fmt.Sprintf("处理完成：%d 份成功，%d 份失败，可点「重试失败卷」。", processed-errCount, errCount))
	} else {
		finishJob("done", fmt.Sprintf("全部完成，共 %d 份。", processed))
	}
}

func isTransientExamError(msg string) bool {
	low := strings.ToLower(msg)
	for _, k := range []string{"429", "503", "502", "timeout", "超时", "rate limit", "过于频繁", "暂时不可用", "try again", "temporarily", "connection reset", "eof"} {
		if strings.Contains(low, k) {
			return true
		}
	}
	return false
}

func (a *API) gradeOneExamPaperWithRetry(u store.User, b store.ExamBatch, p *store.ExamPaper, am agentModel, redoOCR bool, jobID string) {
	cur := am
	for modelAttempt := 0; modelAttempt < 3; modelAttempt++ {
		for attempt := 0; attempt < 3; attempt++ {
			a.gradeOneExamPaper(u, b, p, cur, redoOCR)
			if p.Status != examStatusError {
				return
			}
			if !isTransientExamError(p.Error) || attempt == 2 || examJobCanceledNow(jobID) {
				break
			}
			wait := time.Duration(attempt+1) * 1500 * time.Millisecond
			time.Sleep(wait)
			if examJobCanceledNow(jobID) {
				return
			}
			p.Status = examStatusPending
			p.Error = ""
			_ = a.st.UpdateExamPaper(u.ID, *p)
		}
		if p.Status != examStatusError || !cur.Own || examJobCanceledNow(jobID) {
			return
		}
		// 自带模型额度耗尽/鉴权失败/模型不存在：已由调用链记冷却，这里自动换下一个健康模型重批，不让老师手工换模型重传。
		low := strings.ToLower(p.Error)
		fatal := strings.Contains(p.Error, "额度不足") || strings.Contains(low, "quota") || strings.Contains(low, "鉴权") || strings.Contains(low, "unauthorized") || strings.Contains(low, "forbidden") || strings.Contains(low, "不存在")
		if !fatal {
			return
		}
		next, err := a.resolveExamModel(u, "")
		if err != nil || next.ID == "" || next.ID == cur.ID {
			return
		}
		cur = next
		p.Status = examStatusPending
		p.Error = ""
		_ = a.st.UpdateExamPaper(u.ID, *p)
	}
}

func (a *API) partialRegradePaperWithRetry(u store.User, b store.ExamBatch, p *store.ExamPaper, am agentModel, qids []string, redoOCR bool, jobID string) {
	for attempt := 0; attempt < 2; attempt++ {
		a.partialRegradeExamPaper(u, b, p, am, qids, redoOCR)
		if p.Result == nil {
			return
		}
		failed := false
		for _, f := range p.Result.Flags {
			if strings.HasPrefix(f, "局部重批失败") {
				failed = true
				break
			}
		}
		if !failed || attempt == 1 || examJobCanceledNow(jobID) {
			return
		}
		time.Sleep(time.Duration(attempt+1) * 1500 * time.Millisecond)
	}
}

func (a *API) resumeExamJobs() {
	jobs, err := a.st.ListPendingExamJobs()
	if err != nil || len(jobs) == 0 {
		return
	}
	for _, j := range jobs {
		if j.Status == "running" {
			j.Status = "queued"
			j.CancelRequest = false
			_ = a.st.UpdateExamJob(j)
		}
		for _, pid := range j.PaperIDs {
			p, err := a.st.GetExamPaper(j.UserID, pid)
			if err == nil && (p.Status == examStatusOCR || p.Status == examStatusGrading) {
				p.Status = examStatusPending
				p.Error = ""
				_ = a.st.UpdateExamPaper(j.UserID, p)
			}
		}
		examRunMu.Lock()
		examRunning["batch:"+j.BatchID] = true
		examRunMu.Unlock()
		go a.runExamJob(j.ID)
	}
}

// ---------- 任务状态/停止/预估接口 ----------

func (a *API) handleExamCancelJob(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	job, _ := a.st.ActiveExamJob(b.ID)
	if job == nil {
		writeErr(w, 400, "当前没有正在进行的批改任务")
		return
	}
	markExamJobCanceled(job.ID)
	_ = a.st.CancelExamJob(job.ID)
	writeJSON(w, 200, map[string]any{"ok": true, "job_id": job.ID})
}

func (a *API) handleExamEstimate(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	papers, _ := a.st.ListExamPapers(u.ID, b.ID)
	pending, failed, done := 0, 0, 0
	for _, p := range papers {
		switch p.Status {
		case examStatusDone:
			done++
		case examStatusError:
			failed++
		default:
			pending++
		}
	}
	target := pending + failed
	modelID := strings.TrimSpace(b.Model)
	modelName := ""
	vision := false
	warning := ""
	if am, err := a.resolveExamModel(u, modelID); err == nil {
		modelID = am.ID
		modelName = am.Name
		vision = am.Vision
	} else {
		warning = "当前批改模型不可用：" + err.Error()
	}
	if modelID == "" && len(a.cfg.Models) > 0 {
		if len(a.cfg.Models) > 0 {
			modelID = a.cfg.Models[0].ID
		}
		modelName = a.cfg.Models[0].Name
	}
	if modelName == "" {
		if m, ok := a.modelByID(modelID); ok {
			modelName = m.Name
		} else {
			modelName = modelID
		}
	}
	needVision := false
	for _, p := range papers {
		if (p.Status == examStatusDone) || strings.TrimSpace(p.OCRText) != "" {
			continue
		}
		pages := p.Pages
		if len(pages) == 0 && p.FileName != "" {
			pages = []store.ExamPage{store.ExamPage{Name: p.FileName}}
		}
		for _, pg := range pages {
			if kindOf(pg.Name) == "image" {
				needVision = true
				break
			}
		}
		if needVision {
			break
		}
	}
	if warning == "" && needVision && !vision {
		warning = "当前没有可用的视觉模型，待批答题卡里的图片无法自动识别；请到「设置 → 模型与能力」添加带 Key 的视觉模型后重试"
	}
	pricePerK := a.st.GetPrice(modelID)
	tokens := 1300 + len(b.Questions)*110
	if vision {
		tokens = 1900 + len(b.Questions)*100
	}
	costPer := int64(tokens) * pricePerK / 1000
	totalCost := costPer * int64(target)
	minutes := 0.0
	if target > 0 {
		minutes = math.Ceil(float64(target)/4.0) * 6.0 / 60.0
	}
	writeJSON(w, 200, map[string]any{
		"pending": pending, "failed": failed, "done": done, "target": target,
		"model": modelID, "model_name": modelName, "vision": vision, "tokens_per_paper": tokens,
		"warning": warning, "estimated_cost_micro": totalCost, "estimated_minutes": math.Round(minutes*10) / 10,
		"concurrency": 4,
	})
}

// ---------- 花名册接口 ----------

func (a *API) handleExamRosterUpload(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	if a.examBusy(b.ID) {
		writeErr(w, 409, "正在批改中，请稍后再更新名单")
		return
	}
	var roster []store.ExamRosterStudent
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/") {
		r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			writeErr(w, 400, "名单文件太大")
			return
		}
		var f multipart.File
		var hdr *multipart.FileHeader
		var err error
		f, hdr, err = r.FormFile("file")
		if err != nil {
			writeErr(w, 400, "请选择 CSV 或 Excel 名单")
			return
		}
		defer f.Close()
		data, _ := io.ReadAll(io.LimitReader(f, 8<<20))
		roster, err = parseRosterFile(hdr.Filename, data)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	} else {
		var in struct {
			Text     string                    `json:"text"`
			Students []store.ExamRosterStudent `json:"students"`
		}
		if err := readJSON(r, &in); err != nil {
			writeErr(w, 400, "参数错误")
			return
		}
		if len(in.Students) > 0 {
			rows := [][]string{{"学号", "姓名"}}
			for _, s := range in.Students {
				rows = append(rows, []string{s.StudentNo, s.Name})
			}
			var err error
			roster, err = parseRosterRows(rows)
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
		} else {
			var err error
			roster, err = parseRosterCSV([]byte(in.Text))
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
		}
	}
	b.Roster = roster
	if err := a.st.UpdateExamBatch(u.ID, b); err != nil {
		writeErr(w, 500, "保存名单失败")
		return
	}
	papers, _ := a.st.ListExamPapers(u.ID, b.ID)
	check := buildRosterCheck(b, papers)
	updated, _ := a.st.GetExamBatch(u.ID, b.ID)
	writeJSON(w, 200, map[string]any{"batch": updated, "roster": roster, "roster_check": check})
}

func (a *API) handleExamRosterDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	b.Roster = []store.ExamRosterStudent{}
	if err := a.st.UpdateExamBatch(u.ID, b); err != nil {
		writeErr(w, 500, "清空名单失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- 审计、撤销与批量改分 ----------

func snapshotResult(r *store.ExamResult) string {
	if r == nil {
		return ""
	}
	b, _ := json.Marshal(r)
	return string(b)
}

func (a *API) recordExamAudit(u store.User, p store.ExamPaper, action, detail, before, after string) {
	_, _ = a.st.AddExamAudit(store.ExamAudit{PaperID: p.ID, BatchID: p.BatchID, UserID: u.ID, Action: action, Detail: detail, BeforeResult: before, AfterResult: after})
}

func (a *API) handleExamPaperAudits(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := a.st.GetExamPaper(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "试卷不存在")
		return
	}
	audits, _ := a.st.ListExamAudits(u.ID, p.ID, 30)
	out := make([]map[string]any, 0, len(audits))
	for _, x := range audits {
		out = append(out, map[string]any{"id": x.ID, "action": x.Action, "detail": x.Detail, "undone": x.Undone, "created_at": x.CreatedAt})
	}
	writeJSON(w, 200, map[string]any{"audits": out, "can_undo": len(audits) > 0 && !audits[0].Undone})
}

func (a *API) handleExamPaperUndo(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := a.st.GetExamPaper(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "试卷不存在")
		return
	}
	if p.Result == nil {
		writeErr(w, 400, "这份试卷还没有可撤销的修改")
		return
	}
	au, err := a.st.LatestUndoableExamAudit(u.ID, p.ID)
	if err != nil || strings.TrimSpace(au.BeforeResult) == "" {
		writeErr(w, 400, "没有可撤销的修改记录")
		return
	}
	var prev store.ExamResult
	if err := json.Unmarshal([]byte(au.BeforeResult), &prev); err != nil {
		writeErr(w, 500, "撤销记录损坏，无法恢复")
		return
	}
	b, err := a.st.GetExamBatch(u.ID, p.BatchID)
	if err != nil {
		writeErr(w, 404, "批改任务不存在")
		return
	}
	p.Result = &prev
	a.recomputeExamPaperTotals(b, &p)
	_ = a.st.UpdateExamPaper(u.ID, p)
	_ = a.st.MarkExamAuditUndone(u.ID, au.ID)
	writeJSON(w, 200, map[string]any{"paper": p, "undo": au.Detail})
}

func (a *API) handleExamBatchScore(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	if a.examBusy(b.ID) {
		writeErr(w, 409, "正在批改中，请稍后再批量改分")
		return
	}
	var in struct {
		QuestionID string  `json:"question_id"`
		Mode       string  `json:"mode"` // full | score | zero | total | add | sub
		Value      float64 `json:"value"`
		OnlyReview bool    `json:"only_review"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	mode := strings.TrimSpace(in.Mode)
	qmap := map[string]store.ExamQuestion{}
	for _, qq := range b.Questions {
		qmap[qq.ID] = qq
	}
	var q store.ExamQuestion
	needQuestion := mode == "full" || mode == "score"
	if needQuestion {
		qq, exists := qmap[strings.TrimSpace(in.QuestionID)]
		if !exists {
			writeErr(w, 400, "请选择要调整的题目")
			return
		}
		q = qq
	}
	label := map[string]string{
		"full": "设为满分", "score": "设为 " + trimNum(in.Value) + " 分", "zero": "客观题清零",
		"total": "总分统一设为 " + trimNum(in.Value) + " 分", "add": "每题加 " + trimNum(in.Value) + " 分", "sub": "每题减 " + trimNum(in.Value) + " 分",
	}[mode]
	if label == "" {
		writeErr(w, 400, "不支持的批量改分方式")
		return
	}
	if (mode == "score" || mode == "total") && (in.Value < 0 || in.Value > b.TotalScore) {
		writeErr(w, 400, "目标分数超出范围")
		return
	}
	papers, _ := a.st.ListExamPapers(u.ID, b.ID)
	changed := 0
	for i := range papers {
		p := papers[i]
		if p.Status != examStatusDone || p.Result == nil || (in.OnlyReview && !(len(p.Result.Flags) > 0 || p.Result.Confidence < 0.6)) {
			continue
		}
		before := snapshotResult(p.Result)
		modified := false
		detail := ""
		switch mode {
		case "full", "score":
			target := q.MaxScore
			if mode == "score" {
				target = in.Value
			}
			for k := range p.Result.Items {
				it := &p.Result.Items[k]
				if it.QuestionID != q.ID {
					continue
				}
				ns := math.Round(math.Max(0, math.Min(q.MaxScore, target))*100) / 100
				if ns != it.Score {
					detail = fmt.Sprintf("第 %s 题批量改分（%s → %s）", q.No, trimNum(it.Score), trimNum(ns))
					it.Score = ns
					modified = true
				}
				it.MaxScore = q.MaxScore
				it.Flag = ""
				break
			}
		case "zero":
			for k := range p.Result.Items {
				it := &p.Result.Items[k]
				qq := qmap[it.QuestionID]
				if !isObjectiveQuestion(qq) || it.Score == 0 {
					continue
				}
				it.Score = 0
				it.Flag = ""
				modified = true
			}
			detail = "客观题批量清零"
		case "total":
			newAdjust := math.Round((in.Value-p.Result.RawScore)*100) / 100
			if math.Abs(newAdjust-p.Result.AdjustScore) > 0.0001 {
				detail = fmt.Sprintf("总分批量调整（%s → %s）", trimNum(p.Result.TotalScore), trimNum(in.Value))
				p.Result.AdjustScore = newAdjust
				p.Result.AdjustReason = "批量改分：总分设为 " + trimNum(in.Value)
				modified = true
			}
		case "add", "sub":
			delta := in.Value
			if mode == "sub" {
				delta = -in.Value
			}
			for k := range p.Result.Items {
				it := &p.Result.Items[k]
				qq := qmap[it.QuestionID]
				maxScore := it.MaxScore
				if qq.MaxScore > 0 {
					maxScore = qq.MaxScore
				}
				ns := math.Round(math.Max(0, math.Min(maxScore, it.Score+delta))*100) / 100
				if ns != it.Score {
					it.Score = ns
					it.Flag = ""
					modified = true
				}
			}
			detail = "全班每题" + label
		}
		if !modified {
			continue
		}
		a.recomputeExamPaperTotals(b, &p)
		if err := a.st.UpdateExamPaper(u.ID, p); err != nil {
			continue
		}
		a.recordExamAudit(u, p, "批量改分", detail, before, snapshotResult(p.Result))
		changed++
	}
	writeJSON(w, 200, map[string]any{"ok": true, "changed": changed})
}

// ---------- 原件保留期自动清理 ----------

func (a *API) examMaintenanceLoop() {
	time.Sleep(90 * time.Second)
	a.cleanupExpiredExamFiles()
	a.runExamRemindersAt(time.Now().Unix())
	lastCleanup := time.Now()
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for now := range ticker.C {
		if now.Sub(lastCleanup) >= 6*time.Hour {
			a.cleanupExpiredExamFiles()
			lastCleanup = now
		}
		a.runExamRemindersAt(now.Unix())
	}
}

func examDeadlineLabel(ts int64) string {
	return time.Unix(ts, 0).In(time.FixedZone("CST", 8*3600)).Format("01-02 15:04")
}

// runExamRemindersAt 检查所有批改任务的未复核试卷并写站内提醒：
//   - 设了复核截止时间：提前 24 小时提醒一次，过截止时间后再提醒一次；
//   - 没设截止时间：批改完成超过 24 小时仍有未复核试卷时，每周提醒一次。
func (a *API) runExamRemindersAt(now int64) {
	batches, err := a.st.ListAllExamBatches()
	if err != nil {
		return
	}
	for _, b := range batches {
		papers, err := a.st.ListExamPapers(b.UserID, b.ID)
		if err != nil || len(papers) == 0 {
			continue
		}
		unreviewed := 0
		done := 0
		for _, p := range papers {
			if p.Status != examStatusDone || p.Result == nil {
				continue
			}
			done++
			if !p.Result.Reviewed {
				unreviewed++
			}
		}
		if done == 0 || unreviewed == 0 {
			continue
		}
		name := strings.TrimSpace(b.Title)
		if name == "" {
			name = "未命名考试"
		}
		if b.ReviewDeadline > 0 {
			deadline := b.ReviewDeadline
			ref := fmt.Sprintf("%d", deadline)
			switch {
			case now >= deadline && now <= deadline+7*86400:
				if a.st.ClaimExamReminder(b.UserID, b.ID, "deadline_passed", ref, now) {
					a.notifyUser(b.UserID, fmt.Sprintf("「%s」已过复核截止时间（%s），还有 %d 份试卷没有复核，请尽快到「工具 → 改试卷助手」处理。", name, examDeadlineLabel(deadline), unreviewed), true)
				}
			case now < deadline && deadline-now <= 24*3600:
				if a.st.ClaimExamReminder(b.UserID, b.ID, "deadline_soon", ref, now) {
					a.notifyUser(b.UserID, fmt.Sprintf("「%s」将在 24 小时内到复核截止时间（%s），还有 %d 份试卷没有复核，记得去「工具 → 改试卷助手」完成复核。", name, examDeadlineLabel(deadline), unreviewed), true)
				}
			}
			continue
		}
		if now-b.UpdatedAt >= 24*3600 {
			week := fmt.Sprintf("%d", now/(7*86400))
			if a.st.ClaimExamReminder(b.UserID, b.ID, "unreviewed_weekly", week, now) {
				a.notifyUser(b.UserID, fmt.Sprintf("「%s」批改完成已超过 24 小时，还有 %d 份试卷没有复核，到「工具 → 改试卷助手」看看吧。", name, unreviewed), false)
			}
		}
	}
}

func (a *API) cleanupExpiredExamFiles() {
	batches, err := a.st.ListAllExamBatches()
	if err != nil {
		return
	}
	now := time.Now().Unix()
	for _, b := range batches {
		days := b.RetentionDays
		if days <= 0 {
			days = 30
		}
		cutoff := now - int64(days)*86400
		papers, err := a.st.ListExamPapers(b.UserID, b.ID)
		if err != nil {
			continue
		}
		for _, p := range papers {
			if p.UpdatedAt >= cutoff {
				continue
			}
			if p.FileID == "" && len(p.Pages) == 0 && p.OCRText == "" {
				continue
			}
			// 删除磁盘与原文件记录，保留成绩与评语，清空 OCR 文本。
			fids := []string{}
			if p.FileID != "" {
				fids = append(fids, p.FileID)
			}
			for _, pg := range p.Pages {
				if pg.FileID != "" && pg.FileID != p.FileID {
					fids = append(fids, pg.FileID)
				}
			}
			for _, fid := range fids {
				a.removeExamVisionCache(b.UserID, fid)
				if f, err := a.st.GetFile(b.UserID, fid); err == nil {
					_ = os.Remove(filepath.Join(a.cfg.DataDir, "files", f.RelPath))
					_ = a.st.DeleteFile(b.UserID, fid)
				}
			}
			p.FileID = ""
			p.Pages = nil
			p.OCRText = ""
			_ = a.st.UpdateExamPaper(b.UserID, p)
		}
	}
}

// ---------- 后台列表与其他接口辅助 ----------

func (a *API) handleExamJobs(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	jobs, _ := a.st.ListExamJobs(b.ID, 12)
	active, _ := a.st.ActiveExamJob(b.ID)
	writeJSON(w, 200, map[string]any{"jobs": jobs, "active": active})
}
