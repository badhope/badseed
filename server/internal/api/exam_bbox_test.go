package api

import (
	"encoding/json"
	"testing"

	"badseed.local/internal/store"
)

func TestParseExamBBoxRawFormats(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []float64
	}{
		{"array", `[100,200,600,450]`, []float64{100, 200, 600, 450}},
		{"array reversed", `[600,450,100,200]`, []float64{100, 200, 600, 450}},
		{"fraction", `[0.1,0.2,0.6,0.45]`, []float64{100, 200, 600, 450}},
		{"string array", `"[120, 240, 680, 520]"`, []float64{120, 240, 680, 520}},
		{"xyxy object", `{"x1":110,"y1":210,"x2":610,"y2":460}`, []float64{110, 210, 610, 460}},
		{"xywh object", `{"x":110,"y":210,"w":500,"h":250}`, []float64{110, 210, 610, 460}},
		{"pixel out of range rejected", `[0,0,1200,1500]`, nil},
		{"too small rejected", `[10,10,12,12]`, nil},
		{"empty", ``, nil},
	}
	for _, c := range cases {
		got := parseExamBBoxRaw(json.RawMessage(c.raw))
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: got %v want %v", c.name, got, c.want)
			}
		}
	}
}

func TestParseExamPageIndexRaw(t *testing.T) {
	if got := parseExamPageIndexRaw(json.RawMessage(`1`)); got != 0 {
		t.Fatalf("page 1 should be index 0, got %d", got)
	}
	if got := parseExamPageIndexRaw(json.RawMessage(`"3"`)); got != 2 {
		t.Fatalf("page 3 should be index 2, got %d", got)
	}
	if got := parseExamPageIndexRaw(json.RawMessage(`null`)); got != 0 {
		t.Fatalf("null page should default 0, got %d", got)
	}
}

func TestParseExamAIResultCarriesBBox(t *testing.T) {
	qs := []store.ExamQuestion{{ID: "q1", No: "1", Title: "选择题", Type: "choice", MaxScore: 5, Answer: "A"}}
	content := `{"items":[{"question_id":"q1","no":"1","score":5,"reason":"正确","student_answer":"A","page":2,"bbox":[0.1,0.2,0.5,0.4],"confidence":0.95}]}`
	res, err := parseExamAIResult(content, qs, "m1", "strict")
	if err != nil {
		t.Fatal(err)
	}
	it := res.Items[0]
	if it.PageIndex != 1 {
		t.Fatalf("page index got %d want 1", it.PageIndex)
	}
	if len(it.BBox) != 4 || it.BBox[0] != 100 || it.BBox[1] != 200 || it.BBox[2] != 500 || it.BBox[3] != 400 {
		t.Fatalf("bbox got %v", it.BBox)
	}
	if it.BBoxStatus != "ai" {
		t.Fatalf("status got %q", it.BBoxStatus)
	}
}

func TestSanitizeExamResultBBoxes(t *testing.T) {
	res := &store.ExamResult{Items: []store.ExamItem{
		{QuestionID: "a", PageIndex: 1, BBox: []float64{10, 10, 100, 100}, BBoxStatus: "ai"},
		{QuestionID: "b", PageIndex: 5, BBox: []float64{10, 10, 100, 100}, BBoxStatus: "ai"},
		{QuestionID: "c", PageIndex: 0, BBox: []float64{0, 0, 1200, 900}, BBoxStatus: "ai"},
	}}
	sanitizeExamResultBBoxes(res, 2)
	if len(res.Items[0].BBox) != 4 || res.Items[0].PageIndex != 1 {
		t.Fatalf("valid box should be kept: %+v", res.Items[0])
	}
	if res.Items[1].BBox != nil || res.Items[1].PageIndex != 0 || res.Items[1].BBoxStatus != "" {
		t.Fatalf("out-of-range page should clear bbox: %+v", res.Items[1])
	}
	if res.Items[2].BBox != nil {
		t.Fatalf("invalid bbox should be cleared: %+v", res.Items[2])
	}
}

func TestNormalizeExamBBoxStatus(t *testing.T) {
	if normalizeExamBBoxStatus("") != "confirmed" {
		t.Fatal("empty should become confirmed")
	}
	if normalizeExamBBoxStatus("manual") != "manual" {
		t.Fatal("manual should be preserved")
	}
	if normalizeExamBBoxStatus("weird") != "confirmed" {
		t.Fatal("unknown should become confirmed")
	}
}
