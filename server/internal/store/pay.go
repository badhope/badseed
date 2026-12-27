package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const payOrderTTL = 24 * time.Hour

// PayOrderTTL 返回待支付订单有效期（接口层用于告知前端）。
func PayOrderTTL() time.Duration { return payOrderTTL }

type PayOrder struct {
	ID            string `json:"id"` // out_trade_no
	UserID        int64  `json:"-"`
	Email         string `json:"email,omitempty"`
	AmountMicro   int64  `json:"amount_micro"`
	Title         string `json:"title"`
	Channel       string `json:"channel"`
	Status        string `json:"status"` // pending | paid | closed | partially_refunded | refunded
	TradeNo       string `json:"trade_no"`
	CreatedAt     int64  `json:"created_at"`
	PaidAt        int64  `json:"paid_at"`
	ExpiresAt     int64  `json:"expires_at"`
	RefundedMicro int64  `json:"refunded_micro,omitempty"`
	RefundedAt    int64  `json:"refunded_at,omitempty"`
	RefundReason  string `json:"refund_reason,omitempty"`
	RefundedBy    int64  `json:"-"`
}

// PayRefund 记录一笔订单的退款明细；同一订单可多次部分退款，累计金额不超过订单金额。
type PayRefund struct {
	ID          int64  `json:"id"`
	OrderID     string `json:"order_id"`
	UserID      int64  `json:"user_id,omitempty"`
	AmountMicro int64  `json:"amount_micro"`
	Reason      string `json:"reason"`
	Deduct      bool   `json:"deduct"`
	OperatorID  int64  `json:"operator_id,omitempty"`
	CreatedAt   int64  `json:"created_at"`
}

type PayOrderFilter struct {
	UserID int64
	Status string
	Query  string
	Limit  int
	Offset int
	Export bool
}

type PayOrderSummary struct {
	Total         int   `json:"total"`
	PaidCount     int   `json:"paid_count"`
	PendingCount  int   `json:"pending_count"`
	ClosedCount   int   `json:"closed_count"`
	RefundedCount int   `json:"refunded_count"`
	PartialCount  int   `json:"partially_refunded_count"`
	PaidMicro     int64 `json:"paid_micro"`
	PendingMicro  int64 `json:"pending_micro"`
	RefundedMicro int64 `json:"refunded_micro"`
}

