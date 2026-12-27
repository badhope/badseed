package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// 资金流水类型：与 users.balance_micro 的所有变动一一对应。
const (
	LedgerKindRecharge    = "recharge"     // 在线支付到账
	LedgerKindRedeem      = "redeem"       // 兑换码充值
	LedgerKindAdminAdjust = "admin_adjust" // 管理员手动调账
	LedgerKindConsume     = "consume"      // 平台模型/专项消耗
	LedgerKindRefund      = "refund"       // 订单退款扣回
)

var validLedgerKinds = map[string]bool{
	LedgerKindRecharge: true, LedgerKindRedeem: true, LedgerKindAdminAdjust: true,
	LedgerKindConsume: true, LedgerKindRefund: true,
}

type BalanceLedgerEntry struct {
	ID                int64  `json:"id"`
	UserID            int64  `json:"user_id,omitempty"`
	Email             string `json:"email,omitempty"`
	DeltaMicro        int64  `json:"delta_micro"`
	BalanceAfterMicro int64  `json:"balance_after_micro"`
	Kind              string `json:"kind"`
	RefID             string `json:"ref_id,omitempty"`
	Note              string `json:"note,omitempty"`
	CreatedAt         int64  `json:"created_at"`
}

type LedgerQuery struct {
	UserID int64  // >0 时只查该用户
	Query  string // 管理员按邮箱/备注/引用搜索
	Kind   string
	From   int64 // >0 时只查 created_at >= From
	To     int64 // >0 时只查 created_at <= To
	Limit  int
	Offset int
	Export bool // 导出模式：忽略分页上限，最多返回 5000 条
}

