package api

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/store"
)

// ---------- 通用模型调用（视觉/文本，按平台额度记账） ----------

func (a *API) examVisionSimpleCall(u store.User, system, user string, imageURLs []string, route string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		am, err := a.resolveExamModel(u, "")
		if err != nil {
			return "", err
		}
		if len(imageURLs) > 0 && !am.Vision {
			if lastErr != nil {
				return "", errors.New(friendlyExamError(lastErr))
			}
			return "", errors.New("当前没有配置支持看图的模型")
		}
		out, callErr := a.examVisionSimpleOnce(u, am, system, user, imageURLs, route)
		if callErr == nil {
			return out, nil
		}
		lastErr = callErr
		// 自带模型额度/鉴权故障已记冷却，自动换下一个；平台故障由 mh 记健康后也再试一次。
		if am.Own && !ownModelFatal(callErr) {
			break
		}
	}
	return "", errors.New(friendlyExamError(lastErr))
}

func (a *API) examVisionSimpleOnce(u store.User, am agentModel, system, user string, imageURLs []string, route string) (string, error) {
	paying, releaseQuota := false, func() {}
	if !am.Own {
		rel, pay, qmsg := a.reservePlatformQuota(u, a.quoteHoldMicro(am.ID, 3500))
		if qmsg != "" {
			return "", errors.New(qmsg)
		}
		paying, releaseQuota = pay, rel
	}
	defer releaseQuota()
	var content any = user
	if len(imageURLs) > 0 {
		parts := []any{map[string]any{"type": "text", "text": user}}
		for _, u := range imageURLs {
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": u}})
		}
		content = parts
	}
	msgs := []map[string]any{{"role": "system", "content": system}, {"role": "user", "content": content}}
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	out, _, usage, provID, err := a.agentComplete(ctx, am, msgs, nil, nil)
	if err != nil {
		return "", err
	}
	a.settleExamSimpleUsage(u, am, paying, usage, system+"\n"+user, out, provID, route)
	return out, nil
}

func (a *API) settleExamSimpleUsage(u store.User, am agentModel, paying bool, usage upstreamUsage, inputText, output, provID, route string) {
	pt, ct := usage.PromptTokens, usage.CompletionTokens
	if pt == 0 {
		pt = estTokens(inputText)
	}
	if ct == 0 {
		ct = estTokens(output)
	}
	pricePerK := a.st.GetPrice(am.ID)
	cost := int64(pt+ct) * pricePerK / 1000
	if cost < 0 {
		cost = 0
	}
	if paying && cost > 0 {
		a.chargePlatformUsage(u.ID, cost, route, am.ID)
	}
	_ = a.st.AddUsageLog(store.UsageLog{UserID: u.ID, SessionID: "", ModelID: am.ID, ProviderID: provID, PromptTokens: pt, CompletionTokens: ct, CostMicro: cost, Route: route})
	_ = a.st.IncrUsage(u.ID)
}

// ---------- 等级线 ----------

func defaultExamGradeBands() []store.ExamGradeBand {
	return []store.ExamGradeBand{{Label: "A", MinRate: 90}, {Label: "B", MinRate: 80}, {Label: "C", MinRate: 60}, {Label: "D", MinRate: 0}}
}

func normalizeExamGradeBands(in []store.ExamGradeBand) []store.ExamGradeBand {
	out := make([]store.ExamGradeBand, 0, len(in))
	for _, b := range in {
		b.Label = strings.TrimSpace(b.Label)
		if b.Label == "" || b.MinRate < 0 || b.MinRate > 100 {
			continue
		}
		out = append(out, b)
	}
	if len(out) == 0 {
		return defaultExamGradeBands()
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].MinRate > out[j].MinRate })
	return out
}

func gradeForRate(bands []store.ExamGradeBand, rate float64) string {
	bands = normalizeExamGradeBands(bands)
	for _, b := range bands {
		if rate >= b.MinRate {
			return b.Label
		}
	}
	return bands[len(bands)-1].Label
}

func examGradeLabelWithBands(_ string, rate float64, bands []store.ExamGradeBand) string {
	return gradeForRate(bands, rate)
}

// ---------- 客观题确定性判分 ----------

func isObjectiveQuestion(q store.ExamQuestion) bool {
	switch strings.ToLower(strings.TrimSpace(q.Type)) {
	case "choice", "judgment", "truefalse", "true_false", "tf", "fill", "blank":
		return true
	}
	return false
}

var (
	reSubParen   = regexp.MustCompile(`[\(（]\s*(\d{1,2})\s*[\)）]\s*([^\s\(（]+)`)
	reSubDot     = regexp.MustCompile(`(?:^|[\s,，;；])(\d{1,2})\s*[\.、:：]\s*([^\s,，;；]+)`)
	reChoiceLtrs = regexp.MustCompile(`[A-Ha-h]`)
)

