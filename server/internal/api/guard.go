package api

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// 内存限频：每个 key 一个 golang.org/x/time/rate 令牌桶，窗口内最多 max 次，单实例足够。
type rateEntry struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

type rateLimiter struct {
	mu   sync.Mutex
	hits map[string]*rateEntry
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{hits: map[string]*rateEntry{}}
}

var limiter = newRateLimiter()

func (l *rateLimiter) allow(key string, max int, window time.Duration) bool {
	if max <= 0 || window <= 0 {
		return true
	}
	now := time.Now()
	cut := now.Add(-window)
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hits) > 20000 {
		for k, e := range l.hits {
			if e.lastSeen.Before(cut) {
				delete(l.hits, k)
			}
		}
	}
	e := l.hits[key]
	if e == nil {
		// 每个窗口只补充 max 个令牌，burst=max：任意短时间最多放行 max 次。
		e = &rateEntry{lim: rate.NewLimiter(rate.Every(window/time.Duration(max)), max)}
		l.hits[key] = e
	}
	e.lastSeen = now
	return e.lim.AllowN(now, 1)
}

// clientIP 仅当直连方是本机/内网代理时才采信代理头，避免应用直接暴露时被伪造 IP 绕过限频或白名单。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remote := net.ParseIP(host)
	fromProxy := remote != nil && (remote.IsLoopback() || remote.IsPrivate())
	if fromProxy {
		if v := strings.TrimSpace(r.Header.Get("X-Real-IP")); v != "" {
			if ip := net.ParseIP(v); ip != nil {
				return ip.String()
			}
		}
		if v := r.Header.Get("X-Forwarded-For"); v != "" {
			parts := strings.Split(v, ",")
			if p := net.ParseIP(strings.TrimSpace(parts[0])); p != nil {
				return p.String()
			}
		}
	}
	return host
}

func rateLimited(w http.ResponseWriter, msg string) {
	w.Header().Set("Retry-After", "60")
	writeErr(w, 429, msg)
}
