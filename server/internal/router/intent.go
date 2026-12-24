package router

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"
)

// IntentResult 是一次完整的意图识别结果：除了选模型（Task），还告诉调用方
// 用户到底想干什么（Primary）、是否需要自动联网 / 查资料、是否需要先澄清。
type IntentResult struct {
	Primary         string          `json:"primary"` // chat/search/kb/code/write/analyze/translate/reminder/vision/file/clarify
	Label           string          `json:"label"`
	Task            Task            `json:"task"`
	Confidence      float64         `json:"confidence"`
	Source          string          `json:"source"` // explicit/attachment/force/rule/llm
	Signals         []string        `json:"signals,omitempty"`
	NeedWeb         bool            `json:"need_web"`
	NeedFiles       bool            `json:"need_files"`
	AutoWeb         bool            `json:"auto_web"`
	AutoFiles       bool            `json:"auto_files"`
	NeedWorkspace   bool            `json:"need_workspace,omitempty"` // 需要读写工作区文件/运行命令，应交给工作区智能体执行
	Ambiguous       bool            `json:"ambiguous"`
	Clarify         string          `json:"clarify,omitempty"`
	Query           string          `json:"query"`
	Command         string          `json:"command,omitempty"`
	Deep            bool            `json:"deep,omitempty"`
	Normalized      string          `json:"normalized,omitempty"`       // 大模型润色/补全后的完整需求
	WasIncomplete   bool            `json:"was_incomplete,omitempty"`   // 原话是否不完整、被合理补全过
	CompletionNotes []string        `json:"completion_notes,omitempty"` // 补了什么，便于解释与审计
	Subtasks        []IntentSubtask `json:"subtasks,omitempty"`         // 拆解出的子任务
	Clarity         string          `json:"clarity,omitempty"`          // clear/assumed/ambiguous
	IsFollowup      bool            `json:"is_followup,omitempty"`      // 是否承接上一轮对话
}

// IntentSubtask 是用户一句话里拆出的一个具体目标。
type IntentSubtask struct {
	Goal  string   `json:"goal"`
	Type  string   `json:"type"`
	Needs []string `json:"needs,omitempty"`
}

// IntentOptions 是识别意图时可用的会话上下文。
type IntentOptions struct {
	HasImages     bool
	HasFiles      bool
	WebOn         bool
	FilesOn       bool
	WebExplicit   bool // 用户是否手动动过联网开关（动过且关闭时不再自动联网）
	FilesExplicit bool
	Force         string   // 前端快捷指令强制指定：search/kb/code/think/write/translate
	FileNames     []string // 本次附带文档的文件名，帮助理解「第二个文件」等指代
}

