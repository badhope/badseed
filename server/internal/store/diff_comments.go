package store

import (
	"errors"
	"time"
)

// DiffComment 是代码差异上的行内审查意见，按任务与文件路径归属。
type DiffComment struct {
	ID        int64  `json:"id"`
	TaskID    string `json:"task_id"`
	Path      string `json:"path"`
	Side      string `json:"side"`
	Line      int    `json:"line"`
	Body      string `json:"body"`
	Resolved  bool   `json:"resolved"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

func (s *Store) ensureDiffCommentsSchema() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS agent_diff_comments(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  task_id TEXT NOT NULL,
  path TEXT NOT NULL,
  side TEXT NOT NULL DEFAULT 'new',
  line INTEGER NOT NULL DEFAULT 1,
  body TEXT NOT NULL,
  resolved INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
)`)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_agent_diff_comments_task ON agent_diff_comments(user_id, task_id, path)`)
	return err
}

func (s *Store) CreateDiffComment(userID int64, taskID, path, side string, line int, body string) (DiffComment, error) {
	now := time.Now().Unix()
	if side != "old" {
		side = "new"
	}
	res, err := s.db.Exec(`INSERT INTO agent_diff_comments(user_id, task_id, path, side, line, body, resolved, created_at, updated_at) VALUES(?,?,?,?,?,?,0,?,?)`,
		userID, taskID, path, side, line, body, now, now)
	if err != nil {
		return DiffComment{}, err
	}
	id, _ := res.LastInsertId()
	return DiffComment{ID: id, TaskID: taskID, Path: path, Side: side, Line: line, Body: body, CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Store) ListDiffComments(userID int64, taskID, path string) ([]DiffComment, error) {
	q := `SELECT id, task_id, path, side, line, body, resolved, created_at, updated_at FROM agent_diff_comments WHERE user_id=? AND task_id=?`
	args := []any{userID, taskID}
	if path != "" {
		q += ` AND path=?`
		args = append(args, path)
	}
	q += ` ORDER BY path ASC, line ASC, id ASC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DiffComment{}
	for rows.Next() {
		var c DiffComment
		var resolved int
		if err := rows.Scan(&c.ID, &c.TaskID, &c.Path, &c.Side, &c.Line, &c.Body, &resolved, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.Resolved = resolved != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetDiffComment(userID int64, taskID string, id int64) (DiffComment, error) {
	var c DiffComment
	var resolved int
	err := s.db.QueryRow(`SELECT id, task_id, path, side, line, body, resolved, created_at, updated_at FROM agent_diff_comments WHERE id=? AND user_id=? AND task_id=?`, id, userID, taskID).
		Scan(&c.ID, &c.TaskID, &c.Path, &c.Side, &c.Line, &c.Body, &resolved, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return DiffComment{}, errors.New("审查意见不存在")
	}
	c.Resolved = resolved != 0
	return c, nil
}

func (s *Store) UpdateDiffComment(userID int64, taskID string, id int64, body *string, resolved *bool) (DiffComment, error) {
	cur, err := s.GetDiffComment(userID, taskID, id)
	if err != nil {
		return DiffComment{}, err
	}
	if body != nil {
		cur.Body = *body
	}
	if resolved != nil {
		cur.Resolved = *resolved
	}
	cur.UpdatedAt = time.Now().Unix()
	r := 0
	if cur.Resolved {
		r = 1
	}
	if _, err := s.db.Exec(`UPDATE agent_diff_comments SET body=?, resolved=?, updated_at=? WHERE id=? AND user_id=? AND task_id=?`, cur.Body, r, cur.UpdatedAt, id, userID, taskID); err != nil {
		return DiffComment{}, err
	}
	return cur, nil
}

func (s *Store) DeleteDiffComment(userID int64, taskID string, id int64) error {
	res, err := s.db.Exec(`DELETE FROM agent_diff_comments WHERE id=? AND user_id=? AND task_id=?`, id, userID, taskID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("审查意见不存在")
	}
	return nil
}
