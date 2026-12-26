package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"badseed.local/internal/store"
)

const defaultFileQuotaBytes int64 = 1 << 30 // 默认每人 1GB，可用 BS_FILE_QUOTA_MB 调整

// fileQuotaBytes 返回当前部署的单用户上传空间配额。
func (a *API) fileQuotaBytes() int64 {
	if a != nil && a.cfg.FileQuotaMB > 0 {
		return int64(a.cfg.FileQuotaMB) << 20
	}
	return defaultFileQuotaBytes
}

func (a *API) filesDir(userID int64) string {
	return filepath.Join(a.cfg.DataDir, "files", fmt.Sprintf("%d", userID))
}

func kindOf(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return "image"
	case ".pdf":
		return "pdf"
	case ".doc", ".docx":
		return "doc"
	case ".xls", ".xlsx", ".csv":
		return "sheet"
	case ".ppt", ".pptx":
		return "slides"
	case ".md", ".txt", ".html", ".htm":
		return "text"
	}
	return "file"
}

// extractText 把上传的文档/PDF 交给本地 Python 文档服务抽取正文；失败不影响上传本身。
func (a *API) extractText(name string, data []byte) string {
	if a.cfg.DocsURL == "" || len(data) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	u := strings.TrimRight(a.cfg.DocsURL, "/") + "/extract?name=" + url.QueryEscape(name)
	req, err := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(data))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	var out struct {
		Text string `json:"text"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out) != nil {
		return ""
	}
	t := strings.TrimSpace(out.Text)
	if r := []rune(t); len(r) > 200000 {
		t = string(r[:200000])
	}
	return t
}

// cleanUploadName 去掉客户端文件名里的路径、控制字符与超长部分，只保留可展示的安全文件名。
func cleanUploadName(raw string) string {
	raw = strings.ReplaceAll(raw, "\\", "/")
	name := strings.TrimSpace(path.Base(raw))
	name = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name)
	name = strings.Trim(name, ". ")
	if name == "" || name == "/" {
		name = "file"
	}
	if rs := []rune(name); len(rs) > 120 {
		name = string(rs[:120])
	}
	return name
}

var htmlScriptStyleRe = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
var htmlTagRe = regexp.MustCompile(`(?s)<[^>]+>`)

// fallbackExtractText 在文档服务不可用时尽量保留纯文本与网页正文，保证资料库仍可检索。
func fallbackExtractText(name string, data []byte) string {
	if !utf8.Valid(data) {
		return ""
	}
	raw := string(data)
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm":
		raw = htmlScriptStyleRe.ReplaceAllString(raw, " ")
		raw = htmlTagRe.ReplaceAllString(raw, "\n")
		raw = html.UnescapeString(raw)
		lines := strings.Split(raw, "\n")
		out := make([]string, 0, len(lines))
		for _, ln := range lines {
			ln = strings.TrimSpace(strings.Join(strings.Fields(ln), " "))
			if ln != "" {
				out = append(out, ln)
			}
		}
		return strings.TrimSpace(strings.Join(out, "\n"))
	case ".csv", ".txt", ".md", ".json", ".log":
		return strings.TrimSpace(raw)
	}
	return ""
}

func (a *API) saveUserFile(u store.User, name, sessionID string, data []byte) (store.FileRow, error) {
	name = cleanUploadName(name)
	if sessionID != "" {
		if _, err := a.st.GetSession(u.ID, sessionID); err != nil {
			sessionID = ""
		}
	}
	total, _ := a.st.TotalSize(u.ID)
	quota := a.fileQuotaBytes()
	if total+int64(len(data)) > quota {
		return store.FileRow{}, fmt.Errorf("空间不够了：每人 %dMB，已用 %.1fMB", quota>>20, float64(total)/(1<<20))
	}
	dir := a.filesDir(u.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return store.FileRow{}, err
	}
	id := store.NewID()[:16]
	rel := filepath.Join(fmt.Sprintf("%d", u.ID), id+strings.ToLower(filepath.Ext(name)))
	if err := os.WriteFile(filepath.Join(a.cfg.DataDir, "files", rel), data, 0o644); err != nil {
		return store.FileRow{}, err
	}
	kind := kindOf(name)
	text := ""
	if kind == "pdf" || kind == "doc" || kind == "slides" || kind == "sheet" || kind == "text" {
		text = a.extractText(name, data)
	}
	if strings.TrimSpace(text) == "" && (kind == "text" || kind == "sheet") {
		// 文档服务不可用时，纯文本/CSV/HTML 直接兜底抽取
		text = fallbackExtractText(name, data)
	}
	return a.st.AddFile(store.FileRow{ID: id, UserID: u.ID, Name: name, Kind: kind, Size: int64(len(data)), RelPath: rel, SessionID: sessionID, Text: text})
}

func (a *API) handleListFiles(w http.ResponseWriter, r *http.Request, u store.User) {
	files, _ := a.st.ListFiles(u.ID, 100)
	total, _ := a.st.TotalSize(u.ID)
	quota := a.fileQuotaBytes()
	resp := map[string]any{"files": files, "used_bytes": total, "quota_bytes": quota, "retention_days": a.cfg.UploadRetentionDays}
	a.cleanupMu.Lock()
	if a.lastUploadCleanup != nil {
		resp["last_cleanup"] = a.lastUploadCleanup
	}
	a.cleanupMu.Unlock()
	writeJSON(w, 200, resp)
}

func (a *API) handleUploadFile(w http.ResponseWriter, r *http.Request, u store.User) {
	r.Body = http.MaxBytesReader(w, r.Body, a.cfg.MaxUploadBytes+1<<20)
	if err := r.ParseMultipartForm(a.cfg.MaxUploadBytes); err != nil {
		writeErr(w, 400, "文件太大或表单不对")
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "没有收到文件")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, a.cfg.MaxUploadBytes+1))
	if err != nil || int64(len(data)) > a.cfg.MaxUploadBytes {
		writeErr(w, 400, fmt.Sprintf("单个文件不能超过 %dMB", a.cfg.MaxUploadBytes>>20))
		return
	}
	row, err := a.saveUserFile(u, hdr.Filename, r.FormValue("session_id"), data)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"file": row})
}

func (a *API) handleDownloadFile(w http.ResponseWriter, r *http.Request, u store.User) {
	f, err := a.st.GetFile(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "文件不存在")
		return
	}
	p := filepath.Join(a.cfg.DataDir, "files", f.RelPath)
	// inline 只允许图片与原卷 PDF；HTML/SVG 等一律强制下载，避免同源存储型 XSS。
	inline := r.URL.Query().Get("inline") == "1" && (f.Kind == "image" || f.Kind == "pdf")
	if !inline {
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(f.Name))
	}
	if f.Kind == "image" {
		w.Header().Set("Content-Type", mimeForImage(f.Name))
	} else if f.Kind == "pdf" {
		w.Header().Set("Content-Type", "application/pdf")
	}
	if inline {
		// 只允许本站页面内嵌预览（改试卷助手的原卷 PDF），仍拒绝其他站点嵌套。
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
	}
	http.ServeFile(w, r, p)
}

func (a *API) handleDeleteFile(w http.ResponseWriter, r *http.Request, u store.User) {
	f, err := a.st.GetFile(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "文件不存在")
		return
	}
	_ = os.Remove(filepath.Join(a.cfg.DataDir, "files", f.RelPath))
	_ = a.st.DeleteFile(u.ID, f.ID)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleGenerateFile 调本地 Python 文档服务生成 Word / PPT / Excel / PDF，并存进「我的文件」。
func (a *API) handleGenerateFile(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Kind      string `json:"kind"`
		Title     string `json:"title"`
		Content   string `json:"content"`
		SessionID string `json:"session_id"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.Kind = strings.ToLower(strings.TrimSpace(in.Kind))
	switch in.Kind {
	case "docx", "pptx", "xlsx", "pdf":
	default:
		writeErr(w, 400, "kind 只支持 docx / pptx / xlsx / pdf")
		return
	}
	if strings.TrimSpace(in.Content) == "" {
		writeErr(w, 400, "内容不能为空")
		return
	}
	raw, gerr := a.generateDocumentBytes(r.Context(), in.Kind, in.Title, in.Content)
	if gerr != nil {
		if strings.Contains(gerr.Error(), "不可达") || strings.Contains(gerr.Error(), "地址不对") {
			writeErr(w, 502, gerr.Error())
		} else {
			writeErr(w, 500, gerr.Error())
		}
		return
	}
	name := documentFileName(in.Title, in.Kind)
	row, err := a.saveUserFile(u, name, in.SessionID, raw)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"file": row})
}

