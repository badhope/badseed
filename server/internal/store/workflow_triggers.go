package store

import (
	"database/sql"
	"errors"
	"time"
)

// WorkflowTriggerEvent records an inbound trigger attempt (webhook/watch/task) and provides
// idempotency keys plus lightweight trigger history. Dedupe rows are unique per workflow+source+key.
type WorkflowTriggerEvent struct {
	ID         int64
	WorkflowID int64
	UserID     int64
	Source     string
	DedupeKey  string
	Label      string
	Payload    string
	Status     string // claimed | started | skipped | failed
	RunID      int64
	Error      string
	CreatedAt  int64
}

func scanWorkflowTriggerEvent(sc interface{ Scan(...any) error }) (WorkflowTriggerEvent, error) {
	var ev WorkflowTriggerEvent
	err := sc.Scan(&ev.ID, &ev.WorkflowID, &ev.UserID, &ev.Source, &ev.DedupeKey, &ev.Label, &ev.Payload, &ev.Status, &ev.RunID, &ev.Error, &ev.CreatedAt)
	return ev, err
}

// ClaimWorkflowTriggerEvent atomically claims a dedupe key. When duplicate is true the existing
// event is returned so the caller can answer idempotently without starting another run.
func (s *Store) ClaimWorkflowTriggerEvent(workflowID, userID int64, source, dedupeKey, label, payload string, now int64) (WorkflowTriggerEvent, bool, error) {
	// Dedupe keys expire after 30 days; triggered runs themselves are kept.
	_, _ = s.db.Exec(`DELETE FROM workflow_trigger_events WHERE created_at < ?`, now-30*86400)
	res, err := s.db.Exec(`INSERT OR IGNORE INTO workflow_trigger_events(workflow_id, user_id, source, dedupe_key, label, payload, status, created_at) VALUES(?,?,?,?,?,?,?,?)`,
		workflowID, userID, source, dedupeKey, label, payload, "claimed", now)
	if err != nil {
		return WorkflowTriggerEvent{}, false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		id, _ := res.LastInsertId()
		return WorkflowTriggerEvent{ID: id, WorkflowID: workflowID, UserID: userID, Source: source, DedupeKey: dedupeKey, Label: label, Payload: payload, Status: "claimed", CreatedAt: now}, false, nil
	}
	ev, qerr := scanWorkflowTriggerEvent(s.db.QueryRow(`SELECT id, workflow_id, user_id, source, dedupe_key, label, payload, status, run_id, error, created_at FROM workflow_trigger_events WHERE workflow_id=? AND source=? AND dedupe_key=?`, workflowID, source, dedupeKey))
	if errors.Is(qerr, sql.ErrNoRows) {
		return WorkflowTriggerEvent{}, false, errors.New("触发去重记录读取失败")
	}
	return ev, true, qerr
}

func (s *Store) FinishWorkflowTriggerEvent(id int64, status string, runID int64, errText string) error {
	_, err := s.db.Exec(`UPDATE workflow_trigger_events SET status=?, run_id=?, error=? WHERE id=?`, status, runID, errText, id)
	return err
}

func (s *Store) DeleteWorkflowTriggerEvent(id int64) error {
	_, err := s.db.Exec(`DELETE FROM workflow_trigger_events WHERE id=?`, id)
	return err
}

// FindWorkflowByWebhookToken resolves an enabled webhook token. Disabled workflows are
// indistinguishable from unknown tokens to external callers.
func (s *Store) FindWorkflowByWebhookToken(token string) (Workflow, error) {
	w, err := scanWorkflow(s.db.QueryRow(`SELECT `+workflowCols+` FROM workflows WHERE webhook_token=? AND webhook_enabled=1 AND webhook_token!='' LIMIT 1`, token))
	if err != nil {
		return w, errors.New("该 Webhook 未启用或地址无效")
	}
	return w, nil
}

// RotateWorkflowWebhook replaces the webhook token and signing secret for an enabled workflow.
func (s *Store) RotateWorkflowWebhook(userID, id int64, token, secret string) (Workflow, error) {
	now := time.Now().Unix()
	res, err := s.db.Exec(`UPDATE workflows SET webhook_token=?, webhook_secret=?, updated_at=? WHERE id=? AND user_id=? AND webhook_enabled=1`, token, secret, now, id, userID)
	if err != nil {
		return Workflow{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Workflow{}, errors.New("请先启用 Webhook 后再重新生成")
	}
	return s.GetWorkflow(userID, id)
}

// ListWorkflowTriggerEvents returns recent trigger attempts (newest first) for diagnostics.
func (s *Store) ListWorkflowTriggerEvents(userID, workflowID int64, limit int) ([]WorkflowTriggerEvent, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.db.Query(`SELECT id, workflow_id, user_id, source, dedupe_key, label, payload, status, run_id, error, created_at FROM workflow_trigger_events WHERE user_id=? AND (?=0 OR workflow_id=?) ORDER BY id DESC LIMIT ?`, userID, workflowID, workflowID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkflowTriggerEvent{}
	for rows.Next() {
		ev, serr := scanWorkflowTriggerEvent(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
