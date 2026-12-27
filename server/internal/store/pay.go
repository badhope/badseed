package store

import (
	"database/sql"
	"errors"
	"time"
)

type PayOrder struct {
	ID          string `json:"id"` // out_trade_no
	UserID      int64  `json:"-"`
	Email       string `json:"email,omitempty"`
	AmountMicro int64  `json:"amount_micro"`
	Title       string `json:"title"`
	Channel     string `json:"channel"`
	Status      string `json:"status"` // pending | paid
	TradeNo     string `json:"trade_no"`
	CreatedAt   int64  `json:"created_at"`
	PaidAt      int64  `json:"paid_at"`
}

func (s *Store) migratePay() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS pay_orders(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, amount_micro INTEGER NOT NULL, title TEXT NOT NULL,
  channel TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'pending', trade_no TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, paid_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS idx_pay_user ON pay_orders(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_pay_created ON pay_orders(created_at DESC);`)
	return err
}

func (s *Store) AddPayOrder(o PayOrder) (PayOrder, error) {
	o.Status = "pending"
	o.CreatedAt = time.Now().Unix()
	_, err := s.db.Exec(`INSERT INTO pay_orders(id, user_id, amount_micro, title, channel, status, trade_no, created_at, paid_at) VALUES(?,?,?,?,?,?,?,?,0)`,
		o.ID, o.UserID, o.AmountMicro, o.Title, o.Channel, o.Status, "", o.CreatedAt)
	return o, err
}

func (s *Store) GetPayOrder(userID int64, id string) (PayOrder, error) {
	var o PayOrder
	var err error
	if userID > 0 {
		err = s.db.QueryRow(`SELECT id, user_id, amount_micro, title, channel, status, trade_no, created_at, paid_at FROM pay_orders WHERE id=? AND user_id=?`, id, userID).
			Scan(&o.ID, &o.UserID, &o.AmountMicro, &o.Title, &o.Channel, &o.Status, &o.TradeNo, &o.CreatedAt, &o.PaidAt)
	} else {
		err = s.db.QueryRow(`SELECT id, user_id, amount_micro, title, channel, status, trade_no, created_at, paid_at FROM pay_orders WHERE id=?`, id).
			Scan(&o.ID, &o.UserID, &o.AmountMicro, &o.Title, &o.Channel, &o.Status, &o.TradeNo, &o.CreatedAt, &o.PaidAt)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return o, errors.New("订单不存在")
	}
	return o, err
}

// CreditPayOrder 在同一事务里把待支付订单置为已支付并为用户入账：
// 只有 pending→paid 的那一次才增加余额，重复回调、并发回调都不会重复入账；
// 余额更新失败时订单状态一并回滚，网关重试仍可正常补入账。
func (s *Store) CreditPayOrder(id, tradeNo string) (PayOrder, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return PayOrder{}, false, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	res, err := tx.Exec(`UPDATE pay_orders SET status='paid', trade_no=?, paid_at=? WHERE id=? AND status='pending'`, tradeNo, now, id)
	if err != nil {
		return PayOrder{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return PayOrder{}, false, nil
	}
	var o PayOrder
	if err := tx.QueryRow(`SELECT id, user_id, amount_micro, title, channel, status, trade_no, created_at, paid_at FROM pay_orders WHERE id=?`, id).
		Scan(&o.ID, &o.UserID, &o.AmountMicro, &o.Title, &o.Channel, &o.Status, &o.TradeNo, &o.CreatedAt, &o.PaidAt); err != nil {
		return PayOrder{}, false, err
	}
	upd, err := tx.Exec(`UPDATE users SET balance_micro = balance_micro + ? WHERE id=?`, o.AmountMicro, o.UserID)
	if err != nil {
		return PayOrder{}, false, err
	}
	if n, _ := upd.RowsAffected(); n == 0 {
		return PayOrder{}, false, errors.New("入账用户不存在")
	}
	if err := tx.Commit(); err != nil {
		return PayOrder{}, false, err
	}
	return o, true, nil
}

func (s *Store) ListPayOrders(userID int64, limit int) ([]PayOrder, error) {
	return s.listPayOrders(userID, limit)
}

func (s *Store) ListAllPayOrders(limit int) ([]PayOrder, error) { return s.listPayOrders(0, limit) }

func (s *Store) listPayOrders(userID int64, limit int) ([]PayOrder, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT o.id, o.user_id, IFNULL(u.email,''), o.amount_micro, o.title, o.channel, o.status, o.trade_no, o.created_at, o.paid_at
FROM pay_orders o LEFT JOIN users u ON u.id=o.user_id`
	args := []any{}
	if userID > 0 {
		q += ` WHERE o.user_id=?`
		args = append(args, userID)
	}
	q += ` ORDER BY o.created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PayOrder{}
	for rows.Next() {
		var o PayOrder
		if err := rows.Scan(&o.ID, &o.UserID, &o.Email, &o.AmountMicro, &o.Title, &o.Channel, &o.Status, &o.TradeNo, &o.CreatedAt, &o.PaidAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
