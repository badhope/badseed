package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/modelcaps"
	"badseed.local/internal/observability"
	"badseed.local/internal/router"
	"badseed.local/internal/safehttp"
	"badseed.local/internal/store"
	"badseed.local/internal/version"
	"badseed.local/internal/workspace"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

type API struct {
	cfg           config.Config
	st            *store.Store
	cls           *router.Classifier
	mux           *http.ServeMux
	metrics       *Metrics
	quota         quotaTracker
	mh            *modelHealth
	examSem       chan struct{}
	precompacting sync.Map // sessionID -> true，后台预压缩并发去重
	// allowPrivateModelURL 仅测试使用：允许本机 httptest 服务作为用户自带模型地址；生产始终为 false。
	allowPrivateModelURL bool
	ownHTTP              *http.Client   // 用户自带模型专用：解析并校验每次连接/重定向，防 DNS 重绑定与内网 SSRF
	platHTTP             *http.Client   // 平台通道共用：限制上游响应头等待时间
	agentBus             *agentEventBus // 智能体任务变更通知总线，驱动 SSE 实时推送
	clientLog            clientEventLog // 前端轻量监控事件环形缓冲（页面访问 / Web Vitals / 错误）
	previewDocs          sync.Map       // token -> workspacePreviewDoc：工作区 HTML 沙箱预览的短期文档
	ownDownMu            sync.Mutex
	ownDown              map[string]time.Time // 用户自带模型最近被确认额度耗尽/Key 失效的时间，自动选择时先绕开一段时间
	agentLease           time.Duration        // 智能体任务持久队列租约时长，测试可调小；默认 60s
	agentHeartbeat       time.Duration        // 智能体任务心跳间隔，测试可调小；默认租约的 1/3
	pluginMarketHTTP     *http.Client         // 插件目录拉取专用；测试可注入，默认走 safehttp 防 SSRF
	// M7 可观测性与健康探测
	obs               *observability.Runtime
	obsOnce           sync.Once
	obsStop           chan struct{}
	probeMu           sync.Mutex
	probeRunning      bool
	probeResults      map[string]probeResult
	probeLastRunAt    int64
	alertLast         map[string]time.Time
	probeHTTP         *http.Client // 探测用客户端；测试可注入
	drillMu           sync.Mutex
	lastDrill         *BackupDrillResult
	cleanupMu         sync.Mutex
	lastUploadCleanup *UploadCleanupResult
	remotePTYOnce     sync.Once
	remotePTYHub      *remotePTYManager
}

func New(cfg config.Config, st *store.Store) *API {
	obs := observability.NewRuntime(cfg.DataDir, observability.WithSlowRequestThreshold(time.Duration(cfg.SlowRequestMS)*time.Millisecond))
	a := &API{cfg: cfg, st: st, cls: router.New(cfg.ClassifierURL, cfg.UpstreamKey), mux: http.NewServeMux(), metrics: newMetrics(), mh: newModelHealth(), examSem: make(chan struct{}, 4), agentBus: newAgentEventBus(), obs: obs, obsStop: make(chan struct{}), probeResults: map[string]probeResult{}, alertLast: map[string]time.Time{}}
	a.clientLog.SetDataDir(cfg.DataDir)
	if cfg.Dev && os.Getenv("BS_DEV_ALLOW_PRIVATE_MODELS") == "1" {
		// 仅限本地调试/E2E：允许把本机假上游（图片、实时语音等）配置为能力地址；生产 BS_DEV=0 时永远关闭。
		a.allowPrivateModelURL = true
		log.Printf("[dev] 已允许回环地址作为模型/能力地址（BS_DEV_ALLOW_PRIVATE_MODELS=1，仅本地调试使用）")
	}
	store.SetAgentChangeHook(a.notifyAgentChange)
	a.ownHTTP = safehttp.NewModelClient(0)
	// 仅显式开启时允许本地/内网目录源，便于本地验收或自建内网插件目录；生产默认走 safehttp 防 SSRF。
	if strings.EqualFold(strings.TrimSpace(os.Getenv("BS_PLUGIN_MARKET_ALLOW_PRIVATE")), "1") {
		a.pluginMarketHTTP = &http.Client{Timeout: 15 * time.Second}
		log.Printf("[plugin-market] 已允许私有地址目录源（BS_PLUGIN_MARKET_ALLOW_PRIVATE=1，建议仅本地/内网使用）")
	}
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		clone := tr.Clone()
		clone.ResponseHeaderTimeout = 30 * time.Second
		clone.TLSHandshakeTimeout = 10 * time.Second
		a.platHTTP = &http.Client{Transport: clone}
	} else {
		a.platHTTP = &http.Client{}
	}
	a.applySearchRuntime()
	if cfg.UpstreamBase != "" && len(cfg.Models) > 0 {
		keys := []string{cfg.UpstreamKey}
		models := make([]string, 0, len(cfg.Models))
		for _, m := range cfg.Models {
			models = append(models, m.ID)
		}
		_ = st.SeedProviderIfEmpty(store.Provider{
			ID: "default", Name: "默认通道", BaseURL: cfg.UpstreamBase, Keys: keys, Models: models, Priority: 100, Enabled: true,
		})
	}
	for _, m := range cfg.Models {
		_ = st.SeedPrice(m.ID, int64(m.PricePerK*1_000_000))
	}
	a.routes()
	a.probePlatformModels()
	if n, err := st.RecoverInterruptedAgentTasks(); err == nil && n > 0 {
		log.Printf("[recover] 已标记 %d 个因重启中断的旧智能体任务", n)
	}
	a.recoverPersistedAgentTasks()
	if n := st.RecoverWorkflowRuns(); n > 0 {
		log.Printf("[recover] 已标记 %d 个因重启中断的工作流运行", n)
	}
	a.resumeExamJobs()
	go a.examMaintenanceLoop()
	switch mode := workspace.SandboxMode(); mode {
	case "blocked-no-bwrap":
		log.Printf("[sandbox] 工作区命令沙箱严格模式已开启，但 bubblewrap 不可用：所有子进程命令将被拒绝执行")
	case "degraded-no-bwrap", "disabled-by-env":
		log.Printf("[sandbox] 工作区命令沙箱当前为降级模式（%s）：建议安装 bubblewrap 后重启服务", mode)
	default:
		log.Printf("[sandbox] 工作区命令沙箱：%s", mode)
	}
	a.startObservabilityLoops()
	return a
}

