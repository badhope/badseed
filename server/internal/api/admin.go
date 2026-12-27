package api

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/store"
)

//go:embed admin.html
var adminHTML []byte

func (a *API) handleAdminPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// 管理页是内置单文件页面，脚本/样式内联；只对本站管理员开放，单独放宽到内联资源。
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
	_, _ = w.Write(adminHTML)
}

func (a *API) admin(next authedHandler) http.HandlerFunc {
	return a.auth(func(w http.ResponseWriter, r *http.Request, u store.User) {
		row, err := a.st.GetUserByID(u.ID)
		if err != nil || row.Role != "admin" {
			writeErr(w, 403, "需要管理员权限")
			return
		}
		if !a.adminIPAllowed(r) {
			writeErr(w, 403, "当前 IP 不在管理员白名单内")
			return
		}
		next(w, r, u)
	})
}

func (a *API) audit(u store.User, action, target, detail string) {
	_ = a.st.AddAudit(u.ID, u.Email, action, target, detail)
}

func (a *API) handleAdminAudit(w http.ResponseWriter, r *http.Request, u store.User) {
	writeJSON(w, 200, map[string]any{"items": a.st.ListAudit(200)})
}

func (a *API) handleAdminOverview(w http.ResponseWriter, r *http.Request, u store.User) {
	st := a.st.Stats()
	writeJSON(w, 200, map[string]any{
		"stats":       st,
		"free_daily":  a.cfg.FreeDaily,
		"daily":       a.st.AdminDailyUsage(7),
		"model_usage": a.st.AdminModelUsage(),
		"health":      a.metrics.Snapshot(),
		"budget":      map[string]any{"user_daily_cap": a.cfg.UserDailyCap, "global_daily_cap": a.cfg.GlobalDailyCap},
	})
}

func (a *API) handleAdminUsers(w http.ResponseWriter, r *http.Request, u store.User) {
	users, err := a.st.ListUsers(r.URL.Query().Get("q"))
	if err != nil {
		writeErr(w, 500, "读取用户失败")
		return
	}
	writeJSON(w, 200, map[string]any{"users": users})
}