var (
	reURL        = regexp.MustCompile(`(?i)(https?://|www\.|\b[a-z0-9-]+\.(com|cn|net|org|io|top|dev|ai)\b)`)
	reSearchTime = regexp.MustCompile(`(今天|今日|现在|目前|最新|最近|实时)[^。！？!?\n]{0,16}(天气|气温|新闻|消息|热点|热搜|汇率|股价|股票|基金|油价|金价|币价|票价|价格|比分|赛程|赛果|结果|排名|政策|发布|更新|动态|进展|开奖|航班|火车)`)
	// 工作区执行意图的规则兜底：显式提到工作区/项目目录并带动作，或明确的文件操作。
	reWorkspacePlace = regexp.MustCompile(`(工作区|项目目录|当前目录|代码仓库|项目文件夹|项目根目录)`)
	reWorkspaceVerb  = regexp.MustCompile(`(创建|新建|生成|写入|写|保存|修改|编辑|改|删除|删|重命名|移动|复制|读取|读|打开|查看|运行|执行|测试|构建|编译|整理|修复|调试|debug|检查|分析|放入|放到|添加|加)`)
	reFileOpA        = regexp.MustCompile(`(创建|新建|写入|保存|修改|编辑|删除|重命名|移动|复制)[^。！？\n]{0,14}(文件|目录|文件夹|脚本|项目)`)
	reFileOpB        = regexp.MustCompile(`(文件|目录|文件夹|脚本)[^。！？\n]{0,10}(创建|新建|写入|保存|修改|编辑|删除|重命名|运行|执行|打开)`)
	reFilePath       = regexp.MustCompile(`(?i)\b[A-Za-z0-9_\-]+\.(txt|md|html|htm|css|js|ts|tsx|jsx|py|go|json|csv|yml|yaml|sh|vue|java|c|cpp|rs|sql)\b`)
	reHowToStart     = regexp.MustCompile(`^(如何|怎么|怎样|为什么|请问|能不能|可以怎么|什么是)`)
	reReminder       = regexp.MustCompile(`(提醒我|提醒一下|设个提醒|定个?闹钟|叫我起床|\d+\s*(分钟|小时|天)后.{0,12}(提醒|叫我))`)
	reVague          = regexp.MustCompile(`^(帮我|请|麻烦|可以|能不能|你)?\s*(看看|看下|弄一下|搞一下|处理一下|写一下|改一下|做一下|优化一下|整理一下|分析一下|弄个|搞个|写个|改个|做个|看看这个|看看它|这个|那个)[吧呢啊。.!！?？\s]*$`)
	rePronoun        = regexp.MustCompile(`(这个|那个|它|上面|刚才的|前面的)[^。！？!?\n]{0,4}(怎么|如何|帮我|一下|看看|处理|改|写|做)`)
	reCodeFence      = regexp.MustCompile("(?s)```")
	reHasLetter      = regexp.MustCompile(`[A-Za-z]`)
)

var intentLabels = map[string]string{
	"chat":      "日常对话",
	"search":    "实时查询",
	"kb":        "资料检索",
	"code":      "编程开发",
	"write":     "写作创作",
	"analyze":   "分析推理",
	"translate": "翻译",
	"reminder":  "设置提醒",
	"vision":    "看图理解",
	"file":      "文件处理",
	"clarify":   "需要补充信息",
}

var slashCommands = map[string]struct {
	command string
	force   string
}{
	"web": {"web", "search"}, "search": {"web", "search"}, "搜": {"web", "search"}, "搜索": {"web", "search"}, "联网": {"web", "search"},
	"kb": {"kb", "kb"}, "资料": {"kb", "kb"}, "查资料": {"kb", "kb"}, "文件": {"kb", "kb"},
	"code": {"code", "code"}, "编程": {"code", "code"}, "代码": {"code", "code"},
	"think": {"think", "think"}, "深想": {"think", "think"}, "深度": {"think", "think"},
	"write": {"write", "write"}, "写作": {"write", "write"},
	"translate": {"translate", "translate"}, "翻译": {"translate", "translate"},
}

func IntentLabel(primary string) string {
	if l, ok := intentLabels[primary]; ok {
		return l
	}
	return "日常对话"
}

// parseSlashCommand 解析行首内置指令：/web 今天天气、/kb 我的简历、/code 写接口 等。
func parseSlashCommand(text string) (cmd, force, rest string, ok bool) {
	s := strings.TrimSpace(text)
	if !strings.HasPrefix(s, "/") {
		return "", "", "", false
	}
	body := strings.TrimPrefix(s, "/")
	idx := strings.IndexAny(body, " \t\r\n")
	word, tail := body, ""
	if idx >= 0 {
		word = body[:idx]
		tail = strings.TrimSpace(body[idx+1:])
	}
	word = strings.ToLower(strings.TrimSpace(word))
	if sc, exists := slashCommands[word]; exists {
		return sc.command, sc.force, tail, true
	}
	return "", "", "", false
}

