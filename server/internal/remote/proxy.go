package remote

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HTTPPreviewClient 返回一个通过 SSH direct-tcpip 访问远端 127.0.0.1:port 的 HTTP 客户端。
func (c *Client) HTTPPreviewClient(port int) *http.Client {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return c.ssh.Dial(network, addr)
		},
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		DisableCompression:    false,
	}
	return &http.Client{Transport: tr, Timeout: 30 * time.Second}
}

// ProxyRemoteHTTP 把当前请求转发到远端 127.0.0.1:port，不转发 Badseed 登录 Cookie / Authorization 与远端 Set-Cookie。
func ProxyRemoteHTTP(c *Client, port int, w http.ResponseWriter, r *http.Request, prefix string) {
	if port < 1 || port > 65535 {
		http.Error(w, "端口不合法", http.StatusBadRequest)
		return
	}
	esc := r.URL.EscapedPath()
	if esc == prefix {
		http.Redirect(w, r, prefix+"/", http.StatusFound)
		return
	}
	rel := strings.TrimPrefix(esc, prefix)
	target := "http://127.0.0.1:" + strconv.Itoa(port) + rel
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	var body io.Reader
	if r.Body != nil {
		body = io.LimitReader(r.Body, 2<<20)
	}
	up, err := http.NewRequestWithContext(r.Context(), r.Method, target, body)
	if err != nil {
		http.Error(w, "远程预览请求构造失败", http.StatusBadGateway)
		return
	}
	for _, h := range []string{"Accept", "Content-Type", "User-Agent", "Range", "If-None-Match"} {
		if v := r.Header.Get(h); v != "" {
			up.Header.Set(h, v)
		}
	}
	client := c.HTTPPreviewClient(port)
	defer client.CloseIdleConnections()
	resp, err := client.Do(up)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		http.Error(w, "无法连接远程服务："+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Cache-Control", "ETag", "Last-Modified", "Content-Disposition", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Values(h); len(v) > 0 {
			for _, vv := range v {
				w.Header().Add(h, vv)
			}
		}
	}
	// 修改 Location 指向远程 127.0.0.1 / 自身端口的绝对地址（相对路径保持同源代理）。
	if loc := resp.Header.Get("Location"); strings.HasPrefix(loc, "http://127.0.0.1") || strings.HasPrefix(loc, "http://localhost") {
		if u, err := up.URL.Parse(loc); err == nil {
			w.Header().Set("Location", prefix+u.EscapedPath())
		}
	}
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 16<<20))
}
