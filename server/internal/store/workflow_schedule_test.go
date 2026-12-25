package store

import (
	"testing"
	"time"
)

func TestNextWorkflowRunTimezoneAndWorkday(t *testing.T) {
	sh, _ := time.LoadLocation("Asia/Shanghai")
	tokyo, _ := time.LoadLocation("Asia/Tokyo")

	// 东京时间 12-25 08:30，下一次 09:00 应为东京 12-25 09:00（UTC 00:00）。
	from := time.Date(2026, 12, 25, 8, 30, 0, 0, tokyo)
	want := time.Date(2026, 12, 25, 9, 0, 0, 0, tokyo).Unix()
	if got := NextWorkflowRun("daily", 9, 0, "Asia/Tokyo", from); got != want {
		t.Fatalf("东京时区 daily 下次时间错：got=%d want=%d", got, want)
	}

	// 上海 2026-01-01 08:00 是元旦假期；法定工作日应跳过 1-1～1-3，并在调休上班日 1-4（周日）08:00 运行。
	from = time.Date(2026, 1, 1, 8, 0, 0, 0, sh)
	want = time.Date(2026, 1, 4, 8, 0, 0, 0, sh).Unix()
	if got := NextWorkflowRun("workday", 8, 0, "Asia/Shanghai", from); got != want {
		t.Fatalf("法定工作日应落到 1-4 调休上班日：got=%s want=%s", time.Unix(got, 0).In(sh), time.Unix(want, 0).In(sh))
	}
	// 普通 weekday 不看节假日：1-1 之后就是 1-2（周五）。
	want = time.Date(2026, 1, 2, 8, 0, 0, 0, sh).Unix()
	if got := NextWorkflowRun("weekday", 8, 0, "Asia/Shanghai", from); got != want {
		t.Fatalf("weekday 应只按周一至周五：got=%s want=%s", time.Unix(got, 0).In(sh), time.Unix(want, 0).In(sh))
	}
	// 同一天已过点，顺延到下一工作日。
	from = time.Date(2026, 1, 4, 9, 0, 0, 0, sh)
	want = time.Date(2026, 1, 5, 8, 0, 0, 0, sh).Unix()
	if got := NextWorkflowRun("workday", 8, 0, "Asia/Shanghai", from); got != want {
		t.Fatalf("调休上班日已过点应顺延到周一：got=%s", time.Unix(got, 0).In(sh))
	}
	// 每周一：2026-12-25 周五 → 12-28 周一。
	from = time.Date(2026, 12, 25, 18, 0, 0, 0, sh)
	want = time.Date(2026, 12, 28, 9, 30, 0, 0, sh).Unix()
	if got := NextWorkflowRun("weekly", 9, 30, "Asia/Shanghai", from); got != want {
		t.Fatalf("每周一计算错误：got=%s", time.Unix(got, 0).In(sh))
	}
	if got := NextWorkflowRun("none", 9, 0, "Asia/Shanghai", from); got != 0 {
		t.Fatalf("none 应返回 0，实际 %d", got)
	}
	// 2027 年暂无官方数据，workday 回退到周一至周五，不能卡死。
	from = time.Date(2027, 1, 1, 8, 0, 0, 0, sh) // 周五
	want = time.Date(2027, 1, 4, 8, 0, 0, 0, sh).Unix()
	if got := NextWorkflowRun("workday", 8, 0, "Asia/Shanghai", from); got != want {
		t.Fatalf("无官方数据的年份应回退到下一周一：got=%s", time.Unix(got, 0).In(sh))
	}
}
