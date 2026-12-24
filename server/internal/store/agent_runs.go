package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// AgentTaskRun 是智能体任务在持久队列里的执行记录：一次任务可以有多次尝试（服务中断后恢复），
// SQLite 里只保留一行并累加 attempts。单机架构下不需要 Redis，租约 + 心跳足以防止重复执行。
type AgentTaskRun struct {
	TaskID          string `json:"task_id"`
	UserID          int64  `json:"user_id"`
	Status          string `json:"status"` // queued | running | waiting | done | error | cancelled
	LeaseOwner      string `json:"lease_owner,omitempty"`
	LeaseUntil      int64  `json:"lease_until,omitempty"`
	HeartbeatAt     int64  `json:"heartbeat_at,omitempty"`
	Attempts        int    `json:"attempts"`
	MaxAttempts     int    `json:"max_attempts"`
	Paying          bool   `json:"paying"`
	CheckpointJSON  string `json:"-"`
	CheckpointRound int    `json:"checkpoint_round,omitempty"`
	CheckpointAt    int64  `json:"checkpoint_at,omitempty"`
	LastError       string `json:"last_error,omitempty"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

// AgentToolCall 是单次工具调用的幂等账本：执行前写 pending，执行后写 done；
// 断点恢复时 done 直接复用结果，pending 的只读工具可安全重跑，改动/执行类工具绝不自动重跑。
type AgentToolCall struct {
	TaskID    string `json:"task_id"`
	CallKey   string `json:"call_key"`
	Round     int    `json:"round"`
	ToolName  string `json:"tool_name"`
	ArgsJSON  string `json:"args_json,omitempty"`
	Status    string `json:"status"` // pending | done | interrupted
	Output    string `json:"output,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

const defaultAgentTaskMaxAttempts = 3

func (s *Store) ensureAgentRunsSchema() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS agent_task_runs(
  task_id TEXT PRIMARY KEY, user_id INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'queued',
  lease_owner TEXT NOT NULL DEFAULT '', lease_until INTEGER NOT NULL DEFAULT 0, heartbeat_at INTEGER NOT NULL DEFAULT 0,
  attempts INTEGER NOT NULL DEFAULT 0, max_attempts INTEGER NOT NULL DEFAULT 3,
  paying INTEGER NOT NULL DEFAULT 0,
  checkpoint_json TEXT NOT NULL DEFAULT '', checkpoint_round INTEGER NOT NULL DEFAULT 0, checkpoint_at INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_agent_task_runs_status ON agent_task_runs(status, updated_at);
CREATE TABLE IF NOT EXISTS agent_tool_calls(
  task_id TEXT NOT NULL, call_key TEXT NOT NULL, round INTEGER NOT NULL DEFAULT 0,
  tool_name TEXT NOT NULL DEFAULT '', args_json TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending', output TEXT NOT NULL DEFAULT '', is_error INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
  PRIMARY KEY(task_id, call_key));
CREATE INDEX IF NOT EXISTS idx_agent_tool_calls_task ON agent_tool_calls(task_id, round);
`)
	return err
}

// EnsureAgentTaskRun 给没有队列行的任务补一行（兼容旧任务与直接调用执行内核的测试）。
func (s *Store) EnsureAgentTaskRun(taskID string, userID int64) error {
	now := time.Now().Unix()
	_, err := s.db.Exec(`INSERT OR IGNORE INTO agent_task_runs(task_id, user_id, status, max_attempts, created_at, updated_at) VALUES(?,?,?,?,?,?)`,
		taskID, userID, "queued", defaultAgentTaskMaxAttempts, now, now)
	return err
}

// SetAgentTaskRunPaying 持久化本次任务的计费方式，恢复执行时沿用，避免平台模型恢复后漏记账。
func (s *Store) SetAgentTaskRunPaying(taskID string, paying bool) error {
	v := 0
	if paying {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE agent_task_runs SET paying=?, updated_at=? WHERE task_id=?`, v, time.Now().Unix(), taskID)
	return err
}

