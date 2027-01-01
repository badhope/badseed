package store

import (
	"database/sql"
	"errors"
	"time"
)

// ObservabilityMinute 是按分钟聚合的可观测性趋势行，供管理后台折线与长期排查使用。
type ObservabilityMinute struct {
	Bucket          int64 `json:"bucket"`
	HTTPTotal       int64 `json:"http_total"`
	HTTPErrors      int64 `json:"http_errors"`
	HTTPLatencyMs   int64 `json:"http_latency_ms"`
	SSEMax          int64 `json:"sse_max"`
	TasksOK         int64 `json:"tasks_ok"`
	TasksError      int64 `json:"tasks_error"`
	TaskDurationMs  int64 `json:"task_duration_ms"`
	ModelOK         int64 `json:"model_ok"`
	ModelError      int64 `json:"model_error"`
	ModelDurationMs int64 `json:"model_duration_ms"`
	ToolOK          int64 `json:"tool_ok"`
	ToolError       int64 `json:"tool_error"`
	ToolDurationMs  int64 `json:"tool_duration_ms"`
	UpdatedAt       int64 `json:"updated_at"`
}

// AlertEvent 是健康探测/备份检查等触发的告警历史。
type AlertEvent struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Target    string `json:"target"`
	Status    string `json:"status"`
	Message   string `json:"message"`
	CreatedAt int64  `json:"created_at"`
}

