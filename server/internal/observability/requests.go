package observability

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// RequestRecord 仅记录慢请求与 5xx，用于管理后台定位；不保存请求体、查询串或令牌。
type RequestRecord struct {
	At         int64  `json:"at"`
	TraceID    string `json:"trace_id,omitempty"`
	Method     string `json:"method"`
	Route      string `json:"route"`
	Path       string `json:"path,omitempty"`
	Status     int    `json:"status"`
	DurationMs int64  `json:"duration_ms"`
	Slow       bool   `json:"slow,omitempty"`
}

type RequestLog struct {
	mu            sync.Mutex
	items         []RequestRecord
	max           int
	slowThreshold time.Duration
	filePath      string
	fileMu        sync.Mutex
}

func newRequestLog(dataDir string, max int) *RequestLog {
	if max <= 0 {
		max = 300
	}
	r := &RequestLog{max: max, slowThreshold: 800 * time.Millisecond}
	if dataDir != "" {
		r.filePath = filepath.Join(dataDir, "logs", "slow-requests.jsonl")
	}
	return r
}

// Record 写入内存环形缓冲，并追加到滚动文件（超过 5MB 轮转，保留 3 份）。
func (l *RequestLog) Record(rec RequestRecord) {
	if l == nil {
		return
	}
	l.mu.Lock()
	if len(l.items) >= l.max {
		l.items = append(l.items[:0], l.items[len(l.items)/4+1:]...)
	}
	l.items = append(l.items, rec)
	l.mu.Unlock()
	if l.filePath == "" {
		return
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return
	}
	l.fileMu.Lock()
	defer l.fileMu.Unlock()
	_ = appendRotatingLine(l.filePath, append(line, '\n'), 5<<20, 3)
}

func (l *RequestLog) Len() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.items)
}

// Recent 返回最近 limit 条（最新在前），可按 slowOnly/errorsOnly 过滤。
func (l *RequestLog) Recent(limit int, slowOnly, errorsOnly bool) []RequestRecord {
	if l == nil {
		return []RequestRecord{}
	}
	if limit <= 0 || limit > 200 {
		limit = 40
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]RequestRecord, 0, limit)
	for i := len(l.items) - 1; i >= 0 && len(out) < limit; i-- {
		it := l.items[i]
		if slowOnly && !it.Slow {
			continue
		}
		if errorsOnly && it.Status < 500 {
			continue
		}
		out = append(out, it)
	}
	return out
}

func (r *Runtime) RecentRequests(limit int, slowOnly, errorsOnly bool) []RequestRecord {
	if r == nil {
		return []RequestRecord{}
	}
	return r.reqLog.Recent(limit, slowOnly, errorsOnly)
}

// AppendRotatingJSONL 是供同进程模块复用的滚动 JSONL 追加器。
func AppendRotatingJSONL(path string, line []byte, maxBytes int64, maxFiles int) error {
	return appendRotatingLine(path, line, maxBytes, maxFiles)
}

// appendRotatingLine 以追加方式向 JSONL 文件写一行，按大小滚动保留 maxFiles 份历史文件。
func appendRotatingLine(path string, line []byte, maxBytes int64, maxFiles int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if st, err := os.Stat(path); err == nil && st.Size()+int64(len(line)) > maxBytes {
		for i := maxFiles - 1; i >= 1; i-- {
			_ = os.Rename(path+"."+itoa(i), path+"."+itoa(i+1))
		}
		_ = os.Rename(path, path+".1")
		_ = os.Remove(path + "." + itoa(maxFiles+1))
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(line)
	return err
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
