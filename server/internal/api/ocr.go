package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

const ocrSystemPrompt = "你是文字识别（OCR）引擎。逐字转写图片里所有可见文字：保持原有阅读顺序和段落；表格转成 Markdown 表格；公式用 LaTeX；手写体也尽量辨认。只输出转写结果本身，不要解释、不要加任何前后缀。如果图片里确实没有文字，只输出：[未识别到文字]"

func (a *API) ocrModel() (config.Model, bool) {
	// 优先选当前健康（未被标记为额度耗尽/鉴权失败）的视觉模型；全部不可用时保留首个视觉模型，
	// 让上层给出明确原因，而不是直接说“没有配置视觉模型”。
	var fallback config.Model
	hasFallback := false
	if a.cfg.OCRModel != "" {
		if m, ok := a.modelByID(a.cfg.OCRModel); ok {
			if avail, _ := a.modelAvailable(m.ID); avail {
				return m, true
			}
			fallback, hasFallback = m, true
		}
	}
	for _, m := range a.autoModelList() {
		if !m.Vision {
			continue
		}
		if avail, _ := a.modelAvailable(m.ID); avail {
			return m, true
		}
		if !hasFallback {
			fallback, hasFallback = m, true
		}
	}
	return fallback, hasFallback
}

func (a *API) ocrProviders(m config.Model) []store.Provider {
	providers, _ := a.st.ProvidersForModel(m.ID)
	if len(providers) == 0 && a.cfg.UpstreamBase != "" {
		providers = []store.Provider{{ID: "env", Name: "env", BaseURL: a.cfg.UpstreamBase, Keys: []string{a.cfg.UpstreamKey}, Models: []string{m.ID}, Enabled: true}}
	}
	return providers
}

// callOCR 把图片发给平台视觉模型做纯转写（非流式，一次拿全）。
func (a *API) callOCR(ctx context.Context, m config.Model, dataURL string) (string, upstreamUsage, string, error) {
	return a.callOCRWithOwn(ctx, m, dataURL, nil)
}

