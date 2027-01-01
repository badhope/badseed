package api

import (
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

var previewCSSURLRe = regexp.MustCompile(`(?i)url\((['"]?)(/[^)'"]*)`)

// previewRewriteCSS 改写 CSS 里的根相对 url(...)；CSS 语法不是 HTML，保持轻量正则处理。
func previewRewriteCSS(s, prefix string) string {
	return previewCSSURLRe.ReplaceAllStringFunc(s, func(m string) string {
		rest := m[4:] // 跳过 "url("
		quote := ""
		if strings.HasPrefix(rest, `"`) || strings.HasPrefix(rest, `'`) {
			quote = rest[:1]
			rest = rest[1:]
		}
		if strings.HasPrefix(rest, "//") {
			return m
		}
		return "url(" + quote + prefix + rest
	})
}

// previewRewriteHTML 用标准 HTML 解析器改写根相对 src/href/action，并在 head 注入 <base>。
// 相比正则替换，不会误改 <script>/<style>/注释里的文本，也能正确处理单引号、无引号与实体转义。
func previewRewriteHTML(s, prefix string) string {
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return s
	}
	var head *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if n.Data == "head" && head == nil {
				head = n
			}
			for i := range n.Attr {
				switch strings.ToLower(n.Attr[i].Key) {
				case "src", "href", "action":
					v := n.Attr[i].Val
					if strings.HasPrefix(v, "/") && !strings.HasPrefix(v, "//") {
						n.Attr[i].Val = prefix + v
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if head != nil {
		base := &html.Node{Type: html.ElementNode, Data: "base", Attr: []html.Attribute{{Key: "href", Val: prefix + "/"}}}
		if head.FirstChild != nil {
			head.InsertBefore(base, head.FirstChild)
		} else {
			head.AppendChild(base)
		}
	}
	var b strings.Builder
	if err := html.Render(&b, doc); err != nil {
		return s
	}
	return b.String()
}

var previewHTTPClient = &http.Client{
	Timeout: 20 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// handleWorkspacePreview 把本工作区终端检测到的本地开发服务器反向代理到同源路径
// /api/workspace/preview/<port>/...，供工作区内的实时预览使用。
// 只允许预览本工作区终端命令/日志里出现且确实监听在 127.0.0.1 的端口，避免变成任意内网代理。
func (a *API) handleWorkspacePreview(w http.ResponseWriter, r *http.Request, u store.User) {
	// 全局安全头默认禁止被任何页面嵌入；实时预览需要允许同源工作区页面用 iframe 加载。
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'; object-src 'none'; base-uri 'self'")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	portStr := r.PathValue("port")
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1024 || port > 65535 {
		writeErr(w, 400, "端口不合法")
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	if !workspace.TerminalAllowsPreviewPort(root, port) {
		writeErr(w, 403, "只能预览本工作区终端里检测到的本地端口；请先在终端启动服务（例如 npm run dev 或 python3 -m http.server 8000）")
		return
	}
	prefix := "/api/workspace/preview/" + portStr
	esc := r.URL.EscapedPath()
	if esc == prefix {
		http.Redirect(w, r, prefix+"/", http.StatusFound)
		return
	}
	if !strings.HasPrefix(esc, prefix+"/") {
		http.NotFound(w, r)
		return
	}
	rel := strings.TrimPrefix(esc, prefix)
	target := "http://127.0.0.1:" + portStr + rel
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	var body io.Reader
	if r.Body != nil {
		body = io.LimitReader(r.Body, 2<<20)
	}
	up, err := http.NewRequestWithContext(r.Context(), r.Method, target, body)
	if err != nil {
		writeErr(w, 502, "预览请求构造失败")
		return
	}
	// 不把用户的 Badseed 登录 Cookie / Authorization 转发给工作区里的本地服务。
	for _, h := range []string{"Accept", "Content-Type", "User-Agent"} {
		if v := r.Header.Get(h); v != "" {
			up.Header.Set(h, v)
		}
	}
	up.Header.Set("Accept-Encoding", "identity")
	resp, err := previewHTTPClient.Do(up)
	if err != nil {
		writeErr(w, 502, "本地服务暂时无法连接（可能还在启动，或已停止）")
		return
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	loc := resp.Header.Get("Location")
	if strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
		w.Header().Set("Location", prefix+loc)
	} else if loc != "" {
		w.Header().Set("Location", loc)
	}
	if ct != "" {
		lower := strings.ToLower(ct)
		if strings.HasPrefix(lower, "text/") && !strings.Contains(lower, "charset") {
			ct += "; charset=utf-8"
		}
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	lowerCT := strings.ToLower(ct)
	rewriteHTML := strings.Contains(lowerCT, "text/html")
	rewriteCSS := strings.Contains(lowerCT, "text/css")
	if rewriteHTML || rewriteCSS {
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if rerr != nil {
			writeErr(w, 502, "读取本地服务响应失败")
			return
		}
		out := string(raw)
		if rewriteHTML {
			out = previewRewriteHTML(out, prefix)
		} else if rewriteCSS {
			out = previewRewriteCSS(out, prefix)
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.WriteString(w, out)
		return
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
