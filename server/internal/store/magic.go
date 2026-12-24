package store

import (
	"database/sql"
	"errors"
	"time"
)

func (s *Store) migrateMagic() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS magic_tokens(
  token TEXT PRIMARY KEY, email TEXT NOT NULL, expires_at INTEGER NOT NULL, created_at INTEGER NOT NULL);`)
	return err
}

func (s *Store) SaveMagicToken(email, token string, expiresAt int64) error {
	_, err := s.db.Exec(`INSERT INTO magic_tokens(token, email, expires_at, created_at) VALUES(?,?,?,?)`, token, email, expiresAt, time.Now().Unix())
	return err
}

// ConsumeMagicToken 一次性：查到且没过期就删掉并返回邮箱。
func (s *Store) ConsumeMagicToken(token string) (string, error) {
	var email string
	var exp int64
	err := s.db.QueryRow(`SELECT email, expires_at FROM magic_tokens WHERE token=?`, token).Scan(&email, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.New("链接无效")
	}
	if err != nil {
		return "", err
	}
	_, _ = s.db.Exec(`DELETE FROM magic_tokens WHERE token=?`, token)
	if time.Now().Unix() > exp {
		return "", errors.New("链接已过期")
	}
	return email, nil
}
