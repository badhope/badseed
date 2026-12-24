package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

func TestEstTokensConservative(t *testing.T) {
	if estTokens("") != 0 {
		t.Fatal("empty should be 0")
	}
	// 内置 cl100k_base 词表：中文“你好世界”5 tokens；纯 ASCII 长串按词表合并为 50 tokens。
	if got := estTokens("你好世界"); got != 5 {
		t.Fatalf("cl100k 中文计数应为 5，got %d", got)
	}
	if got := estTokens(strings.Repeat("a", 400)); got != 50 {
		t.Fatalf("cl100k 400 个 a 应为 50 tokens，got %d", got)
	}
	// GPT-4o 等新模型走 o200k_base 词表。
	if got := estTokensFor("gpt-4o", "你好世界"); got != 2 {
		t.Fatalf("o200k 中文计数应为 2，got %d", got)
	}
}

func writeSSEContent(w http.ResponseWriter, content string) {
	b, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]any{"content": content}}}, "usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 10}})
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, "data: "+string(b)+"\n\n")
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

func seedLongHistory(t *testing.T, st *store.Store, u store.User, sessID string, pairs int, token string) []store.Message {
	t.Helper()
	filler := strings.Repeat("这是一段较长的背景信息用于触发上下文压缩", 8) // 约 160 字
	for i := 0; i < pairs; i++ {
		if i == 0 {
			_, _ = st.AddMessage(sessID, "user", token+"：请记住我最开始的目标，文件路径 /opt/demo/alpha.go。", "")
			_, _ = st.AddMessage(sessID, "assistant", "收到，已记录目标与文件路径。", "m")
			continue
		}
		_, _ = st.AddMessage(sessID, "user", fmt.Sprintf("第%d轮需求：%s", i, filler), "")
		_, _ = st.AddMessage(sessID, "assistant", fmt.Sprintf("第%d轮答复：%s", i, filler), "m")
	}
	// 当前用户消息
	_, _ = st.AddMessage(sessID, "user", "继续推进下一步", "")
	hist, _ := st.ListMessages(u.ID, sessID)
	return hist
}

func TestCompactHistoryRollingStructuredSummary(t *testing.T) {
	var calls int32
	var prompts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		prompts = append(prompts, string(b))
		atomic.AddInt32(&calls, 1)
		if strings.Contains(string(b), "PREV_FACT_XYZ") {
			writeSSEContent(w, "## 会话主题\n合并后的摘要\n- 保留 PREV_FACT_XYZ\n- 新增 NEW_FACT_ABC")
		} else {
			writeSSEContent(w, "## 会话主题\n第一次摘要\n- PREV_FACT_XYZ\n- 文件路径 /opt/demo/alpha.go")
		}
	}))
	defer srv.Close()
	a, st := newAuthTestAPI(t)
	u, _ := st.UpsertUser("ctxrolling@example.com")
	um, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "摘要模型", BaseURL: srv.URL + "/v1", Key: "k", Model: "m", Context: 6000})
	if err != nil {
		t.Fatal(err)
	}
	sess, _ := st.CreateSession(u.ID, um.ID)
	hist := seedLongHistory(t, st, u, sess.ID, 12, "OLDEST_GOAL_TOKEN")
	chosen := config.Model{ID: um.ID, Name: um.Name, Context: 6000, Upstream: um.Model}

	tail, summary, info := a.compactHistory(t.Context(), u, sess.ID, chosen, &um, hist, 0)
	if !info.Compacted || info.Dropped == 0 || len(tail) >= len(hist) {
		t.Fatalf("should compact: info=%+v hist=%d tail=%d", info, len(hist), len(tail))
	}
	if tail[0].Role != "user" {
		t.Fatalf("tail should start at a user turn, got %s", tail[0].Role)
	}
	if !strings.Contains(summary, "第一次摘要") || !strings.Contains(summary, "PREV_FACT_XYZ") {
		t.Fatalf("summary wrong: %q", summary)
	}
	if len(prompts) != 1 {
		t.Fatalf("expected 1 summary call, got %d", len(prompts))
	}
	for _, want := range []string{"滚动摘要", "用户目标与约束", "文件名、路径", "OLDEST_GOAL_TOKEN", "已有摘要"} {
		if !strings.Contains(prompts[0], want) {
			t.Fatalf("summary prompt missing %q", want)
		}
	}
	saved, upto := st.GetSessionSummary(sess.ID)
	if saved != summary || upto != hist[info.Dropped-1].ID {
		t.Fatalf("summary not persisted correctly: upto=%d want=%d", upto, hist[info.Dropped-1].ID)
	}
	firstUpto := upto

	// 追加更多对话，再次压缩时应把已有摘要和新增较早消息滚动合并，不能丢掉旧事实
	more := seedMoreAfter(t, st, u, sess.ID, 8)
	hist2, _ := st.ListMessages(u.ID, sess.ID)
	if len(hist2) <= len(more) {
		t.Fatal("history not grown")
	}
	tail2, summary2, info2 := a.compactHistory(t.Context(), u, sess.ID, chosen, &um, hist2, 0)
	if !info2.Compacted {
		t.Fatalf("second compaction should happen")
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected 2 summary calls, got %d", calls)
	}
	if !strings.Contains(prompts[1], "PREV_FACT_XYZ") {
		t.Fatalf("second summary prompt should include previous summary, got %s", prompts[1][:min(len(prompts[1]), 400)])
	}
	if !strings.Contains(summary2, "合并后的摘要") || !strings.Contains(summary2, "PREV_FACT_XYZ") || !strings.Contains(summary2, "NEW_FACT_ABC") {
		t.Fatalf("rolling merge wrong: %q", summary2)
	}
	_, upto2 := st.GetSessionSummary(sess.ID)
	if upto2 <= firstUpto {
		t.Fatalf("summary_upto should advance: %d -> %d", firstUpto, upto2)
	}
	if len(tail2) == 0 || tail2[0].Role != "user" {
		t.Fatalf("second tail boundary wrong")
	}

	// 同一批历史再次请求：命中缓存，不再调用摘要模型
	_, summary3, info3 := a.compactHistory(t.Context(), u, sess.ID, chosen, &um, hist2, 0)
	if !info3.Compacted || summary3 != summary2 || atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("cache hit failed: calls=%d summary3=%q", calls, summary3)
	}

	// 单调保护：旧进度不能覆盖新摘要
	_ = st.SetSessionSummaryMonotonic(sess.ID, "STALE_OLD_SUMMARY", firstUpto-1)
	got, upto3 := st.GetSessionSummary(sess.ID)
	if got != summary2 || upto3 != upto2 {
		t.Fatalf("monotonic guard failed: %q upto=%d", got, upto3)
	}
}

