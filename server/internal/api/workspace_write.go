package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func (a *API) workspaceWriteTarget(root, rel string) (string, string, error) {
	_ = workspace.EnsureRoot(root)
	full, clean, err := workspace.Resolve(root, rel)
	if err != nil {
		return "", "", err
	}
	if clean == "." {
		return "", "", errors.New("需要文件路径")
	}
	if workspace.IsReservedPath(clean) {
		return "", "", errors.New(".badseed 是保留目录，不能通过接口改写")
	}
	return full, filepath.ToSlash(clean), nil
}

// handleWorkspaceFileWrite 写入/覆盖工作区文件。
// 两种传参：?path=xxx 请求体为原始字节；或 JSON {"path":"xxx","content":"文本"}。
func (a *API) handleWorkspaceFileWrite(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	var rel, content string
	if qp := strings.TrimSpace(r.URL.Query().Get("path")); qp != "" {
		rel = qp
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20+1))
		if err != nil {
			writeErr(w, 400, "读取请求内容失败")
			return
		}
		if len(raw) > 4<<20 {
			writeErr(w, 413, "写入内容超过 4MB")
			return
		}
		content = string(raw)
	} else {
		var in struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 6<<20)).Decode(&in); err != nil {
			writeErr(w, 400, "参数错误：请传 ?path= 或 JSON {\"path\",\"content\"}")
			return
		}
		rel, content = in.Path, in.Content
	}
	full, clean, err := a.workspaceWriteTarget(root, rel)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if st, e := os.Stat(full); e == nil && st.IsDir() {
		writeErr(w, 400, "目标是一个目录，不能当文件写入")
		return
	}
	if err := workspace.CheckWriteQuota(root, full, len(content)); err != nil {
		writeErr(w, 413, err.Error())
		return
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		writeErr(w, 500, "创建目录失败")
		return
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		writeErr(w, 500, "写入失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": clean, "size": len(content)})
}

// handleWorkspaceFileDelete 删除工作区里的单个文件（不删目录、不碰 .badseed）。
func (a *API) handleWorkspaceFileDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	full, clean, err := a.workspaceWriteTarget(root, r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	st, err := os.Stat(full)
	if err != nil {
		writeErr(w, 404, "文件不存在")
		return
	}
	if st.IsDir() {
		writeErr(w, 400, "只能删除文件，不能删除目录")
		return
	}
	if err := os.Remove(full); err != nil {
		writeErr(w, 500, "删除失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": clean})
}

// handleWorkspaceUpload 上传文件到工作区（multipart 字段 file，可选 path 目标路径或目录前缀）。
func (a *API) handleWorkspaceUpload(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		writeErr(w, 400, "上传内容不合法或超过 10MB")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "缺少上传文件字段 file")
		return
	}
	defer file.Close()
	target := strings.TrimSpace(r.FormValue("path"))
	name := filepath.Base(strings.ReplaceAll(hdr.Filename, "\\", "/"))
	if name == "" || name == "." || name == "/" {
		writeErr(w, 400, "文件名不合法")
		return
	}
	if target == "" {
		target = name
	} else if strings.HasSuffix(target, "/") {
		target = filepath.ToSlash(filepath.Join(target, name))
	} else if st, e := os.Stat(filepath.Join(root, filepath.FromSlash(target))); e == nil && st.IsDir() {
		target = filepath.ToSlash(filepath.Join(target, name))
	}
	data, err := io.ReadAll(io.LimitReader(file, 10<<20+1))
	if err != nil || len(data) > 10<<20 {
		writeErr(w, 413, "文件超过 10MB")
		return
	}
	full, clean, err := a.workspaceWriteTarget(root, target)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := workspace.CheckWriteQuota(root, full, len(data)); err != nil {
		writeErr(w, 413, err.Error())
		return
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		writeErr(w, 500, "创建目录失败")
		return
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		writeErr(w, 500, "保存文件失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": clean, "size": len(data)})
}
