package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/store"
)

func waitRun(t *testing.T, a *API, st *store.Store, uid, id int64, want string) store.WorkflowRun {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		r, err := st.GetWorkflowRun(uid, id)
		if err == nil && r.Status == want {
			return r
		}
		time.Sleep(40 * time.Millisecond)
	}
	r, _ := st.GetWorkflowRun(uid, id)
	t.Fatalf("等待工作流运行状态 %q 超时，当前=%+v err=%v", want, r, time.Now())
	return r
}

func TestWorkflowRunsSequentiallyWithApprovalAndVariables(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	var prompts []string
	srv := mockModelServer(t, func(call int, msgs []map[string]any) map[string]any {
		for _, m := range msgs {
			if m["role"] == "user" {
				prompts = append(prompts, toString(m["content"]))
			}
		}
		return map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "步骤结果-" + string(rune('A'+call-1))}}},
			"usage":   map[string]any{"prompt_tokens": 8, "completion_tokens": 4},
		}
	})
	if _, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "测试模型", BaseURL: srv.URL, Key: "sk-test", Model: "mock", Context: 32000}); err != nil {
		t.Fatal(err)
	}
	body := `{"name":"两步整理","description":"验证顺序与确认","schedule":"none","steps":[{"name":"先查资料","prompt":"先整理资料，用户输入是 {{input}}"},{"name":"人工复核","prompt":"复核上一步：{{steps.step-1.output}}","approval_before":true},{"name":"写最终稿","prompt":"基于 {{steps.step-1.output}} 与 {{steps.step-2.output}} 写最终稿"}]}`
	rec := reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建工作流失败：%d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Workflow struct {
			ID int64 `json:"id"`
		} `json:"workflow"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Workflow.ID == 0 {
		t.Fatalf("没有返回工作流 ID：%s", rec.Body.String())
	}
	rec = reqToken(a, http.MethodPost, "/api/workflows/"+strconv.FormatInt(created.Workflow.ID, 10)+"/run", tok, strings.NewReader(`{"input":"本周重点"}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("启动工作流失败：%d %s", rec.Code, rec.Body.String())
	}
	var started struct {
		Run struct {
			ID int64 `json:"id"`
		} `json:"run"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	if started.Run.ID == 0 {
		t.Fatalf("没有返回运行 ID：%s", rec.Body.String())
	}
	waiting := waitRun(t, a, st, u.ID, started.Run.ID, "waiting")
	if waiting.WaitingStep != 1 || waiting.CurrentStep != 1 {
		t.Fatalf("应在第 2 步前等待确认：%+v", waiting)
	}
	var steps []WorkflowStepResult
	_ = json.Unmarshal([]byte(waiting.StepsJSON), &steps)
	if len(steps) != 3 || steps[0].Status != "done" || steps[1].Status != "pending" {
		t.Fatalf("等待确认时步骤状态异常：%+v", steps)
	}
	// 确认后继续执行第 2、3 步
	rec = reqToken(a, http.MethodPost, "/api/workflow-runs/"+strconv.FormatInt(started.Run.ID, 10)+"/approve", tok, strings.NewReader(`{}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("确认失败：%d %s", rec.Code, rec.Body.String())
	}
	done := waitRun(t, a, st, u.ID, started.Run.ID, "done")
	var final []WorkflowStepResult
	_ = json.Unmarshal([]byte(done.StepsJSON), &final)
	if len(final) != 3 || final[0].Status != "done" || final[1].Status != "done" || final[2].Status != "done" {
		t.Fatalf("完成后步骤状态异常：%+v", final)
	}
	if !strings.Contains(final[0].Result, "步骤结果-A") || !strings.Contains(final[2].Result, "步骤结果") {
		t.Fatalf("步骤结果没有保存：%+v", final)
	}
	// 第三步提示词里应带上前两步的结果变量
	last := prompts[len(prompts)-1]
	if !strings.Contains(last, "步骤结果-A") || !strings.Contains(last, "步骤结果-B") {
		t.Fatalf("步骤变量没有渲染进提示词：%s", last)
	}
	rec = reqToken(a, http.MethodGet, "/api/workflows", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "两步整理") {
		t.Fatalf("工作流列表异常：%d %s", rec.Code, rec.Body.String())
	}
}

func TestWorkflowValidationAndCancel(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")
	// 空步骤应被拒绝
	rec := reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(`{"name":"坏工作流","steps":[]}`), "application/json")
	if rec.Code != 400 {
		t.Fatalf("空步骤应返回 400：%d", rec.Code)
	}
	// 建一个会停在等待确认的工作流，再取消
	body := `{"name":"可取消","schedule":"none","steps":[{"name":"等待确认","prompt":"请执行","approval_before":true}]}`
	rec = reqToken(a, http.MethodPost, "/api/workflows", tok, strings.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("创建工作流失败：%d", rec.Code)
	}
	var created struct {
		Workflow struct {
			ID int64 `json:"id"`
		} `json:"workflow"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	wf, err := st.GetWorkflow(u.ID, created.Workflow.ID)
	if err != nil {
		t.Fatal(err)
	}
	run, err := a.startWorkflowRun(u, wf, "", "manual", "")
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, a, st, u.ID, run.ID, "waiting")
	rec = reqToken(a, http.MethodPost, "/api/workflow-runs/"+strconv.FormatInt(run.ID, 10)+"/cancel", tok, strings.NewReader(`{}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("取消失败：%d %s", rec.Code, rec.Body.String())
	}
	cancelled := waitRun(t, a, st, u.ID, run.ID, "cancelled")
	if cancelled.FinishedAt == 0 {
		t.Fatalf("取消后应记录结束时间：%+v", cancelled)
	}
}
