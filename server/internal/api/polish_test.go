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

func TestCleanPolished(t *testing.T) {
	cases := map[string]string{
		"  ```text\n改好的句子。\n```  ": "改好的句子。",
		`"改好的句子。"`:                 "改好的句子。",
		"“改好的句子。”":                 "改好的句子。",
		"「改好的句子。」":                 "改好的句子。",
		`他说“这样更好”，我同意了。`:           `他说“这样更好”，我同意了。`,
		"改好的句子。":                   "改好的句子。",
	}
	for in, want := range cases {
		if got := cleanPolished(in); got != want {
			t.Errorf("cleanPolished(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPolishValidationAndNoModel(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	for _, body := range []string{`{"text":""}`, `{"text":"   "}`} {
		rec := reqToken(a, "POST", "/api/polish", tok, bytes.NewReader([]byte(body)), "application/json")
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "先写点内容") {
			t.Fatalf("empty text: %d %s", rec.Code, rec.Body.String())
		}
	}
	long, _ := json.Marshal(map[string]any{"text": strings.Repeat("字", 4001)})
	rec := reqToken(a, "POST", "/api/polish", tok, bytes.NewReader(long), "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "4000 字") {
		t.Fatalf("too long: %d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, "POST", "/api/polish", tok, bytes.NewReader([]byte(`{"text":"帮我润色一下"}`)), "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "还没有可用模型") {
		t.Fatalf("no model: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPolishUsesOwnModel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(404)
			return
		}
		buf := make([]byte, 16384)
		n, _ := r.Body.Read(buf)
		body := string(buf[:n])
		if strings.Contains(body, `"stream":true`) || strings.Contains(body, `"stream": true`) {
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":{"message":"stream not supported"}}`)
			return
		}
		if !strings.Contains(body, "更简洁") || !strings.Contains(body, "需要改的句子") {
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":{"message":"missing prompt"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"“这是改好的句子。”"}}],"usage":{"prompt_tokens":12,"completion_tokens":9}}`)
	}))
	defer upstream.Close()

	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	body, _ := json.Marshal(map[string]any{"name": "测试润色模型", "base_url": upstream.URL + "/v1", "api_key": "sk-test", "model": "demo-chat", "context": 32000})
	rec := reqToken(a, "POST", "/api/user-models", tok, bytes.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("add model: %d %s", rec.Code, rec.Body.String())
	}
	var added struct{ Model struct{ ID string } }
	json.Unmarshal(rec.Body.Bytes(), &added)

	rec = reqToken(a, "POST", "/api/polish", tok, bytes.NewReader([]byte(`{"text":"这是  需要改的句子","mode":"shorter","model":"`+added.Model.ID+`"}`)), "application/json")
	if rec.Code != 200 {
		t.Fatalf("polish: %d %s", rec.Code, rec.Body.String())
	}
	var out struct{ Text, Mode, Model string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Text != "这是改好的句子。" || out.Mode != "shorter" || out.Model != "测试润色模型" {
		t.Fatalf("unexpected polish response: %+v (%s)", out, rec.Body.String())
	}
}

func TestPolishFallsBackToNextOwnModel(t *testing.T) {
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		fmt.Fprint(w, `{"error":{"message":"bad gateway"}}`)
	}))
	defer broken.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"备用模型改好了。"}}],"usage":{"prompt_tokens":10,"completion_tokens":6}}`)
	}))
	defer good.Close()

	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	add := func(name, base string) {
		body, _ := json.Marshal(map[string]any{"name": name, "base_url": base + "/v1", "api_key": "sk-test", "model": "demo-chat", "context": 32000})
		rec := reqToken(a, "POST", "/api/user-models", tok, bytes.NewReader(body), "application/json")
		if rec.Code != 200 {
			t.Fatalf("add model %s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	add("先加的坏模型", broken.URL)
	add("后加的好模型", good.URL)

	rec := reqToken(a, "POST", "/api/polish", tok, bytes.NewReader([]byte(`{"text":"帮我看看这句话"}`)), "application/json")
	if rec.Code != 200 {
		t.Fatalf("polish fallback: %d %s", rec.Code, rec.Body.String())
	}
	var out struct{ Text, Model string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Text != "备用模型改好了。" || out.Model != "后加的好模型" {
		t.Fatalf("unexpected fallback result: %+v (%s)", out, rec.Body.String())
	}
}
