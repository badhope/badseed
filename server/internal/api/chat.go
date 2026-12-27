package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"badseed.local/internal/config"
	"badseed.local/internal/observability"
	"badseed.local/internal/router"
	"badseed.local/internal/search"
	"badseed.local/internal/store"
	"badseed.local/internal/tokenizer"

	"github.com/tmaxmax/go-sse"
	"go.opentelemetry.io/otel/attribute"
)

const identityPrompt = "你是 Badseed，一个安静、可靠的中文个人助手。回答自然、直接，不啰嗦，不用模板腔。" +
	"\n当你想请用户从几个方向里选一个，或需要用户补一个关键信息才能继续时，在回答最后单独加一行，格式严格为：::options 选项一 | 选项二 | 选项三（2 到 4 个，每个不超过 20 字，不加其它解释）。其它时候不要输出这一行。"

func (a *API) autoModelList() []config.Model {
	out := make([]config.Model, 0, len(a.cfg.Models)+len(a.cfg.FallbackModels))
	out = append(out, a.cfg.Models...)
	out = append(out, a.cfg.FallbackModels...)
	return out
}

func (a *API) modelByID(id string) (config.Model, bool) {
	for _, m := range a.autoModelList() {
		if m.ID == id {
			return m, true
		}
	}
	return config.Model{}, false
}

type chatIn struct {
	SessionID     string   `json:"session_id"`
	Message       string   `json:"message"`
	Model         string   `json:"model"` // "" / "auto" 表示自动路由
	Images        []string `json:"images"`
	Files         []string `json:"files"` // 已上传到我方文件库的文档 id，正文抽取后作为上下文
	AssistantID   string   `json:"assistant_id"`
	Web           bool     `json:"web"`
	UseFiles      bool     `json:"use_files"`          // 自动检索「我的文件」正文并作为上下文
	WebExplicit   bool     `json:"web_explicit"`       // 用户手动关过联网时不自动联网
	FilesExplicit bool     `json:"use_files_explicit"` // 用户手动关过资料库时不自动检索
	ForceIntent   string   `json:"force_intent"`       // 快捷指令强制意图：search/kb/code/think/write/translate
}

type upstreamUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

