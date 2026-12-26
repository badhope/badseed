package api

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"badseed.local/internal/workspace"
)

// runGenerateDocTool 是智能体 generate_doc 工具：复用 docs_service，把对话中整理好的内容直接生成文档产物。
func (a *API) runGenerateDocTool(ctx context.Context, root string, args map[string]any) agentToolOutcome {
	kind := strings.ToLower(strings.TrimSpace(argStr(args, "kind")))
	switch kind {
	case "docx", "pptx", "xlsx", "pdf":
	default:
		return agentToolOutcome{Summary: "生成文档", Output: "kind 只支持 docx / pptx / xlsx / pdf", IsError: true}
	}
	content, _ := args["content"].(string)
	if strings.TrimSpace(content) == "" {
		return agentToolOutcome{Summary: "生成文档", Output: "缺少 content（要写入文档的正文内容）", IsError: true}
	}
	if len([]rune(content)) > 200000 {
		return agentToolOutcome{Summary: "生成文档", Output: "content 超过 20 万字上限，请拆分为多个较小的文档", IsError: true}
	}
	title := strings.TrimSpace(argStr(args, "title"))
	if title == "" {
		title = "Badseed 文档"
	}
	raw, err := a.generateDocumentBytes(ctx, kind, title, content)
	if err != nil {
		return agentToolOutcome{Summary: "生成文档", Output: err.Error(), IsError: true}
	}
	rel := strings.TrimSpace(argStr(args, "path"))
	if rel == "" {
		rel = "outputs/" + documentFileName(title, kind)
	} else if strings.HasSuffix(rel, "/") {
		rel += documentFileName(title, kind)
	}
	full, clean, err := workspace.Resolve(root, rel)
	if err != nil {
		return agentToolOutcome{Summary: "生成文档", Output: err.Error(), IsError: true}
	}
	if clean == "." || workspace.IsReservedPath(clean) {
		return agentToolOutcome{Summary: "生成文档", Output: "不能写入工作区根目录或 .badseed 保留目录，请换一个文件路径", IsError: true}
	}
	if filepath.Ext(clean) == "" {
		rel = rel + "." + kind
		full, clean, err = workspace.Resolve(root, rel)
		if err != nil {
			return agentToolOutcome{Summary: "生成文档", Output: err.Error(), IsError: true}
		}
	}
	if st, serr := os.Stat(full); serr == nil && st.IsDir() {
		return agentToolOutcome{Summary: "生成文档", Output: "目标路径是一个目录，请指定具体文件名", IsError: true}
	}
	if err := workspace.EnsureRoot(root); err != nil {
		return agentToolOutcome{Summary: "生成文档", Output: "工作区不可用：" + err.Error(), IsError: true}
	}
	if err := workspace.CheckWriteQuota(root, full, len(raw)); err != nil {
		return agentToolOutcome{Summary: "生成文档", Output: err.Error(), IsError: true}
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return agentToolOutcome{Summary: "生成文档", Output: "创建输出目录失败：" + err.Error(), IsError: true}
	}
	if err := os.WriteFile(full, raw, 0o644); err != nil {
		return agentToolOutcome{Summary: "生成文档", Output: "写入文档产物失败：" + err.Error(), IsError: true}
	}
	clean = filepath.ToSlash(clean)
	return agentToolOutcome{
		Summary: "生成文档 " + clean,
		Output:  fmt.Sprintf("已生成 %s 文档并写入工作区产物：%s（%d 字节）。\n可在任务产物 / 资料库中打开、下载或继续处理。", kind, clean, len(raw)),
	}
}
