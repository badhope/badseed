package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/search"
	"badseed.local/internal/store"
)

// ---------- 外部服务配置：后台可视化填写，数据库覆盖 env ----------

type svcFieldDef struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Placeholder string   `json:"placeholder"`
	Secret      bool     `json:"secret"`
	Options     []string `json:"options,omitempty"`
	Help        string   `json:"help,omitempty"`
}

type svcDef struct {
	Name   string        `json:"name"`
	Title  string        `json:"title"`
	Desc   string        `json:"desc"`
	Fields []svcFieldDef `json:"fields"`
}

var serviceDefs = []svcDef{
	{
		Name: "smtp", Title: "邮件发送（SMTP）", Desc: "用来发登录验证码、提醒通知邮件。填好并保存后立即生效，不用重启。",
		Fields: []svcFieldDef{
			{Key: "host", Label: "SMTP 主机", Placeholder: "smtp.qq.com"},
			{Key: "port", Label: "端口", Placeholder: "465"},
			{Key: "user", Label: "账号", Placeholder: "you@example.com"},
			{Key: "pass", Label: "密码 / 授权码", Secret: true, Placeholder: "授权码（留空则保持原值）"},
			{Key: "from", Label: "发件人地址", Placeholder: "notify@example.com"},
		},
	},
	{
		Name: "stt", Title: "语音识别（STT）", Desc: "OpenAI 兼容的 /audio/transcriptions 接口，用于语音输入。没配置时用户端会提示可用自己的 Key。",
		Fields: []svcFieldDef{
			{Key: "base", Label: "接口地址", Placeholder: "https://api.example.com/v1"},
			{Key: "key", Label: "API Key", Secret: true, Placeholder: "留空则保持原值"},
			{Key: "model", Label: "模型", Placeholder: "whisper-1"},
		},
	},
	{
		Name: "tts", Title: "语音合成（TTS）", Desc: "OpenAI 兼容的 /audio/speech 接口，用于把回答读出来。",
		Fields: []svcFieldDef{
			{Key: "base", Label: "接口地址", Placeholder: "https://api.example.com/v1"},
			{Key: "key", Label: "API Key", Secret: true, Placeholder: "留空则保持原值"},
			{Key: "model", Label: "模型", Placeholder: "tts-1"},
			{Key: "voice", Label: "音色", Placeholder: "alloy"},
		},
	},
	{
		Name: "image", Title: "图片生成（Images）", Desc: "OpenAI 兼容的 /images/generations 接口；用于对话里的 /image 绘图。用户也可以在设置里填自己的 Key。",
		Fields: []svcFieldDef{
			{Key: "base", Label: "接口地址", Placeholder: "https://api.example.com/v1"},
			{Key: "key", Label: "API Key", Secret: true, Placeholder: "留空则保持原值"},
			{Key: "model", Label: "模型", Placeholder: "gpt-image-1"},
		},
	},
	{
		Name: "realtime", Title: "实时语音对话（Realtime）", Desc: "OpenAI 兼容的 Realtime WebSocket 接口（/v1/realtime），用于低延迟实时语音通话。未配置时仍可使用现有语音识别 + 合成通话。",
		Fields: []svcFieldDef{
			{Key: "base", Label: "接口地址", Placeholder: "https://api.example.com/v1"},
			{Key: "key", Label: "API Key", Secret: true, Placeholder: "留空则保持原值"},
			{Key: "model", Label: "模型", Placeholder: "gpt-4o-realtime-preview"},
			{Key: "voice", Label: "音色", Placeholder: "alloy"},
		},
	},
	{
		Name: "search", Title: "联网搜索", Desc: "默认免费必应可直接使用；填博查或 SearXNG 后自动切换为更稳定的来源。",
		Fields: []svcFieldDef{
			{Key: "provider", Label: "来源", Placeholder: "bing / searx / bocha", Options: []string{"", "bing", "searx", "bocha"}, Help: "留空自动选择：有 SearXNG 用 SearXNG，有博查 Key 用博查，否则免费必应"},
			{Key: "searx_url", Label: "SearXNG 地址", Placeholder: "https://searx.example.com"},
			{Key: "api_base", Label: "博查接口地址", Placeholder: "https://api.bochaai.com/v1"},
			{Key: "api_key", Label: "博查 API Key", Secret: true, Placeholder: "留空则保持原值"},
		},
	},
	{
		Name: "offsite", Title: "异地加密备份（WebDAV）", Desc: "填写 WebDAV 目录后，每次本地备份会自动用口令加密（AES-256-GCM）并上传一份 .enc；口令只存服务器。",
		Fields: []svcFieldDef{
			{Key: "url", Label: "WebDAV 目录地址", Placeholder: "https://dav.example.com/badseed-backups"},
			{Key: "user", Label: "用户名（可选）", Placeholder: "dav-user"},
			{Key: "pass", Label: "密码（可选）", Secret: true, Placeholder: "留空则保持原值"},
			{Key: "key", Label: "备份加密口令", Secret: true, Placeholder: "留空则保持原值；请妥善保存"},
		},
	},
	{
		Name: "pay", Title: "在线支付（易支付）", Desc: "接入易支付兼容网关后，用户可在设置页在线充值。没配时仍可用兑换码。",
		Fields: []svcFieldDef{
			{Key: "gateway", Label: "网关地址", Placeholder: "https://pay.example.com"},
			{Key: "pid", Label: "商户 ID（PID）", Placeholder: "1001"},
			{Key: "key", Label: "商户密钥", Secret: true, Placeholder: "留空则保持原值"},
			{Key: "types", Label: "支付方式", Placeholder: "alipay,wxpay"},
		},
	},
}

