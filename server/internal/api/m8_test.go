package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"badseed.local/internal/store"
)

func makeM8Token(t *testing.T, st *store.Store, u store.User, suffix string) string {
	t.Helper()
	tok := "bsk_full_m8_" + suffix + "_1234567890abcdef"
	if _, err := st.CreateAPIToken(u.ID, "full", tok[:12], hashAPIToken(tok), "full"); err != nil {
		t.Fatal(err)
	}
	return tok
}

func decodeM8[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode response %s: %v", rec.Body.String(), err)
	}
	return v
}

func TestCompareRecordsSaveShareAndIsolation(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	body := `{"question":"比较一个概念","left_model":"m1","left_name":"模型甲","left_content":"甲回答 <script>alert(1)</script>","right_model":"m2","right_name":"模型乙","right_content":"乙回答","judge_model":"m3","judge_name":"裁判","judge_content":"裁判结论","web":true,"left_cost_micro":100,"right_cost_micro":200,"judge_cost_micro":50,"left_ms":10,"right_ms":20,"judge_ms":30}`
	rec := reqToken(a, http.MethodPost, "/api/compare/records", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("create compare: %d %s", rec.Code, rec.Body.String())
	}
	created := decodeM8[struct {
		Record store.CompareRecord `json:"record"`
	}](t, rec)
	if created.Record.ID == "" || created.Record.TotalCostMicro != 350 || created.Record.Web != true {
		t.Fatalf("unexpected record: %+v", created.Record)
	}
	// 空问题被拒绝
	if rec := reqToken(a, http.MethodPost, "/api/compare/records", tok, strings.NewReader(`{"question":"","left_content":"x"}`), "application/json"); rec.Code != 400 {
		t.Fatalf("empty question should be 400, got %d", rec.Code)
	}
	// 列表包含刚才的记录
	rec = reqToken(a, http.MethodGet, "/api/compare/records", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("list compare: %d %s", rec.Code, rec.Body.String())
	}
	list := decodeM8[struct {
		Records []store.CompareRecord `json:"records"`
	}](t, rec)
	if len(list.Records) != 1 || list.Records[0].TotalCostMicro != 350 {
		t.Fatalf("list wrong: %+v", list.Records)
	}
	// 分享后公开页可读，且 HTML 转义，不泄露账号邮箱
	shareRec := reqToken(a, http.MethodPost, "/api/compare/records/"+created.Record.ID+"/share", tok, strings.NewReader(`{"ttl_hours":24}`), "application/json")
	if shareRec.Code != 200 {
		t.Fatalf("share compare: %d %s", shareRec.Code, shareRec.Body.String())
	}
	shared := decodeM8[struct {
		Record store.CompareRecord     `json:"record"`
		Share  *store.CompareShareInfo `json:"share"`
	}](t, shareRec)
	if shared.Share == nil || !strings.HasPrefix(shared.Share.Path, "/compare-share/") {
		t.Fatalf("share info missing: %+v", shared)
	}
	pub := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, shared.Share.Path, nil)
	a.mux.ServeHTTP(pub, req)
	if pub.Code != 200 {
		t.Fatalf("public compare page: %d", pub.Code)
	}
	page := pub.Body.String()
	if !strings.Contains(page, "甲回答") || strings.Contains(page, "<script>alert(1)</script>") || !strings.Contains(page, "&lt;script&gt;") {
		t.Fatalf("public page escaping wrong: %s", page[:min(300, len(page))])
	}
	if strings.Contains(page, "dev@example.com") {
		t.Fatal("public page must not leak owner email")
	}
	// 另一个用户不能读取、分享、删除
	other, err := st.UpsertUser("other-m8@example.com")
	if err != nil {
		t.Fatal(err)
	}
	otherTok := makeM8Token(t, st, other, "other1")
	if rec := reqToken(a, http.MethodGet, "/api/compare/records/"+created.Record.ID, otherTok, nil, ""); rec.Code != 404 {
		t.Fatalf("other user read should 404, got %d", rec.Code)
	}
	if rec := reqToken(a, http.MethodDelete, "/api/compare/records/"+created.Record.ID, otherTok, nil, ""); rec.Code != 404 {
		t.Fatalf("other user delete should 404, got %d", rec.Code)
	}
	// 撤回分享后公开页 404
	if rec := reqToken(a, http.MethodDelete, "/api/compare/records/"+created.Record.ID+"/share", tok, nil, ""); rec.Code != 200 {
		t.Fatalf("revoke share: %d %s", rec.Code, rec.Body.String())
	}
	pub2 := httptest.NewRecorder()
	a.mux.ServeHTTP(pub2, httptest.NewRequest(http.MethodGet, shared.Share.Path, nil))
	if pub2.Code != 404 {
		t.Fatalf("revoked share page should 404, got %d", pub2.Code)
	}
	// 本人删除记录
	if rec := reqToken(a, http.MethodDelete, "/api/compare/records/"+created.Record.ID, tok, nil, ""); rec.Code != 200 {
		t.Fatalf("delete compare: %d %s", rec.Code, rec.Body.String())
	}
}

