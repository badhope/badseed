package api

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"badseed.local/internal/observability"
	"badseed.local/internal/store"
)

// clientEvent 是前端轻量监控上报的一条事件；只收页面名、指标值和截断后的错误摘要，
// 不接收输入内容、文件内容、账号信息或原始 URL 参数。
type clientEvent struct {
	Type   string  `json:"type"`
	Name   string  `json:"name,omitempty"`
	Path   string  `json:"path,omitempty"`
	Value  float64 `json:"value,omitempty"`
	Detail string  `json:"detail,omitempty"`
	At     int64   `json:"at"`
}

type clientEventLog struct {
	mu       sync.Mutex
	events   []clientEvent
	max      int
	received int64
	skipped  int64
	filePath string
}

// SetDataDir 指定客户端错误/监控事件的滚动 JSONL 持久化路径。
func (l *clientEventLog) SetDataDir(dataDir string) {
	if strings.TrimSpace(dataDir) == "" {
		return
	}
	l.filePath = strings.TrimRight(dataDir, "/\\") + "/logs/client-events.jsonl"
}

const (
	clientEventMaxBody   = 32 << 10
	clientEventMaxBatch  = 30
	clientEventKeep      = 600
	clientEventRecentMax = 80
)

func clipMonitorText(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", " "))
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

func validClientEventType(t string) bool {
	switch t {
	case "page_view", "web_vital", "js_error", "api_error":
		return true
	}
	return false
}

func (l *clientEventLog) add(events []clientEvent, now int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.max <= 0 {
		l.max = clientEventKeep
	}
	added := 0
	for _, ev := range events {
		ev.Type = strings.TrimSpace(ev.Type)
		if !validClientEventType(ev.Type) {
			l.skipped++
			continue
		}
		ev.Name = clipMonitorText(ev.Name, 60)
		ev.Path = observability.RedactText(clipMonitorText(ev.Path, 160))
		ev.Detail = observability.RedactText(clipMonitorText(ev.Detail, 180))
		if math.IsNaN(ev.Value) || math.IsInf(ev.Value, 0) {
			ev.Value = 0
		}
		if ev.Value > 1e9 || ev.Value < -1e9 {
			ev.Value = 0
		}
		ev.At = now
		l.events = append(l.events, ev)
		added++
		if l.filePath != "" && (ev.Type == "js_error" || ev.Type == "api_error") {
			if line, err := json.Marshal(ev); err == nil {
				_ = observability.AppendRotatingJSONL(l.filePath, append(line, '\n'), 5<<20, 3)
			}
		}
	}
	if len(l.events) > l.max {
		l.events = append([]clientEvent(nil), l.events[len(l.events)-l.max:]...)
	}
	l.received += int64(added)
	return added
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func (l *clientEventLog) summary() map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	counts := map[string]int{}
	names := map[string]int{}
	vitals := map[string][]float64{}
	errors := make([]clientEvent, 0, 20)
	for _, ev := range l.events {
		counts[ev.Type]++
		if ev.Name != "" {
			names[ev.Type+":"+ev.Name]++
		}
		if ev.Type == "web_vital" && ev.Name != "" {
			vitals[ev.Name] = append(vitals[ev.Name], ev.Value)
		}
		if ev.Type == "js_error" {
			errors = append(errors, ev)
		}
	}
	metrics := map[string]any{}
	for k, vals := range vitals {
		sort.Float64s(vals)
		metrics[k] = map[string]any{
			"count": len(vals),
			"p50":   math.Round(percentile(vals, 0.5)*100) / 100,
			"p75":   math.Round(percentile(vals, 0.75)*100) / 100,
			"p95":   math.Round(percentile(vals, 0.95)*100) / 100,
		}
	}
	recent := make([]clientEvent, 0, clientEventRecentMax)
	for i := len(l.events) - 1; i >= 0 && len(recent) < clientEventRecentMax; i-- {
		recent = append(recent, l.events[i])
	}
	if len(errors) > 20 {
		errors = errors[len(errors)-20:]
	}
	return map[string]any{
		"received":   l.received,
		"kept":       len(l.events),
		"capacity":   l.max,
		"skipped":    l.skipped,
		"counts":     counts,
		"names":      names,
		"vitals":     metrics,
		"errors":     errors,
		"recent":     recent,
		"sampled_at": time.Now().Unix(),
		"persisted":  l.filePath != "",
	}
}

// handleClientEvents 接收前端批量上报。公开接口，但严格限制体积、条数、字段白名单和同源来源。
func (a *API) handleClientEvents(w http.ResponseWriter, r *http.Request) {
	if !limiter.allow("client-events:"+clientIP(r), 120, time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "上报太频繁，请稍后再试"})
		return
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "仅接受站内上报"})
			return
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, clientEventMaxBody)
	var payload struct {
		Events []clientEvent `json:"events"`
	}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "上报格式不正确"})
		return
	}
	if len(payload.Events) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "没有可上报事件"})
		return
	}
	if len(payload.Events) > clientEventMaxBatch {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "单次上报事件过多"})
		return
	}
	now := time.Now().UnixMilli()
	for i := range payload.Events {
		payload.Events[i].At = 0
	}
	if a.clientLog.add(payload.Events, now) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "没有有效事件"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleAdminClientEvents(w http.ResponseWriter, _ *http.Request, _ store.User) {
	writeJSON(w, http.StatusOK, a.clientLog.summary())
}
