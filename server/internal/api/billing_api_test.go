package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"badseed.local/internal/store"
)

func TestPayNotifyDisabledRejectsEvenWithEmptyKey(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	o, err := st.AddPayOrder(store.PayOrder{ID: "order-disabled", UserID: u.ID, AmountMicro: 10_000_000, Title: "10 元", Channel: "alipay"})
	if err != nil {
		t.Fatal(err)
	}
	v := url.Values{}
	v.Set("out_trade_no", o.ID)
	v.Set("trade_no", "forged")
	v.Set("trade_status", "TRADE_SUCCESS")
	v.Set("money", "10.00")
	rec := postPayNotify(t, a, v, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled pay notify status=%d body=%q", rec.Code, rec.Body.String())
	}
	got, _ := st.GetPayOrder(u.ID, o.ID)
	row, _ := st.GetUserByID(u.ID)
	if got.Status != "pending" || row.BalanceMicro != 0 {
		t.Fatalf("disabled notify must not credit: order=%+v balance=%d", got, row.BalanceMicro)
	}
}

func TestPayNotifyRejectsMalformedMoney(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	const key = "pay-strict-key"
	a.cfg.PayGateway, a.cfg.PayPID, a.cfg.PayKey = "https://pay.example.com", "1001", key
	o, _ := st.AddPayOrder(store.PayOrder{ID: "order-strict", UserID: u.ID, AmountMicro: 10_000_000, Title: "10 元", Channel: "alipay"})
	for _, money := range []string{"10.00abc", "10.001", "10.0x", "0x10"} {
		v := url.Values{}
		v.Set("out_trade_no", o.ID)
		v.Set("trade_no", "t-strict")
		v.Set("trade_status", "TRADE_SUCCESS")
		v.Set("money", money)
		if rec := postPayNotify(t, a, v, key); rec.Code != http.StatusBadRequest {
			t.Fatalf("money=%q status=%d body=%q", money, rec.Code, rec.Body.String())
		}
	}
	got, _ := st.GetPayOrder(u.ID, o.ID)
	if got.Status != "pending" {
		t.Fatalf("malformed money must not credit: %+v", got)
	}
}

