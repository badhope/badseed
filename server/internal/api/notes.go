package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/store"
)

func (a *API) handleListNotes(w http.ResponseWriter, r *http.Request, u store.User) {
	list, _ := a.st.ListNotes(u.ID)
	writeJSON(w, 200, map[string]any{"notes": list})
}

func (a *API) handleAddNote(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Title     string `json:"title"`
		Content   string `json:"content"`
		SessionID string `json:"session_id"`
		MessageID int64  `json:"message_id"`
	}
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Content) == "" {
		writeErr(w, 400, "笔记内容不能为空")
		return
	}
	if len([]rune(in.Title)) > 80 {
		in.Title = clipRunes(in.Title, 80)
	}
	n, err := a.st.AddNote(u.ID, strings.TrimSpace(in.Title), in.Content, strings.TrimSpace(in.SessionID), in.MessageID)
	if err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"note": n})
}

func (a *API) handleGetNote(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n, err := a.st.GetNote(u.ID, id)
	if err != nil {
		writeErr(w, 404, "笔记不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"note": n})
}

func (a *API) handleUpdateNote(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	n, err := a.st.UpdateNote(u.ID, id, strings.TrimSpace(in.Title), in.Content)
	if err != nil {
		writeErr(w, 404, "笔记不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"note": n})
}

func (a *API) handleDeleteNote(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	_ = a.st.DeleteNote(u.ID, id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- 工具写操作确认 ----------
func (a *API) handleConfirmToolAction(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	p, err := a.st.GetPendingAction(u.ID, id)
	if err != nil {
		writeErr(w, 404, "待确认操作不存在")
		return
	}
	if p.Status != "pending" {
		writeErr(w, 409, "这个操作已经处理过了")
		return
	}
	var args map[string]any
	_ = json.Unmarshal([]byte(p.Args), &args)
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	res, _ := a.execTool(ctx, u, p.Tool, args)
	_ = a.st.SetPendingActionStatus(id, "done")
	writeJSON(w, 200, map[string]any{"ok": true, "result": res})
}

func (a *API) handleRejectToolAction(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if p, err := a.st.GetPendingAction(u.ID, id); err == nil && p.Status == "pending" {
		_ = a.st.SetPendingActionStatus(id, "rejected")
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- 每日汇总 ----------
func (a *API) handleGetDailyDigest(w http.ResponseWriter, r *http.Request, u store.User) {
	writeJSON(w, 200, map[string]any{"enabled": a.st.GetPref(u.ID, "daily_digest") == "1"})
}

func (a *API) handleSetDailyDigest(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	v := "0"
	if in.Enabled {
		v = "1"
	}
	if err := a.st.SetPref(u.ID, "daily_digest", v); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "enabled": in.Enabled})
}

// startDailyDigest 每天 21:00（北京时间）把当天提醒与 AI 简报汇总成一条推送。
func (a *API) startDailyDigest() {
	go func() {
		time.Sleep(20 * time.Second)
		t := time.NewTicker(60 * time.Second)
		defer t.Stop()
		for range t.C {
			cst := time.FixedZone("CST", 8*3600)
			now := time.Now().In(cst)
			if now.Hour() != 21 {
				continue
			}
			day := now.Format("2006-01-02")
			start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, cst).Unix()
			end := start + 86400
			for _, uid := range a.st.DigestUsers() {
				if a.st.GetPref(uid, "daily_digest_sent") == day {
					continue
				}
				_ = a.st.SetPref(uid, "daily_digest_sent", day)
				var lines []string
				lines = append(lines, "每日汇总 · "+now.Format("01月02日"))
				if rs, _ := a.st.RemindersToday(uid, start, end); len(rs) > 0 {
					lines = append(lines, "\n【今日提醒】")
					for _, rm := range rs {
						lines = append(lines, "- "+rm.Text)
					}
				}
				if runs, _ := a.st.AIJobRunsToday(uid, start); len(runs) > 0 {
					lines = append(lines, "\n【今日 AI 简报】")
					shown := 0
					for i := len(runs) - 1; i >= 0 && shown < 5; i-- { // 按时间正序，取最早 5 条
						r := runs[i]
						if r.Status != "success" || strings.TrimSpace(r.Result) == "" {
							continue
						}
						lines = append(lines, "- "+truncRunes(strings.ReplaceAll(strings.TrimSpace(r.Result), "\n", " "), 180))
						shown++
					}
				}
				if len(lines) == 1 {
					continue // 今天没有任何内容就不打扰
				}
				a.notifyUser(uid, strings.Join(lines, "\n"), false)
			}
		}
	}()
}

var _ = fmt.Sprint
