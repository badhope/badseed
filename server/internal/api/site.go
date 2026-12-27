package api

import (
	"context"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"badseed.local/internal/store"
)

// ---------- 站点公告、维护开关与反馈 ----------

func (a *API) siteMaintenance() bool {
	return a.st.GetSiteSetting("maintenance") == "1"
}

func (a *API) handleSiteStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"announcement":        a.st.GetSiteSetting("announcement"),
		"maintenance":         a.siteMaintenance(),
		"maintenance_message": a.st.GetSiteSetting("maintenance_message"),
		"feedback_enabled":    true,
		"registration_open":   a.registrationOpen(),
		"mail_ready":          a.mailReady(),
	})
}

var feedbackCategories = map[string]bool{"使用问题": true, "功能建议": true, "报告故障": true, "其他": true}

func (a *API) handleFeedback(w http.ResponseWriter, r *http.Request, u store.User) {
	if !limiter.allow("feedback:"+strconv.FormatInt(u.ID, 10), 5, time.Hour) || !limiter.allow("feedback-ip:"+clientIP(r), 12, time.Hour) {
		rateLimited(w, "反馈提交太频繁，请稍后再试")
		return
	}
	var in struct {
		Category string `json:"category"`
		Content  string `json:"content"`
		Contact  string `json:"contact"`
		Page     string `json:"page"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.Content = strings.TrimSpace(in.Content)
	if utf8.RuneCountInString(in.Content) < 2 {
		writeErr(w, 400, "请多写几个字，方便我们理解问题")
		return
	}
	if utf8.RuneCountInString(in.Content) > 1000 {
		writeErr(w, 400, "反馈内容最多 1000 字")
		return
	}
	cat := strings.TrimSpace(in.Category)
	if !feedbackCategories[cat] {
		cat = "其他"
	}
	contact := clipRunes(strings.TrimSpace(in.Contact), 100)
	page := clipRunes(strings.TrimSpace(in.Page), 200)
	// 反馈提交后不一定立刻能看页面，给明确入口：可在“问题反馈”面板里看处理进度与回复。
	f, err := a.st.AddFeedback(u.ID, u.Email, cat, in.Content, contact, page)
	if err != nil {
		writeErr(w, 500, "提交失败")
		return
	}
	writeJSON(w, 200, map[string]any{"feedback": f})
}

func (a *API) handleMyFeedback(w http.ResponseWriter, r *http.Request, u store.User) {
	list, err := a.st.ListFeedbackByUser(u.ID, 20)
	if err != nil {
		writeErr(w, 500, "读取反馈失败")
		return
	}
	writeJSON(w, 200, map[string]any{"items": list})
}

func (a *API) handleAdminSite(w http.ResponseWriter, r *http.Request, u store.User) {
	list, _ := a.st.ListFeedback(100)
	writeJSON(w, 200, map[string]any{
		"announcement":        a.st.GetSiteSetting("announcement"),
		"maintenance":         a.siteMaintenance(),
		"maintenance_message": a.st.GetSiteSetting("maintenance_message"),
		"moderation_enabled":  a.st.GetSiteSetting("moderation_enabled") == "1",
		"moderation_url":      a.st.GetSiteSetting("moderation_url"),
		"admin_ip_allowlist":  a.st.GetSiteSetting("admin_ip_allowlist"),
		"feedback":            list,
		"registration_open":   a.registrationOpen(),
		"mail_ready":          a.mailReady(),
	})
}

func (a *API) handleAdminSaveSite(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Announcement       string `json:"announcement"`
		Maintenance        bool   `json:"maintenance"`
		MaintenanceMessage string `json:"maintenance_message"`
		ModerationEnabled  bool   `json:"moderation_enabled"`
		ModerationURL      string `json:"moderation_url"`
		AdminIPAllowlist   string `json:"admin_ip_allowlist"`
		RegistrationOpen   *bool  `json:"registration_open"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	ann := strings.TrimSpace(in.Announcement)
	mm := strings.TrimSpace(in.MaintenanceMessage)
	ann = clipRunes(ann, 300)
	mm = clipRunes(mm, 200)
	_ = a.st.SetSiteSetting("announcement", ann)
	if in.Maintenance {
		_ = a.st.SetSiteSetting("maintenance", "1")
	} else {
		_ = a.st.SetSiteSetting("maintenance", "0")
	}
	_ = a.st.SetSiteSetting("maintenance_message", mm)
	if in.ModerationEnabled {
		_ = a.st.SetSiteSetting("moderation_enabled", "1")
	} else {
		_ = a.st.SetSiteSetting("moderation_enabled", "0")
	}
	_ = a.st.SetSiteSetting("moderation_url", strings.TrimSpace(in.ModerationURL))
	_ = a.st.SetSiteSetting("admin_ip_allowlist", strings.TrimSpace(in.AdminIPAllowlist))
	if in.RegistrationOpen != nil {
		if *in.RegistrationOpen {
			_ = a.st.SetSiteSetting("open_registration", "1")
		} else {
			_ = a.st.SetSiteSetting("open_registration", "0")
		}
	}
	a.audit(u, "保存站点设置", "site", "maintenance="+strconv.FormatBool(in.Maintenance)+" announcement="+truncRunes(ann, 30))
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleAdminFeedbackDone(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if id <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.MarkFeedbackDone(id); err != nil {
		writeErr(w, 500, "操作失败")
		return
	}
	a.audit(u, "标记反馈已处理", "feedback:"+strconv.FormatInt(id, 10), "")
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleAdminFeedbackReply(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if id <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	var in struct {
		Reply string `json:"reply"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	reply := strings.TrimSpace(in.Reply)
	if utf8.RuneCountInString(reply) < 1 {
		writeErr(w, 400, "回复内容不能为空")
		return
	}
	if utf8.RuneCountInString(reply) > 1000 {
		writeErr(w, 400, "回复内容最多 1000 字")
		return
	}
	if err := a.st.ReplyFeedback(id, reply); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	a.audit(u, "回复用户反馈", "feedback:"+strconv.FormatInt(id, 10), truncRunes(reply, 60))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- 免登录体验 ----------

func (a *API) handleTryChat(w http.ResponseWriter, r *http.Request) {
	if a.siteMaintenance() {
		writeErr(w, 503, "系统维护中，请稍后再试")
		return
	}
	cands := a.autoModelList()
	if len(cands) == 0 {
		writeErr(w, 503, "平台不内置模型：请直接进入 Badseed，在「设置 → 模型与能力」填上自己的模型接口地址和 Key 就能开始对话。")
		return
	}
	if !limiter.allow("try:"+clientIP(r), 8, 10*time.Minute) {
		rateLimited(w, "体验次数用完了，登录后可以继续聊")
		return
	}
	var in struct {
		Message string `json:"message"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	msg := strings.TrimSpace(in.Message)
	if msg == "" {
		writeErr(w, 400, "先写点什么吧")
		return
	}
	if a.moderationBlocked(r.Context(), msg) {
		writeErr(w, 403, "内容包含不适合发布的信息，请修改后再试")
		return
	}
	msg = clipRunes(msg, 500)
	prompt := []map[string]any{
		{"role": "system", "content": "你是 Badseed，一个安静可靠的中文个人助手。回答简洁直接、自然，不说套话。这是免登录体验，回答控制在 300 字以内。"},
		{"role": "user", "content": msg},
	}
	// 依次试几条通道，任何一条能答就用，避免第一条通道挂了体验区直接空白。
	if len(cands) > 3 {
		cands = cands[:3]
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	var lastErr error
	quotaHit := false
	for _, m := range cands {
		reply, err := a.complete(ctx, m, prompt)
		if err == nil && strings.TrimSpace(reply) != "" {
			writeJSON(w, 200, map[string]any{"reply": strings.TrimSpace(reply), "model_name": m.Name})
			return
		}
		lastErr = err
		low := ""
		if err != nil {
			low = strings.ToLower(err.Error())
		}
		if strings.Contains(low, "额度") || strings.Contains(low, "quota") || strings.Contains(low, "429") || strings.Contains(low, "balance") || err == nil {
			quotaHit = true
		}
		if ctx.Err() != nil {
			break
		}
	}
	if quotaHit {
		writeErr(w, 503, "免登录体验通道当前额度用完了。注册后到「设置 → 模型与能力」填上你自己的模型密钥就能继续用，不花平台额度。")
		return
	}
	if lastErr != nil {
		writeErr(w, 502, "模型暂时没有响应，请稍后再试")
		return
	}
	writeErr(w, 502, "模型暂时没有响应，请稍后再试")
}

// ---------- 公开分享页 OG 预渲染 ----------

func (a *API) handleSharePage(w http.ResponseWriter, r *http.Request) {
	dir := a.cfg.WebDir
	indexPath := filepath.Join(dir, "index.html")
	raw, err := os.ReadFile(indexPath)
	if err != nil {
		writeErr(w, 404, "前端还没构建")
		return
	}
	page := string(raw)
	title := "Badseed"
	desc := "Badseed · 把想法种下的个人 AI 工作台：多模型对话、资料、自动化与工作区"
	if sh, err := a.st.GetShare(r.PathValue("id")); err == nil {
		if sess, err2 := a.st.GetSession(sh.UserID, sh.SessionID); err2 == nil {
			if sh.Password != "" {
				title = "受密码保护的分享 · Badseed"
				desc = "这条对话设置了访问密码，输入密码后查看。"
			} else {
				title = sess.Title + " · Badseed"
				if msgs, e := a.st.MessagesBySessionPublic(sh.SessionID); e == nil {
					for _, m := range msgs {
						t := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(m.Content, "\n", " "), "\r", " "))
						if t != "" {
							desc = truncRunes(t, 110)
							break
						}
					}
				}
			}
		}
	}
	et := html.EscapeString(title)
	ed := html.EscapeString(desc)
	page = strings.Replace(page, "<title>Badseed</title>", "<title>"+et+"</title>", 1)
	base := strings.TrimRight(a.cfg.PublicURL, "/")
	if base == "" {
		base = "https://" + r.Host
	}
	ogImg := base + "/og/" + r.PathValue("id") + ".svg"
	meta := `<meta property="og:image" content="` + html.EscapeString(ogImg) + `" />
    <meta property="og:image:width" content="1200" />
    <meta property="og:image:height" content="630" />
    <meta property="og:image:type" content="image/svg+xml" />
    <meta property="og:title" content="` + et + `" />
    <meta property="og:description" content="` + ed + `" />
    <meta property="og:type" content="article" />
    <meta property="og:site_name" content="Badseed" />
    <meta name="twitter:card" content="summary_large_image" />
    <meta name="twitter:title" content="` + et + `" />
    <meta name="twitter:description" content="` + ed + `" />
    <meta name="description" content="` + ed + `" />
  </head>`
	page = strings.Replace(page, "</head>", meta, 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(page))
}
