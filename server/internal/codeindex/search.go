package codeindex

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"
	"unicode"
)

// ---- 语义代码搜索（M2-2）：SQLite FTS5 关键词 + 可选 BYOK embedding 向量检索 ----

// Embedder 是用户自带 embedding 模型的最小接口；不持有平台密钥，只把代码块发给用户自己的模型地址。
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

type SearchOptions struct {
	Mode           string // auto | keyword | hybrid
	Embedder       Embedder
	EmbeddingModel string
	Limit          int
	PathPrefix     string
}

type SearchResult struct {
	Path         string  `json:"path"`
	Lang         string  `json:"lang"`
	StartLine    int     `json:"start_line"`
	EndLine      int     `json:"end_line"`
	Line         int     `json:"line"`
	Symbol       string  `json:"symbol,omitempty"`
	Kind         string  `json:"kind,omitempty"`
	Score        float64 `json:"score"`
	KeywordScore float64 `json:"keyword_score"`
	VectorScore  float64 `json:"vector_score"`
	Source       string  `json:"source"` // keyword | vector | hybrid
	Snippet      string  `json:"snippet"`
}

type SearchReport struct {
	Query            string         `json:"query"`
	Mode             string         `json:"mode"` // 实际使用的模式
	RequestedMode    string         `json:"requested_mode"`
	Indexed          bool           `json:"indexed"`
	Results          []SearchResult `json:"results"`
	TotalCandidates  int            `json:"total_candidates"`
	TotalChunks      int            `json:"total_chunks"`
	EmbeddedChunks   int            `json:"embedded_chunks"`
	PendingEmbedding int            `json:"pending_embedding"`
	Warning          string         `json:"warning,omitempty"`
	DurationMs       int64          `json:"duration_ms"`
}

type EmbedReport struct {
	Embedded   int    `json:"embedded"`
	Pending    int    `json:"pending"`
	Total      int    `json:"total"`
	Batches    int    `json:"batches"`
	Model      string `json:"model"`
	DurationMs int64  `json:"duration_ms"`
}

type EmbeddingStats struct {
	Total    int `json:"total"`
	Embedded int `json:"embedded"`
	Pending  int `json:"pending"`
}

type codeChunk struct {
	Path      string
	Lang      string
	StartLine int
	EndLine   int
	Symbol    string
	Kind      string
	Symbols   string
	Content   string
	Tokens    string
}

const (
	chunkMaxLines   = 80
	chunkMaxRunes   = 3600
	chunkOverlap    = 8
	embedBatchSize  = 32
	embedMaxInput   = 3500
	searchCandidate = 120
	vectorCandidate = 100
)

