package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

const memoryPrompt = `你是记忆整理器。根据下面这一轮对话，提炼关于「用户本人」的稳定信息（身份、所在城市、职业/项目、偏好、习惯、重要的人和事）。
只输出 JSON 数组，不要任何解释、不要代码块。最多 3 条；没有就给 []。
每条格式：{"kind":"long"或"temp","text":"..."}
- long：长期有效的（身份、长期偏好、固定习惯）
- temp：临时上下文（这几天在做的事、一次性的偏好）
不要记录助手自己说的话，不要记录用户没有提过的内容，不要复述整段对话。`

type memCandidate struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// extractMemory 保留旧调用：无来源信息时按全局记忆提炼。
func (a *API) extractMemory(userID int64, userMsg, asstMsg string) {
	a.extractMemoryWithSource(userID, userMsg, asstMsg, "", "", "", "", 0)
}

// extractMemoryWithSource 在每轮对话后异步抽取「关于我」的自动条目，并保留项目范围与对话/文件来源。
func (a *API) extractMemoryWithSource(userID int64, userMsg, asstMsg, projectID, sessionID, sourceLabel, sourceFileID string, sourceMessageID int64) {
	if a.st.GetPref(userID, "mem_confirm") == "2" || a.st.PrivacyMode(userID) {
		return // 用户关闭了自动记忆，或开启了隐私模式
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	row, uerr := a.st.GetUserByID(userID)
	if uerr != nil {
		return
	}
	// 优先用用户自己的模型做记忆抽取，避免普通用户在平台额度用完后连记忆也失效。
	m, own, merr := a.preferredBackgroundModel(row.User, "", false)
	if merr != nil {
		return
	}

	msgs := []map[string]any{
		{"role": "system", "content": memoryPrompt},
		{"role": "user", "content": "用户说：" + truncRunes(userMsg, 1500) + "\n\n助手回复（仅供参考，不要从中记录）：" + truncRunes(asstMsg, 600)},
	}
	out, _, _, err := a.completeForUser(ctx, m, own, msgs)
	if err != nil || strings.TrimSpace(out) == "" {
		return
	}
	cands := parseMemJSON(out)
	if len(cands) == 0 {
		return
	}
	existing, _ := a.st.ListMemories(userID)
	if len(existing) >= 200 {
		return
	}
	scoped, _ := a.st.ListMemoriesForPrompt(userID, projectID)
	for _, c := range cands {
		text := strings.TrimSpace(c.Text)
		text = strings.Trim(text, "\"“”")
		if utf8.RuneCountInString(text) < 2 || utf8.RuneCountInString(text) > 160 {
			continue
		}
		kind := c.Kind
		if kind != "temp" {
			kind = "long"
		}
		dup := false
		for _, e := range append(append([]store.Memory{}, existing...), scoped...) {
			if e.Text == text || strings.Contains(e.Text, text) || strings.Contains(text, e.Text) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		if a.st.GetPref(userID, "mem_confirm") == "1" {
			_ = a.st.AddMemoryCandidateMeta(userID, store.MemoryInput{
				Kind: kind, Text: text, ProjectID: projectID, Confidence: 0.75,
				SourceSessionID: sessionID, SourceMessageID: sourceMessageID, SourceLabel: sourceLabel, SourceFileID: sourceFileID,
			})
			continue
		}
		if _, err := a.st.AddMemoryMeta(userID, store.MemoryInput{
			Kind: kind, Text: text, Source: "auto", ProjectID: projectID, Confidence: 0.75,
			SourceSessionID: sessionID, SourceMessageID: sourceMessageID, SourceLabel: sourceLabel, SourceFileID: sourceFileID,
		}); err == nil {
			existing = append(existing, store.Memory{Text: text, Kind: kind, ProjectID: projectID})
			if len(existing) >= 200 {
				break
			}
		}
	}
}

func parseMemJSON(s string) []memCandidate {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	i := strings.Index(s, "[")
	j := strings.LastIndex(s, "]")
	if i < 0 || j <= i {
		return nil
	}
	var arr []memCandidate
	if err := json.Unmarshal([]byte(s[i:j+1]), &arr); err != nil {
		return nil
	}
	return arr
}

func truncRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// complete 非流式调用模型（走同一套通道/密钥候选链）。
func (a *API) complete(ctx context.Context, m config.Model, msgs []map[string]any) (string, error) {
	providers, _ := a.st.ProvidersForModel(m.ID)
	if len(providers) == 0 && a.cfg.UpstreamBase != "" {
		providers = []store.Provider{{ID: "env", BaseURL: a.cfg.UpstreamBase, Keys: []string{a.cfg.UpstreamKey}, Models: []string{m.ID}}}
	}
	if len(providers) == 0 {
		return "", io.EOF
	}
	upstreamModel := m.Upstream
	if upstreamModel == "" {
		upstreamModel = m.ID
	}
	body, _ := json.Marshal(map[string]any{"model": upstreamModel, "messages": msgs, "stream": false})
	var lastErr error
	for _, p := range providers {
		cli := a.modelHTTPClient(p.ID)
		keys := p.Keys
		if len(keys) == 0 {
			keys = []string{""}
		}
		for _, key := range keys {
			for _, base := range baseURLCandidates(p.BaseURL) {
				req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/chat/completions", bytes.NewReader(body))
				if err != nil {
					lastErr = err
					continue
				}
				req.Header.Set("Content-Type", "application/json")
				if key != "" {
					req.Header.Set("Authorization", "Bearer "+key)
				}
				resp, err := cli.Do(req)
				if err != nil {
					lastErr = err
					continue
				}
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
				resp.Body.Close()
				if resp.StatusCode != 200 {
					// 保留状态码与响应片段：调用方（记忆总结、体验区、评测）据此判断是额度、鉴权还是地址问题。
					lastErr = &upstreamHTTPError{Status: resp.StatusCode, Body: string(raw)}
					continue
				}
				var out struct {
					Choices []struct {
						Message struct{ Content string } `json:"message"`
					} `json:"choices"`
				}
				if err := json.Unmarshal(raw, &out); err != nil || len(out.Choices) == 0 {
					lastErr = io.ErrUnexpectedEOF
					continue
				}
				return out.Choices[0].Message.Content, nil
			}
		}
	}
	if lastErr == nil {
		lastErr = io.EOF
	}
	return "", lastErr
}
