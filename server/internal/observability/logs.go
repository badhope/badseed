package observability

import (
	"errors"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

var (
	reBskToken    = regexp.MustCompile(`bsk_[A-Za-z0-9._-]{6,}`)
	reCommonKey   = regexp.MustCompile(`\b(?:sk|ghp|gho|ghu|ghs|github_pat|xox[baprs])[-_][A-Za-z0-9._-]{12,}\b`)
	reBearer      = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	reSensitiveKV = regexp.MustCompile(`(?i)((?:api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|token|secret|password|passwd|authorization|cookie|magic|client[_-]?secret)\s*[=:]\s*["']?)(?:Bearer\s+)?[^\s"'&,;}\]]+`)
	reSensitiveQ  = regexp.MustCompile(`(?i)([?&](?:t|token|key|api_key|access_token|auth|signature|sig)=)[^&\s"']+`)
)

// RedactText 脱敏日志字符串里的 API Key、Bearer 令牌、密码/授权码字段及 URL 查询参数。
func RedactText(s string) string {
	if s == "" {
		return s
	}
	s = reSensitiveKV.ReplaceAllString(s, "${1}[REDACTED]")
	s = reSensitiveQ.ReplaceAllString(s, "${1}[REDACTED]")
	s = reBearer.ReplaceAllString(s, "${1}[REDACTED]")
	s = reBskToken.ReplaceAllString(s, "[REDACTED]")
	s = reCommonKey.ReplaceAllString(s, "[REDACTED]")
	return s
}

func sensitiveKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	for _, frag := range []string{"password", "passwd", "secret", "token", "authorization", "cookie", "api_key", "apikey", "api-key", "private_key", "access_key", "magic"} {
		if strings.Contains(k, frag) {
			return true
		}
	}
	return false
}

func redactAttr(_ []string, a slog.Attr) slog.Attr {
	if a.Value.Kind() == slog.KindGroup {
		return a
	}
	if a.Key != "" && sensitiveKey(a.Key) {
		return slog.String(a.Key, "[REDACTED]")
	}
	switch a.Value.Kind() {
	case slog.KindString:
		a.Value = slog.StringValue(RedactText(a.Value.String()))
	case slog.KindAny:
		if err, ok := a.Value.Any().(error); ok && err != nil {
			a.Value = slog.StringValue(RedactText(err.Error()))
		}
	}
	return a
}

// LogConfig 控制结构化 JSON 日志输出与滚动参数。
type LogConfig struct {
	Dir          string
	MaxMB        int
	MaxFiles     int
	Level        slog.Level
	NoStdout     bool
	KeepDefaults bool // 仅测试使用：不替换全局 slog / 标准 log
}

// LogHandle 持有滚动文件；Close 会恢复全局日志配置并关闭文件。
type LogHandle struct {
	Path         string
	writer       *RotatingWriter
	prevSlog     *slog.Logger
	prevLogOut   io.Writer
	prevLogFlags int
	keepDefaults bool
}

// InitLogging 接入标准库 log/slog：输出 JSON 行、自动脱敏并同时写 stdout 与滚动文件。
// 原有 log.Printf 调用通过 slog.NewLogLogger 桥接，无需逐一改写即可获得结构化与脱敏。
func InitLogging(cfg LogConfig) (*LogHandle, error) {
	if cfg.Dir == "" {
		cfg.Dir = "logs"
	}
	if cfg.MaxMB <= 0 {
		cfg.MaxMB = 10
	}
	if cfg.MaxFiles <= 0 {
		cfg.MaxFiles = 5
	}
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(cfg.Dir, "badseed.jsonl")
	rw, err := NewRotatingWriter(path, int64(cfg.MaxMB)<<20, cfg.MaxFiles)
	if err != nil {
		return nil, err
	}
	var w io.Writer = rw
	if !cfg.NoStdout {
		w = io.MultiWriter(os.Stdout, rw)
	}
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: cfg.Level, ReplaceAttr: redactAttr})
	prev := slog.Default()
	handle := &LogHandle{Path: path, writer: rw, prevSlog: prev, keepDefaults: cfg.KeepDefaults}
	if !cfg.KeepDefaults {
		handle.prevLogOut = log.Writer()
		handle.prevLogFlags = log.Flags()
		slog.SetDefault(slog.New(handler))
		log.SetFlags(0)
		log.SetOutput(slog.NewLogLogger(handler, slog.LevelInfo).Writer())
	}
	return handle, nil
}

// Writer 返回脱敏后的 JSON 日志多路写入器，便于测试或单独构造 logger。
func (h *LogHandle) Writer() io.Writer {
	if h == nil {
		return io.Discard
	}
	return h.writer
}

// Close 恢复全局日志设置并关闭文件。
func (h *LogHandle) Close() error {
	if h == nil {
		return nil
	}
	if !h.keepDefaults {
		if h.prevSlog != nil {
			slog.SetDefault(h.prevSlog)
		}
		if h.prevLogOut != nil {
			log.SetOutput(h.prevLogOut)
			log.SetFlags(h.prevLogFlags)
		}
	}
	if h.writer != nil {
		return h.writer.Close()
	}
	return nil
}

// RotatingWriter 是按大小滚动的文件写入器（线程安全）。
type RotatingWriter struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	maxFiles int
	file     *os.File
	size     int64
}

// NewRotatingWriter 创建滚动写入器；目录不存在时自动创建。
func NewRotatingWriter(path string, maxBytes int64, maxFiles int) (*RotatingWriter, error) {
	if maxBytes <= 0 {
		maxBytes = 10 << 20
	}
	if maxFiles <= 0 {
		maxFiles = 5
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &RotatingWriter{path: path, maxBytes: maxBytes, maxFiles: maxFiles, file: f, size: st.Size()}, nil
}

func (w *RotatingWriter) Write(p []byte) (int, error) {
	if w == nil {
		return len(p), nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return 0, errors.New("rotating writer closed")
	}
	// 单条日志超过上限时直接写，避免无限轮转。
	if len(p) > 0 && w.size > 0 && w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *RotatingWriter) rotateLocked() error {
	_ = w.file.Close()
	w.file = nil
	for i := w.maxFiles - 1; i >= 1; i-- {
		_ = os.Rename(w.path+"."+itoa(i), w.path+"."+itoa(i+1))
	}
	_ = os.Rename(w.path, w.path+".1")
	_ = os.Remove(w.path + "." + itoa(w.maxFiles+1))
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	w.file = f
	w.size = 0
	return nil
}

// Close 关闭底层文件。
func (w *RotatingWriter) Close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}
