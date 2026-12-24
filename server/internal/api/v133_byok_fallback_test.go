package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

func v133SSE(w http.ResponseWriter, parts ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, p := range parts {
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", p)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

// 上游不认 stream_options：先 400，去掉后再正常推流，整体应当成功。
func TestStreamRetriesWithoutStreamOptions(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		body := make([]byte, 4096)
		n, _ := r.Body.Read(body)
		if strings.Contains(string(body[:n]), "stream_options") {
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":{"message":"Unsupported parameter: stream_options"}}`)
			return
		}
		v133SSE(w, "你", "好")
	}))
	defer srv.Close()

	a := &API{}
	var got strings.Builder
	p := store.Provider{ID: "own", BaseURL: srv.URL}
	m := config.Model{ID: "demo", Upstream: "demo"}
	wrote, _, err := a.streamOrComplete(context.Background(), p, "", m, []map[string]any{{"role": "user", "content": "hi"}}, func(d string) { got.WriteString(d) }, nil, 5*time.Second)
	if err != nil || !wrote {
		t.Fatalf("wrote=%v err=%v", wrote, err)
	}
	if got.String() != "你好" {
		t.Fatalf("got %q", got.String())
	}
	if hits < 2 {
		t.Fatalf("expected retry without stream_options, hits=%d", hits)
	}
}

// 上游忽略 stream:true，直接回 application/json：应当被当成一次性补全正常展示。
func TestStreamHandlesPlainJSONBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":[{"type":"text","text":"片段数组也能解析"}]}}],"usage":{"prompt_tokens":7,"completion_tokens":9}}`)
	}))
	defer srv.Close()

	a := &API{}
	var got strings.Builder
	wrote, usage, err := a.streamOrComplete(context.Background(), store.Provider{BaseURL: srv.URL}, "", config.Model{ID: "demo"}, []map[string]any{{"role": "user", "content": "hi"}}, func(d string) { got.WriteString(d) }, nil, 5*time.Second)
	if err != nil || !wrote {
		t.Fatalf("wrote=%v err=%v", wrote, err)
	}
	if got.String() != "片段数组也能解析" {
		t.Fatalf("got %q", got.String())
	}
	if usage.PromptTokens != 7 || usage.CompletionTokens != 9 {
		t.Fatalf("usage %+v", usage)
	}
}

