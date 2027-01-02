package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PatchChange 描述 apply_patch 对单个文件的结果。
type PatchChange struct {
	Path string `json:"path"`
	Kind string `json:"kind"` // added | modified | deleted
}

type patchLine struct {
	prefix byte // ' ' | '+' | '-'
	text   string
}

type patchHunk struct {
	lines []patchLine
}

type patchOp struct {
	kind   string // add | update | delete
	path   string
	moveTo string
	add    []string
	hunks  []patchHunk
}

// IsReservedPath 判断路径是否位于智能体不可改写的系统保留目录（.badseed）。
func IsReservedPath(clean string) bool {
	c := filepath.ToSlash(filepath.Clean(clean))
	return c == ".badseed" || strings.HasPrefix(c, ".badseed/")
}

// ApplyPatch 解析并应用 Codex 风格的文本补丁：
//
//	*** Begin Patch
//	*** Add File: hello.txt
//	+hello
//	*** Update File: a.txt
//	@@
//	-old
//	+new
//	*** Delete File: b.txt
//	*** End Patch
//
// 所有改动先在内存中校验并应用，全部成功后才写入磁盘，避免半途失败留下残缺状态。
func ApplyPatch(root, patch string) ([]PatchChange, error) {
	ops, err := parsePatch(patch)
	if err != nil {
		return nil, err
	}
	if len(ops) == 0 {
		return nil, errors.New("补丁里没有任何文件操作")
	}
	if len(ops) > 50 {
		return nil, errors.New("单次补丁最多操作 50 个文件")
	}
	type fileState struct {
		content string
		exists  bool
		deleted bool
	}
	state := map[string]*fileState{}
	cleanOf := map[string]string{}
	load := func(rel string) (*fileState, error) {
		full, clean, err := Resolve(root, rel)
		if err != nil {
			return nil, err
		}
		if IsReservedPath(clean) {
			return nil, fmt.Errorf("%s 是系统保留目录，不能由智能体修改", clean)
		}
		cleanOf[full] = clean
		if st, ok := state[full]; ok {
			return st, nil
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			if os.IsNotExist(err) {
				state[full] = &fileState{}
				return state[full], nil
			}
			return nil, err
		}
		if len(raw) > 4<<20 {
			return nil, fmt.Errorf("%s 超过 4MB，不能用补丁修改", clean)
		}
		state[full] = &fileState{content: string(raw), exists: true}
		return state[full], nil
	}

	changes := []PatchChange{}
	for _, op := range ops {
		switch op.kind {
		case "add":
			full, clean, err := Resolve(root, op.path)
			if err != nil {
				return nil, err
			}
			if IsReservedPath(clean) {
				return nil, fmt.Errorf("%s 是系统保留目录，不能由智能体修改", clean)
			}
			st, err := load(op.path)
			if err != nil {
				return nil, err
			}
			if st.exists && !st.deleted {
				return nil, fmt.Errorf("新增文件 %s 已存在；要覆盖请改用 Update File 或 write", clean)
			}
			content := strings.Join(op.add, "\n")
			if len(op.add) > 0 {
				content += "\n"
			}
			st.content, st.exists, st.deleted = content, true, false
			cleanOf[full] = clean
			changes = append(changes, PatchChange{Path: clean, Kind: "added"})
		case "delete":
			full, clean, err := Resolve(root, op.path)
			if err != nil {
				return nil, err
			}
			if IsReservedPath(clean) {
				return nil, fmt.Errorf("%s 是系统保留目录，不能由智能体修改", clean)
			}
			st, err := load(op.path)
			if err != nil {
				return nil, err
			}
			if !st.exists || st.deleted {
				return nil, fmt.Errorf("要删除的文件 %s 不存在", clean)
			}
			st.deleted, st.exists, st.content = true, false, ""
			cleanOf[full] = clean
			changes = append(changes, PatchChange{Path: clean, Kind: "deleted"})
		case "update":
			full, clean, err := Resolve(root, op.path)
			if err != nil {
				return nil, err
			}
			if IsReservedPath(clean) {
				return nil, fmt.Errorf("%s 是系统保留目录，不能由智能体修改", clean)
			}
			st, err := load(op.path)
			if err != nil {
				return nil, err
			}
			if !st.exists || st.deleted {
				return nil, fmt.Errorf("要修改的文件 %s 不存在", clean)
			}
			next, err := applyUpdateHunks(clean, st.content, op.hunks)
			if err != nil {
				return nil, err
			}
			cleanOf[full] = clean
			if op.moveTo != "" {
				dstFull, dstClean, err := Resolve(root, op.moveTo)
				if err != nil {
					return nil, err
				}
				if IsReservedPath(dstClean) {
					return nil, fmt.Errorf("%s 是系统保留目录，不能由智能体修改", dstClean)
				}
				dst, err := load(op.moveTo)
				if err != nil {
					return nil, err
				}
				if dst.exists && !dst.deleted {
					return nil, fmt.Errorf("移动目标 %s 已存在", dstClean)
				}
				st.deleted, st.exists, st.content = true, false, ""
				dst.content, dst.exists, dst.deleted = next, true, false
				cleanOf[dstFull] = dstClean
				changes = append(changes, PatchChange{Path: clean, Kind: "deleted"}, PatchChange{Path: dstClean, Kind: "added"})
			} else {
				st.content = next
				changes = append(changes, PatchChange{Path: clean, Kind: "modified"})
			}
		}
	}

	// 写入前先按净增量做一次磁盘配额预检，避免写入一半才发现超限。
	var quotaDelta int64
	if policy, perr := LoadSandboxPolicy(root); perr == nil && policy.DiskQuotaMB > 0 {
		for full, st := range state {
			if st.deleted {
				continue
			}
			if !st.exists {
				continue
			}
			oldSize := int64(0)
			if fi, e := os.Stat(full); e == nil && fi.Mode().IsRegular() {
				oldSize = fi.Size()
			}
			if d := int64(len(st.content)) - oldSize; d > 0 {
				quotaDelta += d
			}
		}
		if quotaDelta > 0 {
			if err := CheckDiskQuota(root, policy, quotaDelta); err != nil {
				return nil, fmt.Errorf("磁盘配额不足：%w", err)
			}
		}
	} else if perr != nil {
		return nil, fmt.Errorf("读取沙箱策略失败：%w", perr)
	}

	// 写入阶段：按解析后的顺序落盘；删除空目录的父级不做激进清理。
	for full, st := range state {
		clean := cleanOf[full]
		if st.deleted {
			if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
				return nil, fmt.Errorf("删除 %s 失败：%w", clean, err)
			}
			continue
		}
		if !st.exists {
			continue
		}
		if len(st.content) > 4<<20 {
			return nil, fmt.Errorf("%s 超过 4MB", clean)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return nil, err
		}
		tmp := full + ".bs-patch-tmp"
		if err := os.WriteFile(tmp, []byte(st.content), 0o644); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp, full); err != nil {
			_ = os.Remove(tmp)
			return nil, err
		}
	}
	return changes, nil
}

