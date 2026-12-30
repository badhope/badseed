package workspace

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BrowserAuditEvent 记录开启浏览器深度能力后 Playwright MCP 的调用轨迹，用于点击流回放与审计。
type BrowserAuditEvent struct {
	Time   int64  `json:"time"`
	Kind   string `json:"kind"` // navigate | click | tab | download | other
	Tool   string `json:"tool"`
	URL    string `json:"url,omitempty"`
	Action string `json:"action,omitempty"`
	Detail string `json:"detail,omitempty"`
	OK     bool   `json:"ok"`
}

// BrowserDownload 描述工作区浏览器下载目录里的文件。
type BrowserDownload struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
}

func browserAuditPath(root string) string {
	return filepath.Join(root, ".badseed", "browser-audit.jsonl")
}
func browserDownloadDir(root string) string {
	return filepath.Join(root, "browser-output", "downloads")
}

// AppendBrowserAudit 追加一条浏览器审计事件；文件过大时只保留最近 400 行。
func AppendBrowserAudit(root string, ev BrowserAuditEvent) {
	if ev.Time == 0 {
		ev.Time = time.Now().Unix()
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	p := browserAuditPath(root)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	if st, err := os.Stat(p); err == nil && st.Size() > 512<<10 {
		if events, err := ReadBrowserAudit(root, 400); err == nil {
			var b strings.Builder
			for _, e := range events {
				if line, err := json.Marshal(e); err == nil {
					b.Write(line)
					b.WriteByte('\n')
				}
			}
			_ = os.WriteFile(p, []byte(b.String()), 0o644)
		}
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(raw, '\n'))
}

// ReadBrowserAudit 返回最近 limit 条事件（按时间正序返回，便于回放）。
func ReadBrowserAudit(root string, limit int) ([]BrowserAuditEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	f, err := os.Open(browserAuditPath(root))
	if err != nil {
		if os.IsNotExist(err) {
			return []BrowserAuditEvent{}, nil
		}
		return nil, err
	}
	defer f.Close()
	out := []BrowserAuditEvent{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var ev BrowserAuditEvent
		if json.Unmarshal(sc.Bytes(), &ev) == nil {
			out = append(out, ev)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// ClearBrowserAudit 清空审计日志并删除下载目录中的文件。
func ClearBrowserAudit(root string) error {
	if err := os.Remove(browserAuditPath(root)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ListBrowserDownloads 列出工作区浏览器下载目录中的文件（按修改时间倒序）。
func ListBrowserDownloads(root string) []BrowserDownload {
	out := []BrowserDownload{}
	base := browserDownloadDir(root)
	_ = filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		out = append(out, BrowserDownload{Path: filepath.ToSlash(rel), Name: info.Name(), Size: info.Size(), ModTime: info.ModTime().Unix()})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime > out[j].ModTime })
	return out
}

var ErrBrowserDownloadInvalid = errors.New("下载文件路径不合法")

// DeleteBrowserDownload 只允许删除 browser-output/downloads/ 下的文件，防止越界删除工作区其它文件。
func DeleteBrowserDownload(root, rel string) error {
	clean := filepath.ToSlash(strings.TrimSpace(rel))
	if !strings.HasPrefix(clean, "browser-output/downloads/") || strings.Contains(clean, "..") {
		return ErrBrowserDownloadInvalid
	}
	full, _, err := Resolve(root, clean)
	if err != nil {
		return ErrBrowserDownloadInvalid
	}
	base, _, err := Resolve(root, "browser-output/downloads")
	if err != nil {
		return ErrBrowserDownloadInvalid
	}
	if !strings.HasPrefix(full, base+string(os.PathSeparator)) {
		return ErrBrowserDownloadInvalid
	}
	if err := os.Remove(full); err != nil {
		return err
	}
	return nil
}
