package api

import (
	"crypto/md5"
	"crypto/subtle"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/store"
)

// 资金与计费模块：在线充值（易支付兼容网关）、订单、余额账本、兑换码与管理员调账。
// 未配置 BS_PAY_GATEWAY / BS_PAY_PID / BS_PAY_KEY 时在线支付关闭，但订单查询、兑换码、账本仍可用。

type payPackage struct {
	ID   string  `json:"id"`
	Yuan float64 `json:"yuan"`
}

const payPackagesSettingKey = "pay_packages"

func defaultPayPackages() []payPackage {
	return []payPackage{{"p10", 10}, {"p30", 30}, {"p50", 50}, {"p100", 100}}
}

func validPayPackageYuan(v float64) bool {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > 100000 {
		return false
	}
	return v == math.Trunc(v)
}

// payPackages 读取管理员配置的充值档位；未配置或配置损坏时回退默认 10/30/50/100 元。
func (a *API) payPackages() []payPackage {
	raw := strings.TrimSpace(a.st.GetSiteSetting(payPackagesSettingKey))
	if raw != "" {
		var list []payPackage
		if json.Unmarshal([]byte(raw), &list) == nil {
			out := make([]payPackage, 0, len(list))
			seen := map[string]bool{}
			for _, p := range list {
				if p.ID == "" || seen[p.ID] || !validPayPackageYuan(p.Yuan) {
					continue
				}
				seen[p.ID] = true
				out = append(out, p)
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	return defaultPayPackages()
}

func (a *API) payEnabled() bool {
	c := a.payCfg()
	return c.Gateway != "" && c.PID != "" && c.Key != ""
}

func (a *API) payChannels() []string {
	out := []string{}
	for _, c := range strings.Split(a.payCfg().Types, ",") {
		c = strings.ToLower(strings.TrimSpace(c))
		if c != "" {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		out = []string{"alipay"}
	}
	return out
}

func (a *API) publicBase(r *http.Request) string {
	if strings.TrimSpace(a.cfg.PublicURL) != "" {
		return strings.TrimRight(a.cfg.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// epaySign 按易支付规则：去掉 sign/sign_type 和空值，按参数名 ASCII 升序拼成 k=v&k=v，末尾直接接 key，取 md5 小写。
func epaySign(params map[string]string, key string) string {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if k == "sign" || k == "sign_type" || v == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	sum := md5.Sum([]byte(strings.Join(parts, "&") + key))
	return hex.EncodeToString(sum[:])
}

func microToYuanStr(micro int64) string {
	return fmt.Sprintf("%.2f", float64(micro)/1_000_000)
}

// parseYuanMicro 严格解析元金额字符串为微元整数：只接受非负十进制数、最多两位小数（多余的零允许），
// 避免原先 Sscanf("%f") 把 "10.00abc" 也当成 10 元或浮点累计误差。
func parseYuanMicro(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "-") {
		return 0, false
	}
	s = strings.TrimPrefix(s, "+")
	if s == "" {
		return 0, false
	}
	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return 0, false
	}
	wholeStr := parts[0]
	if wholeStr == "" {
		return 0, false
	}
	if len(wholeStr) > 9 {
		return 0, false
	}
	var whole int64
	for _, c := range wholeStr {
		if c < '0' || c > '9' {
			return 0, false
		}
		whole = whole*10 + int64(c-'0')
	}
	if whole > 1_000_000 {
		return 0, false
	}
	var frac int64
	if len(parts) == 2 {
		f := parts[1]
		for _, c := range f {
			if c < '0' || c > '9' {
				return 0, false
			}
		}
		for _, c := range f[minInt(2, len(f)):] {
			if c != '0' {
				return 0, false
			}
		}
		if len(f) >= 1 {
			frac += int64(f[0]-'0') * 100_000
		}
		if len(f) >= 2 {
			frac += int64(f[1]-'0') * 10_000
		}
	}
	return whole*1_000_000 + frac, true
}

func queryInt(r *http.Request, key string, def int) int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

// queryTime 解析导出筛选时间：支持 Unix 秒或 YYYY-MM-DD；to 参数取当天 23:59:59。
func queryTime(r *http.Request, key string, endOfDay bool) int64 {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return 0
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
		return n
	}
	t, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil {
		return 0
	}
	if endOfDay {
		t = t.Add(24*time.Hour - time.Second)
	}
	return t.Unix()
}

func csvTime(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).Format("2006-01-02 15:04:05")
}

func csvYuan(micro int64) string {
	return strconv.FormatFloat(float64(micro)/1_000_000, 'f', 2, 64)
}

func writeCSVHeaders(w http.ResponseWriter, filename string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("\xef\xbb\xbf"))
}

func writeLedgerCSV(w http.ResponseWriter, entries []store.BalanceLedgerEntry, includeEmail bool) {
	writeCSVHeaders(w, "badseed-ledger-"+time.Now().Format("20060102")+".csv")
	cw := csv.NewWriter(w)
	header := []string{"时间", "类型", "变动金额(元)", "变动后余额(元)", "关联", "备注"}
	if includeEmail {
		header = append([]string{"用户邮箱"}, header...)
	}
	_ = cw.Write(header)
	for _, e := range entries {
		row := []string{csvTime(e.CreatedAt), e.Kind, csvYuan(e.DeltaMicro), csvYuan(e.BalanceAfterMicro), e.RefID, e.Note}
		if includeEmail {
			row = append([]string{e.Email}, row...)
		}
		_ = cw.Write(row)
	}
	cw.Flush()
}

func (a *API) buildPayURL(r *http.Request, o store.PayOrder) string {
	base := a.publicBase(r)
	pc := a.payCfg()
	params := map[string]string{
		"pid":          pc.PID,
		"type":         o.Channel,
		"out_trade_no": o.ID,
		"notify_url":   base + "/api/pay/notify",
		"return_url":   base + "/?out_trade_no=" + o.ID,
		"name":         o.Title,
		"money":        microToYuanStr(o.AmountMicro),
		"sitename":     "Badseed",
	}
	params["sign"] = epaySign(params, pc.Key)
	params["sign_type"] = "MD5"
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	return strings.TrimRight(pc.Gateway, "/") + "/submit.php?" + q.Encode()
}

func (a *API) handlePayInfo(w http.ResponseWriter, r *http.Request, u store.User) {
	_, _ = a.st.CloseExpiredPayOrders(0)
	orders, total, _ := a.st.ListPayOrdersFiltered(store.PayOrderFilter{UserID: u.ID, Limit: 20})
	row, _ := a.st.GetUserByID(u.ID)
	writeJSON(w, 200, map[string]any{
		"enabled":       a.payEnabled(),
		"types":         a.payChannels(),
		"packages":      a.payPackages(),
		"orders":        orders,
		"orders_total":  total,
		"balance_micro": row.BalanceMicro,
		"expires_hours": int(store.PayOrderTTL() / time.Hour),
	})
}

func (a *API) handlePayCreate(w http.ResponseWriter, r *http.Request, u store.User) {
	if !a.payEnabled() {
		writeErr(w, 400, "在线支付还没有开通，请用兑换码或联系管理员充值")
		return
	}
	var in struct {
		PackageID string `json:"package_id"`
		Channel   string `json:"channel"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	var pkg *payPackage
	packages := a.payPackages()
	for i := range packages {
		if packages[i].ID == in.PackageID {
			pkg = &packages[i]
			break
		}
	}
	if pkg == nil {
		writeErr(w, 400, "请选择一个充值档位")
		return
	}
	ch := strings.ToLower(strings.TrimSpace(in.Channel))
	okCh := false
	for _, c := range a.payChannels() {
		if c == ch {
			okCh = true
			break
		}
	}
	if !okCh {
		writeErr(w, 400, "不支持的支付方式")
		return
	}
	amountMicro := int64(math.Round(pkg.Yuan * 1_000_000))
	order := store.PayOrder{
		ID:          "BS" + time.Now().Format("20060102150405") + strings.ToUpper(store.NewID()[:8]),
		UserID:      u.ID,
		AmountMicro: amountMicro,
		Title:       fmt.Sprintf("余额充值 ¥%.0f", pkg.Yuan),
		Channel:     ch,
	}
	saved, err := a.st.AddPayOrder(order)
	if err != nil {
		writeErr(w, 500, "创建订单失败")
		return
	}
	writeJSON(w, 200, map[string]any{"order": saved, "pay_url": a.buildPayURL(r, saved)})
}

// handlePayOrderPay 为本人仍待支付且未过期的订单重新生成网关支付地址（离开支付页后可继续支付）。
func (a *API) handlePayOrderPay(w http.ResponseWriter, r *http.Request, u store.User) {
	if !a.payEnabled() {
		writeErr(w, 400, "在线支付还没有开通")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	_, _ = a.st.CloseExpiredPayOrders(0)
	o, err := a.st.GetPayOrder(u.ID, id)
	if err != nil {
		writeErr(w, 404, "订单不存在")
		return
	}
	switch o.Status {
	case "paid":
		writeErr(w, 400, "这笔订单已经支付成功，无需重复支付")
		return
	case "refunded":
		writeErr(w, 400, "这笔订单已经退款")
		return
	case "closed":
		writeErr(w, 400, "这笔订单已关闭或已过期，请重新下单")
		return
	}
	okCh := false
	for _, c := range a.payChannels() {
		if c == o.Channel {
			okCh = true
			break
		}
	}
	if !okCh {
		writeErr(w, 400, "原支付方式当前不可用，请重新下单")
		return
	}
	writeJSON(w, 200, map[string]any{"order": o, "pay_url": a.buildPayURL(r, o)})
}

func (a *API) handlePayOrderCancel(w http.ResponseWriter, r *http.Request, u store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	_, _ = a.st.CloseExpiredPayOrders(0)
	o, err := a.st.GetPayOrder(u.ID, id)
	if err != nil {
		writeErr(w, 404, "订单不存在")
		return
	}
	switch o.Status {
	case "paid":
		writeErr(w, 400, "这笔订单已支付，不能取消")
		return
	case "refunded":
		writeErr(w, 400, "这笔订单已退款")
		return
	case "closed":
		writeJSON(w, 200, map[string]any{"order": o})
		return
	}
	changed, err := a.st.ClosePayOrder(id, u.ID)
	if err != nil {
		writeErr(w, 500, "取消订单失败")
		return
	}
	if !changed {
		if cur, err := a.st.GetPayOrder(u.ID, id); err == nil {
			if cur.Status == "paid" {
				writeErr(w, 400, "这笔订单已支付，不能取消")
				return
			}
			writeJSON(w, 200, map[string]any{"order": cur})
			return
		}
		writeErr(w, 500, "取消订单失败")
		return
	}
	o.Status = "closed"
	writeJSON(w, 200, map[string]any{"order": o})
}

// creditPayOrder 幂等入账：只有把订单从待支付/已关闭改成 paid 的那一次才加余额、写流水、发通知。
func (a *API) creditPayOrder(id, tradeNo string) bool {
	o, changed, err := a.st.CreditPayOrder(id, tradeNo)
	if err != nil || !changed {
		return false
	}
	a.notifyUser(o.UserID, fmt.Sprintf("充值到账：¥%s（订单 %s）", microToYuanStr(o.AmountMicro), o.ID), false)
	return true
}

func (a *API) handlePayNotify(w http.ResponseWriter, r *http.Request) {
	// 公开回调入口：先限制表单请求体，避免未验签前的超大 POST 被 ParseForm 整体读入内存。
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("bad form"))
		return
	}
	params := map[string]string{}
	for k, vs := range r.Form {
		if len(vs) > 0 {
			params[k] = vs[0]
		}
	}
	pc := a.payCfg()
	// 未配置或缺少密钥时绝不能拿空 key 验签，否则任何人都能伪造到账回调。
	if pc.Gateway == "" || pc.PID == "" || pc.Key == "" {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("payment disabled"))
		return
	}
	if pid := strings.TrimSpace(params["pid"]); pid != "" && pid != pc.PID {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("pid mismatch"))
		return
	}
	expect := epaySign(params, pc.Key)
	gotSign := strings.ToLower(params["sign"])
	if subtle.ConstantTimeCompare([]byte(expect), []byte(gotSign)) != 1 {
		w.WriteHeader(400)
		_, _ = w.Write([]byte("sign error"))
		return
	}
	status := params["trade_status"]
	if status != "TRADE_SUCCESS" && status != "TRADE_FINISHED" {
		_, _ = w.Write([]byte("success")) // 非成功状态也回 success，避免网关反复重试
		return
	}
	o, err := a.st.GetPayOrder(0, params["out_trade_no"])
	if err != nil {
		w.WriteHeader(400)
		_, _ = w.Write([]byte("order not found"))
		return
	}
	paidMicro, ok := parseYuanMicro(params["money"])
	if !ok || paidMicro != o.AmountMicro {
		w.WriteHeader(400)
		_, _ = w.Write([]byte("money mismatch"))
		return
	}
	if !a.creditPayOrder(o.ID, params["trade_no"]) {
		// 入账失败（例如数据库短暂繁忙）时订单仍未支付：返回非 success 让网关按协议重试；
		// 已经由另一路回调成功入账的幂等重复回调仍回 success，避免网关做无意义重试。
		if cur, gerr := a.st.GetPayOrder(0, o.ID); gerr != nil || cur.Status != "paid" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("credit failed, retry"))
			return
		}
	}
	_, _ = w.Write([]byte("success"))
}

// queryGatewayOrder 主动向易支付查单，防止回调还没到用户先回到站内。
func (a *API) queryGatewayOrder(orderID string) (paid bool, tradeNo string) {
	if !a.payEnabled() {
		return false, ""
	}
	q := url.Values{}
	q.Set("act", "order")
	pc := a.payCfg()
	q.Set("pid", pc.PID)
	q.Set("key", pc.Key)
	q.Set("out_trade_no", orderID)
	cli := &http.Client{Timeout: 6 * time.Second}
	resp, err := cli.Get(strings.TrimRight(pc.Gateway, "/") + "/api.php?" + q.Encode())
	if err != nil {
		return false, ""
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		Code    int    `json:"code"`
		Status  int    `json:"status"`
		TradeNo string `json:"trade_no"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return false, ""
	}
	return out.Code == 1 && out.Status == 1, out.TradeNo
}

func (a *API) handlePayStatus(w http.ResponseWriter, r *http.Request, u store.User) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeErr(w, 400, "缺少订单号")
		return
	}
	_, _ = a.st.CloseExpiredPayOrders(0)
	o, err := a.st.GetPayOrder(u.ID, id)
	if err != nil {
		writeErr(w, 404, "订单不存在")
		return
	}
	if o.Status == "pending" && a.payEnabled() {
		if paid, tradeNo := a.queryGatewayOrder(o.ID); paid {
			a.creditPayOrder(o.ID, tradeNo)
			if o2, err := a.st.GetPayOrder(u.ID, id); err == nil {
				o = o2
			}
		}
	}
	if o.Status == "pending" && o.ExpiresAt > 0 && o.ExpiresAt <= time.Now().Unix() {
		_, _ = a.st.ClosePayOrder(o.ID, u.ID)
		if o2, err := a.st.GetPayOrder(u.ID, id); err == nil {
			o = o2
		}
	}
	writeJSON(w, 200, map[string]any{"order": o})
}

