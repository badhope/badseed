package store

import "time"

func (s *Store) migrateMemCand() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS memory_candidates(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, kind TEXT NOT NULL DEFAULT 'long', text TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_memcand_user ON memory_candidates(user_id, id DESC);
CREATE TABLE IF NOT EXISTS user_prefs(user_id INTEGER NOT NULL, key TEXT NOT NULL, value TEXT NOT NULL DEFAULT '', PRIMARY KEY(user_id, key));`)
	return err
}

func (s *Store) GetPref(userID int64, key string) string {
	var v string
	_ = s.db.QueryRow(`SELECT value FROM user_prefs WHERE user_id=? AND key=?`, userID, key).Scan(&v)
	return v
}

func (s *Store) SetPref(userID int64, key, value string) error {
	_, err := s.db.Exec(`INSERT INTO user_prefs(user_id, key, value) VALUES(?,?,?) ON CONFLICT(user_id, key) DO UPDATE SET value=excluded.value`, userID, key, value)
	return err
}

// CountPref 统计某个偏好键有非空值的账号数（例如已绑定推送的账号数）。
func (s *Store) CountPref(key string) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM user_prefs WHERE key=? AND value NOT IN ('', '[]', 'null')`, key).Scan(&n)
	return n
}

// ClearPrefAll 清空所有账号的某个偏好键；用于轮换 VAPID 密钥等全局失效场景。
func (s *Store) ClearPrefAll(key string) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM user_prefs WHERE key=?`, key)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

type MemoryCandidate struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"-"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	CreatedAt int64  `json:"created_at"`
}

func (s *Store) AddMemoryCandidate(userID int64, kind, text string) error {
	if kind != "temp" {
		kind = "long"
	}
	// 待确认里已有相同或包含关系的不重复加
	rows, err := s.db.Query(`SELECT text FROM memory_candidates WHERE user_id=?`, userID)
	if err == nil {
		for rows.Next() {
			var t string
			if rows.Scan(&t) == nil && (t == text || containsEither(t, text)) {
				rows.Close()
				return nil
			}
		}
		rows.Close()
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM memory_candidates WHERE user_id=?`, userID).Scan(&n)
	if n >= 50 {
		return nil
	}
	_, err = s.db.Exec(`INSERT INTO memory_candidates(user_id, kind, text, created_at) VALUES(?,?,?,?)`, userID, kind, text, time.Now().Unix())
	return err
}

func containsEither(a, b string) bool {
	return len(a) > 1 && len(b) > 1 && (contains(a, b) || contains(b, a))
}

func contains(a, b string) bool {
	return len(b) <= len(a) && indexOf(a, b) >= 0
}

func indexOf(a, b string) int {
	for i := 0; i+len(b) <= len(a); i++ {
		if a[i:i+len(b)] == b {
			return i
		}
	}
	return -1
}

func (s *Store) ListMemoryCandidates(userID int64) ([]MemoryCandidate, error) {
	rows, err := s.db.Query(`SELECT id, user_id, kind, text, created_at FROM memory_candidates WHERE user_id=? ORDER BY id DESC LIMIT 50`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MemoryCandidate{}
	for rows.Next() {
		var c MemoryCandidate
		if rows.Scan(&c.ID, &c.UserID, &c.Kind, &c.Text, &c.CreatedAt) == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

func (s *Store) GetMemoryCandidate(userID, id int64) (MemoryCandidate, error) {
	var c MemoryCandidate
	err := s.db.QueryRow(`SELECT id, user_id, kind, text, created_at FROM memory_candidates WHERE id=? AND user_id=?`, id, userID).
		Scan(&c.ID, &c.UserID, &c.Kind, &c.Text, &c.CreatedAt)
	return c, err
}

func (s *Store) DeleteMemoryCandidate(userID, id int64) error {
	_, err := s.db.Exec(`DELETE FROM memory_candidates WHERE id=? AND user_id=?`, id, userID)
	return err
}
