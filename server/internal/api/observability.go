package api

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/observability"
	"badseed.local/internal/store"
)

// obsRuntime 返回可观测性运行时；单测里直接构造 API 时按需懒创建，生产环境在 New 中预先创建。
func (a *API) obsRuntime() *observability.Runtime {
	// 必须让所有读取都经过 sync.Once.Do：先无锁读 a.obs、再由另一个 goroutine 在 Do 内写入，
	// 在并行的智能体/工作流首次同时启动时会触发数据竞争；预创建的 a.obs 在 Do 内跳过即可。
	a.obsOnce.Do(func() {
		if a.obs == nil {
			a.obs = observability.NewRuntime(a.cfg.DataDir, observability.WithSlowRequestThreshold(time.Duration(a.cfg.SlowRequestMS)*time.Millisecond))
		}
	})
	return a.obs
}

var numericPathSeg = regexp.MustCompile(`^[0-9]+$|^[0-9a-fA-F]{16,}$`)

// normalizeRoutePath 在 ServeMux 尚未填充 Pattern（404/405）时把路径参数归一化，避免 Prometheus 标签爆炸。
func normalizeRoutePath(path string) string {
	if path == "" {
		return "/"
	}
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if p == "" {
			continue
		}
		if numericPathSeg.MatchString(p) {
			parts[i] = "{id}"
		}
	}
	return strings.Join(parts, "/")
}

// logRequest 记录慢请求与 5xx 结构化日志（JSON 由 observability.InitLogging 统一配置与脱敏）。
func (a *API) logRequest(r *http.Request, route string, status int, dur time.Duration, traceID string) {
	threshold := time.Duration(a.cfg.SlowRequestMS) * time.Millisecond
	if threshold <= 0 {
		threshold = 800 * time.Millisecond
	}
	attrs := []any{
		"trace_id", traceID, "method", r.Method, "route", route, "status", status,
		"duration_ms", dur.Milliseconds(), "path", r.URL.Path,
	}
	switch {
	case status >= 500:
		slog.Error("http_request_failed", attrs...)
	case dur >= threshold:
		slog.Warn("slow_request", attrs...)
	}
}

// flushObservability 把内存累计增量写入分钟级趋势表；可由后台定时器与管理后台读取前调用。
func (a *API) flushObservability() {
	obs := a.obsRuntime()
	d := obs.RollupDelta()
	if d.IsZero() {
		return
	}
	bucket := time.Now().Unix() / 60 * 60
	_ = a.st.AddObservabilityMinute(bucket, store.ObservabilityMinute{
		HTTPTotal: d.HTTPTotal, HTTPErrors: d.HTTPErrors, HTTPLatencyMs: d.HTTPLatencyMs, SSEMax: d.SSEMax,
		TasksOK: d.TasksOK, TasksError: d.TasksError, TaskDurationMs: d.TaskDurationMs,
		ModelOK: d.ModelOK, ModelError: d.ModelError, ModelDurationMs: d.ModelDurationMs,
		ToolOK: d.ToolOK, ToolError: d.ToolError, ToolDurationMs: d.ToolDurationMs,
	})
}

