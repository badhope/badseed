package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"badseed.local/internal/store"
)

func TestExamObjectiveScoringRules(t *testing.T) {
	choice := store.ExamQuestion{ID: "c1", No: "1", Type: "choice", MaxScore: 5, Answer: "A"}
	score, _, ok := scoreObjectiveAnswer(choice, " A ")
	if !ok || score != 5 {
		t.Fatalf("choice correct: score=%v ok=%v", score, ok)
	}
	score, _, ok = scoreObjectiveAnswer(choice, "B")
	if !ok || score != 0 {
		t.Fatalf("choice wrong should 0: %v %v", score, ok)
	}
	multiSub := store.ExamQuestion{ID: "c2", No: "2", Type: "choice", MaxScore: 6, Answer: "(1)A (2)C (3)B"}
	score, _, ok = scoreObjectiveAnswer(multiSub, "(1)A (2)D (3)B")
	if !ok || math.Abs(score-4) > 0.001 {
		t.Fatalf("multi-sub choice want 4, got %v ok=%v", score, ok)
	}
	fill := store.ExamQuestion{ID: "f1", No: "3", Type: "fill", MaxScore: 6, Answer: "12|3/5"}
	score, _, ok = scoreObjectiveAnswer(fill, "12|0.6")
	if !ok || score != 6 {
		t.Fatalf("fraction equivalent fill want 6, got %v", score)
	}
	score, _, _ = scoreObjectiveAnswer(fill, "12|1")
	if math.Abs(score-3) > 0.001 {
		t.Fatalf("half fill want 3, got %v", score)
	}
	judge := store.ExamQuestion{ID: "j1", No: "4", Type: "judgment", MaxScore: 2, Answer: "正确"}
	score, _, ok = scoreObjectiveAnswer(judge, "√")
	if !ok || score != 2 {
		t.Fatalf("judgment symbol should match: %v %v", score, ok)
	}
	if normalizePresetScore(4, 10, "right_wrong") != 5 || normalizePresetScore(9, 10, "right_wrong") != 10 {
		t.Fatal("right_wrong should snap to half/full")
	}
}

