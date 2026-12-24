package store

import (
	"database/sql"
	"strings"
	"time"
)

// GetPasswordHash 返回用户密码哈希（PBKDF2 编码串，空串表示尚未设置密码）。
func (s *Store) GetPasswordHash(userID int64) (string, error) {
	var h string
	err := s.db.QueryRow(`SELECT IFNULL(password_hash,'') FROM users WHERE id=?`, userID).Scan(&h)
	return h, err
}

func (s *Store) HasPassword(userID int64) bool {
	h, err := s.GetPasswordHash(userID)
	return err == nil && strings.TrimSpace(h) != ""
}

// SetPassword 写入或更新密码哈希；同时记录修改时间。
func (s *Store) SetPassword(userID int64, hash string) error {
	_, err := s.db.Exec(`UPDATE users SET password_hash=?, password_updated_at=? WHERE id=?`, hash, time.Now().Unix(), userID)
	return err
}

// GetUserAuthByEmail 返回登录所需的用户行与密码哈希；用于密码登录与注册查重。
func (s *Store) GetUserAuthByEmail(email string) (UserRow, string, error) {
	var u UserRow
	var hash string
	var dis int
	email = strings.ToLower(strings.TrimSpace(email))
	err := s.db.QueryRow(`SELECT id, email, tier, role, balance_micro, created_at, disabled, IFNULL(password_hash,'') FROM users WHERE email=?`, email).
		Scan(&u.ID, &u.Email, &u.Tier, &u.Role, &u.BalanceMicro, &u.CreatedAt, &dis, &hash)
	if err == sql.ErrNoRows {
		return u, "", sql.ErrNoRows
	}
	u.Disabled = dis != 0
	return u, hash, err
}
