package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"badseed.local/internal/agentplugin"
	"badseed.local/internal/mcpclient"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// 专项市场采用 Agent Plugins 1.0 包格式：plugin.json + skills/<name>/SKILL.md + 可选 mcp.json。
// 创作者看到的只是“标题、说明、步骤、技能说明”，平台负责生成与解析标准包，导出后其它 Agent Plugins 客户端也能直接读取。

var reservedSpecialtyIDs = map[string]bool{"exam-grader": true, "project-checkup": true, "material-research": true}

// 展示色只接受 #rgb / #rrggbb，避免把任意字符串写进 CSS 自定义属性。
var accentHexRE = regexp.MustCompile(`^#[0-9a-fA-F]{3}(?:[0-9a-fA-F]{3})?$`)

func safeAccent(raw string) string {
	v := strings.TrimSpace(raw)
	if accentHexRE.MatchString(v) {
		return v
	}
	return "#9a4d32"
}

func customPluginsDir(root string) string { return filepath.Join(root, ".badseed", "plugins") }

func pluginDirPath(root, name string) (string, error) {
	if !agentplugin.ValidName(name) {
		return "", errors.New("插件名称必须是小写字母、数字、- 或 . 组成，1-64 位")
	}
	full, _, err := workspace.ResolveInternal(root, ".badseed/plugins/"+name)
	if err != nil {
		return "", err
	}
	if st, err := os.Lstat(full); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("插件目录不能是符号链接")
	}
	return full, nil
}

func readRegularLimited(path string, limit int64) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("不是常规文件")
	}
	if st.Size() > limit {
		return nil, errors.New("文件过大")
	}
	return os.ReadFile(path)
}

type pluginSkill struct {
	agentplugin.Skill
	File string
}

type customPluginPackage struct {
	Manifest agentplugin.Manifest
	Ext      agentplugin.BadseedExtension
	Skills   []pluginSkill
	MCPCount int
	MCPRaw   string
	Dir      string
}

func loadCustomPlugin(root, name string) (customPluginPackage, error) {
	var pkg customPluginPackage
	dir, err := pluginDirPath(root, name)
	if err != nil {
		return pkg, err
	}
	raw, err := readRegularLimited(filepath.Join(dir, "plugin.json"), 128<<10)
	if err != nil {
		return pkg, errors.New("没有找到插件清单 plugin.json")
	}
	m, err := agentplugin.ParseManifest(raw)
	if err != nil {
		return pkg, err
	}
	if m.Name != name {
		return pkg, errors.New("插件目录名与 plugin.json 的 name 不一致")
	}
	pkg.Manifest, pkg.Ext, pkg.Dir = m, m.Badseed(), dir
	skillsBase := filepath.Join(dir, "skills")
	ents, _ := os.ReadDir(skillsBase)
	for _, ent := range ents {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		sraw, serr := readRegularLimited(filepath.Join(skillsBase, ent.Name(), "SKILL.md"), 128<<10)
		if serr != nil {
			continue
		}
		sk, serr := agentplugin.ParseSkill(sraw)
		if serr != nil {
			continue
		}
		if sk.Name != ent.Name() {
			continue
		}
		sk.RelPath = filepath.ToSlash(filepath.Join("skills", ent.Name(), "SKILL.md"))
		pkg.Skills = append(pkg.Skills, pluginSkill{Skill: sk, File: filepath.Join(skillsBase, ent.Name(), "SKILL.md")})
	}
	sort.Slice(pkg.Skills, func(i, j int) bool { return pkg.Skills[i].Name < pkg.Skills[j].Name })
	if mcpRaw, merr := readRegularLimited(filepath.Join(dir, "mcp.json"), 128<<10); merr == nil {
		pkg.MCPRaw = strings.TrimSpace(string(mcpRaw))
		var fc struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if json.Unmarshal(mcpRaw, &fc) == nil {
			pkg.MCPCount = len(fc.MCPServers)
		}
	}
	return pkg, nil
}

