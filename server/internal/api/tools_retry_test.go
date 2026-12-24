package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestCompleteToolHTTPRetriesTransient503(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n < 3 {
			http.Error(w, `upstream connect error`, http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`))
	}))
	defer srv.Close()

	text, _, _, _, err := completeToolHTTP(context.Background(), []toolEndpoint{{ID: "x", BaseURL: srv.URL, Key: "k"}}, "m", []map[string]any{{"role": "user", "content": "hi"}}, nil, toolHTTPOpts{Timeout: 2 * time.Second, MaxBody: 1 << 20})
	if err != nil {
		t.Fatalf("expected retry success, got %v", err)
	}
	if text != "ok" || atomic.LoadInt32(&calls) != 3 {
		t.Fatalf("text=%q calls=%d", text, calls)
	}
}

func TestCompleteToolHTTPDoesNotRetryQuota(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		http.Error(w, `{"error":{"type":"insufficient_quota"}}`, http.StatusTooManyRequests)
	}))
	defer srv.Close()

	_, _, _, _, err := completeToolHTTP(context.Background(), []toolEndpoint{{ID: "x", BaseURL: srv.URL, Key: "k"}}, "m", []map[string]any{{"role": "user", "content": "hi"}}, nil, toolHTTPOpts{Timeout: time.Second, MaxBody: 1 << 20})
	if err == nil || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("429 should not retry: calls=%d err=%v", calls, err)
	}
}

func TestCompleteToolHTTPFallsBackToV1BaseURL(t *testing.T) {
	var hit404, hitOK int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chat/completions" {
			hit404++
			http.Error(w, `{"error":{"message":"not found"}}`, http.StatusNotFound)
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		hitOK++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"}}]}`))
	}))
	defer srv.Close()
	text, _, _, _, err := completeToolHTTP(context.Background(),
		[]toolEndpoint{{ID: "own", BaseURL: srv.URL}},
		"m", []map[string]any{{"role": "user", "content": "hi"}}, nil,
		toolHTTPOpts{Timeout: 3 * time.Second, MaxBody: 1 << 20})
	if err != nil || text != "OK" {
		t.Fatalf("缺 /v1 的地址应自动补全并成功：text=%q err=%v", text, err)
	}
	if hit404 != 1 || hitOK != 1 {
		t.Fatalf("应先试原地址再回退 /v1：hit404=%d hitOK=%d", hit404, hitOK)
	}
}
