package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWorkspacePTYAPISSEAndResize(t *testing.T) {
	a, st := newAuthTestAPI(t)
	u, err := st.UpsertUser("pty-api@example.com")
	if err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookieForUser(t, a, u.Email)
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()

	post := func(path string, payload any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(payload)
		req, err := http.NewRequest("POST", srv.URL+path, bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		if resp.StatusCode != 200 {
			t.Fatalf("POST %s status=%d body=%v", path, resp.StatusCode, out)
		}
		return out
	}

	start := post("/api/workspace/terminals", map[string]any{"command": "bash", "pty": true, "cols": 90, "rows": 24})
	term, _ := start["terminal"].(map[string]any)
	id, _ := term["id"].(string)
	if id == "" || term["pty"] != true {
		t.Fatalf("unexpected start response: %v", start)
	}
	defer func() { _ = post("/api/workspace/terminals/stop", map[string]any{"id": id}) }()

	if out := post("/api/workspace/terminals/resize", map[string]any{"id": id, "cols": 120, "rows": 40}); out["ok"] != true {
		t.Fatalf("resize failed: %v", out)
	}
	if out := post("/api/workspace/terminals/write", map[string]any{"id": id, "data": "echo pty-sse-514\n"}); out["ok"] != true {
		t.Fatalf("write failed: %v", out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/workspace/terminals/stream?id="+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("stream request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream status=%d ctype=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var out strings.Builder
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev struct {
			Seq  int64  `json:"seq"`
			Data string `json:"data"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil || ev.Data == "" {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(ev.Data)
		if err != nil {
			t.Fatalf("bad base64 event: %v", err)
		}
		out.Write(b)
		if strings.Contains(out.String(), "pty-sse-514") {
			break
		}
	}
	if !strings.Contains(out.String(), "pty-sse-514") {
		t.Fatalf("SSE did not deliver terminal output: %q (err=%v)", out.String(), sc.Err())
	}
}
