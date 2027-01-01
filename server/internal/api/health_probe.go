package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"badseed.local/internal/observability"
	"badseed.local/internal/store"
)

type probeResult struct {
	Target       string `json:"target"`
	Kind         string `json:"kind"` // health | backup
	OK           bool   `json:"ok"`
	Message      string `json:"message"`
	CheckedAt    int64  `json:"checked_at"`
	LatencyMs    int64  `json:"latency_ms,omitempty"`
	HTTPStatus   int    `json:"http_status,omitempty"`
	Version      string `json:"version,omitempty"`
	BackupName   string `json:"backup_name,omitempty"`
	BackupAgeSec int64  `json:"backup_age_sec,omitempty"`
	Verified     bool   `json:"verified,omitempty"`
}

func (a *API) probeHTTPClient() *http.Client {
	if a.probeHTTP != nil {
		return a.probeHTTP
	}
	return &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("重定向次数过多")
			}
			return nil
		},
	}
}

func healthURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("地址格式不正确")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("仅支持 http/https")
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/api/health"
	}
	return u.String(), nil
}

func (a *API) probeHealthURL(ctx context.Context, target string) probeResult {
	res := probeResult{Target: observability.RedactText(target), Kind: "health", CheckedAt: time.Now().Unix()}
	start := time.Now()
	hu, err := healthURL(target)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hu, nil)
	if err != nil {
		res.Message = observability.RedactText(err.Error())
		return res
	}
	resp, err := a.probeHTTPClient().Do(req)
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.Message = "探测请求失败：" + observability.RedactText(err.Error())
		return res
	}
	defer resp.Body.Close()
	res.HTTPStatus = resp.StatusCode
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		res.Message = fmt.Sprintf("健康入口返回 HTTP %d", resp.StatusCode)
		return res
	}
	var payload struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		res.Message = "健康入口返回非 JSON 内容"
		return res
	}
	res.Version = payload.Version
	if !payload.OK {
		res.Message = "健康入口返回 ok=false"
		return res
	}
	res.OK = true
	res.Message = "健康入口正常"
	if payload.Version != "" {
		res.Message = "健康入口正常（版本 " + payload.Version + "）"
	}
	return res
}

func (a *API) probeBackup(ctx context.Context) probeResult {
	res := probeResult{Target: "backups", Kind: "backup", CheckedAt: time.Now().Unix()}
	if err := ctx.Err(); err != nil {
		res.Message = "探测超时"
		return res
	}
	list, err := store.ListBackups(a.backupDir())
	if err != nil {
		res.Message = "读取备份目录失败：" + err.Error()
		return res
	}
	if len(list) == 0 {
		res.Message = "还没有任何备份文件"
		return res
	}
	sort.Slice(list, func(i, j int) bool { return list[i].At > list[j].At })
	latest := list[0]
	maxAge := a.cfg.BackupMaxAgeHours
	if maxAge <= 0 {
		maxAge = 30
	}
	age := time.Now().Unix() - latest.At
	res.BackupName = latest.Name
	res.BackupAgeSec = age
	if latest.At <= 0 {
		res.Message = "最新备份时间戳无效"
		return res
	}
	if age > int64(maxAge)*3600 {
		res.Message = fmt.Sprintf("最新备份 %s 已过期（%.1f 小时前，阈值 %d 小时）", latest.Name, float64(age)/3600, maxAge)
		return res
	}
	vres, verr := store.VerifyBackupFile(a.backupDir() + "/" + latest.Name)
	if verr != nil {
		res.Message = "最新备份可恢复校验失败：" + verr.Error()
		return res
	}
	res.Verified = true
	res.OK = true
	res.Message = fmt.Sprintf("最新备份 %s 可用（%d 小时前，校验通过：%d 张表）", latest.Name, age/3600, vres.Tables)
	return res
}

func (a *API) alertRecipient() (store.UserRow, bool) {
	if strings.TrimSpace(a.cfg.AlertEmail) != "" {
		if u, err := a.st.AdminUserByEmail(a.cfg.AlertEmail); err == nil {
			return u, true
		}
	}
	if u, err := a.st.AdminUserForAlerts(); err == nil {
		return u, true
	}
	return store.UserRow{}, false
}

