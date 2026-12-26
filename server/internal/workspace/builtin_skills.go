package workspace

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed builtin_skills/*/SKILL.md
var builtinSkillFS embed.FS

// BuiltinSkillNames 返回平台内置技能名（按字母序）。
func BuiltinSkillNames() []string {
	ents, err := builtinSkillFS.ReadDir("builtin_skills")
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(ents))
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

// SeedBuiltinSkills 把平台内置技能写入工作区 skills/<name>/SKILL.md。
// 已存在（含用户修改过）的文件不覆盖，可重复调用。
func SeedBuiltinSkills(root string) error {
	if err := EnsureRoot(root); err != nil {
		return err
	}
	return fs.WalkDir(builtinSkillFS, "builtin_skills", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		// p 形如 builtin_skills/<name>/SKILL.md
		parts := strings.Split(filepath.ToSlash(p), "/")
		if len(parts) < 3 {
			return nil
		}
		name := parts[1]
		data, e := builtinSkillFS.ReadFile(p)
		if e != nil {
			return e
		}
		dir := filepath.Join(root, "skills", name)
		if e := os.MkdirAll(dir, 0o755); e != nil {
			return e
		}
		dst := filepath.Join(dir, "SKILL.md")
		if _, e := os.Stat(dst); e == nil {
			return nil
		}
		return os.WriteFile(dst, data, 0o644)
	})
}

// BuiltinSkillContents 返回内置技能文件的相对路径（skills/<name>/SKILL.md）到内容快照，供远程同步排除自动种入的内置技能。
func BuiltinSkillContents() map[string][]byte {
	out := map[string][]byte{}
	_ = fs.WalkDir(builtinSkillFS, "builtin_skills", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		parts := strings.Split(filepath.ToSlash(p), "/")
		if len(parts) < 3 {
			return nil
		}
		data, e := builtinSkillFS.ReadFile(p)
		if e != nil {
			return nil
		}
		out["skills/"+parts[1]+"/SKILL.md"] = data
		return nil
	})
	return out
}
