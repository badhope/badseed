package store

import (
	"errors"
	"strings"
	"time"
)

type FileRow struct {
	ID        string `json:"id"`
	UserID    int64  `json:"-"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Size      int64  `json:"size"`
	RelPath   string `json:"-"`
	SessionID string `json:"session_id,omitempty"`
	CreatedAt int64  `json:"created_at"`
	Text      string `json:"-"` // 抽取出来的正文（文档/PDF 等），不直接下发
	TextLen   int    `json:"text_len"`
	Tags      string `json:"tags,omitempty"`
	Folder    string `json:"folder,omitempty"`
}

func (s *Store) migrateFiles() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS user_files(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, name TEXT NOT NULL, kind TEXT NOT NULL, size INTEGER NOT NULL,
  rel_path TEXT NOT NULL, session_id TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_files_user ON user_files(user_id, created_at DESC);`)
	if err != nil {
		return err
	}
	// 老库补列：抽取正文
	_, _ = s.db.Exec(`ALTER TABLE user_files ADD COLUMN text TEXT NOT NULL DEFAULT ''`)
	return nil
}

func (s *Store) AddFile(f FileRow) (FileRow, error) {
	if f.ID == "" {
		f.ID = NewID()[:16]
	}
	f.CreatedAt = time.Now().Unix()
	_, err := s.db.Exec(`INSERT INTO user_files(id, user_id, name, kind, size, rel_path, session_id, created_at, text, tags, folder) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		f.ID, f.UserID, f.Name, f.Kind, f.Size, f.RelPath, f.SessionID, f.CreatedAt, f.Text, f.Tags, f.Folder)
	f.TextLen = len([]rune(f.Text))
	if err == nil {
		_ = s.IndexFile(f.UserID, f.ID)
	}
	return f, err
}

func (s *Store) ListFiles(userID int64, limit int) ([]FileRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT id, user_id, name, kind, size, rel_path, session_id, created_at, length(text), IFNULL(tags,''), IFNULL(folder,'') FROM user_files WHERE user_id=? ORDER BY created_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FileRow{}
	for rows.Next() {
		var f FileRow
		if err := rows.Scan(&f.ID, &f.UserID, &f.Name, &f.Kind, &f.Size, &f.RelPath, &f.SessionID, &f.CreatedAt, &f.TextLen, &f.Tags, &f.Folder); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) GetFile(userID int64, id string) (FileRow, error) {
	var f FileRow
	err := s.db.QueryRow(`SELECT id, user_id, name, kind, size, rel_path, session_id, created_at, text, IFNULL(tags,''), IFNULL(folder,'') FROM user_files WHERE id=? AND user_id=?`, id, userID).
		Scan(&f.ID, &f.UserID, &f.Name, &f.Kind, &f.Size, &f.RelPath, &f.SessionID, &f.CreatedAt, &f.Text, &f.Tags, &f.Folder)
	if err != nil {
		return f, errors.New("文件不存在")
	}
	f.TextLen = len([]rune(f.Text))
	return f, nil
}

func (s *Store) DeleteFile(userID int64, id string) error {
	_ = s.DeleteKnowledgeSource(userID, "file", id)
	_, err := s.db.Exec(`DELETE FROM user_files WHERE id=? AND user_id=?`, id, userID)
	return err
}

func (s *Store) TotalSize(userID int64) (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT IFNULL(SUM(size),0) FROM user_files WHERE user_id=?`, userID).Scan(&n)
	return n, err
}

// UpdateFileText 把抽取/识别出来的正文写回文件记录（供再次识别或对话引用）。
func (s *Store) UpdateFileText(userID int64, id, text string) error {
	_, err := s.db.Exec(`UPDATE user_files SET text=? WHERE id=? AND user_id=?`, text, id, userID)
	if err == nil {
		_ = s.IndexFile(userID, id)
	}
	return err
}

// UpdateFileMeta 更新文件的标签、目录（资料库整理）。
func (s *Store) UpdateFileMeta(userID int64, id, tags, folder string) error {
	_, err := s.db.Exec(`UPDATE user_files SET tags=?, folder=? WHERE id=? AND user_id=?`, strings.TrimSpace(tags), strings.TrimSpace(folder), id, userID)
	if err == nil {
		_ = s.IndexFile(userID, id)
	}
	return err
}

// ListOrphanFilesOlderThan 返回早于 cutoff 且未被聊天消息、知识库、试卷或记忆引用的上传文件，
// 供定期清理磁盘占用；仍被任何业务引用的文件不会进入候选。
func (s *Store) ListOrphanFilesOlderThan(cutoff int64, limit int) ([]FileRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.db.Query(`SELECT f.id, f.user_id, f.name, f.kind, f.size, f.rel_path, f.created_at
FROM user_files f
WHERE f.created_at < ?
  AND NOT EXISTS (SELECT 1 FROM message_files mf WHERE mf.file_id = f.id)
  AND NOT EXISTS (SELECT 1 FROM knowledge_chunks kc WHERE kc.user_id = f.user_id AND kc.source_type = 'file' AND kc.source_id = f.id)
  AND NOT EXISTS (SELECT 1 FROM exam_papers ep WHERE ep.user_id = f.user_id AND (ep.file_id = f.id OR ep.pages LIKE '%' || f.id || '%'))
  AND NOT EXISTS (SELECT 1 FROM memories m WHERE m.user_id = f.user_id AND COALESCE(m.source_file_id,'') = f.id)
  AND NOT EXISTS (SELECT 1 FROM memory_candidates mc WHERE mc.user_id = f.user_id AND COALESCE(mc.source_file_id,'') = f.id)
ORDER BY f.created_at ASC LIMIT ?`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FileRow{}
	for rows.Next() {
		var f FileRow
		if err := rows.Scan(&f.ID, &f.UserID, &f.Name, &f.Kind, &f.Size, &f.RelPath, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