func (a *API) listCustomPlugins(root string) ([]SpecialtyManifest, []string) {
	out := []SpecialtyManifest{}
	errs := []string{}
	ents, err := os.ReadDir(customPluginsDir(root))
	if err != nil {
		return out, errs
	}
	for _, ent := range ents {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		pkg, err := loadCustomPlugin(root, ent.Name())
		if err != nil {
			continue
		}
		if len(pkg.Skills) == 0 {
			errs = append(errs, "插件 "+ent.Name()+" 没有可用的 SKILL.md")
			continue
		}
		out = append(out, customPluginManifest(pkg))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, errs
}

func customPluginManifest(pkg customPluginPackage) SpecialtyManifest {
	m, ext := pkg.Manifest, pkg.Ext
	title := strings.TrimSpace(ext.Title)
	if title == "" {
		title = m.Name
	}
	tagline := strings.TrimSpace(ext.Tagline)
	if tagline == "" {
		tagline = m.Description
	}
	steps := ext.Steps
	if len(steps) == 0 {
		steps = []string{"填写任务输入", "按 SKILL.md 执行", "查看结果与产物"}
	}
	icon := strings.TrimSpace(ext.Icon)
	if icon == "" {
		icon = "sparkles"
	}
	accent := safeAccent(ext.Accent)
	engine := "Agent Plugins 1.0 · Agent Skills"
	if pkg.MCPCount > 0 {
		engine += fmt.Sprintf(" · %d 个 MCP 服务", pkg.MCPCount)
	}
	primary := pkg.Skills[0]
	caps := []string{"Agent Plugins 1.0", "Agent Skills", "统一模型路由与计费", "任务队列与工作区"}
	if pkg.MCPCount > 0 {
		caps = append(caps, "MCP 工具")
	}
	perms := []string{"读取当前任务的输入与工作区文件", "按技能说明调用工作区智能体工具"}
	if pkg.MCPCount > 0 {
		perms = append(perms, "调用插件声明的 MCP 服务")
	}
	inputLabel := strings.TrimSpace(ext.InputLabel)
	if inputLabel == "" {
		inputLabel = "任务输入"
	}
	inputHint := strings.TrimSpace(ext.InputHint)
	if inputHint == "" {
		inputHint = "写下这次要处理的内容或目标；留空也可按默认流程执行"
	}
	return SpecialtyManifest{
		ID: m.Name, Name: title, Tagline: tagline, Status: "live", Route: "/specialties/plugin/" + m.Name,
		Accent: accent, Icon: icon, Steps: steps, Engine: engine,
		BaseCapabilities: caps, Permissions: perms, Artifacts: []string{"任务结果", "工作区产物"},
		Custom: true, Source: "custom", Version: m.Version, Skill: primary.Name, MCPCount: pkg.MCPCount,
		Keywords: m.Keywords, InputLabel: clipRunes(inputLabel, 30), InputPlaceholder: clipRunes(strings.TrimSpace(ext.InputPlaceholder), 200), InputHint: clipRunes(inputHint, 300),
		Prompt: primary.Body,
	}
}

const specialtyPromptTemplate = `请按照下面的技能说明，认真完成用户交给你的任务。先理解目标与约束，再逐步执行；需要查资料就搜索并核验来源，需要写文件或产出物就写进工作区，最后用简洁中文说明结果与文件路径。

## 工作流程
1. 阅读用户输入与工作区现状，明确这次要交付的结果。
2. 按步骤完成工作，过程中记录关键判断与来源。
3. 自检结果是否完整、是否与用户要求一致，再汇报。
`

type customPluginInput struct {
	Name             string   `json:"name"`
	Title            string   `json:"title"`
	Tagline          string   `json:"tagline"`
	Description      string   `json:"description"`
	Version          string   `json:"version"`
	Icon             string   `json:"icon"`
	Accent           string   `json:"accent"`
	Steps            []string `json:"steps"`
	Keywords         []string `json:"keywords"`
	Prompt           string   `json:"prompt"`
	InputLabel       string   `json:"input_label"`
	InputPlaceholder string   `json:"input_placeholder"`
	InputHint        string   `json:"input_hint"`
	MCPJSON          string   `json:"mcp_json"`
}

func cleanPluginName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.ReplaceAll(s, " ", "-")
	// 去掉首尾连字符，并压缩连续连字符（Agent Plugins 禁止 --）。
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	s = strings.Trim(s, "-.")
	return s
}