func seedMoreAfter(t *testing.T, st *store.Store, u store.User, sessID string, pairs int) []store.Message {
	t.Helper()
	filler := strings.Repeat("后续继续讨论新的细节并确认实现", 10)
	var added []store.Message
	for i := 0; i < pairs; i++ {
		m1, _ := st.AddMessage(sessID, "user", fmt.Sprintf("追加需求%d：%s", i, filler), "")
		m2, _ := st.AddMessage(sessID, "assistant", fmt.Sprintf("追加答复%d：%s", i, filler), "m")
		added = append(added, m1, m2)
	}
	_, _ = st.AddMessage(sessID, "user", "现在继续下一步", "")
	return added
}

func TestCompactHistoryFallbackKeepsDataWhenModelFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream down", 500)
	}))
	defer srv.Close()
	a, st := newAuthTestAPI(t)
	u, _ := st.UpsertUser("ctxfallback@example.com")
	um, _ := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "摘要模型", BaseURL: srv.URL + "/v1", Key: "k", Model: "m", Context: 6000})
	sess, _ := st.CreateSession(u.ID, um.ID)
	hist := seedLongHistory(t, st, u, sess.ID, 12, "FALLBACK_GOAL_TOKEN")
	chosen := config.Model{ID: um.ID, Name: um.Name, Context: 6000, Upstream: um.Model}

	tail, summary, info := a.compactHistory(t.Context(), u, sess.ID, chosen, &um, hist, 0)
	if !info.Compacted || len(tail) >= len(hist) {
		t.Fatalf("should still compact with fallback")
	}
	if !strings.Contains(summary, "自动摘要暂不可用") || !strings.Contains(summary, "FALLBACK_GOAL_TOKEN") {
		t.Fatalf("fallback summary should keep raw excerpts including early goal: %q", summary)
	}
	if saved, upto := st.GetSessionSummary(sess.ID); saved != "" || upto != 0 {
		t.Fatalf("failed summary should not be cached: %q upto=%d", saved, upto)
	}

	// 已有旧摘要时失败：旧摘要必须保留，同时补充新增内容节选
	prevUpto := hist[2].ID
	_ = st.SetSessionSummary(sess.ID, "旧摘要保留关键约束：只用中文回答", prevUpto)
	_, summary2, _ := a.compactHistory(t.Context(), u, sess.ID, chosen, &um, hist, 0)
	if !strings.Contains(summary2, "旧摘要保留关键约束") || !strings.Contains(summary2, "自动摘要暂不可用") {
		t.Fatalf("fallback should preserve previous summary and append excerpt: %q", summary2)
	}
}

