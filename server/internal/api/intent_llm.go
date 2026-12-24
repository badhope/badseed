package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"badseed.local/internal/router"
	"badseed.local/internal/store"
)

type llmIntentJSON struct {
	Normalized      string                 `json:"normalized"`
	WasIncomplete   bool                   `json:"was_incomplete"`
	CompletionNotes []string               `json:"completion_notes"`
	Clarity         string                 `json:"clarity"`
	ClarifyQuestion string                 `json:"clarify_question"`
	Primary         string                 `json:"primary"`
	Intents         []string               `json:"intents"`
	Subtasks        []router.IntentSubtask `json:"subtasks"`
	Needs           struct {
		Web       bool `json:"web"`
		Files     bool `json:"files"`
		Vision    bool `json:"vision"`
		Workspace bool `json:"workspace"`
		Reminder  bool `json:"reminder"`
	} `json:"needs"`
	ModelTier  string  `json:"model_tier"`
	Confidence float64 `json:"confidence"`
	IsFollowup bool    `json:"is_followup"`
}

var allowedIntentPrimary = map[string]bool{
	"chat": true, "search": true, "kb": true, "code": true, "write": true,
	"analyze": true, "translate": true, "reminder": true, "vision": true, "file": true,
}

const intentLLMPrompt = `你是 Badseed 的意图理解器。你的工作不是回答用户，而是先真正读懂并拆解用户的话。

对用户输入做三件事：
1）润色与合理补全：把口语、省略、指代补成一句清晰完整的需求（normalized）。
   - 只补「按照日常惯例显然可知」的内容，例如附带了文档时说「帮我总结一下」→ 补成「请阅读我附带的文档，总结主要内容」。
   - 绝不编造用户没表达的事实、数字、对象、偏好、格式要求。
   - 原文已经清楚时不要扩写，保持简短、保持原语言。
   - 关键对象或目标缺失、无法按惯例判断时，不要猜：clarity 设为 ambiguous，normalized 保持原意，并在 clarify_question 里用一句自然的话追问。
   - 可以合理按惯例补全时 clarity 设为 assumed，并在 completion_notes 里写明补了什么。
   - 缺的是用户个人的事实数据（如周报里的具体工作内容、简历里的经历）时，不要编造，也不要动辄追问：按惯例补成明确的任务并用占位符处理缺失事实。例如「帮我写个周报」→「请帮我写一份通用工作周报，包含本周完成事项、遇到的问题和下周计划；未提供的具体内容用占位符，不要编造我的真实经历」，clarity=assumed 并在 completion_notes 说明。
2）拆解意图：判断用户真正想完成什么；一句话里有多个独立要求时，在 subtasks 里逐一列出，不遗漏小要求。
3）判断需要什么能力：只在确实需要时把 needs 对应项设为 true。

如果附带了「历史对话」：
- 当前话可能是对上一轮的延续或修改，例如「继续」「再短一点」「换成英文」「第二个」「用上面那个」。必须结合历史把指代还原成完整、可独立执行的需求写进 normalized（明确说明继续/修改的是哪个对象、要改成什么），clarity 设为 clear，不要判成 ambiguous；同时把 is_followup 设为 true。
- 「继续」：normalized 写成「请继续完成你上一条回答中尚未完成的部分（具体说明是哪部分），不要重复已经说过的内容」；若上一条已经完整，则明确为顺着上文自然深入下一步。
- 如果当前话是全新的独立话题，忽略历史，不要把上一轮的要求硬塞进来，is_followup 设为 false。
- 历史只用于理解指代，不要把历史里已经回答过的内容当成新任务重复做。

只输出一个 JSON 对象，不要 Markdown 代码块、不要解释：
{
  "normalized": "润色补全后的完整需求",
  "was_incomplete": false,
  "completion_notes": ["补全了什么，没有就空数组"],
  "clarity": "clear|assumed|ambiguous",
  "clarify_question": "",
  "primary": "chat|search|kb|code|write|analyze|translate|reminder|vision|file",
  "intents": ["可多个"],
  "subtasks": [{"goal":"子目标","type":"search|kb|code|write|analyze|translate|reminder|vision|file|chat|other","needs":["web","files"]}],
  "needs": {"web": false, "files": false, "vision": false, "workspace": false, "reminder": false},
  "model_tier": "fast|smart|vision",
  "confidence": 0.0,
  "is_followup": false
}

判断惯例：
- 闲聊、打招呼、简单知识问答 → primary=chat, model_tier=fast，不要过度扩写。
- 代码、调试、写作、翻译、分析、规划、对比、长文 → model_tier=smart。
- 带图片或要求看图 → needs.vision=true，model_tier=vision；primary 按用户真正目的选（例如看图翻译→translate，看图总结→write，单纯认图→vision）。
- 询问天气、新闻、最新消息、实时价格、今天发生的事，或明确要求搜索 → primary=search, needs.web=true；用户明确说不用联网→needs.web=false。
- 询问用户自己的资料/文件/笔记/简历/之前上传的文档 → primary=kb, needs.files=true。
- 要求在工作区读写代码或项目文件 → needs.workspace=true。
- 要求提醒 → primary=reminder, needs.reminder=true。
- 用户话里有多个要求（例如「先查资料再写周报」）→ 拆成 subtasks，并同时设置需要的 needs。
- 只有关键信息缺失到无法合理补全时才 ambiguous；不要因为用户说得简短就动辄追问。`

