package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func workflowImportForTest(t *testing.T, a *API, tok, format, content string, dryRun bool) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(workflowImportRequest{Format: format, Content: content, DryRun: dryRun})
	return reqToken(a, http.MethodPost, "/api/workflows/import", tok, strings.NewReader(string(body)), "application/json")
}

func TestWorkflowTemplateCatalogValid(t *testing.T) {
	tpls := workflowTemplateCatalog()
	if len(tpls) < 10 {
		t.Fatalf("内置模板至少 10 个，当前 %d 个", len(tpls))
	}
	required := map[string]bool{
		"weekly-report": false, "daily-brief": false, "review-publish": false,
		"material-organize": false, "backup-check": false, "rss-summary": false, "web-change-notice": false,
		"lesson-plan": false, "exam-review": false, "mistake-coach": false, "class-analysis": false,
	}
	keys, names := map[string]bool{}, map[string]bool{}
	categories := map[string]bool{"reporting": true, "research": true, "automation": true, "writing": true, "learning": true, "teaching": true, "engineering": true}
	featured := 0
	for _, tpl := range tpls {
		if tpl.Key == "" || tpl.Title == "" || tpl.Tagline == "" || tpl.Meta == "" || tpl.Icon == "" {
			t.Fatalf("模板元数据不完整：%+v", tpl)
		}
		if keys[tpl.Key] {
			t.Fatalf("模板 key 重复：%s", tpl.Key)
		}
		keys[tpl.Key] = true
		if names[tpl.Title] {
			t.Fatalf("模板名称重复：%s", tpl.Title)
		}
		names[tpl.Title] = true
		if _, ok := required[tpl.Key]; ok {
			required[tpl.Key] = true
		}
		if !categories[tpl.Category] {
			t.Fatalf("模板 %s 分类未知：%s", tpl.Key, tpl.Category)
		}
		if tpl.Featured {
			featured++
		}
		if len(tpl.Document.Steps) < 2 || len(tpl.Document.Steps) > 3 {
			t.Fatalf("模板 %s 应在 2–3 步内可运行，当前 %d 步", tpl.Key, len(tpl.Document.Steps))
		}
		if tpl.Document.Name != tpl.Title {
			t.Fatalf("模板 %s 标题与文档名称不一致：%q / %q", tpl.Key, tpl.Title, tpl.Document.Name)
		}
		in, err := workflowInputFromDocument(tpl.Document)
		if err != nil {
			t.Fatalf("模板 %s 文档结构无效：%v", tpl.Key, err)
		}
		if err := normalizeWorkflowInput(&in); err != nil {
			t.Fatalf("模板 %s 未通过工作流校验：%v", tpl.Key, err)
		}
		// 每份内置模板都应与导出文件同构，导出后再导入仍能通过校验。
		for _, format := range []string{"json", "yaml"} {
			raw, merr := marshalWorkflowDocument(tpl.Document, format)
			if merr != nil {
				t.Fatalf("模板 %s 导出 %s 失败：%v", tpl.Key, format, merr)
			}
			if _, _, perr := parseWorkflowDocumentForImport(string(raw), format); perr != nil {
				t.Fatalf("模板 %s 导出 %s 后无法重新导入：%v", tpl.Key, format, perr)
			}
		}
	}
	for k, found := range required {
		if !found {
			t.Fatalf("缺少路线图要求的模板：%s", k)
		}
	}
	if featured < 4 {
		t.Fatalf("精选模板应不少于 4 个，当前 %d", featured)
	}
}

