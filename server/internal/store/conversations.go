package store

import (
	"database/sql"
	"strings"
	"time"
	"unicode/utf8"
)

func (s *Store) migrateConversations() error {
	_, _ = s.db.Exec(`ALTER TABLE sessions ADD COLUMN archived INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.Exec(`ALTER TABLE sessions ADD COLUMN tags TEXT NOT NULL DEFAULT ''`)
	_, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_messages_session ON messages(session_id, id);`)
	return err
}

// NormTags 把用户输入整理成逗号分隔的标签（最多 6 个，每个 12 字内，去重）。
func NormTags(raw string) string {
	raw = strings.ReplaceAll(raw, "，", ",")
	raw = strings.ReplaceAll(raw, "、", ",")
	raw = strings.ReplaceAll(raw, " ", ",")
	seen := map[string]bool{}
	out := []string{}
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if utf8.RuneCountInString(p) > 12 {
			p = string([]rune(p)[:12])
		}
		k := strings.ToLower(p)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
		if len(out) >= 6 {
			break
		}
	}
	return strings.Join(out, ",")
}

func (s *Store) SetSessionArchived(userID int64, id string, archived bool) error {
	v := 0
	if archived {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE sessions SET archived=?, updated_at=? WHERE id=? AND user_id=?`, v, time.Now().Unix(), id, userID)
	return err
}

func (s *Store) SetSessionTags(userID int64, id, tags string) error {
	_, err := s.db.Exec(`UPDATE sessions SET tags=? WHERE id=? AND user_id=?`, NormTags(tags), id, userID)
	return err
}

// ListSessionsFiltered 支持关键词、标签、归档状态过滤。
// archived: ""=全部, "0"=只看未归档, "1"=只看已归档。
func (s *Store) ListSessionsFiltered(userID int64, q, tag, archived string, limit int) ([]Session, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	where := []string{"s.user_id=?"}
	args := []any{userID}
	if kw := strings.TrimSpace(q); kw != "" {
		like := "%" + kw + "%"
		where = append(where, `(s.title LIKE ? OR EXISTS (SELECT 1 FROM messages m WHERE m.session_id=s.id AND m.content LIKE ?))`)
		args = append(args, like, like)
	}
	if tg := strings.TrimSpace(tag); tg != "" {
		where = append(where, `(',' || s.tags || ',') LIKE ?`)
		args = append(args, "%,"+strings.ToLower(tg)+",%")
		// tags 存原始大小写，配合 lower 比较
		where[len(where)-1] = `(',' || lower(s.tags) || ',') LIKE ?`
	}
	if archived == "0" || archived == "1" {
		where = append(where, "s.archived=?")
		if archived == "1" {
			args = append(args, 1)
		} else {
			args = append(args, 0)
		}
	}
	args = append(args, limit)
	rows, err := s.db.Query(`SELECT s.id, s.user_id, s.title, s.model_id, s.pinned, s.archived, s.tags, s.created_at, s.updated_at, CASE WHEN EXISTS (SELECT 1 FROM agent_tasks t WHERE t.session_id=s.id) THEN 'agent' ELSE 'chat' END AS kind FROM sessions s WHERE `+strings.Join(where, " AND ")+` ORDER BY s.pinned DESC, s.updated_at DESC, s.created_at DESC, s.rowid DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var x Session
		var pin, arch int
		if err := rows.Scan(&x.ID, &x.UserID, &x.Title, &x.ModelID, &pin, &arch, &x.Tags, &x.CreatedAt, &x.UpdatedAt, &x.Kind); err != nil {
			return nil, err
		}
		x.Pinned = pin != 0
		x.Archived = arch != 0
		out = append(out, x)
	}
	return out, rows.Err()
}

