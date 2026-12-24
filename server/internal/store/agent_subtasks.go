package store

import (
	"strings"
	"time"
)

// AgentSubtask 是主智能体通过 task 工具启动的子智能体任务，持久化以便刷新后仍能查看任务树与结果。
type AgentSubtask struct {
	ID               string `json:"id"`
	UserID           int64  `json:"user_id,omitempty"`
	ParentTaskID     string `json:"parent_task_id"`
	Description      string `json:"description,omitempty"`
	Prompt           string `json:"-"`
	Mode             string `json:"mode"` // read | write
	Model            string `json:"model,omitempty"`
	ModelName        string `json:"model_name,omitempty"`
	MaxRounds        int    `json:"max_rounds,omitempty"`
	Status           string `json:"status"` // queued | running | done | error | cancelled
	Result           string `json:"result,omitempty"`
	Error            string `json:"error,omitempty"`
	Rounds           int    `json:"rounds,omitempty"`
	PromptTokens     int    `json:"prompt_tokens,omitempty"`
	CompletionTokens int    `json:"completion_tokens,omitempty"`
	CreatedAt        int64  `json:"created_at"`
	StartedAt        int64  `json:"started_at,omitempty"`
	FinishedAt       int64  `json:"finished_at,omitempty"`
}

func (s *Store) ensureAgentSubtasksSchema() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS agent_subtasks(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, parent_task_id TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '', prompt TEXT NOT NULL DEFAULT '',
  mode TEXT NOT NULL DEFAULT 'read', model TEXT NOT NULL DEFAULT '', model_name TEXT NOT NULL DEFAULT '',
  max_rounds INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'queued',
  result TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', rounds INTEGER NOT NULL DEFAULT 0,
  prompt_tokens INTEGER NOT NULL DEFAULT 0, completion_tokens INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL, started_at INTEGER NOT NULL DEFAULT 0, finished_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_agent_subtasks_parent ON agent_subtasks(parent_task_id, created_at);
CREATE INDEX IF NOT EXISTS idx_agent_subtasks_user ON agent_subtasks(user_id, created_at DESC);
`)
	return err
}

// CreateAgentSubtask 新建一个排队中的后台子智能体任务。
func (s *Store) CreateAgentSubtask(userID int64, parentTaskID, description, prompt, mode, model, modelName string, maxRounds int) (AgentSubtask, error) {
	now := time.Now().Unix()
	if mode != "write" {
		mode = "read"
	}
	sub := AgentSubtask{
		ID: NewID(), UserID: userID, ParentTaskID: parentTaskID, Description: description, Prompt: prompt,
		Mode: mode, Model: model, ModelName: modelName, MaxRounds: maxRounds, Status: "queued",
		CreatedAt: now,
	}
	_, err := s.db.Exec(`INSERT INTO agent_subtasks(id, user_id, parent_task_id, description, prompt, mode, model, model_name, max_rounds, status, created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		sub.ID, sub.UserID, sub.ParentTaskID, sub.Description, sub.Prompt, sub.Mode, sub.Model, sub.ModelName, sub.MaxRounds, sub.Status, sub.CreatedAt)
	return sub, err
}

// StartAgentSubtask 把子任务从排队切到运行中。
func (s *Store) StartAgentSubtask(id string) error {
	now := time.Now().Unix()
	_, err := s.db.Exec(`UPDATE agent_subtasks SET status='running', started_at=?, finished_at=0 WHERE id=? AND status='queued'`, now, id)
	return err
}

