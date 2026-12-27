package api

import (
	"io"
	"net/http"
	"regexp"
	"strings"

	"badseed.local/internal/agentplugin"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// ---------- 助手 / 技能商店 ----------

type assistantIn struct {
	Name         string   `json:"name"`
	Emoji        string   `json:"emoji"`
	Description  string   `json:"description"`
	SystemPrompt string   `json:"system_prompt"`
	Category     string   `json:"category"`
	Tools        []string `json:"tools"`
}

var allowedTools = map[string]bool{"web_search": true, "kb_search": true, "list_files": true, "read_file": true, "add_reminder": true}

func (in *assistantIn) cleanTools() {
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in.Tools {
		if allowedTools[t] && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	in.Tools = out
}

func (in *assistantIn) clean() string {
	in.Name = strings.TrimSpace(in.Name)
	in.Emoji = strings.TrimSpace(in.Emoji)
	in.Description = strings.TrimSpace(in.Description)
	in.SystemPrompt = strings.TrimSpace(in.SystemPrompt)
	in.Category = strings.TrimSpace(in.Category)
	if in.Name == "" || in.SystemPrompt == "" {
		return "名称和系统提示词都要填"
	}
	if len([]rune(in.Name)) > 20 {
		return "名称最多 20 个字"
	}
	if len([]rune(in.Description)) > 80 {
		return "简介最多 80 个字"
	}
	if len([]rune(in.SystemPrompt)) > 4000 {
		return "系统提示词最多 4000 个字"
	}
	if len([]rune(in.Emoji)) > 4 {
		in.Emoji = ""
	}
	if len([]rune(in.Category)) > 10 {
		return "分类最多 10 个字"
	}
	return ""
}

func (a *API) handleListAssistants(w http.ResponseWriter, r *http.Request, u store.User) {
	list, _ := a.st.ListAssistants(u.ID)
	writeJSON(w, 200, map[string]any{"assistants": list})
}

func (a *API) handleAddAssistant(w http.ResponseWriter, r *http.Request, u store.User) {
	var in assistantIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if msg := in.clean(); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	in.cleanTools()
	cur, _ := a.st.ListAssistants(u.ID)
	own := 0
	for _, x := range cur {
		if !x.Official {
			own++
		}
	}
	if own >= 20 {
		writeErr(w, 400, "最多自建 20 个助手")
		return
	}
	as, err := a.st.AddAssistant(u.ID, store.Assistant{Name: in.Name, Emoji: in.Emoji, Description: in.Description, SystemPrompt: in.SystemPrompt, Category: in.Category, Tools: in.Tools})
	if err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"assistant": as})
}

