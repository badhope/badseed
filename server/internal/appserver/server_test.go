package appserver

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "badseed.local/sdk/badseed"
)

func TestAppServerCoreMethods(t *testing.T) {
	var approvedDecision string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/agent/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"sessions": []any{map[string]any{"session_id": "s1", "title": "演示会话", "status": "done"}}})
	})
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"session": map[string]any{"id": "sess-new", "title": "新会话"}})
	})
	mux.HandleFunc("POST /api/agent/tasks", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Message        string `json:"message"`
			PermissionMode string `json:"permission_mode"`
			SessionID      string `json:"session_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		id := "t1"
		if strings.Contains(in.Message, "继续上次") {
			id = "t2"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": id, "session_id": "s1", "status": "running", "prompt": in.Message, "permission_mode": in.PermissionMode}, "session_id": "s1"})
	})
	mux.HandleFunc("GET /api/agent/tasks/t1", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": "t1", "session_id": "s1", "status": "running", "prompt": "写报告"}})
	})
	mux.HandleFunc("GET /api/agent/tasks/failed1", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": "failed1", "session_id": "s1", "status": "error", "model": "mock", "permission_mode": "confirm", "resume_prompt": "继续上次未完成的任务"}})
	})
	mux.HandleFunc("POST /api/agent/tasks/t1/cancel", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/agent/tasks/t1/events/5/approval", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Decision string `json:"decision"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		approvedDecision = in.Decision
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"session.list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"session.create"}`,
		`{"jsonrpc":"2.0","id":5,"method":"task.create","params":{"message":"写报告","permission_mode":"confirm"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"task.approve","params":{"task_id":"t1","event_id":5,"allow":true}}`,
		`{"jsonrpc":"2.0","id":7,"method":"task.cancel","params":{"task_id":"t1"}}`,
		`{"jsonrpc":"2.0","id":8,"method":"task.get","params":{"task_id":"t1"}}`,
		`{"jsonrpc":"2.0","id":9,"method":"task.resume","params":{"task_id":"failed1"}}`,
		`{"jsonrpc":"2.0","id":10,"method":"task.resume","params":{"task_id":"t1"}}`,
		`{"jsonrpc":"2.0","id":11,"method":"nope"}`,
		`not-json`,
		`{"jsonrpc":"2.0","id":12,"method":"shutdown"}`,
	}, "\n") + "\n"
	var buf strings.Builder
	if err := Serve(context.Background(), strings.NewReader(input), &buf, sdk.New(ts.URL, "test-token")); err != nil {
		t.Fatalf("Serve 失败：%v", err)
	}
	respByID := map[string]map[string]any{}
	parseErr := false
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("输出不是合法 JSON：%q", line)
		}
		if m["error"] != nil {
			if m["id"] == nil {
				if int(m["error"].(map[string]any)["code"].(float64)) == -32700 {
					parseErr = true
				}
				continue
			}
		}
		idRaw, _ := json.Marshal(m["id"])
		respByID[string(idRaw)] = m
	}
	if !parseErr {
		t.Fatalf("非法 JSON 应返回 -32700 解析错误：%s", buf.String())
	}
	resultOf := func(id string) map[string]any {
		m := respByID[id]
		if m == nil {
			t.Fatalf("缺少 id=%s 的响应：%s", id, buf.String())
		}
		if m["error"] != nil {
			t.Fatalf("id=%s 返回错误：%+v", id, m["error"])
		}
		r, _ := m["result"].(map[string]any)
		return r
	}
	if resultOf("1")["protocolVersion"] != ProtocolVersion {
		t.Fatalf("initialize 协议版本异常：%+v", respByID["1"])
	}
	if resultOf("3")["sessions"] == nil || len(resultOf("3")["sessions"].([]any)) != 1 {
		t.Fatalf("session.list 异常：%+v", respByID["3"])
	}
	if resultOf("4")["session"].(map[string]any)["id"] != "sess-new" {
		t.Fatalf("session.create 异常：%+v", respByID["4"])
	}
	if resultOf("5")["task"].(map[string]any)["id"] != "t1" {
		t.Fatalf("task.create 异常：%+v", respByID["5"])
	}
	if approvedDecision != "allow" {
		t.Fatalf("task.approve 未传递 allow：%q", approvedDecision)
	}
	if resultOf("7")["ok"] != true {
		t.Fatalf("task.cancel 异常：%+v", respByID["7"])
	}
	if resultOf("9")["task"].(map[string]any)["id"] != "t2" {
		t.Fatalf("task.resume 应创建续做任务 t2：%+v", respByID["9"])
	}
	if e := respByID["10"]["error"].(map[string]any); int(e["code"].(float64)) != -32009 {
		t.Fatalf("运行中任务 resume 应返回冲突：%+v", e)
	}
	if e := respByID["11"]["error"].(map[string]any); int(e["code"].(float64)) != -32601 {
		t.Fatalf("未知方法应返回 -32601：%+v", e)
	}
	if resultOf("12")["ok"] != true {
		t.Fatalf("shutdown 异常：%+v", respByID["12"])
	}
}

