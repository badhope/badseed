package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"badseed.local/internal/store"
)

// 可移植工作流文档：用于 JSON/YAML 导出、导入与内置模板。
// 文档只携带流程定义与公开触发开关；Webhook 密钥、订阅监控实例 ID 不导出，
// 导入时统一交给现有 normalizeWorkflowInput / normalizeWorkflowSteps / JSON Schema 校验器。
const (
	workflowDocFormat      = "badseed.workflow"
	workflowDocVersion     = 1
	workflowMaxImportBytes = 64 << 10
)

type workflowDocTriggers struct {
	WebhookEnabled    bool `json:"webhook_enabled" yaml:"webhook_enabled"`
	TriggerOnTaskDone bool `json:"trigger_on_task_done" yaml:"trigger_on_task_done"`
}

type workflowDocStep struct {
	ID                string   `json:"id" yaml:"id"`
	Name              string   `json:"name" yaml:"name"`
	Prompt            string   `json:"prompt" yaml:"prompt"`
	DependsOn         []string `json:"depends_on" yaml:"depends_on"`
	When              string   `json:"when,omitempty" yaml:"when,omitempty"`
	ApprovalBefore    bool     `json:"approval_before,omitempty" yaml:"approval_before,omitempty"`
	PlanOnly          bool     `json:"plan_only,omitempty" yaml:"plan_only,omitempty"`
	Retry             int      `json:"retry,omitempty" yaml:"retry,omitempty"`
	RetryDelaySeconds int      `json:"retry_delay_seconds,omitempty" yaml:"retry_delay_seconds,omitempty"`
	TimeoutSeconds    int      `json:"timeout_seconds,omitempty" yaml:"timeout_seconds,omitempty"`
	OutputSchema      any      `json:"output_schema,omitempty" yaml:"output_schema,omitempty"`
}

type workflowDocument struct {
	Format      string              `json:"format" yaml:"format"`
	Version     int                 `json:"version" yaml:"version"`
	Name        string              `json:"name" yaml:"name"`
	Description string              `json:"description,omitempty" yaml:"description,omitempty"`
	Schedule    string              `json:"schedule" yaml:"schedule"`
	Hour        int                 `json:"hour" yaml:"hour"`
	Minute      int                 `json:"minute" yaml:"minute"`
	Timezone    string              `json:"timezone" yaml:"timezone"`
	Enabled     bool                `json:"enabled" yaml:"enabled"`
	MaxParallel int                 `json:"max_parallel" yaml:"max_parallel"`
	InputSchema any                 `json:"input_schema,omitempty" yaml:"input_schema,omitempty"`
	Steps       []workflowDocStep   `json:"steps" yaml:"steps"`
	Triggers    workflowDocTriggers `json:"triggers" yaml:"triggers"`
}

type workflowImportRequest struct {
	Format  string `json:"format"`
	Content string `json:"content"`
	DryRun  bool   `json:"dry_run"`
}

func normalizeWorkflowDocFormat(format string) string {
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "yml" {
		return "yaml"
	}
	return f
}

func detectWorkflowDocFormat(format, content string) (string, error) {
	f := normalizeWorkflowDocFormat(format)
	if f == "" {
		trimmed := strings.TrimSpace(strings.TrimPrefix(content, "\ufeff"))
		if strings.HasPrefix(trimmed, "{") {
			f = "json"
		} else {
			f = "yaml"
		}
	}
	if f != "json" && f != "yaml" {
		return "", errors.New("仅支持 JSON 或 YAML 格式")
	}
	return f, nil
}

func normalizeWorkflowAny(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeWorkflowAny(val)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = normalizeWorkflowAny(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = normalizeWorkflowAny(val)
		}
		return out
	default:
		return v
	}
}

func workflowSchemaValueFromRaw(raw string) (any, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, err
	}
	return normalizeWorkflowAny(v), nil
}

func workflowSchemaRawFromValue(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s), nil
	}
	normalized := normalizeWorkflowAny(v)
	if _, ok := normalized.(map[string]any); !ok {
		return "", errors.New("参数 Schema 需为 JSON 对象或 JSON 字符串")
	}
	b, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func workflowDocStepFrom(st WorkflowStep) (workflowDocStep, error) {
	schema, err := workflowSchemaValueFromRaw(st.OutputSchema)
	if err != nil {
		return workflowDocStep{}, fmt.Errorf("输出 Schema 不是合法 JSON：%v", err)
	}
	deps := make([]string, 0, len(st.DependsOn))
	deps = append(deps, st.DependsOn...)
	return workflowDocStep{
		ID:                st.ID,
		Name:              st.Name,
		Prompt:            st.Prompt,
		DependsOn:         deps,
		When:              st.When,
		ApprovalBefore:    st.ApprovalBefore,
		PlanOnly:          st.PlanOnly,
		Retry:             st.Retry,
		RetryDelaySeconds: st.RetryDelaySeconds,
		TimeoutSeconds:    st.TimeoutSeconds,
		OutputSchema:      schema,
	}, nil
}

