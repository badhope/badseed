package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"badseed.local/internal/store"
)

// taskCenterItem 是跨会话任务中心里的统一条目：工作区智能体任务、批改批次都映射成同一套状态与动作。
type taskCenterItem struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"` // agent | exam
	KindLabel    string `json:"kind_label"`
	Title        string `json:"title"`
	Status       string `json:"status"` // queued | running | waiting | done | error | cancelled
	StatusLabel  string `json:"status_label"`
	Summary      string `json:"summary,omitempty"`
	SessionID    string `json:"session_id,omitempty"`
	SessionTitle string `json:"session_title,omitempty"`
	Model        string `json:"model,omitempty"`
	Runtime      string `json:"runtime,omitempty"`
	RuntimeLabel string `json:"runtime_label,omitempty"`
	RemoteRoot   string `json:"remote_root,omitempty"`
	Progress     string `json:"progress,omitempty"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
	FinishedAt   int64  `json:"finished_at,omitempty"`
	CanCancel    bool   `json:"can_cancel,omitempty"`
	CanRetry     bool   `json:"can_retry,omitempty"`
	ResumePrompt string `json:"resume_prompt,omitempty"`
}

type taskCenterReminder struct {
	ID      int64  `json:"id"`
	Text    string `json:"text"`
	DueAt   int64  `json:"due_at"`
	Repeat  string `json:"repeat"`
	Overdue bool   `json:"overdue,omitempty"`
}

type taskCenterSummary struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Waiting   int `json:"waiting"`
	Failed    int `json:"failed"`
	Done      int `json:"done"`
	Attention int `json:"attention"`
	Unread    int `json:"unread"`
}

func taskCenterStatusLabel(status string) string {
	switch status {
	case "queued":
		return "排队中"
	case "running":
		return "进行中"
	case "waiting":
		return "等待确认"
	case "done":
		return "已完成"
	case "error":
		return "失败"
	case "cancelled":
		return "已取消"
	}
	return status
}

func truncRunesText(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r", ""))
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func taskCenterResumePrompt(t store.AgentTask) string {
	var b strings.Builder
	b.WriteString("继续上次未完成的任务，先检查当前工作区状态和已完成内容，不要重复已经做过的工作。\n\n【原任务】\n")
	b.WriteString(t.Prompt)
	if strings.TrimSpace(t.Error) != "" {
		b.WriteString("\n\n【上次出错】\n")
		b.WriteString(strings.TrimSpace(t.Error))
	}
	if t.Rounds > 0 {
		b.WriteString(fmt.Sprintf("\n\n【上次进度】\n已执行 %d 轮。", t.Rounds))
	}
	b.WriteString("\n\n【接下来】\n")
	return b.String()
}

// handleTaskCenter 汇总当前账号下所有会话里的任务，给全局任务中心与导航角标使用。
// 不返回消息正文、工具输出或文件内容，避免把任务中心变成第二个聊天记录接口。
func (a *API) handleTaskCenter(w http.ResponseWriter, r *http.Request, u store.User) {
	now := time.Now().Unix()
	tasks := make([]taskCenterItem, 0, 32)

	sessTitles := map[string]string{}
	if sessions, err := a.st.ListAgentSessionsFiltered(u.ID, "", "", 100); err == nil {
		for _, s := range sessions {
			if strings.TrimSpace(s.Title) != "" {
				sessTitles[s.SessionID] = s.Title
			}
		}
	}

	if list, err := a.st.ListAgentTasks(u.ID, "", 100, false); err == nil {
		ids := make([]string, 0, len(list))
		for _, t := range list {
			ids = append(ids, t.ID)
		}
		cloudMap := a.st.ListCloudTasks(u.ID, ids)
		for _, t := range list {
			runtime := "local"
			remoteRoot := ""
			if ct, ok := cloudMap[t.ID]; ok && ct.Target != "" {
				runtime = ct.Target
				remoteRoot = ct.RemoteRoot
			} else if t.Worktree != "" {
				runtime = "worktree"
			}
			if runtime != "remote" {
				remoteRoot = ""
			}
			item := taskCenterItem{
				ID:           "agent:" + t.ID,
				Kind:         "agent",
				KindLabel:    "工作区",
				Title:        truncRunesText(t.Prompt, 72),
				Status:       t.Status,
				StatusLabel:  taskCenterStatusLabel(t.Status),
				SessionID:    t.SessionID,
				SessionTitle: truncRunesText(sessTitles[t.SessionID], 40),
				Model:        t.ModelName,
				Runtime:      runtime,
				RuntimeLabel: cloudRuntimeLabel(runtime),
				RemoteRoot:   remoteRoot,
				CreatedAt:    t.CreatedAt,
				UpdatedAt:    t.UpdatedAt,
				FinishedAt:   t.FinishedAt,
				CanCancel:    t.Status == "queued" || t.Status == "running" || t.Status == "waiting",
				CanRetry:     t.Status == "error" || t.Status == "cancelled",
			}
			if item.Model == "" {
				item.Model = t.Model
			}
			if t.Status == "waiting" {
				item.Summary = "有一步操作在等你确认后才会继续"
				if full, err := a.st.GetAgentTask(u.ID, t.ID); err == nil {
					for _, ev := range full.Events {
						if ev.Status == "waiting" {
							label := ev.Summary
							if strings.TrimSpace(label) == "" {
								label = ev.Name
							}
							item.Summary = "等待确认：" + truncRunesText(label, 80)
							break
						}
					}
				}
			} else if t.Status == "error" {
				item.Summary = truncRunesText(t.Error, 110)
			} else if t.Status == "running" || t.Status == "queued" {
				if lv, ok := agentLive.Load(t.ID); ok {
					if txt := strings.TrimSpace(lv.(*agentLiveState).get()); txt != "" {
						item.Summary = "正在执行：" + truncRunesText(txt, 90)
					}
				}
				if item.Summary == "" && t.Rounds > 0 {
					item.Summary = fmt.Sprintf("已执行 %d 轮", t.Rounds)
				}
			} else {
				item.Summary = truncRunesText(t.Result, 110)
			}
			if item.CanRetry {
				item.ResumePrompt = taskCenterResumePrompt(t)
			}
			tasks = append(tasks, item)
		}
	}

	// 批改只纳入仍在进行或失败的批次；已完成的历史批改留在改试卷助手里，不挤占任务中心。
	if batches, err := a.st.ListExamBatches(u.ID, 30); err == nil {
		for _, b := range batches {
			if b.Status != "grading" && b.Status != "error" {
				continue
			}
			status := "running"
			if b.Status == "error" {
				status = "error"
			}
			item := taskCenterItem{
				ID:          "exam:" + b.ID,
				Kind:        "exam",
				KindLabel:   "改试卷",
				Title:       truncRunesText(b.Title, 72),
				Status:      status,
				StatusLabel: taskCenterStatusLabel(status),
				CreatedAt:   b.CreatedAt,
				UpdatedAt:   b.UpdatedAt,
				FinishedAt:  b.UpdatedAt,
			}
			if b.PaperCount > 0 {
				item.Progress = fmt.Sprintf("%d / %d 份", b.DoneCount, b.PaperCount)
			}
			if b.Status == "error" {
				item.Summary = fmt.Sprintf("批改未全部完成，失败 %d 份", maxInt(b.ErrorCount, 1))
			} else if item.Progress != "" {
				item.Summary = "整班批改进行中：" + item.Progress
			} else {
				item.Summary = "整班批改进行中"
			}
			tasks = append(tasks, item)
		}
	}

	priority := map[string]int{"waiting": 0, "running": 1, "queued": 2, "error": 3, "done": 4, "cancelled": 5}
	sort.SliceStable(tasks, func(i, j int) bool {
		pi, pj := priority[tasks[i].Status], priority[tasks[j].Status]
		if pi != pj {
			return pi < pj
		}
		return tasks[i].UpdatedAt > tasks[j].UpdatedAt
	})

	summary := taskCenterSummary{Total: len(tasks)}
	for _, t := range tasks {
		switch t.Status {
		case "queued", "running", "waiting":
			summary.Active++
		case "error":
			summary.Failed++
		case "done", "cancelled":
			summary.Done++
		}
		if t.Status == "waiting" {
			summary.Waiting++
		}
	}
	summary.Attention = summary.Waiting + summary.Failed
	summary.Unread = a.st.UnreadCount(u.ID)

	reminders := make([]taskCenterReminder, 0, 8)
	if list, err := a.st.ListReminders(u.ID); err == nil {
		for _, rm := range list {
			if rm.Fired || len(reminders) >= 8 {
				continue
			}
			reminders = append(reminders, taskCenterReminder{
				ID: rm.ID, Text: truncRunesText(rm.Text, 80), DueAt: rm.DueAt, Repeat: rm.Repeat, Overdue: rm.DueAt <= now,
			})
		}
	}

	writeJSON(w, 200, map[string]any{
		"tasks":     tasks,
		"reminders": reminders,
		"summary":   summary,
		"now":       now,
	})
}
