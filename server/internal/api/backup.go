package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func (a *API) backupDir() string { return filepath.Join(a.cfg.DataDir, "backups") }

const autoBackupHour = 4

// autoBackupCutoff 返回最近一个应该完成每日备份的时间点（本地时区 04:00）。
// 以“计划时间点”而不是“今天文件名是否出现过”判断，避免部署/重启后
// 当天已有凌晨备份时跳过，随后 24 小时定时器把下一次备份拖到 30 小时告警线之后。
func autoBackupCutoff(now time.Time) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), autoBackupHour, 0, 0, 0, now.Location())
	if now.Before(t) {
		t = t.AddDate(0, 0, -1)
	}
	return t
}

// autoBackupNeeded 根据最近一次备份的 mtime 判断是否已错过应完成的每日备份。
func autoBackupNeeded(backups []store.BackupInfo, now time.Time) bool {
	if len(backups) == 0 {
		return true
	}
	latest := backups[0].At
	for _, b := range backups[1:] {
		if b.At > latest {
			latest = b.At
		}
	}
	return latest < autoBackupCutoff(now).Unix()
}

// nextAutoBackupAt 返回 now 之后的下一个每日备份时间点（本地时区 04:00）。
func nextAutoBackupAt(now time.Time) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), autoBackupHour, 0, 0, 0, now.Location())
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

// startAutoBackup 启动后立即检查是否已错过最近一个 04:00 备份点，之后每天 04:00 备份；
// 失败时每小时重试直到成功，避免一次失败或进程重启造成整天空窗。
func (a *API) startAutoBackup() {
	go func() {
		time.Sleep(45 * time.Second)
		run := func() bool {
			list, err := store.ListBackups(a.backupDir())
			if err == nil && !autoBackupNeeded(list, time.Now()) {
				return true
			}
			// 顺手清理长期不用的游客账号（只动 @guest.local，且 30 天没有活动），
			// 顺便删掉对应工作区目录，避免空账号与空目录越堆越多。
			if ids, err := a.st.PurgeIdleGuests(30); err == nil && len(ids) > 0 {
				for _, id := range ids {
					_ = os.RemoveAll(workspace.Root(a.cfg.DataDir, id))
					_ = os.RemoveAll(filepath.Join(a.cfg.DataDir, "files", fmtInt(id)))
				}
				log.Printf("[guest] purged %d idle guest accounts", len(ids))
			}
			if name, err := a.st.BackupNow(a.backupDir()); err != nil {
				a.obsRuntime().RecordBackup(false)
				log.Printf("[backup] failed: %v", err)
				return false
			} else if res, verr := store.VerifyBackupFile(filepath.Join(a.backupDir(), name)); verr != nil {
				a.obsRuntime().RecordBackup(false)
				log.Printf("[backup] created %s but verification failed: %v", name, verr)
				return false
			} else {
				a.obsRuntime().RecordBackup(true)
				log.Printf("[backup] created %s (verified: tables=%d users=%d messages=%d)", name, res.Tables, res.Users, res.Messages)
				if err := a.uploadOffsite(name); err != nil {
					log.Printf("[offsite] upload failed: %v", err)
				}
				return true
			}
		}
		for {
			if run() {
				time.Sleep(time.Until(nextAutoBackupAt(time.Now())))
			} else {
				time.Sleep(time.Hour)
			}
		}
	}()
}

func (a *API) handleAdminBackups(w http.ResponseWriter, r *http.Request, u store.User) {
	list, err := store.ListBackups(a.backupDir())
	if err != nil {
		writeErr(w, 500, "读取备份列表失败")
		return
	}
	writeJSON(w, 200, map[string]any{"backups": list, "dir": "data/backups", "offsite": a.serviceReady("offsite"), "offsite_summary": a.serviceSummary("offsite"), "drill": a.backupDrillSnapshot(), "retention_keep": 14})
}