// runObservabilityProbes 执行外部健康入口与备份检查，并在状态变化/持续失败时通过既有通知渠道告警。
func (a *API) runObservabilityProbes(ctx context.Context) []probeResult {
	a.probeMu.Lock()
	if a.probeRunning {
		snap := a.probeSnapshotLocked()
		a.probeMu.Unlock()
		return snap
	}
	a.probeRunning = true
	if a.probeResults == nil {
		a.probeResults = map[string]probeResult{}
	}
	if a.alertLast == nil {
		a.alertLast = map[string]time.Time{}
	}
	prev := make(map[string]probeResult, len(a.probeResults))
	for k, v := range a.probeResults {
		prev[k] = v
	}
	a.probeMu.Unlock()
	defer func() {
		a.probeMu.Lock()
		a.probeRunning = false
		a.probeMu.Unlock()
	}()

	results := make([]probeResult, 0, len(a.cfg.AlertProbeURLs)+1)
	for _, target := range a.cfg.AlertProbeURLs {
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		res := a.probeHealthURL(pctx, target)
		cancel()
		results = append(results, res)
	}
	// 备份探测带独立超时，避免校验大文件无限占用探测循环。
	bctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	results = append(results, a.probeBackup(bctx))
	cancel()

	obs := a.obsRuntime()
	now := time.Now()
	cooldown := a.cfg.AlertCooldown
	if cooldown <= 0 {
		cooldown = 30 * time.Minute
	}
	recipient, hasRecipient := a.alertRecipient()
	for _, res := range results {
		// 探测结果写入指标（备份探测用时间戳 gauge，不增加“备份成功次数”）。
		if res.Kind == "backup" {
			if res.OK {
				obs.SetBackupLastSuccess(now.Unix() - res.BackupAgeSec)
			} else {
				obs.RecordProbe("backup", false)
			}
			obs.RecordProbe("backup", res.OK)
		} else {
			obs.RecordProbe(res.Target, res.OK)
		}

		a.probeMu.Lock()
		old, hadOld := prev[res.Target]
		a.probeResults[res.Target] = res
		if res.OK {
			a.probeLastRunAt = now.Unix()
			// 从异常恢复：发一次恢复通知并清空告警冷却。
			recovered := hadOld && !old.OK
			// 服务重启后内存态 probeResults 为空，若数据库里最后一条告警仍是 firing/still_failing，
			// 第一次健康探测也应补发 resolved，避免告警面板永远停在未恢复状态。
			if !hadOld {
				if latest, ok, err := a.st.LatestAlertEvent(res.Kind, res.Target); err == nil && ok && (latest.Status == "firing" || latest.Status == "still_failing") {
					recovered = true
				}
			}
			if recovered {
				delete(a.alertLast, res.Target)
			}
			a.probeMu.Unlock()
			if recovered {
				a.recordAlert(res.Kind, res.Target, "resolved", res.Message)
				if hasRecipient {
					a.notifyUserTo(recipient.ID, fmt.Sprintf("Badseed 告警恢复：%s 已恢复正常（%s）", res.Target, res.Message), "/admin", false)
				}
			}
			continue
		}
		// 失败状态：首次失败或状态从正常转为失败时立即告警；持续失败按冷却时间重复提醒。
		transition := !hadOld || old.OK
		last := a.alertLast[res.Target]
		shouldAlert := transition || last.IsZero() || now.Sub(last) >= cooldown
		if shouldAlert {
			a.alertLast[res.Target] = now
		}
		a.probeMu.Unlock()
		if !shouldAlert {
			continue
		}
		status := "firing"
		if !transition {
			status = "still_failing"
		}
		a.recordAlert(res.Kind, res.Target, status, res.Message)
		if hasRecipient {
			title := "Badseed 健康告警：" + res.Target + " 异常"
			if res.Kind == "backup" {
				title = "Badseed 告警：备份状态异常"
			}
			a.notifyUserTo(recipient.ID, title+"——"+res.Message, "/admin", true)
		}
	}
	a.probeMu.Lock()
	a.probeLastRunAt = now.Unix()
	a.probeMu.Unlock()
	return results
}

func (a *API) recordAlert(kind, target, status, message string) {
	id, err := a.st.AddAlertEvent(kind, target, status, message)
	if err != nil {
		slog.Error("alert_record_failed", "err", err.Error())
		return
	}
	attrs := []any{"alert_id", id, "kind", kind, "target", target, "status", status, "message", message}
	if status == "resolved" {
		slog.Info("alert_resolved", attrs...)
	} else {
		slog.Warn("alert_firing", attrs...)
	}
}

func (a *API) probeSnapshotLocked() []probeResult {
	out := make([]probeResult, 0, len(a.probeResults))
	for _, r := range a.probeResults {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Target < out[j].Target
	})
	return out
}

func (a *API) probeSnapshot() map[string]any {
	a.probeMu.Lock()
	defer a.probeMu.Unlock()
	return map[string]any{
		"targets":              a.cfg.AlertProbeURLs,
		"results":              a.probeSnapshotLocked(),
		"last_run_at":          a.probeLastRunAt,
		"running":              a.probeRunning,
		"interval_sec":         int(a.cfg.AlertProbeInterval.Seconds()),
		"backup_max_age_hours": a.cfg.BackupMaxAgeHours,
	}
}
