package apispec

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestRoutesMatchRegisteredMux(t *testing.T) {
	scanned, err := ScanRoutes("../api/api.go")
	if err != nil {
		t.Fatalf("扫描 api.go 失败：%v", err)
	}
	if !reflect.DeepEqual(scanned, Routes()) {
		t.Fatalf("routes_gen.go 与 api.go 注册路由不一致（%d vs %d）；请运行 `go run ./cmd/openapi` 重新生成", len(Routes()), len(scanned))
	}
	if len(scanned) < 300 {
		t.Fatalf("扫描到的路由数量异常少：%d", len(scanned))
	}
}

func TestOpenAPISpecContract(t *testing.T) {
	raw, err := SpecJSON()
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]any
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("SpecJSON 不是合法 JSON：%v", err)
	}
	if spec["openapi"] != "3.1.0" {
		t.Fatalf("openapi 版本应为 3.1.0，实际 %v", spec["openapi"])
	}
	if spec["x-badseed-sse-schema"] != TaskSSESchema {
		t.Fatalf("缺少 SSE 契约版本扩展：%v", spec["x-badseed-sse-schema"])
	}
	paths, _ := spec["paths"].(map[string]any)
	for _, r := range Routes() {
		p := openAPIPath(r.Path)
		item, ok := paths[p].(map[string]any)
		if !ok {
			t.Fatalf("契约缺少路径 %s", p)
		}
		method := strings.ToLower(r.Method)
		if _, ok := item[method]; !ok {
			t.Fatalf("契约路径 %s 缺少方法 %s", p, r.Method)
		}
	}
	stream := paths["/api/agent/tasks/{id}/events/stream"].(map[string]any)["get"].(map[string]any)
	if stream["x-badseed-sse-schema"] != TaskSSESchema {
		t.Fatalf("SSE 操作缺少 x-badseed-sse-schema：%v", stream)
	}
	r200 := stream["responses"].(map[string]any)["200"].(map[string]any)
	if _, ok := r200["headers"].(map[string]any)["X-Badseed-SSE-Schema"]; !ok {
		t.Fatalf("SSE 响应缺少 X-Badseed-SSE-Schema 头契约")
	}
	comps := spec["components"].(map[string]any)
	schemas := comps["schemas"].(map[string]any)
	if _, ok := schemas["Task"].(map[string]any)["properties"].(map[string]any)["resume_prompt"]; !ok {
		t.Fatalf("Task schema 缺少 resume_prompt 字段")
	}
	sec := comps["securitySchemes"].(map[string]any)
	for _, name := range []string{"cookieAuth", "bearerAuth"} {
		if _, ok := sec[name]; !ok {
			t.Fatalf("缺少安全方案 %s", name)
		}
	}
	// docs/openapi.json 必须与运行时同源且最新。
	doc, err := os.ReadFile("../../../docs/openapi.json")
	if err != nil {
		t.Fatalf("读取 docs/openapi.json 失败：%v", err)
	}
	if !bytes.Equal(bytes.TrimSpace(doc), bytes.TrimSpace(raw)) {
		t.Fatalf("docs/openapi.json 与运行期契约不一致，请运行 `go run ./cmd/openapi`")
	}
}
