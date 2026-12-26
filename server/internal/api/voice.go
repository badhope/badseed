package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/store"
)

func (a *API) handleVoiceInfo(w http.ResponseWriter, r *http.Request, u store.User) {
	ps := a.platformSTT()
	pt := a.platformTTS()
	sttCfg, _ := a.sttForUser(u)
	ttsCfg, _ := a.ttsForUser(u)
	rtCfg, _ := a.realtimeForUser(u)
	pr := a.platformRealtime()
	sttOK := sttCfg.Base != "" && sttCfg.Key != ""
	ttsOK := ttsCfg.Base != "" && ttsCfg.Key != ""
	writeJSON(w, 200, map[string]any{
		"stt":               sttOK,
		"tts":               ttsOK,
		"realtime":          rtCfg.Base != "" && rtCfg.Key != "",
		"realtime_voice":    rtCfg.Voice,
		"stt_platform":      ps.Base != "" && ps.Key != "",
		"tts_platform":      pt.Base != "" && pt.Key != "",
		"realtime_platform": pr.Base != "" && pr.Key != "",
		"stt_own":           a.userCapOwn(u, "stt"),
		"tts_own":           a.userCapOwn(u, "tts"),
		"realtime_own":      a.userCapOwn(u, "realtime"),
	})
}

func (a *API) userCapOwn(u store.User, kind string) bool {
	v, ok := a.userCapValues(u, kind)
	return ok && v["mode"] == "own"
}

// handleVoiceSTT 接收前端录制的音频（multipart 字段 audio），转发到 OpenAI 兼容的 /audio/transcriptions。
func (a *API) handleVoiceSTT(w http.ResponseWriter, r *http.Request, u store.User) {
	vc, own := a.sttForUser(u)
	if vc.Base == "" || vc.Key == "" {
		writeErr(w, 503, "语音识别暂未开通，可在设置「我的能力」里填写自己的语音识别 Key")
		return
	}
	if !limiter.allow("stt:"+clientIP(r), 60, time.Minute) {
		rateLimited(w, "语音识别太频繁，请稍后再试")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 15<<20)
	if err := r.ParseMultipartForm(15 << 20); err != nil {
		writeErr(w, 400, "音频上传失败或过大")
		return
	}
	file, hdr, err := r.FormFile("audio")
	if err != nil {
		writeErr(w, 400, "缺少音频文件")
		return
	}
	defer file.Close()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", vc.Model)
	_ = mw.WriteField("language", "zh")
	name := hdr.Filename
	if name == "" {
		name = "speech.webm"
	}
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		writeErr(w, 500, "构造请求失败")
		return
	}
	if _, err := io.Copy(fw, io.LimitReader(file, 12<<20)); err != nil {
		writeErr(w, 400, "读取音频失败")
		return
	}
	mw.Close()
	ctx := r.Context()
	req, err := http.NewRequestWithContext(ctx, "POST", vc.Base+"/audio/transcriptions", &buf)
	if err != nil {
		writeErr(w, 500, "构造请求失败")
		return
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+vc.Key)
	cli := &http.Client{Timeout: 45 * time.Second}
	if own {
		cli = safehttp.NewClient(45 * time.Second)
	}
	resp, err := cli.Do(req)
	if err != nil {
		writeErr(w, 502, "语音识别服务连不上，请稍后再试")
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		writeErr(w, 502, "语音识别失败（上游返回异常）")
		return
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		writeErr(w, 502, "语音识别结果解析失败")
		return
	}
	writeJSON(w, 200, map[string]any{"text": strings.TrimSpace(out.Text)})
}

// handleVoiceTTS 把文本转成语音（OpenAI 兼容 /audio/speech），直接回传音频字节。
func (a *API) handleVoiceTTS(w http.ResponseWriter, r *http.Request, u store.User) {
	vc, own := a.ttsForUser(u)
	if vc.Base == "" || vc.Key == "" {
		writeErr(w, 503, "语音合成暂未开通，可在设置「我的能力」里填写自己的语音合成 Key")
		return
	}
	if !limiter.allow("tts:"+clientIP(r), 80, time.Minute) {
		rateLimited(w, "语音合成太频繁，请稍后再试")
		return
	}
	var in struct{ Text string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" {
		writeErr(w, 400, "文本不能为空")
		return
	}
	if len([]rune(in.Text)) > 2000 {
		in.Text = string([]rune(in.Text)[:2000])
	}
	body, _ := json.Marshal(map[string]any{"model": vc.Model, "input": in.Text, "voice": vc.Voice, "response_format": "mp3"})
	ctx := r.Context()
	req, err := http.NewRequestWithContext(ctx, "POST", vc.Base+"/audio/speech", bytes.NewReader(body))
	if err != nil {
		writeErr(w, 500, "构造请求失败")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+vc.Key)
	cli := &http.Client{Timeout: 45 * time.Second}
	if own {
		cli = safehttp.NewClient(45 * time.Second)
	}
	resp, err := cli.Do(req)
	if err != nil {
		writeErr(w, 502, "语音合成服务连不上，请稍后再试")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		writeErr(w, 502, "语音合成失败（上游返回异常）")
		return
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "audio/mpeg"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 8<<20))
}