// workflowDocumentFromWorkflow 把数据库中的工作流转换为可移植文档；不包含 Webhook 凭据与订阅监控绑定。
func workflowDocumentFromWorkflow(wf store.Workflow) (workflowDocument, error) {
	steps, err := parseWorkflowSteps(wf.StepsJSON)
	if err != nil {
		return workflowDocument{}, errors.New("工作流步骤定义损坏")
	}
	inputSchema, err := workflowSchemaValueFromRaw(wf.InputSchema)
	if err != nil {
		return workflowDocument{}, fmt.Errorf("输入 Schema 不是合法 JSON：%v", err)
	}
	doc := workflowDocument{
		Format:      workflowDocFormat,
		Version:     workflowDocVersion,
		Name:        wf.Name,
		Description: wf.Description,
		Schedule:    wf.Schedule,
		Hour:        wf.Hour,
		Minute:      wf.Minute,
		Timezone:    wf.Timezone,
		Enabled:     wf.Enabled,
		MaxParallel: wf.MaxParallel,
		InputSchema: inputSchema,
		Steps:       make([]workflowDocStep, 0, len(steps)),
		Triggers: workflowDocTriggers{
			WebhookEnabled:    wf.WebhookEnabled,
			TriggerOnTaskDone: wf.TriggerOnTaskDone,
		},
	}
	if strings.TrimSpace(doc.Timezone) == "" {
		doc.Timezone = "Asia/Shanghai"
	}
	if doc.MaxParallel <= 0 {
		doc.MaxParallel = 4
	}
	if strings.TrimSpace(doc.Schedule) == "" {
		doc.Schedule = "none"
	}
	for _, st := range steps {
		ds, derr := workflowDocStepFrom(st)
		if derr != nil {
			return workflowDocument{}, derr
		}
		doc.Steps = append(doc.Steps, ds)
	}
	return doc, nil
}

