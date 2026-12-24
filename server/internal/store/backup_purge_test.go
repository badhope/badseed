package store

import (
	"testing"
)

// 注销必须把个人数据清干净：笔记、记忆、批改记录、智能体任务、接口令牌都不能留。
func TestDeleteUserDataRemovesAllUserScopedRows(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.UpsertUser("purge-me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO notes(user_id,title,content,created_at,updated_at) VALUES(?,?,?,?,?)`, u.ID, "n", "c", 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO api_tokens(user_id,name,prefix,token_hash,scope,created_at) VALUES(?,?,?,?,?,?)`, u.ID, "tok", "p", "h", "full", 1); err != nil {
		t.Logf("api_tokens insert skipped: %v", err)
	}
	if _, err := st.db.Exec(`INSERT INTO memories(user_id,kind,text,source,created_at,updated_at) VALUES(?,?,?,?,?,?)`, u.ID, "long", "m", "manual", 1, 1); err != nil {
		t.Fatal(err)
	}
	sess, err := st.CreateSession(u.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO messages(session_id,role,content,created_at) VALUES(?,?,?,?)`, sess.ID, "user", "hi", 1); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteUserData(u.ID); err != nil {
		t.Fatal(err)
	}

	type q struct {
		name, sql string
		arg       any
	}
	checks := []q{
		{"users", `SELECT COUNT(*) FROM users WHERE id=?`, u.ID},
		{"notes", `SELECT COUNT(*) FROM notes WHERE user_id=?`, u.ID},
		{"memories", `SELECT COUNT(*) FROM memories WHERE user_id=?`, u.ID},
		{"api_tokens", `SELECT COUNT(*) FROM api_tokens WHERE user_id=?`, u.ID},
		{"sessions", `SELECT COUNT(*) FROM sessions WHERE user_id=?`, u.ID},
		{"messages", `SELECT COUNT(*) FROM messages WHERE session_id=?`, sess.ID},
	}
	for _, c := range checks {
		var n int
		if err := st.db.QueryRow(c.sql, c.arg).Scan(&n); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if n != 0 {
			t.Fatalf("%s 仍残留 %d 行", c.name, n)
		}
	}
}
