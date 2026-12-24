package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/store"
)

// ---------- 我的模型（用户自带 key，不扣平台额度） ----------

// validModelBaseURL 校验用户填写的模型接口地址：必须是公网 http(s) 地址，避免 SSRF 或误填本机地址。
func validModelBaseURL(raw string, allowPrivate bool) error {
	pu, err := url.Parse(raw)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return errors.New("接口地址需要是 http:// 或 https:// 开头的完整地址")
	}
	if host := strings.ToLower(strings.TrimSuffix(pu.Hostname(), ".")); !allowPrivate {
		if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
			return errors.New("接口地址不能是内网或本机地址；如果使用本地模型，请填写可公网访问的地址")
		}
	}
	if allowPrivate {
		return nil
	}
	if err := safehttp.ValidPublicURL(raw); err != nil {
		return errors.New("接口地址不能是内网或本机地址；如果使用本地模型，请填写可公网访问的地址")
	}
	return nil
}

func (a *API) handleListUserModels(w http.ResponseWriter, r *http.Request, u store.User) {
	ms, _ := a.st.ListUserModels(u.ID)
	writeJSON(w, 200, map[string]any{"models": ms})
}

func (a *API) handleAddUserModel(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Name    string `json:"name"`
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
		Model   string `json:"model"`
		Vision  bool   `json:"vision"`
		Context int    `json:"context"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.APIKey = strings.TrimSpace(in.APIKey)
	in.Model = strings.TrimSpace(in.Model)
	if in.Name == "" || in.BaseURL == "" || in.Model == "" {
		writeErr(w, 400, "名称、接口地址、模型 ID 都要填")
		return
	}
	if len([]rune(in.Name)) > 30 {
		writeErr(w, 400, "名称最多 30 个字")
		return
	}
	if err := validModelBaseURL(in.BaseURL, a.allowPrivateModelURL); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	cur, _ := a.st.ListUserModels(u.ID)
	if len(cur) >= maxUserModels {
		writeErr(w, 400, fmt.Sprintf("最多添加 %d 个自定义模型", maxUserModels))
		return
	}
	if in.Context <= 0 || in.Context > 2_000_000 {
		in.Context = 128000
	}
	m, err := a.st.AddUserModel(store.UserModel{UserID: u.ID, Name: in.Name, BaseURL: in.BaseURL, Key: in.APIKey, Model: in.Model, Vision: in.Vision, Context: in.Context})
	if err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"model": m})
}

const maxUserModels = 50

// handleAddUserModelsBatch 一次添加识别到的多个模型（同一个接口地址与 Key），已存在的自动跳过。
func (a *API) handleAddUserModelsBatch(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		BaseURL    string `json:"base_url"`
		APIKey     string `json:"api_key"`
		NamePrefix string `json:"name_prefix"`
		Items      []struct {
			Model  string `json:"model"`
			Name   string `json:"name"`
			Vision bool   `json:"vision"`
		} `json:"items"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.APIKey = strings.TrimSpace(in.APIKey)
	in.NamePrefix = strings.TrimSpace(in.NamePrefix)
	if in.BaseURL == "" || len(in.Items) == 0 {
		writeErr(w, 400, "接口地址和要添加的模型不能为空")
		return
	}
	if len(in.Items) > maxUserModels {
		writeErr(w, 400, fmt.Sprintf("一次最多添加 %d 个模型", maxUserModels))
		return
	}
	if err := validModelBaseURL(in.BaseURL, a.allowPrivateModelURL); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	cur, _ := a.st.ListUserModels(u.ID)
	have := map[string]bool{}
	for _, m := range cur {
		have[strings.ToLower(strings.TrimRight(m.BaseURL, "/"))+"|"+m.Model] = true
	}
	added := []store.UserModel{}
	skipped := []string{}
	seen := map[string]bool{}
	for _, it := range in.Items {
		model := strings.TrimSpace(it.Model)
		if model == "" {
			continue
		}
		key := strings.ToLower(in.BaseURL) + "|" + model
		if have[key] || seen[key] {
			skipped = append(skipped, model)
			continue
		}
		if len(cur)+len(added) >= maxUserModels {
			skipped = append(skipped, model)
			continue
		}
		name := strings.TrimSpace(it.Name)
		if name == "" {
			if in.NamePrefix != "" {
				name = in.NamePrefix + " · " + model
			} else {
				name = model
			}
		}
		if rs := []rune(name); len(rs) > 30 {
			name = string(rs[:30])
		}
		m, err := a.st.AddUserModel(store.UserModel{UserID: u.ID, Name: name, BaseURL: in.BaseURL, Key: in.APIKey, Model: model, Vision: it.Vision, Context: 128000})
		if err != nil {
			continue
		}
		seen[key] = true
		added = append(added, m)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "added": added, "added_count": len(added), "skipped": skipped, "skipped_count": len(skipped)})
}

