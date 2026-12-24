package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// WorkspaceSite 是把工作区里的静态目录发布成公开链接的记录（类似静态站点托管）。
// 内容不复制，直接读取发布时指向的工作区目录，所以文件更新后公开页面即时生效。
type WorkspaceSite struct {
	ID        string `json:"id"`
	UserID    int64  `json:"-"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Path      string `json:"path"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

func (s *Store) ensureWorkspaceSitesSchema() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS workspace_sites(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, slug TEXT NOT NULL UNIQUE,
  title TEXT NOT NULL DEFAULT '', path TEXT NOT NULL DEFAULT '.',
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_workspace_sites_user ON workspace_sites(user_id, updated_at DESC);`)
	return err
}

func (s *Store) CreateWorkspaceSite(userID int64, slug, title, path string) (WorkspaceSite, error) {
	now := time.Now().Unix()
	site := WorkspaceSite{ID: "ws_" + NewID()[:16], UserID: userID, Slug: slug, Title: title, Path: path, CreatedAt: now, UpdatedAt: now}
	_, err := s.db.Exec(`INSERT INTO workspace_sites(id, user_id, slug, title, path, created_at, updated_at) VALUES(?,?,?,?,?,?,?)`,
		site.ID, site.UserID, site.Slug, site.Title, site.Path, site.CreatedAt, site.UpdatedAt)
	if err != nil {
		return WorkspaceSite{}, err
	}
	return site, nil
}

func (s *Store) ListWorkspaceSites(userID int64) ([]WorkspaceSite, error) {
	rows, err := s.db.Query(`SELECT id, user_id, slug, title, path, created_at, updated_at FROM workspace_sites WHERE user_id=? ORDER BY updated_at DESC, created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkspaceSite{}
	for rows.Next() {
		var it WorkspaceSite
		if err := rows.Scan(&it.ID, &it.UserID, &it.Slug, &it.Title, &it.Path, &it.CreatedAt, &it.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) GetWorkspaceSite(userID int64, id string) (WorkspaceSite, error) {
	var it WorkspaceSite
	err := s.db.QueryRow(`SELECT id, user_id, slug, title, path, created_at, updated_at FROM workspace_sites WHERE id=? AND user_id=?`, strings.TrimSpace(id), userID).
		Scan(&it.ID, &it.UserID, &it.Slug, &it.Title, &it.Path, &it.CreatedAt, &it.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkspaceSite{}, sql.ErrNoRows
	}
	return it, err
}

func (s *Store) GetWorkspaceSiteBySlug(slug string) (WorkspaceSite, error) {
	var it WorkspaceSite
	err := s.db.QueryRow(`SELECT id, user_id, slug, title, path, created_at, updated_at FROM workspace_sites WHERE slug=?`, strings.TrimSpace(slug)).
		Scan(&it.ID, &it.UserID, &it.Slug, &it.Title, &it.Path, &it.CreatedAt, &it.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkspaceSite{}, sql.ErrNoRows
	}
	return it, err
}

func (s *Store) UpdateWorkspaceSiteTitle(userID int64, id, title string) error {
	res, err := s.db.Exec(`UPDATE workspace_sites SET title=?, updated_at=? WHERE id=? AND user_id=?`, title, time.Now().Unix(), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteWorkspaceSite(userID int64, id string) error {
	res, err := s.db.Exec(`DELETE FROM workspace_sites WHERE id=? AND user_id=?`, strings.TrimSpace(id), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
