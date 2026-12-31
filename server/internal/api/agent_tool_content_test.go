package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// 文件内容与替换文本首尾的空白/换行必须有语义；早期用 argStr 会 TrimSpace 导致写入丢换行、
// 无法删除末尾换行或保留缩进边界。此回归确保 write/edit 使用原始字符串。
func TestAgentWriteAndEditPreserveWhitespace(t *testing.T) {
	root := t.TempDir()
	out := (&API{}).execAgentTool(context.Background(), root, "write", map[string]any{
		"path": "note.txt", "content": "  第一行\n\n末尾保留\n",
	}, "c1")
	if out.IsError {
		t.Fatalf("write failed: %s", out.Output)
	}
	got, err := os.ReadFile(filepath.Join(root, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "  第一行\n\n末尾保留\n" {
		t.Fatalf("write 未保留首尾空白/换行：%q", string(got))
	}

	out = (&API{}).execAgentTool(context.Background(), root, "edit", map[string]any{
		"path": "note.txt", "old": "末尾保留\n", "new": "末尾保留",
	}, "c2")
	if out.IsError {
		t.Fatalf("edit failed: %s", out.Output)
	}
	got, err = os.ReadFile(filepath.Join(root, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "  第一行\n\n末尾保留" {
		t.Fatalf("edit 未保留边界换行语义：%q", string(got))
	}

	if got := agentToolSummary("remote", map[string]any{"action": "write", "path": "a/b.txt"}); got != "远程写入 a/b.txt" {
		t.Fatalf("remote write summary = %q", got)
	}
	if got := agentToolSummary("remote", map[string]any{"action": "exec", "command": "cat a/b.txt"}); got != "远程执行 cat a/b.txt" {
		t.Fatalf("remote exec summary = %q", got)
	}
}
