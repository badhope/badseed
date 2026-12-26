package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"badseed.local/internal/store"
)

// BackupDrillResult 是一次备份可恢复演练结果（解密校验 + 加密回环 + 旧备份清理）。
type BackupDrillResult struct {
	OK                 bool     `json:"ok"`
	File               string   `json:"file,omitempty"`
	Verified           bool     `json:"verified"`
	Tables             int      `json:"tables,omitempty"`
	Users              int64    `json:"users,omitempty"`
	Messages           int64    `json:"messages,omitempty"`
	SizeBytes          int64    `json:"size_bytes,omitempty"`
	EncryptedRoundTrip bool     `json:"encrypted_round_trip"`
	EncryptionKey      string   `json:"encryption_key,omitempty"` // offsite | ephemeral | none
	BackupCount        int      `json:"backup_count"`
	RemovedOld         int      `json:"removed_old"`
	RemovedFiles       []string `json:"removed_files,omitempty"`
	DurationMs         int64    `json:"duration_ms"`
	CheckedAt          int64    `json:"checked_at"`
	Error              string   `json:"error,omitempty"`
}

func (a *API) backupDrillSnapshot() map[string]any {
	a.drillMu.Lock()
	defer a.drillMu.Unlock()
	out := map[string]any{"last": a.lastDrill, "auto_enabled": true, "encryption": "AES-256-GCM"}
	return out
}

