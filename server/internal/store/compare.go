package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// CompareRecord 保存一次多模型对比的完整问答、裁判结果、成本与公开分享信息。
type CompareRecord struct {
	ID             string            `json:"id"`
	UserID         int64             `json:"-"`
	Question       string            `json:"question"`
	LeftModel      string            `json:"left_model"`
	LeftName       string            `json:"left_name,omitempty"`
	LeftContent    string            `json:"left_content"`
	RightModel     string            `json:"right_model"`
	RightName      string            `json:"right_name,omitempty"`
	RightContent   string            `json:"right_content"`
	JudgeModel     string            `json:"judge_model,omitempty"`
	JudgeName      string            `json:"judge_name,omitempty"`
	JudgeContent   string            `json:"judge_content,omitempty"`
	Web            bool              `json:"web"`
	UseKB          bool              `json:"use_kb"`
	LeftCostMicro  int64             `json:"left_cost_micro,omitempty"`
	RightCostMicro int64             `json:"right_cost_micro,omitempty"`
	JudgeCostMicro int64             `json:"judge_cost_micro,omitempty"`
	TotalCostMicro int64             `json:"total_cost_micro"`
	LeftMs         int64             `json:"left_ms,omitempty"`
	RightMs        int64             `json:"right_ms,omitempty"`
	JudgeMs        int64             `json:"judge_ms,omitempty"`
	CreatedAt      int64             `json:"created_at"`
	ShareToken     string            `json:"-"`
	ShareExpiresAt int64             `json:"share_expires_at,omitempty"`
	Share          *CompareShareInfo `json:"share,omitempty"`
}

type CompareShareInfo struct {
	Path      string `json:"path"`
	ExpiresAt int64  `json:"expires_at"`
}