func (a *API) handleUpdateAssistant(w http.ResponseWriter, r *http.Request, u store.User) {
	var in assistantIn
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if msg := in.clean(); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	in.cleanTools()
	if err := a.st.UpdateAssistant(u.ID, r.PathValue("id"), store.Assistant{Name: in.Name, Emoji: in.Emoji, Description: in.Description, SystemPrompt: in.SystemPrompt, Category: in.Category, Tools: in.Tools}); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleDeleteAssistant(w http.ResponseWriter, r *http.Request, u store.User) {
	_ = a.st.DeleteAssistant(u.ID, r.PathValue("id"))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- 工作区技能管理 ----------

var skillNameRe = regexp.MustCompile(`^[\p{L}\p{N}_-]{1,32}$`)

type skillOut struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
	Content     string `json:"content,omitempty"`
	Enabled     bool   `json:"enabled"`
	Source      string `json:"source"`
	Plugin      string `json:"plugin,omitempty"`
}

func (a *API) handleListSkills(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	_ = workspace.EnsureRoot(root)
	_ = workspace.SeedBuiltinSkills(root)
	list := workspace.DiscoverSkills(root)
	out := make([]skillOut, 0, len(list))
	disabledCount := 0
	for _, s := range list {
		enabled := workspace.IsSkillEnabled(root, s.Name)
		if !enabled {
			disabledCount++
		}
		source, pluginName := workspace.SkillSource(root, s)
		item := skillOut{Name: s.Name, Description: s.Description, Path: s.Path, Enabled: enabled, Source: source, Plugin: pluginName}
		if raw, err := workspace.ReadSkill(root, s.Name); err == nil {
			item.Content = raw
		}
		out = append(out, item)
	}
	writeJSON(w, 200, map[string]any{"skills": out, "disabled_count": disabledCount, "role_templates": builtinRoleTemplates})
}

func (a *API) handleSaveSkill(w http.ResponseWriter, r *http.Request, u store.User) {
	name := strings.TrimSpace(r.PathValue("name"))
	if !skillNameRe.MatchString(name) {
		writeErr(w, 400, "技能名称只能用中英文、数字、下划线或短横线，最多 32 个字")
		return
	}
	var in struct {
		Content string `json:"content"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	content := strings.TrimSpace(in.Content)
	if content == "" {
		writeErr(w, 400, "技能说明不能为空")
		return
	}
	if len([]rune(content)) > 20000 {
		writeErr(w, 400, "技能说明最多 20000 个字")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	_ = workspace.EnsureRoot(root)
	if cur := workspace.DiscoverSkills(root); len(cur) >= 30 {
		exists := false
		for _, s := range cur {
			if s.Name == name {
				exists = true
				break
			}
		}
		if !exists {
			writeErr(w, 400, "最多保存 30 个工作区技能")
			return
		}
	}
	if _, err := workspace.Write(root, "skills/"+name+"/SKILL.md", content+"\n"); err != nil {
		writeErr(w, 400, "保存技能失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "name": name})
}

func (a *API) handleDeleteSkill(w http.ResponseWriter, r *http.Request, u store.User) {
	name := strings.TrimSpace(r.PathValue("name"))
	if !skillNameRe.MatchString(name) {
		writeErr(w, 400, "技能名称不合法")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	if err := workspace.DeleteSkill(root, name); err != nil {
		writeErr(w, 400, "删除技能失败："+err.Error())
		return
	}
	_ = workspace.SetSkillEnabled(root, name, true)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleSetSkillState 在当前工作区（全局或项目）启用/停用技能，项目级状态互不影响。
func (a *API) handleSetSkillState(w http.ResponseWriter, r *http.Request, u store.User) {
	name := strings.TrimSpace(r.PathValue("name"))
	if !skillNameRe.MatchString(name) {
		writeErr(w, 400, "技能名称不合法")
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := readJSON(r, &in); err != nil || in.Enabled == nil {
		writeErr(w, 400, "参数错误：请传 enabled 布尔值")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	found := false
	for _, s := range workspace.DiscoverSkills(root) {
		if s.Name == name {
			found = true
			break
		}
	}
	if !found {
		writeErr(w, 404, "技能不存在")
		return
	}
	if err := workspace.SetSkillEnabled(root, name, *in.Enabled); err != nil {
		writeErr(w, 400, "保存技能状态失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "name": name, "enabled": *in.Enabled})
}

// handleImportSkill 从 Agent Skills 标准 SKILL.md 导入技能；支持 JSON {"content":"..."} 或 multipart file 字段。
func (a *API) handleImportSkill(w http.ResponseWriter, r *http.Request, u store.User) {
	var raw []byte
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := r.ParseMultipartForm(256 << 10); err != nil {
			writeErr(w, 400, "请上传不超过 64KB 的 SKILL.md 文件")
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			writeErr(w, 400, "没有收到 SKILL.md 文件")
			return
		}
		defer f.Close()
		raw, err = io.ReadAll(io.LimitReader(f, 64<<10+1))
		if err != nil || len(raw) == 0 {
			writeErr(w, 400, "读取 SKILL.md 失败")
			return
		}
	} else {
		var in struct {
			Content string `json:"content"`
		}
		if err := readJSON(r, &in); err != nil {
			writeErr(w, 400, "参数错误")
			return
		}
		raw = []byte(in.Content)
	}
	if len(raw) > 64<<10 {
		writeErr(w, 400, "SKILL.md 不能超过 64KB")
		return
	}
	sk, err := agentplugin.ParseSkill(raw)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	_ = workspace.EnsureRoot(root)
	exists := false
	for _, s := range workspace.DiscoverSkills(root) {
		if s.Name == sk.Name {
			exists = true
			break
		}
	}
	if !exists {
		cur := workspace.DiscoverSkills(root)
		ownCount := 0
		for _, s := range cur {
			source, _ := workspace.SkillSource(root, s)
			if source != "builtin" && source != "plugin" {
				ownCount++
			}
		}
		if ownCount >= 30 {
			writeErr(w, 400, "最多保存 30 个工作区技能")
			return
		}
	}
	if _, err := workspace.Write(root, "skills/"+sk.Name+"/SKILL.md", sk.Raw); err != nil {
		writeErr(w, 400, "保存技能失败："+err.Error())
		return
	}
	_ = workspace.SetSkillEnabled(root, sk.Name, true)
	writeJSON(w, 200, map[string]any{"ok": true, "name": sk.Name, "description": sk.Description})
}
