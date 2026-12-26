package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"badseed.local/internal/apispec"
	"badseed.local/internal/store"
)

// handleAgentTaskStream 以 SSE 实时推送任务快照（工具事件、审批等待、实时文本与最终结果）。
// 事件格式：event: task / data: <JSON>，结束状态发送最后一条快照后关闭；15 秒无变化发送注释心跳。
func (a *API) handleAgentTaskStream(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	if _, err := a.st.GetAgentTask(u.ID, id); err != nil {
		writeErr(w, 404, "任务不存在")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("X-Badseed-SSE-Schema", apispec.TaskSSESchema)
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(200)
	endSSE := a.obsRuntime().StartSSE("task")
	defer endSSE()
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	last := ""
	lastWrite := time.Now()
	send := func() (done bool) {
		t, err := a.st.GetAgentTask(u.ID, id)
		if err != nil {
			return true
		}
		payload, err := json.Marshal(a.agentTaskMap(u, t))
		if err != nil {
			return true
		}
		if string(payload) != last {
			last = string(payload)
			_, _ = fmt.Fprintf(w, "event: task\ndata: %s\n\n", payload)
			_ = rc.Flush()
			lastWrite = time.Now()
		}
		return t.Status == "done" || t.Status == "error" || t.Status == "cancelled"
	}
	if send() {
		return
	}
	var notify <-chan struct{}
	cancelSub := func() {}
	if a.agentBus != nil {
		notify, cancelSub = a.agentBus.subscribe(id)
		defer cancelSub()
	}
	// flush 节流到最多约 12 次/秒：收到任意变更通知后在下个 80ms 窗口刷新完整快照；
	// fallback 每秒兜底一次，覆盖文件系统快照等未走通知钩子的变化。
	flushTick := time.NewTicker(80 * time.Millisecond)
	defer flushTick.Stop()
	fallback := time.NewTicker(time.Second)
	defer fallback.Stop()
	dirty := false
	for {
		select {
		case <-r.Context().Done():
			return
		case <-notify:
			dirty = true
		case <-flushTick.C:
			if dirty {
				dirty = false
				if send() {
					return
				}
			}
			if time.Since(lastWrite) >= 15*time.Second {
				_, _ = fmt.Fprint(w, ": ping\n\n")
				_ = rc.Flush()
				lastWrite = time.Now()
			}
		case <-fallback.C:
			if send() {
				return
			}
		}
	}
}
