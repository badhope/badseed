package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct{ db *sql.DB }

type User struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Tier  string `json:"tier"`
}

type Session struct {
	ID        string `json:"id"`
	UserID    int64  `json:"user_id"`
	Title     string `json:"title"`
	ModelID   string `json:"model_id"`
	Pinned    bool   `json:"pinned"`
	Archived  bool   `json:"archived"`
	Tags      string `json:"tags"`
	Kind      string `json:"kind,omitempty"`       // chat=普通对话，agent=工作区智能体任务线程
	ProjectID string `json:"project_id,omitempty"` // 所属工作组（项目），空字符串表示未分组
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

type MessageAttachment struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type Message struct {
	ID           int64               `json:"id"`
	SessionID    string              `json:"session_id"`
	Role         string              `json:"role"`
	Content      string              `json:"content"`
	Model        string              `json:"model,omitempty"`
	CreatedAt    int64               `json:"created_at"`
	Versions     int                 `json:"versions,omitempty"`
	VersionIndex int                 `json:"version_index,omitempty"`
	VersionTotal int                 `json:"version_total,omitempty"`
	Vote         int                 `json:"vote,omitempty"`
	Attachments  []MessageAttachment `json:"attachments,omitempty"`
	Sources      []SourceRef         `json:"sources,omitempty"`
}

// SourceRef 是联网搜索引用在消息里的持久化快照，刷新后仍能对照 [1][2] 查看原文。
type SourceRef struct {
	Index   int    `json:"index"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
}

type Memory struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Kind      string `json:"kind"` // long | temp
	Text      string `json:"text"`
	Source    string `json:"source"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	UpdatedAt int64  `json:"updated_at,omitempty"`
}

func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.Join(dataDir, "badseed.db") + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// WAL 模式下读可并发、写由 busy_timeout 排队；保留少量连接避免长查询把其他请求全堵住
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(0)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	if err := s.migrateM1(); err != nil {
		return nil, err
	}
	if err := s.migrateFiles(); err != nil {
		return nil, err
	}
	if err := s.migrateShare(); err != nil {
		return nil, err
	}
	if err := s.migrateReminders(); err != nil {
		return nil, err
	}
	if err := s.migrateWatches(); err != nil {
		return nil, err
	}
	if err := s.migrateMagic(); err != nil {
		return nil, err
	}
	if err := s.migrateUserModels(); err != nil {
		return nil, err
	}
	if err := s.migrateCodeSearch(); err != nil {
		return nil, err
	}
	if err := s.migrateAssistants(); err != nil {
		return nil, err
	}
	if err := s.migrateAudit(); err != nil {
		return nil, err
	}
	if err := s.migrateMemCand(); err != nil {
		return nil, err
	}
	if err := s.migrateAIJobs(); err != nil {
		return nil, err
	}
	if err := s.migrateServices(); err != nil {
		return nil, err
	}
	if err := s.migrateConversations(); err != nil {
		return nil, err
	}
	if err := s.migrateSite(); err != nil {
		return nil, err
	}
	if err := s.migratePay(); err != nil {
		return nil, err
	}
	if err := s.migrateExtras(); err != nil {
		return nil, err
	}
	if err := s.migrateAgent(); err != nil {
		return nil, err
	}
	if err := s.migrateWorkflows(); err != nil {
		return nil, err
	}
	if err := s.migrateTokens(); err != nil {
		return nil, err
	}
	if err := s.migrateExam(); err != nil {
		return nil, err
	}
	if err := s.migrateIndexes(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS users(
  id INTEGER PRIMARY KEY AUTOINCREMENT, email TEXT UNIQUE NOT NULL, tier TEXT NOT NULL DEFAULT 'free',
  created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS auth_codes(
  email TEXT PRIMARY KEY, code TEXT NOT NULL, expires_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS sessions(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, title TEXT NOT NULL DEFAULT '', model_id TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id, updated_at DESC);
CREATE TABLE IF NOT EXISTS messages(
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL, role TEXT NOT NULL, content TEXT NOT NULL,
  model TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_messages_session ON messages(session_id, id);
CREATE TABLE IF NOT EXISTS memories(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, kind TEXT NOT NULL, text TEXT NOT NULL,
  source TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS memory_docs(user_id INTEGER PRIMARY KEY, doc TEXT NOT NULL DEFAULT '', updated_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS usage_daily(user_id INTEGER NOT NULL, day TEXT NOT NULL, count INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(user_id, day));
`)
	_, _ = s.db.Exec(`ALTER TABLE sessions ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.Exec(`ALTER TABLE users ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.Exec(`ALTER TABLE users ADD COLUMN password_hash TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE users ADD COLUMN password_updated_at INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.Exec(`ALTER TABLE sessions ADD COLUMN summary TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE sessions ADD COLUMN summary_upto INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.Exec(`ALTER TABLE sessions ADD COLUMN project_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`CREATE TABLE IF NOT EXISTS projects(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, name TEXT NOT NULL,
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_projects_user ON projects(user_id, created_at);`)
	_, _ = s.db.Exec(`ALTER TABLE projects ADD COLUMN dir TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE messages ADD COLUMN sources TEXT NOT NULL DEFAULT ''`)
	return err
}

func NewID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Store) SaveCode(email, code string, expiresAt int64) error {
	_, err := s.db.Exec(`INSERT INTO auth_codes(email, code, expires_at) VALUES(?,?,?) ON CONFLICT(email) DO UPDATE SET code=excluded.code, expires_at=excluded.expires_at`, email, code, expiresAt)
	return err
}

func (s *Store) ConsumeCode(email, code string) error {
	var stored string
	var exp int64
	err := s.db.QueryRow(`SELECT code, expires_at FROM auth_codes WHERE email=?`, email).Scan(&stored, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("no code")
	}
	if err != nil {
		return err
	}
	if time.Now().Unix() > exp {
		return errors.New("code expired")
	}
	if stored != code {
		return errors.New("code mismatch")
	}
	_, _ = s.db.Exec(`DELETE FROM auth_codes WHERE email=?`, email)
	return nil
}

func (s *Store) UpsertUser(email string) (User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if _, err := s.db.Exec(`INSERT INTO users(email, tier, created_at) VALUES(?, 'free', ?) ON CONFLICT(email) DO NOTHING`, email, time.Now().Unix()); err != nil {
		return User{}, err
	}
	u := User{}
	err := s.db.QueryRow(`SELECT id, email, tier FROM users WHERE email=?`, email).Scan(&u.ID, &u.Email, &u.Tier)
	return u, err
}

func (s *Store) CreateSession(userID int64, modelID string) (Session, error) {
	now := time.Now().Unix()
	sess := Session{ID: NewID(), UserID: userID, Title: "新对话", ModelID: modelID, CreatedAt: now, UpdatedAt: now}
	_, err := s.db.Exec(`INSERT INTO sessions(id, user_id, title, model_id, created_at, updated_at) VALUES(?,?,?,?,?,?)`,
		sess.ID, sess.UserID, sess.Title, sess.ModelID, sess.CreatedAt, sess.UpdatedAt)
	return sess, err
}

func (s *Store) ListSessions(userID int64, q string, limit int) ([]Session, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	var rows *sql.Rows
	var err error
	if strings.TrimSpace(q) == "" {
		rows, err = s.db.Query(`SELECT id, user_id, title, model_id, pinned, created_at, updated_at FROM sessions WHERE user_id=? ORDER BY pinned DESC, updated_at DESC LIMIT ?`, userID, limit)
	} else {
		like := "%" + strings.TrimSpace(q) + "%"
		// 标题命中或内容命中
		rows, err = s.db.Query(`SELECT DISTINCT s.id, s.user_id, s.title, s.model_id, s.pinned, s.created_at, s.updated_at FROM sessions s
			LEFT JOIN messages m ON m.session_id = s.id
			WHERE s.user_id=? AND (s.title LIKE ? OR m.content LIKE ?) ORDER BY s.pinned DESC, s.updated_at DESC LIMIT ?`, userID, like, like, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var x Session
		var pin int
		if err := rows.Scan(&x.ID, &x.UserID, &x.Title, &x.ModelID, &pin, &x.CreatedAt, &x.UpdatedAt); err != nil {
			return nil, err
		}
		x.Pinned = pin != 0
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) GetSession(userID int64, id string) (Session, error) {
	var x Session
	var pin int
	var arch int
	err := s.db.QueryRow(`SELECT id, user_id, title, model_id, pinned, archived, tags, COALESCE(project_id,''), created_at, updated_at FROM sessions WHERE id=? AND user_id=?`, id, userID).
		Scan(&x.ID, &x.UserID, &x.Title, &x.ModelID, &pin, &arch, &x.Tags, &x.ProjectID, &x.CreatedAt, &x.UpdatedAt)
	x.Pinned = pin != 0
	x.Archived = arch != 0
	return x, err
}

func (s *Store) SetSessionModel(userID int64, id, modelID string) error {
	_, err := s.db.Exec(`UPDATE sessions SET model_id=?, updated_at=? WHERE id=? AND user_id=?`, modelID, time.Now().Unix(), id, userID)
	return err
}

func (s *Store) SetSessionPinned(userID int64, id string, pinned bool) error {
	v := 0
	if pinned {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE sessions SET pinned=? WHERE id=? AND user_id=?`, v, id, userID)
	return err
}

func (s *Store) RenameSession(userID int64, id, title string) error {
	_, err := s.db.Exec(`UPDATE sessions SET title=?, updated_at=? WHERE id=? AND user_id=?`, title, time.Now().Unix(), id, userID)
	return err
}

// TruncateMessages 删除某个会话里从 fromID（含）开始往后的所有消息，用于「编辑并重发」。
func (s *Store) TruncateMessages(sessionID string, fromID int64) error {
	_, err := s.db.Exec(`DELETE FROM messages WHERE session_id=? AND id>=?`, sessionID, fromID)
	return err
}

func (s *Store) DeleteSession(userID int64, id string) error {
	if _, err := s.db.Exec(`DELETE FROM messages WHERE session_id=?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM sessions WHERE id=? AND user_id=?`, id, userID)
	return err
}

func (s *Store) AddMessage(sessionID, role, content, model string) (Message, error) {
	now := time.Now().Unix()
	res, err := s.db.Exec(`INSERT INTO messages(session_id, role, content, model, created_at) VALUES(?,?,?,?,?)`, sessionID, role, content, model, now)
	if err != nil {
		return Message{}, err
	}
	id, _ := res.LastInsertId()
	_, _ = s.db.Exec(`UPDATE sessions SET updated_at=? WHERE id=?`, now, sessionID)
	return Message{ID: id, SessionID: sessionID, Role: role, Content: content, Model: model, CreatedAt: now}, nil
}

// SetMessageSources 保存本次回答引用的网页来源，供刷新或重新打开会话时还原文档列表。
func (s *Store) SetMessageSources(messageID int64, raw string) error {
	_, err := s.db.Exec(`UPDATE messages SET sources=? WHERE id=?`, raw, messageID)
	return err
}

func (s *Store) ListMessages(userID int64, sessionID string) ([]Message, error) {
	if _, err := s.GetSession(userID, sessionID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, session_id, role, content, model, created_at,
		(SELECT COUNT(*) FROM message_versions v WHERE v.message_id=messages.id AND v.active=0),
		COALESCE((SELECT vote FROM message_votes mv WHERE mv.message_id=messages.id AND mv.user_id=?), 0),
		COALESCE(sources, '')
		FROM messages WHERE session_id=? ORDER BY id`, userID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		var rawSources string
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &m.Model, &m.CreatedAt, &m.Versions, &m.Vote, &rawSources); err != nil {
			return nil, err
		}
		if rawSources != "" {
			_ = json.Unmarshal([]byte(rawSources), &m.Sources)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Attachments, _ = s.MessageAttachments(out[i].ID)
		s.FillVersionPosition(&out[i])
	}
	return out, nil
}

// ---- 每日免费额度 ----

func (s *Store) UsageToday(userID int64) (int, error) {
	day := time.Now().Format("2006-01-02")
	var n int
	err := s.db.QueryRow(`SELECT count FROM usage_daily WHERE user_id=? AND day=?`, userID, day).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

func (s *Store) IncrUsage(userID int64) error {
	day := time.Now().Format("2006-01-02")
	_, err := s.db.Exec(`INSERT INTO usage_daily(user_id, day, count) VALUES(?,?,1) ON CONFLICT(user_id, day) DO UPDATE SET count=count+1`, userID, day)
	return err
}

// ---- 记忆 ----

func (s *Store) GetMemoryDoc(userID int64) (string, error) {
	var doc string
	err := s.db.QueryRow(`SELECT doc FROM memory_docs WHERE user_id=?`, userID).Scan(&doc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return doc, err
}

func (s *Store) SaveMemoryDoc(userID int64, doc string) error {
	_, err := s.db.Exec(`INSERT INTO memory_docs(user_id, doc, updated_at) VALUES(?,?,?) ON CONFLICT(user_id) DO UPDATE SET doc=excluded.doc, updated_at=excluded.updated_at`, userID, doc, time.Now().Unix())
	return err
}

func (s *Store) AddMemory(userID int64, kind, text, source string) (Memory, error) {
	if kind == "" {
		kind = "long"
	}
	now := time.Now().Unix()
	var exp int64
	if kind == "temp" {
		exp = now + 7*24*3600
	}
	res, err := s.db.Exec(`INSERT INTO memories(user_id, kind, text, source, created_at, expires_at, updated_at) VALUES(?,?,?,?,?,?,?)`, userID, kind, text, source, now, exp, now)
	if err != nil {
		return Memory{}, err
	}
	id, _ := res.LastInsertId()
	return Memory{ID: id, UserID: userID, Kind: kind, Text: text, Source: source, CreatedAt: now, ExpiresAt: exp, UpdatedAt: now}, nil
}

func (s *Store) ListMemories(userID int64) ([]Memory, error) {
	now := time.Now().Unix()
	rows, err := s.db.Query(`SELECT id, user_id, kind, text, source, created_at, expires_at, IFNULL(updated_at,0) FROM memories WHERE user_id=? AND (expires_at=0 OR expires_at>?) ORDER BY id DESC`, userID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Memory{}
	for rows.Next() {
		var m Memory
		if err := rows.Scan(&m.ID, &m.UserID, &m.Kind, &m.Text, &m.Source, &m.CreatedAt, &m.ExpiresAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) DeleteMemory(userID, id int64) error {
	_, err := s.db.Exec(`DELETE FROM memories WHERE id=? AND user_id=?`, id, userID)
	return err
}

// MemoryForPrompt 拼出注入 system prompt 的记忆段。
func (s *Store) MemoryForPrompt(userID int64) (string, error) {
	doc, err := s.GetMemoryDoc(userID)
	if err != nil {
		return "", err
	}
	ms, err := s.ListMemories(userID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if strings.TrimSpace(doc) != "" {
		b.WriteString("# 关于我\n" + strings.TrimSpace(doc) + "\n")
	}
	if len(ms) > 0 {
		b.WriteString("# 记得的事\n")
		for _, m := range ms {
			b.WriteString(fmt.Sprintf("- [%s] %s\n", m.Kind, m.Text))
		}
	}
	return b.String(), nil
}

// Close 关闭底层 SQLite 连接，服务优雅退出时刷盘并释放 WAL 锁。
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}