// statusWriter 记录响应是否已开始写出，并保留 Flusher（SSE 流式对话需要）与 Unwrap。
type statusWriter struct {
	http.ResponseWriter
	wrote  bool
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	if s.wrote {
		return
	}
	s.wrote = true
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if !s.wrote {
		s.WriteHeader(http.StatusOK)
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// mainCSP 是主站页面的严格策略：脚本只能来自本站，接口只能连本站（含工作区终端 WebSocket）；
// 工作区 HTML 预览走独立短期地址与独立 CSP，不在这里放宽。
const mainCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https: http:; font-src 'self' data: https:; media-src 'self' blob: data:; connect-src 'self' ws: wss:; frame-src 'self' blob:; worker-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

func mutatingMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// sameOriginMutation 对携带登录 Cookie 的写请求做同源校验，配合 SameSite=Lax 阻断跨站伪造。
// 无 Origin 的非浏览器客户端（curl / SDK）保持可用；跨站浏览器请求一律拒绝。
func sameOriginMutation(r *http.Request) bool {
	if !mutatingMethod(r.Method) {
		return true
	}
	if _, err := r.Cookie(cookieName); err != nil {
		return true
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func (a *API) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(self), geolocation=()")
		w.Header().Set("Content-Security-Policy", mainCSP)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			// 接口响应一律不进入浏览器/代理缓存，避免切换账号后读到上一位用户的敏感数据。
			w.Header().Set("Cache-Control", "no-store")
		}
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("X-Permitted-Cross-Domain-Policies", "none")
		if requestIsHTTPS(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		sw := &statusWriter{ResponseWriter: w}
		started := time.Now()
		obs := a.obsRuntime()
		reqPath := r.URL.Path
		isAPI := strings.HasPrefix(reqPath, "/api/")
		ctx, span := obs.StartSpan(r.Context(), "http "+r.Method+" "+normalizeRoutePath(reqPath),
			attribute.String("http.method", r.Method), attribute.String("http.target", reqPath))
		r = r.WithContext(ctx)
		traceID := observability.TraceIDFromContext(ctx)
		if traceID != "" {
			w.Header().Set("X-Trace-Id", traceID)
		}
		var panicErr any
		if isAPI {
			endInFlight := obs.StartHTTP()
			defer endInFlight()
		}
		defer func() {
			status := sw.status
			if status == 0 {
				status = http.StatusOK
			}
			dur := time.Since(started)
			route := r.Pattern
			if route == "" {
				route = normalizeRoutePath(reqPath)
			}
			if isAPI {
				if a.metrics != nil {
					a.metrics.RecordRequest(status, dur)
				}
				obs.RecordHTTP(r.Method, route, status, dur, traceID)
				a.logRequest(r, route, status, dur, traceID)
			}
			span.SetAttributes(attribute.String("http.route", route), attribute.Int("http.status_code", status))
			if status >= 500 || panicErr != nil {
				span.SetStatus(codes.Error, http.StatusText(status))
			} else {
				span.SetStatus(codes.Ok, "")
			}
			span.End()
		}()
		if !sameOriginMutation(r) {
			writeErr(w, http.StatusForbidden, "跨站请求被拒绝，请从 Badseed 页面重新操作")
			return
		}
		defer func() {
			if rec := recover(); rec != nil {
				panicErr = rec
				span.RecordError(fmt.Errorf("panic: %v", rec))
				slog.Error("http_panic", "trace_id", traceID, "method", r.Method, "path", r.URL.Path, "panic", fmt.Sprint(rec))
				log.Printf("[panic] %s %s: %v\n%s", r.Method, r.URL.Path, rec, debug.Stack())
				if !sw.wrote {
					sw.Header().Set("Content-Type", "application/json; charset=utf-8")
					sw.WriteHeader(http.StatusInternalServerError)
					_, _ = sw.Write([]byte(`{"error":"服务暂时异常，请稍后重试"}`))
				}
			}
		}()
		a.mux.ServeHTTP(sw, r)
	})
}

func (a *API) routes() {
	a.mux.HandleFunc("GET /api/site/status", a.handleSiteStatus)
	// 工作流 Webhook 入站触发是唯一无需登录的工作流接口，由地址令牌 + HMAC 签名 + 时间窗保护。
	a.mux.HandleFunc("POST /api/workflow-hooks/{token}", a.handleWorkflowWebhook)
	a.mux.HandleFunc("POST /api/try/chat", a.handleTryChat)
	a.mux.HandleFunc("GET /s/{id}", a.handleSharePage)
	a.mux.HandleFunc("GET /sites/{slug}", a.handleWorkspaceSitePage)
	a.mux.HandleFunc("GET /sites/{slug}/{path...}", a.handleWorkspaceSitePage)
	a.mux.HandleFunc("GET /og/{name}", a.handleShareOG)
	a.mux.HandleFunc("GET /fresh", a.handleFresh)
	a.mux.HandleFunc("POST /api/auth/verify-totp", a.handleVerifyTOTP)
	a.mux.HandleFunc("GET /api/admin/2fa", a.admin(a.handleAdmin2FAInfo))
	a.mux.HandleFunc("POST /api/admin/2fa/setup", a.admin(a.handleAdmin2FASetup))
	a.mux.HandleFunc("POST /api/admin/2fa/enable", a.admin(a.handleAdmin2FAEnable))
	a.mux.HandleFunc("POST /api/admin/2fa/disable", a.admin(a.handleAdmin2FADisable))
	a.mux.HandleFunc("GET /api/openapi.json", a.handleOpenAPISpec)
	a.mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"ok": true, "name": "badseed", "version": version.Version, "time": time.Now().Unix(),
			"sandbox": workspace.SandboxMode(), "sandbox_strict": workspace.SandboxStrict(),
			"resources": workspace.CgroupStatus(), "proxy": workspace.SandboxStatusSnapshot().Proxy,
		})
	})
	a.mux.HandleFunc("POST /api/auth/send-code", a.handleSendCode)
	a.mux.HandleFunc("POST /api/auth/register", a.handleRegister)
	a.mux.HandleFunc("POST /api/auth/login-password", a.handleLoginPassword)
	a.mux.HandleFunc("POST /api/auth/reset-password", a.handleResetPassword)
	a.mux.HandleFunc("GET /auth/magic", a.handleMagicLogin)
	a.mux.HandleFunc("POST /api/auth/verify", a.handleVerify)
	a.mux.HandleFunc("POST /api/auth/logout", a.handleLogout)
	a.mux.HandleFunc("POST /api/auth/password", a.auth(a.handleSetPassword))
	a.mux.HandleFunc("GET /api/session", a.handleSessionInfo)
	a.mux.HandleFunc("GET /api/me", a.auth(a.handleMe))
	a.mux.HandleFunc("GET /api/voice/info", a.auth(a.handleVoiceInfo))
	a.mux.HandleFunc("GET /api/capabilities", a.auth(a.handleGetCapabilities))
	a.mux.HandleFunc("PUT /api/capabilities/{kind}", a.auth(a.handleSaveCapability))
	a.mux.HandleFunc("DELETE /api/capabilities/{kind}", a.auth(a.handleDeleteCapability))
	a.mux.HandleFunc("POST /api/capabilities/search/test", a.auth(a.handleTestSearchCapability))
	a.mux.HandleFunc("POST /api/capabilities/stt/test", a.auth(a.handleTestSTTCapability))
	a.mux.HandleFunc("POST /api/capabilities/tts/test", a.auth(a.handleTestTTSCapability))
	a.mux.HandleFunc("GET /api/notify-webhook", a.loginOnly(a.handleGetWebhook))
	a.mux.HandleFunc("PUT /api/notify-webhook", a.loginOnly(a.handleSetWebhook))
	a.mux.HandleFunc("POST /api/notify-webhook/test", a.loginOnly(a.handleTestWebhook))
	a.mux.HandleFunc("GET /api/push/status", a.loginOnly(a.handlePushStatus))
	a.mux.HandleFunc("POST /api/push/subscribe", a.loginOnly(a.handlePushSubscribe))
	a.mux.HandleFunc("DELETE /api/push/subscribe", a.loginOnly(a.handlePushUnsubscribe))
	a.mux.HandleFunc("POST /api/push/test", a.loginOnly(a.handlePushTest))
	a.mux.HandleFunc("POST /api/feedback", a.auth(a.handleFeedback))
	a.mux.HandleFunc("GET /api/feedback/mine", a.auth(a.handleMyFeedback))
	a.mux.HandleFunc("POST /api/client-events", a.handleClientEvents)
	a.mux.HandleFunc("GET /api/admin/client-events", a.admin(a.handleAdminClientEvents))
	a.mux.HandleFunc("POST /api/voice/stt", a.auth(a.handleVoiceSTT))
	a.mux.HandleFunc("POST /api/voice/tts", a.auth(a.handleVoiceTTS))
	a.mux.HandleFunc("GET /api/voice/realtime", a.auth(a.handleVoiceRealtime))
	a.mux.HandleFunc("POST /api/images/generate", a.auth(a.handleGenerateImage))
	a.mux.HandleFunc("POST /api/sessions/{id}/voice-messages", a.auth(a.handleSessionVoiceMessages))
	a.mux.HandleFunc("GET /api/export", a.loginOnly(a.handleExport))
	a.mux.HandleFunc("DELETE /api/account", a.loginOnly(a.handleDeleteAccount))
	a.mux.HandleFunc("GET /api/models", a.auth(a.handleModels))
	a.mux.HandleFunc("GET /api/prefs/chat-model", a.auth(a.handleGetChatModelPref))
	a.mux.HandleFunc("POST /api/prefs/chat-model", a.auth(a.handleSetChatModelPref))
	a.mux.HandleFunc("GET /api/model-presets", a.loginOnly(a.handleModelPresets))
	a.mux.HandleFunc("GET /api/code-index/status", a.loginOnly(a.handleCodeIndexStatus))
	a.mux.HandleFunc("POST /api/code-index/build", a.loginOnly(a.handleCodeIndexBuild))
	a.mux.HandleFunc("GET /api/code-index/symbols", a.loginOnly(a.handleCodeIndexSymbols))
	a.mux.HandleFunc("GET /api/code-index/refs", a.loginOnly(a.handleCodeIndexRefs))
	a.mux.HandleFunc("GET /api/code-index/imports", a.loginOnly(a.handleCodeIndexImports))
	a.mux.HandleFunc("GET /api/code-index/settings", a.loginOnly(a.handleCodeIndexSettingsGet))
	a.mux.HandleFunc("PUT /api/code-index/settings", a.loginOnly(a.handleCodeIndexSettingsPut))
	a.mux.HandleFunc("GET /api/code-index/search", a.loginOnly(a.handleCodeIndexSearch))
	a.mux.HandleFunc("POST /api/code-index/embed", a.loginOnly(a.handleCodeIndexEmbed))
	a.mux.HandleFunc("POST /api/code-index/embedding/test", a.loginOnly(a.handleCodeIndexEmbeddingTest))
	a.mux.HandleFunc("GET /api/user-models", a.auth(a.handleListUserModels))
	a.mux.HandleFunc("POST /api/user-models", a.auth(a.handleAddUserModel))
	a.mux.HandleFunc("POST /api/user-models/batch", a.auth(a.handleAddUserModelsBatch))
	a.mux.HandleFunc("PUT /api/user-models/{id}", a.auth(a.handleUpdateUserModel))
	a.mux.HandleFunc("POST /api/user-models/discover", a.auth(a.handleDiscoverUserModels))
	a.mux.HandleFunc("POST /api/user-models/{id}/test", a.auth(a.handleTestUserModel))
	a.mux.HandleFunc("DELETE /api/user-models/{id}", a.auth(a.handleDeleteUserModel))
	a.mux.HandleFunc("POST /api/ocr", a.auth(a.handleOCR))
	// 专项：改试卷助手（上传答题卡 → 批改 → 复核 → 成绩导出）
	a.mux.HandleFunc("GET /api/specialties", a.auth(a.handleSpecialties))
	a.mux.HandleFunc("GET /api/specialties/{kind}/runs", a.loginOnly(a.handleSpecialtyRunsList))
	a.mux.HandleFunc("POST /api/specialties/{kind}/runs", a.loginOnly(a.handleSpecialtyRunCreate))
	a.mux.HandleFunc("GET /api/specialty-market", a.auth(a.handleSpecialtyMarket))
	a.mux.HandleFunc("POST /api/specialty-market/plugins", a.loginOnly(a.handleCreateCustomPlugin))
	a.mux.HandleFunc("PUT /api/specialty-market/plugins/{name}", a.loginOnly(a.handleUpdateCustomPlugin))
	a.mux.HandleFunc("GET /api/specialty-market/plugins/{name}/export", a.loginOnly(a.handleExportCustomPlugin))
	a.mux.HandleFunc("POST /api/specialty-market/plugins/{name}/run", a.loginOnly(a.handleRunCustomPlugin))
	a.mux.HandleFunc("GET /api/specialty-market/plugins/{name}/runs", a.loginOnly(a.handleCustomPluginRuns))
	a.mux.HandleFunc("GET /api/specialty-market/plugins/{name}", a.loginOnly(a.handleGetCustomPlugin))
	a.mux.HandleFunc("DELETE /api/specialty-market/plugins/{name}", a.loginOnly(a.handleDeleteCustomPlugin))
	a.mux.HandleFunc("POST /api/specialty-market/import", a.loginOnly(a.handleImportCustomPlugin))
	a.mux.HandleFunc("GET /api/plugin-market", a.loginOnly(a.handlePluginMarket))
	a.mux.HandleFunc("POST /api/plugin-market/sources", a.loginOnly(a.handleAddPluginSource))
	a.mux.HandleFunc("DELETE /api/plugin-market/sources/{id}", a.loginOnly(a.handleDeletePluginSource))
	a.mux.HandleFunc("POST /api/plugin-market/install", a.loginOnly(a.handleInstallMarketPlugin))
	a.mux.HandleFunc("GET /api/plugin-configs", a.loginOnly(a.handleListPluginConfigs))
	for _, method := range []string{"GET", "POST", "DELETE"} {
		a.mux.HandleFunc(method+" /api/mcp", a.loginOnly(a.handleMCP))
	}
	a.mux.HandleFunc("GET /api/plugin-configs/{name}", a.loginOnly(a.handleGetPluginConfig))
	a.mux.HandleFunc("PUT /api/plugin-configs/{name}", a.loginOnly(a.handlePutPluginConfig))
	a.mux.HandleFunc("GET /api/workflows", a.loginOnly(a.handleWorkflowsList))
	a.mux.HandleFunc("POST /api/workflows", a.loginOnly(a.handleWorkflowCreate))
	a.mux.HandleFunc("POST /api/workflows/import", a.loginOnly(a.handleWorkflowImport))
	a.mux.HandleFunc("GET /api/workflows/{id}/export", a.loginOnly(a.handleWorkflowExport))
	a.mux.HandleFunc("GET /api/workflow-templates", a.loginOnly(a.handleWorkflowTemplatesList))
	a.mux.HandleFunc("GET /api/workflow-templates/{key}/export", a.loginOnly(a.handleWorkflowTemplateExport))
	a.mux.HandleFunc("PUT /api/workflows/{id}", a.loginOnly(a.handleWorkflowUpdate))
	a.mux.HandleFunc("DELETE /api/workflows/{id}", a.loginOnly(a.handleWorkflowDelete))
	a.mux.HandleFunc("POST /api/workflows/{id}/run", a.loginOnly(a.handleWorkflowRun))
	a.mux.HandleFunc("POST /api/workflows/{id}/webhook/rotate", a.loginOnly(a.handleWorkflowWebhookRotate))
	a.mux.HandleFunc("GET /api/workflow-runs", a.loginOnly(a.handleWorkflowRunsList))
	a.mux.HandleFunc("GET /api/workflow-runs/{id}", a.loginOnly(a.handleWorkflowRunGet))
	a.mux.HandleFunc("GET /api/workflow-runs/{id}/logs", a.loginOnly(a.handleWorkflowRunLogs))
	a.mux.HandleFunc("POST /api/workflow-runs/{id}/retry", a.loginOnly(a.handleWorkflowRunRetry))
	a.mux.HandleFunc("POST /api/workflow-runs/{id}/approve", a.loginOnly(a.handleWorkflowRunApprove))
	a.mux.HandleFunc("POST /api/workflow-runs/{id}/cancel", a.loginOnly(a.handleWorkflowRunCancel))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/meta", a.auth(a.handleExamMeta))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/parse-intent", a.loginOnly(a.handleExamParseIntent))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/extract-key-jobs", a.loginOnly(a.handleExamExtractKeyJob))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/extract-key-jobs/{id}", a.loginOnly(a.handleExamExtractKeyJobGet))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/batches", a.loginOnly(a.handleExamBatches))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/batches", a.loginOnly(a.handleExamBatchCreate))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/batches/{id}", a.loginOnly(a.handleExamBatchGet))
	a.mux.HandleFunc("PUT /api/specialties/exam-grader/batches/{id}", a.loginOnly(a.handleExamBatchUpdate))
	a.mux.HandleFunc("DELETE /api/specialties/exam-grader/batches/{id}", a.loginOnly(a.handleExamBatchDelete))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/batches/{id}/papers", a.loginOnly(a.handleExamPapersUpload))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/batches/{id}/grade", a.loginOnly(a.handleExamGrade))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/batches/{id}/export.csv", a.loginOnly(a.handleExamExport))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/batches/{id}/export.xlsx", a.loginOnly(a.handleExamExportXLSX))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/batches/{id}/report", a.loginOnly(a.handleExamReport))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/batches/{id}/answer-sheet", a.loginOnly(a.handleExamAnswerSheet))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/batches/{id}/review-handout", a.loginOnly(a.handleExamReviewHandout))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/students", a.loginOnly(a.handleExamStudentArchive))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/question-banks", a.loginOnly(a.handleExamQuestionBanks))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/question-banks", a.loginOnly(a.handleExamQuestionBanks))
	a.mux.HandleFunc("DELETE /api/specialties/exam-grader/question-banks/{id}", a.loginOnly(a.handleExamQuestionBankDelete))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/question-banks/{id}/export", a.loginOnly(a.handleExamQuestionBankExport))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/question-banks/import", a.loginOnly(a.handleExamQuestionBankImport))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/trends", a.loginOnly(a.handleExamTrends))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/batches/{id}/roster", a.loginOnly(a.handleExamRosterUpload))
	a.mux.HandleFunc("DELETE /api/specialties/exam-grader/batches/{id}/roster", a.loginOnly(a.handleExamRosterDelete))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/batches/{id}/auto-group", a.loginOnly(a.handleExamAutoGroup))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/batches/{id}/cancel", a.loginOnly(a.handleExamCancelJob))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/batches/{id}/estimate", a.loginOnly(a.handleExamEstimate))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/batches/{id}/jobs", a.loginOnly(a.handleExamJobs))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/batches/{id}/batch-score", a.loginOnly(a.handleExamBatchScore))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/papers/{id}/audits", a.loginOnly(a.handleExamPaperAudits))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/papers/{id}/undo", a.loginOnly(a.handleExamPaperUndo))
	a.mux.HandleFunc("PATCH /api/specialties/exam-grader/papers/{id}", a.loginOnly(a.handleExamPaperPatch))
	a.mux.HandleFunc("DELETE /api/specialties/exam-grader/papers/{id}", a.loginOnly(a.handleExamPaperDelete))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/papers/{id}/regrade", a.loginOnly(a.handleExamPaperRegrade))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/papers/{id}/review", a.loginOnly(a.handleExamPaperReview))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/papers/{id}/pages/{page}/image", a.loginOnly(a.handleExamPaperPageImage))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/batches/{id}/save", a.loginOnly(a.handleExamBatchSave))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/papers/{id}/mistakes", a.loginOnly(a.handleExamPaperMistakesNote))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/papers/{id}/crop-grade", a.loginOnly(a.handleExamCropGrade))
	a.mux.HandleFunc("GET /api/specialties/exam-grader/papers/{id}/share", a.loginOnly(a.handleExamPaperShareGet))
	a.mux.HandleFunc("POST /api/specialties/exam-grader/papers/{id}/share", a.loginOnly(a.handleExamPaperShareCreate))
	a.mux.HandleFunc("DELETE /api/specialties/exam-grader/papers/{id}/share", a.loginOnly(a.handleExamPaperShareRevoke))
	a.mux.HandleFunc("GET /exam-share/{id}", a.handleExamSharePage)          // 公开，只读家长版反馈
	a.mux.HandleFunc("GET /compare-share/{token}", a.handleCompareSharePage) // 公开，只读多模型对比分享
	a.mux.HandleFunc("GET /api/compare/records", a.auth(a.handleListCompareRecords))
	a.mux.HandleFunc("POST /api/compare/records", a.auth(a.handleCreateCompareRecord))
	a.mux.HandleFunc("GET /api/compare/records/{id}", a.auth(a.handleGetCompareRecord))
	a.mux.HandleFunc("DELETE /api/compare/records/{id}", a.auth(a.handleDeleteCompareRecord))
	a.mux.HandleFunc("POST /api/compare/records/{id}/share", a.auth(a.handleShareCompareRecord))
	a.mux.HandleFunc("DELETE /api/compare/records/{id}/share", a.auth(a.handleRevokeCompareShare))
	a.mux.HandleFunc("GET /api/pay/info", a.loginOnly(a.handlePayInfo))
	a.mux.HandleFunc("POST /api/pay/create", a.loginOnly(a.handlePayCreate))
	a.mux.HandleFunc("GET /api/pay/status", a.loginOnly(a.handlePayStatus))
	a.mux.HandleFunc("GET /api/pay/notify", a.handlePayNotify)
	a.mux.HandleFunc("POST /api/pay/notify", a.handlePayNotify)
	a.mux.HandleFunc("POST /api/pay/orders/{id}/pay", a.loginOnly(a.handlePayOrderPay))
	a.mux.HandleFunc("POST /api/pay/orders/{id}/cancel", a.loginOnly(a.handlePayOrderCancel))
	a.mux.HandleFunc("GET /api/billing/ledger", a.loginOnly(a.handleBillingLedger))
	a.mux.HandleFunc("GET /api/billing/summary", a.loginOnly(a.handleBillingSummary))
	a.mux.HandleFunc("GET /api/admin/pay-orders", a.admin(a.handleAdminPayOrders))
	a.mux.HandleFunc("POST /api/admin/pay-orders/{id}/sync", a.admin(a.handleAdminSyncPayOrder))
	a.mux.HandleFunc("POST /api/admin/pay-orders/{id}/close", a.admin(a.handleAdminClosePayOrder))
	a.mux.HandleFunc("POST /api/admin/pay-orders/{id}/refund", a.admin(a.handleAdminRefundPayOrder))
	a.mux.HandleFunc("GET /api/admin/pay-orders/{id}/refunds", a.admin(a.handleAdminPayOrderRefunds))
	a.mux.HandleFunc("GET /api/admin/pay-packages", a.admin(a.handleAdminPayPackages))
	a.mux.HandleFunc("PUT /api/admin/pay-packages", a.admin(a.handleAdminPayPackages))
	a.mux.HandleFunc("GET /api/admin/ledger", a.admin(a.handleAdminLedger))
	a.mux.HandleFunc("POST /api/admin/mail-test", a.admin(a.handleAdminMailTest))
	a.mux.HandleFunc("POST /api/admin/push/rotate", a.admin(a.handleAdminPushRotate))
	a.mux.HandleFunc("GET /api/admin/site", a.admin(a.handleAdminSite))
	a.mux.HandleFunc("PUT /api/admin/site", a.admin(a.handleAdminSaveSite))
	a.mux.HandleFunc("POST /api/admin/feedback/{id}/done", a.admin(a.handleAdminFeedbackDone))
	a.mux.HandleFunc("POST /api/admin/feedback/{id}/reply", a.admin(a.handleAdminFeedbackReply))
	a.mux.HandleFunc("GET /api/admin/services", a.admin(a.handleAdminServices))
	a.mux.HandleFunc("PUT /api/admin/services/{name}", a.admin(a.handleAdminSaveService))
	a.mux.HandleFunc("POST /api/admin/services/{name}/reset", a.admin(a.handleAdminResetService))
	a.mux.HandleFunc("GET /api/assistants", a.auth(a.handleListAssistants))
	a.mux.HandleFunc("POST /api/assistants", a.auth(a.handleAddAssistant))
	a.mux.HandleFunc("PUT /api/assistants/{id}", a.auth(a.handleUpdateAssistant))
	a.mux.HandleFunc("DELETE /api/assistants/{id}", a.auth(a.handleDeleteAssistant))
	a.mux.HandleFunc("GET /api/skills", a.auth(a.handleListSkills))
	a.mux.HandleFunc("POST /api/skills/import", a.auth(a.handleImportSkill))
	a.mux.HandleFunc("PUT /api/skills/{name}/state", a.auth(a.handleSetSkillState))
	a.mux.HandleFunc("PUT /api/skills/{name}", a.auth(a.handleSaveSkill))
	a.mux.HandleFunc("DELETE /api/skills/{name}", a.auth(a.handleDeleteSkill))
	a.mux.HandleFunc("GET /api/hooks", a.auth(a.handleGetHooks))
	a.mux.HandleFunc("PUT /api/hooks", a.auth(a.handlePutHooks))
	a.mux.HandleFunc("GET /api/policy", a.auth(a.handleGetPolicy))
	a.mux.HandleFunc("PUT /api/policy", a.auth(a.handlePutPolicy))
	a.mux.HandleFunc("GET /api/lsp", a.auth(a.handleGetLSP))
	a.mux.HandleFunc("PUT /api/lsp", a.auth(a.handlePutLSP))
	a.mux.HandleFunc("GET /api/tokens", a.loginOnly(a.handleListTokens))
	a.mux.HandleFunc("POST /api/tokens", a.loginOnly(a.handleCreateToken))
	a.mux.HandleFunc("DELETE /api/tokens/{id}", a.loginOnly(a.handleDeleteToken))
	a.mux.HandleFunc("GET /api/plugins", a.auth(a.handleListPlugins))
	a.mux.HandleFunc("PUT /api/plugins/{name}", a.auth(a.handleSavePlugin))
	a.mux.HandleFunc("DELETE /api/plugins/{name}", a.auth(a.handleDeletePlugin))
	a.mux.HandleFunc("POST /api/chat", a.auth(a.handleChat))
	a.mux.HandleFunc("POST /api/polish", a.auth(a.handlePolish))
	a.mux.HandleFunc("POST /api/intent", a.auth(a.handleIntent))
	a.mux.HandleFunc("GET /api/agent/sessions", a.loginOnly(a.handleAgentSessions))
	a.mux.HandleFunc("GET /api/agent/roles", a.loginOnly(a.handleAgentRoles))
	a.mux.HandleFunc("GET /api/task-center", a.loginOnly(a.handleTaskCenter))
	a.mux.HandleFunc("GET /api/agent/tasks", a.loginOnly(a.handleAgentTasks))
	a.mux.HandleFunc("POST /api/agent/tasks", a.loginOnly(a.handleAgentTaskCreate))
	a.mux.HandleFunc("GET /api/agent/tasks/{id}", a.loginOnly(a.handleAgentTaskGet))
	a.mux.HandleFunc("POST /api/agent/tasks/{id}/cancel", a.loginOnly(a.handleAgentTaskCancel))
	a.mux.HandleFunc("POST /api/agent/tasks/{id}/subtasks/{sid}/cancel", a.loginOnly(a.handleAgentSubtaskCancel))
	a.mux.HandleFunc("POST /api/agent/tasks/{id}/events/{eid}/approval", a.loginOnly(a.handleAgentTaskApproval))
	a.mux.HandleFunc("GET /api/agent/tasks/{id}/diff", a.loginOnly(a.handleAgentTaskDiff))
	a.mux.HandleFunc("GET /api/agent/tasks/{id}/changes", a.loginOnly(a.handleAgentTaskChanges))
	a.mux.HandleFunc("GET /api/agent/tasks/{id}/report", a.loginOnly(a.handleAgentTaskReport))
	a.mux.HandleFunc("POST /api/agent/tasks/{id}/review/analyze", a.loginOnly(a.handleAgentTaskReviewAnalyze))
	a.mux.HandleFunc("POST /api/review/analyze", a.loginOnly(a.handleProjectReviewAnalyze))
	a.mux.HandleFunc("POST /api/projects/{id}/review/analyze", a.loginOnly(a.handleProjectReviewAnalyze))
	a.mux.HandleFunc("POST /api/agent/tasks/{id}/review", a.loginOnly(a.handleAgentTaskReview))
	a.mux.HandleFunc("GET /api/agent/tasks/{id}/comments", a.loginOnly(a.handleAgentTaskCommentsList))
	a.mux.HandleFunc("POST /api/agent/tasks/{id}/comments", a.loginOnly(a.handleAgentTaskCommentCreate))
	a.mux.HandleFunc("PATCH /api/agent/tasks/{id}/comments/{cid}", a.loginOnly(a.handleAgentTaskCommentUpdate))
	a.mux.HandleFunc("DELETE /api/agent/tasks/{id}/comments/{cid}", a.loginOnly(a.handleAgentTaskCommentDelete))
	a.mux.HandleFunc("POST /api/agent/tasks/{id}/merge-worktree", a.loginOnly(a.handleAgentTaskMergeWorktree))
	a.mux.HandleFunc("POST /api/agent/tasks/{id}/discard-worktree", a.loginOnly(a.handleAgentTaskDiscardWorktree))
	a.mux.HandleFunc("POST /api/agent/tasks/{id}/rollback", a.loginOnly(a.handleAgentTaskRollback))
	a.mux.HandleFunc("GET /api/agent/tasks/{id}/events/stream", a.loginOnly(a.handleAgentTaskStream))
	a.mux.HandleFunc("GET /api/agent/tasks/{id}/versions", a.loginOnly(a.handleAgentTaskVersions))
	a.mux.HandleFunc("POST /api/agent/tasks/{id}/versions/{seq}/restore", a.loginOnly(a.handleAgentTaskVersionRestore))
	a.mux.HandleFunc("GET /api/workspace/files", a.loginOnly(a.handleWorkspaceFiles))
	a.mux.HandleFunc("GET /api/workspace/file", a.loginOnly(a.handleWorkspaceFile))
	a.mux.HandleFunc("GET /api/workspace/file/preview", a.loginOnly(a.handleWorkspaceFilePreview))
	a.mux.HandleFunc("PUT /api/workspace/file", a.loginOnly(a.handleWorkspaceFileWrite))
	a.mux.HandleFunc("DELETE /api/workspace/file", a.loginOnly(a.handleWorkspaceFileDelete))
	a.mux.HandleFunc("GET /api/workspace/trash", a.loginOnly(a.handleWorkspaceTrashList))
	a.mux.HandleFunc("POST /api/workspace/trash/restore", a.loginOnly(a.handleWorkspaceTrashRestore))
	a.mux.HandleFunc("POST /api/workspace/upload", a.loginOnly(a.handleWorkspaceUpload))
	a.mux.HandleFunc("GET /api/sites", a.loginOnly(a.handleListWorkspaceSites))
	a.mux.HandleFunc("POST /api/sites", a.loginOnly(a.handlePublishWorkspaceSite))
	a.mux.HandleFunc("PATCH /api/sites/{id}", a.loginOnly(a.handleRenameWorkspaceSite))
	a.mux.HandleFunc("DELETE /api/sites/{id}", a.loginOnly(a.handleDeleteWorkspaceSite))
	a.mux.HandleFunc("GET /api/workspace/git/status", a.loginOnly(a.handleWorkspaceGitStatus))
	a.mux.HandleFunc("GET /api/workspace/git/diff", a.loginOnly(a.handleWorkspaceGitDiff))
	a.mux.HandleFunc("GET /api/workspace/git/log", a.loginOnly(a.handleWorkspaceGitLog))
	a.mux.HandleFunc("GET /api/workspace/git/graph", a.loginOnly(a.handleWorkspaceGitGraph))
	a.mux.HandleFunc("POST /api/workspace/git/init", a.loginOnly(a.handleWorkspaceGitInit))
	a.mux.HandleFunc("POST /api/workspace/git/commit", a.loginOnly(a.handleWorkspaceGitCommit))
	a.mux.HandleFunc("POST /api/workspace/git/branch", a.loginOnly(a.handleWorkspaceGitBranch))
	a.mux.HandleFunc("POST /api/workspace/git/worktree", a.loginOnly(a.handleWorkspaceGitWorktree))
	a.mux.HandleFunc("GET /api/workspace/git/remotes", a.loginOnly(a.handleWorkspaceGitRemotes))
	a.mux.HandleFunc("GET /api/workspace/git/compare", a.loginOnly(a.handleWorkspaceGitCompare))
	a.mux.HandleFunc("POST /api/workspace/git/fetch", a.loginOnly(a.handleWorkspaceGitFetch))
	a.mux.HandleFunc("POST /api/workspace/git/pull", a.loginOnly(a.handleWorkspaceGitPull))
	a.mux.HandleFunc("POST /api/workspace/git/push", a.loginOnly(a.handleWorkspaceGitPush))
	a.mux.HandleFunc("POST /api/workspace/git/pr-draft", a.loginOnly(a.handleWorkspaceGitPRDraft))
	a.mux.HandleFunc("POST /api/workspace/git/pr", a.loginOnly(a.handleWorkspaceGitPRCreate))
	a.mux.HandleFunc("GET /api/workspace/terminals", a.loginOnly(a.handleWorkspaceTerminalsList))
	a.mux.HandleFunc("POST /api/workspace/terminals", a.loginOnly(a.handleWorkspaceTerminalStart))
	a.mux.HandleFunc("GET /api/workspace/terminals/output", a.loginOnly(a.handleWorkspaceTerminalOutput))
	a.mux.HandleFunc("POST /api/workspace/terminals/input", a.loginOnly(a.handleWorkspaceTerminalInput))
	a.mux.HandleFunc("POST /api/workspace/terminals/write", a.loginOnly(a.handleWorkspaceTerminalWrite))
	a.mux.HandleFunc("POST /api/workspace/terminals/resize", a.loginOnly(a.handleWorkspaceTerminalResize))
	a.mux.HandleFunc("GET /api/workspace/terminals/stream", a.loginOnly(a.handleWorkspaceTerminalStream))
	a.mux.HandleFunc("POST /api/workspace/terminals/stop", a.loginOnly(a.handleWorkspaceTerminalStop))
	a.mux.HandleFunc("GET /api/workspace/preview/{port}", a.loginOnly(a.handleWorkspacePreview))
	a.mux.HandleFunc("GET /api/workspace/preview/{port}/{path...}", a.loginOnly(a.handleWorkspacePreview))
	a.mux.HandleFunc("POST /api/workspace/preview-doc", a.loginOnly(a.handleWorkspacePreviewDocPut))
	a.mux.HandleFunc("GET /api/workspace/preview-doc/{id}", a.handleWorkspacePreviewDocGet)
	a.mux.HandleFunc("GET /api/workspace/runtime", a.loginOnly(a.handleWorkspaceRuntime))
	a.mux.HandleFunc("GET /api/sandbox", a.loginOnly(a.handleSandboxPolicy))
	a.mux.HandleFunc("PUT /api/sandbox", a.loginOnly(a.handleSandboxPolicy))
	a.mux.HandleFunc("GET /api/browser/policy", a.loginOnly(a.handleBrowserPolicy))
	a.mux.HandleFunc("PUT /api/browser/policy", a.loginOnly(a.handleBrowserPolicy))
	a.mux.HandleFunc("GET /api/browser/audit", a.loginOnly(a.handleBrowserAudit))
	a.mux.HandleFunc("DELETE /api/browser/audit", a.loginOnly(a.handleBrowserAudit))
	a.mux.HandleFunc("DELETE /api/browser/download", a.loginOnly(a.handleBrowserDownload))
	a.mux.HandleFunc("POST /api/workspace/lsp/install", a.loginOnly(a.handleWorkspaceLSPInstall))
	a.mux.HandleFunc("GET /api/sessions", a.auth(a.handleListSessions))
	a.mux.HandleFunc("POST /api/sessions", a.auth(a.handleCreateSession))
	a.mux.HandleFunc("GET /api/sessions/{id}", a.auth(a.handleGetSession))
	a.mux.HandleFunc("PATCH /api/sessions/{id}", a.auth(a.handlePatchSession))
	a.mux.HandleFunc("POST /api/sessions/{id}/rewind", a.auth(a.handleRewindSession))
	a.mux.HandleFunc("POST /api/sessions/{id}/branch", a.auth(a.handleBranchSession))
	a.mux.HandleFunc("GET /api/search/messages", a.auth(a.handleSearchMessages))
	a.mux.HandleFunc("DELETE /api/sessions/{id}", a.auth(a.handleDeleteSession))
	a.mux.HandleFunc("GET /api/projects", a.auth(a.handleListProjects))
	a.mux.HandleFunc("POST /api/projects", a.auth(a.handleCreateProject))
	a.mux.HandleFunc("PATCH /api/projects/{id}", a.auth(a.handleRenameProject))
	a.mux.HandleFunc("DELETE /api/projects/{id}", a.auth(a.handleDeleteProject))
	a.mux.HandleFunc("PUT /api/projects/{id}/remote", a.auth(a.handleSetProjectRemote))
	a.mux.HandleFunc("GET /api/projects/{id}/remote/files", a.auth(a.handleProjectRemoteFiles))
	a.mux.HandleFunc("GET /api/projects/{id}/remote/file", a.auth(a.handleProjectRemoteFileGet))
	a.mux.HandleFunc("PUT /api/projects/{id}/remote/file", a.auth(a.handleProjectRemoteFilePut))
	a.mux.HandleFunc("POST /api/projects/{id}/remote/exec", a.auth(a.handleProjectRemoteExec))
	a.mux.HandleFunc("POST /api/projects/{id}/remote/pull", a.auth(a.handleProjectRemotePull))
	a.mux.HandleFunc("POST /api/projects/{id}/remote/push", a.auth(a.handleProjectRemotePush))
	a.mux.HandleFunc("GET /api/projects/{id}/remote/preview/{port}", a.loginOnly(a.handleProjectRemotePreviewRoot))
	a.mux.HandleFunc("GET /api/projects/{id}/remote/preview/{port}/{path...}", a.loginOnly(a.handleProjectRemotePreview))
	a.mux.HandleFunc("POST /api/projects/{id}/remote/preview/{port}/{path...}", a.loginOnly(a.handleProjectRemotePreview))
	a.mux.HandleFunc("GET /api/projects/{id}/remote/terminals", a.auth(a.handleProjectRemotePTYList))
	a.mux.HandleFunc("POST /api/projects/{id}/remote/terminals", a.auth(a.handleProjectRemotePTYStart))
	a.mux.HandleFunc("GET /api/projects/{id}/remote/terminals/stream", a.auth(a.handleProjectRemotePTYStream))
	a.mux.HandleFunc("POST /api/projects/{id}/remote/terminals/write", a.auth(a.handleProjectRemotePTYWrite))
	a.mux.HandleFunc("POST /api/projects/{id}/remote/terminals/resize", a.auth(a.handleProjectRemotePTYResize))
	a.mux.HandleFunc("POST /api/projects/{id}/remote/terminals/stop", a.auth(a.handleProjectRemotePTYStop))
	a.mux.HandleFunc("GET /api/remote/connections", a.auth(a.handleListRemoteConnections))
	a.mux.HandleFunc("POST /api/remote/connections", a.auth(a.handleCreateRemoteConnection))
	a.mux.HandleFunc("POST /api/remote/connections/probe", a.auth(a.handleRemoteProbe))
	a.mux.HandleFunc("PUT /api/remote/connections/{id}", a.auth(a.handleUpdateRemoteConnection))
	a.mux.HandleFunc("DELETE /api/remote/connections/{id}", a.auth(a.handleDeleteRemoteConnection))
	a.mux.HandleFunc("POST /api/remote/connections/{id}/test", a.auth(a.handleTestRemoteConnection))
	// 移动远控扫码配对（短期内存令牌 + 电脑端审批）
	a.mux.HandleFunc("POST /api/agent/import", a.auth(a.handleImportExternalAgent))
	a.mux.HandleFunc("POST /api/remote/pairing", a.auth(a.handleCreateRemotePairing))
	a.mux.HandleFunc("GET /api/remote/pairing/{token}", a.auth(a.handleGetRemotePairing))
	a.mux.HandleFunc("POST /api/remote/pairing/{token}/request", a.auth(a.handleRequestRemotePairing))
	a.mux.HandleFunc("POST /api/remote/pairing/{token}/approve", a.auth(a.handleApproveRemotePairing))
	a.mux.HandleFunc("POST /api/remote/pairing/{token}/reject", a.auth(a.handleRejectRemotePairing))
	a.mux.HandleFunc("POST /api/sessions/batch-delete", a.auth(a.handleBatchDeleteSessions))
	a.mux.HandleFunc("GET /api/search/global", a.auth(a.handleGlobalSearch))
	a.mux.HandleFunc("GET /api/messages/{id}/versions", a.auth(a.handleMessageVersions))
	a.mux.HandleFunc("POST /api/messages/{id}/regenerate", a.auth(a.handleRegenerateMessage))
	a.mux.HandleFunc("POST /api/messages/{id}/switch-version", a.auth(a.handleSwitchMessageVersion))
	a.mux.HandleFunc("POST /api/messages/{id}/vote", a.auth(a.handleVoteMessage))
	a.mux.HandleFunc("GET /api/memory", a.auth(a.handleGetMemory))
	a.mux.HandleFunc("PUT /api/memory", a.auth(a.handlePutMemory))
	a.mux.HandleFunc("POST /api/memory/items", a.auth(a.handleAddMemoryItem))
	a.mux.HandleFunc("POST /api/memory/confirm", a.auth(a.handleMemoryConfirmPref))
	a.mux.HandleFunc("POST /api/memory/candidates/{id}/accept", a.auth(a.handleAcceptMemoryCandidate))
	a.mux.HandleFunc("DELETE /api/memory/candidates/{id}", a.auth(a.handleDeleteMemoryCandidate))
	a.mux.HandleFunc("DELETE /api/memory/items/{id}", a.auth(a.handleDeleteMemoryItem))
	a.mux.HandleFunc("PUT /api/memory/items/{id}", a.auth(a.handleUpdateMemoryItem))
	a.mux.HandleFunc("POST /api/memory/merge", a.auth(a.handleMergeMemories))
	a.mux.HandleFunc("POST /api/memory/clear", a.auth(a.handleClearMemories))
	a.mux.HandleFunc("POST /api/memory/privacy", a.auth(a.handleMemoryPrivacy))
	a.mux.HandleFunc("GET /api/memory/search", a.auth(a.handleSearchMemories))
	a.mux.HandleFunc("POST /api/memory/items/{id}/archive", a.auth(a.handleArchiveMemoryItem))
	a.mux.HandleFunc("POST /api/memory/items/{id}/restore", a.auth(a.handleRestoreMemoryItem))
	a.mux.HandleFunc("DELETE /api/memory/trash/{id}", a.auth(a.handlePurgeMemoryItem))
	a.mux.HandleFunc("GET /api/memory/items/{id}/versions", a.auth(a.handleMemoryVersions))
	a.mux.HandleFunc("POST /api/memory/items/{id}/versions/{version_id}/restore", a.auth(a.handleRestoreMemoryVersion))
	a.mux.HandleFunc("GET /api/pricing", a.auth(a.handlePricing))
	a.mux.HandleFunc("POST /api/redeem", a.loginOnly(a.handleRedeem))
	a.mux.HandleFunc("GET /api/files", a.auth(a.handleListFiles))
	a.mux.HandleFunc("POST /api/files", a.auth(a.handleUploadFile))
	a.mux.HandleFunc("GET /api/files/{id}", a.auth(a.handleDownloadFile))
	a.mux.HandleFunc("GET /api/files/{id}/text", a.auth(a.handleFileText))
	a.mux.HandleFunc("DELETE /api/files/{id}", a.auth(a.handleDeleteFile))
	a.mux.HandleFunc("PATCH /api/files/{id}", a.auth(a.handleFileMeta))
	a.mux.HandleFunc("POST /api/files/{id}/reextract", a.auth(a.handleFileReextract))
	a.mux.HandleFunc("POST /api/files/generate", a.auth(a.handleGenerateFile))
	a.mux.HandleFunc("POST /api/files/bulk", a.auth(a.handleBulkFiles))
	a.mux.HandleFunc("GET /api/knowledge/index", a.loginOnly(a.handleKnowledgeIndexGet))
	a.mux.HandleFunc("PUT /api/knowledge/index", a.loginOnly(a.handleKnowledgeIndexPut))
	a.mux.HandleFunc("POST /api/knowledge/index/rebuild", a.loginOnly(a.handleKnowledgeIndexRebuild))
	a.mux.HandleFunc("GET /api/knowledge/search", a.loginOnly(a.handleKnowledgeSearch))
	a.mux.HandleFunc("POST /api/knowledge/embed", a.loginOnly(a.handleKnowledgeEmbed))
	a.mux.HandleFunc("GET /api/sessions/{id}/share", a.auth(a.handleGetSessionShare))
	a.mux.HandleFunc("POST /api/sessions/{id}/share", a.auth(a.handleCreateShare))
	a.mux.HandleFunc("DELETE /api/shares/{id}", a.auth(a.handleRevokeShare))
	a.mux.HandleFunc("GET /api/share/{id}", a.handleGetShare) // 公开，只读
	a.mux.HandleFunc("GET /api/commands", a.auth(a.handleListCommands))
	a.mux.HandleFunc("POST /api/commands", a.auth(a.handleAddCommand))
	a.mux.HandleFunc("POST /api/commands/reorder", a.auth(a.handleReorderCommands))
	a.mux.HandleFunc("PUT /api/commands/{id}", a.auth(a.handleUpdateCommand))
	a.mux.HandleFunc("DELETE /api/commands/{id}", a.auth(a.handleDeleteCommand))
	a.mux.HandleFunc("GET /api/ai-jobs", a.loginOnly(a.handleListAIJobs))
	a.mux.HandleFunc("POST /api/ai-jobs", a.loginOnly(a.handleAddAIJob))
	a.mux.HandleFunc("POST /api/ai-jobs/{id}/enabled", a.loginOnly(a.handleSetAIJobEnabled))
	a.mux.HandleFunc("POST /api/ai-jobs/{id}/run", a.loginOnly(a.handleRunAIJobNow))
	a.mux.HandleFunc("DELETE /api/ai-jobs/{id}", a.loginOnly(a.handleDeleteAIJob))
	a.mux.HandleFunc("GET /api/ai-jobs/{id}/runs", a.loginOnly(a.handleListAIJobRuns))
	a.mux.HandleFunc("GET /api/notes", a.auth(a.handleListNotes))
	a.mux.HandleFunc("POST /api/notes", a.auth(a.handleAddNote))
	a.mux.HandleFunc("GET /api/notes/{id}", a.auth(a.handleGetNote))
	a.mux.HandleFunc("PUT /api/notes/{id}", a.auth(a.handleUpdateNote))
	a.mux.HandleFunc("DELETE /api/notes/{id}", a.auth(a.handleDeleteNote))
	a.mux.HandleFunc("POST /api/tool-actions/{id}/confirm", a.auth(a.handleConfirmToolAction))
	a.mux.HandleFunc("POST /api/tool-actions/{id}/reject", a.auth(a.handleRejectToolAction))
	a.mux.HandleFunc("GET /api/notify-daily-digest", a.loginOnly(a.handleGetDailyDigest))
	a.mux.HandleFunc("PUT /api/notify-daily-digest", a.loginOnly(a.handleSetDailyDigest))
	a.mux.HandleFunc("GET /api/reminders", a.loginOnly(a.handleListReminders))
	a.mux.HandleFunc("POST /api/reminders", a.loginOnly(a.handleAddReminder))
	a.mux.HandleFunc("GET /api/reminders.ics", a.loginOnly(a.handleRemindersICS))
	a.mux.HandleFunc("DELETE /api/reminders/{id}", a.loginOnly(a.handleDeleteReminder))
	a.mux.HandleFunc("GET /api/notifications", a.loginOnly(a.handleListNotifications))
	a.mux.HandleFunc("POST /api/notifications/read", a.loginOnly(a.handleReadNotifications))
	a.mux.HandleFunc("POST /api/notifications/{id}/read", a.loginOnly(a.handleReadNotification))
	a.mux.HandleFunc("GET /api/watches", a.loginOnly(a.handleListWatches))
	a.mux.HandleFunc("POST /api/watches", a.loginOnly(a.handleAddWatch))
	a.mux.HandleFunc("DELETE /api/watches/{id}", a.loginOnly(a.handleDeleteWatch))

	// 管理后台
	a.mux.HandleFunc("GET /admin", a.handleAdminPage)
	a.mux.HandleFunc("GET /metrics", a.admin(a.handleAdminMetrics))
	a.mux.HandleFunc("GET /api/admin/observability", a.admin(a.handleAdminObservability))
	a.mux.HandleFunc("GET /api/admin/traces", a.admin(a.handleAdminTraces))
	a.mux.HandleFunc("POST /api/admin/observability/probe-now", a.admin(a.handleAdminProbeNow))
	a.mux.HandleFunc("GET /api/admin/overview", a.admin(a.handleAdminOverview))
	a.mux.HandleFunc("GET /api/admin/backups", a.admin(a.handleAdminBackups))
	a.mux.HandleFunc("POST /api/admin/backups/drill", a.admin(a.handleAdminBackupDrill))
	a.mux.HandleFunc("POST /api/admin/uploads/cleanup", a.admin(a.handleAdminUploadCleanup))
	a.mux.HandleFunc("GET /api/admin/audit", a.admin(a.handleAdminAudit))
	a.mux.HandleFunc("POST /api/admin/eval/run", a.admin(a.handleAdminEvalRun))
	a.mux.HandleFunc("POST /api/admin/backups/run", a.admin(a.handleAdminBackupRun))
	a.mux.HandleFunc("GET /api/admin/backups/{name}", a.admin(a.handleAdminBackupDownload))
	a.mux.HandleFunc("POST /api/admin/backups/{name}/verify", a.admin(a.handleAdminBackupVerify))
	a.mux.HandleFunc("GET /api/admin/users", a.admin(a.handleAdminUsers))
	a.mux.HandleFunc("POST /api/admin/users/{id}/role", a.admin(a.handleAdminSetRole))
	a.mux.HandleFunc("POST /api/admin/users/{id}/balance", a.admin(a.handleAdminAdjustBalance))
	a.mux.HandleFunc("POST /api/admin/users/{id}/disabled", a.admin(a.handleAdminSetDisabled))
	a.mux.HandleFunc("GET /api/admin/providers", a.admin(a.handleAdminListProviders))
	a.mux.HandleFunc("POST /api/admin/providers", a.admin(a.handleAdminSaveProvider))
	a.mux.HandleFunc("DELETE /api/admin/providers/{id}", a.admin(a.handleAdminDeleteProvider))
	a.mux.HandleFunc("POST /api/admin/providers/{id}/test", a.admin(a.handleAdminTestProvider))
	a.mux.HandleFunc("GET /api/admin/prices", a.admin(a.handleAdminListPrices))
	a.mux.HandleFunc("PUT /api/admin/prices/{model}", a.admin(a.handleAdminSetPrice))
	a.mux.HandleFunc("GET /api/admin/codes", a.admin(a.handleAdminListCodes))
	a.mux.HandleFunc("POST /api/admin/codes", a.admin(a.handleAdminCreateCodes))
	a.mux.HandleFunc("POST /api/admin/codes/{code}/disable", a.admin(a.handleAdminDisableCode))
	a.mux.HandleFunc("GET /api/admin/logs", a.admin(a.handleAdminLogs))
	a.mux.HandleFunc("POST /api/admin/invite", a.admin(a.handleAdminInvite))
	a.mux.HandleFunc("POST /api/admin/otp", a.admin(a.handleAdminOTP))

	// 前端静态文件（React 构建产物）；找不到就落到 index.html 交给前端路由
	// 未注册的 /api 路径统一返回 JSON 404，避免落到静态页 catch-all 后变成 405 或 HTML。
	// 按方法注册：Go ServeMux 不允许“全方法 /api/”与“仅 GET 的静态 catch-all”交叉重叠。
	apiNotFound := func(w http.ResponseWriter, r *http.Request) { writeErr(w, 404, "接口不存在") }
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		a.mux.HandleFunc(method+" /api/", apiNotFound)
	}
	a.mux.HandleFunc("GET /{path...}", a.handleWeb)
}