// handleFileText 返回文件已抽取的正文（用于文件页里的「查看正文」预览，最多 5 万字）。
func (a *API) handleFileText(w http.ResponseWriter, r *http.Request, u store.User) {
	f, err := a.st.GetFile(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "文件不存在")
		return
	}
	text := f.Text
	truncated := false
	rs := []rune(text)
	if len(rs) > 50000 {
		text = string(rs[:50000])
		truncated = true
	}
	writeJSON(w, 200, map[string]any{
		"id": f.ID, "name": f.Name, "text": text,
		"chars": len([]rune(f.Text)), "truncated": truncated,
	})
}

func (a *API) handleFileMeta(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	if _, err := a.st.GetFile(u.ID, id); err != nil {
		writeErr(w, 404, "文件不存在")
		return
	}
	var in struct {
		Tags   string `json:"tags"`
		Folder string `json:"folder"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.UpdateFileMeta(u.ID, id, in.Tags, in.Folder); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	f, _ := a.st.GetFile(u.ID, id)
	writeJSON(w, 200, map[string]any{"file": f})
}

// handleFileReextract 重新解析文件正文，用于文档服务恢复后或解析质检。
func (a *API) handleFileReextract(w http.ResponseWriter, r *http.Request, u store.User) {
	f, err := a.st.GetFile(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "文件不存在")
		return
	}
	p := filepath.Join(a.cfg.DataDir, "files", f.RelPath)
	data, err := os.ReadFile(p)
	if err != nil {
		writeErr(w, 500, "读取文件失败")
		return
	}
	text := a.extractText(f.Name, data)
	if strings.TrimSpace(text) == "" && (f.Kind == "text" || f.Kind == "sheet") {
		text = fallbackExtractText(f.Name, data)
	}
	if strings.TrimSpace(text) == "" {
		writeErr(w, 422, "没有解析出正文：该文件可能是扫描件、加密文档或格式暂不支持；图片可点「识别文字」走 OCR")
		return
	}
	if err := a.st.UpdateFileText(u.ID, f.ID, text); err != nil {
		writeErr(w, 500, "保存正文失败")
		return
	}
	writeJSON(w, 200, map[string]any{"file_id": f.ID, "name": f.Name, "chars": len([]rune(text)), "text": text})
}

// handleBulkFiles 对资料库选中文件批量修改目录/标签或删除，索引随存储层自动更新。
func (a *API) handleBulkFiles(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		IDs      []string `json:"ids"`
		Action   string   `json:"action"`
		Folder   *string  `json:"folder"`
		Tags     *string  `json:"tags"`
		TagsMode string   `json:"tags_mode"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if in.Action == "" {
		in.Action = "meta"
	}
	if in.Action != "meta" && in.Action != "delete" {
		writeErr(w, 400, "action 只支持 meta / delete")
		return
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(in.IDs))
	for _, id := range in.IDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		writeErr(w, 400, "请先选择文件")
		return
	}
	if len(ids) > 200 {
		writeErr(w, 400, "一次最多处理 200 个文件")
		return
	}
	if in.Action == "meta" && in.Folder == nil && in.Tags == nil {
		writeErr(w, 400, "没有要修改的目录或标签")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(in.TagsMode))
	if mode == "" {
		mode = "replace"
	}
	if mode != "replace" && mode != "append" && mode != "remove" {
		writeErr(w, 400, "tags_mode 只支持 replace / append / remove")
		return
	}
	updated, deleted, skipped := 0, 0, 0
	for _, id := range ids {
		f, err := a.st.GetFile(u.ID, id)
		if err != nil {
			skipped++
			continue
		}
		if in.Action == "delete" {
			_ = os.Remove(filepath.Join(a.cfg.DataDir, "files", f.RelPath))
			if err := a.st.DeleteFile(u.ID, id); err != nil {
				skipped++
				continue
			}
			deleted++
			continue
		}
		folder := f.Folder
		if in.Folder != nil {
			folder = strings.TrimSpace(*in.Folder)
			if len([]rune(folder)) > 60 {
				writeErr(w, 400, "目录名最多 60 字")
				return
			}
		}
		tags := f.Tags
		if in.Tags != nil {
			tags = mergeFileTags(f.Tags, *in.Tags, mode)
		}
		if err := a.st.UpdateFileMeta(u.ID, id, tags, folder); err != nil {
			skipped++
			continue
		}
		updated++
	}
	writeJSON(w, 200, map[string]any{"ok": true, "updated": updated, "deleted": deleted, "skipped": skipped})
}

