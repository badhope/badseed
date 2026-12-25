package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"badseed.local/internal/textindex"
)

// KBHit 保持旧资料库检索返回结构，并扩展可引用来源（笔记等）。
type KBHit struct {
	FileID     string `json:"file_id,omitempty"`
	NoteID     int64  `json:"note_id,omitempty"`
	SourceType string `json:"source_type,omitempty"`
	SourceID   string `json:"source_id,omitempty"`
	Name       string `json:"name"`
	Snippet    string `json:"snippet"`
	Offset     int    `json:"offset"`
	Score      int    `json:"score"`
}

// KnowledgeHit 是跨资料、笔记、记忆的融合检索命中。
type KnowledgeHit struct {
	SourceType   string  `json:"source_type"` // file | note | memory
	SourceID     string  `json:"source_id"`
	FileID       string  `json:"file_id,omitempty"`
	NoteID       int64   `json:"note_id,omitempty"`
	MemoryID     int64   `json:"memory_id,omitempty"`
	Title        string  `json:"title"`
	Snippet      string  `json:"snippet"`
	Offset       int     `json:"offset"`
	Score        float64 `json:"score"`
	KeywordScore float64 `json:"keyword_score,omitempty"`
	VectorScore  float64 `json:"vector_score,omitempty"`
	Source       string  `json:"source"` // keyword | vector | hybrid
	Folder       string  `json:"folder,omitempty"`
	Tags         string  `json:"tags,omitempty"`
	ProjectID    string  `json:"project_id,omitempty"`
	MemoryKind   string  `json:"memory_kind,omitempty"`
	ChunkIndex   int     `json:"chunk_index,omitempty"`
}

type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

type KnowledgeSearchOptions struct {
	Types          []string
	Limit          int
	Mode           string // auto | keyword | hybrid
	Embedder       Embedder
	EmbeddingModel string
	ProjectID      string // 项目会话：记忆召回全局 + 当前项目；全局会话只召回全局
}

type KnowledgeSearchReport struct {
	Query            string                    `json:"query"`
	Mode             string                    `json:"mode"`
	RequestedMode    string                    `json:"requested_mode"`
	Indexed          bool                      `json:"indexed"`
	Warning          string                    `json:"warning,omitempty"`
	Results          []KnowledgeHit            `json:"results"`
	Groups           map[string][]KnowledgeHit `json:"groups"`
	TotalCandidates  int                       `json:"total_candidates"`
	TotalChunks      int                       `json:"total_chunks"`
	EmbeddedChunks   int                       `json:"embedded_chunks"`
	PendingEmbedding int                       `json:"pending_embedding"`
	DurationMs       int64                     `json:"duration_ms"`
}

type KnowledgeIndexStatus struct {
	Initialized      bool  `json:"initialized"`
	ChunkSize        int   `json:"chunk_size"`
	FilesTotal       int   `json:"files_total"`
	FilesWithText    int   `json:"files_with_text"`
	FilesIndexed     int   `json:"files_indexed"`
	FilesEmpty       int   `json:"files_empty"`
	NotesTotal       int   `json:"notes_total"`
	NotesIndexed     int   `json:"notes_indexed"`
	MemoriesTotal    int   `json:"memories_total"`
	MemoriesIndexed  int   `json:"memories_indexed"`
	Chunks           int   `json:"chunks"`
	EmbeddedChunks   int   `json:"embedded_chunks"`
	PendingEmbedding int   `json:"pending_embedding"`
	LastIndexedAt    int64 `json:"last_indexed_at"`
}

type KnowledgeEmbedReport struct {
	Embedded   int    `json:"embedded"`
	Pending    int    `json:"pending"`
	Total      int    `json:"total"`
	Batches    int    `json:"batches"`
	Model      string `json:"model"`
	DurationMs int64  `json:"duration_ms"`
}

type KnowledgeEmbeddingStats struct {
	Total    int `json:"total"`
	Embedded int `json:"embedded"`
	Pending  int `json:"pending"`
}

func idIntString(id int64) string { return strconv.FormatInt(id, 10) }