// ---------- 基础工具 ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(v)
}

// ---------- 登录态：HMAC 签名 cookie ----------

const cookieName = "bs_v2"
const sessionTTL = 30 * 24 * time.Hour

func requestIsHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") || strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Origin"))), "https://")
}

func newSessionVer() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// sessionVer 是每个用户的会话版本号；退出登录时轮换，旧 cookie 立刻失效。
func (a *API) sessionVer(userID int64) string { return a.st.GetPref(userID, "sess_ver") }

func (a *API) signVer(email string, exp int64, ver string) string {
	h := hmac.New(sha256.New, []byte(a.cfg.Secret))
	fmt.Fprintf(h, "%s|%d|%s", email, exp, ver)
	return base64.RawURLEncoding.EncodeToString([]byte(email)) + "." + strconv.FormatInt(exp, 10) + "." + ver + "." + hex.EncodeToString(h.Sum(nil))
}

func (a *API) parseSession(token string) (string, string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 4 {
		return "", "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", "", false
	}
	h := hmac.New(sha256.New, []byte(a.cfg.Secret))
	fmt.Fprintf(h, "%s|%d|%s", string(raw), exp, parts[2])
	if !hmac.Equal([]byte(hex.EncodeToString(h.Sum(nil))), []byte(parts[3])) {
		return "", "", false
	}
	return string(raw), parts[2], true
}

