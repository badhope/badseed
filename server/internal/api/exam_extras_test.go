package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/store"
)

func TestSanitizeExamAnnotations(t *testing.T) {
	in := []store.ExamAnnotation{
		{ID: "a1", PageIndex: 0, Type: "check", X: 1200, Y: -5, Color: "weird"},
		{ID: "a2", PageIndex: 3, Type: "cross", X: 100, Y: 100},
		{ID: "a3", PageIndex: 0, Type: "text", X: 200, Y: 300, Text: "  步骤不完整  "},
		{ID: "a4", PageIndex: 0, Type: "text", X: 200, Y: 300, Text: "   "},
		{ID: "a5", PageIndex: 1, Type: "ink", Points: []float64{10, 20, 30, 40, 5, 5}},
		{ID: "a6", PageIndex: 0, Type: "ink", Points: []float64{10, 20, 30}},
		{ID: "a7", PageIndex: 1, Type: "bogus", X: 1, Y: 1},
		{ID: "a8", PageIndex: 0, Type: "cross", X: 500, Y: 500},
	}
	out := sanitizeExamAnnotations(in, 2)
	if len(out) != 4 {
		t.Fatalf("want 4 valid annotations, got %d: %+v", len(out), out)
	}
	if out[0].X != 1000 || out[0].Y != 0 || out[0].Color != "red" {
		t.Fatalf("check should be clamped and default red: %+v", out[0])
	}
	if out[1].Type != "text" || out[1].Text != "步骤不完整" {
		t.Fatalf("text should be trimmed: %+v", out[1])
	}
	if out[2].ID != "a5" || len(out[2].Points) != 6 {
		t.Fatalf("ink should keep valid points: %+v", out[2])
	}
	// 重复 ID 应重新分配
	if out[0].ID == out[3].ID {
		t.Fatalf("duplicate ids should be fixed: %+v", out)
	}
	if sanitizeExamAnnotations(in, 0) != nil {
		t.Fatal("zero pages should produce nil annotations")
	}
}

func TestExamReportMarkdownAndShareEscaping(t *testing.T) {
	b := store.ExamBatch{
		ID: "b1", Title: "期中<测验>", Subject: "数学", Grade: "高一", ClassName: "1 班",
		TotalScore: 100, PassLine: 60, ExcellentLine: 85, Anonymous: true,
		Questions: []store.ExamQuestion{{ID: "q1", No: "1", Title: "选择", Type: "choice", MaxScore: 100, Answer: "A"}},
	}
	p := store.ExamPaper{ID: "p1", BatchID: "b1", StudentName: "张三<script>", Status: examStatusDone, TotalScore: 80}
	p.Result = &store.ExamResult{
		TotalScore: 80, RawScore: 80, Grade: "B", Feedback: "表现稳定<script>alert(1)</script>",
		Items:       []store.ExamItem{{QuestionID: "q1", No: "1", Score: 80, MaxScore: 100, Reason: "思路正确"}},
		Annotations: []store.ExamAnnotation{{ID: "a1", PageIndex: 0, Type: "check", X: 10, Y: 20}},
	}
	rep := buildExamReport(b, []store.ExamPaper{p})
	md := buildExamReportMarkdown(b, rep)
	if !strings.Contains(md, "平均分") || !strings.Contains(md, "逐题得分") || !strings.Contains(md, "第1题") {
		t.Fatalf("markdown missing expected sections: %s", md)
	}
	page := renderExamShareHTML(b, p, 4102444800)
	if strings.Contains(page, "<script>alert") || strings.Contains(page, "张三<script>") {
		t.Fatalf("share page must escape user content: %s", page)
	}
	if !strings.Contains(page, "匿名考生") || !strings.Contains(page, "老师评语") || !strings.Contains(page, "有效期至") {
		t.Fatalf("share page missing expected content: %s", page)
	}
	if !strings.Contains(page, "noindex") {
		t.Fatal("share page should be noindex")
	}
}

