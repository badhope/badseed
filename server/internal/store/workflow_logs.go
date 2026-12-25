package store

import "strings"

// WorkflowStepLog is one attempt-level step log. It is the auditable record behind the workflow
// result cards: start/end, duration, model, token usage, cost, status, and failure/skip reason.
type WorkflowStepLog struct {
	ID               int64  `json:"id"`
	RunID            int64  `json:"run_id"`
	WorkflowID       int64  `json:"workflow_id"`
	UserID           int64  `json:"-"`
	StepIndex        int    `json:"step_index"`
	StepID           string `json:"step_id"`
	Attempt          int    `json:"attempt"`
	Status           string `json:"status"` // done | error | cancelled | skipped
	TaskID           string `json:"task_id,omitempty"`
	SessionID        string `json:"session_id,omitempty"`
	Model            string `json:"model,omitempty"`
	PromptTokens     int    `json:"prompt_tokens,omitempty"`
	CompletionTokens int    `json:"completion_tokens,omitempty"`
	CostMicro        int64  `json:"cost_micro,omitempty"`
	StartedAt        int64  `json:"started_at,omitempty"`
	FinishedAt       int64  `json:"finished_at,omitempty"`
	DurationMs       int64  `json:"duration_ms,omitempty"`
	Error            string `json:"error,omitempty"`
	Reason           string `json:"reason,omitempty"`
	CreatedAt        int64  `json:"created_at"`
}

func (s *Store) AddWorkflowStepLog(l WorkflowStepLog) (int64, error) {
	if l.CreatedAt == 0 {
		l.CreatedAt = l.FinishedAt
	}
	if l.CreatedAt == 0 {
		l.CreatedAt = l.StartedAt
	}
	res, err := s.db.Exec(`INSERT INTO workflow_step_logs(run_id, workflow_id, user_id, step_index, step_id, attempt, status, task_id, session_id, model, prompt_tokens, completion_tokens, cost_micro, started_at, finished_at, duration_ms, error, reason, created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		l.RunID, l.WorkflowID, l.UserID, l.StepIndex, l.StepID, l.Attempt, l.Status, l.TaskID, l.SessionID, l.Model, l.PromptTokens, l.CompletionTokens, l.CostMicro, l.StartedAt, l.FinishedAt, l.DurationMs, l.Error, l.Reason, l.CreatedAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) ListWorkflowStepLogs(userID, runID int64) ([]WorkflowStepLog, error) {
	rows, err := s.db.Query(`SELECT id, run_id, workflow_id, user_id, step_index, step_id, attempt, status, task_id, session_id, model, prompt_tokens, completion_tokens, cost_micro, started_at, finished_at, duration_ms, error, reason, created_at FROM workflow_step_logs WHERE user_id=? AND run_id=? ORDER BY step_index ASC, attempt ASC, id ASC`, userID, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkflowStepLog{}
	for rows.Next() {
		var l WorkflowStepLog
		if err := rows.Scan(&l.ID, &l.RunID, &l.WorkflowID, &l.UserID, &l.StepIndex, &l.StepID, &l.Attempt, &l.Status, &l.TaskID, &l.SessionID, &l.Model, &l.PromptTokens, &l.CompletionTokens, &l.CostMicro, &l.StartedAt, &l.FinishedAt, &l.DurationMs, &l.Error, &l.Reason, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SessionUsage aggregates model usage recorded for a step attempt's private session.
// Step tasks bill once when they exit, so one session maps to one step attempt.
func (s *Store) SessionUsage(userID int64, sessionID string) (promptTokens, completionTokens int, costMicro int64, err error) {
	if strings.TrimSpace(sessionID) == "" {
		return 0, 0, 0, nil
	}
	err = s.db.QueryRow(`SELECT IFNULL(SUM(prompt_tokens),0), IFNULL(SUM(completion_tokens),0), IFNULL(SUM(cost_micro),0) FROM usage_logs WHERE user_id=? AND session_id=?`, userID, sessionID).Scan(&promptTokens, &completionTokens, &costMicro)
	return
}