func (a *API) setSessionCookie(w http.ResponseWriter, r *http.Request, email string) {
	u, err := a.st.GetUserByEmail(email)
	if err != nil {
		return
	}
	ver := a.sessionVer(u.ID)
	if ver == "" {
		ver = newSessionVer()
		_ = a.st.SetPref(u.ID, "sess_ver", ver)
	}
	exp := time.Now().Add(sessionTTL)
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: a.signVer(email, exp.Unix(), ver), Path: "/", HttpOnly: true,
		Secure: requestIsHTTPS(r), SameSite: http.SameSiteLaxMode, Expires: exp, MaxAge: int(sessionTTL.Seconds()),
	})
}

func (a *API) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: "", Path: "/", HttpOnly: true,
		Secure: requestIsHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(0, 0),
	})
}

// 无省略号的按字符截断，用于存储/标题等固定长度字段。
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func (a *API) sign(email string, exp int64) string {
	h := hmac.New(sha256.New, []byte(a.cfg.Secret))
	fmt.Fprintf(h, "%s|%d", email, exp)
	return base64.RawURLEncoding.EncodeToString([]byte(email)) + "." + strconv.FormatInt(exp, 10) + "." + hex.EncodeToString(h.Sum(nil))
}

func (a *API) parse(token string) (string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", false
	}
	h := hmac.New(sha256.New, []byte(a.cfg.Secret))
	fmt.Fprintf(h, "%s|%d", string(raw), exp)
	if !hmac.Equal([]byte(hex.EncodeToString(h.Sum(nil))), []byte(parts[2])) {
		return "", false
	}
	return string(raw), true
}

