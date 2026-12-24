package store

import (
	"sort"
	"strings"
	"time"
)

func (s *Store) UpdateMemory(userID, id int64, kind, text string) (Memory, error) {
	if kind != "temp" {
		kind = "long"
	}
	now := time.Now().Unix()
	var exp int64
	if kind == "temp" {
		exp = now + 7*24*3600
	}
	_, err := s.db.Exec(`UPDATE memories SET kind=?, text=?, expires_at=?, updated_at=? WHERE id=? AND user_id=?`, kind, text, exp, now, id, userID)
	if err != nil {
		return Memory{}, err
	}
	var m Memory
	err = s.db.QueryRow(`SELECT id, user_id, kind, text, source, created_at, expires_at, IFNULL(updated_at,0) FROM memories WHERE id=? AND user_id=?`, id, userID).
		Scan(&m.ID, &m.UserID, &m.Kind, &m.Text, &m.Source, &m.CreatedAt, &m.ExpiresAt, &m.UpdatedAt)
	return m, err
}

func (s *Store) ClearMemories(userID int64) error {
	if _, err := s.db.Exec(`DELETE FROM memories WHERE user_id=?`, userID); err != nil {
		return err
	}
	_, _ = s.db.Exec(`DELETE FROM memory_candidates WHERE user_id=?`, userID)
	return nil
}

func (s *Store) MergeMemories(userID int64, ids []int64, text string) (Memory, error) {
	if len(ids) == 0 {
		return Memory{}, nil
	}
	var keep int64
	parts := []string{}
	for i, id := range ids {
		var t string
		if err := s.db.QueryRow(`SELECT text FROM memories WHERE id=? AND user_id=?`, id, userID).Scan(&t); err != nil {
			continue
		}
		if i == 0 {
			keep = id
		}
		if strings.TrimSpace(text) == "" {
			parts = append(parts, strings.TrimSpace(t))
		}
	}
	if keep == 0 {
		return Memory{}, nil
	}
	if strings.TrimSpace(text) == "" {
		// 去重拼接
		seen := map[string]bool{}
		for _, p := range parts {
			if p != "" && !seen[p] {
				seen[p] = true
			}
		}
		uniq := []string{}
		for _, p := range parts {
			if seen[p] {
				uniq = append(uniq, p)
				delete(seen, p)
			}
		}
		text = strings.Join(uniq, "；")
	}
	m, err := s.UpdateMemory(userID, keep, "long", text)
	if err != nil {
		return m, err
	}
	for _, id := range ids {
		if id != keep {
			_, _ = s.db.Exec(`DELETE FROM memories WHERE id=? AND user_id=?`, id, userID)
		}
	}
	return m, nil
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

// RelevantMemories 按与当前问题相关度 + 新近度挑选记忆（轻量语义召回：分词 + 同义词扩展）。
func (s *Store) RelevantMemories(userID int64, query string, limit int) ([]Memory, error) {
	all, err := s.ListMemories(userID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 16
	}
	if strings.TrimSpace(query) == "" || len(all) <= limit {
		return all, nil
	}
	qLow := strings.ToLower(query)
	tokens := kbTokens(query)
	extra := map[string]bool{}
	for _, t := range tokens {
		extra[t] = true
		for k, syns := range memorySynonyms {
			if strings.Contains(qLow, k) || strings.Contains(k, t) {
				for _, sy := range syns {
					extra[strings.ToLower(sy)] = true
				}
			}
		}
	}
	type scored struct {
		m Memory
		s int
	}
	arr := make([]scored, 0, len(all))
	for i, m := range all {
		low := strings.ToLower(m.Text)
		score := 0
		for t := range extra {
			if strings.Contains(low, t) {
				score += 3
			}
		}
		// 手工录入、长期记忆略微加权；新记忆作为兜底
		if m.Source == "manual" {
			score++
		}
		// 新近度最多加 2 分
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

func (s *Store) MemoryForPromptWithQuery(userID int64, query string) (string, error) {
	if s.PrivacyMode(userID) {
		return "", nil
	}
	doc, err := s.GetMemoryDoc(userID)
	if err != nil {
		return "", err
	}
	ms, err := s.RelevantMemories(userID, query, 16)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if strings.TrimSpace(doc) != "" {
		b.WriteString("# 关于我\n" + strings.TrimSpace(doc) + "\n")
	}
	if len(ms) > 0 {
		b.WriteString("# 记得的事（按与当前问题的相关度挑选）\n")
		for _, m := range ms {
			b.WriteString("- [" + m.Kind + "] " + m.Text + "\n")
		}
	}
	return b.String(), nil
}
