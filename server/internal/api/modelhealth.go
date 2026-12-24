package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

// modelHealth 记录平台模型最近一次已知的上游可用性（仅在进程内存里，重启后由探测重新确认）。
// 目的：像 GPT 5.5 这种平台通道额度已耗尽的模型，不再让用户反复选中后才看到报错；
// 前端会直接标成“暂不可用”，自动选模、对比页默认值、智能体自动执行也会绕开它。
type modelHealth struct {
	mu    sync.RWMutex
	items map[string]modelHealthItem
}

type modelHealthItem struct {
	Down      bool
	Reason    string
	CheckedAt time.Time
	Until     time.Time
}

func newModelHealth() *modelHealth {
	return &modelHealth{items: map[string]modelHealthItem{}}
}

func (h *modelHealth) availability(id string) (ok bool, reason string) {
	if h == nil || id == "" {
		return true, ""
	}
	h.mu.RLock()
	it, found := h.items[id]
	h.mu.RUnlock()
	if !found || !it.Down {
		return true, ""
	}
	if !it.Until.IsZero() && time.Now().After(it.Until) {
		h.mu.Lock()
		if cur, ok := h.items[id]; ok && cur.Down && time.Now().After(cur.Until) {
			delete(h.items, id)
		}
		h.mu.Unlock()
		return true, ""
	}
	return false, it.Reason
}

func (h *modelHealth) markDown(id, reason string, cooldown time.Duration) {
	if h == nil || id == "" {
		return
	}
	if cooldown <= 0 {
		cooldown = 5 * time.Minute
	}
	h.mu.Lock()
	h.items[id] = modelHealthItem{
		Down:      true,
		Reason:    reason,
		CheckedAt: time.Now(),
		Until:     time.Now().Add(cooldown),
	}
	h.mu.Unlock()
}

func (h *modelHealth) markUp(id string) {
	if h == nil || id == "" {
		return
	}
	h.mu.Lock()
	delete(h.items, id)
	h.mu.Unlock()
}

// classifyUpstreamFailure 判断上游错误是否属于“模型通道确定性不可用”，并给出用户能看懂的原因。
// 网络抖动、5xx 之类不在这里判死，避免把短暂波动误标成长时间不可用。
func classifyUpstreamFailure(status int, body string) (down bool, reason string, cooldown time.Duration) {
	low := strings.ToLower(body)
	switch {
	case strings.Contains(low, "free_quota_exhausted") || strings.Contains(body, "额度已用完") || strings.Contains(body, "今日额度用完"):
		until := time.Duration(0)
		now := time.Now()
		if n := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location()); n.After(now) {
			until = time.Until(n)
		}
		if until < 5*time.Minute {
			until = 5 * time.Minute
		}
		return true, "上游今日免费额度已用完", until
	case status == 402 || strings.Contains(low, "insufficient_quota") || strings.Contains(low, "exceeded your current quota") ||
		strings.Contains(body, "余额不足") || strings.Contains(body, "额度不足") || strings.Contains(body, "可用额度") || strings.Contains(low, "billing"):
		return true, "上游额度不足", 30 * time.Minute
	case status == 401 || status == 403 || strings.Contains(low, "invalid api key") || strings.Contains(low, "incorrect api key"):
		return true, "上游凭据无效", 30 * time.Minute
	case status == 503 && (strings.Contains(body, "模型暂时不可用") || strings.Contains(low, "model is currently unavailable")):
		// 中转站的上游通道偶发 503 波动，重试/换线即可恢复；不能把模型一棍子打死 10 分钟，
		// 否则一次抖动就会让带视觉的改试卷、看图对话全部被前端/接口拦成“暂不可用”。
		return false, "", 0
	case strings.Contains(low, "model_not_found") || strings.Contains(low, "does not exist"):
		return true, "上游模型暂时不可用", 10 * time.Minute
	case status == 404:
		return true, "模型通道未配置", 30 * time.Minute
	case status == 429 || strings.Contains(low, "rate limit"):
		return true, "上游请求过于频繁", 2 * time.Minute
	}
	return false, "", 0
}