func (a *API) handleAdminSetRole(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct{ Role string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.SetRole(id, in.Role); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	a.audit(u, "修改角色", "user:"+strconv.FormatInt(id, 10), "role="+in.Role)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleAdminAdjustBalance(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		DeltaYuan float64 `json:"delta_yuan"`
		Reason    string  `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	delta := int64(math.Round(in.DeltaYuan * 1_000_000))
	if delta == 0 {
		writeErr(w, 400, "变动金额不能为 0")
		return
	}
	after, err := a.st.AdjustBalance(id, delta, u.ID, in.Reason)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	a.audit(u, "调整余额", "user:"+strconv.FormatInt(id, 10), "delta_yuan="+strconv.FormatFloat(in.DeltaYuan, 'f', 2, 64)+" reason="+strings.TrimSpace(in.Reason))
	writeJSON(w, 200, map[string]any{"ok": true, "balance_micro": after})
}

func asStringList(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var arr []string
	if err := json.Unmarshal(raw, &arr); err == nil {
		return arr
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		s = strings.ReplaceAll(s, "\n", ",")
		s = strings.ReplaceAll(s, "，", ",")
		out := []string{}
		for _, part := range strings.Split(s, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	return nil
}

func maskKey(k string) string {
	if len(k) <= 8 {
		if k == "" {
			return ""
		}
		return "…"
	}
	return k[:3] + "…" + k[len(k)-4:]
}

func (a *API) handleAdminListProviders(w http.ResponseWriter, r *http.Request, u store.User) {
	list, err := a.st.ListProviders()
	if err != nil {
		writeErr(w, 500, "读取通道失败")
		return
	}
	// 密钥不回传整串，只回打码后的
	for i := range list {
		for j := range list[i].Keys {
			list[i].Keys[j] = maskKey(list[i].Keys[j])
		}
	}
	writeJSON(w, 200, map[string]any{"providers": list})
}

func (a *API) handleAdminSaveProvider(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		ID       string          `json:"id"`
		Name     string          `json:"name"`
		BaseURL  string          `json:"base_url"`
		Keys     json.RawMessage `json:"keys"`
		Models   json.RawMessage `json:"models"`
		Priority int             `json:"priority"`
		Enabled  *bool           `json:"enabled"`
	}
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.BaseURL) == "" {
		writeErr(w, 400, "名称和地址必填")
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	p := store.Provider{ID: in.ID, Name: strings.TrimSpace(in.Name), BaseURL: strings.TrimSpace(in.BaseURL), Keys: asStringList(in.Keys), Models: asStringList(in.Models), Priority: in.Priority, Enabled: enabled}
	// 编辑已有通道但没重填 key 时，保留原来的 key
	if p.ID != "" && len(p.Keys) == 0 {
		if all, err := a.st.ListProviders(); err == nil {
			for _, old := range all {
				if old.ID == p.ID {
					p.Keys = old.Keys
					break
				}
			}
		}
	}
	if p.Priority == 0 {
		p.Priority = 100
	}
	if len(p.Models) == 0 {
		p.Models = []string{"*"}
	}
	if err := a.st.SaveProvider(p); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	a.audit(u, "保存通道", "provider:"+p.ID, fmt.Sprintf("%s priority=%d enabled=%v models=%s", p.Name, p.Priority, p.Enabled, strings.Join(p.Models, ",")))
	writeJSON(w, 200, map[string]any{"ok": true, "id": p.ID})
}

func (a *API) handleAdminDeleteProvider(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := a.st.DeleteProvider(r.PathValue("id")); err != nil {
		writeErr(w, 500, "删除失败")
		return
	}
	a.audit(u, "删除通道", "provider:"+r.PathValue("id"), "")
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleAdminListPrices(w http.ResponseWriter, r *http.Request, u store.User) {
	prices, _ := a.st.ListPrices()
	writeJSON(w, 200, map[string]any{"prices": prices, "models": a.cfg.Models})
}

func (a *API) handleAdminSetPrice(w http.ResponseWriter, r *http.Request, u store.User) {
	model := r.PathValue("model")
	var in struct {
		PricePerK float64 `json:"price_per_k"`
	}
	if err := readJSON(r, &in); err != nil || in.PricePerK < 0 {
		writeErr(w, 400, "价格不对")
		return
	}
	if err := a.st.SetPrice(model, int64(in.PricePerK*1_000_000+0.5)); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	a.audit(u, "修改价格", "model:"+model, "price_per_k="+strconv.FormatFloat(in.PricePerK, 'f', 4, 64))
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleAdminListCodes(w http.ResponseWriter, r *http.Request, u store.User) {
	codes, _ := a.st.ListCodes()
	writeJSON(w, 200, map[string]any{"codes": codes})
}

func (a *API) handleAdminCreateCodes(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		AmountYuan  float64 `json:"amount_yuan"`
		Count       int     `json:"count"`
		ExpiresDays int     `json:"expires_days"`
		Note        string  `json:"note"`
	}
	if err := readJSON(r, &in); err != nil || in.AmountYuan <= 0 || in.AmountYuan > 100000 {
		writeErr(w, 400, "面额必须在 0–100000 元之间")
		return
	}
	if in.Count <= 0 {
		in.Count = 1
	}
	if in.Count > 100 {
		writeErr(w, 400, "单次最多生成 100 个兑换码")
		return
	}
	if in.ExpiresDays < 0 || in.ExpiresDays > 3650 {
		writeErr(w, 400, "有效期必须是 0–3650 天（0 表示永久有效）")
		return
	}
	var expiresAt int64
	if in.ExpiresDays > 0 {
		expiresAt = time.Now().Add(time.Duration(in.ExpiresDays) * 24 * time.Hour).Unix()
	}
	codes, err := a.st.CreateCodesWithOptions(int64(math.Round(in.AmountYuan*1_000_000)), in.Count, expiresAt, in.Note)
	if err != nil {
		writeErr(w, 500, "生成失败")
		return
	}
	a.audit(u, "生成兑换码", "codes", fmt.Sprintf("count=%d amount_yuan=%.2f expires_days=%d", in.Count, in.AmountYuan, in.ExpiresDays))
	writeJSON(w, 200, map[string]any{"codes": codes, "expires_at": expiresAt})
}

func (a *API) handleAdminDisableCode(w http.ResponseWriter, r *http.Request, u store.User) {
	code := strings.ToUpper(strings.TrimSpace(r.PathValue("code")))
	var in struct {
		Disabled bool `json:"disabled"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	ok, err := a.st.SetCodeDisabled(code, in.Disabled)
	if err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	if !ok {
		writeErr(w, 400, "兑换码不存在或已经使用")
		return
	}
	a.audit(u, "停用/恢复兑换码", "code:"+code, fmt.Sprintf("disabled=%v", in.Disabled))
	writeJSON(w, 200, map[string]any{"ok": true, "code": code, "disabled": in.Disabled})
}

func (a *API) handleAdminLogs(w http.ResponseWriter, r *http.Request, u store.User) {
	var uid int64
	if v := r.URL.Query().Get("user_id"); v != "" {
		uid, _ = strconv.ParseInt(v, 10, 64)
	}
	logs, err := a.st.ListUsageLogs(100, uid)
	if err != nil {
		writeErr(w, 500, "读取日志失败")
		return
	}
	writeJSON(w, 200, map[string]any{"logs": logs, "now": time.Now().Unix()})
}

// handleAdminInvite 把邮箱加入受邀名单（邀请制下才能登录）。
func (a *API) handleAdminInvite(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct{ Email string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if !strings.Contains(email, "@") || len(email) < 5 {
		writeErr(w, 400, "邮箱格式不对")
		return
	}
	nu, err := a.st.UpsertUser(email)
	if err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"user": nu})
}

// handleAdminOTP 管理员替某个已受邀邮箱生成登录验证码（没接邮件服务时由管理员转交本人）。
func (a *API) handleAdminOTP(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct{ Email string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if _, err := a.st.GetUserByEmail(email); err != nil {
		writeErr(w, 404, "该邮箱还没受邀，请先点「邀请」")
		return
	}
	code, err := gen6()
	if err != nil {
		writeErr(w, 500, "验证码生成失败")
		return
	}
	if err := a.st.SaveCode(email, code, time.Now().Add(10*time.Minute).Unix()); err != nil {
		writeErr(w, 500, "生成失败")
		return
	}
	writeJSON(w, 200, map[string]any{"email": email, "code": code, "expires_minutes": 10})
}

// handleAdminSetDisabled 停用 / 恢复普通用户账号；管理员账号与当前登录者不允许停用。
func (a *API) handleAdminSetDisabled(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		Disabled bool `json:"disabled"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if id == u.ID {
		writeErr(w, 400, "不能停用当前登录的账号")
		return
	}
	target, err := a.st.GetUserByID(id)
	if err != nil {
		writeErr(w, 404, "用户不存在")
		return
	}
	if target.Role == "admin" {
		writeErr(w, 400, "不能停用管理员账号，请先降为用户")
		return
	}
	if err := a.st.SetUserDisabled(id, in.Disabled); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	a.audit(u, "停用/恢复账号", "user:"+strconv.FormatInt(id, 10), fmt.Sprintf("%s disabled=%v", target.Email, in.Disabled))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleAdminTestProvider 给某个模型通道发一个极小的请求，测每个 key 是否可用及延迟。
func (a *API) handleAdminTestProvider(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	list, err := a.st.ListProviders()
	if err != nil {
		writeErr(w, 500, "读取通道失败")
		return
	}
	var prov *store.Provider
	for i := range list {
		if list[i].ID == id {
			p := list[i]
			prov = &p
			break
		}
	}
	if prov == nil {
		writeErr(w, 404, "通道不存在")
		return
	}
	model := "gpt-4o-mini"
	if len(prov.Models) > 0 && prov.Models[0] != "" {
		model = prov.Models[0]
	}
	type keyResult struct {
		KeyHint string `json:"key_hint"`
		OK      bool   `json:"ok"`
		Ms      int64  `json:"ms"`
		Status  int    `json:"status"`
		Error   string `json:"error,omitempty"`
	}
	keys := prov.Keys
	if len(keys) == 0 {
		keys = []string{""}
	}
	results := make([]keyResult, 0, len(keys))
	url := strings.TrimRight(prov.BaseURL, "/") + "/chat/completions"
	body, _ := json.Marshal(map[string]any{
		"model":      model,
		"messages":   []map[string]any{{"role": "user", "content": "ping"}},
		"max_tokens": 1,
		"stream":     false,
	})
	client := &http.Client{Timeout: 15 * time.Second}
	for _, k := range keys {
		hint := ""
		if len(k) > 4 {
			hint = "…" + k[len(k)-4:]
		} else if k != "" {
			hint = "…" + k
		}
		req, err := http.NewRequestWithContext(r.Context(), "POST", url, bytes.NewReader(body))
		if err != nil {
			results = append(results, keyResult{KeyHint: hint, Error: err.Error()})
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		if k != "" {
			req.Header.Set("Authorization", "Bearer "+k)
		}
		start := time.Now()
		resp, err := client.Do(req)
		ms := time.Since(start).Milliseconds()
		if err != nil {
			results = append(results, keyResult{KeyHint: hint, Ms: ms, Error: "连接失败：" + err.Error()})
			continue
		}
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		resp.Body.Close()
		res := keyResult{KeyHint: hint, Ms: ms, Status: resp.StatusCode}
		if resp.StatusCode == 200 {
			res.OK = true
		} else {
			errText := strings.TrimSpace(string(msg))
			if len([]rune(errText)) > 100 {
				errText = string([]rune(errText)[:100]) + "…"
			}
			res.Error = fmt.Sprintf("HTTP %d：%s", resp.StatusCode, errText)
		}
		results = append(results, res)
	}
	writeJSON(w, 200, map[string]any{"provider_id": id, "model": model, "results": results})
}