// runBackupDrill 选取最新备份执行完整恢复校验、加解密回环与旧备份清理；失败会记录告警并通知管理员。
func (a *API) runBackupDrill(ctx context.Context) BackupDrillResult {
	started := time.Now()
	res := BackupDrillResult{CheckedAt: started.Unix()}
	fail := func(err error) BackupDrillResult {
		res.OK = false
		res.Error = err.Error()
		res.DurationMs = time.Since(started).Milliseconds()
		a.finishBackupDrill(&res)
		return res
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	path, ok := store.LatestBackup(a.backupDir())
	if !ok {
		return fail(errors.New("备份目录中没有可演练的备份文件"))
	}
	res.File = filepath.Base(path)
	if fi, err := os.Stat(path); err == nil {
		res.SizeBytes = fi.Size()
	}
	verify, err := store.VerifyBackupFile(path)
	if err != nil || !verify.OK {
		if err == nil {
			err = errors.New("备份校验结果不通过")
		}
		return fail(fmt.Errorf("备份可恢复校验失败：%w", err))
	}
	res.Verified = true
	res.Tables = verify.Tables
	res.Users = verify.Users
	res.Messages = verify.Messages

	raw, err := os.ReadFile(path)
	if err != nil {
		return fail(fmt.Errorf("读取备份失败：%w", err))
	}
	key := strings.TrimSpace(a.offsiteCfg().Key)
	res.EncryptionKey = "offsite"
	if key == "" {
		// 未配置异地备份口令时用临时口令验证加解密算法与流程本身，避免误报。
		key = "badseed-drill-ephemeral-" + fmt.Sprint(started.UnixNano())
		res.EncryptionKey = "ephemeral"
	}
	enc, err := store.EncryptBackup(raw, key)
	if err != nil {
		res.EncryptionKey = "none"
		return fail(fmt.Errorf("加密备份失败：%w", err))
	}
	dec, err := store.DecryptBackup(enc, key)
	if err != nil {
		return fail(fmt.Errorf("解密备份失败：%w", err))
	}
	if sha256.Sum256(raw) != sha256.Sum256(dec) || !bytes.Equal(raw, dec) {
		return fail(errors.New("加密回环解密后的备份与原备份不一致"))
	}
	res.EncryptedRoundTrip = true

	removed, err := store.PruneBackups(a.backupDir(), 14)
	if err != nil {
		slog.Warn("backup_prune_failed", "err", err.Error())
	}
	res.RemovedFiles = removed
	res.RemovedOld = len(removed)
	if list, lerr := store.ListBackups(a.backupDir()); lerr == nil {
		res.BackupCount = len(list)
	}
	res.OK = true
	res.DurationMs = time.Since(started).Milliseconds()
	a.finishBackupDrill(&res)
	return res
}

func (a *API) finishBackupDrill(res *BackupDrillResult) {
	a.drillMu.Lock()
	prev := a.lastDrill
	copied := *res
	a.lastDrill = &copied
	a.drillMu.Unlock()
	obs := a.obsRuntime()
	obs.RecordProbe("backup-drill", res.OK)

	now := time.Now()
	cooldown := a.cfg.AlertCooldown
	if cooldown <= 0 {
		cooldown = 30 * time.Minute
	}
	if !res.OK {
		a.probeMu.Lock()
		if a.alertLast == nil {
			a.alertLast = map[string]time.Time{}
		}
		last := a.alertLast["backup-drill"]
		should := last.IsZero() || now.Sub(last) >= cooldown
		if should {
			a.alertLast["backup-drill"] = now
		}
		a.probeMu.Unlock()
		if should {
			a.recordAlert("backup", "backup-drill", "firing", res.Error)
			if admin, ok := a.alertRecipient(); ok {
				a.notifyUserTo(admin.ID, "Badseed 备份演练失败："+res.Error, "/admin", true)
			}
		}
		return
	}
	if prev != nil && !prev.OK {
		a.probeMu.Lock()
		delete(a.alertLast, "backup-drill")
		a.probeMu.Unlock()
		a.recordAlert("backup", "backup-drill", "resolved", fmt.Sprintf("备份演练恢复：%s 校验通过并完成加密回环", res.File))
		if admin, ok := a.alertRecipient(); ok {
			a.notifyUserTo(admin.ID, "Badseed 备份演练已恢复正常："+res.File, "/admin", false)
		}
	}
}

func (a *API) handleAdminBackupDrill(w http.ResponseWriter, r *http.Request, u store.User) {
	res := a.runBackupDrill(r.Context())
	detail := "备份演练通过"
	if !res.OK {
		detail = "备份演练失败：" + res.Error
	} else {
		detail = fmt.Sprintf("file=%s tables=%d encrypted_round_trip=%v removed_old=%d", res.File, res.Tables, res.EncryptedRoundTrip, res.RemovedOld)
	}
	a.audit(u, "备份演练", "backup:"+res.File, detail)
	writeJSON(w, 200, map[string]any{"ok": res.OK, "result": res, "drill": a.backupDrillSnapshot()})
}

// UploadCleanupResult 是孤儿上传文件清理结果。
type UploadCleanupResult struct {
	OK            bool     `json:"ok"`
	CheckedAt     int64    `json:"checked_at"`
	RetentionDays int      `json:"retention_days"`
	Cutoff        int64    `json:"cutoff"`
	Candidates    int      `json:"candidates"`
	Deleted       int      `json:"deleted"`
	FreedBytes    int64    `json:"freed_bytes"`
	DryRun        bool     `json:"dry_run"`
	Errors        []string `json:"errors,omitempty"`
	DurationMs    int64    `json:"duration_ms"`
}

func (a *API) uploadCleanupSnapshot() map[string]any {
	a.cleanupMu.Lock()
	defer a.cleanupMu.Unlock()
	return map[string]any{
		"last": a.lastUploadCleanup, "retention_days": a.cfg.UploadRetentionDays,
		"quota_mb": a.cfg.FileQuotaMB,
		"policy":   "仅清理超过保留天数且未被聊天消息、知识库、试卷或记忆引用的上传文件，单次最多 500 个",
	}
}

func (a *API) cleanupStaleUploads(ctx context.Context, retentionDays int, dryRun bool) UploadCleanupResult {
	if retentionDays <= 0 {
		retentionDays = 30
	}
	cutoff := time.Now().Add(-time.Duration(retentionDays) * 24 * time.Hour).Unix()
	return a.cleanupUploadsBefore(ctx, cutoff, retentionDays, dryRun)
}

// cleanupUploadsBefore 按指定截止时间清理孤儿上传文件；管理端点与定时任务共用，测试可直接传入截止时间。
func (a *API) cleanupUploadsBefore(ctx context.Context, cutoff int64, retentionDays int, dryRun bool) UploadCleanupResult {
	started := time.Now()
	res := UploadCleanupResult{OK: true, CheckedAt: started.Unix(), RetentionDays: retentionDays, DryRun: dryRun, Cutoff: cutoff}
	candidates, err := a.st.ListOrphanFilesOlderThan(cutoff, 500)
	if err != nil {
		res.OK = false
		res.Errors = append(res.Errors, "查询候选文件失败："+err.Error())
		res.DurationMs = time.Since(started).Milliseconds()
		a.storeUploadCleanupResult(&res)
		return res
	}
	res.Candidates = len(candidates)
	baseFiles := filepath.Clean(filepath.Join(a.cfg.DataDir, "files"))
	for _, f := range candidates {
		if ctx.Err() != nil {
			res.OK = false
			res.Errors = append(res.Errors, "清理被取消")
			break
		}
		rel := filepath.Clean(f.RelPath)
		target := filepath.Join(baseFiles, rel)
		ra, rerr := filepath.Rel(baseFiles, target)
		if rerr != nil || ra == ".." || strings.HasPrefix(ra, ".."+string(os.PathSeparator)) {
			res.Errors = append(res.Errors, "跳过越界路径："+f.ID)
			continue
		}
		if dryRun {
			res.Deleted++
			res.FreedBytes += f.Size
			continue
		}
		var freed int64
		if fi, statErr := os.Stat(target); statErr == nil {
			freed = fi.Size()
		}
		if rmErr := os.Remove(target); rmErr != nil && !os.IsNotExist(rmErr) {
			res.Errors = append(res.Errors, fmt.Sprintf("删除文件 %s 失败：%v", f.ID, rmErr))
			continue
		}
		if delErr := a.st.DeleteFile(f.UserID, f.ID); delErr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("删除记录 %s 失败：%v", f.ID, delErr))
			continue
		}
		res.Deleted++
		if freed > 0 {
			res.FreedBytes += freed
		} else {
			res.FreedBytes += f.Size
		}
	}
	if len(res.Errors) > 0 {
		res.OK = false
	}
	res.DurationMs = time.Since(started).Milliseconds()
	a.storeUploadCleanupResult(&res)
	if !dryRun {
		slog.Info("upload_cleanup", "retention_days", res.RetentionDays, "candidates", res.Candidates, "deleted", res.Deleted, "freed_bytes", res.FreedBytes, "errors", len(res.Errors))
	}
	return res
}