func (a *API) handleChat(w http.ResponseWriter, r *http.Request, u store.User) {
	if !limiter.allow("chat:"+fmt.Sprint(u.ID), 30, time.Minute) {
		rateLimited(w, "发消息太快了，缓一秒再试")
		return
	}
	a.metrics.Begin()
	defer a.metrics.End()

	var in chatIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if strings.TrimSpace(in.ForceIntent) == "" {
		if prompt, ok := stripImageCommand(in.Message); ok {
			in.ForceIntent = "image"
			in.Message = prompt
		}
	}
	if strings.EqualFold(strings.TrimSpace(in.ForceIntent), "image") {
		a.handleChatImage(w, r, u, in)
		return
	}
	if len(in.Images) > 4 {
		in.Images = in.Images[:4]
	}
	if strings.TrimSpace(in.Message) == "" && len(in.Images) == 0 && len(in.Files) == 0 {
		writeErr(w, 400, "消息不能为空")
		return
	}
	if a.moderationBlocked(r.Context(), strings.TrimSpace(in.Message)) {
		writeErr(w, 403, "内容包含不适合发布的信息，请修改后再试")
		return
	}

	// 先把本轮附件与当前会话历史读出来，供意图理解还原「继续」「第二个」等上下文指代。
	var docFiles []store.FileRow
	for _, fid := range in.Files {
		if f, e := a.st.GetFile(u.ID, fid); e == nil {
			docFiles = append(docFiles, f)
		}
	}
	var histBefore []store.Message
	if in.SessionID != "" {
		if s0, e := a.st.GetSession(u.ID, in.SessionID); e == nil {
			histBefore, _ = a.st.ListMessages(u.ID, s0.ID)
		}
	}
	fileNames := make([]string, 0, len(docFiles))
	for _, f := range docFiles {
		fileNames = append(fileNames, f.Name)
	}
	// 意图识别：大模型先结合上下文润色补全、拆解意图，并决定是否自动联网 / 检索资料 / 澄清 / 选哪档模型；规则兜底。
	intent := a.analyzeIntent(r.Context(), u, in.Message, router.IntentOptions{
		HasImages:     len(in.Images) > 0,
		HasFiles:      len(in.Files) > 0,
		WebOn:         in.Web,
		FilesOn:       in.UseFiles,
		WebExplicit:   in.WebExplicit,
		FilesExplicit: in.FilesExplicit,
		Force:         in.ForceIntent,
		FileNames:     fileNames,
	}, histBefore)
	if intent.Command != "" {
		if strings.TrimSpace(intent.Query) == "" {
			writeErr(w, 400, intent.Clarify)
			return
		}
		in.Message = intent.Query
	}
	// 模型实际阅读的是大模型润色/补全后的完整需求；原话仍原样保存与展示，避免篡改用户输入。
	understood := in.Message
	if intent.Normalized != "" && !intent.Ambiguous {
		understood = intent.Normalized
	}
	autoWeb := intent.NeedWeb && !in.Web
	autoFiles := intent.NeedFiles && !in.UseFiles
	effectiveWeb := intent.NeedWeb
	effectiveFiles := intent.NeedFiles

	// 对话线程内自动转交工作区：意图理解判断需要读写工作区文件/运行命令时，
	// 不停留在纯文本聊天，直接通过 route 事件让前端在工作区同一会话里创建任务执行。
	if intent.NeedWorkspace && !intent.Ambiguous && intent.Command == "" && len(in.Images) == 0 && len(in.Files) == 0 && in.AssistantID == "" && !in.Web && !in.UseFiles {
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeErr(w, 500, "不支持流式输出")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(200)
		b, _ := json.Marshal(map[string]any{
			"type": "route", "target": "agent", "session_id": in.SessionID,
			"message": understood, "original": in.Message, "reason": "识别到需要读写工作区文件或运行命令",
			"intent": map[string]any{"primary": intent.Primary, "label": intent.Label, "source": intent.Source, "signals": intent.Signals, "normalized": intent.Normalized},
		})
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
		return
	}

	// 选模型：指定了就照指定的（平台模型或用户自带模型），否则按意图识别出的任务档位自动路由
	chosen := config.Model{}
	route := "user"
	var ownModel *store.UserModel
	if in.Model != "" && in.Model != "auto" {
		if m, ok := a.modelByID(in.Model); ok {
			chosen = m
		} else if um, err := a.st.GetUserModel(u.ID, in.Model); err == nil {
			chosen = config.Model{ID: um.ID, Name: um.Name, Context: um.Context, Vision: um.Vision, PricePerK: 0, Upstream: um.Model}
			ownModel = &um
			route = "own"
		} else {
			writeErr(w, 400, "未知模型")
			return
		}
	} else {
		route = "intent:" + intent.Primary
		chosen = a.modelForTask(intent.Task)
		if chosen.ID == "" {
			// 平台没有内置模型时，「自动选择」直接用用户自己添加的模型；看图任务优先视觉模型。
			needVision := len(in.Images) > 0 || intent.Task == router.Vision
			um, e := a.pickAutoUserModel(u, needVision)
			if e != nil {
				writeErr(w, 400, e.Error())
				return
			}
			chosen = config.Model{ID: um.ID, Name: um.Name, Context: um.Context, Vision: um.Vision, PricePerK: 0, Upstream: um.Model}
			ownModel = &um
			route = "own:auto"
		}
	}
	if ownModel == nil && chosen.ID == "" {
		writeErr(w, 400, "还没有可用模型：请先到「设置 → 模型与能力」添加自己的模型（接口地址和 Key）")
		return
	}
	if ownModel == nil {
		if ok, reason := a.modelAvailable(chosen.ID); !ok {
			writeErr(w, 400, "模型「"+chosen.Name+"」当前暂不可用（"+reason+"），请换用其他模型或选择自动选择")
			return
		}
	}

	// 额度：用平台模型时，免费版每天 N 条；超出后若有余额按量扣，没余额就拦。自带模型不占额度。
	// 通过 reservePlatformQuota 原子占用在途名额，避免并发请求绕过每日免费条数或同时打爆预算。
	paying := false
	releaseQuota := func() {}
	if ownModel == nil {
		rel, pay, msg := a.reservePlatformQuota(u, a.quoteHoldMicro(chosen.ID, estTokens(in.Message)))
		if msg != "" {
			writeErr(w, 429, msg)
			return
		}
		releaseQuota = rel
		paying = pay
		defer releaseQuota()
	}

	sess, err := a.sessionFor(u, in.SessionID)
	if err != nil {
		writeErr(w, 500, "会话创建失败")
		return
	}
	// 附件要跟着消息落库：文档直接关联已有文件，图片 data URL 存进「我的文件」再关联，刷新后还能看到。
	if strings.TrimSpace(in.Message) == "" && len(docFiles) == 0 && len(in.Images) == 0 {
		writeErr(w, 400, "消息和附件不能都为空")
		return
	}
	storedContent := strings.TrimSpace(in.Message)
	if storedContent == "" {
		if len(docFiles) > 0 {
			names := make([]string, 0, len(docFiles))
			for _, f := range docFiles {
				names = append(names, f.Name)
			}
			storedContent = "📎 " + strings.Join(names, "、")
		} else if len(in.Images) > 0 {
			storedContent = "（图片）"
		}
	}
	userMsg, err := a.st.AddMessage(sess.ID, "user", storedContent, "")
	if err != nil {
		writeErr(w, 500, "消息保存失败")
		return
	}
	for _, f := range docFiles {
		_ = a.st.LinkMessageFile(userMsg.ID, f.ID)
	}
	for _, img := range in.Images {
		if f, e := a.saveChatImage(u, sess.ID, img); e == nil {
			_ = a.st.LinkMessageFile(userMsg.ID, f.ID)
		}
	}
	// 新会话用第一句话当标题；纯附件时用文件名/图片兜底
	if sess.Title == "" || sess.Title == "新对话" {
		src := in.Message
		if strings.TrimSpace(src) == "" {
			if len(docFiles) > 0 {
				src = docFiles[0].Name
			} else if len(in.Images) > 0 {
				src = "图片对话"
			}
		}
		t := truncRunes(strings.TrimSpace(strings.ReplaceAll(src, "\n", " ")), 18)
		if t != "" {
			_ = a.st.RenameSession(u.ID, sess.ID, t)
			sess.Title = t
		}
	}
	_ = a.st.SetSessionModel(u.ID, sess.ID, chosen.ID)

	hist, _ := a.st.ListMessages(u.ID, sess.ID)
	memText, _ := a.st.MemoryForPromptWithQueryScoped(u.ID, in.Message, sess.ProjectID)

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "不支持流式输出")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	endSSE := a.obsRuntime().StartSSE("chat")
	defer endSSE()

	var writeMu sync.Mutex
	send := func(v any) {
		b, _ := json.Marshal(v)
		writeMu.Lock()
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
		writeMu.Unlock()
	}
	// 心跳：等待上游/长思考期间每 15 秒发一行 SSE 注释，避免反向代理或中间网络因空闲把连接掐断
	hbStop := make(chan struct{})
	var hbWg sync.WaitGroup
	hbWg.Add(1)
	go func() {
		defer hbWg.Done()
		tk := time.NewTicker(15 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-hbStop:
				return
			case <-tk.C:
				writeMu.Lock()
				fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
				writeMu.Unlock()
			}
		}
	}()
	defer func() {
		close(hbStop)
		hbWg.Wait()
	}()
	send(map[string]any{"type": "meta", "session_id": sess.ID, "user_message_id": userMsg.ID, "model": chosen.ID, "model_name": chosen.Name, "route": route})
	send(map[string]any{"type": "intent", "primary": intent.Primary, "label": intent.Label, "confidence": intent.Confidence, "source": intent.Source, "signals": intent.Signals, "auto_web": autoWeb, "auto_files": autoFiles, "need_web": effectiveWeb, "need_files": effectiveFiles, "ambiguous": intent.Ambiguous, "clarify": intent.Clarify, "deep": intent.Deep, "normalized": intent.Normalized, "was_incomplete": intent.WasIncomplete, "completion_notes": intent.CompletionNotes, "subtasks": intent.Subtasks, "clarity": intent.Clarity, "is_followup": intent.IsFollowup})

	// 构建身份提示（意图提示放在最前，不会被助手提示覆盖）。
	promptIdentity := identityPrompt
	if intent.Ambiguous {
		promptIdentity += "\n\n【意图提示：用户这句话信息不足、指代不清，不要猜测直接执行。先用一句简短的话确认用户要处理的对象和目标"
		if intent.Clarify != "" {
			promptIdentity += "（建议追问：" + intent.Clarify + "）"
		}
		promptIdentity += "，并在回答最后用 ::options 给出 2 到 4 个可能方向供用户点选。】"
	}
	if intent.Deep {
		promptIdentity += "\n\n【用户要求深度思考：先理清问题与关键约束，再分点给出严谨结论；不要草率作答。】"
	}
	if len(intent.Subtasks) > 1 {
		var sb strings.Builder
		sb.WriteString("\n\n【意图拆解：用户这次包含多个目标，请逐一完成，不要遗漏任何一项】")
		for i, st := range intent.Subtasks {
			fmt.Fprintf(&sb, "\n%d. %s", i+1, st.Goal)
		}
		promptIdentity += sb.String()
	}
	if intent.WasIncomplete && !intent.Ambiguous && len(intent.CompletionNotes) > 0 {
		promptIdentity += "\n\n【理解说明：用户原话较省略，已按日常惯例合理补全为：" + understood + "；补全点：" + strings.Join(intent.CompletionNotes, "；") + "。请按补全后的需求完成，不要擅自增加用户没表达的新要求。】"
	}
	if in.AssistantID != "" {
		if as, err := a.st.GetAssistant(u.ID, in.AssistantID); err == nil {
			promptIdentity += "\n\n【当前助手：" + as.Name + "】\n" + as.SystemPrompt
		}
	}

	// 上下文压缩：按模型窗口计算历史预算，保留最近原文，较早内容滚动摘要；提示词/记忆/图片/附件/联网先预留。
	liveReserve := 0
	if effectiveWeb {
		liveReserve += 2600
	}
	if effectiveFiles {
		liveReserve += 2200
	}
	for i, f := range docFiles {
		if i >= 3 {
			break
		}
		ft := f.Text
		if r := []rune(ft); len(r) > 6000 {
			ft = string(r[:6000])
		}
		liveReserve += estTokens(ft) + 80
	}
	reserved := estTokens(promptIdentity) + estTokens(memText) + len(in.Images)*1200 + liveReserve + 200
	hist, histSummary, cinfo := a.compactHistory(r.Context(), u, sess.ID, chosen, ownModel, hist, reserved)
	if histSummary != "" {
		memText += "\n\n【较早对话的滚动摘要（系统自动压缩生成，请据此保持连贯；若与用户最新明确说明冲突，以最新为准）】\n" + histSummary
	}
	if cinfo.Compacted {
		send(map[string]any{"type": "context", "compacted": true, "dropped": cinfo.Dropped, "kept": cinfo.Kept, "summary_chars": utf8.RuneCountInString(histSummary)})
	}
	if effectiveWeb {
		send(map[string]any{"type": "web_status", "state": "searching", "ok": false, "message": "正在联网查找网页…"})
	}

	// 联网搜索（用户开了 /web 才搜）：默认走必应免费结果，附角标引用；
	// 失败或没有结果时明确告知用户，不再静默当成“普通回答”。
	var sources []search.Result
	webCtx := ""
	webOK := false
	webCount := 0
	webNotice := ""
	if effectiveWeb {
		query := strings.TrimSpace(intent.Query)
		if query == "" {
			query = in.Message
		}
		rs, err := search.SearchCachedWith(r.Context(), query, a.cfg.SearchTopN, a.searchForUser(u))
		switch {
		case err != nil:
			log.Printf("[chat] 联网搜索失败：%v", err)
			low := strings.ToLower(err.Error())
			if errors.Is(err, context.DeadlineExceeded) || strings.Contains(low, "timeout") || strings.Contains(low, "deadline") {
				webNotice = "联网搜索超时，本次回答未使用实时网页资料。"
			} else {
				webNotice = "联网搜索暂时不可用，本次回答未使用实时网页资料，请稍后再试。"
			}
		case len(rs) == 0:
			webNotice = "没有搜到相关网页，本次回答主要依据已有知识。"
		default:
			webOK = true
			webCount = len(rs)
			sources = rs
			var b strings.Builder
			b.WriteString("\n\n# 联网搜索结果（回答时请自然引用，并在句末标注 [编号]，不要编造没出现的来源；网页内容可能有时效性，请结合问题判断）\n")
			for i, res := range rs {
				page := ""
				if i < 2 { // 抓前两条正文补充细节
					pctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
					if txt, err := search.FetchPage(pctx, res.URL, 900); err == nil && txt != "" {
						page = "\n  正文摘录：" + strings.ReplaceAll(txt, "\n", " ")
					}
					cancel()
				}
				fmt.Fprintf(&b, "[%d] %s — %s (%s)%s\n", res.Index, res.Title, res.Snippet, res.URL, page)
			}
			webCtx = b.String()
		}
	}

	if len(sources) > 0 {
		send(map[string]any{"type": "sources", "items": sources})
	}
	if effectiveWeb {
		send(map[string]any{"type": "web_status", "state": "done", "ok": webOK, "count": webCount, "message": webNotice})
	}

	// 用户随消息附带的文档：取上传时抽取好的正文，最多 3 个、每个 6000 字；
	// 同时把附件本身作为可点击引用返回，回答下方可直接回到原文定位。
	fileCtx := ""
	var kbHits []store.KBHit
	seenKB := map[string]bool{}
	for i, fid := range in.Files {
		if i >= 3 {
			break
		}
		f, err := a.st.GetFile(u.ID, fid)
		if err != nil || strings.TrimSpace(f.Text) == "" {
			continue
		}
		t := []rune(f.Text)
		if len(t) > 6000 {
			t = append(t[:6000], []rune("\n…（后文略）")...)
		}
		fileCtx += fmt.Sprintf("\n\n# 用户上传的文件《%s》内容（回答引用时请注明出自《%s》）\n%s", f.Name, f.Name, string(t))
		snipRunes := []rune(f.Text)
		if len(snipRunes) > 240 {
			snipRunes = snipRunes[:240]
		}
		key := "file:" + f.ID
		if !seenKB[key] {
			seenKB[key] = true
			kbHits = append(kbHits, store.KBHit{FileID: f.ID, SourceType: "file", SourceID: f.ID, Name: f.Name, Snippet: string(snipRunes), Offset: 0, Score: 100})
		}
	}

	// 资料库检索：在用户自己的资料与笔记里找相关片段（显式附上的文件已整篇给过，这里做补充）
	kbCtx := ""
	if effectiveFiles {
		kbQuery := strings.TrimSpace(intent.Query)
		if kbQuery == "" {
			kbQuery = in.Message
		}
		if rep, err := a.searchKnowledgeForUser(r.Context(), u, kbQuery, []string{"file", "note"}, 4, "auto", sess.ProjectID); err == nil {
			hits := knowledgeKBHitsFromReport(rep, 4)
			var b strings.Builder
			total := 0
			for _, h := range hits {
				key := h.SourceType + ":" + h.SourceID
				seg := []rune(h.Snippet)
				if total+len(seg) > 3200 {
					break
				}
				total += len(seg)
				label := "《" + h.Name + "》"
				if h.SourceType == "note" {
					label = "《笔记：" + h.Name + "》"
				}
				b.WriteString(fmt.Sprintf("\n\n## %s片段\n%s", label, h.Snippet))
				if !seenKB[key] {
					seenKB[key] = true
					kbHits = append(kbHits, h)
				}
			}
			if b.Len() > 0 {
				kbCtx = "\n\n# 从用户资料库自动检索到的片段（按相关度挑选，未必全部相关；引用时请注明出自哪个文件/笔记，看不到的内容不要编造）" + b.String()
			}
			if rep.Warning != "" {
				send(map[string]any{"type": "kb_status", "ok": true, "mode": rep.Mode, "warning": rep.Warning, "count": len(hits)})
			}
		}
	}

	if len(kbHits) > 6 {
		kbHits = kbHits[:6]
	}
	if len(kbHits) > 0 {
		send(map[string]any{"type": "kb", "items": kbHits})
	}

	msgs := buildPrompt(promptIdentity, memText+webCtx+fileCtx+kbCtx, hist, in.Images)
	if !intent.Ambiguous && understood != "" && understood != in.Message {
		replaceLastUserText(msgs, understood)
	}
	var toolUsage upstreamUsage
	if in.AssistantID != "" {
		if as, err := a.st.GetAssistant(u.ID, in.AssistantID); err == nil && len(as.Tools) > 0 {
			if extra, tu := a.runAssistantTools(r.Context(), u, chosen, ownModel, as.Tools, in.Message, sess.ID, send); tu.PromptTokens > 0 || tu.CompletionTokens > 0 {
				toolUsage = tu
				if extra != "" && len(msgs) > 1 {
					msgs = append(msgs[:1], append([]map[string]any{{"role": "system", "content": extra}}, msgs[1:]...)...)
				}
			} else if extra != "" && len(msgs) > 1 {
				msgs = append(msgs[:1], append([]map[string]any{{"role": "system", "content": extra}}, msgs[1:]...)...)
			}
		}
	}
	var full strings.Builder
	thinkStart := time.Now()
	var firstDeltaAt time.Time
	thinkSent := false
	// 指标：首字耗时与总耗时，只统计真正进入流式阶段的请求
	mTracked := true
	mStart := time.Now()
	var mTTFT int64
	mOK := false
	defer func() {
		if mTracked {
			a.metrics.RecordChat(mOK, mTTFT, time.Since(mStart).Milliseconds())
		}
	}()
	onDelta := func(delta string) {
		if firstDeltaAt.IsZero() {
			firstDeltaAt = time.Now()
			if mTTFT == 0 {
				mTTFT = time.Since(mStart).Milliseconds()
			}
		}
		full.WriteString(delta)
		send(map[string]any{"type": "delta", "text": delta})
	}
	onReasoning := func(rd string) {
		if !thinkSent {
			thinkSent = true
			send(map[string]any{"type": "think_start", "at": time.Now().UnixMilli()})
		}
		send(map[string]any{"type": "reasoning", "text": rd})
	}
	var provID string
	usage := toolUsage
	var wrote bool
	var streamErr error
	if ownModel != nil {
		// 用户自带模型：直接用他填的地址和 key，不走平台通道、不计费。
		// 首字超时放宽到 180 秒（自建网关/推理模型首字普遍慢，整卷图片视觉模型动辄 1-2 分钟），流式失败再退回一次性补全。
		provID = "own"
		wrote, usage, streamErr = a.streamOrComplete(r.Context(), store.Provider{ID: "own", Name: "我的模型", BaseURL: ownModel.BaseURL, Keys: []string{ownModel.Key}}, ownModel.Key, chosen, msgs, onDelta, onReasoning, 180*time.Second)
		a.markOwnModelDown(ownModel.ID, streamErr)
	} else {
		provID, usage, wrote, streamErr = a.streamWithFailover(r.Context(), chosen, msgs, onDelta, onReasoning)
	}
	if streamErr != nil && !wrote {
		// 主回答失败也要把已执行的助手工具调用用量记上，不能白跑。
		if ownModel == nil && (toolUsage.PromptTokens > 0 || toolUsage.CompletionTokens > 0) {
			if paying {
				a.chargeUsage(u.ID, sess.ID, chosen.ID, "tools", "chat_tool", toolUsage.PromptTokens, toolUsage.CompletionTokens)
			} else {
				a.recordUsageOnly(u.ID, sess.ID, chosen.ID, "tools", "chat_tool", toolUsage.PromptTokens, toolUsage.CompletionTokens)
			}
		}
		if ownModel == nil {
			a.mh.noteErr(chosen.ID, streamErr)
		}
		if ownModel != nil {
			send(map[string]any{"type": "error", "message": friendlyOwnModelStreamError(streamErr)})
		} else {
			msg := "上游模型暂时不可用，请稍后再试"
			raw := streamErr.Error()
			low := strings.ToLower(raw)
			if strings.Contains(low, "insufficient_quota") || strings.Contains(raw, "余额或可用额度不足") || strings.Contains(raw, "额度不足") {
				msg = "平台自带模型的额度已经用完。到「设置 → 模型与能力」填上你自己的模型（接口地址 + Key）就能继续，不花平台额度。"
			}
			send(map[string]any{"type": "error", "message": msg})
		}
		return
	}

	// 网络抖动兜底：回答写到一半上游连接断了，自动带着已写出的内容请求续写（最多 2 次），
	// 并去掉续写开头重复的尾句，让用户看到的仍是一段连贯的完整回答。
	contAttempts := 0
	for streamErr != nil && wrote && r.Context().Err() == nil && contAttempts < 2 {
		contAttempts++
		log.Printf("[chat] 回答中途中断（%v），自动续写第 %d 次", streamErr, contAttempts)
		existing := full.String()
		exRunes := []rune(existing)
		tailStart := len(exRunes) - 60
		if tailStart < 0 {
			tailStart = 0
		}
		tail := string(exRunes[tailStart:])
		contMsgs := make([]map[string]any, 0, len(msgs)+2)
		contMsgs = append(contMsgs, msgs...)
		contMsgs = append(contMsgs,
			map[string]any{"role": "assistant", "content": existing},
			map[string]any{"role": "user", "content": "（刚才的回答因网络中断了。请紧接着你最后一句继续往下写完，不要重复已经写出过的内容，也不要解释或道歉。）"},
		)
		var pending strings.Builder
		pendingRunes := 0
		flushed := false
		var contOnDelta func(string)
		emit := func(rest string) {
			if rest != "" {
				onDelta(rest)
			}
			flushed = true
			pending.Reset()
			pendingRunes = 0
		}
		trimOverlap := func(p string) string {
			prev := []rune(tail)
			cur := []rune(p)
			maxK := len(prev)
			if len(cur) < maxK {
				maxK = len(cur)
			}
			for k := maxK; k > 0; k-- {
				if string(prev[len(prev)-k:]) == string(cur[:k]) {
					return string(cur[k:])
				}
			}
			return p
		}
		flushAll := func() {
			if !flushed {
				emit(trimOverlap(pending.String()))
			}
		}
		contOnDelta = func(delta string) {
			if flushed {
				onDelta(delta)
				return
			}
			pending.WriteString(delta)
			pendingRunes += len([]rune(delta))
			if pendingRunes < 60 {
				return
			}
			emit(trimOverlap(pending.String()))
		}
		var contWrote bool
		var contUsage upstreamUsage
		var contErr error
		if ownModel != nil {
			contWrote, contUsage, contErr = a.tryStream(r.Context(), store.Provider{ID: "own", Name: "我的模型", BaseURL: ownModel.BaseURL, Keys: []string{ownModel.Key}}, ownModel.Key, chosen, contMsgs, contOnDelta, onReasoning)
		} else {
			_, contUsage, contWrote, contErr = a.streamWithFailover(r.Context(), chosen, contMsgs, contOnDelta, onReasoning)
		}
		if contWrote {
			flushAll()
		}
		usage.PromptTokens += contUsage.PromptTokens
		usage.CompletionTokens += contUsage.CompletionTokens
		if !contWrote {
			streamErr = contErr
			break
		}
		streamErr = contErr
	}
	if streamErr != nil && wrote && r.Context().Err() == nil {
		log.Printf("[chat] 自动续写后仍中断：%v", streamErr)
	}

	// 计费：token 估算（上游给了 usage 就用上游的）
	pt := usage.PromptTokens
	ct := usage.CompletionTokens
	if pt == 0 {
		pt = estTokensFor(chosen.ID, messagesText(msgs))
	}
	if ct == 0 {
		ct = estTokensFor(chosen.ID, full.String())
	}
	cost := int64(0)
	if ownModel == nil {
		pricePerK := a.st.GetPrice(chosen.ID)
		cost = int64(pt+ct) * pricePerK / 1000
		if cost < 0 {
			cost = 0
		}
	}
	if paying && cost > 0 {
		// 余额扣不动就按 0 处理，不打断这次已经完成的回答；扣款写入 consume 流水。
		a.chargePlatformUsage(u.ID, cost, "session:"+sess.ID, chosen.ID)
	}
	_ = a.st.AddUsageLog(store.UsageLog{
		UserID: u.ID, SessionID: sess.ID, ModelID: chosen.ID, ProviderID: provID,
		PromptTokens: pt, CompletionTokens: ct, CostMicro: cost, Route: route,
	})
	saved, _ := a.st.AddMessage(sess.ID, "assistant", full.String(), chosen.ID)
	if len(sources) > 0 {
		if b, err := json.Marshal(sources); err == nil {
			_ = a.st.SetMessageSources(saved.ID, string(b))
		}
	}
	if ownModel == nil {
		// 平台模型的调用才计入每日免费条数；自带 key 的不占额度
		_ = a.st.IncrUsage(u.ID)
	}
	doneEv := map[string]any{"type": "done", "message_id": saved.ID, "content": full.String(), "model": chosen.ID, "cost_micro": cost, "charged": paying}
	if thinkSent && !firstDeltaAt.IsZero() {
		doneEv["thought_ms"] = firstDeltaAt.Sub(thinkStart).Milliseconds()
	}
	mOK = true
	send(doneEv)
	// 每轮后台静默抽取记忆（异步，不拖慢回复），带上项目范围与对话/附件来源。
	if a.cfg.MemoryAuto {
		firstFileID := ""
		if len(docFiles) > 0 {
			firstFileID = docFiles[0].ID
		}
		label := "对话《" + truncRunes(sess.Title, 24) + "》"
		go a.extractMemoryWithSource(u.ID, in.Message, full.String(), sess.ProjectID, sess.ID, label, firstFileID, userMsg.ID)
	}
	// 接近窗口阈值时后台预压缩较早历史，下一次请求可直接命中滚动摘要缓存。
	if chosen.ID != "" {
		go a.precompactSession(u, sess.ID, chosen, ownModel)
	}
}