func (a *API) handleBillingLedger(w http.ResponseWriter, r *http.Request, u store.User) {
	export := strings.EqualFold(r.URL.Query().Get("format"), "csv")
	q := store.LedgerQuery{
		UserID: u.ID,
		Kind:   r.URL.Query().Get("kind"),
		From:   queryTime(r, "from", false),
		To:     queryTime(r, "to", true),
		Limit:  queryInt(r, "limit", 20),
		Offset: queryInt(r, "offset", 0),
		Export: export,
	}
	if export {
		q.Limit = 5000
		q.Offset = 0
	}
	entries, total, err := a.st.ListBalanceLedger(q)
	if err != nil {
		writeErr(w, 500, "读取资金流水失败")
		return
	}
	if export {
		writeLedgerCSV(w, entries, false)
		return
	}
	row, _ := a.st.GetUserByID(u.ID)
	writeJSON(w, 200, map[string]any{
		"entries": entries, "total": total,
		"limit": queryInt(r, "limit", 20), "offset": queryInt(r, "offset", 0),
		"balance_micro": row.BalanceMicro,
	})
}

func (a *API) handleBillingSummary(w http.ResponseWriter, r *http.Request, u store.User) {
	summary, err := a.st.BillingSummary(u.ID)
	if err != nil {
		writeErr(w, 500, "读取资金汇总失败")
		return
	}
	writeJSON(w, 200, summary)
}