type authedHandler func(w http.ResponseWriter, r *http.Request, u store.User)

func (a *API) auth(next authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if tu, scope, hasToken, terr := a.authByToken(r); hasToken {
			if terr != nil {
				writeErr(w, 401, terr.Error())
				return
			}
			row, err := a.st.GetUserByID(tu.ID)
			if err != nil {
				writeErr(w, 401, "令牌对应的账号不存在")
				return
			}
			if a.st.UserDisabled(tu.ID) {
				writeErr(w, 403, "账号已被停用，请联系管理员")
				return
			}
			if a.siteMaintenance() && row.Role != "admin" {
				writeErr(w, 503, "系统维护中，请稍后再试")
				return
			}
			if !tokenScopeAllows(scope, r.Method, r.URL.Path) {
				writeErr(w, 403, "当前令牌权限不足（scope="+scope+"）：这个操作需要更高权限的令牌")
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), tokenScopeCtxKey{}, scope))
			next(w, r, row.User)
			return
		}
		c, err := r.Cookie(cookieName)
		if err != nil {
			writeErr(w, 401, "未登录")
			return
		}
		email, ver, ok := a.parseSession(c.Value)
		if !ok {
			writeErr(w, 401, "登录已过期")
			return
		}
		row, err := a.st.GetUserByEmail(email)
		if err != nil {
			writeErr(w, 401, "登录已失效，请重新登录")
			return
		}
		if saved := a.sessionVer(row.ID); saved != "" && ver != saved {
			writeErr(w, 401, "登录已失效，请重新登录")
			return
		}
		u := row.User
		if a.st.UserDisabled(u.ID) {
			writeErr(w, 403, "账号已被停用，请联系管理员")
			return
		}
		if a.siteMaintenance() {
			if row, e := a.st.GetUserByID(u.ID); e != nil || row.Role != "admin" {
				writeErr(w, 503, "系统维护中，请稍后再试")
				return
			}
		}
		next(w, r, u)
	}
}

