// badseed-ops 是本地运维工具：在服务器上执行备份恢复演练与 SQLite 热查询执行计划审计。
package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"badseed.local/internal/store"
	"badseed.local/internal/version"
	_ "modernc.org/sqlite"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "用法: badseed-ops <backup-drill|db-audit|version> [参数]")
		os.Exit(2)
	}
	var code int
	switch os.Args[1] {
	case "backup-drill":
		code = backupDrill(os.Args[2:])
	case "db-audit":
		code = dbAudit(os.Args[2:])
	case "version":
		fmt.Println("badseed-ops " + version.Version)
		code = 0
	default:
		fmt.Fprintln(os.Stderr, "未知子命令:", os.Args[1])
		code = 2
	}
	os.Exit(code)
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func backupDrill(args []string) int {
	fs := flag.NewFlagSet("backup-drill", flag.ContinueOnError)
	file := fs.String("file", "", "指定备份文件（.db.gz），留空则检查最新备份")
	dir := fs.String("dir", "/opt/badseed-v2/data/backups", "备份目录")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	path := *file
	if path == "" {
		p, ok := store.LatestBackup(*dir)
		if !ok {
			printJSON(map[string]any{"ok": false, "error": "备份目录中没有备份文件"})
			return 1
		}
		path = p
	}
	res, err := store.VerifyBackupFile(path)
	out := map[string]any{"file": path, "result": res}
	if err != nil {
		out["ok"] = false
		out["error"] = err.Error()
		printJSON(out)
		return 1
	}
	out["ok"] = res.OK
	printJSON(out)
	if !res.OK {
		return 1
	}
	return 0
}

type planCheck struct {
	Name   string   `json:"name"`
	Query  string   `json:"query"`
	OK     bool     `json:"ok"`
	Detail []string `json:"detail"`
}

type dbAuditResult struct {
	OK          bool            `json:"ok"`
	QuickCheck  string          `json:"quick_check"`
	ForeignKeys int             `json:"foreign_key_violations"`
	Indexes     map[string]bool `json:"indexes"`
	Plans       []planCheck     `json:"plans"`
	Error       string          `json:"error,omitempty"`
}

var expectedIndexes = []string{
	"idx_memories_user",
	"idx_pending_tool_user",
	"idx_feedback_status",
	"idx_sessions_project",
	"idx_sessions_user",
	"idx_messages_session",
	"idx_exam_reminders_user",
}

func dbAudit(args []string) int {
	fs := flag.NewFlagSet("db-audit", flag.ContinueOnError)
	dbPath := fs.String("db", "/opt/badseed-v2/data/badseed.db", "SQLite 数据库路径（只读打开）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	out := dbAuditResult{Indexes: map[string]bool{}}
	abs := *dbPath
	db, err := sql.Open("sqlite", "file:"+abs+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		out.Error = err.Error()
		printJSON(out)
		return 1
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := db.QueryRow(`PRAGMA quick_check`).Scan(&out.QuickCheck); err != nil {
		out.Error = "快速检查失败：" + err.Error()
		printJSON(out)
		return 1
	}
	if out.QuickCheck != "ok" {
		out.Error = "快速检查未通过：" + out.QuickCheck
		printJSON(out)
		return 1
	}
	fkRows, err := db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		out.Error = "外键检查失败：" + err.Error()
		printJSON(out)
		return 1
	}
	for fkRows.Next() {
		out.ForeignKeys++
	}
	fkRows.Close()
	have := map[string]bool{}
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='index'`)
	if err == nil {
		for rows.Next() {
			var name string
			if rows.Scan(&name) == nil {
				have[name] = true
			}
		}
		rows.Close()
	}
	indexesOK := true
	for _, name := range expectedIndexes {
		out.Indexes[name] = have[name]
		if !have[name] {
			indexesOK = false
		}
	}
	queries := []struct {
		name string
		sql  string
		args []any
	}{
		{"memories_user", `SELECT id FROM memories WHERE user_id=? ORDER BY created_at DESC LIMIT 20`, []any{1}},
		{"pending_tool_user", `SELECT id FROM pending_tool_actions WHERE user_id=? AND status=? ORDER BY id DESC LIMIT 20`, []any{1, "pending"}},
		{"feedback_status", `SELECT id FROM feedback WHERE status=? ORDER BY created_at DESC LIMIT 20`, []any{"open"}},
		{"sessions_project", `SELECT id FROM sessions WHERE user_id=? AND project_id=? ORDER BY updated_at DESC LIMIT 20`, []any{1, "p"}},
		{"sessions_user", `SELECT id FROM sessions WHERE user_id=? ORDER BY updated_at DESC LIMIT 20`, []any{1}},
		{"messages_session", `SELECT id FROM messages WHERE session_id=? ORDER BY id LIMIT 50`, []any{"s"}},
		{"exam_reminders_user", `SELECT id FROM exam_reminders WHERE user_id=? AND batch_id=?`, []any{1, "b"}},
	}
	plansOK := true
	for _, q := range queries {
		check := planCheck{Name: q.name, Query: q.sql}
		prows, perr := db.Query(`EXPLAIN QUERY PLAN `+q.sql, q.args...)
		if perr != nil {
			out.Error = q.name + ": " + perr.Error()
			printJSON(out)
			return 1
		}
		used := false
		for prows.Next() {
			var id, parent, notused int
			var detail string
			if prows.Scan(&id, &parent, &notused, &detail) == nil {
				check.Detail = append(check.Detail, detail)
				if strings.Contains(detail, "USING INDEX") || strings.Contains(detail, "USING COVERING INDEX") {
					used = true
				}
			}
		}
		prows.Close()
		check.OK = used
		if !used {
			plansOK = false
		}
		out.Plans = append(out.Plans, check)
	}
	out.OK = out.ForeignKeys == 0 && indexesOK && plansOK
	if !out.OK {
		out.Error = "索引、外键或执行计划审计未通过"
	}
	printJSON(out)
	if !out.OK {
		return 1
	}
	return 0
}
