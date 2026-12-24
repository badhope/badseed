package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"badseed.local/internal/store"
)

func TestLLMIntentNormalizesSplitsAndRespectsExplicitOff(t *testing.T) {
	var intentReq string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		intentReq = string(b)
		writeMockStream(w, `{"normalized":"请帮我写一份本周工作周报，包含本周完成事项、遇到的问题和下周计划","was_incomplete":true,"completion_notes":["补全了周报应包含的栏目"],"clarity":"assumed","clarify_question":"","primary":"write","intents":["write"],"subtasks":[{"goal":"梳理本周完成事项和问题","type":"analyze"},{"goal":"撰写周报并列出下周计划","type":"write"}],"needs":{"web":true,"files":false,"vision":false,"workspace":false,"reminder":false},"model_tier":"smart","confidence":0.9}`)
	}))
	defer srv.Close()
	a, st := newAuthTestAPI(t)
	u, _ := st.UpsertUser("llmintent@example.com")
	if _, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "理解模型", BaseURL: srv.URL + "/v1", Key: "k", Model: "m", Context: 32000}); err != nil {
		t.Fatal(err)
	}
	ck := sessionCookieForUser(t, a, u.Email)
	rec := postJSON(a, "/api/intent", map[string]any{"text": "帮我写个周报"}, ck)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["source"] != "llm" || out["primary"] != "write" || out["task"] != "smart" {
		t.Fatalf("llm merge wrong: %v", out)
	}
	if out["normalized"] != "请帮我写一份本周工作周报，包含本周完成事项、遇到的问题和下周计划" || out["was_incomplete"] != true {
		t.Fatalf("normalized wrong: %v", out)
	}
	if sts, _ := out["subtasks"].([]any); len(sts) != 2 {
		t.Fatalf("subtasks should be 2: %v", out["subtasks"])
	}
	if out["need_web"] != true || out["auto_web"] != true {
		t.Fatalf("llm needs.web should drive auto web: %v", out)
	}
	if !strings.Contains(intentReq, "意图理解器") {
		t.Fatalf("intent prompt missing")
	}
	// 用户显式关闭联网时必须尊重用户
	rec = postJSON(a, "/api/intent", map[string]any{"text": "帮我写个周报", "web_explicit": true, "web": false}, ck)
	out = decodeBody(t, rec)
	if out["need_web"] != false || out["auto_web"] != false {
		t.Fatalf("explicit web off overridden: %v", out)
	}
}

func TestLLMIntentAmbiguousAsksBeforeExecuting(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeMockStream(w, `{"normalized":"帮我弄一下","was_incomplete":false,"completion_notes":[],"clarity":"ambiguous","clarify_question":"你想让我帮你处理哪件事？","primary":"chat","subtasks":[],"needs":{"web":false,"files":false},"model_tier":"fast","confidence":0.7}`)
	}))
	defer srv.Close()
	a, st := newAuthTestAPI(t)
	u, _ := st.UpsertUser("llmamb@example.com")
	_, _ = st.AddUserModel(store.UserModel{UserID: u.ID, Name: "理解模型", BaseURL: srv.URL + "/v1", Key: "k", Model: "m", Context: 32000})
	rec := postJSON(a, "/api/intent", map[string]any{"text": "帮我弄一下"}, sessionCookieForUser(t, a, u.Email))
	out := decodeBody(t, rec)
	if out["ambiguous"] != true || out["primary"] != "clarify" || out["clarify"] != "你想让我帮你处理哪件事？" {
		t.Fatalf("ambiguous wrong: %v", out)
	}
}

func TestLLMIntentFallsBackToRulesOnBadJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeMockStream(w, `抱歉这不是 JSON`)
	}))
	defer srv.Close()
	a, st := newAuthTestAPI(t)
	u, _ := st.UpsertUser("llmfallback@example.com")
	_, _ = st.AddUserModel(store.UserModel{UserID: u.ID, Name: "理解模型", BaseURL: srv.URL + "/v1", Key: "k", Model: "m", Context: 32000})
	rec := postJSON(a, "/api/intent", map[string]any{"text": "帮我查一下今天潮州天气"}, sessionCookieForUser(t, a, u.Email))
	out := decodeBody(t, rec)
	if out["source"] != "rule" || out["primary"] != "search" || out["need_web"] != true {
		t.Fatalf("fallback wrong: %v", out)
	}
}