// ---------- 访客模式 ----------

func isGuestEmail(email string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(email)), "@guest.local")
}

func newGuestEmail() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return "guest_" + hex.EncodeToString(b) + "@guest.local"
}

// loginOnly 用于「完整功能 / 深度使用」：普通聊天、协作和自定义模型不需要登录，访问这些接口才要求真实账号。
func (a *API) loginOnly(next authedHandler) http.HandlerFunc {
	return a.auth(func(w http.ResponseWriter, r *http.Request, u store.User) {
		if isGuestEmail(u.Email) {
			writeJSON(w, 403, map[string]any{
				"error":          "登录后可使用这个功能；直接聊天、协作和自定义模型无需登录",
				"login_required": true,
			})
			return
		}
		next(w, r, u)
	})
}

// guestBootstrap 在没有有效登录态时自动创建一个访客账号并签发会话 cookie，
// 让访客也能拥有自己的历史对话、笔记、文件和自定义模型。
func (a *API) guestBootstrap(w http.ResponseWriter, r *http.Request) {
	if a.siteMaintenance() {
		writeJSON(w, 200, map[string]any{"user": nil, "maintenance": true})
		return
	}
	if !limiter.allow("guest-ip:"+clientIP(r), 40, time.Hour) {
		writeJSON(w, 429, map[string]any{"error": "临时访客创建太频繁，请稍后再试或登录使用"})
		return
	}
	u, err := a.st.UpsertUser(newGuestEmail())
	if err != nil {
		writeErr(w, 500, "访客会话创建失败")
		return
	}
	a.setSessionCookie(w, r, u.Email)
	writeJSON(w, 200, a.mePayload(u))
}

