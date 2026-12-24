package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestHotQueriesUseIndexes(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.db.Close()
	queries := []struct {
		name string
		sql  string
		args []any
	}{
		{"memories_user", `SELECT id FROM memories WHERE user_id=? ORDER BY created_at DESC LIMIT 20`, []any{1}},
		{"pending_tool_user", `SELECT id FROM pending_tool_actions WHERE user_id=? AND status=? ORDER BY id DESC LIMIT 20`, []any{1, "pending"}},
		{"feedback_status", `SELECT id FROM feedback WHERE status=? ORDER BY created_at DESC LIMIT 20`, []any{"open"}},
		{"sessions_project", `SELECT id FROM sessions WHERE user_id=? AND project_id=? ORDER BY updated_at DESC LIMIT 20`, []any{1, "p"}},
		{"sessions_user", `SELECT id FROM sessions WHERE user_id=? ORDER BY updated_at DESC LIMIT 20`, []any{1}},
		{"messages_session", `SELECT id FROM messages WHERE session_id=? ORDER BY id LIMIT 50`, []any{"s"}},
		{"exam_reminders_user", `SELECT id FROM exam_reminders WHERE user_id=? AND batch_id=?`, []any{1, "b"}},
	}
	for _, q := range queries {
		rows, err := st.db.Query(`EXPLAIN QUERY PLAN `+q.sql, q.args...)
		if err != nil {
			t.Fatalf("%s: %v", q.name, err)
		}
		var details []string
		used := false
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatalf("%s scan: %v", q.name, err)
			}
			details = append(details, detail)
			if strings.Contains(detail, "USING INDEX") || strings.Contains(detail, "USING COVERING INDEX") {
				used = true
			}
		}
		rows.Close()
		if !used {
			t.Errorf("%s 未走索引：%v", q.name, details)
		}
	}
}
