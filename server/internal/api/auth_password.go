package api

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode"

	"badseed.local/internal/store"
)

// ---------- 密码哈希（Go 标准库 crypto/pbkdf2，PBKDF2-HMAC-SHA256） ----------

const (
	passwordIterations = 120000
	passwordSaltBytes  = 16
	passwordKeyBytes   = 32
)

func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	dk, err := pbkdf2.Key(sha256.New, string(password), salt, iter, keyLen)
	if err != nil {
		return nil
	}
	return dk
}

func hashPassword(password string) string {
	salt := make([]byte, passwordSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		// 极端情况下退化为带时间前缀的随机盐，仍不落明文
		n := make([]byte, 8)
		_, _ = rand.Read(n)
		copy(salt, []byte(strconv.FormatInt(nowUnixNano(), 10)))
		copy(salt[8:], n)
	}
	dk := pbkdf2SHA256([]byte(password), salt, passwordIterations, passwordKeyBytes)
	return fmt.Sprintf("pbkdf2_sha256$%d$%s$%s", passwordIterations, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(dk))
}

func verifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2_sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1000 || iter > 2000000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(want) != passwordKeyBytes {
		return false
	}
	got := pbkdf2SHA256([]byte(password), salt, iter, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// validPassword 统一密码规则：8-128 位，至少包含一个字母和一个数字。
func validPassword(pw string) error {
	pw = strings.TrimSpace(pw)
	if len(pw) < 8 {
		return errors.New("密码至少需要 8 位")
	}
	if len(pw) > 128 {
		return errors.New("密码最多 128 位")
	}
	hasLetter, hasDigit := false, false
	for _, r := range pw {
		if unicode.IsLetter(r) {
			hasLetter = true
		}
		if unicode.IsDigit(r) {
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return errors.New("密码需要同时包含字母和数字")
	}
	return nil
}

func validAuthEmail(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) < 5 || len(email) > 254 || strings.ContainsAny(email, " \t\r\n") {
		return false
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || strings.ToLower(addr.Address) != email {
		return false
	}
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return false
	}
	return strings.Contains(email[at+1:], ".")
}

// 占位哈希：邮箱不存在时也做一次同等开销的校验，减少通过耗时枚举账号的可能。
var dummyPasswordHash = hashPassword("dummy-password-12345")

// ---------- 注册开关 ----------

// registrationOpen 是否允许新用户自助注册：后台站点设置优先，没设置时沿用环境变量。
func (a *API) registrationOpen() bool {
	if v := strings.TrimSpace(a.st.GetSiteSetting("open_registration")); v != "" {
		return v == "1"
	}
	return !a.cfg.InviteOnly
}

// ---------- 注册 / 密码登录 / 设置密码 / 重置密码 ----------

func (a *API) handleRegister(w http.ResponseWriter, r *http.Request) {
	if a.siteMaintenance() {
		writeErr(w, 503, "系统维护中，请稍后再试")
		return
	}
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if !validAuthEmail(email) {
		writeErr(w, 400, "请填写正确的邮箱地址")
		return
	}
	if isGuestEmail(email) {
		writeErr(w, 400, "访客邮箱不能用于注册，请换一个真实邮箱")
		return
	}
	if err := validPassword(in.Password); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !limiter.allow("register-ip:"+clientIP(r), 20, time.Hour) || !limiter.allow("register-em:"+email, 6, time.Hour) {
		rateLimited(w, "注册尝试太频繁，请稍后再试")
		return
	}
	existing, hash, err := a.st.GetUserAuthByEmail(email)
	if err == nil {
		if existing.Disabled {
			writeErr(w, 403, "账号已被停用，请联系管理员")
			return
		}
		if strings.TrimSpace(hash) != "" {
			writeErr(w, 409, "该邮箱已经注册过，请直接登录；忘记密码可以用邮箱验证码重置")
			return
		}
		// 老账号（验证码登录创建、还没设过密码）：必须验证邮箱验证码后才能补设密码，避免账号被抢注。
		code := strings.TrimSpace(in.Code)
		if code == "" {
			writeJSON(w, 409, map[string]any{"error": "该邮箱已存在但还没有设置密码，请先用「验证码登录」进入，再到设置里设置密码", "need_code": true})
			return
		}
		if err := a.st.ConsumeCode(email, code); err != nil {
			writeErr(w, 400, "邮箱验证码不对或已过期")
			return
		}
		if err := a.st.SetPassword(existing.ID, hashPassword(in.Password)); err != nil {
			writeErr(w, 500, "密码保存失败")
			return
		}
		a.setSessionCookie(w, r, existing.Email)
		writeJSON(w, 200, map[string]any{"ok": true, "user": existing.User, "linked": true})
		return
	}
	if err != sql.ErrNoRows {
		writeErr(w, 500, "读取账号失败")
		return
	}
	if !a.registrationOpen() {
		writeErr(w, 403, "当前暂未开放新用户注册，请联系管理员")
		return
	}
	u, err := a.st.UpsertUser(email)
	if err != nil {
		writeErr(w, 500, "账号创建失败")
		return
	}
	if err := a.st.SetPassword(u.ID, hashPassword(in.Password)); err != nil {
		writeErr(w, 500, "密码保存失败")
		return
	}
	a.setSessionCookie(w, r, u.Email)
	writeJSON(w, 200, map[string]any{"ok": true, "user": u})
}

func (a *API) handleLoginPassword(w http.ResponseWriter, r *http.Request) {
	if a.siteMaintenance() {
		writeErr(w, 503, "系统维护中，请稍后再试")
		return
	}
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	pw := in.Password
	if email == "" || pw == "" {
		writeErr(w, 400, "请填写邮箱和密码")
		return
	}
	if isGuestEmail(email) {
		writeErr(w, 400, "访客账号不支持密码登录，请使用真实邮箱")
		return
	}
	if !limiter.allow("pwlogin-ip:"+clientIP(r), 40, 5*time.Minute) || !limiter.allow("pwlogin-em:"+email, 12, 5*time.Minute) {
		rateLimited(w, "登录尝试太频繁，请稍后再试")
		return
	}
	row, hash, err := a.st.GetUserAuthByEmail(email)
	if err != nil || strings.TrimSpace(hash) == "" {
		_ = verifyPassword(pw, dummyPasswordHash)
		if err == nil && strings.TrimSpace(hash) == "" {
			writeErr(w, 400, "这个邮箱还没有设置密码，请先用验证码登录，再到「设置 → 账户与安全」里设置密码")
			return
		}
		writeErr(w, 400, "邮箱或密码不对")
		return
	}
	if !verifyPassword(pw, hash) {
		writeErr(w, 400, "邮箱或密码不对")
		return
	}
	if row.Disabled || a.st.UserDisabled(row.ID) {
		writeErr(w, 403, "账号已被停用，请联系管理员")
		return
	}
	if a.adminTOTPEnabled(row.ID) {
		ticket := a.sign(row.Email+"|totp", nowUnix()+300)
		writeJSON(w, 200, map[string]any{"need_totp": true, "ticket": ticket})
		return
	}
	a.setSessionCookie(w, r, row.Email)
	writeJSON(w, 200, map[string]any{"ok": true, "user": row.User})
}

// handleSetPassword 已登录用户设置或修改密码：没有密码的账号可直接设置（验证码登录态已证明邮箱归属）；已有密码需验证当前密码。
func (a *API) handleSetPassword(w http.ResponseWriter, r *http.Request, u store.User) {
	if isGuestEmail(u.Email) {
		writeJSON(w, 403, map[string]any{"error": "登录后可以设置登录密码", "login_required": true})
		return
	}
	var in struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if !limiter.allow("setpw:"+strconv.FormatInt(u.ID, 10), 10, time.Hour) {
		rateLimited(w, "操作太频繁，请稍后再试")
		return
	}
	if err := validPassword(in.NewPassword); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	oldHash, _ := a.st.GetPasswordHash(u.ID)
	if strings.TrimSpace(oldHash) != "" {
		if in.CurrentPassword == "" {
			writeErr(w, 400, "请输入当前密码")
			return
		}
		if !verifyPassword(in.CurrentPassword, oldHash) {
			writeErr(w, 400, "当前密码不对")
			return
		}
	}
	if err := a.st.SetPassword(u.ID, hashPassword(in.NewPassword)); err != nil {
		writeErr(w, 500, "密码保存失败")
		return
	}
	a.audit(u, "设置登录密码", "user:"+strconv.FormatInt(u.ID, 10), "updated")
	writeJSON(w, 200, map[string]any{"ok": true, "has_password": true})
}

// handleResetPassword 通过邮箱验证码重置密码（邮件服务配置后可用）。
func (a *API) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email       string `json:"email"`
		Code        string `json:"code"`
		NewPassword string `json:"new_password"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if !validAuthEmail(email) || isGuestEmail(email) {
		writeErr(w, 400, "请填写正确的邮箱地址")
		return
	}
	if err := validPassword(in.NewPassword); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if strings.TrimSpace(in.Code) == "" {
		writeErr(w, 400, "请填写邮箱验证码")
		return
	}
	if !limiter.allow("reset-ip:"+clientIP(r), 20, time.Hour) || !limiter.allow("reset-em:"+email, 6, time.Hour) {
		rateLimited(w, "重置太频繁，请稍后再试")
		return
	}
	if err := a.st.ConsumeCode(email, strings.TrimSpace(in.Code)); err != nil {
		writeErr(w, 400, "验证码不对或已过期")
		return
	}
	row, err := a.st.GetUserByEmail(email)
	if err != nil {
		writeErr(w, 404, "该邮箱还没有注册")
		return
	}
	if row.Disabled || a.st.UserDisabled(row.ID) {
		writeErr(w, 403, "账号已被停用，请联系管理员")
		return
	}
	if err := a.st.SetPassword(row.ID, hashPassword(in.NewPassword)); err != nil {
		writeErr(w, 500, "密码保存失败")
		return
	}
	// 重置密码后让其它设备上的旧登录态失效，需要重新登录。
	_ = a.st.SetPref(row.ID, "sess_ver", newSessionVer())
	a.audit(row.User, "重置登录密码", "user:"+strconv.FormatInt(row.ID, 10), "via email code")
	writeJSON(w, 200, map[string]any{"ok": true})
}
