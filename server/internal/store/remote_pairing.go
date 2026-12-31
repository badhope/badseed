package store

import (
	"database/sql"
	"errors"
	"time"
)

// RemotePairing 是移动远控短时配对状态。持久化后进程重启不会丢失仍在 TTL 内的配对，
// 过期项在创建/查询时顺带清理。
type RemotePairing struct {
	Token      string
	Code       string
	UserID     int64
	Workspace  string
	DeviceName string
	Status     string
	CreatedAt  int64
	ExpiresAt  int64
}

func (s *Store) migrateRemotePairing() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS remote_pairings(
  token TEXT PRIMARY KEY,
  code TEXT NOT NULL,
  user_id INTEGER NOT NULL,
  workspace TEXT NOT NULL,
  device_name TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_remote_pairings_user ON remote_pairings(user_id, expires_at);
`)
	return err
}

// CreateRemotePairing 清理过期项和同一用户旧的未批准配对，再写入新配对（单事务）。
func (s *Store) CreateRemotePairing(p RemotePairing) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM remote_pairings WHERE expires_at <= ?`, p.CreatedAt); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM remote_pairings WHERE user_id=? AND status<>'approved'`, p.UserID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO remote_pairings(token, code, user_id, workspace, device_name, status, created_at, expires_at) VALUES(?,?,?,?,?,?,?,?)`,
		p.Token, p.Code, p.UserID, p.Workspace, p.DeviceName, p.Status, p.CreatedAt, p.ExpiresAt); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetRemotePairing(token string) (RemotePairing, error) {
	var p RemotePairing
	err := s.db.QueryRow(`SELECT token, code, user_id, workspace, device_name, status, created_at, expires_at FROM remote_pairings WHERE token=?`, token).
		Scan(&p.Token, &p.Code, &p.UserID, &p.Workspace, &p.DeviceName, &p.Status, &p.CreatedAt, &p.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, sql.ErrNoRows
	}
	return p, err
}

func (s *Store) UpdateRemotePairing(p RemotePairing) error {
	res, err := s.db.Exec(`UPDATE remote_pairings SET device_name=?, status=?, expires_at=? WHERE token=?`, p.DeviceName, p.Status, p.ExpiresAt, p.Token)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteRemotePairing(token string) error {
	_, err := s.db.Exec(`DELETE FROM remote_pairings WHERE token=?`, token)
	return err
}

func (s *Store) SweepRemotePairings(now int64) error {
	if now <= 0 {
		now = time.Now().Unix()
	}
	_, err := s.db.Exec(`DELETE FROM remote_pairings WHERE expires_at <= ?`, now)
	return err
}