func (a *API) sessionFor(u store.User, id string) (store.Session, error) {
	if id != "" {
		if s, err := a.st.GetSession(u.ID, id); err == nil {
			return s, nil
		}
	}
	modelID := ""
	if len(a.cfg.Models) > 0 {
		modelID = a.cfg.Models[0].ID
	}
	return a.st.CreateSession(u.ID, modelID)
}

func (a *API) modelForTask(t router.Task) config.Model {
	all := a.autoModelList()
	if len(all) == 0 {
		return config.Model{}
	}
	// 优先从当前健康的模型（含隐藏备用免费模型）里选；全部被标不可用时仍保留主列表，让上游错误路径给出真实提示。
	avail := make([]config.Model, 0, len(all))
	for _, m := range all {
		if ok, _ := a.modelAvailable(m.ID); ok {
			avail = append(avail, m)
		}
	}
	if len(avail) == 0 {
		avail = all
		if len(a.cfg.Models) > 0 {
			avail = a.cfg.Models
		}
	}
	if t == router.Vision {
		for _, m := range avail {
			if m.Vision {
				return m
			}
		}
	}
	// 纯文本任务（含长文/推理）优先走主文本模型，避免默认落到只配置了视觉或额度不稳的通道上。
	for _, m := range avail {
		if !m.Vision {
			return m
		}
	}
	return avail[0]
}

