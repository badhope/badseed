package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Options 一次搜索使用的来源配置。页面/工具会按用户选择传入自己的配置，
// 不传时使用 Configure 设置的平台默认配置。
type Options struct {
	Provider string
	SearxURL string
	APIBase  string
	APIKey   string
}

func normalizeOptions(o Options) Options {
	o.Provider = strings.ToLower(strings.TrimSpace(o.Provider))
	o.SearxURL = strings.TrimRight(strings.TrimSpace(o.SearxURL), "/")
	o.APIBase = strings.TrimRight(strings.TrimSpace(o.APIBase), "/")
	o.APIKey = strings.TrimSpace(o.APIKey)
	return o
}

var (
	provMu     sync.RWMutex
	globalOpts Options // 平台默认配置（后台/env 解析后传入）
)

// Configure 由主程序在启动时调用，配置可选的搜索来源；都不配置则用免费必应兜底。
func Configure(provider, searx, base, key string) {
	provMu.Lock()
	defer provMu.Unlock()
	globalOpts = normalizeOptions(Options{Provider: provider, SearxURL: searx, APIBase: base, APIKey: key})
}

func currentOptions() Options {
	provMu.RLock()
	defer provMu.RUnlock()
	return globalOpts
}

func activeProviderFor(o Options) string {
	o = normalizeOptions(o)
	switch o.Provider {
	case "searx", "bocha":
		if o.Provider == "searx" && o.SearxURL != "" {
			return "searx"
		}
		if o.Provider == "bocha" && o.APIBase != "" && o.APIKey != "" {
			return "bocha"
		}
	case "bing":
		return "bing"
	}
	if o.SearxURL != "" {
		return "searx"
	}
	if o.APIBase != "" && o.APIKey != "" {
		return "bocha"
	}
	return "bing"
}

// ActiveProvider 返回给定配置最终生效的来源，用于状态展示。
func ActiveProvider(o Options) string { return activeProviderFor(o) }

type cacheEnt struct {
	at  time.Time
	res []Result
}

var (
	cacheMu  sync.Mutex
	cache    = map[string]cacheEnt{}
	cacheTTL = 10 * time.Minute
)

// SearchCached 带 10 分钟缓存的搜索，按平台默认配置分发。
func SearchCached(ctx context.Context, query string, n int) ([]Result, error) {
	return SearchCachedWith(ctx, query, n, currentOptions())
}

// SearchCachedWith 按指定来源配置搜索，缓存键包含来源与接口地址，避免不同 Key 串结果。
func SearchCachedWith(ctx context.Context, query string, n int, opt Options) ([]Result, error) {
	opt = normalizeOptions(opt)
	provider := activeProviderFor(opt)
	sig := provider + "|" + opt.SearxURL + "|" + opt.APIBase
	if opt.APIKey != "" {
		if len(opt.APIKey) > 4 {
			sig += "|" + opt.APIKey[len(opt.APIKey)-4:]
		} else {
			sig += "|" + opt.APIKey
		}
	}
	key := strings.ToLower(strings.TrimSpace(query)) + "|" + sig
	cacheMu.Lock()
	if e, ok := cache[key]; ok && time.Since(e.at) < cacheTTL {
		cacheMu.Unlock()
		return e.res, nil
	}
	cacheMu.Unlock()
	rs, err := dispatchSearch(ctx, query, n, opt, provider)
	if err == nil && len(rs) > 0 {
		cacheMu.Lock()
		if len(cache) > 500 {
			cache = map[string]cacheEnt{}
		}
		cache[key] = cacheEnt{at: time.Now(), res: rs}
		cacheMu.Unlock()
	}
	return rs, err
}

func dispatchSearch(ctx context.Context, query string, n int, opt Options, provider string) ([]Result, error) {
	if n <= 0 || n > 10 {
		n = 5
	}
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("empty query")
	}
	switch provider {
	case "searx":
		return searxSearch(ctx, query, n, opt)
	case "bocha":
		return bochaSearch(ctx, query, n, opt)
	default:
		return Search(ctx, query, n)
	}
}

func searxSearch(ctx context.Context, query string, n int, opt Options) ([]Result, error) {
	base := opt.SearxURL
	if base == "" {
		return nil, errors.New("searx not configured")
	}
	u := base + "/search?format=json&language=zh-CN&safesearch=1&q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("searx error")
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var out struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	rs := []Result{}
	for _, r := range out.Results {
		if len(rs) >= n {
			break
		}
		if r.URL == "" || r.Title == "" {
			continue
		}
		rs = append(rs, Result{Index: len(rs) + 1, Title: r.Title, URL: r.URL, Snippet: r.Content})
	}
	return rs, nil
}

func bochaSearch(ctx context.Context, query string, n int, opt Options) ([]Result, error) {
	base, key := opt.APIBase, opt.APIKey
	if base == "" || key == "" {
		return nil, errors.New("bocha not configured")
	}
	endpoint := strings.TrimRight(base, "/") + "/web-search"
	if !strings.Contains(base, "/v1") {
		endpoint = strings.TrimRight(base, "/") + "/v1/web-search"
	}
	body, _ := json.Marshal(map[string]any{"query": query, "count": n, "summary": true})
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("bocha error")
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var out struct {
		Data struct {
			WebPages struct {
				Value []struct {
					Name    string `json:"name"`
					URL     string `json:"url"`
					Snippet string `json:"snippet"`
					Summary string `json:"summary"`
				} `json:"value"`
			} `json:"webPages"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	rs := []Result{}
	for _, r := range out.Data.WebPages.Value {
		if len(rs) >= n {
			break
		}
		if r.URL == "" {
			continue
		}
		sn := r.Summary
		if sn == "" {
			sn = r.Snippet
		}
		rs = append(rs, Result{Index: len(rs) + 1, Title: r.Name, URL: r.URL, Snippet: sn})
	}
	return rs, nil
}
