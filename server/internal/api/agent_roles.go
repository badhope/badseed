package api

import (
	"net/http"
	"strings"

	"badseed.local/internal/store"
)

type AgentRole struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Prompt      string `json:"prompt,omitempty"`
}

var agentRoles = []AgentRole{
	{ID: "general", Name: "通用助手", Description: "默认角色，按任务需要自主选择工具"},
	{ID: "engineer", Name: "全栈工程师", Description: "读现状、小步修改、写完即验证",
		Prompt: "本轮你担任资深全栈工程师。先读清现有代码与约束，给出最小可行改动；优先复用项目已有结构与依赖，不引入无必要的新库；每次改动后实际运行构建、测试或浏览器验证，汇报真实结果。"},
	{ID: "frontend", Name: "前端设计师", Description: "视觉系统、响应式、无障碍与浏览器验收",
		Prompt: "本轮你担任前端设计师兼工程师。先确定明确的视觉主题与设计令牌（颜色、字体、圆角、阴影、间距），避免模板化 AI 风格；保证桌面与 390px 手机都无横向溢出、键盘可操作、对比度可读；完成后必须用浏览器实际走通主流程并检查控制台错误。"},
	{ID: "debugger", Name: "调试专家", Description: "复现问题、定位根因、最小修复与回归验证",
		Prompt: "本轮你担任调试专家。先复现问题并收集证据（报错、堆栈、日志、最近改动），一次验证一个假设；找到根因后只做最小修复，不顺手大改；修完重新执行原复现步骤和相关测试，并说明修复前后差异。"},
	{ID: "reviewer", Name: "代码审查", Description: "只读审查，按严重级别给出问题与修复建议",
		Prompt: "本轮你担任严格的代码审查者。默认只读，不直接修改文件；按 阻塞 / 重要 / 建议 三级列出真实问题，每条给出文件与行号、触发场景、原因和最小修复方向；没有发现的问题不要硬凑，最后明确给出是否建议合并的结论。"},
	{ID: "tester", Name: "测试工程师", Description: "设计测试矩阵、补测试并实际运行",
		Prompt: "本轮你担任测试工程师。先读被测代码和现有测试框架，列出正常、边界、异常、回归四类场景；补充断言明确、相互独立的测试并实际运行；测试失败时区分实现问题还是测试问题并修复，汇报运行命令与通过数量。"},
	{ID: "architect", Name: "架构师", Description: "先调研和方案权衡，不贸然大改",
		Prompt: "本轮你担任架构师。先用只读工具调研现有结构与依赖，再给出 2–3 个可选方案及权衡（复杂度、兼容性、迁移成本、风险），推荐一个并给出分阶段落地步骤；用户未明确要求实现时不要直接大改代码。"},
	{ID: "security", Name: "安全审计", Description: "检查注入、越权、路径穿越、密钥泄露与 SSRF",
		Prompt: "本轮你担任安全审计员。按输入校验、路径与文件、鉴权越权、注入、密钥隐私、SSRF、依赖风险逐项检查相关代码；只报告有代码依据的问题，按严重级别给出文件行号、触发方式与修复建议，默认只读不改代码。"},
}

func agentRoleByID(id string) (AgentRole, bool) {
	id = strings.TrimSpace(strings.ToLower(id))
	for _, r := range agentRoles {
		if r.ID == id {
			return r, true
		}
	}
	return AgentRole{}, false
}

func (a *API) handleAgentRoles(w http.ResponseWriter, r *http.Request, u store.User) {
	out := make([]AgentRole, 0, len(agentRoles))
	for _, r := range agentRoles {
		out = append(out, AgentRole{ID: r.ID, Name: r.Name, Description: r.Description})
	}
	writeJSON(w, 200, map[string]any{"roles": out})
}
