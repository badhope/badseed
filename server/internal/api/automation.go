package api

import (
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	ics "github.com/arran4/golang-ical"

	"badseed.local/internal/store"
)

// StartScheduler 每 5 秒扫一次到点的提醒，写入站内通知（勾了邮件的再发一封邮件）。随进程常驻。
func (a *API) StartScheduler() {
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for range t.C {
			now := time.Now().Unix()
			for _, r := range a.st.DueReminders(now) {
				if r.Repeat == "none" || r.Repeat == "" {
					if a.st.FireReminder(r.ID) {
						a.notifyUser(r.UserID, fmt.Sprintf("提醒：%s", r.Text), r.Email)
					}
					continue
				}
				next := store.NextDue(r.DueAt, r.Repeat, now)
				if next > now && a.st.AdvanceReminder(r.ID, r.DueAt, next) {
					a.notifyUser(r.UserID, fmt.Sprintf("提醒：%s", r.Text), r.Email)
				}
			}
		}
	}()
	// 订阅与网页监控：启动 10 秒后先扫一次，之后每 90 秒扫一次
	go func() {
		time.Sleep(10 * time.Second)
		a.checkWatches()
		t := time.NewTicker(90 * time.Second)
		defer t.Stop()
		for range t.C {
			a.checkWatches()
		}
	}()
	a.startAIJobs()
	a.startWorkflows()
	a.startDailyDigest()
	a.startAutoBackup()
}

// mailReady 是否配齐了 SMTP 发信所需的最小配置。
func (a *API) mailReady() bool {
	c := a.smtpCfg()
	return strings.TrimSpace(c.Host) != "" && (strings.TrimSpace(c.From) != "" || strings.TrimSpace(c.User) != "")
}

// notifyUser 发站内通知，默认点击 Web Push 后进入自动化页。
func (a *API) notifyUser(userID int64, text string, wantEmail bool) {
	a.notifyUserTo(userID, text, "/automation", wantEmail)
}

// notifyUserTo 发站内通知、Webhook、Web Push，并按需发邮件；target 是点击推送后打开的前端路径。
func (a *API) notifyUserTo(userID int64, text, target string, wantEmail bool) {
	if strings.TrimSpace(target) == "" {
		target = "/automation"
	}
	_ = a.st.AddNotification(userID, text)
	if hook := a.webhookURL(userID); hook != "" {
		go func(h, t string) {
			if err := pushWebhook(h, t); err != nil {
				log.Printf("[webhook] notify user %d failed: %v", userID, err)
			}
		}(hook, "Badseed 通知："+text)
	}
	go a.sendPushToUser(userID, "Badseed 通知", text, target)
	if !wantEmail || !a.mailReady() {
		return
	}
	u, err := a.st.GetUserByID(userID)
	if err != nil || u.Email == "" {
		return
	}
	go func() {
		if err := a.sendMail(u.Email, "Badseed："+firstLine(text, 30), text+"\n\n—— 来自 Badseed 自动化提醒"); err != nil {
			log.Printf("[mail] notify %s failed: %v", u.Email, err)
		}
	}()
}

func firstLine(s string, max int) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// ---------- 定时提醒 / 日程 ----------

func (a *API) handleListReminders(w http.ResponseWriter, r *http.Request, u store.User) {
	rs, _ := a.st.ListReminders(u.ID)
	writeJSON(w, 200, map[string]any{"reminders": rs, "now": time.Now().Unix(), "mail_configured": a.mailReady()})
}

