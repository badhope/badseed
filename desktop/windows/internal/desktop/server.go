package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ServerInfo 是一次成功健康检查的结果。
type ServerInfo struct {
	BaseURL string `json:"base_url"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	Sandbox string `json:"sandbox,omitempty"`
}

type healthPayload struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Version string `json:"version"`
	Sandbox string `json:"sandbox"`
}

// NormalizeServerURL 校验并规范化用户输入的服务器地址。
// 未写协议时：本机/内网地址补 http://，其余补 https://；仅允许 http/https、禁止账号密码、查询串与片段。
func NormalizeServerURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("请输入服务器地址")
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return "", errors.New("服务器地址不能包含空格或换行")
	}
	if len(s) > 2048 {
		return "", errors.New("服务器地址过长")
	}
	if !strings.Contains(s, "://") {
		if looksLocal(s) {
			s = "http://" + s
		} else {
			s = "https://" + s
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", errors.New("服务器地址格式不正确")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("仅支持 http:// 或 https:// 地址")
	}
	if u.User != nil {
		return "", errors.New("服务器地址不应包含账号或密码")
	}
	if u.Hostname() == "" {
		return "", errors.New("服务器地址缺少主机名")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("服务器地址不要带 ? 或 # 参数，直接填写站点根地址或子路径即可")
	}
	path := strings.TrimRight(u.Path, "/")
	if strings.Contains(path, "..") {
		return "", errors.New("服务器地址路径不能包含 ..")
	}
	if path != "" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	out := scheme + "://" + u.Host + path
	if len(out) > 2048 {
		return "", errors.New("服务器地址过长")
	}
	return out, nil
}

func looksLocal(hostport string) bool {
	host := hostport
	if i := strings.IndexAny(host, "/"); i >= 0 {
		host = host[:i]
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".local") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

// HealthURL 返回健康检查地址。
func HealthURL(base string) string {
	return strings.TrimRight(base, "/") + "/api/health"
}

// ProbeServer 请求 <base>/api/health 并确认对方确实是 Badseed 实例。
func ProbeServer(ctx context.Context, base string, client *http.Client) (ServerInfo, error) {
	base, err := NormalizeServerURL(base)
	if err != nil {
		return ServerInfo{}, err
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, HealthURL(base), nil)
	if err != nil {
		return ServerInfo{}, fmt.Errorf("构造健康检查请求失败：%w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "BadseedDesktop/"+desktopVersionForUA())
	cc := *client
	if cc.CheckRedirect == nil {
		cc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	resp, err := cc.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return ServerInfo{}, errors.New("连接超时，请检查服务器地址与网络")
		}
		return ServerInfo{}, fmt.Errorf("无法连接服务器：%v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if err != nil {
		return ServerInfo{}, fmt.Errorf("读取服务器响应失败：%w", err)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return ServerInfo{}, errors.New("服务器地址发生了跳转，请直接填写跳转后的最终地址")
	}
	if resp.StatusCode == http.StatusNotFound {
		return ServerInfo{}, errors.New("该地址没有 Badseed 健康检查接口（/api/health），请确认地址与子路径")
	}
	if resp.StatusCode != http.StatusOK {
		return ServerInfo{}, fmt.Errorf("服务器返回 HTTP %d，暂时无法连接", resp.StatusCode)
	}
	var hp healthPayload
	if err := json.Unmarshal(body, &hp); err != nil {
		return ServerInfo{}, errors.New("该地址返回的不是 Badseed 健康检查结果，请确认服务器地址")
	}
	if !hp.OK {
		return ServerInfo{}, errors.New("Badseed 服务返回 ok=false，服务可能尚未就绪")
	}
	if hp.Name != "" && !strings.EqualFold(hp.Name, "badseed") {
		return ServerInfo{}, fmt.Errorf("该地址是其他服务（%s），不是 Badseed 实例", hp.Name)
	}
	version := strings.TrimSpace(hp.Version)
	if version == "" {
		version = "未知版本"
	}
	return ServerInfo{BaseURL: base, Name: hp.Name, Version: version, Sandbox: hp.Sandbox}, nil
}

// desktopVersionForUA 由 connectpage.go 中的 buildVersion 注入，避免循环依赖。
func desktopVersionForUA() string {
	if buildVersion != "" {
		return buildVersion
	}
	return "1.0"
}

// ServerLabel 把服务器地址压缩成适合托盘菜单/窄区域显示的标签（host + path），
// 超过 maxRunes 个字符时截断并加省略号。解析失败时退回原字符串裁剪。
func ServerLabel(base string, maxRunes int) string {
	base = strings.TrimSpace(base)
	label := base
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		label = u.Host + strings.TrimRight(u.Path, "/")
	}
	if label == "" {
		label = base
	}
	if maxRunes <= 0 {
		return label
	}
	r := []rune(label)
	if len(r) <= maxRunes {
		return label
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}