// analyzeIntent 用大模型拆解用户意图、先润色补全，再决定模型档位与联网/资料能力；
// 大模型不可用或输出不合法时回落到规则引擎，保证主流程始终可用。
func (a *API) analyzeIntent(ctx context.Context, u store.User, text string, opt router.IntentOptions, hist []store.Message) router.IntentResult {
	text = strings.TrimSpace(text)
	base := router.ParseIntent(text, opt)
	if text == "" {
		return base
	}
	queryText := text
	if base.Command != "" {
		if base.Query == "" {
			return base // 空指令交给调用方提示用法
		}
		queryText = base.Query
	}

	m, own, merr := a.preferredBackgroundModel(u, "", false)
	if merr != nil {
		return base
	}
	var ctxInfo strings.Builder
	fmt.Fprintf(&ctxInfo, "附图片：%s；附文件：%s；", yesNo(opt.HasImages), yesNo(opt.HasFiles))
	switch {
	case opt.WebOn:
		ctxInfo.WriteString("联网：用户已手动开启；")
	case opt.WebExplicit:
		ctxInfo.WriteString("联网：用户已手动关闭（不要自动联网）；")
	default:
		ctxInfo.WriteString("联网：未手动设置，可按需要自动开启；")
	}
	switch {
	case opt.FilesOn:
		ctxInfo.WriteString("资料库：用户已手动开启；")
	case opt.FilesExplicit:
		ctxInfo.WriteString("资料库：用户已手动关闭（不要自动查资料）；")
	default:
		ctxInfo.WriteString("资料库：未手动设置，可按需要自动检索；")
	}
	if len(opt.FileNames) > 0 {
		fmt.Fprintf(&ctxInfo, "附带文件名：%s；", strings.Join(opt.FileNames, "、"))
	}
	if base.Command != "" {
		fmt.Fprintf(&ctxInfo, "用户使用了 /%s 快捷指令，强制意图=%s（请尊重，不要改成别的意图）；", base.Command, base.Primary)
	}
	if opt.Force != "" {
		fmt.Fprintf(&ctxInfo, "用户显式指定强制意图=%s（请尊重该意图，在此基础上润色与拆解）；", mapForceLabel(opt.Force))
	}
	histBlock := buildIntentHistory(hist)
	if histBlock == "" {
		histBlock = "（无，这是一段新对话）"
	}
	userMsg := "上下文：" + ctxInfo.String() + "\n历史对话（最近几轮）：\n" + histBlock + "\n用户原话：" + queryText
	msgs := []map[string]any{
		{"role": "system", "content": intentLLMPrompt},
		{"role": "user", "content": userMsg},
	}
	// 意图解析只是加速理解的辅助步骤，不能把首字延迟拖到十几秒：
	// 给 2.5 秒预算，模型来不及就立刻用规则结果开答，不阻塞用户看到回答。
	cctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	raw, _, _, err := a.completeForUser(cctx, m, own, msgs)
	if err != nil {
		log.Printf("[intent] 大模型意图解析失败，回退规则：%v", err)
		return base
	}
	var out llmIntentJSON
	if err := json.Unmarshal([]byte(extractJSONObject(raw)), &out); err != nil {
		log.Printf("[intent] 大模型返回不是合法 JSON，回退规则：%v", err)
		return base
	}
	norm := strings.TrimSpace(out.Normalized)
	if norm == "" {
		norm = strings.TrimSpace(queryText)
	}
	res := base
	res.Normalized = truncRunesPlain(norm, 800)
	res.WasIncomplete = out.WasIncomplete
	res.CompletionNotes = cleanStringList(out.CompletionNotes, 5, 100)
	res.Clarity = strings.ToLower(strings.TrimSpace(out.Clarity))
	if res.Clarity != "clear" && res.Clarity != "assumed" && res.Clarity != "ambiguous" {
		res.Clarity = "clear"
	}
	res.Subtasks = cleanSubtasks(out.Subtasks)
	res.IsFollowup = out.IsFollowup
	if len(hist) == 0 {
		res.IsFollowup = false
	}
	res.Source = "llm"
	res.Signals = append([]string{"大模型拆解"}, base.Signals...)
	if res.Command != "" {
		res.Source = "llm+explicit"
	} else if opt.Force != "" {
		res.Source = "llm+force"
	}

	forcedCmd := base.Command != "" || opt.Force != ""
	// 主意图：正常情况听大模型的；显式快捷指令 / Force 仍以用户指定为准。
	if !forcedCmd {
		p := strings.ToLower(strings.TrimSpace(out.Primary))
		if p == "file" {
			p = "kb"
		}
		if allowedIntentPrimary[p] {
			res.Primary = p
			res.Label = router.IntentLabel(p)
		}
	}
	// 澄清优先于普通意图：关键信息缺失时先问清楚，不盲目执行。
	if res.Clarity == "ambiguous" || strings.TrimSpace(out.ClarifyQuestion) != "" {
		res.Ambiguous = true
		res.Clarify = strings.TrimSpace(out.ClarifyQuestion)
		if res.Clarify == "" {
			res.Clarify = "我还不太确定你具体想处理的对象和目标，能再补充一句吗？"
		}
		if !forcedCmd {
			res.Primary = "clarify"
			res.Label = router.IntentLabel("clarify")
		}
	} else {
		res.Ambiguous = false
		res.Clarify = ""
		if res.Clarity == "" {
			res.Clarity = "clear"
		}
	}

	// 能力需求：结合用户手动开关与显式强制意图。
	needWeb, needFiles := out.Needs.Web, out.Needs.Files
	if opt.WebOn || base.Command == "web" || opt.Force == "search" || opt.Force == "web" {
		needWeb = true
	}
	if opt.FilesOn || base.Command == "kb" || opt.Force == "kb" || opt.Force == "files" {
		needFiles = true
	}
	if opt.WebExplicit && !opt.WebOn && base.Command != "web" && opt.Force != "search" && opt.Force != "web" {
		needWeb = false
	}
	if opt.FilesExplicit && !opt.FilesOn && base.Command != "kb" && opt.Force != "kb" && opt.Force != "files" {
		needFiles = false
	}
	if out.Needs.Reminder || base.Primary == "reminder" && !forcedCmd {
		if res.Primary == "chat" && out.Needs.Reminder {
			res.Primary = "reminder"
			res.Label = router.IntentLabel("reminder")
		}
	}
	res.NeedWeb = needWeb
	res.NeedFiles = needFiles
	res.AutoWeb = needWeb && !opt.WebOn && !forcedCmd
	res.AutoFiles = needFiles && !opt.FilesOn && !forcedCmd
	// 工作区执行：以意图理解模型的 needs.workspace 为准；模型漏判但用户明确提到工作区且带动作时保留规则判断。
	if forcedCmd || res.Ambiguous || opt.HasImages || opt.HasFiles {
		res.NeedWorkspace = false
	} else {
		res.NeedWorkspace = out.Needs.Workspace
		if !res.NeedWorkspace && base.NeedWorkspace && router.ExplicitWorkspaceMention(queryText) {
			res.NeedWorkspace = true
		}
	}

	// 如果大模型判断「聊天」，但规则明确识别到强实时/资料需求，以能力需求为准，避免漏掉自动检索。
	if !forcedCmd && res.Primary == "chat" {
		if needWeb {
			res.Primary, res.Label = "search", router.IntentLabel("search")
		} else if needFiles {
			res.Primary, res.Label = "kb", router.IntentLabel("kb")
		}
	}

	// 模型档位：带图必须是 vision；其余尊重大模型判断（非法值回退规则）。
	if opt.HasImages {
		res.Task = router.Vision
	} else if !forcedCmd {
		switch strings.ToLower(strings.TrimSpace(out.ModelTier)) {
		case "fast":
			res.Task = router.Fast
		case "smart":
			res.Task = router.Smart
		case "vision":
			res.Task = router.Smart
		default:
			// 保持 base.Task
		}
	}
	if res.Primary == "chat" && res.IsFollowup {
		// 承接上文的追问/续写有自己的语境，不强行换成写代码/写作档位；若上文本身是深度任务，大模型会在 model_tier 里给 smart。
	}
	if res.Primary == "code" || res.Primary == "write" || res.Primary == "analyze" || res.Primary == "translate" || res.Deep {
		if res.Task != router.Vision {
			res.Task = router.Smart
		}
	}
	if res.Deep && res.Task != router.Vision {
		res.Task = router.Smart
	}
	// 置信度
	if out.Confidence > 0 {
		c := out.Confidence
		if c > 1 {
			c /= 100
		}
		if c < 0.5 {
			c = 0.5
		}
		if c > 0.98 {
			c = 0.98
		}
		res.Confidence = c
	} else {
		res.Confidence = 0.85
	}
	if opt.HasImages && res.Task != router.Vision {
		res.Task = router.Vision
	}
	// Query 用于联网/资料检索：清除指令前缀后用润色后的需求（去掉客套词），若大模型润色为空则保留原 query。
	q := cleanSearchQuery(res.Normalized)
	if q == "" {
		q = base.Query
	}
	res.Query = truncRunesPlain(q, 200)
	// 保留显式快捷指令线索
	if base.Command != "" && res.Query == "" {
		res.Query = base.Query
	}
	return res
}

