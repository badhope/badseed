// Package observability 提供 Badseed 的可观测性底座：Prometheus 指标、OpenTelemetry 链路、
// 结构化 JSON 日志与慢请求/错误持久化。全部复用官方库与标准库 log/slog，不另造协议。
package observability

import (
	"net/http"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Runtime 是一个进程级可观测性运行时；测试可以各自创建独立实例。
type Runtime struct {
	DataDir string
	start   time.Time
	reg     *prometheus.Registry
	handler http.Handler

	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
	httpInFlight prometheus.Gauge
	sseActive    *prometheus.GaugeVec
	sseTotal     *prometheus.CounterVec
	taskTotal    *prometheus.CounterVec
	taskDuration *prometheus.HistogramVec
	modelTotal   *prometheus.CounterVec
	modelDur     *prometheus.HistogramVec
	modelTTFT    *prometheus.HistogramVec
	toolTotal    *prometheus.CounterVec
	toolDur      *prometheus.HistogramVec
	backupLast   prometheus.Gauge
	backupFails  prometheus.Counter
	probeUp      *prometheus.GaugeVec
	probeFails   *prometheus.CounterVec

	spans  *spanStore
	reqLog *RequestLog
	tracer Tracer
	// 轻量原子计数用于管理后台摘要与分钟级趋势（Prometheus 端点提供标准抓取格式）。
	httpTotal, httpErrors, httpLatencySumMs atomic.Int64
	sseNow, sseCreated                      atomic.Int64
	taskTotalN, taskErrors                  atomic.Int64
	taskDurationMs                          atomic.Int64
	modelTotalN, modelErrors                atomic.Int64
	modelDurationMs                         atomic.Int64
	toolTotalN, toolErrors                  atomic.Int64
	toolDurationMs                          atomic.Int64
	backupOK, backupFailed                  atomic.Int64
	backupLastOK                            atomic.Int64
	lastDelta                               rollupCounters
}

func (c rollupCounters) IsZero() bool {
	return c.HTTPTotal == 0 && c.HTTPErrors == 0 && c.HTTPLatencyMs == 0 && c.SSEMax == 0 &&
		c.TasksOK == 0 && c.TasksError == 0 && c.TaskDurationMs == 0 &&
		c.ModelOK == 0 && c.ModelError == 0 && c.ModelDurationMs == 0 &&
		c.ToolOK == 0 && c.ToolError == 0 && c.ToolDurationMs == 0
}

type rollupCounters struct {
	HTTPTotal       int64
	HTTPErrors      int64
	HTTPLatencyMs   int64
	SSEMax          int64
	TasksOK         int64
	TasksError      int64
	TaskDurationMs  int64
	ModelOK         int64
	ModelError      int64
	ModelDurationMs int64
	ToolOK          int64
	ToolError       int64
	ToolDurationMs  int64
}

// NewRuntime 创建指标注册表、OTel TracerProvider 与内存/文件可观测性存储。
func NewRuntime(dataDir string, opts ...Option) *Runtime {
	cfg := runtimeOptions{slowRequest: 800 * time.Millisecond}
	for _, o := range opts {
		o(&cfg)
	}
	r := &Runtime{DataDir: dataDir, start: time.Now(), reg: prometheus.NewRegistry()}
	r.httpRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "badseed_http_requests_total", Help: "HTTP API 请求总数（按方法、路由模板与状态码）",
	}, []string{"method", "route", "status"})
	r.httpDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "badseed_http_request_duration_seconds", Help: "HTTP API 请求耗时（秒）", Buckets: []float64{.005, .02, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 60},
	}, []string{"method", "route"})
	r.httpInFlight = prometheus.NewGauge(prometheus.GaugeOpts{Name: "badseed_http_in_flight", Help: "正在处理的 /api 请求数"})
	r.sseActive = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "badseed_sse_connections", Help: "当前活跃的 SSE 连接数"}, []string{"stream"})
	r.sseTotal = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "badseed_sse_connections_total", Help: "累计建立的 SSE 连接数"}, []string{"stream"})
	r.taskTotal = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "badseed_agent_tasks_total", Help: "智能体任务总数（按终态与模型）"}, []string{"status", "model"})
	r.taskDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "badseed_agent_task_duration_seconds", Help: "智能体任务总耗时（秒）", Buckets: []float64{.1, .5, 1, 5, 15, 30, 60, 120, 300, 600, 1800},
	}, []string{"status", "model"})
	r.modelTotal = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "badseed_model_requests_total", Help: "模型调用总数（按通道、模型与结果）"}, []string{"provider", "model", "status"})
	r.modelDur = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "badseed_model_duration_seconds", Help: "模型调用耗时（秒）", Buckets: []float64{.05, .1, .25, .5, 1, 2, 5, 10, 30, 60, 120},
	}, []string{"provider", "model"})
	r.modelTTFT = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "badseed_model_ttft_seconds", Help: "模型首字延迟（秒）", Buckets: []float64{.05, .1, .25, .5, 1, 2, 5, 10, 20, 30},
	}, []string{"model"})
	r.toolTotal = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "badseed_agent_tool_calls_total", Help: "智能体工具调用总数（按工具与结果）"}, []string{"tool", "status"})
	r.toolDur = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "badseed_agent_tool_duration_seconds", Help: "智能体工具调用耗时（秒）", Buckets: []float64{.005, .02, .05, .1, .25, .5, 1, 2.5, 5, 15, 30, 120},
	}, []string{"tool"})
	r.backupLast = prometheus.NewGauge(prometheus.GaugeOpts{Name: "badseed_backup_last_success_timestamp_seconds", Help: "最近一次备份成功/校验通过的 Unix 时间戳"})
	r.backupFails = prometheus.NewCounter(prometheus.CounterOpts{Name: "badseed_backup_failures_total", Help: "备份失败次数"})
	r.probeUp = prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "badseed_probe_up", Help: "外部健康探测结果（1 正常 / 0 异常）"}, []string{"target"})
	r.probeFails = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "badseed_probe_failures_total", Help: "外部健康探测失败次数"}, []string{"target"})

	r.reg.MustRegister(
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		r.httpRequests, r.httpDuration, r.httpInFlight, r.sseActive, r.sseTotal,
		r.taskTotal, r.taskDuration, r.modelTotal, r.modelDur, r.modelTTFT,
		r.toolTotal, r.toolDur, r.backupLast, r.backupFails, r.probeUp, r.probeFails,
	)
	r.handler = promhttp.HandlerFor(r.reg, promhttp.HandlerOpts{})
	r.spans = newSpanStore(4000)
	r.reqLog = newRequestLog(dataDir, 300)
	if cfg.slowRequest <= 0 {
		cfg.slowRequest = 800 * time.Millisecond
	}
	r.reqLog.slowThreshold = cfg.slowRequest
	for _, kind := range []string{"chat", "task"} {
		r.sseActive.WithLabelValues(kind)
		r.sseTotal.WithLabelValues(kind)
	}
	r.probeUp.WithLabelValues("backup")
	r.tracer = newTracer(r)
	return r
}

