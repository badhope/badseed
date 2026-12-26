package store

import "time"

type Reminder struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"-"`
	Text      string `json:"text"`
	DueAt     int64  `json:"due_at"`
	Repeat    string `json:"repeat"` // none | daily | weekday | weekly
	Email     bool   `json:"email"`  // 到点时是否同时发邮件（需配置 SMTP）
	Fired     bool   `json:"fired"`
	CreatedAt int64  `json:"created_at"`
}

type Notification struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"-"`
	Text      string `json:"text"`
	Read      bool   `json:"read"`
	CreatedAt int64  `json:"created_at"`
}

func (s *Store) migrateReminders() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS reminders(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, text TEXT NOT NULL,
  due_at INTEGER NOT NULL, fired INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL,
  repeat TEXT NOT NULL DEFAULT 'none', email INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_reminders_user ON reminders(user_id, due_at);
CREATE INDEX IF NOT EXISTS idx_reminders_due ON reminders(fired, due_at);
CREATE TABLE IF NOT EXISTS notifications(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, text TEXT NOT NULL,
  read INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_notif_user ON notifications(user_id, read, id DESC);`)
	if err != nil {
		return err
	}
	// 老库补列
	_, _ = s.db.Exec(`ALTER TABLE reminders ADD COLUMN repeat TEXT NOT NULL DEFAULT 'none'`)
	_, _ = s.db.Exec(`ALTER TABLE reminders ADD COLUMN email INTEGER NOT NULL DEFAULT 0`)
	return nil
}

func (s *Store) AddReminder(userID int64, text string, dueAt int64, repeat string, email bool) (Reminder, error) {
	now := time.Now().Unix()
	if repeat != "daily" && repeat != "weekday" && repeat != "weekly" {
		repeat = "none"
	}
	em := 0
	if email {
		em = 1
	}
	res, err := s.db.Exec(`INSERT INTO reminders(user_id, text, due_at, fired, created_at, repeat, email) VALUES(?,?,?,0,?,?,?)`, userID, text, dueAt, now, repeat, em)
	if err != nil {
		return Reminder{}, err
	}
	id, _ := res.LastInsertId()
	return Reminder{ID: id, UserID: userID, Text: text, DueAt: dueAt, Repeat: repeat, Email: email, CreatedAt: now}, nil
}

func (s *Store) ListReminders(userID int64) ([]Reminder, error) {
	rows, err := s.db.Query(`SELECT id, user_id, text, due_at, fired, created_at, repeat, email FROM reminders WHERE user_id=? ORDER BY due_at ASC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Reminder{}
	for rows.Next() {
		var r Reminder
		var fired, em int
		if err := rows.Scan(&r.ID, &r.UserID, &r.Text, &r.DueAt, &fired, &r.CreatedAt, &r.Repeat, &em); err != nil {
			return nil, err
		}
		r.Fired = fired != 0
		r.Email = em != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DeleteReminder(userID, id int64) error {
	_, err := s.db.Exec(`DELETE FROM reminders WHERE id=? AND user_id=?`, id, userID)
	return err
}

// DueReminders 返回到点且还没触发的提醒。
func (s *Store) DueReminders(now int64) []Reminder {
	rows, err := s.db.Query(`SELECT id, user_id, text, due_at, created_at, repeat, email FROM reminders WHERE fired=0 AND due_at<=? ORDER BY due_at ASC LIMIT 50`, now)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Reminder
	for rows.Next() {
		var r Reminder
		var em int
		if err := rows.Scan(&r.ID, &r.UserID, &r.Text, &r.DueAt, &r.CreatedAt, &r.Repeat, &em); err == nil {
			r.Email = em != 0
			out = append(out, r)
		}
	}
	return out
}

// FireReminder 原子标记已触发；返回 true 才说明这一次该由调用方发通知（防重复）。
func (s *Store) FireReminder(id int64) bool {
	res, err := s.db.Exec(`UPDATE reminders SET fired=1 WHERE id=? AND fired=0`, id)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// AdvanceReminder 把重复提醒推进到下一次；只有 due_at 还是旧值时才成功（防并发重复触发）。
func (s *Store) AdvanceReminder(id, fromDue, nextDue int64) bool {
	res, err := s.db.Exec(`UPDATE reminders SET due_at=? WHERE id=? AND due_at=? AND fired=0`, nextDue, id, fromDue)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// NextDue 按重复规则算下一次触发时间（严格晚于 now）。
func NextDue(dueAt int64, repeat string, now int64) int64 {
	if repeat != "daily" && repeat != "weekday" && repeat != "weekly" {
		return dueAt
	}
	t := time.Unix(dueAt, 0)
	for t.Unix() <= now {
		switch repeat {
		case "daily":
			t = t.AddDate(0, 0, 1)
		case "weekly":
			t = t.AddDate(0, 0, 7)
		case "weekday":
			t = t.AddDate(0, 0, 1)
			for t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
				t = t.AddDate(0, 0, 1)
			}
		}
	}
	return t.Unix()
}

func (s *Store) AddNotification(userID int64, text string) error {
	_, err := s.db.Exec(`INSERT INTO notifications(user_id, text, read, created_at) VALUES(?,?,0,?)`, userID, text, time.Now().Unix())
	return err
}

func (s *Store) ListNotifications(userID int64, limit int) ([]Notification, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT id, user_id, text, read, created_at FROM notifications WHERE user_id=? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		var n Notification
		var rd int
		if err := rows.Scan(&n.ID, &n.UserID, &n.Text, &rd, &n.CreatedAt); err != nil {
			return nil, err
		}
		n.Read = rd != 0
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) MarkNotificationsRead(userID int64) error {
	_, err := s.db.Exec(`UPDATE notifications SET read=1 WHERE user_id=? AND read=0`, userID)
	return err
}

// MarkNotificationRead 只把属于当前用户的一条通知标为已读；重复调用保持幂等。
func (s *Store) MarkNotificationRead(userID, id int64) error {
	_, err := s.db.Exec(`UPDATE notifications SET read=1 WHERE user_id=? AND id=?`, userID, id)
	return err
}

func (s *Store) UnreadCount(userID int64) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE user_id=? AND read=0`, userID).Scan(&n)
	return n
}