// ---------- 管理后台：充值订单、退款、档位与全站流水 ----------

func (a *API) handleAdminPayOrders(w http.ResponseWriter, r *http.Request, u store.User) {
	_, _ = a.st.CloseExpiredPayOrders(0)
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	switch status {
	case "", "pending", "paid", "closed", "partially_refunded", "refunded":
	default:
		status = ""
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := queryInt(r, "limit", 50)
	offset := queryInt(r, "offset", 0)
	export := strings.EqualFold(r.URL.Query().Get("format"), "csv")
	list, total, err := a.st.ListPayOrdersFiltered(store.PayOrderFilter{Status: status, Query: q, Limit: limit, Offset: offset, Export: export})
	if err != nil {
		writeErr(w, 500, "读取订单失败")
		return
	}
	if export {
		writeCSVHeaders(w, "badseed-pay-orders-"+time.Now().Format("20060102")+".csv")
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{"订单号", "用户邮箱", "金额(元)", "标题", "渠道", "状态", "网关流水", "已退(元)", "下单时间", "支付时间", "退款时间", "退款原因"})
		for _, o := range list {
			_ = cw.Write([]string{o.ID, o.Email, csvYuan(o.AmountMicro), o.Title, o.Channel, o.Status, o.TradeNo, csvYuan(o.RefundedMicro), csvTime(o.CreatedAt), csvTime(o.PaidAt), csvTime(o.RefundedAt), o.RefundReason})
		}
		cw.Flush()
		return
	}
	summary, _ := a.st.PayOrderSummary()
	writeJSON(w, 200, map[string]any{
		"orders": list, "total": total, "limit": limit, "offset": offset,
		"summary": summary, "enabled": a.payEnabled(), "gateway": a.payCfg().Gateway,
		"packages": a.payPackages(),
	})
}

