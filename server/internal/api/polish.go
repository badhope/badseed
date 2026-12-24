package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

var polishModePrompts = map[string]string{
	"polish":  "润色表达：让语句更通顺、准确、自然，保留原意和个人语气，不要过度书面化",
	"shorter": "更简洁：删去重复和赘述，保留关键信息与原有语气",
	"formal":  "更正式：适合工作邮件、汇报或对外沟通，保持礼貌、克制、清楚",
	"casual":  "更口语：自然、轻松，像日常聊天，但不轻浮，也不要堆网络流行语",
	"expand":  "扩写细节：保留原意，把省略的地方补充得具体一点，不要编造新事实",
}

type polishIn struct {
	Text  string `json:"text"`
	Mode  string `json:"mode"`
	Model string `json:"model"`
}

// cleanPolished 去掉模型偶尔带上的代码围栏或整段引号，保证结果能直接替换输入框。
func cleanPolished(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
		s = strings.TrimSpace(s)
	}
	for _, q := range [][2]string{{`"`, `"`}, {"“", "”"}, {"「", "」"}} {
		if len(s) >= len(q[0])+len(q[1]) && strings.HasPrefix(s, q[0]) && strings.HasSuffix(s, q[1]) {
			inner := strings.TrimSpace(s[len(q[0]) : len(s)-len(q[1])])
			// 仅当整段确实被一对引号包住时剥掉；正文内部本来就有引号则原样保留。
			if !strings.ContainsAny(inner, "\"“”「」") {
				s = inner
			}
			break
		}
	}
	return strings.TrimSpace(s)
}

// handlePolish 给输入框做发送前润色：非流式、短文本、只返回改写结果，不改写事实。
func (a *API) handlePolish(w http.ResponseWriter, r *http.Request, u store.User) {
	if !limiter.allow("polish:"+fmt.Sprint(u.ID), 15, time.Minute) {
		rateLimited(w, "润色得太快了，缓一秒再试")
		return
	}
	var in polishIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	text := strings.TrimSpace(in.Text)
	n := utf8.RuneCountInString(text)
	if n == 0 {
		writeErr(w, 400, "先写点内容再润色")
		return
	}
	if n > 4000 {
		writeErr(w, 400, "一次最多润色 4000 字，太长可以分段来")
		return
	}
	mode := strings.TrimSpace(in.Mode)
	instruction, ok := polishModePrompts[mode]
	if !ok {
		mode = "polish"
		instruction = polishModePrompts[mode]
	}
	picks, err := a.polishCandidates(u, in.Model)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	msgs := []map[string]any{
		{"role": "system", "content": "你是中文写作润色助手。严格按用户给的改写要求处理原文：只输出改写后的文本，不要任何解释、标题、引号或 Markdown 代码块；保留原文的事实、数字、专有名词、换行结构和链接，不要添加原文没有的新事实。"},
		{"role": "user", "content": "改写要求：" + instruction + "\n\n原文：\n" + text},
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	var out, modelName string
	var lastErr error
	lastOwn := false
	for i, pick := range picks {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		attemptCtx := ctx
		attemptCancel := func() {}
		// 有备用模型时，靠前候选只等 28 秒：共享网关的冷启动或坏通道不应把整次润色拖到 50 秒。
		if len(picks) > 1 && i < len(picks)-1 {
			attemptCtx, attemptCancel = context.WithTimeout(ctx, 28*time.Second)
		}
		var release func()
		if pick.own == nil {
			var msg string
			release, _, msg = a.reservePlatformQuota(u, a.quoteHoldMicro(pick.chosen.ID, estTokens(text)))
			if msg != "" {
				attemptCancel()
				lastErr = errors.New(msg)
				lastOwn = false
				continue
			}
		}
		txt, _, _, callErr := a.completeForUser(attemptCtx, pick.chosen, pick.own, msgs)
		attemptCancel()
		if release != nil {
			release()
		}
		if callErr != nil {
			lastErr = callErr
			lastOwn = pick.own != nil
			continue
		}
		txt = cleanPolished(txt)
		if txt == "" {
			lastErr = errors.New("empty polish result")
			lastOwn = pick.own != nil
			continue
		}
		out, modelName = txt, pick.chosen.Name
		break
	}
	if out == "" {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			writeErr(w, 504, "润色等太久了，模型一直没返回，请稍后再试或换个模型")
		} else if lastOwn && lastErr != nil {
			writeErr(w, 502, friendlyOwnModelStreamError(lastErr))
		} else {
			writeErr(w, 502, "润色失败，请稍后再试")
		}
		return
	}
	writeJSON(w, 200, map[string]any{"text": out, "mode": mode, "model": modelName})
}

type polishPick struct {
	chosen config.Model
	own    *store.UserModel
}

// polishCandidates 为自动模式排出润色候选：先用户自带模型（按添加顺序），再由平台快速模型兜底；
// 显式指定模型时只走指定模型，避免用户以为自己选的是 A 却被悄悄换成 B。
func (a *API) polishCandidates(u store.User, explicit string) ([]polishPick, error) {
	explicit = strings.TrimSpace(explicit)
	if explicit != "" && explicit != "auto" {
		m, own, err := a.resolveUserModel(u, explicit, false)
		if err != nil {
			return nil, err
		}
		return []polishPick{{chosen: m, own: own}}, nil
	}
	picks := make([]polishPick, 0, 4)
	if ums, err := a.st.ListUserModels(u.ID); err == nil {
		for i := range ums {
			um := ums[i]
			if strings.TrimSpace(um.BaseURL) == "" || strings.TrimSpace(um.Model) == "" {
				continue
			}
			m := config.Model{ID: um.ID, Name: um.Name, Context: um.Context, Vision: um.Vision, Upstream: um.Model}
			picks = append(picks, polishPick{chosen: m, own: &um})
		}
	}
	if len(a.autoModelList()) > 0 {
		m := a.modelForTask("fast")
		if m.ID == "" && len(a.cfg.Models) > 0 {
			m = a.cfg.Models[0]
		}
		if m.ID != "" {
			picks = append(picks, polishPick{chosen: m})
		}
	}
	if len(picks) == 0 {
		return nil, errors.New("还没有可用模型：请先到「设置 → 模型与能力」添加自己的模型（接口地址和 Key）")
	}
	return picks, nil
}
