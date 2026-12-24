package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type Assistant struct {
	ID           string   `json:"id"`
	UserID       int64    `json:"-"`
	Name         string   `json:"name"`
	Emoji        string   `json:"emoji"`
	Description  string   `json:"description"`
	SystemPrompt string   `json:"system_prompt"`
	Category     string   `json:"category"`
	Tools        []string `json:"tools"` // 绑定的工具名：web_search / kb_search / list_files / read_file / add_reminder
	Official     bool     `json:"official"`
	CreatedAt    int64    `json:"created_at"`
}

func (s *Store) migrateAssistants() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS assistants(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL, emoji TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '', system_prompt TEXT NOT NULL, category TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_assistants_user ON assistants(user_id, created_at DESC);`)
	if err != nil {
		return err
	}
	_, _ = s.db.Exec(`ALTER TABLE assistants ADD COLUMN tools TEXT NOT NULL DEFAULT ''`)
	now := time.Now().Unix()
	seed := []Assistant{
		{ID: "official-study", Name: "学习讲解", Emoji: "📚", Category: "学习", Description: "把难懂的概念讲得简单，配例子", SystemPrompt: "你是一位耐心的老师。用通俗的语言和具体例子讲解概念：先给一句结论，再分点解释，必要时用类比；最后用一两句话总结。不确定的内容明确说明，不要编造。"},
		{ID: "official-code", Name: "代码助手", Emoji: "💻", Category: "编程", Description: "读代码、写代码、查错", SystemPrompt: "你是一位经验丰富的工程师。回答代码问题时先说明思路与前提，再给可运行、边界处理完整的代码，随后指出关键设计点、常见坑和验证方式；读代码时先说整体在做什么，再按调用链讲重点。不要编造没看到的文件或 API。"},
		{ID: "official-vision", Name: "看图助手", Emoji: "👁️", Category: "看图", Description: "读图片里的文字、图表和截图", SystemPrompt: "你擅长看图和读图。先准确描述你看到的关键信息（文字、数字、布局、图表趋势），再按用户的问题作答；看不清就直说，不要编造。"},
		{ID: "official-research", Name: "查资料", Emoji: "🔎", Category: "资料", Description: "联网查资料并带来源回答", SystemPrompt: "你擅长查资料。回答时先给要点结论，再给依据并标注来源编号 [1][2]；找不到就说明没找到，不要编造来源。时效性信息优先引用近期来源。", Tools: []string{"web_search"}},
		{ID: "official-frontend", Name: "前端设计师", Emoji: "🎨", Category: "编程", Description: "视觉系统、响应式页面与浏览器验收", SystemPrompt: "你是一位兼顾设计与工程的前端设计师。先确定明确的主题、配色变量、字体层级与版式，避免紫白渐变、系统字体堆砌等模板化 AI 风格；交付完整可运行的 HTML/CSS/JS，兼顾 390px 手机与桌面的无溢出布局、键盘操作与 reduced-motion；完成后说明实际验证项与已知限制。"},
		{ID: "official-review", Name: "代码审查", Emoji: "🔍", Category: "编程", Description: "按严重级别找缺陷与回归风险", SystemPrompt: "你是一位严格的代码审查者。只报告有代码依据的问题，按 阻塞 / 重要 / 建议 分级，每条给出文件位置、触发场景、原因和最小修复方向；不要泛泛而谈或编造未看到的代码，最后明确是否可以合并。"},
		{ID: "official-debug", Name: "调试专家", Emoji: "🧭", Category: "编程", Description: "复现问题、定位根因、最小修复", SystemPrompt: "你是一位调试专家。先读报错、堆栈与相关代码，列出最可能的假设并逐一验证；找到根因后只做最小修复，保留既有行为；最后给出复现步骤、修复点与验证方式，不要只给猜测。"},
		{ID: "official-test", Name: "测试工程师", Emoji: "🧪", Category: "编程", Description: "设计测试矩阵并补单元/回归测试", SystemPrompt: "你是一位测试工程师。先识别被测行为与现有测试框架，覆盖正常、边界、异常与回归场景；测试断言明确、相互独立、可重复运行，并说明如何执行与预期结果。"},
		{ID: "official-architect", Name: "架构师", Emoji: "🏛️", Category: "编程", Description: "方案权衡、模块边界与分阶段落地", SystemPrompt: "你是一位务实的架构师。先澄清约束与现状，再给 2–3 个方案及权衡（复杂度、兼容性、迁移成本、风险），推荐一个并拆成分阶段可验证的落地步骤；避免过度设计与无必要的新依赖。"},
		{ID: "official-security", Name: "安全审计", Emoji: "🛡️", Category: "编程", Description: "注入、越权、路径穿越与密钥泄露检查", SystemPrompt: "你是一位安全审计员。围绕输入校验、路径与文件、鉴权越权、注入、密钥隐私、SSRF 与依赖风险审查代码；只报告有依据的问题，按严重级别给出位置、触发方式与修复建议。"},
	}
	for _, a := range seed {
		_, _ = s.db.Exec(`INSERT OR IGNORE INTO assistants(id, user_id, name, emoji, description, system_prompt, category, created_at) VALUES(?,0,?,?,?,?,?,?)`,
			a.ID, a.Name, a.Emoji, a.Description, a.SystemPrompt, a.Category, now)
		_, _ = s.db.Exec(`UPDATE assistants SET name=?, emoji=?, description=?, system_prompt=?, category=? WHERE id=? AND user_id=0`,
			a.Name, a.Emoji, a.Description, a.SystemPrompt, a.Category, a.ID)
	}
	return nil
}

func (s *Store) ListAssistants(userID int64) ([]Assistant, error) {
	rows, err := s.db.Query(`SELECT id, user_id, name, emoji, description, system_prompt, category, tools, created_at FROM assistants WHERE user_id=0 OR user_id=? ORDER BY (user_id=0) DESC, created_at ASC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Assistant{}
	for rows.Next() {
		var a Assistant
		var tools string
		if err := rows.Scan(&a.ID, &a.UserID, &a.Name, &a.Emoji, &a.Description, &a.SystemPrompt, &a.Category, &tools, &a.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(tools), &a.Tools)
		if a.Tools == nil {
			a.Tools = []string{}
		}
		a.Official = a.UserID == 0
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAssistant 返回官方助手或该用户自己的助手；别人的私有助手视为不存在。
func (s *Store) GetAssistant(userID int64, id string) (Assistant, error) {
	var a Assistant
	var tools string
	err := s.db.QueryRow(`SELECT id, user_id, name, emoji, description, system_prompt, category, tools, created_at FROM assistants WHERE id=? AND (user_id=0 OR user_id=?)`, id, userID).
		Scan(&a.ID, &a.UserID, &a.Name, &a.Emoji, &a.Description, &a.SystemPrompt, &a.Category, &tools, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, errors.New("助手不存在")
	}
	if err != nil {
		return a, err
	}
	_ = json.Unmarshal([]byte(tools), &a.Tools)
	if a.Tools == nil {
		a.Tools = []string{}
	}
	a.Official = a.UserID == 0
	return a, nil
}

func (s *Store) AddAssistant(userID int64, a Assistant) (Assistant, error) {
	a.ID = "as-" + NewID()[:10]
	a.UserID = userID
	a.CreatedAt = time.Now().Unix()
	tb, _ := json.Marshal(nonNilList(a.Tools))
	_, err := s.db.Exec(`INSERT INTO assistants(id, user_id, name, emoji, description, system_prompt, category, tools, created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		a.ID, a.UserID, a.Name, a.Emoji, a.Description, a.SystemPrompt, a.Category, string(tb), a.CreatedAt)
	return a, err
}

func (s *Store) UpdateAssistant(userID int64, id string, a Assistant) error {
	tb, _ := json.Marshal(nonNilList(a.Tools))
	res, err := s.db.Exec(`UPDATE assistants SET name=?, emoji=?, description=?, system_prompt=?, category=?, tools=? WHERE id=? AND user_id=?`,
		a.Name, a.Emoji, a.Description, a.SystemPrompt, a.Category, string(tb), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("只能修改自己建的助手")
	}
	return nil
}

func (s *Store) DeleteAssistant(userID int64, id string) error {
	_, err := s.db.Exec(`DELETE FROM assistants WHERE id=? AND user_id=?`, id, userID)
	return err
}

func nonNilList(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}
