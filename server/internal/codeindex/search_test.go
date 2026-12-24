package codeindex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestTokenizeAndQueryTokens(t *testing.T) {
	toks := TokenizeCode("loginRateLimit 登录限流 / HTTPServer")
	for _, want := range []string{"loginratelimit", "login", "rate", "limit", "登录", "限流", "httpserver", "http", "server"} {
		found := false
		for _, tok := range toks {
			if tok == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("tokenizer missing %q in %v", want, toks)
		}
	}
	qt := QueryTokens("登录限流在哪 loginRateLimit 的")
	for _, bad := range []string{"在哪", "的"} {
		for _, tok := range qt {
			if tok == bad {
				t.Fatalf("query stopword %q should be dropped: %v", bad, qt)
			}
		}
	}
}

type fakeEmbedder struct {
	mu    sync.Mutex
	calls int
	texts int
	fail  error
	vec   func(string) []float32
}

func (f *fakeEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.texts += len(texts)
	if f.fail != nil {
		return nil, f.fail
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		if f.vec != nil {
			out[i] = f.vec(t)
			continue
		}
		out[i] = semanticFakeVec(t)
	}
	return out, nil
}

func semanticFakeVec(text string) []float32 {
	low := strings.ToLower(text)
	login := float32(0)
	order := float32(0)
	if strings.Contains(low, "登录") || strings.Contains(low, "login") || strings.Contains(low, "限流") || strings.Contains(low, "rate") {
		login = 1
	}
	if strings.Contains(low, "订单") || strings.Contains(low, "order") {
		order = 1
	}
	if login == 0 && order == 0 {
		return []float32{0.2, 0.2, 0.9}
	}
	return []float32{login, order, 0.1}
}

func writeTestFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeSearchRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, root, "auth/login.go", `package auth

// 登录限流：同一 IP 与账号连续失败后进入冷却
type LoginLimiter struct {
	MaxAttempts int
}

func (l *LoginLimiter) CheckLoginRateLimit(account string) bool {
	// 超过阈值就拒绝登录
	return l.MaxAttempts > 0
}
`)
	writeTestFile(t, root, "order/order.py", `class OrderService:
    """订单服务：创建订单并保存到数据库"""

    def create_order(self, user_id: int):
        # 这里处理订单入库
        return {"user_id": user_id, "status": "created"}
`)
	writeTestFile(t, root, "util/math.ts", `export function addNumbers(a: number, b: number) {
  return a + b
}
`)
	return root
}

