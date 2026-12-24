package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"badseed.local/internal/store"
)

func TestExamCropPageAndMessages(t *testing.T) {
	a, _, u := newV99TestAPI(t)
	// 生成 400x300 带色块的 PNG，检查裁剪尺寸与 JPEG 输出。
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			if x >= 100 && x < 300 && y >= 75 && y < 225 {
				img.Set(x, y, color.RGBA{220, 30, 30, 255})
			} else {
				img.Set(x, y, color.RGBA{250, 250, 250, 255})
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	f, err := a.saveUserFile(u, "sheet.png", "", buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	p := store.ExamPaper{ID: "p1", UserID: u.ID, FileID: f.ID, FileName: "sheet.png"}
	crop, err := a.cropExamPage(u, p, 0, []float64{250, 250, 750, 750})
	if err != nil {
		t.Fatal(err)
	}
	if len(crop) < 4 || crop[0] != 0xFF || crop[1] != 0xD8 {
		t.Fatalf("crop should be jpeg, got % x", crop[:4])
	}
	ci, err := jpeg.DecodeConfig(bytes.NewReader(crop))
	if err != nil {
		t.Fatal(err)
	}
	if ci.Width < 140 || ci.Width > 260 || ci.Height < 100 || ci.Height > 210 {
		t.Fatalf("crop size unexpected: %dx%d", ci.Width, ci.Height)
	}
	if _, err := a.cropExamPage(u, p, 0, []float64{100, 100, 101, 101}); err == nil {
		t.Fatal("too tiny crop should fail")
	}
	b := store.ExamBatch{Title: "单元测验", Subject: "数学", Preset: "standard", SubjectTemplate: "math_steps", Instructions: "漏写单位扣 1 分"}
	q := store.ExamQuestion{ID: "q1", No: "3", Title: "计算题", Type: "calculation", MaxScore: 12, Answer: "x=3", Rubric: "过程 8 分，结果 4 分"}
	msgs := buildExamCropMessages(b, q, 0, crop)
	raw, _ := json.Marshal(msgs)
	s := string(raw)
	for _, need := range []string{"x=3", "过程 8 分，结果 4 分", "只批改这一道题", "漏写单位扣 1 分", "data:image/jpeg;base64,"} {
		if !strings.Contains(s, need) {
			t.Fatalf("crop messages missing %q", need)
		}
	}
}

func TestExamCropGradeSaveOnlyAndGuards(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	a.examSem = make(chan struct{}, 4)
	tok := makeToken(t, st, u, "full")
	b, _ := st.CreateExamBatch(store.ExamBatch{UserID: u.ID, Title: "单题框选测试", TotalScore: 10, Status: "done", Questions: []store.ExamQuestion{{ID: "q1", No: "1", Title: "解答题", Type: "essay", MaxScore: 10, Answer: "旧答案", Rubric: "旧细则"}}})
	p, _ := st.AddExamPaper(store.ExamPaper{BatchID: b.ID, UserID: u.ID, FileID: "f1", StudentName: "张三", Status: examStatusDone})
	p.Result = &store.ExamResult{Items: []store.ExamItem{{QuestionID: "q1", No: "1", Score: 6, MaxScore: 10, Reason: "旧理由"}}, TotalScore: 6, RawScore: 6}
	p.TotalScore = 6
	_ = st.UpdateExamPaper(u.ID, p)
	// save_only 更新标准答案、评分细则和满分，不调用模型。
	body := `{"question_id":"q1","save_only":true,"answer":"新答案 x=4","rubric":"列式 4 分，过程 4 分，结果 2 分","max_score":12}`
	req := httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/papers/"+p.ID+"/crop-grade", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("save_only status=%d body=%s", rec.Code, rec.Body.String())
	}
	gotB, _ := st.GetExamBatch(u.ID, b.ID)
	if gotB.Questions[0].Answer != "新答案 x=4" || gotB.Questions[0].Rubric != "列式 4 分，过程 4 分，结果 2 分" || gotB.Questions[0].MaxScore != 12 {
		t.Fatalf("standard not persisted: %+v", gotB.Questions[0])
	}
	gotP, _ := st.GetExamPaper(u.ID, p.ID)
	if gotP.Result.Items[0].MaxScore != 12 {
		t.Fatalf("paper item max_score should update to 12: %+v", gotP.Result.Items[0])
	}
	// 无效框选/非法页码在调用模型前被拒绝。
	req = httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/papers/"+p.ID+"/crop-grade", strings.NewReader(`{"question_id":"q1","page_index":0,"bbox":[1,1,2,2]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("tiny bbox should 400, got %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodPost, "/api/specialties/exam-grader/papers/"+p.ID+"/crop-grade", strings.NewReader(`{"question_id":"q1","page_index":5,"bbox":[100,100,500,500]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("out-of-range page should 400, got %d %s", rec.Code, rec.Body.String())
	}
}
