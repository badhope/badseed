package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

func (a *API) handleBatchDeleteSessions(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := readJSON(r, &in); err != nil || len(in.IDs) == 0 {
		writeErr(w, 400, "请选择要删除的对话")
		return
	}
	n, err := a.st.DeleteSessions(u.ID, in.IDs)
	if err != nil {
		writeErr(w, 500, "删除失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "deleted": n})
}

func (a *API) handleMessageVersions(w http.ResponseWriter, r *http.Request, u store.User) {
	var id int64
	if _, err := fmt.Sscan(r.PathValue("id"), &id); err != nil || id <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	m, _, err := a.st.MessageOwner(u.ID, id)
	if err != nil {
		writeErr(w, 404, "消息不存在")
		return
	}
	_ = a.st.EnsureActiveVersion(m)
	m.Versions = a.st.CountMessageVersions(id)
	a.st.FillVersionPosition(&m)
	vs, _ := a.st.ListMessageVersions(id)
	writeJSON(w, 200, map[string]any{"message": m, "versions": vs})
}

func (a *API) handleSwitchMessageVersion(w http.ResponseWriter, r *http.Request, u store.User) {
	var id int64
	if _, err := fmt.Sscan(r.PathValue("id"), &id); err != nil || id <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	var in struct {
		VersionID int64 `json:"version_id"`
	}
	if err := readJSON(r, &in); err != nil || in.VersionID <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	m, err := a.st.SwitchMessageVersion(u.ID, id, in.VersionID)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"message": m})
}

// handleRegenerateMessage 为某条助手消息重新生成回答，旧版本保留，可随时切回。
func (a *API) handleRegenerateMessage(w http.ResponseWriter, r *http.Request, u store.User) {
	var id int64
	if _, err := fmt.Sscan(r.PathValue("id"), &id); err != nil || id <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	msg, sess, err := a.st.MessageOwner(u.ID, id)
	if err != nil || msg.Role != "assistant" {
		writeErr(w, 404, "只能重新生成助手回答")
		return
	}
	var in struct {
		Model string `json:"model"`
	}
	_ = readJSON(r, &in)
	modelID := strings.TrimSpace(in.Model)
	if modelID == "" {
		modelID = msg.Model
	}
	if modelID == "" {
		modelID = sess.ModelID
	}
	chosen := config.Model{}
	var ownModel *store.UserModel
	if modelID != "" && modelID != "auto" {
		if m, ok := a.modelByID(modelID); ok {
			chosen = m
		} else if um, err := a.st.GetUserModel(u.ID, modelID); err == nil {
			chosen = config.Model{ID: um.ID, Name: um.Name, Context: um.Context, Vision: um.Vision, PricePerK: 0, Upstream: um.Model}
			ownModel = &um
		}
	}
	if chosen.ID == "" {
		chosen = a.modelForTask("fast")
	}
	if ownModel == nil {
		if ok, reason := a.modelAvailable(chosen.ID); !ok {
			writeErr(w, 400, "模型「"+chosen.Name+"」当前暂不可用（"+reason+"），请换用其他模型")
			return
		}
	}
	paying := false
	if ownModel == nil {
		releaseQuota, pay, qmsg := a.reservePlatformQuota(u, a.quoteHoldMicro(chosen.ID, estTokens(msg.Content)))
		if qmsg != "" {
			writeErr(w, 429, qmsg)
			return
		}
		defer releaseQuota()
		paying = pay
	}
	hist, err := a.st.MessagesBefore(sess.ID, msg.ID)
	if err != nil || len(hist) == 0 {
		writeErr(w, 400, "找不到这条回答对应的问题")
		return
	}
	memText, _ := a.st.MemoryForPromptWithQueryScoped(u.ID, msg.Content, sess.ProjectID)
	msgs := buildPrompt(identityPrompt, memText, hist, nil)
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	var b strings.Builder
	var usage upstreamUsage
	var genErr error
	if ownModel != nil {
		_, usage, genErr = a.tryStream(ctx, store.Provider{ID: "own", Name: "我的模型", BaseURL: ownModel.BaseURL, Keys: []string{ownModel.Key}}, ownModel.Key, chosen, msgs, func(d string) { b.WriteString(d) }, nil)
	} else {
		_, usage, _, genErr = a.streamWithFailover(ctx, chosen, msgs, func(d string) { b.WriteString(d) }, nil)
	}
	content := strings.TrimSpace(b.String())
	if genErr != nil && content == "" {
		if ownModel == nil {
			a.mh.noteErr(chosen.ID, genErr)
		}
		writeErr(w, 502, "上游模型暂时不可用，请稍后再试")
		return
	}
	if content == "" {
		writeErr(w, 502, "模型没有返回内容，请重试")
		return
	}
	if err := a.st.EnsureActiveVersion(msg); err != nil {
		writeErr(w, 500, "保存旧版本失败")
		return
	}
	if err := a.st.ReplaceAssistantMessage(u.ID, msg.ID, content, chosen.ID); err != nil {
		writeErr(w, 500, "保存新回答失败")
		return
	}
	if err := a.st.SaveActiveVersion(msg.ID, content, chosen.ID); err != nil {
		writeErr(w, 500, "保存新版本失败")
		return
	}
	// 计费与用量
	pt, ct := usage.PromptTokens, usage.CompletionTokens
	if pt == 0 {
		pt = estTokens(messagesText(msgs))
	}
	if ct == 0 {
		ct = estTokens(content)
	}
	cost := int64(0)
	if ownModel == nil {
		cost = int64(pt+ct) * a.st.GetPrice(chosen.ID) / 1000
		if cost < 0 {
			cost = 0
		}
		if paying && cost > 0 {
			a.chargePlatformUsage(u.ID, cost, "session:"+sess.ID, chosen.ID)
		}
		_ = a.st.IncrUsage(u.ID)
	}
	_ = a.st.AddUsageLog(store.UsageLog{UserID: u.ID, SessionID: sess.ID, ModelID: chosen.ID, ProviderID: "regenerate", PromptTokens: pt, CompletionTokens: ct, CostMicro: cost, Route: "regenerate"})
	msg.Content, msg.Model = content, chosen.ID
	msg.Versions = a.st.CountMessageVersions(msg.ID)
	a.st.FillVersionPosition(&msg)
	writeJSON(w, 200, map[string]any{"message": msg, "versions": msg.Versions})
}

type featureEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Icon string `json:"icon"`
}

var globalFeatures = []featureEntry{
	{"新对话", "/", "💬"}, {"设置", "/settings", "⚙️"}, {"我的能力", "/settings?tab=cap", "🔑"},
	{"关于我", "/library?tab=memory", "🧠"}, {"资料库", "/library", "📚"}, {"自动化", "/automation", "⏰"},
	{"多模型对比", "/tools?tab=compare", "⚖️"}, {"助手与技能", "/tools", "🤖"}, {"帮助", "/help", "❓"},
	{"隐私政策", "/privacy", "📄"}, {"用户协议", "/terms", "📄"},
}

func (a *API) handleGlobalSearch(w http.ResponseWriter, r *http.Request, u store.User) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, 200, map[string]any{"sessions": []any{}, "messages": []any{}, "files": []any{}, "features": []any{}})
		return
	}
	sessions, _ := a.st.ListSessionsFiltered(u.ID, "", "", q, 10)
	messages, _ := a.st.SearchMessages(u.ID, q, 12)
	files, _ := a.st.SearchFilesByName(u.ID, q, 10)
	low := strings.ToLower(q)
	features := []featureEntry{}
	for _, f := range globalFeatures {
		if strings.Contains(strings.ToLower(f.Name), low) || strings.Contains(strings.ToLower(f.Path), low) {
			features = append(features, f)
		}
	}
	writeJSON(w, 200, map[string]any{"sessions": sessions, "messages": messages, "files": files, "features": features})
}

// handleVoteMessage 保存赞/踩（vote: 1 / -1 / 0 取消）。
func (a *API) handleVoteMessage(w http.ResponseWriter, r *http.Request, u store.User) {
	msgID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || msgID <= 0 {
		writeErr(w, 400, "消息不存在")
		return
	}
	var in struct {
		Vote int `json:"vote"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.SetMessageVote(u.ID, msgID, in.Vote); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "vote": in.Vote})
}