func (s *Store) migrateKnowledge() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS knowledge_meta(
  user_id INTEGER PRIMARY KEY,
  chunk_size INTEGER NOT NULL DEFAULT 480,
  initialized INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS knowledge_chunks(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  source_type TEXT NOT NULL,
  source_id TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL DEFAULT '',
  chunk_index INTEGER NOT NULL DEFAULT 0,
  char_offset INTEGER NOT NULL DEFAULT 0,
  tokens TEXT NOT NULL DEFAULT '',
  folder TEXT NOT NULL DEFAULT '',
  tags TEXT NOT NULL DEFAULT '',
  project_id TEXT NOT NULL DEFAULT '',
  memory_kind TEXT NOT NULL DEFAULT '',
  embedding BLOB,
  embedding_model TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL DEFAULT 0,
  UNIQUE(user_id, source_type, source_id, chunk_index)
);
CREATE INDEX IF NOT EXISTS idx_kc_source ON knowledge_chunks(user_id, source_type, source_id);
CREATE INDEX IF NOT EXISTS idx_kc_user_project ON knowledge_chunks(user_id, project_id);
CREATE VIRTUAL TABLE IF NOT EXISTS knowledge_fts USING fts5(tokens, meta, tokenize='unicode61');
`)
	return err
}

// splitChunks 保持旧函数名供内部兼容；返回仅正文切片。
func splitChunks(text string, size int) []string {
	chunks := chunkText(text, size)
	out := make([]string, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, c.Content)
	}
	return out
}

type textChunk struct {
	Content string
	Offset  int // rune 偏移
}

// chunkText 按约 size 个字符分块，优先在句末/换行断开，并保留每块的精确字符偏移。
func chunkText(text string, size int) []textChunk {
	if size < 200 {
		size = 480
	}
	if size > 2000 {
		size = 2000
	}
	rs := []rune(text)
	if len(rs) == 0 || strings.TrimSpace(text) == "" {
		return nil
	}
	var out []textChunk
	for start := 0; start < len(rs); {
		end := start + size
		if end >= len(rs) {
			end = len(rs)
		} else {
			cut := -1
			for i := end - 1; i > start+size*2/3; i-- {
				if rs[i] == '\n' || rs[i] == '。' || rs[i] == '！' || rs[i] == '？' || rs[i] == '.' || rs[i] == '；' || rs[i] == ';' {
					cut = i + 1
					break
				}
			}
			if cut > start {
				end = cut
			}
		}
		lead := start
		for lead < end && unicode.IsSpace(rs[lead]) {
			lead++
		}
		trail := end
		for trail > lead && unicode.IsSpace(rs[trail-1]) {
			trail--
		}
		if trail > lead {
			out = append(out, textChunk{Content: string(rs[lead:trail]), Offset: lead})
		}
		if end >= len(rs) {
			break
		}
		overlap := size / 8
		if overlap > 80 {
			overlap = 80
		}
		next := end - overlap
		if next <= start {
			next = end
		}
		start = next
	}
	return out
}

// kbTokens 保留兼容：使用共享 textindex 查询词提取。
func kbTokens(q string) []string { return textindex.QueryTokens(q) }

func (s *Store) knowledgeChunkSize(userID int64) int {
	var size int
	if err := s.db.QueryRow(`SELECT chunk_size FROM knowledge_meta WHERE user_id=?`, userID).Scan(&size); err != nil || size < 200 || size > 2000 {
		return 480
	}
	return size
}

func (s *Store) knowledgeMetaInitialized(userID int64) bool {
	var n int
	_ = s.db.QueryRow(`SELECT initialized FROM knowledge_meta WHERE user_id=?`, userID).Scan(&n)
	return n != 0
}

func deleteKnowledgeSourceTx(tx *sql.Tx, userID int64, sourceType, sourceID string) error {
	rows, err := tx.Query(`SELECT id FROM knowledge_chunks WHERE user_id=? AND source_type=? AND source_id=?`, userID, sourceType, sourceID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM knowledge_fts WHERE rowid=?`, id); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`DELETE FROM knowledge_chunks WHERE user_id=? AND source_type=? AND source_id=?`, userID, sourceType, sourceID)
	return err
}

