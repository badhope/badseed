package store

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type BackupInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	At   int64  `json:"at"`
}

// BackupNow 用 VACUUM INTO 生成一致性快照并 gzip，保留最近 14 份。返回备份文件名。
func (s *Store) BackupNow(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := "badseed-" + time.Now().Format("20060102-150405") + ".db.gz"
	tmp := filepath.Join(os.TempDir(), "bs-backup-"+NewID()[:8]+".db")
	_ = os.Remove(tmp)
	defer os.Remove(tmp)
	if _, err := s.db.Exec(`VACUUM INTO '` + strings.ReplaceAll(tmp, "'", "''") + `'`); err != nil {
		return "", err
	}
	src, err := os.Open(tmp)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	gz := gzip.NewWriter(dst)
	if _, err := io.Copy(gz, src); err != nil {
		gz.Close()
		dst.Close()
		return "", err
	}
	if err := gz.Close(); err != nil {
		dst.Close()
		return "", err
	}
	if err := dst.Close(); err != nil {
		return "", err
	}
	// 清理旧备份
	_, _ = PruneBackups(dir, 14)
	return name, nil
}

// PruneBackups 只保留最近 keep 份备份，返回删除的文件名列表（按文件名倒序即时间倒序）。
func PruneBackups(dir string, keep int) ([]string, error) {
	if keep <= 0 {
		keep = 14
	}
	list, err := ListBackups(dir)
	if err != nil {
		return nil, err
	}
	removed := []string{}
	for i := keep; i < len(list); i++ {
		if err := os.Remove(filepath.Join(dir, list[i].Name)); err == nil {
			removed = append(removed, list[i].Name)
		}
	}
	return removed, nil
}

