package store

import (
	"errors"
	"strings"
	"time"
)

type Project struct {
	ID                 string `json:"id"`
	UserID             int64  `json:"-"`
	Name               string `json:"name"`
	Dir                string `json:"dir,omitempty"` // 项目独立工作目录（相对用户工作区根）；空表示兼容旧项目的共享主工作区
	RemoteConnectionID string `json:"remote_connection_id,omitempty"`
	RemoteRoot         string `json:"remote_root,omitempty"`
	RemoteSyncAt       int64  `json:"remote_sync_at,omitempty"`
	Threads            int    `json:"threads"`
	CreatedAt          int64  `json:"created_at"`
	UpdatedAt          int64  `json:"updated_at"`
}

func (s *Store) ListProjects(userID int64) ([]Project, error) {
	rows, err := s.db.Query(`
SELECT p.id, p.user_id, p.name, COALESCE(p.dir,''), COALESCE(p.remote_connection_id,''), COALESCE(p.remote_root,''), COALESCE(p.remote_sync_at,0), p.created_at, p.updated_at,
  (SELECT COUNT(*) FROM sessions s WHERE s.user_id=p.user_id AND s.project_id=p.id) AS threads
FROM projects p WHERE p.user_id=? ORDER BY p.created_at ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &p.Dir, &p.RemoteConnectionID, &p.RemoteRoot, &p.RemoteSyncAt, &p.CreatedAt, &p.UpdatedAt, &p.Threads); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetProject(userID int64, id string) (Project, error) {
	var p Project
	err := s.db.QueryRow(`SELECT id, user_id, name, COALESCE(dir,''), COALESCE(remote_connection_id,''), COALESCE(remote_root,''), COALESCE(remote_sync_at,0), created_at, updated_at FROM projects WHERE id=? AND user_id=?`, id, userID).
		Scan(&p.ID, &p.UserID, &p.Name, &p.Dir, &p.RemoteConnectionID, &p.RemoteRoot, &p.RemoteSyncAt, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return p, errors.New("项目不存在")
	}
	return p, nil
}

func (s *Store) CreateProject(userID int64, name string) (Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Project{}, errors.New("项目名称不能为空")
	}
	if len([]rune(name)) > 40 {
		return Project{}, errors.New("项目名称最多 40 字")
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM projects WHERE user_id=? AND lower(name)=lower(?)`, userID, name).Scan(&n)
	if n > 0 {
		return Project{}, errors.New("已有同名项目")
	}
	now := time.Now().Unix()
	id := NewID()
	// 新项目默认拥有独立工作目录；目录名用项目 ID（稳定、无重名、不受改名影响），旧项目迁移后 dir 仍为空以保持共享主工作区兼容。
	p := Project{ID: id, UserID: userID, Name: name, Dir: "projects/" + id, CreatedAt: now, UpdatedAt: now}
	if _, err := s.db.Exec(`INSERT INTO projects(id, user_id, name, dir, created_at, updated_at) VALUES(?,?,?,?,?,?)`, p.ID, p.UserID, p.Name, p.Dir, p.CreatedAt, p.UpdatedAt); err != nil {
		return Project{}, err
	}
	return p, nil
}

func (s *Store) RenameProject(userID int64, id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("项目名称不能为空")
	}
	if len([]rune(name)) > 40 {
		return errors.New("项目名称最多 40 字")
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM projects WHERE user_id=? AND lower(name)=lower(?) AND id<>?`, userID, name, id).Scan(&n)
	if n > 0 {
		return errors.New("已有同名项目")
	}
	res, err := s.db.Exec(`UPDATE projects SET name=?, updated_at=? WHERE id=? AND user_id=?`, name, time.Now().Unix(), id, userID)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return errors.New("项目不存在")
	}
	return nil
}

func (s *Store) DeleteProject(userID int64, id string) error {
	if _, err := s.GetProject(userID, id); err != nil {
		return err
	}
	_, _ = s.db.Exec(`UPDATE sessions SET project_id='' WHERE user_id=? AND project_id=?`, userID, id)
	// 项目记忆随项目删除一起移入回收站，避免遗留成其他项目/全局可见的记忆。
	rows, qerr := s.db.Query(`SELECT id FROM memories WHERE user_id=? AND project_id=? AND COALESCE(status,'active')='active'`, userID, id)
	var memIDs []int64
	if qerr == nil {
		for rows.Next() {
			var mid int64
			if rows.Scan(&mid) == nil {
				memIDs = append(memIDs, mid)
			}
		}
		rows.Close()
	}
	for _, mid := range memIDs {
		_ = s.trashMemory(userID, mid, "project_delete")
	}
	_, _ = s.db.Exec(`DELETE FROM memory_candidates WHERE user_id=? AND project_id=?`, userID, id)
	_, err := s.db.Exec(`DELETE FROM projects WHERE id=? AND user_id=?`, id, userID)
	return err
}

// HasActiveAgentTaskInWorkdir 判断某个项目目录是否还有运行中的任务，避免删除项目/目录时误伤后台任务。
func (s *Store) HasActiveAgentTaskInWorkdir(userID int64, workdir string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM agent_tasks WHERE user_id=? AND COALESCE(workdir,'')=? AND status IN ('queued','running','waiting')`, userID, workdir).Scan(&n)
	return n > 0
}

func (s *Store) SetSessionProject(userID int64, sessionID, projectID string) error {
	if projectID != "" {
		if _, err := s.GetProject(userID, projectID); err != nil {
			return errors.New("项目不存在")
		}
	}
	_, err := s.db.Exec(`UPDATE sessions SET project_id=? WHERE id=? AND user_id=?`, projectID, sessionID, userID)
	return err
}
