package api

import (
	"testing"
	"time"
)

func TestRateLimiterBurstAndIsolation(t *testing.T) {
	l := newRateLimiter()
	for i := 0; i < 2; i++ {
		if !l.allow("a", 2, time.Minute) {
			t.Fatalf("第 %d 次应放行", i+1)
		}
	}
	if l.allow("a", 2, time.Minute) {
		t.Fatal("超过窗口上限应拒绝")
	}
	if !l.allow("b", 2, time.Minute) {
		t.Fatal("不同 key 应独立计数")
	}
	if !l.allow("unlimited", 0, time.Minute) {
		t.Fatal("max<=0 应不限制")
	}
}
