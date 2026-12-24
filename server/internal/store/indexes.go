package store

// migrateIndexes 补齐高频筛选列上的索引；全部使用 IF NOT EXISTS，可重复执行。
func (s *Store) migrateIndexes() error {
	_, err := s.db.Exec(`
CREATE INDEX IF NOT EXISTS idx_memories_user ON memories(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_pending_tool_user ON pending_tool_actions(user_id, status, id DESC);
CREATE INDEX IF NOT EXISTS idx_feedback_status ON feedback(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_project ON sessions(user_id, project_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_exam_reminders_user ON exam_reminders(user_id, batch_id);
`)
	return err
}
