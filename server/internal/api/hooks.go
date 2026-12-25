package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// WorkspaceHook 是工作区 .badseed/hooks.json 里的一条事件钩子。
// 钩子以 bash 命令形式在用户工作区内执行，可读取 BADSEED_HOOK_* 环境变量。
type WorkspaceHook struct {
	Event          string `json:"event"`
	Match          string `json:"match,omitempty"`
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

var hookEvents = []string{"task.start", "tool.before", "tool.after", "task.complete"}

func isHookEvent(ev string) bool {
	for _, x := range hookEvents {
		if x == ev {
			return true
		}
	}
	return false
}

func hooksPath(root string) string { return filepath.Join(root, ".badseed", "hooks.json") }

// normalizeWorkspaceHooks 校验并规整钩子配置。
func normalizeWorkspaceHooks(list []WorkspaceHook) ([]WorkspaceHook, error) {
	if len(list) > 20 {
		return nil, fmt.Errorf("最多配置 20 条钩子")
	}
	out := make([]WorkspaceHook, 0, len(list))
	for i, h := range list {
		ev := strings.TrimSpace(h.Event)
		if !isHookEvent(ev) {
			return nil, fmt.Errorf("第 %d 条钩子的 event 只能是 %s", i+1, strings.Join(hookEvents, " / "))
		}
		cmd := strings.TrimSpace(h.Command)
		if cmd == "" {
			return nil, fmt.Errorf("第 %d 条钩子缺少 command", i+1)
		}
		if len([]rune(cmd)) > 2000 {
			return nil, fmt.Errorf("第 %d 条钩子的 command 最多 2000 字", i+1)
		}
		match := strings.TrimSpace(h.Match)
		if match != "" {
			if len(match) > 200 {
				return nil, fmt.Errorf("第 %d 条钩子的 match 最长 200 字", i+1)
			}
			if _, err := regexp.Compile(match); err != nil {
				return nil, fmt.Errorf("第 %d 条钩子的 match 不是合法正则：%v", i+1, err)
			}
		}
		secs := h.TimeoutSeconds
		if secs <= 0 {
			secs = 15
		}
		if secs > 120 {
			secs = 120
		}
		out = append(out, WorkspaceHook{Event: ev, Match: match, Command: cmd, TimeoutSeconds: secs})
	}
	return out, nil
}

func loadWorkspaceHooks(root string) ([]WorkspaceHook, error) {
	raw, err := os.ReadFile(hooksPath(root))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(raw) > 64<<10 {
		return nil, fmt.Errorf("hooks.json 过大")
	}
	var cfg struct {
		Hooks []WorkspaceHook `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("hooks.json 不是合法 JSON：%v", err)
	}
	return normalizeWorkspaceHooks(cfg.Hooks)
}

func (a *API) handleGetHooks(w http.ResponseWriter, r *http.Request, u store.User) {
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	_ = workspace.EnsureRoot(root)
	hooks, err := loadWorkspaceHooks(root)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if hooks == nil {
		hooks = []WorkspaceHook{}
	}
	writeJSON(w, 200, map[string]any{"hooks": hooks, "events": hookEvents})
}

func (a *API) handlePutHooks(w http.ResponseWriter, r *http.Request, u store.User) {
	var in struct {
		Hooks []WorkspaceHook `json:"hooks"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	hooks, err := normalizeWorkspaceHooks(in.Hooks)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	root, ok := a.requestWorkspaceRoot(w, r, u)
	if !ok {
		return
	}
	_ = workspace.EnsureRoot(root)
	raw, _ := json.MarshalIndent(map[string]any{"hooks": hooks}, "", "  ")
	if _, err := workspace.WriteInternal(root, ".badseed/hooks.json", string(raw)+"\n"); err != nil {
		writeErr(w, 400, "保存钩子失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "hooks": hooks})
}

// fireWorkspaceHooks 依次执行匹配的钩子，并把输出记为任务事件。
// 返回 blocked=true 表示 tool.before 钩子以非零退出码阻止了这次工具调用。
func (a *API) fireWorkspaceHooks(ctx context.Context, taskID, root string, hooks []WorkspaceHook, event, toolName string, args map[string]any, result string) (blocked bool, blockMsg string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(hooks) == 0 {
		return false, ""
	}
	argsRaw := ""
	if len(args) > 0 {
		if b, err := json.Marshal(args); err == nil {
			argsRaw = truncRunes(string(b), 4000)
		}
	} else {
		argsRaw = "{}"
	}
	for _, h := range hooks {
		if h.Event != event {
			continue
		}
		if event == "tool.before" || event == "tool.after" {
			if h.Match != "" && toolName != "" {
				re, err := regexp.Compile(h.Match)
				if err != nil || !re.MatchString(toolName) {
					continue
				}
			} else if h.Match != "" && toolName == "" {
				continue
			}
		}
		label := "钩子 · " + event
		if toolName != "" {
			label += " · " + toolName
		}
		summary := label + " · " + truncRunes(strings.ReplaceAll(h.Command, "\n", " "), 40)
		evID, _ := a.st.AddAgentEvent(taskID, "hook", "hook", summary, truncRunes(h.Command, 2000))
		extra := []string{
			"BADSEED_HOOK_EVENT=" + event,
			"BADSEED_HOOK_TOOL=" + toolName,
			"BADSEED_HOOK_TASK=" + taskID,
			"BADSEED_HOOK_ARGS=" + argsRaw,
			"BADSEED_HOOK_RESULT=" + truncRunes(result, 4000),
		}
		timeout := time.Duration(h.TimeoutSeconds) * time.Second
		res := workspace.ExecEnv(ctx, root, h.Command, timeout, extra)
		status := "done"
		if res.ExitCode != 0 || res.TimedOut {
			status = "error"
		}
		out := fmt.Sprintf("退出码：%d\n%s", res.ExitCode, res.Output)
		if res.TimedOut {
			out += "\n钩子执行超时"
		}
		if evID > 0 {
			_ = a.st.FinishAgentEvent(evID, truncRunes(out, 8000), status)
		}
		if event == "tool.before" && status == "error" {
			return true, fmt.Sprintf("前置钩子阻止了这次操作（退出码 %d）：%s", res.ExitCode, truncRunes(res.Output, 1500))
		}
	}
	return false, ""
}