func TestPrecompactSessionPrecomputesBeforeThreshold(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		writeSSEContent(w, "## 会话主题\n后台预压缩摘要\n- 预压缩成功")
	}))
	defer srv.Close()
	a, st := newAuthTestAPI(t)
	u, _ := st.UpsertUser("ctxpre@example.com")
	um, _ := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "摘要模型", BaseURL: srv.URL + "/v1", Key: "k", Model: "m", Context: 6000})
	sess, _ := st.CreateSession(u.ID, um.ID)
	// 历史总量介于 75% 与 100% 预算之间：普通 compactHistory 不会触发，但后台预压缩应该提前摘要。
	filler := strings.Repeat("后台预压缩测试背景内容", 9) // 约 90 字
	for i := 0; i < 14; i++ {
		_, _ = st.AddMessage(sess.ID, "user", fmt.Sprintf("需求%d：%s", i, filler), "")
		_, _ = st.AddMessage(sess.ID, "assistant", fmt.Sprintf("答复%d：%s", i, filler), "m")
	}
	_, _ = st.AddMessage(sess.ID, "user", "最新问题", "")
	hist, _ := st.ListMessages(u.ID, sess.ID)
	chosen := config.Model{ID: um.ID, Name: um.Name, Context: 6000, Upstream: um.Model}
	plan := planHistory(chosen, 0)
	total := historyTokens(hist)
	if total <= plan.histBudget*75/100 || total > plan.histBudget {
		t.Fatalf("test setup total=%d budget=%d should be between 75%% and 100%%", total, plan.histBudget)
	}
	// 直接验证 compactHistory 此时不触发
	_, _, info := a.compactHistory(t.Context(), u, sess.ID, chosen, &um, hist, 0)
	if info.Compacted {
		t.Fatalf("below budget should not compact synchronously")
	}
	a.precompactSession(u, sess.ID, chosen, &um)
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected 1 precompact call, got %d", calls)
	}
	saved, upto := st.GetSessionSummary(sess.ID)
	if !strings.Contains(saved, "后台预压缩摘要") || upto <= 0 {
		t.Fatalf("precompaction not saved: %q upto=%d", saved, upto)
	}
	// 再跑一次同一会话：已有摘要已覆盖切点，不应重复调用
	a.precompactSession(u, sess.ID, chosen, &um)
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("precompaction should be cached, calls=%d", calls)
	}
}

func TestChatEmitsContextEventAndSendsRollingSummary(t *testing.T) {
	var chatMsgs []map[string]any
	var summaryCalled int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Msgs []map[string]any `json:"messages"`
		}
		_ = json.Unmarshal(b, &req)
		sys := ""
		if len(req.Msgs) > 0 {
			sys, _ = req.Msgs[0]["content"].(string)
		}
		switch {
		case strings.Contains(sys, "意图理解器"):
			writeSSEContent(w, `{"normalized":"请继续推进下一步","was_incomplete":false,"clarity":"clear","primary":"chat","subtasks":[],"needs":{"web":false,"files":false},"model_tier":"fast","confidence":0.9,"is_followup":false}`)
		case strings.Contains(sys, "滚动记忆整理器"):
			atomic.AddInt32(&summaryCalled, 1)
			writeSSEContent(w, "## 会话主题\n聊天压缩摘要\n## 重要标识与线索\n- 文件路径 /opt/demo/alpha.go")
		default:
			chatMsgs = req.Msgs
			writeSSEContent(w, "好的，继续推进。")
		}
	}))
	defer srv.Close()
	a, st := newAuthTestAPI(t)
	a.cfg.MemoryAuto = false
	u, _ := st.UpsertUser("ctxchat@example.com")
	um, _ := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "聊天模型", BaseURL: srv.URL + "/v1", Key: "k", Model: "m", Context: 6000})
	sess, _ := st.CreateSession(u.ID, um.ID)
	seedLongHistory(t, st, u, sess.ID, 12, "OLDEST_CHAT_TOKEN")
	rec := postJSON(a, "/api/chat", map[string]any{"session_id": sess.ID, "message": "继续", "model": um.ID}, sessionCookieForUser(t, a, u.Email))
	if rec.Code != 200 {
		t.Fatalf("chat status=%d body=%s", rec.Code, rec.Body.String())
	}
	if atomic.LoadInt32(&summaryCalled) != 1 {
		t.Fatalf("summary should be generated once, got %d", summaryCalled)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"type":"context"`) || !strings.Contains(body, `"compacted":true`) {
		t.Fatalf("SSE missing context event: %s", body)
	}
	foundSummaryInPrompt := false
	foundOldest := false
	for _, m := range chatMsgs {
		c, _ := m["content"].(string)
		if strings.Contains(c, "较早对话的滚动摘要") && strings.Contains(c, "聊天压缩摘要") {
			foundSummaryInPrompt = true
		}
		if strings.Contains(c, "OLDEST_CHAT_TOKEN") {
			foundOldest = true
		}
	}
	if !foundSummaryInPrompt {
		t.Fatal("rolling summary not injected into chat system prompt")
	}
	if foundOldest {
		t.Fatal("older messages should be replaced by summary, not sent again")
	}
}
