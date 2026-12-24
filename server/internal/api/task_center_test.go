package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/store"
)

// 统一任务中心必须跨会话汇总工作区任务、等待确认、失败可续跑项，并带上批改批次与即将到来的提醒。
func TestTaskCenterAggregatesAcrossSessions(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")

	s1, _ := st.CreateSession(u.ID, "mock")
	s2, _ := st.CreateSession(u.ID, "mock")
	_ = st.RenameSession(u.ID, s1.ID, "销售分析")
	_ = st.RenameSession(u.ID, s2.ID, "部署脚本")

	runTask, _ := st.CreateAgentTask(u.ID, s1.ID, "分析华东销售趋势", "m1", "模型甲", "auto")
	_ = st.UpdateAgentTaskStatus(runTask.ID, "running", "", "", 2)

	failTask, _ := st.CreateAgentTask(u.ID, s2.ID, "修复部署脚本", "m2", "模型乙", "confirm")
	_ = st.UpdateAgentTaskStatus(failTask.ID, "error", "", "上游返回 502", 3)

	waitTask, _ := st.CreateAgentTask(u.ID, s2.ID, "写发布说明", "m2", "模型乙", "confirm")
	_ = st.UpdateAgentTaskStatus(waitTask.ID, "waiting", "", "", 1)
	if _, err := st.AddAgentEventWaiting(waitTask.ID, "tool", "bash", "运行 npm test", "{}"); err != nil {
		t.Fatalf("add waiting event: %v", err)
	}

	doneTask, _ := st.CreateAgentTask(u.ID, s1.ID, "整理 README", "m1", "模型甲", "auto")
	_ = st.UpdateAgentTaskStatus(doneTask.ID, "done", "已完成整理", "", 2)

	batch, err := st.CreateExamBatch(store.ExamBatch{
		UserID: u.ID, Title: "高三数学周测", Status: "grading",
		Questions: []store.ExamQuestion{{ID: "q1", No: "1", Title: "函数", MaxScore: 10}},
	})
	if err != nil {
		t.Fatalf("create exam batch: %v", err)
	}
	for i := 0; i < 4; i++ {
		status := examStatusDone
		if i == 3 {
			status = examStatusError
		}
		if _, err := st.AddExamPaper(store.ExamPaper{BatchID: batch.ID, UserID: u.ID, StudentName: "学生", Status: status}); err != nil {
			t.Fatalf("add exam paper: %v", err)
		}
	}
	if _, err := st.AddReminder(u.ID, "开周会", time.Now().Unix()+3600, "weekly", false); err != nil {
		t.Fatalf("add reminder: %v", err)
	}
	if err := st.AddNotification(u.ID, "批改完成通知"); err != nil {
		t.Fatalf("add notification: %v", err)
	}

	rec := reqToken(a, "GET", "/api/task-center", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("task center: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Tasks     []taskCenterItem     `json:"tasks"`
		Reminders []taskCenterReminder `json:"reminders"`
		Summary   taskCenterSummary    `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Tasks) != 5 {
		t.Fatalf("want 5 tasks (4 agent + 1 exam), got %d: %+v", len(out.Tasks), out.Tasks)
	}
	// 等待确认排最前，其次运行中，再失败、已完成。
	if out.Tasks[0].ID != "agent:"+waitTask.ID || out.Tasks[0].Status != "waiting" || out.Tasks[0].Summary == "" || !out.Tasks[0].CanCancel {
		t.Fatalf("waiting task should lead with approval summary: %+v", out.Tasks[0])
	}
	byID := map[string]taskCenterItem{}
	for _, x := range out.Tasks {
		byID[x.ID] = x
	}
	if x := byID["agent:"+failTask.ID]; x.Status != "error" || !x.CanRetry || x.ResumePrompt == "" || x.SessionTitle != "部署脚本" || x.Summary != "上游返回 502" {
		t.Fatalf("failed task missing retry context: %+v", x)
	}
	if x := byID["agent:"+runTask.ID]; x.Status != "running" || x.SessionTitle != "销售分析" || x.Model != "模型甲" || !x.CanCancel {
		t.Fatalf("running task should map session title and cancel action: %+v", x)
	}
	if x := byID["agent:"+doneTask.ID]; x.Status != "done" || x.CanRetry || x.CanCancel {
		t.Fatalf("done task should be read-only: %+v", x)
	}
	examID := "exam:" + batch.ID
	if x, ok := byID[examID]; !ok || x.Kind != "exam" || x.Progress != "3 / 4 份" {
		t.Fatalf("exam batch not aggregated: %+v", x)
	}
	if out.Summary.Total != 5 || out.Summary.Waiting != 1 || out.Summary.Failed != 1 || out.Summary.Active != 3 || out.Summary.Attention != 2 || out.Summary.Unread != 1 {
		t.Fatalf("unexpected summary: %+v", out.Summary)
	}
	if len(out.Reminders) != 1 || out.Reminders[0].Text != "开周会" || out.Reminders[0].Repeat != "weekly" {
		t.Fatalf("reminders missing: %+v", out.Reminders)
	}

	// 从任务中心停止运行中的任务后，应转为已取消并可接着做。
	rec = reqToken(a, "POST", "/api/agent/tasks/"+runTask.ID+"/cancel", tok, strings.NewReader(`{}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("cancel running task: %d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, "GET", "/api/task-center", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("task center after cancel: %d %s", rec.Code, rec.Body.String())
	}
	var afterCancel struct {
		Tasks []taskCenterItem `json:"tasks"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &afterCancel)
	var cancelled taskCenterItem
	for _, x := range afterCancel.Tasks {
		if x.ID == "agent:"+runTask.ID {
			cancelled = x
		}
	}
	if cancelled.Status != "cancelled" || !cancelled.CanRetry || cancelled.CanCancel || cancelled.ResumePrompt == "" {
		t.Fatalf("cancelled task should offer retry: %+v", cancelled)
	}

	// 账号隔离：另一个用户看不到这些任务。
	other, _ := st.UpsertUser("other@example.com")
	otherTok := "bsk_full_othertoken_1234567890abcdef"
	if _, err := st.CreateAPIToken(other.ID, "full", otherTok[:12], hashAPIToken(otherTok), "full"); err != nil {
		t.Fatalf("create other token: %v", err)
	}
	rec = reqToken(a, "GET", "/api/task-center", otherTok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("other task center: %d %s", rec.Code, rec.Body.String())
	}
	var otherOut struct {
		Tasks []taskCenterItem `json:"tasks"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &otherOut)
	if len(otherOut.Tasks) != 0 {
		t.Fatalf("task center leaked tasks to another account: %+v", otherOut.Tasks)
	}
}