func autoPluginName(root string) string {
	for i := 0; i < 20; i++ {
		name := fmt.Sprintf("specialty-%x", time.Now().UnixNano()%0xffffff)
		if _, err := os.Lstat(filepath.Join(customPluginsDir(root), name)); os.IsNotExist(err) {
			return name
		}
		time.Sleep(time.Millisecond)
	}
	return fmt.Sprintf("specialty-%d", time.Now().Unix())
}

func (a *API) saveCustomPlugin(w http.ResponseWriter, r *http.Request, u store.User, pathName string) {
	var in customPluginInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	if err := workspace.EnsureRoot(root); err != nil {
		writeErr(w, 500, "工作区创建失败")
		return
	}
	name := pathName
	if name == "" {
		name = cleanPluginName(in.Name)
	} else {
		name = cleanPluginName(name)
	}
	if name == "" {
		name = autoPluginName(root)
	}
	if !agentplugin.ValidName(name) {
		writeErr(w, 400, "插件标识只能用小写字母、数字、- 或 .（1-64 位，首尾不能是符号，不能有 -- 或 ..）")
		return
	}
	if reservedSpecialtyIDs[name] {
		writeErr(w, 400, "这个标识与内置专项重名，请换一个")
		return
	}
	// 编辑现有包时读出旧包，用于保留导入包里的作者、许可、版本与技能可选 frontmatter。
	var oldPkg customPluginPackage
	oldLoaded := false
	if pathName != "" {
		if p, lerr := loadCustomPlugin(root, name); lerr == nil {
			oldPkg, oldLoaded = p, true
		}
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		writeErr(w, 400, "请填写专项名称")
		return
	}
	if len([]rune(in.Title)) > 40 {
		writeErr(w, 400, "专项名称最多 40 字")
		return
	}
	in.Description = strings.TrimSpace(in.Description)
	if in.Description == "" {
		in.Description = in.Title + "专项工作流"
	}
	if len([]rune(in.Description)) > 300 {
		writeErr(w, 400, "一句话说明最多 300 字")
		return
	}
	in.Icon = clipRunes(in.Icon, 20)
	in.InputLabel = clipRunes(in.InputLabel, 30)
	in.InputPlaceholder = clipRunes(in.InputPlaceholder, 200)
	in.InputHint = clipRunes(in.InputHint, 300)
	if oldLoaded {
		// 编辑器表单没有暴露这几个可选文案，编辑导入包时保留旧值，避免悄悄清空。
		if in.InputLabel == "" {
			in.InputLabel = clipRunes(strings.TrimSpace(oldPkg.Ext.InputLabel), 30)
		}
		if in.InputPlaceholder == "" {
			in.InputPlaceholder = clipRunes(strings.TrimSpace(oldPkg.Ext.InputPlaceholder), 200)
		}
		if in.InputHint == "" {
			in.InputHint = clipRunes(strings.TrimSpace(oldPkg.Ext.InputHint), 300)
		}
	}
	if in.Accent = strings.TrimSpace(in.Accent); in.Accent != "" && !accentHexRE.MatchString(in.Accent) {
		in.Accent = ""
	}
	{
		cleanKeys := make([]string, 0, len(in.Keywords))
		for _, k := range in.Keywords {
			k = clipRunes(strings.TrimSpace(k), 40)
			if k != "" {
				cleanKeys = append(cleanKeys, k)
			}
		}
		if len(cleanKeys) > 32 {
			writeErr(w, 400, "关键词最多 32 个")
			return
		}
		in.Keywords = cleanKeys
	}
	in.Prompt = strings.TrimSpace(in.Prompt)
	if in.Prompt == "" {
		in.Prompt = specialtyPromptTemplate
	}
	if len([]rune(in.Prompt)) > 30000 {
		writeErr(w, 400, "技能说明最多 30000 字")
		return
	}
	in.Version = strings.TrimSpace(in.Version)
	if in.Version == "" {
		if oldLoaded && strings.TrimSpace(oldPkg.Manifest.Version) != "" {
			in.Version = oldPkg.Manifest.Version
		} else {
			in.Version = "1.0.0"
		}
	}
	if len(in.Version) > 20 {
		writeErr(w, 400, "版本号最多 20 字")
		return
	}
	if len(in.Keywords) == 0 && oldLoaded {
		in.Keywords = oldPkg.Manifest.Keywords
	}
	steps := []string{}
	for _, st := range in.Steps {
		st = strings.TrimSpace(st)
		if st != "" {
			if len([]rune(st)) > 60 {
				writeErr(w, 400, "每个流程步骤最多 60 字")
				return
			}
			steps = append(steps, st)
		}
	}
	if len(steps) > 12 {
		writeErr(w, 400, "流程步骤最多 12 个")
		return
	}
	mcpJSON := strings.TrimSpace(in.MCPJSON)
	if mcpJSON != "" {
		if len(mcpJSON) > 64<<10 {
			writeErr(w, 400, "mcp.json 最多 64KB")
			return
		}
		var fc struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal([]byte(mcpJSON), &fc); err != nil || fc.MCPServers == nil {
			writeErr(w, 400, "mcp.json 需要是合法 JSON，并包含 mcpServers 对象")
			return
		}
		for sname, raw := range fc.MCPServers {
			var sc mcpclient.ServerConfig
			if json.Unmarshal(raw, &sc) != nil {
				writeErr(w, 400, fmt.Sprintf("MCP 服务「%s」配置无法解析", sname))
				return
			}
			if err := mcpclient.ValidateServerConfig(sc); err != nil {
				writeErr(w, 400, fmt.Sprintf("MCP 服务「%s」%s", sname, err.Error()))
				return
			}
		}
		// 补齐 Agent Plugins mcp.json 的 $schema，导出的标准包更完整；用户已写则保留。
		var m map[string]any
		if json.Unmarshal([]byte(mcpJSON), &m) == nil {
			if _, has := m["$schema"]; !has {
				m["$schema"] = agentplugin.MCPSchemaV1
			}
			if b, merr := json.MarshalIndent(m, "", "  "); merr == nil {
				mcpJSON = string(b)
			}
		}
	}
	// 已存在性：新建时不能覆盖别人的同名插件（当前账号内可编辑），更新时目标必须存在。
	dir, err := pluginDirPath(root, name)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	_, statErr := os.Stat(filepath.Join(dir, "plugin.json"))
	exists := statErr == nil
	if pathName != "" && !exists {
		writeErr(w, 404, "要更新的专项不存在")
		return
	}
	if pathName == "" && exists {
		writeErr(w, 409, "已有同名专项，请换一个标识或直接编辑它")
		return
	}
	if pathName == "" {
		if existing, _ := a.listCustomPlugins(root); len(existing) >= 50 {
			writeErr(w, 400, "最多创建 50 个自定义专项")
			return
		}
	}
	icon := in.Icon
	if icon == "" && oldLoaded {
		icon = oldPkg.Ext.Icon
	}
	ext := map[string]any{
		"title": in.Title, "tagline": in.Description, "icon": icon, "accent": in.Accent,
		"steps": steps, "input_label": in.InputLabel, "input_placeholder": in.InputPlaceholder, "input_hint": in.InputHint,
	}
	extRaw, _ := json.Marshal(ext)
	manifest := agentplugin.Manifest{
		Schema: agentplugin.SchemaV1, Name: name, Version: in.Version, Description: in.Description,
		Keywords: in.Keywords, Extensions: map[string]json.RawMessage{},
	}
	if oldLoaded {
		om := oldPkg.Manifest
		manifest.Author, manifest.Homepage, manifest.Repository, manifest.License = om.Author, om.Homepage, om.Repository, om.License
		// 保留导入包里其它平台的扩展，仅覆盖本平台的展示扩展。
		for k, v := range om.Extensions {
			if k != "com.badseed" {
				manifest.Extensions[k] = v
			}
		}
	}
	manifest.Extensions["com.badseed"] = extRaw
	mraw, _ := json.MarshalIndent(manifest, "", "  ")
	skillName := pluginSkillName(name)
	skillBody := in.Prompt
	if !strings.Contains(skillBody, "## 工作流程") && len(steps) > 0 {
		var b strings.Builder
		b.WriteString(skillBody)
		b.WriteString("\n\n## 工作流程\n")
		for i, st := range steps {
			fmt.Fprintf(&b, "%d. %s\n", i+1, st)
		}
		skillBody = strings.TrimSpace(b.String())
	}
	skillLicense, skillCompat := "", ""
	var skillMeta map[string]any
	// 更新时如果之前是导入的多技能包，沿用现有主技能文件名与可选 frontmatter，避免留下新旧两份或丢元数据。
	if oldLoaded && len(oldPkg.Skills) > 0 {
		skillName = oldPkg.Skills[0].Name
		skillLicense, skillCompat, skillMeta = oldPkg.Skills[0].License, oldPkg.Skills[0].Compatibility, oldPkg.Skills[0].Metadata
	}
	skillRaw, err := agentplugin.BuildSkillFull(skillName, in.Description, skillBody, skillLicense, skillCompat, skillMeta)
	if err != nil {
		writeErr(w, 400, "生成技能说明失败："+err.Error())
		return
	}
	if _, err := workspace.WriteInternal(root, ".badseed/plugins/"+name+"/plugin.json", string(mraw)+"\n"); err != nil {
		writeErr(w, 400, "保存插件失败："+err.Error())
		return
	}
	if _, err := workspace.WriteInternal(root, ".badseed/plugins/"+name+"/skills/"+skillName+"/SKILL.md", skillRaw); err != nil {
		writeErr(w, 400, "保存技能说明失败："+err.Error())
		return
	}
	mcpRel := ".badseed/plugins/" + name + "/mcp.json"
	if mcpJSON != "" {
		if _, err := workspace.WriteInternal(root, mcpRel, mcpJSON+"\n"); err != nil {
			writeErr(w, 400, "保存 mcp.json 失败："+err.Error())
			return
		}
	} else if full, _, e := workspace.ResolveInternal(root, mcpRel); e == nil {
		_ = os.Remove(full)
	}
	pkg, err := loadCustomPlugin(root, name)
	if err != nil {
		writeErr(w, 500, "插件已写入但重新读取失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "plugin": customPluginDetail(pkg)})
}

func pluginSkillName(pluginName string) string {
	s := strings.ReplaceAll(strings.ToLower(pluginName), ".", "-")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	s = strings.Trim(s, "-")
	if len(s) > 64 {
		s = strings.TrimRight(s[:64], "-")
	}
	if !agentplugin.ValidSkillName(s) {
		return "specialty"
	}
	return s
}

func customPluginDetail(pkg customPluginPackage) map[string]any {
	man := customPluginManifest(pkg)
	m := pkg.Manifest
	ext := pkg.Ext
	detail := map[string]any{
		"name": m.Name, "version": m.Version, "description": m.Description, "keywords": m.Keywords,
		"title": man.Name, "tagline": man.Tagline, "icon": man.Icon, "accent": man.Accent, "steps": man.Steps,
		"input_label": man.InputLabel, "input_placeholder": clipRunes(strings.TrimSpace(ext.InputPlaceholder), 200), "input_hint": man.InputHint,
		"prompt": man.Prompt, "skill": man.Skill, "mcp_json": pkg.MCPRaw, "mcp_count": pkg.MCPCount,
		"skills": pkg.Skills, "manifest": man, "schema": m.Schema,
	}
	return detail
}

func (a *API) handleSpecialtyMarket(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	custom := []SpecialtyManifest{}
	warns := []string{}
	if !isGuestEmail(u.Email) {
		_ = workspace.EnsureRoot(root)
		custom, warns = a.listCustomPlugins(root)
	}
	all := append(append([]SpecialtyManifest{}, specialtyManifests...), custom...)
	templates := []map[string]any{
		{"name": "weekly-report", "title": "周报整理", "tagline": "把一周的零散记录整理成结构清晰、有重点的周报。", "prompt": "请根据用户这一周的工作记录，整理成一份周报：\n1. 先归纳本周完成的关键结果，每条带证据或影响；\n2. 标出进行中事项、风险与阻塞；\n3. 给出下周计划与优先级；\n4. 输出到工作区 weekly-report.md，并在回复中给出摘要。"},
		{"name": "meeting-notes", "title": "会议纪要", "tagline": "把会议记录提炼成结论、待办与负责人。", "prompt": "请把用户提供的会议记录整理成会议纪要：\n1. 一句话结论；\n2. 讨论要点与分歧；\n3. 决策清单；\n4. 待办事项（事项、负责人、截止时间）；\n5. 未决问题。写入工作区 meeting-notes.md，并给出简短摘要。"},
		{"name": "doc-fact-check", "title": "资料核查", "tagline": "对一份材料做来源核验，标出证据不足与相互矛盾之处。", "prompt": "请对用户提供的材料或主题做事实核查：\n1. 拆出可核验的关键事实与数字；\n2. 用 websearch 多轮检索并用 webfetch 读取关键来源；\n3. 逐条给出 已证实 / 存在分歧 / 证据不足 / 错误 的结论与来源链接；\n4. 写入工作区 fact-check.md，并列出仍需补充的证据。"},
	}
	writeJSON(w, 200, map[string]any{
		"specialties": all, "custom_count": len(custom), "builtin_count": len(specialtyManifests),
		"templates": templates, "schema": agentplugin.SchemaV1, "standard": "Agent Plugins 1.0 · Agent Skills · MCP", "warnings": warns,
	})
}

func (a *API) handleCreateCustomPlugin(w http.ResponseWriter, r *http.Request, u store.User) {
	a.saveCustomPlugin(w, r, u, "")
}

func (a *API) handleUpdateCustomPlugin(w http.ResponseWriter, r *http.Request, u store.User) {
	a.saveCustomPlugin(w, r, u, r.PathValue("name"))
}

func (a *API) handleGetCustomPlugin(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	pkg, err := loadCustomPlugin(root, r.PathValue("name"))
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"plugin": customPluginDetail(pkg)})
}

