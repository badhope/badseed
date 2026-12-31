package api

import (
	"fmt"
	"html"
	"net/http"
)

// writePublicNoticePage 统一公开分享/反馈页的维护、限流与失效提示，
// 使用与主站一致的中性色提示页，避免散落各处的无样式白底提示页。
func writePublicNoticePage(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title><style>body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#FAFAFA;color:#171717;font-family:-apple-system,BlinkMacSystemFont,"PingFang SC","Microsoft YaHei",sans-serif}main{max-width:520px;margin:24px;padding:28px 26px;background:#fff;border:1px solid rgba(10,10,10,.10);border-radius:14px;text-align:center}h1{font-size:20px;margin:0 0 10px;color:#171717}p{margin:0;color:#6B6B6B;font-size:14px;line-height:1.7}</style></head><body><main><h1>%s</h1><p>%s</p></main></body></html>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(detail))
}
