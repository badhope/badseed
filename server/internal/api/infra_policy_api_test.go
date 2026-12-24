package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/store"
)

func TestPolicyAPIRoundTripAndValidation(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")

	rec := reqToken(a, http.MethodGet, "/api/policy", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("GET /api/policy = %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Policy  map[string][]string `json:"policy"`
		Builtin map[string][]string `json:"builtin"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Builtin["deny"]) == 0 || len(got.Builtin["ask"]) == 0 || len(got.Builtin["allow"]) == 0 {
		t.Fatalf("应返回内置规则：%+v", got.Builtin)
	}

	rec = reqToken(a, http.MethodPut, "/api/policy", tok, strings.NewReader(`{"policy":{"deny":["("]}}`), "application/json")
	if rec.Code != 400 {
		t.Fatalf("非法正则应返回 400：%d %s", rec.Code, rec.Body.String())
	}

	body := `{"policy":{"deny":["^docker\\s+rm"],"ask":["^npm\\s+run\\s+deploy"],"allow":["^make lint$"]}}`
	rec = reqToken(a, http.MethodPut, "/api/policy", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("PUT /api/policy = %d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodGet, "/api/policy", tok, nil, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Policy["deny"]) != 1 || len(got.Policy["ask"]) != 1 || len(got.Policy["allow"]) != 1 {
		t.Fatalf("保存后的策略未回显：%+v", got.Policy)
	}
}

func TestAgentEventBusCoalescesAndUnsubscribes(t *testing.T) {
	bus := newAgentEventBus()
	ch, cancel := bus.subscribe("task-1")
	bus.notify("task-1")
	bus.notify("task-1")
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("订阅者应收到通知")
	}
	// 通道容量 1，多次通知合并成一次
	select {
	case <-ch:
		t.Fatal("通知应被合并，不应堆积多条")
	default:
	}
	cancel()
	bus.notify("task-1")
	bus.mu.Lock()
	n := len(bus.subs)
	bus.mu.Unlock()
	if n != 0 {
		t.Fatalf("取消订阅后应清理空闲任务映射：%d", n)
	}
}

func TestAgentEventBusWakesOnStoreChange(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	a.agentBus = newAgentEventBus()
	store.SetAgentChangeHook(a.notifyAgentChange)
	defer store.SetAgentChangeHook(nil)
	sess, err := st.CreateSession(u.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateAgentTask(u.ID, sess.ID, "x", "", "", "auto")
	if err != nil {
		t.Fatal(err)
	}
	ch, cancel := a.agentBus.subscribe(task.ID)
	defer cancel()
	if _, err := st.AddAgentEvent(task.ID, "tool", "read", "读文件", "{}"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("存储层写入事件后应唤醒 SSE 订阅者")
	}
}