func (a *API) handleAdminSyncPayOrder(w http.ResponseWriter, r *http.Request, u store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	o, err := a.st.GetPayOrder(0, id)
	if err != nil {
		writeErr(w, 404, "订单不存在")
		return
	}
	if o.Status == "paid" || o.Status == "refunded" {
		writeJSON(w, 200, map[string]any{"order": o, "gateway_paid": o.Status == "paid", "credited": false, "message": "订单已是终态，无需同步"})
		return
	}
	if !a.payEnabled() {
		writeErr(w, 400, "在线支付尚未配置，无法向网关查单")
		return
	}
	gatewayPaid, tradeNo := a.queryGatewayOrder(o.ID)
	credited := false
	if gatewayPaid {
		credited = a.creditPayOrder(o.ID, tradeNo)
	}
	cur, err := a.st.GetPayOrder(0, o.ID)
	if err != nil {
		writeErr(w, 500, "读取订单失败")
		return
	}
	if gatewayPaid && cur.Status != "paid" {
		writeErr(w, 500, "网关已支付但入账失败，请稍后重试")
		return
	}
	a.audit(u, "同步支付订单", "pay:"+id, fmt.Sprintf("gateway_paid=%v credited=%v status=%s", gatewayPaid, credited, cur.Status))
	msg := "网关尚未支付"
	if cur.Status == "paid" {
		if credited {
			msg = "已确认到账并入账"
		} else {
			msg = "订单已到账"
		}
	} else if cur.Status == "refunded" {
		msg = "订单已退款"
	}
	writeJSON(w, 200, map[string]any{"order": cur, "gateway_paid": gatewayPaid, "credited": credited, "message": msg})
}