// saveChatImage 把对话里附带的 data:image/... 图片存进用户文件库，便于刷新后回显附件。
func (a *API) saveChatImage(u store.User, sessionID, dataURL string) (store.FileRow, error) {
	parts := strings.SplitN(dataURL, ",", 2)
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "data:image/") {
		return store.FileRow{}, errors.New("图片格式不支持")
	}
	meta := strings.TrimPrefix(parts[0], "data:")
	meta = strings.Split(meta, ";")[0]
	ext := map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/jpg": "jpg", "image/webp": "webp", "image/gif": "gif"}[meta]
	if ext == "" {
		ext = "png"
	}
	raw, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return store.FileRow{}, err
	}
	if len(raw) == 0 || len(raw) > 8<<20 {
		return store.FileRow{}, errors.New("图片大小不合适")
	}
	return a.saveUserFile(u, "图片-"+time.Now().Format("150405")+"."+ext, sessionID, raw)
}

func buildPrompt(identity, memory string, hist []store.Message, images []string) []map[string]any {
	sys := identity
	if strings.TrimSpace(memory) != "" {
		sys += "\n\n以下是用户的长期记忆，回答时自然参考，不要生硬复述：\n" + memory
	}
	out := []map[string]any{{"role": "system", "content": sys}}
	for i, m := range hist {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		// 最后一条用户消息如果带了图片，用多模态格式（OpenAI 兼容）
		if m.Role == "user" && i == len(hist)-1 && len(images) > 0 {
			text := m.Content
			if strings.TrimSpace(text) == "" || text == "（图片）" {
				text = "请看这张图片，并结合我的问题回答。"
			}
			parts := []map[string]any{{"type": "text", "text": text}}
			for _, img := range images {
				parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": img}})
			}
			out = append(out, map[string]any{"role": "user", "content": parts})
			continue
		}
		out = append(out, map[string]any{"role": m.Role, "content": m.Content})
	}
	return out
}

