package api

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestIntentAPIReturnsStructuredDecision(t *testing.T) {
	a, st := newAuthTestAPI(t)
	u, err := st.UpsertUser("intent@example.com")
	if err != nil {
		t.Fatal(err)
	}
	ck := sessionCookieForUser(t, a, u.Email)
	call := func(payload map[string]any) map[string]any {
		b, _ := json.Marshal(payload)
		req := httptest.NewRequest("POST", "/api/intent", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(ck)
		rec := httptest.NewRecorder()
		a.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("intent status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	out := call(map[string]any{"text": "帮我查一下今天潮州天气"})
	if out["primary"] != "search" || out["need_web"] != true || out["auto_web"] != true || out["query"] != "今天潮州天气" {
		t.Fatalf("search intent wrong: %v", out)
	}
	out = call(map[string]any{"text": "我的论文里实验方法怎么写的"})
	if out["primary"] != "kb" || out["need_files"] != true || out["auto_files"] != true {
		t.Fatalf("kb intent wrong: %v", out)
	}
	out = call(map[string]any{"text": "帮我查一下今天天气", "web_explicit": true, "web": false})
	if out["need_web"] != false || out["auto_web"] != false {
		t.Fatalf("explicit web off should stay off: %v", out)
	}
	out = call(map[string]any{"text": "帮我弄一下"})
	if out["ambiguous"] != true || out["clarify"] == "" {
		t.Fatalf("vague request should ask clarify: %v", out)
	}
	out = call(map[string]any{"text": "写一个 Python 脚本读取 CSV"})
	if out["primary"] != "code" || out["task"] != "smart" {
		t.Fatalf("code intent wrong: %v", out)
	}
}