func TestExamQuestionBankExportImportAndTrends(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	// 保存一个题库
	bankPayload := `{"name":"高一函数题库","subject":"数学","grade":"高一","preset":"standard","questions":[{"no":"1","title":"求定义域","type":"essay","knowledge":"函数","max_score":10,"answer":"x>0","rubric":"列式 6 分"}],"pass_line":60,"excellent_line":85}`
	rec := reqToken(a, http.MethodPost, "/api/specialties/exam-grader/question-banks", tok, strings.NewReader(bankPayload), "application/json")
	if rec.Code != 200 {
		t.Fatalf("create bank: %d %s", rec.Code, rec.Body.String())
	}
	bank := decodeM8[struct {
		Template store.ExamQuestionBank `json:"template"`
	}](t, rec).Template
	// 导出
	exp := reqToken(a, http.MethodGet, "/api/specialties/exam-grader/question-banks/"+bank.ID+"/export", tok, nil, "")
	if exp.Code != 200 {
		t.Fatalf("export bank: %d %s", exp.Code, exp.Body.String())
	}
	if cd := exp.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("export should be attachment: %q", cd)
	}
	var exported map[string]any
	if err := json.Unmarshal(exp.Body.Bytes(), &exported); err != nil {
		t.Fatal(err)
	}
	if exported["format"] != "badseed.exam-bank/v1" {
		t.Fatalf("format wrong: %v", exported["format"])
	}
	if _, ok := exported["user_id"]; ok {
		t.Fatal("export must not contain user_id")
	}
	// 另一个普通用户导入同一文件，名字冲突时自动加后缀
	other, err := st.UpsertUser("teacher-m8@example.com")
	if err != nil {
		t.Fatal(err)
	}
	otherTok := makeM8Token(t, st, other, "other1")
	imp := reqToken(a, http.MethodPost, "/api/specialties/exam-grader/question-banks/import", otherTok, strings.NewReader(exp.Body.String()), "application/json")
	if imp.Code != 200 {
		t.Fatalf("import bank: %d %s", imp.Code, imp.Body.String())
	}
	imported := decodeM8[struct {
		Template store.ExamQuestionBank `json:"template"`
	}](t, imp).Template
	if imported.ID == bank.ID || imported.UserID != other.ID || len(imported.Questions) != 1 || imported.TotalScore != 10 {
		t.Fatalf("imported bank wrong: %+v", imported)
	}
	// 再导入一次同名应加（导入）
	imp2 := reqToken(a, http.MethodPost, "/api/specialties/exam-grader/question-banks/import", otherTok, strings.NewReader(exp.Body.String()), "application/json")
	if imp2.Code != 200 {
		t.Fatalf("second import: %d %s", imp2.Code, imp2.Body.String())
	}
	imported2 := decodeM8[struct {
		Template store.ExamQuestionBank `json:"template"`
	}](t, imp2).Template
	if !strings.Contains(imported2.Name, "导入") {
		t.Fatalf("duplicate import name should get suffix: %q", imported2.Name)
	}
	// 错误格式拒绝
	if rec := reqToken(a, http.MethodPost, "/api/specialties/exam-grader/question-banks/import", otherTok, strings.NewReader(`{"format":"other","questions":[{"max_score":1}]}`), "application/json"); rec.Code != 400 {
		t.Fatalf("bad import format should 400, got %d", rec.Code)
	}
	// 构造两场数学考试 + 一场英语考试，验证趋势聚合与筛选
	mk := func(title, subject, class string, created int64, score float64) {
		b, err := st.CreateExamBatch(store.ExamBatch{
			UserID: u.ID, Title: title, Subject: subject, Grade: "高一", ClassName: class,
			TotalScore: 100, Preset: "standard", Status: "done", CreatedAt: created,
			Questions: []store.ExamQuestion{{ID: "q1", No: "1", Title: "题", Type: "essay", MaxScore: 100, Answer: "答案"}},
			PassLine:  60, ExcellentLine: 85,
		})
		if err != nil {
			t.Fatal(err)
		}
		p, err := st.AddExamPaper(store.ExamPaper{BatchID: b.ID, UserID: u.ID, StudentName: "甲", StudentNo: "1", Status: examStatusDone})
		if err != nil {
			t.Fatal(err)
		}
		p.Result = &store.ExamResult{Items: []store.ExamItem{}, TotalScore: score, RawScore: score}
		p.TotalScore = score
		if err := st.UpdateExamPaper(u.ID, p); err != nil {
			t.Fatal(err)
		}
	}
	mk("第一次月考", "数学", "1 班", 100, 70)
	mk("期中考试", "数学", "1 班", 200, 90)
	mk("英语月考", "英语", "2 班", 300, 80)
	tr := reqToken(a, http.MethodGet, "/api/specialties/exam-grader/trends?subject="+urlQuery("数学"), tok, nil, "")
	if tr.Code != 200 {
		t.Fatalf("trends: %d %s", tr.Code, tr.Body.String())
	}
	td := decodeM8[struct {
		Points         []examTrendPoint `json:"points"`
		Trend          string           `json:"trend"`
		DeltaRate      float64          `json:"delta_rate"`
		OverallAvgRate float64          `json:"overall_avg_rate"`
		Subjects       []string         `json:"subjects"`
		Classes        []string         `json:"classes"`
	}](t, tr)
	if len(td.Points) != 2 || td.Points[0].AvgRate != 70 || td.Points[1].AvgRate != 90 {
		t.Fatalf("trend points wrong: %+v", td.Points)
	}
	if td.Trend != "up" || td.DeltaRate != 20 || td.OverallAvgRate != 80 {
		t.Fatalf("trend summary wrong: %+v", td)
	}
	if td.Points[1].PassRate != 100 || td.Points[1].ExcellentRate != 100 || td.Points[0].PassRate != 100 || td.Points[0].ExcellentRate != 0 {
		t.Fatalf("pass/excellent rates wrong: %+v", td.Points)
	}
	if len(td.Subjects) != 2 || len(td.Classes) != 2 {
		t.Fatalf("options wrong: subjects=%v classes=%v", td.Subjects, td.Classes)
	}
}