func (s *Store) writeKnowledgeChunks(userID int64, sourceType, sourceID, title, content, folder, tags, projectID, memoryKind string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := deleteKnowledgeSourceTx(tx, userID, sourceType, sourceID); err != nil {
		_ = tx.Rollback()
		return err
	}
	chunks := chunkText(content, s.knowledgeChunkSize(userID))
	if len(chunks) == 0 {
		return tx.Commit()
	}
	insChunk, err := tx.Prepare(`INSERT INTO knowledge_chunks(user_id, source_type, source_id, title, content, chunk_index, char_offset, tokens, folder, tags, project_id, memory_kind, updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer insChunk.Close()
	insFTS, err := tx.Prepare(`INSERT INTO knowledge_fts(rowid, tokens, meta) VALUES(?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer insFTS.Close()
	metaTokens := textindex.JoinTokens(textindex.Tokenize(strings.Join([]string{title, folder, tags, memoryKind}, " ")))
	now := time.Now().Unix()
	for i, c := range chunks {
		tokens := textindex.JoinTokens(textindex.Tokenize(c.Content))
		if tokens == "" {
			tokens = strings.ToLower(c.Content)
		}
		res, err := insChunk.Exec(userID, sourceType, sourceID, title, c.Content, i, c.Offset, tokens, strings.TrimSpace(folder), strings.TrimSpace(tags), strings.TrimSpace(projectID), memoryKind, now)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		id, _ := res.LastInsertId()
		if _, err := insFTS.Exec(id, tokens, metaTokens); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// IndexFile 让单个文件正文进入知识索引。
func (s *Store) IndexFile(userID int64, fileID string) error {
	f, err := s.GetFile(userID, fileID)
	if err != nil {
		return s.DeleteKnowledgeSource(userID, "file", fileID)
	}
	return s.writeKnowledgeChunks(userID, "file", f.ID, f.Name, f.Text, f.Folder, f.Tags, "", "")
}

// IndexNote 让单条笔记进入知识索引。
func (s *Store) IndexNote(userID, noteID int64) error {
	n, err := s.GetNote(userID, noteID)
	if err != nil {
		return s.DeleteKnowledgeSource(userID, "note", idIntString(noteID))
	}
	return s.writeKnowledgeChunks(userID, "note", idIntString(n.ID), n.Title, n.Content, "", "", "", "")
}

// IndexMemory 让活跃记忆进入知识索引；归档/回收站/过期记忆自动移除。
func (s *Store) IndexMemory(userID, memoryID int64) error {
	m, err := s.GetMemory(userID, memoryID)
	if err != nil || m.Status != "active" || (m.ExpiresAt > 0 && m.ExpiresAt <= time.Now().Unix()) {
		return s.DeleteKnowledgeSource(userID, "memory", idIntString(memoryID))
	}
	kindLabel := "长期记忆"
	if m.Kind == "temp" {
		kindLabel = "临时记忆"
	}
	title := kindLabel
	if m.ProjectID != "" {
		title += " · 项目"
	}
	return s.writeKnowledgeChunks(userID, "memory", idIntString(m.ID), title, m.Text, "", "", m.ProjectID, m.Kind)
}

func (s *Store) DeleteKnowledgeSource(userID int64, sourceType, sourceID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := deleteKnowledgeSourceTx(tx, userID, sourceType, sourceID); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// EnsureKnowledgeIndex 为老数据做一次懒初始化；之后的写入由各资源存储层增量维护。
func (s *Store) EnsureKnowledgeIndex(userID int64) error {
	if s.knowledgeMetaInitialized(userID) {
		return nil
	}
	_, err := s.RebuildKnowledgeIndex(userID)
	return err
}

// RebuildKnowledgeIndex 清空当前用户的知识索引，重新解析资料、笔记与活跃记忆。
func (s *Store) RebuildKnowledgeIndex(userID int64) (KnowledgeIndexStatus, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return KnowledgeIndexStatus{}, err
	}
	rows, err := tx.Query(`SELECT id FROM knowledge_chunks WHERE user_id=?`, userID)
	if err != nil {
		_ = tx.Rollback()
		return KnowledgeIndexStatus{}, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM knowledge_fts WHERE rowid=?`, id); err != nil {
			_ = tx.Rollback()
			return KnowledgeIndexStatus{}, err
		}
	}
	if _, err := tx.Exec(`DELETE FROM knowledge_chunks WHERE user_id=?`, userID); err != nil {
		_ = tx.Rollback()
		return KnowledgeIndexStatus{}, err
	}
	if err := tx.Commit(); err != nil {
		return KnowledgeIndexStatus{}, err
	}
	var lastErr error
	remember := func(e error) {
		if e != nil && lastErr == nil {
			lastErr = e
		}
	}
	fileIDs, err := s.knowledgeSourceIDs(`SELECT id FROM user_files WHERE user_id=? ORDER BY created_at`, userID)
	if err != nil {
		return KnowledgeIndexStatus{}, err
	}
	for _, id := range fileIDs {
		remember(s.IndexFile(userID, id))
	}
	noteIDs, err := s.knowledgeSourceIDs(`SELECT CAST(id AS TEXT) FROM notes WHERE user_id=? ORDER BY updated_at DESC, id DESC`, userID)
	if err != nil {
		return KnowledgeIndexStatus{}, err
	}
	for _, id := range noteIDs {
		if nid, e := strconv.ParseInt(id, 10, 64); e == nil {
			remember(s.IndexNote(userID, nid))
		}
	}
	memIDs, err := s.knowledgeSourceIDs(`SELECT CAST(id AS TEXT) FROM memories WHERE user_id=? AND COALESCE(status,'active')='active' AND (expires_at=0 OR expires_at>?)`, userID, time.Now().Unix())
	if err != nil {
		return KnowledgeIndexStatus{}, err
	}
	for _, id := range memIDs {
		if mid, e := strconv.ParseInt(id, 10, 64); e == nil {
			remember(s.IndexMemory(userID, mid))
		}
	}
	chunkSize := s.knowledgeChunkSize(userID)
	if _, err := s.db.Exec(`INSERT INTO knowledge_meta(user_id, chunk_size, initialized, updated_at) VALUES(?,?,1,?)
ON CONFLICT(user_id) DO UPDATE SET initialized=1, updated_at=excluded.updated_at`, userID, chunkSize, time.Now().Unix()); err != nil {
		return KnowledgeIndexStatus{}, err
	}
	status, serr := s.KnowledgeIndexStatus(userID)
	if serr != nil {
		return status, serr
	}
	return status, lastErr
}

func (s *Store) knowledgeSourceIDs(q string, args ...any) ([]string, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// SetKnowledgeChunkSize 保存分块大小并重建索引。
func (s *Store) SetKnowledgeChunkSize(userID int64, size int) (KnowledgeIndexStatus, error) {
	if size < 200 || size > 2000 {
		return KnowledgeIndexStatus{}, errors.New("分块大小需在 200–2000 字之间")
	}
	if _, err := s.db.Exec(`INSERT INTO knowledge_meta(user_id, chunk_size, initialized, updated_at) VALUES(?,?,0,?)
ON CONFLICT(user_id) DO UPDATE SET chunk_size=excluded.chunk_size, initialized=0, updated_at=excluded.updated_at`, userID, size, time.Now().Unix()); err != nil {
		return KnowledgeIndexStatus{}, err
	}
	return s.RebuildKnowledgeIndex(userID)
}

// KnowledgeIndexStatus 返回索引覆盖情况、分块数与向量化统计。
func (s *Store) KnowledgeIndexStatus(userID int64) (KnowledgeIndexStatus, error) {
	_ = s.EnsureKnowledgeIndex(userID)
	st := KnowledgeIndexStatus{ChunkSize: s.knowledgeChunkSize(userID), Initialized: s.knowledgeMetaInitialized(userID)}
	var last int64
	_ = s.db.QueryRow(`SELECT updated_at FROM knowledge_meta WHERE user_id=?`, userID).Scan(&last)
	st.LastIndexedAt = last
	_ = s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN length(trim(text))>0 THEN 1 ELSE 0 END),0) FROM user_files WHERE user_id=?`, userID).Scan(&st.FilesTotal, &st.FilesWithText)
	st.FilesEmpty = st.FilesTotal - st.FilesWithText
	_ = s.db.QueryRow(`SELECT COUNT(DISTINCT source_id) FROM knowledge_chunks WHERE user_id=? AND source_type='file'`, userID).Scan(&st.FilesIndexed)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM notes WHERE user_id=?`, userID).Scan(&st.NotesTotal)
	_ = s.db.QueryRow(`SELECT COUNT(DISTINCT source_id) FROM knowledge_chunks WHERE user_id=? AND source_type='note'`, userID).Scan(&st.NotesIndexed)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM memories WHERE user_id=? AND COALESCE(status,'active')='active' AND (expires_at=0 OR expires_at>?)`, userID, time.Now().Unix()).Scan(&st.MemoriesTotal)
	_ = s.db.QueryRow(`SELECT COUNT(DISTINCT source_id) FROM knowledge_chunks WHERE user_id=? AND source_type='memory'`, userID).Scan(&st.MemoriesIndexed)
	_ = s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN embedding IS NOT NULL AND length(embedding)>0 THEN 1 ELSE 0 END),0) FROM knowledge_chunks WHERE user_id=?`, userID).Scan(&st.Chunks, &st.EmbeddedChunks)
	st.PendingEmbedding = st.Chunks - st.EmbeddedChunks
	if st.PendingEmbedding < 0 {
		st.PendingEmbedding = 0
	}
	return st, nil
}

// KnowledgeEmbeddingStats 统计指定 embedding 模型在当前知识索引上的覆盖情况。
func (s *Store) KnowledgeEmbeddingStats(userID int64, model string) KnowledgeEmbeddingStats {
	var st KnowledgeEmbeddingStats
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM knowledge_chunks WHERE user_id=?`, userID).Scan(&st.Total)
	if strings.TrimSpace(model) == "" {
		return st
	}
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM knowledge_chunks WHERE user_id=? AND embedding IS NOT NULL AND length(embedding)>0 AND embedding_model=?`, userID, model).Scan(&st.Embedded)
	st.Pending = st.Total - st.Embedded
	if st.Pending < 0 {
		st.Pending = 0
	}
	return st
}

type knowledgeChunkRow struct {
	ID             int64
	UserID         int64
	SourceType     string
	SourceID       string
	Title          string
	Content        string
	ChunkIndex     int
	CharOffset     int
	Tokens         string
	Folder         string
	Tags           string
	ProjectID      string
	MemoryKind     string
	Embedding      []byte
	EmbeddingModel string
	UpdatedAt      int64
	kwScore        float64
	vecScore       float64
	inKeyword      bool
	inVector       bool
}

func scanKnowledgeChunk(sc rowScanner) (knowledgeChunkRow, error) {
	var c knowledgeChunkRow
	err := sc.Scan(&c.ID, &c.UserID, &c.SourceType, &c.SourceID, &c.Title, &c.Content, &c.ChunkIndex, &c.CharOffset, &c.Tokens, &c.Folder, &c.Tags, &c.ProjectID, &c.MemoryKind, &c.Embedding, &c.EmbeddingModel, &c.UpdatedAt)
	return c, err
}

const knowledgeChunkSelect = `c.id, c.user_id, c.source_type, c.source_id, c.title, c.content, c.chunk_index, c.char_offset, c.tokens, c.folder, c.tags, c.project_id, c.memory_kind, c.embedding, c.embedding_model, c.updated_at`

// SearchKnowledge 在资料、笔记、记忆中执行 FTS5 关键词 + 可选向量混合检索并融合排序。
func (s *Store) SearchKnowledge(ctx context.Context, userID int64, query string, opts KnowledgeSearchOptions) (KnowledgeSearchReport, error) {
	start := time.Now()
	query = strings.TrimSpace(query)
	rep := KnowledgeSearchReport{Query: query, Results: []KnowledgeHit{}, Groups: map[string][]KnowledgeHit{}, RequestedMode: opts.Mode}
	if rep.RequestedMode == "" {
		rep.RequestedMode = "auto"
	}
	if rep.RequestedMode != "auto" && rep.RequestedMode != "keyword" && rep.RequestedMode != "hybrid" {
		rep.RequestedMode = "auto"
	}
	rep.Mode = "keyword"
	if strings.TrimSpace(query) == "" {
		rep.DurationMs = time.Since(start).Milliseconds()
		return rep, nil
	}
	if err := s.EnsureKnowledgeIndex(userID); err != nil {
		return rep, err
	}
	rep.Indexed = true
	types := opts.Types
	if len(types) == 0 {
		types = []string{"file", "note", "memory"}
	}
	validTypes := map[string]bool{}
	for _, t := range types {
		if t == "file" || t == "note" || t == "memory" {
			validTypes[t] = true
		}
	}
	if len(validTypes) == 0 {
		rep.DurationMs = time.Since(start).Milliseconds()
		return rep, nil
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 8
	}
	if limit > 30 {
		limit = 30
	}
	projectID := strings.TrimSpace(opts.ProjectID)
	modelName := strings.TrimSpace(opts.EmbeddingModel)
	stats := s.KnowledgeEmbeddingStats(userID, modelName)
	rep.TotalChunks = stats.Total
	rep.EmbeddedChunks = stats.Embedded
	rep.PendingEmbedding = stats.Pending

	var typePlaceholders []string
	var typeArgs []any
	for _, t := range []string{"file", "note", "memory"} {
		if validTypes[t] {
			typePlaceholders = append(typePlaceholders, "?")
			typeArgs = append(typeArgs, t)
		}
	}
	scopeClause := ` AND c.user_id=? AND c.source_type IN (` + strings.Join(typePlaceholders, ",") + `)`
	scopeArgs := append([]any{userID}, typeArgs...)
	if validTypes["memory"] {
		if projectID == "" {
			scopeClause += ` AND (c.source_type<>'memory' OR COALESCE(c.project_id,'')='')`
		} else {
			scopeClause += ` AND (c.source_type<>'memory' OR COALESCE(c.project_id,'') IN ('', ?))`
			scopeArgs = append(scopeArgs, projectID)
		}
	}

	qTokens := memorySearchTokens(query)
	cands := map[int64]*knowledgeChunkRow{}
	var ftsWarning string
	if expr := textindex.FTSExpr(qTokens); expr != "" {
		q := `SELECT ` + knowledgeChunkSelect + ` FROM knowledge_fts JOIN knowledge_chunks c ON c.id=knowledge_fts.rowid
WHERE knowledge_fts MATCH ?` + scopeClause + ` ORDER BY bm25(knowledge_fts, 1.0, 2.5), c.updated_at DESC LIMIT 100`
		args := append([]any{expr}, scopeArgs...)
		rows, qerr := s.db.QueryContext(ctx, q, args...)
		if qerr != nil {
			ftsWarning = "FTS 关键词查询失败，已退回子串匹配：" + qerr.Error()
		} else {
			for rows.Next() {
				c, err := scanKnowledgeChunk(rows)
				if err != nil {
					rows.Close()
					return rep, err
				}
				cc := c
				cc.inKeyword = true
				cands[cc.ID] = &cc
			}
			rows.Close()
		}
	}
	// 短词/特殊符号兜底：FTS 命中不足时用原始子串补充候选。
	if len(cands) < 3 || ftsWarning != "" {
		like := "%" + escapeKnowledgeLike(query) + "%"
		q := `SELECT ` + knowledgeChunkSelect + ` FROM knowledge_chunks c WHERE 1=1` + scopeClause + ` AND (lower(c.content) LIKE lower(?) ESCAPE '\' OR lower(c.title) LIKE lower(?) ESCAPE '\' OR lower(c.tags) LIKE lower(?) ESCAPE '\') ORDER BY c.updated_at DESC LIMIT 40`
		args := append(append([]any{}, scopeArgs...), like, like, like)
		rows, qerr := s.db.QueryContext(ctx, q, args...)
		if qerr == nil {
			for rows.Next() {
				c, err := scanKnowledgeChunk(rows)
				if err != nil {
					rows.Close()
					return rep, err
				}
				if _, ok := cands[c.ID]; ok {
					continue
				}
				cc := c
				cc.inKeyword = true
				cands[cc.ID] = &cc
			}
			rows.Close()
		}
	}
	// 关键词打分
	rawLow := strings.ToLower(query)
	for _, c := range cands {
		low := strings.ToLower(c.Content)
		titleLow := strings.ToLower(c.Title + " " + c.Folder + " " + c.Tags + " " + c.MemoryKind)
		matched, total := 0, 0
		score := 0.0
		for _, t := range qTokens {
			if t == "" {
				continue
			}
			total++
			cnt := strings.Count(low, t)
			titleCnt := strings.Count(titleLow, t)
			if cnt > 0 || titleCnt > 0 {
				matched++
				if cnt > 3 {
					cnt = 3
				}
				if titleCnt > 2 {
					titleCnt = 2
				}
				score += float64(cnt) + 2.0*float64(titleCnt)
			}
		}
		if total > 0 {
			score /= float64(total) * 3.0
			if score > 1 {
				score = 1
			}
		}
		if strings.Contains(low, rawLow) || strings.Contains(titleLow, rawLow) {
			score += 0.35
		}
		if score > 1 {
			score = 1
		}
		if matched == 0 && score < 0.12 {
			c.kwScore = 0
			c.inKeyword = false
			continue
		}
		c.kwScore = score
	}
	// 向量召回
	hybridActive := false
	wantHybrid := rep.RequestedMode != "keyword" && opts.Embedder != nil && modelName != ""
	if wantHybrid {
		if stats.Embedded == 0 {
			rep.Warning = "还没有生成知识向量，当前使用关键词检索"
		} else {
			vecs, verr := opts.Embedder.Embed(ctx, []string{query})
			if verr != nil {
				rep.Warning = "向量查询失败，已退回关键词检索：" + shortKnowledgeErr(verr)
			} else if len(vecs) != 1 || len(vecs[0]) == 0 {
				rep.Warning = "embedding 服务返回的查询向量无效，已退回关键词检索"
			} else {
				qvec, _ := textindex.NormalizeVec(vecs[0])
				vecCands, verr := s.knowledgeVectorCandidates(ctx, userID, modelName, projectID, validTypes, qvec, 80)
				if verr != nil {
					rep.Warning = "向量检索失败，已退回关键词检索：" + shortKnowledgeErr(verr)
				} else {
					hybridActive = true
					for _, vc := range vecCands {
						if c := cands[vc.ID]; c != nil {
							c.vecScore = vc.vecScore
							c.inVector = true
						} else {
							vc.inVector = true
							cands[vc.ID] = &vc
						}
					}
				}
			}
		}
	}
	if hybridActive {
		rep.Mode = "hybrid"
	} else if rep.RequestedMode == "hybrid" && rep.Warning == "" {
		rep.Warning = "向量检索未开启或未配置，当前使用关键词检索"
	}
	type scoredHit struct {
		c      *knowledgeChunkRow
		score  float64
		source string
	}
	var ranked []scoredHit
	for _, c := range cands {
		var score float64
		source := "keyword"
		if hybridActive {
			switch {
			case c.inKeyword && c.inVector:
				score = 0.7*c.vecScore + 0.3*c.kwScore
				source = "hybrid"
			case c.inVector:
				if c.vecScore < 0.12 {
					continue
				}
				score = 0.7 * c.vecScore
				source = "vector"
			default:
				if c.kwScore < 0.12 {
					continue
				}
				score = 0.35 * c.kwScore
				source = "keyword"
			}
		} else {
			if !c.inKeyword || c.kwScore < 0.12 {
				continue
			}
			score = c.kwScore
		}
		ranked = append(ranked, scoredHit{c: c, score: score, source: source})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if math.Abs(ranked[i].score-ranked[j].score) > 1e-9 {
			return ranked[i].score > ranked[j].score
		}
		if ranked[i].c.UpdatedAt != ranked[j].c.UpdatedAt {
			return ranked[i].c.UpdatedAt > ranked[j].c.UpdatedAt
		}
		return ranked[i].c.ID < ranked[j].c.ID
	})
	rep.TotalCandidates = len(ranked)
	groupCap := 6
	if limit > groupCap {
		groupCap = limit
	}
	groupCount := map[string]int{}
	makeHit := func(r scoredHit) KnowledgeHit {
		c := r.c
		sn, off := knowledgeSnippet(c.Content, c.CharOffset, qTokens, query)
		h := KnowledgeHit{
			SourceType: c.SourceType, SourceID: c.SourceID, Title: c.Title, Snippet: sn, Offset: off,
			Score: roundKnowledge4(r.score), KeywordScore: roundKnowledge4(c.kwScore), VectorScore: roundKnowledge4(c.vecScore), Source: r.source,
			Folder: c.Folder, Tags: c.Tags, ProjectID: c.ProjectID, MemoryKind: c.MemoryKind, ChunkIndex: c.ChunkIndex,
		}
		switch c.SourceType {
		case "file":
			h.FileID = c.SourceID
		case "note":
			h.NoteID, _ = strconv.ParseInt(c.SourceID, 10, 64)
		case "memory":
			h.MemoryID, _ = strconv.ParseInt(c.SourceID, 10, 64)
		}
		return h
	}
	for _, r := range ranked {
		if groupCount[r.c.SourceType] < groupCap {
			rep.Groups[r.c.SourceType] = append(rep.Groups[r.c.SourceType], makeHit(r))
			groupCount[r.c.SourceType]++
		}
		if len(rep.Results) < limit {
			rep.Results = append(rep.Results, makeHit(r))
		}
	}
	if ftsWarning != "" && rep.Warning == "" {
		rep.Warning = ftsWarning
	}
	rep.DurationMs = time.Since(start).Milliseconds()
	return rep, nil
}