func yesNo(b bool) string {
	if b {
		return "是"
	}
	return "否"
}

func mapForceLabel(f string) string {
	switch strings.ToLower(strings.TrimSpace(f)) {
	case "search", "web":
		return "search（实时查询/联网）"
	case "kb", "files":
		return "kb（检索我的资料库）"
	case "code":
		return "code（编程开发）"
	case "write":
		return "write（写作创作）"
	case "translate":
		return "translate（翻译）"
	case "think":
		return "think（深度思考/分析）"
	}
	return f
}

func cleanStringList(in []string, maxN, maxRunes int) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		s = truncRunesPlain(s, maxRunes)
		out = append(out, s)
		if len(out) >= maxN {
			break
		}
	}
	return out
}

func cleanSubtasks(in []router.IntentSubtask) []router.IntentSubtask {
	out := make([]router.IntentSubtask, 0, len(in))
	for _, s := range in {
		goal := strings.TrimSpace(s.Goal)
		if goal == "" {
			continue
		}
		typ := strings.ToLower(strings.TrimSpace(s.Type))
		if typ == "" {
			typ = "other"
		}
		if typ == "file" {
			typ = "kb"
		}
		if !allowedIntentPrimary[typ] && typ != "other" {
			typ = "other"
		}
		var needs []string
		for _, n := range s.Needs {
			n = strings.ToLower(strings.TrimSpace(n))
			if n != "" {
				needs = append(needs, n)
			}
		}
		out = append(out, router.IntentSubtask{Goal: truncRunesPlain(goal, 120), Type: typ, Needs: needs})
		if len(out) >= 8 {
			break
		}
	}
	return out
}

