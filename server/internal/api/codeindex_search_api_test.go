package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func apiTestSemanticVec(text string) []float32 {
	low := strings.ToLower(text)
	login, order := float32(0), float32(0)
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

func newFakeEmbeddingServer(t *testing.T) (*httptest.Server, *atomic.Int64, *atomic.Bool) {
	t.Helper()
	var calls atomic.Int64
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		if fail.Load() {
			writeErr(w, 500, "fake embedding upstream failure")
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-test-key" {
			writeErr(w, 401, "bad key")
			return
		}
		var in struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Model != "fake-embed" || len(in.Input) == 0 {
			writeErr(w, 400, "bad request")
			return
		}
		data := make([]map[string]any, 0, len(in.Input))
		for i, txt := range in.Input {
			data = append(data, map[string]any{"index": i, "embedding": apiTestSemanticVec(txt)})
		}
		writeJSON(w, 200, map[string]any{"object": "list", "data": data, "model": in.Model})
	}))
	t.Cleanup(srv.Close)
	return srv, &calls, &fail
}

func writeWorkspaceFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCodeSearchSettingsAndHybridHTTPFlow(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	a.allowPrivateModelURL = true
	root := workspace.Root(a.cfg.DataDir, u.ID)
	if err := workspace.EnsureRoot(root); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceFile(t, root, "auth/login.go", `package auth

// 登录限流：同一 IP 与账号连续失败后进入冷却
type LoginLimiter struct {
	MaxAttempts int
}

func (l *LoginLimiter) CheckLoginRateLimit(account string) bool {
	return l.MaxAttempts > 0
}
`)
	writeWorkspaceFile(t, root, "order/order.py", `class OrderService:
    """订单服务：创建订单并保存到数据库"""
    def create_order(self, user_id: int):
        return {"user_id": user_id}
`)

	embSrv, calls, embFail := newFakeEmbeddingServer(t)
	m, err := a.st.AddUserModel(store.UserModel{UserID: u.ID, Name: "fake-ep", BaseURL: embSrv.URL + "/v1", Key: "sk-test-key", Model: "chat"})
	if err != nil {
		t.Fatal(err)
	}

	// 默认设置：关闭，关键词模式，不联网。
	rec := httptest.NewRecorder()
	a.handleCodeIndexSettingsGet(rec, httptest.NewRequest("GET", "/api/code-index/settings", nil), u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"effective":false`) || !strings.Contains(rec.Body.String(), `"mode":"keyword"`) {
		t.Fatalf("default settings unexpected: %d %s", rec.Code, rec.Body.String())
	}

	putSettings := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("PUT", "/api/code-index/settings", bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		a.handleCodeIndexSettingsPut(rr, r, u)
		return rr
	}
	// 校验：开启但缺少模型/embedding 名、模型不存在、使用他人模型都应拒绝。
	for name, body := range map[string]string{
		"missing model":    `{"enabled":true,"embedding_model":"fake-embed"}`,
		"missing emb name": `{"enabled":true,"user_model_id":"` + m.ID + `"}`,
		"model not found":  `{"enabled":true,"user_model_id":"um-nope","embedding_model":"fake-embed"}`,
		"other user model": `{"enabled":true,"user_model_id":"__OTHER__","embedding_model":"fake-embed"}`,
	} {
		if name == "other user model" {
			u2, err := a.st.UpsertUser("other@example.com")
			if err != nil {
				t.Fatal(err)
			}
			m2, err := a.st.AddUserModel(store.UserModel{UserID: u2.ID, Name: "other", BaseURL: embSrv.URL + "/v1", Key: "sk-other", Model: "chat"})
			if err != nil {
				t.Fatal(err)
			}
			body = strings.ReplaceAll(body, "__OTHER__", m2.ID)
		}
		rr := putSettings(body)
		if rr.Code != 400 {
			t.Fatalf("%s: expected 400, got %d %s", name, rr.Code, rr.Body.String())
		}
	}

	// 开启 BYOK 向量检索。
	rr := putSettings(`{"enabled":true,"user_model_id":"` + m.ID + `","embedding_model":"fake-embed"}`)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"effective":true`) || !strings.Contains(rr.Body.String(), `"mode":"hybrid"`) {
		t.Fatalf("enable settings failed: %d %s", rr.Code, rr.Body.String())
	}

	// 测试 embedding 接口：真实请求一次，返回维度。
	rec = httptest.NewRecorder()
	a.handleCodeIndexEmbeddingTest(rec, httptest.NewRequest("POST", "/api/code-index/embedding/test", nil), u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"dim":3`) || calls.Load() != 1 {
		t.Fatalf("embedding test unexpected: %d %s calls=%d", rec.Code, rec.Body.String(), calls.Load())
	}

	// 智能体工具：search（未生成向量时退回关键词）→ embed → search（混合）。
	out := a.runCodeIndexTool(context.Background(), u, root, map[string]any{"action": "search", "query": "登录限流在哪"})
	if out.IsError || !strings.Contains(out.Output, "auth/login.go") || !strings.Contains(out.Output, "登录限流") || !strings.Contains(out.Output, "关键词检索") {
		t.Fatalf("tool search before embedding unexpected: %+v", out)
	}
	out = a.runCodeIndexTool(context.Background(), u, root, map[string]any{"action": "embed", "limit": 100})
	if out.IsError || !strings.Contains(out.Output, "待处理 0") || !strings.Contains(out.Output, "本次") {
		t.Fatalf("tool embed unexpected: %+v", out)
	}
	out = a.runCodeIndexTool(context.Background(), u, root, map[string]any{"action": "search", "query": "登录限流在哪"})
	if out.IsError || !strings.Contains(out.Output, "auth/login.go") || !strings.Contains(out.Output, "混合检索") {
		t.Fatalf("tool hybrid search unexpected: %+v", out)
	}

	// HTTP 搜索：混合模式返回 login.go + 向量分 + 混合来源。
	rec = httptest.NewRecorder()
	a.handleCodeIndexSearch(rec, httptest.NewRequest("GET", "/api/code-index/search?q="+url.QueryEscape("登录限流在哪")+"&limit=5", nil), u)
	if rec.Code != 200 {
		t.Fatalf("search API failed: %d %s", rec.Code, rec.Body.String())
	}
	var srep struct {
		Mode    string `json:"mode"`
		Warning string `json:"warning"`
		Results []struct {
			Path        string  `json:"path"`
			Line        int     `json:"line"`
			Symbol      string  `json:"symbol"`
			Source      string  `json:"source"`
			Score       float64 `json:"score"`
			VectorScore float64 `json:"vector_score"`
			Snippet     string  `json:"snippet"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &srep); err != nil {
		t.Fatal(err)
	}
	if srep.Mode != "hybrid" || len(srep.Results) == 0 || srep.Results[0].Path != "auth/login.go" || srep.Results[0].VectorScore <= 0.5 || srep.Results[0].Source != "hybrid" {
		t.Fatalf("hybrid API result unexpected: %s", rec.Body.String())
	}
	if srep.Results[0].Line < 3 || srep.Results[0].Line > 8 || !strings.Contains(srep.Results[0].Snippet, "登录限流") {
		t.Fatalf("result line/snippet unexpected: %+v", srep.Results[0])
	}

	// mode=keyword：即使开启 embedding 也不发 embedding 请求。
	before := calls.Load()
	rec = httptest.NewRecorder()
	a.handleCodeIndexSearch(rec, httptest.NewRequest("GET", "/api/code-index/search?q=loginRateLimit&mode=keyword", nil), u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"mode":"keyword"`) || calls.Load() != before {
		t.Fatalf("keyword search should not call embedding: %d %s calls=%d->%d", rec.Code, rec.Body.String(), before, calls.Load())
	}

	// 参数校验。
	for _, uq := range []string{"/api/code-index/search", "/api/code-index/search?q=x&mode=weird", "/api/code-index/search?q=x&path=../secret"} {
		rec = httptest.NewRecorder()
		a.handleCodeIndexSearch(rec, httptest.NewRequest("GET", uq, nil), u)
		if rec.Code != 400 {
			t.Fatalf("expected 400 for %s, got %d %s", uq, rec.Code, rec.Body.String())
		}
	}

	// 关闭向量检索：搜索不再联网，仍能用关键词返回结果。
	rr = putSettings(`{"enabled":false,"user_model_id":"` + m.ID + `","embedding_model":"fake-embed"}`)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"effective":false`) {
		t.Fatalf("disable settings failed: %d %s", rr.Code, rr.Body.String())
	}
	before = calls.Load()
	rec = httptest.NewRecorder()
	a.handleCodeIndexSearch(rec, httptest.NewRequest("GET", "/api/code-index/search?q="+url.QueryEscape("登录限流在哪"), nil), u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"mode":"keyword"`) || calls.Load() != before || !strings.Contains(rec.Body.String(), "auth/login.go") {
		t.Fatalf("disabled embedding search unexpected: %d %s calls=%d->%d", rec.Code, rec.Body.String(), before, calls.Load())
	}

	// 重新开启，但 embedding 上游故障：搜索应退回关键词且返回结果；embed 接口返回 502。
	rr = putSettings(`{"enabled":true,"user_model_id":"` + m.ID + `","embedding_model":"fake-embed"}`)
	if rr.Code != 200 {
		t.Fatalf("re-enable failed: %d %s", rr.Code, rr.Body.String())
	}
	embFail.Store(true)
	rec = httptest.NewRecorder()
	a.handleCodeIndexSearch(rec, httptest.NewRequest("GET", "/api/code-index/search?q="+url.QueryEscape("登录限流在哪"), nil), u)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"mode":"keyword"`) || !strings.Contains(rec.Body.String(), "已退回关键词检索") || !strings.Contains(rec.Body.String(), "auth/login.go") {
		t.Fatalf("embedding failure should fallback in API: %d %s", rec.Code, rec.Body.String())
	}
	// 新文件 + 上游失败时，embed 接口应返回 502 并带上错误信息。
	writeWorkspaceFile(t, root, "auth/new.go", "package auth\n// 新增限流逻辑\nfunc ExtraLimit() {}\n")
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/code-index/embed", bytes.NewBufferString(`{"limit":64}`))
	req.Header.Set("Content-Type", "application/json")
	a.handleCodeIndexEmbed(rec, req, u)
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), "生成代码向量失败") {
		t.Fatalf("embed API upstream error should be 502: %d %s", rec.Code, rec.Body.String())
	}
	embFail.Store(false)

	// 删除被引用的模型：语义搜索配置自动关闭。
	delReq := httptest.NewRequest("DELETE", "/api/user-models/"+m.ID, nil)
	delReq.SetPathValue("id", m.ID)
	rec = httptest.NewRecorder()
	a.handleDeleteUserModel(rec, delReq, u)
	if rec.Code != 200 {
		t.Fatalf("delete model failed: %d %s", rec.Code, rec.Body.String())
	}
	cfg, err := a.st.GetCodeSearchSettings(u.ID)
	if err != nil || cfg.Enabled || cfg.UserModelID != "" {
		t.Fatalf("settings should reset after deleting referenced model: %+v err=%v", cfg, err)
	}
	// 没有配置时调用 embed 接口应 400。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/code-index/embed", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	a.handleCodeIndexEmbed(rec, req, u)
	if rec.Code != 400 {
		t.Fatalf("embed without config should be 400: %d %s", rec.Code, rec.Body.String())
	}
}

