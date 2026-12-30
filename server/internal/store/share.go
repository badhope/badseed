package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

type Share struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	UserID    int64  `json:"-"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	Password  string `json:"-"` // sha256 哈希
}

type QuickCommand struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"-"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Example   string `json:"example,omitempty"`
	Enabled   bool   `json:"enabled"`
	SortOrder int    `json:"sort_order"`
	CreatedAt int64  `json:"created_at"`
}

func (s *Store) migrateShare() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS shares(
  id TEXT PRIMARY KEY, session_id TEXT NOT NULL, user_id INTEGER NOT NULL, created_at INTEGER NOT NULL, revoked INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_shares_session ON shares(session_id, revoked);
CREATE TABLE IF NOT EXISTS quick_commands(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, title TEXT NOT NULL, content TEXT NOT NULL, created_at INTEGER NOT NULL,
  example TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL DEFAULT 1, sort_order INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_commands_user ON quick_commands(user_id, id DESC);`)
	if err != nil {
		return err
	}
	// 老库补列（已存在会报错，忽略即可）
	_, _ = s.db.Exec(`ALTER TABLE shares ADD COLUMN expires_at INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.Exec(`ALTER TABLE shares ADD COLUMN password_hash TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE quick_commands ADD COLUMN example TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE quick_commands ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1`)
	_, _ = s.db.Exec(`ALTER TABLE quick_commands ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0`)
	return nil
}

func HashSharePassword(pwd string) string {
	if pwd == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("badseed-share:" + pwd))
	return hex.EncodeToString(sum[:])
}

// CreateShare 创建或更新分享：ttlHours=0 表示永久，password 为空表示不需要密码。
func (s *Store) CreateShare(userID int64, sessionID string, ttlHours int, password string) (Share, error) {
	now := time.Now().Unix()
	exp := int64(0)
	if ttlHours > 0 {
		if ttlHours > 24*365 {
			ttlHours = 24 * 365
		}
		exp = now + int64(ttlHours)*3600
	}
	hash := HashSharePassword(password)
	var sh Share
	err := s.db.QueryRow(`SELECT id, session_id, user_id, created_at, expires_at, password_hash FROM shares WHERE session_id=? AND user_id=? AND revoked=0 AND (expires_at=0 OR expires_at>?) ORDER BY created_at DESC LIMIT 1`, sessionID, userID, now).
		Scan(&sh.ID, &sh.SessionID, &sh.UserID, &sh.CreatedAt, &sh.ExpiresAt, &sh.Password)
	if err == nil {
		if _, e := s.db.Exec(`UPDATE shares SET expires_at=?, password_hash=? WHERE id=?`, exp, hash, sh.ID); e != nil {
			return sh, e
		}
		sh.ExpiresAt, sh.Password = exp, hash
		return sh, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return sh, err
	}
	sh = Share{ID: NewID()[:12], SessionID: sessionID, UserID: userID, CreatedAt: now, ExpiresAt: exp, Password: hash}
	_, err = s.db.Exec(`INSERT INTO shares(id, session_id, user_id, created_at, expires_at, password_hash) VALUES(?,?,?,?,?,?)`, sh.ID, sh.SessionID, sh.UserID, sh.CreatedAt, exp, hash)
	return sh, err
}

// GetActiveShare 查询某会话当前有效的分享（没有返回 nil）。
func (s *Store) GetActiveShare(userID int64, sessionID string) (*Share, error) {
	now := time.Now().Unix()
	var sh Share
	err := s.db.QueryRow(`SELECT id, session_id, user_id, created_at, expires_at, password_hash FROM shares WHERE session_id=? AND user_id=? AND revoked=0 AND (expires_at=0 OR expires_at>?) ORDER BY created_at DESC LIMIT 1`, sessionID, userID, now).
		Scan(&sh.ID, &sh.SessionID, &sh.UserID, &sh.CreatedAt, &sh.ExpiresAt, &sh.Password)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sh, nil
}

func (s *Store) GetShare(id string) (Share, error) {
	var sh Share
	err := s.db.QueryRow(`SELECT id, session_id, user_id, created_at, expires_at, password_hash FROM shares WHERE id=? AND revoked=0`, id).Scan(&sh.ID, &sh.SessionID, &sh.UserID, &sh.CreatedAt, &sh.ExpiresAt, &sh.Password)
	if errors.Is(err, sql.ErrNoRows) {
		return sh, errors.New("分享已撤销或不存在")
	}
	if err != nil {
		return sh, err
	}
	if sh.ExpiresAt > 0 && sh.ExpiresAt < time.Now().Unix() {
		return sh, errors.New("分享已过期")
	}
	return sh, nil
}

func (s *Store) RevokeShare(userID int64, id string) error {
	_, err := s.db.Exec(`UPDATE shares SET revoked=1 WHERE id=? AND user_id=?`, id, userID)
	return err
}

// MessagesBySessionPublic 给公开分享页用：不校验归属，但调用方已通过 share 表确认权限。
func (s *Store) MessagesBySessionPublic(sessionID string) ([]Message, error) {
	rows, err := s.db.Query(`SELECT id, session_id, role, content, model, created_at FROM messages WHERE session_id=? ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &m.Model, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---- 快捷指令 ----

func (s *Store) AddCommand(userID int64, title, content, example string, enabled bool) (QuickCommand, error) {
	now := time.Now().Unix()
	en := 1
	if !enabled { en = 0 }
	// 同名指令视为更新，避免 / 菜单里重复出现
	var oldID int64
	if err := s.db.QueryRow(`SELECT id FROM quick_commands WHERE user_id=? AND title=?`, userID, title).Scan(&oldID); err == nil {
		if _, err := s.db.Exec(`UPDATE quick_commands SET content=?, example=?, enabled=? WHERE id=?`, content, example, en, oldID); err != nil {
			return QuickCommand{}, err
		}
		return QuickCommand{ID: oldID, UserID: userID, Title: title, Content: content, Example: example, Enabled: enabled, CreatedAt: now}, nil
	}
	res, err := s.db.Exec(`INSERT INTO quick_commands(user_id, title, content, example, enabled, sort_order, created_at) VALUES(?,?,?,?,?,0,?)`, userID, title, content, example, en, now)
	if err != nil {
		return QuickCommand{}, err
	}
	id, _ := res.LastInsertId()
	return QuickCommand{ID: id, UserID: userID, Title: title, Content: content, Example: example, Enabled: enabled, CreatedAt: now}, nil
}

func (s *Store) ListCommands(userID int64) ([]QuickCommand, error) {
	rows, err := s.db.Query(`SELECT id, user_id, title, content, example, enabled, sort_order, created_at FROM quick_commands WHERE user_id=? ORDER BY sort_order ASC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []QuickCommand{}
	for rows.Next() {
		var c QuickCommand
		var enabled int
		if err := rows.Scan(&c.ID, &c.UserID, &c.Title, &c.Content, &c.Example, &enabled, &c.SortOrder, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.Enabled = enabled != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) UpdateCommand(userID, id int64, title, content, example string, enabled bool) error {
	var other int64
	if err := s.db.QueryRow(`SELECT id FROM quick_commands WHERE user_id=? AND title=? AND id<>?`, userID, title, id).Scan(&other); err == nil {
		return errors.New("已有同名指令，换个名称")
	}
	en := 1
	if !enabled { en = 0 }
	res, err := s.db.Exec(`UPDATE quick_commands SET title=?, content=?, example=?, enabled=? WHERE id=? AND user_id=?`, title, content, example, en, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("指令不存在")
	}
	return nil
}

// ReorderCommands 按给定 id 顺序写入 sort_order；只更新属于该用户的指令。
func (s *Store) ReorderCommands(userID int64, ids []int64) error {
	tx, err := s.db.Begin()
	if err != nil { return err }
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE quick_commands SET sort_order=? WHERE id=? AND user_id=?`, i, id, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteCommand(userID, id int64) error {
	_, err := s.db.Exec(`DELETE FROM quick_commands WHERE id=? AND user_id=?`, id, userID)
	return err
}