func TestKeywordSearchChineseAndEnglish(t *testing.T) {
	root := makeSearchRepo(t)
	dbPath := DBPath(t.TempDir())
	rep, err := Build(dbPath, root, DefaultBuildOptions())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Chunks < 3 || rep.IndexedFiles != 3 {
		t.Fatalf("expected chunks for 3 files, got %+v", rep)
	}

	// 1) 中文自然语言（关闭 embedding）：靠中文注释与分词命中，返回文件与行号。
	srep, err := Search(context.Background(), dbPath, root, "登录限流在哪", SearchOptions{Mode: "keyword"})
	if err != nil {
		t.Fatal(err)
	}
	if srep.Mode != "keyword" || len(srep.Results) == 0 {
		t.Fatalf("expected keyword results, got %+v", srep)
	}
	top := srep.Results[0]
	if top.Path != "auth/login.go" {
		t.Fatalf("expected auth/login.go first, got %+v", srep.Results)
	}
	if top.Line < 3 || top.Line > 5 || !strings.Contains(top.Snippet, "登录限流") {
		t.Fatalf("expected line/snippet pointing at Chinese comment, got %+v", top)
	}
	if top.Symbol != "LoginLimiter" && !strings.Contains(top.Symbol, "CheckLoginRateLimit") {
		t.Fatalf("expected symbol metadata, got %+v", top)
	}

	// 2) 英文标识符 / camelCase 查询。
	for _, q := range []string{"checkLoginRateLimit", "loginRateLimit", "LoginLimiter"} {
		r, err := Search(context.Background(), dbPath, root, q, SearchOptions{Mode: "keyword", Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Results) == 0 || r.Results[0].Path != "auth/login.go" {
			t.Fatalf("query %q: expected auth/login.go first, got %+v", q, r.Results)
		}
	}

	// 3) path 前缀过滤只返回 order 下文件。
	r, err := Search(context.Background(), dbPath, root, "create_order 订单", SearchOptions{Mode: "keyword", PathPrefix: "order"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Results) == 0 || r.Results[0].Path != "order/order.py" {
		t.Fatalf("path filter failed: %+v", r.Results)
	}
	for _, res := range r.Results {
		if !strings.HasPrefix(res.Path, "order/") {
			t.Fatalf("unexpected path outside prefix: %+v", res)
		}
	}

	// 4) 没命中的查询返回空结果且不报错。
	r, err = Search(context.Background(), dbPath, root, "完全不存在的量子纠缠模块", SearchOptions{Mode: "keyword"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Results) != 0 {
		t.Fatalf("expected no results, got %+v", r.Results)
	}
}

func TestSearchUpdatesAndDeletesChunks(t *testing.T) {
	root := makeSearchRepo(t)
	dbPath := DBPath(t.TempDir())
	if _, err := Build(dbPath, root, DefaultBuildOptions()); err != nil {
		t.Fatal(err)
	}
	// 修改文件后旧中文注释应消失，新关键词可检索。
	writeTestFile(t, root, "auth/login.go", `package auth

// 验证码校验：检查一次性验证码
func VerifyCaptcha(code string) bool {
	return code != ""
}
`)
	if _, err := Build(dbPath, root, DefaultBuildOptions()); err != nil {
		t.Fatal(err)
	}
	old, err := Search(context.Background(), dbPath, root, "登录限流", SearchOptions{Mode: "keyword"})
	if err != nil {
		t.Fatal(err)
	}
	if len(old.Results) != 0 {
		t.Fatalf("old comment should be gone after rebuild: %+v", old.Results)
	}
	nw, err := Search(context.Background(), dbPath, root, "验证码校验", SearchOptions{Mode: "keyword"})
	if err != nil {
		t.Fatal(err)
	}
	if len(nw.Results) == 0 || nw.Results[0].Path != "auth/login.go" || nw.Results[0].Symbol != "VerifyCaptcha" {
		t.Fatalf("new symbol/comment not searchable: %+v", nw.Results)
	}
	// 删除文件后代码块和 FTS 记录一并清理。
	if err := os.Remove(filepath.Join(root, "auth", "login.go")); err != nil {
		t.Fatal(err)
	}
	rep, err := Build(dbPath, root, DefaultBuildOptions())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Removed != 1 {
		t.Fatalf("expected 1 removed file, got %+v", rep)
	}
	st, err := Status(dbPath, root)
	if err != nil {
		t.Fatal(err)
	}
	if st.Chunks == 0 || st.Chunks >= 3 {
		t.Fatalf("expected chunks cleaned after deletion, got %+v", st)
	}
	gone, err := Search(context.Background(), dbPath, root, "VerifyCaptcha", SearchOptions{Mode: "keyword"})
	if err != nil {
		t.Fatal(err)
	}
	if len(gone.Results) != 0 {
		t.Fatalf("deleted file should not be searchable: %+v", gone.Results)
	}
}

func TestHybridSearchByokEmbeddingLifecycle(t *testing.T) {
	root := makeSearchRepo(t)
	dbPath := DBPath(t.TempDir())
	if _, err := Build(dbPath, root, DefaultBuildOptions()); err != nil {
		t.Fatal(err)
	}
	// 没有 embedding 时请求 hybrid：退回关键词并给出提示。
	noEmb, err := Search(context.Background(), dbPath, root, "登录限流在哪", SearchOptions{Mode: "hybrid"})
	if err != nil {
		t.Fatal(err)
	}
	if noEmb.Mode != "keyword" || !strings.Contains(noEmb.Warning, "未配置 embedding") {
		t.Fatalf("hybrid without embedder should fallback: %+v", noEmb)
	}
	// 已配置 embedder 但尚未生成向量：不调用 embedding 查询，直接退回关键词并提示。
	emb := &fakeEmbedder{}
	before, err := Search(context.Background(), dbPath, root, "登录限流在哪", SearchOptions{Mode: "auto", Embedder: emb, EmbeddingModel: "fake-embed"})
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode != "keyword" || !strings.Contains(before.Warning, "还没有生成代码向量") {
		t.Fatalf("hybrid without stored embeddings should fallback: %+v", before)
	}
	if emb.calls != 0 {
		t.Fatalf("query embedding must not be sent when no code chunk has embeddings, calls=%d", emb.calls)
	}

	// 生成向量：limit 分批。
	rep1, err := EmbedPending(context.Background(), dbPath, root, "fake-embed", emb, 2)
	if err != nil {
		t.Fatal(err)
	}
	if rep1.Embedded != 2 || rep1.Pending <= 0 || rep1.Batches != 1 {
		t.Fatalf("expected partial embed batch, got %+v", rep1)
	}
	rep2, err := EmbedPending(context.Background(), dbPath, root, "fake-embed", emb, 100)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Pending != 0 || rep2.Embedded == 0 {
		t.Fatalf("expected remaining chunks embedded, got %+v", rep2)
	}
	st, err := GetEmbeddingStats(dbPath, root, "fake-embed")
	if err != nil {
		t.Fatal(err)
	}
	if st.Embedded != st.Total || st.Pending != 0 || st.Total < 3 {
		t.Fatalf("unexpected embedding stats: %+v", st)
	}

	// 混合检索：向量 + 关键词融合，“登录限流在哪”排到 auth/login.go。
	hrep, err := Search(context.Background(), dbPath, root, "登录限流在哪", SearchOptions{Mode: "auto", Embedder: emb, EmbeddingModel: "fake-embed", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if hrep.Mode != "hybrid" || len(hrep.Results) == 0 {
		t.Fatalf("expected hybrid results, got %+v", hrep)
	}
	top := hrep.Results[0]
	if top.Path != "auth/login.go" || top.VectorScore <= 0.5 || top.Source != "hybrid" {
		t.Fatalf("expected hybrid login result, got %+v", hrep.Results)
	}

	// 强制关键词模式：即使配置了 embedder 也不发请求、不走向量。
	emb.calls = 0
	krep, err := Search(context.Background(), dbPath, root, "登录限流在哪", SearchOptions{Mode: "keyword", Embedder: emb, EmbeddingModel: "fake-embed"})
	if err != nil {
		t.Fatal(err)
	}
	if krep.Mode != "keyword" || emb.calls != 0 || len(krep.Results) == 0 || krep.Results[0].VectorScore != 0 {
		t.Fatalf("keyword mode must stay local: rep=%+v calls=%d", krep, emb.calls)
	}

	// embedding 查询失败：自动退回关键词并给出警告。
	failing := &fakeEmbedder{fail: errors.New("upstream boom")}
	frep, err := Search(context.Background(), dbPath, root, "登录限流在哪", SearchOptions{Mode: "auto", Embedder: failing, EmbeddingModel: "fake-embed"})
	if err != nil {
		t.Fatal(err)
	}
	if frep.Mode != "keyword" || !strings.Contains(frep.Warning, "已退回关键词检索") || len(frep.Results) == 0 {
		t.Fatalf("embedding failure should fallback to keyword: %+v", frep)
	}

	// 切换 embedding 模型后旧向量失效：统计为待处理，旧模型向量不参与检索。
	st2, err := GetEmbeddingStats(dbPath, root, "other-embed")
	if err != nil {
		t.Fatal(err)
	}
	if st2.Embedded != 0 || st2.Pending != st.Total {
		t.Fatalf("new embedding model should start pending: %+v", st2)
	}
}

func TestEmbedPendingPreservesUnchangedChunksOnIncrementalBuild(t *testing.T) {
	root := makeSearchRepo(t)
	dbPath := DBPath(t.TempDir())
	if _, err := Build(dbPath, root, DefaultBuildOptions()); err != nil {
		t.Fatal(err)
	}
	emb := &fakeEmbedder{}
	if _, err := EmbedPending(context.Background(), dbPath, root, "fake-embed", emb, 100); err != nil {
		t.Fatal(err)
	}
	st1, _ := GetEmbeddingStats(dbPath, root, "fake-embed")
	// 只修改一个文件；其他文件的向量应保留，修改文件的向量应失效待补。
	writeTestFile(t, root, "util/math.ts", `export function multiplyNumbers(a: number, b: number) {
  return a * b
}
`)
	rep, err := Build(dbPath, root, DefaultBuildOptions())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Parsed != 1 || rep.Reused != 2 {
		t.Fatalf("expected incremental build, got %+v", rep)
	}
	st2, _ := GetEmbeddingStats(dbPath, root, "fake-embed")
	if st2.Embedded >= st1.Embedded || st2.Pending == 0 {
		t.Fatalf("changed file embeddings should be invalidated, old=%+v new=%+v", st1, st2)
	}
	if _, err := EmbedPending(context.Background(), dbPath, root, "fake-embed", emb, 100); err != nil {
		t.Fatal(err)
	}
	st3, _ := GetEmbeddingStats(dbPath, root, "fake-embed")
	if st3.Pending != 0 || st3.Embedded != st3.Total {
		t.Fatalf("expected re-embedded changed chunks: %+v", st3)
	}
}

func TestSearchEmptyQueryAndMissingIndex(t *testing.T) {
	root := makeSearchRepo(t)
	dbPath := DBPath(t.TempDir())
	if _, err := Search(context.Background(), dbPath, root, "", SearchOptions{}); err == nil {
		t.Fatal("empty query should error")
	}
	rep, err := Search(context.Background(), dbPath, root, "login", SearchOptions{Mode: "keyword"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Indexed || len(rep.Results) != 0 || rep.Warning == "" {
		t.Fatalf("missing index should return friendly empty report: %+v", rep)
	}
}

func TestLegacyIndexRebuildsChunksAutomatically(t *testing.T) {
	root := makeSearchRepo(t)
	dbPath := DBPath(t.TempDir())
	if _, err := Build(dbPath, root, DefaultBuildOptions()); err != nil {
		t.Fatal(err)
	}
	// 模拟 v1.5.0 旧索引：有文件/符号但没有代码块，chunk_version 为 0。
	db, err := openDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DELETE FROM ci_search_fts`, `DELETE FROM ci_chunks`, `UPDATE ci_roots SET chunk_version=0`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	rep, err := Build(dbPath, root, DefaultBuildOptions())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Parsed != rep.IndexedFiles || rep.Chunks < 3 || rep.Reused != 0 {
		t.Fatalf("legacy index should be reparsed to backfill chunks, got %+v", rep)
	}
	res, err := Search(context.Background(), dbPath, root, "登录限流", SearchOptions{Mode: "keyword"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Results) == 0 || res.Results[0].Path != "auth/login.go" {
		t.Fatalf("backfilled index should be searchable: %+v", res.Results)
	}
	// 再次构建应正常复用，不再全量重解析。
	rep2, err := Build(dbPath, root, DefaultBuildOptions())
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Parsed != 0 || rep2.Reused != rep2.IndexedFiles {
		t.Fatalf("second build after backfill should reuse all files, got %+v", rep2)
	}
}

func TestStrictIdentifierQueryRejectsPartialTokens(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "orders.go", "package orders\n\nfunc listOrders(page int) int { return page }\n")
	dbPath := DBPath(t.TempDir())
	if _, err := Build(dbPath, root, DefaultBuildOptions()); err != nil {
		t.Fatal(err)
	}
	// snake_case 的 create_order 不应被 list_orders 里的 order 子词误命中。
	r, err := Search(context.Background(), dbPath, root, "create_order", SearchOptions{Mode: "keyword"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Results) != 0 {
		t.Fatalf("create_order should not match listOrders: %+v", r.Results)
	}
	// 真正的标识符及其子词变体仍应命中。
	for _, q := range []string{"list_orders", "listOrders", "list"} {
		r, err := Search(context.Background(), dbPath, root, q, SearchOptions{Mode: "keyword"})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Results) == 0 || r.Results[0].Path != "orders.go" {
			t.Fatalf("query %q should match orders.go: %+v", q, r.Results)
		}
	}
	// 带空格的英文自然语言仍允许部分词命中。
	r, err = Search(context.Background(), dbPath, root, "create order", SearchOptions{Mode: "keyword"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Results) == 0 {
		t.Fatalf("natural language query should still allow partial matches: %+v", r.Results)
	}
}
