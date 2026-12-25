package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Workflow 是轻量工作流：步骤可以按依赖组成 DAG 并行执行，每一步复用工作区智能体任务，
// 支持人工确认、条件分支、失败重试、超时与每天/工作日/每周定时触发。
type Workflow struct {
	ID          int64  `json:"id"`
	UserID      int64  `json:"-"`
	Name        string `json:"name"`
	Description string `json:"description"`
	StepsJSON   string `json:"-"`
	Schedule    string `json:"schedule"` // none | daily | weekday | weekly
	Hour        int    `json:"hour"`
	Minute      int    `json:"minute"`
	NextAt      int64  `json:"next_at"`
	Enabled     bool   `json:"enabled"`
	InputSchema string `json:"input_schema,omitempty"`
	MaxParallel int    `json:"max_parallel"`
	Timezone    string `json:"timezone"`
	// TriggerWatchIDs is a JSON array of watch IDs that trigger this workflow on RSS/page changes.
	TriggerWatchIDs   string `json:"-"`
	TriggerOnTaskDone bool   `json:"trigger_on_task_done"`
	WebhookEnabled    bool   `json:"webhook_enabled"`
	WebhookToken      string `json:"webhook_token,omitempty"`
	WebhookSecret     string `json:"webhook_secret,omitempty"`
	CreatedAt         int64  `json:"created_at"`
	UpdatedAt         int64  `json:"updated_at"`
}

// WorkflowRun 是一次工作流执行；StepsJSON 保存每一步的状态、结果与任务 ID。
type WorkflowRun struct {
	ID            int64  `json:"id"`
	WorkflowID    int64  `json:"workflow_id"`
	UserID        int64  `json:"-"`
	Status        string `json:"status"` // queued | running | waiting | done | error | cancelled
	Input         string `json:"input"`
	CurrentStep   int    `json:"current_step"`
	WaitingStep   int    `json:"waiting_step"` // -1 表示没有待确认步骤
	StepsJSON     string `json:"-"`
	SessionID     string `json:"session_id"`
	Error         string `json:"error"`
	CreatedAt     int64  `json:"created_at"`
	StartedAt     int64  `json:"started_at"`
	FinishedAt    int64  `json:"finished_at"`
	TriggerSource string `json:"trigger_source"`
	TriggerLabel  string `json:"trigger_label,omitempty"`
	WorkflowName  string `json:"workflow_name,omitempty"`
}

