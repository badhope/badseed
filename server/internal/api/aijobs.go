package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/store"
)

// startAIJobs 每 15 秒扫一次到点的「AI 定时简报」，先把下次时间推进再异步跑模型。
func (a *API) startAIJobs() {
	go func() {
		time.Sleep(8 * time.Second)
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for range t.C {
			now := time.Now().Unix()
			for _, j := range a.st.DueAIJobs(now) {
				next := store.NextAIJobRun(j.Repeat, j.Hour, j.Minute, time.Now().Add(time.Minute))
				if err := a.st.AdvanceAIJob(j.ID, next); err != nil {
					continue
				}
				job := j
				go a.runAIJob(job, true)
			}
		}
	}()
}

// runAIJob 执行一条 AI 定时简报：把提示词交给默认模型，结果写入 last_result 并通知用户。
func (a *API) runAIJob(j store.AIJob, notify bool) (string, string) {
	started := time.Now()
	trigger := "manual"
	if notify {
		trigger = "schedule"
	}
	record := func(status, result, errText string) {
		_ = a.st.AddAIJobRun(j.ID, j.UserID, status, result, errText, trigger, time.Since(started).Milliseconds())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	u, uerr := a.st.GetUserByID(j.UserID)
	if uerr != nil {
		errText := "用户不存在"
		_ = a.st.SaveAIJobResult(j.ID, time.Now().Unix(), "", errText)
		record("failed", "", errText)
		return "", errText
	}
	m, own, merr := a.preferredBackgroundModel(u.User, j.Model, false)
	if merr != nil {
		errText := merr.Error()
		_ = a.st.SaveAIJobResult(j.ID, time.Now().Unix(), "", errText)
		record("failed", "", errText)
		return "", errText
	}
	msgs := []map[string]any{
		{"role": "system", "content": identityPrompt + "\n\n你正在执行用户设置的定时任务，直接给出可读的结果，不要客套。"},
		{"role": "user", "content": j.Prompt},
	}
	var b strings.Builder
	var provID string
	var usage upstreamUsage
	var wrote bool
	var err error
	paying := false
	if own != nil {
		// 用户自带模型：直接走他填的地址和 Key，不占平台额度、不扣余额。
		provID = "own"
		wrote, usage, err = a.tryStream(ctx, store.Provider{ID: "own", Name: "我的模型", BaseURL: own.BaseURL, Keys: []string{own.Key}}, own.Key, m, msgs, func(d string) { b.WriteString(d) }, nil)
	} else {
		isAdmin := u.Role == "admin"
		if msg := a.budgetBlocked(j.UserID, isAdmin); msg != "" {
			_ = a.st.SaveAIJobResult(j.ID, time.Now().Unix(), "", msg)
			record("failed", "", msg)
			return "", msg
		}
		// AI 定时简报与对话/智能体共用每日免费额度与余额规则：超额有余额按量扣，没余额直接拦。
		var qmsg string
		var releaseQuota func()
		releaseQuota, paying, qmsg = a.reservePlatformQuota(u.User, a.quoteHoldMicro(m.ID, estTokens(j.Prompt)))
		if qmsg != "" {
			_ = a.st.SaveAIJobResult(j.ID, time.Now().Unix(), "", qmsg)
			record("failed", "", qmsg)
			return "", qmsg
		}
		defer releaseQuota()
		provID, usage, wrote, err = a.streamWithFailover(ctx, m, msgs, func(d string) { b.WriteString(d) }, nil)
	}
	result := strings.TrimSpace(b.String())
	errText := ""
	if err != nil {
		if own == nil {
			a.mh.noteErr(m.ID, err)
		}
		errText = friendlyAIJobError(err)
		if len([]rune(errText)) > 200 {
			errText = string([]rune(errText)[:200])
		}
	}
	// 计费：用量、每日次数、花费（用于成本上限）
	pt, ct := usage.PromptTokens, usage.CompletionTokens
	if pt == 0 {
		pt = estTokens(j.Prompt)
	}
	if ct == 0 {
		ct = estTokens(result)
	}
	if wrote || result != "" {
		if own != nil {
			_ = a.st.AddUsageLog(store.UsageLog{UserID: j.UserID, SessionID: "", ModelID: m.ID, ProviderID: "own", PromptTokens: pt, CompletionTokens: ct, CostMicro: 0, Route: "aijob-own"})
		} else if paying {
			a.chargeUsage(j.UserID, "", m.ID, provID, "aijob", pt, ct)
		} else {
			a.recordUsageOnly(j.UserID, "", m.ID, provID, "aijob", pt, ct)
		}
	}
	now := time.Now().Unix()
	if err := a.st.SaveAIJobResult(j.ID, now, result, errText); err != nil {
		log.Printf("[aijob] save result %d failed: %v", j.ID, err)
	}
	status := "success"
	if errText != "" || result == "" {
		status = "failed"
	}
	record(status, result, errText)
	// 定时任务失败后 10 分钟自动重试一次（不额外打扰用户）
	if notify && status == "failed" && j.LastStatus != "retrying" {
		_ = a.st.RetryAIJob(j.ID, now+600)
	}
	if notify {
		if result != "" {
			brief := strings.ReplaceAll(result, "\n", " ")
			if len([]rune(brief)) > 90 {
				brief = clipRunes(brief, 90) + "…"
			}
			a.notifyUser(j.UserID, fmt.Sprintf("AI 简报《%s》已完成：%s", j.Title, brief), false)
		} else if errText != "" {
			a.notifyUser(j.UserID, fmt.Sprintf("AI 简报《%s》运行失败，请到自动化页查看或稍后重试", j.Title), false)
		}
	}
	return result, errText
}

func (a *API) handleListAIJobs(w http.ResponseWriter, r *http.Request, u store.User) {
	list, err := a.st.ListAIJobs(u.ID)
	if err != nil {
		writeErr(w, 500, "读取任务失败")
		return
	}
	writeJSON(w, 200, map[string]any{"jobs": list, "now": time.Now().Unix()})
}

func (a *API) handleAddAIJob(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Title  string `json:"title"`
		Prompt string `json:"prompt"`
		Model  string `json:"model"`
		Repeat string `json:"repeat"`
		Hour   int    `json:"hour"`
		Minute int    `json:"minute"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Prompt = strings.TrimSpace(in.Prompt)
	if in.Title == "" || in.Prompt == "" {
		writeErr(w, 400, "标题和提示词都要填")
		return
	}
	if len([]rune(in.Title)) > 30 {
		in.Title = clipRunes(in.Title, 30)
	}
	if len([]rune(in.Prompt)) > 2000 {
		writeErr(w, 400, "提示词最多 2000 字")
		return
	}
	if in.Repeat != "daily" && in.Repeat != "weekday" && in.Repeat != "weekly" {
		in.Repeat = "daily"
	}
	if in.Hour < 0 || in.Hour > 23 || in.Minute < 0 || in.Minute > 59 {
		writeErr(w, 400, "时间不对（小时 0-23，分钟 0-59）")
		return
	}
	if a.st.CountAIJobs(u.ID) >= 20 {
		writeErr(w, 400, "最多创建 20 个 AI 定时简报")
		return
	}
	modelID := strings.TrimSpace(in.Model)
	if modelID == "auto" {
		modelID = ""
	}
	if modelID != "" {
		if _, _, err := a.resolveUserModel(u, modelID, false); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	j, err := a.st.AddAIJob(u.ID, in.Title, in.Prompt, in.Repeat, in.Hour, in.Minute, modelID)
	if err != nil {
		writeErr(w, 500, "创建失败")
		return
	}
	writeJSON(w, 200, map[string]any{"job": j})
}

func (a *API) handleSetAIJobEnabled(w http.ResponseWriter, r *http.Request, u store.User) {
	id64, err0 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	id, ok := id64, err0 == nil && id64 > 0
	if !ok {
		writeErr(w, 400, "参数错误")
		return
	}
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.SetAIJobEnabled(u.ID, id, in.Enabled); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleDeleteAIJob(w http.ResponseWriter, r *http.Request, u store.User) {
	id64, err0 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	id, ok := id64, err0 == nil && id64 > 0
	if !ok {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.DeleteAIJob(u.ID, id); err != nil {
		writeErr(w, 500, "删除失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// friendlyAIJobError 把上游原始报错转成用户可行动的中文，避免把 upstream 429 JSON 直接暴露在界面和通知里。
func friendlyAIJobError(err error) string {
	if err == nil {
		return ""
	}
	s := strings.TrimSpace(err.Error())
	low := strings.ToLower(s)
	switch {
	case strings.Contains(low, "insufficient_quota") || strings.Contains(s, "余额或可用额度不足") || strings.Contains(s, "额度不足") || strings.Contains(s, "额度已用完"):
		return "模型通道额度不足，请到「设置 → 模型与能力」添加自己的模型，或稍后重试。"
	case strings.Contains(low, "http 429") || strings.Contains(low, "rate limit") || strings.Contains(low, "too many requests"):
		return "模型通道请求过于频繁，请稍后重试。"
	case strings.Contains(low, "401") || strings.Contains(low, "403") || strings.Contains(low, "unauthorized") || strings.Contains(low, "invalid api key") || strings.Contains(s, "鉴权失败"):
		return "模型通道鉴权失败或没有权限，请检查模型配置。"
	case strings.Contains(s, "模型暂时不可用") || strings.Contains(low, "model is currently unavailable") || strings.Contains(low, "model_not_found"):
		return "模型当前暂不可用，请稍后重试或换用其他模型。"
	case strings.Contains(low, "timeout") || strings.Contains(low, "deadline exceeded"):
		return "模型响应超时，请稍后重试。"
	}
	if s == "" {
		return "运行失败，请稍后重试。"
	}
	return s
}

// handleRunAIJobNow 立刻手动跑一次（用来试提示词）。
func (a *API) handleRunAIJobNow(w http.ResponseWriter, r *http.Request, u store.User) {
	id64, err0 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	id, ok := id64, err0 == nil && id64 > 0
	if !ok {
		writeErr(w, 400, "参数错误")
		return
	}
	j, err := a.st.GetAIJob(u.ID, id)
	if err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	result, errText := a.runAIJob(j, false)
	if result == "" && errText != "" {
		writeErr(w, 502, "运行失败："+errText)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "result": result, "error": errText})
}

func (a *API) handleListAIJobRuns(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	if _, err := a.st.GetAIJob(u.ID, id); err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	runs, _ := a.st.ListAIJobRuns(u.ID, id, 20)
	writeJSON(w, 200, map[string]any{"runs": runs})
}
