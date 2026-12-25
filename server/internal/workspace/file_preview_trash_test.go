package workspace

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestInspectFileTextTruncationAndBinaryHex(t *testing.T) {
	root := t.TempDir()
	// 大文本超过 1KB 预览上限时截断且保持合法 UTF-8。
	large := strings.Repeat("中文行内容\n", 300)
	if err := os.WriteFile(filepath.Join(root, "large.txt"), []byte(large), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err := InspectFile(root, "large.txt", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Kind != "text" || !meta.Truncated || meta.Size != int64(len(large)) || meta.PreviewBytes > 1024 || meta.LineCount == 0 {
		t.Fatalf("unexpected text preview meta: %+v", meta)
	}
	if !utf8.ValidString(meta.Preview) {
		t.Fatalf("truncated preview must stay valid UTF-8")
	}
	if !strings.HasPrefix(large, meta.Preview) {
		t.Fatalf("preview should be a prefix of original")
	}

	// 二进制文件返回十六进制摘要而非乱码。
	bin := append([]byte{0x00, 0x01, 0x02, 'A', 'B', 0xff}, bytes.Repeat([]byte{0x7f}, 300)...)
	if err := os.WriteFile(filepath.Join(root, "data.bin"), bin, 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err = InspectFile(root, "data.bin", 0)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Kind != "binary" || !meta.Binary || len(meta.HexDump) == 0 || !meta.Truncated {
		t.Fatalf("unexpected binary preview meta: %+v", meta)
	}
	if !strings.Contains(meta.HexDump[0], "00000000") || !strings.Contains(meta.HexDump[0], "00 01 02 41 42 ff") || !strings.Contains(meta.HexDump[0], "|...AB.") {
		t.Fatalf("unexpected hex dump: %v", meta.HexDump)
	}

	// 图片/PDF 只返回类型与大小，不读正文；未知扩展名的文本也可预览。
	png := append([]byte{0x89, 'P', 'N', 'G'}, make([]byte, 64)...)
	if err := os.WriteFile(filepath.Join(root, "pic.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err = InspectFile(root, "pic.png", 0)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Kind != "image" || meta.MIME != "image/png" || meta.Size != int64(len(png)) || meta.Preview != "" {
		t.Fatalf("unexpected image meta: %+v", meta)
	}
	if err := os.WriteFile(filepath.Join(root, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err = InspectFile(root, "Dockerfile", 0)
	if err != nil || meta.Kind != "text" || !strings.Contains(meta.Preview, "FROM scratch") {
		t.Fatalf("unknown text ext should preview as text: %+v err=%v", meta, err)
	}
	// 扩展名像文本但内容含 NUL，应降级为二进制摘要。
	if err := os.WriteFile(filepath.Join(root, "fake.txt"), []byte{'h', 'i', 0, 'x'}, 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err = InspectFile(root, "fake.txt", 0)
	if err != nil || meta.Kind != "binary" || len(meta.HexDump) == 0 {
		t.Fatalf("fake text should downgrade to binary: %+v err=%v", meta, err)
	}
	if _, err := InspectFile(root, ".badseed/secrets", 0); err == nil {
		t.Fatal("reserved path must be rejected")
	}
}

func TestTrashFileListRestoreAndConflict(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "draft.md"), []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry, err := TrashFile(root, "notes/draft.md")
	if err != nil {
		t.Fatalf("trash: %v", err)
	}
	if entry.Path != "notes/draft.md" || entry.Size != int64(len("keep me")) || entry.ID == "" {
		t.Fatalf("unexpected trash entry: %+v", entry)
	}
	if _, err := os.Stat(filepath.Join(root, "notes", "draft.md")); !os.IsNotExist(err) {
		t.Fatalf("file should leave workspace after trash, err=%v", err)
	}
	list := ListTrash(root)
	if len(list) != 1 || list[0].ID != entry.ID || list[0].Path != "notes/draft.md" {
		t.Fatalf("unexpected trash list: %+v", list)
	}
	// 原位置被同名文件占用时必须拒绝恢复（冲突提示），且回收站副本保留。
	if err := os.WriteFile(filepath.Join(root, "notes", "draft.md"), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreTrash(root, entry.ID); !errors.Is(err, ErrTrashConflict) || !strings.Contains(err.Error(), "已存在同名文件") {
		t.Fatalf("expected trash conflict, got %v", err)
	}
	if len(ListTrash(root)) != 1 {
		t.Fatal("trash entry should be kept on conflict")
	}
	if err := os.Remove(filepath.Join(root, "notes", "draft.md")); err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreTrash(root, entry.ID)
	if err != nil || restored.Path != "notes/draft.md" {
		t.Fatalf("restore: %+v err=%v", restored, err)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "notes", "draft.md"))
	if string(raw) != "keep me" {
		t.Fatalf("restored content mismatch: %q", raw)
	}
	if len(ListTrash(root)) != 0 {
		t.Fatal("trash entry should be removed after restore")
	}
	if _, err := TrashFile(root, ".badseed/trash"); err == nil {
		t.Fatal("reserved path must not be trashable")
	}
	if _, err := TrashFile(root, "notes"); err == nil || !strings.Contains(err.Error(), "不能删除目录") {
		t.Fatalf("directory should be rejected, got %v", err)
	}
	if _, err := RestoreTrash(root, "../escape"); err == nil {
		t.Fatal("invalid trash id must be rejected")
	}
}