func (a *API) storeUploadCleanupResult(res *UploadCleanupResult) {
	a.cleanupMu.Lock()
	copied := *res
	a.lastUploadCleanup = &copied
	a.cleanupMu.Unlock()
}

func (a *API) handleAdminUploadCleanup(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		RetentionDays int   `json:"retention_days"`
		DryRun        *bool `json:"dry_run"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil && !errors.Is(err, os.ErrClosed) {
			writeErr(w, 400, "参数错误")
			return
		}
	}
	days := in.RetentionDays
	if days <= 0 {
		days = a.cfg.UploadRetentionDays
	}
	if days <= 0 {
		days = 30
	}
	if days < 1 || days > 3650 {
		writeErr(w, 400, "保留天数需在 1 到 3650 之间")
		return
	}
	dryRun := true // 管理后台手动触发默认只预览，显式传 dry_run=false 才真正删除
	if in.DryRun != nil {
		dryRun = *in.DryRun
	}
	res := a.cleanupStaleUploads(r.Context(), days, dryRun)
	a.audit(u, "清理上传文件", "uploads", fmt.Sprintf("days=%d dry_run=%v candidates=%d deleted=%d freed=%d", days, dryRun, res.Candidates, res.Deleted, res.FreedBytes))
	writeJSON(w, 200, map[string]any{"ok": res.OK, "result": res})
}