func (s *Store) migrateWorkflows() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS workflows(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
  steps TEXT NOT NULL, schedule TEXT NOT NULL DEFAULT 'none', hour INTEGER NOT NULL DEFAULT 8, minute INTEGER NOT NULL DEFAULT 0,
  next_at INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
  input_schema TEXT NOT NULL DEFAULT '', max_parallel INTEGER NOT NULL DEFAULT 4,
  timezone TEXT NOT NULL DEFAULT 'Asia/Shanghai', webhook_enabled INTEGER NOT NULL DEFAULT 0,
  webhook_token TEXT NOT NULL DEFAULT '', webhook_secret TEXT NOT NULL DEFAULT '',
  trigger_watch_ids TEXT NOT NULL DEFAULT '[]', trigger_on_task_done INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_workflows_user ON workflows(user_id, id DESC);
CREATE TABLE IF NOT EXISTS workflow_runs(
  id INTEGER PRIMARY KEY AUTOINCREMENT, workflow_id INTEGER NOT NULL, user_id INTEGER NOT NULL, status TEXT NOT NULL DEFAULT 'queued',
  input TEXT NOT NULL DEFAULT '', current_step INTEGER NOT NULL DEFAULT 0, waiting_step INTEGER NOT NULL DEFAULT -1,
  steps TEXT NOT NULL DEFAULT '[]', session_id TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, started_at INTEGER NOT NULL DEFAULT 0, finished_at INTEGER NOT NULL DEFAULT 0,
  trigger_source TEXT NOT NULL DEFAULT 'manual', trigger_label TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS idx_workflow_runs_user ON workflow_runs(user_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_wf ON workflow_runs(workflow_id, id DESC);
CREATE TABLE IF NOT EXISTS workflow_trigger_events(
  id INTEGER PRIMARY KEY AUTOINCREMENT, workflow_id INTEGER NOT NULL, user_id INTEGER NOT NULL,
  source TEXT NOT NULL, dedupe_key TEXT NOT NULL, label TEXT NOT NULL DEFAULT '', payload TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'claimed', run_id INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS idx_workflow_trigger_dedupe ON workflow_trigger_events(workflow_id, source, dedupe_key);
CREATE INDEX IF NOT EXISTS idx_workflow_trigger_wf ON workflow_trigger_events(workflow_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_workflow_trigger_created ON workflow_trigger_events(created_at);`)
	if err != nil {
		return err
	}
	// 旧库平滑升级：DAG/触发配置/运行来源列按需补齐，默认值保持旧工作流行为。
	for _, q := range []string{
		`ALTER TABLE workflows ADD COLUMN input_schema TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE workflows ADD COLUMN max_parallel INTEGER NOT NULL DEFAULT 4`,
		`ALTER TABLE workflows ADD COLUMN timezone TEXT NOT NULL DEFAULT 'Asia/Shanghai'`,
		`ALTER TABLE workflows ADD COLUMN webhook_enabled INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE workflows ADD COLUMN webhook_token TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE workflows ADD COLUMN webhook_secret TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE workflows ADD COLUMN trigger_watch_ids TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE workflows ADD COLUMN trigger_on_task_done INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE workflow_runs ADD COLUMN trigger_source TEXT NOT NULL DEFAULT 'manual'`,
		`ALTER TABLE workflow_runs ADD COLUMN trigger_label TEXT NOT NULL DEFAULT ''`,
	} {
		_, _ = s.db.Exec(q)
	}
	_, _ = s.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_workflows_webhook_token ON workflows(webhook_token) WHERE webhook_token != ''`)
	return nil
}

const workflowCols = `id, user_id, name, description, steps, schedule, hour, minute, next_at, enabled, IFNULL(input_schema,''), IFNULL(max_parallel,4), IFNULL(timezone,'Asia/Shanghai'), IFNULL(webhook_enabled,0), IFNULL(webhook_token,''), IFNULL(webhook_secret,''), IFNULL(trigger_watch_ids,'[]'), IFNULL(trigger_on_task_done,0), created_at, updated_at`

func scanWorkflow(sc interface{ Scan(...any) error }) (Workflow, error) {
	var w Workflow
	var en, webhookEn, taskDone int
	err := sc.Scan(&w.ID, &w.UserID, &w.Name, &w.Description, &w.StepsJSON, &w.Schedule, &w.Hour, &w.Minute, &w.NextAt, &en, &w.InputSchema, &w.MaxParallel, &w.Timezone, &webhookEn, &w.WebhookToken, &w.WebhookSecret, &w.TriggerWatchIDs, &taskDone, &w.CreatedAt, &w.UpdatedAt)
	w.Enabled = en != 0
	w.WebhookEnabled = webhookEn != 0
	w.TriggerOnTaskDone = taskDone != 0
	if w.MaxParallel <= 0 {
		w.MaxParallel = 4
	}
	if strings.TrimSpace(w.Timezone) == "" {
		w.Timezone = "Asia/Shanghai"
	}
	if strings.TrimSpace(w.TriggerWatchIDs) == "" {
		w.TriggerWatchIDs = "[]"
	}
	return w, err
}

// WorkflowParams are the editable workflow fields persisted by Create/UpdateWorkflow.
type WorkflowParams struct {
	Name                string
	Description         string
	StepsJSON           string
	Schedule            string
	Hour                int
	Minute              int
	InputSchema         string
	MaxParallel         int
	Timezone            string
	TriggerWatchIDsJSON string
	TriggerOnTaskDone   bool
	WebhookEnabled      bool
	WebhookToken        string
	WebhookSecret       string
}

func normalizeWorkflowParams(in *WorkflowParams) {
	if in.MaxParallel <= 0 {
		in.MaxParallel = 4
	}
	if strings.TrimSpace(in.Timezone) == "" {
		in.Timezone = "Asia/Shanghai"
	}
	if strings.TrimSpace(in.TriggerWatchIDsJSON) == "" {
		in.TriggerWatchIDsJSON = "[]"
	}
}

func (s *Store) CreateWorkflow(userID int64, in WorkflowParams) (Workflow, error) {
	normalizeWorkflowParams(&in)
	now := time.Now()
	next := NextWorkflowRun(in.Schedule, in.Hour, in.Minute, in.Timezone, now)
	we, td := 0, 0
	if in.WebhookEnabled {
		we = 1
	}
	if in.TriggerOnTaskDone {
		td = 1
	}
	res, err := s.db.Exec(`INSERT INTO workflows(user_id, name, description, steps, schedule, hour, minute, next_at, enabled, input_schema, max_parallel, timezone, webhook_enabled, webhook_token, webhook_secret, trigger_watch_ids, trigger_on_task_done, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,1,?,?,?,?,?,?,?,?,?,?)`,
		userID, in.Name, in.Description, in.StepsJSON, in.Schedule, in.Hour, in.Minute, next, in.InputSchema, in.MaxParallel, in.Timezone, we, in.WebhookToken, in.WebhookSecret, in.TriggerWatchIDsJSON, td, now.Unix(), now.Unix())
	if err != nil {
		return Workflow{}, err
	}
	id, _ := res.LastInsertId()
	return Workflow{ID: id, UserID: userID, Name: in.Name, Description: in.Description, StepsJSON: in.StepsJSON, Schedule: in.Schedule, Hour: in.Hour, Minute: in.Minute, NextAt: next, Enabled: true, InputSchema: in.InputSchema, MaxParallel: in.MaxParallel, Timezone: in.Timezone, TriggerWatchIDs: in.TriggerWatchIDsJSON, TriggerOnTaskDone: in.TriggerOnTaskDone, WebhookEnabled: in.WebhookEnabled, WebhookToken: in.WebhookToken, WebhookSecret: in.WebhookSecret, CreatedAt: now.Unix(), UpdatedAt: now.Unix()}, nil
}

func (s *Store) UpdateWorkflow(userID, id int64, in WorkflowParams) error {
	normalizeWorkflowParams(&in)
	now := time.Now()
	next := NextWorkflowRun(in.Schedule, in.Hour, in.Minute, in.Timezone, now)
	we, td := 0, 0
	if in.WebhookEnabled {
		we = 1
	}
	if in.TriggerOnTaskDone {
		td = 1
	}
	res, err := s.db.Exec(`UPDATE workflows SET name=?, description=?, steps=?, schedule=?, hour=?, minute=?, next_at=?, input_schema=?, max_parallel=?, timezone=?, webhook_enabled=?, webhook_token=?, webhook_secret=?, trigger_watch_ids=?, trigger_on_task_done=?, updated_at=? WHERE id=? AND user_id=?`,
		in.Name, in.Description, in.StepsJSON, in.Schedule, in.Hour, in.Minute, next, in.InputSchema, in.MaxParallel, in.Timezone, we, in.WebhookToken, in.WebhookSecret, in.TriggerWatchIDsJSON, td, now.Unix(), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("工作流不存在")
	}
	return nil
}

func (s *Store) SetWorkflowEnabled(userID, id int64, enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	res, err := s.db.Exec(`UPDATE workflows SET enabled=?, updated_at=? WHERE id=? AND user_id=?`, v, time.Now().Unix(), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("工作流不存在")
	}
	return nil
}

func (s *Store) DeleteWorkflow(userID, id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM workflows WHERE id=? AND user_id=?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("工作流不存在")
	}
	if _, err := tx.Exec(`DELETE FROM workflow_runs WHERE workflow_id=? AND user_id=?`, id, userID); err != nil {
		return err
	}
	_, _ = tx.Exec(`DELETE FROM workflow_trigger_events WHERE workflow_id=? AND user_id=?`, id, userID)
	return tx.Commit()
}

func (s *Store) GetWorkflow(userID, id int64) (Workflow, error) {
	w, err := scanWorkflow(s.db.QueryRow(`SELECT `+workflowCols+` FROM workflows WHERE id=? AND user_id=?`, id, userID))
	if err != nil {
		return w, errors.New("工作流不存在")
	}
	return w, nil
}

func (s *Store) ListWorkflows(userID int64) ([]Workflow, error) {
	rows, err := s.db.Query(`SELECT `+workflowCols+` FROM workflows WHERE user_id=? ORDER BY id DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Workflow{}
	for rows.Next() {
		w, err := scanWorkflow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// ListDueWorkflows 返回到点的定时工作流（调度器每 15 秒扫一次）。
func (s *Store) ListDueWorkflows(now int64) ([]Workflow, error) {
	rows, err := s.db.Query(`SELECT `+workflowCols+` FROM workflows WHERE enabled=1 AND schedule!='none' AND next_at>0 AND next_at<=? ORDER BY next_at LIMIT 20`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Workflow{}
	for rows.Next() {
		w, err := scanWorkflow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) AdvanceWorkflow(id int64, nextAt int64) {
	_, _ = s.db.Exec(`UPDATE workflows SET next_at=?, updated_at=? WHERE id=?`, nextAt, time.Now().Unix(), id)
}

const workflowRunCols = `r.id, r.workflow_id, r.user_id, r.status, r.input, r.current_step, r.waiting_step, r.steps, r.session_id, r.error, r.created_at, r.started_at, r.finished_at, IFNULL(r.trigger_source,'manual'), IFNULL(r.trigger_label,''), IFNULL(w.name,'')`

func scanWorkflowRun(sc interface{ Scan(...any) error }) (WorkflowRun, error) {
	var r WorkflowRun
	err := sc.Scan(&r.ID, &r.WorkflowID, &r.UserID, &r.Status, &r.Input, &r.CurrentStep, &r.WaitingStep, &r.StepsJSON, &r.SessionID, &r.Error, &r.CreatedAt, &r.StartedAt, &r.FinishedAt, &r.TriggerSource, &r.TriggerLabel, &r.WorkflowName)
	if strings.TrimSpace(r.TriggerSource) == "" {
		r.TriggerSource = "manual"
	}
	return r, err
}

func (s *Store) CreateWorkflowRun(userID, workflowID int64, input, sessionID, triggerSource, triggerLabel string) (WorkflowRun, error) {
	now := time.Now().Unix()
	if strings.TrimSpace(triggerSource) == "" {
		triggerSource = "manual"
	}
	res, err := s.db.Exec(`INSERT INTO workflow_runs(workflow_id, user_id, status, input, session_id, steps, created_at, trigger_source, trigger_label) VALUES(?,?,?,?,?,?,?,?,?)`,
		workflowID, userID, "queued", input, sessionID, "[]", now, triggerSource, triggerLabel)
	if err != nil {
		return WorkflowRun{}, err
	}
	id, _ := res.LastInsertId()
	return WorkflowRun{ID: id, WorkflowID: workflowID, UserID: userID, Status: "queued", Input: input, SessionID: sessionID, WaitingStep: -1, CreatedAt: now, TriggerSource: triggerSource, TriggerLabel: triggerLabel}, nil
}

func (s *Store) GetWorkflowRun(userID, id int64) (WorkflowRun, error) {
	r, err := scanWorkflowRun(s.db.QueryRow(`SELECT `+workflowRunCols+` FROM workflow_runs r LEFT JOIN workflows w ON w.id=r.workflow_id WHERE r.id=? AND r.user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errors.New("运行记录不存在")
	}
	return r, err
}

func (s *Store) ListWorkflowRuns(userID, workflowID int64, limit int) ([]WorkflowRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT `+workflowRunCols+` FROM workflow_runs r LEFT JOIN workflows w ON w.id=r.workflow_id WHERE r.user_id=? AND (?=0 OR r.workflow_id=?) ORDER BY r.id DESC LIMIT ?`, userID, workflowID, workflowID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkflowRun{}
	for rows.Next() {
		r, err := scanWorkflowRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) UpdateWorkflowRun(id int64, status string, currentStep, waitingStep int, stepsJSON, errText string, startedAt, finishedAt int64) error {
	_, err := s.db.Exec(`UPDATE workflow_runs SET status=?, current_step=?, waiting_step=?, steps=?, error=?, started_at=?, finished_at=? WHERE id=?`,
		status, currentStep, waitingStep, stepsJSON, errText, startedAt, finishedAt, id)
	return err
}

// RecoverWorkflowRuns 在服务启动时把上次中断的 queued/running 运行标记为失败；waiting 是等待人工确认，保留。
func (s *Store) RecoverWorkflowRuns() int64 {
	now := time.Now().Unix()
	rows, err := s.db.Query(`SELECT id, steps FROM workflow_runs WHERE status IN ('queued','running')`)
	if err != nil {
		return 0
	}
	type interrupted struct {
		id    int64
		steps string
	}
	items := []interrupted{}
	for rows.Next() {
		var it interrupted
		if rows.Scan(&it.id, &it.steps) == nil {
			items = append(items, it)
		}
	}
	rows.Close()
	n := int64(0)
	for _, it := range items {
		steps := []map[string]any{}
		_ = json.Unmarshal([]byte(it.steps), &steps)
		for _, st := range steps {
			if st["status"] == "running" {
				st["status"] = "error"
				st["error"] = "服务重启，这一步被中断"
				st["finished_at"] = now
			}
		}
		if b, jerr := json.Marshal(steps); jerr == nil {
			it.steps = string(b)
		}
		if res, uerr := s.db.Exec(`UPDATE workflow_runs SET status='error', steps=?, error='服务重启，本次运行已中断，请重新运行', finished_at=? WHERE id=? AND status IN ('queued','running')`, it.steps, now, it.id); uerr == nil {
			if aff, _ := res.RowsAffected(); aff > 0 {
				n += aff
			}
		}
	}
	return n
}
