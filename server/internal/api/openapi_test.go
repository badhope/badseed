package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAPISpecPublicEndpointAndTaskContracts(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))
	if rec.Code != 200 {
		t.Fatalf("GET /api/openapi.json 应公开可读，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var spec map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("OpenAPI 不是 JSON：%v", err)
	}
	if spec["openapi"] != "3.1.0" {
		t.Fatalf("OpenAPI 版本异常：%v", spec["openapi"])
	}
	paths, _ := spec["paths"].(map[string]any)
	for _, p := range []string{"/api/openapi.json", "/api/agent/tasks/{id}/events/stream", "/api/workspace/git/status", "/api/workflows/{id}/run", "/api/memory/search", "/api/plugin-market", "/api/mcp"} {
		if _, ok := paths[p]; !ok {
			t.Fatalf("契约缺少关键路径 %s", p)
		}
	}

	// 失败任务详情应返回 resume_prompt，SSE 响应应带版本头并输出契约帧。
	full := makeToken(t, st, u, "full")
	task, err := st.CreateAgentTask(u.ID, "sess-openapi", "写一份周报", "mock", "Mock", "auto")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateAgentTaskStatus(task.ID, "error", "", "模拟网络错误", 1); err != nil {
		t.Fatal(err)
	}
	detail := reqToken(a, http.MethodGet, "/api/agent/tasks/"+task.ID, full, nil, "")
	if detail.Code != 200 {
		t.Fatalf("任务详情状态异常：%d %s", detail.Code, detail.Body.String())
	}
	var env struct {
		Task map[string]any `json:"task"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if rp, _ := env.Task["resume_prompt"].(string); strings.TrimSpace(rp) == "" {
		t.Fatalf("失败任务详情应包含 resume_prompt：%+v", env.Task)
	}
	stream := reqToken(a, http.MethodGet, "/api/agent/tasks/"+task.ID+"/events/stream", full, nil, "")
	if stream.Code != 200 {
		t.Fatalf("SSE 状态异常：%d", stream.Code)
	}
	if got := stream.Header().Get("X-Badseed-SSE-Schema"); got != "badseed.sse.v1" {
		t.Fatalf("SSE 契约版本头异常：%q", got)
	}
	if !strings.Contains(stream.Body.String(), "event: task") || !strings.Contains(stream.Body.String(), `"status":"error"`) {
		t.Fatalf("SSE 输出异常：%s", stream.Body.String())
	}
}
