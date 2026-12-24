package store

import "time"

// 会话摘要：把较早的对话压缩后存在 sessions.summary，summary_upto 记录已压缩到的消息 ID。
func (s *Store) GetSessionSummary(sessionID string) (summary string, upto int64) {
	_ = s.db.QueryRow(`SELECT summary, summary_upto FROM sessions WHERE id=?`, sessionID).Scan(&summary, &upto)
	return
}

func (s *Store) SetSessionSummary(sessionID, summary string, upto int64) error {
	_, err := s.db.Exec(`UPDATE sessions SET summary=?, summary_upto=? WHERE id=?`, summary, upto, sessionID)
	return err
}

type AuditRow struct {
	ID         int64  `json:"id"`
	ActorID    int64  `json:"actor_id"`
	ActorEmail string `json:"actor_email"`
	Action     string `json:"action"`
	Target     string `json:"target"`
	Detail     string `json:"detail"`
	CreatedAt  int64  `json:"created_at"`
}

func (s *Store) migrateAudit() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS admin_audit(
  id INTEGER PRIMARY KEY AUTOINCREMENT, actor_id INTEGER NOT NULL DEFAULT 0, actor_email TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL, target TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_audit_time ON admin_audit(id DESC);`)
	return err
}

func (s *Store) AddAudit(actorID int64, actorEmail, action, target, detail string) error {
	_, err := s.db.Exec(`INSERT INTO admin_audit(actor_id, actor_email, action, target, detail, created_at) VALUES(?,?,?,?,?,?)`,
		actorID, actorEmail, action, target, detail, time.Now().Unix())
	return err
}

func (s *Store) ListAudit(limit int) []AuditRow {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.Query(`SELECT id, actor_id, actor_email, action, target, detail, created_at FROM admin_audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return []AuditRow{}
	}
	defer rows.Close()
	out := []AuditRow{}
	for rows.Next() {
		var r AuditRow
		if rows.Scan(&r.ID, &r.ActorID, &r.ActorEmail, &r.Action, &r.Target, &r.Detail, &r.CreatedAt) == nil {
			out = append(out, r)
		}
	}
	return out
}

// SetSessionSummaryMonotonic 只在新的压缩进度更靠后时写入，避免并发/后台预压缩的旧结果覆盖新摘要。
func (s *Store) SetSessionSummaryMonotonic(sessionID, summary string, upto int64) error {
	_, err := s.db.Exec(`UPDATE sessions SET summary=?, summary_upto=? WHERE id=? AND summary_upto < ?`, summary, upto, sessionID, upto)
	return err
}
