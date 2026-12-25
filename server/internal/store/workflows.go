package store

import (
	"database/sql"
	"encoding/json"
	"errors"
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
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// WorkflowRun 是一次工作流执行；StepsJSON 保存每一步的状态、结果与任务 ID。
type WorkflowRun struct {
	ID           int64  `json:"id"`
	WorkflowID   int64  `json:"workflow_id"`
	UserID       int64  `json:"-"`
	Status       string `json:"status"` // queued | running | waiting | done | error | cancelled
	Input        string `json:"input"`
	CurrentStep  int    `json:"current_step"`
	WaitingStep  int    `json:"waiting_step"` // -1 表示没有待确认步骤
	StepsJSON    string `json:"-"`
	SessionID    string `json:"session_id"`
	Error        string `json:"error"`
	CreatedAt    int64  `json:"created_at"`
	StartedAt    int64  `json:"started_at"`
	FinishedAt   int64  `json:"finished_at"`
	WorkflowName string `json:"workflow_name,omitempty"`
}

func (s *Store) migrateWorkflows() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS workflows(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
  steps TEXT NOT NULL, schedule TEXT NOT NULL DEFAULT 'none', hour INTEGER NOT NULL DEFAULT 8, minute INTEGER NOT NULL DEFAULT 0,
  next_at INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_workflows_user ON workflows(user_id, id DESC);
CREATE TABLE IF NOT EXISTS workflow_runs(
  id INTEGER PRIMARY KEY AUTOINCREMENT, workflow_id INTEGER NOT NULL, user_id INTEGER NOT NULL, status TEXT NOT NULL DEFAULT 'queued',
  input TEXT NOT NULL DEFAULT '', current_step INTEGER NOT NULL DEFAULT 0, waiting_step INTEGER NOT NULL DEFAULT -1,
  steps TEXT NOT NULL DEFAULT '[]', session_id TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, started_at INTEGER NOT NULL DEFAULT 0, finished_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_user ON workflow_runs(user_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_wf ON workflow_runs(workflow_id, id DESC);`)
	if err != nil {
		return err
	}
	// 旧库平滑升级：DAG 工作流增加输入 Schema 与并行上限，旧工作流保持默认值（4 路并行、不限制输入格式）。
	for _, q := range []string{
		`ALTER TABLE workflows ADD COLUMN input_schema TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE workflows ADD COLUMN max_parallel INTEGER NOT NULL DEFAULT 4`,
	} {
		_, _ = s.db.Exec(q)
	}
	return nil
}

func workflowNextAt(schedule string, hour, minute int, from time.Time) int64 {
	if schedule == "none" || schedule == "" {
		return 0
	}
	return NextAIJobRun(schedule, hour, minute, from)
}

const workflowCols = `id, user_id, name, description, steps, schedule, hour, minute, next_at, enabled, IFNULL(input_schema,''), IFNULL(max_parallel,4), created_at, updated_at`

func scanWorkflow(sc interface{ Scan(...any) error }) (Workflow, error) {
	var w Workflow
	var en int
	err := sc.Scan(&w.ID, &w.UserID, &w.Name, &w.Description, &w.StepsJSON, &w.Schedule, &w.Hour, &w.Minute, &w.NextAt, &en, &w.InputSchema, &w.MaxParallel, &w.CreatedAt, &w.UpdatedAt)
	w.Enabled = en != 0
	if w.MaxParallel <= 0 {
		w.MaxParallel = 4
	}
	return w, err
}

func (s *Store) AddWorkflow(userID int64, name, description, stepsJSON, schedule string, hour, minute int, inputSchema string, maxParallel int) (Workflow, error) {
	now := time.Now()
	next := workflowNextAt(schedule, hour, minute, now)
	if maxParallel <= 0 {
		maxParallel = 4
	}
	res, err := s.db.Exec(`INSERT INTO workflows(user_id, name, description, steps, schedule, hour, minute, next_at, enabled, input_schema, max_parallel, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,1,?,?,?,?)`,
		userID, name, description, stepsJSON, schedule, hour, minute, next, inputSchema, maxParallel, now.Unix(), now.Unix())
	if err != nil {
		return Workflow{}, err
	}
	id, _ := res.LastInsertId()
	return Workflow{ID: id, UserID: userID, Name: name, Description: description, StepsJSON: stepsJSON, Schedule: schedule, Hour: hour, Minute: minute, NextAt: next, Enabled: true, InputSchema: inputSchema, MaxParallel: maxParallel, CreatedAt: now.Unix(), UpdatedAt: now.Unix()}, nil
}

func (s *Store) UpdateWorkflow(userID, id int64, name, description, stepsJSON, schedule string, hour, minute int, inputSchema string, maxParallel int) error {
	now := time.Now()
	next := workflowNextAt(schedule, hour, minute, now)
	if maxParallel <= 0 {
		maxParallel = 4
	}
	res, err := s.db.Exec(`UPDATE workflows SET name=?, description=?, steps=?, schedule=?, hour=?, minute=?, next_at=?, input_schema=?, max_parallel=?, updated_at=? WHERE id=? AND user_id=?`,
		name, description, stepsJSON, schedule, hour, minute, next, inputSchema, maxParallel, now.Unix(), id, userID)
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

const workflowRunCols = `r.id, r.workflow_id, r.user_id, r.status, r.input, r.current_step, r.waiting_step, r.steps, r.session_id, r.error, r.created_at, r.started_at, r.finished_at, IFNULL(w.name,'')`

func scanWorkflowRun(sc interface{ Scan(...any) error }) (WorkflowRun, error) {
	var r WorkflowRun
	err := sc.Scan(&r.ID, &r.WorkflowID, &r.UserID, &r.Status, &r.Input, &r.CurrentStep, &r.WaitingStep, &r.StepsJSON, &r.SessionID, &r.Error, &r.CreatedAt, &r.StartedAt, &r.FinishedAt, &r.WorkflowName)
	return r, err
}

func (s *Store) CreateWorkflowRun(userID, workflowID int64, input, sessionID string) (WorkflowRun, error) {
	now := time.Now().Unix()
	res, err := s.db.Exec(`INSERT INTO workflow_runs(workflow_id, user_id, status, input, session_id, steps, created_at) VALUES(?,?,?,?,?,?,?)`,
		workflowID, userID, "queued", input, sessionID, "[]", now)
	if err != nil {
		return WorkflowRun{}, err
	}
	id, _ := res.LastInsertId()
	return WorkflowRun{ID: id, WorkflowID: workflowID, UserID: userID, Status: "queued", Input: input, SessionID: sessionID, WaitingStep: -1, CreatedAt: now}, nil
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
