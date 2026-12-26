package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestM9RemotePTYAPIReplayResizeStopAndIsolation(t *testing.T) {
	a, st, u, p, _, _ := setupBoundRemoteProject(t)
	tok := makeToken(t, st, u, "full")
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	doJSON := func(method, path, token string, body any) (int, map[string]any) {
		t.Helper()
		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rd)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	base := "/api/projects/" + p.ID + "/remote/terminals"
	code, out := doJSON("POST", base, tok, map[string]any{"cols": 80, "rows": 24})
	if code != 200 {
		t.Fatalf("start remote pty: %d %v", code, out)
	}
	term, _ := out["terminal"].(map[string]any)
	id, _ := term["id"].(string)
	if id == "" || term["pty"] != true || term["running"] != true {
		t.Fatalf("unexpected terminal: %v", out)
	}
	defer doJSON("POST", base+"/stop", tok, map[string]any{"id": id})

	if code, out = doJSON("POST", base+"/write", tok, map[string]any{"id": id, "data": "printf 'API_PTY_OK_991\\n'\n"}); code != 200 || out["ok"] != true {
		t.Fatalf("write remote pty: %d %v", code, out)
	}
	// 给远端 shell 一点时间输出，然后通过 SSE 读取回放
	time.Sleep(150 * time.Millisecond)
	readSSE := func(path string, want string) (string, int64, int64) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("stream: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
			t.Fatalf("stream status %d ctype %q", resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		var acc strings.Builder
		var lastSeq int64 = -1
		var minSeq int64 = -1
		event := ""
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "event: ") {
				event = strings.TrimSpace(strings.TrimPrefix(line, "event: "))
				continue
			}
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			raw := strings.TrimPrefix(line, "data: ")
			if event == "output" {
				var ev struct {
					Seq  int64  `json:"seq"`
					Data string `json:"data"`
				}
				if json.Unmarshal([]byte(raw), &ev) == nil && ev.Data != "" {
					lastSeq = ev.Seq
					if minSeq < 0 || ev.Seq < minSeq {
						minSeq = ev.Seq
					}
					b, _ := base64.StdEncoding.DecodeString(ev.Data)
					acc.Write(b)
					if want != "" && strings.Contains(acc.String(), want) {
						break
					}
				}
			}
			if event == "status" {
				break
			}
		}
		return acc.String(), lastSeq, minSeq
	}
	got, lastSeq, _ := readSSE(base+"/stream?id="+id, "API_PTY_OK_991")
	if !strings.Contains(got, "API_PTY_OK_991") {
		t.Fatalf("SSE missing output: %q", got)
	}
	// 带 since 重连：只接收新序号，再次写入的新命令能正常回放
	if code, out = doJSON("POST", base+"/write", tok, map[string]any{"id": id, "data": "printf 'API_PTY_SECOND_552\\n'\n"}); code != 200 {
		t.Fatalf("second write: %d %v", code, out)
	}
	time.Sleep(120 * time.Millisecond)
	gotAgain, _, minSeq := readSSE(base+"/stream?id="+id+"&since="+fmt.Sprint(lastSeq), "API_PTY_SECOND_552")
	if !strings.Contains(gotAgain, "API_PTY_SECOND_552") {
		t.Fatalf("reconnect stream missing new output: %q", gotAgain)
	}
	if minSeq <= lastSeq {
		t.Fatalf("since replay repeated old seq: since=%d min=%d", lastSeq, minSeq)
	}
	if code, out = doJSON("POST", base+"/resize", tok, map[string]any{"id": id, "cols": 120, "rows": 40}); code != 200 || out["ok"] != true {
		t.Fatalf("resize: %d %v", code, out)
	}
	if code, out = doJSON("GET", base, tok, nil); code != 200 {
		t.Fatalf("list pty: %d %v", code, out)
	} else if terms, _ := out["terminals"].([]any); len(terms) != 1 {
		t.Fatalf("list terminals: %v", out)
	}
	// 另一个用户无法访问/写入该终端
	other, _ := st.UpsertUser("other-pty@example.com")
	otherTok := "bsk_full_otherpty_1234567890abcdef"
	if _, err := st.CreateAPIToken(other.ID, "full", otherTok[:12], hashAPIToken(otherTok), "full"); err != nil {
		t.Fatal(err)
	}
	if code, _ := doJSON("POST", base+"/write", otherTok, map[string]any{"id": id, "data": "echo hacked\n"}); code != 404 {
		t.Fatalf("other user write should 404, got %d", code)
	}
	if code, out = doJSON("POST", base+"/stop", tok, map[string]any{"id": id}); code != 200 || out["ok"] != true {
		t.Fatalf("stop: %d %v", code, out)
	}
	// 等待退出事件与审计落库
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		seenEnd := false
		for _, e := range st.ListAudit(100) {
			if e.Action == "remote.terminal_end" && strings.Contains(e.Detail, id) {
				seenEnd = true
			}
		}
		if seenEnd {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	seen := map[string]bool{}
	for _, e := range st.ListAudit(100) {
		seen[e.Action] = true
	}
	for _, want := range []string{"remote.terminal_start", "remote.terminal_stop", "remote.terminal_end"} {
		if !seen[want] {
			t.Fatalf("audit missing %s; actions=%v", want, seen)
		}
	}
}
