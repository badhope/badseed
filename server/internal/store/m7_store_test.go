package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// 旧库升级：已有 agent_tasks 表缺列时自动补齐 trace_id，并创建可观测性表；重复打开保持幂等。
func TestMigrationUpgradeOldAgentTasksAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "badseed.db")
	raw, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE agent_tasks(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, session_id TEXT NOT NULL, prompt TEXT NOT NULL,
  model TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'queued', result TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '', rounds INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, finished_at INTEGER NOT NULL DEFAULT 0);
INSERT INTO agent_tasks(id,user_id,session_id,prompt,model,status,created_at,updated_at) VALUES('oldtask',7,'s-old','legacy prompt','m','done',100,100);`); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open legacy db: %v", err)
	}
	cols := map[string]bool{}
	rows, err := st.db.Query(`PRAGMA table_info(agent_tasks)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = true
	}
	rows.Close()
	for _, want := range []string{"trace_id", "workdir", "budget_seconds", "callback_secret"} {
		if !cols[want] {
			t.Fatalf("legacy agent_tasks missing migrated column %s", want)
		}
	}
	var prompt, status string
	if err := st.db.QueryRow(`SELECT prompt,status FROM agent_tasks WHERE id='oldtask'`).Scan(&prompt, &status); err != nil || prompt != "legacy prompt" || status != "done" {
		t.Fatalf("legacy row corrupted: %q %q err=%v", prompt, status, err)
	}
	if err := st.SetAgentTaskTrace("oldtask", "0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if got := st.GetAgentTaskTrace("oldtask"); got != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("trace id = %q", got)
	}
	for _, table := range []string{"observability_minutes", "alert_events"} {
		var name string
		if err := st.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil || name != table {
			t.Fatalf("missing table %s: %v", table, err)
		}
	}
	st.Close()
	// 第二次打开同一目录（已有全部新列/表）必须幂等成功
	st2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen migrated db: %v", err)
	}
	defer st2.Close()
	if got := st2.GetAgentTaskTrace("oldtask"); got != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("trace id lost after reopen: %q", got)
	}
	if err := st2.SetAgentTaskTrace("oldtask", "fedcba9876543210fedcba9876543210"); err != nil {
		t.Fatalf("update trace after reopen: %v", err)
	}
}

func TestConcurrentObservabilityWritesPruneAndRollback(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	bucket := time.Now().Unix() / 60 * 60
	const workers, perWorker = 12, 10
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				if err := st.AddObservabilityMinute(bucket, ObservabilityMinute{HTTPTotal: 1, HTTPErrors: 1, HTTPLatencyMs: 12, ToolOK: 1}); err != nil {
					errCh <- err
					return
				}
				if _, err := st.AddAlertEvent("health", fmt.Sprintf("t-%d", w), "firing", "msg"); err != nil {
					errCh <- err
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent write failed: %v", err)
	}
	rows, err := st.ListObservabilityMinutes(bucket-60, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected one merged bucket, got %+v err=%v", rows, err)
	}
	if rows[0].HTTPTotal != workers*perWorker || rows[0].HTTPErrors != workers*perWorker || rows[0].HTTPLatencyMs != int64(workers*perWorker*12) {
		t.Fatalf("bucket sums mismatch: %+v", rows[0])
	}
	alerts, err := st.ListAlertEvents(200)
	if err != nil || len(alerts) != workers*perWorker {
		t.Fatalf("alert count = %d err=%v", len(alerts), err)
	}
	// 旧数据清理
	oldBucket := time.Now().Add(-10*24*time.Hour).Unix() / 60 * 60
	if err := st.AddObservabilityMinute(oldBucket, ObservabilityMinute{HTTPTotal: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO alert_events(kind,target,status,message,created_at) VALUES('old','old','firing','old',?)`, time.Now().Add(-10*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := st.PruneObservability(7); err != nil {
		t.Fatal(err)
	}
	recent, _ := st.ListObservabilityMinutes(oldBucket, 10)
	for _, m := range recent {
		if m.Bucket == oldBucket {
			t.Fatalf("old bucket not pruned: %+v", m)
		}
	}
	if len(recent) != 1 || recent[0].Bucket != bucket {
		t.Fatalf("recent bucket should be preserved: %+v", recent)
	}
	alerts, _ = st.ListAlertEvents(500)
	for _, a := range alerts {
		if a.Target == "old" {
			t.Fatalf("old alert not pruned: %+v", a)
		}
	}

	// 事务回滚：agent_task_runs 写入失败时 agent_tasks 插入必须一起回滚
	u, err := st.UpsertUser("rollback@example.com")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.CreateSession(u.ID, "m")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`DROP TABLE agent_task_runs`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateAgentTask(u.ID, sess.ID, "should rollback", "m", "M", "auto"); err == nil {
		t.Fatal("expected CreateAgentTask to fail when agent_task_runs is missing")
	}
	var n int
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM agent_tasks WHERE user_id=?`, u.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("task insert was not rolled back, count=%d", n)
	}
}

func TestConcurrentTaskTraceUpdates(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, _ := st.UpsertUser("trace-concurrent@example.com")
	sess, _ := st.CreateSession(u.ID, "m")
	task, err := st.CreateAgentTask(u.ID, sess.ID, "trace", "m", "M", "auto")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				tid := fmt.Sprintf("%032x", i*1000+j)
				if err := st.SetAgentTaskTrace(task.ID, tid); err != nil {
					t.Errorf("set trace: %v", err)
					return
				}
				if got := st.GetAgentTaskTrace(task.ID); len(got) != 32 || strings.Trim(got, "0123456789abcdef") != "" {
					t.Errorf("invalid trace read: %q", got)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestBackupEncryptionWrongKeyAndTamperDetected(t *testing.T) {
	raw := []byte("compressed backup bytes for golden test 123456")
	enc, err := EncryptBackup(raw, "correct passphrase")
	if err != nil {
		t.Fatal(err)
	}
	dec, err := DecryptBackup(enc, "correct passphrase")
	if err != nil || string(dec) != string(raw) {
		t.Fatalf("roundtrip failed: %v", err)
	}
	if _, err := DecryptBackup(enc, "wrong passphrase"); err == nil {
		t.Fatal("wrong passphrase must fail")
	}
	tampered := append([]byte(nil), enc...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := DecryptBackup(tampered, "correct passphrase"); err == nil {
		t.Fatal("tampered ciphertext must fail authentication")
	}
	if _, err := EncryptBackup(raw, ""); err == nil {
		t.Fatal("empty passphrase must fail")
	}
}
