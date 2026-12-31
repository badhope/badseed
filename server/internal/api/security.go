package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"badseed.local/internal/store"
)

// ---------- 管理员 TOTP 二次验证（pquerna/otp，标准 RFC 6238 TOTP） ----------

var totpGenOpts = totp.GenerateOpts{
	Issuer: "Badseed", AccountName: "admin", Period: 30,
	Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
}

var totpValidateOpts = totp.ValidateOpts{
	Period: 30, Skew: 1, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
}

func verifyTOTP(secret, code string) bool {
	code = strings.TrimSpace(code)
	if len(code) != 6 || secret == "" {
		return false
	}
	// 标准 RFC 6238 校验，窗口 ±1 个周期（前后各 30 秒）。
	ok, err := totp.ValidateCustom(code, secret, time.Now().UTC(), totpValidateOpts)
	return err == nil && ok
}

func (a *API) adminTOTPEnabled(userID int64) bool {
	return a.st.GetPref(userID, "totp_enabled") == "1" && a.st.GetPref(userID, "totp_secret") != ""
}

func (a *API) handleAdmin2FAInfo(w http.ResponseWriter, r *http.Request, u store.User) {
	row, _ := a.st.GetUserByID(u.ID)
	writeJSON(w, 200, map[string]any{"enabled": a.adminTOTPEnabled(u.ID), "email": row.Email})
}

func (a *API) handleAdmin2FASetup(w http.ResponseWriter, r *http.Request, u store.User) {
	if a.adminTOTPEnabled(u.ID) {
		writeErr(w, 409, "已开启二次验证，如需重置请先关闭")
		return
	}
	row, _ := a.st.GetUserByID(u.ID)
	opts := totpGenOpts
	opts.AccountName = strings.TrimSpace(row.Email)
	if opts.AccountName == "" {
		opts.AccountName = "admin"
	}
	key, err := totp.Generate(opts)
	if err != nil {
		writeErr(w, 500, "生成二次验证密钥失败")
		return
	}
	sec := key.Secret()
	_ = a.st.SetPref(u.ID, "totp_secret", sec)
	writeJSON(w, 200, map[string]any{"secret": sec, "otpauth": key.URL()})
}

func (a *API) handleAdmin2FAEnable(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Code string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	sec := a.st.GetPref(u.ID, "totp_secret")
	if sec == "" {
		writeErr(w, 400, "请先生成密钥")
		return
	}
	if !verifyTOTP(sec, in.Code) {
		writeErr(w, 400, "验证码不对，请检查手机时间是否准确")
		return
	}
	_ = a.st.SetPref(u.ID, "totp_enabled", "1")
	a.audit(u, "开启管理员二次验证", "user", fmt.Sprint(u.ID))
	writeJSON(w, 200, map[string]any{"ok": true, "enabled": true})
}

func (a *API) handleAdmin2FADisable(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Code string `json:"code"`
	}
	_ = readJSON(r, &in)
	sec := a.st.GetPref(u.ID, "totp_secret")
	if a.adminTOTPEnabled(u.ID) && !verifyTOTP(sec, in.Code) {
		writeErr(w, 400, "验证码不对")
		return
	}
	_ = a.st.SetPref(u.ID, "totp_enabled", "0")
	_ = a.st.SetPref(u.ID, "totp_secret", "")
	a.audit(u, "关闭管理员二次验证", "user", fmt.Sprint(u.ID))
	writeJSON(w, 200, map[string]any{"ok": true, "enabled": false})
}

func (a *API) handleVerifyTOTP(w http.ResponseWriter, r *http.Request) {
	var in struct{ Ticket, Code string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if !limiter.allow("totp:"+clientIP(r), 20, 5*time.Minute) {
		rateLimited(w, "尝试太频繁，请稍后再试")
		return
	}
	token := strings.TrimSpace(in.Ticket)
	email, ok := a.parse(token)
	if !ok || !strings.HasSuffix(email, "|totp") {
		writeErr(w, 400, "登录验证已过期，请重新获取邮箱验证码")
		return
	}
	email = strings.TrimSuffix(email, "|totp")
	row, err := a.st.GetUserByEmail(email)
	if err != nil {
		writeErr(w, 400, "登录验证已过期，请重新获取邮箱验证码")
		return
	}
	u := row.User
	if a.st.UserDisabled(u.ID) {
		writeErr(w, 403, "账号已被停用，请联系管理员")
		return
	}
	if !a.adminTOTPEnabled(u.ID) || !verifyTOTP(a.st.GetPref(u.ID, "totp_secret"), in.Code) {
		writeErr(w, 400, "动态验证码不对，请重试")
		return
	}
	a.setSessionCookie(w, r, u.Email)
	writeJSON(w, 200, map[string]any{"user": u})
}

// ---------- 管理员 IP 白名单 ----------
func (a *API) adminIPAllowed(r *http.Request) bool {
	raw := strings.TrimSpace(a.st.GetSiteSetting("admin_ip_allowlist"))
	if raw == "" {
		return true
	}
	ipStr := clientIP(r)
	// 反代场景下若拿到的是回环地址，则无法按真实来源限制，放行以免自锁
	if ipStr == "127.0.0.1" || ipStr == "::1" {
		return true
	}
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "/") {
			if _, cidr, err := net.ParseCIDR(part); err == nil && cidr.Contains(ip) {
				return true
			}
		} else if p := net.ParseIP(part); p != nil && p.Equal(ip) {
			return true
		}
	}
	return false
}

