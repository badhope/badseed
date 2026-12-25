// Package workdays provides China statutory holiday/workday lookups for workflow schedules.
//
// The embedded JSON files come from github.com/NateScarlet/holiday-cn (MIT, see data/LICENSE.holiday-cn),
// which tracks the State Council's annual holiday arrangement. Data covers 2025–2026; years outside
// that range fall back to Monday–Friday, without guessing future make-up workdays.
package workdays

import (
	"embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed data/*.json
var files embed.FS

type Day struct {
	Name     string `json:"name"`
	Date     string `json:"date"`
	IsOffDay bool   `json:"isOffDay"`
}

type calendar struct {
	Year   int      `json:"year"`
	Papers []string `json:"papers"`
	Days   []Day    `json:"days"`
}

var (
	loadOnce     sync.Once
	days         = map[string]Day{}
	covered      = map[int]bool{}
	coveredYears []int
)

func load() {
	loadOnce.Do(func() {
		entries, err := files.ReadDir("data")
		if err != nil {
			return
		}
		for _, ent := range entries {
			name := ent.Name()
			if filepath.Ext(name) != ".json" {
				continue
			}
			raw, rerr := files.ReadFile("data/" + name)
			if rerr != nil {
				continue
			}
			var c calendar
			if json.Unmarshal(raw, &c) != nil || len(c.Days) == 0 {
				continue
			}
			covered[c.Year] = true
			coveredYears = append(coveredYears, c.Year)
			for _, d := range c.Days {
				if strings.TrimSpace(d.Date) != "" {
					days[d.Date] = d
				}
			}
		}
	})
}

// DateKey formats a date in the given timezone as YYYY-MM-DD.
func DateKey(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	return t.In(loc).Format("2006-01-02")
}

// Lookup returns the official entry for a day (holiday or make-up workday), if any.
func Lookup(t time.Time, loc *time.Location) (Day, bool) {
	load()
	d, ok := days[DateKey(t, loc)]
	return d, ok
}

// IsWorkday reports whether the local calendar day is a workday in China.
// Official holiday entries (including make-up weekend workdays) win; other weekends are off,
// and other weekdays are on. Years without embedded official data fall back to Monday–Friday.
func IsWorkday(t time.Time, loc *time.Location) bool {
	load()
	if loc == nil {
		loc = time.Local
	}
	local := t.In(loc)
	if d, ok := Lookup(local, loc); ok {
		return !d.IsOffDay
	}
	wd := local.Weekday()
	return wd != time.Saturday && wd != time.Sunday
}

// Coverage returns a human-readable covered year range for UI/docs, e.g. "2025–2026".
func Coverage() string {
	load()
	if len(coveredYears) == 0 {
		return ""
	}
	return fmt.Sprintf("%d–%d", coveredYears[0], coveredYears[len(coveredYears)-1])
}

// YearCovered reports whether official data for the year is embedded.
func YearCovered(year int) bool {
	load()
	return covered[year]
}