// 网关完全不支持流式（stream:true 直接 400）：自动退回非流式，用户仍能拿到回答。
func TestStreamFallsBackToNonStream(t *testing.T) {
	var plainHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		if strings.Contains(string(buf[:n]), `"stream": true`) {
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":{"message":"stream is not supported"}}`)
			return
		}
		plainHits++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"非流式兜底成功"}}]}`)
	}))
	defer srv.Close()

	a := &API{}
	var got strings.Builder
	wrote, _, err := a.streamOrComplete(context.Background(), store.Provider{BaseURL: srv.URL}, "", config.Model{ID: "demo"}, []map[string]any{{"role": "user", "content": "hi"}}, func(d string) { got.WriteString(d) }, nil, 5*time.Second)
	if err != nil || !wrote {
		t.Fatalf("wrote=%v err=%v", wrote, err)
	}
	if got.String() != "非流式兜底成功" {
		t.Fatalf("got %q", got.String())
	}
	if plainHits != 1 {
		t.Fatalf("expected one non-stream call, got %d", plainHits)
	}
}

// 报错要说人话：不同故障给出不同的可行动提示，且不泄露上游原始 JSON。
func TestFriendlyOwnModelStreamErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("upstream 401: {\"error\":{\"message\":\"invalid api key\"}}"), "鉴权失败"},
		{fmt.Errorf("upstream 403: {\"error\":{\"message\":\"账户余额或可用额度不足，请充值后重试\",\"type\":\"insufficient_quota\"}}"), "额度不足"},
		{fmt.Errorf("upstream 403: forbidden"), "鉴权失败"},
		{fmt.Errorf("上游没有返回流式内容"), "网关"},
		{fmt.Errorf("upstream 503: upstream connect error or disconnect/reset before headers. reset reason: connection termination"), "暂时不可用"},
		{fmt.Errorf("upstream 404: {\"error\":{\"message\":\"model_not_found\"}}"), "模型 ID"},
		{fmt.Errorf("upstream 429: quota"), "额度不足"},
		{fmt.Errorf("upstream 400: bad param"), "参数不兼容"},
		{fmt.Errorf("upstream 503: busy"), "暂时不可用"},
		{fmt.Errorf("dial tcp: no such host"), "连不上"},
	}
	for _, c := range cases {
		got := friendlyOwnModelStreamError(c.err)
		if !strings.Contains(got, c.want) {
			t.Fatalf("err %v -> %q, want contains %q", c.err, got, c.want)
		}
		if strings.Contains(got, "{") {
			t.Fatalf("leaked raw upstream json: %q", got)
		}
	}
}

// 鉴权/额度/模型不存在这类错误不该再打一次非流式，既浪费额度也拖慢报错。
func TestStreamOrCompleteSkipsRetryOnAuthAndQuota(t *testing.T) {
	// 404 会换一次候选地址（自动补 /v1），鉴权/额度错误不会重试。
	cases := map[int]int{401: 1, 429: 1, 402: 1, 404: 2}
	for code, wantHits := range cases {
		var hits int
		code := code
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			w.WriteHeader(code)
			fmt.Fprint(w, `{"error":{"message":"denied"}}`)
		}))
		a := &API{}
		wrote, _, err := a.streamOrComplete(context.Background(), store.Provider{BaseURL: srv.URL}, "", config.Model{ID: "demo"}, []map[string]any{{"role": "user", "content": "hi"}}, func(string) {}, nil, 5*time.Second)
		srv.Close()
		if wrote || err == nil {
			t.Fatalf("code %d: wrote=%v err=%v", code, wrote, err)
		}
		if hits != wantHits {
			t.Fatalf("code %d: expected %d upstream calls, got %d", code, wantHits, hits)
		}
	}
}

// 用户漏写 /v1 是最常见的配置错误：补上就应当能用，而不是直接报错。
func TestBaseURLWithoutV1StillWorks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"error":"not found"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"补 /v1 后成功"}}]}`)
	}))
	defer srv.Close()

	a := &API{}
	var got strings.Builder
	wrote, _, err := a.streamOrComplete(context.Background(), store.Provider{BaseURL: srv.URL}, "", config.Model{ID: "demo"}, []map[string]any{{"role": "user", "content": "hi"}}, func(d string) { got.WriteString(d) }, nil, 5*time.Second)
	if err != nil || !wrote || got.String() != "补 /v1 后成功" {
		t.Fatalf("wrote=%v err=%v got=%q", wrote, err, got.String())
	}
}

func TestBaseURLCandidatesDedupe(t *testing.T) {
	if got := baseURLCandidates("https://api.x.com/v1/"); len(got) != 1 || got[0] != "https://api.x.com/v1" {
		t.Fatalf("got %#v", got)
	}
	if got := baseURLCandidates("https://api.x.com/v1/chat/completions"); len(got) != 1 || got[0] != "https://api.x.com/v1" {
		t.Fatalf("got %#v", got)
	}
	if got := baseURLCandidates("https://api.x.com"); len(got) != 2 || got[1] != "https://api.x.com/v1" {
		t.Fatalf("got %#v", got)
	}
}

// 非流式调用过去把上游状态码丢掉，导致「额度不足」被说成「没有响应」。
func TestCompleteKeepsUpstreamStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		fmt.Fprint(w, `{"error":{"message":"账户余额或可用额度不足"}}`)
	}))
	defer srv.Close()
	dir := t.TempDir()
	st, e := store.Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	a := &API{cfg: config.Config{UpstreamBase: srv.URL, UpstreamKey: "k"}, st: st, metrics: newMetrics(), mh: newModelHealth()}
	_, err := a.complete(context.Background(), config.Model{ID: "demo"}, []map[string]any{{"role": "user", "content": "hi"}})
	if err == nil {
		t.Fatal("expected error")
	}
	var he *upstreamHTTPError
	if !errors.As(err, &he) || he.Status != 429 {
		t.Fatalf("status lost: %v", err)
	}
	if !strings.Contains(he.Body, "额度") {
		t.Fatalf("body lost: %q", he.Body)
	}
}