func svcDefByName(name string) (svcDef, bool) {
	for _, d := range serviceDefs {
		if d.Name == name {
			return d, true
		}
	}
	return svcDef{}, false
}

func maskHint(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if len(v) <= 4 {
		return "****"
	}
	return "…" + v[len(v)-4:]
}

type smtpCfg struct {
	Host string
	Port string
	User string
	Pass string
	From string
}

func (a *API) smtpCfg() smtpCfg {
	c := smtpCfg{Host: a.cfg.SMTPHost, Port: a.cfg.SMTPPort, User: a.cfg.SMTPUser, Pass: a.cfg.SMTPPass, From: a.cfg.SMTPFrom}
	if c.Port == "" {
		c.Port = "465"
	}
	if svc, ok, _ := a.st.GetExternalService("smtp"); ok {
		v := svc.Values
		overlay(&c.Host, v["host"])
		overlay(&c.Port, v["port"])
		overlay(&c.User, v["user"])
		overlay(&c.Pass, v["pass"])
		overlay(&c.From, v["from"])
	}
	return c
}

func overlay(dst *string, v string) {
	if strings.TrimSpace(v) != "" {
		*dst = strings.TrimSpace(v)
	}
}

type voiceCfg struct {
	Base  string
	Key   string
	Model string
	Voice string
}

func (a *API) platformSTT() voiceCfg {
	c := voiceCfg{Base: a.cfg.STTBase, Key: a.cfg.STTKey, Model: a.cfg.STTModel}
	if svc, ok, _ := a.st.GetExternalService("stt"); ok {
		v := svc.Values
		overlay(&c.Base, v["base"])
		overlay(&c.Key, v["key"])
		overlay(&c.Model, v["model"])
	}
	c.Base = strings.TrimRight(c.Base, "/")
	if c.Model == "" {
		c.Model = "whisper-1"
	}
	return c
}

func (a *API) platformTTS() voiceCfg {
	c := voiceCfg{Base: a.cfg.TTSBase, Key: a.cfg.TTSKey, Model: a.cfg.TTSModel, Voice: a.cfg.TTSVoice}
	if svc, ok, _ := a.st.GetExternalService("tts"); ok {
		v := svc.Values
		overlay(&c.Base, v["base"])
		overlay(&c.Key, v["key"])
		overlay(&c.Model, v["model"])
		overlay(&c.Voice, v["voice"])
	}
	c.Base = strings.TrimRight(c.Base, "/")
	if c.Model == "" {
		c.Model = "tts-1"
	}
	if c.Voice == "" {
		c.Voice = "alloy"
	}
	return c
}

type payCfg struct {
	Gateway string
	PID     string
	Key     string
	Types   string
}

