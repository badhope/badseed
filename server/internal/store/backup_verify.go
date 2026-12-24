package store

import (
	"compress/gzip"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

type BackupVerifyResult struct {
	OK          bool   `json:"ok"`
	Integrity   string `json:"integrity"`
	QuickCheck  string `json:"quick_check"`
	ForeignKeys int    `json:"foreign_key_violations"`
	Tables      int    `json:"tables"`
	Users       int64  `json:"users"`
	Sessions    int64  `json:"sessions"`
	Messages    int64  `json:"messages"`
	AgentTasks  int64  `json:"agent_tasks"`
	ExamBatches int64  `json:"exam_batches"`
	Memories    int64  `json:"memories"`
	SizeBytes   int64  `json:"size_bytes"`
	Error       string `json:"error,omitempty"`
}

// VerifyBackupFile 解压备份到临时目录，用 SQLite 打开做 integrity_check 并核对核心表与行数，
// 确认备份真的可恢复，而不只是文件存在。不会改动线上数据库。
func VerifyBackupFile(gzPath string) (BackupVerifyResult, error) {
	res := BackupVerifyResult{}
	fi, err := os.Stat(gzPath)
	if err != nil {
		return res, err
	}
	res.SizeBytes = fi.Size()
	f, err := os.Open(gzPath)
	if err != nil {
		return res, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return res, fmt.Errorf("备份不是合法 gzip：%w", err)
	}
	defer gz.Close()
	tmp, err := os.CreateTemp("", "bs-verify-*.db")
	if err != nil {
		return res, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	// 限制解压体积，避免损坏或恶意备份耗尽磁盘。
	limit := int64(4 << 30)
	n, err := io.Copy(tmp, io.LimitReader(gz, limit+1))
	if err != nil {
		tmp.Close()
		return res, fmt.Errorf("解压备份失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return res, err
	}
	if n > limit {
		return res, fmt.Errorf("备份解压后超过 4GB 上限")
	}
	db, err := sql.Open("sqlite", tmpPath)
	if err != nil {
		return res, fmt.Errorf("打开备份失败：%w", err)
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil {
		res.Error = err.Error()
		return res, fmt.Errorf("完整性检查失败：%w", err)
	}
	res.Integrity = integrity
	if integrity != "ok" {
		res.Error = integrity
		return res, fmt.Errorf("备份完整性检查未通过：%s", integrity)
	}
	var quick string
	if err := db.QueryRow(`PRAGMA quick_check`).Scan(&quick); err != nil {
		res.Error = err.Error()
		return res, fmt.Errorf("快速检查失败：%w", err)
	}
	res.QuickCheck = quick
	if quick != "ok" {
		res.Error = quick
		return res, fmt.Errorf("备份快速检查未通过：%s", quick)
	}
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		return res, err
	}
	present := map[string]bool{}
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			present[name] = true
			res.Tables++
		}
	}
	rows.Close()
	for _, must := range []string{"users", "sessions", "messages", "agent_tasks", "agent_events", "exam_batches"} {
		if !present[must] {
			res.Error = "缺少核心表：" + must
			return res, fmt.Errorf("%s", res.Error)
		}
	}
	fkRows, err := db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		res.Error = err.Error()
		return res, fmt.Errorf("外键检查失败：%w", err)
	}
	for fkRows.Next() {
		res.ForeignKeys++
	}
	fkRows.Close()
	if res.ForeignKeys > 0 {
		res.Error = fmt.Sprintf("存在 %d 条外键不一致记录", res.ForeignKeys)
		return res, fmt.Errorf("%s", res.Error)
	}
	count := func(table string) int64 {
		var c int64
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&c); err != nil {
			res.Error = fmt.Sprintf("读取 %s 行数失败：%v", table, err)
			return -1
		}
		return c
	}
	res.Users = count("users")
	res.Sessions = count("sessions")
	res.Messages = count("messages")
	res.AgentTasks = count("agent_tasks")
	res.ExamBatches = count("exam_batches")
	res.Memories = count("memories")
	if res.Users < 0 || res.Sessions < 0 || res.Messages < 0 || res.AgentTasks < 0 || res.ExamBatches < 0 || res.Memories < 0 {
		return res, fmt.Errorf("%s", res.Error)
	}
	// 抽样读取主键，确认核心表不只行数存在、内容也可读。
	for _, sample := range []string{
		`SELECT id FROM users ORDER BY id LIMIT 1`,
		`SELECT id FROM sessions ORDER BY created_at DESC LIMIT 1`,
		`SELECT id FROM messages ORDER BY id DESC LIMIT 1`,
		`SELECT id FROM agent_tasks ORDER BY created_at DESC LIMIT 1`,
		`SELECT id FROM exam_batches ORDER BY created_at DESC LIMIT 1`,
	} {
		var id any
		if err := db.QueryRow(sample).Scan(&id); err != nil && err != sql.ErrNoRows {
			res.Error = "抽样读取失败：" + err.Error()
			return res, fmt.Errorf("抽样读取失败：%w", err)
		}
	}
	res.OK = true
	return res, nil
}

// LatestBackup 返回备份目录里最新的一份完整路径（按文件名倒序，与 ListBackups 一致）。
func LatestBackup(dir string) (string, bool) {
	list, err := ListBackups(dir)
	if err != nil || len(list) == 0 {
		return "", false
	}
	return filepath.Join(dir, list[0].Name), true
}