// ---------- 内容审核（开关预留，可接外部审核地址或使用本地基础词表） ----------
func (a *API) moderationBlocked(ctx context.Context, text string) bool {
	if a.st.GetSiteSetting("moderation_enabled") != "1" {
		return false
	}
	// 1) 配置了外部审核服务就调用（POST {"text":"..."}，期望返回 {"flagged":true}）
	if u := strings.TrimSpace(a.st.GetSiteSetting("moderation_url")); u != "" {
		body, _ := json.Marshal(map[string]any{"text": text})
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(cctx, "POST", u, bytes.NewReader(body))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				defer resp.Body.Close()
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
				var out struct {
					Flagged bool `json:"flagged"`
					Block   bool `json:"block"`
				}
				if json.Unmarshal(raw, &out) == nil && (out.Flagged || out.Block) {
					return true
				}
			} else if resp != nil {
				resp.Body.Close()
			}
		}
	}
	// 2) 本地基础词表兜底
	low := strings.ToLower(text)
	for _, kw := range []string{"制毒", "制枪", "买枪", "卖枪", "赌博网站", "博彩网站", "儿童色情", "自杀教程", "炸弹制作"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// ---------- 分享页 OG 图 ----------
func (a *API) handleShareOG(w http.ResponseWriter, r *http.Request) {
	if !limiter.allow("share-og:"+clientIP(r), 120, time.Minute) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	title := "Badseed"
	desc := "把想法种下的个人 AI 工作台：多模型对话、资料、自动化与工作区"
	id := strings.TrimSuffix(r.PathValue("name"), ".svg")
	if sh, err := a.st.GetShare(id); err == nil {
		if sess, err2 := a.st.GetSession(sh.UserID, sh.SessionID); err2 == nil {
			if sh.Password != "" {
				title = "受密码保护的分享"
			} else {
				title = sess.Title
				if msgs, e := a.st.MessagesBySessionPublic(sh.SessionID); e == nil && len(msgs) > 0 {
					desc = truncRunes(strings.TrimSpace(strings.ReplaceAll(msgs[0].Content, "\n", " ")), 80)
				}
			}
		}
	}
	// 简易按字数折行（每行约 18 个汉字）
	lines := []string{}
	rt := []rune(title)
	for len(rt) > 0 {
		n := 18
		if len(rt) < n {
			n = len(rt)
		}
		lines = append(lines, html.EscapeString(string(rt[:n])))
		rt = rt[n:]
		if len(lines) >= 3 {
			break
		}
	}
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630" viewBox="0 0 1200 630">`)
	b.WriteString(`<defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#0A0A0A"/><stop offset="1" stop-color="#262626"/></linearGradient></defs>`)
	b.WriteString(`<rect width="1200" height="630" fill="url(#g)"/>`)
	b.WriteString(`<circle cx="1050" cy="110" r="180" fill="#FAFAFA" opacity="0.06"/><circle cx="180" cy="560" r="220" fill="#FAFAFA" opacity="0.04"/>`)
	b.WriteString(`<text x="80" y="120" fill="#A3A3A3" font-size="34" font-family="system-ui, -apple-system, 'PingFang SC', 'Microsoft YaHei', sans-serif">Badseed · 对话分享</text>`)
	y := 250
	for _, ln := range lines {
		b.WriteString(fmt.Sprintf(`<text x="80" y="%d" fill="#FAFAFA" font-size="72" font-weight="700" font-family="system-ui, -apple-system, 'PingFang SC', 'Microsoft YaHei', sans-serif">%s</text>`, y, ln))
		y += 95
	}
	d := []rune(desc)
	if len(d) > 34 {
		d = d[:34]
	}
	b.WriteString(fmt.Sprintf(`<text x="80" y="530" fill="#A3A3A3" font-size="30" font-family="system-ui, -apple-system, 'PingFang SC', 'Microsoft YaHei', sans-serif">%s</text>`, html.EscapeString(string(d))))
	b.WriteString(`</svg>`)
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(b.String()))
}