func TestExamAnnotationsShareAndSaveAPI(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	a.examSem = make(chan struct{}, 4)
	tok := makeToken(t, st, u, "full")
	b, err := st.CreateExamBatch(store.ExamBatch{
		UserID: u.ID, Title: "单元<测验>", TotalScore: 10, Preset: "standard", Status: "done",
		Questions: []store.ExamQuestion{{ID: "q1", No: "1", Title: "解答", Type: "essay", MaxScore: 10, Answer: "x=2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.AddExamPaper(store.ExamPaper{BatchID: b.ID, UserID: u.ID, FileID: "f1", StudentName: "张三", Status: examStatusDone})
	if err != nil {
		t.Fatal(err)
	}
	p.Result = &store.ExamResult{Items: []store.ExamItem{{QuestionID: "q1", No: "1", Score: 7, MaxScore: 10, Confidence: 0.9}}, TotalScore: 7, RawScore: 7, Feedback: "继续加油"}
	p.TotalScore = 7
	if err := st.UpdateExamPaper(u.ID, p); err != nil {
		t.Fatal(err)
	}
	// 保存批注
	body := `{"items":[{"question_id":"q1","score":7}],"annotations":[{"id":"an1","page_index":0,"type":"check","x":120,"y":130,"color":"red"},{"id":"an2","page_index":9,"type":"cross","x":1,"y":1},{"id":"an3","page_index":0,"type":"text","x":200,"y":220,"text":"步骤不完整"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/papers/"+p.ID+"/review", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("review annotations status=%d body=%s", rec.Code, rec.Body.String())
	}
	got, _ := st.GetExamPaper(u.ID, p.ID)
	if got.Result == nil || len(got.Result.Annotations) != 2 {
		t.Fatalf("want 2 valid annotations, got %+v", got.Result)
	}
	// 创建家长反馈链接
	req = httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/papers/"+p.ID+"/share", strings.NewReader(`{"ttl_hours":24}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("create share status=%d body=%s", rec.Code, rec.Body.String())
	}
	var shResp struct {
		Share struct {
			Path string `json:"path"`
			ID   string `json:"id"`
		} `json:"share"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &shResp); err != nil || shResp.Share.ID == "" {
		t.Fatalf("share response bad: %s %v", rec.Body.String(), err)
	}
	// 公开页可访问且转义
	req = httptest.NewRequest(http.MethodGet, shResp.Share.Path, nil)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "继续加油") || strings.Contains(rec.Body.String(), "<script>") {
		t.Fatalf("public share page status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 撤销后失效
	req = httptest.NewRequest(http.MethodDelete, "/api/specialties/exam-grader/papers/"+p.ID+"/share", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("revoke share status=%d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, shResp.Share.Path, nil)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("revoked share should 404, got %d", rec.Code)
	}
	// 保存班级报告到笔记+文件
	req = httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/batches/"+b.ID+"/save", strings.NewReader(`{"kind":"report"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"note"`) || !strings.Contains(rec.Body.String(), `"file"`) {
		t.Fatalf("save report status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestExamReviewReminders(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	now := time.Now().Unix()
	mk := func(title string, deadline int64) (store.ExamBatch, store.ExamPaper) {
		b, err := st.CreateExamBatch(store.ExamBatch{UserID: u.ID, Title: title, TotalScore: 10, ReviewDeadline: deadline, Status: "done", Questions: []store.ExamQuestion{{ID: "q1", No: "1", MaxScore: 10, Answer: "x"}}})
		if err != nil {
			t.Fatal(err)
		}
		p, err := st.AddExamPaper(store.ExamPaper{BatchID: b.ID, UserID: u.ID, StudentName: "张三", Status: examStatusDone, TotalScore: 8})
		if err != nil {
			t.Fatal(err)
		}
		p.Result = &store.ExamResult{Items: []store.ExamItem{{QuestionID: "q1", No: "1", Score: 8, MaxScore: 10}}, TotalScore: 8, Reviewed: false}
		if err := st.UpdateExamPaper(u.ID, p); err != nil {
			t.Fatal(err)
		}
		return b, p
	}
	// 设了截止时间：提前 24 小时提醒一次且去重；逾期后再提醒一次。
	b1, p1 := mk("截止提醒测试", now+3600)
	a.runExamRemindersAt(now)
	notes, _ := st.ListNotifications(u.ID, 20)
	countText := func(sub string) int {
		n := 0
		for _, x := range notes {
			if strings.Contains(x.Text, sub) {
				n++
			}
		}
		return n
	}
	if countText("将在 24 小时内") != 1 || countText("截止提醒测试") != 1 {
		t.Fatalf("deadline soon reminder want 1, got %+v", notes)
	}
	a.runExamRemindersAt(now + 60)
	notes, _ = st.ListNotifications(u.ID, 20)
	if countText("将在 24 小时内") != 1 {
		t.Fatalf("deadline soon reminder should dedupe, got %d", countText("将在 24 小时内"))
	}
	a.runExamRemindersAt(b1.ReviewDeadline + 10)
	notes, _ = st.ListNotifications(u.ID, 20)
	if countText("已过复核截止时间") != 1 {
		t.Fatalf("deadline passed reminder missing: %+v", notes)
	}
	// 复核后不再提醒
	p1.Result.Reviewed = true
	_ = st.UpdateExamPaper(u.ID, p1)
	a.runExamRemindersAt(b1.ReviewDeadline + 20)
	notes, _ = st.ListNotifications(u.ID, 20)
	if countText("已过复核截止时间") != 1 {
		t.Fatalf("reviewed paper should stop reminders")
	}
	// 未设截止时间：完成超过 24 小时按周提醒。
	_, _ = mk("周提醒测试", 0)
	a.runExamRemindersAt(now + 25*3600)
	notes, _ = st.ListNotifications(u.ID, 20)
	if countText("批改完成已超过 24 小时") != 1 {
		t.Fatalf("weekly unreviewed reminder missing: %+v", notes)
	}
	a.runExamRemindersAt(now + 25*3600 + 60)
	notes, _ = st.ListNotifications(u.ID, 20)
	if countText("批改完成已超过 24 小时") != 1 {
		t.Fatalf("weekly unreviewed reminder should dedupe in same week")
	}
}

func TestExamMistakesMarkdownAndAPI(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	a.examSem = make(chan struct{}, 4)
	tok := makeToken(t, st, u, "full")
	b, _ := st.CreateExamBatch(store.ExamBatch{UserID: u.ID, Title: "错题测试", TotalScore: 20, Status: "done", Questions: []store.ExamQuestion{
		{ID: "q1", No: "1", Title: "计算题", Type: "calculation", Knowledge: "函数", MaxScore: 10, Answer: "x=2", Rubric: "过程 6 分"},
		{ID: "q2", No: "2", Title: "选择题", Type: "choice", Knowledge: "集合", MaxScore: 10, Answer: "A"},
	}})
	deadline := time.Now().Unix() + 7200
	// 更新接口支持复核截止时间
	req := httptest.NewRequest(http.MethodPut, "/api/specialties/exam-grader/batches/"+b.ID, strings.NewReader(`{"title":"错题测试","subject":"数学","grade":"高一","class_name":"1 班","preset":"standard","subject_template":"general","questions":[{"id":"q1","no":"1","title":"计算题","type":"calculation","knowledge":"函数","max_score":10,"answer":"x=2","rubric":"过程 6 分"},{"id":"q2","no":"2","title":"选择题","type":"choice","knowledge":"集合","max_score":10,"answer":"A"}],"review_deadline":`+jsonNum(deadline)+`}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("update deadline status=%d body=%s", rec.Code, rec.Body.String())
	}
	gotB, _ := st.GetExamBatch(u.ID, b.ID)
	if gotB.ReviewDeadline != deadline {
		t.Fatalf("review_deadline want %d got %d", deadline, gotB.ReviewDeadline)
	}
	mk := func(name string, s1, s2 float64, ans string) store.ExamPaper {
		p, _ := st.AddExamPaper(store.ExamPaper{BatchID: b.ID, UserID: u.ID, StudentName: name, Status: examStatusDone, TotalScore: s1 + s2})
		p.Result = &store.ExamResult{Items: []store.ExamItem{
			{QuestionID: "q1", No: "1", Score: s1, MaxScore: 10, StudentAnswer: ans, Reason: "结果算错，过程不完整"},
			{QuestionID: "q2", No: "2", Score: s2, MaxScore: 10, StudentAnswer: "A"},
		}, TotalScore: s1 + s2}
		_ = st.UpdateExamPaper(u.ID, p)
		return p
	}
	p1 := mk("张三", 4, 10, "x=3")
	_ = mk("李四", 6, 5, "x=1")
	papers, _ := st.ListExamPapers(u.ID, b.ID)
	md := buildExamMistakesMarkdown(b, papers)
	for _, need := range []string{"# 《错题测试》错题集", "高频错题", "错误率", "典型错答", "x=3", "学生错题清单", "复习建议", "张三"} {
		if !strings.Contains(md, need) {
			t.Fatalf("mistakes markdown missing %q: %s", need, md)
		}
	}
	// 保存班级错题集到笔记 + 文件
	req = httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/batches/"+b.ID+"/save", strings.NewReader(`{"kind":"mistakes"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"note"`) || !strings.Contains(rec.Body.String(), `"file"`) {
		t.Fatalf("save mistakes status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 单个学生错题本
	req = httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/papers/"+p1.ID+"/mistakes", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "错题本") || !strings.Contains(rec.Body.String(), `"wrong_count":1`) {
		t.Fatalf("paper mistakes note status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func jsonNum(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
