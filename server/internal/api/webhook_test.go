package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWebhookPayloads(t *testing.T) {
	var m map[string]any
	_ = json.Unmarshal(webhookPayload("https://open.feishu.cn/open-apis/bot/v2/hook/abc", "你好"), &m)
	if m["msg_type"] != "text" {
		t.Fatalf("feishu payload wrong: %v", m)
	}
	_ = json.Unmarshal(webhookPayload("https://oapi.dingtalk.com/robot/send?access_token=x", "你好"), &m)
	if m["msgtype"] != "text" {
		t.Fatalf("dingtalk payload wrong: %v", m)
	}
}

func TestPushWebhook(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(200)
	}))
	defer srv.Close()
	old := webhookClient
	webhookClient = &http.Client{}
	defer func() { webhookClient = old }()
	if err := pushWebhook(srv.URL, "提醒测试"); err != nil {
		t.Fatalf("push failed: %v", err)
	}
	if got == "" || !json.Valid([]byte(got)) {
		t.Fatalf("bad body: %s", got)
	}
}
