package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/observability"
	"badseed.local/internal/safehttp"
	"badseed.local/internal/search"
	"badseed.local/internal/store"

	"github.com/tmaxmax/go-sse"
	"go.opentelemetry.io/otel/attribute"
)

type toolSpec struct {
	Name string
	Desc string
}

var toolSpecs = []toolSpec{
	{"web_search", `联网搜索。参数 {"query":"搜索词"}`},
	{"kb_search", `检索用户资料库里的文档片段。参数 {"query":"关键词"}`},
	{"list_files", `列出用户上传的文件。参数 {}`},
	{"read_file", `读取用户某个文件的正文（按文件名匹配）。参数 {"name":"文件名或其中几个字"}`},
	{"add_reminder", `给用户创建一个一次性提醒（需要用户确认后才会真正创建）。参数 {"text":"提醒内容","in_minutes":分钟数}`},
}

// 工具 JSON Schema，用于 OpenAI 兼容的原生 function calling。
func toolSchema(name string) map[string]any {
	switch name {
	case "web_search":
		return map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}, "required": []string{"query"}}
	case "kb_search":
		return map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}, "required": []string{"query"}}
	case "list_files":
		return map[string]any{"type": "object", "properties": map[string]any{}}
	case "read_file":
		return map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}}, "required": []string{"name"}}
	case "add_reminder":
		return map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}, "in_minutes": map[string]any{"type": "integer"}}, "required": []string{"text"}}
	}
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

type nativeToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// toolEndpoint 是调用 chat/completions（带 tools）的一个候选通道。
type toolEndpoint struct {
	ID      string
	BaseURL string
	Key     string
	Safe    bool // 用户自带模型：启用 SSRF 防护
}

type toolHTTPOpts struct {
	Timeout time.Duration
	MaxBody int64
	Stream  bool
	OnDelta func(string)
}

