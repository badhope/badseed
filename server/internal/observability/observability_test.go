package observability

import (
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

func TestRedactTextMasksSecrets(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"token=bsk_abcdef1234567890", "token=[REDACTED]"},
		{"Authorization: Bearer sk-abcdefghijklmnop", "Authorization: [REDACTED]"},
		{"api_key=sk-1234567890abcdefgh", "api_key=[REDACTED]"},
		{"GET /auth/magic?t=abcdef0123456789&x=1", "GET /auth/magic?t=[REDACTED]&x=1"},
		{"password: hunter2", "password: [REDACTED]"},
		{"prefix bsk_abc123456789 suffix", "prefix [REDACTED] suffix"},
	}
	for _, c := range cases {
		got := RedactText(c.in)
		if strings.Contains(got, "bsk_") || strings.Contains(got, "sk-123") || strings.Contains(got, "hunter2") || strings.Contains(got, "abcdef0123456789") {
			t.Fatalf("redaction leaked for %q: %q", c.in, got)
		}
		if !strings.Contains(got, "[REDACTED]") {
			t.Fatalf("redaction did not mark %q: %q", c.in, got)
		}
	}
}

func TestRotatingWriterRollsAndKeepsBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.jsonl")
	w, err := NewRotatingWriter(path, 40, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if _, err := w.Write([]byte("0123456789abcdef\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, path + ".1", path + ".2"} {
		st, err := os.Stat(name)
		if err != nil || st.Size() == 0 {
			t.Fatalf("expected rotated file %s: err=%v", name, err)
		}
	}
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Fatalf("old rotation beyond maxFiles should be removed: %v", err)
	}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Fatal("write after close should fail")
	}
}

func TestInitLoggingJSONRedactionAndBridge(t *testing.T) {
	dir := t.TempDir()
	h, err := InitLogging(LogConfig{Dir: dir, MaxMB: 1, MaxFiles: 2})
	if err != nil {
		t.Fatal(err)
	}
	slog.Info("model_call", "api_key", "sk-live-abcdefghijklmnop", "note", "Bearer abcdefghijklmnop")
	log.Printf("legacy line token=bsk_supersecret1234567890")
	_ = h.Close()

	raw, err := os.ReadFile(filepath.Join(dir, "badseed.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "sk-live") || strings.Contains(text, "supersecret") {
		t.Fatalf("secret leaked in logs: %s", text)
	}
	if !strings.Contains(text, "[REDACTED]") {
		t.Fatalf("expected redaction marker: %s", text)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected at least 2 log lines, got %d: %s", len(lines), text)
	}
	for _, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line is not JSON: %q err=%v", line, err)
		}
		if rec["msg"] == nil || rec["level"] == nil {
			t.Fatalf("expected structured fields in %q", line)
		}
	}
}