func splitFileTags(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '，' || r == ';' || r == '；' || r == '\n' || r == '\t' })
	out := []string{}
	seen := map[string]bool{}
	for _, f := range fields {
		f = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(f), "#"))
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

func mergeFileTags(current, input, mode string) string {
	cur := splitFileTags(current)
	next := splitFileTags(input)
	switch mode {
	case "append":
		seen := map[string]bool{}
		for _, t := range cur {
			seen[t] = true
		}
		for _, t := range next {
			if !seen[t] {
				seen[t] = true
				cur = append(cur, t)
			}
		}
	case "remove":
		drop := map[string]bool{}
		for _, t := range next {
			drop[t] = true
		}
		kept := cur[:0]
		for _, t := range cur {
			if !drop[t] {
				kept = append(kept, t)
			}
		}
		cur = kept
	default:
		cur = next
	}
	if len(cur) > 12 {
		cur = cur[:12]
	}
	return strings.Join(cur, ",")
}

// generateDocumentBytes 复用本地 docs_service 的 /generate 接口，把结构化文本转成 docx / pptx / xlsx / pdf 字节。
// 前端「生成文档」入口与智能体 generate_doc 工具共用这一份实现。
func (a *API) generateDocumentBytes(ctx context.Context, kind, title, content string) ([]byte, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	switch kind {
	case "docx", "pptx", "xlsx", "pdf":
	default:
		return nil, fmt.Errorf("kind 只支持 docx / pptx / xlsx / pdf")
	}
	if strings.TrimSpace(content) == "" {
		return nil, fmt.Errorf("内容不能为空")
	}
	base := strings.TrimRight(strings.TrimSpace(a.cfg.DocsURL), "/")
	if base == "" {
		return nil, fmt.Errorf("文档服务地址不对：未配置 BS_DOCS_URL")
	}
	payload, _ := json.Marshal(map[string]any{"kind": kind, "title": title, "content": content})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/generate", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("文档服务地址不对：%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	cli := &http.Client{Timeout: 60 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("文档服务没启动或不可达：%v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("文档生成失败：%s", strings.TrimSpace(string(raw)))
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("文档服务返回了空文件")
	}
	return raw, nil
}

// documentFileName 由标题与格式得到安全文件名（保留扩展名，替换路径分隔符与控制字符）。
func documentFileName(title, kind string) string {
	name := strings.TrimSpace(title)
	if name == "" {
		name = "badseed-" + time.Now().Format("20060102-150405")
	}
	name = strings.NewReplacer("/", "_", "\\", "_", "\n", " ", "\r", " ").Replace(name)
	if !strings.HasSuffix(strings.ToLower(name), "."+kind) {
		name += "." + kind
	}
	return name
}