type runtimeOptions struct{ slowRequest time.Duration }

// Option 用于调整可观测性运行时行为。
type Option func(*runtimeOptions)

// WithSlowRequestThreshold 设置慢请求阈值（默认 800ms）。
func WithSlowRequestThreshold(d time.Duration) Option {
	return func(o *runtimeOptions) { o.slowRequest = d }
}

// MetricsHandler 返回 Prometheus 文本格式处理器（由 API 层用管理员鉴权包装）。
func (r *Runtime) MetricsHandler() http.Handler { return r.handler }

func (r *Runtime) Start() time.Time { return r.start }

// StartHTTP 登记一个在途 /api 请求，返回的函数用于请求结束时递减。
func (r *Runtime) StartHTTP() func() {
	if r == nil {
		return func() {}
	}
	r.httpInFlight.Inc()
	var once atomic.Bool
	return func() {
		if once.CompareAndSwap(false, true) {
			r.httpInFlight.Dec()
		}
	}
}

// RecordHTTP 记录一次 /api 请求；慢请求或 5xx 也会写入持久化请求日志并输出结构化日志。
func (r *Runtime) RecordHTTP(method, route string, status int, dur time.Duration, traceID string) {
	if r == nil {
		return
	}
	if route == "" {
		route = "unknown"
	}
	sec := dur.Seconds()
	r.httpRequests.WithLabelValues(method, route, statusClass(status)).Inc()
	r.httpDuration.WithLabelValues(method, route).Observe(sec)
	ms := dur.Milliseconds()
	r.httpTotal.Add(1)
	if status >= 500 {
		r.httpErrors.Add(1)
	}
	r.httpLatencySumMs.Add(ms)
	slow := dur >= r.reqLog.slowThreshold
	if slow || status >= 500 {
		r.reqLog.Record(RequestRecord{
			At: time.Now().UnixMilli(), TraceID: traceID, Method: method, Route: route,
			Status: status, DurationMs: ms, Slow: slow,
		})
	}
}