func cleanQuery(text string) string {
	q := strings.TrimSpace(text)
	if q == "" {
		return q
	}
	// 去掉行首口头语，让搜索词 / 资料检索更聚焦
	prefixes := []string{"麻烦你", "可不可以", "能不能", "你可以", "你能", "帮我", "请你", "麻烦", "请", "给我", "我想要", "我想"}
	changed := true
	for changed {
		changed = false
		for _, p := range prefixes {
			if strings.HasPrefix(q, p) && len([]rune(q)) > len([]rune(p)) {
				q = strings.TrimSpace(strings.TrimPrefix(q, p))
				changed = true
			}
		}
	}
	// 搜索型口头语只去掉动词，保留要查的对象；例如「查一下今天深圳天气」→「今天深圳天气」
	for _, p := range []string{"搜索一下", "查一下", "搜一下", "查一查", "搜一搜", "查找一下", "查询一下", "联网搜索", "上网搜一下", "上网搜索", "帮我搜索", "帮我查询", "帮我查", "帮我搜"} {
		if strings.HasPrefix(q, p) && len([]rune(q)) > len([]rune(p))+1 {
			q = strings.TrimSpace(strings.TrimPrefix(q, p))
			break
		}
	}
	q = strings.Trim(q, "：:，,。.！!？? \t")
	if q == "" {
		return strings.TrimSpace(text)
	}
	return q
}