func TestFriendlyEmbeddingHTTPError(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{400, "embedding 模型"}, {401, "鉴权失败"}, {404, "/embeddings"}, {429, "额度不足"}, {503, "暂时不可用"},
	} {
		if got := friendlyEmbeddingHTTPError(tc.status, nil); !strings.Contains(got, tc.want) {
			t.Fatalf("status %d: got %q want %q", tc.status, got, tc.want)
		}
	}
}

func TestParseEmbeddingResponseFormats(t *testing.T) {
	vecs, err := parseEmbeddingResponse([]byte(`{"data":[{"index":1,"embedding":[0,1]},{"index":0,"embedding":[1,0]}]}`), 2)
	if err != nil || len(vecs) != 2 || vecs[0][0] != 1 || vecs[1][1] != 1 {
		t.Fatalf("index ordering parse failed: %v %v", vecs, err)
	}
	vecs, err = parseEmbeddingResponse([]byte(`{"embeddings":[[0.5,0.5]]}`), 1)
	if err != nil || len(vecs) != 1 || vecs[0][0] != 0.5 {
		t.Fatalf("embeddings parse failed: %v %v", vecs, err)
	}
	vecs, err = parseEmbeddingResponse([]byte(`[[0.1,0.2]]`), 1)
	if err != nil || len(vecs) != 1 {
		t.Fatalf("array parse failed: %v %v", vecs, err)
	}
	if _, err := parseEmbeddingResponse([]byte(`{"data":[{"index":0,"embedding":[1]}]}`), 2); err == nil {
		t.Fatal("count mismatch should error")
	}
	if _, err := parseEmbeddingResponse([]byte(`{"foo":"bar"}`), 1); err == nil {
		t.Fatal("invalid format should error")
	}
}
