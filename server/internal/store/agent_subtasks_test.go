package store

import (
	"testing"
)

func TestAgentSubtasksLifecycleAndBatchQuery(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.UpsertUser("subtask-store@example.com")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.CreateSession(u.ID, "mock")
	if err != nil {
		t.Fatal(err)
	}
	t1, _ := st.CreateAgentTask(u.ID, sess.ID, "主任务一", "mock", "Mock", "auto")
	t2, _ := st.CreateAgentTask(u.ID, sess.ID, "主任务二", "mock", "Mock", "auto")

	sub1, err := st.CreateAgentSubtask(u.ID, t1.ID, "调研 A", "prompt-a", "read", "mock", "Mock", 8)
	if err != nil || sub1.Status != "queued" || sub1.ID == "" {
		t.Fatalf("create subtask failed: %+v %v", sub1, err)
	}
	sub2, _ := st.CreateAgentSubtask(u.ID, t1.ID, "写入 B", "prompt-b", "write", "mock", "Mock", 12)
	sub3, _ := st.CreateAgentSubtask(u.ID, t2.ID, "其他任务", "prompt-c", "read", "mock", "Mock", 6)

	if active, err := st.ActiveAgentSubtasks(t1.ID); err != nil || len(active) != 2 {
		t.Fatalf("expected 2 active subtasks: %+v %v", active, err)
	}
	if err := st.StartAgentSubtask(sub1.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishAgentSubtask(sub1.ID, "done", "结果 A", "", 2, 100, 20); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetAgentSubtask(u.ID, sub1.ID)
	if err != nil || got.Status != "done" || got.Result != "结果 A" || got.Rounds != 2 || got.PromptTokens != 100 {
		t.Fatalf("unexpected subtask after finish: %+v %v", got, err)
	}
	// 终态不可被后到的结果覆盖（例如取消后迟到的完成回调）。
	_ = st.FinishAgentSubtask(sub1.ID, "error", "迟到的错误", "late", 3, 0, 0)
	got, _ = st.GetAgentSubtask(u.ID, sub1.ID)
	if got.Status != "done" || got.Result != "结果 A" {
		t.Fatalf("terminal subtask must not be overwritten: %+v", got)
	}
	if active, _ := st.ActiveAgentSubtasks(t1.ID); len(active) != 1 || active[0].ID != sub2.ID {
		t.Fatalf("expected only sub2 active: %+v", active)
	}
	// 越权读取返回错误。
	if _, err := st.GetAgentSubtask(u.ID+999, sub1.ID); err == nil {
		t.Fatal("expected user isolation on subtask read")
	}
	batch, err := st.ListAgentSubtasksByParentIDs(u.ID, []string{t1.ID, t2.ID})
	if err != nil || len(batch[t1.ID]) != 2 || len(batch[t2.ID]) != 1 || batch[t2.ID][0].ID != sub3.ID {
		t.Fatalf("batch query mismatch: %+v %v", batch, err)
	}
	// 服务重启动时遗留的活跃记录会被标记为中断。
	st.closeStaleAgentSubtasks()
	got2, _ := st.GetAgentSubtask(u.ID, sub2.ID)
	if got2.Status != "error" || got2.Error == "" {
		t.Fatalf("stale subtask not closed: %+v", got2)
	}
	got3, _ := st.GetAgentSubtask(u.ID, sub3.ID)
	if got3.Status != "error" {
		t.Fatalf("stale subtask in other parent not closed: %+v", got3)
	}
}
