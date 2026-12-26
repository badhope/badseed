// Package safehttp 提供带 SSRF 防护的 HTTP 客户端：只允许访问公网 http/https 的 80/443 端口，
// 域名解析后逐一校验 IP，拒绝回环、内网、链路本地等地址；每次重定向都会重新走同一套校验。
package safehttp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

func blocked(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	// 云元数据、文档/基准测试与其他保留段
	if ip4 := ip.To4(); ip4 != nil {
		if ip4[0] == 169 && ip4[1] == 254 || ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 || ip4[0] == 0 || ip4[0] >= 224 {
			return true
		}
		if ip4[0] == 192 && ip4[1] == 0 && (ip4[2] == 0 || ip4[2] == 2) {
			return true
		}
		if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
			return true
		}
		if ip4[0] == 198 && ip4[1] == 51 && ip4[2] == 100 || ip4[0] == 203 && ip4[1] == 0 && ip4[2] == 113 {
			return true
		}
	}
	if ip16 := ip.To16(); ip16 != nil && ip.To4() == nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
			return true
		}
		// IPv6 文档段与 IPv4 映射的 NAT64 前缀，避免借转换网关绕过 IPv4 校验。
		if ip16[0] == 0x20 && ip16[1] == 0x01 && ip16[2] == 0x0d && ip16[3] == 0xb8 {
			return true
		}
		if ip16[0] == 0x00 && ip16[1] == 0x64 && ip16[2] == 0xff && ip16[3] == 0x9b {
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
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	if len(ips) == 0 {
		return nil, errors.New("域名解析失败")
	}
	for _, ip := range ips {
		if blocked(ip) {
			return nil, errors.New("不允许访问内网或保留地址")
		}
	}
	return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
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
	if ip := net.ParseIP(req.URL.Hostname()); ip != nil && blocked(ip) {
		return errors.New("不允许填写内网或本机地址")
	}
	return nil
}
