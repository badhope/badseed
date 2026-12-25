package workdays

import (
	"testing"
	"time"
)

func TestChinaOfficialCalendar(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	if Coverage() != "2025–2026" {
		t.Fatalf("内置日历覆盖年份应为 2025–2026，实际 %q", Coverage())
	}
	cases := []struct {
		date string
		want bool
		note string
	}{
		{"2025-01-28", false, "2025 春节除夕休市"},
		{"2025-01-26", true, "2025 春节调休上班（周日）"},
		{"2026-01-01", false, "2026 元旦法定节假日"},
		{"2026-01-02", false, "2026 元旦调休"},
		{"2026-01-04", true, "2026 元旦调休上班（周日）"},
		{"2026-01-05", true, "普通周一"},
		{"2026-01-10", false, "普通周六"},
		{"2026-02-14", true, "2026 春节前调休上班（周六）"},
	}
	for _, c := range cases {
		d, perr := time.ParseInLocation("2006-01-02", c.date, loc)
		if perr != nil {
			t.Fatal(perr)
		}
		if got := IsWorkday(d, loc); got != c.want {
			t.Errorf("%s (%s): IsWorkday=%v, want %v", c.date, c.note, got, c.want)
		}
	}
	// 未内嵌的年份保守回退到周一至周五，不猜测未来的调休安排。
	d, _ := time.ParseInLocation("2006-01-02", "2027-01-01", loc)
	if !IsWorkday(d, loc) || YearCovered(2027) {
		t.Fatalf("2027 年应回退到周一至周五且 YearCovered=false")
	}
	// 同一时刻在不同时区可能落在不同日期。
	utc, _ := time.LoadLocation("UTC")
	instant := time.Date(2026, 1, 1, 0, 30, 0, 0, loc) // 2026-01-01 00:30 上海；UTC 是 2025-12-31 16:30
	if IsWorkday(instant, loc) {
		t.Fatalf("上海 2026-01-01 应为节假日")
	}
	if !IsWorkday(instant, utc) {
		t.Fatalf("UTC 2025-12-31 应为工作日")
	}
}