// replaceLastUserText 把最后一条用户消息替换成润色补全后的需求，保留图片的多模态结构。
func replaceLastUserText(msgs []map[string]any, text string) {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i]["role"] != "user" {
			continue
		}
		switch c := msgs[i]["content"].(type) {
		case string:
			msgs[i]["content"] = text
		case []map[string]any:
			for j := range c {
				if c[j]["type"] == "text" {
					c[j]["text"] = text
					break
				}
			}
		}
		return
	}
}

func messagesText(msgs []map[string]any) string {
	var b strings.Builder
	for _, m := range msgs {
		if c, ok := m["content"].(string); ok {
			b.WriteString(c)
		}
	}
	return b.String()
}

// estTokens 使用内置 cl100k_base 词表估算 token（非 UTF-8/异常时退回保守字符估算）；
// 对未知模型保持保守，宁可高估一点提前触发压缩，也不要低估导致上游返回上下文超长。
func estTokens(s string) int {
	return estTokensFor("", s)
}

// estTokensFor 按模型族选择内置词表：GPT-4o/4.1/5、o1/o3/o4 用 o200k_base，其余用 cl100k_base。
func estTokensFor(model, s string) int {
	n, _ := tokenizer.Estimate(model, s)
	return n
}

// streamWithFailover 按通道优先级、每个通道按 key 顺序依次尝试；
// 只要还没吐出第一个字，失败一律静默切换到下一个候选。
func (a *API) streamWithFailover(ctx context.Context, m config.Model, msgs []map[string]any, onDelta func(string), onReasoning func(string)) (providerID string, usage upstreamUsage, wrote bool, err error) {
	providers, _ := a.st.ProvidersForModel(m.ID)
	if len(providers) == 0 && a.cfg.UpstreamBase != "" {
		// 配置兜底：数据库里还没配通道时用环境变量
		providers = []store.Provider{{ID: "env", Name: "env", BaseURL: a.cfg.UpstreamBase, Keys: []string{a.cfg.UpstreamKey}, Models: []string{m.ID}, Enabled: true}}
	}
	if len(providers) == 0 {
		// 本地演示模式：没有配置任何上游，回一段 mock
		time.Sleep(100 * time.Millisecond)
		onDelta("（本地演示模式，尚未配置模型通道）")
		return "mock", upstreamUsage{}, true, nil
	}
	var lastErr error
	for _, p := range providers {
		keys := p.Keys
		if len(keys) == 0 {
			keys = []string{""}
		}
		for _, k := range keys {
			wroteNow, u, e := a.tryStream(ctx, p, k, m, msgs, onDelta, onReasoning)
			if e == nil {
				return p.ID, u, wroteNow, nil
			}
			lastErr = e
			if wroteNow {
				// 已经吐出内容了，没法再换通道
				return p.ID, u, wroteNow, e
			}
		}
	}
	return "", upstreamUsage{}, false, lastErr
}

