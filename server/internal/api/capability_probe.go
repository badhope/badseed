package api

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"badseed.local/internal/safehttp"
	"badseed.local/internal/store"
)

// probeWAV 生成一段 0.35 秒的 440Hz 单声道提示音，用来真实探测 STT 接口是否可用。
// 音频很短、不包含人声内容，只验证鉴权、地址与协议链路。
func probeWAV() []byte {
	const (
		sampleRate = 16000
		samples    = sampleRate * 35 / 100
		amp        = 7000
	)
	var buf bytes.Buffer
	dataSize := samples * 2
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	for i := 0; i < samples; i++ {
		v := int16(amp * sin2pi(float64(i)*440/sampleRate))
		_ = binary.Write(&buf, binary.LittleEndian, v)
	}
	return buf.Bytes()
}

// sin2pi 用泰勒展开计算 sin(2πx)，避免为了生成探测音引入额外依赖。
func sin2pi(x float64) float64 {
	if x < 0 {
		x = -x
	}
	x -= float64(int64(x))
	if x > 0.5 {
		x -= 1
	}
	t := 2 * 3.141592653589793 * x
	term, sum := t, t
	for i := 1; i <= 7; i++ {
		term *= -t * t / float64((2*i)*(2*i+1))
		sum += term
	}
	return sum
}

func probeHTTPClient(own bool) *http.Client {
	if own {
		return safehttp.NewClient(25 * time.Second)
	}
	return &http.Client{Timeout: 25 * time.Second}
}

func upstreamProbeError(prefix string, status int, raw []byte) string {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return prefix + "鉴权失败（HTTP " + itoaStatus(status) + "），请检查 API Key"
	case http.StatusNotFound:
		return prefix + "接口不存在（HTTP 404），请检查接口地址是否以 /v1 结尾"
	case http.StatusTooManyRequests:
		return prefix + "被限流（HTTP 429），请稍后重试"
	default:
		msg := strings.TrimSpace(string(raw))
		if len([]rune(msg)) > 120 {
			msg = string([]rune(msg)[:120]) + "…"
		}
		if msg == "" {
			return prefix + "失败（HTTP " + itoaStatus(status) + "）"
		}
		return prefix + "失败（HTTP " + itoaStatus(status) + "）：" + msg
	}
}

func itoaStatus(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// handleTestSTTCapability 发一段极短探测音，真实检查语音识别服务的地址、Key 与鉴权。
func (a *API) handleTestSTTCapability(w http.ResponseWriter, r *http.Request, u store.User) {
	vc, own := a.sttForUser(u)
	if vc.Base == "" || vc.Key == "" {
		writeErr(w, 400, "语音识别尚未配置：先在下方「语音」里填写接口地址与 Key")
		return
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model", vc.Model)
	_ = mw.WriteField("language", "zh")
	fw, err := mw.CreateFormFile("file", "probe.wav")
	if err != nil {
		writeErr(w, 500, "构造探测请求失败")
		return
	}
	_, _ = fw.Write(probeWAV())
	_ = mw.Close()

	start := time.Now()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, vc.Base+"/audio/transcriptions", &body)
	if err != nil {
		writeErr(w, 400, "语音识别接口地址格式不对")
		return
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+vc.Key)
	resp, err := probeHTTPClient(own).Do(req)
	if err != nil {
		if errors.Is(err, r.Context().Err()) {
			writeErr(w, 504, "语音识别测试超时，请稍后重试")
			return
		}
		writeErr(w, 502, "连不上语音识别服务，请检查接口地址或网络")
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if resp.StatusCode != http.StatusOK {
		writeErr(w, 502, upstreamProbeError("语音识别", resp.StatusCode, raw))
		return
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		writeErr(w, 502, "语音识别接口返回格式不对（应返回 JSON text 字段）")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "ms": time.Since(start).Milliseconds(), "text": strings.TrimSpace(out.Text)})
}

// handleTestTTSCapability 合成一句极短文本，真实检查语音合成服务的地址、Key 与返回音频。
func (a *API) handleTestTTSCapability(w http.ResponseWriter, r *http.Request, u store.User) {
	vc, own := a.ttsForUser(u)
	if vc.Base == "" || vc.Key == "" {
		writeErr(w, 400, "语音合成尚未配置：先在下方「语音」里填写接口地址与 Key")
		return
	}
	payload, _ := json.Marshal(map[string]any{
		"model":           vc.Model,
		"input":           "你好，我是 Badseed。",
		"voice":           vc.Voice,
		"response_format": "mp3",
	})
	start := time.Now()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, vc.Base+"/audio/speech", bytes.NewReader(payload))
	if err != nil {
		writeErr(w, 400, "语音合成接口地址格式不对")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+vc.Key)
	resp, err := probeHTTPClient(own).Do(req)
	if err != nil {
		if errors.Is(err, r.Context().Err()) {
			writeErr(w, 504, "语音合成测试超时，请稍后重试")
			return
		}
		writeErr(w, 502, "连不上语音合成服务，请检查接口地址或网络")
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		writeErr(w, 502, upstreamProbeError("语音合成", resp.StatusCode, raw))
		return
	}
	if len(raw) == 0 {
		writeErr(w, 502, "语音合成接口返回了空音频")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "ms": time.Since(start).Milliseconds(), "bytes": len(raw)})
}
