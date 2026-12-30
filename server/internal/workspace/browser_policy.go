package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// BrowserPolicy 控制内置浏览器 MCP（Playwright）允许访问的站点。
// 默认不启用白名单（保持向后兼容）；开启后只允许白名单中的主机，未命中会被后端拦截并返回中文原因。
type BrowserPolicy struct {
	WhitelistOnly bool     `json:"whitelist_only"`
	AllowedHosts  []string `json:"allowed_hosts"`
	// DeepEnabled 控制浏览器深度能力（点击流审计/回放、下载管理、多标签审计），默认关闭，需显式开启。
	DeepEnabled bool `json:"deep_enabled"`
	// IsolateTabs 开启后按工作区隔离浏览器产物与下载目录，并在审计事件中记录标签操作。
	IsolateTabs bool `json:"isolate_tabs"`
}

var ErrBrowserPolicyInvalid = errors.New("浏览器策略格式不正确")

func DefaultBrowserPolicy() BrowserPolicy {
	return BrowserPolicy{WhitelistOnly: false, AllowedHosts: []string{}}
}

func browserPolicyPath(root string) string {
	return filepath.Join(root, ".badseed", "browser.json")
}

// NormalizeBrowserPolicy 规范化白名单：支持 example.com、https://example.com/path、*.example.com；最多 50 条。
func NormalizeBrowserPolicy(in BrowserPolicy) (BrowserPolicy, error) {
	out := BrowserPolicy{WhitelistOnly: in.WhitelistOnly, AllowedHosts: []string{}, DeepEnabled: in.DeepEnabled, IsolateTabs: in.IsolateTabs}
	seen := map[string]bool{}
	for _, raw := range in.AllowedHosts {
		h := strings.TrimSpace(raw)
		if h == "" {
			continue
		}
		wild := false
		if strings.Contains(h, "://") {
			u, err := url.Parse(h)
			if err != nil || u.Hostname() == "" {
				return out, fmt.Errorf("%w：站点 %q 无法解析", ErrBrowserPolicyInvalid, raw)
			}
			h = u.Hostname()
		} else {
			if i := strings.IndexAny(h, "/?"); i >= 0 {
				h = h[:i]
			}
			if i := strings.LastIndex(h, "@"); i >= 0 {
				h = h[i+1:]
			}
			if i := strings.LastIndex(h, ":"); i >= 0 && !strings.Contains(h[i:], "]") {
				h = h[:i]
			}
		}
		h = strings.ToLower(strings.TrimSpace(h))
		if strings.HasPrefix(h, "*.") {
			wild = true
			h = strings.TrimPrefix(h, "*.")
		}
		h = strings.TrimPrefix(h, ".")
		if h == "" || len(h) > 253 || strings.ContainsAny(h, " /\\?#@") {
			return out, fmt.Errorf("%w：站点 %q 格式不正确", ErrBrowserPolicyInvalid, raw)
		}
		for _, c := range h {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
				return out, fmt.Errorf("%w：站点 %q 包含不支持的字符（请填写域名，如 example.com）", ErrBrowserPolicyInvalid, raw)
			}
		}
		if strings.HasPrefix(h, ".") || strings.HasSuffix(h, ".") || strings.Contains(h, "..") {
			return out, fmt.Errorf("%w：站点 %q 不是有效域名", ErrBrowserPolicyInvalid, raw)
		}
		if wild {
			h = "*." + h
		}
		if seen[h] {
			continue
		}
		seen[h] = true
		out.AllowedHosts = append(out.AllowedHosts, h)
	}
	if len(out.AllowedHosts) > 50 {
		return out, fmt.Errorf("%w：白名单最多 50 个站点", ErrBrowserPolicyInvalid)
	}
	sort.Strings(out.AllowedHosts)
	return out, nil
}

func LoadBrowserPolicy(root string) (BrowserPolicy, error) {
	raw, err := os.ReadFile(browserPolicyPath(root))
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultBrowserPolicy(), nil
		}
		return DefaultBrowserPolicy(), err
	}
	var p BrowserPolicy
	if err := json.Unmarshal(raw, &p); err != nil {
		return DefaultBrowserPolicy(), fmt.Errorf("%w：%v", ErrBrowserPolicyInvalid, err)
	}
	return NormalizeBrowserPolicy(p)
}

func SaveBrowserPolicy(root string, in BrowserPolicy) (BrowserPolicy, error) {
	p, err := NormalizeBrowserPolicy(in)
	if err != nil {
		return p, err
	}
	dir := filepath.Join(root, ".badseed")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return p, err
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return p, err
	}
	tmp := browserPolicyPath(root) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return p, err
	}
	if err := os.Rename(tmp, browserPolicyPath(root)); err != nil {
		return p, err
	}
	return p, nil
}

func browserHostMatches(pattern, host string) bool {
	if pattern == "*" {
		return true
	}
	if strings.HasPrefix(pattern, "*.") {
		suffix := strings.TrimPrefix(pattern, "*.")
		return host == suffix || strings.HasSuffix(host, "."+suffix)
	}
	return host == pattern
}

// BrowserURLAllowed 检查一次浏览器导航 URL 是否被当前工作区策略允许。
func BrowserURLAllowed(root, rawURL string) (bool, string) {
	policy, err := LoadBrowserPolicy(root)
	if err != nil {
		return false, "读取浏览器站点策略失败：" + err.Error()
	}
	if !policy.WhitelistOnly {
		return true, ""
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return false, "浏览器导航缺少 URL"
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return false, "浏览器只允许访问带域名的 http/https 地址"
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false, "浏览器只允许访问 http/https 地址"
	}
	host := strings.ToLower(u.Hostname())
	for _, pat := range policy.AllowedHosts {
		if browserHostMatches(pat, host) {
			return true, ""
		}
	}
	return false, fmt.Sprintf("浏览器访问被站点白名单拦截：%s 不在允许列表内。请到「工作区 → 浏览器 → 站点白名单」添加该域名后重试。", host)
}
