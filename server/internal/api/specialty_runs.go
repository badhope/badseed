package api

import (
	"net/http"
	"strings"

	"badseed.local/internal/store"
)

var checkupCategoryLabels = map[string]string{
	"deps":    "依赖健康与版本风险",
	"tests":   "测试覆盖与可运行性",
	"build":   "构建与启动脚本",
	"config":  "配置与密钥管理",
	"quality": "代码结构与明显工程风险",
}

var checkupCategoryOrder = []string{"deps", "tests", "build", "config", "quality"}

var researchDepthLabels = map[string]string{
	"quick":    "快速（5 分钟内，重点看 3-5 个可靠来源）",
	"standard": "标准（多源交叉核验，8-12 个来源）",
	"deep":     "深入（尽量覆盖正反观点与最新进展，15 个来源以上）",
}

type specialtyRunInput struct {
	Categories []string `json:"categories"`
	Focus      string   `json:"focus"`
	Topic      string   `json:"topic"`
	Depth      string   `json:"depth"`
}

func specialtyKindValid(kind string) bool {
	return kind == "project-checkup" || kind == "material-research"
}

// buildSpecialtyRunPrompt 根据专项类型把结构化输入拼成可执行、边界清晰的智能体任务说明。
func buildSpecialtyRunPrompt(kind string, in specialtyRunInput) (title, prompt string, errText string) {
	focus := strings.TrimSpace(in.Focus)
	if len([]rune(focus)) > 1000 {
		return "", "", "补充关注内容请控制在 1000 字以内"
	}
	switch kind {
	case "project-checkup":
		allowed := map[string]string{}
		for _, k := range checkupCategoryOrder {
			allowed[k] = checkupCategoryLabels[k]
		}
		names := []string{}
		for _, k := range in.Categories {
			if label, ok := allowed[k]; ok {
				names = append(names, label)
				delete(allowed, k)
			}
		}
		if len(names) == 0 {
			for _, k := range checkupCategoryOrder {
				names = append(names, checkupCategoryLabels[k])
			}
		}
		if focus == "" {
			focus = "无特别补充，按所选检查项全面检查"
		}
		prompt = "请对我的工作区做一次项目体检。这是一次只读分析任务：不要修改业务代码，只在工作区生成或更新 checkup-report.md。\n" +
			"检查项：" + strings.Join(names, "、") + "\n" +
			"补充关注：" + focus + "\n" +
			"要求：\n" +
			"1. 先用 repomap 了解项目结构、技术栈与关键文件，再读取 README、AGENTS.md、依赖与构建配置（如 package.json / go.mod / pyproject.toml 等）。\n" +
			"2. 用 diagnose 和项目已有的测试 / 构建命令做只读检查；命令要安全，不修改业务代码、不写入外部系统、不安装全局依赖。如果缺少依赖或无法运行，要如实说明原因。\n" +
			"3. 按检查项逐条给出结论与证据（文件路径、配置片段或命令输出要点），区分已经证实的问题和推测。\n" +
			"4. 把报告写入工作区 checkup-report.md：先写总体结论与健康度评分（0-100），再按 P0 / P1 / P2 列出问题，每条包含：问题与证据、影响、可执行的修复建议、修复后的验证方法。\n" +
			"5. 最后用简洁中文总结最重要的 3-5 个发现，并告诉用户报告文件路径。"
		title = "项目体检"
		return title, prompt, ""
	case "material-research":
		topic := strings.TrimSpace(in.Topic)
		if topic == "" {
			return "", "", "请填写要调研的主题"
		}
		if len([]rune(topic)) > 240 {
			return "", "", "调研主题请控制在 240 字以内"
		}
		depth := strings.TrimSpace(in.Depth)
		if _, ok := researchDepthLabels[depth]; !ok {
			depth = "standard"
		}
		if focus == "" {
			focus = "无特别补充"
		}
		prompt = "请帮我完成一份资料调研备忘。\n" +
			"调研主题：" + topic + "\n" +
			"调研深度：" + researchDepthLabels[depth] + "\n" +
			"补充关注：" + focus + "\n" +
			"要求：\n" +
			"1. 先把主题拆成 3-5 个可检索的子问题。\n" +
			"2. 使用 websearch 多轮检索，并用 webfetch 读取关键来源正文；交叉核验关键事实、数字与时间，记录来源标题、URL 和发布日期（如果页面标明）。\n" +
			"3. 明确区分已证实的事实、存在分歧的观点、仍待验证的推测；来源不足或互相矛盾时要直接指出。\n" +
			"4. 在工作区写入 research-report.md：包含结论摘要、分问题论述（每个关键事实附来源链接）、证据清单、分歧点与下一步建议。\n" +
			"5. 回复中用简洁中文给出核心结论与报告文件路径，不要编造来源或链接。"
		title = "资料调研 · " + truncRunes(topic, 16)
		return title, prompt, ""
	}
	return "", "", "未知的专项类型"
}

// handleSpecialtyRunsList 列出一个专项插件创建的任务历史。
func (a *API) handleSpecialtyRunsList(w http.ResponseWriter, r *http.Request, u store.User) {
	kind := strings.TrimSpace(r.PathValue("kind"))
	if !specialtyKindValid(kind) {
		writeErr(w, 404, "未知专项")
		return
	}
	tasks, err := a.st.ListAgentTasksBySpecialty(u.ID, kind, 30, false)
	if err != nil {
		writeErr(w, 500, "读取专项记录失败")
		return
	}
	out := make([]map[string]any, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, a.agentTaskMap(u, t))
	}
	writeJSON(w, 200, map[string]any{"runs": out})
}

// handleSpecialtyRunCreate 用结构化输入创建一次专项运行，底层复用工作区智能体的任务队列、工具、计费与历史。
func (a *API) handleSpecialtyRunCreate(w http.ResponseWriter, r *http.Request, u store.User) {
	kind := strings.TrimSpace(r.PathValue("kind"))
	if !specialtyKindValid(kind) {
		writeErr(w, 404, "未知专项")
		return
	}
	var in specialtyRunInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	title, prompt, errText := buildSpecialtyRunPrompt(kind, in)
	if errText != "" {
		writeErr(w, 400, errText)
		return
	}
	a.startSpecialtyAgentTask(w, r, u, title, prompt, kind)
}
