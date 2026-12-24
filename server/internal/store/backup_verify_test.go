package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupNowAndVerifyRestorable(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.UpsertUser("backup-verify@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateSession(u.ID, ""); err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(dir, "backups")
	name, err := st.BackupNow(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	path, ok := LatestBackup(backupDir)
	if !ok || filepath.Base(path) != name {
		t.Fatalf("最新备份路径不正确：%q ok=%v", path, ok)
	}
	res, err := VerifyBackupFile(path)
	if err != nil {
		t.Fatalf("备份应可恢复：%v %+v", err, res)
	}
	if !res.OK || res.Integrity != "ok" || res.QuickCheck != "ok" || res.ForeignKeys != 0 || res.Users < 1 || res.Sessions < 1 || res.Tables < 10 || res.ExamBatches < 0 || res.Memories < 0 {
		t.Fatalf("备份校验结果异常：%+v", res)
	}
}

func TestVerifyRejectsCorruptBackup(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "badseed-20260101-000000.db.gz")
	if err := os.WriteFile(bad, []byte("not a gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := VerifyBackupFile(bad); err == nil || res.OK {
		t.Fatalf("损坏备份应校验失败：%+v %v", res, err)
	}
}