func (a *API) payCfg() payCfg {
	c := payCfg{Gateway: a.cfg.PayGateway, PID: a.cfg.PayPID, Key: a.cfg.PayKey, Types: a.cfg.PayTypes}
	if svc, ok, _ := a.st.GetExternalService("pay"); ok {
		v := svc.Values
		overlay(&c.Gateway, v["gateway"])
		overlay(&c.PID, v["pid"])
		overlay(&c.Key, v["key"])
		overlay(&c.Types, v["types"])
	}
	c.Gateway = strings.TrimRight(c.Gateway, "/")
	if strings.TrimSpace(c.Types) == "" {
		c.Types = "alipay,wxpay"
	}
	return c
}

type offsiteCfg struct {
	URL  string
	User string
	Pass string
	Key  string
}

func (a *API) offsiteCfg() offsiteCfg {
	c := offsiteCfg{}
	if svc, ok, _ := a.st.GetExternalService("offsite"); ok {
		c.URL = strings.TrimRight(strings.TrimSpace(svc.Values["url"]), "/")
		c.User = strings.TrimSpace(svc.Values["user"])
		c.Pass = strings.TrimSpace(svc.Values["pass"])
		c.Key = strings.TrimSpace(svc.Values["key"])
	}
	return c
}

func (a *API) platformSearch() search.Options {
	o := search.Options{Provider: a.cfg.SearchProvider, SearxURL: a.cfg.SearchSearxURL, APIBase: a.cfg.SearchAPIBase, APIKey: a.cfg.SearchAPIKey}
	if svc, ok, _ := a.st.GetExternalService("search"); ok {
		v := svc.Values
		overlay(&o.Provider, v["provider"])
		overlay(&o.SearxURL, v["searx_url"])
		overlay(&o.APIBase, v["api_base"])
		overlay(&o.APIKey, v["api_key"])
	}
	return o
}

func (a *API) applySearchRuntime() {
	o := a.platformSearch()
	search.Configure(o.Provider, o.SearxURL, o.APIBase, o.APIKey)
}

func (a *API) serviceReady(name string) bool {
	switch name {
	case "smtp":
		c := a.smtpCfg()
		return strings.TrimSpace(c.Host) != "" && (strings.TrimSpace(c.From) != "" || strings.TrimSpace(c.User) != "")
	case "stt":
		c := a.platformSTT()
		return c.Base != "" && c.Key != ""
	case "tts":
		c := a.platformTTS()
		return c.Base != "" && c.Key != ""
	case "image":
		c := a.platformImage()
		return c.Base != "" && c.Key != ""
	case "realtime":
		c := a.platformRealtime()
		return c.Base != "" && c.Key != ""
	case "search":
		return true // 未配置时免费必应兜底
	case "offsite":
		c := a.offsiteCfg()
		return c.URL != "" && c.Key != ""
	case "pay":
		c := a.payCfg()
		return c.Gateway != "" && c.PID != "" && c.Key != ""
	}
	return false
}