func TestChatSendsNormalizedRequestToModel(t *testing.T) {
	var intentPrompt, chatUserText string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Stream bool             `json:"stream"`
			Msgs   []map[string]any `json:"messages"`
		}
		_ = json.Unmarshal(b, &req)
		isIntent := len(req.Msgs) > 0 && strings.Contains(toStr(req.Msgs[0]["content"]), "意图理解器")
		if isIntent {
			intentPrompt = string(b)
			writeMockStream(w, `{"normalized":"请阅读我附带的简历，提炼三条核心优势和两条改进建议","was_incomplete":true,"completion_notes":["明确输出为优势与建议"],"clarity":"assumed","primary":"kb","subtasks":[{"goal":"提炼简历优势和改进建议","type":"kb"}],"needs":{"web":false,"files":true},"model_tier":"smart","confidence":0.92}`)
			return
		}
		for i := len(req.Msgs) - 1; i >= 0; i-- {
			if req.Msgs[i]["role"] == "user" {
				chatUserText, _ = req.Msgs[i]["content"].(string)
				break
			}
		}
		writeMockStream(w, "好的")
	}))
	defer srv.Close()
	a, st := newAuthTestAPI(t)
	u, _ := st.UpsertUser("llmchat@example.com")
	um, err := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "聊天模型", BaseURL: srv.URL + "/v1", Key: "k", Model: "m", Context: 32000})
	if err != nil {
		t.Fatal(err)
	}
	rec := postJSON(a, "/api/chat", map[string]any{"message": "看看我的简历", "model": um.ID}, sessionCookieForUser(t, a, u.Email))
	if rec.Code != 200 {
		t.Fatalf("chat status=%d body=%s", rec.Code, rec.Body.String())
	}
	if chatUserText != "请阅读我附带的简历，提炼三条核心优势和两条改进建议" {
		t.Fatalf("model should see normalized request, got %q (intentPrompt len=%d)", chatUserText, len(intentPrompt))
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"was_incomplete":true`) || !strings.Contains(body, "三条核心优势和两条改进建议") {
		t.Fatalf("SSE intent event missing normalized fields: %s", body)
	}
}

func toStr(v any) string {
	s, _ := v.(string)
	return s
}

// writeMockStream 模拟 OpenAI 流式返回，把整段 content 作为一次 delta 下发。
func writeMockStream(w http.ResponseWriter, content string) {
	b, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]any{"content": content}}}})
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, "data: "+string(b)+"\n\n")
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

func TestBuildIntentHistoryKeepsRecentCompactContext(t *testing.T) {
	var hist []store.Message
	for i := 0; i < 20; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		hist = append(hist, store.Message{Role: role, Content: "第" + string(rune('A'+i)) + "轮内容"})
	}
	out := buildIntentHistory(hist)
	if len(out) == 0 {
		t.Fatal("empty history")
	}
	if strings.Contains(out, "第A轮") {
		t.Fatalf("old history should be trimmed: %s", out)
	}
	if !strings.Contains(out, "第T轮") {
		t.Fatalf("latest history missing: %s", out)
	}
	// 单条过长消息要被截断
	long := buildIntentHistory([]store.Message{{Role: "assistant", Content: strings.Repeat("长", 1000)}})
	if len([]rune(long)) > 320 {
		t.Fatalf("long message not truncated: %d runes", len([]rune(long)))
	}
}

func TestLLMIntentFollowupUsesSessionHistory(t *testing.T) {
	var captured string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		captured = string(b)
		writeMockStream(w, `{"normalized":"请继续完成你上一条周报中尚未写完的「下周计划」部分，不要重复已经给出的完成事项和问题","was_incomplete":false,"completion_notes":[],"clarity":"clear","primary":"write","subtasks":[],"needs":{"web":false,"files":false},"model_tier":"smart","confidence":0.9,"is_followup":true}`)
	}))
	defer srv.Close()
	a, st := newAuthTestAPI(t)
	u, _ := st.UpsertUser("llmfollow@example.com")
	_, _ = st.AddUserModel(store.UserModel{UserID: u.ID, Name: "理解模型", BaseURL: srv.URL + "/v1", Key: "k", Model: "m", Context: 32000})
	sess, _ := st.CreateSession(u.ID, "m")
	_, _ = st.AddMessage(sess.ID, "user", "帮我写个周报", "")
	_, _ = st.AddMessage(sess.ID, "assistant", "本周完成：完成意图升级；下周计划：待补充。", "m")
	rec := postJSON(a, "/api/intent", map[string]any{"text": "继续", "session_id": sess.ID}, sessionCookieForUser(t, a, u.Email))
	out := decodeBody(t, rec)
	if out["is_followup"] != true || out["clarify"] != nil || out["ambiguous"] == true {
		t.Fatalf("followup wrong: %v", out)
	}
	if !strings.Contains(out["normalized"].(string), "继续完成") {
		t.Fatalf("normalized should resolve followup: %v", out["normalized"])
	}
	for _, want := range []string{"本周完成", "下周计划", "历史对话"} {
		if !strings.Contains(captured, want) {
			t.Fatalf("intent request missing history %q", want)
		}
	}
	if strings.Contains(captured, "意图理解器") == false {
		t.Fatal("not an intent request")
	}
}

func TestChatFollowupResolvesContinueAndSendsResolvedText(t *testing.T) {
	var chatUserText string
	var intentSawHistory bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Stream bool             `json:"stream"`
			Msgs   []map[string]any `json:"messages"`
		}
		_ = json.Unmarshal(b, &req)
		if len(req.Msgs) > 0 && strings.Contains(toStr(req.Msgs[0]["content"]), "意图理解器") {
			raw := string(b)
			intentSawHistory = strings.Contains(raw, "下周计划") && strings.Contains(raw, "上周完成了")
			writeMockStream(w, `{"normalized":"请继续完成上一条回答里尚未写完的下周计划，不要重复已经说过的本周总结","was_incomplete":false,"clarity":"clear","primary":"write","subtasks":[],"needs":{"web":false,"files":false},"model_tier":"smart","confidence":0.92,"is_followup":true}`)
			return
		}
		for i := len(req.Msgs) - 1; i >= 0; i-- {
			if req.Msgs[i]["role"] == "user" {
				chatUserText, _ = req.Msgs[i]["content"].(string)
				break
			}
		}
		writeMockStream(w, "好的，继续写下周计划。")
	}))
	defer srv.Close()
	a, st := newAuthTestAPI(t)
	u, _ := st.UpsertUser("llmfollowchat@example.com")
	um, _ := st.AddUserModel(store.UserModel{UserID: u.ID, Name: "聊天模型", BaseURL: srv.URL + "/v1", Key: "k", Model: "m", Context: 32000})
	sess, _ := st.CreateSession(u.ID, um.ID)
	_, _ = st.AddMessage(sess.ID, "user", "帮我写个周报", "")
	_, _ = st.AddMessage(sess.ID, "assistant", "上周完成了意图升级。下周计划：", "m")
	rec := postJSON(a, "/api/chat", map[string]any{"message": "继续", "session_id": sess.ID, "model": um.ID}, sessionCookieForUser(t, a, u.Email))
	if rec.Code != 200 {
		t.Fatalf("chat status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !intentSawHistory {
		t.Fatal("intent analysis did not receive session history")
	}
	if chatUserText != "请继续完成上一条回答里尚未写完的下周计划，不要重复已经说过的本周总结" {
		t.Fatalf("main model should get resolved followup, got %q", chatUserText)
	}
	if !strings.Contains(rec.Body.String(), `"is_followup":true`) {
		t.Fatalf("SSE missing is_followup: %s", rec.Body.String())
	}
}
