package api

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// 「自动选择」必须说明来源：平台不内置模型时只来自本账号配置；来源与上次选择按账号保存。
func TestModelsReportOwnSourceAndRememberAccountChoice(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	tok := makeToken(t, st, u, "full")

	// 尚未配置：自动选择明确显示没有来源，不虚构平台通道。
	rec := reqToken(a, "GET", "/api/models", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("models: %d %s", rec.Code, rec.Body.String())
	}
	var before struct {
		Models []struct {
			ID     string      `json:"id"`
			Source modelSource `json:"source"`
		} `json:"models"`
		Auto autoModelInfo `json:"auto"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &before); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if before.Auto.Mode != "none" || before.Auto.Summary == "" {
		t.Fatalf("empty account should have auto mode none with explanation: %+v", before.Auto)
	}

	// 账号添加自己的模型来源。
	body := []byte(`{"name":"我的测试连接","base_url":"https://api.example.com/v1","api_key":"sk-secret-1234","model":"demo-chat","context":32000}`)
	rec = reqToken(a, "POST", "/api/user-models", tok, bytes.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("add model: %d %s", rec.Code, rec.Body.String())
	}
	var added struct {
		Model struct{ ID string } `json:"model"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &added)
	if added.Model.ID == "" {
		t.Fatalf("missing model id: %s", rec.Body.String())
	}

	rec = reqToken(a, "GET", "/api/models", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("models after add: %d %s", rec.Code, rec.Body.String())
	}
	var after struct {
		Models []struct {
			ID     string      `json:"id"`
			Mine   bool        `json:"mine"`
			Source modelSource `json:"source"`
		} `json:"models"`
		Auto autoModelInfo `json:"auto"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &after)
	if after.Auto.Mode != "own" || after.Auto.Count != 1 || after.Auto.TextModelID != added.Model.ID {
		t.Fatalf("auto should use this account's model: %+v", after.Auto)
	}
	if len(after.Models) != 1 || after.Models[0].Source.Kind != "own" || after.Models[0].Source.Host != "api.example.com" {
		t.Fatalf("model source not reported: %+v", after.Models)
	}
	if !strings.Contains(after.Models[0].Source.Label, "api.example.com") || strings.Contains(rec.Body.String(), "sk-secret-1234") {
		t.Fatalf("source label wrong or leaked key: %s", rec.Body.String())
	}

	// 按账号记住上次选中的模型。
	body, _ = json.Marshal(map[string]string{"model": added.Model.ID})
	rec = reqToken(a, "POST", "/api/prefs/chat-model", tok, bytes.NewReader(body), "application/json")
	if rec.Code != 200 {
		t.Fatalf("save pref: %d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, "GET", "/api/prefs/chat-model", tok, nil, "")
	var pref struct{ Model string }
	_ = json.Unmarshal(rec.Body.Bytes(), &pref)
	if pref.Model != added.Model.ID {
		t.Fatalf("pref not remembered: %s", rec.Body.String())
	}
	// 不存在的模型不能写进偏好。
	rec = reqToken(a, "POST", "/api/prefs/chat-model", tok, bytes.NewReader([]byte(`{"model":"um-not-mine"}`)), "application/json")
	if rec.Code != 400 {
		t.Fatalf("unknown model pref should be rejected: %d %s", rec.Code, rec.Body.String())
	}
}