func (s *Store) knowledgeVectorCandidates(ctx context.Context, userID int64, modelName, projectID string, types map[string]bool, qvec []float32, top int) ([]knowledgeChunkRow, error) {
	q := `SELECT ` + knowledgeChunkSelect + ` FROM knowledge_chunks c WHERE c.user_id=? AND c.embedding IS NOT NULL AND length(c.embedding)>0 AND c.embedding_model=?`
	args := []any{userID, modelName}
	var allowed []string
	for _, t := range []string{"file", "note", "memory"} {
		if types[t] {
			allowed = append(allowed, "?")
			args = append(args, t)
		}
	}
	if len(allowed) == 0 {
		return nil, nil
	}
	q += ` AND c.source_type IN (` + strings.Join(allowed, ",") + `)`
	if types["memory"] {
		if projectID == "" {
			q += ` AND (c.source_type<>'memory' OR COALESCE(c.project_id,'')='')`
		} else {
			q += ` AND (c.source_type<>'memory' OR COALESCE(c.project_id,'') IN ('', ?))`
			args = append(args, projectID)
		}
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []knowledgeChunkRow
	for rows.Next() {
		c, err := scanKnowledgeChunk(rows)
		if err != nil {
			return nil, err
		}
		vec := textindex.DecodeVec(c.Embedding)
		c.vecScore = textindex.DotVec(qvec, vec)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].vecScore > out[j].vecScore })
	if len(out) > top {
		out = out[:top]
	}
	return out, nil
}

