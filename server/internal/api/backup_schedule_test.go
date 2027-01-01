package api

import (
	"testing"
	"time"

	"badseed.local/internal/store"
)

func TestAutoBackupSchedule(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	at := func(y int, mo time.Month, d, h, mi int) time.Time {
		return time.Date(y, mo, d, h, mi, 0, 0, loc)
	}
	now := at(2027, 1, 1, 19, 31)
	if !autoBackupNeeded(nil, now) {
		t.Fatal("无备份时必须立即备份")
	}
	// 当天 01:22 的备份早于当天 04:00 计划点：重启后应补一份
	if !autoBackupNeeded([]store.BackupInfo{{At: at(2027, 1, 1, 1, 22).Unix()}}, now) {
		t.Fatal("早于当日计划点的备份应触发补备份")
	}
	// 当天 04:05 的备份已完成当天计划：启动时不重复备份
	if autoBackupNeeded([]store.BackupInfo{{At: at(2027, 1, 1, 4, 5).Unix()}}, now) {
		t.Fatal("已过当日计划点的备份不应重复备份")
	}
	// 多份备份取 mtime 最大的一份
	if autoBackupNeeded([]store.BackupInfo{
		{At: at(2027, 1, 1, 1, 22).Unix()},
		{At: at(2027, 1, 1, 4, 5).Unix()},
	}, now) {
		t.Fatal("应按最新备份时间判断")
	}
	// 次日 03:59 仍属于前一天的备份窗口
	if autoBackupNeeded([]store.BackupInfo{{At: at(2027, 1, 1, 4, 5).Unix()}}, at(2027, 1, 2, 3, 59)) {
		t.Fatal("04:00 前不应要求当日备份")
	}
	// 次日 04:00 之后需要新一天备份
	if !autoBackupNeeded([]store.BackupInfo{{At: at(2027, 1, 1, 4, 5).Unix()}}, at(2027, 1, 2, 4, 0)) {
		t.Fatal("04:00 后应要求当日备份")
	}
	if got := nextAutoBackupAt(at(2027, 1, 1, 3, 0)); !got.Equal(at(2027, 1, 1, 4, 0)) {
		t.Fatalf("下一次备份时间错误：%v", got)
	}
	if got := nextAutoBackupAt(at(2027, 1, 1, 4, 0)); !got.Equal(at(2027, 1, 2, 4, 0)) {
		t.Fatalf("计划点自身应滚到次日：%v", got)
	}
	if got := nextAutoBackupAt(now); !got.Equal(at(2027, 1, 2, 4, 0)) {
		t.Fatalf("晚间下一次备份时间错误：%v", got)
	}
}
