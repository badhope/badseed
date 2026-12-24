package store

import (
	"database/sql"
	"errors"
	"time"
)

type Feedback struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Email     string `json:"email"`
	Category  string `json:"category"`
	Content   string `json:"content"`
	Contact   string `json:"contact"`
	Page      string `json:"page"`
	Status    string `json:"status"`
	Reply     string `json:"reply"`
	RepliedAt int64  `json:"replied_at"`
	UpdatedAt int64  `json:"updated_at"`
	CreatedAt int64  `json:"created_at"`
}

func (s *Store) migrateSite() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS site_settings(
  key TEXT PRIMARY KEY, value TEXT NOT NULL DEFAULT '', updated_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS feedback(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, email TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'open', created_at INTEGER NOT NULL);`)
	if err != nil {
		return err
	}
	// 兼容旧库：补齐反馈分类、联系方式、来源页面与管理员回复字段。
	for _, col := range []string{
		`ALTER TABLE feedback ADD COLUMN category TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE feedback ADD COLUMN contact TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE feedback ADD COLUMN page TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE feedback ADD COLUMN reply TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE feedback ADD COLUMN replied_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE feedback ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0`,
	} {
		_, _ = s.db.Exec(col)
	}
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_feedback_user ON feedback(user_id, id DESC)`)
	return nil
}

func (s *Store) GetSiteSetting(key string) string {
	var v string
	err := s.db.QueryRow(`SELECT value FROM site_settings WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return ""
	}
	if err != nil {
		return ""
	}
	return v
}

func (s *Store) SetSiteSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO site_settings(key, value, updated_at) VALUES(?,?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, value, time.Now().Unix())
	return err
}

func (s *Store) AddFeedback(userID int64, email, category, content, contact, page string) (Feedback, error) {
	now := time.Now().Unix()
	res, err := s.db.Exec(`INSERT INTO feedback(user_id, email, category, content, contact, page, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		userID, email, category, content, contact, page, now, now)
	if err != nil {
		return Feedback{}, err
	}
	id, _ := res.LastInsertId()
	return Feedback{ID: id, UserID: userID, Email: email, Category: category, Content: content, Contact: contact, Page: page, Status: "open", CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Store) ListFeedback(limit int) ([]Feedback, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT id, user_id, email, category, content, contact, page, status, reply, replied_at, updated_at, created_at FROM feedback ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Feedback{}
	for rows.Next() {
		var f Feedback
		if err := rows.Scan(&f.ID, &f.UserID, &f.Email, &f.Category, &f.Content, &f.Contact, &f.Page, &f.Status, &f.Reply, &f.RepliedAt, &f.UpdatedAt, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ListFeedbackByUser 返回某个用户最近的反馈（含管理员回复），用于“我的反馈”查看进度。
func (s *Store) ListFeedbackByUser(userID int64, limit int) ([]Feedback, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT id, user_id, email, category, content, contact, page, status, reply, replied_at, updated_at, created_at FROM feedback WHERE user_id=? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Feedback{}
	for rows.Next() {
		var f Feedback
		if err := rows.Scan(&f.ID, &f.UserID, &f.Email, &f.Category, &f.Content, &f.Contact, &f.Page, &f.Status, &f.Reply, &f.RepliedAt, &f.UpdatedAt, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) MarkFeedbackDone(id int64) error {
	_, err := s.db.Exec(`UPDATE feedback SET status='done', updated_at=? WHERE id=?`, time.Now().Unix(), id)
	return err
}

// ReplyFeedback 记录管理员回复并把反馈标为已处理。
func (s *Store) ReplyFeedback(id int64, reply string) error {
	now := time.Now().Unix()
	res, err := s.db.Exec(`UPDATE feedback SET reply=?, replied_at=?, status='done', updated_at=? WHERE id=?`, reply, now, now, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("反馈不存在")
	}
	return nil
}