func (a *API) handleAdminBackupRun(w http.ResponseWriter, r *http.Request, u store.User) {
	name, err := a.st.BackupNow(a.backupDir())
	if err != nil {
		a.obsRuntime().RecordBackup(false)
		writeErr(w, 500, "备份失败："+err.Error())
		return
	}
	verify, verr := store.VerifyBackupFile(filepath.Join(a.backupDir(), name))
	if verr != nil {
		a.obsRuntime().RecordBackup(false)
		a.audit(u, "手动备份校验失败", "backup:"+name, verr.Error())
		writeJSON(w, 500, map[string]any{"ok": false, "name": name, "error": "备份已生成但可恢复校验失败：" + verr.Error(), "result": verify})
		return
	}
	detail := "备份已通过可恢复校验"
	offsiteErr := ""
	if a.serviceReady("offsite") {
		if err := a.uploadOffsite(name); err != nil {
			offsiteErr = "异地加密备份上传失败：" + err.Error()
			detail = offsiteErr
			log.Printf("[offsite] manual upload failed: %v", err)
		} else {
			detail = "已上传异地加密备份"
		}
	}
	a.obsRuntime().RecordBackup(true)
	a.audit(u, "手动备份", "backup:"+name, detail)
	writeJSON(w, 200, map[string]any{"ok": true, "name": name, "offsite_error": offsiteErr, "verification": verify})
}

// handleAdminBackupVerify 校验指定备份是否可完整解压恢复（只读校验，不影响线上数据）。
func (a *API) handleAdminBackupVerify(w http.ResponseWriter, r *http.Request, u store.User) {
	name := r.PathValue("name")
	if !backupNameRe.MatchString(name) {
		writeErr(w, 400, "文件名不合法")
		return
	}
	path := filepath.Join(a.backupDir(), name)
	res, err := store.VerifyBackupFile(path)
	if err != nil {
		a.audit(u, "校验备份失败", "backup:"+name, err.Error())
		writeJSON(w, 200, map[string]any{"ok": false, "name": name, "result": res, "error": err.Error()})
		return
	}
	a.audit(u, "校验备份", "backup:"+name, fmt.Sprintf("tables=%d users=%d messages=%d", res.Tables, res.Users, res.Messages))
	writeJSON(w, 200, map[string]any{"ok": true, "name": name, "result": res})
}

var backupNameRe = regexp.MustCompile(`^badseed-\d{8}-\d{6}\.db\.gz$`)

func (a *API) handleAdminBackupDownload(w http.ResponseWriter, r *http.Request, u store.User) {
	name := r.PathValue("name")
	if !backupNameRe.MatchString(name) {
		writeErr(w, 400, "文件名不合法")
		return
	}
	f, err := os.Open(filepath.Join(a.backupDir(), name))
	if err != nil {
		writeErr(w, 404, "备份不存在")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = io.Copy(w, f)
}

// handleExport 导出当前用户全部数据（JSON 下载）。
func (a *API) handleExport(w http.ResponseWriter, r *http.Request, u store.User) {
	if !limiter.allow("export:"+clientIP(r), 5, time.Minute) {
		rateLimited(w, "导出太频繁，请稍后再试")
		return
	}
	data, err := a.st.ExportUser(u.ID)
	if err != nil {
		writeErr(w, 500, "导出失败")
		return
	}
	b, _ := json.MarshalIndent(data, "", "  ")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="badseed-export-`+time.Now().Format("20060102")+`.json"`)
	_, _ = w.Write(b)
}

// handleDeleteAccount 注销账号：需二次确认，管理员账号不允许自助注销。
func (a *API) handleDeleteAccount(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct{ Confirm string }
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Confirm) != "DELETE" {
		writeErr(w, 400, "请输入 DELETE 确认注销")
		return
	}
	if row, err := a.st.GetUserByID(u.ID); err == nil && row.Role == "admin" {
		writeErr(w, 403, "管理员账号不能自助注销")
		return
	}
	if err := a.st.DeleteUserData(u.ID); err != nil {
		writeErr(w, 500, "注销失败，请稍后重试")
		return
	}
	// 注销要把数据目录一起收走：附件、工作区（代码、终端日志、快照）都不留。
	_ = os.RemoveAll(filepath.Join(a.cfg.DataDir, "files", fmtInt(u.ID)))
	_ = os.RemoveAll(workspace.Root(a.cfg.DataDir, u.ID))
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", HttpOnly: true, Secure: requestIsHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(0, 0)})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func fmtInt(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// uploadOffsite 把本地备份加密后 PUT 到 WebDAV 目录（若已配置）。
func (a *API) uploadOffsite(name string) error {
	c := a.offsiteCfg()
	if c.URL == "" || c.Key == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(a.backupDir(), name))
	if err != nil {
		return err
	}
	enc, err := store.EncryptBackup(raw, c.Key)
	if err != nil {
		return err
	}
	target := c.URL + "/" + name + ".enc"
	req, err := http.NewRequest("PUT", target, bytes.NewReader(enc))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.SetBasicAuth(c.User, c.Pass)
	cli := &http.Client{Timeout: 60 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("WebDAV 返回 HTTP %d", resp.StatusCode)
	}
	return nil
}
