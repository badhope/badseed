package api

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"badseed.local/internal/store"
)

// 在线充值：对接「易支付」兼容网关（彩虹易支付等），签名 MD5，回调 GET/POST 表单。
// 未配置 BS_PAY_GATEWAY / BS_PAY_PID / BS_PAY_KEY 时自动关闭，用户仍可用兑换码或管理员调余额。

type payPackage struct {
	ID   string  `json:"id"`
	Yuan float64 `json:"yuan"`
}

var payPackages = []payPackage{{"p10", 10}, {"p30", 30}, {"p50", 50}, {"p100", 100}}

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

func yuanStrToMicro(s string) int64 {
	var f float64
	_, _ = fmt.Sscanf(strings.TrimSpace(s), "%f", &f)
	return int64(math.Round(f * 1_000_000))
}

func (a *API) handlePayInfo(w http.ResponseWriter, r *http.Request, u store.User) {
	orders, _ := a.st.ListPayOrders(u.ID, 10)
	writeJSON(w, 200, map[string]any{
		"enabled":  a.payEnabled(),
		"types":    a.payChannels(),
		"packages": payPackages,
		"orders":   orders,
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
	for i := range payPackages {
		if payPackages[i].ID == in.PackageID {
			pkg = &payPackages[i]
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
	amountMicro := int64(pkg.Yuan * 1_000_000)
	order := store.PayOrder{
		ID:          "BS" + time.Now().Format("20060102150405") + strings.ToUpper(store.NewID()[:6]),
		UserID:      u.ID,
		AmountMicro: amountMicro,
		Title:       fmt.Sprintf("余额充值 %.0f 元", pkg.Yuan),
		Channel:     ch,
	}
	saved, err := a.st.AddPayOrder(order)
	if err != nil {
		writeErr(w, 500, "创建订单失败")
		return
	}
	order = saved
	base := a.publicBase(r)
	pc := a.payCfg()
	params := map[string]string{
		"pid":          pc.PID,
		"type":         ch,
		"out_trade_no": order.ID,
		"notify_url":   base + "/api/pay/notify",
		"return_url":   base + "/?out_trade_no=" + order.ID,
		"name":         order.Title,
		"money":        microToYuanStr(amountMicro),
		"sitename":     "Badseed",
	}
	params["sign"] = epaySign(params, pc.Key)
	params["sign_type"] = "MD5"
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	payURL := strings.TrimRight(pc.Gateway, "/") + "/submit.php?" + q.Encode()
	writeJSON(w, 200, map[string]any{"order": order, "pay_url": payURL})
}

// creditPayOrder 幂等入账：只有把订单从 pending 改成 paid 的那一次才加余额、发通知。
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
	expect := epaySign(params, a.payCfg().Key)
	if !strings.EqualFold(expect, params["sign"]) {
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
	if yuanStrToMicro(params["money"]) != o.AmountMicro {
		w.WriteHeader(400)
		_, _ = w.Write([]byte("money mismatch"))
		return
	}
	if !a.creditPayOrder(o.ID, params["trade_no"]) {
		// 入账失败（例如数据库短暂繁忙）时订单仍是 pending：返回非 success 让网关按协议重试；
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
	writeJSON(w, 200, map[string]any{"order": o})
}

func (a *API) handleAdminPayOrders(w http.ResponseWriter, r *http.Request, u store.User) {
	list, _ := a.st.ListAllPayOrders(100)
	writeJSON(w, 200, map[string]any{"orders": list, "enabled": a.payEnabled(), "gateway": a.payCfg().Gateway})
}