func TestBillingLifecyclePackagesRefundAndLedgerAPI(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	if err := st.SetRole(u.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	tok := makeToken(t, st, u, "full")
	call := func(method, path, body string) *httptest.ResponseRecorder {
		var rd *strings.Reader
		if body == "" {
			rd = strings.NewReader("")
		} else {
			rd = strings.NewReader(body)
		}
		return reqToken(a, method, path, tok, rd, "application/json")
	}

	// 1) 充值档位配置
	rec := call(http.MethodGet, "/api/admin/pay-packages", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"p100"`) {
		t.Fatalf("default packages: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPut, "/api/admin/pay-packages", `{"yuans":[20,10,50]}`)
	if rec.Code != 200 {
		t.Fatalf("save packages: %d %s", rec.Code, rec.Body.String())
	}
	var pkgResp struct {
		Packages []payPackage `json:"packages"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &pkgResp)
	if len(pkgResp.Packages) != 3 || pkgResp.Packages[0].ID != "p10" || pkgResp.Packages[1].ID != "p20" || pkgResp.Packages[2].Yuan != 50 {
		t.Fatalf("unexpected packages: %+v", pkgResp.Packages)
	}
	for _, bad := range []string{`{"yuans":[0]}`, `{"yuans":[10,10]}`, `{"yuans":[1.5]}`, `{"yuans":[]}`} {
		if rec := call(http.MethodPut, "/api/admin/pay-packages", bad); rec.Code != 400 {
			t.Fatalf("invalid packages %s: status=%d body=%s", bad, rec.Code, rec.Body.String())
		}
	}

	// 2) 开启支付并创建订单、续付、取消
	const key = "billing-e2e-key"
	a.cfg.PayGateway, a.cfg.PayPID, a.cfg.PayKey, a.cfg.PayTypes = "https://pay.example.com", "1001", key, "alipay,wxpay"
	rec = call(http.MethodPost, "/api/pay/create", `{"package_id":"p20","channel":"alipay"}`)
	if rec.Code != 200 {
		t.Fatalf("create order: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Order  store.PayOrder `json:"order"`
		PayURL string         `json:"pay_url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Order.Status != "pending" || created.Order.ExpiresAt == 0 || !strings.Contains(created.PayURL, "out_trade_no="+created.Order.ID) {
		t.Fatalf("created order/pay_url unexpected: %+v %s", created.Order, created.PayURL)
	}
	rec = call(http.MethodPost, "/api/pay/orders/"+created.Order.ID+"/pay", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"pay_url"`) {
		t.Fatalf("resume pay: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPost, "/api/pay/orders/"+created.Order.ID+"/cancel", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"closed"`) {
		t.Fatalf("cancel order: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPost, "/api/pay/orders/"+created.Order.ID+"/pay", ""); rec.Code != 400 {
		t.Fatalf("closed order pay must fail: %d %s", rec.Code, rec.Body.String())
	}

	// 3) 支付成功、流水与用户账单接口
	paidOrder, _ := st.AddPayOrder(store.PayOrder{ID: "pay-api-1", UserID: u.ID, AmountMicro: 20_000_000, Title: "余额充值 ¥20", Channel: "alipay"})
	notify := url.Values{}
	notify.Set("out_trade_no", paidOrder.ID)
	notify.Set("trade_no", "trade-api-1")
	notify.Set("trade_status", "TRADE_SUCCESS")
	notify.Set("money", "20.00")
	notify.Set("pid", "1001")
	if rec := postPayNotify(t, a, notify, key); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "success" {
		t.Fatalf("valid notify: %d %q", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/api/billing/ledger?limit=10", "")
	if rec.Code != 200 {
		t.Fatalf("billing ledger: %d %s", rec.Code, rec.Body.String())
	}
	var ledResp struct {
		Entries      []store.BalanceLedgerEntry `json:"entries"`
		Total        int                        `json:"total"`
		BalanceMicro int64                      `json:"balance_micro"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &ledResp)
	if ledResp.Total != 1 || len(ledResp.Entries) != 1 || ledResp.Entries[0].Kind != store.LedgerKindRecharge || ledResp.Entries[0].DeltaMicro != 20_000_000 || ledResp.BalanceMicro != 20_000_000 {
		t.Fatalf("ledger API unexpected: %+v", ledResp)
	}

	// 4) 管理员订单筛选/汇总 + 退款余额不足回滚 + 仅登记退款
	rec = call(http.MethodGet, "/api/admin/pay-orders?status=paid&q=dev@example.com", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"paid_micro":20000000`) || !strings.Contains(rec.Body.String(), paidOrder.ID) {
		t.Fatalf("admin pay orders filter: %d %s", rec.Code, rec.Body.String())
	}
	if _, _, err := st.DebitBalance(u.ID, 5_000_000, store.LedgerKindConsume, "session:x", "mock-model"); err != nil {
		t.Fatal(err)
	}
	// 余额只剩 15 元，尝试全额扣回 20 元必须失败且订单仍为 paid。
	rec = call(http.MethodPost, "/api/admin/pay-orders/"+paidOrder.ID+"/refund", `{"reason":"余额不足","deduct_balance":true}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "余额") {
		t.Fatalf("refund insufficient: %d %s", rec.Code, rec.Body.String())
	}
	if cur, _ := st.GetPayOrder(u.ID, paidOrder.ID); cur.Status != "paid" {
		t.Fatalf("failed refund must keep paid: %+v", cur)
	}
	rec = call(http.MethodPost, "/api/admin/pay-orders/"+paidOrder.ID+"/refund", `{"reason":"线下已退","deduct_balance":false}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"refunded"`) || !strings.Contains(rec.Body.String(), `"balance_micro":15000000`) {
		t.Fatalf("refund no-deduct: %d %s", rec.Code, rec.Body.String())
	}

	// 5) 第二笔订单：通知入账后全额退款扣回
	second, _ := st.AddPayOrder(store.PayOrder{ID: "pay-api-2", UserID: u.ID, AmountMicro: 10_000_000, Title: "余额充值 ¥10", Channel: "wxpay"})
	notify2 := url.Values{}
	notify2.Set("out_trade_no", second.ID)
	notify2.Set("trade_no", "trade-api-2")
	notify2.Set("trade_status", "TRADE_SUCCESS")
	notify2.Set("money", "10")
	notify2.Set("pid", "1001")
	if rec := postPayNotify(t, a, notify2, key); rec.Code != 200 {
		t.Fatalf("valid notify2: %d %q", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPost, "/api/admin/pay-orders/"+second.ID+"/refund", `{"reason":"全额退款"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"balance_micro":15000000`) {
		t.Fatalf("refund deduct: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPost, "/api/admin/pay-orders/"+second.ID+"/refund", `{"reason":"重复"}`); rec.Code != 400 {
		t.Fatalf("repeat refund: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/api/admin/ledger?kind=refund&q=dev@example.com", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total":1`) || !strings.Contains(rec.Body.String(), second.ID) {
		t.Fatalf("admin refund ledger: %d %s", rec.Code, rec.Body.String())
	}

	// 6) 管理员向网关主动查单并补入账
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("act") != "order" || r.URL.Query().Get("out_trade_no") == "" {
			http.Error(w, "bad query", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 1, "status": 1, "trade_no": "trade-sync"})
	}))
	defer gw.Close()
	a.cfg.PayGateway = gw.URL
	third, _ := st.AddPayOrder(store.PayOrder{ID: "pay-api-3", UserID: u.ID, AmountMicro: 10_000_000, Title: "余额充值 ¥10", Channel: "alipay"})
	rec = call(http.MethodPost, "/api/admin/pay-orders/"+third.ID+"/sync", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"credited":true`) || !strings.Contains(rec.Body.String(), `"status":"paid"`) {
		t.Fatalf("admin sync: %d %s", rec.Code, rec.Body.String())
	}
	// 已到账订单同步是幂等 no-op；请求体带过期关闭的订单查单仍可补入账。
	rec = call(http.MethodPost, "/api/admin/pay-orders/"+third.ID+"/sync", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"credited":false`) {
		t.Fatalf("admin sync idempotent: %d %s", rec.Code, rec.Body.String())
	}
	row, _ := st.GetUserByID(u.ID)
	if row.BalanceMicro != 25_000_000 {
		t.Fatalf("final balance=%d want 25000000", row.BalanceMicro)
	}
	// 已支付订单不能关闭
	if rec := call(http.MethodPost, "/api/admin/pay-orders/"+third.ID+"/close", ""); rec.Code != 400 {
		t.Fatalf("close paid order: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAdminRedeemCodeOptionsAndDisableAPI(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	if err := st.SetRole(u.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	admin := makeToken(t, st, u, "full")
	other, err := st.UpsertUser("redeemer@example.com")
	if err != nil {
		t.Fatal(err)
	}
	userTok := "bsk_full_redeemer_testtoken_1234567890abcdef"
	if _, err := st.CreateAPIToken(other.ID, "full", userTok[:12], hashAPIToken(userTok), "full"); err != nil {
		t.Fatal(err)
	}
	rec := reqToken(a, http.MethodPost, "/api/admin/codes", admin, strings.NewReader(`{"amount_yuan":12.5,"count":1,"expires_days":7,"note":"测试活动"}`), "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"expires_at"`) {
		t.Fatalf("create code with options: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Codes []string `json:"codes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if len(created.Codes) != 1 {
		t.Fatalf("codes=%v", created.Codes)
	}
	code := created.Codes[0]
	rec = reqToken(a, http.MethodGet, "/api/admin/codes", admin, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "测试活动") || !strings.Contains(rec.Body.String(), code) {
		t.Fatalf("list codes: %d %s", rec.Code, rec.Body.String())
	}
	// 非法有效期与超量被拒绝
	for _, body := range []string{`{"amount_yuan":10,"count":1,"expires_days":-1}`, `{"amount_yuan":10,"count":101}`, `{"amount_yuan":100001}`} {
		if r := reqToken(a, http.MethodPost, "/api/admin/codes", admin, strings.NewReader(body), "application/json"); r.Code != 400 {
			t.Fatalf("invalid code request %s: %d %s", body, r.Code, r.Body.String())
		}
	}
	// 停用后用户兑换失败；恢复后可兑换且写 redeem 流水
	rec = reqToken(a, http.MethodPost, "/api/admin/codes/"+code+"/disable", admin, strings.NewReader(`{"disabled":true}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodPost, "/api/redeem", userTok, strings.NewReader(`{"code":"`+code+`"}`), "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "停用") {
		t.Fatalf("redeem disabled: %d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodPost, "/api/admin/codes/"+code+"/disable", admin, strings.NewReader(`{"disabled":false}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodPost, "/api/redeem", userTok, strings.NewReader(`{"code":"`+code+`"}`), "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"balance_micro":12500000`) {
		t.Fatalf("redeem: %d %s", rec.Code, rec.Body.String())
	}
	rec = reqToken(a, http.MethodGet, "/api/billing/ledger", userTok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"kind":"redeem"`) || !strings.Contains(rec.Body.String(), code) {
		t.Fatalf("redeem ledger: %d %s", rec.Code, rec.Body.String())
	}
	// 已使用兑换码不能停用
	rec = reqToken(a, http.MethodPost, "/api/admin/codes/"+code+"/disable", admin, strings.NewReader(`{"disabled":true}`), "application/json")
	if rec.Code != 400 {
		t.Fatalf("disable used code: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPartialRefundSummaryExportAndLowBalanceAPI(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	if err := st.SetRole(u.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	tok := makeToken(t, st, u, "full")
	call := func(method, path, body string) *httptest.ResponseRecorder {
		return reqToken(a, method, path, tok, strings.NewReader(body), "application/json")
	}
	o, _ := st.AddPayOrder(store.PayOrder{ID: "partial-api-1", UserID: u.ID, AmountMicro: 10_000_000, Title: "余额充值 ¥10", Channel: "alipay"})
	if _, ok, err := st.CreditPayOrder(o.ID, "trade-partial-api"); err != nil || !ok {
		t.Fatalf("credit: ok=%v err=%v", ok, err)
	}
	rec := call(http.MethodPost, "/api/admin/pay-orders/"+o.ID+"/refund", `{"amount_yuan":3,"reason":"部分退款一","deduct_balance":true}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"partially_refunded"`) || !strings.Contains(rec.Body.String(), `"refunded_micro":3000000`) || !strings.Contains(rec.Body.String(), `"balance_micro":7000000`) {
		t.Fatalf("partial refund1: %d %s", rec.Code, rec.Body.String())
	}
	// 超过剩余金额被拒绝
	rec = call(http.MethodPost, "/api/admin/pay-orders/"+o.ID+"/refund", `{"amount_yuan":8,"reason":"超额"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "超过剩余") {
		t.Fatalf("over refund: %d %s", rec.Code, rec.Body.String())
	}
	// 非法金额
	for _, bad := range []string{`{"amount_yuan":0}`, `{"amount_yuan":-1}`, `{"amount_micro":-5}`, `{"amount_yuan":1,"amount_micro":1}`} {
		if r := call(http.MethodPost, "/api/admin/pay-orders/"+o.ID+"/refund", bad); r.Code != 400 {
			t.Fatalf("bad refund body %s: %d %s", bad, r.Code, r.Body.String())
		}
	}
	// 退剩余全部，仅登记不扣回
	rec = call(http.MethodPost, "/api/admin/pay-orders/"+o.ID+"/refund", `{"reason":"退完剩余","deduct_balance":false}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"refunded"`) || !strings.Contains(rec.Body.String(), `"refunded_micro":10000000`) || !strings.Contains(rec.Body.String(), `"balance_micro":7000000`) {
		t.Fatalf("remaining refund: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/api/admin/pay-orders/"+o.ID+"/refunds", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "部分退款一") || !strings.Contains(rec.Body.String(), "退完剩余") {
		t.Fatalf("refund list: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/api/admin/pay-orders/"+o.ID+"/refunds", "")
	_ = rec
	// 过滤 partially_refunded 与 summary
	part, _ := st.AddPayOrder(store.PayOrder{ID: "partial-api-2", UserID: u.ID, AmountMicro: 5_000_000, Title: "余额充值 ¥5", Channel: "wxpay"})
	_, _, _ = st.CreditPayOrder(part.ID, "trade-partial-api-2")
	if rec := call(http.MethodPost, "/api/admin/pay-orders/"+part.ID+"/refund", `{"amount_yuan":2,"reason":"部分二"}`); rec.Code != 200 {
		t.Fatalf("partial refund2: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/api/admin/pay-orders?status=partially_refunded", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), part.ID) || !strings.Contains(rec.Body.String(), `"partially_refunded_count":1`) || !strings.Contains(rec.Body.String(), `"refunded_micro":12000000`) {
		t.Fatalf("partial filter/summary: %d %s", rec.Code, rec.Body.String())
	}
	// 用户资金汇总
	rec = call(http.MethodGet, "/api/billing/summary", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total_credit_micro":15000000`) || !strings.Contains(rec.Body.String(), `"total_refund_micro":5000000`) || !strings.Contains(rec.Body.String(), `"balance_micro":10000000`) || !strings.Contains(rec.Body.String(), `"order_count":2`) {
		t.Fatalf("billing summary: %d %s", rec.Code, rec.Body.String())
	}
	// CSV 导出（用户流水 / 后台流水 / 后台订单）
	for _, tc := range []struct{ path, want string }{
		{"/api/billing/ledger?format=csv", "退款扣回"},
		{"/api/admin/ledger?format=csv", "用户邮箱"},
		{"/api/admin/pay-orders?format=csv", "订单号"},
	} {
		r := call(http.MethodGet, tc.path, "")
		if r.Code != 200 || !strings.Contains(r.Header().Get("Content-Type"), "text/csv") || !strings.HasPrefix(r.Body.String(), "\ufeff") || !strings.Contains(r.Body.String(), tc.want) {
			t.Fatalf("csv %s: %d ct=%s body=%q", tc.path, r.Code, r.Header().Get("Content-Type"), r.Body.String()[:160])
		}
	}
	// 余额归零提醒：只在实际扣款导致余额变 0 时发一次
	u2, _ := st.UpsertUser("low-balance@example.com")
	if _, err := st.ApplyBalance(u2.ID, 1_200_000, store.LedgerKindAdminAdjust, "admin:test", "测试余额"); err != nil {
		t.Fatal(err)
	}
	a.chargePlatformUsage(u2.ID, 700_000, "session:low", "mock-a")
	a.chargePlatformUsage(u2.ID, 400_000, "session:low2", "mock-b")
	a.chargePlatformUsage(u2.ID, 100_000, "session:low3", "mock-c") // 余额已为 0，不再重复提醒
	notes, _ := st.ListNotifications(u2.ID, 20)
	count := 0
	for _, n := range notes {
		if strings.Contains(n.Text, "余额已用完") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("low-balance notifications=%d want 1: %+v", count, notes)
	}
}
