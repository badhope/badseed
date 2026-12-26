package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/workspace"
)

func TestGenerateDocToolWritesWorkspaceArtifact(t *testing.T) {
	a, u, _ := newAgentTestAPI(t)
	var gotKind, gotTitle, gotContent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/generate" {
			http.NotFound(w, r)
			return
		}
		var in struct {
			Kind    string `json:"kind"`
			Title   string `json:"title"`
			Content string `json:"content"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		gotKind, gotTitle, gotContent = in.Kind, in.Title, in.Content
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("PK\x03\x04fake-" + in.Kind))
	}))
	defer srv.Close()
	a.cfg.DocsURL = srv.URL
	root := workspace.Root(a.cfg.DataDir, u.ID)
	if err := workspace.EnsureRoot(root); err != nil {
		t.Fatal(err)
	}

	out := a.execAgentTool(context.Background(), root, "generate_doc", map[string]any{
		"kind": "docx", "title": "周报 / 测试", "content": "# 标题\n- 要点一\n- 要点二",
	}, "call_doc")
	if out.IsError {
		t.Fatalf("generate_doc 失败：%s", out.Output)
	}
	if gotKind != "docx" || gotTitle != "周报 / 测试" || !strings.Contains(gotContent, "要点一") {
		t.Fatalf("文档服务收到的参数异常：kind=%q title=%q content=%q", gotKind, gotTitle, gotContent)
	}
	wantPath := filepath.Join(root, "outputs", "周报 _ 测试.docx")
	raw, err := os.ReadFile(wantPath)
	if err != nil || string(raw) != "PK\x03\x04fake-docx" {
		t.Fatalf("默认输出文件异常：%v %q", err, string(raw))
	}
	if !strings.Contains(out.Output, "outputs/周报 _ 测试.docx") {
		t.Fatalf("工具输出缺少产物路径：%s", out.Output)
	}

	// 自定义路径 + 自动补扩展名
	out = a.execAgentTool(context.Background(), root, "generate_doc", map[string]any{
		"kind": "pdf", "title": "计划", "content": "# 计划\n1. 步骤", "path": "reports/交付计划",
	}, "call_doc2")
	if out.IsError {
		t.Fatalf("自定义路径生成失败：%s", out.Output)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "reports", "交付计划.pdf")); err != nil || string(raw) != "PK\x03\x04fake-pdf" {
		t.Fatalf("自定义路径产物异常：%v %q", err, string(raw))
	}

	// 非法格式、空内容与保留目录必须拒绝
	for _, args := range []map[string]any{
		{"kind": "exe", "content": "x"},
		{"kind": "docx", "content": "   "},
		{"kind": "docx", "content": "x", "path": ".badseed/evil.docx"},
		{"kind": "docx", "content": "x", "path": "../escape.docx"},
	} {
		if bad := a.execAgentTool(context.Background(), root, "generate_doc", args, "bad"); !bad.IsError {
			t.Fatalf("非法 generate_doc 参数应被拒绝：%+v -> %s", args, bad.Output)
		}
	}
}