func workflowDocumentFromInput(in workflowInput) (workflowDocument, error) {
	inputSchema, err := workflowSchemaValueFromRaw(in.InputSchema)
	if err != nil {
		return workflowDocument{}, fmt.Errorf("输入 Schema 不是合法 JSON：%v", err)
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	doc := workflowDocument{
		Format:      workflowDocFormat,
		Version:     workflowDocVersion,
		Name:        in.Name,
		Description: in.Description,
		Schedule:    in.Schedule,
		Hour:        in.Hour,
		Minute:      in.Minute,
		Timezone:    in.Timezone,
		Enabled:     enabled,
		MaxParallel: in.MaxParallel,
		InputSchema: inputSchema,
		Steps:       make([]workflowDocStep, 0, len(in.Steps)),
		Triggers: workflowDocTriggers{
			WebhookEnabled:    in.WebhookEnabled,
			TriggerOnTaskDone: in.TriggerOnTaskDone,
		},
	}
	if strings.TrimSpace(doc.Timezone) == "" {
		doc.Timezone = "Asia/Shanghai"
	}
	if doc.MaxParallel <= 0 {
		doc.MaxParallel = 4
	}
	if strings.TrimSpace(doc.Schedule) == "" {
		doc.Schedule = "none"
	}
	for _, st := range in.Steps {
		ds, derr := workflowDocStepFrom(st)
		if derr != nil {
			return workflowDocument{}, derr
		}
		doc.Steps = append(doc.Steps, ds)
	}
	return doc, nil
}

func workflowInputFromDocument(doc workflowDocument) (workflowInput, error) {
	if strings.TrimSpace(doc.Format) != workflowDocFormat {
		return workflowInput{}, fmt.Errorf("格式标识必须是 %s（当前为 %q）", workflowDocFormat, strings.TrimSpace(doc.Format))
	}
	if doc.Version != workflowDocVersion {
		return workflowInput{}, fmt.Errorf("仅支持文档版本 %d（当前为 %d）", workflowDocVersion, doc.Version)
	}
	inputSchema, err := workflowSchemaRawFromValue(doc.InputSchema)
	if err != nil {
		return workflowInput{}, fmt.Errorf("输入 Schema 无效：%v", err)
	}
	steps := make([]WorkflowStep, 0, len(doc.Steps))
	for i, s := range doc.Steps {
		outSchema, oerr := workflowSchemaRawFromValue(s.OutputSchema)
		if oerr != nil {
			return workflowInput{}, fmt.Errorf("第 %d 步输出 Schema 无效：%v", i+1, oerr)
		}
		deps := make([]string, 0, len(s.DependsOn))
		deps = append(deps, s.DependsOn...)
		steps = append(steps, WorkflowStep{
			ID:                s.ID,
			Name:              s.Name,
			Prompt:            s.Prompt,
			DependsOn:         deps,
			When:              s.When,
			ApprovalBefore:    s.ApprovalBefore,
			PlanOnly:          s.PlanOnly,
			Retry:             s.Retry,
			RetryDelaySeconds: s.RetryDelaySeconds,
			TimeoutSeconds:    s.TimeoutSeconds,
			OutputSchema:      outSchema,
		})
	}
	enabled := doc.Enabled
	return workflowInput{
		Name:              doc.Name,
		Description:       doc.Description,
		Steps:             steps,
		Schedule:          doc.Schedule,
		Hour:              doc.Hour,
		Minute:            doc.Minute,
		Enabled:           &enabled,
		InputSchema:       inputSchema,
		MaxParallel:       doc.MaxParallel,
		Timezone:          doc.Timezone,
		WebhookEnabled:    doc.Triggers.WebhookEnabled,
		TriggerWatchIDs:   []int64{},
		TriggerOnTaskDone: doc.Triggers.TriggerOnTaskDone,
	}, nil
}

func workflowDecodeError(kind string, err error) error {
	msg := err.Error()
	const unknownField = "json: unknown field "
	if strings.HasPrefix(msg, unknownField) {
		return fmt.Errorf("%s 包含不支持的字段 %s（请检查拼写，文档版本为 %d）", kind, strings.TrimPrefix(msg, unknownField), workflowDocVersion)
	}
	if strings.Contains(msg, "not found in type") {
		if field, line, ok := yamlUnknownField(msg); ok {
			if line > 0 {
				return fmt.Errorf("%s 包含不支持的字段 %s（第 %d 行，请检查拼写，文档版本为 %d）", kind, field, line, workflowDocVersion)
			}
			return fmt.Errorf("%s 包含不支持的字段 %s（请检查拼写，文档版本为 %d）", kind, field, workflowDocVersion)
		}
		return fmt.Errorf("%s 包含不支持的字段（请检查拼写，文档版本为 %d）", kind, workflowDocVersion)
	}
	return fmt.Errorf("%s 格式不正确：%v", kind, err)
}

// yamlUnknownField 从 yaml.v3 的严格解码报错中提取字段名与行号，避免把 Go 内部类型名直接抛给用户。
// 形如 "yaml: unmarshal errors:\n  line 5: field unknown_field not found in type api.workflowDocument"。
func yamlUnknownField(msg string) (field string, line int, ok bool) {
	for _, raw := range strings.Split(msg, "\n") {
		part := strings.TrimSpace(raw)
		head, tail, found := strings.Cut(part, ":")
		if !found || !strings.HasPrefix(head, "line ") {
			continue
		}
		rest := strings.TrimSpace(tail)
		rest, found = strings.CutPrefix(rest, "field ")
		if !found {
			continue
		}
		name, _, found := strings.Cut(rest, " not found in type ")
		if !found || name == "" {
			continue
		}
		line, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(head, "line ")))
		return strings.TrimSpace(name), line, true
	}
	return "", 0, false
}

func decodeWorkflowDocument(content, format string) (workflowDocument, error) {
	content = strings.TrimPrefix(content, "\ufeff")
	f, err := detectWorkflowDocFormat(format, content)
	if err != nil {
		return workflowDocument{}, err
	}
	var doc workflowDocument
	switch f {
	case "json":
		dec := json.NewDecoder(strings.NewReader(content))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&doc); err != nil {
			return workflowDocument{}, workflowDecodeError("JSON", err)
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			if err == nil {
				return workflowDocument{}, errors.New("JSON 只能包含一个工作流文档")
			}
			return workflowDocument{}, workflowDecodeError("JSON", err)
		}
	case "yaml":
		dec := yaml.NewDecoder(strings.NewReader(content))
		dec.KnownFields(true)
		if err := dec.Decode(&doc); err != nil {
			if err == io.EOF {
				return workflowDocument{}, errors.New("YAML 内容为空")
			}
			return workflowDocument{}, workflowDecodeError("YAML", err)
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			if err == nil || err == io.EOF {
				return workflowDocument{}, errors.New("YAML 只能包含一个工作流文档")
			}
			return workflowDocument{}, workflowDecodeError("YAML", err)
		}
	}
	return doc, nil
}

