package api

import (
	"strings"
	"testing"
	"time"

	ics "github.com/arran4/golang-ical"

	"badseed.local/internal/store"
)

func TestBuildRemindersICSUsesRFC5545(t *testing.T) {
	due := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	out := buildRemindersICS([]store.Reminder{
		{ID: 7, Text: "交作业; 带, 逗号\n换行", DueAt: due.Unix(), Repeat: "weekday"},
		{ID: 8, Text: "已触发", DueAt: due.Unix(), Fired: true},
	})
	cal, err := ics.ParseCalendar(strings.NewReader(out))
	if err != nil {
		t.Fatalf("生成的 ICS 应能被标准解析器读取：%v\n%s", err, out)
	}
	events := cal.Events()
	if len(events) != 1 {
		t.Fatalf("只应导出未触发提醒，实际 %d 个事件", len(events))
	}
	if got := events[0].GetProperty(ics.ComponentPropertySummary); got == nil || !strings.Contains(got.Value, "交作业") {
		t.Fatalf("摘要转义后应还原：%+v", got)
	}
	if !strings.Contains(out, "RRULE:FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR") {
		t.Fatalf("工作日重复规则缺失：\n%s", out)
	}
}
