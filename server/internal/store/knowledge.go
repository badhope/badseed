package store

import (
	"sort"
	"strings"
	"unicode"
)

// KBHit 是从用户资料库（已抽取正文的文件）里命中检索的一段片段。
type KBHit struct {
	FileID  string `json:"file_id"`
	Name    string `json:"name"`
	Snippet string `json:"snippet"`
	Offset  int    `json:"offset"`
	Score   int    `json:"score"`
}

// fileTextRow 仅取检索需要的字段。
type fileTextRow struct {
	ID     string
	Name   string
	Text   string
	Tags   string
	Folder string
}

// kbTokens 把查询拆成中英混排友好的检索词：英文/数字按整词，中文按双字切分（单字查询保留单字）。
func kbTokens(q string) []string {
	q = strings.ToLower(q)
	var out []string
	seen := map[string]bool{}
	add := func(t string) {
		if t == "" || seen[t] {
			return
		}
		seen[t] = true
		out = append(out, t)
	}
	var latin strings.Builder
	var han []rune
	flushHan := func() {
		if len(han) == 0 {
			return
		}
		if len(han) == 1 {
			add(string(han))
		} else {
			for i := 0; i+1 < len(han); i++ {
				add(string(han[i : i+2]))
			}
		}
		han = han[:0]
	}
	for _, r := range q {
		switch {
		case unicode.Is(unicode.Han, r):
			if latin.Len() > 0 {
				if latin.Len() >= 2 {
					add(latin.String())
				}
				latin.Reset()
			}
			han = append(han, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			flushHan()
			latin.WriteRune(r)
		default:
			flushHan()
			if latin.Len() >= 2 {
				add(latin.String())
			}
			latin.Reset()
		}
	}
	flushHan()
	if latin.Len() >= 2 {
		add(latin.String())
	}
	return out
}

// splitChunks 按约 size 个字符切分，优先在换行/句末断开，避免把一句话切碎。
func splitChunks(text string, size int) []string {
	rs := []rune(strings.TrimSpace(text))
	if len(rs) == 0 {
		return nil
	}
	if len(rs) <= size {
		return []string{string(rs)}
	}
	var out []string
	for start := 0; start < len(rs); start += size {
		end := start + size
		if end >= len(rs) {
			end = len(rs)
		} else {
			// 往回找最近的句末或换行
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
		out = append(out, strings.TrimSpace(string(rs[start:end])))
		start = end - size // 抵消循环自增，实现轻微重叠
		if end >= len(rs) {
			break
		}
	}
	return out
}

// SearchFiles 在用户自己的文件正文里做轻量检索（不区分大小写，中文按双字命中），返回最相关的片段。
func (s *Store) SearchFiles(userID int64, query string, limit int) ([]KBHit, error) {
	tokens := kbTokens(query)
	if len(tokens) == 0 {
		return nil, nil
	}
	// 轻量语义增强：为常见词补充同义/近义表达，提升召回（无需额外 embedding 服务）
	seen := map[string]bool{}
	for _, t := range tokens {
		seen[t] = true
	}
	for k, syns := range memorySynonyms {
		for _, t := range tokens {
			if t == k || strings.Contains(k, t) || strings.Contains(t, k) {
				for _, sy := range syns {
					sy = strings.ToLower(sy)
					if !seen[sy] {
						seen[sy] = true
						tokens = append(tokens, sy)
					}
				}
			}
		}
	}
	if limit <= 0 || limit > 8 {
		limit = 4
	}
	rows, err := s.db.Query(`SELECT id, name, text, IFNULL(tags,''), IFNULL(folder,'') FROM user_files WHERE user_id=? AND length(text)>0 ORDER BY created_at DESC LIMIT 200`, userID)
	if err != nil {
		return nil, err
	}
	var files []fileTextRow
	for rows.Next() {
		var f fileTextRow
		if err := rows.Scan(&f.ID, &f.Name, &f.Text, &f.Tags, &f.Folder); err != nil {
			rows.Close()
			return nil, err
		}
		files = append(files, f)
	}
	rows.Close()

	type hit struct {
		h     KBHit
		chunk string
	}
	var all []hit
	for _, f := range files {
		nameLow := strings.ToLower(f.Name + " " + f.Tags + " " + f.Folder)
		nameBonus := 0
		for _, t := range tokens {
			if strings.Contains(nameLow, t) {
				nameBonus += 2
			}
		}
		chunks := splitChunks(f.Text, 480)
		offset := 0
		for _, c := range chunks {
			chunkOffset := offset
			offset += len([]rune(c))
			low := strings.ToLower(c)
			score := nameBonus
			for _, t := range tokens {
				cnt := strings.Count(low, t)
				if cnt > 3 {
					cnt = 3
				}
				score += cnt
			}
			if score <= 0 {
				continue
			}
			snip := c
			if rr := []rune(snip); len(rr) > 320 {
				snip = string(rr[:320]) + "…"
			}
			all = append(all, hit{h: KBHit{FileID: f.ID, Name: f.Name, Snippet: snip, Offset: chunkOffset, Score: score}})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].h.Score > all[j].h.Score })
	var out []KBHit
	perFile := map[string]int{}
	for _, x := range all {
		if len(out) >= limit {
			break
		}
		if perFile[x.h.FileID] >= 2 {
			continue
		}
		perFile[x.h.FileID]++
		out = append(out, x.h)
	}
	return out, nil
}
