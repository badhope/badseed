package api

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"badseed.local/internal/store"
)

type compareRecordInput struct {
	Question       string `json:"question"`
	LeftModel      string `json:"left_model"`
	LeftName       string `json:"left_name"`
	LeftContent    string `json:"left_content"`
	RightModel     string `json:"right_model"`
	RightName      string `json:"right_name"`
	RightContent   string `json:"right_content"`
	JudgeModel     string `json:"judge_model"`
	JudgeName      string `json:"judge_name"`
	JudgeContent   string `json:"judge_content"`
	Web            bool   `json:"web"`
	UseKB          bool   `json:"use_kb"`
	LeftCostMicro  int64  `json:"left_cost_micro"`
	RightCostMicro int64  `json:"right_cost_micro"`
	JudgeCostMicro int64  `json:"judge_cost_micro"`
	LeftMs         int64  `json:"left_ms"`
	RightMs        int64  `json:"right_ms"`
	JudgeMs        int64  `json:"judge_ms"`
}

func readJSONChecked(w http.ResponseWriter, r *http.Request, v any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	return readJSON(r, v)
}

func clampInt64(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func shortRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

func (a *API) handleListCompareRecords(w http.ResponseWriter, r *http.Request, u store.User) {
	limit := 30
	if raw := r.URL.Query().Get("limit"); raw != "" {
		var n int
		if _, err := fmt.Sscanf(raw, "%d", &n); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	records, err := a.st.ListCompareRecords(u.ID, limit)
	if err != nil {
		writeErr(w, 500, "读取对比记录失败")
		return
	}
	writeJSON(w, 200, map[string]any{"records": records})
}

func (a *API) handleCreateCompareRecord(w http.ResponseWriter, r *http.Request, u store.User) {
	var in compareRecordInput
	if err := readJSONChecked(w, r, &in, 2<<20); err != nil {
		writeErr(w, 400, "参数错误或记录过大")
		return
	}
	q := shortRunes(in.Question, 8000)
	if q == "" {
		writeErr(w, 400, "问题不能为空")
		return
	}
	// 单侧回答上限 120000 字符，避免超长内容撑爆数据库；同时允许完整保存长回答。
	left := shortRunes(in.LeftContent, 120000)
	right := shortRunes(in.RightContent, 120000)
	judge := shortRunes(in.JudgeContent, 120000)
	if left == "" && right == "" {
		writeErr(w, 400, "至少需要一侧有回答内容")
		return
	}
	rec := store.CompareRecord{
		UserID:         u.ID,
		Question:       q,
		LeftModel:      shortRunes(in.LeftModel, 200),
		LeftName:       shortRunes(in.LeftName, 200),
		LeftContent:    left,
		RightModel:     shortRunes(in.RightModel, 200),
		RightName:      shortRunes(in.RightName, 200),
		RightContent:   right,
		JudgeModel:     shortRunes(in.JudgeModel, 200),
		JudgeName:      shortRunes(in.JudgeName, 200),
		JudgeContent:   judge,
		Web:            in.Web,
		UseKB:          in.UseKB,
		LeftCostMicro:  clampInt64(in.LeftCostMicro, 0, 1_000_000_000_000),
		RightCostMicro: clampInt64(in.RightCostMicro, 0, 1_000_000_000_000),
		JudgeCostMicro: clampInt64(in.JudgeCostMicro, 0, 1_000_000_000_000),
		LeftMs:         clampInt64(in.LeftMs, 0, 1_000_000_000),
		RightMs:        clampInt64(in.RightMs, 0, 1_000_000_000),
		JudgeMs:        clampInt64(in.JudgeMs, 0, 1_000_000_000),
	}
	saved, err := a.st.CreateCompareRecord(rec)
	if err != nil {
		writeErr(w, 500, "保存对比记录失败")
		return
	}
	writeJSON(w, 200, map[string]any{"record": saved})
}

func (a *API) handleGetCompareRecord(w http.ResponseWriter, r *http.Request, u store.User) {
	rec, err := a.st.GetCompareRecord(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"record": rec})
}

func (a *API) handleDeleteCompareRecord(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := a.st.DeleteCompareRecord(u.ID, r.PathValue("id")); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func newShareToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return store.NewID() + store.NewID()
	}
	return hex.EncodeToString(b)
}

func (a *API) handleShareCompareRecord(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		TTLHours int `json:"ttl_hours"`
	}
	_ = readJSONChecked(w, r, &in, 8<<10)
	ttl := in.TTLHours
	if ttl == 0 {
		ttl = 72
	}
	if ttl < 1 {
		ttl = 1
	}
	if ttl > 720 {
		ttl = 720
	}
	expires := time.Now().Add(time.Duration(ttl) * time.Hour).Unix()
	rec, err := a.st.SetCompareRecordShare(u.ID, r.PathValue("id"), newShareToken(), expires)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"record": rec, "share": rec.Share})
}

