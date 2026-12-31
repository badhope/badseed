package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

type AgentTask struct {
	ID                string       `json:"id"`
	UserID            int64        `json:"user_id,omitempty"`
	SessionID         string       `json:"session_id"`
	TraceID           string       `json:"trace_id,omitempty"`
	Prompt            string       `json:"prompt"`
	Model             string       `json:"model"`
	ModelName         string       `json:"model_name,omitempty"`
	Status            string       `json:"status"` // queued | running | done | error | cancelled
	Result            string       `json:"result,omitempty"`
	Error             string       `json:"error,omitempty"`
	Rounds            int          `json:"rounds,omitempty"`
	PermissionMode    string       `json:"permission_mode,omitempty"`
	Reasoning         string       `json:"reasoning,omitempty"`
	Goal              bool         `json:"goal,omitempty"`
	SandboxOffline    bool         `json:"sandbox_offline,omitempty"`
	ExtraSystemPrompt string       `json:"extra_system_prompt,omitempty"`
	BudgetTokens      int          `json:"budget_tokens,omitempty"`
	BudgetCostMicro   int64        `json:"budget_cost_micro,omitempty"`
	BudgetRounds      int          `json:"budget_rounds,omitempty"`
	BudgetSeconds     int          `json:"budget_seconds,omitempty"`
	Role              string       `json:"role,omitempty"`
	RolledBack        bool         `json:"rolled_back,omitempty"`
	Workdir           string       `json:"workdir,omitempty"`  // 项目独立工作目录（相对用户工作区根；空=主工作区）
	Worktree          string       `json:"worktree,omitempty"` // 并行任务使用的隔离工作树相对路径（基于 Workdir，空=主工作区）
	WorktreeMerged    bool         `json:"worktree_merged,omitempty"`
	WorktreeDiscarded bool         `json:"worktree_discarded,omitempty"`
	CreatedAt         int64        `json:"created_at"`
	UpdatedAt         int64        `json:"updated_at"`
	FinishedAt        int64        `json:"finished_at,omitempty"`
	CallbackURL       string       `json:"callback_url,omitempty"`
	CallbackSecret    string       `json:"-"`
	CallbackAt        int64        `json:"callback_at,omitempty"`
	CallbackError     string       `json:"callback_error,omitempty"`
	Events            []AgentEvent `json:"events,omitempty"`
}

type AgentEvent struct {
	ID        int64  `json:"id"`
	TaskID    string `json:"task_id"`
	Type      string `json:"type"` // tool
	Name      string `json:"name"`
	Summary   string `json:"summary"`
	Input     string `json:"input,omitempty"`
	Output    string `json:"output,omitempty"`
	Status    string `json:"status"`             // waiting | running | done | error | denied | cancelled
	Approval  string `json:"approval,omitempty"` // 空 | allow | deny
	CreatedAt int64  `json:"created_at"`
	DoneAt    int64  `json:"done_at,omitempty"`
}

type AgentSessionSummary struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	TaskID    string `json:"task_id"`
	Prompt    string `json:"prompt"`
	Status    string `json:"status"`
	UpdatedAt int64  `json:"updated_at"`
	ProjectID string `json:"project_id,omitempty"`
	Pinned    bool   `json:"pinned"`
	Archived  bool   `json:"archived"`
	Tags      string `json:"tags,omitempty"`
}