func fullWidthToHalf(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\u3000':
			b.WriteByte(' ')
		case r >= '\uff01' && r <= '\uff5e':
			b.WriteRune(r - 0xfee0)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func normalizeAnswerText(s string) string {
	s = fullWidthToHalf(strings.TrimSpace(s))
	s = strings.ToLower(s)
	rep := strings.NewReplacer(
		"，", ",", "。", "", "；", ";", "：", ":", "（", "(", "）", ")",
		"＝", "=", "等于", "=", "≥", ">=", "≤", "<=", "×", "*", "·", "*",
		"“", "", "”", "", "\"", "", "'", "", " ", "", "\t", "", "\n", "",
		"√", "", "答:", "", "答案为", "", "答案", "",
	)
	s = rep.Replace(s)
	s = strings.TrimRight(s, ".,;!?、。")
	return s
}

func normalizeChoiceText(s string) string {
	s = fullWidthToHalf(strings.TrimSpace(s))
	letters := reChoiceLtrs.FindAllString(s, -1)
	if len(letters) == 0 {
		return normalizeAnswerText(s)
	}
	// 识别“AB”“A、C”“选A”等；去重并排序，多选顺序无关。
	seen := map[string]bool{}
	out := []string{}
	for _, l := range letters {
		l = strings.ToUpper(l)
		if !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return strings.Join(out, "")
}

func normalizeJudgment(s string) string {
	raw := strings.ToLower(strings.TrimSpace(fullWidthToHalf(s)))
	switch raw {
	case "对", "正确", "√", "✓", "t", "true", "yes", "是", "1", "v":
		return "true"
	case "错", "错误", "×", "✗", "x", "f", "false", "no", "否", "0":
		return "false"
	}
	t := normalizeAnswerText(s)
	switch t {
	case "对", "正确", "√", "t", "true", "yes", "是", "1", "v", "✓":
		return "true"
	case "错", "错误", "×", "x", "f", "false", "no", "否", "0", "✗":
		return "false"
	}
	return t
}

func parseNumberedSubAnswers(s string) map[int]string {
	out := map[int]string{}
	for _, m := range reSubParen.FindAllStringSubmatch(s, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out[n] = strings.TrimSpace(m[2])
		}
	}
	if len(out) >= 2 {
		return out
	}
	for _, m := range reSubDot.FindAllStringSubmatch(s, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			if _, exists := out[n]; !exists {
				out[n] = strings.TrimSpace(m[2])
			}
		}
	}
	if len(out) < 2 {
		return map[int]string{}
	}
	return out
}