func TestWorkflowTemplateAPIAndRun(t *testing.T) {
	srv, _ := newWorkflowMockServer(t, nil)
	a, st, u, tok := workflowTestAPI(t, srv.URL)

	rec := reqToken(a, http.MethodGet, "/api/workflow-templates", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("读取模板失败：%d %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Templates []workflowTemplateEntry `json:"templates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed.Templates) < 10 {
		t.Fatalf("模板接口返回异常：%d %v", len(listed.Templates), err)
	}
	rec = reqToken(a, http.MethodGet, "/api/workflows", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("读取工作流失败：%d", rec.Code)
	}
	var initial struct {
		Templates []workflowTemplateEntry `json:"templates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &initial); err != nil || len(initial.Templates) != len(listed.Templates) {
		t.Fatalf("工作流列表应复用同一份模板目录：%d/%d err=%v", len(initial.Templates), len(listed.Templates), err)
	}

	// 通过模板导出下载 YAML，再原样导入创建：模板 → 文件 → 流程。
	rec = reqToken(a, http.MethodGet, "/api/workflow-templates/daily-brief/export?format=yaml", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("导出模板 YAML 失败：%d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "yaml") {
		t.Fatalf("模板 YAML Content-Type 不正确：%s", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Fatalf("模板导出缺少附件响应头：%s", cd)
	}
	yamlBody := rec.Body.String()
	if !strings.Contains(yamlBody, "format: badseed.workflow") || !strings.Contains(yamlBody, "name: 每日简报") {
		t.Fatalf("模板 YAML 内容异常：%s", yamlBody[:min(len(yamlBody), 200)])
	}
	if strings.Contains(strings.ToLower(yamlBody), "webhook_secret") || strings.Contains(strings.ToLower(yamlBody), "webhook_token") {
		t.Fatalf("模板导出不应疑似包含 Webhook 凭据：%s", yamlBody)
	}

	rec = workflowImportForTest(t, a, tok, "yaml", yamlBody, false)
	if rec.Code != 200 {
		t.Fatalf("导入内置模板失败：%d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Workflow struct {
			ID    int64 `json:"id"`
			Steps []struct {
				ID string `json:"id"`
			} `json:"steps"`
		} `json:"workflow"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.Workflow.ID == 0 {
		t.Fatalf("模板导入没有返回工作流：%s err=%v", rec.Body.String(), err)
	}
	if len(created.Workflow.Steps) != 3 {
		t.Fatalf("每日简报模板应有 3 步，当前 %d", len(created.Workflow.Steps))
	}
	runID := startWorkflowForTest(t, a, tok, created.Workflow.ID, `{"topic":"AI 工作流与个人自动化"}`)
	run := waitRun(t, a, st, u.ID, runID, "done")
	var results []WorkflowStepResult
	if err := json.Unmarshal([]byte(run.StepsJSON), &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 3 {
		t.Fatalf("模板运行步骤数不正确：%d", len(results))
	}
	for _, r := range results {
		if r.Status != "done" {
			t.Fatalf("模板运行步骤未完成：%+v", r)
		}
	}
}

const workflowImportBaseYAML = `format: badseed.workflow
version: 1
name: 导出导入测试
description: 验证 JSON/YAML 往返
schedule: daily
hour: 7
minute: 15
timezone: Asia/Shanghai
enabled: true
max_parallel: 3
input_schema:
  type: object
  properties:
    topic:
      type: string
      description: 测试主题
  required: [topic]
steps:
  - id: first
    name: 第一步
    depends_on: []
    retry: 1
    retry_delay_seconds: 2
    timeout_seconds: 120
    prompt: |
      先做第一件事：{{input}}
    output_schema:
      type: object
      properties:
        ok:
          type: boolean
      required: [ok]
  - id: second
    name: 第二步
    depends_on: []
    prompt: |
      并行做第二件事：{{input}}
  - id: final
    name: 汇总
    depends_on: [first, second]
    plan_only: true
    prompt: |
      汇总 {{steps.first.output}} 与 {{steps.second.output}}
triggers:
  webhook_enabled: true
  trigger_on_task_done: true
`

func TestWorkflowExportImportRoundTripJSONYAML(t *testing.T) {
	a, st, u, tok := workflowTestAPI(t, "http://127.0.0.1:1")
	name := "导出导入往返"
	body, _ := json.Marshal(map[string]any{
		"name": name, "description": "验证导出与导入", "schedule": "daily", "hour": 7, "minute": 15, "timezone": "Asia/Shanghai",
		"enabled": true, "input_schema": `{"type":"object","properties":{"topic":{"type":"string","description":"测试主题"}},"required":["topic"]}`,
		"max_parallel": 3, "webhook_enabled": true, "trigger_on_task_done": true,
		"steps": []map[string]any{
			{"id": "first", "name": "第一步", "depends_on": []string{}, "retry": 1, "retry_delay_seconds": 2, "timeout_seconds": 120, "prompt": "先做第一件事：{{input}}", "output_schema": `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`},
			{"id": "second", "name": "第二步", "depends_on": []string{}, "prompt": "并行做第二件事：{{input}}"},
			{"id": "final", "name": "汇总", "depends_on": []string{"first", "second"}, "plan_only": true, "prompt": "汇总 {{steps.first.output}} 与 {{steps.second.output}}"},
		},
	})
	wfID := createWorkflowForTest(t, a, tok, string(body))
	orig, err := st.GetWorkflow(u.ID, wfID)
	if err != nil {
		t.Fatal(err)
	}
	if orig.WebhookToken == "" || orig.WebhookSecret == "" {
		t.Fatal("创建启用 Webhook 的工作流应生成凭据")
	}

	rec := reqToken(a, http.MethodGet, "/api/workflows/"+jsonNumber(wfID)+"/export?format=json", tok, nil, "")
	if rec.Code != 200 {
		t.Fatalf("导出 JSON 失败：%d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "json") {
		t.Fatalf("JSON 导出 Content-Type 不正确：%s", ct)
	}
	jsonBody := rec.Body.String()
	if strings.Contains(jsonBody, orig.WebhookSecret) || strings.Contains(jsonBody, orig.WebhookToken) {
		t.Fatal("导出文件不应包含 Webhook 密钥或令牌")
	}
	var exported workflowDocument
	if err := json.Unmarshal(rec.Body.Bytes(), &exported); err != nil {
		t.Fatalf("导出 JSON 无法解析：%v", err)
	}
	if exported.Format != workflowDocFormat || exported.Version != workflowDocVersion || exported.Name != name {
		t.Fatalf("导出文档头不正确：%+v", exported)
	}
	if exported.Schedule != "daily" || exported.Hour != 7 || exported.Minute != 15 || exported.MaxParallel != 3 || !exported.Enabled {
		t.Fatalf("导出调度参数不正确：%+v", exported)
	}
	if len(exported.Steps) != 3 || len(exported.Steps[0].DependsOn) != 0 || len(exported.Steps[2].DependsOn) != 2 {
		t.Fatalf("导出步骤依赖不正确：%+v", exported.Steps)
	}
	if _, ok := exported.InputSchema.(map[string]any); !ok {
		t.Fatalf("导出 input_schema 应为对象而不是转义字符串：%T", exported.InputSchema)
	}
	if _, ok := exported.Steps[0].OutputSchema.(map[string]any); !ok {
		t.Fatalf("导出 output_schema 应为对象：%T", exported.Steps[0].OutputSchema)
	}
	if !exported.Triggers.WebhookEnabled || !exported.Triggers.TriggerOnTaskDone {
		t.Fatalf("导出触发器开关不正确：%+v", exported.Triggers)
	}
	if strings.Contains(jsonBody, "trigger_watch_ids") {
		t.Fatal("导出文档不应包含账号相关的订阅监控绑定")
	}

	rec = reqToken(a, http.MethodGet, "/api/workflows/"+jsonNumber(wfID)+"/export?format=yaml", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "yaml") {
		t.Fatalf("导出 YAML 失败：%d %s", rec.Code, rec.Body.String())
	}
	yamlBody := rec.Body.String()
	if !strings.Contains(yamlBody, "format: badseed.workflow") || !strings.Contains(yamlBody, "depends_on: []") {
		t.Fatalf("导出 YAML 结构不符合预期：%s", yamlBody[:min(len(yamlBody), 300)])
	}
	if strings.Contains(yamlBody, orig.WebhookSecret) || strings.Contains(yamlBody, orig.WebhookToken) {
		t.Fatal("YAML 导出不应包含 Webhook 凭据")
	}
	if rec := reqToken(a, http.MethodGet, "/api/workflows/"+jsonNumber(wfID)+"/export?format=xml", tok, nil, ""); rec.Code != 400 {
		t.Fatalf("非法导出格式应返回 400：%d", rec.Code)
	}

	// 预览（dry_run）不写库，名称冲突只提示。
	before, _ := st.ListWorkflows(u.ID)
	rec = workflowImportForTest(t, a, tok, "json", jsonBody, true)
	if rec.Code != 200 {
		t.Fatalf("导入预览失败：%d %s", rec.Code, rec.Body.String())
	}
	var preview struct {
		DryRun       bool             `json:"dry_run"`
		NameConflict bool             `json:"name_conflict"`
		Document     workflowDocument `json:"document"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil || !preview.DryRun || preview.Document.Name != name {
		t.Fatalf("导入预览返回异常：%s %v", rec.Body.String(), err)
	}
	if !preview.NameConflict {
		t.Fatal("同名工作流预览应提示 name_conflict")
	}
	afterPreview, _ := st.ListWorkflows(u.ID)
	if len(afterPreview) != len(before) {
		t.Fatalf("预览不应创建工作流：%d -> %d", len(before), len(afterPreview))
	}

	// 直接改文档名称后走 YAML 正式导入，应生成新的凭据与独立流程。
	importYAML := strings.Replace(yamlBody, "name: "+name, "name: 导出导入副本", 1)
	rec = workflowImportForTest(t, a, tok, "yaml", importYAML, false)
	if rec.Code != 200 {
		t.Fatalf("YAML 导入创建失败：%d %s", rec.Code, rec.Body.String())
	}
	var imported struct {
		Workflow map[string]any `json:"workflow"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &imported); err != nil {
		t.Fatalf("解析导入结果失败：%v", err)
	}
	if imported.Workflow["name"] != "导出导入副本" {
		t.Fatalf("导入名称不正确：%v", imported.Workflow["name"])
	}
	newID := int64(imported.Workflow["id"].(float64))
	if newID == wfID || newID == 0 {
		t.Fatalf("导入应创建新工作流：old=%d new=%d", wfID, newID)
	}
	if imported.Workflow["webhook_enabled"] != true || imported.Workflow["trigger_on_task_done"] != true {
		t.Fatalf("导入应保留触发器开关：%v", imported.Workflow)
	}
	if tok2, _ := imported.Workflow["webhook_token"].(string); tok2 == "" || tok2 == orig.WebhookToken {
		t.Fatal("导入启用 Webhook 时应生成新的入站令牌")
	}
	if sec2, _ := imported.Workflow["webhook_secret"].(string); sec2 == "" || sec2 == orig.WebhookSecret {
		t.Fatal("导入启用 Webhook 时应生成新的签名密钥")
	}
	if watches, ok := imported.Workflow["trigger_watch_ids"].([]any); !ok || len(watches) != 0 {
		t.Fatalf("导入后订阅监控绑定应为空：%v", imported.Workflow["trigger_watch_ids"])
	}
	newWF, err := st.GetWorkflow(u.ID, newID)
	if err != nil {
		t.Fatal(err)
	}
	steps, err := parseWorkflowSteps(newWF.StepsJSON)
	if err != nil || len(steps) != 3 {
		t.Fatalf("导入步骤解析失败：%v %+v", err, steps)
	}
	if len(steps[0].DependsOn) != 0 || len(steps[2].DependsOn) != 2 || steps[0].OutputSchema == "" || newWF.InputSchema == "" {
		t.Fatalf("导入后的依赖或 Schema 丢失：%+v schema=%q", steps, newWF.InputSchema)
	}
	if newWF.Schedule != "daily" || newWF.Hour != 7 || newWF.Minute != 15 || newWF.MaxParallel != 3 || !newWF.Enabled {
		t.Fatalf("导入后的调度参数不正确：%+v", newWF)
	}

	// 同样支持 JSON 文件导入。
	jsonImport := strings.Replace(jsonBody, `"name": "`+name+`"`, `"name": "导出导入JSON"`, 1)
	rec = workflowImportForTest(t, a, tok, "json", jsonImport, false)
	if rec.Code != 200 {
		t.Fatalf("JSON 导入创建失败：%d %s", rec.Code, rec.Body.String())
	}
	all, _ := st.ListWorkflows(u.ID)
	if len(all) != 3 {
		t.Fatalf("导入后应有 3 个工作流，当前 %d", len(all))
	}
}

func TestWorkflowImportRejectsInvalidDocuments(t *testing.T) {
	a, st, u, tok := workflowTestAPI(t, "http://127.0.0.1:1")
	validYAML := workflowImportBaseYAML
	if rec := workflowImportForTest(t, a, tok, "yaml", validYAML, true); rec.Code != 200 {
		t.Fatalf("基准 YAML 应合法：%d %s", rec.Code, rec.Body.String())
	}
	validJSON := `{"format":"badseed.workflow","version":1,"name":"合法 JSON","schedule":"none","hour":9,"minute":0,"timezone":"Asia/Shanghai","enabled":true,"max_parallel":2,"steps":[{"id":"one","name":"一步","prompt":"做一件事","depends_on":[]}],"triggers":{"webhook_enabled":false,"trigger_on_task_done":false}}`
	if rec := workflowImportForTest(t, a, tok, "json", validJSON, true); rec.Code != 200 {
		t.Fatalf("基准 JSON 应合法：%d %s", rec.Code, rec.Body.String())
	}

	cases := []struct {
		name    string
		format  string
		content string
		want    string
	}{
		{"未知字段", "json", strings.Replace(validJSON, `"triggers"`, `"extra":1,"triggers"`, 1), "不支持的字段"},
		{"格式标识错误", "json", strings.Replace(validJSON, `"format":"badseed.workflow"`, `"format":"other.workflow"`, 1), "格式标识"},
		{"版本不支持", "json", strings.Replace(validJSON, `"version":1`, `"version":2`, 1), "版本"},
		{"JSON 语法错误", "json", `{"format":"badseed.workflow",`, "JSON 格式不正确"},
		{"YAML 语法错误", "yaml", "format: [\n", "YAML 格式不正确"},
		{"YAML 未知字段", "yaml", validYAML + "unexpected: true\n", "不支持的字段"},
		{"空内容", "json", "   ", "请提供"},
		{"内容过大", "yaml", strings.Repeat("a", workflowMaxImportBytes+1), "64 KB"},
		{"缺少任务说明", "yaml", strings.Replace(validYAML, "prompt: |\n      并行做第二件事：{{input}}", "prompt: \"\"", 1), "任务说明"},
		{"输入 Schema 无效", "yaml", strings.Replace(validYAML, "  required: [topic]", "  required: not-a-list", 1), "输入 Schema"},
		{"输出 Schema 无效", "yaml", strings.Replace(validYAML, "    output_schema:\n      type: object\n      properties:\n        ok:\n          type: boolean\n      required: [ok]", "    output_schema:\n      type: object\n      properties: 123", 1), "输出 Schema"},
		{"输出 Schema 类型不对应", "yaml", strings.Replace(validYAML, "    output_schema:\n      type: object\n      properties:\n        ok:\n          type: boolean\n      required: [ok]", "    output_schema: 123", 1), "输出 Schema"},
		{"依赖不存在", "yaml", strings.Replace(validYAML, "    depends_on: [first, second]", "    depends_on: [missing]", 1), "不存在"},
		{"依赖循环", "yaml", `format: badseed.workflow
version: 1
name: 循环依赖
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
max_parallel: 2
steps:
  - id: a
    name: 甲
    prompt: 做事
    depends_on: [b]
  - id: b
    name: 乙
    prompt: 做事
    depends_on: [a]
triggers: {}
`, "循环"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := workflowImportForTest(t, a, tok, tc.format, tc.content, true)
			if rec.Code != 400 {
				t.Fatalf("非法导入应返回 400，当前 %d：%s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("错误信息应包含 %q：%s", tc.want, rec.Body.String())
			}
		})
	}
	if rec := workflowImportForTest(t, a, tok, "xml", validJSON, false); rec.Code != 400 || !strings.Contains(rec.Body.String(), "JSON 或 YAML") {
		t.Fatalf("未知格式应被拒绝：%d %s", rec.Code, rec.Body.String())
	}
	// 非法导入（包括非 dry_run）都不能写入工作流。
	rec := workflowImportForTest(t, a, tok, "yaml", "format: [\n", false)
	if rec.Code != 400 {
		t.Fatalf("非法 YAML 正式导入应返回 400：%d", rec.Code)
	}
	all, _ := st.ListWorkflows(u.ID)
	if len(all) != 0 {
		t.Fatalf("非法导入不应写入工作流，当前 %d 个", len(all))
	}
}

func jsonNumber(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