// callOCRWithOwn 与 callOCR 相同，但支持直接使用用户自带视觉模型的地址和 Key。
func (a *API) callOCRWithOwn(ctx context.Context, m config.Model, dataURL string, own *store.UserModel) (string, upstreamUsage, string, error) {
	msgs := []map[string]any{
		{"role": "system", "content": ocrSystemPrompt},
		{"role": "user", "content": []map[string]any{
			{"type": "text", "text": "请识别这张图里的全部文字。"},
			{"type": "image_url", "image_url": map[string]any{"url": dataURL}},
		}},
	}
	upstreamModel := m.Upstream
	if upstreamModel == "" {
		upstreamModel = m.ID
	}
	body, _ := json.Marshal(map[string]any{"model": upstreamModel, "messages": msgs, "stream": false})
	provs := a.ocrProviders(m)
	if own != nil {
		provs = []store.Provider{{ID: "own", Name: "我的模型", BaseURL: own.BaseURL, Keys: []string{own.Key}, Models: []string{m.ID}, Enabled: true}}
	}
	var lastErr error
	for _, p := range provs {
		keys := p.Keys
		if len(keys) == 0 {
			keys = []string{""}
		}
	keyLoop:
		for _, k := range keys {
			for _, base := range baseURLCandidates(p.BaseURL) {
				cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
				req, err := http.NewRequestWithContext(cctx, "POST", base+"/chat/completions", bytes.NewReader(body))
				if err != nil {
					cancel()
					return "", upstreamUsage{}, p.ID, err
				}
				req.Header.Set("Content-Type", "application/json")
				if k != "" {
					req.Header.Set("Authorization", "Bearer "+k)
				}
				resp, err := a.modelHTTPClient(p.ID).Do(req)
				if err != nil {
					cancel()
					lastErr = err
					break
				}
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
				resp.Body.Close()
				cancel()
				if resp.StatusCode != 200 {
					lastErr = fmt.Errorf("upstream %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
					if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
						continue
					}
					continue keyLoop
				}
				var out struct {
					Choices []struct {
						Message struct {
							Content string `json:"content"`
						} `json:"message"`
					} `json:"choices"`
					Usage upstreamUsage `json:"usage"`
				}
				if err := json.Unmarshal(raw, &out); err != nil || len(out.Choices) == 0 {
					lastErr = fmt.Errorf("上游返回格式不对")
					continue
				}
				t := strings.TrimSpace(out.Choices[0].Message.Content)
				t = stripCodeFence(t)
				return t, out.Usage, p.ID, nil
			}
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有可用的模型通道")
	}
	if own == nil {
		a.mh.noteErr(m.ID, lastErr)
	} else {
		a.markOwnModelDown(own.ID, lastErr)
	}
	return "", upstreamUsage{}, "", lastErr
}

func stripCodeFence(t string) string {
	t = strings.TrimSpace(t)
	if strings.HasPrefix(t, "```") && strings.HasSuffix(t, "```") && len(t) > 6 {
		lines := strings.Split(t, "\n")
		if len(lines) >= 2 {
			return strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
		}
	}
	return t
}

// handleOCR 独立文字识别：对「我的文件」里的一张图片做 OCR，返回文字并写回文件正文。
// 支持指定 model（平台或用户自带模型）；不指定时优先用用户自己的视觉模型，不消耗平台额度。
func (a *API) handleOCR(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		FileID string `json:"file_id"`
		Model  string `json:"model"`
	}
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.FileID) == "" {
		writeErr(w, 400, "缺少 file_id")
		return
	}
	f, err := a.st.GetFile(u.ID, in.FileID)
	if err != nil {
		writeErr(w, 404, "文件不存在")
		return
	}
	if f.Kind != "image" {
		writeErr(w, 400, "独立文字识别目前只支持图片（PDF/Word 请在对话里随消息附上，系统会自动抽取正文）")
		return
	}
	m, own, merr := a.preferredBackgroundModel(u, in.Model, true)
	if merr != nil {
		writeErr(w, 502, merr.Error())
		return
	}
	// 额度：平台模型与对话共用每日免费条数；用户自带模型不占平台额度。
	releaseQuota := func() {}
	paying := false
	if own == nil {
		rel, pay, qmsg := a.reservePlatformQuota(u, a.quoteHoldMicro(m.ID, 800))
		if qmsg != "" {
			writeErr(w, 429, qmsg)
			return
		}
		releaseQuota, paying = rel, pay
		defer releaseQuota()
	}
	data, err := os.ReadFile(filepath.Join(a.cfg.DataDir, "files", f.RelPath))
	if err != nil {
		writeErr(w, 500, "读取图片失败")
		return
	}
	if len(data) > int(a.cfg.MaxUploadBytes) {
		writeErr(w, 400, "图片太大，无法识别")
		return
	}
	mime := mimeForImage(f.Name)
	dataURL := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	text, usage, provID, err := a.callOCRWithOwn(r.Context(), m, dataURL, own)
	if err != nil {
		if own != nil {
			writeErr(w, 502, "文字识别失败：请检查自带模型的接口地址、模型 ID、Key 以及是否支持看图")
		} else {
			writeErr(w, 502, "文字识别失败：上游模型暂时不可用，请稍后再试")
		}
		return
	}
	if rn := []rune(text); len(rn) > 200000 {
		text = string(rn[:200000])
	}
	_ = a.st.UpdateFileText(u.ID, f.ID, text)

	// 计费与用量（和平台模型对话同口径）
	pt, ct := usage.PromptTokens, usage.CompletionTokens
	if pt == 0 {
		pt = 800 + len(data)/1500
	}
	if ct == 0 {
		ct = estTokens(text)
	}
	pricePerK := a.st.GetPrice(m.ID)
	cost := int64(pt+ct) * pricePerK / 1000
	if cost < 0 {
		cost = 0
	}
	if own != nil {
		// 自带模型：只记一条 0 成本调用日志，不扣余额、不占平台每日免费条数
		_ = a.st.AddUsageLog(store.UsageLog{UserID: u.ID, SessionID: "", ModelID: m.ID, ProviderID: "own", PromptTokens: pt, CompletionTokens: ct, CostMicro: 0, Route: "ocr-own"})
		cost = 0
	} else {
		if paying && cost > 0 {
			_ = a.st.AddBalance(u.ID, -cost)
		}
		_ = a.st.AddUsageLog(store.UsageLog{UserID: u.ID, SessionID: "", ModelID: m.ID, ProviderID: provID, PromptTokens: pt, CompletionTokens: ct, CostMicro: cost, Route: "ocr"})
		_ = a.st.IncrUsage(u.ID)
	}

	writeJSON(w, 200, map[string]any{
		"file_id": f.ID, "name": f.Name, "text": text, "chars": len([]rune(text)),
		"model": m.ID, "model_name": m.Name, "own": own != nil, "cost_micro": cost, "charged": paying,
		"empty": strings.TrimSpace(text) == "" || strings.Contains(text, "未识别到文字"),
	})
}

func mimeForImage(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	}
	return "image/jpeg"
}
