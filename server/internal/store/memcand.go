package store

import (
	"strings"
	"time"
)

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
	ID              int64   `json:"id"`
	UserID          int64   `json:"-"`
	Kind            string  `json:"kind"`
	Text            string  `json:"text"`
	ProjectID       string  `json:"project_id,omitempty"`
	Confidence      float64 `json:"confidence"`
	SourceSessionID string  `json:"source_session_id,omitempty"`
	SourceMessageID int64   `json:"source_message_id,omitempty"`
	SourceLabel     string  `json:"source_label,omitempty"`
	SourceFileID    string  `json:"source_file_id,omitempty"`
	CreatedAt       int64   `json:"created_at"`
}

func (s *Store) AddMemoryCandidate(userID int64, kind, text string) error {
	return s.AddMemoryCandidateMeta(userID, MemoryInput{Kind: kind, Text: text, Confidence: 0.75})
}

// AddMemoryCandidateMeta 把自动提炼的记忆先放入待确认队列，并保留项目范围与来源信息。
func (s *Store) AddMemoryCandidateMeta(userID int64, in MemoryInput) error {
	kind := normalizeMemoryKind(in.Kind)
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return nil
	}
	projectID := strings.TrimSpace(in.ProjectID)
	rows, err := s.db.Query(`SELECT text FROM memory_candidates WHERE user_id=? AND COALESCE(project_id,'')=?`, userID, projectID)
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
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM memory_candidates WHERE user_id=? AND COALESCE(project_id,'')=?`, userID, projectID).Scan(&n)
	if n >= 50 {
		return nil
	}
	conf := in.Confidence
	if conf <= 0 {
		conf = 0.75
	}
	_, err = s.db.Exec(`INSERT INTO memory_candidates(user_id, kind, text, project_id, confidence, source_session_id, source_message_id, source_label, source_file_id, created_at)
VALUES(?,?,?,?,?,?,?,?,?,?)`, userID, kind, text, projectID, clampConfidence(conf), strings.TrimSpace(in.SourceSessionID), in.SourceMessageID, strings.TrimSpace(in.SourceLabel), strings.TrimSpace(in.SourceFileID), time.Now().Unix())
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

func scanMemoryCandidate(sc rowScanner) (MemoryCandidate, error) {
	var c MemoryCandidate
	err := sc.Scan(&c.ID, &c.UserID, &c.Kind, &c.Text, &c.ProjectID, &c.Confidence, &c.SourceSessionID, &c.SourceMessageID, &c.SourceLabel, &c.SourceFileID, &c.CreatedAt)
	if c.Confidence <= 0 {
		c.Confidence = 0.75
	}
	return c, err
}

const memoryCandidateCols = `id, user_id, kind, text, COALESCE(project_id,''), COALESCE(confidence,0.75), COALESCE(source_session_id,''), COALESCE(source_message_id,0), COALESCE(source_label,''), COALESCE(source_file_id,''), created_at`

func (s *Store) ListMemoryCandidates(userID int64) ([]MemoryCandidate, error) {
	rows, err := s.db.Query(`SELECT `+memoryCandidateCols+` FROM memory_candidates WHERE user_id=? ORDER BY id DESC LIMIT 50`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MemoryCandidate{}
	for rows.Next() {
		if c, err := scanMemoryCandidate(rows); err == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// ListMemoryCandidatesByScope 只返回当前项目/全局范围下待确认的记忆。
func (s *Store) ListMemoryCandidatesByScope(userID int64, projectID string) ([]MemoryCandidate, error) {
	rows, err := s.db.Query(`SELECT `+memoryCandidateCols+` FROM memory_candidates WHERE user_id=? AND COALESCE(project_id,'')=? ORDER BY id DESC LIMIT 50`, userID, strings.TrimSpace(projectID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MemoryCandidate{}
	for rows.Next() {
		if c, err := scanMemoryCandidate(rows); err == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

func (s *Store) GetMemoryCandidate(userID, id int64) (MemoryCandidate, error) {
	return scanMemoryCandidate(s.db.QueryRow(`SELECT `+memoryCandidateCols+` FROM memory_candidates WHERE id=? AND user_id=?`, id, userID))
}

func (s *Store) DeleteMemoryCandidate(userID, id int64) error {
	_, err := s.db.Exec(`DELETE FROM memory_candidates WHERE id=? AND user_id=?`, id, userID)
	return err
}

// AcceptMemoryCandidate 在用户确认后把候选转入正式记忆，保留项目、置信度与来源。
func (s *Store) AcceptMemoryCandidate(userID, id int64) (Memory, error) {
	c, err := s.GetMemoryCandidate(userID, id)
	if err != nil {
		return Memory{}, err
	}
	conf := c.Confidence
	if conf <= 0 {
		conf = 0.85
	}
	m, err := s.AddMemoryMeta(userID, MemoryInput{
		Kind: c.Kind, Text: c.Text, Source: "candidate", ProjectID: c.ProjectID, Confidence: conf,
		SourceSessionID: c.SourceSessionID, SourceMessageID: c.SourceMessageID, SourceLabel: c.SourceLabel, SourceFileID: c.SourceFileID,
	})
	if err != nil {
		return m, err
	}
	_ = s.DeleteMemoryCandidate(userID, id)
	return m, nil
}