func parseSimpleNumber(s string) (float64, bool) {
	s = normalizeAnswerText(s)
	if s == "" {
		return 0, false
	}
	if i := strings.Index(s, "/"); i > 0 && !strings.Contains(s[:i], "/") {
		a, e1 := strconv.ParseFloat(strings.TrimSpace(s[:i]), 64)
		b, e2 := strconv.ParseFloat(strings.TrimSpace(s[i+1:]), 64)
		if e1 == nil && e2 == nil && b != 0 {
			return a / b, true
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

func singleAnswerCorrect(q store.ExamQuestion, std, stu string) bool {
	typ := strings.ToLower(strings.TrimSpace(q.Type))
	switch typ {
	case "choice":
		a, b := normalizeChoiceText(std), normalizeChoiceText(stu)
		return a != "" && a == b
	case "judgment", "truefalse", "true_false", "tf":
		a, b := normalizeJudgment(std), normalizeJudgment(stu)
		return a != "" && a == b
	}
	a, b := normalizeAnswerText(std), normalizeAnswerText(stu)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if fa, ok1 := parseSimpleNumber(a); ok1 {
		if fb, ok2 := parseSimpleNumber(b); ok2 && math.Abs(fa-fb) < 1e-6 {
			return true
		}
	}
	return false
}

// scoreObjectiveAnswer 只用标准答案与学生作答原文判分，不依赖模型打分。
// 支持多空填空（| 分隔或 (1)(2) 编号）与多小题选择题分别计分。
func scoreObjectiveAnswer(q store.ExamQuestion, studentAnswer string) (score float64, reason string, ok bool) {
	std := strings.TrimSpace(q.Answer)
	stu := strings.TrimSpace(studentAnswer)
	if std == "" {
		return 0, "", false
	}
	typ := strings.ToLower(strings.TrimSpace(q.Type))
	if stu == "" {
		return 0, "未识别到学生作答，按 0 分计；如学生实际作答请手动改分。", true
	}
	// 多个小题：编号形式 (1)(2) 或 1. 2.
	stdSubs := parseNumberedSubAnswers(std)
	if len(stdSubs) == 0 && typ == "fill" {
		stdSubs = parseNumberedSubAnswers(stu)
		if len(stdSubs) > 0 {
			stdSubs = nil
		}
	}
	if len(stdSubs) >= 2 {
		stuSubs := parseNumberedSubAnswers(stu)
		if len(stuSubs) > 0 {
			keys := make([]int, 0, len(stdSubs))
			for k := range stdSubs {
				keys = append(keys, k)
			}
			sort.Ints(keys)
			matched := 0
			wrong := []string{}
			for _, k := range keys {
				sq := q
				if typ == "choice" {
					sq.Type = "choice"
				}
				if singleAnswerCorrect(sq, stdSubs[k], stuSubs[k]) {
					matched++
				} else {
					got := strings.TrimSpace(stuSubs[k])
					if got == "" {
						got = "未作答"
					}
					wrong = append(wrong, "("+strconv.Itoa(k)+") 答 "+got+"，应为 "+stdSubs[k])
				}
			}
			score = math.Round(q.MaxScore*float64(matched)/float64(len(keys))*100) / 100
			if matched == len(keys) {
				return score, "按标准答案规则判分：全部 " + strconv.Itoa(len(keys)) + " 个作答正确。", true
			}
			return score, "按标准答案规则判分：共 " + strconv.Itoa(len(keys)) + " 项，答对 " + strconv.Itoa(matched) + " 项；" + strings.Join(wrong, "；") + "。", true
		}
	}
	// 多空填空：| 或换行分隔。
	if typ == "fill" {
		sep := ""
		if strings.Contains(std, "|") {
			sep = "|"
		} else if strings.Contains(std, "｜") {
			sep = "｜"
		}
		if sep != "" {
			stdParts := strings.Split(std, sep)
			stuParts := strings.Split(stu, sep)
			if len(stdParts) == len(stuParts) && len(stdParts) > 1 {
				matched := 0
				wrong := []string{}
				for i := range stdParts {
					if singleAnswerCorrect(q, stdParts[i], stuParts[i]) {
						matched++
					} else {
						wrong = append(wrong, "第"+strconv.Itoa(i+1)+"空答 "+strings.TrimSpace(stuParts[i])+"，应为 "+strings.TrimSpace(stdParts[i]))
					}
				}
				score = math.Round(q.MaxScore*float64(matched)/float64(len(stdParts))*100) / 100
				if matched == len(stdParts) {
					return score, "按标准答案规则判分：全部 " + strconv.Itoa(len(stdParts)) + " 个空正确。", true
				}
				return score, "按标准答案规则判分：共 " + strconv.Itoa(len(stdParts)) + " 空，答对 " + strconv.Itoa(matched) + " 空；" + strings.Join(wrong, "；") + "。", true
			}
		}
	}
	if singleAnswerCorrect(q, std, stu) {
		return q.MaxScore, "按标准答案规则判分：作答「" + truncRunes(stu, 40) + "」与标准答案一致。", true
	}
	return 0, "按标准答案规则判分：学生作答「" + truncRunes(stu, 40) + "」与标准答案「" + truncRunes(std, 40) + "」不一致。", true
}

func normalizePresetScore(score, max float64, preset string) float64 {
	if normalizeExamPreset(preset) != "right_wrong" {
		return math.Round(score*100) / 100
	}
	half := max / 2
	best := 0.0
	if math.Abs(score-half) < math.Abs(score-best) && math.Abs(score-half) <= math.Abs(score-max) {
		best = half
	} else if math.Abs(score-max) <= math.Abs(score-best) {
		best = max
	}
	return math.Round(best*100) / 100
}

// ---------- 低置信度二次复核 ----------

func buildExamRecheckMessages(b store.ExamBatch, res *store.ExamResult, questionIDs []string) []map[string]any {
	qmap := map[string]store.ExamQuestion{}
	for _, q := range b.Questions {
		qmap[q.ID] = q
	}
	lines := []string{}
	for _, it := range res.Items {
		if !containsString(questionIDs, it.QuestionID) {
			continue
		}
		q := qmap[it.QuestionID]
		lines = append(lines, "题目ID："+it.QuestionID+"，题号："+it.No+"，满分："+trimNum(q.MaxScore)+"\n标准答案："+q.Answer+"\n评分细则："+q.Rubric+"\n学生作答："+firstNonEmpty(it.StudentAnswer, it.Evidence, "（原卷中查看）")+"\n第一次评分："+trimNum(it.Score)+" 分，理由："+it.Reason)
	}
	system := `你是阅卷质量复核员。请独立复核下面这些有疑问的题目，重新给出分数与简短理由。
只输出 JSON：{"items":[{"question_id":"题目ID","score":数字,"reason":"简短理由","confidence":0到1}]}
分数必须在 0 到满分之间；不要因为第一次评分而盲从，确实一致就维持原分。`
	user := "请复核以下题目：\n\n" + strings.Join(lines, "\n\n")
	return []map[string]any{{"role": "system", "content": system}, {"role": "user", "content": user}}
}

func (a *API) recheckLowConfidenceItems(u store.User, b store.ExamBatch, p *store.ExamPaper, res *store.ExamResult) {
	ids := []string{}
	for _, it := range res.Items {
		if it.Confidence < 0.6 && !strings.Contains(it.Flag, "不一致") {
			ids = append(ids, it.QuestionID)
		}
	}
	if len(ids) == 0 || len(ids) > 6 {
		return
	}
	content, err := a.examSimpleModelCall(u, msgSystemOf(buildExamRecheckMessages(b, res, ids)), msgUserOf(buildExamRecheckMessages(b, res, ids)), "exam-recheck")
	if err != nil {
		return
	}
	var raw struct {
		Items []struct {
			QuestionID string          `json:"question_id"`
			Score      json.RawMessage `json:"score"`
			Reason     string          `json:"reason"`
			Confidence json.RawMessage `json:"confidence"`
		} `json:"items"`
	}
	if json.Unmarshal([]byte(extractJSONObject(content)), &raw) != nil {
		return
	}
	qmap := map[string]store.ExamQuestion{}
	for _, q := range b.Questions {
		qmap[q.ID] = q
	}
	byID := map[string]int{}
	for i, it := range res.Items {
		byID[it.QuestionID] = i
	}
	diffAny := false
	for _, r := range raw.Items {
		idx, ok := byID[strings.TrimSpace(r.QuestionID)]
		if !ok {
			continue
		}
		sc, _ := parseFlexFloat(r.Score)
		q := qmap[res.Items[idx].QuestionID]
		sc = math.Max(0, math.Min(q.MaxScore, sc))
		conf, cok := parseFlexFloat(r.Confidence)
		conf = normConfidence(conf, cok)
		old := res.Items[idx].Score
		if math.Abs(sc-old) >= 0.5 {
			diffAny = true
			res.Items[idx].Flag = "二次复核分差：" + trimNum(old) + " → " + trimNum(sc) + "，请人工确认"
			res.Flags = appendUnique(res.Flags, "第 "+res.Items[idx].No+" 题两次评分不一致，请人工确认")
			res.Items[idx].Confidence = math.Min(res.Items[idx].Confidence, 0.55)
		} else {
			res.Items[idx].Confidence = math.Min(1, math.Max(res.Items[idx].Confidence, conf))
			res.Items[idx].Flag = ""
		}
		if strings.TrimSpace(r.Reason) != "" && math.Abs(sc-old) < 0.5 {
			// 维持原分时保留第一次更详细的理由。
		}
	}
	res.DoubleChecked = true
	if diffAny {
		res.Confidence = 0.5
	}
}

func msgSystemOf(msgs []map[string]any) string {
	if len(msgs) > 0 {
		if s, ok := msgs[0]["content"].(string); ok {
			return s
		}
	}
	return ""
}
func msgUserOf(msgs []map[string]any) string {
	if len(msgs) > 1 {
		if s, ok := msgs[1]["content"].(string); ok {
			return s
		}
	}
	return ""
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func appendUnique(list []string, v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return list
	}
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// recomputeExamPaperTotals 统一计算原分、调分、总分、平均置信度与等级。
func (a *API) recomputeExamPaperTotals(b store.ExamBatch, p *store.ExamPaper) {
	if p.Result == nil {
		return
	}
	var raw, conf float64
	for i := range p.Result.Items {
		raw += p.Result.Items[i].Score
		conf += p.Result.Items[i].Confidence
	}
	p.Result.RawScore = math.Round(raw*100) / 100
	p.Result.TotalScore = math.Round((raw+p.Result.AdjustScore)*100) / 100
	if p.Result.TotalScore < 0 {
		p.Result.TotalScore = 0
	}
	if p.Result.TotalScore > b.TotalScore && p.Result.AdjustScore <= 0 {
		// 不因限额误伤附加调分；保持自然总分。
	}
	if len(p.Result.Items) > 0 {
		p.Result.Confidence = math.Round(conf/float64(len(p.Result.Items))*1000) / 1000
	}
	if b.TotalScore > 0 {
		p.Result.Grade = examGradeLabelWithBands(b.Preset, p.Result.TotalScore/b.TotalScore*100, b.GradeBands)
	}
	p.TotalScore = p.Result.TotalScore
	p.Confidence = p.Result.Confidence
	if p.Result.SpecialStatus == "" {
		if p.Result.TotalScore >= 0 {
			// 保持原样
		}
	}
}

func isCountablePaper(p store.ExamPaper) bool {
	if p.Status != examStatusDone || p.Result == nil {
		return false
	}
	switch strings.TrimSpace(p.Result.SpecialStatus) {
	case "absent", "deferred", "invalid":
		return false
	}
	return true
}
