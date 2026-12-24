package store

import "testing"

func TestRecoverInterruptedAgentTasks(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.UpsertUser("recover@test.local")
	if err != nil {
		t.Fatal(err)
	}
	running, err := st.CreateAgentTask(u.ID, "s1", "p", "m", "M", "auto")
	if err != nil {
		t.Fatal(err)
	}
	// 模拟旧版本遗留任务：没有持久队列行，才走一刀切的中断兜底。
	if _, err := st.db.Exec(`DELETE FROM agent_task_runs WHERE task_id=?`, running.ID); err != nil {
		t.Fatal(err)
	}
	_ = st.UpdateAgentTaskStatus(running.ID, "running", "", "", 0)
	evID, err := st.AddAgentEvent(running.ID, "tool", "bash", "跑命令", "")
	if err != nil {
		t.Fatal(err)
	}
	done, _ := st.CreateAgentTask(u.ID, "s2", "p2", "m", "M", "auto")
	_ = st.UpdateAgentTaskStatus(done.ID, "done", "ok", "", 1)
	n, err := st.RecoverInterruptedAgentTasks()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expected 1 recovered, got %d", n)
	}
	ts, _ := st.ListAgentTasks(u.ID, "", 10, false)
	for _, x := range ts {
		if x.ID == running.ID {
			if x.Status != "error" || x.Error == "" {
				t.Fatalf("running task not marked error: %+v", x)
			}
		}
		if x.ID == done.ID && x.Status != "done" {
			t.Fatalf("done task changed: %+v", x)
		}
	}
	var status string
	_ = st.db.QueryRow(`SELECT status FROM agent_events WHERE id=?`, evID).Scan(&status)
	if status != "error" {
		t.Fatalf("running event status = %q", status)
	}
}

func TestSessionKindDistinguishesAgentThreads(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, _ := st.UpsertUser("kind@test.local")
	chat, _ := st.CreateSession(u.ID, "m")
	if _, err := st.AddMessage(chat.ID, "user", "你好", ""); err != nil {
		t.Fatal(err)
	}
	ag, _ := st.CreateSession(u.ID, "m")
	if _, err := st.CreateAgentTask(u.ID, ag.ID, "做网页", "m", "M", "auto"); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListSessionsFiltered(u.ID, "", "", "0", 20)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, x := range list {
		got[x.ID] = x.Kind
	}
	if got[chat.ID] != "chat" || got[ag.ID] != "agent" {
		t.Fatalf("kind mismatch: %+v", got)
	}
}