// parseWorkflowDocumentForImport 严格解析并复用现有工作流校验，返回规范化输入与规范化文档。
func parseWorkflowDocumentForImport(content, format string) (workflowInput, workflowDocument, error) {
	doc, err := decodeWorkflowDocument(content, format)
	if err != nil {
		return workflowInput{}, workflowDocument{}, err
	}
	in, err := workflowInputFromDocument(doc)
	if err != nil {
		return workflowInput{}, workflowDocument{}, err
	}
	if err := normalizeWorkflowInput(&in); err != nil {
		return workflowInput{}, workflowDocument{}, err
	}
	normDoc, err := workflowDocumentFromInput(in)
	if err != nil {
		return workflowInput{}, workflowDocument{}, err
	}
	return in, normDoc, nil
}

func marshalWorkflowDocument(doc workflowDocument, format string) ([]byte, error) {
	switch normalizeWorkflowDocFormat(format) {
	case "json":
		b, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return nil, err
		}
		return append(b, '\n'), nil
	case "yaml":
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(doc); err != nil {
			return nil, err
		}
		if err := enc.Close(); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	default:
		return nil, errors.New("仅支持 JSON 或 YAML 格式")
	}
}

func workflowExportRequestFormat(r *http.Request) (string, string, error) {
	f := normalizeWorkflowDocFormat(r.URL.Query().Get("format"))
	if f == "" {
		f = "json"
	}
	if f != "json" && f != "yaml" {
		return "", "", errors.New("导出格式仅支持 json 或 yaml")
	}
	ext := f
	return f, ext, nil
}

func writeWorkflowDocumentDownload(w http.ResponseWriter, r *http.Request, doc workflowDocument, filename string) {
	format, ext, err := workflowExportRequestFormat(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	body, err := marshalWorkflowDocument(doc, format)
	if err != nil {
		writeErr(w, 500, "导出工作流失败")
		return
	}
	contentType := "application/json; charset=utf-8"
	if format == "yaml" {
		contentType = "application/yaml; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename + "." + ext}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(200)
	_, _ = w.Write(body)
}

func (a *API) handleWorkflowExport(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "工作流编号不正确")
		return
	}
	wf, err := a.st.GetWorkflow(u.ID, id)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	doc, err := workflowDocumentFromWorkflow(wf)
	if err != nil {
		writeErr(w, 500, "导出失败："+err.Error())
		return
	}
	writeWorkflowDocumentDownload(w, r, doc, fmt.Sprintf("badseed-workflow-%d", wf.ID))
}

func (a *API) handleWorkflowTemplateExport(w http.ResponseWriter, r *http.Request, _ store.User) {
	key := strings.TrimSpace(r.PathValue("key"))
	tpl, ok := findWorkflowTemplate(key)
	if !ok {
		writeErr(w, 404, "模板不存在")
		return
	}
	writeWorkflowDocumentDownload(w, r, tpl.Document, "badseed-template-"+tpl.Key)
}

func (a *API) handleWorkflowImport(w http.ResponseWriter, r *http.Request, u store.User) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var req workflowImportRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, "导入参数错误：请提交工作流文件内容")
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeErr(w, 400, "请提供要导入的工作流文件内容")
		return
	}
	if len([]byte(req.Content)) > workflowMaxImportBytes {
		writeErr(w, 400, fmt.Sprintf("导入文件最多 %d KB", workflowMaxImportBytes/1024))
		return
	}
	in, normDoc, err := parseWorkflowDocumentForImport(req.Content, req.Format)
	if err != nil {
		writeErr(w, 400, "导入失败："+err.Error())
		return
	}
	if req.DryRun {
		conflict := false
		if existing, lerr := a.st.ListWorkflows(u.ID); lerr == nil {
			for _, wf := range existing {
				if strings.EqualFold(strings.TrimSpace(wf.Name), strings.TrimSpace(normDoc.Name)) {
					conflict = true
					break
				}
			}
		}
		writeJSON(w, 200, map[string]any{"dry_run": true, "document": normDoc, "name_conflict": conflict})
		return
	}
	wf, err := a.createWorkflowForUser(u, in)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"workflow": workflowMap(wf), "document": normDoc})
}

func (a *API) handleWorkflowTemplatesList(w http.ResponseWriter, _ *http.Request, _ store.User) {
	writeJSON(w, 200, map[string]any{"templates": workflowTemplateCatalog()})
}