// parseToolStream 解析 OpenAI 兼容的 SSE 流，累计正文与分片的 tool_calls。
func parseToolStream(r io.Reader, onDelta func(string)) (string, []nativeToolCall, upstreamUsage, bool, error) {
	var content strings.Builder
	type accTC struct {
		id, typ, name string
		args          strings.Builder
	}
	acc := map[int]*accTC{}
	order := []int{}
	var usage upstreamUsage
	emitted := false
	var streamErr error
	for ev, err := range sse.Read(r, &sse.ReadConfig{MaxEventSize: 4 << 20}) {
		if err != nil {
			streamErr = err
			break
		}
		data := strings.TrimSpace(ev.Data)
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *upstreamUsage `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Usage != nil {
			usage = *chunk.Usage
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.Content != "" {
				content.WriteString(ch.Delta.Content)
				emitted = true
				if onDelta != nil {
					onDelta(ch.Delta.Content)
				}
			}
			for _, tc := range ch.Delta.ToolCalls {
				a := acc[tc.Index]
				if a == nil {
					a = &accTC{}
					acc[tc.Index] = a
					order = append(order, tc.Index)
				}
				if tc.ID != "" {
					a.id = tc.ID
				}
				if tc.Type != "" {
					a.typ = tc.Type
				}
				if tc.Function.Name != "" {
					if a.name == "" {
						a.name = tc.Function.Name
					} else if !strings.HasSuffix(a.name, tc.Function.Name) {
						a.name += tc.Function.Name
					}
				}
				if tc.Function.Arguments != "" {
					emitted = true
					a.args.WriteString(tc.Function.Arguments)
				}
			}
		}
	}
	if streamErr != nil {
		return content.String(), nil, usage, emitted, streamErr
	}
	calls := []nativeToolCall{}
	for _, idx := range order {
		a := acc[idx]
		if a.name == "" && a.args.Len() == 0 {
			continue
		}
		var c nativeToolCall
		c.ID = a.id
		c.Type = a.typ
		if c.Type == "" {
			c.Type = "function"
		}
		c.Function.Name = a.name
		c.Function.Arguments = a.args.String()
		calls = append(calls, c)
	}
	return content.String(), calls, usage, emitted, nil
}

// completeToolHTTP 是所有 function calling 共用的上游调用：统一处理多通道轮询、
// 非流式 JSON / SSE 流式解析、工具调用累计与 usage 统计，助手工具和智能体引擎都走这里。
func completeToolHTTP(ctx context.Context, eps []toolEndpoint, upstreamModel string, msgs []map[string]any, ts []map[string]any, opts toolHTTPOpts) (string, []nativeToolCall, upstreamUsage, string, error) {
	if len(eps) == 0 {
		return "", nil, upstreamUsage{}, "", io.EOF
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 25 * time.Second
	}
	if opts.MaxBody <= 0 {
		opts.MaxBody = 1 << 20
	}
	payload := map[string]any{"model": upstreamModel, "messages": msgs, "stream": opts.Stream}
	// 只有确实带工具时才发送 tools 字段：部分中转站/模型通道对空 tools 数组会直接返回 503，
	// 专项批改、意图识别这类纯文本/视觉调用不需要工具。
	if len(ts) > 0 {
		payload["tools"] = ts
		payload["tool_choice"] = "auto"
	}
	body, _ := json.Marshal(payload)
	var lastErr error
outer:
	for _, ep := range eps {
		cli := &http.Client{Timeout: opts.Timeout}
		if ep.Safe {
			cli = safehttp.NewClient(opts.Timeout)
		}
		if strings.TrimSpace(ep.BaseURL) == "" {
			continue
		}
		// 与普通对话共用同一套地址补全：用户常填漏 /v1 或带 /chat/completions，
		// 智能体工具调用以前直接拼 /chat/completions，导致只在这里 404/502/503。
		for _, base := range baseURLCandidates(ep.BaseURL) {
			var resp *http.Response
			nextEndpoint := false
			for attempt := 0; attempt < 3; attempt++ {
				if attempt > 0 {
					select {
					case <-ctx.Done():
						return "", nil, upstreamUsage{}, "", ctx.Err()
					case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
					}
				}
				req, err := http.NewRequestWithContext(ctx, "POST", base+"/chat/completions", bytes.NewReader(body))
				if err != nil {
					lastErr = err
					break
				}
				req.Header.Set("Content-Type", "application/json")
				if ep.Key != "" {
					req.Header.Set("Authorization", "Bearer "+ep.Key)
				}
				resp, err = cli.Do(req)
				if err == nil && resp.StatusCode == 200 {
					break
				}
				if err != nil {
					lastErr = err
					resp = nil
					if ctx.Err() != nil {
						return "", nil, upstreamUsage{}, "", ctx.Err()
					}
					continue
				}
				status := resp.StatusCode
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
				resp.Body.Close()
				resp = nil
				lastErr = fmt.Errorf("模型通道返回 HTTP %d：%s", status, truncRunes(string(raw), 160))
				// 404/405 可能是缺 /v1：换下一个候选地址；网关瞬态错误先重试；
				// 其余业务错误（401/403/429 等）直接换通道，不在同一地址上死耗。
				if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
					break
				}
				if status != http.StatusBadGateway && status != http.StatusServiceUnavailable && status != http.StatusGatewayTimeout {
					nextEndpoint = true
					break
				}
			}
			if resp == nil {
				if nextEndpoint {
					continue outer
				}
				continue
			}
			ct := resp.Header.Get("Content-Type")
			if opts.Stream && !strings.Contains(strings.ToLower(ct), "application/json") {
				text, calls, usage, emitted, perr := parseToolStream(resp.Body, opts.OnDelta)
				resp.Body.Close()
				if perr != nil {
					lastErr = perr
					if emitted {
						return text, calls, usage, ep.ID, perr
					}
					continue
				}
				return text, calls, usage, ep.ID, nil
			}
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, opts.MaxBody))
			resp.Body.Close()
			var out struct {
				Choices []struct {
					Message struct {
						Content   string           `json:"content"`
						ToolCalls []nativeToolCall `json:"tool_calls"`
					} `json:"message"`
				} `json:"choices"`
				Usage upstreamUsage `json:"usage"`
			}
			if err := json.Unmarshal(raw, &out); err != nil || len(out.Choices) == 0 {
				lastErr = io.ErrUnexpectedEOF
				continue
			}
			if opts.OnDelta != nil && out.Choices[0].Message.Content != "" {
				opts.OnDelta(out.Choices[0].Message.Content)
			}
			return out.Choices[0].Message.Content, out.Choices[0].Message.ToolCalls, out.Usage, ep.ID, nil
		}
	}
	if lastErr == nil {
		lastErr = io.EOF
	}
	return "", nil, upstreamUsage{}, "", lastErr
}

// completeNative 用 OpenAI 兼容的 tools 参数做一次非流式调用（原生 function calling）。
func (a *API) completeNative(ctx context.Context, m config.Model, own *store.UserModel, msgs []map[string]any, tools []string) (string, []nativeToolCall, upstreamUsage, error) {
	obs := a.obsRuntime()
	provider := "platform"
	if own != nil {
		provider = "own"
	}
	attrs := []attribute.KeyValue{attribute.String("badseed.model", m.ID), attribute.String("badseed.provider", provider)}
	if tid := observability.TaskIDFromContext(ctx); tid != "" {
		attrs = append(attrs, attribute.String("badseed.task_id", tid))
	}
	ctx, span := obs.StartSpan(ctx, "model.chat.native", attrs...)
	started := time.Now()
	content, calls, usage, err := a.completeNativeInner(ctx, m, own, msgs, tools)
	observability.FinishSpan(span, err)
	obs.RecordModel(provider, m.ID, err == nil, time.Since(started), 0)
	return content, calls, usage, err
}

func (a *API) completeNativeInner(ctx context.Context, m config.Model, own *store.UserModel, msgs []map[string]any, tools []string) (string, []nativeToolCall, upstreamUsage, error) {
	upstreamModel := m.Upstream
	if upstreamModel == "" {
		upstreamModel = m.ID
	}
	var providers []store.Provider
	if own != nil {
		upstreamModel = own.Model
		providers = []store.Provider{{ID: "own", Name: "我的模型", BaseURL: own.BaseURL, Keys: []string{own.Key}, Models: []string{m.ID}}}
	} else {
		providers, _ = a.st.ProvidersForModel(m.ID)
		if len(providers) == 0 && a.cfg.UpstreamBase != "" {
			providers = []store.Provider{{ID: "env", BaseURL: a.cfg.UpstreamBase, Keys: []string{a.cfg.UpstreamKey}, Models: []string{m.ID}}}
		}
	}
	if len(providers) == 0 {
		return "", nil, upstreamUsage{}, io.EOF
	}
	ts := make([]map[string]any, 0, len(tools))
	for _, n := range tools {
		desc := ""
		for _, sp := range toolSpecs {
			if sp.Name == n {
				desc = sp.Desc
			}
		}
		ts = append(ts, map[string]any{"type": "function", "function": map[string]any{"name": n, "description": desc, "parameters": toolSchema(n)}})
	}
	eps := []toolEndpoint{}
	for _, p := range providers {
		keys := p.Keys
		if len(keys) == 0 {
			keys = []string{""}
		}
		for _, key := range keys {
			eps = append(eps, toolEndpoint{ID: p.ID, BaseURL: p.BaseURL, Key: key, Safe: p.ID == "own" && a.ownSafeEnabled()})
		}
	}
	content, calls, usage, _, err := completeToolHTTP(ctx, eps, upstreamModel, msgs, ts, toolHTTPOpts{Timeout: 25 * time.Second, MaxBody: 1 << 20})
	return content, calls, usage, err
}

// runAssistantTools 优先走原生 function calling（工具循环最多 3 轮），模型/通道不支持时回退到提示词调度。
func (a *API) runAssistantTools(ctx context.Context, u store.User, m config.Model, own *store.UserModel, tools []string, userMsg, sessionID string, send func(any)) (string, upstreamUsage) {
	allowed := []string{}
	allowSet := map[string]bool{}
	for _, ts := range toolSpecs {
		for _, t := range tools {
			if t == ts.Name && !allowSet[t] && allowedTool(t) {
				allowed = append(allowed, t)
				allowSet[t] = true
			}
		}
	}
	if len(allowed) == 0 {
		return "", upstreamUsage{}
	}
	// 纯 BYOK 部署时平台模型列表可能为空，不能直接索引 cfg.Models[0]。
	mm := m
	if mm.ID == "" && len(a.cfg.Models) > 0 {
		mm = a.cfg.Models[0]
	}
	if own == nil && mm.ID == "" {
		return "", upstreamUsage{}
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if notes, ok, u1 := a.runToolsNative(cctx, u, mm, own, allowed, allowSet, userMsg, sessionID, send); ok {
		return notes, u1
	} else {
		notes2, u2 := a.runAssistantToolsLegacy(cctx, u, mm, own, allowSet, userMsg, sessionID, send)
		u1.PromptTokens += u2.PromptTokens
		u1.CompletionTokens += u2.CompletionTokens
		return notes2, u1
	}
}

func allowedTool(name string) bool {
	for _, s := range toolSpecs {
		if s.Name == name {
			return true
		}
	}
	return false
}

// dispatchTool 统一执行/登记一次工具调用，并发出前端事件；原生与兼容两条链路共用。
// 返回给模型的工具结果内容、可注入回答上下文的摘要，以及是否算作一次有效调用。
func (a *API) dispatchTool(ctx context.Context, u store.User, name string, args map[string]any, sessionID string, send func(any)) (modelContent, note string, used bool) {
	if name == "add_reminder" {
		raw, _ := json.Marshal(args)
		text := argStr(args, "text")
		mins := argInt(args, "in_minutes")
		if mins <= 0 {
			mins = 30
		}
		summary := fmt.Sprintf("创建提醒：%s（%d 分钟后）", truncRunes(text, 30), mins)
		p, err := a.st.AddPendingAction(u.ID, sessionID, name, string(raw), summary)
		if err != nil {
			return "创建待确认操作失败", "", false
		}
		send(map[string]any{"type": "tool_confirm", "id": p.ID, "name": name, "summary": summary})
		send(map[string]any{"type": "tool", "name": name, "summary": summary + "（等待用户确认）"})
		return "已向用户展示确认卡片，等待用户点击确认后才会创建提醒。", "【待用户确认】" + summary, true
	}
	res, summary := a.execTool(ctx, u, name, args)
	send(map[string]any{"type": "tool", "name": name, "summary": summary})
	modelContent = truncRunes(res, 4000)
	if strings.TrimSpace(res) != "" {
		note = fmt.Sprintf("[%s] %s\n%s", name, summary, truncRunes(res, 2500))
		return modelContent, note, true
	}
	return modelContent, "", false
}

func (a *API) runToolsNative(ctx context.Context, u store.User, m config.Model, own *store.UserModel, allowed []string, allowSet map[string]bool, userMsg, sessionID string, send func(any)) (string, bool, upstreamUsage) {
	msgs := []map[string]any{
		{"role": "system", "content": "你可以调用工具来帮助用户。需要最新信息、用户资料或创建提醒时调用对应工具；最多循环 3 轮。回答用中文，直接简洁。"},
		{"role": "user", "content": truncRunes(userMsg, 1500)},
	}
	var notes []string
	var total upstreamUsage
	for round := 0; round < 3; round++ {
		content, calls, u1, err := a.completeNative(ctx, m, own, msgs, allowed)
		total.PromptTokens += u1.PromptTokens
		total.CompletionTokens += u1.CompletionTokens
		if err != nil {
			if round == 0 {
				return "", false, total // 不支持原生工具调用，回退旧方案
			}
			return "【工具调用结果（供你回答时参考，引用时说明来自工具）】\n" + truncRunes(strings.Join(notes, "\n\n"), 5000), true, total
		}
		if len(calls) == 0 {
			if round == 0 {
				return "", true, total // 原生支持但判断不需要工具
			}
			// 最后一轮：模型给出最终文字，把它作为补充上下文
			if strings.TrimSpace(content) != "" {
				notes = append(notes, "【模型基于工具结果的初步整理】\n"+truncRunes(content, 1500))
			}
			break
		}
		// 把 assistant 的 tool_calls 加进对话历史
		tcs := make([]map[string]any, 0, len(calls))
		for _, c := range calls {
			tcs = append(tcs, map[string]any{"id": c.ID, "type": "function", "function": map[string]any{"name": c.Function.Name, "arguments": c.Function.Arguments}})
		}
		msgs = append(msgs, map[string]any{"role": "assistant", "content": content, "tool_calls": tcs})
		for _, c := range calls {
			name := c.Function.Name
			if !allowSet[name] {
				msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": c.ID, "content": "工具不可用"})
				continue
			}
			var args map[string]any
			_ = json.Unmarshal([]byte(c.Function.Arguments), &args)
			content, note, _ := a.dispatchTool(ctx, u, name, args, sessionID, send)
			msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": c.ID, "content": content})
			if note != "" {
				notes = append(notes, note)
			}
		}
	}
	if len(notes) == 0 {
		return "", true, total
	}
	return "【工具调用结果（供你回答时参考，引用时说明来自工具）】\n" + truncRunes(strings.Join(notes, "\n\n"), 5000), true, total
}

// runAssistantToolsLegacy 兼容不支持原生 tools 参数的通道：让模型输出 JSON 数组决定调用哪些工具，支持最多 3 轮。
func (a *API) runAssistantToolsLegacy(ctx context.Context, u store.User, m config.Model, own *store.UserModel, allowSet map[string]bool, userMsg, sessionID string, send func(any)) (string, upstreamUsage) {
	var lines []string
	for _, ts := range toolSpecs {
		if allowSet[ts.Name] {
			lines = append(lines, "- "+ts.Name+"："+ts.Desc)
		}
	}
	prompt := "你是工具调度器。可用工具：\n" + strings.Join(lines, "\n") +
		"\n\n根据用户最新一条消息判断是否需要调用工具（最多 3 个）。只输出 JSON 数组，格式 [{\"tool\":\"工具名\",\"args\":{...}}]；不需要就输出 []。不要输出解释或代码块。"
	var notes []string
	var total upstreamUsage
	for round := 0; round < 3; round++ {
		out, u1, _, err := a.completeForUser(ctx, m, own, []map[string]any{{"role": "system", "content": prompt}, {"role": "user", "content": truncRunes(userMsg, 1500)}, {"role": "user", "content": "之前的工具结果：\n" + truncRunes(strings.Join(notes, "\n"), 3000)}})
		total.PromptTokens += u1.PromptTokens
		total.CompletionTokens += u1.CompletionTokens
		if err != nil {
			break
		}
		i, j := strings.Index(out, "["), strings.LastIndex(out, "]")
		if i < 0 || j <= i {
			break
		}
		var calls []struct {
			Tool string         `json:"tool"`
			Args map[string]any `json:"args"`
		}
		if json.Unmarshal([]byte(out[i:j+1]), &calls) != nil || len(calls) == 0 {
			break
		}
		roundNotes := 0
		for k, c := range calls {
			if k >= 3 || !allowSet[c.Tool] {
				continue
			}
			_, note, used := a.dispatchTool(ctx, u, c.Tool, c.Args, sessionID, send)
			if note != "" {
				notes = append(notes, note)
			}
			if used {
				roundNotes++
			}
		}
		if roundNotes == 0 {
			break
		}
	}
	if len(notes) == 0 {
		return "", total
	}
	return "【工具调用结果（供你回答时参考，引用时说明来自工具）】\n" + truncRunes(strings.Join(notes, "\n\n"), 5000), total
}

func argStr(args map[string]any, key string) string {
	if v, ok := args[key]; ok {
		if s, ok := v.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// argRawStr 读取不做 TrimSpace 的字符串参数：文件内容、补丁与替换文本的首尾空白、
// 换行具有语义，不能沿用路径/命令用的 argStr。
func argRawStr(args map[string]any, key string) string {
	if v, ok := args[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func argInt(args map[string]any, key string) int {
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}

func (a *API) execTool(ctx context.Context, u store.User, name string, args map[string]any) (string, string) {
	switch name {
	case "web_search":
		q := argStr(args, "query")
		if q == "" {
			return "", "联网搜索（缺少关键词）"
		}
		rs, err := search.SearchCachedWith(ctx, q, 5, a.searchForUser(u))
		if err != nil || len(rs) == 0 {
			return "没有搜到结果。", "联网搜索：" + truncRunes(q, 20)
		}
		var b strings.Builder
		for i, r := range rs {
			fmt.Fprintf(&b, "%d. %s\n%s\n%s\n", i+1, r.Title, r.Snippet, r.URL)
		}
		return b.String(), "联网搜索：" + truncRunes(q, 20)
	case "kb_search":
		q := argStr(args, "query")
		rep, err := a.searchKnowledgeForUser(ctx, u, q, []string{"file", "note", "memory"}, 4, "auto", "")
		if err != nil {
			return "知识检索失败：" + err.Error(), "资料库检索：" + truncRunes(q, 20)
		}
		if len(rep.Results) == 0 {
			return "资料库里没有找到相关内容。", "资料库检索：" + truncRunes(q, 20)
		}
		var b strings.Builder
		if rep.Warning != "" {
			fmt.Fprintf(&b, "提示：%s\n", rep.Warning)
		}
		for _, h := range rep.Results {
			label := "《" + h.Title + "》"
			switch h.SourceType {
			case "note":
				label = "《笔记：" + h.Title + "》"
			case "memory":
				label = "《记忆：" + h.Title + "》"
			}
			fmt.Fprintf(&b, "%s%s（来源：%s，位置 %d）\n", label, h.Snippet, h.Source, h.Offset)
		}
		return b.String(), "知识检索：" + truncRunes(q, 20)
	case "list_files":
		files, _ := a.st.ListFiles(u.ID, 30)
		if len(files) == 0 {
			return "用户还没有上传文件。", "查看文件列表"
		}
		var b strings.Builder
		for _, f := range files {
			fmt.Fprintf(&b, "- %s（%s，%d 字节，正文 %d 字）\n", f.Name, f.Kind, f.Size, f.TextLen)
		}
		return b.String(), fmt.Sprintf("查看文件列表（%d 个）", len(files))
	case "read_file":
		kw := argStr(args, "name")
		files, _ := a.st.ListFiles(u.ID, 100)
		for _, f := range files {
			if kw == "" || strings.Contains(f.Name, kw) || strings.Contains(kw, f.Name) {
				full, err := a.st.GetFile(u.ID, f.ID)
				if err != nil {
					continue
				}
				if strings.TrimSpace(full.Text) == "" {
					return "这个文件没有可读正文。", "读取文件：" + f.Name
				}
				return truncRunes(full.Text, 3000), "读取文件：" + f.Name
			}
		}
		return "没有找到这个文件。", "读取文件：" + truncRunes(kw, 20)
	case "add_reminder":
		text := argStr(args, "text")
		mins := argInt(args, "in_minutes")
		if text == "" {
			return "缺少提醒内容。", "创建提醒"
		}
		if mins <= 0 {
			mins = 30
		}
		due := time.Now().Unix() + int64(mins)*60
		if _, err := a.st.AddReminder(u.ID, text, due, "none", false); err != nil {
			return "创建提醒失败。", "创建提醒"
		}
		return fmt.Sprintf("已创建提醒：%s（%d 分钟后）", text, mins), "创建提醒：" + truncRunes(text, 20)
	}
	return "", name
}
