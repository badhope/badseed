package acpserver

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"

	acp "github.com/coder/acp-go-sdk"
)

// readClientTextFile 通过 ACP 客户端 fs/read_text_file 读取编辑器侧的文件。
// 仅在客户端于 initialize 中声明 fs.readTextFile 能力、且 URI 为本地绝对 file:// 路径时启用；
// 失败或未声明能力时返回 false，调用方继续使用普通资源链接方式，不阻断 prompt。
func (a *agent) readClientTextFile(ctx context.Context, sessionID, rawURI string) (string, bool) {
	a.mu.Lock()
	enabled := a.clientCaps.Fs.ReadTextFile
	a.mu.Unlock()
	if !enabled {
		return "", false
	}
	path, ok := localFileURIPath(rawURI)
	if !ok {
		return "", false
	}
	conn, err := a.connection()
	if err != nil {
		return "", false
	}
	resp, err := conn.ReadTextFile(ctx, acp.ReadTextFileRequest{
		SessionId: acp.SessionId(sessionID),
		Path:      path,
		Line:      acp.Ptr(int64(1)),
		Limit:     acp.Ptr(int64(400)),
	})
	if err != nil {
		return "", false
	}
	if strings.TrimSpace(resp.Content) == "" {
		return "", false
	}
	return resp.Content, true
}

func localFileURIPath(rawURI string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURI))
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	p := u.Path
	if p == "" || !filepath.IsAbs(p) {
		return "", false
	}
	return filepath.Clean(p), true
}
