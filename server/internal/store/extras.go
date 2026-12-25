package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

type MessageVersion struct {
	ID        int64  `json:"id"`
	Content   string `json:"content"`
	Model     string `json:"model"`
	CreatedAt int64  `json:"created_at"`
	Active    bool   `json:"active,omitempty"`
}

func (s *Store) migrateExtras() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS message_versions(
  id INTEGER PRIMARY KEY AUTOINCREMENT, message_id INTEGER NOT NULL, session_id TEXT NOT NULL,
  content TEXT NOT NULL, model TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_msgver_msg ON message_versions(message_id, id);`,
		`CREATE TABLE IF NOT EXISTS notes(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, title TEXT NOT NULL DEFAULT '', content TEXT NOT NULL,
  session_id TEXT NOT NULL DEFAULT '', message_id INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_notes_user ON notes(user_id, updated_at DESC);`,
		`CREATE TABLE IF NOT EXISTS ai_job_runs(
  id INTEGER PRIMARY KEY AUTOINCREMENT, job_id INTEGER NOT NULL, user_id INTEGER NOT NULL,
  status TEXT NOT NULL, result TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
  trigger TEXT NOT NULL DEFAULT 'schedule', duration_ms INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_aijobruns_job ON ai_job_runs(job_id, id DESC);`,
		`CREATE TABLE IF NOT EXISTS message_files(
  message_id INTEGER NOT NULL, file_id TEXT NOT NULL, PRIMARY KEY(message_id, file_id));
CREATE INDEX IF NOT EXISTS idx_msgfiles_msg ON message_files(message_id);`,
		`CREATE TABLE IF NOT EXISTS message_votes(
  message_id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL, vote INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_msgvotes_user ON message_votes(user_id, updated_at DESC);`,
		`CREATE TABLE IF NOT EXISTS pending_tool_actions(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, session_id TEXT NOT NULL DEFAULT '',
  tool TEXT NOT NULL, args TEXT NOT NULL DEFAULT '{}', summary TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending', created_at INTEGER NOT NULL);`,
	}
	for _, st := range stmts {
		if _, err := s.db.Exec(st); err != nil {
			return err
		}
	}
	for _, q := range []string{
		`ALTER TABLE message_versions ADD COLUMN active INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE user_files ADD COLUMN tags TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE user_files ADD COLUMN folder TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE memories ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE users ADD COLUMN privacy_mode INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE ai_jobs ADD COLUMN last_status TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE ai_jobs ADD COLUMN last_error TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE watches ADD COLUMN keyword TEXT NOT NULL DEFAULT ''`,
	} {
		_, _ = s.db.Exec(q)
	}
	return nil
}

func (s *Store) LinkMessageFile(msgID int64, fileID string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO message_files(message_id, file_id) VALUES(?,?)`, msgID, fileID)
	return err
}

func (s *Store) MessageAttachments(msgID int64) ([]MessageAttachment, error) {
	rows, err := s.db.Query(`SELECT f.id, f.name, f.kind FROM message_files mf JOIN user_files f ON f.id=mf.file_id WHERE mf.message_id=? ORDER BY f.created_at`, msgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MessageAttachment
	for rows.Next() {
		var a MessageAttachment
		if err := rows.Scan(&a.ID, &a.Name, &a.Kind); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetMessageVote 保存用户对某条助手回答的赞/踩（vote=0 表示取消），只允许操作自己的消息。
func (s *Store) SetMessageVote(userID, msgID int64, vote int) error {
	if vote > 1 {
		vote = 1
	}
	if vote < -1 {
		vote = -1
	}
	m, _, err := s.MessageOwner(userID, msgID)
	if err != nil {
		return err
	}
	if m.Role != "assistant" {
		return errors.New("只能评价助手回答")
	}
	if vote == 0 {
		_, err = s.db.Exec(`DELETE FROM message_votes WHERE message_id=? AND user_id=?`, msgID, userID)
		return err
	}
	_, err = s.db.Exec(`INSERT INTO message_votes(message_id, user_id, vote, updated_at) VALUES(?,?,?,?)
		ON CONFLICT(message_id) DO UPDATE SET vote=excluded.vote, updated_at=excluded.updated_at WHERE message_votes.user_id=excluded.user_id`,
		msgID, userID, vote, time.Now().Unix())
	return err
}

func (s *Store) MessageOwner(userID, msgID int64) (Message, Session, error) {
	var m Message
	var sess Session
	err := s.db.QueryRow(`SELECT m.id, m.session_id, m.role, m.content, m.model, m.created_at, s.id, s.user_id, s.title, s.model_id, s.created_at, s.updated_at
		FROM messages m JOIN sessions s ON s.id=m.session_id WHERE m.id=? AND s.user_id=?`, msgID, userID).
		Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &m.Model, &m.CreatedAt, &sess.ID, &sess.UserID, &sess.Title, &sess.ModelID, &sess.CreatedAt, &sess.UpdatedAt)
	if err != nil {
		return m, sess, errors.New("消息不存在")
	}
	return m, sess, nil
}

func (s *Store) MessagesBefore(sessionID string, msgID int64) ([]Message, error) {
	rows, err := s.db.Query(`SELECT id, session_id, role, content, model, created_at FROM messages WHERE session_id=? AND id<? ORDER BY id`, sessionID, msgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &m.Model, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) AddMessageVersion(m Message) error {
	_, err := s.db.Exec(`INSERT INTO message_versions(message_id, session_id, content, model, created_at) VALUES(?,?,?,?,?)`,
		m.ID, m.SessionID, m.Content, m.Model, m.CreatedAt)
	return err
}

// EnsureActiveVersion 确保当前正文在 message_versions 里有一条 active 版本，便于按固定顺序展示与切换。
func (s *Store) EnsureActiveVersion(m Message) error {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM message_versions WHERE message_id=? AND active=1 LIMIT 1`, m.ID).Scan(&id)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO message_versions(message_id, session_id, content, model, created_at, active) VALUES(?,?,?,?,?,1)`,
		m.ID, m.SessionID, m.Content, m.Model, time.Now().Unix())
	return err
}

// SaveActiveVersion 把新回答设为当前版本，旧版本保留为非 active 历史版本。
func (s *Store) SaveActiveVersion(msgID int64, content, model string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE message_versions SET active=0 WHERE message_id=?`, msgID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO message_versions(message_id, session_id, content, model, created_at, active)
		SELECT id, session_id, ?, ?, ?, 1 FROM messages WHERE id=?`, content, model, time.Now().Unix(), msgID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListMessageVersions(msgID int64) ([]MessageVersion, error) {
	rows, err := s.db.Query(`SELECT id, content, model, created_at, active FROM message_versions WHERE message_id=? ORDER BY created_at ASC, id ASC`, msgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MessageVersion{}
	for rows.Next() {
		var v MessageVersion
		var active int
		if err := rows.Scan(&v.ID, &v.Content, &v.Model, &v.CreatedAt, &active); err != nil {
			return nil, err
		}
		v.Active = active != 0
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) CountMessageVersions(msgID int64) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM message_versions WHERE message_id=? AND active=0`, msgID).Scan(&n)
	return n
}

// FillVersionPosition 计算消息当前是第几版 / 共几版（旧数据没有 active 行时当前版本按最后一版算）。
func (s *Store) FillVersionPosition(m *Message) {
	if m.Versions <= 0 {
		return
	}
	rows, err := s.db.Query(`SELECT active FROM message_versions WHERE message_id=? ORDER BY created_at ASC, id ASC`, m.ID)
	if err != nil {
		return
	}
	defer rows.Close()
	total, idx := 0, 0
	for rows.Next() {
		var active int
		if err := rows.Scan(&active); err != nil {
			return
		}
		total++
		if active != 0 {
			idx = total
		}
	}
	if idx == 0 {
		total++
		idx = total
	}
	m.VersionTotal = total
	m.VersionIndex = idx
}

// SwitchMessageVersion 直接切到指定的历史版本（版本集合和顺序保持不变）。
func (s *Store) SwitchMessageVersion(userID, msgID, verID int64) (Message, error) {
	m, _, err := s.MessageOwner(userID, msgID)
	if err != nil {
		return m, err
	}
	if err := s.EnsureActiveVersion(m); err != nil {
		return m, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return m, err
	}
	defer tx.Rollback()
	var content, model string
	if err := tx.QueryRow(`SELECT content, model FROM message_versions WHERE id=? AND message_id=?`, verID, msgID).Scan(&content, &model); err != nil {
		return m, errors.New("版本不存在")
	}
	if _, err := tx.Exec(`UPDATE message_versions SET active=0 WHERE message_id=?`, msgID); err != nil {
		return m, err
	}
	if _, err := tx.Exec(`UPDATE message_versions SET active=1 WHERE id=?`, verID); err != nil {
		return m, err
	}
	if _, err := tx.Exec(`UPDATE messages SET content=?, model=? WHERE id=?`, content, model, msgID); err != nil {
		return m, err
	}
	if err := tx.Commit(); err != nil {
		return m, err
	}
	m.Content, m.Model = content, model
	m.Versions = s.CountMessageVersions(msgID)
	s.FillVersionPosition(&m)
	return m, nil
}

func (s *Store) ReplaceAssistantMessage(userID, msgID int64, content, model string) error {
	_, _, err := s.MessageOwner(userID, msgID)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE messages SET content=?, model=? WHERE id=?`, content, model, msgID)
	return err
}

func (s *Store) DeleteSessions(userID int64, ids []string) (int, error) {
	n := 0
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, err := s.db.Exec(`DELETE FROM messages WHERE session_id=? AND session_id IN (SELECT id FROM sessions WHERE id=? AND user_id=?)`, id, id, userID); err != nil {
			return n, err
		}
		if _, err := s.db.Exec(`DELETE FROM message_versions WHERE session_id=?`, id); err != nil {
			return n, err
		}
		res, err := s.db.Exec(`DELETE FROM sessions WHERE id=? AND user_id=?`, id, userID)
		if err != nil {
			return n, err
		}
		if k, _ := res.RowsAffected(); k > 0 {
			n += int(k)
		}
	}
	return n, nil
}

func (s *Store) SearchFilesByName(userID int64, q string, limit int) ([]FileRow, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	like := "%" + strings.TrimSpace(q) + "%"
	rows, err := s.db.Query(`SELECT id, user_id, name, kind, size, rel_path, session_id, created_at, IFNULL(tags,''), IFNULL(folder,''), length(text)
		FROM user_files WHERE user_id=? AND (name LIKE ? OR IFNULL(tags,'') LIKE ? OR IFNULL(folder,'') LIKE ?) ORDER BY created_at DESC LIMIT ?`, userID, like, like, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FileRow{}
	for rows.Next() {
		var f FileRow
		if err := rows.Scan(&f.ID, &f.UserID, &f.Name, &f.Kind, &f.Size, &f.RelPath, &f.SessionID, &f.CreatedAt, &f.Tags, &f.Folder, &f.TextLen); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

var _ = sql.ErrNoRows

// ---------- 笔记 ----------
type Note struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"-"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	SessionID string `json:"session_id,omitempty"`
	MessageID int64  `json:"message_id,omitempty"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

func (s *Store) AddNote(userID int64, title, content, sessionID string, messageID int64) (Note, error) {
	now := time.Now().Unix()
	if strings.TrimSpace(title) == "" {
		title = "未命名笔记"
	}
	res, err := s.db.Exec(`INSERT INTO notes(user_id, title, content, session_id, message_id, created_at, updated_at) VALUES(?,?,?,?,?,?,?)`, userID, title, content, sessionID, messageID, now, now)
	if err != nil {
		return Note{}, err
	}
	id, _ := res.LastInsertId()
	n := Note{ID: id, UserID: userID, Title: title, Content: content, SessionID: sessionID, MessageID: messageID, CreatedAt: now, UpdatedAt: now}
	_ = s.IndexNote(userID, id)
	return n, nil
}

func (s *Store) ListNotes(userID int64) ([]Note, error) {
	rows, err := s.db.Query(`SELECT id, user_id, title, content, session_id, message_id, created_at, updated_at FROM notes WHERE user_id=? ORDER BY updated_at DESC, id DESC LIMIT 200`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Note{}
	for rows.Next() {
		var n Note
		if err := rows.Scan(&n.ID, &n.UserID, &n.Title, &n.Content, &n.SessionID, &n.MessageID, &n.CreatedAt, &n.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) GetNote(userID, id int64) (Note, error) {
	var n Note
	err := s.db.QueryRow(`SELECT id, user_id, title, content, session_id, message_id, created_at, updated_at FROM notes WHERE id=? AND user_id=?`, id, userID).
		Scan(&n.ID, &n.UserID, &n.Title, &n.Content, &n.SessionID, &n.MessageID, &n.CreatedAt, &n.UpdatedAt)
	if err != nil {
		return n, errors.New("笔记不存在")
	}
	return n, nil
}

func (s *Store) UpdateNote(userID, id int64, title, content string) (Note, error) {
	if _, err := s.GetNote(userID, id); err != nil {
		return Note{}, err
	}
	if strings.TrimSpace(title) == "" {
		title = "未命名笔记"
	}
	_, err := s.db.Exec(`UPDATE notes SET title=?, content=?, updated_at=? WHERE id=? AND user_id=?`, title, content, time.Now().Unix(), id, userID)
	if err != nil {
		return Note{}, err
	}
	_ = s.IndexNote(userID, id)
	return s.GetNote(userID, id)
}

func (s *Store) DeleteNote(userID, id int64) error {
	_ = s.DeleteKnowledgeSource(userID, "note", idIntString(id))
	_, err := s.db.Exec(`DELETE FROM notes WHERE id=? AND user_id=?`, id, userID)
	return err
}

// ---------- AI 任务运行历史 ----------
type AIJobRun struct {
	ID         int64  `json:"id"`
	JobID      int64  `json:"job_id"`
	Status     string `json:"status"`
	Result     string `json:"result"`
	Error      string `json:"error"`
	Trigger    string `json:"trigger"`
	DurationMs int64  `json:"duration_ms"`
	CreatedAt  int64  `json:"created_at"`
}

func (s *Store) AddAIJobRun(jobID, userID int64, status, result, errText, trigger string, durationMs int64) error {
	_, err := s.db.Exec(`INSERT INTO ai_job_runs(job_id, user_id, status, result, error, trigger, duration_ms, created_at) VALUES(?,?,?,?,?,?,?,?)`,
		jobID, userID, status, result, errText, trigger, durationMs, time.Now().Unix())
	return err
}

func (s *Store) ListAIJobRuns(userID, jobID int64, limit int) ([]AIJobRun, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT id, job_id, status, result, error, trigger, duration_ms, created_at FROM ai_job_runs WHERE user_id=? AND job_id=? ORDER BY id DESC LIMIT ?`, userID, jobID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AIJobRun{}
	for rows.Next() {
		var r AIJobRun
		if err := rows.Scan(&r.ID, &r.JobID, &r.Status, &r.Result, &r.Error, &r.Trigger, &r.DurationMs, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) RetryAIJob(id int64, at int64) error {
	_, err := s.db.Exec(`UPDATE ai_jobs SET next_at=?, last_status='retrying' WHERE id=?`, at, id)
	return err
}

// ---------- 待确认的写操作 ----------
type PendingToolAction struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"-"`
	SessionID string `json:"session_id"`
	Tool      string `json:"tool"`
	Args      string `json:"args"`
	Summary   string `json:"summary"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
}

func (s *Store) AddPendingAction(userID int64, sessionID, tool, args, summary string) (PendingToolAction, error) {
	now := time.Now().Unix()
	res, err := s.db.Exec(`INSERT INTO pending_tool_actions(user_id, session_id, tool, args, summary, status, created_at) VALUES(?,?,?,?,?,?,?)`, userID, sessionID, tool, args, summary, "pending", now)
	if err != nil {
		return PendingToolAction{}, err
	}
	id, _ := res.LastInsertId()
	return PendingToolAction{ID: id, UserID: userID, SessionID: sessionID, Tool: tool, Args: args, Summary: summary, Status: "pending", CreatedAt: now}, nil
}

func (s *Store) GetPendingAction(userID, id int64) (PendingToolAction, error) {
	var p PendingToolAction
	err := s.db.QueryRow(`SELECT id, user_id, session_id, tool, args, summary, status, created_at FROM pending_tool_actions WHERE id=? AND user_id=?`, id, userID).
		Scan(&p.ID, &p.UserID, &p.SessionID, &p.Tool, &p.Args, &p.Summary, &p.Status, &p.CreatedAt)
	if err != nil {
		return p, errors.New("待确认操作不存在")
	}
	return p, nil
}

func (s *Store) SetPendingActionStatus(id int64, status string) error {
	_, err := s.db.Exec(`UPDATE pending_tool_actions SET status=? WHERE id=?`, status, id)
	return err
}

// ---------- 每日汇总 ----------
func (s *Store) DigestUsers() []int64 {
	rows, err := s.db.Query(`SELECT user_id FROM user_prefs WHERE key='daily_digest' AND value='1'`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

func (s *Store) RemindersToday(userID, start, end int64) ([]Reminder, error) {
	rows, err := s.db.Query(`SELECT id, user_id, text, due_at, repeat, fired, created_at, email FROM reminders WHERE user_id=? AND due_at>=? AND due_at<? ORDER BY due_at`, userID, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Reminder{}
	for rows.Next() {
		var r Reminder
		var em int
		if err := rows.Scan(&r.ID, &r.UserID, &r.Text, &r.DueAt, &r.Repeat, &r.Fired, &r.CreatedAt, &em); err != nil {
			return nil, err
		}
		if r.Repeat == "none" && r.Fired {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

func (s *Store) AIJobRunsToday(userID, start int64) ([]AIJobRun, error) {
	rows, err := s.db.Query(`SELECT id, job_id, status, result, error, trigger, duration_ms, created_at FROM ai_job_runs WHERE user_id=? AND created_at>=? ORDER BY id DESC LIMIT 10`, userID, start)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AIJobRun{}
	for rows.Next() {
		var r AIJobRun
		if err := rows.Scan(&r.ID, &r.JobID, &r.Status, &r.Result, &r.Error, &r.Trigger, &r.DurationMs, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