// ParseIntent 高精度规则意图识别：零延迟、可解释、可单测；命中不清时返回 chat 而不是乱猜。
func ParseIntent(text string, opt IntentOptions) IntentResult {
	orig := strings.TrimSpace(text)
	res := IntentResult{
		Primary:    "chat",
		Label:      "日常对话",
		Task:       Fast,
		Confidence: 0.5,
		Source:     "rule",
		Query:      cleanQuery(orig),
	}
	score := map[string]float64{}
	why := map[string][]string{}
	add := func(kind string, w float64, signal string) {
		score[kind] += w
		if signal != "" {
			for _, s := range why[kind] {
				if s == signal {
					return
				}
			}
			why[kind] = append(why[kind], signal)
		}
	}

	// 1) 行首内置指令，优先级最高
	body := orig
	if cmd, force, rest, ok := parseSlashCommand(orig); ok {
		res.Command = cmd
		res.Source = "explicit"
		res.Confidence = 0.98
		if rest == "" {
			res.Primary = mapForceIntent(force)
			res.Label = IntentLabel(res.Primary)
			res.Task = Smart
			res.Deep = cmd == "think"
			res.Ambiguous = true
			res.Clarify = "在 /" + cmd + " 后面补上具体问题或任务吧。"
			res.Query = ""
			return res
		}
		body = rest
		res.Query = cleanQuery(rest)
		add(mapForceIntent(force), 100, "指令 /"+cmd)
		if cmd == "think" {
			res.Deep = true
		}
	}
	// 2) 前端快捷入口强制指定的意图
	if opt.Force != "" {
		f := strings.ToLower(strings.TrimSpace(opt.Force))
		switch f {
		case "search", "web":
			add("search", 95, "显式指定联网")
			res.Source = "explicit"
			res.Confidence = 0.96
		case "kb", "files":
			add("kb", 95, "显式指定资料库")
			res.Source = "explicit"
			res.Confidence = 0.96
		case "code":
			add("code", 95, "显式指定代码任务")
			res.Source = "explicit"
			res.Confidence = 0.96
		case "write":
			add("write", 95, "显式指定写作")
			res.Source = "explicit"
			res.Confidence = 0.96
		case "translate":
			add("translate", 95, "显式指定翻译")
			res.Source = "explicit"
			res.Confidence = 0.96
		case "think":
			res.Deep = true
			add("analyze", 90, "显式指定深度思考")
			res.Source = "explicit"
			res.Confidence = 0.95
		}
	}
	if body == "" {
		body = orig
	}
	low := strings.ToLower(body)
	runes := utf8.RuneCountInString(body)

	// 3) 附件上下文
	if opt.HasImages {
		add("vision", 6.0, "附带图片")
	}
	if opt.HasFiles {
		add("file", 5.0, "附带文件")
	}

	// 4) 联网 / 实时信息信号
	// 搜索动词只取命中里最强的一条，避免「帮我查一下」同时命中「帮我查一下/帮我查/查一下」被重复计分。
	searchVerbs := []struct {
		kw string
		w  float64
	}{
		{"联网", 4.0}, {"上网搜", 3.8}, {"搜索引擎", 3.6}, {"搜索一下", 3.2}, {"搜一下", 3.2},
		{"帮我搜", 3.2}, {"帮我查一下", 3.0}, {"帮我查", 3.0}, {"查询一下", 2.8}, {"查一下", 2.6}, {"查一查", 2.6},
	}
	bestVerb, bestVerbW := "", 0.0
	for _, s := range searchVerbs {
		if strings.Contains(low, s.kw) && s.w > bestVerbW {
			bestVerb, bestVerbW = s.kw, s.w
		}
	}
	if bestVerbW > 0 {
		add("search", bestVerbW, "命中「"+bestVerb+"」")
	}
	// 时效词各自累加
	for _, s := range []struct {
		kw string
		w  float64
	}{{"最新", 3.0}, {"实时", 3.0}, {"热搜", 3.2}, {"新闻", 2.6}, {"今日热点", 3.2}} {
		if strings.Contains(low, s.kw) {
			add("search", s.w, "命中「"+s.kw+"」")
		}
	}
	if reSearchTime.MatchString(body) {
		add("search", 3.4, "时间敏感问题")
	}
	if reURL.MatchString(body) {
		add("search", 2.8, "包含网址")
	}
	if strings.HasSuffix(strings.TrimSpace(body), "？") || strings.HasSuffix(strings.TrimSpace(body), "?") {
		for _, kw := range []string{"多少钱", "价格", "汇率", "股价", "天气", "比分", "赛程", "航班", "火车票", "机票"} {
			if strings.Contains(low, kw) {
				add("search", 2.6, "询问实时「"+kw+"」")
				break
			}
		}
	}

	// 5) 我的资料 / 资料库
	kbStrong := []string{"我的资料", "我的文件", "我的文档", "我的笔记", "资料库", "我的简历", "我的论文", "我的合同", "我的报告", "我的记录", "我的表格"}
	for _, kw := range kbStrong {
		if strings.Contains(low, kw) {
			add("kb", 4.2, "命中「"+kw+"」")
		}
	}
	for _, kw := range []string{"之前上传", "上次上传", "我上传的", "我保存的", "我写过的", "我发给你的", "里面写了什么", "文档里", "文件里", "笔记里", "简历里", "论文里", "合同里"} {
		if strings.Contains(low, kw) {
			add("kb", 3.4, "命中「"+kw+"」")
		}
	}
	if strings.Contains(low, "根据我的") || strings.Contains(low, "查一下我的") {
		add("kb", 3.2, "指向个人资料")
	}

	// 6) 提醒
	if reReminder.MatchString(body) {
		add("reminder", 5.0, "提醒句式")
	}

	// 7) 代码 / 工程
	codeStrong := []string{"代码", "编程", "函数", "脚本", "接口", "报错", "异常栈", "debug", "编译", "部署", "单元测试", "重构", "正则表达式", "数据库查询", "sql", "api 文档", "api文档"}
	codeHits := 0
	for _, kw := range codeStrong {
		if strings.Contains(low, kw) {
			add("code", 3.0, "命中「"+kw+"」")
			codeHits++
		}
	}
	codeWeak := []string{"bug", "git", "docker", "python", "golang", "typescript", "javascript", "java", "react", "vue", "css", "html", "json", "linux", "nginx", "redis", "mysql", "算法", "组件", "前端", "后端", "爬虫", "自动化脚本"}
	for _, kw := range codeWeak {
		if strings.Contains(low, kw) {
			add("code", 2.0, "命中「"+kw+"」")
			codeHits++
		}
	}
	if reCodeFence.MatchString(body) {
		add("code", 3.2, "包含代码块")
	}
	if codeHits >= 2 {
		add("code", 1.5, "多个工程特征")
	}

	// 8) 翻译
	for _, kw := range []string{"翻译", "译为", "translate", "翻成", "用英文怎么说", "用中文怎么说"} {
		if strings.Contains(low, kw) {
			add("translate", 4.0, "命中「"+kw+"」")
		}
	}

	// 9) 写作
	writeSignals := []string{"写一篇", "写个", "写一份", "文案", "润色", "改写", "扩写", "缩写", "总结", "摘要", "纪要", "邮件", "报告", "演讲稿", "朋友圈", "小红书", "公众号", "标题", "大纲", "提纲", "周报", "日报", "ppt", "述职"}
	for _, kw := range writeSignals {
		if strings.Contains(low, kw) {
			add("write", 2.2, "命中「"+kw+"」")
		}
	}
	// 泛「写」只在不是代码任务时算写作，避免把「写一个 Python 脚本」误判为写作
	if strings.Contains(low, "写") && codeHits == 0 && !strings.Contains(low, "翻译") {
		add("write", 0.9, "写作动词")
	}

	// 10) 分析 / 推理
	for _, kw := range []string{"分析", "对比", "比较", "为什么", "推理", "证明", "计算", "数学题", "解题", "评估", "优缺点", "可行性", "方案", "规划", "路线图", "数据表", "怎么选", "选哪个"} {
		if strings.Contains(low, kw) {
			add("analyze", 1.8, "命中「"+kw+"」")
		}
	}

	// 选择主意图：显式/附件优先，再到得分高者；chat 为默认兜底。
	priorities := []string{"search", "kb", "reminder", "translate", "code", "write", "analyze", "vision", "file"}
	best, bestScore := "", 0.0
	for _, k := range priorities {
		if score[k] > bestScore {
			best, bestScore = k, score[k]
		}
	}
	if opt.Force != "" {
		if fk := mapForceIntent(strings.ToLower(strings.TrimSpace(opt.Force))); score[fk] > 0 {
			best = fk
			bestScore = score[fk]
		}
	}
	if res.Source == "explicit" {
		// 指令已在 score 中给到 100，仍以最高分为准
	}
	if best != "" && bestScore >= 0.9 {
		res.Primary = best
		res.Label = IntentLabel(best)
		res.Signals = why[best]
		res.Confidence = clampConfidence(0.55 + bestScore*0.09)
		if res.Source == "" || res.Source == "rule" {
			if bestScore >= 3.0 {
				res.Source = "rule"
			}
		}
	} else if opt.HasImages {
		res.Primary = "vision"
		res.Label = IntentLabel("vision")
		res.Signals = why["vision"]
		res.Confidence = 0.9
		res.Source = "attachment"
	} else if opt.HasFiles {
		res.Primary = "file"
		res.Label = IntentLabel("file")
		res.Signals = why["file"]
		res.Confidence = 0.88
		res.Source = "attachment"
	}
	if res.Primary == "file" {
		// 带文件提问通常要读文档，归到资料检索并自动走文件上下文
		res.Primary = "kb"
		res.Label = IntentLabel("kb")
		res.Signals = append(res.Signals, "附带文件")
		res.Confidence = 0.88
	}
	// 图片优先级高于普通文本意图，但低于显式 slash 指令
	if opt.HasImages && res.Source != "explicit" {
		res.Primary = "vision"
		res.Label = IntentLabel("vision")
		res.Signals = appendUnique(res.Signals, "附带图片")
		res.Confidence = 0.94
	}

	// 联网 / 资料自动触发策略：高置信且用户没有手动关闭、也不是显式指令时才标为「自动」。
	explicitCmd := res.Command != "" || opt.Force != ""
	primarySearch := res.Primary == "search" || score["search"] >= 2.6 && bestScore > 0 && res.Primary != "kb"
	if res.Command == "web" || opt.Force == "search" || opt.Force == "web" {
		primarySearch = true
	}
	kbIntent := res.Primary == "kb" || res.Command == "kb" || opt.Force == "kb" || opt.Force == "files"
	res.AutoWeb = primarySearch && !explicitCmd && bestScore >= 2.6 && !opt.WebExplicit
	res.AutoFiles = kbIntent && !explicitCmd && !opt.FilesExplicit
	res.NeedWeb = opt.WebOn || res.AutoWeb || res.Command == "web" || opt.Force == "search" || opt.Force == "web"
	res.NeedFiles = opt.FilesOn || res.AutoFiles || res.Command == "kb" || opt.Force == "kb" || opt.Force == "files"
	if opt.WebExplicit && !opt.WebOn && res.Command != "web" && opt.Force != "search" && opt.Force != "web" {
		res.NeedWeb = false
		res.AutoWeb = false
	}
	if opt.FilesExplicit && !opt.FilesOn && res.Command != "kb" && opt.Force != "kb" && opt.Force != "files" {
		res.NeedFiles = false
		res.AutoFiles = false
	}

	// 工作区执行：显式指令与带附件场景不自动转交，由调用方或用户开关决定。
	if res.Source != "explicit" && !opt.HasImages && !opt.HasFiles {
		res.NeedWorkspace = LooksLikeWorkspaceTask(body)
	}

	// 模糊指代：短句且没有附件/上下文时先澄清，不乱执行
	hasAttachment := opt.HasImages || opt.HasFiles
	if res.Source != "explicit" && !hasAttachment && (reVague.MatchString(strings.TrimSpace(body)) || (rePronoun.MatchString(body) && runes <= 22)) {
		res.Ambiguous = true
		res.Clarify = "你具体想处理什么对象、希望得到什么结果？可以补充文件、截图，或把需求再说完整一点。"
		if res.Primary == "chat" {
			res.Primary = "clarify"
			res.Label = IntentLabel("clarify")
			res.Confidence = 0.66
			res.Source = "rule"
			res.Signals = append(res.Signals, "指代不明确")
		}
	}
	if res.Query == "" {
		res.Query = cleanQuery(body)
	}

	// 模型任务路由：图片→vision；代码/写作/翻译/分析/深度/长文→smart；其余 fast
	if res.Task != Vision {
		if opt.HasImages && res.Source != "explicit" {
			res.Task = Vision
		} else if res.Deep || res.Primary == "code" || res.Primary == "write" || res.Primary == "translate" || res.Primary == "analyze" || opt.HasFiles || runes > 220 {
			res.Task = Smart
		} else {
			res.Task = Fast
		}
	}
	return res
}

