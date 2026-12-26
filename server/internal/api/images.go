package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/store"
)

// imageCfg 是图片生成服务配置：OpenAI 兼容的 /images/generations 接口。
type imageCfg struct {
	Base  string
	Key   string
	Model string
}

type generatedImage struct {
	FileID        string `json:"file_id"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	Size          int64  `json:"size"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
}

type imageGenError struct {
	Status  int
	Message string
}

func (e *imageGenError) Error() string { return e.Message }

func imageGenErr(status int, msg string) error {
	return &imageGenError{Status: status, Message: msg}
}

func (a *API) platformImage() imageCfg {
	c := imageCfg{}
	if svc, ok, _ := a.st.GetExternalService("image"); ok {
		c.Base = strings.TrimRight(strings.TrimSpace(svc.Values["base"]), "/")
		c.Key = strings.TrimSpace(svc.Values["key"])
		c.Model = strings.TrimSpace(svc.Values["model"])
	}
	if c.Model == "" {
		c.Model = "gpt-image-1"
	}
	return c
}

func (a *API) imageForUser(u store.User) (imageCfg, bool) {
	plat := a.platformImage()
	uc, ok := a.userCapValues(u, "image")
	if ok && uc["mode"] == "own" && strings.TrimSpace(uc["base"]) != "" && strings.TrimSpace(uc["key"]) != "" {
		c := imageCfg{
			Base:  strings.TrimRight(strings.TrimSpace(uc["base"]), "/"),
			Key:   strings.TrimSpace(uc["key"]),
			Model: strings.TrimSpace(uc["model"]),
		}
		if c.Model == "" {
			c.Model = "gpt-image-1"
		}
		return c, true
	}
	return plat, false
}

var imageSizeRe = regexp.MustCompile(`^([0-9]{2,4})x([0-9]{2,4})$`)

// normalizeImageSize 限制图片尺寸在合理范围，避免被上游拒绝或输出超大图。
func normalizeImageSize(raw string) (string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" || raw == "auto" {
		return "1024x1024", nil
	}
	m := imageSizeRe.FindStringSubmatch(raw)
	if m == nil {
		return "", errors.New("图片尺寸格式应为 宽x高，例如 1024x1024")
	}
	var w, h int
	_, _ = fmt.Sscanf(raw, "%dx%d", &w, &h)
	if w < 128 || h < 128 || w > 4096 || h > 4096 {
		return "", errors.New("图片尺寸需在 128–4096 像素之间")
	}
	return raw, nil
}

// stripImageCommand 兜底识别直接发给 /api/chat 的 /image 指令。
func stripImageCommand(raw string) (string, bool) {
	t := strings.TrimSpace(raw)
	lower := strings.ToLower(t)
	for _, p := range []string{"/image", "/img", "/画图", "/绘图", "/生成图片"} {
		if lower == p {
			return "", true
		}
		if strings.HasPrefix(lower, p+" ") || strings.HasPrefix(lower, p+"\n") {
			return strings.TrimSpace(t[len(p):]), true
		}
	}
	return raw, false
}

func cleanImageAlt(prompt string) string {
	s := strings.Join(strings.Fields(prompt), " ")
	if utf8.RuneCountInString(s) > 80 {
		s = string([]rune(s)[:80]) + "…"
	}
	if s == "" {
		return "AI 绘图"
	}
	return strings.ReplaceAll(s, "]", "）")
}

func imageExt(mime string) string {
	switch strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0])) {
	case "image/png":
		return "png"
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	default:
		return ""
	}
}

func decodeImageBytes(raw []byte) ([]byte, string, error) {
	if len(raw) == 0 {
		return nil, "", errors.New("返回了空图片")
	}
	if len(raw) > 10<<20 {
		return nil, "", errors.New("单张图片超过 10MB 限制")
	}
	mime := http.DetectContentType(raw)
	ext := imageExt(mime)
	if ext == "" {
		return nil, "", errors.New("返回内容不是支持的图片格式（PNG / JPG / WebP / GIF）")
	}
	return raw, ext, nil
}

func decodeImageBase64(b64 string) ([]byte, string, error) {
	b64 = strings.TrimSpace(b64)
	if strings.HasPrefix(b64, "data:") {
		if i := strings.Index(b64, ","); i >= 0 {
			b64 = b64[i+1:]
		}
	}
	var raw []byte
	var err error
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		raw, err = enc.DecodeString(b64)
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, "", errors.New("图片 base64 解码失败")
	}
	return decodeImageBytes(raw)
}

