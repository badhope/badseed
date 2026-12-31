package store

import (
	"database/sql"
	"time"
)

// CloudTask 记录任务云的运行环境元数据（不修改 agent_tasks 既有列，旧任务缺省视为本机）。
type CloudTask struct {
	TaskID       string `json:"task_id"`
	UserID       int64  `json:"-"`
	Target       string `json:"target"` // local | worktree | remote
	ProjectID    string `json:"project_id,omitempty"`
	ConnectionID string `json:"connection_id,omitempty"`
	RemoteRoot   string `json:"remote_root,omitempty"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

func (s *Store) migrateCloud() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS cloud_tasks(
  task_id TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL,
  target TEXT NOT NULL DEFAULT 'local',
  project_id TEXT NOT NULL DEFAULT '',
  connection_id TEXT NOT NULL DEFAULT '',
  remote_root TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cloud_tasks_user ON cloud_tasks(user_id, updated_at DESC);
`)
	return err
}

func (s *Store) SetCloudTask(t CloudTask) error {
	if t.Target == "" {
		t.Target = "local"
	}
	now := time.Now().Unix()
	_, err := s.db.Exec(`INSERT INTO cloud_tasks(task_id,user_id,target,project_id,connection_id,remote_root,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(task_id) DO UPDATE SET target=excluded.target, project_id=excluded.project_id,
  connection_id=excluded.connection_id, remote_root=excluded.remote_root, updated_at=excluded.updated_at`,
		t.TaskID, t.UserID, t.Target, t.ProjectID, t.ConnectionID, t.RemoteRoot, now, now)
	return err
}

func (s *Store) GetCloudTask(userID int64, taskID string) (CloudTask, bool) {
	var t CloudTask
	err := s.db.QueryRow(`SELECT task_id,user_id,target,project_id,connection_id,remote_root,created_at,updated_at FROM cloud_tasks WHERE task_id=? AND user_id=?`, taskID, userID).
		Scan(&t.TaskID, &t.UserID, &t.Target, &t.ProjectID, &t.ConnectionID, &t.RemoteRoot, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return CloudTask{TaskID: taskID, UserID: userID, Target: "local"}, false
		}
		return CloudTask{TaskID: taskID, UserID: userID, Target: "local"}, false
	}
	if t.Target == "" {
		t.Target = "local"
	}
	return t, true
}

func (s *Store) ListCloudTasks(userID int64, taskIDs []string) map[string]CloudTask {
	out := map[string]CloudTask{}
	if len(taskIDs) == 0 {
		return out
	}
	rows, err := s.db.Query(`SELECT task_id,user_id,target,project_id,connection_id,remote_root,created_at,updated_at FROM cloud_tasks WHERE user_id=?`, userID)
	if err != nil {
		return out
	}
	defer rows.Close()
	want := make(map[string]bool, len(taskIDs))
	for _, id := range taskIDs {
		want[id] = true
	}
	for rows.Next() {
		var t CloudTask
		if rows.Scan(&t.TaskID, &t.UserID, &t.Target, &t.ProjectID, &t.ConnectionID, &t.RemoteRoot, &t.CreatedAt, &t.UpdatedAt) == nil && want[t.TaskID] {
			out[t.TaskID] = t
		}
	}
	return out
}
