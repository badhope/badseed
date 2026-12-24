package workspace

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// VersionInfo 是一次逐编辑版本快照的元信息；Seq=0 表示任务开始前的基线。
type VersionInfo struct {
	Seq       int    `json:"seq"`
	Label     string `json:"label"`
	CreatedAt int64  `json:"created_at"`
	Baseline  bool   `json:"baseline,omitempty"`
}

type versionMeta struct {
	Seq       int    `json:"seq"`
	Label     string `json:"label"`
	CreatedAt int64  `json:"created_at"`
}

func versionsRoot(root string) string { return filepath.Join(root, ".badseed", "versions") }

// VersionDir 返回某任务某个编辑版本的快照目录。
func VersionDir(root, taskID string, seq int) string {
	return filepath.Join(versionsRoot(root), taskID, fmt.Sprintf("%04d", seq))
}

// SaveVersion 把当前工作区保存为一次逐编辑版本（在文件发生改动后调用）。
// 每个任务最多保留 30 个版本，超出时删除最旧的。
func SaveVersion(root, taskID string, seq int, label string) error {
	if taskID == "" || seq <= 0 {
		return fmt.Errorf("版本参数不合法")
	}
	dir := VersionDir(root, taskID, seq)
	if err := Snapshot(root, dir); err != nil {
		return err
	}
	meta, _ := json.Marshal(versionMeta{Seq: seq, Label: label, CreatedAt: time.Now().Unix()})
	_ = os.WriteFile(filepath.Join(dir, ".meta.json"), meta, 0o644)
	// 清理超出上限的旧版本
	base := filepath.Join(versionsRoot(root), taskID)
	entries, _ := os.ReadDir(base)
	seqs := []int{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		n, err := strconv.Atoi(strings.TrimLeft(e.Name(), "0"))
		if err != nil {
			continue
		}
		seqs = append(seqs, n)
	}
	sort.Ints(seqs)
	for len(seqs) > 30 {
		_ = os.RemoveAll(VersionDir(root, taskID, seqs[0]))
		seqs = seqs[1:]
	}
	return nil
}

// ListVersions 列出任务已保存的逐编辑版本，按 Seq 升序。
func ListVersions(root, taskID string) []VersionInfo {
	base := filepath.Join(versionsRoot(root), taskID)
	entries, err := os.ReadDir(base)
	if err != nil {
		return []VersionInfo{}
	}
	out := []VersionInfo{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		seq, err := strconv.Atoi(e.Name())
		if err != nil || seq <= 0 {
			continue
		}
		info := VersionInfo{Seq: seq, Label: "文件改动"}
		if raw, err := os.ReadFile(filepath.Join(base, e.Name(), ".meta.json")); err == nil {
			var m versionMeta
			if json.Unmarshal(raw, &m) == nil {
				if m.Label != "" {
					info.Label = m.Label
				}
				info.CreatedAt = m.CreatedAt
			}
		}
		if info.CreatedAt == 0 {
			if st, err := e.Info(); err == nil {
				info.CreatedAt = st.ModTime().Unix()
			}
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// RestoreVersion 把工作区恢复到某个逐编辑版本（Seq=0 使用任务开始前的快照）。
func RestoreVersion(root, taskID string, seq int) error {
	var dir string
	if seq == 0 {
		dir = SnapshotDir(root, taskID)
	} else {
		dir = VersionDir(root, taskID, seq)
	}
	if _, err := os.Stat(filepath.Join(dir, ".manifest")); err != nil {
		if _, err2 := os.Stat(dir); err2 != nil {
			return fmt.Errorf("版本不存在")
		}
	}
	return RestoreSnapshot(root, dir)
}

// PruneVersions 删除不在保留集合里的任务版本目录。
func PruneVersions(root string, keep map[string]bool) int {
	dir := versionsRoot(root)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if !e.IsDir() || keep[e.Name()] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err == nil {
			removed++
		}
	}
	return removed
}
