package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

// compactInfo 描述本次请求是否发生了历史压缩，用于 SSE 告知前端（不暴露摘要正文）。
type compactInfo struct {
	Compacted bool `json:"compacted"`
	Dropped   int  `json:"dropped"`
	Kept      int  `json:"kept"`
}

// historyPlan 是某次请求的上下文预算方案。
type historyPlan struct {
	limit           int // 模型窗口
	outputReserve   int // 给回答输出留的 token
	summaryReserve  int // 给滚动摘要留的 token
	histBudget      int // 历史消息可用的 token
	keepBudget      int // 最近原文保留预算
	maxSummaryRunes int // 滚动摘要最大字符数
}

// planHistory 依据模型窗口、固定系统开销（提示词/记忆/图片/附件/联网预留）计算历史预算。
// estTokens 对中文偏保守（1 字≈1 token），宁可早一点压缩，也不要把上游窗口撑爆。
func planHistory(m config.Model, reservedTokens int) historyPlan {
	limit := m.Context
	if limit <= 0 {
		limit = 32000
	}
	if limit < 2048 {
		limit = 2048
	}
	outputReserve := limit / 5
	if outputReserve < 1200 {
		outputReserve = 1200
	}
	if outputReserve > 4000 {
		outputReserve = 4000
	}
	maxRunes := limit / 24
	if maxRunes < 400 {
		maxRunes = 400
	}
	if maxRunes > 1200 {
		maxRunes = 1200
	}
	if reservedTokens < 0 {
		reservedTokens = 0
	}
	usable := limit - outputReserve - maxRunes - reservedTokens - 200
	if usable < 800 {
		usable = 800
	}
	histBudget := usable * 78 / 100
	if histBudget < 600 {
		histBudget = 600
	}
	keepBudget := histBudget * 45 / 100
	if keepBudget < 300 {
		keepBudget = 300
	}
	return historyPlan{
		limit:           limit,
		outputReserve:   outputReserve,
		summaryReserve:  maxRunes,
		histBudget:      histBudget,
		keepBudget:      keepBudget,
		maxSummaryRunes: maxRunes,
	}
}

func historyTokens(hist []store.Message) int {
	total := 0
	for _, msg := range hist {
		total += estTokens(msg.Content) + 4
	}
	return total
}

// chooseCut 从尾部按预算挑出要保留原文的最近消息，返回 older/tail 的切分位置。
// 尾巴尽量从一条用户消息开始，避免模型看到“没有提问的助手回复”。
func chooseCut(hist []store.Message, keepBudget int) int {
	if len(hist) <= 2 {
		return 0
	}
	acc, cut := 0, len(hist)
	for i := len(hist) - 1; i >= 0; i-- {
		t := estTokens(hist[i].Content) + 4
		if cut < len(hist) && acc+t > keepBudget {
			break
		}
		acc += t
		cut = i
	}
	if cut >= len(hist) {
		return 0
	}
	for cut < len(hist)-1 && hist[cut].Role != "user" {
		cut++
	}
	if cut <= 0 || cut >= len(hist) {
		return 0
	}
	return cut
}

// compactHistory 按模型窗口压缩历史：保留最近若干条原文，更早内容合并进结构化滚动摘要（缓存在 sessions.summary）。
// 关键保证：
//   - 增量滚动：已有摘要 + 新增较早消息合并，不会把前一次摘要丢掉；
//   - 只依据材料、不编造，保留用户目标/约束、已确认事实、关键标识（文件名/路径/数字/名称）与未完成事项；
//   - 大模型不可用时退回确定性原始节选（并保留旧摘要），绝不静默丢弃全部前文。
func (a *API) compactHistory(ctx context.Context, u store.User, sessionID string, m config.Model, own *store.UserModel, hist []store.Message, reservedTokens int) ([]store.Message, string, compactInfo) {
	if len(hist) <= 2 || sessionID == "" {
		return hist, "", compactInfo{}
	}
	plan := planHistory(m, reservedTokens)
	total := historyTokens(hist)
	if total <= plan.histBudget {
		return hist, "", compactInfo{}
	}
	cut := chooseCut(hist, plan.keepBudget)
	if cut <= 0 {
		return hist, "", compactInfo{}
	}
	older, tail := hist[:cut], hist[cut:]
	upto := older[len(older)-1].ID
	info := compactInfo{Compacted: true, Dropped: len(older), Kept: len(tail)}

	summary, prevUpto := a.st.GetSessionSummary(sessionID)
	if summary != "" && prevUpto >= upto {
		return tail, summary, info
	}
	delta := older
	if summary != "" && prevUpto > 0 {
		delta = make([]store.Message, 0, len(older))
		for _, msg := range older {
			if msg.ID > prevUpto {
				delta = append(delta, msg)
			}
		}
		if len(delta) == 0 {
			return tail, summary, info
		}
	}
	newSummary, ok := a.summarizeMessages(ctx, u, m, own, summary, delta, plan.maxSummaryRunes)
	if ok && strings.TrimSpace(newSummary) != "" {
		_ = a.st.SetSessionSummaryMonotonic(sessionID, newSummary, upto)
		return tail, newSummary, info
	}
	// 摘要模型失败：保留旧摘要，并把新增较早内容做确定性节选，避免上下文直接断档。
	return tail, fallbackSummary(summary, delta, plan.maxSummaryRunes), info
}