func urlQuery(s string) string {
	// 仅用于测试的两字中文参数，避免依赖 net/url.QueryEscape 的 + 与 %20 差异。
	var b strings.Builder
	for _, c := range []byte(s) {
		b.WriteString("%")
		if c < 16 {
			b.WriteString("0")
		}
		b.WriteString(strings.ToUpper(strconv.FormatInt(int64(c), 16)))
	}
	return b.String()
}

func TestNotificationSingleReadAndAutoRoutes(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	if err := st.AddNotification(u.ID, "第一条通知"); err != nil {
		t.Fatal(err)
	}
	if err := st.AddNotification(u.ID, "第二条通知"); err != nil {
		t.Fatal(err)
	}
	ns, _ := st.ListNotifications(u.ID, 10)
	if len(ns) != 2 {
		t.Fatalf("notifications want 2: %+v", ns)
	}
	// 另一个用户不能把别人的通知标为已读
	other, _ := st.UpsertUser("other-notif-m8@example.com")
	otherTok := makeM8Token(t, st, other, "other1")
	if rec := reqToken(a, http.MethodPost, "/api/notifications/"+strconv.FormatInt(ns[0].ID, 10)+"/read", otherTok, nil, ""); rec.Code != 200 {
		t.Fatalf("mark read other user request should still 200 idempotent, got %d", rec.Code)
	}
	if n := st.UnreadCount(u.ID); n != 2 {
		t.Fatalf("other user must not mark my notifications, unread=%d", n)
	}
	rec := reqToken(a, http.MethodPost, "/api/notifications/"+strconv.FormatInt(ns[0].ID, 10)+"/read", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("mark single read: %d %s", rec.Code, rec.Body.String())
	}
	res := decodeM8[struct {
		OK     bool `json:"ok"`
		Unread int  `json:"unread"`
	}](t, rec)
	if !res.OK || res.Unread != 1 {
		t.Fatalf("single read result wrong: %+v", res)
	}
	// 自动路由三档：未配置为空数组；配置自己模型后能给出三档走向
	empty := a.modelsAutoInfo(u, nil)
	if empty.Mode != "none" || empty.Routes == nil || len(empty.Routes) != 0 {
		t.Fatalf("empty routes wrong: %+v", empty)
	}
	info := a.modelsAutoInfo(u, []store.UserModel{{ID: "u1", Name: "我的文本模型", BaseURL: "https://api.example.com/v1", Model: "text-1"}})
	if len(info.Routes) != 3 || info.Routes[0].Task != "fast" || info.Routes[0].ModelID != "u1" || info.Routes[2].Task != "vision" || info.Routes[2].Ready {
		t.Fatalf("routes wrong: %+v", info.Routes)
	}
}
