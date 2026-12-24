package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func postClientEvents(t *testing.T, a *API, body string, origin string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/client-events", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	a.handleClientEvents(rec, req)
	return rec
}

func TestClientEventsCollectAndSummarize(t *testing.T) {
	a := &API{}
	body := `{"events":[
		{"type":"page_view","name":"chat","path":"/"},
		{"type":"web_vital","name":"lcp","value":1234.5},
		{"type":"web_vital","name":"lcp","value":2345},
		{"type":"web_vital","name":"cls","value":0.04},
		{"type":"js_error","name":"error","detail":"boom at secret abcdefghijklmnopqrstuvwxyz0123456789"},
		{"type":"api_error","name":"request","path":"/api/sessions/uuid-like-1234567890","detail":"HTTP 502"},
		{"type":"unknown","name":"x"}
	]}`
	if rec := postClientEvents(t, a, body, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}
	sum := a.clientLog.summary()
	if sum["received"].(int64) != 6 {
		t.Fatalf("expected 6 valid events, got %v", sum["received"])
	}
	if sum["skipped"].(int64) != 1 {
		t.Fatalf("expected 1 skipped event, got %v", sum["skipped"])
	}
	counts := sum["counts"].(map[string]int)
	if counts["page_view"] != 1 || counts["web_vital"] != 3 || counts["js_error"] != 1 || counts["api_error"] != 1 {
		t.Fatalf("unexpected counts: %#v", counts)
	}
	vitals := sum["vitals"].(map[string]any)
	lcp := vitals["lcp"].(map[string]any)
	if lcp["count"].(int) != 2 || lcp["p75"].(float64) != 2345 {
		t.Fatalf("unexpected lcp metrics: %#v", lcp)
	}
	// 监控只保留摘要，不应原样存入超长令牌
	errs := sum["errors"].([]clientEvent)
	if len(errs) != 1 || len(errs[0].Detail) > 180 {
		t.Fatalf("unexpected errors summary: %#v", errs)
	}
}

func TestClientEventsRejectsBadInput(t *testing.T) {
	a := &API{}
	cases := []struct {
		name   string
		body   string
		origin string
		want   int
	}{
		{"bad json", `{`, "", http.StatusBadRequest},
		{"empty", `{"events":[]}`, "", http.StatusBadRequest},
		{"no valid type", `{"events":[{"type":"hack"}]}`, "", http.StatusBadRequest},
		{"cross origin", `{"events":[{"type":"page_view"}]}`, "https://evil.example", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postClientEvents(t, a, tc.body, tc.origin)
			if rec.Code != tc.want {
				t.Fatalf("expected %d, got %d: %s", tc.want, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestClientEventsBatchLimit(t *testing.T) {
	a := &API{}
	evs := make([]map[string]string, 0, clientEventMaxBatch+1)
	for i := 0; i < clientEventMaxBatch+1; i++ {
		evs = append(evs, map[string]string{"type": "page_view", "name": "chat"})
	}
	body, _ := json.Marshal(map[string]any{"events": evs})
	rec := postClientEvents(t, a, string(body), "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for too many events, got %d", rec.Code)
	}
}

func TestClientEventsRingBufferBounded(t *testing.T) {
	a := &API{}
	a.clientLog.max = 5
	for i := 0; i < 8; i++ {
		body := fmt.Sprintf(`{"events":[{"type":"web_vital","name":"inp","value":%d}]}`, 100+i)
		if rec := postClientEvents(t, a, bytes.NewBufferString(body).String(), ""); rec.Code != http.StatusNoContent {
			t.Fatalf("post %d failed: %d", i, rec.Code)
		}
	}
	sum := a.clientLog.summary()
	if sum["kept"].(int) != 5 || sum["received"].(int64) != 8 {
		t.Fatalf("expected kept=5 received=8, got %#v / %#v", sum["kept"], sum["received"])
	}
	recent := sum["recent"].([]clientEvent)
	if len(recent) != 5 || recent[0].Value != 107 {
		t.Fatalf("expected newest event first, got %#v", recent)
	}
}
