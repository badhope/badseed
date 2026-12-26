package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/observability"
	"badseed.local/internal/store"
)

func TestBackupDrillEncryptionRoundTripPruneAndAlerts(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	if err := st.SetRole(u.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	a.obs = observability.NewRuntime(a.cfg.DataDir)
	a.cfg.AlertCooldown = time.Minute

	// 没有备份时演练必须失败并产生告警
	failRes := a.runBackupDrill(context.Background())
	if failRes.OK || failRes.Error == "" {
		t.Fatalf("expected drill failure without backups: %+v", failRes)
	}
	alerts, _ := st.ListAlertEvents(20)
	if len(alerts) != 1 || alerts[0].Target != "backup-drill" || alerts[0].Status != "firing" {
		t.Fatalf("expected backup-drill firing alert: %+v", alerts)
	}

	// 生成真实备份，并复制 16 份更早的副本验证旧备份清理（保留最近 14 份）
	name, err := st.BackupNow(a.backupDir())
	if err != nil {
		t.Fatal(err)
	}
	realRaw, err := os.ReadFile(filepath.Join(a.backupDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 16; i++ {
		oldName := "badseed-202601" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + "-000001.db.gz"
		if i > 16 {
			oldName = "badseed-20251231-000001.db.gz"
		}
		if err := os.WriteFile(filepath.Join(a.backupDir(), oldName), realRaw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 上面 i=1..16 生成 20260101..20260116 的旧副本（同名不冲突且都早于当前日期名）
	before, _ := store.ListBackups(a.backupDir())
	if len(before) != 17 {
		t.Fatalf("expected 17 backups before drill, got %d", len(before))
	}
	res := a.runBackupDrill(context.Background())
	if !res.OK || !res.Verified || !res.EncryptedRoundTrip {
		t.Fatalf("drill should pass with verified backup and encryption round trip: %+v", res)
	}
	if res.File != name {
		t.Fatalf("drill picked wrong latest backup %q, want %q", res.File, name)
	}
	if res.RemovedOld != 3 || res.BackupCount != 14 {
		t.Fatalf("expected prune to 14 (removed 3), got removed=%d count=%d", res.RemovedOld, res.BackupCount)
	}
	if res.EncryptionKey != "ephemeral" {
		t.Fatalf("expected ephemeral encryption key check without offsite config, got %q", res.EncryptionKey)
	}
	after, _ := store.ListBackups(a.backupDir())
	if len(after) != 14 {
		t.Fatalf("expected 14 backups retained, got %d", len(after))
	}
	alerts, _ = st.ListAlertEvents(20)
	if len(alerts) != 2 || alerts[0].Target != "backup-drill" || alerts[0].Status != "resolved" {
		t.Fatalf("expected backup-drill resolved alert: %+v", alerts)
	}
	if snap := a.backupDrillSnapshot(); snap["last"] == nil {
		t.Fatalf("drill snapshot missing last result")
	}
	if snap := a.obs.Snapshot(); snap == nil {
		t.Fatal("observability snapshot nil")
	}

	// 管理接口：演练与备份列表
	tok := makeToken(t, st, u, "full")
	rec := reqToken(a, http.MethodPost, "/api/admin/backups/drill", tok, nil, "")
	var drillResp struct {
		OK     bool              `json:"ok"`
		Result BackupDrillResult `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &drillResp); err != nil || rec.Code != 200 || !drillResp.OK || !drillResp.Result.EncryptedRoundTrip {
		t.Fatalf("admin drill endpoint failed: %d %s err=%v", rec.Code, rec.Body.String(), err)
	}
	rec = reqToken(a, http.MethodGet, "/api/admin/backups", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"drill"`) {
		t.Fatalf("admin backups endpoint missing drill: %d %s", rec.Code, rec.Body.String())
	}
}

func TestUploadCleanupOrphansQuotaAndAdminEndpoint(t *testing.T) {
	a, st, u := newV99TestAPI(t)
	if err := st.SetRole(u.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	a.obs = observability.NewRuntime(a.cfg.DataDir)
	a.cfg.FileQuotaMB = 1

	// 1) 图片二进制文本为空 -> 不进入知识索引，超期后可被清理
	imgBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4}
	img, err := a.saveUserFile(u, "old-shot.png", "", imgBytes)
	if err != nil {
		t.Fatal(err)
	}
	// 2) 文本文件会被写入知识索引 -> 即使超期也必须保留
	txt, err := a.saveUserFile(u, "keep-notes.txt", "", []byte("important notes"))
	if err != nil {
		t.Fatal(err)
	}
	// 3) 被聊天消息引用的图片 -> 即使超期也必须保留
	attached, err := a.saveUserFile(u, "attached.png", "", []byte{0x89, 'P', 'N', 'G', 0x01})
	if err != nil {
		t.Fatal(err)
	}
	sess, _ := st.CreateSession(u.ID, "")
	msg, _ := st.AddMessage(sess.ID, "user", "see image", "")
	if err := st.LinkMessageFile(msg.ID, attached.ID); err != nil {
		t.Fatal(err)
	}

	cutoff := time.Now().Add(2 * time.Second).Unix()
	dry := a.cleanupUploadsBefore(context.Background(), cutoff, 30, true)
	if !dry.OK || !dry.DryRun || dry.Candidates != 1 || dry.Deleted != 1 || dry.FreedBytes != int64(len(imgBytes)) {
		t.Fatalf("unexpected dry-run cleanup result: %+v", dry)
	}
	if _, err := st.GetFile(u.ID, img.ID); err != nil {
		t.Fatalf("dry run must not delete record: %v", err)
	}
	if _, err := os.Stat(filepath.Join(a.cfg.DataDir, "files", img.RelPath)); err != nil {
		t.Fatalf("dry run must not delete physical file: %v", err)
	}
	realRes := a.cleanupUploadsBefore(context.Background(), cutoff, 30, false)
	if !realRes.OK || realRes.DryRun || realRes.Deleted != 1 || realRes.FreedBytes != int64(len(imgBytes)) {
		t.Fatalf("unexpected real cleanup result: %+v", realRes)
	}
	if _, err := st.GetFile(u.ID, img.ID); err == nil {
		t.Fatal("orphan image record should be deleted")
	}
	if _, err := os.Stat(filepath.Join(a.cfg.DataDir, "files", img.RelPath)); !os.IsNotExist(err) {
		t.Fatalf("orphan physical file should be deleted: %v", err)
	}
	if _, err := st.GetFile(u.ID, txt.ID); err != nil {
		t.Fatalf("knowledge-indexed text file must be preserved: %v", err)
	}
	if _, err := st.GetFile(u.ID, attached.ID); err != nil {
		t.Fatalf("message-attached image must be preserved: %v", err)
	}

	// 配额按配置生效（1MB）
	tooBig := make([]byte, (1<<20)+1)
	if _, err := a.saveUserFile(u, "huge.bin", "", tooBig); err == nil || !strings.Contains(err.Error(), "空间不够了") {
		t.Fatalf("expected quota error, got %v", err)
	}

	// 管理接口：默认 dry_run=true 只预览；显式 dry_run=false 才删除
	tok := makeToken(t, st, u, "full")
	rec := reqToken(a, http.MethodPost, "/api/admin/uploads/cleanup", tok, bytes.NewReader([]byte(`{"retention_days":30,"dry_run":false}`)), "application/json")
	if rec.Code != 200 {
		t.Fatalf("admin upload cleanup failed: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		OK     bool                `json:"ok"`
		Result UploadCleanupResult `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || !out.OK || out.Result.DryRun {
		t.Fatalf("unexpected admin cleanup response: %s err=%v", rec.Body.String(), err)
	}
	rec = reqToken(a, http.MethodPost, "/api/admin/uploads/cleanup", tok, bytes.NewReader([]byte(`{"retention_days":30}`)), "application/json")
	var outDefault struct {
		Result UploadCleanupResult `json:"result"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &outDefault)
	if rec.Code != 200 || !outDefault.Result.DryRun {
		t.Fatalf("admin cleanup should default to dry run: %d %s", rec.Code, rec.Body.String())
	}
	// 上传列表接口返回配额与保留策略
	rec = reqToken(a, http.MethodGet, "/api/files", tok, nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"quota_bytes":1048576`) || !strings.Contains(rec.Body.String(), `"retention_days":30`) {
		t.Fatalf("files endpoint missing quota/retention: %d %s", rec.Code, rec.Body.String())
	}
}
