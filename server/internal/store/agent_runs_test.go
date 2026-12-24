package store

import (
	"database/sql"
	"testing"
	"time"
)

func TestAgentTaskRunLeaseHeartbeatAndToolLedger(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.UpsertUser("durable@test.local")
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateAgentTask(u.ID, "s1", "把报告写完", "m", "M", "auto")
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.GetAgentTaskRun(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "queued" || run.Attempts != 0 || run.MaxAttempts != 3 {
		t.Fatalf("new run = %+v", run)
	}

	first, ok, err := st.ClaimAgentTaskRun(task.ID, "worker-a", 30)
	if err != nil || !ok {
		t.Fatalf("first claim ok=%v err=%v", ok, err)
	}
	if first.Attempts != 1 || first.LeaseOwner != "worker-a" || first.LeaseUntil <= time.Now().Unix() {
		t.Fatalf("claimed run = %+v", first)
	}
	if _, ok, err := st.ClaimAgentTaskRun(task.ID, "worker-b", 30); err != nil || ok {
		t.Fatalf("second claim should be rejected while lease active, ok=%v err=%v", ok, err)
	}
	if ok, err := st.HeartbeatAgentTaskRun(task.ID, "worker-a", 30); err != nil || !ok {
		t.Fatalf("heartbeat owner ok=%v err=%v", ok, err)
	}
	if ok, _ := st.HeartbeatAgentTaskRun(task.ID, "worker-b", 30); ok {
		t.Fatalf("non-owner heartbeat should fail")
	}
	if err := st.SaveAgentTaskCheckpoint(task.ID, "worker-b", 1, []byte(`{"x":1}`)); err == nil {
		t.Fatalf("non-owner checkpoint should fail")
	}
	if err := st.SaveAgentTaskCheckpoint(task.ID, "worker-a", 2, []byte(`{"rounds":2}`)); err != nil {
		t.Fatalf("owner checkpoint: %v", err)
	}
	run, _ = st.GetAgentTaskRun(task.ID)
	if run.CheckpointRound != 2 || run.CheckpointJSON == "" {
		t.Fatalf("checkpoint not saved: %+v", run)
	}

	// 租约过期后允许接管，attempts 递增。
	if _, err := st.db.Exec(`UPDATE agent_task_runs SET lease_until=? WHERE task_id=?`, time.Now().Unix()-1, task.ID); err != nil {
		t.Fatal(err)
	}
	second, ok, err := st.ClaimAgentTaskRun(task.ID, "worker-b", 30)
	if err != nil || !ok || second.Attempts != 2 {
		t.Fatalf("expired lease claim ok=%v run=%+v err=%v", ok, second, err)
	}

	// 工具账本：start 幂等；finish 只从 pending 迁移；重复 finish 不覆盖原结果。
	if err := st.StartAgentToolCall(task.ID, "1:0:c1", 1, "write", `{"path":"a.txt"}`); err != nil {
		t.Fatal(err)
	}
	if err := st.StartAgentToolCall(task.ID, "1:0:c1", 1, "write", `{"path":"changed.txt"}`); err != nil {
		t.Fatal(err)
	}
	c, err := st.GetAgentToolCall(task.ID, "1:0:c1")
	if err != nil || c.Status != "pending" || c.ToolName != "write" || c.ArgsJSON != `{"path":"a.txt"}` {
		t.Fatalf("tool call after duplicate start = %+v err=%v", c, err)
	}
	if err := st.FinishAgentToolCall(task.ID, "1:0:c1", "done", "ok", false); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishAgentToolCall(task.ID, "1:0:c1", "interrupted", "late", true); err != nil {
		t.Fatal(err)
	}
	c, _ = st.GetAgentToolCall(task.ID, "1:0:c1")
	if c.Status != "done" || c.Output != "ok" {
		t.Fatalf("tool call after duplicate finish = %+v", c)
	}
	if _, err := st.GetAgentToolCall(task.ID, "missing"); err == nil || err != sql.ErrNoRows {
		t.Fatalf("missing tool call err=%v", err)
	}

	if err := st.FinishAgentTaskRun(task.ID, "worker-b", "done", ""); err != nil {
		t.Fatal(err)
	}
	run, _ = st.GetAgentTaskRun(task.ID)
	if run.Status != "done" || run.LeaseOwner != "" || run.LeaseUntil != 0 {
		t.Fatalf("finished run = %+v", run)
	}
}

func TestAgentTaskRunRecoveryAndInterruptedLegacy(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, _ := st.UpsertUser("recover2@test.local")
	withRun, _ := st.CreateAgentTask(u.ID, "s1", "任务一", "m", "M", "auto")
	legacy, _ := st.CreateAgentTask(u.ID, "s2", "任务二", "m", "M", "auto")
	if _, err := st.db.Exec(`DELETE FROM agent_task_runs WHERE task_id=?`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	_ = st.UpdateAgentTaskStatus(withRun.ID, "running", "", "", 1)
	_ = st.UpdateAgentTaskStatus(legacy.ID, "running", "", "", 1)

	n, err := st.RecoverInterruptedAgentTasks()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("legacy recovered=%d, want 1 (new durable task must be left for resume)", n)
	}
	t1, _ := st.GetAgentTask(u.ID, withRun.ID)
	t2, _ := st.GetAgentTask(u.ID, legacy.ID)
	if t1.Status != "running" || t2.Status != "error" {
		t.Fatalf("statuses durable=%s legacy=%s", t1.Status, t2.Status)
	}

	if _, ok, err := st.ClaimAgentTaskRun(withRun.ID, "worker-a", 30); err != nil || !ok {
		t.Fatalf("claim before restart: ok=%v err=%v", ok, err)
	}
	if _, err := st.ResetAgentTaskLeasesOnStartup(); err != nil {
		t.Fatal(err)
	}
	runs, err := st.ListRecoverableAgentTaskRuns()
	if err != nil || len(runs) != 1 || runs[0].TaskID != withRun.ID || runs[0].LeaseOwner != "" {
		t.Fatalf("recoverable runs = %+v err=%v", runs, err)
	}
	if _, ok, err := st.ClaimAgentTaskRun(withRun.ID, "worker-b", 30); err != nil || !ok {
		t.Fatalf("claim after restart reset: ok=%v err=%v", ok, err)
	}

	// 等待确认的任务重启后不自动续跑，明确失败并保留工作区。
	_ = st.UpdateAgentTaskStatus(withRun.ID, "waiting", "", "", 1)
	if err := st.MarkAgentTaskInterrupted(withRun.ID, "等待确认中断"); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetAgentTask(u.ID, withRun.ID)
	if got.Status != "error" || got.Error != "等待确认中断" {
		t.Fatalf("interrupted task = %+v", got)
	}
	run, _ := st.GetAgentTaskRun(withRun.ID)
	if run.Status != "error" || run.LeaseOwner != "" || run.LastError == "" {
		t.Fatalf("interrupted run = %+v", run)
	}
}