// upstreamHTTPError 保留上游状态码，便于决定"值不值得重试"和给用户可行动的提示。
type upstreamHTTPError struct {
	Status int
	Body   string
}

func (e *upstreamHTTPError) Error() string {
	return fmt.Sprintf("upstream %d: %s", e.Status, truncateText(e.Body, 300))
}

// retryableUpstream 鉴权/额度/模型不存在这类错误重试也没用，直接给用户看结论。
func retryableUpstream(err error) bool {
	var he *upstreamHTTPError
	if errors.As(err, &he) {
		switch he.Status {
		case 400, 422, 408, 500, 502, 503, 504:
			return true
		}
		return false
	}
	return true
}

// modelHTTPClient 返回调用模型通道应使用的客户端：用户自带地址（own）在生产环境走 safehttp，
// 每次连接与重定向都重新解析并禁止内网/保留地址；平台通道走带响应头超时的共享客户端。
func (a *API) modelHTTPClient(providerID string) *http.Client {
	if providerID == "own" {
		return a.ownHTTPClient()
	}
	if a.platHTTP != nil {
		return a.platHTTP
	}
	return http.DefaultClient
}

// ownHTTPClient 返回用户自带模型的客户端；测试模式允许访问本机 httptest 地址。
func (a *API) ownHTTPClient() *http.Client {
	if a == nil || a.allowPrivateModelURL || a.ownHTTP == nil {
		return http.DefaultClient
	}
	return a.ownHTTP
}

// ownSafeEnabled 表示当前环境是否需要对用户自带模型启用公网地址校验（测试环境关闭）。
func (a *API) ownSafeEnabled() bool { return a != nil && a.ownHTTP != nil && !a.allowPrivateModelURL }

// tryStream 平台通道用：30 秒首字超时。
func (a *API) tryStream(ctx context.Context, p store.Provider, key string, m config.Model, msgs []map[string]any, onDelta func(string), onReasoning func(string)) (wrote bool, usage upstreamUsage, err error) {
	return a.tryStreamWith(ctx, p, key, m, msgs, onDelta, onReasoning, 30*time.Second)
}

