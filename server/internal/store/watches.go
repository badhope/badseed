package store

import "time"

type Watch struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"-"`
	Kind      string `json:"kind"` // rss | page
	Label     string `json:"label"`
	URL       string `json:"url"`
	LastValue string `json:"-"`
	LastSeen  string `json:"last_seen"` // 最近一次变化内容摘要，供页面展示
	Email     bool   `json:"email"`     // 有变化时是否同时发邮件
	Keyword   string `json:"keyword"`   // 只关心包含这个关键词的变化
	Checks    int64  `json:"checks"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

func (s *Store) migrateWatches() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS watches(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, kind TEXT NOT NULL,
  label TEXT NOT NULL, url TEXT NOT NULL, last_value TEXT NOT NULL DEFAULT '',
  last_seen TEXT NOT NULL DEFAULT '', checks INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, email INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_watches_user ON watches(user_id, id DESC);`)
	if err != nil {
		return err
	}
	_, _ = s.db.Exec(`ALTER TABLE watches ADD COLUMN email INTEGER NOT NULL DEFAULT 0`)
	return nil
}

func (s *Store) AddWatch(userID int64, kind, label, url, keyword string, email bool) (Watch, error) {
	now := time.Now().Unix()
	em := 0
	if email {
		em = 1
	}
	res, err := s.db.Exec(`INSERT INTO watches(user_id, kind, label, url, keyword, created_at, updated_at, email) VALUES(?,?,?,?,?,?,?,?)`, userID, kind, label, url, keyword, now, now, em)
	if err != nil {
		return Watch{}, err
	}
	id, _ := res.LastInsertId()
	return Watch{ID: id, UserID: userID, Kind: kind, Label: label, URL: url, Keyword: keyword, Email: email, CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Store) ListWatches(userID int64) ([]Watch, error) {
	rows, err := s.db.Query(`SELECT id, user_id, kind, label, url, last_seen, checks, created_at, updated_at, email, IFNULL(keyword,'') FROM watches WHERE user_id=? ORDER BY id DESC LIMIT 50`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Watch{}
	for rows.Next() {
		var w Watch
		var em int
		if err := rows.Scan(&w.ID, &w.UserID, &w.Kind, &w.Label, &w.URL, &w.LastSeen, &w.Checks, &w.CreatedAt, &w.UpdatedAt, &em, &w.Keyword); err != nil {
			return nil, err
		}
		w.Email = em != 0
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) DeleteWatch(userID, id int64) error {
	_, err := s.db.Exec(`DELETE FROM watches WHERE id=? AND user_id=?`, id, userID)
	return err
}

func (s *Store) AllWatches() []Watch {
	rows, err := s.db.Query(`SELECT id, user_id, kind, label, url, last_value, last_seen, checks, created_at, updated_at, email FROM watches ORDER BY id ASC LIMIT 500`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Watch
	for rows.Next() {
		var w Watch
		var em int
		if err := rows.Scan(&w.ID, &w.UserID, &w.Kind, &w.Label, &w.URL, &w.LastValue, &w.LastSeen, &w.Checks, &w.CreatedAt, &w.UpdatedAt, &em, &w.Keyword); err == nil {
			w.Email = em != 0
			out = append(out, w)
		}
	}
	return out
}

func (s *Store) UpdateWatch(id int64, lastValue, lastSeen string) error {
	_, err := s.db.Exec(`UPDATE watches SET last_value=?, last_seen=?, checks=checks+1, updated_at=? WHERE id=?`, lastValue, lastSeen, time.Now().Unix(), id)
	return err
}