func ListBackups(dir string) ([]BackupInfo, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BackupInfo{}, nil
		}
		return nil, err
	}
	out := []BackupInfo{}
	for _, e := range ents {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "badseed-") || !strings.HasSuffix(e.Name(), ".db.gz") {
			continue
		}
		if fi, err := e.Info(); err == nil {
			out = append(out, BackupInfo{Name: e.Name(), Size: fi.Size(), At: fi.ModTime().Unix()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// ExportUser 汇总某用户的全部数据（不含其他用户与系统表），用于数据导出。
func (s *Store) ExportUser(userID int64) (map[string]any, error) {
	out := map[string]any{}
	u, err := s.GetUserByID(userID)
	if err != nil {
		return nil, err
	}
	out["account"] = map[string]any{"email": u.Email, "tier": u.Tier, "created_at": u.CreatedAt}
	doc, _ := s.GetMemoryDoc(userID)
	out["about_me"] = doc
	mems, _ := s.ListMemories(userID)
	out["memories"] = nonNilSlice(mems)
	rems, _ := s.ListReminders(userID)
	out["reminders"] = nonNilSlice(rems)
	ws, _ := s.ListWatches(userID)
	out["watches"] = nonNilSlice(ws)
	jobs, _ := s.ListAIJobs(userID)
	out["ai_jobs"] = nonNilSlice(jobs)
	out["notifications"] = s.rowsJSON(`SELECT text, read, created_at FROM notifications WHERE user_id=? ORDER BY id`, userID)
	out["files"] = s.rowsJSON(`SELECT id, name, kind, size, created_at FROM user_files WHERE user_id=? ORDER BY created_at`, userID)
	out["assistants"] = s.rowsJSON(`SELECT id, name, emoji, description, system_prompt, category, created_at FROM assistants WHERE user_id=? ORDER BY id`, userID)
	sess := s.rowsJSON(`SELECT id, title, model_id, pinned, created_at, updated_at FROM sessions WHERE user_id=? ORDER BY created_at`, userID)
	// 每个会话附上消息
	rows, err := s.db.Query(`SELECT id FROM sessions WHERE user_id=? ORDER BY created_at`, userID)
	if err == nil {
		var ids []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		msgsBy := map[string]any{}
		for _, id := range ids {
			msgsBy[id] = s.rowsJSON(`SELECT role, content, model, created_at FROM messages WHERE session_id=? ORDER BY id`, id)
		}
		for _, it := range sess {
			if m, ok := it.(map[string]any); ok {
				if id, ok := m["id"].(string); ok {
					m["messages"] = msgsBy[id]
				}
			}
		}
	}
	out["sessions"] = sess
	return out, nil
}

func nonNilSlice[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

// rowsJSON 把查询结果转成 []map[string]any（单连接下需先读完再返回）。
func (s *Store) rowsJSON(query string, args ...any) []any {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return []any{}
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if rows.Scan(ptrs...) != nil {
			continue
		}
		m := map[string]any{}
		for i, c := range cols {
			v := vals[i]
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			m[c] = v
		}
		out = append(out, m)
	}
	return out
}

// DeleteUserData 注销账号：删除该用户所有业务数据（保留全站审计日志中的匿名统计不删，但清除个人关联字段）。
func (s *Store) DeleteUserData(userID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// 先把主键捞齐：会话、任务、批改批次，后面按它们清关联表，避免留下孤儿行。
	collect := func(query string, args ...any) []string {
		rows, err := tx.Query(query, args...)
		if err != nil {
			return nil
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var v string
			if rows.Scan(&v) == nil && v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	sessIDs := collect(`SELECT id FROM sessions WHERE user_id=?`, userID)
	taskIDs := collect(`SELECT id FROM agent_tasks WHERE user_id=?`, userID)
	batchIDs := collect(`SELECT id FROM exam_batches WHERE user_id=?`, userID)

	columnsOf := func(table string) map[string]bool {
		out := map[string]bool{}
		rows, err := tx.Query(`PRAGMA table_info("` + table + `")`)
		if err != nil {
			return out
		}
		defer rows.Close()
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt any
			if rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk) == nil {
				out[name] = true
			}
		}
		return out
	}
	tables, err := func() ([]string, error) {
		rows, err := tx.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				out = append(out, n)
			}
		}
		return out, nil
	}()
	if err != nil {
		return err
	}

	// 所有带 user_id 的表直接清掉（users 本身留到最后）。
	for _, t := range tables {
		if t == "users" {
			continue
		}
		cols := columnsOf(t)
		if cols["user_id"] {
			if _, err := tx.Exec(`DELETE FROM "`+t+`" WHERE user_id=?`, userID); err != nil {
				return fmt.Errorf("cleanup %s: %w", t, err)
			}
		}
	}
	// 靠 session_id / task_id / batch_id 挂在上面的子表。
	inClause := func(ids []string) (string, []any) {
		if len(ids) == 0 {
			return "", nil
		}
		ph := make([]string, len(ids))
		args := make([]any, len(ids))
		for i, id := range ids {
			ph[i] = "?"
			args[i] = id
		}
		return " IN (" + strings.Join(ph, ",") + ")", args
	}
	type rel struct {
		col string
		ids []string
	}
	for _, r := range []rel{{"session_id", sessIDs}, {"task_id", taskIDs}, {"batch_id", batchIDs}} {
		if len(r.ids) == 0 {
			continue
		}
		for _, t := range tables {
			if t == "users" {
				continue
			}
			cols := columnsOf(t)
			if !cols[r.col] {
				continue
			}
			// 已经有 user_id 的表上面清过了，避免重复
			if cols["user_id"] {
				continue
			}
			clause, args := inClause(r.ids)
			if clause == "" {
				continue
			}
			if _, err := tx.Exec(`DELETE FROM "`+t+`" WHERE `+r.col+clause, args...); err != nil {
				return fmt.Errorf("cleanup %s: %w", t, err)
			}
		}
	}
	if _, err := tx.Exec(`UPDATE usage_logs SET session_id='', provider_id='' WHERE user_id=?`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM users WHERE id=?`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// PurgeIdleGuests 清理长期不用的游客账号：游客注册表按浏览器生成，
// 不清理会一直堆积（本地库里已经有几十个空账号），也把他们的会话一并删掉。
// 只动 @guest.local，且要求最近一次会话早于 idleDays 天，或者干脆没有会话。
func (s *Store) PurgeIdleGuests(idleDays int) ([]int64, error) {
	if idleDays <= 0 {
		idleDays = 30
	}
	cutoff := time.Now().Add(-time.Duration(idleDays) * 24 * time.Hour).Unix()
	rows, err := s.db.Query(`SELECT id FROM users WHERE email LIKE '%@guest.local'`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	var purged []int64
	for _, id := range ids {
		var last int64
		_ = s.db.QueryRow(`SELECT COALESCE(MAX(updated_at),0) FROM sessions WHERE user_id=?`, id).Scan(&last)
		// 从没建过会话的空游客账号立刻回收；有内容的按 30 天无活动回收。
		if last > cutoff {
			continue
		}
		if err := s.DeleteUserData(id); err != nil {
			continue
		}
		purged = append(purged, id)
	}
	return purged, nil
}
