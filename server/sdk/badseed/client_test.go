package badseed

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientTaskFlow(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/me":
			_ = json.NewEncoder(w).Encode(map[string]any{"user": map[string]any{"id": 7, "email": "sdk@example.com", "tier": "free"}, "role": "user"})
		case r.Method == "POST" && r.URL.Path == "/api/agent/tasks":
			var in CreateTaskInput
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.Message == "" || in.PermissionMode != "plan" {
				t.Errorf("unexpected input: %+v", in)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"session_id": "s1", "task": map[string]any{"id": "t1", "status": "running"}})
		case r.Method == "GET" && r.URL.Path == "/api/agent/tasks/t1":
			_ = json.NewEncoder(w).Encode(map[string]any{"task": map[string]any{"id": "t1", "status": "done", "result": "完成"}})
		case r.Method == "POST" && r.URL.Path == "/api/agent/tasks/t1/events/5/approval":
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in["decision"] != "allow" {
				t.Errorf("bad approval payload: %+v", in)
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == "GET" && r.URL.Path == "/api/agent/tasks/t1/events/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)
			_, _ = w.Write([]byte("event: task\ndata: {\"id\":\"t1\",\"status\":\"running\"}\n\n"))
			fl.Flush()
			_, _ = w.Write([]byte("event: task\ndata: {\"id\":\"t1\",\"status\":\"done\",\"result\":\"流式完成\"}\n\n"))
			fl.Flush()
		case r.Method == "PUT" && r.URL.Path == "/api/workspace/file":
			if r.URL.Query().Get("path") != "a.txt" {
				t.Errorf("bad write path")
			}
			b, _ := io.ReadAll(r.Body)
			if string(b) != "hello" {
				t.Errorf("bad write body: %q", b)
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == "DELETE" && r.URL.Path == "/api/workspace/file":
			if r.URL.Query().Get("path") != "a.txt" {
				t.Errorf("bad delete path")
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == "POST" && r.URL.Path == "/api/workspace/upload":
			_ = r.ParseMultipartForm(1 << 20)
			f, h, err := r.FormFile("file")
			if err != nil || h.Filename != "up.txt" || r.FormValue("path") != "docs/" {
				t.Errorf("bad upload: %v %v", err, h)
			}
			b, _ := io.ReadAll(f)
			if string(b) != "upload-body" {
				t.Errorf("bad upload body: %q", b)
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "bsk_test")
	u, err := c.Me(context.Background())
	if err != nil || u.User.Email != "sdk@example.com" || gotAuth != "Bearer bsk_test" {
		t.Fatalf("me: %+v err=%v auth=%s", u, err, gotAuth)
	}
	res, err := c.CreateTask(context.Background(), CreateTaskInput{Message: "hello", PermissionMode: "plan"})
	if err != nil || res.Task.ID != "t1" || res.SessionID != "s1" {
		t.Fatalf("create: %+v err=%v", res, err)
	}
	task, err := c.WaitTask(context.Background(), "t1", 0, nil)
	if err != nil || task.Status != "done" || task.Result != "完成" {
		t.Fatalf("wait: %+v err=%v", task, err)
	}
	if err := c.Approve(context.Background(), "t1", 5, true); err != nil {
		t.Fatal(err)
	}
	// SSE 流式
	var seen []string
	streamed, err := c.StreamTask(context.Background(), "t1", func(t Task) { seen = append(seen, t.Status) })
	if err != nil || streamed.Status != "done" || streamed.Result != "流式完成" || len(seen) != 2 || seen[0] != "running" {
		t.Fatalf("stream: %+v err=%v seen=%v", streamed, err, seen)
	}
	// 工作区写入、上传、删除
	if err := c.WriteFile(context.Background(), "a.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := c.UploadFile(context.Background(), "docs/", "up.txt", []byte("upload-body")); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteFile(context.Background(), "a.txt"); err != nil {
		t.Fatal(err)
	}
}

func TestClientWorkspaceSearchAndReview(t *testing.T) {
	var reviewBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/agent/sessions":
			if r.URL.Query().Get("q") != "登录页" || r.URL.Query().Get("project_id") != "p1" {
				t.Errorf("bad session query: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"sessions": []map[string]any{{"session_id": "s1", "title": "登录页修复"}}})
		case r.Method == "GET" && r.URL.Path == "/api/workspace/files":
			if r.URL.Query().Get("project_id") != "p1" {
				t.Errorf("bad file query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"files":[{"path":"src/main.go","name":"main.go","size":12},{"path":"src","name":"src","is_dir":true}]}`))
		case r.Method == "GET" && r.URL.Path == "/api/agent/tasks/t1/changes":
			_, _ = w.Write([]byte(`{"changes":[{"path":"a.go","status":"modified","diff":"@@ -1 +1 @@\n-old\n+new","hunks":[{"key":"k1","added":1,"removed":1}]}]}`))
		case r.Method == "POST" && r.URL.Path == "/api/agent/tasks/t1/review":
			_ = json.NewDecoder(r.Body).Decode(&reviewBody)
			_, _ = w.Write([]byte(`{"ok":true,"changes":[{"path":"a.go","status":"modified","file_accepted":true}],"can_rollback":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "bsk_test")
	list, err := c.SearchSessions(context.Background(), "登录页", "p1")
	if err != nil || len(list) != 1 || list[0].SessionID != "s1" {
		t.Fatalf("SearchSessions: %+v err=%v", list, err)
	}
	files, err := c.ListWorkspaceFiles(context.Background(), "p1")
	if err != nil || len(files) != 2 || !files[1].IsDir {
		t.Fatalf("ListWorkspaceFiles: %+v err=%v", files, err)
	}
	changes, err := c.GetTaskChanges(context.Background(), "t1")
	if err != nil || len(changes.Changes) != 1 || len(changes.Changes[0].Hunks) != 1 {
		t.Fatalf("GetTaskChanges: %+v err=%v", changes, err)
	}
	out, err := c.ReviewTaskChanges(context.Background(), "t1", "accept", []ReviewTarget{{Path: "a.go"}}, false)
	if err != nil || !out.Changes[0].FileAccepted {
		t.Fatalf("ReviewTaskChanges: %+v err=%v", out, err)
	}
	if reviewBody["action"] != "accept" || reviewBody["all"] != false {
		t.Fatalf("review body: %+v", reviewBody)
	}
	items, _ := reviewBody["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("review items: %+v", reviewBody)
	}
}