func (a *API) handleDeleteCustomPlugin(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	name := r.PathValue("name")
	dir, err := pluginDirPath(root, name)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if _, err := os.Stat(filepath.Join(dir, "plugin.json")); err != nil {
		writeErr(w, 404, "专项不存在")
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		writeErr(w, 500, "删除失败："+err.Error())
		return
	}
	_ = os.RemoveAll(filepath.Join(root, ".badseed", "plugin-data", name))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleImportCustomPlugin 接收 Agent Plugins 包 ZIP（plugin.json + skills/<name>/SKILL.md + 可选 mcp.json）。
func (a *API) handleImportCustomPlugin(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := r.ParseMultipartForm(3 << 20); err != nil {
		writeErr(w, 400, "请上传不超过 2MB 的 Agent Plugins 包（.zip）")
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "没有收到插件包文件")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 2<<20+1))
	if err != nil || len(data) == 0 {
		writeErr(w, 400, "读取插件包失败")
		return
	}
	if len(data) > 2<<20 {
		writeErr(w, 400, "插件包不能超过 2MB")
		return
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		writeErr(w, 400, "不是合法的 ZIP 文件")
		return
	}
	if len(zr.File) == 0 || len(zr.File) > 120 {
		writeErr(w, 400, "插件包为空或文件数量超过 120")
		return
	}
	files := map[string][]byte{}
	total := 0
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		if zf.Mode()&os.ModeSymlink != 0 || zf.Mode()&os.ModeDevice != 0 {
			writeErr(w, 400, "插件包里不能包含符号链接或设备文件")
			return
		}
		name := strings.ReplaceAll(zf.Name, "\\", "/")
		name = strings.TrimPrefix(name, "./")
		clean := filepath.ToSlash(filepath.Clean(name))
		if clean == "." || clean == "" || strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") || clean == ".badseed" || strings.HasPrefix(clean, ".badseed/") {
			writeErr(w, 400, "插件包包含不安全的路径："+zf.Name)
			return
		}
		if _, dup := files[clean]; dup {
			writeErr(w, 400, "插件包包含重复文件："+clean)
			return
		}
		if zf.UncompressedSize64 > 1<<20 || len(files) > 120 {
			writeErr(w, 400, "插件包单个文件过大或文件过多")
			return
		}
		rc, err := zf.Open()
		if err != nil {
			writeErr(w, 400, "读取插件包条目失败")
			return
		}
		raw, rerr := io.ReadAll(io.LimitReader(rc, 1<<20+1))
		_ = rc.Close()
		if rerr != nil || len(raw) > 1<<20 {
			writeErr(w, 400, "插件包条目读取失败或过大")
			return
		}
		total += len(raw)
		if total > 2<<20 {
			writeErr(w, 400, "解压后的插件包不能超过 2MB")
			return
		}
		files[clean] = raw
	}
	// 有些打包工具会把插件放在顶层文件夹里；自动剥掉唯一的公共目录。
	manifestRaw, ok := files["plugin.json"]
	if !ok {
		prefix := ""
		for p := range files {
			if i := strings.Index(p, "/"); i > 0 && (prefix == "" || prefix == p[:i]) {
				prefix = p[:i]
			} else {
				prefix = ""
				break
			}
		}
		if prefix != "" {
			trimmed := map[string][]byte{}
			for p, raw := range files {
				if strings.HasPrefix(p, prefix+"/") {
					trimmed[strings.TrimPrefix(p, prefix+"/")] = raw
				}
			}
			if _, ok := trimmed["plugin.json"]; ok {
				files = trimmed
				manifestRaw = files["plugin.json"]
				ok = true
			}
		}
	}
	if !ok {
		writeErr(w, 400, "插件包缺少根目录 plugin.json（Agent Plugins 1.0 规范）")
		return
	}
	manifest, err := agentplugin.ParseManifest(manifestRaw)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if reservedSpecialtyIDs[manifest.Name] {
		writeErr(w, 400, "插件标识与内置专项重名，请修改 plugin.json 的 name")
		return
	}
	skillCount := 0
	for p, raw := range files {
		if strings.HasPrefix(p, "skills/") && strings.HasSuffix(p, "/SKILL.md") && strings.Count(p, "/") == 2 {
			sk, serr := agentplugin.ParseSkill(raw)
			if serr != nil {
				writeErr(w, 400, p+"："+serr.Error())
				return
			}
			if filepath.Base(filepath.Dir(p)) != sk.Name {
				writeErr(w, 400, p+" 的 name 必须与所在目录名一致")
				return
			}
			skillCount++
		}
	}
	if skillCount == 0 {
		writeErr(w, 400, "插件包至少需要一个 skills/<name>/SKILL.md（Agent Skills 规范）")
		return
	}
	if raw, ok := files["mcp.json"]; ok {
		var fc struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if json.Unmarshal(raw, &fc) != nil || fc.MCPServers == nil {
			writeErr(w, 400, "mcp.json 需要包含 mcpServers 对象（Agent Plugins mcp.schema.json）")
			return
		}
		for sname, sraw := range fc.MCPServers {
			var sc mcpclient.ServerConfig
			if json.Unmarshal(sraw, &sc) != nil {
				writeErr(w, 400, fmt.Sprintf("mcp.json 的「%s」配置无法解析", sname))
				return
			}
			if err := mcpclient.ValidateServerConfig(sc); err != nil {
				writeErr(w, 400, fmt.Sprintf("mcp.json 的「%s」%s", sname, err.Error()))
				return
			}
		}
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	dir, err := pluginDirPath(root, manifest.Name)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	// 覆盖安装已有插件不受 50 个上限影响。
	if _, stErr := os.Stat(filepath.Join(dir, "plugin.json")); stErr != nil {
		if existing, _ := a.listCustomPlugins(root); len(existing) >= 50 {
			writeErr(w, 400, "最多安装 50 个自定义专项")
			return
		}
	}
	_ = os.RemoveAll(dir)
	for p, raw := range files {
		if _, err := workspace.WriteInternal(root, ".badseed/plugins/"+manifest.Name+"/"+p, string(raw)); err != nil {
			_ = os.RemoveAll(dir)
			writeErr(w, 400, "写入插件包失败："+err.Error())
			return
		}
	}
	pkg, err := loadCustomPlugin(root, manifest.Name)
	if err != nil {
		_ = os.RemoveAll(dir)
		writeErr(w, 400, "插件包校验失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "plugin": customPluginDetail(pkg)})
}

func (a *API) handleExportCustomPlugin(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	pkg, err := loadCustomPlugin(root, r.PathValue("name"))
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	total := 0
	_ = filepath.WalkDir(pkg.Dir, func(path string, d os.DirEntry, werr error) error {
		if werr != nil || path == pkg.Dir {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(pkg.Dir, path)
		raw, rerr := os.ReadFile(path)
		if rerr != nil || total+len(raw) > 4<<20 {
			return nil
		}
		total += len(raw)
		fw, cerr := zw.Create(filepath.ToSlash(rel))
		if cerr == nil {
			_, _ = fw.Write(raw)
		}
		return nil
	})
	_ = zw.Close()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+pkg.Manifest.Name+`.zip"`)
	_, _ = w.Write(buf.Bytes())
}

func (a *API) handleRunCustomPlugin(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	name := r.PathValue("name")
	pkg, err := loadCustomPlugin(root, name)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	if len(pkg.Skills) == 0 {
		writeErr(w, 400, "插件没有可用的 SKILL.md，请检查包内容")
		return
	}
	var in struct {
		Input string `json:"input"`
		Focus string `json:"focus"`
		Skill string `json:"skill"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if len([]rune(in.Input)) > 4000 || len([]rune(in.Focus)) > 1000 {
		writeErr(w, 400, "输入内容过长（任务输入最多 4000 字，补充关注最多 1000 字）")
		return
	}
	picked := pkg.Skills[0]
	if s := strings.TrimSpace(in.Skill); s != "" {
		for _, sk := range pkg.Skills {
			if sk.Name == s {
				picked = sk
				break
			}
		}
	}
	man := customPluginManifest(pkg)
	var pb strings.Builder
	fmt.Fprintf(&pb, "请使用专项插件「%s」（Agent Plugins 包 `%s`）完成这次任务。\n", man.Name, pkg.Manifest.Name)
	pb.WriteString("## 用户输入\n")
	if strings.TrimSpace(in.Input) == "" {
		pb.WriteString("（用户没有填写具体输入，按技能说明完成默认流程）\n")
	} else {
		pb.WriteString(strings.TrimSpace(in.Input) + "\n")
	}
	if strings.TrimSpace(in.Focus) != "" {
		pb.WriteString("\n## 补充关注\n" + strings.TrimSpace(in.Focus) + "\n")
	}
	pb.WriteString("\n## 技能说明（SKILL.md）\n" + picked.Raw + "\n")
	title := truncRunes(man.Name+" · "+strings.TrimSpace(in.Input), 24)
	// 复用内置专项的模型选择、额度、会话、任务队列与计费。
	a.startSpecialtyAgentTask(w, r, u, title, pb.String(), "plugin:"+pkg.Manifest.Name)
}

func (a *API) handleCustomPluginRuns(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	name := r.PathValue("name")
	if _, err := loadCustomPlugin(root, name); err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	tasks, err := a.st.ListAgentTasksBySpecialty(u.ID, "plugin:"+name, 30, false)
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

// startSpecialtyAgentTask 是内置专项与自定义插件共用的任务启动入口：解析模型、预占额度、建会话与任务并异步执行。
func (a *API) startSpecialtyAgentTask(w http.ResponseWriter, r *http.Request, u store.User, title, prompt, specialty string) {
	if a.moderationBlocked(r.Context(), prompt) {
		writeErr(w, 403, "内容包含不适合发布的信息，请修改后再试")
		return
	}
	am, err := a.resolveAgentModel(u, "")
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	paying := false
	releaseQuota := func() {}
	if !am.Own {
		rel, pay, msg := a.reservePlatformQuota(u, a.quoteHoldMicro(am.ID, estTokens(prompt)))
		if msg != "" {
			writeErr(w, 429, msg)
			return
		}
		releaseQuota = rel
		paying = pay
	}
	sess, err := a.sessionFor(u, "")
	if err != nil {
		releaseQuota()
		writeErr(w, 500, "会话创建失败")
		return
	}
	_ = a.st.RenameSession(u.ID, sess.ID, title)
	_, _ = a.st.AddMessage(sess.ID, "user", prompt, "")
	task, err := a.st.CreateAgentTask(u.ID, sess.ID, prompt, am.ID, am.Name, "auto", "general")
	if err != nil {
		releaseQuota()
		writeErr(w, 500, "创建任务失败")
		return
	}
	_ = a.st.SetAgentTaskSpecialty(task.ID, specialty)
	_ = a.st.SetSessionModel(u.ID, sess.ID, am.ID)
	go func() {
		defer releaseQuota()
		a.runAgentTask(u, task, am, paying)
	}()
	writeJSON(w, 200, map[string]any{"task": a.agentTaskMap(u, task), "session_id": sess.ID})
}