func TestRuntimeMetricsSpanAndSlowRequestPersistence(t *testing.T) {
	dir := t.TempDir()
	r := NewRuntime(dir, WithSlowRequestThreshold(5*time.Millisecond))
	ctx, span := r.StartSpan(context.Background(), "agent.task", attribute.String("badseed.task_id", "task-1"))
	ctx = WithTaskID(ctx, "task-1")
	ctx, child := r.StartSpan(ctx, "agent.tool.read", attribute.String("badseed.tool", "read"))
	FinishSpan(child, nil)
	FinishSpan(span, nil)
	tid := TraceIDFromContext(ctx)
	if len(tid) != 32 {
		t.Fatalf("expected trace id, got %q", tid)
	}
	spans := r.QuerySpans(tid, "", 20)
	if len(spans) != 2 {
		t.Fatalf("expected 2 spans, got %d: %+v", len(spans), spans)
	}
	if byTask := r.QuerySpans("", "task-1", 20); len(byTask) < 1 {
		t.Fatalf("expected task id lookup to find task span, got %+v", byTask)
	}
	if recent := r.RecentTraces(5); len(recent) != 1 || recent[0]["trace_id"] != tid {
		t.Fatalf("unexpected recent traces: %+v", recent)
	}

	r.RecordHTTP("GET", "/api/health", 200, 20*time.Millisecond, tid)
	r.RecordHTTP("GET", "/api/boom", 500, 2*time.Millisecond, tid)
	r.RecordTask("done", "mock", 35*time.Millisecond)
	r.RecordTask("error", "mock", 5*time.Millisecond)
	r.RecordModel("mock", "mock", true, 10*time.Millisecond, 2*time.Millisecond)
	r.RecordModel("mock", "mock", false, 3*time.Millisecond, 0)
	r.RecordTool("read", true, 4*time.Millisecond)
	r.RecordTool("write", false, 1*time.Millisecond)
	release := r.StartSSE("chat")
	if got := r.Snapshot()["sse_active"].(int64); got != 1 {
		t.Fatalf("sse active = %d", got)
	}
	release()
	release()
	r.RecordBackup(true)
	r.RecordProbe("target", false)
	r.RecordProbe("target", true)

	snap := r.Snapshot()
	if snap["http_requests_total"].(int64) != 2 || snap["http_errors_total"].(int64) != 1 {
		t.Fatalf("unexpected http snapshot: %+v", snap)
	}
	if snap["tasks_total"].(int64) != 2 || snap["tasks_errors"].(int64) != 1 {
		t.Fatalf("unexpected task snapshot: %+v", snap)
	}
	if snap["tool_calls_total"].(int64) != 2 || snap["tool_errors"].(int64) != 1 {
		t.Fatalf("unexpected tool snapshot: %+v", snap)
	}
	if snap["backup_success_total"].(int64) != 1 || snap["backup_last_success_at"].(int64) == 0 {
		t.Fatalf("unexpected backup snapshot: %+v", snap)
	}
	if snap["sse_active"].(int64) != 0 || snap["sse_connections_total"].(int64) != 1 {
		t.Fatalf("unexpected sse snapshot: %+v", snap)
	}
	slow := r.RecentRequests(10, true, false)
	if len(slow) != 1 || slow[0].TraceID != tid || slow[0].Route != "/api/health" {
		t.Fatalf("unexpected slow requests: %+v", slow)
	}
	errs := r.RecentRequests(10, false, true)
	if len(errs) != 1 || errs[0].Status != 500 {
		t.Fatalf("unexpected error requests: %+v", errs)
	}
	fileBytes, err := os.ReadFile(filepath.Join(dir, "logs", "slow-requests.jsonl"))
	if err != nil || !strings.Contains(string(fileBytes), tid) {
		t.Fatalf("slow request file missing trace: err=%v content=%s", err, string(fileBytes))
	}

	// Prometheus 抓取格式与指标名
	rec := httptest.NewRecorder()
	r.MetricsHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{"badseed_http_requests_total", "badseed_agent_tasks_total", "badseed_model_requests_total", "badseed_agent_tool_calls_total", "badseed_sse_connections_total", "go_goroutines"} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %s", want)
		}
	}

	// 增量 rollup 只返回一次，二次调用归零
	d := r.RollupDelta()
	if d.HTTPTotal != 2 || d.TasksOK != 1 || d.TasksError != 1 || d.ToolOK != 1 || d.ToolError != 1 || d.ModelOK != 1 || d.ModelError != 1 {
		t.Fatalf("unexpected delta: %+v", d)
	}
	if !r.RollupDelta().IsZero() {
		t.Fatal("second delta should be zero")
	}
}

func TestContextWithTaskTraceContinuesTrace(t *testing.T) {
	r := NewRuntime(t.TempDir())
	ctx, span := r.StartSpan(context.Background(), "http GET /api/agent/tasks")
	parentTid := TraceIDFromContext(ctx)
	FinishSpan(span, nil)
	taskCtx := ContextWithTaskTrace(context.Background(), "task-42", parentTid)
	taskCtx = WithTaskID(taskCtx, "task-42")
	taskCtx, taskSpan := r.StartSpan(taskCtx, "agent.task", attribute.String("badseed.task_id", "task-42"))
	if got := TraceIDFromContext(taskCtx); got != parentTid {
		t.Fatalf("task trace id = %q, want %q", got, parentTid)
	}
	FinishSpan(taskSpan, nil)
	if spans := r.QuerySpans(parentTid, "", 20); len(spans) != 2 {
		t.Fatalf("expected both request and task spans in same trace, got %+v", spans)
	}
}
