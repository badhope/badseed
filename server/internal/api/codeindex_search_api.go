package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"badseed.local/internal/codeindex"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// ---- 代码语义搜索（M2-2）：FTS5 关键词 + 可选 BYOK embedding ----

type codeSearchEffective struct {
	Effective bool
	Reason    string
	Model     store.UserModel
}

// codeSearchAvailability 判断用户当前是否具备向量检索能力；不发起网络请求。
func (a *API) codeSearchAvailability(u store.User, cfg store.CodeSearchSettings) codeSearchEffective {
	var out codeSearchEffective
	if !cfg.Enabled {
		out.Reason = "向量检索未开启，当前使用关键词检索"
		return out
	}
	if strings.TrimSpace(cfg.UserModelID) == "" || strings.TrimSpace(cfg.EmbeddingModel) == "" {
		out.Reason = "向量检索配置不完整：需要选择模型来源并填写 embedding 模型名称"
		return out
	}
	m, err := a.st.GetUserModel(u.ID, cfg.UserModelID)
	if err != nil {
		out.Reason = "配置的模型来源已被删除，请重新选择"
		return out
	}
	if err := validModelBaseURL(m.BaseURL, a.allowPrivateModelURL); err != nil {
		out.Reason = "模型接口地址无效：" + err.Error()
		return out
	}
	out.Effective = true
	out.Model = m
	return out
}

func (a *API) codeSearchSettingsView(u store.User, cfg store.CodeSearchSettings) map[string]any {
	eff := a.codeSearchAvailability(u, cfg)
	root := workspace.Root(a.cfg.DataDir, u.ID)
	modelName := ""
	if eff.Effective {
		modelName = cfg.EmbeddingModel
	}
	stats, _ := codeindex.GetEmbeddingStats(codeIndexDBPath(a.cfg.DataDir), root, modelName)
	mode := "keyword"
	if eff.Effective {
		mode = "hybrid"
	}
	view := map[string]any{
		"enabled":         cfg.Enabled,
		"user_model_id":   cfg.UserModelID,
		"embedding_model": cfg.EmbeddingModel,
		"updated_at":      cfg.UpdatedAt,
		"effective":       eff.Effective,
		"reason":          eff.Reason,
		"mode":            mode,
		"stats":           stats,
	}
	if m, err := a.st.GetUserModel(u.ID, cfg.UserModelID); err == nil {
		view["user_model"] = map[string]any{"id": m.ID, "name": m.Name, "base_url": m.BaseURL, "model": m.Model, "key_hint": m.KeyHint}
	}
	return view
}

// handleCodeIndexSettingsGet 返回当前账号的语义代码搜索设置与向量化统计（不含密钥）。
func (a *API) handleCodeIndexSettingsGet(w http.ResponseWriter, r *http.Request, u store.User) {
	cfg, err := a.st.GetCodeSearchSettings(u.ID)
	if err != nil {
		writeErr(w, 500, "读取代码搜索设置失败")
		return
	}
	writeJSON(w, 200, map[string]any{"settings": a.codeSearchSettingsView(u, cfg)})
}

