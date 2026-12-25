package store

// migrateMemoryGovernance 为既有 memories / memory_candidates 补齐治理字段，并创建版本表。
// 老库通过 ADD COLUMN 平滑升级，旧的全局记忆自动归入 project_id=”、status='active'、confidence=1.0。
func (s *Store) migrateMemoryGovernance() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS memory_versions(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  memory_id INTEGER NOT NULL,
  action TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL DEFAULT 'long',
  text TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT '',
  confidence REAL NOT NULL DEFAULT 1.0,
  project_id TEXT NOT NULL DEFAULT '',
  source_session_id TEXT NOT NULL DEFAULT '',
  source_message_id INTEGER NOT NULL DEFAULT 0,
  source_label TEXT NOT NULL DEFAULT '',
  source_file_id TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_memver_mem ON memory_versions(memory_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_memver_user ON memory_versions(user_id, id DESC);`)
	if err != nil {
		return err
	}
	for _, q := range []string{
		`ALTER TABLE memories ADD COLUMN project_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE memories ADD COLUMN status TEXT NOT NULL DEFAULT 'active'`,
		`ALTER TABLE memories ADD COLUMN confidence REAL NOT NULL DEFAULT 1.0`,
		`ALTER TABLE memories ADD COLUMN source_session_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE memories ADD COLUMN source_message_id INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE memories ADD COLUMN source_label TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE memories ADD COLUMN source_file_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE memories ADD COLUMN archived_at INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE memory_candidates ADD COLUMN project_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE memory_candidates ADD COLUMN confidence REAL NOT NULL DEFAULT 0.75`,
		`ALTER TABLE memory_candidates ADD COLUMN source_session_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE memory_candidates ADD COLUMN source_message_id INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE memory_candidates ADD COLUMN source_label TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE memory_candidates ADD COLUMN source_file_id TEXT NOT NULL DEFAULT ''`,
	} {
		_, _ = s.db.Exec(q)
	}
	// 老库升级时，历史活跃条目统一保持 active；已归档/回收站为后续显式操作产生。
	_, _ = s.db.Exec(`UPDATE memories SET status='active' WHERE status IS NULL OR status=''`)
	return nil
}
