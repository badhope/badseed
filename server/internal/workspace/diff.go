package workspace

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 任务改动的行内差异与逐块还原。
// 差异始终以“任务开始前快照 → 当前工作区”为正方向；逐块还原就是把其中一个 hunk 反向应用回当前文件。

const diffContext = 3

// FileReviewKey 表示按整个文件接受/拒绝（新增、删除或修改文件都可用）。
const FileReviewKey = "file"

type diffOp struct {
	kind byte // ' ' 未变, '+' 新增, '-' 删除
	text string
}

type diffHunk struct {
	OldStart, OldCount int
	NewStart, NewCount int
	Ops                []diffOp
}

// DiffHunkInfo 是给前端复核面板用的差异块摘要；Key 基于快照坐标与块内容生成，还原其他块后保持稳定。
type DiffHunkInfo struct {
	Index    int    `json:"index"`
	Key      string `json:"key"`
	Header   string `json:"header"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
	Accepted bool   `json:"accepted"`
}

// ReviewTarget 是一次接受/拒绝操作的目标；HunkKey=="" 或 FileReviewKey 表示整个文件。
type ReviewTarget struct {
	Path    string `json:"path"`
	HunkKey string `json:"hunk_key,omitempty"`
}

// ReviewConflictError 表示复核期间文件内容已被其他改动覆盖，当前差异块无法安全还原。
type ReviewConflictError struct {
	Path    string
	HunkKey string
	Header  string
	Reason  string
}

func (e *ReviewConflictError) Error() string {
	where := e.Path
	if e.Header != "" {
		where += " " + e.Header
	} else if e.HunkKey != "" && e.HunkKey != FileReviewKey {
		where += " 的差异块"
	}
	reason := e.Reason
	if reason == "" {
		reason = "文件内容已变化"
	}
	return fmt.Sprintf("文件 %s 与当前内容冲突：%s，请刷新差异后重试", where, reason)
}

func hunkKey(h diffHunk) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%d|%d\n", h.OldStart, h.OldCount, h.NewCount)
	for _, op := range h.Ops {
		fmt.Fprintf(&b, "%c%d:%s\n", op.kind, len(op.text), op.text)
	}
	sum := sha1.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}

func hunkInfos(hunks []diffHunk, accepted map[string]bool) []DiffHunkInfo {
	out := make([]DiffHunkInfo, 0, len(hunks))
	fileAccepted := accepted[FileReviewKey]
	for i, h := range hunks {
		key := hunkKey(h)
		info := DiffHunkInfo{Index: i, Key: key, Header: formatHunkHeader(h), Accepted: fileAccepted || accepted[key]}
		for _, op := range h.Ops {
			switch op.kind {
			case '+':
				info.Added++
			case '-':
				info.Removed++
			}
		}
		out = append(out, info)
	}
	return out
}

func formatTaskDiff(rel string, oldOK, newOK bool, hunks []diffHunk) string {
	if len(hunks) == 0 {
		return ""
	}
	var b strings.Builder
	if oldOK {
		fmt.Fprintf(&b, "--- a/%s\n", rel)
	} else {
		b.WriteString("--- /dev/null\n")
	}
	if newOK {
		fmt.Fprintf(&b, "+++ b/%s\n", rel)
	} else {
		b.WriteString("+++ /dev/null\n")
	}
	for _, h := range hunks {
		b.WriteString(formatHunkHeader(h))
		b.WriteByte('\n')
		for _, op := range h.Ops {
			b.WriteByte(op.kind)
			b.WriteString(op.text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func readTaskDiffData(root, snapDir, rel string) (cleanRel, status, diff string, oldText, newText string, oldOK, newOK bool, hunks []diffHunk, err error) {
	cleanRel, oldText, oldOK, newText, newOK, err = readTaskFilePair(root, snapDir, rel)
	if err != nil {
		return "", "", "", "", "", false, false, nil, err
	}
	switch {
	case !oldOK && newOK:
		status = "added"
	case oldOK && !newOK:
		status = "deleted"
	default:
		status = "modified"
	}
	_, hunks = buildUnifiedDiff(oldText, newText)
	diff = formatTaskDiff(cleanRel, oldOK, newOK, hunks)
	return cleanRel, status, diff, oldText, newText, oldOK, newOK, hunks, nil
}

// TaskFileDiff 返回某个任务改动文件的统一差异文本与状态（added/modified/deleted）。
func TaskFileDiff(root, snapDir, rel string) (status string, diff string, err error) {
	_, status, diff, _, _, _, _, _, err = readTaskDiffData(root, snapDir, rel)
	return status, diff, err
}

// TaskFileReview 在统一差异之外返回每个差异块的稳定 key 与已接受状态；accepted 的 key 为 FileReviewKey 时整文件视为已接受。
func TaskFileReview(root, snapDir, rel string, accepted map[string]bool) (status, diff string, hunks []DiffHunkInfo, err error) {
	_, status, diff, _, _, _, _, rawHunks, err := readTaskDiffData(root, snapDir, rel)
	if err != nil {
		return "", "", nil, err
	}
	if accepted == nil {
		accepted = map[string]bool{}
	}
	return status, diff, hunkInfos(rawHunks, accepted), nil
}

// validateHunkOnLines 校验一个差异块当前是否仍可反向应用，返回在 currentLines 中的起始下标、期望的新内容与还原后的旧内容。
func validateHunkOnLines(h diffHunk, currentLines []string) (start int, expected, replacement []string, err error) {
	expected = make([]string, 0, h.NewCount)
	replacement = make([]string, 0, h.OldCount)
	for _, op := range h.Ops {
		if op.kind != '+' {
			replacement = append(replacement, op.text)
		}
		if op.kind != '-' {
			expected = append(expected, op.text)
		}
	}
	if len(expected) != h.NewCount {
		return 0, nil, nil, errors.New("差异块解析失败，请刷新差异后重试")
	}
	if h.NewCount > 0 {
		start = h.NewStart - 1
	} else if h.NewStart > 0 {
		start = h.NewStart
	}
	end := start + h.NewCount
	if start < 0 || end > len(currentLines) || end < start {
		return 0, nil, nil, errors.New("文件内容已变化，请刷新差异后重试")
	}
	for i := range expected {
		if currentLines[start+i] != expected[i] {
			return 0, nil, nil, errors.New("文件内容已变化，请刷新差异后重试")
		}
	}
	return start, expected, replacement, nil
}

// RevertTaskHunk 还原某个 hunk 到任务开始前的内容。
// 新增文件/删除文件没有可局部还原的上下文，直接按整个文件还原；只修改文件按 hunk 精确反向替换。
func RevertTaskHunk(root, snapDir, rel string, hunkIndex int) error {
	_, _, _, _, newText, oldOK, newOK, hunks, err := readTaskDiffData(root, snapDir, rel)
	if err != nil {
		return err
	}
	if !oldOK || !newOK {
		return RestoreSnapshotFile(root, snapDir, rel)
	}
	if hunkIndex < 0 || hunkIndex >= len(hunks) {
		return errors.New("差异块不存在，请刷新差异后重试")
	}
	currentLines := splitDiffLines(newText)
	start, _, replacement, err := validateHunkOnLines(hunks[hunkIndex], currentLines)
	if err != nil {
		return err
	}
	end := start + hunks[hunkIndex].NewCount
	next := make([]string, 0, len(currentLines)-hunks[hunkIndex].NewCount+len(replacement))
	next = append(next, currentLines[:start]...)
	next = append(next, replacement...)
	next = append(next, currentLines[end:]...)
	full, _, err := Resolve(root, cleanDiffPath(rel))
	if err != nil {
		return err
	}
	mode := os.FileMode(0644)
	if st, serr := os.Stat(full); serr == nil {
		mode = st.Mode()
	}
	return os.WriteFile(full, []byte(joinDiffLines(next)), mode)
}

func cleanDiffPath(rel string) string {
	return strings.TrimPrefix(filepath.ToSlash(filepath.Clean(strings.TrimSpace(rel))), "./")
}

// RevertTaskSelection 按目标批量拒绝（还原）改动，先完成所有目标校验再落盘，避免部分还原后才发现冲突。
// 目标 HunkKey 为空或 FileReviewKey 时按整个文件恢复；只修改文件的差异块按稳定 key 匹配。
func RevertTaskSelection(root, snapDir string, targets []ReviewTarget) error {
	type filePlan struct {
		clean    string
		full     bool
		keys     map[string]bool
		expected []byte
		hasWrite bool
	}
	order := []string{}
	plans := map[string]*filePlan{}
	for _, t := range targets {
		clean := cleanDiffPath(t.Path)
		if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || filepath.IsAbs(clean) {
			return errors.New("文件路径不合法")
		}
		if plans[clean] == nil {
			plans[clean] = &filePlan{clean: clean, keys: map[string]bool{}}
			order = append(order, clean)
		}
		key := strings.TrimSpace(t.HunkKey)
		if key == "" || key == FileReviewKey {
			plans[clean].full = true
		} else {
			plans[clean].keys[key] = true
		}
	}
	if len(order) == 0 {
		return errors.New("请选择要还原的文件或差异块")
	}
	// 第一阶段：全部只读校验并计算目标内容，任何冲突都在写文件前返回。
	for _, clean := range order {
		plan := plans[clean]
		_, _, _, _, newText, oldOK, newOK, hunks, err := readTaskDiffData(root, snapDir, clean)
		if err != nil {
			return &ReviewConflictError{Path: clean, Reason: "文件已不在本次任务的改动中或无法读取"}
		}
		if plan.full || !oldOK || !newOK {
			// 整个文件恢复：确认文件确实有可恢复的快照或当前文件（校验阶段 readTaskDiffData 已确认）。
			plan.full = true
			continue
		}
		if len(plan.keys) == 0 {
			continue
		}
		currentLines := splitDiffLines(newText)
		type pending struct {
			start int
			end   int
			repl  []string
		}
		selected := make([]pending, 0, len(plan.keys))
		seen := map[string]bool{}
		for _, h := range hunks {
			key := hunkKey(h)
			if !plan.keys[key] || seen[key] {
				continue
			}
			seen[key] = true
			start, _, replacement, verr := validateHunkOnLines(h, currentLines)
			if verr != nil {
				return &ReviewConflictError{Path: clean, HunkKey: key, Header: formatHunkHeader(h), Reason: "文件在查看差异后被其他改动修改"}
			}
			selected = append(selected, pending{start: start, end: start + h.NewCount, repl: replacement})
		}
		for key := range plan.keys {
			if !seen[key] {
				return &ReviewConflictError{Path: clean, HunkKey: key, Reason: "差异块已变化或已被还原"}
			}
		}
		// 从文件尾部往前应用，前面的行号不受影响。
		sort.Slice(selected, func(i, j int) bool { return selected[i].start > selected[j].start })
		next := append([]string{}, currentLines...)
		for _, p := range selected {
			updated := make([]string, 0, len(next)-(p.end-p.start)+len(p.repl))
			updated = append(updated, next[:p.start]...)
			updated = append(updated, p.repl...)
			updated = append(updated, next[p.end:]...)
			next = updated
		}
		plan.expected = []byte(joinDiffLines(next))
		plan.hasWrite = true
	}
	// 第二阶段：统一落盘。整文件恢复走已有快照还原，其余写入校验时算好的内容。
	for _, clean := range order {
		plan := plans[clean]
		if plan.full {
			if err := RestoreSnapshotFile(root, snapDir, clean); err != nil {
				return fmt.Errorf("还原 %s 失败：%v", clean, err)
			}
			continue
		}
		if !plan.hasWrite {
			continue
		}
		full, _, err := Resolve(root, clean)
		if err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if st, serr := os.Stat(full); serr == nil {
			mode = st.Mode()
		}
		if err := os.WriteFile(full, plan.expected, mode); err != nil {
			return fmt.Errorf("写入 %s 失败：%v", clean, err)
		}
	}
	return nil
}

func readTaskFilePair(root, snapDir, rel string) (cleanRel, oldText string, oldOK bool, newText string, newOK bool, err error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", "", false, "", false, errors.New("请指定文件路径")
	}
	clean := filepath.ToSlash(filepath.Clean(rel))
	if clean == "." || strings.HasPrefix(clean, "../") || clean == ".." || filepath.IsAbs(clean) {
		return "", "", false, "", false, errors.New("文件路径不合法")
	}
	oldPath := filepath.Join(snapDir, filepath.FromSlash(clean))
	if raw, rerr := os.ReadFile(oldPath); rerr == nil {
		oldOK, oldText = true, string(raw)
	}
	full, _, rerr := Resolve(root, clean)
	if rerr == nil {
		if st, serr := os.Stat(full); serr == nil && !st.IsDir() {
			if raw, rerr := os.ReadFile(full); rerr == nil {
				newOK, newText = true, string(raw)
			}
		}
	}
	if !oldOK && !newOK {
		return "", "", false, "", false, errors.New("文件不在本次任务改动中")
	}
	return clean, oldText, oldOK, newText, newOK, nil
}

func splitDiffLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(s, "\n")
}

func joinDiffLines(lines []string) string {
	return strings.Join(lines, "\n")
}

// buildUnifiedDiff 计算行级 diff 与按 3 行上下文聚合后的 hunk。
func buildUnifiedDiff(oldText, newText string) ([]diffOp, []diffHunk) {
	ops := lineDiffOps(splitDiffLines(oldText), splitDiffLines(newText))
	changes := make([]int, 0, 8)
	for i, op := range ops {
		if op.kind != ' ' {
			changes = append(changes, i)
		}
	}
	hunks := []diffHunk{}
	for c := 0; c < len(changes); {
		first := changes[c]
		last := first
		c++
		for c < len(changes) && changes[c]-last <= 2*diffContext {
			last = changes[c]
			c++
		}
		start := first - diffContext
		if start < 0 {
			start = 0
		}
		end := last + diffContext + 1
		if end > len(ops) {
			end = len(ops)
		}
		h := diffHunk{Ops: ops[start:end]}
		oldBefore, newBefore := 0, 0
		for _, op := range ops[:start] {
			if op.kind != '+' {
				oldBefore++
			}
			if op.kind != '-' {
				newBefore++
			}
		}
		for _, op := range h.Ops {
			if op.kind != '+' {
				h.OldCount++
			}
			if op.kind != '-' {
				h.NewCount++
			}
		}
		if h.OldCount == 0 {
			h.OldStart = oldBefore
		} else {
			h.OldStart = oldBefore + 1
		}
		if h.NewCount == 0 {
			h.NewStart = newBefore
		} else {
			h.NewStart = newBefore + 1
		}
		hunks = append(hunks, h)
	}
	return ops, hunks
}

func formatHunkHeader(h diffHunk) string {
	return fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.OldStart, h.OldCount, h.NewStart, h.NewCount)
}

func lineDiffOps(a, b []string) []diffOp {
	m, n := len(a), len(b)
	ops := make([]diffOp, 0, m+n)
	// 超大文件退回整段替换，避免 DP 内存膨胀；仍然能显示差异并逐块还原（整个文件为一块）。
	if m*n > 4_000_000 {
		for _, s := range a {
			ops = append(ops, diffOp{kind: '-', text: s})
		}
		for _, s := range b {
			ops = append(ops, diffOp{kind: '+', text: s})
		}
		return ops
	}
	dp := make([][]int32, m+1)
	for i := range dp {
		dp[i] = make([]int32, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	i, j := 0, 0
	for i < m && j < n {
		if a[i] == b[j] {
			ops = append(ops, diffOp{kind: ' ', text: a[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			ops = append(ops, diffOp{kind: '-', text: a[i]})
			i++
		} else {
			ops = append(ops, diffOp{kind: '+', text: b[j]})
			j++
		}
	}
	for ; i < m; i++ {
		ops = append(ops, diffOp{kind: '-', text: a[i]})
	}
	for ; j < n; j++ {
		ops = append(ops, diffOp{kind: '+', text: b[j]})
	}
	return ops
}
