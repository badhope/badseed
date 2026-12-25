package api

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"badseed.local/internal/store"
)

const agentCheckpointVersion = 1

// agentCheckpointCall 是一次模型响应里尚未执行完的工具调用；Key 在一次任务内稳定，用作幂等账本主键。
type agentCheckpointCall struct {
	Key       string `json:"key"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// agentLoopCheckpoint 是智能体主循环的完整断点：消息、待执行工具、轮次、累计用量、已记住的审批与编辑版本序号。
// 每次工具调用前后都会落盘，服务被 kill -9 后从这里接着跑，不重复请求模型已返回的轮次，也不重复计费。
type agentLoopCheckpoint struct {
	Version          int                   `json:"v"`
	Phase            string                `json:"phase"` // ready（可进入下一轮模型调用）| tools（有工具调用待/已部分执行）| final（已有最终结果待收尾）
	Messages         []map[string]any      `json:"messages,omitempty"`
	Pending          []agentCheckpointCall `json:"pending,omitempty"`
	PendingIndex     int                   `json:"pending_index,omitempty"`
	Rounds           int                   `json:"rounds"`
	TotalPrompt      int                   `json:"total_prompt,omitempty"`
	TotalCompletion  int                   `json:"total_completion,omitempty"`
	BgPrompt         int64                 `json:"bg_prompt,omitempty"`
	BgCompletion     int64                 `json:"bg_completion,omitempty"`
	EstPrompt        int                   `json:"est_prompt,omitempty"`
	EstCompletion    int                   `json:"est_completion,omitempty"`
	ProvID           string                `json:"prov_id,omitempty"`
	GotModelResponse bool                  `json:"got_model_response,omitempty"`
	ContextRetried   bool                  `json:"context_retried,omitempty"`
	GoalChecks       int                   `json:"goal_checks,omitempty"`
	AllowedTools     map[string]bool       `json:"allowed_tools,omitempty"`
	PolicyRemembered map[string]bool       `json:"policy_remembered,omitempty"`
	VersionSeq       int                   `json:"version_seq,omitempty"`
	FinalResult      string                `json:"final_result,omitempty"`
	Finalized        bool                  `json:"finalized,omitempty"`
}

func (a *API) agentLeaseDuration() time.Duration {
	if a.agentLease > 0 {
		return a.agentLease
	}
	return 60 * time.Second
}

func (a *API) agentHeartbeatInterval() time.Duration {
	if a.agentHeartbeat > 0 {
		return a.agentHeartbeat
	}
	d := a.agentLeaseDuration() / 3
	if d < 200*time.Millisecond {
		d = 200 * time.Millisecond
	}
	return d
}

// recoverPersistedAgentTasks 在进程启动时接管上一进程遗留的持久队列：单机架构先清掉旧租约，
// 再逐个恢复未完成任务；等待人工确认、多次中断或模型不可用的任务会明确标为失败并保留工作区供续做。
func (a *API) recoverPersistedAgentTasks() int {
	if _, err := a.st.ResetAgentTaskLeasesOnStartup(); err != nil {
		log.Printf("[agent] 重置任务租约失败: %v", err)
		return 0
	}
	runs, err := a.st.ListRecoverableAgentTaskRuns()
	if err != nil {
		log.Printf("[agent] 查询待恢复任务失败: %v", err)
		return 0
	}
	resumed := 0
	for _, run := range runs {
		task, err := a.st.GetAgentTask(run.UserID, run.TaskID)
		if err != nil {
			continue
		}
		if task.Status == "waiting" {
			_ = a.st.MarkAgentTaskInterrupted(task.ID, "服务重启导致等待确认的操作中断，未执行；请重新发起任务，或点「接着上次继续」。")
			continue
		}
		// 工作流步骤由同步调用方串联，重启后工作流本身会标记为失败并让用户重新运行；
		// 这里不再偷偷续跑步骤任务，避免脱离工作流继续改文件/计费。
		if sp := a.st.GetAgentTaskSpecialty(task.ID); strings.HasPrefix(sp, "workflow:") {
			_ = a.st.MarkAgentTaskInterrupted(task.ID, "服务重启导致工作流步骤中断；工作流已标记为失败，请重新运行工作流（已写入工作区的文件会保留）。")
			continue
		}
		if run.Attempts >= run.MaxAttempts {
			_ = a.st.MarkAgentTaskInterrupted(task.ID, fmt.Sprintf("任务已连续中断 %d 次，停止自动恢复；已写入工作区的文件会保留，可点「接着上次继续」。", run.Attempts))
			continue
		}
		row, err := a.st.GetUserByID(run.UserID)
		if err != nil {
			_ = a.st.MarkAgentTaskInterrupted(task.ID, "原用户不存在，无法恢复任务。")
			continue
		}
		u := row.User
		am, err := a.resolveAgentModel(u, task.Model)
		if err != nil {
			_ = a.st.MarkAgentTaskInterrupted(task.ID, "原模型已不可用，无法自动恢复；"+err.Error()+"。可点「接着上次继续」换模型续做。")
			continue
		}
		paying := run.Paying
		go a.runAgentTask(u, task, am, paying)
		resumed++
	}
	if resumed > 0 {
		log.Printf("[agent] 已从持久队列恢复 %d 个未完成任务", resumed)
	}
	return resumed
}

// agentToolReplaySafe 只读、无副作用的工具在断点恢复时可以安全重跑；任何未知/MCP/改动类工具都按不可重放处理。
func agentToolReplaySafe(name string) bool {
	switch name {
	case "ls", "read", "grep", "glob", "websearch", "webfetch", "diagnose", "lsp", "repomap", "codeindex", "git_read", "skill", "todowrite":
		return true
	}
	return false
}

// agentToolCallReplaySafe 在工具级判断上再排除会消耗用户自带模型额度的操作（如 codeindex embed），
// 断点恢复时宁可让模型先确认，也不重复请求 embedding 服务。
func agentToolCallReplaySafe(name, arguments string) bool {
	if !agentToolReplaySafe(name) {
		return false
	}
	if name == "codeindex" {
		var args map[string]any
		if json.Unmarshal([]byte(arguments), &args) == nil {
			if act, _ := args["action"].(string); strings.EqualFold(strings.TrimSpace(act), "embed") {
				return false
			}
		}
	}
	if name == "lsp" {
		var args map[string]any
		if json.Unmarshal([]byte(arguments), &args) == nil && lspActionWrites(args) {
			return false
		}
	}
	return true
}

func interruptedToolNotice(name string) string {
	return fmt.Sprintf("上次服务中断时，%s 正在执行，结果未知。为避免重复写文件或重复执行命令，系统没有自动重试。请先检查工作区里的实际状态，确认后再决定是否重新调用。", name)
}

func encodeAgentCheckpoint(cp agentLoopCheckpoint) ([]byte, error) {
	cp.Version = agentCheckpointVersion
	return json.Marshal(cp)
}

func decodeAgentCheckpoint(raw string) (agentLoopCheckpoint, bool, error) {
	var cp agentLoopCheckpoint
	if raw == "" {
		return cp, false, nil
	}
	if err := json.Unmarshal([]byte(raw), &cp); err != nil {
		return cp, false, err
	}
	if cp.Version != agentCheckpointVersion {
		return cp, false, fmt.Errorf("不支持的断点版本 %d", cp.Version)
	}
	if len(cp.Messages) == 0 {
		return cp, false, fmt.Errorf("断点消息为空")
	}
	return cp, true, nil
}

// 确保 store 包类型的引用不被裁剪（agentLoopCheckpoint 只保存纯 JSON 状态，租约/账本类型在 store 中使用）。
var _ = store.AgentTaskRun{}