// TokenizeCode 把源码/自然语言切分成适合 FTS5 的词项：
// ASCII 标识符按 camelCase / snake_case / 路径分隔拆词并小写；中文切成单字 + 二元组，避免 unicode61 把整句当成一个词。
func TokenizeCode(text string) []string {
	var out []string
	var ascii []rune
	var cjk []rune
	flushASCII := func() {
		if len(ascii) == 0 {
			return
		}
		word := string(ascii)
		ascii = ascii[:0]
		out = append(out, splitASCIIWord(word)...)
	}
	flushCJK := func() {
		if len(cjk) == 0 {
			return
		}
		run := cjk
		cjk = nil
		for _, r := range run {
			out = append(out, string(r))
		}
		for i := 0; i+1 < len(run); i++ {
			out = append(out, string(run[i:i+2]))
		}
	}
	for _, r := range text {
		switch {
		case r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			flushCJK()
			ascii = append(ascii, r)
		case r >= 0x4E00 && r <= 0x9FFF:
			flushASCII()
			cjk = append(cjk, r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return out
}

func splitASCIIWord(word string) []string {
	if word == "" {
		return nil
	}
	var out []string
	add := func(s string) {
		s = strings.ToLower(s)
		if s == "" || isAllDigits(s) {
			return
		}
		if len([]rune(s)) >= 2 {
			out = append(out, s)
		}
	}
	add(word)
	// camelCase / PascalCase / 缩写词边界：loginRate / HTTPServer
	rs := []rune(word)
	start := 0
	for i := 1; i < len(rs); i++ {
		prev, cur := rs[i-1], rs[i]
		nextLower := i+1 < len(rs) && unicode.IsLower(rs[i+1])
		if (unicode.IsLower(prev) && unicode.IsUpper(cur)) ||
			(unicode.IsUpper(prev) && unicode.IsUpper(cur) && nextLower) ||
			(unicode.IsLetter(prev) && unicode.IsDigit(cur)) ||
			(unicode.IsDigit(prev) && unicode.IsLetter(cur)) {
			add(strings.ToLower(string(rs[start:i])))
			start = i
		}
	}
	add(strings.ToLower(string(rs[start:])))
	return out
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return len(s) > 0
}

func dedupeStrings(in []string, max int) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

var queryStopWords = map[string]bool{
	"the": true, "a": true, "an": true, "is": true, "are": true, "was": true, "were": true,
	"be": true, "been": true, "to": true, "of": true, "in": true, "on": true, "at": true,
	"for": true, "and": true, "or": true, "not": true, "with": true, "from": true, "by": true,
	"as": true, "it": true, "this": true, "that": true, "how": true, "what": true,
	"where": true, "which": true, "who": true, "when": true, "why": true, "do": true,
	"does": true, "did": true, "can": true, "could": true, "should": true, "would": true,
	"please": true, "find": true, "show": true, "me": true,
	"在哪": true, "哪里": true, "怎么": true, "如何": true, "什么": true, "请问": true,
	"帮我": true, "查找": true, "寻找": true, "一下": true, "哪儿": true, "位置": true,
	"的": true, "了": true, "吗": true, "呢": true, "是": true, "在": true,
}

// QueryTokens 从自然语言或标识符查询里提取用于检索与打分的词项（去停用词、去重）。
func QueryTokens(query string) []string {
	raw := TokenizeCode(query)
	out := make([]string, 0, len(raw))
	hasMulti := false
	for _, t := range raw {
		if queryStopWords[t] {
			continue
		}
		if len([]rune(t)) >= 2 {
			hasMulti = true
		}
		out = append(out, t)
	}
	// 查询里已经有二元/多字词时，单字只会带来噪声（例如“存在”“在”命中无关中文注释），统一丢掉。
	if hasMulti {
		filtered := out[:0]
		for _, t := range out {
			if len([]rune(t)) >= 2 {
				filtered = append(filtered, t)
			}
		}
		out = filtered
	}
	return dedupeStrings(out, 24)
}

func tokensJoined(tokens []string) string {
	return strings.Join(dedupeStrings(tokens, 0), " ")
}

func splitSourceLines(raw []byte) []string {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	// 去掉末尾换行造成的空行，但保留文件内部的空行。
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func countRunes(s string) int { return len([]rune(s)) }

// buildFileChunks 按行窗口切分源码，并把与窗口重叠的符号名/类型挂到代码块上。
func buildFileChunks(path, lang string, raw []byte, syms []Symbol) []codeChunk {
	lines := splitSourceLines(raw)
	if len(lines) == 0 {
		return nil
	}
	var out []codeChunk
	for start := 0; start < len(lines); {
		end := start + chunkMaxLines
		if end > len(lines) {
			end = len(lines)
		}
		// 按字符预算收缩窗口，至少保留 1 行。
		runeCount := 0
		for i := start; i < end; i++ {
			r := countRunes(lines[i]) + 1
			if i > start && runeCount+r > chunkMaxRunes {
				end = i
				break
			}
			runeCount += r
		}
		startLine, endLine := start+1, end
		var names []string
		primarySymbol, primaryKind := "", ""
		for _, s := range syms {
			if s.StartLine <= 0 {
				continue
			}
			if s.StartLine >= startLine && s.StartLine <= endLine || (s.StartLine <= startLine && s.EndLine >= startLine) {
				name := s.Name
				if s.Container != "" {
					name = s.Container + "." + s.Name
				}
				if primarySymbol == "" {
					primarySymbol, primaryKind = name, s.Kind
				}
				names = append(names, name, s.Kind)
			}
		}
		content := strings.TrimSpace(strings.Join(lines[start:end], "\n"))
		if content == "" {
			if end >= len(lines) {
				break
			}
			start = advanceChunkStart(start, end, len(lines))
			continue
		}
		tokens := tokensJoined(TokenizeCode(content))
		if tokens == "" {
			tokens = strings.ToLower(strings.TrimSpace(content))
		}
		out = append(out, codeChunk{
			Path: path, Lang: lang, StartLine: startLine, EndLine: endLine,
			Symbol: primarySymbol, Kind: primaryKind,
			Symbols: tokensJoined(append(names, path)),
			Content: content, Tokens: tokens,
		})
		if end >= len(lines) {
			break
		}
		start = advanceChunkStart(start, end, len(lines))
	}
	return out
}

func advanceChunkStart(start, end, total int) int {
	next := end - chunkOverlap
	if next <= start {
		next = end
	}
	if next >= total {
		return total
	}
	return next
}

func replaceFileChunks(ctx context.Context, tx *sql.Tx, root, path, lang string, raw []byte, syms []Symbol) error {
	if err := deleteFileChunks(ctx, tx, root, path); err != nil {
		return err
	}
	chunks := buildFileChunks(path, lang, raw, syms)
	if len(chunks) == 0 {
		return nil
	}
	insChunk, err := tx.PrepareContext(ctx, `INSERT INTO ci_chunks(root,path,lang,start_line,end_line,symbol,kind,content,tokens) VALUES(?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer insChunk.Close()
	insFTS, err := tx.PrepareContext(ctx, `INSERT INTO ci_search_fts(rowid,tokens,symbols,path) VALUES(?,?,?,?)`)
	if err != nil {
		return err
	}
	defer insFTS.Close()
	for _, c := range chunks {
		res, err := insChunk.ExecContext(ctx, root, c.Path, c.Lang, c.StartLine, c.EndLine, c.Symbol, c.Kind, c.Content, c.Tokens)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := insFTS.ExecContext(ctx, id, c.Tokens, tokensJoined(TokenizeCode(c.Symbols)), tokensJoined(TokenizeCode(path))); err != nil {
			return err
		}
	}
	return nil
}

func deleteFileChunks(ctx context.Context, tx *sql.Tx, root, path string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM ci_chunks WHERE root=? AND path=?`, root, path)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(ids) == 0 {
		return nil
	}
	delFTS, err := tx.PrepareContext(ctx, `DELETE FROM ci_search_fts WHERE rowid=?`)
	if err != nil {
		return err
	}
	defer delFTS.Close()
	delChunk, err := tx.PrepareContext(ctx, `DELETE FROM ci_chunks WHERE id=?`)
	if err != nil {
		return err
	}
	defer delChunk.Close()
	for _, id := range ids {
		if _, err := delFTS.ExecContext(ctx, id); err != nil {
			return err
		}
		if _, err := delChunk.ExecContext(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// ---- 向量编码 ----

func normalizeVec(v []float32) ([]float32, float64) {
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	norm = math.Sqrt(norm)
	if norm == 0 {
		return v, 0
	}
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(float64(x) / norm)
	}
	return out, norm
}

func encodeVec(v []float32) []byte {
	n, _ := normalizeVec(v)
	b := make([]byte, len(n)*4)
	for i, x := range n {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(x))
	}
	return b
}

func decodeVec(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

func dotVec(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

func embedInput(path, symbol, content string) string {
	head := "文件：" + path
	if symbol != "" {
		head += "\n符号：" + symbol
	}
	body := head + "\n" + content
	rs := []rune(body)
	if len(rs) > embedMaxInput {
		body = string(rs[:embedMaxInput])
	}
	return body
}

// GetEmbeddingStats 返回某个工作区代码块的向量化统计；model 为空时把所有向量视为待处理。
func GetEmbeddingStats(dbPath, root, model string) (EmbeddingStats, error) {
	var st EmbeddingStats
	canon, err := canonicalRoot(root)
	if err != nil {
		return st, err
	}
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	db, err := openDB(dbPath)
	if err != nil {
		return st, err
	}
	defer db.Close()
	_ = db.QueryRow(`SELECT COUNT(*) FROM ci_chunks WHERE root=?`, canon).Scan(&st.Total)
	if strings.TrimSpace(model) == "" {
		st.Pending = st.Total
		return st, nil
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM ci_chunks WHERE root=? AND embedding IS NOT NULL AND length(embedding)>0 AND embedding_model=?`, canon, model).Scan(&st.Embedded)
	st.Pending = st.Total - st.Embedded
	if st.Pending < 0 {
		st.Pending = 0
	}
	return st, nil
}

// EmbedPending 为尚未向量化（或切换了 embedding 模型后失效）的代码块分批生成向量。
// 只调用传入的 Embedder（用户自带模型）；limit 限制单次处理块数，避免一次请求过大。
func EmbedPending(ctx context.Context, dbPath, root, model string, emb Embedder, limit int) (EmbedReport, error) {
	rep := EmbedReport{Model: model}
	start := time.Now()
	canon, err := canonicalRoot(root)
	if err != nil {
		return rep, err
	}
	if emb == nil {
		return rep, errors.New("未配置 embedding 模型")
	}
	if strings.TrimSpace(model) == "" {
		return rep, errors.New("embedding 模型名称为空")
	}
	if limit <= 0 {
		limit = 64
	}
	if limit > 512 {
		limit = 512
	}
	lock := rootLock(canon)
	lock.Lock()
	defer lock.Unlock()
	db, err := openDB(dbPath)
	if err != nil {
		return rep, err
	}
	defer db.Close()

	rows, err := db.QueryContext(ctx, `SELECT id, path, symbol, content FROM ci_chunks
		WHERE root=? AND (embedding IS NULL OR length(embedding)=0 OR embedding_model<>?)
		ORDER BY path, start_line LIMIT ?`, canon, model, limit)
	if err != nil {
		return rep, err
	}
	type pendingChunk struct {
		id      int64
		path    string
		symbol  string
		content string
	}
	var pending []pendingChunk
	for rows.Next() {
		var p pendingChunk
		if err := rows.Scan(&p.id, &p.path, &p.symbol, &p.content); err != nil {
			rows.Close()
			return rep, err
		}
		pending = append(pending, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return rep, err
	}
	rows.Close()

	for i := 0; i < len(pending); i += embedBatchSize {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		end := i + embedBatchSize
		if end > len(pending) {
			end = len(pending)
		}
		batch := pending[i:end]
		inputs := make([]string, len(batch))
		for j, p := range batch {
			inputs[j] = embedInput(p.path, p.symbol, p.content)
		}
		vecs, err := emb.Embed(ctx, inputs)
		if err != nil {
			return rep, err
		}
		if len(vecs) != len(batch) {
			return rep, fmt.Errorf("embedding 服务返回了 %d 条向量，期望 %d 条", len(vecs), len(batch))
		}
		dim := len(vecs[0])
		if dim == 0 {
			return rep, errors.New("embedding 服务返回了空向量")
		}
		for _, v := range vecs {
			if len(v) != dim {
				return rep, errors.New("embedding 服务返回的向量维度不一致")
			}
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return rep, err
		}
		stmt, err := tx.PrepareContext(ctx, `UPDATE ci_chunks SET embedding=?, embedding_model=?, embedded_at=? WHERE id=?`)
		if err != nil {
			_ = tx.Rollback()
			return rep, err
		}
		now := time.Now().Unix()
		ok := true
		for j, p := range batch {
			if _, err := stmt.ExecContext(ctx, encodeVec(vecs[j]), model, now, p.id); err != nil {
				ok = false
				break
			}
		}
		stmt.Close()
		if !ok {
			_ = tx.Rollback()
			return rep, fmt.Errorf("写入向量失败")
		}
		if err := tx.Commit(); err != nil {
			return rep, err
		}
		rep.Batches++
		rep.Embedded += len(batch)
	}
	if st, err := GetEmbeddingStats(dbPath, canon, model); err == nil {
		rep.Pending = st.Pending
		rep.Total = st.Total
	}
	rep.DurationMs = time.Since(start).Milliseconds()
	return rep, nil
}

// ---- 关键词 / 混合检索 ----

type searchCand struct {
	id        int64
	path      string
	lang      string
	startLine int
	endLine   int
	symbol    string
	kind      string
	content   string
	tokensSet map[string]bool
	kwScore   float64
	vecScore  float64
	inKeyword bool
	inVector  bool
}

func tokenSetFromJoined(joined string) map[string]bool {
	m := make(map[string]bool)
	for _, t := range strings.Fields(joined) {
		m[t] = true
	}
	return m
}

func tokenMatch(set map[string]bool, tok string) bool {
	if set[tok] {
		return true
	}
	if len(tok) >= 3 && isASCII(tok) {
		for candidate := range set {
			if len(candidate) > len(tok) && strings.HasPrefix(candidate, tok) {
				return true
			}
		}
	}
	return false
}

func isASCII(s string) bool {
	for _, r := range s {
		if r >= 128 {
			return false
		}
	}
	return true
}

func keywordScoreFor(c *searchCand, qTokens []string, pathPrefix string) float64 {
	if len(qTokens) == 0 {
		return 0
	}
	if c.tokensSet == nil {
		c.tokensSet = tokenSetFromJoined(c.content)
	}
	symSet := tokenSetFromJoined(tokensJoined(TokenizeCode(c.symbol + " " + c.kind)))
	pathSet := tokenSetFromJoined(tokensJoined(TokenizeCode(c.path)))
	var sum, weight float64
	for _, t := range qTokens {
		w := 1.0
		if len([]rune(t)) == 1 {
			if isASCII(t) {
				continue
			}
			w = 0.35
		}
		weight += w
		switch {
		case tokenMatch(c.tokensSet, t):
			sum += w
		case tokenMatch(symSet, t):
			sum += w * 0.9
		case tokenMatch(pathSet, t):
			sum += w * 0.8
		}
	}
	if weight == 0 {
		return 0
	}
	return sum / weight
}

// strictIdentifierQuery 判断查询是否是一个完整的代码标识符/路径（无空格、无中文、至少两个分词）。
// 这类查询要求所有分词都在代码块/符号/路径里出现，避免查 create_order 时被 list_orders 的 order 子词误命中。
func strictIdentifierQuery(query string, qTokens []string) bool {
	if len(qTokens) < 2 {
		return false
	}
	for _, r := range query {
		if r >= 128 || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return false
		}
		if !(r == '_' || r == '-' || r == '.' || r == '/' || r == ':' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

func allQueryTokensMatch(c *searchCand, qTokens []string) bool {
	if len(qTokens) == 0 {
		return false
	}
	if c.tokensSet == nil {
		c.tokensSet = tokenSetFromJoined(c.content)
	}
	symSet := tokenSetFromJoined(tokensJoined(TokenizeCode(c.symbol + " " + c.kind)))
	pathSet := tokenSetFromJoined(tokensJoined(TokenizeCode(c.path)))
	for _, t := range qTokens {
		if !tokenMatch(c.tokensSet, t) && !tokenMatch(symSet, t) && !tokenMatch(pathSet, t) {
			return false
		}
	}
	return true
}

func ftsExpr(qTokens []string) string {
	parts := make([]string, 0, len(qTokens))
	for _, t := range qTokens {
		if t == "" {
			continue
		}
		if isASCII(t) && len(t) >= 3 {
			parts = append(parts, `"`+t+`"*`)
		} else {
			parts = append(parts, `"`+t+`"`)
		}
	}
	return strings.Join(parts, " OR ")
}

func clausePath(prefix string) string {
	if prefix == "" {
		return ""
	}
	return ` AND (c.path=? OR c.path LIKE ? ESCAPE '\')`
}

func pathArgs(prefix string) []any {
	if prefix == "" {
		return nil
	}
	return []any{prefix, escapeLike(prefix) + "/%"}
}

func scanCand(scanner interface{ Scan(...any) error }) (searchCand, error) {
	var c searchCand
	var tokens string
	err := scanner.Scan(&c.id, &c.path, &c.lang, &c.startLine, &c.endLine, &c.symbol, &c.kind, &c.content, &tokens)
	if err == nil {
		c.tokensSet = tokenSetFromJoined(tokens)
	}
	return c, err
}

// Search 在工作区代码块上做关键词（FTS5）或混合（FTS5 + BYOK embedding）检索。
// 关键词模式完全本地、不联网，embedding 关闭或调用失败时自动退回关键词模式。
func Search(ctx context.Context, dbPath, root, query string, opts SearchOptions) (SearchReport, error) {
	start := time.Now()
	query = strings.TrimSpace(query)
	rep := SearchReport{Query: query, Results: []SearchResult{}}
	if query == "" {
		return rep, errors.New("查询内容为空")
	}
	canon, err := canonicalRoot(root)
	if err != nil {
		return rep, err
	}
	if opts.Limit <= 0 {
		opts.Limit = 8
	}
	if opts.Limit > 30 {
		opts.Limit = 30
	}
	pathPrefix := normPathPrefix(opts.PathPrefix)
	reqMode := strings.ToLower(strings.TrimSpace(opts.Mode))
	if reqMode == "" {
		reqMode = "auto"
	}
	rep.RequestedMode = reqMode
	mode := "keyword"
	if reqMode != "keyword" && opts.Embedder != nil && strings.TrimSpace(opts.EmbeddingModel) != "" {
		mode = "hybrid"
	}
	if reqMode == "hybrid" && mode == "keyword" {
		rep.Warning = "未开启或未配置 embedding 模型，已使用关键词检索"
	}
	rep.Mode = mode

	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		rep.Warning = "代码索引尚未建立，请先调用 codeindex build 或直接发起一次代码搜索"
		rep.DurationMs = time.Since(start).Milliseconds()
		return rep, nil
	}
	db, err := openDB(dbPath)
	if err != nil {
		return rep, err
	}
	defer db.Close()
	rep.Indexed = true
	var totalChunks int
	_ = db.QueryRow(`SELECT COUNT(*) FROM ci_chunks WHERE root=?`, canon).Scan(&totalChunks)
	rep.TotalChunks = totalChunks
	var pendingModel string
	if mode == "hybrid" {
		pendingModel = opts.EmbeddingModel
	}
	embStats, _ := embeddingStatsDB(db, canon, pendingModel)
	rep.EmbeddedChunks = embStats.Embedded
	rep.PendingEmbedding = embStats.Pending
	if totalChunks == 0 {
		rep.Warning = "索引里还没有可检索的代码块（工作区可能没有受支持的源码文件）"
		rep.DurationMs = time.Since(start).Milliseconds()
		return rep, nil
	}

	qTokens := QueryTokens(query)
	strictIdent := strictIdentifierQuery(query, qTokens)
	cands := map[int64]*searchCand{}
	var ftsWarning string

	// 1) FTS5 关键词候选
	if expr := ftsExpr(qTokens); expr != "" {
		q := `SELECT c.id,c.path,c.lang,c.start_line,c.end_line,c.symbol,c.kind,c.content,c.tokens
			FROM ci_search_fts JOIN ci_chunks c ON c.id=ci_search_fts.rowid
			WHERE ci_search_fts MATCH ? AND c.root=?` + clausePath(pathPrefix) + `
			ORDER BY bm25(ci_search_fts, 2.0, 4.0, 1.5), c.path, c.start_line LIMIT ?`
		args := []any{expr, canon}
		args = append(args, pathArgs(pathPrefix)...)
		args = append(args, searchCandidate)
		rows, qerr := db.QueryContext(ctx, q, args...)
		if qerr != nil {
			ftsWarning = "FTS 关键词查询失败，已退回子串匹配：" + qerr.Error()
		} else {
			for rows.Next() {
				c, err := scanCand(rows)
				if err != nil {
					rows.Close()
					return rep, err
				}
				cc := c
				cands[cc.id] = &cc
			}
			rows.Close()
		}
	}

	// 2) 子串兜底：FTS 没有命中（或命中很少）时，用原始查询补充 LIKE 候选，覆盖短词/特殊符号。
	if len(cands) < 3 || ftsWarning != "" || len(qTokens) == 0 {
		like := "%" + escapeLike(query) + "%"
		q := `SELECT c.id,c.path,c.lang,c.start_line,c.end_line,c.symbol,c.kind,c.content,c.tokens
			FROM ci_chunks c WHERE c.root=? AND (c.content LIKE ? ESCAPE '\' OR c.symbol LIKE ? ESCAPE '\' OR c.path LIKE ? ESCAPE '\')` + clausePath(pathPrefix) + `
			ORDER BY c.path, c.start_line LIMIT 40`
		args := []any{canon, like, like, like}
		args = append(args, pathArgs(pathPrefix)...)
		rows, qerr := db.QueryContext(ctx, q, args...)
		if qerr == nil {
			for rows.Next() {
				c, err := scanCand(rows)
				if err != nil {
					rows.Close()
					return rep, err
				}
				if _, ok := cands[c.id]; !ok {
					cc := c
					cands[cc.id] = &cc
				}
			}
			rows.Close()
		}
	}

	// 3) 关键词打分；完整标识符查询要求所有分词都命中，过滤只命中子词的候选。
	for _, c := range cands {
		if strictIdent && !allQueryTokensMatch(c, qTokens) {
			continue
		}
		c.kwScore = keywordScoreFor(c, qTokens, pathPrefix)
		c.inKeyword = true
	}

	// 4) 向量召回（可选）
	hybridActive := false
	if mode == "hybrid" {
		if embStats.Embedded == 0 {
			rep.Warning = "还没有生成代码向量（可先调用 codeindex action=embed 生成），当前使用关键词检索"
			rep.PendingEmbedding = embStats.Pending
			rep.EmbeddedChunks = embStats.Embedded
		} else {
			vecs, verr := opts.Embedder.Embed(ctx, []string{query})
			if verr != nil {
				rep.Warning = "向量查询失败，已退回关键词检索：" + errTextShort(verr)
			} else if len(vecs) != 1 || len(vecs[0]) == 0 {
				rep.Warning = "embedding 服务返回的查询向量无效，已退回关键词检索"
			} else {
				qvec, _ := normalizeVec(vecs[0])
				vecCands, verr := vectorCandidates(ctx, db, canon, opts.EmbeddingModel, pathPrefix, qvec, vectorCandidate)
				if verr != nil {
					rep.Warning = "向量检索失败，已退回关键词检索：" + errTextShort(verr)
				} else {
					hybridActive = true
					for _, vc := range vecCands {
						c := cands[vc.id]
						if c == nil {
							c = &vc
							c.tokensSet = tokenSetFromJoined(c.content) // 仅用内容做关键词兜底
							cands[c.id] = c
						}
						c.vecScore = vc.vecScore
						c.inVector = true
					}
				}
			}
		}
	}

	// 5) 融合排序
	type scored struct {
		c      *searchCand
		score  float64
		source string
	}
	var list []scored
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
				if c.kwScore <= 0 {
					continue
				}
				score = 0.35 * c.kwScore
				source = "keyword"
			}
		} else {
			rawHit := strings.Contains(strings.ToLower(c.content), strings.ToLower(query)) ||
				strings.Contains(strings.ToLower(c.path), strings.ToLower(query)) ||
				strings.Contains(strings.ToLower(c.symbol), strings.ToLower(query))
			if !rawHit && c.kwScore < 0.12 {
				// 只有零星单字/噪声命中的候选不算结果，避免中文查询返回无关文件。
				continue
			}
			score = c.kwScore
			if score == 0 {
				score = 0.05 // 原始子串命中但分词未覆盖
			}
			source = "keyword"
		}
		c.kwScore = round4(c.kwScore)
		c.vecScore = round4(c.vecScore)
		list = append(list, scored{c: c, score: score, source: source})
	}
	rep.TotalCandidates = len(list)
	sort.SliceStable(list, func(i, j int) bool {
		if math.Abs(list[i].score-list[j].score) > 1e-9 {
			return list[i].score > list[j].score
		}
		if list[i].c.path != list[j].c.path {
			return list[i].c.path < list[j].c.path
		}
		return list[i].c.startLine < list[j].c.startLine
	})
	if len(list) > opts.Limit {
		list = list[:opts.Limit]
	}
	for _, s := range list {
		c := s.c
		line, snippet := buildSnippet(c.content, c.startLine, query, qTokens)
		rep.Results = append(rep.Results, SearchResult{
			Path: c.path, Lang: c.lang, StartLine: c.startLine, EndLine: c.endLine, Line: line,
			Symbol: c.symbol, Kind: c.kind,
			Score: round4(s.score), KeywordScore: c.kwScore, VectorScore: c.vecScore,
			Source: s.source, Snippet: snippet,
		})
	}
	if rep.Warning == "" && ftsWarning != "" {
		rep.Warning = ftsWarning
	}
	if mode == "hybrid" && !hybridActive && rep.Warning == "" {
		rep.Warning = "向量检索不可用，已使用关键词检索"
	}
	rep.Mode = "keyword"
	if hybridActive {
		rep.Mode = "hybrid"
	}
	rep.DurationMs = time.Since(start).Milliseconds()
	return rep, nil
}

func embeddingStatsDB(db *sql.DB, canon, model string) (EmbeddingStats, error) {
	var st EmbeddingStats
	_ = db.QueryRow(`SELECT COUNT(*) FROM ci_chunks WHERE root=?`, canon).Scan(&st.Total)
	if strings.TrimSpace(model) == "" {
		st.Pending = st.Total
		return st, nil
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM ci_chunks WHERE root=? AND embedding IS NOT NULL AND length(embedding)>0 AND embedding_model=?`, canon, model).Scan(&st.Embedded)
	st.Pending = st.Total - st.Embedded
	if st.Pending < 0 {
		st.Pending = 0
	}
	return st, nil
}

func vectorCandidates(ctx context.Context, db *sql.DB, canon, model, pathPrefix string, qvec []float32, top int) ([]searchCand, error) {
	q := `SELECT c.id,c.path,c.lang,c.start_line,c.end_line,c.symbol,c.kind,c.content,c.tokens,c.embedding
		FROM ci_chunks c WHERE c.root=? AND c.embedding IS NOT NULL AND length(c.embedding)>0 AND c.embedding_model=?` + clausePath(pathPrefix) + `
		LIMIT 50000`
	args := []any{canon, model}
	args = append(args, pathArgs(pathPrefix)...)
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []searchCand
	for rows.Next() {
		var c searchCand
		var tokens string
		var embBlob []byte
		if err := rows.Scan(&c.id, &c.path, &c.lang, &c.startLine, &c.endLine, &c.symbol, &c.kind, &c.content, &tokens, &embBlob); err != nil {
			return nil, err
		}
		vec := decodeVec(embBlob)
		if len(vec) != len(qvec) {
			continue
		}
		c.tokensSet = tokenSetFromJoined(tokens)
		c.vecScore = dotVec(qvec, vec)
		all = append(all, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].vecScore > all[j].vecScore })
	if len(all) > top {
		all = all[:top]
	}
	return all, nil
}

func buildSnippet(content string, startLine int, query string, qTokens []string) (int, string) {
	lines := strings.Split(content, "\n")
	best := 0
	qLower := strings.ToLower(query)
	// 优先整句命中，其次按查询词项命中行。
	for i, ln := range lines {
		if qLower != "" && strings.Contains(strings.ToLower(ln), qLower) {
			best = i
			goto found
		}
	}
	for i, ln := range lines {
		low := strings.ToLower(ln)
		for _, t := range qTokens {
			if len([]rune(t)) >= 2 && strings.Contains(low, t) {
				best = i
				goto found
			}
		}
	}
found:
	from := best - 1
	if from < 0 {
		from = 0
	}
	to := best + 5
	if to > len(lines) {
		to = len(lines)
	}
	var b strings.Builder
	for i := from; i < to; i++ {
		ln := lines[i]
		if r := []rune(ln); len(r) > 220 {
			ln = string(r[:220]) + "…"
		}
		if i > from {
			b.WriteString("\n")
		}
		b.WriteString(ln)
	}
	out := strings.TrimSpace(b.String())
	if rs := []rune(out); len(rs) > 900 {
		out = string(rs[:900]) + "…"
	}
	return startLine + best, out
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

func errTextShort(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if rs := []rune(s); len(rs) > 160 {
		return string(rs[:160]) + "…"
	}
	return s
}
