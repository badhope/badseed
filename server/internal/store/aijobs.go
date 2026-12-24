package store

import (
	"errors"
	"time"
)

// AIJob 是一条「AI 定时简报」：按每天/工作日/每周固定时间，让模型跑一次提示词并把结果通知给用户。
type AIJob struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"-"`
	Title      string `json:"title"`
	Prompt     string `json:"prompt"`
	Model      string `json:"model"`
	Repeat     string `json:"repeat"` // daily | weekday | weekly
	Hour       int    `json:"hour"`
	Minute     int    `json:"minute"`
	NextAt     int64  `json:"next_at"`
	Enabled    bool   `json:"enabled"`
	LastRun    int64  `json:"last_run"`
	LastResult string `json:"last_result"`
	LastError  string `json:"last_error"`
	LastStatus string `json:"last_status"`
	CreatedAt  int64  `json:"created_at"`
}

func (s *Store) migrateAIJobs() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS ai_jobs(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, title TEXT NOT NULL, prompt TEXT NOT NULL,
  repeat TEXT NOT NULL DEFAULT 'daily', hour INTEGER NOT NULL DEFAULT 8, minute INTEGER NOT NULL DEFAULT 0,
  next_at INTEGER NOT NULL, enabled INTEGER NOT NULL DEFAULT 1,
  last_run INTEGER NOT NULL DEFAULT 0, last_result TEXT NOT NULL DEFAULT '', last_error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_ai_jobs_due ON ai_jobs(enabled, next_at);`)
	if err != nil {
		return err
	}
	_, _ = s.db.Exec(`ALTER TABLE ai_jobs ADD COLUMN model TEXT NOT NULL DEFAULT ''`)
	return nil
}

// NextAIJobRun 按北京时间计算下一次执行时间（严格晚于 from）。
func NextAIJobRun(repeat string, hour, minute int, from time.Time) int64 {
	cst := time.FixedZone("CST", 8*3600)
	base := from.In(cst)
	loc := time.Date(base.Year(), base.Month(), base.Day(), hour, minute, 0, 0, cst)
	if !loc.After(base) {
		loc = loc.AddDate(0, 0, 1)
	}
	for i := 0; i < 8; i++ {
		wd := loc.Weekday()
		if repeat == "weekday" && (wd == time.Saturday || wd == time.Sunday) {
			loc = loc.AddDate(0, 0, 1)
			continue
		}
		if repeat == "weekly" && wd != time.Monday {
			loc = loc.AddDate(0, 0, 1)
			continue
		}
		break
	}
	return loc.Unix()
}

func (s *Store) AddAIJob(userID int64, title, prompt, repeat string, hour, minute int, model string) (AIJob, error) {
	now := time.Now()
	next := NextAIJobRun(repeat, hour, minute, now)
	res, err := s.db.Exec(`INSERT INTO ai_jobs(user_id, title, prompt, repeat, hour, minute, next_at, enabled, model, created_at) VALUES(?,?,?,?,?,?,?,1,?,?)`,
		userID, title, prompt, repeat, hour, minute, next, model, now.Unix())
	if err != nil {
		return AIJob{}, err
	}
	id, _ := res.LastInsertId()
	return AIJob{ID: id, UserID: userID, Title: title, Prompt: prompt, Model: model, Repeat: repeat, Hour: hour, Minute: minute, NextAt: next, Enabled: true, CreatedAt: now.Unix()}, nil
}

func scanAIJob(sc interface{ Scan(...any) error }) (AIJob, error) {
	var j AIJob
	var en int
	err := sc.Scan(&j.ID, &j.UserID, &j.Title, &j.Prompt, &j.Model, &j.Repeat, &j.Hour, &j.Minute, &j.NextAt, &en, &j.LastRun, &j.LastResult, &j.LastError, &j.LastStatus, &j.CreatedAt)
	j.Enabled = en != 0
	return j, err
}

const aiJobCols = `id, user_id, title, prompt, IFNULL(model,''), repeat, hour, minute, next_at, enabled, last_run, last_result, last_error, IFNULL(last_status,''), created_at`

func (s *Store) ListAIJobs(userID int64) ([]AIJob, error) {
	rows, err := s.db.Query(`SELECT `+aiJobCols+` FROM ai_jobs WHERE user_id=? ORDER BY id DESC LIMIT 50`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AIJob{}
	for rows.Next() {
		j, err := scanAIJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) CountAIJobs(userID int64) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM ai_jobs WHERE user_id=?`, userID).Scan(&n)
	return n
}

func (s *Store) GetAIJob(userID int64, id int64) (AIJob, error) {
	j, err := scanAIJob(s.db.QueryRow(`SELECT `+aiJobCols+` FROM ai_jobs WHERE id=? AND user_id=?`, id, userID))
	if err != nil {
		return j, errors.New("任务不存在")
	}
	return j, nil
}

func (s *Store) SetAIJobEnabled(userID int64, id int64, enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE ai_jobs SET enabled=? WHERE id=? AND user_id=?`, v, id, userID)
	return err
}

func (s *Store) DeleteAIJob(userID int64, id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 先清理该任务的历史运行记录，避免删除任务后留下无主记录。
	if _, err := tx.Exec(`DELETE FROM ai_job_runs WHERE job_id=? AND user_id=?`, id, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM ai_jobs WHERE id=? AND user_id=?`, id, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// AdvanceAIJob 更新下一次执行时间（调度器在开跑前调用，防止重复执行）。
func (s *Store) AdvanceAIJob(id int64, nextAt int64) error {
	_, err := s.db.Exec(`UPDATE ai_jobs SET next_at=? WHERE id=?`, nextAt, id)
	return err
}

// SaveAIJobResult 写入最近一次运行时间与结果 / 错误。
func (s *Store) SaveAIJobResult(id int64, at int64, result, errText string) error {
	st := "success"
	if errText != "" {
		st = "failed"
	}
	_, err := s.db.Exec(`UPDATE ai_jobs SET last_run=?, last_result=?, last_error=?, last_status=? WHERE id=?`, at, result, errText, st, id)
	return err
}

// DueAIJobs 取出到点且启用的任务。
func (s *Store) DueAIJobs(now int64) []AIJob {
	rows, err := s.db.Query(`SELECT `+aiJobCols+` FROM ai_jobs WHERE enabled=1 AND next_at>0 AND next_at<=? ORDER BY next_at LIMIT 20`, now)
	if err != nil {
		return nil
	}
	var out []AIJob
	for rows.Next() {
		if j, err := scanAIJob(rows); err == nil {
			out = append(out, j)
		}
	}
	rows.Close()
	return out
}
