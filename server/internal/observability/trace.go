package observability

import (
	"context"
	"crypto/sha256"
	"sort"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Tracer 是薄封装，隔离 OTel SDK 类型并保留给 API 层使用。
type Tracer struct {
	tracer trace.Tracer
}

type taskIDContextKey struct{}

// WithTaskID 把业务任务 id 带入 ctx，后续工具/模型 span 会自动附带 badseed.task_id。
func WithTaskID(ctx context.Context, taskID string) context.Context {
	if taskID == "" {
		return ctx
	}
	return context.WithValue(ctx, taskIDContextKey{}, taskID)
}

// TaskIDFromContext 读取 ctx 中的业务任务 id（无则空串）。
func TaskIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(taskIDContextKey{}).(string); ok {
		return v
	}
	return ""
}

// SpanRecord 是保存在内存环形缓冲中的可检索 span 摘要。
type SpanRecord struct {
	TraceID      string            `json:"trace_id"`
	SpanID       string            `json:"span_id"`
	ParentSpanID string            `json:"parent_span_id,omitempty"`
	Name         string            `json:"name"`
	Service      string            `json:"service"`
	StartMs      int64             `json:"start_ms"`
	EndMs        int64             `json:"end_ms"`
	DurationMs   int64             `json:"duration_ms"`
	StatusCode   string            `json:"status_code"`
	Status       string            `json:"status,omitempty"`
	Attributes   map[string]string `json:"attributes,omitempty"`
}

type spanStore struct {
	mu     sync.RWMutex
	max    int
	spans  []SpanRecord
	nextID uint64
}

func newSpanStore(max int) *spanStore {
	if max <= 0 {
		max = 2000
	}
	return &spanStore{max: max, spans: make([]SpanRecord, 0, max)}
}

func (s *spanStore) add(rec SpanRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.spans) >= s.max {
		// 丢弃最旧的四分之一，避免每次追加都搬动整个切片。
		drop := s.max / 4
		if drop < 1 {
			drop = 1
		}
		s.spans = append(s.spans[:0], s.spans[drop:]...)
	}
	s.spans = append(s.spans, rec)
}

func (s *spanStore) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.spans)
}

func (s *spanStore) Query(traceID, taskID string, limit int) []SpanRecord {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]SpanRecord, 0, 32)
	for _, sp := range s.spans {
		if traceID != "" {
			if sp.TraceID != traceID {
				continue
			}
		} else if taskID != "" {
			if sp.Attributes["badseed.task_id"] != taskID {
				continue
			}
		}
		out = append(out, sp)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartMs < out[j].StartMs })
	if len(out) > limit {
		// 保留最近的 limit 条，再按时间排序。
		out = out[len(out)-limit:]
		sort.SliceStable(out, func(i, j int) bool { return out[i].StartMs < out[j].StartMs })
	}
	return out
}

