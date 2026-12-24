package store

import (
	"database/sql"
	"errors"
	"time"
)

// CodeSearchSettings 是用户级语义代码搜索配置。向量检索完全走用户自带的模型（BYOK），默认关闭。
type CodeSearchSettings struct {
	UserID         int64  `json:"-"`
	Enabled        bool   `json:"enabled"`
	UserModelID    string `json:"user_model_id"`
	EmbeddingModel string `json:"embedding_model"`
	UpdatedAt      int64  `json:"updated_at"`
}

func (s *Store) migrateCodeSearch() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS user_code_search_settings(
  user_id INTEGER PRIMARY KEY,
  enabled INTEGER NOT NULL DEFAULT 0,
  user_model_id TEXT NOT NULL DEFAULT '',
  embedding_model TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL DEFAULT 0
);`)
	return err
}

// GetCodeSearchSettings 返回用户配置；没有配置时返回默认关闭的空配置。
func (s *Store) GetCodeSearchSettings(userID int64) (CodeSearchSettings, error) {
	out := CodeSearchSettings{UserID: userID}
	var enabled int
	err := s.db.QueryRow(`SELECT enabled, user_model_id, embedding_model, updated_at FROM user_code_search_settings WHERE user_id=?`, userID).
		Scan(&enabled, &out.UserModelID, &out.EmbeddingModel, &out.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, nil
		}
		return out, err
	}
	out.Enabled = enabled != 0
	return out, nil
}

// SetCodeSearchSettings 覆盖保存用户的语义搜索配置。
func (s *Store) SetCodeSearchSettings(in CodeSearchSettings) (CodeSearchSettings, error) {
	in.UpdatedAt = time.Now().Unix()
	enabled := 0
	if in.Enabled {
		enabled = 1
	}
	_, err := s.db.Exec(`INSERT INTO user_code_search_settings(user_id, enabled, user_model_id, embedding_model, updated_at)
		VALUES(?,?,?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET enabled=excluded.enabled, user_model_id=excluded.user_model_id,
			embedding_model=excluded.embedding_model, updated_at=excluded.updated_at`,
		in.UserID, enabled, in.UserModelID, in.EmbeddingModel, in.UpdatedAt)
	return in, err
}

// ResetCodeSearchSettings 关闭并清空配置（用户删除模型时可调用）。
func (s *Store) ResetCodeSearchSettings(userID int64) error {
	_, err := s.db.Exec(`UPDATE user_code_search_settings SET enabled=0, user_model_id='', embedding_model='', updated_at=? WHERE user_id=?`, time.Now().Unix(), userID)
	return err
}
