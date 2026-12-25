package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"badseed.local/internal/lsp"
	"badseed.local/internal/workspace"
)

// LSP 诊断缓存：存放在工作区 .badseed/lsp-diagnostics.json（服务端内部文件），
// 以 相对路径 + mtime + 大小 + 语言服务器签名 判断是否可复用，默认 TTL 10 分钟。
const (
	lspDiagCacheVersion    = 1
	lspDiagCacheTTL        = 10 * time.Minute
	lspDiagCacheMaxBytes   = 2 << 20
	lspDiagCacheMaxEntries = 200
)

type lspDiagCacheEntry struct {
	Path        string           `json:"path"`
	MTime       int64            `json:"mtime"`
	Size        int64            `json:"size"`
	Server      string           `json:"server"`
	Diagnostics []lsp.Diagnostic `json:"diagnostics"`
	UpdatedAt   int64            `json:"updated_at"`
}

type lspDiagCacheFile struct {
	Version int                          `json:"version"`
	Entries map[string]lspDiagCacheEntry `json:"entries"`
}

var lspDiagCacheMu sync.Mutex

func lspDiagCachePath(root string) string {
	return filepath.Join(root, ".badseed", "lsp-diagnostics.json")
}

func readLSPDiagCache(root string) lspDiagCacheFile {
	out := lspDiagCacheFile{Version: lspDiagCacheVersion, Entries: map[string]lspDiagCacheEntry{}}
	raw, err := os.ReadFile(lspDiagCachePath(root))
	if err != nil || len(raw) == 0 || len(raw) > lspDiagCacheMaxBytes {
		return out
	}
	var parsed lspDiagCacheFile
	if json.Unmarshal(raw, &parsed) != nil || parsed.Version != lspDiagCacheVersion || parsed.Entries == nil {
		return out
	}
	return parsed
}

// lookupLSPDiagCache 返回缓存诊断（空切片也可能是有效缓存）以及是否命中。
func lookupLSPDiagCache(root, rel, serverSig string, mtime, size int64, now time.Time) ([]lsp.Diagnostic, bool) {
	lspDiagCacheMu.Lock()
	defer lspDiagCacheMu.Unlock()
	c := readLSPDiagCache(root)
	e, ok := c.Entries[rel]
	if !ok {
		return nil, false
	}
	if e.Server != serverSig || e.MTime != mtime || e.Size != size {
		return nil, false
	}
	updated := time.Unix(0, e.UpdatedAt)
	if now.Sub(updated) > lspDiagCacheTTL || updated.After(now.Add(time.Minute)) {
		return nil, false
	}
	return append([]lsp.Diagnostic{}, e.Diagnostics...), true
}

func storeLSPDiagCache(root, rel, serverSig string, mtime, size int64, diags []lsp.Diagnostic, now time.Time) {
	lspDiagCacheMu.Lock()
	defer lspDiagCacheMu.Unlock()
	c := readLSPDiagCache(root)
	if c.Entries == nil {
		c.Entries = map[string]lspDiagCacheEntry{}
	}
	if len(diags) > 200 {
		diags = diags[:200]
	}
	c.Entries[rel] = lspDiagCacheEntry{
		Path: rel, MTime: mtime, Size: size, Server: serverSig,
		Diagnostics: append([]lsp.Diagnostic{}, diags...), UpdatedAt: now.UnixNano(),
	}
	// 超过上限时淘汰最旧条目，避免缓存文件无限膨胀。
	if len(c.Entries) > lspDiagCacheMaxEntries {
		type pair struct {
			key string
			at  int64
		}
		all := make([]pair, 0, len(c.Entries))
		for k, e := range c.Entries {
			all = append(all, pair{k, e.UpdatedAt})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].at > all[j].at })
		keep := map[string]lspDiagCacheEntry{}
		for i, p := range all {
			if i >= lspDiagCacheMaxEntries {
				break
			}
			keep[p.key] = c.Entries[p.key]
		}
		c.Entries = keep
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil || len(raw) > lspDiagCacheMaxBytes {
		return
	}
	_, _ = workspace.WriteInternal(root, ".badseed/lsp-diagnostics.json", string(raw)+"\n")
}

// clearLSPDiagCache 清除某个文件的诊断缓存（文件被改写或删除时使用）。
func clearLSPDiagCache(root, rel string) {
	lspDiagCacheMu.Lock()
	defer lspDiagCacheMu.Unlock()
	c := readLSPDiagCache(root)
	if _, ok := c.Entries[rel]; !ok {
		return
	}
	delete(c.Entries, rel)
	raw, err := json.MarshalIndent(c, "", "  ")
	if err == nil {
		_, _ = workspace.WriteInternal(root, ".badseed/lsp-diagnostics.json", string(raw)+"\n")
	}
}

func lspDiagCacheCount(root string) int {
	lspDiagCacheMu.Lock()
	defer lspDiagCacheMu.Unlock()
	return len(readLSPDiagCache(root).Entries)
}