func (s *Store) migrateAgent() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS agent_tasks(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, session_id TEXT NOT NULL,
  prompt TEXT NOT NULL, model TEXT NOT NULL DEFAULT '', model_name TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'queued', result TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
  rounds INTEGER NOT NULL DEFAULT 0, permission_mode TEXT NOT NULL DEFAULT 'auto', rolled_back INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, finished_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_agent_tasks_user ON agent_tasks(user_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_tasks_session ON agent_tasks(session_id, created_at);
CREATE TABLE IF NOT EXISTS agent_events(
  id INTEGER PRIMARY KEY AUTOINCREMENT, task_id TEXT NOT NULL, type TEXT NOT NULL DEFAULT 'tool',
  name TEXT NOT NULL DEFAULT '', summary TEXT NOT NULL DEFAULT '', input TEXT NOT NULL DEFAULT '',
  output TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'running', approval TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, done_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_agent_events_task ON agent_events(task_id, id);
`)
	if err != nil {
		return err
	}
	for _, q := range []string{
		`ALTER TABLE agent_tasks ADD COLUMN permission_mode TEXT NOT NULL DEFAULT 'auto'`,
		`ALTER TABLE agent_tasks ADD COLUMN rolled_back INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_events ADD COLUMN approval TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_tasks ADD COLUMN callback_url TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_tasks ADD COLUMN callback_secret TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_tasks ADD COLUMN callback_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_tasks ADD COLUMN callback_error TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_tasks ADD COLUMN role TEXT NOT NULL DEFAULT 'general'`,
		`ALTER TABLE agent_tasks ADD COLUMN specialty TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_tasks ADD COLUMN worktree TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_tasks ADD COLUMN workdir TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_tasks ADD COLUMN worktree_merged INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_tasks ADD COLUMN worktree_discarded INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_tasks ADD COLUMN reasoning TEXT NOT NULL DEFAULT 'auto'`,
		`ALTER TABLE agent_tasks ADD COLUMN goal INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_tasks ADD COLUMN sandbox_offline INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_tasks ADD COLUMN extra_system_prompt TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agent_tasks ADD COLUMN budget_tokens INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_tasks ADD COLUMN budget_cost_micro INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_tasks ADD COLUMN budget_rounds INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_tasks ADD COLUMN budget_seconds INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE agent_tasks ADD COLUMN trace_id TEXT NOT NULL DEFAULT ''`,
	} {
		_, _ = s.db.Exec(q)
	}
	// 早期版本给 worktree_merged 加列时没带默认值，旧任务会是 NULL；统一补成 0，后续查询也全部 COALESCE 兜底。
	_, _ = s.db.Exec(`UPDATE agent_tasks SET worktree_merged=0 WHERE worktree_merged IS NULL`)
	_, _ = s.db.Exec(`UPDATE agent_tasks SET worktree_discarded=0 WHERE worktree_discarded IS NULL`)
	if err := s.ensureDiffCommentsSchema(); err != nil {
		return err
	}
	if err := s.ensureTaskReviewsSchema(); err != nil {
		return err
	}
	if err := s.ensureWorkspaceSitesSchema(); err != nil {
		return err
	}
	if err := s.ensureAgentSubtasksSchema(); err != nil {
		return err
	}
	if err := s.ensureAgentRunsSchema(); err != nil {
		return err
	}
	s.closeStaleAgentSubtasks()
	return nil
}

func (s *Store) CreateAgentTask(userID int64, sessionID, prompt, model, modelName, permissionMode string, role ...string) (AgentTask, error) {
	now := time.Now().Unix()
	if permissionMode != "confirm" && permissionMode != "plan" {
		permissionMode = "auto"
	}
	roleID := "general"
	if len(role) > 0 && strings.TrimSpace(role[0]) != "" {
		roleID = strings.TrimSpace(role[0])
	}
	t := AgentTask{
		ID: NewID(), UserID: userID, SessionID: sessionID, Prompt: prompt, Model: model, ModelName: modelName,
		Status: "queued", PermissionMode: permissionMode, Reasoning: "auto", Goal: false, Role: roleID, CreatedAt: now, UpdatedAt: now,
	}
	tx, err := s.db.Begin()
	if err != nil {
		return t, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO agent_tasks(id, user_id, session_id, prompt, model, model_name, status, permission_mode, role, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.UserID, t.SessionID, t.Prompt, t.Model, t.ModelName, t.Status, t.PermissionMode, t.Role, t.CreatedAt, t.UpdatedAt); err != nil {
		return t, err
	}
	// 持久队列行与任务同事务创建：哪怕进程在启动执行协程前被 kill，重启也能从队列里捡起这个任务。
	if _, err := tx.Exec(`INSERT INTO agent_task_runs(task_id, user_id, status, max_attempts, created_at, updated_at) VALUES(?,?,?,?,?,?)`,
		t.ID, t.UserID, "queued", defaultAgentTaskMaxAttempts, t.CreatedAt, now); err != nil {
		return t, err
	}
	if err := tx.Commit(); err != nil {
		return t, err
	}
	return t, nil
}

// SetAgentTaskExtraSystemPrompt 保存任务级额外系统指令（仅追加，不覆盖内置系统提示词）。
func (s *Store) SetAgentTaskExtraSystemPrompt(taskID, prompt string) error {
	_, err := s.db.Exec(`UPDATE agent_tasks SET extra_system_prompt=?, updated_at=? WHERE id=?`, prompt, time.Now().Unix(), taskID)
	return err
}

// SetAgentTaskOptions 记录任务的推理强度、目标模式与任务级断网开关。
func (s *Store) SetAgentTaskOptions(taskID, reasoning string, goal, sandboxOffline bool) error {
	if reasoning == "" {
		reasoning = "auto"
	}
	g := 0
	if goal {
		g = 1
	}
	off := 0
	if sandboxOffline {
		off = 1
	}
	_, err := s.db.Exec(`UPDATE agent_tasks SET reasoning=?, goal=?, sandbox_offline=? WHERE id=?`, reasoning, g, off, taskID)
	return err
}

// SetAgentTaskBudget 记录单任务预算：token 上限、平台金额上限（micro 元）、轮数上限与时间上限（秒）；0 表示不限。
func (s *Store) SetAgentTaskBudget(taskID string, tokens int, costMicro int64, rounds, seconds int) error {
	if tokens < 0 {
		tokens = 0
	}
	if costMicro < 0 {
		costMicro = 0
	}
	if rounds < 0 {
		rounds = 0
	}
	if seconds < 0 {
		seconds = 0
	}
	_, err := s.db.Exec(`UPDATE agent_tasks SET budget_tokens=?, budget_cost_micro=?, budget_rounds=?, budget_seconds=? WHERE id=?`, tokens, costMicro, rounds, seconds, taskID)
	return err
}

// SetAgentTaskWorkdir 记录任务所属项目的独立工作目录（空=主工作区）。
func (s *Store) SetAgentTaskWorkdir(taskID, workdir string) error {
	_, err := s.db.Exec(`UPDATE agent_tasks SET workdir=? WHERE id=?`, workdir, taskID)
	return err
}

// SetAgentTaskWorktree 记录并行任务使用的隔离工作树相对路径。
func (s *Store) SetAgentTaskWorktree(taskID, worktree string) error {
	_, err := s.db.Exec(`UPDATE agent_tasks SET worktree=? WHERE id=?`, worktree, taskID)
	return err
}

// MarkAgentTaskWorktreeMerged 标记工作树结果已合并回主工作区。
func (s *Store) MarkAgentTaskWorktreeMerged(taskID string, merged bool) error {
	v := 0
	if merged {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE agent_tasks SET worktree_merged=? WHERE id=?`, v, taskID)
	return err
}

// MarkAgentTaskWorktreeDiscarded 标记并行任务的工作树已被丢弃清理。
func (s *Store) MarkAgentTaskWorktreeDiscarded(taskID string, discarded bool) error {
	v := 0
	if discarded {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE agent_tasks SET worktree_discarded=? WHERE id=?`, v, taskID)
	return err
}

// HasActiveAgentTaskInWorktree 判断某个工作树上是否还有正在执行的任务，防止误删运行中的工作树。
func (s *Store) HasActiveAgentTaskInWorktree(userID int64, workdir, worktree string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM agent_tasks WHERE user_id=? AND COALESCE(workdir,'')=? AND worktree=? AND status IN ('queued','running','waiting')`, userID, workdir, worktree).Scan(&n)
	return n > 0
}

// MarkWorktreeMerged 把同一工作树下的所有任务都标记为已合并（同一线程续写会共享一份工作树）。
func (s *Store) MarkWorktreeMerged(userID int64, workdir, worktree string) error {
	_, err := s.db.Exec(`UPDATE agent_tasks SET worktree_merged=1 WHERE user_id=? AND COALESCE(workdir,'')=? AND worktree=?`, userID, workdir, worktree)
	return err
}

// MarkWorktreeDiscarded 把同一工作树下的所有任务都标记为已丢弃。
func (s *Store) MarkWorktreeDiscarded(userID int64, workdir, worktree string) error {
	_, err := s.db.Exec(`UPDATE agent_tasks SET worktree_discarded=1 WHERE user_id=? AND COALESCE(workdir,'')=? AND worktree=?`, userID, workdir, worktree)
	return err
}

// LatestWorktreeTaskID 返回某个独立工作树里最近一次任务的 ID（同一线程续写会共享同一工作树）。
func (s *Store) LatestWorktreeTaskID(userID int64, workdir, worktree string) string {
	var id string
	_ = s.db.QueryRow(`SELECT id FROM agent_tasks WHERE user_id=? AND COALESCE(workdir,'')=? AND worktree=? ORDER BY rowid DESC LIMIT 1`, userID, workdir, worktree).Scan(&id)
	return id
}

// ReusableWorktree 判断某个会话是否能沿用上一次未合并的独立工作树：
// 仅当该会话最近一次任务就在独立工作树里、任务已结束、工作树未合并也未丢弃时返回其路径，否则返回空字符串。
func (s *Store) ReusableWorktree(userID int64, sessionID, workdir string) string {
	if sessionID == "" {
		return ""
	}
	var wt string
	err := s.db.QueryRow(`SELECT worktree FROM agent_tasks
WHERE id = (SELECT id FROM agent_tasks WHERE user_id=? AND session_id=? ORDER BY rowid DESC LIMIT 1)
  AND user_id=? AND COALESCE(workdir,'')=? AND COALESCE(worktree,'')<>'' AND COALESCE(worktree_merged,0)=0 AND COALESCE(worktree_discarded,0)=0
  AND status NOT IN ('queued','running','waiting')`, userID, sessionID, userID, workdir).Scan(&wt)
	if err != nil {
		return ""
	}
	return wt
}

// SetAgentTaskSpecialty 标记任务来自哪个专项插件（空字符串表示普通工作区任务）。
func (s *Store) SetAgentTaskSpecialty(taskID, specialty string) error {
	_, err := s.db.Exec(`UPDATE agent_tasks SET specialty=? WHERE id=?`, specialty, taskID)
	return err
}

func (s *Store) GetAgentTaskSpecialty(taskID string) string {
	var sp string
	_ = s.db.QueryRow(`SELECT specialty FROM agent_tasks WHERE id=?`, taskID).Scan(&sp)
	return sp
}

// ListAgentTasksBySpecialty 列出某个专项插件创建的任务（用于专项工作流历史）。
func (s *Store) ListAgentTasksBySpecialty(userID int64, specialty string, limit int, withEvents bool) ([]AgentTask, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.db.Query(`SELECT id, user_id, session_id, prompt, model, model_name, status, result, error, rounds, permission_mode, role, rolled_back, created_at, updated_at, finished_at, callback_url, workdir, worktree, worktree_merged, worktree_discarded, reasoning, goal, sandbox_offline, budget_tokens, budget_cost_micro, budget_rounds, budget_seconds, extra_system_prompt FROM agent_tasks WHERE user_id=? AND specialty=? ORDER BY rowid DESC LIMIT ?`, userID, specialty, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentTask{}
	for rows.Next() {
		var t AgentTask
		var rolled, merged, discarded, goal, offline int
		if err := rows.Scan(&t.ID, &t.UserID, &t.SessionID, &t.Prompt, &t.Model, &t.ModelName, &t.Status, &t.Result, &t.Error, &t.Rounds, &t.PermissionMode, &t.Role, &rolled, &t.CreatedAt, &t.UpdatedAt, &t.FinishedAt, &t.CallbackURL, &t.Workdir, &t.Worktree, &merged, &discarded, &t.Reasoning, &goal, &offline, &t.BudgetTokens, &t.BudgetCostMicro, &t.BudgetRounds, &t.BudgetSeconds, &t.ExtraSystemPrompt); err != nil {
			return nil, err
		}
		t.RolledBack = rolled != 0
		t.WorktreeMerged = merged != 0
		t.WorktreeDiscarded = discarded != 0
		t.Goal = goal != 0
		t.SandboxOffline = offline != 0
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if withEvents {
		for i := range out {
			out[i].Events = s.agentEvents(out[i].ID)
		}
	}
	return out, nil
}

func (s *Store) UpdateAgentTaskStatus(taskID, status, result, errText string, rounds int) error {
	now := time.Now().Unix()
	fin := int64(0)
	if status == "done" || status == "error" || status == "cancelled" {
		fin = now
	}
	_, err := s.db.Exec(`UPDATE agent_tasks SET status=?, result=?, error=?, rounds=?, updated_at=?, finished_at=CASE WHEN ? > 0 THEN ? ELSE finished_at END WHERE id=?`,
		status, result, errText, rounds, now, fin, fin, taskID)
	if err == nil {
		if status == "done" || status == "error" || status == "cancelled" {
			// 状态先同步到队列行，但租约留给执行内核退出时的 FinishAgentTaskRun 释放，确保计费与子任务清理完成前心跳仍有效。
			// 任务已终态不会再恢复，清掉大体积断点 JSON，避免 SQLite 长期膨胀。
			_, _ = s.db.Exec(`UPDATE agent_task_runs SET status=?, last_error=CASE WHEN ?<>'' THEN ? ELSE last_error END, checkpoint_json='', updated_at=? WHERE task_id=?`,
				status, errText, errText, now, taskID)
		} else if status == "running" || status == "waiting" {
			_, _ = s.db.Exec(`UPDATE agent_task_runs SET status=?, updated_at=? WHERE task_id=? AND lease_owner<>''`, status, now, taskID)
		}
		notifyAgentChange(taskID)
	}
	return err
}

func (s *Store) AddAgentEvent(taskID, typ, name, summary, input string) (int64, error) {
	now := time.Now().Unix()
	res, err := s.db.Exec(`INSERT INTO agent_events(task_id, type, name, summary, input, status, created_at) VALUES(?,?,?,?,?,?,?)`,
		taskID, typ, name, summary, input, "running", now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err == nil {
		notifyAgentChange(taskID)
	}
	return id, err
}

func (s *Store) FinishAgentEvent(eventID int64, output, status string) error {
	_, err := s.db.Exec(`UPDATE agent_events SET output=?, status=?, done_at=? WHERE id=?`, output, status, time.Now().Unix(), eventID)
	if err == nil {
		s.notifyAgentEventChange(eventID)
	}
	return err
}

func (s *Store) UpdateAgentEventSummary(eventID int64, summary string) error {
	_, err := s.db.Exec(`UPDATE agent_events SET summary=? WHERE id=?`, summary, eventID)
	if err == nil {
		s.notifyAgentEventChange(eventID)
	}
	return err
}

func (s *Store) agentEvents(taskID string) []AgentEvent {
	rows, err := s.db.Query(`SELECT id, task_id, type, name, summary, input, output, status, approval, created_at, done_at FROM agent_events WHERE task_id=? ORDER BY id`, taskID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []AgentEvent{}
	for rows.Next() {
		var e AgentEvent
		if err := rows.Scan(&e.ID, &e.TaskID, &e.Type, &e.Name, &e.Summary, &e.Input, &e.Output, &e.Status, &e.Approval, &e.CreatedAt, &e.DoneAt); err == nil {
			out = append(out, e)
		}
	}
	return out
}

func (s *Store) GetAgentTask(userID int64, id string) (AgentTask, error) {
	var t AgentTask
	var rolled int
	var merged, discarded, goal, offline int
	err := s.db.QueryRow(`SELECT id, user_id, session_id, prompt, model, model_name, status, result, error, rounds, permission_mode, role, rolled_back, created_at, updated_at, finished_at, callback_url, callback_secret, callback_at, callback_error, workdir, worktree, worktree_merged, worktree_discarded, reasoning, goal, sandbox_offline, budget_tokens, budget_cost_micro, budget_rounds, budget_seconds, extra_system_prompt FROM agent_tasks WHERE id=? AND user_id=?`, id, userID).
		Scan(&t.ID, &t.UserID, &t.SessionID, &t.Prompt, &t.Model, &t.ModelName, &t.Status, &t.Result, &t.Error, &t.Rounds, &t.PermissionMode, &t.Role, &rolled, &t.CreatedAt, &t.UpdatedAt, &t.FinishedAt, &t.CallbackURL, &t.CallbackSecret, &t.CallbackAt, &t.CallbackError, &t.Workdir, &t.Worktree, &merged, &discarded, &t.Reasoning, &goal, &offline, &t.BudgetTokens, &t.BudgetCostMicro, &t.BudgetRounds, &t.BudgetSeconds, &t.ExtraSystemPrompt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, errors.New("任务不存在")
	}
	if err != nil {
		return t, err
	}
	t.RolledBack = rolled != 0
	t.WorktreeMerged = merged != 0
	t.WorktreeDiscarded = discarded != 0
	t.Goal = goal != 0
	t.SandboxOffline = offline != 0
	t.Events = s.agentEvents(t.ID)
	return t, nil
}

func (s *Store) ListAgentTasks(userID int64, sessionID string, limit int, withEvents bool) ([]AgentTask, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	var rows *sql.Rows
	var err error
	if sessionID != "" {
		rows, err = s.db.Query(`SELECT id, user_id, session_id, prompt, model, model_name, status, result, error, rounds, permission_mode, role, rolled_back, created_at, updated_at, finished_at, callback_url, workdir, worktree, worktree_merged, worktree_discarded, reasoning, goal, sandbox_offline, budget_tokens, budget_cost_micro, budget_rounds, budget_seconds, extra_system_prompt FROM agent_tasks WHERE user_id=? AND session_id=? ORDER BY rowid ASC LIMIT ?`, userID, sessionID, limit)
	} else {
		rows, err = s.db.Query(`SELECT id, user_id, session_id, prompt, model, model_name, status, result, error, rounds, permission_mode, role, rolled_back, created_at, updated_at, finished_at, callback_url, workdir, worktree, worktree_merged, worktree_discarded, reasoning, goal, sandbox_offline, budget_tokens, budget_cost_micro, budget_rounds, budget_seconds, extra_system_prompt FROM agent_tasks WHERE user_id=? ORDER BY rowid DESC LIMIT ?`, userID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentTask{}
	for rows.Next() {
		var t AgentTask
		var rolled, merged, discarded, goal, offline int
		if err := rows.Scan(&t.ID, &t.UserID, &t.SessionID, &t.Prompt, &t.Model, &t.ModelName, &t.Status, &t.Result, &t.Error, &t.Rounds, &t.PermissionMode, &t.Role, &rolled, &t.CreatedAt, &t.UpdatedAt, &t.FinishedAt, &t.CallbackURL, &t.Workdir, &t.Worktree, &merged, &discarded, &t.Reasoning, &goal, &offline, &t.BudgetTokens, &t.BudgetCostMicro, &t.BudgetRounds, &t.BudgetSeconds, &t.ExtraSystemPrompt); err != nil {
			return nil, err
		}
		t.RolledBack = rolled != 0
		t.WorktreeMerged = merged != 0
		t.WorktreeDiscarded = discarded != 0
		t.Goal = goal != 0
		t.SandboxOffline = offline != 0
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if withEvents {
		for i := range out {
			out[i].Events = s.agentEvents(out[i].ID)
		}
	}
	return out, nil
}

// LatestMainAgentTaskID 返回该用户在指定工作目录（项目）里最近一次主工作区任务 ID（不含独立工作树任务）。
// 每个项目目录相互隔离，回滚/版本恢复的限制只应看同一目录下的主任务，不能被其他项目或并行任务打断。
func (s *Store) LatestMainAgentTaskID(userID int64, workdir string) string {
	var id string
	_ = s.db.QueryRow(`SELECT id FROM agent_tasks WHERE user_id=? AND COALESCE(workdir,'')=? AND COALESCE(worktree,'')='' ORDER BY rowid DESC LIMIT 1`, userID, workdir).Scan(&id)
	return id
}

func (s *Store) ListAgentSessions(userID int64, limit int) ([]AgentSessionSummary, error) {
	return s.ListAgentSessionsFiltered(userID, "", "", limit)
}

// ListAgentSessionsFiltered 按关键词与归档状态列出工作区线程（每个会话取最新任务）。
// archived 为 "0" 只看未归档，"1" 只看已归档，空字符串不过滤。
func (s *Store) ListAgentSessionsFiltered(userID int64, q, archived string, limit int, project ...string) ([]AgentSessionSummary, error) {
	return s.ListAgentSessionsPage(userID, q, archived, limit, 0, project...)
}

// ListAgentSessionsPage 在 ListAgentSessionsFiltered 基础上支持 offset 分页，供 API 与 ACP 会话列表使用。
func (s *Store) ListAgentSessionsPage(userID int64, q, archived string, limit, offset int, project ...string) ([]AgentSessionSummary, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := []string{
		"t.user_id = ?",
		"t.rowid = (SELECT t2.rowid FROM agent_tasks t2 WHERE t2.user_id=t.user_id AND t2.session_id=t.session_id ORDER BY t2.rowid DESC LIMIT 1)",
	}
	args := []any{userID}
	if kw := strings.TrimSpace(q); kw != "" {
		like := "%" + kw + "%"
		where = append(where, "(s.title LIKE ? OR t.prompt LIKE ? OR EXISTS (SELECT 1 FROM messages m WHERE m.session_id=s.id AND m.content LIKE ?))")
		args = append(args, like, like, like)
	}
	if len(project) > 0 && strings.TrimSpace(project[0]) != "" {
		pf := strings.TrimSpace(project[0])
		if pf == "__none__" {
			where = append(where, "COALESCE(s.project_id, '') = ''")
		} else {
			where = append(where, "COALESCE(s.project_id, '') = ?")
			args = append(args, pf)
		}
	}
	if archived == "0" || archived == "1" {
		where = append(where, "s.archived = ?")
		if archived == "1" {
			args = append(args, 1)
		} else {
			args = append(args, 0)
		}
	}
	args = append(args, limit, offset)
	rows, err := s.db.Query(`
SELECT t.session_id, COALESCE(s.title, ''), t.id, t.prompt, t.status, t.updated_at, s.pinned, s.archived, COALESCE(s.tags, ''), COALESCE(s.project_id, '')
FROM agent_tasks t
JOIN sessions s ON s.id = t.session_id AND s.user_id = t.user_id
WHERE `+strings.Join(where, " AND ")+`
ORDER BY s.pinned DESC, t.rowid DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentSessionSummary{}
	for rows.Next() {
		var x AgentSessionSummary
		var pin, arch int
		if err := rows.Scan(&x.SessionID, &x.Title, &x.TaskID, &x.Prompt, &x.Status, &x.UpdatedAt, &pin, &arch, &x.Tags, &x.ProjectID); err == nil {
			x.Pinned = pin != 0
			x.Archived = arch != 0
			out = append(out, x)
		}
	}
	return out, rows.Err()
}

// CancelAgentTask 只允许取消自己的未结束任务。
func (s *Store) CancelAgentTask(userID int64, id string) error {
	res, err := s.db.Exec(`UPDATE agent_tasks SET status='cancelled', updated_at=?, finished_at=? WHERE id=? AND user_id=? AND status IN ('queued','running','waiting')`, time.Now().Unix(), time.Now().Unix(), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("任务不在运行中")
	}
	now := time.Now().Unix()
	_, _ = s.db.Exec(`UPDATE agent_task_runs SET status='cancelled', lease_owner='', lease_until=0, checkpoint_json='', updated_at=? WHERE task_id=?`, now, id)
	_, _ = s.db.Exec(`UPDATE agent_events SET status='cancelled', done_at=? WHERE task_id=? AND status='waiting'`, now, id)
	notifyAgentChange(id)
	return nil
}
func (s *Store) AddAgentEventWaiting(taskID, typ, name, summary, input string) (int64, error) {
	now := time.Now().Unix()
	res, err := s.db.Exec(`INSERT INTO agent_events(task_id, type, name, summary, input, status, created_at) VALUES(?,?,?,?,?,?,?)`,
		taskID, typ, name, summary, input, "waiting", now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err == nil {
		notifyAgentChange(taskID)
	}
	return id, err
}

func (s *Store) SetAgentEventRunning(eventID int64) {
	if _, err := s.db.Exec(`UPDATE agent_events SET status='running' WHERE id=? AND approval IN ('allow','allow_all') AND status IN ('waiting','approved')`, eventID); err == nil {
		s.notifyAgentEventChange(eventID)
	}
}

// SetAgentEventApproval 只允许对仍在等待确认的事件写入 allow / deny。
func (s *Store) SetAgentEventApproval(taskID string, eventID int64, decision string) error {
	if decision != "allow" && decision != "deny" && decision != "allow_all" {
		return errors.New("无效的决定")
	}
	res, err := s.db.Exec(`UPDATE agent_events SET approval=?, status=? WHERE id=? AND task_id=? AND status='waiting'`,
		decision, "approved", eventID, taskID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("这个确认已失效或不存在")
	}
	notifyAgentChange(taskID)
	return nil
}

func (s *Store) GetAgentEventApproval(eventID int64) (status, approval string, err error) {
	err = s.db.QueryRow(`SELECT status, approval FROM agent_events WHERE id=?`, eventID).Scan(&status, &approval)
	return
}

func (s *Store) MarkAgentTaskRolledBack(userID int64, taskID string) error {
	res, err := s.db.Exec(`UPDATE agent_tasks SET rolled_back=1, updated_at=? WHERE id=? AND user_id=?`, time.Now().Unix(), taskID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("任务不存在")
	}
	notifyAgentChange(taskID)
	return nil
}

// SetAgentTaskCallback 记录任务完成后的回调地址与签名密钥（只允许在任务尚未结束时设置）。
func (s *Store) SetAgentTaskCallback(taskID, url, secret string) error {
	_, err := s.db.Exec(`UPDATE agent_tasks SET callback_url=?, callback_secret=? WHERE id=?`, url, secret, taskID)
	return err
}

// ClaimTaskCallback 原子占用一次回调投递机会，避免取消与完成竞争导致重复通知。
// 返回回调地址与签名密钥；已经投递/未配置时返回空。
func (s *Store) ClaimTaskCallback(taskID string) (url, secret string, ok bool) {
	now := time.Now().Unix()
	res, err := s.db.Exec(`UPDATE agent_tasks SET callback_at=? WHERE id=? AND callback_at=0 AND callback_url<>''`, now, taskID)
	if err != nil {
		return "", "", false
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", "", false
	}
	err = s.db.QueryRow(`SELECT callback_url, callback_secret FROM agent_tasks WHERE id=?`, taskID).Scan(&url, &secret)
	if err != nil || url == "" {
		return "", "", false
	}
	return url, secret, true
}

func (s *Store) SetTaskCallbackError(taskID, msg string) {
	_, _ = s.db.Exec(`UPDATE agent_tasks SET callback_error=? WHERE id=?`, msg, taskID)
}

// RecoverInterruptedAgentTasks 把上次进程退出时仍停留在 queued/running/waiting 的任务标记为中断，
// 避免重启后任务永久显示“进行中”并占住用户的专项/工作区并发位。
func (s *Store) RecoverInterruptedAgentTasks() (int64, error) {
	now := time.Now().Unix()
	// 有持久队列行的任务交给 API 层按断点恢复；这里只兜底旧版本遗留、没有队列行的活跃任务。
	rows, err := s.db.Query(`SELECT t.id FROM agent_tasks t WHERE t.status IN ('queued','running','waiting') AND NOT EXISTS (SELECT 1 FROM agent_task_runs r WHERE r.task_id=t.id)`)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if len(ids) == 0 {
		return 0, nil
	}
	msg := "服务重启导致任务中断；已写入工作区的文件会保留，请重新发起任务。"
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var n int64
	for _, id := range ids {
		r, err := tx.Exec(`UPDATE agent_tasks SET status='error', error=CASE WHEN COALESCE(error,'')='' THEN ? ELSE error END, updated_at=?, finished_at=? WHERE id=? AND status IN ('queued','running','waiting')`, msg, now, now, id)
		if err != nil {
			return 0, err
		}
		k, _ := r.RowsAffected()
		n += k
		if _, err := tx.Exec(`UPDATE agent_events SET status='error', done_at=? WHERE task_id=? AND status IN ('running','waiting')`, now, id); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}