func mapForceIntent(f string) string {
	switch f {
	case "search", "web":
		return "search"
	case "kb", "files":
		return "kb"
	case "code":
		return "code"
	case "write":
		return "write"
	case "translate":
		return "translate"
	case "think":
		return "analyze"
	}
	return "chat"
}

func clampConfidence(v float64) float64 {
	if v > 0.98 {
		return 0.98
	}
	if v < 0.55 {
		return 0.55
	}
	return v
}

func appendUnique(xs []string, s string) []string {
	for _, x := range xs {
		if x == s {
			return xs
		}
	}
	return append(xs, s)
}

// ClassifyIntent 统一入口：规则即时给出完整意图；配置了外部小模型分类器时，
// 仅在规则把复杂任务判成 Fast 时尝试升级为 Smart（失败自动忽略，不影响主流程）。
func (c *Classifier) ClassifyIntent(ctx context.Context, text string, opt IntentOptions) IntentResult {
	res := ParseIntent(text, opt)
	if res.Task == Fast && res.Primary != "search" && c.URL != "" {
		if t, ok := c.askModel(ctx, text); ok && t == Smart {
			res.Task = Smart
			res.Signals = appendUnique(res.Signals, "模型分类器升级为深度任务")
			res.Confidence = minFloat(res.Confidence+0.03, 0.97)
		}
	}
	return res
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// ExplicitWorkspaceMention 判断用户是否明确提到工作区/项目目录等执行位置。
func ExplicitWorkspaceMention(text string) bool {
	return reWorkspacePlace.MatchString(text)
}

// LooksLikeWorkspaceTask 是规则层判断：是否明确要对工作区文件/目录做操作。
func LooksLikeWorkspaceTask(text string) bool {
	trimmed := strings.TrimSpace(text)
	// 以“如何/怎么”等开头的提问通常是在问方法，不自动切到工作区执行。
	if reHowToStart.MatchString(trimmed) {
		return false
	}
	if ExplicitWorkspaceMention(text) && reWorkspaceVerb.MatchString(text) {
		return true
	}
	if reFilePath.MatchString(text) && reWorkspaceVerb.MatchString(text) {
		return true
	}
	return reFileOpA.MatchString(text) || reFileOpB.MatchString(text)
}
