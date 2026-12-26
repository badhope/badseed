package workspace

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const skillStateRel = ".badseed/skills-state.json"

type skillStateFile struct {
	Disabled []string `json:"disabled"`
}

func disabledSkillSet(root string) map[string]bool {
	out := map[string]bool{}
	full, _, err := ResolveInternal(root, skillStateRel)
	if err != nil {
		return out
	}
	raw, err := os.ReadFile(full)
	if err != nil || len(raw) == 0 || len(raw) > 64<<10 {
		return out
	}
	var st skillStateFile
	if json.Unmarshal(raw, &st) != nil {
		return out
	}
	for _, name := range st.Disabled {
		if name = strings.TrimSpace(name); name != "" {
			out[name] = true
		}
	}
	return out
}

// IsSkillEnabled 返回技能是否启用；未出现在禁用列表中的技能默认启用。
func IsSkillEnabled(root, name string) bool {
	return !disabledSkillSet(root)[strings.TrimSpace(name)]
}

// SetSkillEnabled 在当前工作区启用/停用某个技能，状态写入 .badseed/skills-state.json。
func SetSkillEnabled(root, name string, enabled bool) error {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
		return errors.New("技能名称不合法")
	}
	set := disabledSkillSet(root)
	if enabled {
		delete(set, name)
	} else {
		set[name] = true
	}
	list := make([]string, 0, len(set))
	for k := range set {
		list = append(list, k)
	}
	sort.Strings(list)
	raw, err := json.MarshalIndent(skillStateFile{Disabled: list}, "", "  ")
	if err != nil {
		return err
	}
	_, err = WriteInternal(root, skillStateRel, string(raw)+"\n")
	return err
}

// EnabledSkills 返回工作区内处于启用状态的技能，供智能体提示与子智能体提示统一复用。
func EnabledSkills(root string) []SkillInfo {
	all := DiscoverSkills(root)
	disabled := disabledSkillSet(root)
	if len(disabled) == 0 {
		return all
	}
	out := make([]SkillInfo, 0, len(all))
	for _, s := range all {
		if !disabled[s.Name] {
			out = append(out, s)
		}
	}
	return out
}

// SkillSource 返回技能来源：builtin / workspace / plugin。
func SkillSource(root string, s SkillInfo) (source, plugin string) {
	rel := filepath.ToSlash(s.Path)
	if strings.HasPrefix(rel, ".badseed/plugins/") {
		parts := strings.Split(rel, "/")
		if len(parts) >= 3 {
			return "plugin", parts[2]
		}
		return "plugin", ""
	}
	for _, name := range BuiltinSkillNames() {
		if name == s.Name {
			return "builtin", ""
		}
	}
	return "workspace", ""
}
