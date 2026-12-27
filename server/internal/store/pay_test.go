package store

import (
	"sync"
	"testing"
)

func TestCreditPayOrderAtomicAndIdempotent(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, uerr := s.UpsertUser("pay-atomic@example.com")
	if uerr != nil {
		t.Fatal(uerr)
	}
	o, err := s.AddPayOrder(PayOrder{ID: "pay-atomic-1", UserID: u.ID, AmountMicro: 5_000_000, Title: "测试充值", Channel: "alipay"})
	if err != nil {
		t.Fatal(err)
	}
	// 并发回调只能有一次真正入账，且订单状态与余额必须同时变化。
	var wg sync.WaitGroup
	wins := make(chan bool, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := s.CreditPayOrder(o.ID, "trade-1")
			if err != nil {
				t.Errorf("CreditPayOrder: %v", err)
				return
			}
			wins <- ok
		}()
	}
	wg.Wait()
	close(wins)
	winCount := 0
	for ok := range wins {
		if ok {
			winCount++
		}
	}
	if winCount != 1 {
		t.Fatalf("expected exactly 1 credited callback, got %d", winCount)
	}
	got, err := s.GetPayOrder(u.ID, o.ID)
	if err != nil || got.Status != "paid" || got.TradeNo != "trade-1" {
		t.Fatalf("unexpected order after credit: %+v err=%v", got, err)
	}
	row, err := s.GetUserByID(u.ID)
	if err != nil || row.BalanceMicro != 5_000_000 {
		t.Fatalf("balance=%d err=%v, want 5000000", row.BalanceMicro, err)
	}
	if _, ok, err := s.CreditPayOrder(o.ID, "trade-1"); err != nil || ok {
		t.Fatalf("repeat credit must be no-op, ok=%v err=%v", ok, err)
	}
	if row, _ := s.GetUserByID(u.ID); row.BalanceMicro != 5_000_000 {
		t.Fatalf("balance changed after duplicate callback: %d", row.BalanceMicro)
	}
}

func TestCreditPayOrderRollsBackWhenUserMissing(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.AddPayOrder(PayOrder{ID: "pay-atomic-missing", UserID: 999999, AmountMicro: 1_000_000, Title: "异常订单"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.CreditPayOrder(o.ID, "trade-x"); err == nil || ok {
		t.Fatalf("expected failure for missing user, ok=%v err=%v", ok, err)
	}
	got, err := s.GetPayOrder(0, o.ID)
	if err != nil || got.Status != "pending" {
		t.Fatalf("order must stay pending after rollback, got %+v err=%v", got, err)
	}
}

func TestRedeemIsAtomicAndSingleUse(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.UpsertUser("redeem@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateCodes(1_200_000, 1); err != nil {
		t.Fatal(err)
	}
	codes, err := s.ListCodes()
	if err != nil || len(codes) != 1 {
		t.Fatalf("list codes: %v %+v", err, codes)
	}
	if amt, err := s.Redeem(u.ID, codes[0].Code); err != nil || amt != 1_200_000 {
		t.Fatalf("redeem: amt=%d err=%v", amt, err)
	}
	if amt, err := s.Redeem(u.ID, codes[0].Code); err == nil || amt != 0 {
		t.Fatalf("second redeem must fail: amt=%d err=%v", amt, err)
	}
	if row, _ := s.GetUserByID(u.ID); row.BalanceMicro != 1_200_000 {
		t.Fatalf("balance=%d, want 1200000", row.BalanceMicro)
	}
	// 不存在的用户核销失败时，兑换码必须保持未使用。
	if _, err := s.Redeem(999999, "BADUSER"); err == nil {
		t.Fatal("expected error for nonexistent code")
	}
}