// ---------- 认证 ----------

func (a *API) handleSendCode(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if !strings.Contains(email, "@") || len(email) < 5 {
		writeErr(w, 400, "邮箱格式不对")
		return
	}
	if isGuestEmail(email) {
		writeErr(w, 400, "访客账号不支持邮箱登录，请使用真实邮箱登录或注册")
		return
	}
	if !limiter.allow("send-ip:"+clientIP(r), 15, time.Hour) {
		rateLimited(w, "该网络发送验证码太频繁，请稍后再试")
		return
	}
	if !limiter.allow("send-em:"+email, 5, time.Hour) {
		rateLimited(w, "该邮箱发送验证码太频繁，请稍后再试")
		return
	}
	if row, err := a.st.GetUserByEmail(email); err == nil {
		if a.st.UserDisabled(row.ID) {
			writeErr(w, 403, "账号已被停用，请联系管理员")
			return
		}
	} else if !a.registrationOpen() {
		writeErr(w, 403, "当前暂未开放新用户注册，请联系管理员")
		return
	}
	code, err := gen6()
	if err != nil {
		writeErr(w, 500, "验证码生成失败，请稍后再试")
		return
	}
	if err := a.st.SaveCode(email, code, time.Now().Add(10*time.Minute).Unix()); err != nil {
		writeErr(w, 500, "验证码保存失败")
		return
	}
	resp := map[string]any{"ok": true}
	if a.mailReady() {
		// 真发邮件；验证码不进日志、不进浏览器
		if err := a.sendMail(email, "Badseed 登录验证码", fmt.Sprintf("你的 Badseed 登录验证码是：%s\n\n10 分钟内有效。如果不是你本人操作，忽略这封邮件即可。", code)); err != nil {
			log.Printf("[auth] smtp send to %s failed: %v", email, err)
			writeErr(w, 502, "验证码邮件发送失败，请稍后再试或联系管理员")
			return
		}
		resp["message"] = "验证码已发送到邮箱，请查收（注意垃圾箱）"
	} else {
		// 没配邮件服务：验证码写服务器日志；只有显式开了回显才给浏览器
		log.Printf("[auth] code for %s = %s", email, code)
		if a.cfg.Dev && a.cfg.DevEcho {
			resp["dev_code"] = code
		} else {
			resp["message"] = "验证码已生成，请联系管理员获取（当前未接邮件服务）"
		}
	}
	writeJSON(w, 200, resp)
}

func (a *API) handleVerify(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Code string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if !limiter.allow("verify-ip:"+clientIP(r), 30, time.Minute) {
		rateLimited(w, "验证太频繁，请稍后再试")
		return
	}
	if !limiter.allow("verify-em:"+email, 10, time.Minute) {
		rateLimited(w, "验证太频繁，请稍后再试")
		return
	}
	if err := a.st.ConsumeCode(email, strings.TrimSpace(in.Code)); err != nil {
		writeErr(w, 400, "验证码不对或已过期")
		return
	}
	u, err := a.st.UpsertUser(email)
	if err != nil {
		writeErr(w, 500, "用户创建失败")
		return
	}
	if a.st.UserDisabled(u.ID) {
		writeErr(w, 403, "账号已被停用，请联系管理员")
		return
	}
	if a.adminTOTPEnabled(u.ID) {
		ticket := a.sign(u.Email+"|totp", time.Now().Add(5*time.Minute).Unix())
		writeJSON(w, 200, map[string]any{"need_totp": true, "ticket": ticket})
		return
	}
	a.setSessionCookie(w, r, u.Email)
	writeJSON(w, 200, map[string]any{"user": u})
}

func (a *API) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		if email, _, ok := a.parseSession(c.Value); ok {
			if row, e := a.st.GetUserByEmail(email); e == nil {
				_ = a.st.SetPref(row.ID, "sess_ver", newSessionVer())
			}
		}
	}
	a.clearSessionCookie(w, r)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleMagicLogin 一次性登录链接：/auth/magic?t=<token>，由管理员在服务器上用 CLI 生成。
func (a *API) handleMagicLogin(w http.ResponseWriter, r *http.Request) {
	email, err := a.st.ConsumeMagicToken(strings.TrimSpace(r.URL.Query().Get("t")))
	if err != nil {
		http.Error(w, "登录链接无效或已过期，请重新生成", http.StatusBadRequest)
		return
	}
	u, err := a.st.UpsertUser(email)
	if err != nil {
		http.Error(w, "用户创建失败", http.StatusInternalServerError)
		return
	}
	if a.st.UserDisabled(u.ID) {
		http.Error(w, "账号已被停用，请联系管理员", http.StatusForbidden)
		return
	}
	a.setSessionCookie(w, r, u.Email)
	http.Redirect(w, r, "/", http.StatusFound)
}

// gen6 生成 6 位数字验证码；随机源失败时返回错误，绝不回退到可预测的固定值。
func gen6() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// ---------- 用户与模型 ----------

// handleSessionInfo 匿名可访问：有有效真实账号或访客登录态就返回用户信息；
// 没有则自动创建一个访客账号并签发 cookie，前端无需登录墙直接进入应用。
func (a *API) handleSessionInfo(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		if email, ver, ok := a.parseSession(c.Value); ok {
			if row, err := a.st.GetUserByEmail(email); err == nil {
				if saved := a.sessionVer(row.ID); saved == "" || ver == saved {
					if a.st.UserDisabled(row.User.ID) {
						writeJSON(w, 200, map[string]any{"user": nil, "disabled": true})
						return
					}
					if a.siteMaintenance() && row.Role != "admin" {
						writeJSON(w, 200, map[string]any{"user": nil, "maintenance": true})
						return
					}
					writeJSON(w, 200, a.mePayload(row.User))
					return
				}
			}
		}
	}
	// 没有登录态、会话过期或账号已不存在：自动进入访客模式（已有有效登录态的用户不会走到这里）
	a.guestBootstrap(w, r)
}