func statusFromErr(err error) int {
	if err == nil {
		return 0
	}
	s := err.Error()
	// tryStream 的错误格式："upstream 429: {...}"
	const p = "upstream "
	i := strings.Index(s, p)
	if i < 0 {
		return 0
	}
	rest := s[i+len(p):]
	if j := strings.IndexByte(rest, ':'); j > 0 {
		rest = rest[:j]
	}
	n, _ := strconv.Atoi(strings.TrimSpace(rest))
	return n
}

func (h *modelHealth) noteErr(id string, err error) {
	if h == nil || id == "" || err == nil {
		return
	}
	status := statusFromErr(err)
	down, reason, cd := classifyUpstreamFailure(status, err.Error())
	if down {
		h.markDown(id, reason, cd)
	}
}

// probePlatformModels 启动时轻量探测一次平台模型通道；之后每 5 分钟只复测仍被标记不可用的模型，
// 额度恢复后会自动重新放出来。探测只发 1 个 token 的请求，不写会话、不计用户额度。
func (a *API) probePlatformModels() {
	if a == nil || len(a.cfg.Models) == 0 || a.mh == nil {
		return
	}
	probeOne := func(m config.Model) {
		providers, _ := a.st.ProvidersForModel(m.ID)
		if len(providers) == 0 && a.cfg.UpstreamBase != "" {
			providers = []store.Provider{{ID: "env", Name: "env", BaseURL: a.cfg.UpstreamBase, Keys: []string{a.cfg.UpstreamKey}, Models: []string{m.ID}, Enabled: true}}
		}
		// 本地演示模式没有上游通道，不标记。
		if len(providers) == 0 {
			return
		}
		var lastDown bool
		var lastReason string
		var lastCooldown time.Duration
		for _, p := range providers {
			keys := p.Keys
			if len(keys) == 0 {
				keys = []string{""}
			}
			for _, k := range keys {
				status, body, err := probeUpstream(p.BaseURL, k, m)
				if err == nil && status == 200 {
					a.mh.markUp(m.ID)
					return
				}
				if err != nil {
					// 网络层错误不判死；如果同模型还有其他 provider/key 继续试。
					continue
				}
				if down, reason, cd := classifyUpstreamFailure(status, body); down {
					lastDown, lastReason, lastCooldown = true, reason, cd
					continue
				}
				// 400/5xx 等非确定性错误：不标记，留给运行时错误路径处理。
				return
			}
		}
		if lastDown {
			a.mh.markDown(m.ID, lastReason, lastCooldown)
		}
	}

	run := func(onlyDown bool) {
		list := a.cfg.Models
		if onlyDown {
			list = a.autoModelList() // 备用模型只在被标记不可用后才复测，避免平时白耗免费次数
		}
		for _, m := range list {
			if onlyDown {
				if ok, _ := a.mh.availability(m.ID); ok {
					continue
				}
			}
			probeOne(m)
		}
	}
	go func() {
		// 稍微让启动流程先完成，避免和数据库迁移、HTTP 监听抢启动时间。
		time.Sleep(2 * time.Second)
		run(false)
		t := time.NewTicker(5 * time.Minute)
		defer t.Stop()
		for range t.C {
			run(true)
		}
	}()
}

func probeUpstream(baseURL, key string, m config.Model) (status int, body string, err error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return 0, "", errors.New("empty base url")
	}
	upstreamModel := m.Upstream
	if upstreamModel == "" {
		upstreamModel = m.ID
	}
	raw, _ := json.Marshal(map[string]any{
		"model":      upstreamModel,
		"messages":   []map[string]any{{"role": "user", "content": "ping"}},
		"max_tokens": 1,
		"stream":     false,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, string(b), nil
}

func (a *API) modelAvailable(id string) (bool, string) {
	if a == nil || a.mh == nil {
		return true, ""
	}
	return a.mh.availability(id)
}
