package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 任务改动的行内差异与逐块还原。
// 差异始终以“任务开始前快照 → 当前工作区”为正方向；逐块还原就是把其中一个 hunk 反向应用回当前文件。

const diffContext = 3

type diffOp struct {
	kind byte // ' ' 未变, '+' 新增, '-' 删除
	text string
}

type diffHunk struct {
	OldStart, OldCount int
	NewStart, NewCount int
	Ops                []diffOp
}

// TaskFileDiff 返回某个任务改动文件的统一差异文本与状态（added/modified/deleted）。
func TaskFileDiff(root, snapDir, rel string) (status string, diff string, err error) {
	rel, oldText, oldOK, newText, newOK, err := readTaskFilePair(root, snapDir, rel)
	if err != nil {
		return "", "", err
	}
	switch {
	case !oldOK && newOK:
		status = "added"
	case oldOK && !newOK:
		status = "deleted"
	default:
		status = "modified"
	}
	_, hunks := buildUnifiedDiff(oldText, newText)
	if len(hunks) == 0 {
		return status, "", nil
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
	return status, b.String(), nil
}

// RevertTaskHunk 还原某个 hunk 到任务开始前的内容。
// 新增文件/删除文件没有可局部还原的上下文，直接按整个文件还原；只修改文件按 hunk 精确反向替换。
func RevertTaskHunk(root, snapDir, rel string, hunkIndex int) error {
	rel, oldText, oldOK, newText, newOK, err := readTaskFilePair(root, snapDir, rel)
	if err != nil {
		return err
	}
	if !oldOK || !newOK {
		return RestoreSnapshotFile(root, snapDir, rel)
	}
	_, hunks := buildUnifiedDiff(oldText, newText)
	if hunkIndex < 0 || hunkIndex >= len(hunks) {
		return errors.New("差异块不存在，请刷新差异后重试")
	}
	h := hunks[hunkIndex]
	currentLines := splitDiffLines(newText)
	expected := make([]string, 0, h.NewCount)
	replacement := make([]string, 0, h.OldCount)
	for _, op := range h.Ops {
		if op.kind != '+' {
			replacement = append(replacement, op.text)
		}
		if op.kind != '-' {
			expected = append(expected, op.text)
		}
	}
	if len(expected) != h.NewCount {
		return errors.New("差异块解析失败，请刷新差异后重试")
	}
	start := 0
	if h.NewCount > 0 {
		start = h.NewStart - 1
	} else if h.NewStart > 0 {
		start = h.NewStart
	}
	end := start + h.NewCount
	if start < 0 || end > len(currentLines) || end < start {
		return errors.New("文件内容已变化，请刷新差异后重试")
	}
	for i := range expected {
		if currentLines[start+i] != expected[i] {
			return errors.New("文件内容已变化，请刷新差异后重试")
		}
	}
	next := make([]string, 0, len(currentLines)-len(expected)+len(replacement))
	next = append(next, currentLines[:start]...)
	next = append(next, replacement...)
	next = append(next, currentLines[end:]...)
	full, _, err := Resolve(root, rel)
	if err != nil {
		return err
	}
	mode := os.FileMode(0644)
	if st, serr := os.Stat(full); serr == nil {
		mode = st.Mode()
	}
	return os.WriteFile(full, []byte(joinDiffLines(next)), mode)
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