// handleCodeIndexSettingsPut 保存语义代码搜索设置；默认关闭，只有用户显式开启才会把代码块发给自己的 embedding 模型。
func (a *API) handleCodeIndexSettingsPut(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Enabled        bool   `json:"enabled"`
		UserModelID    string `json:"user_model_id"`
		EmbeddingModel string `json:"embedding_model"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.UserModelID = strings.TrimSpace(in.UserModelID)
	in.EmbeddingModel = strings.TrimSpace(in.EmbeddingModel)
	if len([]rune(in.EmbeddingModel)) > 120 {
		writeErr(w, 400, "embedding 模型名称太长")
		return
	}
	if in.Enabled {
		if in.UserModelID == "" {
			writeErr(w, 400, "开启向量检索前，请先选择模型来源（接口地址与 Key 复用你已保存的模型）")
			return
		}
		if in.EmbeddingModel == "" {
			writeErr(w, 400, "开启向量检索前，请填写 embedding 模型名称，例如 text-embedding-v3、bge-m3")
			return
		}
		m, err := a.st.GetUserModel(u.ID, in.UserModelID)
		if err != nil {
			writeErr(w, 400, "模型来源不存在，请先在「我的模型」里添加")
			return
		}
		if err := validModelBaseURL(m.BaseURL, a.allowPrivateModelURL); err != nil {
			writeErr(w, 400, "这个模型来源的接口地址无效："+err.Error())
			return
		}
	} else if in.UserModelID != "" {
		if _, err := a.st.GetUserModel(u.ID, in.UserModelID); err != nil {
			in.UserModelID = ""
		}
	}
	cfg, err := a.st.SetCodeSearchSettings(store.CodeSearchSettings{
		UserID: u.ID, Enabled: in.Enabled, UserModelID: in.UserModelID, EmbeddingModel: in.EmbeddingModel,
	})
	if err != nil {
		writeErr(w, 500, "保存代码搜索设置失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "settings": a.codeSearchSettingsView(u, cfg)})
}

// apiCodeEmbedder 把用户自带的 OpenAI 兼容 /embeddings 接口适配成 codeindex.Embedder。
type apiCodeEmbedder struct {
	a       *API
	model   store.UserModel
	embName string
}

func (e *apiCodeEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return e.a.embedTextsOpenAI(ctx, e.model, e.embName, texts)
}

func (a *API) codeSearchEmbedder(u store.User) (*apiCodeEmbedder, store.CodeSearchSettings, codeSearchEffective) {
	cfg, _ := a.st.GetCodeSearchSettings(u.ID)
	eff := a.codeSearchAvailability(u, cfg)
	if !eff.Effective {
		return nil, cfg, eff
	}
	return &apiCodeEmbedder{a: a, model: eff.Model, embName: cfg.EmbeddingModel}, cfg, eff
}

func normalizeEmbeddingBaseURL(raw string) string {
	b := strings.TrimRight(strings.TrimSpace(raw), "/")
	b = strings.TrimSuffix(b, "/embeddings")
	b = strings.TrimSuffix(b, "/chat/completions")
	return strings.TrimRight(b, "/")
}

func embeddingBaseCandidates(raw string) []string {
	b := normalizeEmbeddingBaseURL(raw)
	if b == "" {
		return nil
	}
	out := []string{b}
	if !strings.HasSuffix(strings.ToLower(b), "/v1") {
		out = append(out, b+"/v1")
	}
	return out
}

// embedTextsOpenAI 调用用户自己的 OpenAI 兼容 /embeddings 接口；只使用该模型保存的地址与 Key，不落盘明文向量来源以外的信息。
func (a *API) embedTextsOpenAI(ctx context.Context, m store.UserModel, modelName string, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if err := validModelBaseURL(m.BaseURL, a.allowPrivateModelURL); err != nil {
		return nil, fmt.Errorf("模型接口地址无效：%w", err)
	}
	body, _ := json.Marshal(map[string]any{"model": modelName, "input": texts})
	var resp *http.Response
	var raw []byte
	var lastStatus int
	for _, base := range embeddingBaseCandidates(m.BaseURL) {
		req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/embeddings", bytes.NewReader(body))
		if err != nil {
			return nil, errors.New("接口地址格式不对")
		}
		req.Header.Set("Content-Type", "application/json")
		if m.Key != "" {
			req.Header.Set("Authorization", "Bearer "+m.Key)
		}
		r2, err := a.ownHTTPClient().Do(req)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				return nil, errors.New("embedding 请求超时，模型服务响应太慢或正在排队")
			}
			return nil, fmt.Errorf("连不上 embedding 接口：%s", clientErrText(err))
		}
		b2, rerr := io.ReadAll(io.LimitReader(r2.Body, 32<<20))
		r2.Body.Close()
		if rerr != nil {
			return nil, fmt.Errorf("读取 embedding 响应失败：%s", clientErrText(rerr))
		}
		if r2.StatusCode == 404 || r2.StatusCode == 405 {
			lastStatus = r2.StatusCode
			continue
		}
		resp, raw = r2, b2
		break
	}
	if resp == nil {
		if lastStatus != 0 {
			return nil, fmt.Errorf("这个模型地址下没有 /embeddings 接口（HTTP %d）：请确认服务商支持 embedding，且接口地址以 /v1 结尾", lastStatus)
		}
		return nil, errors.New("连不上 embedding 接口，请检查地址")
	}
	if resp.StatusCode != 200 {
		return nil, errors.New(friendlyEmbeddingHTTPError(resp.StatusCode, raw))
	}
	return parseEmbeddingResponse(raw, len(texts))
}

// friendlyEmbeddingHTTPError 与对话接口的错误提示分开，避免把 embedding 失败误报成“模型不支持对话接口”。
func friendlyEmbeddingHTTPError(status int, raw []byte) string {
	low := strings.ToLower(string(raw))
	switch {
	case status == 401 || status == 403 || strings.Contains(low, "invalid api key") || strings.Contains(low, "authentication"):
		return "鉴权失败：API Key 无效、已过期，或没有访问这个 embedding 模型的权限"
	case status == 404 || strings.Contains(low, "model_not_found") || strings.Contains(low, "does not exist"):
		return "接口或模型不存在：请确认模型服务支持 /embeddings 接口（接口地址通常以 /v1 结尾），且模型 ID 是 embedding 模型"
	case status == 429 || strings.Contains(low, "insufficient_quota") || strings.Contains(low, "rate limit") || strings.Contains(low, "quota"):
		return "embedding 接口提示额度不足或请求过于频繁，请检查该平台的余额/限流后重试"
	case status >= 500:
		return fmt.Sprintf("embedding 接口暂时不可用（HTTP %d），请稍后重试", status)
	case status == 400:
		return "embedding 接口拒绝了请求（HTTP 400）：请确认填写的模型 ID 是 embedding 模型并支持 /embeddings 接口，同时检查代码块长度是否超出模型限制"
	}
	return fmt.Sprintf("embedding 接口返回异常（HTTP %d），请检查接口地址、embedding 模型 ID 与 Key", status)
}

func parseEmbeddingResponse(raw []byte, expect int) ([][]float32, error) {
	// 标准 OpenAI 格式：{"data":[{"embedding":[...],"index":0}]}；也兼容 {"embeddings":[[...]]} 以及直接数组。
	var openai struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
			Index     *int      `json:"index"`
		} `json:"data"`
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := json.Unmarshal(raw, &openai); err == nil {
		if len(openai.Data) > 0 {
			items := openai.Data
			// 有 index 时按 index 排序，保证顺序和输入一致。
			if items[0].Index != nil {
				sort.SliceStable(items, func(i, j int) bool {
					ii, jj := 0, 0
					if items[i].Index != nil {
						ii = *items[i].Index
					}
					if items[j].Index != nil {
						jj = *items[j].Index
					}
					return ii < jj
				})
			}
			out := make([][]float32, 0, len(items))
			for _, it := range items {
				if len(it.Embedding) == 0 {
					continue
				}
				out = append(out, it.Embedding)
			}
			if len(out) != expect {
				return nil, fmt.Errorf("embedding 服务返回了 %d 条向量，期望 %d 条", len(out), expect)
			}
			return out, nil
		}
		if len(openai.Embeddings) > 0 {
			if len(openai.Embeddings) != expect {
				return nil, fmt.Errorf("embedding 服务返回了 %d 条向量，期望 %d 条", len(openai.Embeddings), expect)
			}
			return openai.Embeddings, nil
		}
	}
	var arr [][]float32
	if err := json.Unmarshal(raw, &arr); err == nil && len(arr) > 0 {
		if len(arr) != expect {
			return nil, fmt.Errorf("embedding 服务返回了 %d 条向量，期望 %d 条", len(arr), expect)
		}
		return arr, nil
	}
	return nil, errors.New("接口有响应，但返回格式不像 OpenAI 兼容的 /embeddings")
}

// handleCodeIndexSearch 是语义/关键词代码搜索 HTTP 接口；自动先做一次增量索引。
func (a *API) handleCodeIndexSearch(w http.ResponseWriter, r *http.Request, u store.User) {
	q := strings.TrimSpace(firstNonEmpty(r.URL.Query().Get("q"), r.URL.Query().Get("query")))
	if q == "" {
		writeJSON(w, 400, map[string]any{"error": "缺少查询内容 q"})
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	limit := codeIndexQueryInt(r, "limit", 8)
	if limit > 30 {
		limit = 30
	}
	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	if mode == "" {
		mode = "auto"
	}
	if mode != "auto" && mode != "keyword" && mode != "hybrid" {
		writeJSON(w, 400, map[string]any{"error": "mode 只支持 auto / keyword / hybrid"})
		return
	}
	pathPrefix := strings.TrimSpace(r.URL.Query().Get("path"))
	if strings.Contains(pathPrefix, "..") {
		writeJSON(w, 400, map[string]any{"error": "path 不能包含 .."})
		return
	}
	dbPath := codeIndexDBPath(a.cfg.DataDir)
	if _, err := codeindex.BuildContext(r.Context(), dbPath, root, codeindex.DefaultBuildOptions()); err != nil {
		writeJSON(w, 500, map[string]any{"error": "构建代码索引失败：" + err.Error()})
		return
	}
	var embedder *apiCodeEmbedder
	if mode != "keyword" {
		emb, _, eff := a.codeSearchEmbedder(u)
		if eff.Effective {
			embedder = emb
		}
	}
	opts := codeindex.SearchOptions{Mode: mode, Limit: limit, PathPrefix: pathPrefix}
	if embedder != nil {
		opts.Embedder = embedder
		opts.EmbeddingModel = embedder.embName
	}
	sctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	rep, err := codeindex.Search(sctx, dbPath, root, q, opts)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			writeJSON(w, 499, map[string]any{"error": "搜索已取消"})
			return
		}
		writeJSON(w, 500, map[string]any{"error": "代码搜索失败：" + err.Error()})
		return
	}
	writeJSON(w, 200, rep)
}

// handleCodeIndexEmbed 为当前工作区尚未向量化的代码块生成向量（BYOK embedding）。
func (a *API) handleCodeIndexEmbed(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Limit int `json:"limit"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			writeJSON(w, 400, map[string]any{"error": "请求格式不正确，需要 JSON"})
			return
		}
	}
	if in.Limit <= 0 {
		in.Limit = 64
	}
	if in.Limit > 512 {
		writeJSON(w, 400, map[string]any{"error": "limit 最大 512"})
		return
	}
	emb, cfg, eff := a.codeSearchEmbedder(u)
	if !eff.Effective || emb == nil {
		writeJSON(w, 400, map[string]any{"error": "尚未开启或未配置好向量检索：" + firstNonEmpty(eff.Reason, "请先到设置里开启并选择 embedding 模型")})
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	dbPath := codeIndexDBPath(a.cfg.DataDir)
	// 先同步一次增量索引，确保对待向量化的文件是最新版本。
	if _, err := codeindex.BuildContext(r.Context(), dbPath, root, codeindex.DefaultBuildOptions()); err != nil {
		writeJSON(w, 500, map[string]any{"error": "构建代码索引失败：" + err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	rep, err := codeindex.EmbedPending(ctx, dbPath, root, cfg.EmbeddingModel, emb, in.Limit)
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": "生成代码向量失败：" + err.Error(), "report": rep})
		return
	}
	stats, _ := codeindex.GetEmbeddingStats(dbPath, root, cfg.EmbeddingModel)
	writeJSON(w, 200, map[string]any{"ok": true, "report": rep, "stats": stats})
}

// handleCodeIndexEmbeddingTest 用已保存的配置真实请求一次 embedding，验证地址、Key 与模型名是否可用。
func (a *API) handleCodeIndexEmbeddingTest(w http.ResponseWriter, r *http.Request, u store.User) {
	emb, _, eff := a.codeSearchEmbedder(u)
	if !eff.Effective || emb == nil {
		writeJSON(w, 400, map[string]any{"error": "尚未开启或未配置好向量检索：" + firstNonEmpty(eff.Reason, "请先保存配置再测试")})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	start := time.Now()
	vecs, err := emb.Embed(ctx, []string{"ping"})
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": "embedding 测试失败：" + err.Error()})
		return
	}
	if len(vecs) != 1 || len(vecs[0]) == 0 {
		writeJSON(w, 502, map[string]any{"error": "embedding 服务返回的向量为空"})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "dim": len(vecs[0]), "ms": time.Since(start).Milliseconds(), "model": emb.embName})
}

func formatCodeSearchReport(rep codeindex.SearchReport) string {
	var b strings.Builder
	modeLabel := "关键词检索（本地 FTS5）"
	if rep.Mode == "hybrid" {
		modeLabel = "混合检索（关键词 + 向量）"
	}
	fmt.Fprintf(&b, "# 代码搜索：%q（%s）\n", rep.Query, modeLabel)
	if rep.Warning != "" {
		fmt.Fprintf(&b, "提示：%s\n", rep.Warning)
	}
	if len(rep.Results) == 0 {
		b.WriteString("没有找到相关代码。可以换更具体的关键词，或补充英文函数名/模块名；如果已配置 embedding，可先调用 codeindex action=embed 生成向量后再搜。\n")
		return strings.TrimRight(b.String(), "\n")
	}
	fmt.Fprintf(&b, "命中 %d 条（候选 %d；代码块 %d，已向量化 %d，待处理 %d；耗时 %d ms）\n", len(rep.Results), rep.TotalCandidates, rep.TotalChunks, rep.EmbeddedChunks, rep.PendingEmbedding, rep.DurationMs)
	for i, r := range rep.Results {
		src := "关键词"
		switch r.Source {
		case "hybrid":
			src = "混合"
		case "vector":
			src = "向量"
		}
		sym := ""
		if r.Symbol != "" {
			sym = " [" + r.Symbol + "]"
		}
		fmt.Fprintf(&b, "\n%d. %s:%d-%d%s（%s，score %.3f）\n", i+1, r.Path, r.StartLine, r.EndLine, sym, src, r.Score)
		for _, ln := range strings.Split(r.Snippet, "\n") {
			b.WriteString("   " + truncRunes(ln, 180) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