// EmbedPendingKnowledge 用用户自带的 embedding 模型为尚未向量化/模型不匹配的知识块生成向量。
func (s *Store) EmbedPendingKnowledge(ctx context.Context, userID int64, modelName string, emb Embedder, limit int) (KnowledgeEmbedReport, error) {
	start := time.Now()
	rep := KnowledgeEmbedReport{Model: modelName}
	if emb == nil || strings.TrimSpace(modelName) == "" {
		return rep, errors.New("尚未开启或未配置好向量检索")
	}
	if limit <= 0 {
		limit = 64
	}
	if limit > 512 {
		limit = 512
	}
	if err := s.EnsureKnowledgeIndex(userID); err != nil {
		return rep, err
	}
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM knowledge_chunks WHERE user_id=?`, userID).Scan(&rep.Total)
	const batchSize = 32
	for done := 0; done < limit; {
		rows, err := s.db.QueryContext(ctx, `SELECT id, title, content FROM knowledge_chunks WHERE user_id=? AND (embedding IS NULL OR length(embedding)=0 OR embedding_model<>?) ORDER BY id LIMIT ?`, userID, modelName, batchSize)
		if err != nil {
			return rep, err
		}
		type row struct {
			id      int64
			title   string
			content string
		}
		var items []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.title, &r.content); err != nil {
				rows.Close()
				return rep, err
			}
			items = append(items, r)
		}
		rows.Close()
		if len(items) == 0 {
			break
		}
		if len(items) > limit-done {
			items = items[:limit-done]
		}
		texts := make([]string, len(items))
		for i, it := range items {
			in := "资料：" + it.title + "\n" + it.content
			rs := []rune(in)
			if len(rs) > 3500 {
				in = string(rs[:3500])
			}
			texts[i] = in
		}
		vecs, err := emb.Embed(ctx, texts)
		if err != nil {
			return rep, err
		}
		if len(vecs) != len(items) {
			return rep, fmt.Errorf("embedding 服务返回了 %d 条向量，期望 %d 条", len(vecs), len(items))
		}
		tx, err := s.db.Begin()
		if err != nil {
			return rep, err
		}
		stmt, err := tx.Prepare(`UPDATE knowledge_chunks SET embedding=?, embedding_model=?, updated_at=? WHERE id=? AND user_id=?`)
		if err != nil {
			_ = tx.Rollback()
			return rep, err
		}
		for i, it := range items {
			if _, err := stmt.Exec(textindex.EncodeVec(vecs[i]), modelName, time.Now().Unix(), it.id, userID); err != nil {
				stmt.Close()
				_ = tx.Rollback()
				return rep, err
			}
		}
		stmt.Close()
		if err := tx.Commit(); err != nil {
			return rep, err
		}
		rep.Embedded += len(items)
		rep.Batches++
		done += len(items)
		if len(items) < batchSize {
			break
		}
	}
	stats := s.KnowledgeEmbeddingStats(userID, modelName)
	rep.Pending = stats.Pending
	rep.DurationMs = time.Since(start).Milliseconds()
	return rep, nil
}

// SearchFiles 兼容旧调用：只检索资料文件，内部走新的 FTS5 知识索引。
func (s *Store) SearchFiles(userID int64, query string, limit int) ([]KBHit, error) {
	if limit <= 0 || limit > 8 {
		limit = 4
	}
	rep, err := s.SearchKnowledge(context.Background(), userID, query, KnowledgeSearchOptions{Types: []string{"file"}, Limit: limit, Mode: "keyword"})
	if err != nil {
		return nil, err
	}
	return knowledgeReportToKB(rep, limit), nil
}

// SearchKnowledgeAsKB 将跨资料/笔记/记忆的检索结果转换为聊天引用片段。
func (s *Store) SearchKnowledgeAsKB(ctx context.Context, userID int64, query string, types []string, limit int, mode, model string, emb Embedder, projectID string) ([]KBHit, KnowledgeSearchReport, error) {
	rep, err := s.SearchKnowledge(ctx, userID, query, KnowledgeSearchOptions{Types: types, Limit: limit, Mode: mode, Embedder: emb, EmbeddingModel: model, ProjectID: projectID})
	if err != nil {
		return nil, rep, err
	}
	return knowledgeReportToKB(rep, limit), rep, nil
}

func knowledgeReportToKB(rep KnowledgeSearchReport, limit int) []KBHit {
	out := []KBHit{}
	for _, h := range rep.Results {
		if len(out) >= limit {
			break
		}
		k := KBHit{
			FileID: h.FileID, NoteID: h.NoteID, SourceType: h.SourceType, SourceID: h.SourceID,
			Name: h.Title, Snippet: h.Snippet, Offset: h.Offset, Score: int(math.Round(h.Score * 100)),
		}
		out = append(out, k)
	}
	return out
}

func knowledgeSnippet(content string, baseOffset int, tokens []string, query string) (string, int) {
	rs := []rune(content)
	if len(rs) == 0 {
		return "", baseOffset
	}
	low := strings.ToLower(content)
	idx := -1
	find := func(term string) int {
		term = strings.ToLower(strings.TrimSpace(term))
		if term == "" {
			return -1
		}
		byteIdx := strings.Index(low, term)
		if byteIdx < 0 {
			return -1
		}
		return len([]rune(low[:byteIdx]))
	}
	if raw := find(query); raw >= 0 {
		idx = raw
	} else {
		for _, t := range tokens {
			if p := find(t); p >= 0 && (idx < 0 || p < idx) {
				idx = p
			}
		}
	}
	const maxRunes = 320
	if len(rs) <= maxRunes {
		return content, baseOffset
	}
	start := 0
	if idx > 80 {
		start = idx - 80
	}
	end := start + maxRunes
	if end > len(rs) {
		end = len(rs)
		start = end - maxRunes
	}
	snip := string(rs[start:end])
	if start > 0 {
		snip = "…" + snip
	}
	if end < len(rs) {
		snip += "…"
	}
	return snip, baseOffset + start
}

func escapeKnowledgeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func shortKnowledgeErr(err error) string {
	if err == nil {
		return ""
	}
	s := strings.TrimSpace(err.Error())
	rs := []rune(s)
	if len(rs) > 120 {
		return string(rs[:120]) + "…"
	}
	return s
}

func roundKnowledge4(v float64) float64 { return math.Round(v*10000) / 10000 }