// cleanSearchQuery 去掉润色文本里用于检索的客套话与句末标点，保留检索核心。
func cleanSearchQuery(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// 去掉行首常见客套/请求结构
	for _, p := range []string{"请帮我", "帮我", "请", "麻烦你", "麻烦", "可以帮我", "能不能帮我", "你能帮我", "我想知道", "我想了解", "请问", "查询一下", "查一下", "搜索一下", "搜一下"} {
		if strings.HasPrefix(s, p) && len([]rune(s)) > len([]rune(p))+1 {
			s = strings.TrimSpace(strings.TrimPrefix(s, p))
		}
	}
	if utf8.RuneCountInString(s) > 120 {
		s = string([]rune(s)[:120])
	}
	s = strings.Trim(s, "。.!！?？：: \t\r\n")
	if s == "" {
		return ""
	}
	return s
}

func truncRunesPlain(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

// buildIntentHistory 把最近几轮对话压成紧凑上下文，供意图理解还原「继续」「第二个」等指代。
// 只取最近 8 条、每条最多 280 字；过长历史取尾部保留最新语境。
func buildIntentHistory(hist []store.Message) string {
	if len(hist) == 0 {
		return ""
	}
	const maxMsgs = 8
	start := 0
	if len(hist) > maxMsgs {
		start = len(hist) - maxMsgs
	}
	var sb strings.Builder
	for _, m := range hist[start:] {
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
		c = strings.Join(strings.Fields(strings.ReplaceAll(c, "\n", " ")), " ")
		c = truncRunesPlain(c, 280)
		fmt.Fprintf(&sb, "%s：%s\n", role, c)
	}
	return strings.TrimSpace(sb.String())
}