func (a *API) handleAddReminder(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Text   string `json:"text"`
		DueAt  int64  `json:"due_at"`
		Repeat string `json:"repeat"`
		Email  bool   `json:"email"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" {
		writeErr(w, 400, "提醒内容不能为空")
		return
	}
	if len([]rune(in.Text)) > 200 {
		writeErr(w, 400, "提醒内容最多 200 字")
		return
	}
	now := time.Now().Unix()
	if in.DueAt <= now {
		// 重复日程允许填“今天的某个时刻”已经过了：自动顺延到下一次
		if in.Repeat == "daily" || in.Repeat == "weekday" || in.Repeat == "weekly" {
			in.DueAt = store.NextDue(in.DueAt, in.Repeat, now)
		} else {
			writeErr(w, 400, "提醒时间需要晚于现在")
			return
		}
	}
	rm, err := a.st.AddReminder(u.ID, in.Text, in.DueAt, in.Repeat, in.Email)
	if err != nil {
		writeErr(w, 500, "保存失败")
		return
	}
	writeJSON(w, 200, map[string]any{"reminder": rm})
}

func (a *API) handleDeleteReminder(w http.ResponseWriter, r *http.Request, u store.User) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	_ = a.st.DeleteReminder(u.ID, id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// buildRemindersICS 用 RFC 5545 库生成日历，避免手写折行、转义与属性格式。
func buildRemindersICS(rs []store.Reminder) string {
	cal := ics.NewCalendar()
	cal.SetProductId("-//Badseed//Reminders//CN")
	cal.SetCalscale("GREGORIAN")
	cal.SetMethod(ics.MethodPublish)
	cal.SetXWRCalName("Badseed 日程")
	now := time.Now()
	for _, rm := range rs {
		if rm.Fired {
			continue
		}
		start := time.Unix(rm.DueAt, 0)
		ev := cal.AddEvent(fmt.Sprintf("reminder-%d@badseed", rm.ID))
		ev.SetDtStampTime(now)
		ev.SetStartAtFloating(start)
		ev.SetEndAtFloating(start.Add(15 * time.Minute))
		ev.SetSummary(rm.Text)
		switch rm.Repeat {
		case "daily":
			ev.AddRrule("FREQ=DAILY")
		case "weekly":
			ev.AddRrule("FREQ=WEEKLY")
		case "weekday":
			ev.AddRrule("FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR")
		}
		alarm := ev.AddAlarm()
		alarm.SetAction(ics.ActionDisplay)
		alarm.SetTrigger("-PT0M")
		alarm.SetDescription("Badseed")
	}
	return cal.Serialize()
}

// handleRemindersICS 把待触发提醒/日程导出成 .ics 日历文件，可导入手机日历。
func (a *API) handleRemindersICS(w http.ResponseWriter, r *http.Request, u store.User) {
	rs, _ := a.st.ListReminders(u.ID)
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=\"badseed-reminders.ics\"")
	_, _ = w.Write([]byte(buildRemindersICS(rs)))
}

// ---------- 站内通知 ----------

func (a *API) handleListNotifications(w http.ResponseWriter, r *http.Request, u store.User) {
	ns, _ := a.st.ListNotifications(u.ID, 50)
	writeJSON(w, 200, map[string]any{"notifications": ns, "unread": a.st.UnreadCount(u.ID)})
}

func (a *API) handleReadNotifications(w http.ResponseWriter, r *http.Request, u store.User) {
	_ = a.st.MarkNotificationsRead(u.ID)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) handleReadNotification(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "通知编号不正确")
		return
	}
	if err := a.st.MarkNotificationRead(u.ID, id); err != nil {
		writeErr(w, 500, "标记已读失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "unread": a.st.UnreadCount(u.ID)})
}

// handleAdminMailTest 管理员试发一封邮件，验证 SMTP 配置是否可用。
func (a *API) handleAdminMailTest(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		To string `json:"to"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	to := strings.TrimSpace(in.To)
	if to == "" || !strings.Contains(to, "@") {
		writeErr(w, 400, "请填一个正确的收件邮箱")
		return
	}
	if !a.mailReady() {
		writeErr(w, 400, "SMTP 还没配置：请先在管理后台「外部服务」里填写，或配置服务器 env 后重启")
		return
	}
	if err := a.sendMail(to, "Badseed 发信测试", "如果你收到这封信，说明 Badseed 的邮件通知已经能用了。"); err != nil {
		writeErr(w, 502, "发送失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
