package store

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"badseed.local/internal/textindex"
)

// MemoryInput 是新建记忆时携带的完整信息（项目范围、置信度与来源）。
type MemoryInput struct {
	Kind            string
	Text            string
	Source          string
	ProjectID       string
	Confidence      float64
	SourceSessionID string
	SourceMessageID int64
	SourceLabel     string
	SourceFileID    string
}

type MemoryVersion struct {
	ID              int64   `json:"id"`
	MemoryID        int64   `json:"memory_id"`
	Action          string  `json:"action"`
	Kind            string  `json:"kind"`
	Text            string  `json:"text"`
	Source          string  `json:"source"`
	Confidence      float64 `json:"confidence"`
	ProjectID       string  `json:"project_id,omitempty"`
	SourceSessionID string  `json:"source_session_id,omitempty"`
	SourceMessageID int64   `json:"source_message_id,omitempty"`
	SourceLabel     string  `json:"source_label,omitempty"`
	SourceFileID    string  `json:"source_file_id,omitempty"`
	CreatedAt       int64   `json:"created_at"`
}

type MemoryDuplicateGroup struct {
	IDs    []int64  `json:"ids"`
	Items  []Memory `json:"items"`
	Score  float64  `json:"score"`
	Reason string   `json:"reason"`
}

type rowScanner interface{ Scan(dest ...any) error }

const memoryCols = `id, user_id, kind, text, source, COALESCE(project_id,''), COALESCE(status,'active'), COALESCE(confidence,1.0), COALESCE(source_session_id,''), COALESCE(source_message_id,0), COALESCE(source_label,''), COALESCE(source_file_id,''), created_at, expires_at, COALESCE(updated_at,0), COALESCE(archived_at,0)`

func scanMemory(sc rowScanner) (Memory, error) {
	var m Memory
	err := sc.Scan(&m.ID, &m.UserID, &m.Kind, &m.Text, &m.Source, &m.ProjectID, &m.Status, &m.Confidence,
		&m.SourceSessionID, &m.SourceMessageID, &m.SourceLabel, &m.SourceFileID,
		&m.CreatedAt, &m.ExpiresAt, &m.UpdatedAt, &m.ArchivedAt)
	if m.Status == "" {
		m.Status = "active"
	}
	if m.Confidence <= 0 {
		m.Confidence = 1.0
	}
	return m, err
}

func normalizeMemoryKind(kind string) string {
	if kind == "temp" {
		return "temp"
	}
	return "long"
}

func clampConfidence(v float64) float64 {
	if v <= 0 {
		return 1.0
	}
	if v > 1 {
		return 1
	}
	return v
}

func (s *Store) GetMemory(userID, id int64) (Memory, error) {
	m, err := scanMemory(s.db.QueryRow(`SELECT `+memoryCols+` FROM memories WHERE id=? AND user_id=?`, id, userID))
	if err != nil {
		return m, errors.New("记忆不存在")
	}
	return m, nil
}