// tryStreamWith 发一次 SSE 请求。上游不认 stream_options、只回普通 JSON、或根本没回流式内容时，
// 返回明确错误交给 streamOrComplete 决定是否退回一次性补全。
func (a *API) tryStreamWith(ctx context.Context, p store.Provider, key string, m config.Model, msgs []map[string]any, onDelta func(string), onReasoning func(string), firstToken time.Duration) (bool, upstreamUsage, error) {
	var lastErr error
	for _, base := range baseURLCandidates(p.BaseURL) {
		wrote, usage, err := a.tryStreamAt(ctx, base, p, key, m, msgs, onDelta, onReasoning, firstToken)
		if err == nil || wrote || ctx.Err() != nil {
			return wrote, usage, err
		}
		lastErr = err
		// 只有「地址不对」才值得换下一个候选（比如用户漏写 /v1），鉴权/额度错误换地址也没用。
		var he *upstreamHTTPError
		if errors.As(err, &he) && (he.Status == 404 || he.Status == 405) {
			continue
		}
		return wrote, usage, err
	}
	return false, upstreamUsage{}, lastErr
}

func (a *API) tryStreamAt(ctx context.Context, base string, p store.Provider, key string, m config.Model, msgs []map[string]any, onDelta func(string), onReasoning func(string), firstToken time.Duration) (bool, upstreamUsage, error) {
	obs := a.obsRuntime()
	attrs := []attribute.KeyValue{attribute.String("badseed.model", m.ID), attribute.String("badseed.provider", p.ID)}
	if tid := observability.TaskIDFromContext(ctx); tid != "" {
		attrs = append(attrs, attribute.String("badseed.task_id", tid))
	}
	ctx, span := obs.StartSpan(ctx, "model.chat.stream", attrs...)
	started := time.Now()
	var firstDelta time.Time
	wrappedDelta := onDelta
	if onDelta != nil {
		wrappedDelta = func(d string) {
			if firstDelta.IsZero() {
				firstDelta = time.Now()
			}
			onDelta(d)
		}
	}
	wrote, usage, err := a.tryStreamAtInner(ctx, base, p, key, m, msgs, wrappedDelta, onReasoning, firstToken)
	observability.FinishSpan(span, err)
	var ttft time.Duration
	if !firstDelta.IsZero() {
		ttft = firstDelta.Sub(started)
	}
	obs.RecordModel(p.ID, m.ID, err == nil, time.Since(started), ttft)
	return wrote, usage, err
}

func (a *API) tryStreamAtInner(ctx context.Context, base string, p store.Provider, key string, m config.Model, msgs []map[string]any, onDelta func(string), onReasoning func(string), firstToken time.Duration) (wrote bool, usage upstreamUsage, err error) {
	if base == "" {
		return false, upstreamUsage{}, errors.New("empty base url")
	}
	if firstToken <= 0 {
		firstToken = 30 * time.Second
	}
	upstreamModel := m.Upstream
	if upstreamModel == "" {
		upstreamModel = m.ID
	}
	call := func(withOptions bool) (*http.Response, error) {
		payload := map[string]any{
			"model":    upstreamModel,
			"messages": msgs,
			"stream":   true,
		}
		if withOptions {
			payload["stream_options"] = map[string]any{"include_usage": true}
		}
		body, _ := json.Marshal(payload)
		reqCtx, cancel := context.WithCancel(ctx)
		req, e := http.NewRequestWithContext(reqCtx, "POST", strings.TrimRight(base, "/")+"/chat/completions", bytes.NewReader(body))
		if e != nil {
			cancel()
			return nil, e
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, e := a.modelHTTPClient(p.ID).Do(req)
		if e != nil {
			cancel()
			return nil, e
		}
		// 连接建立后由 defer 里的 cancel 统一释放；这里把 cancel 挂到 resp 上靠 Body.Close 触发。
		resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
		return resp, nil
	}

	resp, err := call(true)
	if err != nil {
		return false, upstreamUsage{}, err
	}
	// 部分网关不认 stream_options 会直接 400/422，去掉再试一次。
	if resp.StatusCode == 400 || resp.StatusCode == 422 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 600))
		resp.Body.Close()
		low := strings.ToLower(string(raw))
		if strings.Contains(low, "stream_options") || strings.Contains(low, "include_usage") || strings.Contains(low, "unsupported") || strings.Contains(low, "unrecognized") || strings.Contains(low, "unknown") {
			resp, err = call(false)
			if err != nil {
				return false, upstreamUsage{}, err
			}
		} else {
			return false, upstreamUsage{}, &upstreamHTTPError{Status: resp.StatusCode, Body: string(raw)}
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 600))
		return false, upstreamUsage{}, &upstreamHTTPError{Status: resp.StatusCode, Body: string(b)}
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	// 上游忽略 stream:true，直接回一整段 JSON：当普通补全处理。
	if strings.Contains(ct, "application/json") {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		text, reasoning, u, e := parseCompletionBody(b)
		if e != nil {
			return false, upstreamUsage{}, e
		}
		if reasoning != "" && onReasoning != nil {
			onReasoning(reasoning)
		}
		if strings.TrimSpace(text) == "" {
			return false, u, errors.New("上游返回了空内容")
		}
		onDelta(text)
		return true, u, nil
	}

	firstTimer := time.AfterFunc(firstToken, func() {
		resp.Body.Close()
	})
	defer firstTimer.Stop()
	sawData := false
	var streamErr error
	for ev, err := range sse.Read(resp.Body, &sse.ReadConfig{MaxEventSize: 1 << 20}) {
		if err != nil {
			streamErr = err
			break
		}
		payload := strings.TrimSpace(ev.Data)
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			break
		}
		sawData = true
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					Reasoning        string `json:"reasoning"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *upstreamUsage `json:"usage"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.Usage != nil && (chunk.Usage.PromptTokens > 0 || chunk.Usage.CompletionTokens > 0) {
			usage = *chunk.Usage
		}
		if len(chunk.Choices) > 0 {
			d := chunk.Choices[0].Delta
			if r := d.ReasoningContent; r != "" && onReasoning != nil {
				firstTimer.Stop()
				onReasoning(r)
			} else if r := d.Reasoning; r != "" && onReasoning != nil {
				firstTimer.Stop()
				onReasoning(r)
			}
			if d.Content != "" {
				if !wrote {
					wrote = true
					firstTimer.Stop()
				}
				onDelta(d.Content)
			}
		}
	}
	if streamErr != nil {
		if ctx.Err() != nil {
			return wrote, usage, ctx.Err()
		}
		if !wrote {
			return false, usage, errors.New("上游没有在限定时间内返回流式内容")
		}
		return wrote, usage, streamErr
	}
	if !sawData && !wrote {
		return false, usage, errors.New("上游没有返回流式内容")
	}
	return wrote, usage, nil
}