func TestAppServerTaskSubscribeStreamsUpdates(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/agent/tasks/stream1/events/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		fl, _ := w.(http.Flusher)
		write := func(status string) {
			b, _ := json.Marshal(map[string]any{"id": "stream1", "session_id": "s1", "status": status, "events": []any{map[string]any{"id": 1, "name": "read", "status": "done", "summary": "读文件"}}})
			_, _ = w.Write([]byte("event: task\ndata: " + string(b) + "\n\n"))
			if fl != nil {
				fl.Flush()
			}
		}
		write("running")
		time.Sleep(80 * time.Millisecond)
		write("done")
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- Serve(context.Background(), inR, outW, sdk.New(ts.URL, "tok"))
		_ = outW.Close()
	}()
	lines := make(chan string, 20)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	enc := json.NewEncoder(inW)
	send := func(v any) {
		if err := enc.Encode(v); err != nil {
			t.Fatalf("写请求失败：%v", err)
		}
	}
	nextID := func(id string) map[string]any {
		deadline := time.After(4 * time.Second)
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					t.Fatalf("输出提前关闭")
				}
				var m map[string]any
				if json.Unmarshal([]byte(line), &m) != nil {
					continue
				}
				if fmtID(m["id"]) == id {
					return m
				}
			case <-deadline:
				t.Fatalf("等待 id=%s 响应超时", id)
			}
		}
	}
	send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	nextID("1")
	send(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "task.subscribe", "params": map[string]any{"task_id": "stream1"}})
	subResp := nextID("2")
	if subResp["error"] != nil {
		t.Fatalf("subscribe 失败：%+v", subResp)
	}
	gotUpdate, gotFinished := false, false
	deadline := time.After(5 * time.Second)
	for !(gotUpdate && gotFinished) {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("输出提前关闭：update=%v finished=%v", gotUpdate, gotFinished)
			}
			var m map[string]any
			_ = json.Unmarshal([]byte(line), &m)
			method, _ := m["method"].(string)
			if method == "task.update" {
				params, _ := m["params"].(map[string]any)
				if params["subscription_id"] != nil && params["task_id"] == "stream1" {
					gotUpdate = true
				}
			}
			if method == "task.finished" {
				gotFinished = true
			}
		case <-deadline:
			t.Fatalf("等待流式通知超时：update=%v finished=%v", gotUpdate, gotFinished)
		}
	}
	send(map[string]any{"jsonrpc": "2.0", "id": 3, "method": "shutdown"})
	nextID("3")
	_ = inW.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("Serve 未退出")
	}
}

func fmtID(v any) string {
	if v == nil {
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func TestAppServerJSONRPCErrorRecovery(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	defer ts.Close()
	input := strings.Join([]string{
		`{"jsonrpc":"1.0","id":99,"method":"ping"}`,
		`{"jsonrpc":"2.0","method":"不存在的通知"}`,
		`{"jsonrpc":"2.0","id":"p1","method":"ping"}`,
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`,
		`{"jsonrpc":"2.0","id":100,"method":"shutdown"}`,
	}, "\n") + "\n"
	var buf strings.Builder
	if err := Serve(context.Background(), strings.NewReader(input), &buf, sdk.New(ts.URL, "tok")); err != nil {
		t.Fatalf("Serve 失败：%v", err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("应有 4 行响应（通知不响应），实际 %d：%s", len(lines), buf.String())
	}
	var invalid, pong, batch, shutdown map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &invalid); err != nil {
		t.Fatal(err)
	}
	if e, _ := invalid["error"].(map[string]any); e == nil || int(e["code"].(float64)) != -32600 || int(invalid["id"].(float64)) != 99 {
		t.Fatalf("非法版本应返回 -32600 并回显 id=99：%s", lines[0])
	}
	if err := json.Unmarshal([]byte(lines[1]), &pong); err != nil {
		t.Fatal(err)
	}
	if pong["id"] != "p1" || pong["error"] != nil {
		t.Fatalf("未知通知后应继续处理 ping：%s", lines[1])
	}
	if err := json.Unmarshal([]byte(lines[2]), &batch); err != nil {
		t.Fatal(err)
	}
	if e, _ := batch["error"].(map[string]any); e == nil || int(e["code"].(float64)) != -32600 {
		t.Fatalf("批量数组应返回 -32600：%s", lines[2])
	}
	if err := json.Unmarshal([]byte(lines[3]), &shutdown); err != nil {
		t.Fatal(err)
	}
	if shutdown["error"] != nil {
		t.Fatalf("shutdown 异常：%s", lines[3])
	}
}