func (s *Store) ensureObservabilitySchema() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS observability_minutes(
  bucket INTEGER PRIMARY KEY,
  http_total INTEGER NOT NULL DEFAULT 0, http_errors INTEGER NOT NULL DEFAULT 0,
  http_latency_ms INTEGER NOT NULL DEFAULT 0, sse_max INTEGER NOT NULL DEFAULT 0,
  tasks_ok INTEGER NOT NULL DEFAULT 0, tasks_error INTEGER NOT NULL DEFAULT 0, task_duration_ms INTEGER NOT NULL DEFAULT 0,
  model_ok INTEGER NOT NULL DEFAULT 0, model_error INTEGER NOT NULL DEFAULT 0, model_duration_ms INTEGER NOT NULL DEFAULT 0,
  tool_ok INTEGER NOT NULL DEFAULT 0, tool_error INTEGER NOT NULL DEFAULT 0, tool_duration_ms INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS alert_events(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  kind TEXT NOT NULL DEFAULT '', target TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_alert_events_created ON alert_events(created_at DESC);
`)
	return err
}

// AddObservabilityMinute 将本分钟增量合并进趋势表。
func (s *Store) AddObservabilityMinute(bucket int64, m ObservabilityMinute) error {
	if bucket <= 0 {
		bucket = time.Now().Unix() / 60 * 60
	}
	_, err := s.db.Exec(`INSERT INTO observability_minutes(
bucket, http_total, http_errors, http_latency_ms, sse_max,
tasks_ok, tasks_error, task_duration_ms, model_ok, model_error, model_duration_ms,
tool_ok, tool_error, tool_duration_ms, updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(bucket) DO UPDATE SET
  http_total=http_total+excluded.http_total, http_errors=http_errors+excluded.http_errors,
  http_latency_ms=http_latency_ms+excluded.http_latency_ms,
  sse_max=MAX(sse_max, excluded.sse_max),
  tasks_ok=tasks_ok+excluded.tasks_ok, tasks_error=tasks_error+excluded.tasks_error,
  task_duration_ms=task_duration_ms+excluded.task_duration_ms,
  model_ok=model_ok+excluded.model_ok, model_error=model_error+excluded.model_error,
  model_duration_ms=model_duration_ms+excluded.model_duration_ms,
  tool_ok=tool_ok+excluded.tool_ok, tool_error=tool_error+excluded.tool_error,
  tool_duration_ms=tool_duration_ms+excluded.tool_duration_ms,
  updated_at=excluded.updated_at`,
		bucket, m.HTTPTotal, m.HTTPErrors, m.HTTPLatencyMs, m.SSEMax,
		m.TasksOK, m.TasksError, m.TaskDurationMs, m.ModelOK, m.ModelError, m.ModelDurationMs,
		m.ToolOK, m.ToolError, m.ToolDurationMs, time.Now().Unix())
	return err
}

// ListObservabilityMinutes 返回 sinceBucket 起（含）按时间升序的趋势行。
func (s *Store) ListObservabilityMinutes(sinceBucket int64, limit int) ([]ObservabilityMinute, error) {
	if limit <= 0 || limit > 2880 {
		limit = 1440
	}
	rows, err := s.db.Query(`SELECT bucket, http_total, http_errors, http_latency_ms, sse_max,
  tasks_ok, tasks_error, task_duration_ms, model_ok, model_error, model_duration_ms,
  tool_ok, tool_error, tool_duration_ms, updated_at
FROM observability_minutes WHERE bucket>=? ORDER BY bucket ASC LIMIT ?`, sinceBucket, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ObservabilityMinute{}
	for rows.Next() {
		var m ObservabilityMinute
		if err := rows.Scan(&m.Bucket, &m.HTTPTotal, &m.HTTPErrors, &m.HTTPLatencyMs, &m.SSEMax,
			&m.TasksOK, &m.TasksError, &m.TaskDurationMs, &m.ModelOK, &m.ModelError, &m.ModelDurationMs,
			&m.ToolOK, &m.ToolError, &m.ToolDurationMs, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// PruneObservability 清理超过保留天数的趋势与告警记录。
func (s *Store) PruneObservability(keepDays int) error {
	if keepDays <= 0 {
		keepDays = 7
	}
	cut := time.Now().Add(-time.Duration(keepDays) * 24 * time.Hour).Unix()
	if _, err := s.db.Exec(`DELETE FROM observability_minutes WHERE bucket < ?`, cut); err != nil {
		return err
	}
	_, _ = s.db.Exec(`DELETE FROM alert_events WHERE created_at < ?`, cut)
	return nil
}

// AddAlertEvent 记录一条探测/备份告警。
func (s *Store) AddAlertEvent(kind, target, status, message string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO alert_events(kind, target, status, message, created_at) VALUES(?,?,?,?,?)`,
		kind, target, status, message, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// LatestAlertEvent 返回指定 kind/target 最新一条告警事件；用于服务重启后核对未关闭的历史告警。
func (s *Store) LatestAlertEvent(kind, target string) (AlertEvent, bool, error) {
	var e AlertEvent
	err := s.db.QueryRow(`SELECT id, kind, target, status, message, created_at FROM alert_events WHERE kind=? AND target=? ORDER BY id DESC LIMIT 1`, kind, target).
		Scan(&e.ID, &e.Kind, &e.Target, &e.Status, &e.Message, &e.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AlertEvent{}, false, nil
	}
	if err != nil {
		return AlertEvent{}, false, err
	}
	return e, true, nil
}

// ListAlertEvents 返回最近告警记录（最新在前）。
func (s *Store) ListAlertEvents(limit int) ([]AlertEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT id, kind, target, status, message, created_at FROM alert_events ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AlertEvent{}
	for rows.Next() {
		var e AlertEvent
		if err := rows.Scan(&e.ID, &e.Kind, &e.Target, &e.Status, &e.Message, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SetAgentTaskTrace 记录创建任务时的 trace id，便于后台按 trace 定位失败/慢任务。
func (s *Store) SetAgentTaskTrace(taskID, traceID string) error {
	_, err := s.db.Exec(`UPDATE agent_tasks SET trace_id=? WHERE id=?`, traceID, taskID)
	return err
}

// GetAgentTaskTrace 返回任务关联的 trace id。
func (s *Store) GetAgentTaskTrace(taskID string) string {
	var tid string
	_ = s.db.QueryRow(`SELECT trace_id FROM agent_tasks WHERE id=?`, taskID).Scan(&tid)
	return tid
}

// AdminUserForAlerts 返回首个未禁用的管理员账号，用于健康/备份告警通知与邮件。
func (s *Store) AdminUserForAlerts() (UserRow, error) {
	var u UserRow
	err := s.db.QueryRow(`SELECT id, email, tier, role, balance_micro, created_at FROM users WHERE role='admin' AND COALESCE(disabled,0)=0 ORDER BY id ASC LIMIT 1`).
		Scan(&u.ID, &u.Email, &u.Tier, &u.Role, &u.BalanceMicro, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, errors.New("no admin")
	}
	return u, err
}

// AdminUserByEmail 按邮箱查找管理员账号（用于 BS_ALERT_EMAIL 指定告警接收人）。
func (s *Store) AdminUserByEmail(email string) (UserRow, error) {
	u, err := s.GetUserByEmail(email)
	if err != nil {
		return u, err
	}
	if u.Role != "admin" {
		return u, errors.New("not admin")
	}
	return u, nil
}
