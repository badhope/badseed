package store

import (
	"time"
)

// TaskReviewItem 是复核面板里已接受（保留）的一个差异块或整个文件。
type TaskReviewItem struct {
	Path    string `json:"path"`
	HunkKey string `json:"hunk_key"`
}

func (s *Store) ensureTaskReviewsSchema() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS agent_task_reviews(
  user_id INTEGER NOT NULL,
  task_id TEXT NOT NULL,
  path TEXT NOT NULL,
  hunk_key TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY(user_id, task_id, path, hunk_key)
)`)
	return err
}

// ListTaskReviews 返回某任务已接受的文件/差异块，按文件分组。
func (s *Store) ListTaskReviews(userID int64, taskID string) (map[string]map[string]bool, error) {
	rows, err := s.db.Query(`SELECT path, hunk_key FROM agent_task_reviews WHERE user_id=? AND task_id=?`, userID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]bool{}
	for rows.Next() {
		var path, key string
		if err := rows.Scan(&path, &key); err != nil {
			return nil, err
		}
		if out[path] == nil {
			out[path] = map[string]bool{}
		}
		out[path][key] = true
	}
	return out, rows.Err()
}

// AcceptTaskReviews 记录一批已接受的复核项（重复接受保持幂等）。
func (s *Store) AcceptTaskReviews(userID int64, taskID string, items []TaskReviewItem) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	for _, it := range items {
		if it.Path == "" || it.HunkKey == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO agent_task_reviews(user_id, task_id, path, hunk_key, created_at) VALUES(?,?,?,?,?)`,
			userID, taskID, it.Path, it.HunkKey, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteTaskReviewItems 移除被拒绝的复核项。
func (s *Store) DeleteTaskReviewItems(userID int64, taskID string, items []TaskReviewItem) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, it := range items {
		if _, err := tx.Exec(`DELETE FROM agent_task_reviews WHERE user_id=? AND task_id=? AND path=? AND hunk_key=?`, userID, taskID, it.Path, it.HunkKey); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteTaskReviewPath 清掉某个文件上的复核记录（文件被整体还原或撤销时调用）。
func (s *Store) DeleteTaskReviewPath(userID int64, taskID, path string) error {
	_, err := s.db.Exec(`DELETE FROM agent_task_reviews WHERE user_id=? AND task_id=? AND path=?`, userID, taskID, path)
	return err
}

// DeleteTaskReviews 清掉整个任务的复核记录（任务全部撤销或删除快照时调用）。
func (s *Store) DeleteTaskReviews(userID int64, taskID string) error {
	_, err := s.db.Exec(`DELETE FROM agent_task_reviews WHERE user_id=? AND task_id=?`, userID, taskID)
	return err
}