func (s *Store) addMemoryVersion(m Memory, action string) error {
	_, err := s.db.Exec(`INSERT INTO memory_versions(user_id, memory_id, action, kind, text, source, confidence, project_id, source_session_id, source_message_id, source_label, source_file_id, created_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.UserID, m.ID, action, m.Kind, m.Text, m.Source, m.Confidence, m.ProjectID, m.SourceSessionID, m.SourceMessageID, m.SourceLabel, m.SourceFileID, time.Now().Unix())
	return err
}

// AddMemory 保留旧调用签名；默认置信度按来源区分（手动 1.0，自动提炼 0.75）。
func (s *Store) AddMemory(userID int64, kind, text, source string) (Memory, error) {
	conf := 1.0
	if source == "auto" {
		conf = 0.75
	}
	return s.AddMemoryMeta(userID, MemoryInput{Kind: kind, Text: text, Source: source, Confidence: conf})
}

func (s *Store) AddMemoryMeta(userID int64, in MemoryInput) (Memory, error) {
	kind := normalizeMemoryKind(in.Kind)
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return Memory{}, errors.New("内容不能为空")
	}
	if in.Source == "" {
		in.Source = "manual"
	}
	now := time.Now().Unix()
	var exp int64
	if kind == "temp" {
		exp = now + 7*24*3600
	}
	conf := in.Confidence
	if conf == 0 {
		switch in.Source {
		case "auto":
			conf = 0.75
		case "candidate":
			conf = 0.85
		default:
			conf = 1.0
		}
	}
	conf = clampConfidence(conf)
	res, err := s.db.Exec(`INSERT INTO memories(user_id, kind, text, source, project_id, status, confidence, source_session_id, source_message_id, source_label, source_file_id, created_at, expires_at, updated_at, archived_at)
VALUES(?,?,?,?,?,'active',?,?,?,?,?,?,?,?,0)`,
		userID, kind, text, in.Source, strings.TrimSpace(in.ProjectID), conf, strings.TrimSpace(in.SourceSessionID), in.SourceMessageID, strings.TrimSpace(in.SourceLabel), strings.TrimSpace(in.SourceFileID), now, exp, now)
	if err != nil {
		return Memory{}, err
	}
	id, _ := res.LastInsertId()
	m, err := s.GetMemory(userID, id)
	if err != nil {
		return m, err
	}
	_ = s.addMemoryVersion(m, "create")
	_ = s.IndexMemory(userID, id)
	return m, nil
}

// UpdateMemory 保留旧签名，更新文本与类型并记录版本。
func (s *Store) UpdateMemory(userID, id int64, kind, text string) (Memory, error) {
	return s.UpdateMemoryWithMeta(userID, id, kind, text, nil)
}

func (s *Store) UpdateMemoryWithMeta(userID, id int64, kind, text string, confidence *float64) (Memory, error) {
	return s.updateMemoryWithAction(userID, id, kind, text, confidence, "update")
}

// updateMemoryWithAction 统一处理记忆文本/类型/置信度更新，只记录一次有明确动作的版本。
func (s *Store) updateMemoryWithAction(userID, id int64, kind, text string, confidence *float64, action string) (Memory, error) {
	old, err := s.GetMemory(userID, id)
	if err != nil {
		return Memory{}, err
	}
	kind = normalizeMemoryKind(kind)
	text = strings.TrimSpace(text)
	if text == "" {
		return Memory{}, errors.New("内容不能为空")
	}
	now := time.Now().Unix()
	var exp int64
	if kind == "temp" {
		exp = now + 7*24*3600
	}
	conf := old.Confidence
	if confidence != nil {
		conf = clampConfidence(*confidence)
	}
	if _, err := s.db.Exec(`UPDATE memories SET kind=?, text=?, confidence=?, expires_at=?, updated_at=? WHERE id=? AND user_id=?`, kind, text, conf, exp, now, id, userID); err != nil {
		return Memory{}, err
	}
	m, err := s.GetMemory(userID, id)
	if err != nil {
		return m, err
	}
	if action == "" {
		action = "update"
	}
	_ = s.addMemoryVersion(m, action)
	_ = s.IndexMemory(userID, id)
	return m, nil
}

// ListMemories 返回全部活跃（未过期）记忆，供自动提炼去重与兼容旧调用。
func (s *Store) ListMemories(userID int64) ([]Memory, error) {
	now := time.Now().Unix()
	return s.queryMemories(`SELECT `+memoryCols+` FROM memories WHERE user_id=? AND COALESCE(status,'active')='active' AND (expires_at=0 OR expires_at>?) ORDER BY id DESC`, userID, now)
}

// ListMemoriesByScope 返回指定项目范围（空字符串即全局）与状态（active/archived/trash）的记忆。
func (s *Store) ListMemoriesByScope(userID int64, projectID, status string) ([]Memory, error) {
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "archived" && status != "trash" {
		return nil, errors.New("状态参数无效")
	}
	now := time.Now().Unix()
	if status == "active" {
		return s.queryMemories(`SELECT `+memoryCols+` FROM memories WHERE user_id=? AND COALESCE(project_id,'')=? AND COALESCE(status,'active')='active' AND (expires_at=0 OR expires_at>?) ORDER BY COALESCE(updated_at,0) DESC, id DESC`, userID, projectID, now)
	}
	return s.queryMemories(`SELECT `+memoryCols+` FROM memories WHERE user_id=? AND COALESCE(project_id,'')=? AND COALESCE(status,'active')=? ORDER BY COALESCE(archived_at,0) DESC, id DESC`, userID, projectID, status)
}

// ListMemoriesForPrompt 在项目会话中读取全局 + 当前项目记忆；全局会话只读取全局记忆，避免项目间串数据。
func (s *Store) ListMemoriesForPrompt(userID int64, projectID string) ([]Memory, error) {
	now := time.Now().Unix()
	if projectID == "" {
		return s.queryMemories(`SELECT `+memoryCols+` FROM memories WHERE user_id=? AND COALESCE(project_id,'')='' AND COALESCE(status,'active')='active' AND (expires_at=0 OR expires_at>?) ORDER BY COALESCE(updated_at,0) DESC, id DESC`, userID, now)
	}
	return s.queryMemories(`SELECT `+memoryCols+` FROM memories WHERE user_id=? AND COALESCE(project_id,'') IN ('', ?) AND COALESCE(status,'active')='active' AND (expires_at=0 OR expires_at>?) ORDER BY COALESCE(updated_at,0) DESC, id DESC`, userID, projectID, now)
}

func (s *Store) queryMemories(q string, args ...any) ([]Memory, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Memory{}
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteMemory 把记忆移入回收站（可恢复），不再硬删除。
func (s *Store) DeleteMemory(userID, id int64) error {
	return s.trashMemory(userID, id, "delete")
}

func (s *Store) trashMemory(userID, id int64, action string) error {
	m, err := s.GetMemory(userID, id)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	if _, err := s.db.Exec(`UPDATE memories SET status='trash', archived_at=?, updated_at=? WHERE id=? AND user_id=?`, now, now, id, userID); err != nil {
		return err
	}
	m.Status, m.ArchivedAt, m.UpdatedAt = "trash", now, now
	_ = s.addMemoryVersion(m, action)
	_ = s.DeleteKnowledgeSource(userID, "memory", idIntString(id))
	return nil
}

func (s *Store) ArchiveMemory(userID, id int64) error {
	m, err := s.GetMemory(userID, id)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	if _, err := s.db.Exec(`UPDATE memories SET status='archived', archived_at=?, updated_at=? WHERE id=? AND user_id=?`, now, now, id, userID); err != nil {
		return err
	}
	m.Status, m.ArchivedAt, m.UpdatedAt = "archived", now, now
	_ = s.addMemoryVersion(m, "archive")
	_ = s.DeleteKnowledgeSource(userID, "memory", idIntString(id))
	return nil
}

// RestoreMemory 把归档或回收站里的记忆恢复到活跃状态；临时记忆已过期时顺延 7 天。
func (s *Store) RestoreMemory(userID, id int64) (Memory, error) {
	m, err := s.GetMemory(userID, id)
	if err != nil {
		return m, err
	}
	now := time.Now().Unix()
	exp := m.ExpiresAt
	if m.Kind == "temp" && (exp == 0 || exp <= now) {
		exp = now + 7*24*3600
	}
	if _, err := s.db.Exec(`UPDATE memories SET status='active', archived_at=0, expires_at=?, updated_at=? WHERE id=? AND user_id=?`, exp, now, id, userID); err != nil {
		return m, err
	}
	m, _ = s.GetMemory(userID, id)
	_ = s.addMemoryVersion(m, "restore")
	_ = s.IndexMemory(userID, id)
	return m, nil
}

func (s *Store) PurgeMemory(userID, id int64) error {
	if _, err := s.GetMemory(userID, id); err != nil {
		return err
	}
	_ = s.DeleteKnowledgeSource(userID, "memory", idIntString(id))
	_, _ = s.db.Exec(`DELETE FROM memory_versions WHERE memory_id=? AND user_id=?`, id, userID)
	_, err := s.db.Exec(`DELETE FROM memories WHERE id=? AND user_id=?`, id, userID)
	return err
}

// ClearMemories 兼容旧调用：清空全部活跃记忆（移入回收站）并清理待确认候选。
func (s *Store) ClearMemories(userID int64) error {
	_, err := s.ClearMemoriesInScope(userID, nil)
	if err == nil {
		_, _ = s.db.Exec(`DELETE FROM memory_candidates WHERE user_id=?`, userID)
	}
	return err
}

// ClearMemoriesInScope 把指定范围活跃记忆移入回收站；projectID 为 nil 表示全部范围。
func (s *Store) ClearMemoriesInScope(userID int64, projectID *string) (int, error) {
	q := `SELECT ` + memoryCols + ` FROM memories WHERE user_id=? AND COALESCE(status,'active')='active'`
	args := []any{userID}
	if projectID != nil {
		q += ` AND COALESCE(project_id,'')=?`
		args = append(args, strings.TrimSpace(*projectID))
	}
	items, err := s.queryMemories(q, args...)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range items {
		if err := s.trashMemory(userID, m.ID, "clear"); err == nil {
			n++
		}
	}
	return n, nil
}

func (s *Store) MergeMemories(userID int64, ids []int64, text string) (Memory, error) {
	if len(ids) == 0 {
		return Memory{}, errors.New("至少选择一条记忆")
	}
	var keep Memory
	parts := []string{}
	seenIDs := map[int64]bool{}
	var valid []Memory
	for _, id := range ids {
		if seenIDs[id] {
			continue
		}
		seenIDs[id] = true
		m, err := s.GetMemory(userID, id)
		if err != nil || m.Status != "active" {
			continue
		}
		valid = append(valid, m)
	}
	if len(valid) == 0 {
		return Memory{}, errors.New("记忆不存在")
	}
	keep = valid[0]
	for _, m := range valid {
		if strings.TrimSpace(text) == "" {
			parts = append(parts, strings.TrimSpace(m.Text))
		}
		if m.Confidence > keep.Confidence {
			keep.Confidence = m.Confidence
		}
	}
	if strings.TrimSpace(text) == "" {
		uniq := []string{}
		seen := map[string]bool{}
		for _, p := range parts {
			if p != "" && !seen[p] {
				seen[p] = true
				uniq = append(uniq, p)
			}
		}
		text = strings.Join(uniq, "；")
	}
	conf := keep.Confidence
	m, err := s.updateMemoryWithAction(userID, keep.ID, "long", strings.TrimSpace(text), &conf, "merge")
	if err != nil {
		return m, err
	}
	for _, it := range valid[1:] {
		now := time.Now().Unix()
		_, _ = s.db.Exec(`UPDATE memories SET status='trash', archived_at=?, updated_at=? WHERE id=? AND user_id=?`, now, now, it.ID, userID)
		it.Status, it.ArchivedAt, it.UpdatedAt = "trash", now, now
		_ = s.addMemoryVersion(it, "merge_into")
		_ = s.DeleteKnowledgeSource(userID, "memory", idIntString(it.ID))
	}
	return m, nil
}

func (s *Store) MemoryVersions(userID, memoryID int64) ([]MemoryVersion, error) {
	if _, err := s.GetMemory(userID, memoryID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, memory_id, action, kind, text, source, confidence, project_id, source_session_id, source_message_id, source_label, source_file_id, created_at
FROM memory_versions WHERE user_id=? AND memory_id=? ORDER BY id DESC LIMIT 60`, userID, memoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MemoryVersion{}
	for rows.Next() {
		var v MemoryVersion
		if err := rows.Scan(&v.ID, &v.MemoryID, &v.Action, &v.Kind, &v.Text, &v.Source, &v.Confidence, &v.ProjectID, &v.SourceSessionID, &v.SourceMessageID, &v.SourceLabel, &v.SourceFileID, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) RestoreMemoryVersion(userID, memoryID, versionID int64) (Memory, error) {
	if _, err := s.GetMemory(userID, memoryID); err != nil {
		return Memory{}, err
	}
	var v MemoryVersion
	err := s.db.QueryRow(`SELECT id, memory_id, action, kind, text, confidence FROM memory_versions WHERE id=? AND memory_id=? AND user_id=?`, versionID, memoryID, userID).
		Scan(&v.ID, &v.MemoryID, &v.Action, &v.Kind, &v.Text, &v.Confidence)
	if err != nil {
		return Memory{}, errors.New("历史版本不存在")
	}
	conf := v.Confidence
	return s.updateMemoryWithAction(userID, memoryID, v.Kind, v.Text, &conf, "restore_version")
}

// MemoryDuplicateGroups 基于文本归一化、包含关系和分词 Jaccard 找出可能重复的记忆，供前端一键合并。
func (s *Store) MemoryDuplicateGroups(userID int64, projectID string) []MemoryDuplicateGroup {
	items, err := s.ListMemoriesByScope(userID, projectID, "active")
	if err != nil || len(items) < 2 {
		return nil
	}
	norm := func(t string) string { return strings.ToLower(strings.Join(strings.Fields(t), " ")) }
	tokens := func(t string) map[string]bool {
		set := map[string]bool{}
		for _, tok := range textindex.Tokenize(t) {
			if len([]rune(tok)) >= 2 {
				set[tok] = true
			}
		}
		return set
	}
	n := len(items)
	parent := make([]int, n)
	score := make([]float64, n)
	reason := make([]string, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra == rb {
			return
		}
		if ra > rb {
			ra, rb = rb, ra
		}
		parent[rb] = ra
		if score[rb] > score[ra] {
			score[ra], reason[ra] = score[rb], reason[rb]
		}
	}
	for i := 0; i < n; i++ {
		ai := norm(items[i].Text)
		ti := tokens(items[i].Text)
		for j := i + 1; j < n; j++ {
			aj := norm(items[j].Text)
			if ai == "" || aj == "" {
				continue
			}
			sc := 0.0
			rs := ""
			if ai == aj {
				sc, rs = 1.0, "内容相同"
			} else if strings.Contains(ai, aj) || strings.Contains(aj, ai) {
				sc, rs = 0.92, "内容互相包含"
			} else {
				tj := tokens(items[j].Text)
				inter := 0
				for k := range ti {
					if tj[k] {
						inter++
					}
				}
				unionN := len(ti) + len(tj) - inter
				if unionN > 0 {
					jac := float64(inter) / float64(unionN)
					if jac >= 0.55 {
						sc, rs = jac, "用词高度重叠"
					}
				}
			}
			if sc > 0 {
				if score[i] < sc {
					score[i], reason[i] = sc, rs
				}
				if score[j] < sc {
					score[j], reason[j] = sc, rs
				}
				union(i, j)
			}
		}
	}
	groups := map[int][]int{}
	for i := range items {
		r := find(i)
		groups[r] = append(groups[r], i)
	}
	out := []MemoryDuplicateGroup{}
	for root, idxs := range groups {
		if len(idxs) < 2 {
			continue
		}
		g := MemoryDuplicateGroup{Score: score[root], Reason: reason[root]}
		if g.Reason == "" {
			g.Reason = "内容相近"
		}
		for _, idx := range idxs {
			g.IDs = append(g.IDs, items[idx].ID)
			g.Items = append(g.Items, items[idx])
		}
		sort.SliceStable(g.Items, func(i, j int) bool { return g.Items[i].ID < g.Items[j].ID })
		sort.SliceStable(g.IDs, func(i, j int) bool { return g.IDs[i] < g.IDs[j] })
		out = append(out, g)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return len(out[i].IDs) > len(out[j].IDs)
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

func (s *Store) PrivacyMode(userID int64) bool {
	var n int
	_ = s.db.QueryRow(`SELECT IFNULL(privacy_mode,0) FROM users WHERE id=?`, userID).Scan(&n)
	return n != 0
}

func (s *Store) SetPrivacyMode(userID int64, on bool) error {
	v := 0
	if on {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE users SET privacy_mode=? WHERE id=?`, v, userID)
	return err
}

var memorySynonyms = map[string][]string{
	"价格": {"费用", "收费", "多少钱", "预算", "成本"},
	"便宜": {"低价", "省钱", "优惠"},
	"工作": {"职业", "上班", "公司", "项目"},
	"喜欢": {"偏好", "习惯", "爱"},
	"住在": {"城市", "地址", "老家", "所在"},
	"技术": {"编程", "代码", "开发", "程序"},
}

func memorySearchTokens(query string) []string {
	tokens := textindex.QueryTokens(query)
	seen := map[string]bool{}
	for _, t := range tokens {
		seen[t] = true
	}
	qLow := strings.ToLower(query)
	for k, syns := range memorySynonyms {
		matched := strings.Contains(qLow, k)
		if !matched {
			for _, t := range tokens {
				if strings.Contains(k, t) || strings.Contains(t, k) {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}
		for _, sy := range syns {
			sy = strings.ToLower(sy)
			if !seen[sy] {
				seen[sy] = true
				tokens = append(tokens, sy)
			}
		}
	}
	// 查询本身可能是完整短词（例如两个汉字的「价格」），保留原始词避免被停用词过滤后为空。
	if q := strings.ToLower(strings.TrimSpace(query)); q != "" && len([]rune(q)) <= 12 && !seen[q] {
		tokens = append(tokens, q)
	}
	return textindex.DedupeStrings(tokens, 32)
}

// RelevantMemories 保留旧签名（全局范围），按与问题相关度 + 新近度 + 置信度召回。
func (s *Store) RelevantMemories(userID int64, query string, limit int) ([]Memory, error) {
	return s.RelevantMemoriesScoped(userID, query, "", limit)
}

// RelevantMemoriesScoped 在指定项目会话里召回全局 + 项目记忆；全局会话仅召回全局记忆。
func (s *Store) RelevantMemoriesScoped(userID int64, query, projectID string, limit int) ([]Memory, error) {
	all, err := s.ListMemoriesForPrompt(userID, projectID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 16
	}
	if strings.TrimSpace(query) == "" || len(all) <= limit {
		if len(all) > limit {
			return all[:limit], nil
		}
		return all, nil
	}
	tokens := memorySearchTokens(query)
	type scored struct {
		m Memory
		s int
	}
	arr := make([]scored, 0, len(all))
	for i, m := range all {
		low := strings.ToLower(m.Text)
		score := 0
		for _, t := range tokens {
			if t != "" && strings.Contains(low, t) {
				score += 3
			}
		}
		if m.Source == "manual" {
			score++
		}
		score += int(m.Confidence * 2)
		if i < 6 {
			score += 2
		}
		arr = append(arr, scored{m, score})
	}
	sort.SliceStable(arr, func(i, j int) bool { return arr[i].s > arr[j].s })
	out := make([]Memory, 0, limit)
	for _, x := range arr {
		if len(out) >= limit {
			break
		}
		out = append(out, x.m)
	}
	return out, nil
}

// SearchMemoriesInScope 在当前管理范围（精确匹配全局或单个项目）内搜索活跃记忆。
func (s *Store) SearchMemoriesInScope(userID int64, query, projectID string, limit int) ([]Memory, error) {
	all, err := s.ListMemoriesByScope(userID, projectID, "active")
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	query = strings.TrimSpace(query)
	if query == "" {
		if len(all) > limit {
			all = all[:limit]
		}
		return all, nil
	}
	tokens := memorySearchTokens(query)
	type scored struct {
		m Memory
		s int
	}
	arr := make([]scored, 0, len(all))
	lowQ := strings.ToLower(query)
	for i, m := range all {
		low := strings.ToLower(m.Text)
		score := 0
		for _, t := range tokens {
			if t != "" && strings.Contains(low, t) {
				score += 3
			}
		}
		if strings.Contains(low, lowQ) {
			score += 4
		}
		score += int(m.Confidence * 2)
		if i < 6 {
			score += 1
		}
		if score > 0 {
			arr = append(arr, scored{m, score})
		}
	}
	sort.SliceStable(arr, func(i, j int) bool { return arr[i].s > arr[j].s })
	out := []Memory{}
	for _, x := range arr {
		if len(out) >= limit {
			break
		}
		out = append(out, x.m)
	}
	return out, nil
}

// MemoryForPromptWithQuery 兼容旧调用：全局会话使用全局记忆。
func (s *Store) MemoryForPromptWithQuery(userID int64, query string) (string, error) {
	return s.MemoryForPromptWithQueryScoped(userID, query, "")
}

// MemoryForPromptWithQueryScoped 拼出注入 system prompt 的记忆段（项目会话包含全局 + 当前项目记忆）。
func (s *Store) MemoryForPromptWithQueryScoped(userID int64, query, projectID string) (string, error) {
	if s.PrivacyMode(userID) {
		return "", nil
	}
	doc, err := s.GetMemoryDoc(userID)
	if err != nil {
		return "", err
	}
	ms, err := s.RelevantMemoriesScoped(userID, query, projectID, 16)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if strings.TrimSpace(doc) != "" {
		b.WriteString("# 关于我\n" + strings.TrimSpace(doc) + "\n")
	}
	if len(ms) > 0 {
		b.WriteString("# 记得的事（按与当前问题的相关度挑选；项目记忆仅在对应项目生效）\n")
		for _, m := range ms {
			scope := ""
			if m.ProjectID != "" {
				scope = "，项目"
			}
			fmt.Fprintf(&b, "- [%s%s] %s\n", m.Kind, scope, m.Text)
		}
	}
	return b.String(), nil
}
