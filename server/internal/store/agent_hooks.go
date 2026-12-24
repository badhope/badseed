package store

import "sync/atomic"

type agentChangeHookBox struct{ fn func(taskID string) }

var agentChangeHook atomic.Value // agentChangeHookBox

// SetAgentChangeHook 注册进程内智能体任务变更通知（SSE 实时推送用）。
// 数据库仍是唯一事实来源，通知只负责唤醒等待中的流，不携带业务数据。
func SetAgentChangeHook(fn func(taskID string)) {
	agentChangeHook.Store(agentChangeHookBox{fn: fn})
}

func notifyAgentChange(taskID string) {
	if taskID == "" {
		return
	}
	if v := agentChangeHook.Load(); v != nil {
		if box, ok := v.(agentChangeHookBox); ok && box.fn != nil {
			box.fn(taskID)
		}
	}
}

func (s *Store) notifyAgentEventChange(eventID int64) {
	if s == nil || s.db == nil || eventID <= 0 {
		return
	}
	var taskID string
	if err := s.db.QueryRow(`SELECT task_id FROM agent_events WHERE id=?`, eventID).Scan(&taskID); err == nil {
		notifyAgentChange(taskID)
	}
}
