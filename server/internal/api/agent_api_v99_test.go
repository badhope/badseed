package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

func newV99TestAPI(t *testing.T) (*API, *store.Store, store.User) {
	t.Helper()
	dir := newAgentDataDir(t)
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// 先于 t.TempDir 清理关闭 SQLite，释放 WAL/连接，避免并发测试下目录清理竞态。
	t.Cleanup(func() { _ = st.Close() })
	u, err := st.UpsertUser("dev@example.com")
	if err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: config.Config{Secret: "test-secret", DataDir: dir}, st: st, mux: http.NewServeMux(), metrics: newMetrics(), mh: newModelHealth(), allowPrivateModelURL: true}
	a.routes()
	return a, st, u
}

func makeToken(t *testing.T, st *store.Store, u store.User, scope string) string {
	t.Helper()
	tok := "bsk_" + scope + "_testtoken_1234567890abcdef"
	if _, err := st.CreateAPIToken(u.ID, scope, tok[:12], hashAPIToken(tok), scope); err != nil {
		t.Fatal(err)
	}
	return tok
}

func reqToken(a *API, method, path, token string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	return rec
}

func TestWorkspaceWriteDeleteUploadAndScopes(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	full := makeToken(t, st, u, "full")
	read := makeToken(t, st, u, "read")
	tasks := makeToken(t, st, u, "tasks")

	// read 只能只读
	if rec := reqToken(a, http.MethodGet, "/api/me", read, nil, ""); rec.Code != 200 {
		t.Fatalf("read token me: %d", rec.Code)
	}
	if rec := reqToken(a, http.MethodPut, "/api/workspace/file?path=a.txt", read, strings.NewReader("x"), "text/plain"); rec.Code != 403 {
		t.Fatalf("read token write should be 403: %d %s", rec.Code, rec.Body.String())
	}
	// tasks 可建任务/读工作区，但不能写工作区
	if rec := reqToken(a, http.MethodPost, "/api/agent/tasks", tasks, strings.NewReader(`{"message":""}`), "application/json"); rec.Code != 400 {
		t.Fatalf("tasks token should reach handler and fail validation (400): %d", rec.Code)
	}
	if rec := reqToken(a, http.MethodGet, "/api/workspace/files", tasks, nil, ""); rec.Code != 200 {
		t.Fatalf("tasks token read workspace: %d", rec.Code)
	}
	if rec := reqToken(a, http.MethodPut, "/api/workspace/file?path=a.txt", tasks, strings.NewReader("x"), "text/plain"); rec.Code != 403 {
		t.Fatalf("tasks token write workspace should be 403: %d", rec.Code)
	}
	// full 写入 / 原始读取 / JSON 写入 / 删除
	if rec := reqToken(a, http.MethodPut, "/api/workspace/file?path=notes/a.txt", full, strings.NewReader("hello"), "text/plain"); rec.Code != 200 {
		t.Fatalf("write raw: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqToken(a, http.MethodGet, "/api/workspace/file?path=notes/a.txt", full, nil, ""); rec.Code != 200 || rec.Body.String() != "hello" {
		t.Fatalf("read raw: %d %q", rec.Code, rec.Body.String())
	}
	body, _ := json.Marshal(map[string]string{"path": "json/b.json", "content": `{"ok":true}`})
	if rec := reqToken(a, http.MethodPut, "/api/workspace/file", full, bytes.NewReader(body), "application/json"); rec.Code != 200 {
		t.Fatalf("write json: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqToken(a, http.MethodPut, "/api/workspace/file?path=.badseed/hooks.json", full, strings.NewReader("{}"), "text/plain"); rec.Code != 400 {
		t.Fatalf("reserved path should be rejected: %d", rec.Code)
	}
	if rec := reqToken(a, http.MethodPut, "/api/workspace/file?path=../escape.txt", full, strings.NewReader("x"), "text/plain"); rec.Code != 400 {
		t.Fatalf("escape path should be rejected: %d", rec.Code)
	}
	if rec := reqToken(a, http.MethodDelete, "/api/workspace/file?path=notes", full, nil, ""); rec.Code != 400 {
		t.Fatalf("deleting directory should be rejected: %d", rec.Code)
	}
	// 上传
	var mb bytes.Buffer
	mw := multipart.NewWriter(&mb)
	_ = mw.WriteField("path", "uploads/")
	fw, _ := mw.CreateFormFile("file", "demo.txt")
	_, _ = fw.Write([]byte("uploaded content"))
	_ = mw.Close()
	if rec := reqToken(a, http.MethodPost, "/api/workspace/upload", full, &mb, mw.FormDataContentType()); rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqToken(a, http.MethodGet, "/api/workspace/file?path=uploads/demo.txt", full, nil, ""); rec.Code != 200 || rec.Body.String() != "uploaded content" {
		t.Fatalf("read uploaded: %d %q", rec.Code, rec.Body.String())
	}
	if rec := reqToken(a, http.MethodDelete, "/api/workspace/file?path=notes/a.txt", full, nil, ""); rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqToken(a, http.MethodGet, "/api/workspace/file?path=notes/a.txt", full, nil, ""); rec.Code != 404 {
		t.Fatalf("deleted file should 404: %d", rec.Code)
	}
}

func TestAgentTaskSSEStreamAndCallback(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	full := makeToken(t, st, u, "full")
	task, err := st.CreateAgentTask(u.ID, "sess-sse", "do something", "mock", "Mock", "auto")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.UpdateAgentTaskStatus(task.ID, "done", "全部完成", "", 1)

	rec := reqToken(a, http.MethodGet, "/api/agent/tasks/"+task.ID+"/events/stream", full, nil, "")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("sse headers: %d %v", rec.Code, rec.Header())
	}
	sse := rec.Body.String()
	if !strings.Contains(sse, "event: task") || !strings.Contains(sse, `"result":"全部完成"`) || !strings.Contains(sse, `"status":"done"`) {
		t.Fatalf("unexpected sse body: %s", sse)
	}

	// 回调：创建任务时拒绝内网回调地址
	bad := reqToken(a, http.MethodPost, "/api/agent/tasks", full, strings.NewReader(`{"message":"hi","callback_url":"http://127.0.0.1:9999/x"}`), "application/json")
	if bad.Code != 400 {
		t.Fatalf("private callback should be rejected: %d %s", bad.Code, bad.Body.String())
	}

	// 投递回调：验证签名、负载与只投一次
	var got [][]byte
	var sigs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, b)
		sigs = append(sigs, r.Header.Get("X-Badseed-Signature"))
		if r.Header.Get("X-Badseed-Event") != "task.finished" || r.Header.Get("X-Badseed-Task") != task.ID {
			t.Errorf("bad callback headers: %v", r.Header)
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	oldClient, oldDelays := taskCallbackClient, taskCallbackRetryDelays
	taskCallbackClient, taskCallbackRetryDelays = srv.Client(), nil
	defer func() { taskCallbackClient, taskCallbackRetryDelays = oldClient, oldDelays }()

	secret := newCallbackSecret()
	if err := st.SetAgentTaskCallback(task.ID, srv.URL, secret); err != nil {
		t.Fatal(err)
	}
	a.deliverTaskCallback(u.ID, task.ID)
	if len(got) != 1 {
		t.Fatalf("expected 1 callback, got %d", len(got))
	}
	if sigs[0] != signCallback(secret, got[0]) || !strings.HasPrefix(sigs[0], "sha256=") {
		t.Fatalf("signature mismatch")
	}
	var payload map[string]any
	if err := json.Unmarshal(got[0], &payload); err != nil || payload["event"] != "task.finished" {
		t.Fatalf("bad payload: %s", got[0])
	}
	tm, _ := payload["task"].(map[string]any)
	if tm["id"] != task.ID || tm["result"] != "全部完成" || tm["status"] != "done" {
		t.Fatalf("bad task payload: %v", tm)
	}
	// 第二次调用不应重复投递
	a.deliverTaskCallback(u.ID, task.ID)
	if len(got) != 1 {
		t.Fatalf("callback should only deliver once, got %d", len(got))
	}
	// 数据库里标记已投递时间
	t2, _ := st.GetAgentTask(u.ID, task.ID)
	if t2.CallbackAt == 0 || t2.CallbackError != "" {
		t.Fatalf("callback state not recorded: %+v", t2)
	}
	_ = time.Now()
}
