package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"badseed.local/internal/store"
)

type workflowTriggerTestResp struct {
	Workflow struct {
		ID                int64   `json:"id"`
		Timezone          string  `json:"timezone"`
		WebhookEnabled    bool    `json:"webhook_enabled"`
		WebhookToken      string  `json:"webhook_token"`
		WebhookSecret     string  `json:"webhook_secret"`
		TriggerWatchIDs   []int64 `json:"trigger_watch_ids"`
		TriggerOnTaskDone bool    `json:"trigger_on_task_done"`
		Schedule          string  `json:"schedule"`
		NextAt            int64   `json:"next_at"`
	} `json:"workflow"`
}

func decodeWorkflowTriggerResp(t *testing.T, body []byte) workflowTriggerTestResp {
	t.Helper()
	var out workflowTriggerTestResp
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("解析工作流响应失败：%v body=%s", err, string(body))
	}
	return out
}

func signWorkflowWebhookBody(secret string, ts int64, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "%d.%s", ts, body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func postWorkflowWebhook(a *API, token, secret string, ts int64, body, delivery string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/workflow-hooks/"+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Badseed-Timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("X-Badseed-Signature", signWorkflowWebhookBody(secret, ts, body))
	if delivery != "" {
		req.Header.Set("X-Badseed-Delivery", delivery)
	}
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	return rec
}

func workflowRunCounts(st *store.Store, uid, wfID int64) []store.WorkflowRun {
	runs, _ := st.ListWorkflowRuns(uid, wfID, 50)
	return runs
}

func TestWorkflowWebhookSignatureDedupeSchemaAndRotation(t *testing.T) {
	srv, mock := newWorkflowMockServer(t, nil)
	a, st, u, tok := workflowTestAPI(t, srv.URL)
	body := `{"name":"Webhook 收集","schedule":"none","webhook_enabled":true,"input_schema":"{\"type\":\"object\",\"properties\":{\"event\":{\"type\":\"string\"}},\"required\":[\"event\"]}","steps":[{"id":"sum","name":"整理事件","prompt":"处理事件 {{input}}"}]}`
	rec := reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建 Webhook 工作流失败：%d %s", rec.Code, rec.Body.String())
	}
	created := decodeWorkflowTriggerResp(t, rec.Body.Bytes())
	wfID := created.Workflow.ID
	token, secret := created.Workflow.WebhookToken, created.Workflow.WebhookSecret
	if wfID == 0 || !created.Workflow.WebhookEnabled || token == "" || secret == "" || created.Workflow.Timezone != "Asia/Shanghai" {
		t.Fatalf("Webhook 配置未生成或默认值异常：%+v", created.Workflow)
	}

	now := time.Now().Unix()
	if rec := postWorkflowWebhook(a, "not-a-real-token", secret, now, `{"event":"x"}`, "d-unknown"); rec.Code != 404 {
		t.Fatalf("未知 token 应返回 404，实际 %d %s", rec.Code, rec.Body.String())
	}
	if rec := postWorkflowWebhook(a, token, "wrong-secret", now, `{"event":"x"}`, "d-badsig"); rec.Code != 401 {
		t.Fatalf("错误签名应返回 401，实际 %d %s", rec.Code, rec.Body.String())
	}
	if rec := postWorkflowWebhook(a, token, secret, now-400, `{"event":"x"}`, "d-stale"); rec.Code != 401 {
		t.Fatalf("过期时间戳应返回 401，实际 %d %s", rec.Code, rec.Body.String())
	}
	// 缺少签名头
	missingReq := httptest.NewRequest(http.MethodPost, "/api/workflow-hooks/"+token, strings.NewReader(`{"event":"x"}`))
	missingReq.Header.Set("X-Badseed-Timestamp", strconv.FormatInt(now, 10))
	missingRec := httptest.NewRecorder()
	a.Handler().ServeHTTP(missingRec, missingReq)
	if missingRec.Code != 401 {
		t.Fatalf("缺少签名应返回 401，实际 %d", missingRec.Code)
	}

	// 合法回调启动一次运行
	payload := `{"event":"构建完成"}`
	rec = postWorkflowWebhook(a, token, secret, now, payload, "deliv-1")
	if rec.Code != 200 {
		t.Fatalf("合法 Webhook 应返回 200，实际 %d %s", rec.Code, rec.Body.String())
	}
	var first struct {
		OK        bool  `json:"ok"`
		Duplicate bool  `json:"duplicate"`
		RunID     int64 `json:"run_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &first)
	if !first.OK || first.Duplicate || first.RunID == 0 {
		t.Fatalf("首次回调应启动新运行：%s", rec.Body.String())
	}
	done := waitRun(t, a, st, u.ID, first.RunID, "done")
	if done.TriggerSource != "webhook" || done.TriggerLabel != "外部回调" {
		t.Fatalf("运行来源应为 webhook：%+v", done)
	}
	mock.mu.Lock()
	joined := strings.Join(mock.prompts, "\n")
	mock.mu.Unlock()
	if !strings.Contains(joined, "构建完成") {
		t.Fatalf("Webhook 请求体应作为启动输入传给步骤：%s", joined)
	}

	// 相同幂等键重放：返回同一个运行，不新增执行
	rec = postWorkflowWebhook(a, token, secret, time.Now().Unix(), payload, "deliv-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"duplicate":true`) {
		t.Fatalf("重复回调应幂等返回 duplicate：%d %s", rec.Code, rec.Body.String())
	}
	var dup struct {
		RunID int64 `json:"run_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &dup)
	if dup.RunID != first.RunID {
		t.Fatalf("重复回调应指向同一运行：got=%d want=%d", dup.RunID, first.RunID)
	}
	if runs := workflowRunCounts(st, u.ID, wfID); len(runs) != 1 {
		t.Fatalf("重复回调不应创建新运行，当前 %d 条", len(runs))
	}

	// Schema 不通过：400，且释放幂等占位；同一 delivery 修正后可以重试成功
	rec = postWorkflowWebhook(a, token, secret, time.Now().Unix(), `{"foo":1}`, "deliv-schema")
	if rec.Code != 400 {
		t.Fatalf("不符合输入 Schema 应返回 400，实际 %d %s", rec.Code, rec.Body.String())
	}
	if runs := workflowRunCounts(st, u.ID, wfID); len(runs) != 1 {
		t.Fatalf("Schema 拒绝不应留下运行记录：%d", len(runs))
	}
	rec = postWorkflowWebhook(a, token, secret, time.Now().Unix(), `{"event":"修正后重试"}`, "deliv-schema")
	if rec.Code != 200 {
		t.Fatalf("Schema 修正后同一幂等键应可重试：%d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &first)
	waitRun(t, a, st, u.ID, first.RunID, "done")

	// 无 delivery 头时按请求体+时间去重：完全相同重放不重复执行
	ts := time.Now().Unix()
	rec = postWorkflowWebhook(a, token, secret, ts, `{"event":"无 delivery"}`, "")
	if rec.Code != 200 {
		t.Fatalf("无 delivery 合法回调失败：%d %s", rec.Code, rec.Body.String())
	}
	var plain struct {
		RunID int64 `json:"run_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &plain)
	waitRun(t, a, st, u.ID, plain.RunID, "done")
	rec = postWorkflowWebhook(a, token, secret, ts, `{"event":"无 delivery"}`, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"duplicate":true`) {
		t.Fatalf("无 delivery 的完全相同重放应幂等：%d %s", rec.Code, rec.Body.String())
	}
	if runs := workflowRunCounts(st, u.ID, wfID); len(runs) != 3 {
		t.Fatalf("幂等重放后应只有 3 条运行，实际 %d", len(runs))
	}

	// 轮换地址与密钥：旧 token 立即失效，新 token + 新 secret 可触发
	oldToken, oldSecret := token, secret
	rec = reqToken(a, http.MethodPost, "/api/workflows/"+strconv.FormatInt(wfID, 10)+"/webhook/rotate", tok, strings.NewReader(`{}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("轮换 Webhook 失败：%d %s", rec.Code, rec.Body.String())
	}
	rotated := decodeWorkflowTriggerResp(t, rec.Body.Bytes())
	token, secret = rotated.Workflow.WebhookToken, rotated.Workflow.WebhookSecret
	if token == "" || secret == "" || token == oldToken || secret == oldSecret {
		t.Fatalf("轮换后应生成新的 token 与 secret：%+v", rotated.Workflow)
	}
	if rec := postWorkflowWebhook(a, oldToken, oldSecret, time.Now().Unix(), `{"event":"旧地址"}`, "deliv-old"); rec.Code != 404 {
		t.Fatalf("轮换后旧地址应返回 404，实际 %d %s", rec.Code, rec.Body.String())
	}
	rec = postWorkflowWebhook(a, token, secret, time.Now().Unix(), `{"event":"轮换后"}`, "deliv-rotate")
	if rec.Code != 200 {
		t.Fatalf("轮换后新地址触发失败：%d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &plain)
	rotRun := waitRun(t, a, st, u.ID, plain.RunID, "done")
	if rotRun.TriggerSource != "webhook" {
		t.Fatalf("轮换后运行来源异常：%+v", rotRun)
	}
}

func TestWorkflowTriggerValidationWatchAndTaskDone(t *testing.T) {
	srv, mock := newWorkflowMockServer(t, nil)
	a, st, u, tok := workflowTestAPI(t, srv.URL)
	watch, err := st.AddWatch(u.ID, "rss", "测试订阅", "https://example.com/feed.xml", "", false)
	if err != nil {
		t.Fatal(err)
	}

	// 非法时区 / 非法监控 ID 应被拒绝
	rec := reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(`{"name":"坏时区","timezone":"Mars/Olympus","steps":[{"id":"a","prompt":"x"}]}`), "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "时区") {
		t.Fatalf("非法时区应 400：%d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(`{"name":"坏监控","trigger_watch_ids":[99999],"steps":[{"id":"a","prompt":"x"}]}`), "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "不存在") {
		t.Fatalf("不属于当前账号的监控 ID 应 400：%d %s", rec.Code, rec.Body.String())
	}

	// 绑定监控 + 任务完成触发 + 东京时区 + 法定工作日
	body := fmt.Sprintf(`{"name":"事件处理","schedule":"workday","hour":8,"minute":0,"timezone":"Asia/Tokyo","trigger_watch_ids":[%d,%d],"trigger_on_task_done":true,"steps":[{"id":"a","prompt":"收到事件：{{input}}"}]}`, watch.ID, watch.ID)
	rec = reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建事件触发工作流失败：%d %s", rec.Code, rec.Body.String())
	}
	created := decodeWorkflowTriggerResp(t, rec.Body.Bytes())
	wfID := created.Workflow.ID
	if created.Workflow.Timezone != "Asia/Tokyo" || created.Workflow.Schedule != "workday" || created.Workflow.NextAt <= time.Now().Unix() {
		t.Fatalf("时区/法定工作日未保存或未计算 next_at：%+v", created.Workflow)
	}
	if len(created.Workflow.TriggerWatchIDs) != 1 || created.Workflow.TriggerWatchIDs[0] != watch.ID || !created.Workflow.TriggerOnTaskDone {
		t.Fatalf("触发配置未保存或未去重：%+v", created.Workflow)
	}
	// 未绑定监控的其他工作流不应被触发
	otherID := createWorkflowForTest(t, a, tok, `{"name":"无关流程","schedule":"none","steps":[{"id":"a","prompt":"不该运行"}]}`)

	// 监控更新触发
	a.dispatchWatchTrigger(watch, "订阅更新：新文章")
	var watchRun store.WorkflowRun
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		runs := workflowRunCounts(st, u.ID, wfID)
		if len(runs) > 0 {
			watchRun = waitRun(t, a, st, u.ID, runs[0].ID, "done")
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if watchRun.ID == 0 {
		t.Fatalf("监控更新未触发工作流")
	}
	if watchRun.TriggerSource != "watch" || !strings.Contains(watchRun.TriggerLabel, "测试订阅") || !strings.Contains(watchRun.Input, "新文章") || !strings.Contains(watchRun.Input, `"trigger":"watch"`) {
		t.Fatalf("监控触发来源或输入异常：%+v", watchRun)
	}
	if runs := workflowRunCounts(st, u.ID, otherID); len(runs) != 0 {
		t.Fatalf("未绑定监控的流程被误触发：%d", len(runs))
	}
	mock.mu.Lock()
	joined := strings.Join(mock.prompts, "\n")
	mock.mu.Unlock()
	if !strings.Contains(joined, "新文章") {
		t.Fatalf("监控事件输入应进入步骤提示词：%s", joined)
	}

	// 任务完成触发：通过任务完成通知入口接入
	sess, err := st.CreateSession(u.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateAgentTask(u.ID, sess.ID, "整理季度资料", "mock", "测试模型", "auto")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.UpdateAgentTaskStatus(task.ID, "done", "季度总结已完成", "", 1)
	a.notifyAgentTaskFinished(u, task, "done", "季度总结已完成", "")
	var taskRun store.WorkflowRun
	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		for _, rr := range workflowRunCounts(st, u.ID, wfID) {
			if rr.TriggerSource == "task" {
				taskRun = waitRun(t, a, st, u.ID, rr.ID, "done")
				break
			}
		}
		if taskRun.ID > 0 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if taskRun.ID == 0 {
		t.Fatalf("任务完成未触发工作流")
	}
	if !strings.Contains(taskRun.Input, `"trigger":"task_done"`) || !strings.Contains(taskRun.Input, task.ID) || !strings.Contains(taskRun.TriggerLabel, "任务") {
		t.Fatalf("任务完成触发输入或标签异常：%+v", taskRun)
	}

	// 工作流步骤自己的任务（specialty=workflow:*）即使走通知入口也不能递归触发
	wfTask, err := st.CreateAgentTask(u.ID, sess.ID, "工作流步骤内部任务", "mock", "测试模型", "auto")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SetAgentTaskSpecialty(wfTask.ID, "workflow:999")
	_ = st.UpdateAgentTaskStatus(wfTask.ID, "done", "步骤输出", "", 1)
	before := len(workflowRunCounts(st, u.ID, wfID))
	a.notifyAgentTaskFinished(u, wfTask, "done", "步骤输出", "")
	time.Sleep(250 * time.Millisecond)
	if after := len(workflowRunCounts(st, u.ID, wfID)); after != before {
		t.Fatalf("工作流步骤任务不应再次触发工作流：before=%d after=%d", before, after)
	}
}

func TestWorkflowTriggerPreventsOverlapAndDuplicateManualRun(t *testing.T) {
	release := make(chan struct{})
	var closeOnce sync.Once
	releaseServer := func() { closeOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseServer)
	srv, _ := newWorkflowMockServer(t, func(prompt string, attempt int, w http.ResponseWriter, r *http.Request) bool {
		<-release
		return false
	})
	a, st, u, tok := workflowTestAPI(t, srv.URL)
	rec := reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(`{"name":"防重入","webhook_enabled":true,"steps":[{"id":"a","prompt":"慢步骤"}]}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建工作流失败：%d %s", rec.Code, rec.Body.String())
	}
	created := decodeWorkflowTriggerResp(t, rec.Body.Bytes())
	wfID := created.Workflow.ID

	// 第一条回调启动后阻塞在假模型里
	rec = postWorkflowWebhook(a, created.Workflow.WebhookToken, created.Workflow.WebhookSecret, time.Now().Unix(), `{"event":"first"}`, "deliv-first")
	if rec.Code != 200 {
		t.Fatalf("首次回调失败：%d %s", rec.Code, rec.Body.String())
	}
	var first struct {
		RunID int64 `json:"run_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &first)
	waitRun(t, a, st, u.ID, first.RunID, "running")

	// 重复回调（同 delivery）：幂等返回同一运行，不占新并发
	rec = postWorkflowWebhook(a, created.Workflow.WebhookToken, created.Workflow.WebhookSecret, time.Now().Unix(), `{"event":"first"}`, "deliv-first")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"duplicate":true`) {
		t.Fatalf("运行中重复回调应幂等：%d %s", rec.Code, rec.Body.String())
	}
	// 不同回调：已有运行中实例，返回 409 且不新建运行
	rec = postWorkflowWebhook(a, created.Workflow.WebhookToken, created.Workflow.WebhookSecret, time.Now().Unix(), `{"event":"second"}`, "deliv-second")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "workflow_busy") {
		t.Fatalf("运行中不同回调应 409 workflow_busy：%d %s", rec.Code, rec.Body.String())
	}
	// 手动再次运行也应 409，避免叠加消耗
	rec = reqToken(a, http.MethodPost, "/api/workflows/"+strconv.FormatInt(wfID, 10)+"/run", tok, strings.NewReader(`{"input":"manual overlapped"}`), "application/json")
	if rec.Code != 409 {
		t.Fatalf("运行中手动启动应 409，实际 %d %s", rec.Code, rec.Body.String())
	}
	if runs := workflowRunCounts(st, u.ID, wfID); len(runs) != 1 {
		t.Fatalf("重入保护期间应只有 1 条运行，实际 %d", len(runs))
	}

	releaseServer()
	done := waitRun(t, a, st, u.ID, first.RunID, "done")
	if done.TriggerSource != "webhook" {
		t.Fatalf("首条运行来源异常：%+v", done)
	}
	// 完成后手动运行恢复正常
	rec = reqToken(a, http.MethodPost, "/api/workflows/"+strconv.FormatInt(wfID, 10)+"/run", tok, strings.NewReader(`{"input":"after done"}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("运行结束后手动启动应成功，实际 %d %s", rec.Code, rec.Body.String())
	}
	var manual struct {
		Run struct {
			ID            int64  `json:"id"`
			TriggerSource string `json:"trigger_source"`
		} `json:"run"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &manual)
	if manual.Run.ID == 0 || manual.Run.TriggerSource != "manual" {
		t.Fatalf("手动运行来源应为 manual：%s", rec.Body.String())
	}
	// 等第二次运行收尾，避免测试临时目录清理时与后台任务工作区初始化竞态。
	waitRun(t, a, st, u.ID, manual.Run.ID, "done")
}