// summaryModel 选择做摘要的模型：尽量复用当前对话模型（自带 key 不耗平台额度），
// 否则用后台偏好的轻量文本模型，最后兜底配置里的第一个模型。
func (a *API) summaryModel(u store.User, chosen config.Model, own *store.UserModel) (config.Model, *store.UserModel) {
	if own != nil && chosen.ID != "" {
		return chosen, own
	}
	if m2, o2, err := a.preferredBackgroundModel(u, "", false); err == nil && (m2.ID != "" || o2 != nil) {
		return m2, o2
	}
	if len(a.cfg.Models) > 0 {
		return a.cfg.Models[0], nil
	}
	if chosen.ID != "" {
		return chosen, nil
	}
	return config.Model{}, nil
}

// summarizeMessages 生成或滚动更新摘要；返回 true 表示得到了新的可用摘要。
func (a *API) summarizeMessages(ctx context.Context, u store.User, chosen config.Model, own *store.UserModel, prevSummary string, delta []store.Message, maxRunes int) (string, bool) {
	sm, sown := a.summaryModel(u, chosen, own)
	if sm.ID == "" && sown == nil {
		return "", false
	}
	transcript := transcriptForSummary(delta, 14000)
	if strings.TrimSpace(transcript) == "" {
		return "", false
	}
	prevBlock := strings.TrimSpace(prevSummary)
	if prevBlock == "" {
		prevBlock = "（无，这是第一次生成摘要）"
	}
	sys := "你是长对话的滚动记忆整理器。只输出整理后的摘要正文，不要解释、不要 Markdown 代码块，不要编造材料里没有的内容。"
	prompt := fmt.Sprintf(`请把「已有摘要」（如有）与「新增对话」合并成一份可靠、紧凑的滚动摘要，供后续对话继续参考。

要求：
1. 严格控制在 %d 个中文字符以内，优先保留对后续对话真正有用的信息，删掉寒暄、重复客套与思考过程。
2. 已有摘要里的事实若新增对话没有推翻，必须保留，不要因为重写而丢掉；新增对话明确纠正/替代旧信息时，以最新为准。
3. 保留用户明确提出的目标、范围、禁止事项、格式/语言偏好；保留已确认的事实与结论；保留关键决策和进展；保留未完成事项与下一步。
4. 文件名、路径、命令、数字、日期、专有名词、代码符号等关键标识必须原样保留，不要改写或猜测。
5. 只依据下面提供的材料，不确定或没有提到的信息就省略，绝不补充猜测。
6. 按以下结构输出（没有内容的项可省略，不要留空壳）：
## 会话主题
## 用户目标与约束
- …
## 已确认事实与结论
- …
## 关键决策与进展
- …
## 重要标识与线索
- …
## 未完成事项 / 下一步
- …

【已有摘要】
%s

【新增对话】
%s`, maxRunes, prevBlock, transcript)
	msgs := []map[string]any{
		{"role": "system", "content": sys},
		{"role": "user", "content": prompt},
	}
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	out, _, _, err := a.completeForUser(cctx, sm, sown, msgs)
	if err != nil {
		return "", false
	}
	out = cleanSummaryOutput(out)
	if out == "" {
		return "", false
	}
	// 允许模型略微超出字数限制，但不允许无限膨胀
	capRunes := maxRunes * 3 / 2
	if capRunes < maxRunes+100 {
		capRunes = maxRunes + 100
	}
	out = truncRunes(out, capRunes)
	return out, true
}

// transcriptForSummary 把要压缩的消息整理成摘要器可读的文本，控制总长度；
// 消息特别多时保留最早几条（通常是原始目标）与最近一批（当前进展），中间明确标注省略。
func transcriptForSummary(msgs []store.Message, maxRunes int) string {
	if len(msgs) == 0 {
		return ""
	}
	selected := msgs
	note := ""
	if len(msgs) > 60 {
		selected = make([]store.Message, 0, 60)
		selected = append(selected, msgs[:8]...)
		selected = append(selected, msgs[len(msgs)-52:]...)
		note = fmt.Sprintf("（为控制长度，中间省略了 %d 条消息；以下是最早与最近的记录）\n", len(msgs)-60)
	}
	per := maxRunes / len(selected)
	if per < 160 {
		per = 160
	}
	if per > 1200 {
		per = 1200
	}
	var b strings.Builder
	b.WriteString(note)
	for _, m := range selected {
		role := "用户"
		if m.Role == "assistant" {
			role = "助手"
		} else if m.Role != "user" {
			continue
		}
		c := strings.TrimSpace(m.Content)
		if c == "" {
			continue
		}
		b.WriteString(role + "：" + clipMiddle(c, per) + "\n")
	}
	return strings.TrimSpace(b.String())
}