func (a *API) serviceAdminView(d svcDef) map[string]any {
	_, hasDB, _ := a.st.GetExternalService(d.Name)
	values := map[string]string{}
	secrets := map[string]any{}
	// 先给非敏感字段展示当前生效值（env 或默认值），方便管理员看到现状并覆盖
	switch d.Name {
	case "smtp":
		c := a.smtpCfg()
		values["host"], values["port"], values["user"], values["from"] = c.Host, c.Port, c.User, c.From
	case "stt":
		c := a.platformSTT()
		values["base"], values["model"] = c.Base, c.Model
	case "tts":
		c := a.platformTTS()
		values["base"], values["model"], values["voice"] = c.Base, c.Model, c.Voice
	case "image":
		c := a.platformImage()
		values["base"], values["model"] = c.Base, c.Model
	case "realtime":
		c := a.platformRealtime()
		values["base"], values["model"], values["voice"] = c.Base, c.Model, c.Voice
	case "search":
		o := a.platformSearch()
		values["provider"], values["searx_url"], values["api_base"] = o.Provider, o.SearxURL, o.APIBase
	case "offsite":
		c := a.offsiteCfg()
		values["url"], values["user"] = c.URL, c.User
	case "pay":
		c := a.payCfg()
		values["gateway"], values["pid"], values["types"] = c.Gateway, c.PID, c.Types
	}
	// 当前生效密钥（env / DB）只回掩码与是否已设置
	switch d.Name {
	case "smtp":
		k := a.smtpCfg().Pass
		secrets["pass"] = map[string]any{"set": k != "", "hint": maskHint(k)}
	case "stt":
		k := a.platformSTT().Key
		secrets["key"] = map[string]any{"set": k != "", "hint": maskHint(k)}
	case "tts":
		k := a.platformTTS().Key
		secrets["key"] = map[string]any{"set": k != "", "hint": maskHint(k)}
	case "image":
		k := a.platformImage().Key
		secrets["key"] = map[string]any{"set": k != "", "hint": maskHint(k)}
	case "realtime":
		k := a.platformRealtime().Key
		secrets["key"] = map[string]any{"set": k != "", "hint": maskHint(k)}
	case "search":
		k := a.platformSearch().APIKey
		secrets["api_key"] = map[string]any{"set": k != "", "hint": maskHint(k)}
	case "offsite":
		c := a.offsiteCfg()
		secrets["pass"] = map[string]any{"set": c.Pass != "", "hint": maskHint(c.Pass)}
		secrets["key"] = map[string]any{"set": c.Key != "", "hint": maskHint(c.Key)}
	case "pay":
		k := a.payCfg().Key
		secrets["key"] = map[string]any{"set": k != "", "hint": maskHint(k)}
	}
	source := "none"
	if hasDB {
		source = "db"
	} else if a.serviceHasEnv(d.Name) {
		source = "env"
	} else if d.Name == "search" {
		source = "default"
	}
	return map[string]any{
		"name":    d.Name,
		"title":   d.Title,
		"desc":    d.Desc,
		"fields":  d.Fields,
		"values":  values,
		"secrets": secrets,
		"ready":   a.serviceReady(d.Name),
		"source":  source,
		"summary": a.serviceSummary(d.Name),
	}
}

func (a *API) serviceHasEnv(name string) bool {
	switch name {
	case "smtp":
		return a.cfg.SMTPHost != ""
	case "stt":
		return a.cfg.STTBase != "" || a.cfg.STTKey != ""
	case "tts":
		return a.cfg.TTSBase != "" || a.cfg.TTSKey != ""
	case "search":
		return a.cfg.SearchProvider != "" || a.cfg.SearchSearxURL != "" || a.cfg.SearchAPIBase != "" || a.cfg.SearchAPIKey != ""
	case "offsite":
		return false
	case "pay":
		return a.cfg.PayGateway != "" || a.cfg.PayPID != "" || a.cfg.PayKey != ""
	}
	return false
}

func (a *API) serviceSummary(name string) string {
	switch name {
	case "smtp":
		c := a.smtpCfg()
		if c.Host == "" {
			return "未配置"
		}
		return c.Host + ":" + c.Port + " · " + c.From
	case "stt":
		c := a.platformSTT()
		if c.Base == "" || c.Key == "" {
			return "未配置"
		}
		return c.Base + " · " + c.Model
	case "tts":
		c := a.platformTTS()
		if c.Base == "" || c.Key == "" {
			return "未配置"
		}
		return c.Base + " · " + c.Model + " / " + c.Voice
	case "image":
		c := a.platformImage()
		if c.Base == "" || c.Key == "" {
			return "未配置"
		}
		return c.Base + " · " + c.Model
	case "realtime":
		c := a.platformRealtime()
		if c.Base == "" || c.Key == "" {
			return "未配置"
		}
		return c.Base + " · " + c.Model + " / " + c.Voice
	case "search":
		o := a.platformSearch()
		p := search.ActiveProvider(o)
		if p == "bocha" {
			return "博查 · " + o.APIBase
		}
		if p == "searx" {
			return "SearXNG · " + o.SearxURL
		}
		return "必应（免费）"
	case "offsite":
		c := a.offsiteCfg()
		if c.URL == "" || c.Key == "" {
			return "未配置"
		}
		return c.URL + " · 已加密上传"
	case "pay":
		c := a.payCfg()
		if c.Gateway == "" || c.PID == "" || c.Key == "" {
			return "未配置"
		}
		return c.Gateway + " · PID " + c.PID + " · " + c.Types
	}
	return ""
}