// generateImagesForUser 调用用户配置（或平台配置）的 OpenAI 兼容图片生成接口，并把结果存入「我的文件」。
func (a *API) generateImagesForUser(ctx context.Context, u store.User, prompt, size string, n int, sessionID string) ([]generatedImage, imageCfg, string, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, imageCfg{}, "", imageGenErr(400, "请描述想生成的画面，例如：雨夜霓虹灯下的城市街道，电影感")
	}
	if utf8.RuneCountInString(prompt) > 2000 {
		return nil, imageCfg{}, "", imageGenErr(400, "画面描述最多 2000 个字，请精简后重试")
	}
	if n <= 0 {
		n = 1
	}
	if n > 4 {
		n = 4
	}
	sz, err := normalizeImageSize(size)
	if err != nil {
		return nil, imageCfg{}, sz, imageGenErr(400, err.Error())
	}
	cfg, own := a.imageForUser(u)
	if cfg.Base == "" || cfg.Key == "" {
		return nil, cfg, sz, imageGenErr(503, "图片生成尚未开通：可在设置「模型与能力 → 图像」里填写自己的图片生成接口与 Key")
	}
	payload := map[string]any{
		"model":  cfg.Model,
		"prompt": prompt,
		"n":      n,
		"size":   sz,
	}
	call := func(withFormat bool) (int, []byte, error) {
		body := map[string]any{}
		for k, v := range payload {
			body[k] = v
		}
		if withFormat {
			body["response_format"] = "b64_json"
		}
		rawBody, _ := json.Marshal(body)
		reqCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, cfg.Base+"/images/generations", bytes.NewReader(rawBody))
		if err != nil {
			return 0, nil, errors.New("图片生成接口地址格式不正确")
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+cfg.Key)
		cli := &http.Client{Timeout: 125 * time.Second}
		if own && !a.allowPrivateModelURL {
			cli = safehttp.NewClient(125 * time.Second)
		}
		resp, err := cli.Do(req)
		if err != nil {
			if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
				return 0, nil, imageGenErr(504, "图片生成超时，请稍后重试或换一个更简单的描述")
			}
			return 0, nil, imageGenErr(502, "连不上图片生成服务，请检查接口地址或网络")
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 48<<20))
		return resp.StatusCode, raw, nil
	}
	status, raw, err := call(true)
	if err != nil {
		return nil, cfg, sz, err
	}
	// 部分新模型/网关不接受 response_format 参数，去掉后再试一次。
	if status == http.StatusBadRequest && bytes.Contains(bytes.ToLower(raw), []byte("response_format")) {
		status, raw, err = call(false)
		if err != nil {
			return nil, cfg, sz, err
		}
	}
	if status != http.StatusOK {
		return nil, cfg, sz, imageGenErr(502, upstreamProbeError("图片生成", status, raw))
	}
	var out struct {
		Data []struct {
			B64JSON       string `json:"b64_json"`
			URL           string `json:"url"`
			RevisedPrompt string `json:"revised_prompt"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, cfg, sz, imageGenErr(502, "图片生成接口返回格式不对（应返回 data 数组）")
	}
	if len(out.Data) == 0 {
		return nil, cfg, sz, imageGenErr(502, "图片生成接口没有返回图片，请检查模型名称或稍后重试")
	}
	items := make([]generatedImage, 0, len(out.Data))
	stamp := time.Now().Format("150405")
	for i, item := range out.Data {
		if i >= n {
			break
		}
		var data []byte
		var ext string
		var ierr error
		switch {
		case strings.TrimSpace(item.B64JSON) != "":
			data, ext, ierr = decodeImageBase64(item.B64JSON)
		case strings.TrimSpace(item.URL) != "":
			data, ext, ierr = a.fetchGeneratedImage(ctx, strings.TrimSpace(item.URL))
		case strings.HasPrefix(strings.TrimSpace(item.B64JSON), "data:"):
			data, ext, ierr = decodeImageBase64(item.B64JSON)
		default:
			ierr = errors.New("图片生成接口返回的条目缺少 b64_json 或 url")
		}
		if ierr != nil {
			if len(items) == 0 {
				return nil, cfg, sz, imageGenErr(502, ierr.Error())
			}
			continue
		}
		name := fmt.Sprintf("AI绘图-%s-%d.%s", stamp, i+1, ext)
		row, serr := a.saveUserFile(u, name, sessionID, data)
		if serr != nil {
			if len(items) == 0 {
				return nil, cfg, sz, imageGenErr(400, serr.Error())
			}
			continue
		}
		items = append(items, generatedImage{
			FileID:        row.ID,
			Name:          row.Name,
			URL:           "/api/files/" + row.ID + "?inline=1",
			Size:          row.Size,
			RevisedPrompt: strings.TrimSpace(item.RevisedPrompt),
		})
	}
	if len(items) == 0 {
		return nil, cfg, sz, imageGenErr(502, "图片生成结果无法保存，请检查资料库空间后重试")
	}
	return items, cfg, sz, nil
}

func (a *API) fetchGeneratedImage(ctx context.Context, rawURL string) ([]byte, string, error) {
	if strings.HasPrefix(rawURL, "data:") {
		return decodeImageBase64(rawURL)
	}
	pu, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil || pu.URL.Scheme == "" || pu.URL.Host == "" {
		return nil, "", errors.New("图片链接格式不正确")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req := pu.WithContext(reqCtx)
	cli := &http.Client{Timeout: 65 * time.Second}
	if !a.allowPrivateModelURL {
		cli = safehttp.NewClient(65 * time.Second)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, "", errors.New("下载生成图片失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("下载生成图片失败（HTTP %d）", resp.StatusCode)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 10<<20+1))
	return decodeImageBytes(raw)
}

func (a *API) handleGenerateImage(w http.ResponseWriter, r *http.Request, u store.User) {
	if !limiter.allow("image:"+fmt.Sprint(u.ID), 12, time.Minute) {
		rateLimited(w, "生成图片太频繁，请稍后再试")
		return
	}
	var in struct {
		Prompt    string `json:"prompt"`
		Size      string `json:"size"`
		N         int    `json:"n"`
		SessionID string `json:"session_id"`
	}
	if err := readJSONChecked(w, r, &in, 16<<10); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if a.moderationBlocked(r.Context(), strings.TrimSpace(in.Prompt)) {
		writeErr(w, 403, "内容包含不适合发布的信息，请修改后再试")
		return
	}
	items, cfg, size, err := a.generateImagesForUser(r.Context(), u, in.Prompt, in.Size, in.N, in.SessionID)
	if err != nil {
		var ge *imageGenError
		if errors.As(err, &ge) {
			writeErr(w, ge.Status, ge.Message)
			return
		}
		writeErr(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"images": items, "model": cfg.Model, "size": size})
}

// handleChatImage 处理对话里的 /image 指令：走同一套 SSE 协议并保存用户/助手消息，刷新后仍可查看图片。
func (a *API) handleChatImage(w http.ResponseWriter, r *http.Request, u store.User, in chatIn) {
	if !limiter.allow("chat:"+fmt.Sprint(u.ID), 30, time.Minute) {
		rateLimited(w, "发消息太快了，缓一秒再试")
		return
	}
	prompt := strings.TrimSpace(in.Message)
	if prompt == "" {
		writeErr(w, 400, "请在 /image 后面描述想画的画面，例如：/image 雨夜霓虹灯下的城市街道")
		return
	}
	if len(in.Images) > 0 || len(in.Files) > 0 {
		writeErr(w, 400, "画图指令暂不支持同时附带图片或文件，请单独描述画面后再试")
		return
	}
	if a.moderationBlocked(r.Context(), prompt) {
		writeErr(w, 403, "内容包含不适合发布的信息，请修改后再试")
		return
	}
	sess, err := a.sessionFor(u, in.SessionID)
	if err != nil {
		writeErr(w, 500, "会话创建失败")
		return
	}
	userMsg, err := a.st.AddMessage(sess.ID, "user", prompt, "")
	if err != nil {
		writeErr(w, 500, "消息保存失败")
		return
	}
	if sess.Title == "" || sess.Title == "新对话" {
		t := truncRunes(strings.ReplaceAll(prompt, "\n", " "), 18)
		if t != "" {
			_ = a.st.RenameSession(u.ID, sess.ID, t)
			sess.Title = t
		}
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "不支持流式输出")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	send := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}
	send(map[string]any{"type": "meta", "session_id": sess.ID, "user_message_id": userMsg.ID, "model": "image", "model_name": "图片生成", "route": "image"})
	send(map[string]any{"type": "intent", "primary": "image", "label": "图片生成", "confidence": 1, "source": "rule"})
	// 上游生成可能持续几十秒，定期发 SSE 注释保活，避免反向代理提前断开。
	hbStop := make(chan struct{})
	var hbWg sync.WaitGroup
	hbWg.Add(1)
	go func() {
		defer hbWg.Done()
		tk := time.NewTicker(15 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-hbStop:
				return
			case <-tk.C:
				fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
			}
		}
	}()
	items, _, _, gerr := a.generateImagesForUser(r.Context(), u, prompt, "", 1, sess.ID)
	close(hbStop)
	hbWg.Wait()
	if gerr != nil {
		msg := gerr.Error()
		var ge *imageGenError
		if errors.As(gerr, &ge) {
			msg = ge.Message
		}
		send(map[string]any{"type": "error", "message": msg})
		return
	}
	alt := cleanImageAlt(prompt)
	var body strings.Builder
	body.WriteString("已为你生成图片：\n\n")
	for _, it := range items {
		fmt.Fprintf(&body, "![%s](%s)\n\n", alt, it.URL)
		if it.RevisedPrompt != "" {
			fmt.Fprintf(&body, "> 画面优化说明：%s\n\n", it.RevisedPrompt)
		}
	}
	body.WriteString("图片已保存到「资料库 → 文件」，可以直接下载或继续引用。")
	content := body.String()
	saved, _ := a.st.AddMessage(sess.ID, "assistant", content, "")
	if saved.ID == 0 {
		send(map[string]any{"type": "error", "message": "图片已生成，但消息保存失败，请到资料库查看"})
		return
	}
	send(map[string]any{"type": "done", "message_id": saved.ID, "content": content, "model": "image", "model_name": "图片生成", "cost_micro": 0, "charged": false})
}