// startObservabilityLoops 启动分钟级趋势落库、趋势清理与外部健康/备份探测告警。
func (a *API) startObservabilityLoops() {
	// 先记录进程启动基线，后台每 30 秒落库一次增量；当前分钟数据在管理后台读取前也会即时刷新。
	go func() {
		flush := time.NewTicker(30 * time.Second)
		prune := time.NewTicker(6 * time.Hour)
		defer flush.Stop()
		defer prune.Stop()
		for {
			select {
			case <-flush.C:
				a.flushObservability()
			case <-prune.C:
				_ = a.st.PruneObservability(7)
			case <-a.obsStop:
				return
			}
		}
	}()
	// 每日自动备份演练（含加密回环恢复校验与旧备份清理）。
	go func() {
		select {
		case <-time.After(4 * time.Minute):
		case <-a.obsStop:
			return
		}
		a.runBackupDrill(context.Background())
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				a.runBackupDrill(context.Background())
			case <-a.obsStop:
				return
			}
		}
	}()
	// 每日孤儿上传清理（未被聊天/知识库/试卷/记忆引用的过期文件）。
	if a.cfg.UploadRetentionDays > 0 {
		go func() {
			select {
			case <-time.After(10 * time.Minute):
			case <-a.obsStop:
				return
			}
			a.cleanupStaleUploads(context.Background(), a.cfg.UploadRetentionDays, false)
			t := time.NewTicker(24 * time.Hour)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					a.cleanupStaleUploads(context.Background(), a.cfg.UploadRetentionDays, false)
				case <-a.obsStop:
					return
				}
			}
		}()
	}
	if a.cfg.AlertProbeInterval <= 0 {
		return
	}
	go func() {
		// 启动后稍等片刻，避开部署切换与自动备份窗口，cd 到正常探测周期。
		select {
		case <-time.After(75 * time.Second):
		case <-a.obsStop:
			return
		}
		a.runObservabilityProbes(context.Background())
		t := time.NewTicker(a.cfg.AlertProbeInterval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				a.runObservabilityProbes(context.Background())
			case <-a.obsStop:
				return
			}
		}
	}()
}

func (a *API) handleAdminObservability(w http.ResponseWriter, r *http.Request, u store.User) {
	a.flushObservability()
	obs := a.obsRuntime()
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours <= 0 {
		hours = 24
	}
	if hours > 168 {
		hours = 168
	}
	bucket := time.Now().Unix()/60*60 - int64(hours)*3600
	trends, err := a.st.ListObservabilityMinutes(bucket, 2880)
	if err != nil {
		trends = []store.ObservabilityMinute{}
	}
	alerts, _ := a.st.ListAlertEvents(50)
	writeJSON(w, 200, map[string]any{
		"summary":        obs.Snapshot(),
		"hours":          hours,
		"trends":         trends,
		"alerts":         alerts,
		"slow_requests":  obs.RecentRequests(30, true, false),
		"recent_errors":  obs.RecentRequests(30, false, true),
		"recent_traces":  obs.RecentTraces(20),
		"probes":         a.probeSnapshot(),
		"backup_drill":   a.backupDrillSnapshot(),
		"upload_cleanup": a.uploadCleanupSnapshot(),
		"client_events":  a.clientLog.summary(),
		"prometheus": map[string]any{
			"endpoint": "/metrics",
			"auth":     "管理员 API 令牌或管理员登录 Cookie（Authorization: Bearer <token>）",
		},
		"thresholds": map[string]any{
			"slow_request_ms":     maxInt(a.cfg.SlowRequestMS, 800),
			"probe_interval_sec":  int(a.cfg.AlertProbeInterval.Seconds()),
			"backup_max_age_hour": a.cfg.BackupMaxAgeHours,
			"alert_cooldown_sec":  int(a.cfg.AlertCooldown.Seconds()),
		},
	})
}

var traceIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (a *API) handleAdminTraces(w http.ResponseWriter, r *http.Request, u store.User) {
	obs := a.obsRuntime()
	traceID := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("trace_id")))
	taskID := strings.TrimSpace(r.URL.Query().Get("task_id"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	if traceID == "" && taskID == "" {
		writeJSON(w, 200, map[string]any{"recent": obs.RecentTraces(30)})
		return
	}
	if traceID != "" && !traceIDRe.MatchString(traceID) {
		writeErr(w, 400, "trace_id 需为 32 位十六进制")
		return
	}
	spans := obs.QuerySpans(traceID, taskID, limit)
	writeJSON(w, 200, map[string]any{
		"trace_id": traceID, "task_id": taskID, "spans": spans, "count": len(spans),
		"tags": obs.TraceTags(traceID),
	})
}

func (a *API) handleAdminMetrics(w http.ResponseWriter, r *http.Request, u store.User) {
	a.obsRuntime().MetricsHandler().ServeHTTP(w, r)
}

func (a *API) handleAdminProbeNow(w http.ResponseWriter, r *http.Request, u store.User) {
	results := a.runObservabilityProbes(r.Context())
	writeJSON(w, 200, map[string]any{"ok": true, "results": results, "probes": a.probeSnapshot()})
}
