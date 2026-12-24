package api

import (
	"errors"
	"strings"
	"testing"
)

func TestFriendlyAIJobErrorHidesUpstreamJSON(t *testing.T) {
	raw := errors.New(`upstream 429: {"error":{"message":"账户余额或可用额度不足，请充值后重试","type":"insufficient_quota"}}`)
	got := friendlyAIJobError(raw)
	if strings.Contains(got, "upstream") || strings.Contains(got, "{") {
		t.Fatalf("raw upstream JSON leaked: %q", got)
	}
	if !strings.Contains(got, "额度不足") || !strings.Contains(got, "设置") {
		t.Fatalf("unexpected message: %q", got)
	}
	if got := friendlyAIJobError(errors.New("upstream 401: unauthorized")); !strings.Contains(got, "鉴权") {
		t.Fatalf("401 not mapped: %q", got)
	}
	if got := friendlyAIJobError(errors.New("context deadline exceeded")); !strings.Contains(got, "超时") {
		t.Fatalf("timeout not mapped: %q", got)
	}
}

func TestValidModelBaseURLRejectsPrivate(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:8080/v1", "http://10.0.0.5/v1", "http://192.168.1.2/v1", "http://localhost:11434/v1"} {
		if err := validModelBaseURL(u, false); err == nil {
			t.Fatalf("expected reject for %s", u)
		}
	}
	if err := validModelBaseURL("https://api.deepseek.com/v1", false); err != nil {
		t.Fatalf("public url rejected: %v", err)
	}
	if err := validModelBaseURL("http://127.0.0.1:8080/v1", true); err != nil {
		t.Fatalf("allowPrivate should pass: %v", err)
	}
}

func TestFriendlyOwnModelHTTPErrorNoRawJSON(t *testing.T) {
	for _, tc := range []struct {
		status int
		raw    string
		want   string
	}{
		{401, `{"error":{"message":"invalid api key sk-***"}}`, "鉴权"},
		{404, `{"error":{"message":"model not found"}}`, "不存在"},
		{429, `{"error":{"type":"insufficient_quota"}}`, "额度不足"},
		{503, `bad gateway`, "暂时不可用"},
	} {
		got := friendlyOwnModelHTTPError(tc.status, []byte(tc.raw))
		if strings.Contains(got, "{") || strings.Contains(got, "sk-") || !strings.Contains(got, tc.want) {
			t.Fatalf("status=%d got=%q want contains %q", tc.status, got, tc.want)
		}
	}
}

func TestDeleteAIJobCleansRuns(t *testing.T) {
	_, st, u := newV99TestAPI(t)
	j, err := st.AddAIJob(u.ID, "测试", "提示", "daily", 8, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddAIJobRun(j.ID, u.ID, "failed", "", "额度不足", "manual", 10); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteAIJob(u.ID, j.ID); err != nil {
		t.Fatal(err)
	}
	runs, _ := st.ListAIJobRuns(u.ID, j.ID, 20)
	if len(runs) != 0 {
		t.Fatalf("runs left after delete: %d", len(runs))
	}
}

func TestAgentHasWebSearchTool(t *testing.T) {
	a := &API{}
	if !planReadOnlyTools["websearch"] {
		t.Fatal("websearch should be allowed in plan/subagent read-only mode")
	}
	found := false
	for _, d := range a.agentToolDefsFor(false, true) {
		if d.Function["name"] == "websearch" {
			found = true
		}
	}
	if !found {
		t.Fatal("websearch tool definition missing")
	}
	// 子智能体只读集合里可以带 websearch，但不能带 bash / write。
	defs := a.agentToolDefsFor(true, false)
	for _, d := range defs {
		n, _ := d.Function["name"].(string)
		if n == "bash" || n == "write" || n == "websearch" && !found {
			t.Fatalf("unexpected tool in read-only mode: %s", n)
		}
	}
}
