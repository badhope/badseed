package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

func TestAgentAndWorkflowNotifications(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.UpsertUser("notify@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetPref(u.ID, "push_subscriptions", `[`+testPushSubscriptionJSON("https://push.example.test/n", 7)+`]`); err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: config.Config{Secret: "notify-secret", PublicURL: "https://example.com"}, st: st, mux: http.NewServeMux()}
	oldSend := pushSendFn
	defer func() { pushSendFn = oldSend }()
	type pushed struct {
		title, body, url string
	}
	got := make(chan pushed, 8)
	pushSendFn = func(message []byte, s *webpush.Subscription, opts *webpush.Options) (*http.Response, error) {
		var p map[string]any
		_ = json.Unmarshal(message, &p)
		title, _ := p["title"].(string)
		body, _ := p["body"].(string)
		url, _ := p["url"].(string)
		got <- pushed{title, body, url}
		return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	}
	waitPush := func() pushed {
		t.Helper()
		select {
		case p := <-got:
			return p
		case <-time.After(2 * time.Second):
			t.Fatal("等待推送超时")
			return pushed{}
		}
	}

	task, err := st.CreateAgentTask(u.ID, "sess-1", "整理本周销售数据并生成报告", "m", "模型", "auto")
	if err != nil {
		t.Fatal(err)
	}
	a.notifyAgentTaskFinished(u, task, "done", "报告已生成，包含 3 张图表", "")
	p := waitPush()
	if p.url != "/tasks" || !strings.Contains(p.body, "工作区任务已完成") {
		t.Fatalf("任务完成推送不正确：%+v", p)
	}

	// 工作流步骤任务不应单独通知，由工作流汇总结论通知。
	task2, _ := st.CreateAgentTask(u.ID, "sess-1", "步骤任务", "m", "模型", "auto")
	_ = st.SetAgentTaskSpecialty(task2.ID, "workflow:12")
	before, _ := st.ListNotifications(u.ID, 20)
	a.notifyAgentTaskFinished(u, task2, "done", "步骤完成", "")
	after, _ := st.ListNotifications(u.ID, 20)
	if len(after) != len(before) {
		t.Fatalf("工作流步骤不应单独发通知：before=%d after=%d", len(before), len(after))
	}

	a.notifyWorkflowTerminal(u, store.Workflow{Name: "每日销售简报"}, "done", "")
	p = waitPush()
	if p.url != "/automation?tab=workflows" || !strings.Contains(p.body, "每日销售简报") {
		t.Fatalf("工作流完成推送不正确：%+v", p)
	}
	ns, _ := st.ListNotifications(u.ID, 20)
	if len(ns) < 2 {
		t.Fatalf("应写入工作区任务与工作流两条通知：%+v", ns)
	}
}

func TestGen6UsesSixDigits(t *testing.T) {
	for i := 0; i < 30; i++ {
		code, err := gen6()
		if err != nil || len(code) != 6 {
			t.Fatalf("gen6 = %q, %v", code, err)
		}
		for _, ch := range code {
			if ch < '0' || ch > '9' {
				t.Fatalf("验证码含有非数字：%q", code)
			}
		}
	}
}
