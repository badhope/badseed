package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"badseed.local/internal/observability"
	"badseed.local/internal/store"
)

func TestObservabilityAdminEndpointsTraceHeaderAndPersistence(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	if err := st.SetRole(u.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	a.cfg.SlowRequestMS = 5
	a.obs = observability.NewRuntime(a.cfg.DataDir, observability.WithSlowRequestThreshold(5*time.Millisecond))
	a.clientLog.SetDataDir(a.cfg.DataDir)
	a.mux.HandleFunc("GET /api/test/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(15 * time.Millisecond)
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	tok := makeToken(t, st, u, "full")
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()

	// 普通请求：响应头带 trace id，且 span 可被后台按 trace 查询
	resp, err := http.Get(srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	healthTrace := resp.Header.Get("X-Trace-Id")
	if len(healthTrace) != 32 {
		t.Fatalf("expected 32-char X-Trace-Id, got %q", healthTrace)
	}

	// 慢请求持久化并带同一个 trace id
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/test/slow", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	slowTrace := resp.Header.Get("X-Trace-Id")
	if len(slowTrace) != 32 || slowTrace == healthTrace {
		t.Fatalf("unexpected slow trace id %q", slowTrace)
	}

	// 客户端错误事件：写入滚动 JSONL 并自动脱敏
	evBody := `{"events":[{"type":"js_error","path":"/tasks","detail":"boom bsk_clientsecret1234567890 token=abc12345"}]}`
	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/client-events", strings.NewReader(evBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", srv.URL)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("client events status = %d", resp.StatusCode)
	}
	evRaw, err := os.ReadFile(filepath.Join(a.cfg.DataDir, "logs", "client-events.jsonl"))
	if err != nil {
		t.Fatalf("client events not persisted: %v", err)
	}
	if strings.Contains(string(evRaw), "bsk_clientsecret") || strings.Contains(string(evRaw), "abc12345") || !strings.Contains(string(evRaw), "[REDACTED]") {
		t.Fatalf("client event secret leaked: %s", string(evRaw))
	}

	// 管理员接口
	adminGet := func(path string) (*http.Response, []byte) {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		return r, b
	}
	r, body := adminGet("/api/admin/observability")
	if r.StatusCode != 200 {
		t.Fatalf("observability endpoint = %d %s", r.StatusCode, string(body))
	}
	var ov struct {
		Summary      map[string]any                `json:"summary"`
		Trends       []store.ObservabilityMinute   `json:"trends"`
		SlowRequests []observability.RequestRecord `json:"slow_requests"`
		ClientEvents map[string]any                `json:"client_events"`
	}
	if err := json.Unmarshal(body, &ov); err != nil {
		t.Fatal(err)
	}
	if ov.Summary["http_requests_total"].(float64) < 2 {
		t.Fatalf("unexpected summary: %+v", ov.Summary)
	}
	if len(ov.Trends) == 0 || ov.Trends[0].HTTPTotal < 2 {
		t.Fatalf("expected persisted trend rows, got %+v", ov.Trends)
	}
	foundSlow := false
	for _, s := range ov.SlowRequests {
		if strings.Contains(s.Route, "/api/test/slow") {
			foundSlow = true
			if s.TraceID != slowTrace {
				t.Fatalf("slow request trace mismatch: %+v", s)
			}
			if s.Route != "GET /api/test/slow" {
				t.Fatalf("expected route pattern, got %q", s.Route)
			}
		}
	}
	if !foundSlow {
		t.Fatalf("slow request not recorded: %+v", ov.SlowRequests)
	}
	if ov.ClientEvents["persisted"] != true {
		t.Fatalf("expected client events persisted flag: %+v", ov.ClientEvents)
	}

	// trace 查询
	r, body = adminGet("/api/admin/traces?trace_id=" + healthTrace)
	if r.StatusCode != 200 || !strings.Contains(string(body), "http GET /api/health") {
		t.Fatalf("trace query failed: %d %s", r.StatusCode, string(body))
	}
	r, body = adminGet("/api/admin/traces?trace_id=bad")
	if r.StatusCode != 400 {
		t.Fatalf("invalid trace id should be 400: %d %s", r.StatusCode, string(body))
	}

	// 记录一次任务/模型/工具事件，确保对应指标族有样本后再抓取
	a.obs.RecordTask("done", "mock", 12*time.Millisecond)
	a.obs.RecordModel("mock", "mock", true, 8*time.Millisecond, time.Millisecond)
	a.obs.RecordTool("write", true, 2*time.Millisecond)

	// Prometheus 端点：未授权拒绝，管理员令牌可抓取
	resp, err = http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /metrics = %d", resp.StatusCode)
	}
	r, body = adminGet("/metrics")
	if r.StatusCode != 200 {
		t.Fatalf("/metrics = %d %s", r.StatusCode, string(body))
	}
	for _, metric := range []string{"badseed_http_requests_total", "badseed_http_request_duration_seconds", "badseed_sse_connections", "badseed_agent_tasks_total", "badseed_model_requests_total", "badseed_agent_tool_calls_total"} {
		if !strings.Contains(string(body), metric) {
			t.Fatalf("prometheus output missing %s", metric)
		}
	}
	if strings.Contains(string(body), "bsk_") {
		t.Fatalf("token leaked into /metrics output")
	}

	// 管理页包含可观测性入口与脚本函数
	_, body = adminGet("/admin")
	if !strings.Contains(string(body), "renderObservability") || !strings.Contains(string(body), "可观测") {
		t.Fatalf("admin page missing observability UI")
	}
}

