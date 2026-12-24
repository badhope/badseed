package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbeWAV(t *testing.T) {
	b := probeWAV()
	if len(b) < 44 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		t.Fatalf("invalid wav header: %q", b[:12])
	}
	if got := int(b[24]) | int(b[25])<<8; got != 16000 {
		t.Fatalf("sample rate = %d, want 16000", got)
	}
}

func TestUpstreamProbeError(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{401, "鉴权失败"},
		{403, "鉴权失败"},
		{404, "接口不存在"},
		{429, "被限流"},
		{500, "HTTP 500"},
	}
	for _, c := range cases {
		got := upstreamProbeError("语音识别", c.status, []byte("upstream details"))
		if !bytes.Contains([]byte(got), []byte(c.want)) {
			t.Errorf("status %d => %q, want contains %q", c.status, got, c.want)
		}
	}
}

// fakeVoiceProvider 模拟 OpenAI 兼容的语音接口，验证探测请求确实发出并带上鉴权。
func fakeVoiceProvider(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/audio/transcriptions":
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				http.Error(w, "bad multipart", http.StatusBadRequest)
				return
			}
			f, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, "missing file", http.StatusBadRequest)
				return
			}
			defer f.Close()
			buf, _ := io.ReadAll(f)
			if len(buf) < 44 || string(buf[:4]) != "RIFF" {
				http.Error(w, "not wav", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"text": ""})
		case "/v1/audio/speech":
			var in map[string]any
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in["input"] == "" {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("ID3fake-audio-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestVoiceCapabilityProbeEndpoints(t *testing.T) {
	srv := fakeVoiceProvider(t)
	defer srv.Close()
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")

	// 未配置时应明确返回 400 引导文案，而不是 500。
	for _, kind := range []string{"stt", "tts"} {
		rec := reqToken(a, http.MethodPost, "/api/capabilities/"+kind+"/test", tok, nil, "")
		if rec.Code != 400 || !bytes.Contains(rec.Body.Bytes(), []byte("尚未配置")) {
			t.Fatalf("%s 未配置应返回 400：%d %s", kind, rec.Code, rec.Body.String())
		}
	}

	a.cfg.STTBase = srv.URL + "/v1"
	a.cfg.STTKey = "test-key"
	a.cfg.TTSBase = srv.URL + "/v1"
	a.cfg.TTSKey = "test-key"

	rec := reqToken(a, http.MethodPost, "/api/capabilities/stt/test", tok, nil, "")
	if rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte(`"ok":true`)) {
		t.Fatalf("stt 探针应成功：%d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodPost, "/api/capabilities/tts/test", tok, nil, "")
	if rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte(`"bytes":19`)) {
		t.Fatalf("tts 探针应成功并返回音频大小：%d %s", rec.Code, rec.Body.String())
	}

	a.cfg.TTSKey = "wrong-key"
	rec = reqToken(a, http.MethodPost, "/api/capabilities/tts/test", tok, nil, "")
	if rec.Code != 502 || !bytes.Contains(rec.Body.Bytes(), []byte("鉴权失败")) {
		t.Fatalf("tts 错误 Key 应返回鉴权提示：%d %s", rec.Code, rec.Body.String())
	}
}
