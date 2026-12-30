package api

import (
	"net/http"
	"strings"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

type agentImportSkill struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type agentImportCommand struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	Example string `json:"example"`
}

// handleImportExternalAgent 把 ZCode / Codex / Claude 风格的 AGENTS.md、skills、commands 导入当前项目工作区。
// 仅写入 AGENTS.md（追加并保留原有内容）、skills/<name>/SKILL.md 与当前用户快捷指令；不执行任何外部脚本。
func (a *API) handleImportExternalAgent(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Source   string               `json:"source"`
		AgentsMD string               `json:"agents_md"`
		Skills   []agentImportSkill   `json:"skills"`
		Commands []agentImportCommand `json:"commands"`
	}
	if err := readJSONChecked(w, r, &in, 2<<20); err != nil {
		writeErr(w, 400, "请求格式错误或内容过大")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = "external"
	}
	if len([]rune(source)) > 40 {
		source = string([]rune(source)[:40])
	}
	var warnings []string
	imported := map[string]any{"agents_md": false, "skills": 0, "commands": 0}
	agents := strings.TrimSpace(in.AgentsMD)
	if agents != "" {
		if len(agents) > 300<<10 {
			agents = string([]rune(agents)[:100000])
			warnings = append(warnings, "AGENTS.md 超过 300KB，已截断导入")
		}
		existing := ""
		if raw, err := workspace.Read(root, "AGENTS.md", 4, 1<<20); err == nil {
			existing = strings.TrimSpace(raw)
		}
		block := "\n\n<!-- badseed:import source=" + source + " -->\n" + agents + "\n"
		if strings.Contains(existing, "<!-- badseed:import source="+source+" -->") {
			// 重复导入同一来源：不重复追加，保留用户后续手改内容。
			warnings = append(warnings, "AGENTS.md 中已存在同来源导入段，未重复追加")
		} else if existing == "" {
			if _, err := workspace.Write(root, "AGENTS.md", agents+"\n"); err != nil {
				writeErr(w, 500, "写入 AGENTS.md 失败："+err.Error())
				return
			}
			imported["agents_md"] = true
		} else {
			if _, err := workspace.Write(root, "AGENTS.md", existing+block); err != nil {
				writeErr(w, 500, "写入 AGENTS.md 失败："+err.Error())
				return
			}
			imported["agents_md"] = true
		}
	}
	seenSkills := map[string]bool{}
	for _, sk := range in.Skills {
		name := strings.TrimSpace(sk.Name)
		if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
			warnings = append(warnings, "跳过非法技能名")
			continue
		}
		if len([]rune(name)) > 40 {
			name = string([]rune(name)[:40])
		}
		if seenSkills[name] {
			warnings = append(warnings, "技能「"+name+"」重复，已跳过")
			continue
		}
		content := strings.TrimSpace(sk.Content)
		if content == "" {
			warnings = append(warnings, "技能「"+name+"」内容为空，已跳过")
			continue
		}
		if len(content) > 200<<10 {
			content = string([]rune(content)[:60000])
			warnings = append(warnings, "技能「"+name+"」超过 200KB，已截断")
		}
		if _, err := workspace.Write(root, "skills/"+name+"/SKILL.md", content+"\n"); err != nil {
			warnings = append(warnings, "技能「"+name+"」写入失败："+err.Error())
			continue
		}
		seenSkills[name] = true
		imported["skills"] = imported["skills"].(int) + 1
	}
	seenCmds := map[string]bool{}
	for _, c := range in.Commands {
		title := strings.TrimSpace(c.Title)
		if title == "" {
			continue
		}
		if len([]rune(title)) > 40 {
			title = string([]rune(title)[:40])
		}
		if seenCmds[title] {
			continue
		}
		content := strings.TrimSpace(c.Content)
		if content == "" {
			continue
		}
		if len([]rune(content)) > 4000 {
			content = string([]rune(content)[:4000])
		}
		ex := strings.TrimSpace(c.Example)
		if len([]rune(ex)) > 200 {
			ex = string([]rune(ex)[:200])
		}
		if _, err := a.st.AddCommand(u.ID, title, content, ex, true); err != nil {
			warnings = append(warnings, "快捷指令「"+title+"」保存失败")
			continue
		}
		seenCmds[title] = true
		imported["commands"] = imported["commands"].(int) + 1
	}
	writeJSON(w, 200, map[string]any{"imported": imported, "warnings": warnings})
}
