package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

// 自动模式必须绕开已被标记为额度耗尽的视觉模型，并在没有可用视觉模型时提前拦截图片答卷。
func TestExamAutoModelSkipsDownVisionAndRejectsImageWithoutVision(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	a.cfg.Models = []config.Model{
		{ID: "text-ok", Name: "Text OK", Upstream: "text-ok", Context: 32000},
		{ID: "vision-down", Name: "Vision Down", Upstream: "vision-down", Vision: true, Context: 32000},
	}
	a.mh.markDown("vision-down", "上游额度不足", 30*time.Minute)

	am, err := a.resolveExamModel(u, "")
	if err != nil {
		t.Fatalf("resolveExamModel: %v", err)
	}
	if am.ID != "text-ok" || am.Vision {
		t.Fatalf("auto exam model should skip down vision, got %+v", am)
	}

	b, err := st.CreateExamBatch(store.ExamBatch{
		UserID: u.ID, Title: "测试", Subject: "数学", TotalScore: 100, Preset: "standard", Status: "draft",
		Questions: []store.ExamQuestion{{ID: "q1", No: "1", Title: "选择", Type: "choice", MaxScore: 100, Answer: "A"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.AddExamPaper(store.ExamPaper{
		BatchID: b.ID, UserID: u.ID, StudentName: "张三", FileName: "sheet.jpg", Status: examStatusPending,
		Pages: []store.ExamPage{{Name: "sheet.jpg"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = a.enqueueExamJob(u, b, []store.ExamPaper{p}, nil, "", false, "grade")
	if err == nil || !strings.Contains(err.Error(), "没有可用的视觉模型") {
		t.Fatalf("expected clear vision-model error, got %v", err)
	}

	// 预估接口要带可读的模型名、真正选中模型和告警，前端才能提前提示
	req := httptest.NewRequest(http.MethodGet, "/api/specialties/exam-grader/batches/"+b.ID+"/estimate", nil)
	req.SetPathValue("id", b.ID)
	rec := httptest.NewRecorder()
	a.handleExamEstimate(rec, req, u)
	if rec.Code != 200 {
		t.Fatalf("estimate status=%d body=%s", rec.Code, rec.Body.String())
	}
	var est struct {
		Model     string `json:"model"`
		ModelName string `json:"model_name"`
		Vision    bool   `json:"vision"`
		Warning   string `json:"warning"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &est); err != nil {
		t.Fatal(err)
	}
	if est.Model != "text-ok" || est.ModelName != "Text OK" || est.Vision {
		t.Fatalf("unexpected estimate model: %+v", est)
	}
	if !strings.Contains(est.Warning, "视觉模型") {
		t.Fatalf("expected vision warning, got %q", est.Warning)
	}
}

// 智能体/改试卷共用通道时，上游额度错误也要写入模型健康，避免下一次自动模式继续撞同一个坏通道。
func TestAgentCompleteMarksQuotaFailureDown(t *testing.T) {
	a, _, _ := newV99TestAPI(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"message":"insufficient_quota","type":"insufficient_quota"}}`))
	}))
	defer srv.Close()
	a.cfg.UpstreamBase = srv.URL
	a.cfg.UpstreamKey = "test-key"

	_, _, _, _, err := a.agentComplete(context.Background(), agentModel{ID: "vision-down", Name: "Vision Down", Upstream: "vision-down", Vision: true}, []map[string]any{{"role": "user", "content": "hi"}}, nil, nil)
	if err == nil {
		t.Fatal("expected upstream quota error")
	}
	avail, reason := a.modelAvailable("vision-down")
	if avail || !strings.Contains(reason, "额度") {
		t.Fatalf("quota failure should mark model down, avail=%v reason=%q", avail, reason)
	}
}

// 重批/重试失败卷时若所选模型不可用，入队会被拒绝；此时绝不能把原有的已批改结果清掉或把试卷卡在 pending。
func TestExamRegradeRejectsUnavailableModelWithoutLosingPaper(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	a.cfg.Models = []config.Model{
		{ID: "text-ok", Name: "Text OK", Upstream: "text-ok", Context: 32000},
		{ID: "gpt-5.5-CH", Name: "GPT 5.5", Upstream: "gpt-5.5-CH", Vision: true, Context: 32000},
	}
	a.mh.markDown("gpt-5.5-CH", "上游额度不足", 30*time.Minute)
	b, err := st.CreateExamBatch(store.ExamBatch{
		UserID: u.ID, Title: "测试", Subject: "数学", TotalScore: 100, Preset: "standard", Status: "done",
		Questions: []store.ExamQuestion{{ID: "q1", No: "1", Title: "选择", Type: "choice", MaxScore: 100, Answer: "A"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.AddExamPaper(store.ExamPaper{
		BatchID: b.ID, UserID: u.ID, StudentName: "张三", FileName: "sheet.jpg", Status: examStatusDone,
		TotalScore: 96, Confidence: 0.96, Result: &store.ExamResult{TotalScore: 96, RawScore: 96},
		Pages: []store.ExamPage{{Name: "sheet.jpg"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// AddExamPaper 不写 result 列，模拟真实的已批改落库状态
	if err := st.UpdateExamPaper(u.ID, p); err != nil {
		t.Fatal(err)
	}

	// 单卷重批
	req := httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/papers/"+p.ID+"/regrade", strings.NewReader(`{"model":"gpt-5.5-CH"}`))
	req.SetPathValue("id", p.ID)
	rec := httptest.NewRecorder()
	a.handleExamPaperRegrade(rec, req, u)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "模型") {
		t.Fatalf("expected 409 model error, got %d %s", rec.Code, rec.Body.String())
	}
	got, err := st.GetExamPaper(u.ID, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != examStatusDone || got.Result == nil || got.TotalScore != 96 || got.Error != "" {
		t.Fatalf("paper should be restored after rejected regrade, got status=%s score=%v err=%q result=%v", got.Status, got.TotalScore, got.Error, got.Result != nil)
	}

	// 批量重改指定试卷
	req2 := httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/batches/"+b.ID+"/grade", strings.NewReader(`{"model":"gpt-5.5-CH","paper_ids":["`+p.ID+`"]}`))
	req2.SetPathValue("id", b.ID)
	rec2 := httptest.NewRecorder()
	a.handleExamGrade(rec2, req2, u)
	if rec2.Code != 409 {
		t.Fatalf("expected 409 model error, got %d %s", rec2.Code, rec2.Body.String())
	}
	got2, _ := st.GetExamPaper(u.ID, p.ID)
	if got2.Status != examStatusDone || got2.Result == nil || got2.TotalScore != 96 {
		t.Fatalf("paper should be restored after rejected batch regrade, got status=%s score=%v result=%v", got2.Status, got2.TotalScore, got2.Result != nil)
	}
	gb, _ := st.GetExamBatch(u.ID, b.ID)
	if gb.Status != "done" {
		t.Fatalf("batch status should remain done, got %s", gb.Status)
	}
}

// 主模型不可用时，聊天/智能体/改试卷的自动路由必须继续尝试隐藏的备用免费模型。
func TestAutoRoutingUsesFallbackModels(t *testing.T) {
	a, _, u := newV99TestAPI(t)
	a.cfg.Models = []config.Model{
		{ID: "text-primary", Name: "Text Primary", Upstream: "text-primary", Context: 32000},
		{ID: "vision-primary", Name: "Vision Primary", Upstream: "vision-primary", Vision: true, Context: 32000},
	}
	a.cfg.FallbackModels = []config.Model{
		{ID: "text-fallback", Name: "Text Fallback", Upstream: "text-fallback", Context: 32000},
		{ID: "vision-fallback", Name: "Vision Fallback", Upstream: "vision-fallback", Vision: true, Context: 32000},
	}
	a.mh.markDown("text-primary", "上游今日免费额度已用完", time.Hour)
	a.mh.markDown("vision-primary", "上游额度不足", time.Hour)

	if m := a.modelForTask("fast"); m.ID != "text-fallback" {
		t.Fatalf("modelForTask(fast) should pick fallback text model, got %q", m.ID)
	}
	if m := a.modelForTask("vision"); m.ID != "vision-fallback" {
		t.Fatalf("modelForTask(vision) should pick fallback vision model, got %q", m.ID)
	}
	am, err := a.resolveAgentModel(u, "auto")
	if err != nil || am.ID != "text-fallback" {
		t.Fatalf("resolveAgentModel(auto) should pick fallback text model, got %+v err=%v", am, err)
	}
	em, err := a.resolveExamModel(u, "")
	if err != nil || em.ID != "vision-fallback" || !em.Vision {
		t.Fatalf("resolveExamModel(auto) should pick fallback vision model, got %+v err=%v", em, err)
	}
	// 备用模型也在 modelByID 中可解析，保证智能体重试/续跑不会报未知模型。
	if m, ok := a.modelByID("vision-fallback"); !ok || m.ID != "vision-fallback" {
		t.Fatalf("modelByID should resolve fallback model, ok=%v m=%+v", ok, m)
	}
}
