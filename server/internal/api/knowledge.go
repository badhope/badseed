package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"badseed.local/internal/store"
)

// knowledgeEmbeddingView 返回当前账号复用的 BYOK embedding 配置与可用状态（不含密钥明文）。
func knowledgeEmbeddingView(a *API, u store.User, cfg store.CodeSearchSettings, eff codeSearchEffective) map[string]any {
	view := map[string]any{
		"enabled":         cfg.Enabled,
		"effective":       eff.Effective,
		"reason":          eff.Reason,
		"user_model_id":   cfg.UserModelID,
		"embedding_model": cfg.EmbeddingModel,
	}
	if m, err := a.st.GetUserModel(u.ID, cfg.UserModelID); err == nil {
		view["user_model"] = map[string]any{"id": m.ID, "name": m.Name, "model": m.Model, "base_url": m.BaseURL, "key_hint": m.KeyHint}
	}
	return view
}

func (a *API) knowledgeIndexView(u store.User, st store.KnowledgeIndexStatus) map[string]any {
	cfg, _ := a.st.GetCodeSearchSettings(u.ID)
	eff := a.codeSearchAvailability(u, cfg)
	model := ""
	if eff.Effective {
		model = cfg.EmbeddingModel
	}
	embStats := a.st.KnowledgeEmbeddingStats(u.ID, model)
	return map[string]any{
		"status":          st,
		"embedding":       knowledgeEmbeddingView(a, u, cfg, eff),
		"embedding_stats": embStats,
	}
}

func (a *API) handleKnowledgeIndexGet(w http.ResponseWriter, r *http.Request, u store.User) {
	st, err := a.st.KnowledgeIndexStatus(u.ID)
	if err != nil {
		writeErr(w, 500, "读取知识索引状态失败")
		return
	}
	writeJSON(w, 200, a.knowledgeIndexView(u, st))
}

func (a *API) handleKnowledgeIndexPut(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		ChunkSize int `json:"chunk_size"`
	}
	if err := readJSON(r, &in); err != nil || in.ChunkSize == 0 {
		writeErr(w, 400, "参数错误：请填写分块大小（200–2000 字）")
		return
	}
	st, err := a.st.SetKnowledgeChunkSize(u.ID, in.ChunkSize)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, a.knowledgeIndexView(u, st))
}

func (a *API) handleKnowledgeIndexRebuild(w http.ResponseWriter, r *http.Request, u store.User) {
	st, err := a.st.RebuildKnowledgeIndex(u.ID)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "重建知识索引失败：" + err.Error(), "status": st})
		return
	}
	writeJSON(w, 200, a.knowledgeIndexView(u, st))
}

func (a *API) handleKnowledgeEmbed(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Limit int `json:"limit"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			writeErr(w, 400, "请求格式不正确，需要 JSON")
			return
		}
	}
	if in.Limit <= 0 {
		in.Limit = 64
	}
	if in.Limit > 512 {
		writeErr(w, 400, "limit 最大 512")
		return
	}
	emb, cfg, eff := a.codeSearchEmbedder(u)
	if !eff.Effective || emb == nil {
		writeJSON(w, 400, map[string]any{"error": "尚未开启或未配置好向量检索：" + firstNonEmpty(eff.Reason, "请先到设置里开启并选择 embedding 模型")})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	rep, err := a.st.EmbedPendingKnowledge(ctx, u.ID, cfg.EmbeddingModel, emb, in.Limit)
	st, _ := a.st.KnowledgeIndexStatus(u.ID)
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": "生成知识向量失败：" + err.Error(), "report": rep})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "report": rep, "index": a.knowledgeIndexView(u, st)})
}

func (a *API) handleKnowledgeSearch(w http.ResponseWriter, r *http.Request, u store.User) {
	q := strings.TrimSpace(firstNonEmpty(r.URL.Query().Get("q"), r.URL.Query().Get("query")))
	if q == "" {
		writeJSON(w, 400, map[string]any{"error": "缺少查询内容 q"})
		return
	}
	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	if mode == "" {
		mode = "auto"
	}
	if mode != "auto" && mode != "keyword" && mode != "hybrid" {
		writeJSON(w, 400, map[string]any{"error": "mode 只支持 auto / keyword / hybrid"})
		return
	}
	limit := 8
	if v := strings.TrimSpace(r.URL.Query().Get("limit")); v != "" {
		if n, err := parseIntLoose(v); err == nil {
			limit = n
		}
	}
	if limit <= 0 {
		limit = 8
	}
	if limit > 30 {
		limit = 30
	}
	var types []string
	if raw := strings.TrimSpace(r.URL.Query().Get("types")); raw != "" {
		for _, t := range strings.Split(raw, ",") {
			t = strings.TrimSpace(t)
			if t == "file" || t == "note" || t == "memory" {
				types = append(types, t)
			}
		}
	}
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	if projectID != "" {
		if _, err := a.st.GetProject(u.ID, projectID); err != nil {
			writeJSON(w, 400, map[string]any{"error": "项目不存在"})
			return
		}
	}
	rep, err := a.searchKnowledgeForUser(r.Context(), u, q, types, limit, mode, projectID)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "知识检索失败：" + err.Error()})
		return
	}
	writeJSON(w, 200, rep)
}

func parseIntLoose(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, errors.New("empty")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, errors.New("bad int")
		}
		n = n*10 + int(r-'0')
		if n > 1_000_000 {
			break
		}
	}
	return n, nil
}

// searchKnowledgeForUser 统一封装聊天、工具与 API 的知识检索：复用同一份 BYOK embedding 配置，
// 向量检索失败或未配置时自动回退本地 FTS5 关键词检索，不会阻塞问答。
func (a *API) searchKnowledgeForUser(ctx context.Context, u store.User, q string, types []string, limit int, mode, projectID string) (store.KnowledgeSearchReport, error) {
	var embedder *apiCodeEmbedder
	var modelName string
	cfg, _ := a.st.GetCodeSearchSettings(u.ID)
	eff := a.codeSearchAvailability(u, cfg)
	if eff.Effective && mode != "keyword" {
		embedder = &apiCodeEmbedder{a: a, model: eff.Model, embName: cfg.EmbeddingModel}
		modelName = cfg.EmbeddingModel
	}
	sctx := ctx
	var cancel context.CancelFunc
	if embedder != nil {
		sctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	return a.st.SearchKnowledge(sctx, u.ID, q, store.KnowledgeSearchOptions{
		Types: types, Limit: limit, Mode: mode, Embedder: embedder, EmbeddingModel: modelName, ProjectID: projectID,
	})
}

// knowledgeKBHitsFromReport 将知识检索报告转为 SSE/工具沿用 的 KBHit 结构。
func knowledgeKBHitsFromReport(rep store.KnowledgeSearchReport, limit int) []store.KBHit {
	out := []store.KBHit{}
	for _, h := range rep.Results {
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, store.KBHit{
			FileID: h.FileID, NoteID: h.NoteID, SourceType: h.SourceType, SourceID: h.SourceID,
			Name: h.Title, Snippet: h.Snippet, Offset: h.Offset, Score: int(h.Score * 100),
		})
	}
	return out
}
