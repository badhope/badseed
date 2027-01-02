// Package safehttp 提供带 SSRF 防护的 HTTP 客户端：只允许访问公网 http/https 的 80/443 端口，
// 域名解析后逐一校验 IP，拒绝回环、内网、链路本地、文档/基准测试等保留地址；每次重定向都会重新走同一套校验。
// 地址判定统一使用标准库 net/netip（含 IPv4-mapped IPv6 归一化），保留段集中维护，避免手写字节位判断遗漏。
package safehttp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// reservedPrefixes 汇总 IANA Special-Purpose Address Registry 中不应由 SSRF 客户端访问的网段。
// 回环/私网/链路本地/组播等由 netip.Addr 标准方法判定，这里补齐文档、基准测试、CGNAT、NAT64 等特殊段。
var reservedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:10::/28"),
	netip.MustParsePrefix("2001:20::/28"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

func blocked(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return true
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() || !ip.IsGlobalUnicast() {
		return true
	}
	for _, prefix := range reservedPrefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// NewClient 返回一个带 SSRF 防护的客户端。
// 注意：等待响应头的上限默认跟随 timeout（timeout<=0 时兜底 10 秒）——
// 慢模型/TTS 在首字前不发响应头，若写死 10 秒会在模型开口前被客户端自己掐断。
func NewClient(timeout time.Duration) *http.Client {
	header := timeout
	if header <= 0 {
		header = 10 * time.Second
	}
	return newClient(timeout, header)
}

// NewModelClient 用于用户自带模型：不设总超时，但等首字响应头最长 180 秒（推理/视觉模型常见 1-2 分钟）。
func NewModelClient(timeout time.Duration) *http.Client {
	header := 180 * time.Second
	if timeout > header {
		header = timeout
	}
	return newClient(timeout, header)
}

// DialPublic 解析并校验目标地址后拨号，拒绝内网/保留地址与非 80/443 端口；
// 可供 WebSocket 等非 http.Client 链路复用同一套 SSRF 防护。
func DialPublic(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if port != "80" && port != "443" {
		return nil, fmt.Errorf("仅允许访问 80/443 端口")
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		ips = addrs
	}
	if len(ips) == 0 {
		return nil, errors.New("域名解析失败")
	}
	for _, ip := range ips {
		if blocked(ip) {
			return nil, errors.New("不允许访问内网或保留地址")
		}
	}
	target := net.JoinHostPort(ips[0].Unmap().String(), port)
	return dialer.DialContext(ctx, network, target)
}

func newClient(timeout, header time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           DialPublic,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: header,
		ExpectContinueTimeout: time.Second,
		MaxIdleConns:          16,
		IdleConnTimeout:       60 * time.Second,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("不支持的协议")
			}
			return nil
		},
	}
}

// ValidPublicURL 预校验用户填写的 URL（协议 + 主机非内网字面量）。
func ValidPublicURL(raw string) error {
	if len(raw) < 8 || len(raw) > 2048 {
		return errors.New("地址长度不对")
	}
	req, err := http.NewRequest("GET", raw, nil)
	if err != nil || req.URL.Hostname() == "" {
		return errors.New("地址格式不对")
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return errors.New("仅支持 http/https")
	}
	if ip, err := netip.ParseAddr(req.URL.Hostname()); err == nil && blocked(ip) {
		return errors.New("不允许填写内网或本机地址")
	}
	return nil
}