func (a *API) handleRevokeCompareShare(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := a.st.RevokeCompareRecordShare(u.ID, r.PathValue("id")); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func compareShareHTML(rec store.CompareRecord) string {
	esc := html.EscapeString
	modelLabel := func(name, id string) string {
		name = strings.TrimSpace(name)
		id = strings.TrimSpace(id)
		if name != "" {
			if id != "" && id != name {
				return name + " (" + id + ")"
			}
			return name
		}
		if id == "" {
			return "未命名模型"
		}
		return id
	}
	date := time.Unix(rec.CreatedAt, 0).Format("2006-01-02 15:04")
	total := float64(rec.TotalCostMicro) / 1e6
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex,nofollow"><title>多模型对比 · Badseed</title><style>`)
	sb.WriteString(`*{box-sizing:border-box}html{background:#07110d}body{margin:0;background:#07110d radial-gradient(1000px 560px at 95% -10%,rgba(200,243,106,.09),transparent 65%),radial-gradient(800px 500px at -10% 110%,rgba(47,107,79,.24),transparent 70%);color:#f2f0e6;font-family:-apple-system,BlinkMacSystemFont,"PingFang SC","Microsoft YaHei","Noto Sans CJK SC",sans-serif;font-size:15px;line-height:1.75}.wrap{max-width:1120px;margin:0 auto;padding:26px 14px 52px}.sheet{background:#f3e9d2;color:#142019;border:1px solid #d9ccae;border-radius:22px;padding:27px;box-shadow:0 22px 52px rgba(0,0,0,.38)}.kicker{font:700 11px ui-monospace,SFMono-Regular,Menlo,monospace;letter-spacing:.14em;color:#2f6b4f}h1{font-family:"Noto Serif SC","Songti SC",Georgia,serif;font-size:24px;line-height:1.4;margin:7px 0 8px;white-space:pre-wrap;letter-spacing:-.01em}.meta{color:#556558;font-size:12px}.q{margin:15px 0 19px;padding:13px 15px;border-radius:13px;background:#ece0c5;border:1px solid #d6c8aa;white-space:pre-wrap;color:#142019}.grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:14px}.col{border:1px solid #d6c8aa;border-radius:14px;padding:14px 16px;min-width:0;background:rgba(255,251,240,.38)}.col h2{font-family:"Noto Serif SC","Songti SC",Georgia,serif;font-size:15px;margin:0 0 8px;color:#2f6b4f}.col pre{margin:0;white-space:pre-wrap;overflow-wrap:anywhere;font:inherit;font-size:14px}.judge{margin-top:14px;border-color:#c9b994;background:#e9ddc2}.foot{margin-top:20px;padding-top:12px;border-top:1px solid #d6c8aa;color:#556558;font-size:12px;display:flex;flex-wrap:wrap;justify-content:space-between;gap:8px}@media(max-width:720px){.grid{grid-template-columns:1fr}.sheet{padding:18px;border-radius:18px}.wrap{padding:14px 10px 32px}}`)
	sb.WriteString(`</style></head><body><div class="wrap"><div class="sheet"><div class="kicker">多模型对比 · 只读分享</div><h1>`)
	sb.WriteString(`多模型对比`)
	sb.WriteString(`</h1><div class="meta">`)
	meta := []string{esc(date)}
	if rec.Web {
		meta = append(meta, "联网")
	}
	if rec.UseKB {
		meta = append(meta, "资料库")
	}
	if total > 0 {
		meta = append(meta, fmt.Sprintf("成本约 ¥%.4f", total))
	}
	sb.WriteString(strings.Join(meta, " · "))
	sb.WriteString(`</div><div class="q">` + esc(rec.Question) + `</div><div class="grid">`)
	for _, side := range []struct{ name, id, content string }{
		{rec.LeftName, rec.LeftModel, rec.LeftContent},
		{rec.RightName, rec.RightModel, rec.RightContent},
	} {
		sb.WriteString(`<div class="col"><h2>` + esc(modelLabel(side.name, side.id)) + `</h2><pre>`)
		if strings.TrimSpace(side.content) == "" {
			sb.WriteString("（这一侧没有回答）")
		} else {
			sb.WriteString(esc(side.content))
		}
		sb.WriteString(`</pre></div>`)
	}
	sb.WriteString(`</div>`)
	if strings.TrimSpace(rec.JudgeContent) != "" {
		sb.WriteString(`<div class="col judge"><h2>裁判总结 · ` + esc(modelLabel(rec.JudgeName, rec.JudgeModel)) + `</h2><pre>` + esc(rec.JudgeContent) + `</pre></div>`)
	}
	sb.WriteString(`<div class="foot"><span>由 Badseed 生成 · 内容仅代表模型回答</span><span>只读页面，不含账号信息</span></div></div></div></body></html>`)
	return sb.String()
}

func (a *API) handleCompareSharePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	if a.siteMaintenance() {
		w.WriteHeader(503)
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>系统维护中</title><p style="font-family:sans-serif;padding:32px">系统维护中，请稍后再试。</p>`))
		return
	}
	if !limiter.allow("compare-share:"+clientIP(r), 120, time.Minute) {
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>访问太频繁</title><p style="font-family:sans-serif;padding:32px">访问太频繁，请稍后再试。</p>`))
		return
	}
	rec, err := a.st.GetCompareRecordByShare(r.PathValue("token"))
	if err != nil {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>分享已失效</title><div style="font-family:-apple-system,BlinkMacSystemFont,'PingFang SC','Microsoft YaHei',sans-serif;max-width:520px;margin:18vh auto;padding:24px;text-align:center"><h1 style="font-size:20px">这个对比分享已失效</h1><p style="color:#666">链接可能已过期或被分享者撤回。</p></div>`))
		return
	}
	_, _ = w.Write([]byte(compareShareHTML(rec)))
}