// FinishAgentSubtask 写入子任务最终状态、结果、轮次与 token 用量；终态只写一次，避免取消后被后到的结果覆盖。
func (s *Store) FinishAgentSubtask(id, status, result, errText string, rounds, promptTokens, completionTokens int) error {
	if status != "done" && status != "error" && status != "cancelled" {
		status = "error"
	}
	now := time.Now().Unix()
	res, err := s.db.Exec(`UPDATE agent_subtasks SET status=?, result=?, error=?, rounds=?, prompt_tokens=?, completion_tokens=?, finished_at=? WHERE id=? AND status IN ('queued','running')`,
		status, result, errText, rounds, promptTokens, completionTokens, now, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	var parent string
	_ = s.db.QueryRow(`SELECT parent_task_id FROM agent_subtasks WHERE id=?`, id).Scan(&parent)
	if parent != "" {
		notifyAgentChange(parent)
	}
	return nil
}

func scanAgentSubtask(sc interface{ Scan(...any) error }) (AgentSubtask, error) {
	var sub AgentSubtask
	err := sc.Scan(&sub.ID, &sub.UserID, &sub.ParentTaskID, &sub.Description, &sub.Prompt, &sub.Mode, &sub.Model, &sub.ModelName,
		&sub.MaxRounds, &sub.Status, &sub.Result, &sub.Error, &sub.Rounds, &sub.PromptTokens, &sub.CompletionTokens,
		&sub.CreatedAt, &sub.StartedAt, &sub.FinishedAt)
	return sub, err
}

const agentSubtaskCols = `id, user_id, parent_task_id, description, prompt, mode, model, model_name, max_rounds, status, result, error, rounds, prompt_tokens, completion_tokens, created_at, started_at, finished_at`

// GetAgentSubtask 按用户与 ID 读取子任务，避免越权访问其他用户的子任务。
func (s *Store) GetAgentSubtask(userID int64, id string) (AgentSubtask, error) {
	row := s.db.QueryRow(`SELECT `+agentSubtaskCols+` FROM agent_subtasks WHERE user_id=? AND id=?`, userID, id)
	return scanAgentSubtask(row)
}

// ListAgentSubtasks 列出某个主任务下的全部子智能体，按创建顺序返回。
func (s *Store) ListAgentSubtasks(parentTaskID string) ([]AgentSubtask, error) {
	rows, err := s.db.Query(`SELECT `+agentSubtaskCols+` FROM agent_subtasks WHERE parent_task_id=? ORDER BY rowid ASC`, parentTaskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentSubtask{}
	for rows.Next() {
		sub, scanErr := scanAgentSubtask(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

// ListAgentSubtasksByParentIDs 批量加载多个主任务的子智能体，供任务列表一次渲染任务树。
func (s *Store) ListAgentSubtasksByParentIDs(userID int64, parentIDs []string) (map[string][]AgentSubtask, error) {
	out := map[string][]AgentSubtask{}
	if len(parentIDs) == 0 {
		return out, nil
	}
	if len(parentIDs) > 100 {
		parentIDs = parentIDs[:100]
	}
	ph := make([]string, len(parentIDs))
	args := make([]any, 0, len(parentIDs)+1)
	args = append(args, userID)
	for i, id := range parentIDs {
		ph[i] = "?"
		args = append(args, id)
	}
	rows, err := s.db.Query(`SELECT `+agentSubtaskCols+` FROM agent_subtasks WHERE user_id=? AND parent_task_id IN (`+strings.Join(ph, ",")+`) ORDER BY rowid ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		sub, scanErr := scanAgentSubtask(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out[sub.ParentTaskID] = append(out[sub.ParentTaskID], sub)
	}
	return out, rows.Err()
}

// ActiveAgentSubtasks 返回某个主任务仍在排队或运行的子智能体，用于主任务结束/取消时统一收尾。
func (s *Store) ActiveAgentSubtasks(parentTaskID string) ([]AgentSubtask, error) {
	rows, err := s.db.Query(`SELECT `+agentSubtaskCols+` FROM agent_subtasks WHERE parent_task_id=? AND status IN ('queued','running') ORDER BY rowid ASC`, parentTaskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentSubtask{}
	for rows.Next() {
		sub, scanErr := scanAgentSubtask(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

// closeStaleAgentSubtasks 在服务启动时把上次进程遗留的活跃子任务标记为中断，避免前端一直显示运行中。
func (s *Store) closeStaleAgentSubtasks() {
	now := time.Now().Unix()
	rows, err := s.db.Query(`SELECT DISTINCT parent_task_id FROM agent_subtasks WHERE status IN ('queued','running')`)
	if err == nil {
		var parents []string
		for rows.Next() {
			var p string
			if rows.Scan(&p) == nil && p != "" {
				parents = append(parents, p)
			}
		}
		_ = rows.Close()
		_, _ = s.db.Exec(`UPDATE agent_subtasks SET status='error', error='服务重启，子智能体已中断', finished_at=? WHERE status IN ('queued','running')`, now)
		for _, p := range parents {
			notifyAgentChange(p)
		}
		return
	}
	_, _ = s.db.Exec(`UPDATE agent_subtasks SET status='error', error='服务重启，子智能体已中断', finished_at=? WHERE status IN ('queued','running')`, now)
}
