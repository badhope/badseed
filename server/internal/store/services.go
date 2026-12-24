package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// ExternalService 保存管理员在后台填写的外部服务配置（JSON），env 仍作为兜底默认值。
type ExternalService struct {
	Name      string            `json:"name"`
	Values    map[string]string `json:"values"`
	UpdatedAt int64             `json:"updated_at"`
}

// UserCapability 保存用户自带的搜索/语音能力配置及启用方式（platform / own）。
type UserCapability struct {
	Kind      string            `json:"kind"`
	Values    map[string]string `json:"values"`
	UpdatedAt int64             `json:"updated_at"`
}

func (s *Store) migrateServices() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS external_services(
  name TEXT PRIMARY KEY, config TEXT NOT NULL, updated_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS user_capabilities(
  user_id INTEGER NOT NULL, kind TEXT NOT NULL, config TEXT NOT NULL, updated_at INTEGER NOT NULL,
  PRIMARY KEY(user_id, kind));`)
	return err
}

func (s *Store) GetExternalService(name string) (ExternalService, bool, error) {
	out := ExternalService{Name: name, Values: map[string]string{}}
	var raw string
	var at int64
	err := s.db.QueryRow(`SELECT config, updated_at FROM external_services WHERE name=?`, name).Scan(&raw, &at)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, false, nil
		}
		return out, false, err
	}
	out.UpdatedAt = at
	_ = json.Unmarshal([]byte(raw), &out.Values)
	if out.Values == nil {
		out.Values = map[string]string{}
	}
	return out, true, nil
}

func (s *Store) SetExternalService(name string, values map[string]string) error {
	b, err := json.Marshal(values)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO external_services(name, config, updated_at) VALUES(?,?,?)
ON CONFLICT(name) DO UPDATE SET config=excluded.config, updated_at=excluded.updated_at`, name, string(b), time.Now().Unix())
	return err
}

func (s *Store) DeleteExternalService(name string) error {
	_, err := s.db.Exec(`DELETE FROM external_services WHERE name=?`, name)
	return err
}

func (s *Store) GetUserCapability(userID int64, kind string) (UserCapability, bool, error) {
	out := UserCapability{Kind: kind, Values: map[string]string{}}
	var raw string
	var at int64
	err := s.db.QueryRow(`SELECT config, updated_at FROM user_capabilities WHERE user_id=? AND kind=?`, userID, kind).Scan(&raw, &at)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, false, nil
		}
		return out, false, err
	}
	out.UpdatedAt = at
	_ = json.Unmarshal([]byte(raw), &out.Values)
	if out.Values == nil {
		out.Values = map[string]string{}
	}
	return out, true, nil
}

func (s *Store) SetUserCapability(userID int64, kind string, values map[string]string) error {
	b, err := json.Marshal(values)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO user_capabilities(user_id, kind, config, updated_at) VALUES(?,?,?,?)
ON CONFLICT(user_id, kind) DO UPDATE SET config=excluded.config, updated_at=excluded.updated_at`, userID, kind, string(b), time.Now().Unix())
	return err
}

func (s *Store) DeleteUserCapability(userID int64, kind string) error {
	_, err := s.db.Exec(`DELETE FROM user_capabilities WHERE user_id=? AND kind=?`, userID, kind)
	return err
}