func (a *API) handleAdminServices(w http.ResponseWriter, r *http.Request, u store.User) {
	out := make([]map[string]any, 0, len(serviceDefs))
	for _, d := range serviceDefs {
		out = append(out, a.serviceAdminView(d))
	}
	writeJSON(w, 200, map[string]any{"services": out, "push": a.pushAdminView()})
}

func (a *API) handleAdminSaveService(w http.ResponseWriter, r *http.Request, u store.User) {
	name := r.PathValue("name")
	d, ok := svcDefByName(name)
	if !ok {
		writeErr(w, 404, "未知的外部服务")
		return
	}
	var in map[string]string
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	stored, _, _ := a.st.GetExternalService(name)
	vals := map[string]string{}
	for k, v := range stored.Values {
		vals[k] = v
	}
	for _, f := range d.Fields {
		if f.Secret {
			raw := strings.TrimSpace(in[f.Key])
			if raw != "" {
				vals[f.Key] = raw
			}
			continue
		}
		if raw, exists := in[f.Key]; exists {
			raw = strings.TrimSpace(raw)
			if f.Key == "port" && raw != "" {
				for _, c := range raw {
					if c < '0' || c > '9' {
						writeErr(w, 400, "端口需要是数字")
						return
					}
				}
			}
			if (f.Key == "base" || f.Key == "gateway" || f.Key == "searx_url" || f.Key == "api_base" || f.Key == "url") && raw != "" {
				pu, err := url.Parse(raw)
				if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
					writeErr(w, 400, "接口地址需要是 http:// 或 https:// 开头的完整地址")
					return
				}
			}
			if raw == "" {
				delete(vals, f.Key)
			} else {
				vals[f.Key] = raw
			}
		}
	}
	if err := a.st.SetExternalService(name, vals); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	if name == "search" {
		a.applySearchRuntime()
	}
	a.audit(u, "保存外部服务", "service:"+name, a.serviceSummary(name))
	writeJSON(w, 200, map[string]any{"ok": true, "service": a.serviceAdminView(d)})
}

func (a *API) handleAdminResetService(w http.ResponseWriter, r *http.Request, u store.User) {
	name := r.PathValue("name")
	d, ok := svcDefByName(name)
	if !ok {
		writeErr(w, 404, "未知的外部服务")
		return
	}
	_ = a.st.DeleteExternalService(name)
	if name == "search" {
		a.applySearchRuntime()
	}
	a.audit(u, "清除外部服务覆盖", "service:"+name, "恢复 env 配置")
	writeJSON(w, 200, map[string]any{"ok": true, "service": a.serviceAdminView(d)})
}

// ---------- 用户「我的能力」（自带搜索 / 语音 Key） ----------

func (a *API) userCapValues(u store.User, kind string) (map[string]string, bool) {
	c, ok, _ := a.st.GetUserCapability(u.ID, kind)
	if !ok {
		return map[string]string{}, false
	}
	return c.Values, true
}

func (a *API) searchForUser(u store.User) search.Options {
	plat := a.platformSearch()
	uc, ok := a.userCapValues(u, "search")
	if !ok || uc["mode"] != "own" {
		return plat
	}
	opt := search.Options{Provider: uc["provider"], SearxURL: uc["searx_url"], APIBase: uc["api_base"], APIKey: uc["api_key"]}
	p := search.ActiveProvider(opt)
	if uc["provider"] == "bocha" && (opt.APIBase == "" || opt.APIKey == "") {
		return plat
	}
	if uc["provider"] == "searx" && opt.SearxURL == "" {
		return plat
	}
	if p == "" {
		return plat
	}
	return opt
}