func TestExamReportAndXLSXWorkbook(t *testing.T) {
	b := store.ExamBatch{
		ID: "b1", Title: "单元测验", Subject: "数学", Grade: "高一", ClassName: "1 班",
		Preset: "standard", TotalScore: 100, PassLine: 60, ExcellentLine: 85, Watermark: true,
		GradeBands: []store.ExamGradeBand{{Label: "A", MinRate: 90}, {Label: "B", MinRate: 80}, {Label: "C", MinRate: 60}, {Label: "D", MinRate: 0}},
		Questions: []store.ExamQuestion{
			{ID: "q1", No: "1", Title: "选择", Type: "choice", Knowledge: "集合", MaxScore: 40, Answer: "A"},
			{ID: "q2", No: "2", Title: "解答", Type: "essay", Knowledge: "函数", MaxScore: 60, Answer: "x=3"},
		},
	}
	mkPaper := func(id, name string, s1, s2 float64, status string) store.ExamPaper {
		p := store.ExamPaper{ID: id, BatchID: "b1", StudentName: name, Status: examStatusDone}
		p.Result = &store.ExamResult{Items: []store.ExamItem{
			{QuestionID: "q1", No: "1", Score: s1, MaxScore: 40, Confidence: 0.95, Reason: "ok"},
			{QuestionID: "q2", No: "2", Score: s2, MaxScore: 60, Confidence: 0.8, Reason: "步骤完整"},
		}}
		p.TotalScore = s1 + s2
		p.Result.TotalScore = p.TotalScore
		p.Result.RawScore = p.TotalScore
		if status != "" {
			p.Result.SpecialStatus = status
		}
		return p
	}
	papers := []store.ExamPaper{
		mkPaper("p1", "张三", 40, 50, ""),
		mkPaper("p2", "李四", 20, 30, ""),
		mkPaper("p3", "王五", 40, 50, "absent"),
	}
	rep := buildExamReport(b, papers)
	if rep.Countable != 2 || rep.Excluded != 1 {
		t.Fatalf("countable/excluded = %d/%d", rep.Countable, rep.Excluded)
	}
	if math.Abs(rep.Avg-70) > 0.01 || rep.Max != 90 || rep.Min != 50 || rep.Median != 70 {
		t.Fatalf("stats wrong: avg=%v max=%v min=%v median=%v", rep.Avg, rep.Max, rep.Min, rep.Median)
	}
	if math.Abs(rep.PassRate-50) > 0.01 || math.Abs(rep.ExcellentRate-50) > 0.01 {
		t.Fatalf("rate wrong: pass=%v excellent=%v", rep.PassRate, rep.ExcellentRate)
	}
	if len(rep.Knowledge) != 2 {
		t.Fatalf("knowledge stats want 2, got %d", len(rep.Knowledge))
	}
	var buf bytes.Buffer
	if err := writeExamXLSX(&buf, b, papers, rep, "测试学校"); err != nil {
		t.Fatalf("xlsx write failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("xlsx is not a valid zip: %v", err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, need := range []string{"[Content_Types].xml", "xl/workbook.xml", "xl/worksheets/sheet1.xml", "xl/worksheets/sheet5.xml"} {
		if !names[need] {
			t.Fatalf("xlsx missing %s", need)
		}
	}
	var wb string
	for _, f := range zr.File {
		if f.Name == "xl/workbook.xml" {
			rc, _ := f.Open()
			bs, _ := io.ReadAll(rc)
			rc.Close()
			wb = string(bs)
		}
	}
	for _, sheet := range []string{"成绩总表", "逐题明细", "题目分析", "班级报告", "学生反馈"} {
		if !strings.Contains(wb, sheet) {
			t.Fatalf("workbook missing sheet %q", sheet)
		}
	}
}

func TestRosterParseAndCheck(t *testing.T) {
	roster, err := parseRosterCSV([]byte("学号,姓名\n1001,张三\n1002,李四\n1003,王五\n"))
	if err != nil || len(roster) != 3 {
		t.Fatalf("roster parse: len=%d err=%v", len(roster), err)
	}
	b := store.ExamBatch{ID: "b1", Roster: roster}
	papers := []store.ExamPaper{
		{ID: "p1", BatchID: "b1", StudentNo: "1001", StudentName: "张三", Status: examStatusDone},
		{ID: "p2", BatchID: "b1", StudentNo: "1001", StudentName: "张三", Status: examStatusDone},
		{ID: "p3", BatchID: "b1", StudentNo: "1004", StudentName: "赵六", Status: examStatusDone},
	}
	check := buildRosterCheck(b, papers)
	if check.Matched != 0 || check.Missing != 2 || check.Duplicate != 1 || len(check.Extras) != 1 {
		t.Fatalf("roster check mismatch: matched=%d missing=%d dup=%d extras=%d", check.Matched, check.Missing, check.Duplicate, len(check.Extras))
	}
}

func TestRosterAmbiguousNameDoesNotDuplicate(t *testing.T) {
	b := store.ExamBatch{ID: "b2", Roster: []store.ExamRosterStudent{{StudentNo: "1001", Name: "张三"}, {StudentNo: "1005", Name: "张三"}}}
	papers := []store.ExamPaper{
		{ID: "p1", BatchID: "b2", StudentName: "张三", Status: examStatusDone},
		{ID: "p2", BatchID: "b2", StudentNo: "1005", StudentName: "张三", Status: examStatusDone},
	}
	check := buildRosterCheck(b, papers)
	// 无学号的张三同名无法区分：不应错配给 1005 导致重复。
	if check.Duplicate != 0 {
		t.Fatalf("ambiguous name should not match numbered entry, got duplicate=%d", check.Duplicate)
	}
	if check.Matched != 1 || check.Missing != 1 || len(check.Extras) != 1 {
		t.Fatalf("want matched=1 missing=1 extras=1, got %d/%d/%d", check.Matched, check.Missing, len(check.Extras))
	}
}

func TestExamReviewAuditUndoAndBatchScoreAPI(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	a.examSem = make(chan struct{}, 4)
	tok := makeToken(t, st, u, "full")
	b, err := st.CreateExamBatch(store.ExamBatch{
		UserID: u.ID, Title: "API 测试", TotalScore: 20, Preset: "standard", Status: "done",
		Questions: []store.ExamQuestion{
			{ID: "q1", No: "1", Title: "选择", Type: "choice", MaxScore: 10, Answer: "A"},
			{ID: "q2", No: "2", Title: "解答", Type: "essay", MaxScore: 10, Answer: "x=2"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.AddExamPaper(store.ExamPaper{
		BatchID: b.ID, UserID: u.ID, StudentName: "张三", StudentNo: "1001", Status: examStatusDone,
	})
	if err != nil {
		t.Fatal(err)
	}
	p.Result = &store.ExamResult{Items: []store.ExamItem{
		{QuestionID: "q1", No: "1", Score: 10, MaxScore: 10, Objective: true, StudentAnswer: "A", Confidence: 0.95},
		{QuestionID: "q2", No: "2", Score: 6, MaxScore: 10, Confidence: 0.7},
	}, TotalScore: 16, RawScore: 16, Confidence: 0.825}
	p.TotalScore = 16
	p.Confidence = 0.825
	if err := st.UpdateExamPaper(u.ID, p); err != nil {
		t.Fatal(err)
	}
	body := `{"items":[{"question_id":"q1","score":10},{"question_id":"q2","score":8}],"feedback":"很棒","adjust_score":1,"adjust_reason":"卷面","special_status":""}`
	req := httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/papers/"+p.ID+"/review", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("review status=%d body=%s", rec.Code, rec.Body.String())
	}
	var reviewResp struct {
		Paper  store.ExamPaper   `json:"paper"`
		Audits []store.ExamAudit `json:"audits"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &reviewResp); err != nil {
		t.Fatal(err)
	}
	if math.Abs(reviewResp.Paper.TotalScore-19) > 0.001 || len(reviewResp.Audits) != 1 {
		t.Fatalf("review result wrong: total=%v audits=%d", reviewResp.Paper.TotalScore, len(reviewResp.Audits))
	}
	// 撤销上一步，恢复到 16 分。
	req2 := httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/papers/"+p.ID+"/undo", nil)
	req2.Header.Set("Authorization", "Bearer "+tok)
	rec2 := httptest.NewRecorder()
	a.mux.ServeHTTP(rec2, req2)
	if rec2.Code != 200 {
		t.Fatalf("undo status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	got, _ := st.GetExamPaper(u.ID, p.ID)
	if got.Result == nil || math.Abs(got.TotalScore-16) > 0.001 {
		t.Fatalf("undo should restore 16, got %v", got.TotalScore)
	}
	// 批量把第 2 题设为 9 分。
	req3 := httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/batches/"+b.ID+"/batch-score", strings.NewReader(`{"mode":"score","question_id":"q2","value":9}`))
	req3.Header.Set("Content-Type", "application/json")
	req3.Header.Set("Authorization", "Bearer "+tok)
	rec3 := httptest.NewRecorder()
	a.mux.ServeHTTP(rec3, req3)
	if rec3.Code != 200 {
		t.Fatalf("batch-score status=%d body=%s", rec3.Code, rec3.Body.String())
	}
	got, _ = st.GetExamPaper(u.ID, p.ID)
	if got.Result == nil || got.Result.Items[1].Score != 9 || math.Abs(got.TotalScore-19) > 0.001 {
		t.Fatalf("batch score failed: %+v", got.Result)
	}
	// XLSX 导出应返回有效 zip。
	req4 := httptest.NewRequest(http.MethodGet, "/api/specialties/exam-grader/batches/"+b.ID+"/export.xlsx", nil)
	req4.Header.Set("Authorization", "Bearer "+tok)
	rec4 := httptest.NewRecorder()
	a.mux.ServeHTTP(rec4, req4)
	if rec4.Code != 200 || !bytes.HasPrefix(rec4.Body.Bytes(), []byte("PK")) {
		t.Fatalf("xlsx export status=%d len=%d", rec4.Code, rec4.Body.Len())
	}
}

func TestExamUploadQualityAndAnswerSheetAPI(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	a.cfg.MaxUploadBytes = 20 << 20
	tok := makeToken(t, st, u, "full")
	b, err := st.CreateExamBatch(store.ExamBatch{
		UserID: u.ID, Title: "期中数学", Subject: "数学", Grade: "高一", TotalScore: 100, Preset: "standard", Status: "draft",
		Questions: []store.ExamQuestion{
			{ID: "q1", No: "1", Title: "选择题", Type: "choice", MaxScore: 20, Answer: "A"},
			{ID: "q2", No: "2", Title: "解答题", Type: "essay", MaxScore: 80, Answer: "x=2"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	img := encodeTestJPEG(t, makeSyntheticExamPage(1200, 1600), 90)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("files", "张三.jpg")
	_, _ = fw.Write(img)
	_ = mw.WriteField("split_pdf", "1")
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/batches/"+b.ID+"/papers", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	var up struct {
		Papers []store.ExamPaper `json:"papers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &up); err != nil {
		t.Fatal(err)
	}
	if len(up.Papers) != 1 || up.Papers[0].Quality == nil {
		t.Fatalf("upload should return quality: %s", rec.Body.String())
	}
	if up.Papers[0].Quality.Score < 80 || up.Papers[0].Quality.Level != "good" {
		t.Fatalf("synthetic sharp sheet quality unexpected: %+v", up.Papers[0].Quality)
	}
	// 试卷详情重新读取后质量仍持久化
	got, _ := st.GetExamPaper(u.ID, up.Papers[0].ID)
	if got.Quality == nil || got.Quality.Score != up.Papers[0].Quality.Score {
		t.Fatalf("quality not persisted: %+v", got.Quality)
	}
	// 可打印答题卡模板
	req2 := httptest.NewRequest(http.MethodGet, "/api/specialties/exam-grader/batches/"+b.ID+"/answer-sheet", nil)
	req2.Header.Set("Authorization", "Bearer "+tok)
	rec2 := httptest.NewRecorder()
	a.mux.ServeHTTP(rec2, req2)
	htmlBody := rec2.Body.String()
	if rec2.Code != 200 || !strings.Contains(rec2.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("answer-sheet status=%d ct=%s", rec2.Code, rec2.Header().Get("Content-Type"))
	}
	for _, need := range []string{"期中数学", "姓名", "学号", "第 1 题", "第 2 题", "打印 / 另存 PDF", "@page"} {
		if !strings.Contains(htmlBody, need) {
			t.Fatalf("answer sheet missing %q", need)
		}
	}
}

func TestExamStudentArchiveAndReviewHandoutAPI(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	mkBatch := func(title string, created int64, q1Score, q2Score float64, q1Know, q2Know string) store.ExamBatch {
		b, err := st.CreateExamBatch(store.ExamBatch{
			UserID: u.ID, Title: title, Subject: "数学", Grade: "高一", ClassName: "1 班", TotalScore: 100, Preset: "standard", Status: "done", CreatedAt: created,
			Questions: []store.ExamQuestion{
				{ID: "q1", No: "1", Title: "选择", Type: "choice", Knowledge: q1Know, MaxScore: 40, Answer: "A"},
				{ID: "q2", No: "2", Title: "解答", Type: "essay", Knowledge: q2Know, MaxScore: 60, Answer: "x=2", Rubric: "列式 3 分，求解 2 分"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		p, err := st.AddExamPaper(store.ExamPaper{BatchID: b.ID, UserID: u.ID, StudentName: "张三", StudentNo: "1001", Status: examStatusDone})
		if err != nil {
			t.Fatal(err)
		}
		p.Result = &store.ExamResult{
			Items: []store.ExamItem{
				{QuestionID: "q1", No: "1", Score: q1Score, MaxScore: 40, Confidence: 0.9, Reason: "基础题", Evidence: "A", StudentAnswer: "A"},
				{QuestionID: "q2", No: "2", Score: q2Score, MaxScore: 60, Confidence: 0.8, Reason: "步骤不完整", Evidence: "x=2"},
			},
			TotalScore: q1Score + q2Score, RawScore: q1Score + q2Score, Confidence: 0.85, Feedback: "继续努力", Grade: "B",
		}
		p.TotalScore = q1Score + q2Score
		p.Confidence = 0.85
		if err := st.UpdateExamPaper(u.ID, p); err != nil {
			t.Fatal(err)
		}
		// 同场加一名同学用于排名
		if p2, err := st.AddExamPaper(store.ExamPaper{BatchID: b.ID, UserID: u.ID, StudentName: "李四", StudentNo: "1002", Status: examStatusDone, TotalScore: 95}); err == nil {
			p2.Result = &store.ExamResult{Items: []store.ExamItem{}, TotalScore: 95, RawScore: 95}
			_ = st.UpdateExamPaper(u.ID, p2)
		}
		return b
	}
	b1 := mkBatch("第一次月考", 100, 30, 40, "函数", "几何")
	mkBatch("期中考试", 200, 38, 52, "函数", "几何")
	// 存档档案
	req := httptest.NewRequest(http.MethodGet, "/api/specialties/exam-grader/students?student_no=1001", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("archive status=%d body=%s", rec.Code, rec.Body.String())
	}
	var arc struct {
		Archive examStudentArchive `json:"archive"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &arc); err != nil {
		t.Fatal(err)
	}
	if len(arc.Archive.Records) != 2 || arc.Archive.Name != "张三" {
		t.Fatalf("archive records wrong: %+v", arc.Archive)
	}
	if math.Abs(arc.Archive.AvgRate-80) > 0.2 {
		t.Fatalf("avg rate want 80, got %v", arc.Archive.AvgRate)
	}
	if arc.Archive.Trend != "up" {
		t.Fatalf("trend want up, got %q", arc.Archive.Trend)
	}
	if len(arc.Archive.Knowledge) != 2 {
		t.Fatalf("knowledge want 2, got %d", len(arc.Archive.Knowledge))
	}
	if arc.Archive.Records[0].Rank != 2 || arc.Archive.Records[0].Countable != 2 {
		t.Fatalf("rank wrong: %+v", arc.Archive.Records[0])
	}
	// 讲评课讲义
	req2 := httptest.NewRequest(http.MethodGet, "/api/specialties/exam-grader/batches/"+b1.ID+"/review-handout", nil)
	req2.Header.Set("Authorization", "Bearer "+tok)
	rec2 := httptest.NewRecorder()
	a.mux.ServeHTTP(rec2, req2)
	htmlBody := rec2.Body.String()
	if rec2.Code != 200 || !strings.Contains(rec2.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("handout status=%d ct=%s", rec2.Code, rec2.Header().Get("Content-Type"))
	}
	for _, need := range []string{"第一次月考", "讲评课讲义", "重点讲评题目", "讲评建议", "薄弱知识点", "课后分层安排建议", "第 2 题"} {
		if !strings.Contains(htmlBody, need) {
			t.Fatalf("handout missing %q", need)
		}
	}
}

func TestExamQuestionBankCRUDAndIsolation(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	body := map[string]any{
		"name": "高一数学·函数专题题库", "subject": "数学", "grade": "高一", "preset": "strict",
		"instructions": "步骤分从严", "subject_template": "math_steps", "pass_line": 65, "excellent_line": 88,
		"questions": []map[string]any{
			{"no": "1", "title": "选择", "type": "choice", "max_score": 40, "answer": "A", "rubric": "选 A 得 40"},
			{"no": "2", "title": "解答", "type": "essay", "max_score": 60, "answer": "x=2", "rubric": "4 列式\n4 过程\n2 结果", "knowledge": "函数"},
		},
	}
	jb, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/question-banks", bytes.NewReader(jb))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		Template store.ExamQuestionBank `json:"template"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Template.ID == "" || len(created.Template.Questions) != 2 || created.Template.TotalScore != 100 || created.Template.Preset != "strict" || created.Template.PassLine != 65 {
		t.Fatalf("created template wrong: %+v", created.Template)
	}
	// 列表
	req2 := httptest.NewRequest(http.MethodGet, "/api/specialties/exam-grader/question-banks", nil)
	req2.Header.Set("Authorization", "Bearer "+tok)
	rec2 := httptest.NewRecorder()
	a.mux.ServeHTTP(rec2, req2)
	var list struct {
		Templates []store.ExamQuestionBank `json:"templates"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &list)
	if len(list.Templates) != 1 || list.Templates[0].Name != body["name"] {
		t.Fatalf("list wrong: %+v", list.Templates)
	}
	// 空名称、空题拒绝
	for _, bad := range []map[string]any{{"name": " ", "questions": body["questions"]}, {"name": "空题", "questions": []any{}}} {
		bb, _ := json.Marshal(bad)
		rq := httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/question-banks", bytes.NewReader(bb))
		rq.Header.Set("Authorization", "Bearer "+tok)
		rr := httptest.NewRecorder()
		a.mux.ServeHTTP(rr, rq)
		if rr.Code != 400 {
			t.Fatalf("bad payload expected 400, got %d %s", rr.Code, rr.Body.String())
		}
	}
	// 其他用户看不到也删不掉
	u2, err := st.UpsertUser("bank-other@example.com")
	if err != nil {
		t.Fatal(err)
	}
	tok2 := "bsk_full_testtoken_other_1234567890"
	if _, err := st.CreateAPIToken(u2.ID, "full", tok2[:12], hashAPIToken(tok2), "full"); err != nil {
		t.Fatal(err)
	}
	rq3 := httptest.NewRequest(http.MethodGet, "/api/specialties/exam-grader/question-banks", nil)
	rq3.Header.Set("Authorization", "Bearer "+tok2)
	rr3 := httptest.NewRecorder()
	a.mux.ServeHTTP(rr3, rq3)
	var list2 struct {
		Templates []store.ExamQuestionBank `json:"templates"`
	}
	_ = json.Unmarshal(rr3.Body.Bytes(), &list2)
	if len(list2.Templates) != 0 {
		t.Fatalf("other user should see 0 templates, got %d", len(list2.Templates))
	}
	rq4 := httptest.NewRequest(http.MethodDelete, "/api/specialties/exam-grader/question-banks/"+created.Template.ID, nil)
	rq4.Header.Set("Authorization", "Bearer "+tok2)
	rr4 := httptest.NewRecorder()
	a.mux.ServeHTTP(rr4, rq4)
	if rr4.Code != 404 {
		t.Fatalf("other user delete expected 404, got %d", rr4.Code)
	}
	// 本人删除
	rq5 := httptest.NewRequest(http.MethodDelete, "/api/specialties/exam-grader/question-banks/"+created.Template.ID, nil)
	rq5.Header.Set("Authorization", "Bearer "+tok)
	rr5 := httptest.NewRecorder()
	a.mux.ServeHTTP(rr5, rq5)
	if rr5.Code != 200 {
		t.Fatalf("delete status=%d body=%s", rr5.Code, rr5.Body.String())
	}
}

func TestUserModelDiscoverModelsAPI(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.Path
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"invalid key"}`))
			return
		}
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"gpt-4o-mini"},{"id":"deepseek-chat"},{"id":"gpt-4o-mini"}]}`))
	}))
	defer srv.Close()
	call := func(body map[string]any) *httptest.ResponseRecorder {
		jb, _ := json.Marshal(body)
		rq := httptest.NewRequest(http.MethodPost, "/api/user-models/discover", bytes.NewReader(jb))
		rq.Header.Set("Authorization", "Bearer "+tok)
		rr := httptest.NewRecorder()
		a.mux.ServeHTTP(rr, rq)
		return rr
	}
	rr := call(map[string]any{"base_url": srv.URL + "/v1/chat/completions/", "api_key": "sk-test"})
	if rr.Code != 200 {
		t.Fatalf("discover status=%d body=%s", rr.Code, rr.Body.String())
	}
	if gotPath != "/v1/models" || gotAuth != "Bearer sk-test" {
		t.Fatalf("request wrong path=%q auth=%q", gotPath, gotAuth)
	}
	var out struct {
		OK     bool     `json:"ok"`
		Models []string `json:"models"`
		Count  int      `json:"count"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if !out.OK || out.Count != 2 || len(out.Models) != 2 || out.Models[0] != "deepseek-chat" || out.Models[1] != "gpt-4o-mini" {
		t.Fatalf("discovered wrong: %+v", out)
	}
	// 缺少地址
	if rr2 := call(map[string]any{"api_key": "sk-test"}); rr2.Code != 400 {
		t.Fatalf("missing base expected 400 got %d", rr2.Code)
	}
	// Key 错误给出明确提示
	if rr3 := call(map[string]any{"base_url": srv.URL + "/v1", "api_key": "bad"}); rr3.Code != 502 || !strings.Contains(rr3.Body.String(), "鉴权失败") {
		t.Fatalf("bad key expected 502 auth hint got %d %s", rr3.Code, rr3.Body.String())
	}
	// 保存模型后，编辑时留空 Key 也能复用已保存的 Key 识别
	um, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "我的中转", BaseURL: srv.URL + "/v1", Key: "sk-test", Model: "deepseek-chat"})
	if err != nil {
		t.Fatal(err)
	}
	rr4 := call(map[string]any{"base_url": srv.URL + "/v1", "api_key": "", "id": um.ID})
	if rr4.Code != 200 || !strings.Contains(rr4.Body.String(), "gpt-4o-mini") {
		t.Fatalf("stored key discover failed status=%d body=%s", rr4.Code, rr4.Body.String())
	}
}