func clipLedgerText(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func (s *Store) ensureColumns(table string, cols map[string]string) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	existing := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for col, ddl := range cols {
		if existing[col] {
			continue
		}
		if _, err := s.db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + ddl); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) migrateBilling() error {
	if err := s.ensureColumns("pay_orders", map[string]string{
		"expires_at":     "expires_at INTEGER NOT NULL DEFAULT 0",
		"refunded_micro": "refunded_micro INTEGER NOT NULL DEFAULT 0",
		"refunded_at":    "refunded_at INTEGER NOT NULL DEFAULT 0",
		"refund_reason":  "refund_reason TEXT NOT NULL DEFAULT ''",
		"refunded_by":    "refunded_by INTEGER NOT NULL DEFAULT 0",
	}); err != nil {
		return err
	}
	if err := s.ensureColumns("redemption_codes", map[string]string{
		"expires_at": "expires_at INTEGER NOT NULL DEFAULT 0",
		"disabled":   "disabled INTEGER NOT NULL DEFAULT 0",
		"note":       "note TEXT NOT NULL DEFAULT ''",
	}); err != nil {
		return err
	}
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS balance_ledger(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  delta_micro INTEGER NOT NULL,
  balance_after_micro INTEGER NOT NULL,
  kind TEXT NOT NULL,
  ref_id TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_balance_ledger_user ON balance_ledger(user_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_balance_ledger_created ON balance_ledger(created_at DESC);`); err != nil {
		return err
	}
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS pay_refunds(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  order_id TEXT NOT NULL,
  user_id INTEGER NOT NULL,
  amount_micro INTEGER NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  deduct INTEGER NOT NULL DEFAULT 1,
  operator_id INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_pay_refunds_order ON pay_refunds(order_id, id DESC);`); err != nil {
		return err
	}
	// 老版本待支付订单没有过期时间：按创建时间 + 24 小时补齐，避免历史 pending 永久悬挂。
	if _, err := s.db.Exec(`UPDATE pay_orders SET expires_at=created_at+86400 WHERE expires_at=0 AND status='pending'`); err != nil {
		return err
	}
	// v1.24.0 之前只有全额退款，refunded_micro 为 0 的已退款订单按订单金额回填。
	_, err := s.db.Exec(`UPDATE pay_orders SET refunded_micro=amount_micro WHERE status='refunded' AND refunded_micro=0`)
	return err
}

func insertLedgerTx(tx *sql.Tx, userID, delta, after int64, kind, refID, note string, now int64) error {
	if !validLedgerKinds[kind] {
		return fmt.Errorf("未知资金流水类型：%s", kind)
	}
	refID = clipLedgerText(refID, 180)
	note = clipLedgerText(note, 240)
	_, err := tx.Exec(`INSERT INTO balance_ledger(user_id, delta_micro, balance_after_micro, kind, ref_id, note, created_at) VALUES(?,?,?,?,?,?,?)`,
		userID, delta, after, kind, refID, note, now)
	return err
}

// ApplyBalance 原子地修改余额并写入资金流水；结果为负时拒绝，任何一步失败整体回滚。
func (s *Store) ApplyBalance(userID, deltaMicro int64, kind, refID, note string) (int64, error) {
	if userID <= 0 {
		return 0, errors.New("用户不存在")
	}
	if deltaMicro == 0 {
		return 0, errors.New("变动金额不能为 0")
	}
	if kind == "" {
		kind = LedgerKindAdminAdjust
	}
	if !validLedgerKinds[kind] {
		return 0, fmt.Errorf("未知资金流水类型：%s", kind)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// 先执行一次不动值的 UPDATE 取得写锁，避免并发读后升级事务时的 SQLITE_BUSY_SNAPSHOT。
	res, err := tx.Exec(`UPDATE users SET balance_micro = balance_micro WHERE id=?`, userID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, errors.New("用户不存在")
	}
	var before int64
	if err := tx.QueryRow(`SELECT balance_micro FROM users WHERE id=?`, userID).Scan(&before); err != nil {
		return 0, err
	}
	after := before + deltaMicro
	if after < 0 {
		return 0, errors.New("余额不足或用户不存在")
	}
	if _, err := tx.Exec(`UPDATE users SET balance_micro=? WHERE id=?`, after, userID); err != nil {
		return 0, err
	}
	if err := insertLedgerTx(tx, userID, deltaMicro, after, kind, refID, note, time.Now().Unix()); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return after, nil
}

// DebitBalance 按余额上限扣费（不扣成负数），并把实际扣款写入资金流水；返回实际扣款额与扣后余额。
func (s *Store) DebitBalance(userID, wantMicro int64, kind, refID, note string) (charged, after int64, err error) {
	if wantMicro <= 0 || userID <= 0 {
		return 0, 0, nil
	}
	if kind == "" {
		kind = LedgerKindConsume
	}
	if !validLedgerKinds[kind] {
		return 0, 0, fmt.Errorf("未知资金流水类型：%s", kind)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE users SET balance_micro = balance_micro WHERE id=?`, userID)
	if err != nil {
		return 0, 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, 0, errors.New("用户不存在")
	}
	var before int64
	if err := tx.QueryRow(`SELECT balance_micro FROM users WHERE id=?`, userID).Scan(&before); err != nil {
		return 0, 0, err
	}
	if before <= 0 {
		return 0, before, nil
	}
	charged = wantMicro
	if charged > before {
		charged = before
	}
	after = before - charged
	if _, err := tx.Exec(`UPDATE users SET balance_micro=? WHERE id=?`, after, userID); err != nil {
		return 0, 0, err
	}
	if err := insertLedgerTx(tx, userID, -charged, after, kind, refID, note, time.Now().Unix()); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return charged, after, nil
}

// AdjustBalance 是管理员手动调账的统一入口：余额变动与流水同事务，并记录操作管理员。
func (s *Store) AdjustBalance(userID, deltaMicro, operatorID int64, note string) (int64, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		note = "管理员调整"
	}
	return s.ApplyBalance(userID, deltaMicro, LedgerKindAdminAdjust, fmt.Sprintf("admin:%d", operatorID), note)
}

func (s *Store) ListBalanceLedger(q LedgerQuery) ([]BalanceLedgerEntry, int, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	if q.Export {
		if limit > 5000 {
			limit = 5000
		}
	} else if limit > 100 {
		limit = 100
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	where := []string{"1=1"}
	args := []any{}
	if q.UserID > 0 {
		where = append(where, "l.user_id=?")
		args = append(args, q.UserID)
	}
	if kind := strings.TrimSpace(q.Kind); kind != "" {
		if !validLedgerKinds[kind] {
			return []BalanceLedgerEntry{}, 0, nil
		}
		where = append(where, "l.kind=?")
		args = append(args, kind)
	}
	if kw := strings.TrimSpace(q.Query); kw != "" {
		like := "%" + kw + "%"
		where = append(where, "(IFNULL(u.email,'') LIKE ? OR l.note LIKE ? OR l.ref_id LIKE ?)")
		args = append(args, like, like, like)
	}
	if q.From > 0 {
		where = append(where, "l.created_at>=?")
		args = append(args, q.From)
	}
	if q.To > 0 {
		where = append(where, "l.created_at<=?")
		args = append(args, q.To)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM balance_ledger l LEFT JOIN users u ON u.id=l.user_id WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	query := `SELECT l.id, l.user_id, IFNULL(u.email,''), l.delta_micro, l.balance_after_micro, l.kind, l.ref_id, l.note, l.created_at
FROM balance_ledger l LEFT JOIN users u ON u.id=l.user_id WHERE ` + clause + ` ORDER BY l.id DESC LIMIT ? OFFSET ?`
	rows, err := s.db.Query(query, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []BalanceLedgerEntry{}
	for rows.Next() {
		var e BalanceLedgerEntry
		if err := rows.Scan(&e.ID, &e.UserID, &e.Email, &e.DeltaMicro, &e.BalanceAfterMicro, &e.Kind, &e.RefID, &e.Note, &e.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

type BillingSummary struct {
	BalanceMicro       int64 `json:"balance_micro"`
	TotalCreditMicro   int64 `json:"total_credit_micro"`
	TotalConsumeMicro  int64 `json:"total_consume_micro"`
	TotalRefundMicro   int64 `json:"total_refund_micro"`
	RecentConsumeMicro int64 `json:"recent_consume_micro"` // 近 30 天模型消耗
	LedgerCount        int   `json:"ledger_count"`
	OrderCount         int   `json:"order_count"`
	PendingCount       int   `json:"pending_count"`
}

// BillingSummary 汇总用户的余额、累计入账、消耗、退款与近 30 天消耗，全部来自余额账本与订单表。
func (s *Store) BillingSummary(userID int64) (BillingSummary, error) {
	var out BillingSummary
	row, err := s.GetUserByID(userID)
	if err != nil {
		return out, err
	}
	out.BalanceMicro = row.BalanceMicro
	since := time.Now().AddDate(0, 0, -30).Unix()
	err = s.db.QueryRow(`SELECT
  IFNULL(SUM(CASE WHEN delta_micro>0 THEN delta_micro ELSE 0 END),0),
  IFNULL(SUM(CASE WHEN kind='consume' THEN -delta_micro ELSE 0 END),0),
  IFNULL(SUM(CASE WHEN kind='refund' THEN -delta_micro ELSE 0 END),0),
  IFNULL(SUM(CASE WHEN kind='consume' AND created_at>=? THEN -delta_micro ELSE 0 END),0),
  COUNT(*)
FROM balance_ledger WHERE user_id=?`, since, userID).Scan(&out.TotalCreditMicro, &out.TotalConsumeMicro, &out.TotalRefundMicro, &out.RecentConsumeMicro, &out.LedgerCount)
	if err != nil {
		return out, err
	}
	err = s.db.QueryRow(`SELECT COUNT(*), IFNULL(SUM(CASE WHEN status='pending' THEN 1 ELSE 0 END),0) FROM pay_orders WHERE user_id=?`, userID).Scan(&out.OrderCount, &out.PendingCount)
	return out, err
}