// handleTestSearchCapability 用当前生效的搜索来源（用户自己的配置或平台配置）实际搜一次，
// 让设置页能直接确认“到底通没通”，不用等到聊天里才发现搜索失败。
func (a *API) handleTestSearchCapability(w http.ResponseWriter, r *http.Request, u store.User) {
	opt := a.searchForUser(u)
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	rs, err := search.SearchCachedWith(ctx, "人工智能 最新进展", 3, opt)
	if err != nil {
		msg := "搜索失败，请稍后再试"
		low := strings.ToLower(err.Error())
		if errors.Is(err, context.DeadlineExceeded) || strings.Contains(low, "timeout") || strings.Contains(low, "deadline") {
			msg = "搜索超时，请检查网络或搜索来源地址"
		} else if strings.Contains(low, "401") || strings.Contains(low, "403") {
			msg = "搜索接口鉴权失败，请检查 API Key"
		}
		writeErr(w, 502, msg)
		return
	}
	if len(rs) == 0 {
		writeErr(w, 502, "搜索来源没有返回结果，请检查配置或稍后再试")
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":       true,
		"provider": search.ActiveProvider(opt),
		"count":    len(rs),
		"sample":   rs[0].Title,
	})
}

func (a *API) sttForUser(u store.User) (voiceCfg, bool) {
	plat := a.platformSTT()
	uc, ok := a.userCapValues(u, "stt")
	if ok && uc["mode"] == "own" && uc["base"] != "" && uc["key"] != "" {
		return voiceCfg{Base: strings.TrimRight(uc["base"], "/"), Key: uc["key"], Model: uc["model"]}, true
	}
	return plat, false
}

func (a *API) ttsForUser(u store.User) (voiceCfg, bool) {
	plat := a.platformTTS()
	uc, ok := a.userCapValues(u, "tts")
	if ok && uc["mode"] == "own" && uc["base"] != "" && uc["key"] != "" {
		c := voiceCfg{Base: strings.TrimRight(uc["base"], "/"), Key: uc["key"], Model: uc["model"], Voice: uc["voice"]}
		if c.Model == "" {
			c.Model = "tts-1"
		}
		if c.Voice == "" {
			c.Voice = "alloy"
		}
		return c, true
	}
	return plat, false
}

func (a *API) handleGetCapabilities(w http.ResponseWriter, r *http.Request, u store.User) {
	searchCap, hasSearch := a.userCapValues(u, "search")
	sttCap, hasSTT := a.userCapValues(u, "stt")
	ttsCap, hasTTS := a.userCapValues(u, "tts")
	imageCap, hasImage := a.userCapValues(u, "image")
	realtimeCap, hasRealtime := a.userCapValues(u, "realtime")
	maskCap := func(v map[string]string, has bool, secrets []string) map[string]any {
		vals := map[string]string{}
		sec := map[string]any{}
		for k, raw := range v {
			isSec := false
			for _, sk := range secrets {
				if k == sk {
					isSec = true
					break
				}
			}
			if isSec {
				sec[k] = map[string]any{"set": raw != "", "hint": maskHint(raw)}
			} else {
				vals[k] = raw
			}
		}
		return map[string]any{"configured": has, "mode": v["mode"], "values": vals, "secrets": sec}
	}
	pstt := a.platformSTT()
	ptts := a.platformTTS()
	pimg := a.platformImage()
	prt := a.platformRealtime()
	ps := a.platformSearch()
	writeJSON(w, 200, map[string]any{
		"platform": map[string]any{
			"search":   map[string]any{"ready": true, "provider": search.ActiveProvider(ps), "summary": a.serviceSummary("search")},
			"stt":      map[string]any{"ready": pstt.Base != "" && pstt.Key != "", "summary": a.serviceSummary("stt")},
			"tts":      map[string]any{"ready": ptts.Base != "" && ptts.Key != "", "summary": a.serviceSummary("tts")},
			"image":    map[string]any{"ready": pimg.Base != "" && pimg.Key != "", "summary": a.serviceSummary("image")},
			"realtime": map[string]any{"ready": prt.Base != "" && prt.Key != "", "summary": a.serviceSummary("realtime")},
		},
		"mine": map[string]any{
			"search":   maskCap(searchCap, hasSearch, []string{"api_key"}),
			"stt":      maskCap(sttCap, hasSTT, []string{"key"}),
			"tts":      maskCap(ttsCap, hasTTS, []string{"key"}),
			"image":    maskCap(imageCap, hasImage, []string{"key"}),
			"realtime": maskCap(realtimeCap, hasRealtime, []string{"key"}),
		},
	})
}