func parsePatch(patch string) ([]patchOp, error) {
	raw := strings.ReplaceAll(patch, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	lines := strings.Split(raw, "\n")
	ops := []patchOp{}
	var cur *patchOp
	var curHunk *patchHunk
	flushHunk := func() {
		if cur != nil && curHunk != nil {
			// 容忍片段之间的空分隔行（纯空内容、无前缀的上下文行）
			for len(curHunk.lines) > 0 {
				last := curHunk.lines[len(curHunk.lines)-1]
				if last.prefix == ' ' && last.text == "" {
					curHunk.lines = curHunk.lines[:len(curHunk.lines)-1]
				} else {
					break
				}
			}
			cur.hunks = append(cur.hunks, *curHunk)
			curHunk = nil
		}
	}
	flushOp := func() {
		flushHunk()
		if cur != nil {
			ops = append(ops, *cur)
			cur = nil
		}
	}
	sawBegin := false
	sawEnd := false
	for _, line := range lines {
		if line == "*** Begin Patch" {
			sawBegin = true
			continue
		}
		if line == "*** End Patch" {
			flushOp()
			sawEnd = true
			break
		}
		switch {
		case strings.HasPrefix(line, "*** Add File: "):
			flushOp()
			cur = &patchOp{kind: "add", path: strings.TrimSpace(strings.TrimPrefix(line, "*** Add File: "))}
		case strings.HasPrefix(line, "*** Update File: "):
			flushOp()
			cur = &patchOp{kind: "update", path: strings.TrimSpace(strings.TrimPrefix(line, "*** Update File: "))}
		case strings.HasPrefix(line, "*** Delete File: "):
			flushOp()
			cur = &patchOp{kind: "delete", path: strings.TrimSpace(strings.TrimPrefix(line, "*** Delete File: "))}
		case strings.HasPrefix(line, "*** Move to: "):
			if cur == nil || cur.kind != "update" {
				return nil, errors.New("“Move to”只能跟在“Update File”后面")
			}
			flushHunk()
			cur.moveTo = strings.TrimSpace(strings.TrimPrefix(line, "*** Move to: "))
		case strings.HasPrefix(line, "*** ") && line != "*** End of File":
			return nil, fmt.Errorf("无法识别的补丁指令：%s", strings.TrimSpace(line))
		default:
			if cur == nil {
				if strings.TrimSpace(line) == "" {
					continue
				}
				return nil, errors.New("补丁内容前缺少 *** Add/Update/Delete File 指令")
			}
			switch cur.kind {
			case "add":
				if line == "" {
					continue
				}
				if !strings.HasPrefix(line, "+") {
					return nil, fmt.Errorf("新增文件 %s 的内容行需要以 + 开头：%s", cur.path, line)
				}
				cur.add = append(cur.add, line[1:])
			case "delete":
				if strings.TrimSpace(line) == "" {
					continue
				}
				return nil, fmt.Errorf("删除文件 %s 后面不应有内容", cur.path)
			case "update":
				if line == "*** End of File" || strings.HasPrefix(line, `\ No newline`) {
					continue
				}
				if strings.HasPrefix(line, "@@") {
					flushHunk()
					curHunk = &patchHunk{}
					continue
				}
				if curHunk == nil {
					if strings.TrimSpace(line) == "" {
						continue
					}
					return nil, fmt.Errorf("修改 %s 的内容需要放在 @@ 片段里", cur.path)
				}
				if line == "" {
					// 末尾空行或补丁里的空上下文：按空上下文行处理
					curHunk.lines = append(curHunk.lines, patchLine{prefix: ' ', text: ""})
					continue
				}
				prefix := line[0]
				if prefix != ' ' && prefix != '+' && prefix != '-' {
					return nil, fmt.Errorf("修改 %s 的补丁行需要以空格、+ 或 - 开头：%s", cur.path, line)
				}
				curHunk.lines = append(curHunk.lines, patchLine{prefix: prefix, text: line[1:]})
			}
		}
	}
	if !sawBegin || !sawEnd {
		return nil, errors.New("补丁需要以 *** Begin Patch 开头，以 *** End Patch 结尾")
	}
	flushOp()
	if len(ops) == 0 {
		return nil, errors.New("补丁里没有任何文件操作")
	}
	for _, op := range ops {
		if op.path == "" {
			return nil, errors.New("补丁里的文件路径不能为空")
		}
		if op.kind == "update" && len(op.hunks) == 0 && op.moveTo == "" {
			return nil, fmt.Errorf("“Update File” %s 没有 @@ 修改片段", op.path)
		}
	}
	return ops, nil
}

func splitTextLines(s string) ([]string, bool) {
	if s == "" {
		return nil, false
	}
	hasNL := strings.HasSuffix(s, "\n")
	body := strings.TrimSuffix(s, "\n")
	if body == "" {
		return []string{""}, hasNL
	}
	return strings.Split(body, "\n"), hasNL
}

func applyUpdateHunks(path, content string, hunks []patchHunk) (string, error) {
	lines, hasNL := splitTextLines(content)
	for hi, h := range hunks {
		oldSeq := []string{}
		newSeq := []string{}
		for _, l := range h.lines {
			switch l.prefix {
			case ' ':
				oldSeq = append(oldSeq, l.text)
				newSeq = append(newSeq, l.text)
			case '-':
				oldSeq = append(oldSeq, l.text)
			case '+':
				newSeq = append(newSeq, l.text)
			}
		}
		if len(oldSeq) == 0 {
			// 只有新增行：追加到文件末尾
			lines = append(lines, newSeq...)
			continue
		}
		idx := -1
		for i := 0; i+len(oldSeq) <= len(lines); i++ {
			match := true
			for j := range oldSeq {
				if lines[i+j] != oldSeq[j] {
					match = false
					break
				}
			}
			if match {
				idx = i
				break
			}
		}
		if idx < 0 {
			return "", fmt.Errorf("%s 第 %d 个补丁片段没有匹配到上下文（请重新读取文件后再生成补丁）", path, hi+1)
		}
		replaced := make([]string, 0, len(lines)-len(oldSeq)+len(newSeq))
		replaced = append(replaced, lines[:idx]...)
		replaced = append(replaced, newSeq...)
		replaced = append(replaced, lines[idx+len(oldSeq):]...)
		lines = replaced
	}
	if len(lines) == 0 {
		return "", nil
	}
	out := strings.Join(lines, "\n")
	if hasNL {
		out += "\n"
	}
	return out, nil
}