func (a *API) mePayload(u store.User) map[string]any {
	used, _ := a.st.UsageToday(u.ID)
	row, _ := a.st.GetUserByID(u.ID)
	return map[string]any{
		"user":           u,
		"role":           row.Role,
		"is_admin":       row.Role == "admin",
		"balance_micro":  row.BalanceMicro,
		"balance_yuan":   float64(row.BalanceMicro) / 1_000_000,
		"free_daily":     a.cfg.FreeDaily,
		"used_today":     used,
		"free_remaining": max(0, a.cfg.FreeDaily-used),
		"models_count":   len(a.cfg.Models),
		"is_guest":       isGuestEmail(u.Email),
		"has_password":   a.st.HasPassword(u.ID),
	}
}

func (a *API) handleMe(w http.ResponseWriter, r *http.Request, u store.User) {
	writeJSON(w, 200, a.mePayload(u))
}

func (a *API) handleModels(w http.ResponseWriter, r *http.Request, u store.User) {
	type mv struct {
		config.Model
		PricePerK         float64                `json:"price_per_k"`
		Mine              bool                   `json:"mine,omitempty"`
		Available         bool                   `json:"available"`
		UnavailableReason string                 `json:"unavailable_reason,omitempty"`
		Capabilities      modelcaps.Capabilities `json:"capabilities"`
		Source            modelSource            `json:"source"`
	}
	out := make([]mv, 0, len(a.cfg.Models))
	for _, m := range a.cfg.Models {
		price := float64(a.st.GetPrice(m.ID)) / 1_000_000
		ok, reason := a.modelAvailable(m.ID)
		ps, _ := a.st.ProvidersForModel(m.ID)
		if len(ps) == 0 && a.cfg.UpstreamBase != "" {
			ps = []store.Provider{{Name: "默认通道"}}
		}
		out = append(out, mv{Model: m, PricePerK: price, Available: ok, UnavailableReason: reason,
			Capabilities: modelcaps.For(m.ID, m.Name, m.Upstream, m.Vision, m.Context),
			Source:       platformModelSource(ps)})
	}
	ums, _ := a.st.ListUserModels(u.ID)
	for _, um := range ums {
		out = append(out, mv{
			Model:        config.Model{ID: um.ID, Name: um.Name, Context: um.Context, Vision: um.Vision, PricePerK: 0, Upstream: um.Model},
			PricePerK:    0,
			Mine:         true,
			Available:    true,
			Capabilities: modelcaps.For(um.ID, um.Name, um.Model, um.Vision, um.Context),
			Source:       ownModelSource(um),
		})
	}
	writeJSON(w, 200, map[string]any{"models": out, "auto": a.modelsAutoInfo(u, ums)})
}

// ---------- 会话 ----------

func (a *API) handleListSessions(w http.ResponseWriter, r *http.Request, u store.User) {
	qs := r.URL.Query()
	q := qs.Get("q")
	tag := qs.Get("tag")
	archived := qs.Get("archived")
	list, err := a.st.ListSessionsFiltered(u.ID, q, tag, archived, 50)
	if err != nil {
		writeErr(w, 500, "会话读取失败")
		return
	}
	writeJSON(w, 200, map[string]any{"sessions": list})
}

func (a *API) handleCreateSession(w http.ResponseWriter, r *http.Request, u store.User) {
	modelID := ""
	if len(a.cfg.Models) > 0 {
		modelID = a.cfg.Models[0].ID
	} else if all := a.autoModelList(); len(all) > 0 {
		modelID = all[0].ID
	}
	sess, err := a.st.CreateSession(u.ID, modelID)
	if err != nil {
		writeErr(w, 500, "会话创建失败")
		return
	}
	writeJSON(w, 200, map[string]any{"session": sess})
}

func (a *API) handleGetSession(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	msgs, err := a.st.ListMessages(u.ID, id)
	if err != nil {
		writeErr(w, 404, "会话不存在")
		return
	}
	sess, _ := a.st.GetSession(u.ID, id)
	writeJSON(w, 200, map[string]any{"session": sess, "messages": msgs})
}

func (a *API) handlePatchSession(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	var in struct {
		Title     string  `json:"title"`
		ModelID   string  `json:"model_id"`
		Pinned    *bool   `json:"pinned"`
		Archived  *bool   `json:"archived"`
		Tags      *string `json:"tags"`
		ProjectID *string `json:"project_id"`
	}
	_ = readJSON(r, &in)
	if in.Title != "" {
		_ = a.st.RenameSession(u.ID, id, in.Title)
	}
	if in.ModelID != "" {
		if _, ok := a.modelByID(in.ModelID); !ok {
			writeErr(w, 400, "未知模型")
			return
		}
		_ = a.st.SetSessionModel(u.ID, id, in.ModelID)
	}
	if in.Pinned != nil {
		_ = a.st.SetSessionPinned(u.ID, id, *in.Pinned)
	}
	if in.Archived != nil {
		_ = a.st.SetSessionArchived(u.ID, id, *in.Archived)
	}
	if in.Tags != nil {
		_ = a.st.SetSessionTags(u.ID, id, *in.Tags)
	}
	if in.ProjectID != nil {
		if err := a.st.SetSessionProject(u.ID, id, strings.TrimSpace(*in.ProjectID)); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	sess, err := a.st.GetSession(u.ID, id)
	if err != nil {
		writeErr(w, 404, "会话不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"session": sess})
}

func (a *API) handleDeleteSession(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := a.st.DeleteSession(u.ID, r.PathValue("id")); err != nil {
		writeErr(w, 500, "删除失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- 记忆 ----------

func (a *API) handleGetMemory(w http.ResponseWriter, r *http.Request, u store.User) {
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	if projectID != "" {
		if _, err := a.st.GetProject(u.ID, projectID); err != nil {
			writeErr(w, 404, "项目不存在")
			return
		}
	}
	active, _ := a.st.ListMemoriesByScope(u.ID, projectID, "active")
	archived, _ := a.st.ListMemoriesByScope(u.ID, projectID, "archived")
	trash, _ := a.st.ListMemoriesByScope(u.ID, projectID, "trash")
	for i := range active {
		active[i] = a.enrichMemoryFile(u.ID, active[i])
	}
	for i := range archived {
		archived[i] = a.enrichMemoryFile(u.ID, archived[i])
	}
	for i := range trash {
		trash[i] = a.enrichMemoryFile(u.ID, trash[i])
	}
	doc, _ := a.st.GetMemoryDoc(u.ID)
	cands, _ := a.st.ListMemoryCandidatesByScope(u.ID, projectID)
	dups := a.st.MemoryDuplicateGroups(u.ID, projectID)
	mode := a.st.GetPref(u.ID, "mem_confirm")
	if mode == "" {
		mode = "0"
	}
	writeJSON(w, 200, map[string]any{
		"doc": doc, "items": active, "active": active, "archived": archived, "trash": trash,
		"candidates": cands, "duplicates": dups, "confirm": mode == "1", "mode": mode,
		"privacy": a.st.PrivacyMode(u.ID), "project_id": projectID,
	})
}

func (a *API) handlePutMemory(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct{ Doc string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.SaveMemoryDoc(u.ID, in.Doc); err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleAddMemoryItem(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Kind            string   `json:"kind"`
		Text            string   `json:"text"`
		ProjectID       string   `json:"project_id"`
		Confidence      *float64 `json:"confidence"`
		SourceSessionID string   `json:"source_session_id"`
		SourceMessageID int64    `json:"source_message_id"`
		SourceLabel     string   `json:"source_label"`
		SourceFileID    string   `json:"source_file_id"`
	}
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
		writeErr(w, 400, "内容不能为空")
		return
	}
	if len([]rune(in.Text)) > 1000 {
		writeErr(w, 400, "单条记忆不能超过 1000 字")
		return
	}
	in.ProjectID = strings.TrimSpace(in.ProjectID)
	if in.ProjectID != "" {
		if _, err := a.st.GetProject(u.ID, in.ProjectID); err != nil {
			writeErr(w, 400, "项目不存在")
			return
		}
	}
	conf := 1.0
	if in.Confidence != nil {
		conf = *in.Confidence
	}
	m, err := a.st.AddMemoryMeta(u.ID, store.MemoryInput{
		Kind: in.Kind, Text: strings.TrimSpace(in.Text), Source: "manual", ProjectID: in.ProjectID, Confidence: conf,
		SourceSessionID: in.SourceSessionID, SourceMessageID: in.SourceMessageID, SourceLabel: in.SourceLabel, SourceFileID: in.SourceFileID,
	})
	if err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"item": a.enrichMemoryFile(u.ID, m)})
}

func (a *API) handleDeleteMemoryItem(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if id <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.DeleteMemory(u.ID, id); err != nil {
		writeErr(w, 404, "记忆不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "trashed": true})
}

func (a *API) handleBranchSession(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	var in struct {
		MessageID int64 `json:"message_id"`
	}
	_ = readJSON(r, &in)
	sess, err := a.st.BranchSession(u.ID, id, in.MessageID)
	if err != nil {
		writeErr(w, 404, "会话不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"session": sess})
}

func (a *API) handleSearchMessages(w http.ResponseWriter, r *http.Request, u store.User) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, 200, map[string]any{"items": []any{}})
		return
	}
	items, err := a.st.SearchMessages(u.ID, q, 30)
	if err != nil {
		writeErr(w, 500, "搜索失败")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

// handleRewindSession 把会话回退到某条用户消息之前（连同该条一起删掉），配合「编辑并重发」。
func (a *API) handleRewindSession(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	if _, err := a.st.GetSession(u.ID, id); err != nil {
		writeErr(w, 404, "会话不存在")
		return
	}
	var in struct {
		MessageID int64 `json:"message_id"`
	}
	if err := readJSON(r, &in); err != nil || in.MessageID <= 0 {
		writeErr(w, 400, "参数错误")
		return
	}
	if err := a.st.TruncateMessages(id, in.MessageID); err != nil {
		writeErr(w, 500, "回退失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
