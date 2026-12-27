package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"badseed.local/internal/store"
)

func postPayNotify(t *testing.T, a *API, values url.Values, key string) *httptest.ResponseRecorder {
	t.Helper()
	params := map[string]string{}
	for k, vs := range values {
		if len(vs) > 0 {
			params[k] = vs[0]
		}
	}
	params["sign"] = epaySign(params, key)
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/pay/notify", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	return rec
}

func TestPayNotifyCreditsOnceAndRejectsBadRequests(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	const key = "pay-test-key"
	a.cfg.PayGateway, a.cfg.PayPID, a.cfg.PayKey = "https://pay.example.com", "1001", key
	o, err := st.AddPayOrder(store.PayOrder{ID: "order-atomic-e2e", UserID: u.ID, AmountMicro: 10_000_000, Title: "10 元", Channel: "alipay"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(tradeNo string) url.Values {
		v := url.Values{}
		v.Set("out_trade_no", o.ID)
		v.Set("trade_no", tradeNo)
		v.Set("trade_status", "TRADE_SUCCESS")
		v.Set("money", "10.00")
		v.Set("pid", "1001")
		return v
	}
	// 错误签名不得入账。
	bad := mk("trade-bad")
	req := httptest.NewRequest(http.MethodPost, "/api/pay/notify", strings.NewReader(bad.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad sign status=%d body=%q", rec.Code, rec.Body.String())
	}
	// 金额不符不得入账。
	wrongMoney := mk("trade-money")
	wrongMoney.Set("money", "9.99")
	if rec := postPayNotify(t, a, wrongMoney, key); rec.Code != http.StatusBadRequest {
		t.Fatalf("money mismatch status=%d body=%q", rec.Code, rec.Body.String())
	}
	// 重复回调：都回 success，但余额只增加一次。
	for i := 0; i < 2; i++ {
		rec := postPayNotify(t, a, mk("trade-ok"), key)
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "success" {
			t.Fatalf("notify #%d status=%d body=%q", i+1, rec.Code, rec.Body.String())
		}
	}
	got, err := st.GetPayOrder(u.ID, o.ID)
	if err != nil || got.Status != "paid" || got.TradeNo != "trade-ok" {
		t.Fatalf("order after notify: %+v err=%v", got, err)
	}
	row, err := st.GetUserByID(u.ID)
	if err != nil || row.BalanceMicro != 10_000_000 {
		t.Fatalf("balance=%d err=%v, want 10000000", row.BalanceMicro, err)
	}
	// 超限请求体在 ParseForm 前被拒绝。
	huge := "out_trade_no=" + o.ID + "&pad=" + strings.Repeat("x", 70<<10)
	req = httptest.NewRequest(http.MethodPost, "/api/pay/notify", strings.NewReader(huge))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("oversize notify status=%d body=%q", rec.Code, rec.Body.String())
	}
}
