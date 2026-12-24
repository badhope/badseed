package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"badseed.local/internal/store"
)

const fileQuotaBytes int64 = 1 << 30 // 每人 1GB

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
	case ".md", ".txt":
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

func (a *API) saveUserFile(u store.User, name, sessionID string, data []byte) (store.FileRow, error) {
	name = cleanUploadName(name)
	if sessionID != "" {
		if _, err := a.st.GetSession(u.ID, sessionID); err != nil {
			sessionID = ""
		}
	}
	total, _ := a.st.TotalSize(u.ID)
	if total+int64(len(data)) > fileQuotaBytes {
		return store.FileRow{}, fmt.Errorf("空间不够了：每人 1GB，已用 %.1fMB", float64(total)/(1<<20))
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
		// 文档服务不可用时，纯文本/CSV 直接按 UTF-8 读取兜底
		if utf8.Valid(data) {
			text = strings.TrimSpace(string(data))
		}
	}
	return a.st.AddFile(store.FileRow{ID: id, UserID: u.ID, Name: name, Kind: kind, Size: int64(len(data)), RelPath: rel, SessionID: sessionID, Text: text})
}

func (a *API) handleListFiles(w http.ResponseWriter, r *http.Request, u store.User) {
	files, _ := a.st.ListFiles(u.ID, 100)
	total, _ := a.st.TotalSize(u.ID)
	writeJSON(w, 200, map[string]any{"files": files, "used_bytes": total, "quota_bytes": fileQuotaBytes})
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
	payload, _ := json.Marshal(map[string]any{"kind": in.Kind, "title": in.Title, "content": in.Content})
	req, err := http.NewRequestWithContext(r.Context(), "POST", strings.TrimRight(a.cfg.DocsURL, "/")+"/generate", bytes.NewReader(payload))
	if err != nil {
		writeErr(w, 500, "文档服务地址不对")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	cli := &http.Client{Timeout: 60 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		writeErr(w, 502, "文档服务没启动或不可达")
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode != 200 {
		writeErr(w, 500, "文档生成失败："+strings.TrimSpace(string(raw)))
		return
	}
	name := strings.TrimSpace(in.Title)
	if name == "" {
		name = "badseed-" + time.Now().Format("20060102-150405")
	}
	name = strings.NewReplacer("/", "_", "\\", "_", "\n", " ").Replace(name)
	if !strings.HasSuffix(strings.ToLower(name), "."+in.Kind) {
		name += "." + in.Kind
	}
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
	if strings.TrimSpace(text) == "" && (f.Kind == "text" || f.Kind == "sheet") && utf8.Valid(data) {
		text = strings.TrimSpace(string(data))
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