// StartSSE 登记一次 SSE 连接，返回的函数用于在连接结束时减少活跃数。
func (r *Runtime) StartSSE(kind string) func() {
	if r == nil {
		return func() {}
	}
	if kind == "" {
		kind = "chat"
	}
	r.sseActive.WithLabelValues(kind).Inc()
	r.sseTotal.WithLabelValues(kind).Inc()
	r.sseNow.Add(1)
	r.sseCreated.Add(1)
	var once atomic.Bool
	return func() {
		if once.CompareAndSwap(false, true) {
			r.sseActive.WithLabelValues(kind).Dec()
			r.sseNow.Add(-1)
		}
	}
}

func (r *Runtime) RecordTask(status, model string, dur time.Duration) {
	if r == nil {
		return
	}
	if model == "" {
		model = "unknown"
	}
	if status == "" {
		status = "unknown"
	}
	r.taskTotal.WithLabelValues(status, model).Inc()
	r.taskDuration.WithLabelValues(status, model).Observe(dur.Seconds())
	r.taskDurationMs.Add(dur.Milliseconds())
	if status == "error" || status == "cancelled" {
		r.taskErrors.Add(1)
	} else {
		r.taskTotalN.Add(1)
	}
}

func (r *Runtime) RecordModel(provider, model string, ok bool, dur time.Duration, ttft time.Duration) {
	if r == nil {
		return
	}
	if provider == "" {
		provider = "unknown"
	}
	if model == "" {
		model = "unknown"
	}
	st := "ok"
	if !ok {
		st = "error"
		r.modelErrors.Add(1)
	} else {
		r.modelTotalN.Add(1)
	}
	r.modelTotal.WithLabelValues(provider, model, st).Inc()
	r.modelDur.WithLabelValues(provider, model).Observe(dur.Seconds())
	if ttft > 0 {
		r.modelTTFT.WithLabelValues(model).Observe(ttft.Seconds())
	}
	r.modelDurationMs.Add(dur.Milliseconds())
}

// RefineModelOutcome 在流式调用结束后把实际使用的 provider ID 记入一次已完成的模型调用（用于先开始计时后确定通道）。
func (r *Runtime) RefineModelOutcome(provider, model string, ok bool, dur time.Duration, ttft time.Duration) {
	r.RecordModel(provider, model, ok, dur, ttft)
}

func (r *Runtime) RecordTool(tool string, ok bool, dur time.Duration) {
	if r == nil {
		return
	}
	if tool == "" {
		tool = "unknown"
	}
	st := "ok"
	if !ok {
		st = "error"
		r.toolErrors.Add(1)
	} else {
		r.toolTotalN.Add(1)
	}
	r.toolTotal.WithLabelValues(tool, st).Inc()
	r.toolDur.WithLabelValues(tool).Observe(dur.Seconds())
	r.toolDurationMs.Add(dur.Milliseconds())
}

func (r *Runtime) RecordBackup(ok bool) {
	if r == nil {
		return
	}
	if ok {
		now := time.Now().Unix()
		r.backupOK.Add(1)
		r.backupLastOK.Store(now)
		r.backupLast.Set(float64(now))
	} else {
		r.backupFailed.Add(1)
		r.backupFails.Inc()
	}
}

// SetBackupLastSuccess 仅更新最近成功时间（用于探测确认已有备份仍健康，不增加备份次数）。
func (r *Runtime) SetBackupLastSuccess(ts int64) {
	if r == nil || ts <= 0 {
		return
	}
	if cur := r.backupLastOK.Load(); ts > cur {
		r.backupLastOK.Store(ts)
		r.backupLast.Set(float64(ts))
	}
}

func (r *Runtime) RecordProbe(target string, ok bool) {
	if r == nil {
		return
	}
	v := 0.0
	if ok {
		v = 1
	} else {
		r.probeFails.WithLabelValues(target).Inc()
	}
	r.probeUp.WithLabelValues(target).Set(v)
}

func statusClass(status int) string {
	switch {
	case status >= 500:
		return "5xx"
	case status >= 400:
		return "4xx"
	case status >= 300:
		return "3xx"
	case status >= 200:
		return "2xx"
	default:
		return "other"
	}
}