func (s *Store) migratePay() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS pay_orders(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, amount_micro INTEGER NOT NULL, title TEXT NOT NULL,
  channel TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'pending', trade_no TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, paid_at INTEGER NOT NULL DEFAULT 0,
  expires_at INTEGER NOT NULL DEFAULT 0, refunded_micro INTEGER NOT NULL DEFAULT 0,
  refunded_at INTEGER NOT NULL DEFAULT 0, refund_reason TEXT NOT NULL DEFAULT '',
  refunded_by INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_pay_user ON pay_orders(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_pay_created ON pay_orders(created_at DESC);`)
	return err
}

func (s *Store) AddPayOrder(o PayOrder) (PayOrder, error) {
	o.Status = "pending"
	now := time.Now()
	o.CreatedAt = now.Unix()
	if o.ExpiresAt == 0 {
		o.ExpiresAt = now.Add(payOrderTTL).Unix()
	}
	_, err := s.db.Exec(`INSERT INTO pay_orders(id, user_id, amount_micro, title, channel, status, trade_no, created_at, paid_at, expires_at) VALUES(?,?,?,?,?,?,?,?,0,?)`,
		o.ID, o.UserID, o.AmountMicro, o.Title, o.Channel, o.Status, "", o.CreatedAt, o.ExpiresAt)
	return o, err
}

const payOrderColumns = `id, user_id, amount_micro, title, channel, status, trade_no, created_at, paid_at, expires_at, refunded_micro, refunded_at, refund_reason, refunded_by`

func scanPayOrder(sc rowScanner) (PayOrder, error) {
	var o PayOrder
	err := sc.Scan(&o.ID, &o.UserID, &o.AmountMicro, &o.Title, &o.Channel, &o.Status, &o.TradeNo, &o.CreatedAt, &o.PaidAt, &o.ExpiresAt, &o.RefundedMicro, &o.RefundedAt, &o.RefundReason, &o.RefundedBy)
	return o, err
}

func (s *Store) GetPayOrder(userID int64, id string) (PayOrder, error) {
	var o PayOrder
	var err error
	if userID > 0 {
		o, err = scanPayOrder(s.db.QueryRow(`SELECT `+payOrderColumns+` FROM pay_orders WHERE id=? AND user_id=?`, id, userID))
	} else {
		o, err = scanPayOrder(s.db.QueryRow(`SELECT `+payOrderColumns+` FROM pay_orders WHERE id=?`, id))
	}
	if errors.Is(err, sql.ErrNoRows) {
		return o, errors.New("订单不存在")
	}
	return o, err
}

// CreditPayOrder 在同一事务里把待支付/已关闭订单置为已支付、为用户入账并写充值流水：
// 只有状态迁移成功的那一次才增加余额，重复/并发回调都不会重复入账；
// 余额更新失败时订单状态一并回滚，网关重试仍可正常补入账。
func (s *Store) CreditPayOrder(id, tradeNo string) (PayOrder, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return PayOrder{}, false, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	res, err := tx.Exec(`UPDATE pay_orders SET status='paid', trade_no=?, paid_at=? WHERE id=? AND status IN ('pending','closed')`, tradeNo, now, id)
	if err != nil {
		return PayOrder{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return PayOrder{}, false, nil
	}
	o, err := scanPayOrder(tx.QueryRow(`SELECT `+payOrderColumns+` FROM pay_orders WHERE id=?`, id))
	if err != nil {
		return PayOrder{}, false, err
	}
	var after int64
	if err := tx.QueryRow(`UPDATE users SET balance_micro = balance_micro + ? WHERE id=? RETURNING balance_micro`, o.AmountMicro, o.UserID).Scan(&after); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return PayOrder{}, false, errors.New("入账用户不存在")
		}
		return PayOrder{}, false, err
	}
	note := "在线充值"
	if tn := strings.TrimSpace(tradeNo); tn != "" {
		note = "在线充值 · 网关流水 " + tn
	}
	if err := insertLedgerTx(tx, o.UserID, o.AmountMicro, after, LedgerKindRecharge, o.ID, note, now); err != nil {
		return PayOrder{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return PayOrder{}, false, err
	}
	return o, true, nil
}

// CloseExpiredPayOrders 把超过有效期仍未支付的订单标记为 closed，返回关闭数量。
func (s *Store) CloseExpiredPayOrders(now int64) (int64, error) {
	if now <= 0 {
		now = time.Now().Unix()
	}
	res, err := s.db.Exec(`UPDATE pay_orders SET status='closed' WHERE status='pending' AND expires_at>0 AND expires_at<=?`, now)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ClosePayOrder 取消/关闭待支付订单；userID>0 时仅允许关闭该用户自己的订单。
func (s *Store) ClosePayOrder(id string, userID int64) (bool, error) {
	q := `UPDATE pay_orders SET status='closed' WHERE id=? AND status='pending'`
	args := []any{id}
	if userID > 0 {
		q += ` AND user_id=?`
		args = append(args, userID)
	}
	res, err := s.db.Exec(q, args...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// RefundPayOrder 退剩余全部金额（兼容 v1.24.0 调用方）。
func (s *Store) RefundPayOrder(id, reason string, deduct bool, operatorID int64) (PayOrder, int64, error) {
	return s.RefundPayOrderAmount(id, 0, reason, deduct, operatorID)
}

// RefundPayOrderAmount 由管理员登记订单退款：amountMicro=0 表示退剩余全部，否则为部分退款。
// 同一订单可多次部分退款，累计不超过订单金额；deduct=true 时同事务扣回用户余额并写退款流水。
// 本系统只负责站内余额/订单/退款记录；真实支付渠道退款需管理员先在网关完成。
func (s *Store) RefundPayOrderAmount(id string, amountMicro int64, reason string, deduct bool, operatorID int64) (PayOrder, int64, error) {
	if amountMicro < 0 {
		return PayOrder{}, 0, errors.New("退款金额必须大于 0")
	}
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > 200 {
		reason = string([]rune(reason)[:200])
	}
	if reason == "" {
		reason = "管理员登记退款"
	}
	tx, err := s.db.Begin()
	if err != nil {
		return PayOrder{}, 0, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	// 先更新同值字段拿到写锁，避免并发退款事务互相读到旧已退金额。
	res, err := tx.Exec(`UPDATE pay_orders SET refunded_micro = refunded_micro WHERE id=?`, id)
	if err != nil {
		return PayOrder{}, 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return PayOrder{}, 0, errors.New("订单不存在")
	}
	o, err := scanPayOrder(tx.QueryRow(`SELECT `+payOrderColumns+` FROM pay_orders WHERE id=?`, id))
	if err != nil {
		return PayOrder{}, 0, err
	}
	if o.Status == "refunded" {
		return PayOrder{}, 0, errors.New("订单已经退款")
	}
	if o.Status != "paid" && o.Status != "partially_refunded" {
		return PayOrder{}, 0, errors.New("只有已到账订单可以退款")
	}
	remaining := o.AmountMicro - o.RefundedMicro
	if remaining <= 0 {
		return PayOrder{}, 0, errors.New("订单已无可退金额")
	}
	if amountMicro == 0 {
		amountMicro = remaining
	}
	if amountMicro > remaining {
		return PayOrder{}, 0, fmt.Errorf("退款金额 ¥%.2f 超过剩余可退金额 ¥%.2f", float64(amountMicro)/1e6, float64(remaining)/1e6)
	}
	// 锁住用户行并读取当前余额，确定退款扣回后的余额与流水。
	res, err = tx.Exec(`UPDATE users SET balance_micro = balance_micro WHERE id=?`, o.UserID)
	if err != nil {
		return PayOrder{}, 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return PayOrder{}, 0, errors.New("订单所属用户不存在")
	}
	var balance int64
	if err := tx.QueryRow(`SELECT balance_micro FROM users WHERE id=?`, o.UserID).Scan(&balance); err != nil {
		return PayOrder{}, 0, err
	}
	after := balance
	if deduct {
		if balance < amountMicro {
			return PayOrder{}, 0, fmt.Errorf("用户当前余额 ¥%.2f 不足以扣回 ¥%.2f；如已在网关完成退款，可选择仅登记退款、不扣回余额", float64(balance)/1e6, float64(amountMicro)/1e6)
		}
		after = balance - amountMicro
		if _, err := tx.Exec(`UPDATE users SET balance_micro=? WHERE id=?`, after, o.UserID); err != nil {
			return PayOrder{}, 0, err
		}
		if err := insertLedgerTx(tx, o.UserID, -amountMicro, after, LedgerKindRefund, o.ID, "退款扣回 · "+reason, now); err != nil {
			return PayOrder{}, 0, err
		}
	}
	newRefunded := o.RefundedMicro + amountMicro
	newStatus := "partially_refunded"
	if newRefunded >= o.AmountMicro {
		newStatus = "refunded"
		newRefunded = o.AmountMicro
	}
	if _, err := tx.Exec(`UPDATE pay_orders SET status=?, refunded_micro=?, refunded_at=?, refund_reason=?, refunded_by=? WHERE id=?`,
		newStatus, newRefunded, now, reason, operatorID, id); err != nil {
		return PayOrder{}, 0, err
	}
	deductInt := 0
	if deduct {
		deductInt = 1
	}
	if _, err := tx.Exec(`INSERT INTO pay_refunds(order_id,user_id,amount_micro,reason,deduct,operator_id,created_at) VALUES(?,?,?,?,?,?,?)`,
		id, o.UserID, amountMicro, clipLedgerText(reason, 200), deductInt, operatorID, now); err != nil {
		return PayOrder{}, 0, err
	}
	o, err = scanPayOrder(tx.QueryRow(`SELECT `+payOrderColumns+` FROM pay_orders WHERE id=?`, id))
	if err != nil {
		return PayOrder{}, 0, err
	}
	if err := tx.Commit(); err != nil {
		return PayOrder{}, 0, err
	}
	return o, after, nil
}

// ListPayRefunds 返回订单的退款记录（按发生顺序）。
func (s *Store) ListPayRefunds(orderID string) ([]PayRefund, error) {
	rows, err := s.db.Query(`SELECT id, order_id, user_id, amount_micro, reason, deduct, operator_id, created_at FROM pay_refunds WHERE order_id=? ORDER BY id ASC`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PayRefund{}
	for rows.Next() {
		var r PayRefund
		var deduct int
		if err := rows.Scan(&r.ID, &r.OrderID, &r.UserID, &r.AmountMicro, &r.Reason, &deduct, &r.OperatorID, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Deduct = deduct != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListPayOrders(userID int64, limit int) ([]PayOrder, error) {
	list, _, err := s.ListPayOrdersFiltered(PayOrderFilter{UserID: userID, Limit: limit})
	return list, err
}

func (s *Store) ListAllPayOrders(limit int) ([]PayOrder, error) { return s.ListPayOrders(0, limit) }

func (s *Store) ListPayOrdersFiltered(f PayOrderFilter) ([]PayOrder, int, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if f.Export {
		if limit > 5000 {
			limit = 5000
		}
	} else if limit > 200 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	where := []string{"1=1"}
	args := []any{}
	if f.UserID > 0 {
		where = append(where, "o.user_id=?")
		args = append(args, f.UserID)
	}
	if status := strings.TrimSpace(f.Status); status != "" {
		where = append(where, "o.status=?")
		args = append(args, status)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + q + "%"
		where = append(where, "(o.id LIKE ? OR o.trade_no LIKE ? OR IFNULL(u.email,'') LIKE ?)")
		args = append(args, like, like, like)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM pay_orders o LEFT JOIN users u ON u.id=o.user_id WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT o.id, o.user_id, IFNULL(u.email,''), o.amount_micro, o.title, o.channel, o.status, o.trade_no,
  o.created_at, o.paid_at, o.expires_at, o.refunded_micro, o.refunded_at, o.refund_reason, o.refunded_by
FROM pay_orders o LEFT JOIN users u ON u.id=o.user_id WHERE ` + clause + ` ORDER BY o.created_at DESC, o.rowid DESC LIMIT ? OFFSET ?`
	rows, err := s.db.Query(q, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []PayOrder{}
	for rows.Next() {
		var o PayOrder
		if err := rows.Scan(&o.ID, &o.UserID, &o.Email, &o.AmountMicro, &o.Title, &o.Channel, &o.Status, &o.TradeNo,
			&o.CreatedAt, &o.PaidAt, &o.ExpiresAt, &o.RefundedMicro, &o.RefundedAt, &o.RefundReason, &o.RefundedBy); err != nil {
			return nil, 0, err
		}
		out = append(out, o)
	}
	return out, total, rows.Err()
}

func (s *Store) PayOrderSummary() (PayOrderSummary, error) {
	var sm PayOrderSummary
	err := s.db.QueryRow(`SELECT COUNT(*),
  IFNULL(SUM(CASE WHEN status IN ('paid','partially_refunded','refunded') THEN 1 ELSE 0 END),0),
  IFNULL(SUM(CASE WHEN status='pending' THEN 1 ELSE 0 END),0),
  IFNULL(SUM(CASE WHEN status='closed' THEN 1 ELSE 0 END),0),
  IFNULL(SUM(CASE WHEN status='refunded' THEN 1 ELSE 0 END),0),
  IFNULL(SUM(CASE WHEN status='partially_refunded' THEN 1 ELSE 0 END),0),
  IFNULL(SUM(CASE WHEN status IN ('paid','partially_refunded','refunded') THEN amount_micro ELSE 0 END),0),
  IFNULL(SUM(CASE WHEN status='pending' THEN amount_micro ELSE 0 END),0),
  IFNULL(SUM(refunded_micro),0)
FROM pay_orders`).Scan(&sm.Total, &sm.PaidCount, &sm.PendingCount, &sm.ClosedCount, &sm.RefundedCount, &sm.PartialCount, &sm.PaidMicro, &sm.PendingMicro, &sm.RefundedMicro)
	return sm, err
}
