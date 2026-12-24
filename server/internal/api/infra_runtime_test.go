package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/store"
)

// 自带模型在保存与测试两个入口都必须拒绝内网/本机地址，且不能真的发起连接。
func TestOwnModelPrivateAddressRejectedBeforeConnect(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"pong"}}]}`))
	}))
	defer srv.Close()

	a, st, u := newV99TestAPI(t)
	a.allowPrivateModelURL = false
	a.ownHTTP = safehttp.NewModelClient(0)
	tok := makeToken(t, st, u, "full")

	body, _ := json.Marshal(map[string]any{
		"name": "本机模型", "base_url": srv.URL + "/v1", "api_key": "sk-x", "model": "m",
	})
	rec := reqToken(a, http.MethodPost, "/api/user-models", tok, strings.NewReader(string(body)), "application/json")
	if rec.Code != 400 {
		t.Fatalf("保存内网模型地址应返回 400：%d %s", rec.Code, rec.Body.String())
	}

	// 绕过保存入口直接落库（模拟历史数据/被篡改数据），测试连接时也必须被拦截。
	m, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "本机模型", BaseURL: srv.URL + "/v1", Key: "sk-x", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	rec = reqToken(a, http.MethodPost, "/api/user-models/"+m.ID+"/test", tok, nil, "")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "内网或本机地址") {
		t.Fatalf("测试内网模型应返回 400 内网提示：%d %s", rec.Code, rec.Body.String())
	}
	if n := atomic.LoadInt32(&hits); n != 0 {
		t.Fatalf("内网地址不应收到任何请求，实际收到 %d 次", n)
	}
}

// SSE 任务流在存储层写入事件后应由事件总线在百毫秒级推送，而不是依赖 1 秒兜底轮询。
func TestAgentTaskSSEDeliveredByEventBus(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	a.agentBus = newAgentEventBus()
	store.SetAgentChangeHook(a.notifyAgentChange)
	defer store.SetAgentChangeHook(nil)
	tok := makeToken(t, st, u, "full")
	sess, err := st.CreateSession(u.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateAgentTask(u.ID, sess.ID, "sse", "", "", "auto")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(a.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/agent/tasks/"+task.ID+"/events/stream", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE 响应异常：%d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	readEvent := func() (string, error) {
		var data string
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data: ") {
				data = line
			}
			if line == "" {
				return data, nil
			}
		}
		return "", sc.Err()
	}
	if data, err := readEvent(); err != nil || !strings.Contains(data, task.ID) {
		t.Fatalf("未收到初始任务快照：%q err=%v", data, err)
	}
	time.Sleep(150 * time.Millisecond) // 等 handler 完成总线订阅
	start := time.Now()
	if _, err := st.AddAgentEvent(task.ID, "tool", "read", "读取文件", `{"path":"a.txt"}`); err != nil {
		t.Fatal(err)
	}
	data, err := readEvent()
	elapsed := time.Since(start)
	if err != nil || !strings.Contains(data, "读取文件") {
		t.Fatalf("未收到事件更新：%q err=%v", data, err)
	}
	if elapsed >= 900*time.Millisecond {
		t.Fatalf("事件总线推送过慢：%v（可能走了 1 秒兜底轮询）", elapsed)
	}
}

// 创建 API 令牌的请求体也必须走统一 4MB 上限，不能在解析前无限读取。
func TestCreateTokenRejectsOversizedBody(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	before, _ := st.ListAPITokens(u.ID)
	body := `{"name":"ok","pad":"` + strings.Repeat("a", 5<<20) + `"}`
	rec := reqToken(a, http.MethodPost, "/api/tokens", tok, strings.NewReader(body), "application/json")
	if rec.Code != 400 {
		t.Fatalf("超过 4MB 的令牌请求体应返回 400：%d %s", rec.Code, rec.Body.String())
	}
	after, _ := st.ListAPITokens(u.ID)
	if len(after) != len(before) {
		t.Fatalf("超限请求不应创建令牌：before=%d after=%d", len(before), len(after))
	}
}

func TestMetricsRecordAPIRequests(t *testing.T) {
	a, _, _ := newV99TestAPI(t)
	h := a.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != 200 {
		t.Fatalf("health=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/no-such-route", nil))
	if rec.Code != 404 {
		t.Fatalf("missing route=%d", rec.Code)
	}
	snap := a.metrics.Snapshot()
	if snap["requests_total"].(int64) < 2 || snap["requests_2xx"].(int64) < 1 || snap["requests_4xx"].(int64) < 1 {
		t.Fatalf("请求指标未记录：%+v", snap)
	}
}

func TestFeedbackChannelSubmitReplyAndMine(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	post := func(path, body string) *httptest.ResponseRecorder {
		return reqToken(a, http.MethodPost, path, tok, strings.NewReader(body), "application/json")
	}
	rec := post("/api/feedback", `{"category":"报告故障","content":"工作区任务一直转圈","contact":"me@example.com","page":"/agent"}`)
	if rec.Code != 200 {
		t.Fatalf("提交反馈失败：%d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Feedback store.Feedback `json:"feedback"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Feedback.ID == 0 || created.Feedback.Category != "报告故障" || created.Feedback.Contact != "me@example.com" || created.Feedback.Page != "/agent" {
		t.Fatalf("反馈字段不完整：%+v", created.Feedback)
	}
	// 分类不在白名单时兜底为「其他」，内容过短拒绝。
	rec = post("/api/feedback", `{"category":"乱写","content":"另一个问题"}`)
	if rec.Code != 200 {
		t.Fatalf("兜底分类提交失败：%d %s", rec.Code, rec.Body.String())
	}
	if rec := post("/api/feedback", `{"content":"a"}`); rec.Code != 400 {
		t.Fatalf("内容过短应返回 400：%d", rec.Code)
	}

	rec = reqToken(a, http.MethodGet, "/api/feedback/mine", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "工作区任务一直转圈") || !strings.Contains(rec.Body.String(), `"category":"其他"`) {
		t.Fatalf("我的反馈读取异常：%d %s", rec.Code, rec.Body.String())
	}

	if err := st.SetRole(u.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	rec = reqToken(a, http.MethodGet, "/api/admin/overview", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"feedback_open":2`) {
		t.Fatalf("管理概览应显示待处理反馈数：%d %s", rec.Code, rec.Body.String())
	}
	rec = post("/api/admin/feedback/"+strconv.FormatInt(created.Feedback.ID, 10)+"/reply", `{"reply":"已修复，请刷新后重试"}`)
	if rec.Code != 200 {
		t.Fatalf("管理员回复失败：%d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodGet, "/api/feedback/mine", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "已修复，请刷新后重试") || !strings.Contains(rec.Body.String(), `"status":"done"`) {
		t.Fatalf("我的反馈未显示回复：%d %s", rec.Code, rec.Body.String())
	}
}