// Snapshot 返回管理后台使用的实时摘要。
func (r *Runtime) Snapshot() map[string]any {
	if r == nil {
		return map[string]any{}
	}
	rate := func(errs, total int64) float64 {
		if total <= 0 {
			return 0
		}
		return float64(errs) / float64(total)
	}
	httpTotal := r.httpTotal.Load()
	httpErrs := r.httpErrors.Load()
	taskTotal := r.taskTotalN.Load() + r.taskErrors.Load()
	taskErrs := r.taskErrors.Load()
	modelTotal := r.modelTotalN.Load() + r.modelErrors.Load()
	modelErrs := r.modelErrors.Load()
	toolTotal := r.toolTotalN.Load() + r.toolErrors.Load()
	toolErrs := r.toolErrors.Load()
	return map[string]any{
		"uptime_sec":                int64(time.Since(r.start).Seconds()),
		"http_requests_total":       httpTotal,
		"http_errors_total":         httpErrs,
		"http_error_rate":           rate(httpErrs, httpTotal),
		"http_avg_ms":               avg(r.httpLatencySumMs.Load(), httpTotal),
		"sse_active":                r.sseNow.Load(),
		"sse_connections_total":     r.sseCreated.Load(),
		"tasks_total":               taskTotal,
		"tasks_errors":              taskErrs,
		"task_error_rate":           rate(taskErrs, taskTotal),
		"task_avg_ms":               avg(r.taskDurationMs.Load(), taskTotal),
		"model_requests_total":      modelTotal,
		"model_errors":              modelErrs,
		"model_error_rate":          rate(modelErrs, modelTotal),
		"model_avg_ms":              avg(r.modelDurationMs.Load(), modelTotal),
		"tool_calls_total":          toolTotal,
		"tool_errors":               toolErrs,
		"tool_success_rate":         1 - rate(toolErrs, toolTotal),
		"tool_avg_ms":               avg(r.toolDurationMs.Load(), toolTotal),
		"backup_success_total":      r.backupOK.Load(),
		"backup_failures_total":     r.backupFailed.Load(),
		"backup_last_success_at":    r.backupLastOK.Load(),
		"spans_kept":                r.spans.Len(),
		"slow_requests_kept":        r.reqLog.Len(),
		"slow_request_threshold_ms": r.reqLog.slowThreshold.Milliseconds(),
	}
}

func avg(sum, n int64) int64 {
	if n <= 0 {
		return 0
	}
	return sum / n
}

// RollupDelta 返回上次调用以来累计值的增量，并把基线推进到当前值，用于写入分钟级趋势表。
func (r *Runtime) RollupDelta() rollupCounters {
	if r == nil {
		return rollupCounters{}
	}
	cur := rollupCounters{
		HTTPTotal: r.httpTotal.Load(), HTTPErrors: r.httpErrors.Load(), HTTPLatencyMs: r.httpLatencySumMs.Load(),
		SSEMax: r.sseNow.Load(), TasksOK: r.taskTotalN.Load(), TasksError: r.taskErrors.Load(), TaskDurationMs: r.taskDurationMs.Load(),
		ModelOK: r.modelTotalN.Load(), ModelError: r.modelErrors.Load(), ModelDurationMs: r.modelDurationMs.Load(),
		ToolOK: r.toolTotalN.Load(), ToolError: r.toolErrors.Load(), ToolDurationMs: r.toolDurationMs.Load(),
	}
	prev := r.lastDelta
	r.lastDelta = cur
	return rollupCounters{
		HTTPTotal: cur.HTTPTotal - prev.HTTPTotal, HTTPErrors: cur.HTTPErrors - prev.HTTPErrors,
		HTTPLatencyMs: cur.HTTPLatencyMs - prev.HTTPLatencyMs, SSEMax: cur.SSEMax,
		TasksOK: cur.TasksOK - prev.TasksOK, TasksError: cur.TasksError - prev.TasksError,
		TaskDurationMs: cur.TaskDurationMs - prev.TaskDurationMs,
		ModelOK:        cur.ModelOK - prev.ModelOK, ModelError: cur.ModelError - prev.ModelError,
		ModelDurationMs: cur.ModelDurationMs - prev.ModelDurationMs,
		ToolOK:          cur.ToolOK - prev.ToolOK, ToolError: cur.ToolError - prev.ToolError,
		ToolDurationMs: cur.ToolDurationMs - prev.ToolDurationMs,
	}
}