func (a *API) handleDeleteUserModel(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	if cfg, err := a.st.GetCodeSearchSettings(u.ID); err == nil && cfg.UserModelID == id {
		// 删掉被语义代码搜索引用的模型时，一并关闭向量配置，避免留下失效引用。
		_ = a.st.ResetCodeSearchSettings(u.ID)
	}
	_ = a.st.DeleteUserModel(u.ID, id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleUpdateUserModel 修改已有自定义模型；API Key 留空表示沿用原来的 Key。
func (a *API) handleUpdateUserModel(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	if _, err := a.st.GetUserModel(u.ID, id); err != nil {
		writeErr(w, 404, "模型不存在")
		return
	}
	var in struct {
		Name    string `json:"name"`
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
		Model   string `json:"model"`
		Vision  bool   `json:"vision"`
		Context int    `json:"context"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.APIKey = strings.TrimSpace(in.APIKey)
	in.Model = strings.TrimSpace(in.Model)
	if in.Name == "" || in.BaseURL == "" || in.Model == "" {
		writeErr(w, 400, "名称、接口地址、模型 ID 都要填")
		return
	}
	if len([]rune(in.Name)) > 30 {
		writeErr(w, 400, "名称最多 30 个字")
		return
	}
	if err := validModelBaseURL(in.BaseURL, a.allowPrivateModelURL); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if in.Context <= 0 || in.Context > 2_000_000 {
		in.Context = 128000
	}
	m, err := a.st.UpdateUserModel(u.ID, id, in.Name, in.BaseURL, in.APIKey, in.Model, in.Vision, in.Context)
	if err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"model": m})
}

// handleTestUserModel 发一条极短的 chat/completions 请求检查地址、Key、模型 ID 是否可用。
func (a *API) handleTestUserModel(w http.ResponseWriter, r *http.Request, u store.User) {
	m, err := a.st.GetUserModel(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "模型不存在")
		return
	}
	if err := validModelBaseURL(m.BaseURL, a.allowPrivateModelURL); err != nil {
		writeErr(w, 400, "这个模型的接口地址无效："+err.Error())
		return
	}
	body, _ := json.Marshal(map[string]any{
		"model":      m.Model,
		"messages":   []map[string]any{{"role": "user", "content": "ping"}},
		"max_tokens": 8,
		"stream":     false,
	})
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	var resp *http.Response
	var raw []byte
	var ms int64
	var lastStatus int
	for _, base := range baseURLCandidates(m.BaseURL) {
		req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/chat/completions", bytes.NewReader(body))
		if err != nil {
			writeErr(w, 400, "接口地址格式不对")
			return
		}
		req.Header.Set("Content-Type", "application/json")
		if m.Key != "" {
			req.Header.Set("Authorization", "Bearer "+m.Key)
		}
		start := time.Now()
		r2, err := a.ownHTTPClient().Do(req)
		ms = time.Since(start).Milliseconds()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				writeErr(w, 504, "模型在 60 秒内没有返回结果：地址和 Key 已连通，但模型响应太慢或中转站正在排队；可稍后重试或换更快的模型")
				return
			}
			writeErr(w, 502, "连不上接口："+clientErrText(err))
			return
		}
		body2, rerr := io.ReadAll(io.LimitReader(r2.Body, 1<<20))
		r2.Body.Close()
		if rerr != nil && (errors.Is(rerr, context.DeadlineExceeded) || ctx.Err() != nil) {
			writeErr(w, 504, "模型在 60 秒内没有返回完整结果：地址和 Key 已连通，但模型响应太慢或中转站正在排队；可稍后重试或换更快的模型")
			return
		}
		if r2.StatusCode == 404 || r2.StatusCode == 405 {
			lastStatus = r2.StatusCode
			continue
		}
		resp, raw = r2, body2
		break
	}
	if resp == nil {
		if lastStatus != 0 {
			writeErr(w, 502, "这个地址下没有对话接口（HTTP "+fmt.Sprint(lastStatus)+"）：接口地址通常要以 /v1 结尾")
			return
		}
		writeErr(w, 502, "连不上接口，请检查地址")
		return
	}
	if resp.StatusCode != 200 {
		writeErr(w, 502, friendlyOwnModelHTTPError(resp.StatusCode, raw))
		return
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	_ = json.Unmarshal(raw, &out)
	reply := ""
	if len(out.Choices) > 0 {
		reply = strings.TrimSpace(out.Choices[0].Message.Content)
	}
	if reply == "" && len(out.Choices) == 0 {
		writeErr(w, 502, "接口有响应，但返回格式不像 OpenAI 兼容的 chat/completions")
		return
	}
	if len([]rune(reply)) > 60 {
		reply = string([]rune(reply)[:60]) + "…"
	}
	writeJSON(w, 200, map[string]any{"ok": true, "ms": ms, "reply": reply})
}

// normalizeModelBaseURL 接受用户常见的 /v1、/v1/、/v1/chat/completions 形式，统一到 /v1 根地址。
func normalizeModelBaseURL(raw string) string {
	b := strings.TrimSpace(raw)
	b = strings.TrimRight(b, "/")
	b = strings.TrimSuffix(b, "/chat/completions")
	b = strings.TrimRight(b, "/")
	return b
}

// handleDiscoverUserModels 用用户刚填的地址与 Key（或已保存模型的 Key）读取 OpenAI 兼容的 /models 列表，
// 方便直接在设置里点选切换模型，不必手打或固定模型 ID。
func (a *API) handleDiscoverUserModels(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
		ID      string `json:"id"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	base, key := normalizeModelBaseURL(in.BaseURL), strings.TrimSpace(in.APIKey)
	if in.ID != "" {
		if m, err := a.st.GetUserModel(u.ID, in.ID); err == nil {
			if base == "" {
				base = normalizeModelBaseURL(m.BaseURL)
			}
			if key == "" {
				key = m.Key
			}
		}
	}
	if base == "" {
		writeErr(w, 400, "先填接口地址（如 https://api.deepseek.com/v1）")
		return
	}
	if err := validModelBaseURL(base, a.allowPrivateModelURL); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var resp *http.Response
	var raw []byte
	var lastStatus int
	for _, cand := range baseURLCandidates(base) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cand+"/models", nil)
		if err != nil {
			writeErr(w, 400, "接口地址格式不对")
			return
		}
		req.Header.Set("Accept", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		r2, err := a.ownHTTPClient().Do(req)
		if err != nil {
			writeErr(w, 502, "连不上接口，请检查地址或网络："+clientErrText(err))
			return
		}
		b2, _ := io.ReadAll(io.LimitReader(r2.Body, 2<<20))
		r2.Body.Close()
		// 路径不对常见两种表现：404/405，或者首页/文档页返回 200 但没有模型数组。都要换候选地址再试。
		if r2.StatusCode == 404 || r2.StatusCode == 405 || (r2.StatusCode == 200 && len(parseModelIDs(b2)) == 0) {
			lastStatus = r2.StatusCode
			continue
		}
		resp, raw = r2, b2
		break
	}
	if resp == nil {
		if lastStatus != 0 {
			writeErr(w, 502, "这个地址没有提供 /models 列表，可以手动填写模型 ID（很多接口地址要写成 …/v1）")
			return
		}
		writeErr(w, 502, "连不上接口，请检查地址")
		return
	}
	if resp.StatusCode != 200 {
		switch resp.StatusCode {
		case 401, 403:
			writeErr(w, 502, "鉴权失败：请检查 API Key 是否正确、是否有读取模型列表的权限")
		case 404:
			writeErr(w, 502, "这个地址没有提供 /models 列表（HTTP 404），可以改成以 /v1 结尾的地址，或直接手动填写模型 ID")
		default:
			writeErr(w, 502, friendlyOwnModelHTTPError(resp.StatusCode, raw))
		}
		return
	}
	ids := parseModelIDs(raw)
	if len(ids) == 0 {
		writeErr(w, 502, "接口有响应，但没有读到模型列表；确认地址是否以 /v1 结尾，或手动填写模型 ID")
		return
	}
	if len(ids) > 500 {
		ids = ids[:500]
	}
	writeJSON(w, 200, map[string]any{"ok": true, "models": ids, "count": len(ids)})
}

// parseModelIDs 兼容常见中转站返回格式：OpenAI data[]、models[]、直接字符串数组，以及带嵌套 model 的条目。
func parseModelIDs(raw []byte) []string {
	var seen = map[string]bool{}
	add := func(s string) string {
		s = strings.TrimSpace(s)
		if s == "" || len([]rune(s)) > 200 {
			return ""
		}
		return s
	}
	var ids []string
	push := func(s string) {
		s = add(s)
		if s != "" && !seen[s] {
			seen[s] = true
			ids = append(ids, s)
		}
	}
	var obj struct {
		Data   []any `json:"data"`
		Models []any `json:"models"`
	}
	if json.Unmarshal(raw, &obj) == nil && (len(obj.Data) > 0 || len(obj.Models) > 0) {
		list := obj.Data
		if len(list) == 0 {
			list = obj.Models
		}
		for _, it := range list {
			switch v := it.(type) {
			case string:
				push(v)
			case map[string]any:
				if s, _ := v["id"].(string); s != "" {
					push(s)
				} else if s, _ := v["name"].(string); s != "" {
					push(s)
				} else if s, _ := v["model"].(string); s != "" {
					push(s)
				}
			}
		}
	} else {
		var arr []any
		if json.Unmarshal(raw, &arr) == nil {
			for _, it := range arr {
				switch v := it.(type) {
				case string:
					push(v)
				case map[string]any:
					if s, _ := v["id"].(string); s != "" {
						push(s)
					}
				}
			}
		}
	}
	sort.SliceStable(ids, func(i, j int) bool { return strings.ToLower(ids[i]) < strings.ToLower(ids[j]) })
	return ids
}

// friendlyOwnModelHTTPError 把用户自带模型接口的 HTTP 报错翻成能行动的中文，不把上游 JSON/密钥提示直接抛给前端。
func friendlyOwnModelHTTPError(status int, raw []byte) string {
	low := strings.ToLower(string(raw))
	switch {
	case status == 401 || status == 403 || strings.Contains(low, "invalid api key") || strings.Contains(low, "authentication"):
		return "鉴权失败：API Key 无效、已过期，或没有访问这个模型的权限"
	case status == 404 || strings.Contains(low, "model_not_found") || strings.Contains(low, "does not exist"):
		return "接口或模型不存在：请检查接口地址是否以 /v1 结尾，以及模型 ID 是否填写正确"
	case status == 429 || strings.Contains(low, "insufficient_quota") || strings.Contains(low, "rate limit") || strings.Contains(low, "quota"):
		return "模型接口提示额度不足或请求过于频繁，请检查该平台的余额/限流后重试"
	case status >= 500:
		return fmt.Sprintf("模型接口暂时不可用（HTTP %d），请稍后重试", status)
	case status == 400:
		return "模型接口拒绝了请求（HTTP 400）：请确认该模型 ID 支持对话接口，并检查参数限制"
	}
	return fmt.Sprintf("模型接口返回异常（HTTP %d），请检查接口地址、模型 ID 与 Key", status)
}

func clientErrText(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "超过 20 秒没有响应"
	}
	// 不回显 Go 的原始 dial 错误（里面带内部 IP/端口细节），只给用户可行动的信息。
	return "请检查接口地址是否可从公网访问，以及网络/代理设置"
}
