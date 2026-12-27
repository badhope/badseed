package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// ---------- M1：角色、余额、通道、价目表、兑换码、用量日志 ----------

type Provider struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	BaseURL   string   `json:"base_url"`
	Keys      []string `json:"keys"`
	Models    []string `json:"models"`
	Priority  int      `json:"priority"`
	Enabled   bool     `json:"enabled"`
	CreatedAt int64    `json:"created_at"`
}

type UsageLog struct {
	ID               int64  `json:"id"`
	UserID           int64  `json:"user_id"`
	Email            string `json:"email,omitempty"`
	SessionID        string `json:"session_id"`
	ModelID          string `json:"model_id"`
	ProviderID       string `json:"provider_id"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	CostMicro        int64  `json:"cost_micro"`
	Route            string `json:"route"`
	CreatedAt        int64  `json:"created_at"`
}

type UserRow struct {
	User
	Role         string `json:"role"`
	BalanceMicro int64  `json:"balance_micro"`
	UsedToday    int    `json:"used_today"`
	Disabled     bool   `json:"disabled"`
	CreatedAt    int64  `json:"created_at"`
}

func (s *Store) migrateM1() error {
	cols := func(table string) map[string]bool {
		m := map[string]bool{}
		rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
		if err != nil {
			return m
		}
		defer rows.Close()
		for rows.Next() {
			var cid int
			var name, typ string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err == nil {
				m[name] = true
			}
		}
		return m
	}
	uc := cols("users")
	if !uc["role"] {
		if _, err := s.db.Exec(`ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'user'`); err != nil {
			return err
		}
	}
	if !uc["balance_micro"] {
		if _, err := s.db.Exec(`ALTER TABLE users ADD COLUMN balance_micro INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS providers(
  id TEXT PRIMARY KEY, name TEXT NOT NULL, base_url TEXT NOT NULL, keys TEXT NOT NULL DEFAULT '[]',
  models TEXT NOT NULL DEFAULT '[]', priority INTEGER NOT NULL DEFAULT 100, enabled INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS model_prices(model_id TEXT PRIMARY KEY, price_per_k_micro INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS redemption_codes(
  code TEXT PRIMARY KEY, amount_micro INTEGER NOT NULL, used_by INTEGER NOT NULL DEFAULT 0,
  used_at INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL DEFAULT 0, disabled INTEGER NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS usage_logs(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, session_id TEXT NOT NULL DEFAULT '',
  model_id TEXT NOT NULL DEFAULT '', provider_id TEXT NOT NULL DEFAULT '',
  prompt_tokens INTEGER NOT NULL DEFAULT 0, completion_tokens INTEGER NOT NULL DEFAULT 0,
  cost_micro INTEGER NOT NULL DEFAULT 0, route TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_usage_user ON usage_logs(user_id, id DESC);
`)
	if err != nil {
		return err
	}
	// 清掉旧版自动种子通道沿用的旧品牌显示名（保留 id 兼容既有 foreign key / 配置引用）。
	_, _ = s.db.Exec(`UPDATE providers SET name='默认通道' WHERE id='xingji' AND name='星际网关'`)
	return nil
}

// ---- 用户 ----

func (s *Store) GetUserByID(id int64) (UserRow, error) {
	var u UserRow
	err := s.db.QueryRow(`SELECT id, email, tier, role, balance_micro, created_at FROM users WHERE id=?`, id).
		Scan(&u.ID, &u.Email, &u.Tier, &u.Role, &u.BalanceMicro, &u.CreatedAt)
	return u, err
}

func (s *Store) GetUserByEmail(email string) (UserRow, error) {
	var u UserRow
	err := s.db.QueryRow(`SELECT id, email, tier, role, balance_micro, created_at FROM users WHERE email=?`, strings.ToLower(email)).
		Scan(&u.ID, &u.Email, &u.Tier, &u.Role, &u.BalanceMicro, &u.CreatedAt)
	return u, err
}

func (s *Store) ListUsers(q string) ([]UserRow, error) {
	rows, err := s.db.Query(`SELECT id, email, tier, role, balance_micro, created_at, disabled FROM users WHERE email LIKE ? ORDER BY id DESC LIMIT 200`, "%"+strings.TrimSpace(q)+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UserRow{}
	for rows.Next() {
		var u UserRow
		var dis int
		if err := rows.Scan(&u.ID, &u.Email, &u.Tier, &u.Role, &u.BalanceMicro, &u.CreatedAt, &dis); err != nil {
			return nil, err
		}
		u.Disabled = dis != 0
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 连接池只有 1 个连接：先把用户列表读完并关闭 rows，再逐个查今日用量，否则会自己等自己。
	rows.Close()
	day := time.Now().Format("2006-01-02")
	for i := range out {
		_ = s.db.QueryRow(`SELECT count FROM usage_daily WHERE user_id=? AND day=?`, out[i].ID, day).Scan(&out[i].UsedToday)
	}
	return out, nil
}

func (s *Store) CountAdmins() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role='admin'`).Scan(&n)
	return n, err
}

func (s *Store) SetRole(userID int64, role string) error {
	if role != "admin" && role != "user" {
		return errors.New("bad role")
	}
	_, err := s.db.Exec(`UPDATE users SET role=? WHERE id=?`, role, userID)
	return err
}

// ---- 通道 ----

func (s *Store) SeedProviderIfEmpty(p Provider) error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM providers`).Scan(&n); err != nil {
		return err
	}
	if n > 0 || p.BaseURL == "" {
		return nil
	}
	return s.SaveProvider(p)
}

func (s *Store) ListProviders() ([]Provider, error) {
	rows, err := s.db.Query(`SELECT id, name, base_url, keys, models, priority, enabled, created_at FROM providers ORDER BY priority ASC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Provider{}
	for rows.Next() {
		var p Provider
		var keys, models string
		var enabled int
		if err := rows.Scan(&p.ID, &p.Name, &p.BaseURL, &keys, &models, &p.Priority, &enabled, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.Enabled = enabled == 1
		p.Keys = splitList(keys)
		p.Models = splitList(models)
		out = append(out, p)
	}
	return out, rows.Err()
}

func splitList(s string) []string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(strings.Trim(strings.TrimSpace(part), `"`))
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func joinList(list []string) string {
	clean := make([]string, 0, len(list))
	for _, x := range list {
		x = strings.TrimSpace(x)
		if x != "" {
			clean = append(clean, x)
		}
	}
	if len(clean) == 0 {
		return "[]"
	}
	b := strings.Builder{}
	b.WriteString("[")
	for i, x := range clean {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`"` + strings.ReplaceAll(x, `"`, ``) + `"`)
	}
	b.WriteString("]")
	return b.String()
}

func (s *Store) SaveProvider(p Provider) error {
	if p.ID == "" {
		p.ID = "pv_" + NewID()[:8]
	}
	if p.Priority == 0 {
		p.Priority = 100
	}
	enabled := 0
	if p.Enabled {
		enabled = 1
	}
	_, err := s.db.Exec(`INSERT INTO providers(id, name, base_url, keys, models, priority, enabled, created_at) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, base_url=excluded.base_url, keys=excluded.keys, models=excluded.models, priority=excluded.priority, enabled=excluded.enabled`,
		p.ID, p.Name, p.BaseURL, joinList(p.Keys), joinList(p.Models), p.Priority, enabled, time.Now().Unix())
	return err
}

func (s *Store) DeleteProvider(id string) error {
	_, err := s.db.Exec(`DELETE FROM providers WHERE id=?`, id)
	return err
}

// ProvidersForModel 返回支持该模型的启用通道，按 priority 升序。
func (s *Store) ProvidersForModel(modelID string) ([]Provider, error) {
	all, err := s.ListProviders()
	if err != nil {
		return nil, err
	}
	out := []Provider{}
	for _, p := range all {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			if m == modelID || m == "*" {
				out = append(out, p)
				break
			}
		}
	}
	return out, nil
}

// ---- 价目表 ----

func (s *Store) GetPrice(modelID string) int64 {
	var v int64
	_ = s.db.QueryRow(`SELECT price_per_k_micro FROM model_prices WHERE model_id=?`, modelID).Scan(&v)
	return v
}

func (s *Store) SeedPrice(modelID string, micro int64) error {
	_, err := s.db.Exec(`INSERT INTO model_prices(model_id, price_per_k_micro) VALUES(?,?) ON CONFLICT(model_id) DO NOTHING`, modelID, micro)
	return err
}

func (s *Store) SetPrice(modelID string, micro int64) error {
	_, err := s.db.Exec(`INSERT INTO model_prices(model_id, price_per_k_micro) VALUES(?,?) ON CONFLICT(model_id) DO UPDATE SET price_per_k_micro=excluded.price_per_k_micro`, modelID, micro)
	return err
}

type PriceRow struct {
	ModelID        string `json:"model_id"`
	PricePerKMicro int64  `json:"price_per_k_micro"`
}

func (s *Store) ListPrices() ([]PriceRow, error) {
	rows, err := s.db.Query(`SELECT model_id, price_per_k_micro FROM model_prices ORDER BY model_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PriceRow{}
	for rows.Next() {
		var r PriceRow
		if err := rows.Scan(&r.ModelID, &r.PricePerKMicro); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- 兑换码 ----

func (s *Store) CreateCodes(amountMicro int64, count int) ([]string, error) {
	return s.CreateCodesWithOptions(amountMicro, count, 0, "")
}

// CreateCodesWithOptions 生成带有效期/备注的兑换码；expiresAt=0 表示永久有效。
func (s *Store) CreateCodesWithOptions(amountMicro int64, count int, expiresAt int64, note string) ([]string, error) {
	if count <= 0 || count > 100 {
		count = 1
	}
	note = clipLedgerText(note, 80)
	codes := make([]string, 0, count)
	for i := 0; i < count; i++ {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		code := "BS-" + strings.ToUpper(hex.EncodeToString(b[:4])) + "-" + strings.ToUpper(hex.EncodeToString(b[4:]))
		if _, err := s.db.Exec(`INSERT INTO redemption_codes(code, amount_micro, created_at, expires_at, note) VALUES(?,?,?,?,?)`, code, amountMicro, time.Now().Unix(), expiresAt, note); err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}
	return codes, nil
}

type CodeRow struct {
	Code        string `json:"code"`
	AmountMicro int64  `json:"amount_micro"`
	UsedBy      int64  `json:"used_by"`
	UsedAt      int64  `json:"used_at"`
	CreatedAt   int64  `json:"created_at"`
	ExpiresAt   int64  `json:"expires_at,omitempty"`
	Disabled    bool   `json:"disabled"`
	Note        string `json:"note,omitempty"`
}

func (s *Store) ListCodes() ([]CodeRow, error) {
	rows, err := s.db.Query(`SELECT code, amount_micro, used_by, used_at, created_at, expires_at, disabled, note FROM redemption_codes ORDER BY created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CodeRow{}
	for rows.Next() {
		var c CodeRow
		var disabled int
		if err := rows.Scan(&c.Code, &c.AmountMicro, &c.UsedBy, &c.UsedAt, &c.CreatedAt, &c.ExpiresAt, &disabled, &c.Note); err != nil {
			return nil, err
		}
		c.Disabled = disabled != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetCodeDisabled 停用或恢复未使用的兑换码；已使用的兑换码不能修改。
func (s *Store) SetCodeDisabled(code string, disabled bool) (bool, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	v := 0
	if disabled {
		v = 1
	}
	res, err := s.db.Exec(`UPDATE redemption_codes SET disabled=? WHERE code=? AND used_by=0`, v, code)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Redeem 在同一事务内占用兑换码并给用户入账；余额更新失败会回滚兑换码，避免码被吞而钱不到账。
func (s *Store) Redeem(userID int64, code string) (int64, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	var amount int64
	err = tx.QueryRow(`UPDATE redemption_codes SET used_by=?, used_at=? WHERE code=? AND used_by=0 AND disabled=0 AND (expires_at=0 OR expires_at>?) RETURNING amount_micro`, userID, now, code, now).Scan(&amount)
	if errors.Is(err, sql.ErrNoRows) {
		var usedBy, disabled int
		var expiresAt int64
		e := tx.QueryRow(`SELECT used_by, disabled, expires_at FROM redemption_codes WHERE code=?`, code).Scan(&usedBy, &disabled, &expiresAt)
		if errors.Is(e, sql.ErrNoRows) {
			return 0, errors.New("兑换码不存在")
		}
		if e != nil {
			return 0, e
		}
		if usedBy != 0 {
			return 0, errors.New("兑换码已被使用")
		}
		if disabled != 0 {
			return 0, errors.New("兑换码已停用")
		}
		if expiresAt > 0 && expiresAt <= now {
			return 0, errors.New("兑换码已过期")
		}
		return 0, errors.New("兑换码暂不可用")
	}
	if err != nil {
		return 0, err
	}
	var after int64
	if err := tx.QueryRow(`UPDATE users SET balance_micro = balance_micro + ? WHERE id=? RETURNING balance_micro`, amount, userID).Scan(&after); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, errors.New("入账用户不存在")
		}
		return 0, err
	}
	if err := insertLedgerTx(tx, userID, amount, after, LedgerKindRedeem, code, "兑换码充值", now); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return amount, nil
}

// ---- 用量日志 ----

func (s *Store) AddUsageLog(l UsageLog) error {
	l.CreatedAt = time.Now().Unix()
	_, err := s.db.Exec(`INSERT INTO usage_logs(user_id, session_id, model_id, provider_id, prompt_tokens, completion_tokens, cost_micro, route, created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		l.UserID, l.SessionID, l.ModelID, l.ProviderID, l.PromptTokens, l.CompletionTokens, l.CostMicro, l.Route, l.CreatedAt)
	return err
}

func (s *Store) ListUsageLogs(limit int, userID int64) ([]UsageLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := `SELECT l.id, l.user_id, IFNULL(u.email,''), l.session_id, l.model_id, l.provider_id, l.prompt_tokens, l.completion_tokens, l.cost_micro, l.route, l.created_at
		FROM usage_logs l LEFT JOIN users u ON u.id = l.user_id`
	args := []any{}
	if userID > 0 {
		q += ` WHERE l.user_id=?`
		args = append(args, userID)
	}
	q += ` ORDER BY l.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageLog{}
	for rows.Next() {
		var l UsageLog
		if err := rows.Scan(&l.ID, &l.UserID, &l.Email, &l.SessionID, &l.ModelID, &l.ProviderID, &l.PromptTokens, &l.CompletionTokens, &l.CostMicro, &l.Route, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

type AdminStats struct {
	Users        int   `json:"users"`
	Admins       int   `json:"admins"`
	Sessions     int   `json:"sessions"`
	Messages     int   `json:"messages"`
	Calls        int   `json:"calls"`
	CostMicro    int64 `json:"cost_micro"`
	BalanceMicro int64 `json:"balance_micro"`
	Likes        int   `json:"likes"`
	Dislikes     int   `json:"dislikes"`
	FeedbackOpen int   `json:"feedback_open"`
}

func (s *Store) Stats() AdminStats {
	var st AdminStats
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&st.Users)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role='admin'`).Scan(&st.Admins)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&st.Sessions)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&st.Messages)
	_ = s.db.QueryRow(`SELECT COUNT(*), IFNULL(SUM(cost_micro),0) FROM usage_logs`).Scan(&st.Calls, &st.CostMicro)
	_ = s.db.QueryRow(`SELECT IFNULL(SUM(balance_micro),0) FROM users`).Scan(&st.BalanceMicro)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM message_votes WHERE vote=1`).Scan(&st.Likes)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM message_votes WHERE vote=-1`).Scan(&st.Dislikes)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM feedback WHERE status!='done'`).Scan(&st.FeedbackOpen)
	return st
}

// UserDisabled 账号是否已被管理员停用。
func (s *Store) UserDisabled(userID int64) bool {
	var d int
	_ = s.db.QueryRow(`SELECT disabled FROM users WHERE id=?`, userID).Scan(&d)
	return d != 0
}

func (s *Store) SetUserDisabled(userID int64, disabled bool) error {
	v := 0
	if disabled {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE users SET disabled=? WHERE id=?`, v, userID)
	return err
}

type DayUsage struct {
	Day       string `json:"day"`
	Label     string `json:"label"`
	Calls     int    `json:"calls"`
	CostMicro int64  `json:"cost_micro"`
}

// AdminDailyUsage 近 N 天（含今天，按北京时间切日）的调用次数与成本，按天升序返回。
func (s *Store) AdminDailyUsage(days int) []DayUsage {
	if days <= 0 || days > 31 {
		days = 7
	}
	cst := time.FixedZone("CST", 8*3600)
	now := time.Now().In(cst)
	out := make([]DayUsage, days)
	idx := map[string]int{}
	for i := 0; i < days; i++ {
		d := now.AddDate(0, 0, -(days - 1 - i))
		key := d.Format("2006-01-02")
		out[i] = DayUsage{Day: key, Label: d.Format("01-02")}
		idx[key] = i
	}
	start := now.AddDate(0, 0, -(days - 1))
	startDay := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, cst).Unix()
	rows, err := s.db.Query(`SELECT created_at, cost_micro FROM usage_logs WHERE created_at>=?`, startDay)
	if err != nil {
		return out
	}
	var ts []int64
	var costs []int64
	for rows.Next() {
		var t, c int64
		if rows.Scan(&t, &c) == nil {
			ts = append(ts, t)
			costs = append(costs, c)
		}
	}
	rows.Close()
	for i, t := range ts {
		key := time.Unix(t, 0).In(cst).Format("2006-01-02")
		if k, ok := idx[key]; ok {
			out[k].Calls++
			out[k].CostMicro += costs[i]
		}
	}
	return out
}

type ModelUsage struct {
	ModelID   string `json:"model_id"`
	Calls     int    `json:"calls"`
	CostMicro int64  `json:"cost_micro"`
}

// AdminModelUsage 按调用次数排序的模型用量（前 6 个）。
func (s *Store) AdminModelUsage() []ModelUsage {
	rows, err := s.db.Query(`SELECT model_id, COUNT(*), IFNULL(SUM(cost_micro),0) FROM usage_logs WHERE model_id!='' GROUP BY model_id ORDER BY COUNT(*) DESC LIMIT 6`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []ModelUsage{}
	for rows.Next() {
		var m ModelUsage
		if rows.Scan(&m.ModelID, &m.Calls, &m.CostMicro) == nil {
			out = append(out, m)
		}
	}
	return out
}

// SpendToday 返回某用户和全站在 from 之后的累计花费（micro）。
func (s *Store) SpendToday(userID, from int64) (userCost, totalCost int64) {
	_ = s.db.QueryRow(`SELECT IFNULL(SUM(cost_micro),0) FROM usage_logs WHERE user_id=? AND created_at>=?`, userID, from).Scan(&userCost)
	_ = s.db.QueryRow(`SELECT IFNULL(SUM(cost_micro),0) FROM usage_logs WHERE created_at>=?`, from).Scan(&totalCost)
	return
}