// BranchSession 把会话从开头到 upToMessageID（含）复制成一个新会话，原会话保持不变。
func (s *Store) BranchSession(userID int64, id string, upToMessageID int64) (Session, error) {
	orig, err := s.GetSession(userID, id)
	if err != nil {
		return Session{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	title := orig.Title
	if title == "" {
		title = "新对话"
	}
	rt := []rune(title)
	if len(rt) > 48 {
		rt = rt[:48]
	}
	title = string(rt) + " · 分支"
	ns := Session{ID: NewID(), UserID: userID, Title: title, ModelID: orig.ModelID, Tags: orig.Tags, CreatedAt: now, UpdatedAt: now}
	if _, err := tx.Exec(`INSERT INTO sessions(id, user_id, title, model_id, tags, created_at, updated_at) VALUES(?,?,?,?,?,?,?)`,
		ns.ID, ns.UserID, ns.Title, ns.ModelID, ns.Tags, ns.CreatedAt, ns.UpdatedAt); err != nil {
		return Session{}, err
	}
	q := `SELECT role, content, model, created_at FROM messages WHERE session_id=?`
	args := []any{id}
	if upToMessageID > 0 {
		q += ` AND id<=?`
		args = append(args, upToMessageID)
	}
	q += ` ORDER BY id`
	rows, err := tx.Query(q, args...)
	if err != nil {
		return Session{}, err
	}
	type row struct {
		role, content, model string
		at                   int64
	}
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.role, &r.content, &r.model, &r.at); err != nil {
			rows.Close()
			return Session{}, err
		}
		list = append(list, r)
	}
	rows.Close()
	for _, r := range list {
		if _, err := tx.Exec(`INSERT INTO messages(session_id, role, content, model, created_at) VALUES(?,?,?,?,?)`, ns.ID, r.role, r.content, r.model, r.at); err != nil {
			return Session{}, err
		}
	}
	if len(list) > 0 {
		// 新分支按原时间顺序排在列表前面
		_, _ = tx.Exec(`UPDATE sessions SET updated_at=? WHERE id=?`, now, ns.ID)
	}
	if err := tx.Commit(); err != nil {
		return Session{}, err
	}
	return ns, nil
}

// MessageHit 是历史消息全文搜索命中的一条结果。
type MessageHit struct {
	SessionID    string `json:"session_id"`
	SessionTitle string `json:"session_title"`
	MessageID    int64  `json:"message_id"`
	Role         string `json:"role"`
	Snippet      string `json:"snippet"`
	CreatedAt    int64  `json:"created_at"`
}

func (s *Store) SearchMessages(userID int64, q string, limit int) ([]MessageHit, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return []MessageHit{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	like := "%" + q + "%"
	rows, err := s.db.Query(`SELECT m.session_id, s.title, m.id, m.role, m.content, m.created_at
		FROM messages m JOIN sessions s ON s.id=m.session_id
		WHERE s.user_id=? AND m.content LIKE ? ORDER BY m.id DESC LIMIT ?`, userID, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lowerQ := strings.ToLower(q)
	out := []MessageHit{}
	for rows.Next() {
		var h MessageHit
		var content string
		if err := rows.Scan(&h.SessionID, &h.SessionTitle, &h.MessageID, &h.Role, &content, &h.CreatedAt); err != nil {
			return nil, err
		}
		h.Snippet = snippetAround(content, lowerQ, 70)
		out = append(out, h)
	}
	return out, rows.Err()
}

func snippetAround(content, lowerQ string, width int) string {
	content = strings.ReplaceAll(strings.ReplaceAll(content, "\n", " "), "\r", " ")
	rc := []rune(content)
	if len(rc) <= width*2 {
		return content
	}
	idx := strings.Index(strings.ToLower(content), lowerQ)
	pos := 0
	if idx > 0 {
		pos = utf8.RuneCountInString(content[:idx])
	}
	start := pos - width/2
	if start < 0 {
		start = 0
	}
	end := start + width*2
	if end > len(rc) {
		end = len(rc)
		start = end - width*2
		if start < 0 {
			start = 0
		}
	}
	s := string(rc[start:end])
	if start > 0 {
		s = "…" + s
	}
	if end < len(rc) {
		s += "…"
	}
	return s
}

var _ = sql.ErrNoRows