// ClaimAgentTaskRun 尝试占用任务租约；attempts 每次占用递增。已有未过期租约时拒绝，防止重复执行。
func (s *Store) ClaimAgentTaskRun(taskID, owner string, leaseSeconds int64) (AgentTaskRun, bool, error) {
	if leaseSeconds <= 0 {
		leaseSeconds = 60
	}
	now := time.Now().Unix()
	tx, err := s.db.Begin()
	if err != nil {
		return AgentTaskRun{}, false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE agent_task_runs SET status='running', lease_owner=?, lease_until=?, heartbeat_at=?, attempts=attempts+1, updated_at=?
WHERE task_id=? AND status IN ('queued','running') AND (lease_owner='' OR lease_until < ?)
AND EXISTS (SELECT 1 FROM agent_tasks t WHERE t.id=? AND t.status IN ('queued','running'))`,
		owner, now+leaseSeconds, now, now, taskID, now, taskID)
	if err != nil {
		return AgentTaskRun{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AgentTaskRun{}, false, nil
	}
	row, err := scanAgentTaskRun(tx.QueryRow(`SELECT task_id, user_id, status, lease_owner, lease_until, heartbeat_at, attempts, max_attempts, paying, checkpoint_json, checkpoint_round, checkpoint_at, last_error, created_at, updated_at FROM agent_task_runs WHERE task_id=?`, taskID))
	if err != nil {
		return AgentTaskRun{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return AgentTaskRun{}, false, err
	}
	return row, true, nil
}

// HeartbeatAgentTaskRun 续租。返回 false 表示租约已被接管/释放，执行方应立刻停止，避免双写。
func (s *Store) HeartbeatAgentTaskRun(taskID, owner string, leaseSeconds int64) (bool, error) {
	if leaseSeconds <= 0 {
		leaseSeconds = 60
	}
	now := time.Now().Unix()
	res, err := s.db.Exec(`UPDATE agent_task_runs SET lease_until=?, heartbeat_at=?, updated_at=? WHERE task_id=? AND lease_owner=? AND status IN ('running','waiting')`,
		now+leaseSeconds, now, now, taskID, owner)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// FinishAgentTaskRun 执行结束释放租约并写入终态/最后一次状态。
func (s *Store) FinishAgentTaskRun(taskID, owner, status, errText string) error {
	if status == "" {
		status = "error"
	}
	now := time.Now().Unix()
	_, err := s.db.Exec(`UPDATE agent_task_runs SET status=?, lease_owner='', lease_until=0, last_error=?, updated_at=? WHERE task_id=? AND lease_owner=?`,
		status, errText, now, taskID, owner)
	return err
}

// ResetAgentTaskLeasesOnStartup 单机服务重启后清理上一进程遗留的租约；只有调用方确认当前没有其他实例时才可调用。
func (s *Store) ResetAgentTaskLeasesOnStartup() (int64, error) {
	res, err := s.db.Exec(`UPDATE agent_task_runs SET lease_owner='', lease_until=0, updated_at=? WHERE lease_owner<>'' OR lease_until<>0`, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListRecoverableAgentTaskRuns 返回需要恢复的队列行（只包含任务本身仍在运行态的）。
func (s *Store) ListRecoverableAgentTaskRuns() ([]AgentTaskRun, error) {
	rows, err := s.db.Query(`SELECT r.task_id, r.user_id, r.status, r.lease_owner, r.lease_until, r.heartbeat_at, r.attempts, r.max_attempts, r.paying, r.checkpoint_json, r.checkpoint_round, r.checkpoint_at, r.last_error, r.created_at, r.updated_at
FROM agent_task_runs r JOIN agent_tasks t ON t.id=r.task_id
WHERE t.status IN ('queued','running','waiting') ORDER BY r.created_at, r.task_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentTaskRun{}
	for rows.Next() {
		run, err := scanAgentTaskRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// GetAgentTaskRun 读取任务队列行；不存在时返回 sql.ErrNoRows。
func (s *Store) GetAgentTaskRun(taskID string) (AgentTaskRun, error) {
	run, err := scanAgentTaskRun(s.db.QueryRow(`SELECT task_id, user_id, status, lease_owner, lease_until, heartbeat_at, attempts, max_attempts, paying, checkpoint_json, checkpoint_round, checkpoint_at, last_error, created_at, updated_at FROM agent_task_runs WHERE task_id=?`, taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return run, sql.ErrNoRows
	}
	return run, err
}

func scanAgentTaskRun(sc interface{ Scan(dest ...any) error }) (AgentTaskRun, error) {
	var r AgentTaskRun
	var paying int
	err := sc.Scan(&r.TaskID, &r.UserID, &r.Status, &r.LeaseOwner, &r.LeaseUntil, &r.HeartbeatAt, &r.Attempts, &r.MaxAttempts, &paying, &r.CheckpointJSON, &r.CheckpointRound, &r.CheckpointAt, &r.LastError, &r.CreatedAt, &r.UpdatedAt)
	r.Paying = paying != 0
	return r, err
}

// SaveAgentTaskCheckpoint 只有持有租约的执行者才能保存断点，避免被接管后的旧进程覆盖新状态。
func (s *Store) SaveAgentTaskCheckpoint(taskID, owner string, round int, data []byte) error {
	now := time.Now().Unix()
	res, err := s.db.Exec(`UPDATE agent_task_runs SET checkpoint_json=?, checkpoint_round=?, checkpoint_at=?, updated_at=? WHERE task_id=? AND lease_owner=? AND status IN ('running','waiting')`,
		string(data), round, now, now, taskID, owner)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("任务租约已失效，无法保存断点")
	}
	return nil
}

// MarkAgentTaskInterrupted 把无法自动恢复的任务明确标为失败并写入原因，保留工作区和事件供用户续做。
func (s *Store) MarkAgentTaskInterrupted(taskID, msg string) error {
	now := time.Now().Unix()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE agent_tasks SET status='error', error=?, updated_at=?, finished_at=? WHERE id=? AND status IN ('queued','running','waiting')`, msg, now, now, taskID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE agent_task_runs SET status='error', last_error=?, lease_owner='', lease_until=0, checkpoint_json='', updated_at=? WHERE task_id=? AND status IN ('queued','running','waiting')`, msg, now, taskID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE agent_events SET status='error', done_at=? WHERE task_id=? AND status IN ('running','waiting')`, now, taskID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	notifyAgentChange(taskID)
	return nil
}

// StartAgentToolCall 记录工具调用开始（幂等：已存在的账本行不覆盖）。
func (s *Store) StartAgentToolCall(taskID, callKey string, round int, toolName, argsJSON string) error {
	now := time.Now().Unix()
	_, err := s.db.Exec(`INSERT OR IGNORE INTO agent_tool_calls(task_id, call_key, round, tool_name, args_json, status, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		taskID, callKey, round, toolName, argsJSON, "pending", now, now)
	return err
}

// FinishAgentToolCall 写入工具调用结果；只从 pending 迁移，避免覆盖已完成记录。
func (s *Store) FinishAgentToolCall(taskID, callKey, status, output string, isError bool) error {
	if status != "done" && status != "interrupted" {
		status = "done"
	}
	e := 0
	if isError {
		e = 1
	}
	_, err := s.db.Exec(`UPDATE agent_tool_calls SET status=?, output=?, is_error=?, updated_at=? WHERE task_id=? AND call_key=? AND status='pending'`,
		status, output, e, time.Now().Unix(), taskID, callKey)
	return err
}

// GetAgentToolCall 读取账本；不存在时返回 sql.ErrNoRows。
func (s *Store) GetAgentToolCall(taskID, callKey string) (AgentToolCall, error) {
	var c AgentToolCall
	var isErr int
	err := s.db.QueryRow(`SELECT task_id, call_key, round, tool_name, args_json, status, output, is_error, created_at, updated_at FROM agent_tool_calls WHERE task_id=? AND call_key=?`, taskID, callKey).
		Scan(&c.TaskID, &c.CallKey, &c.Round, &c.ToolName, &c.ArgsJSON, &c.Status, &c.Output, &isErr, &c.CreatedAt, &c.UpdatedAt)
	c.IsError = isErr != 0
	return c, err
}

// MarkAgentEventsInterrupted 恢复前把上次进程遗留的 running/waiting 事件标成中断，保留历史但不让界面一直转圈。
func (s *Store) MarkAgentEventsInterrupted(taskID, msg string) error {
	now := time.Now().Unix()
	_, err := s.db.Exec(`UPDATE agent_events SET status='error', output=CASE WHEN COALESCE(output,'')='' THEN ? ELSE output END, done_at=? WHERE task_id=? AND status IN ('running','waiting')`, msg, now, taskID)
	if err == nil {
		notifyAgentChange(taskID)
	}
	return err
}

// PruneAgentToolCalls 只保留最近任务（与工作区快照同一批）的工具账本，避免已完成任务长期占用数据库。
func (s *Store) PruneAgentToolCalls(keepTaskIDs []string) error {
	if len(keepTaskIDs) == 0 {
		return nil
	}
	ph := make([]string, len(keepTaskIDs))
	args := make([]any, len(keepTaskIDs))
	for i, id := range keepTaskIDs {
		ph[i] = "?"
		args[i] = id
	}
	// 仍处于运行态的旧任务即使掉出最近 20 条列表也必须保留账本，否则恢复时会误重放改动类工具。
	_, err := s.db.Exec(`DELETE FROM agent_tool_calls WHERE task_id NOT IN (`+strings.Join(ph, ",")+`) AND task_id NOT IN (SELECT id FROM agent_tasks WHERE status IN ('queued','running','waiting'))`, args...)
	return err
}