func TestHealthProbeResolvesStaleAlertAfterRestart(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	if err := st.SetRole(u.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	a.obs = observability.NewRuntime(a.cfg.DataDir)
	a.cfg.BackupMaxAgeHours = 30
	if _, err := st.BackupNow(a.backupDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAlertEvent("backup", "backups", "firing", "旧告警"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAlertEvent("backup", "backups", "still_failing", "旧告警持续"); err != nil {
		t.Fatal(err)
	}
	// 模拟重启：新 API 的 probeResults 为空，但数据库里仍留着未关闭的告警。
	res := a.runObservabilityProbes(context.Background())
	if len(res) != 1 || !res[0].OK {
		t.Fatalf("fresh backup probe should be ok: %+v", res)
	}
	alerts, _ := st.ListAlertEvents(10)
	if len(alerts) != 3 || alerts[0].Kind != "backup" || alerts[0].Status != "resolved" {
		t.Fatalf("重启后首次健康探测应补发 resolved: %+v", alerts)
	}
	// 再次探测不应重复记录 resolved。
	a.runObservabilityProbes(context.Background())
	alerts, _ = st.ListAlertEvents(10)
	if len(alerts) != 3 {
		t.Fatalf("resolved 不应重复写入: %+v", alerts)
	}
}

func TestHealthProbesBackupAlertsAndRecovery(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	if err := st.SetRole(u.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	a.obs = observability.NewRuntime(a.cfg.DataDir)
	a.cfg.AlertCooldown = time.Minute
	a.cfg.BackupMaxAgeHours = 30
	var healthy atomic.Bool
	healthy.Store(true)
	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": "test"})
	}))
	defer healthSrv.Close()
	a.cfg.AlertProbeURLs = []string{healthSrv.URL}

	// 第一次：健康入口正常，但没有备份 -> 产生一条 backup firing 告警
	res := a.runObservabilityProbes(context.Background())
	if len(res) != 2 {
		t.Fatalf("expected 2 results, got %+v", res)
	}
	if !res[0].OK || res[1].OK {
		t.Fatalf("unexpected first probe results: %+v", res)
	}
	alerts, _ := st.ListAlertEvents(50)
	if len(alerts) != 1 || alerts[0].Kind != "backup" || alerts[0].Status != "firing" {
		t.Fatalf("unexpected alerts after first probe: %+v", alerts)
	}
	// 冷却期内再次探测不重复告警
	a.runObservabilityProbes(context.Background())
	alerts, _ = st.ListAlertEvents(50)
	if len(alerts) != 1 {
		t.Fatalf("cooldown should suppress duplicate alert, got %+v", alerts)
	}

	// 创建一份可用备份 -> 恢复并记录 resolved，同时更新时间戳指标
	if _, err := st.BackupNow(a.backupDir()); err != nil {
		t.Fatal(err)
	}
	res = a.runObservabilityProbes(context.Background())
	if len(res) != 2 || !res[1].OK || !res[1].Verified {
		t.Fatalf("backup probe should recover: %+v", res)
	}
	alerts, _ = st.ListAlertEvents(50)
	if len(alerts) != 2 || alerts[0].Kind != "backup" || alerts[0].Status != "resolved" {
		t.Fatalf("expected backup resolved alert: %+v", alerts)
	}
	if snap := a.obs.Snapshot(); snap["backup_last_success_at"].(int64) == 0 {
		t.Fatalf("backup last success timestamp not set: %+v", snap)
	}

	// 健康入口故障：firing；冷却期不重复；恢复后 resolved
	healthy.Store(false)
	res = a.runObservabilityProbes(context.Background())
	if res[0].OK {
		t.Fatalf("health probe should fail: %+v", res[0])
	}
	alerts, _ = st.ListAlertEvents(50)
	if len(alerts) != 3 || alerts[0].Kind != "health" || alerts[0].Status != "firing" {
		t.Fatalf("expected health firing alert: %+v", alerts)
	}
	a.runObservabilityProbes(context.Background())
	alerts, _ = st.ListAlertEvents(50)
	if len(alerts) != 3 {
		t.Fatalf("health cooldown suppressed alert failed: %+v", alerts)
	}
	// 模拟冷却期已过：仍失败时应再提醒一次
	a.probeMu.Lock()
	a.alertLast[res[0].Target] = time.Now().Add(-2 * time.Minute)
	a.probeMu.Unlock()
	a.runObservabilityProbes(context.Background())
	alerts, _ = st.ListAlertEvents(50)
	if len(alerts) != 4 || alerts[0].Status != "still_failing" {
		t.Fatalf("expected repeat firing alert: %+v", alerts)
	}
	healthy.Store(true)
	res = a.runObservabilityProbes(context.Background())
	if !res[0].OK {
		t.Fatalf("health probe should recover: %+v", res[0])
	}
	alerts, _ = st.ListAlertEvents(50)
	if len(alerts) != 5 || alerts[0].Kind != "health" || alerts[0].Status != "resolved" {
		t.Fatalf("expected health resolved alert: %+v", alerts)
	}
	notes, _ := st.ListNotifications(u.ID, 20)
	if len(notes) == 0 {
		t.Fatalf("expected alert notifications for admin")
	}
	if snap := a.probeSnapshot(); len(snap["results"].([]probeResult)) != 2 {
		t.Fatalf("unexpected probe snapshot: %+v", snap)
	}
}

func TestAgentTaskTraceSpansAndMetrics(t *testing.T) {
	a, u, dir := newAgentTestAPI(t)
	a.cfg.MemoryAuto = false
	a.obs = observability.NewRuntime(dir)
	sess, err := a.st.CreateSession(u.ID, "mock")
	if err != nil {
		t.Fatal(err)
	}
	task, err := a.st.CreateAgentTask(u.ID, sess.ID, "写一个 hello.txt", "mock", "Mock", "auto")
	if err != nil {
		t.Fatal(err)
	}
	traceID := strings.Repeat("ab", 16)
	if err := a.st.SetAgentTaskTrace(task.ID, traceID); err != nil {
		t.Fatal(err)
	}
	srv := mockModelServer(t, func(call int, msgs []map[string]any) map[string]any {
		if call == 1 {
			return map[string]any{
				"choices": []any{map[string]any{"message": map[string]any{
					"content": "",
					"tool_calls": []any{map[string]any{
						"id": "call_1", "type": "function",
						"function": map[string]any{"name": "write", "arguments": `{"path":"hello.txt","content":"trace me"}`},
					}},
				}}},
				"usage": map[string]any{"prompt_tokens": 5, "completion_tokens": 3},
			}
		}
		return map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "完成：已写入 hello.txt"}}},
			"usage":   map[string]any{"prompt_tokens": 7, "completion_tokens": 4},
		}
	})
	am := agentModel{ID: "mock", Name: "Mock", Upstream: "mock", Context: 64000, Own: true, BaseURL: srv.URL, Key: "test"}
	a.runAgentTask(u, task, am, false)
	got, err := a.st.GetAgentTask(u.ID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "done" {
		t.Fatalf("task not done: %+v", got)
	}
	if tm := a.agentTaskMap(u, got); tm["trace_id"] != traceID {
		t.Fatalf("task map trace_id = %v, want %s", tm["trace_id"], traceID)
	}
	spans := a.obs.QuerySpans(traceID, "", 200)
	if len(spans) < 4 {
		t.Fatalf("expected request-less task spans (task + 2 model + tool), got %d: %+v", len(spans), spans)
	}
	names := map[string]bool{}
	for _, sp := range spans {
		names[sp.Name] = true
		if sp.TraceID != traceID {
			t.Fatalf("span %s in wrong trace %s", sp.Name, sp.TraceID)
		}
	}
	for _, want := range []string{"agent.task", "agent.tool.write", "model.agent.complete"} {
		if !names[want] {
			t.Fatalf("missing span %q in %+v", want, names)
		}
	}
	if byTask := a.obs.QuerySpans("", task.ID, 100); len(byTask) < 2 {
		t.Fatalf("task_id span filter should include task/tool/model spans, got %d", len(byTask))
	}
	snap := a.obs.Snapshot()
	if snap["tasks_total"].(int64) != 1 || snap["tasks_errors"].(int64) != 0 {
		t.Fatalf("unexpected task metrics: %+v", snap)
	}
	if snap["tool_calls_total"].(int64) != 1 || snap["tool_success_rate"].(float64) != 1 {
		t.Fatalf("unexpected tool metrics: %+v", snap)
	}
	if snap["model_requests_total"].(int64) != 2 || snap["model_errors"].(int64) != 0 {
		t.Fatalf("unexpected model metrics: %+v", snap)
	}
}
