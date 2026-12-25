package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// 最近删除：通过接口删除的工作区文件先移入 .badseed/trash/<id>/，可恢复；任务回滚仍走任务快照。
const (
	trashKeepMax = 50
	trashMeta    = "meta.json"
	trashFile    = "file"
)

var ErrTrashConflict = errors.New("原位置已存在同名文件")

type TrashEntry struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	DeletedAt int64  `json:"deleted_at"`
}

func trashRoot(root string) string { return filepath.Join(root, ".badseed", "trash") }

func newTrashID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%d-%s", time.Now().UnixNano(), hex.EncodeToString(b[:]))
}

func validTrashID(id string) bool {
	if id == "" || len(id) > 80 {
		return false
	}
	for _, r := range id {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func pruneTrash(root string, keep int) {
	entries, err := os.ReadDir(trashRoot(root))
	if err != nil {
		return
	}
	list := make([]TrashEntry, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if ent, err := readTrashMeta(filepath.Join(trashRoot(root), e.Name())); err == nil {
			list = append(list, ent)
		}
	}
	if len(list) <= keep {
		return
	}
	sort.Slice(list, func(i, j int) bool { return list[i].DeletedAt > list[j].DeletedAt })
	for _, ent := range list[keep:] {
		_ = os.RemoveAll(filepath.Join(trashRoot(root), ent.ID))
	}
}

func readTrashMeta(dir string) (TrashEntry, error) {
	raw, err := os.ReadFile(filepath.Join(dir, trashMeta))
	if err != nil {
		return TrashEntry{}, err
	}
	var e TrashEntry
	if err := json.Unmarshal(raw, &e); err != nil {
		return TrashEntry{}, err
	}
	if !validTrashID(e.ID) {
		e.ID = filepath.Base(dir)
	}
	return e, nil
}

// TrashFile 把一个工作区文件移入最近删除并返回条目；工作区里该文件随即消失。
func TrashFile(root, rel string) (TrashEntry, error) {
	full, clean, err := Resolve(root, rel)
	if err != nil {
		return TrashEntry{}, err
	}
	if clean == "." || clean == "" {
		return TrashEntry{}, errors.New("需要文件路径")
	}
	st, err := os.Stat(full)
	if err != nil {
		return TrashEntry{}, fmt.Errorf("文件不存在：%s", clean)
	}
	if st.IsDir() {
		return TrashEntry{}, errors.New("只能删除文件，不能删除目录")
	}
	id := newTrashID()
	dir := filepath.Join(trashRoot(root), id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return TrashEntry{}, err
	}
	entry := TrashEntry{ID: id, Path: clean, Name: filepath.Base(clean), Size: st.Size(), DeletedAt: time.Now().Unix()}
	dst := filepath.Join(dir, trashFile)
	if err := os.Rename(full, dst); err != nil {
		// 少数挂载点跨文件系统时退回复制后删除。
		if cerr := copyFile(dst, full, st.Mode()); cerr != nil {
			_ = os.RemoveAll(dir)
			return TrashEntry{}, fmt.Errorf("移入最近删除失败：%v", cerr)
		}
		if rerr := os.Remove(full); rerr != nil {
			_ = os.Remove(dst)
			return TrashEntry{}, fmt.Errorf("移入最近删除失败：%v", rerr)
		}
	}
	raw, _ := json.Marshal(entry)
	if err := os.WriteFile(filepath.Join(dir, trashMeta), raw, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return TrashEntry{}, fmt.Errorf("记录最近删除失败：%v", err)
	}
	pruneTrash(root, trashKeepMax)
	return entry, nil
}

// ListTrash 列出最近删除的文件，最新的在前。
func ListTrash(root string) []TrashEntry {
	entries, err := os.ReadDir(trashRoot(root))
	if err != nil {
		return []TrashEntry{}
	}
	out := make([]TrashEntry, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() || !validTrashID(e.Name()) {
			continue
		}
		if ent, err := readTrashMeta(filepath.Join(trashRoot(root), e.Name())); err == nil {
			ent.ID = e.Name()
			out = append(out, ent)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DeletedAt != out[j].DeletedAt {
			return out[i].DeletedAt > out[j].DeletedAt
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// RestoreTrash 把最近删除里的文件恢复到原路径；原位置已有同名文件时拒绝并保留回收站副本。
func RestoreTrash(root, id string) (TrashEntry, error) {
	if !validTrashID(id) {
		return TrashEntry{}, errors.New("最近删除条目无效")
	}
	dir := filepath.Join(trashRoot(root), id)
	entry, err := readTrashMeta(dir)
	if err != nil {
		return TrashEntry{}, errors.New("最近删除里找不到这个文件")
	}
	entry.ID = id
	src := filepath.Join(dir, trashFile)
	st, err := os.Stat(src)
	if err != nil || st.IsDir() {
		return TrashEntry{}, errors.New("最近删除里的文件已丢失")
	}
	full, clean, err := Resolve(root, entry.Path)
	if err != nil {
		return TrashEntry{}, fmt.Errorf("原路径无效：%s", entry.Path)
	}
	if _, err := os.Lstat(full); err == nil {
		return entry, fmt.Errorf("%w「%s」，回收站副本仍保留，请先移走或重命名现有文件", ErrTrashConflict, clean)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return TrashEntry{}, fmt.Errorf("恢复目录失败：%v", err)
	}
	if err := os.Rename(src, full); err != nil {
		if cerr := copyFile(full, src, st.Mode()); cerr != nil {
			return TrashEntry{}, fmt.Errorf("恢复文件失败：%v", cerr)
		}
		_ = os.Remove(src)
	}
	_ = os.RemoveAll(dir)
	entry.Path = clean
	return entry, nil
}