// streamOrComplete 先试流式；只要一个字都没写出来，就退回一次性补全。
// 很多中转站/自建网关只支持非流式，这一步能让「填了模型却提示调用失败」变成正常可用。
func (a *API) streamOrComplete(ctx context.Context, p store.Provider, key string, m config.Model, msgs []map[string]any, onDelta func(string), onReasoning func(string), firstToken time.Duration) (bool, upstreamUsage, error) {
	wrote, usage, err := a.tryStreamWith(ctx, p, key, m, msgs, onDelta, onReasoning, firstToken)
	if wrote || ctx.Err() != nil || (err != nil && !retryableUpstream(err)) {
		return wrote, usage, err
	}
	text, reasoning, u2, cerr := a.completeOnce(ctx, p, key, m, msgs)
	if cerr != nil {
		if err != nil {
			return false, usage, err
		}
		return false, usage, cerr
	}
	if reasoning != "" && onReasoning != nil {
		onReasoning(reasoning)
	}
	if strings.TrimSpace(text) == "" {
		if err != nil {
			return false, usage, err
		}
		return false, usage, errors.New("上游返回了空内容")
	}
	onDelta(text)
	return true, u2, nil
}

// completeOnce 非流式补全，覆盖 stream=false 的老网关。
func (a *API) completeOnce(ctx context.Context, p store.Provider, key string, m config.Model, msgs []map[string]any) (string, string, upstreamUsage, error) {
	var lastErr error
	for _, base := range baseURLCandidates(p.BaseURL) {
		text, reasoning, usage, err := a.completeOnceAt(ctx, base, p, key, m, msgs)
		if err == nil {
			return text, reasoning, usage, nil
		}
		lastErr = err
		var he *upstreamHTTPError
		if errors.As(err, &he) && (he.Status == 404 || he.Status == 405) {
			continue
		}
		return "", "", usage, err
	}
	return "", "", upstreamUsage{}, lastErr
}

func (a *API) completeOnceAt(ctx context.Context, base string, p store.Provider, key string, m config.Model, msgs []map[string]any) (string, string, upstreamUsage, error) {
	obs := a.obsRuntime()
	attrs := []attribute.KeyValue{attribute.String("badseed.model", m.ID), attribute.String("badseed.provider", p.ID)}
	if tid := observability.TaskIDFromContext(ctx); tid != "" {
		attrs = append(attrs, attribute.String("badseed.task_id", tid))
	}
	ctx, span := obs.StartSpan(ctx, "model.chat.complete", attrs...)
	started := time.Now()
	text, reasoning, usage, err := a.completeOnceAtInner(ctx, base, p, key, m, msgs)
	observability.FinishSpan(span, err)
	obs.RecordModel(p.ID, m.ID, err == nil, time.Since(started), 0)
	return text, reasoning, usage, err
}

func (a *API) completeOnceAtInner(ctx context.Context, base string, p store.Provider, key string, m config.Model, msgs []map[string]any) (string, string, upstreamUsage, error) {
	if base == "" {
		return "", "", upstreamUsage{}, errors.New("empty base url")
	}
	upstreamModel := m.Upstream
	if upstreamModel == "" {
		upstreamModel = m.ID
	}
	body, _ := json.Marshal(map[string]any{
		"model":    upstreamModel,
		"messages": msgs,
		"stream":   false,
	})
	reqCtx, cancel := context.WithTimeout(ctx, 240*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(reqCtx, "POST", strings.TrimRight(base, "/")+"/chat/completions", bytes.NewReader(body))
	if e != nil {
		return "", "", upstreamUsage{}, e
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, e := a.modelHTTPClient(p.ID).Do(req)
	if e != nil {
		return "", "", upstreamUsage{}, e
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != 200 {
		return "", "", upstreamUsage{}, &upstreamHTTPError{Status: resp.StatusCode, Body: string(raw)}
	}
	return parseCompletionBody(raw)
}

// parseCompletionBody 解析一次性补全响应，兼容 content 为字符串或片段数组、以及 reasoning 字段。
func parseCompletionBody(raw []byte) (string, string, upstreamUsage, error) {
	var out struct {
		Choices []struct {
			Message struct {
				Content          json.RawMessage `json:"content"`
				ReasoningContent string          `json:"reasoning_content"`
				Reasoning        string          `json:"reasoning"`
			} `json:"message"`
		} `json:"choices"`
		Usage *upstreamUsage `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if e := json.Unmarshal(raw, &out); e != nil {
		return "", "", upstreamUsage{}, fmt.Errorf("上游返回了无法解析的内容：%s", truncateText(string(raw), 160))
	}
	if out.Error != nil && out.Error.Message != "" {
		return "", "", upstreamUsage{}, fmt.Errorf("upstream error: %s", out.Error.Message)
	}
	if len(out.Choices) == 0 {
		return "", "", upstreamUsage{}, errors.New("上游没有返回候选结果")
	}
	text := rawContentToText(out.Choices[0].Message.Content)
	reasoning := out.Choices[0].Message.ReasoningContent
	if reasoning == "" {
		reasoning = out.Choices[0].Message.Reasoning
	}
	var u upstreamUsage
	if out.Usage != nil {
		u = *out.Usage
	}
	return text, reasoning, u, nil
}

func rawContentToText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err == nil {
		var b strings.Builder
		for _, p := range parts {
			if p.Text != "" {
				b.WriteString(p.Text)
			}
		}
		return b.String()
	}
	return ""
}

func truncateText(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// ---------- 价格与兑换码（用户侧） ----------

func (a *API) handlePricing(w http.ResponseWriter, r *http.Request, u store.User) {
	prices, _ := a.st.ListPrices()
	writeJSON(w, 200, map[string]any{"prices": prices, "free_daily": a.cfg.FreeDaily})
}

func (a *API) handleRedeem(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct{ Code string }
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Code) == "" {
		writeErr(w, 400, "兑换码不能为空")
		return
	}
	amount, err := a.st.Redeem(u.ID, in.Code)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	row, _ := a.st.GetUserByID(u.ID)
	writeJSON(w, 200, map[string]any{"ok": true, "amount_micro": amount, "balance_micro": row.BalanceMicro})
}

// baseURLCandidates 用户填的地址经常漏 /v1（甚至带 /chat/completions），
// 这里给出「原样」和「补 /v1」两种候选，请求遇到 404/405 时自动换下一个。
func baseURLCandidates(raw string) []string {
	b := strings.TrimRight(strings.TrimSpace(raw), "/")
	b = strings.TrimSuffix(b, "/chat/completions")
	b = strings.TrimRight(b, "/")
	if b == "" {
		return nil
	}
	out := []string{b}
	if !strings.HasSuffix(strings.ToLower(b), "/v1") {
		out = append(out, b+"/v1")
	}
	return out
}