// clipMiddle 对超长单条消息保留开头与结尾，中间用省略号标明，避免丢失结论部分。
func clipMiddle(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes || maxRunes < 20 {
		return s
	}
	head := maxRunes * 2 / 3
	tail := maxRunes - head - 6
	if tail < 4 {
		tail = 4
	}
	return string(r[:head]) + "…（中略）…" + string(r[len(r)-tail:])
}

func cleanSummaryOutput(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.Index(s, "\n"); i >= 0 {
			s = s[i+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	s = strings.TrimSpace(s)
	for _, p := range []string{"摘要：", "摘要:", "滚动摘要：", "滚动摘要:"} {
		s = strings.TrimPrefix(s, p)
	}
	return strings.TrimSpace(s)
}

// fallbackSummary 在摘要模型不可用/超时/返回空时给出确定性节选：
// 保留原有摘要，再把新增较早消息的关键句按角色拼成可读记录，明确标注“自动摘要暂不可用”。
func fallbackSummary(prev string, delta []store.Message, maxRunes int) string {
	prev = strings.TrimSpace(prev)
	if maxRunes < 300 {
		maxRunes = 300
	}
	var b strings.Builder
	remaining := maxRunes
	if prev != "" {
		capPrev := maxRunes * 60 / 100
		p := truncRunes(prev, capPrev)
		b.WriteString(p)
		b.WriteString("\n\n")
		remaining -= estTokens(p)
		if remaining < 120 {
			remaining = 120
		}
	}
	head := "（自动摘要暂不可用，以下为新增较早对话的原始节选，供保持连贯）"
	b.WriteString(head)
	b.WriteString("\n")
	remaining -= estTokens(head)
	if remaining < 60 {
		return strings.TrimSpace(b.String())
	}
	selected := delta
	if len(selected) > 14 {
		// 最早的几条常包含原始目标与约束，不能因为只取最近记录而丢掉。
		selected = append(append([]store.Message{}, delta[:4]...), delta[len(delta)-10:]...)
	}
	per := remaining / maxInt(1, len(selected))
	if per < 24 {
		per = 24
	}
	for _, m := range selected {
		role := "用户"
		limit := per
		if m.Role == "assistant" {
			role = "助手"
			limit = per * 3 / 4
			if limit < 18 {
				limit = 18
			}
		} else if m.Role != "user" {
			continue
		}
		c := strings.Join(strings.Fields(strings.ReplaceAll(m.Content, "\n", " ")), " ")
		if c == "" {
			continue
		}
		b.WriteString(role + "：" + truncRunes(c, limit) + "\n")
	}
	capRunes := maxRunes*3/2 + 100
	return strings.TrimSpace(truncRunes(b.String(), capRunes))
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// precompactSession 在回答结束后后台预压缩：等历史接近预算阈值时提前生成滚动摘要，
// 下次请求大多能直接命中缓存，避免在用户等待首字时同步做摘要。并发去重、失败静默不影响主流程。
func (a *API) precompactSession(u store.User, sessionID string, chosen config.Model, own *store.UserModel) {
	if sessionID == "" {
		return
	}
	if _, busy := a.precompacting.LoadOrStore(sessionID, true); busy {
		return
	}
	defer a.precompacting.Delete(sessionID)
	hist, err := a.st.ListMessages(u.ID, sessionID)
	if err != nil || len(hist) < 10 {
		return
	}
	plan := planHistory(chosen, 0)
	total := historyTokens(hist)
	if total <= plan.histBudget*75/100 {
		return
	}
	// 预压缩保留更少的原文（30%），为后续几轮留出余量；下次真正压缩时无需立刻再调模型。
	preKeep := plan.histBudget * 30 / 100
	if preKeep < 300 {
		preKeep = 300
	}
	cut := chooseCut(hist, preKeep)
	if cut <= 0 {
		return
	}
	older := hist[:cut]
	upto := older[len(older)-1].ID
	prev, prevUpto := a.st.GetSessionSummary(sessionID)
	if prev != "" && prevUpto >= upto {
		return
	}
	delta := older
	if prev != "" && prevUpto > 0 {
		delta = make([]store.Message, 0, len(older))
		for _, msg := range older {
			if msg.ID > prevUpto {
				delta = append(delta, msg)
			}
		}
		// 已有摘要时攒够一段新增内容再后台合并，避免每轮都调用一次摘要模型。
		if len(delta) < 8 {
			return
		}
	}
	if len(delta) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	out, ok := a.summarizeMessages(ctx, u, chosen, own, prev, delta, plan.maxSummaryRunes)
	if !ok || strings.TrimSpace(out) == "" {
		return
	}
	_ = a.st.SetSessionSummaryMonotonic(sessionID, out, upto)
}
