package store

import (
	"database/sql"
	"time"
)

// APIToken 是用户为 CLI / SDK / 外部客户端签发的个人访问令牌，数据库只保存哈希。
type APIToken struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	Scope      string `json:"scope"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at"`
}

func (s *Store) migrateTokens() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS api_tokens(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  prefix TEXT NOT NULL DEFAULT '',
  token_hash TEXT NOT NULL UNIQUE,
  scope TEXT NOT NULL DEFAULT 'full',
  created_at INTEGER NOT NULL,
  last_used_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_api_tokens_user ON api_tokens(user_id, id);`)
	if err != nil {
		return err
	}
	_, _ = s.db.Exec(`ALTER TABLE api_tokens ADD COLUMN scope TEXT NOT NULL DEFAULT 'full'`)
	return nil
}

func (s *Store) CreateAPIToken(userID int64, name, prefix, hash, scope string) (int64, error) {
	if scope != "tasks" && scope != "read" {
		scope = "full"
	}
	res, err := s.db.Exec(`INSERT INTO api_tokens(user_id,name,prefix,token_hash,scope,created_at) VALUES(?,?,?,?,?,?)`, userID, name, prefix, hash, scope, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) ListAPITokens(userID int64) ([]APIToken, error) {
	rows, err := s.db.Query(`SELECT id,user_id,name,prefix,scope,created_at,last_used_at FROM api_tokens WHERE user_id=? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		var t APIToken
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Scope, &t.CreatedAt, &t.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAPIToken(userID, id int64) error {
	_, err := s.db.Exec(`DELETE FROM api_tokens WHERE id=? AND user_id=?`, id, userID)
	return err
}

// TokenPrincipal 是令牌解析结果：用户 + 令牌作用域。
type TokenPrincipal struct {
	User  UserRow
	Scope string
}

// UserByTokenHash 按令牌哈希找到用户并刷新最近使用时间。
func (s *Store) UserByTokenHash(hash string) (TokenPrincipal, error) {
	var scope string
	var userID int64
	err := s.db.QueryRow(`SELECT user_id, scope FROM api_tokens WHERE token_hash=?`, hash).Scan(&userID, &scope)
	if err != nil {
		return TokenPrincipal{}, err
	}
	if scope == "" {
		scope = "full"
	}
	_, _ = s.db.Exec(`UPDATE api_tokens SET last_used_at=? WHERE token_hash=?`, time.Now().Unix(), hash)
	var u UserRow
	err = s.db.QueryRow(`SELECT id, email, tier, role, balance_micro, created_at FROM users WHERE id=?`, userID).
		Scan(&u.ID, &u.Email, &u.Tier, &u.Role, &u.BalanceMicro, &u.CreatedAt)
	if err == sql.ErrNoRows {
		return TokenPrincipal{}, err
	}
	return TokenPrincipal{User: u, Scope: scope}, err
}