func (a *API) handleAdminClosePayOrder(w http.ResponseWriter, r *http.Request, u store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	o, err := a.st.GetPayOrder(0, id)
	if err != nil {
		writeErr(w, 404, "订单不存在")
		return
	}
	if o.Status == "paid" || o.Status == "refunded" {
		writeErr(w, 400, "已支付或已退款订单不能关闭")
		return
	}
	changed, err := a.st.ClosePayOrder(id, 0)
	if err != nil {
		writeErr(w, 500, "关闭订单失败")
		return
	}
	cur, err := a.st.GetPayOrder(0, id)
	if err != nil {
		writeErr(w, 500, "读取订单失败")
		return
	}
	if changed {
		a.audit(u, "关闭支付订单", "pay:"+id, "status=closed")
	}
	writeJSON(w, 200, map[string]any{"order": cur, "changed": changed})
}

func (a *API) handleAdminRefundPayOrder(w http.ResponseWriter, r *http.Request, u store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	var in struct {
		Reason        string   `json:"reason"`
		DeductBalance *bool    `json:"deduct_balance"`
		AmountYuan    *float64 `json:"amount_yuan"`
		AmountMicro   *int64   `json:"amount_micro"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	deduct := true
	if in.DeductBalance != nil {
		deduct = *in.DeductBalance
	}
	var amountMicro int64
	if in.AmountMicro != nil && in.AmountYuan != nil {
		writeErr(w, 400, "amount_yuan 与 amount_micro 只能传一个")
		return
	}
	if in.AmountMicro != nil {
		amountMicro = *in.AmountMicro
		if amountMicro <= 0 {
			writeErr(w, 400, "退款金额必须大于 0")
			return
		}
	}
	if in.AmountYuan != nil {
		y := *in.AmountYuan
		if math.IsNaN(y) || math.IsInf(y, 0) || y <= 0 || y > 100000 {
			writeErr(w, 400, "退款金额必须在 0–100000 元之间")
			return
		}
		amountMicro = int64(math.Round(y * 1_000_000))
		if amountMicro <= 0 {
			writeErr(w, 400, "退款金额必须大于 0")
			return
		}
	}
	o, balance, err := a.st.RefundPayOrderAmount(id, amountMicro, in.Reason, deduct, u.ID)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	lastAmount := o.RefundedMicro
	if refunds, e := a.st.ListPayRefunds(id); e == nil && len(refunds) > 0 {
		lastAmount = refunds[len(refunds)-1].AmountMicro
	}
	if deduct {
		a.notifyUser(o.UserID, fmt.Sprintf("订单 %s 已退款 ¥%s（累计 ¥%s），已扣回余额 ¥%s", o.ID, microToYuanStr(lastAmount), microToYuanStr(o.RefundedMicro), microToYuanStr(lastAmount)), false)
	} else {
		a.notifyUser(o.UserID, fmt.Sprintf("订单 %s 已登记退款 ¥%s（累计 ¥%s，余额未扣回）", o.ID, microToYuanStr(lastAmount), microToYuanStr(o.RefundedMicro)), false)
	}
	a.audit(u, "订单退款", "pay:"+id, fmt.Sprintf("amount_micro=%d total_refunded_micro=%d deduct=%v reason=%s", lastAmount, o.RefundedMicro, deduct, strings.TrimSpace(in.Reason)))
	writeJSON(w, 200, map[string]any{"order": o, "balance_micro": balance, "refunded_micro": lastAmount})
}

func (a *API) handleAdminPayPackages(w http.ResponseWriter, r *http.Request, u store.User) {
	if r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]any{"packages": a.payPackages()})
		return
	}
	var in struct {
		Yuans []float64 `json:"yuans"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if len(in.Yuans) == 0 || len(in.Yuans) > 20 {
		writeErr(w, 400, "请填写 1–20 个充值档位")
		return
	}
	seen := map[int64]bool{}
	packages := make([]payPackage, 0, len(in.Yuans))
	for _, y := range in.Yuans {
		if !validPayPackageYuan(y) {
			writeErr(w, 400, "每个档位必须是 1–100000 之间的整数元")
			return
		}
		n := int64(y)
		if seen[n] {
			writeErr(w, 400, "充值档位不能重复")
			return
		}
		seen[n] = true
		packages = append(packages, payPackage{ID: fmt.Sprintf("p%d", n), Yuan: float64(n)})
	}
	sort.Slice(packages, func(i, j int) bool { return packages[i].Yuan < packages[j].Yuan })
	raw, _ := json.Marshal(packages)
	if err := a.st.SetSiteSetting(payPackagesSettingKey, string(raw)); err != nil {
		writeErr(w, 500, "保存充值档位失败")
		return
	}
	a.audit(u, "修改充值档位", "pay-packages", string(raw))
	writeJSON(w, 200, map[string]any{"packages": packages})
}

func (a *API) handleAdminPayOrderRefunds(w http.ResponseWriter, r *http.Request, u store.User) {
	id := strings.TrimSpace(r.PathValue("id"))
	if _, err := a.st.GetPayOrder(0, id); err != nil {
		writeErr(w, 404, "订单不存在")
		return
	}
	refunds, err := a.st.ListPayRefunds(id)
	if err != nil {
		writeErr(w, 500, "读取退款记录失败")
		return
	}
	writeJSON(w, 200, map[string]any{"refunds": refunds})
}

func (a *API) handleAdminLedger(w http.ResponseWriter, r *http.Request, u store.User) {
	export := strings.EqualFold(r.URL.Query().Get("format"), "csv")
	q := store.LedgerQuery{
		Query:  r.URL.Query().Get("q"),
		Kind:   r.URL.Query().Get("kind"),
		From:   queryTime(r, "from", false),
		To:     queryTime(r, "to", true),
		Limit:  queryInt(r, "limit", 50),
		Offset: queryInt(r, "offset", 0),
		Export: export,
	}
	if export {
		q.Limit = 5000
		q.Offset = 0
	}
	entries, total, err := a.st.ListBalanceLedger(q)
	if err != nil {
		writeErr(w, 500, "读取资金流水失败")
		return
	}
	if export {
		writeLedgerCSV(w, entries, true)
		return
	}
	writeJSON(w, 200, map[string]any{
		"entries": entries, "total": total,
		"limit": queryInt(r, "limit", 50), "offset": queryInt(r, "offset", 0),
	})
}
