package store

import (
	"strings"
	"time"
	_ "time/tzdata"

	"badseed.local/internal/workdays"
)

// WorkflowTimezone normalizes an empty timezone to Asia/Shanghai and validates IANA names.
func WorkflowTimezone(tz string) (*time.Location, string, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, tz, err
	}
	return loc, tz, nil
}

// NextWorkflowRun computes the next due time for a workflow in its own timezone.
// Schedules: daily, weekday (Mon–Fri), workday (China statutory workdays with make-up days),
// weekly (Monday), or none. It walks calendar days in the workflow timezone rather than adding
// 24h, so DST transitions and midnight boundaries stay correct.
func NextWorkflowRun(schedule string, hour, minute int, tz string, from time.Time) int64 {
	if schedule == "" || schedule == "none" {
		return 0
	}
	loc, _, err := WorkflowTimezone(tz)
	if err != nil {
		loc, _ = time.LoadLocation("Asia/Shanghai")
	}
	base := from.In(loc)
	if hour < 0 || hour > 23 {
		hour = 0
	}
	if minute < 0 || minute > 59 {
		minute = 0
	}
	// Search up to ~13 months to cover a full yearly holiday arrangement; weekly/weekday
	// schedules resolve within 8 days, workday within a couple of weeks even around Spring Festival.
	for offset := 0; offset <= 370; offset++ {
		candidate := time.Date(base.Year(), base.Month(), base.Day()+offset, hour, minute, 0, 0, loc)
		if !candidate.After(base) {
			continue
		}
		switch schedule {
		case "daily":
			return candidate.Unix()
		case "weekday":
			wd := candidate.Weekday()
			if wd != time.Saturday && wd != time.Sunday {
				return candidate.Unix()
			}
		case "weekly":
			if candidate.Weekday() == time.Monday {
				return candidate.Unix()
			}
		case "workday":
			if workdays.IsWorkday(candidate, loc) {
				return candidate.Unix()
			}
		default:
			return candidate.Unix()
		}
	}
	return 0
}

// WorkflowScheduleLabel returns the Chinese label used in run trigger details.
func WorkflowScheduleLabel(schedule string) string {
	switch schedule {
	case "daily":
		return "每天"
	case "weekday":
		return "周一至周五"
	case "workday":
		return "法定工作日"
	case "weekly":
		return "每周一"
	}
	return "手动运行"
}