func (a *API) handleSaveCapability(w http.ResponseWriter, r *http.Request, u store.User) {
	kind := r.PathValue("kind")
	if kind != "search" && kind != "stt" && kind != "tts" && kind != "image" && kind != "realtime" {
		writeErr(w, 404, "未知的能力类型")
		return
	}
	var in map[string]string
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	cur, _, _ := a.st.GetUserCapability(u.ID, kind)
	vals := map[string]string{}
	for k, v := range cur.Values {
		vals[k] = v
	}
	mode := strings.TrimSpace(in["mode"])
	if mode != "" {
		vals["mode"] = mode
	}
	switch kind {
	case "search":
		for _, k := range []string{"provider", "searx_url", "api_base"} {
			if raw, exists := in[k]; exists {
				raw = strings.TrimSpace(raw)
				if k != "provider" && raw != "" {
					pu, err := url.Parse(raw)
					if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
						writeErr(w, 400, "接口地址需要是 http:// 或 https:// 开头的完整地址")
						return
					}
					if !a.allowPrivateModelURL {
						if err := safehttp.ValidPublicURL(raw); err != nil {
							writeErr(w, 400, "接口地址不允许填写内网或本机地址")
							return
						}
					}
				}
				vals[k] = raw
			}
		}
		if raw := strings.TrimSpace(in["api_key"]); raw != "" {
			vals["api_key"] = raw
		}
	case "stt", "tts", "image", "realtime":
		for _, k := range []string{"base", "model", "voice"} {
			if raw, exists := in[k]; exists {
				raw = strings.TrimSpace(raw)
				if k == "base" && raw != "" {
					pu, err := url.Parse(raw)
					if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
						writeErr(w, 400, "接口地址需要是 http:// 或 https:// 开头的完整地址")
						return
					}
					if !a.allowPrivateModelURL {
						if err := safehttp.ValidPublicURL(raw); err != nil {
							writeErr(w, 400, "接口地址不允许填写内网或本机地址")
							return
						}
					}
				}
				vals[k] = raw
			}
		}
		if raw := strings.TrimSpace(in["key"]); raw != "" {
			vals["key"] = raw
		}
	}
	if vals["mode"] == "" {
		vals["mode"] = "own"
	}
	if vals["mode"] == "own" {
		switch kind {
		case "search":
			p := strings.ToLower(vals["provider"])
			if p == "" {
				p = "bing"
			}
			if p != "bing" && p != "bocha" && p != "searx" {
				writeErr(w, 400, "搜索来源只能是 bing / bocha / searx")
				return
			}
			vals["provider"] = p
			if p == "bocha" && (vals["api_base"] == "" || vals["api_key"] == "") {
				writeErr(w, 400, "博查搜索需要填接口地址和 API Key")
				return
			}
			if p == "searx" && vals["searx_url"] == "" {
				writeErr(w, 400, "SearXNG 需要填实例地址")
				return
			}
		case "stt", "tts", "image", "realtime":
			if vals["base"] == "" || vals["key"] == "" {
				writeErr(w, 400, "需要使用自己的服务时，接口地址和 API Key 都要填")
				return
			}
			if kind == "image" && strings.TrimSpace(vals["model"]) == "" {
				vals["model"] = "gpt-image-1"
			}
			if kind == "realtime" {
				if strings.TrimSpace(vals["model"]) == "" {
					vals["model"] = "gpt-4o-realtime-preview"
				}
				if strings.TrimSpace(vals["voice"]) == "" {
					vals["voice"] = "alloy"
				}
			}
		}
	}
	if err := a.st.SetUserCapability(u.ID, kind, vals); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleDeleteCapability(w http.ResponseWriter, r *http.Request, u store.User) {
	kind := r.PathValue("kind")
	if kind != "search" && kind != "stt" && kind != "tts" && kind != "image" && kind != "realtime" {
		writeErr(w, 404, "未知的能力类型")
		return
	}
	_ = a.st.DeleteUserCapability(u.ID, kind)
	writeJSON(w, 200, map[string]any{"ok": true})
}
