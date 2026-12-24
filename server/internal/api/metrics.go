package api

import (
	"sort"
	"sync"
	"time"

	"badseed.local/internal/version"
)

type chatMetric struct {
	OK      bool  `json:"ok"`
	TTFTMs  int64 `json:"ttft_ms"`
	TotalMs int64 `json:"total_ms"`
	At      int64 `json:"at"`
}

type Metrics struct {
	mu         sync.Mutex
	start      time.Time
	active     int
	samples    []chatMetric
	okCount    int
	errCount   int
	reqTotal   int64
	req2xx     int64
	req3xx     int64
	req4xx     int64
	req5xx     int64
	reqLatency int64 // 累计 API 请求耗时（毫秒）
}

func newMetrics() *Metrics {
	return &Metrics{start: time.Now(), samples: make([]chatMetric, 0, 600)}
}

func (m *Metrics) Begin() { m.mu.Lock(); m.active++; m.mu.Unlock() }
func (m *Metrics) End() {
	m.mu.Lock()
	if m.active > 0 {
		m.active--
	}
	m.mu.Unlock()
}

// RecordRequest 记录一次 /api/* HTTP 请求的状态码与耗时（SSE 在连接结束时计入）。
func (m *Metrics) RecordRequest(status int, dur time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reqTotal++
	switch {
	case status >= 500:
		m.req5xx++
	case status >= 400:
		m.req4xx++
	case status >= 300:
		m.req3xx++
	default:
		m.req2xx++
	}
	ms := dur.Milliseconds()
	if ms < 0 {
		ms = 0
	}
	m.reqLatency += ms
}

func (m *Metrics) RecordChat(ok bool, ttftMs, totalMs int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ok {
		m.okCount++
	} else {
		m.errCount++
	}
	if len(m.samples) >= 600 {
		m.samples = append(m.samples[:0], m.samples[300:]...)
	}
	m.samples = append(m.samples, chatMetric{OK: ok, TTFTMs: ttftMs, TotalMs: totalMs, At: time.Now().Unix()})
}

func pct(v []int64, p float64) int64 {
	if len(v) == 0 {
		return 0
	}
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	idx := int(float64(len(v)-1) * p)
	return v[idx]
}

func (m *Metrics) Snapshot() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ttfts, totals []int64
	var sum int64
	okRecent, errRecent := 0, 0
	for _, s := range m.samples {
		if s.OK {
			okRecent++
			if s.TTFTMs > 0 {
				ttfts = append(ttfts, s.TTFTMs)
			}
			totals = append(totals, s.TotalMs)
			sum += s.TotalMs
		} else {
			errRecent++
		}
	}
	avg := int64(0)
	if len(totals) > 0 {
		avg = sum / int64(len(totals))
	}
	reqAvg := int64(0)
	if m.reqTotal > 0 {
		reqAvg = m.reqLatency / m.reqTotal
	}
	return map[string]any{
		"version":        version.Version,
		"uptime_sec":     int64(time.Since(m.start).Seconds()),
		"active_streams": m.active,
		"chats_ok":       m.okCount,
		"chats_err":      m.errCount,
		"recent_samples": len(m.samples),
		"recent_ok":      okRecent,
		"recent_err":     errRecent,
		"ttft_p50_ms":    pct(append([]int64(nil), ttfts...), 0.50),
		"ttft_p95_ms":    pct(append([]int64(nil), ttfts...), 0.95),
		"avg_total_ms":   avg,
		"requests_total": m.reqTotal,
		"requests_2xx":   m.req2xx,
		"requests_3xx":   m.req3xx,
		"requests_4xx":   m.req4xx,
		"requests_5xx":   m.req5xx,
		"request_avg_ms": reqAvg,
		"started_at":     m.start.Unix(),
	}
}