// RecentTraces 返回最近出现过的 trace 摘要（按最后活动时间倒序）。
func (s *spanStore) RecentTraces(limit int) []map[string]any {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	type agg struct {
		traceID string
		name    string
		status  string
		start   int64
		end     int64
		spans   int
		service string
	}
	byTrace := map[string]*agg{}
	order := []string{}
	for _, sp := range s.spans {
		a := byTrace[sp.TraceID]
		if a == nil {
			a = &agg{traceID: sp.TraceID, start: sp.StartMs, end: sp.EndMs, name: sp.Name, status: sp.StatusCode, service: sp.Service}
			byTrace[sp.TraceID] = a
			order = append(order, sp.TraceID)
		}
		a.spans++
		if sp.StartMs < a.start {
			a.start = sp.StartMs
			a.name = sp.Name
		}
		if sp.EndMs > a.end {
			a.end = sp.EndMs
		}
		if sp.StatusCode == "ERROR" {
			a.status = "ERROR"
		}
	}
	out := make([]map[string]any, 0, len(order))
	for i := len(order) - 1; i >= 0 && len(out) < limit; i-- {
		a := byTrace[order[i]]
		out = append(out, map[string]any{
			"trace_id": a.traceID, "root": a.name, "service": a.service, "status": a.status,
			"start_ms": a.start, "end_ms": a.end, "duration_ms": a.end - a.start, "spans": a.spans,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i]["end_ms"].(int64) > out[j]["end_ms"].(int64)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

type ringExporter struct{ store *spanStore }

func (e *ringExporter) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	for _, s := range spans {
		sc := s.SpanContext()
		if !sc.IsValid() {
			continue
		}
		attrs := map[string]string{}
		for _, kv := range s.Attributes() {
			key := string(kv.Key)
			val := kv.Value.Emit()
			if len(val) > 240 {
				val = val[:240] + "…"
			}
			attrs[key] = RedactText(val)
		}
		st := s.Status()
		rec := SpanRecord{
			TraceID: sc.TraceID().String(), SpanID: sc.SpanID().String(),
			Name: s.Name(), Service: resourceService(s), StartMs: s.StartTime().UnixMilli(), EndMs: s.EndTime().UnixMilli(),
			DurationMs: s.EndTime().Sub(s.StartTime()).Milliseconds(), StatusCode: st.Code.String(), Status: RedactText(st.Description),
			Attributes: attrs,
		}
		if p := s.Parent(); p.IsValid() {
			rec.ParentSpanID = p.SpanID().String()
		}
		if rec.DurationMs < 0 {
			rec.DurationMs = 0
		}
		e.store.add(rec)
	}
	return nil
}

func (e *ringExporter) Shutdown(context.Context) error { return nil }

func resourceService(s sdktrace.ReadOnlySpan) string {
	if r := s.Resource(); r != nil {
		for _, kv := range r.Attributes() {
			if string(kv.Key) == "service.name" {
				return kv.Value.Emit()
			}
		}
	}
	return "badseed"
}

func newTracer(r *Runtime) Tracer {
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(&ringExporter{store: r.spans}),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	return Tracer{tracer: tp.Tracer("badseed")}
}

// StartSpan 在 ctx 上开启一个 span，自动带 service.name 资源属性与错误记录辅助。
func (r *Runtime) StartSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	if r == nil || r.tracer.tracer == nil {
		return ctx, trace.SpanFromContext(ctx)
	}
	return r.tracer.tracer.Start(ctx, name, trace.WithAttributes(attrs...))
}

// TraceIDFromContext 返回当前上下文 trace id（无则空串）。
func TraceIDFromContext(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return sc.TraceID().String()
}

// SpanIDFromContext 返回当前上下文 span id（无则空串）。
func SpanIDFromContext(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return sc.SpanID().String()
}

// ContextWithTaskTrace 让后台任务继续沿用创建请求的 trace id；使用确定性合成 parent id 以便窗口重启后仍可关联。
func ContextWithTaskTrace(ctx context.Context, taskID, traceID string) context.Context {
	if traceID == "" {
		return ctx
	}
	tid, err := trace.TraceIDFromHex(traceID)
	if err != nil || !tid.IsValid() {
		return ctx
	}
	sum := sha256.Sum256([]byte("badseed-task:" + taskID))
	var sid trace.SpanID
	copy(sid[:], sum[:8])
	if !sid.IsValid() {
		var alt [8]byte
		alt[7] = 1
		sid = trace.SpanID(alt)
	}
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled, Remote: true,
	})
	return trace.ContextWithRemoteSpanContext(ctx, sc)
}

// FinishSpan 统一收尾：记录错误、状态并结束 span。
func FinishSpan(span trace.Span, err error) {
	if span == nil {
		return
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, truncateForSpan(err.Error()))
	} else if span.IsRecording() {
		span.SetStatus(codes.Ok, "")
	}
	span.End()
}

func truncateForSpan(s string) string {
	const max = 200
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

// TaskSpanContext 给任务 span 用：把 trace id/合成 parent id 和任务 id 写进上下文。
func (r *Runtime) TaskSpanContext(taskID, traceID string) context.Context {
	return ContextWithTaskTrace(context.Background(), taskID, traceID)
}

// QuerySpans 按 trace_id 或 task_id 查询最近 span。
func (r *Runtime) QuerySpans(traceID, taskID string, limit int) []SpanRecord {
	if r == nil {
		return []SpanRecord{}
	}
	return r.spans.Query(traceID, taskID, limit)
}

// RecentTraces 返回最近 trace 摘要。
func (r *Runtime) RecentTraces(limit int) []map[string]any {
	if r == nil {
		return []map[string]any{}
	}
	return r.spans.RecentTraces(limit)
}

// TraceWindow 返回 trace 关联的最近 span 的服务/名称集合，供后台展示。
func (r *Runtime) TraceTags(traceID string) []string {
	spans := r.QuerySpans(traceID, "", 500)
	seen := map[string]bool{}
	out := []string{}
	for _, s := range spans {
		if s.Name != "" && !seen[s.Name] {
			seen[s.Name] = true
			out = append(out, s.Name)
		}
	}
	return out
}
