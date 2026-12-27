package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

// 40 份试卷并发压测：验证队列并发上限=4、全部完成、每份试卷都收到服务端预处理后的图片，且缓存命中。
func TestExamQueueStress40PapersConcurrency(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	a.cfg.MaxUploadBytes = 20 << 20
	a.cfg.FreeDaily = 1000
	a.examSem = make(chan struct{}, 4)

	var cur, maxCur, calls int32
	var sawImage int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := atomic.AddInt32(&cur, 1)
		for {
			old := atomic.LoadInt32(&maxCur)
			if c <= old || atomic.CompareAndSwapInt32(&maxCur, old, c) {
				break
			}
		}
		defer atomic.AddInt32(&cur, -1)
		atomic.AddInt32(&calls, 1)
		var in struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		raw, _ := json.Marshal(in)
		if strings.Contains(string(raw), "data:image/jpeg;base64,") {
			atomic.AddInt32(&sawImage, 1)
		}
		time.Sleep(35 * time.Millisecond)
		content := `{"student_name":"","student_no":"","items":[{"question_id":"q1","no":"1","score":4,"reason":"正确","evidence":"选 A","student_answer":"A","confidence":0.96},{"question_id":"q2","no":"2","score":8,"reason":"步骤完整","evidence":"x=2","student_answer":"x=2","confidence":0.9}],"feedback":"完成不错","strengths":["基础稳"],"improvements":["继续练习"]}`
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
			"usage":   map[string]any{"prompt_tokens": 120, "completion_tokens": 60},
		})
	}))
	defer srv.Close()
	a.cfg.UpstreamBase = srv.URL
	a.cfg.UpstreamKey = "test-key"
	a.cfg.Models = []config.Model{{ID: "mock-vision", Name: "Mock Vision", Upstream: "mock-v", Vision: true, Context: 32000}}

	b, err := st.CreateExamBatch(store.ExamBatch{
		UserID: u.ID, Title: "40 人班级压测", Subject: "数学", TotalScore: 100, Preset: "standard", Status: "draft",
		Questions: []store.ExamQuestion{
			{ID: "q1", No: "1", Title: "选择", Type: "choice", MaxScore: 40, Answer: "A"},
			{ID: "q2", No: "2", Title: "解答", Type: "essay", MaxScore: 60, Answer: "x=2", Rubric: "2 列式 3 求解 2 结论"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rawImg := encodeTestJPEG(t, makeSyntheticExamPage(900, 1200), 82)
	const paperCount = 40
	papers := make([]store.ExamPaper, 0, paperCount)
	for i := 0; i < paperCount; i++ {
		row, err := a.saveUserFile(u, "paper-"+string(rune('A'+i%26))+".jpg", "exam:"+b.ID, rawImg)
		if err != nil {
			t.Fatalf("save file %d: %v", i, err)
		}
		p, err := st.AddExamPaper(store.ExamPaper{
			BatchID: b.ID, UserID: u.ID, StudentName: "学生" + string(rune('A'+i%26)), StudentNo: "S" + string(rune('0'+i%10)),
			FileID: row.ID, FileName: row.Name, FileHash: row.ID, Pages: []store.ExamPage{{FileID: row.ID, Name: row.Name}},
			Status: examStatusPending,
		})
		if err != nil {
			t.Fatalf("add paper %d: %v", i, err)
		}
		papers = append(papers, p)
	}
	start := time.Now()
	job, err := a.enqueueExamJob(u, b, papers, nil, "mock-vision", false, "grade")
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	deadline := time.Now().Add(180 * time.Second)
	for {
		got, err := st.GetExamJob(job.ID)
		if err != nil {
			t.Fatalf("get job: %v", err)
		}
		if got.Status == "done" || got.Status == "error" || got.Status == "canceled" {
			if got.Status != "done" {
				t.Fatalf("job status=%s msg=%s", got.Status, got.Message)
			}
			if got.Done != paperCount || got.ErrorCount != 0 {
				t.Fatalf("job done=%d errors=%d, want %d/0", got.Done, got.ErrorCount, paperCount)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job timeout: %+v", got)
		}
		time.Sleep(25 * time.Millisecond)
	}
	elapsed := time.Since(start)
	after, err := st.ListExamPapers(u.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	done := 0
	for _, p := range after {
		if p.Status == examStatusDone && p.Result != nil && p.TotalScore == 48 {
			done++
		}
	}
	if done != paperCount {
		t.Fatalf("done papers with score 48 = %d, want %d", done, paperCount)
	}
	if atomic.LoadInt32(&calls) != paperCount {
		t.Fatalf("upstream calls=%d want %d (no extra recheck expected)", calls, paperCount)
	}
	if got := atomic.LoadInt32(&sawImage); got != paperCount {
		t.Fatalf("requests with processed JPEG images = %d want %d", got, paperCount)
	}
	mx := atomic.LoadInt32(&maxCur)
	if mx > 4 {
		t.Fatalf("max concurrency %d exceeded limit 4", mx)
	}
	if mx < 2 {
		t.Fatalf("requests were not executed concurrently (max=%d)", mx)
	}
	// 预处理缓存应该落盘，40 份试卷同一文件只算一次
	entries, err := os.ReadDir(filepath.Join(a.cfg.DataDir, "exam_vision"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("exam_vision cache dir missing: %v", err)
	}
	t.Logf("40 papers graded in %s, max concurrency=%d, upstream calls=%d", elapsed.Round(time.Millisecond), mx, calls)
}