func (s *Store) migrateCompare() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS compare_records(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, question TEXT NOT NULL,
  left_model TEXT NOT NULL DEFAULT '', left_name TEXT NOT NULL DEFAULT '', left_content TEXT NOT NULL DEFAULT '',
  right_model TEXT NOT NULL DEFAULT '', right_name TEXT NOT NULL DEFAULT '', right_content TEXT NOT NULL DEFAULT '',
  judge_model TEXT NOT NULL DEFAULT '', judge_name TEXT NOT NULL DEFAULT '', judge_content TEXT NOT NULL DEFAULT '',
  web INTEGER NOT NULL DEFAULT 0, use_kb INTEGER NOT NULL DEFAULT 0,
  left_cost_micro INTEGER NOT NULL DEFAULT 0, right_cost_micro INTEGER NOT NULL DEFAULT 0, judge_cost_micro INTEGER NOT NULL DEFAULT 0,
  left_ms INTEGER NOT NULL DEFAULT 0, right_ms INTEGER NOT NULL DEFAULT 0, judge_ms INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  share_token TEXT NOT NULL DEFAULT '', share_expires_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_compare_records_user ON compare_records(user_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_compare_records_share ON compare_records(share_token) WHERE share_token <> '';
`)
	return err
}

func scanCompareRecord(sc interface{ Scan(...any) error }) (CompareRecord, error) {
	var r CompareRecord
	var web, kb int
	err := sc.Scan(&r.ID, &r.UserID, &r.Question,
		&r.LeftModel, &r.LeftName, &r.LeftContent,
		&r.RightModel, &r.RightName, &r.RightContent,
		&r.JudgeModel, &r.JudgeName, &r.JudgeContent,
		&web, &kb, &r.LeftCostMicro, &r.RightCostMicro, &r.JudgeCostMicro,
		&r.LeftMs, &r.RightMs, &r.JudgeMs, &r.CreatedAt, &r.ShareToken, &r.ShareExpiresAt)
	if err != nil {
		return r, err
	}
	r.Web = web != 0
	r.UseKB = kb != 0
	r.TotalCostMicro = r.LeftCostMicro + r.RightCostMicro + r.JudgeCostMicro
	r.attachShare()
	return r, nil
}

const compareRecordCols = `id, user_id, question, left_model, left_name, left_content, right_model, right_name, right_content, judge_model, judge_name, judge_content, web, use_kb, left_cost_micro, right_cost_micro, judge_cost_micro, left_ms, right_ms, judge_ms, created_at, share_token, share_expires_at`

func (r *CompareRecord) attachShare() {
	if strings.TrimSpace(r.ShareToken) == "" || (r.ShareExpiresAt > 0 && r.ShareExpiresAt <= time.Now().Unix()) {
		r.Share = nil
		return
	}
	r.Share = &CompareShareInfo{Path: "/compare-share/" + r.ShareToken, ExpiresAt: r.ShareExpiresAt}
}

func (s *Store) CreateCompareRecord(r CompareRecord) (CompareRecord, error) {
	if r.ID == "" {
		r.ID = NewID()[:16]
	}
	r.CreatedAt = time.Now().Unix()
	web, kb := 0, 0
	if r.Web {
		web = 1
	}
	if r.UseKB {
		kb = 1
	}
	_, err := s.db.Exec(`INSERT INTO compare_records(id,user_id,question,left_model,left_name,left_content,right_model,right_name,right_content,judge_model,judge_name,judge_content,web,use_kb,left_cost_micro,right_cost_micro,judge_cost_micro,left_ms,right_ms,judge_ms,created_at,share_token,share_expires_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.UserID, r.Question, r.LeftModel, r.LeftName, r.LeftContent,
		r.RightModel, r.RightName, r.RightContent, r.JudgeModel, r.JudgeName, r.JudgeContent,
		web, kb, r.LeftCostMicro, r.RightCostMicro, r.JudgeCostMicro,
		r.LeftMs, r.RightMs, r.JudgeMs, r.CreatedAt, r.ShareToken, r.ShareExpiresAt)
	r.TotalCostMicro = r.LeftCostMicro + r.RightCostMicro + r.JudgeCostMicro
	r.attachShare()
	return r, err
}

func (s *Store) ListCompareRecords(userID int64, limit int) ([]CompareRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.db.Query(`SELECT `+compareRecordCols+` FROM compare_records WHERE user_id=? ORDER BY created_at DESC, rowid DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CompareRecord{}
	for rows.Next() {
		r, err := scanCompareRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetCompareRecord(userID int64, id string) (CompareRecord, error) {
	r, err := scanCompareRecord(s.db.QueryRow(`SELECT `+compareRecordCols+` FROM compare_records WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errors.New("对比记录不存在")
	}
	return r, err
}

func (s *Store) DeleteCompareRecord(userID int64, id string) error {
	res, err := s.db.Exec(`DELETE FROM compare_records WHERE id=? AND user_id=?`, id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("对比记录不存在")
	}
	return nil
}

// SetCompareRecordShare 创建或轮换分享令牌；expiresAt 为 0 表示永久有效。
func (s *Store) SetCompareRecordShare(userID int64, id, token string, expiresAt int64) (CompareRecord, error) {
	res, err := s.db.Exec(`UPDATE compare_records SET share_token=?, share_expires_at=? WHERE id=? AND user_id=?`, token, expiresAt, id, userID)
	if err != nil {
		return CompareRecord{}, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return CompareRecord{}, errors.New("对比记录不存在")
	}
	return s.GetCompareRecord(userID, id)
}

func (s *Store) RevokeCompareRecordShare(userID int64, id string) error {
	res, err := s.db.Exec(`UPDATE compare_records SET share_token='', share_expires_at=0 WHERE id=? AND user_id=?`, id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("对比记录不存在")
	}
	return nil
}

// GetCompareRecordByShare 按公开令牌读取未撤回且未过期的对比记录。
func (s *Store) GetCompareRecordByShare(token string) (CompareRecord, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return CompareRecord{}, errors.New("分享不存在或已失效")
	}
	r, err := scanCompareRecord(s.db.QueryRow(`SELECT `+compareRecordCols+` FROM compare_records WHERE share_token=?`, token))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errors.New("分享不存在或已失效")
	}
	if err != nil {
		return r, err
	}
	if r.ShareExpiresAt > 0 && r.ShareExpiresAt <= time.Now().Unix() {
		return CompareRecord{}, errors.New("分享已过期")
	}
	return r, nil
}
