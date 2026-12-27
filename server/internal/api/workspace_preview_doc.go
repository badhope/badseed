package api

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"badseed.local/internal/store"
)

const (
	previewDocTTL     = 15 * time.Minute
	previewDocMaxSize = 4 << 20
)

type workspacePreviewDoc struct {
	html      string
	expiresAt time.Time
}

// handleWorkspacePreviewDocPut 为工作区 HTML 预览签发一个短期、不可猜测的沙箱地址。
// 这样主站可以启用严格 script-src 'self'，预览里的用户脚本在独立不透明源文档中运行。
func (a *API) handleWorkspacePreviewDocPut(w http.ResponseWriter, r *http.Request, u store.User) {
	if !limiter.allow("preview-doc:"+fmt.Sprint(u.ID), 12, 5*time.Minute) {
		rateLimited(w, "预览创建太频繁，请稍后再试")
		return
	}
	var in struct {
		HTML string `json:"html"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, previewDocMaxSize+(1<<20))).Decode(&in); err != nil || strings.TrimSpace(in.HTML) == "" {
		writeErr(w, 400, "预览内容为空或过大")
		return
	}
	if len(in.HTML) > previewDocMaxSize {
		writeErr(w, 413, "预览内容超过 4MB，请精简后再试")
		return
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		writeErr(w, 500, "生成预览地址失败")
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now()
	// 顺手清掉过期预览，避免长时间运行后内存累积。
	a.previewDocs.Range(func(k, v any) bool {
		if d, ok := v.(workspacePreviewDoc); ok && now.After(d.expiresAt) {
			a.previewDocs.Delete(k)
		}
		return true
	})
	a.previewDocs.Store(token, workspacePreviewDoc{html: in.HTML, expiresAt: now.Add(previewDocTTL)})
	writeJSON(w, 200, map[string]any{"url": "/api/workspace/preview-doc/" + token, "expires_in": int(previewDocTTL.Seconds())})
}

// handleWorkspacePreviewDocGet 返回预览文档。token 即短期能力凭证，不依赖 Cookie，便于新窗口打开。
func (a *API) handleWorkspacePreviewDocGet(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("id")
	v, ok := a.previewDocs.Load(token)
	if !ok {
		a.writePreviewExpired(w, http.StatusGone, "预览已过期", "请回到工作区重新打开这个文件。")
		return
	}
	doc, ok := v.(workspacePreviewDoc)
	if !ok || time.Now().After(doc.expiresAt) {
		a.previewDocs.Delete(token)
		a.writePreviewExpired(w, http.StatusGone, "预览已过期", "请回到工作区重新打开这个文件。")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Referrer-Policy", "no-referrer")
	// 允许预览页面自己的脚本和外部资源，但强制放进不透明源沙箱，并只允许本站嵌入。
	// 响应头里的 sandbox 同时保护“在新窗口打开”的情况。
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-modals allow-forms allow-popups allow-downloads; frame-ancestors 'self'; default-src 'none'; style-src 'unsafe-inline' https: data:; script-src 'unsafe-inline' 'unsafe-eval' https: blob:; img-src * data: blob:; font-src * data:; media-src * data: blob:; connect-src https: http:; frame-src https: http:")
	_, _ = io.WriteString(w, doc.html)
}

func (a *API) writePreviewExpired(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>`+title+`</title><style>body{margin:0;background:#07110D;color:#F3E9D2;font:15px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh}div{text-align:center;padding:24px}b{font-size:18px;color:#C8F36A}p{color:#B9C6B2}</style><div><b>`+title+`</b><p>`+detail+`</p></div></html>`)
}
