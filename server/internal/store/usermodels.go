package store

import "time"

type UserModel struct {
	ID        string `json:"id"`
	UserID    int64  `json:"-"`
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	Key       string `json:"-"`
	KeyHint   string `json:"key_hint"`
	Model     string `json:"model"`
	Vision    bool   `json:"vision"`
	Context   int    `json:"context"`
	CreatedAt int64  `json:"created_at"`
}

func maskKey(k string) string {
	if len(k) <= 4 {
		return "****"
	}
	return "…" + k[len(k)-4:]
}

func (s *Store) migrateUserModels() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS user_models(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, name TEXT NOT NULL, base_url TEXT NOT NULL,
  api_key TEXT NOT NULL DEFAULT '', model TEXT NOT NULL, vision INTEGER NOT NULL DEFAULT 0,
  context INTEGER NOT NULL DEFAULT 128000, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_user_models_user ON user_models(user_id, created_at DESC);`)
	return err
}

func (s *Store) AddUserModel(m UserModel) (UserModel, error) {
	if m.ID == "" {
		m.ID = "um-" + NewID()[:10]
	}
	if m.Context <= 0 {
		m.Context = 128000
	}
	m.CreatedAt = time.Now().Unix()
	v := 0
	if m.Vision {
		v = 1
	}
	_, err := s.db.Exec(`INSERT INTO user_models(id, user_id, name, base_url, api_key, model, vision, context, created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		m.ID, m.UserID, m.Name, m.BaseURL, m.Key, m.Model, v, m.Context, m.CreatedAt)
	m.KeyHint = maskKey(m.Key)
	return m, err
}

func (s *Store) ListUserModels(userID int64) ([]UserModel, error) {
	rows, err := s.db.Query(`SELECT id, user_id, name, base_url, api_key, model, vision, context, created_at FROM user_models WHERE user_id=? ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UserModel{}
	for rows.Next() {
		var m UserModel
		var v int
		if err := rows.Scan(&m.ID, &m.UserID, &m.Name, &m.BaseURL, &m.Key, &m.Model, &v, &m.Context, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Vision = v != 0
		m.KeyHint = maskKey(m.Key)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetUserModel(userID int64, id string) (UserModel, error) {
	var m UserModel
	var v int
	err := s.db.QueryRow(`SELECT id, user_id, name, base_url, api_key, model, vision, context, created_at FROM user_models WHERE id=? AND user_id=?`, id, userID).
		Scan(&m.ID, &m.UserID, &m.Name, &m.BaseURL, &m.Key, &m.Model, &v, &m.Context, &m.CreatedAt)
	if err != nil {
		return m, err
	}
	m.Vision = v != 0
	m.KeyHint = maskKey(m.Key)
	return m, nil
}

func (s *Store) UpdateUserModel(userID int64, id, name, baseURL, key, model string, vision bool, context int) (UserModel, error) {
	old, err := s.GetUserModel(userID, id)
	if err != nil {
		return old, err
	}
	if key == "" {
		key = old.Key
	}
	if context <= 0 {
		context = 128000
	}
	v := 0
	if vision {
		v = 1
	}
	_, err = s.db.Exec(`UPDATE user_models SET name=?, base_url=?, api_key=?, model=?, vision=?, context=? WHERE id=? AND user_id=?`,
		name, baseURL, key, model, v, context, id, userID)
	if err != nil {
		return old, err
	}
	return s.GetUserModel(userID, id)
}

func (s *Store) DeleteUserModel(userID int64, id string) error {
	_, err := s.db.Exec(`DELETE FROM user_models WHERE id=? AND user_id=?`, id, userID)
	return err
}
