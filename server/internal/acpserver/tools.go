package acpserver

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"

	acp "github.com/coder/acp-go-sdk"

	sdk "badseed.local/sdk/badseed"
)

func toolCallID(taskID string, eventID int64) acp.ToolCallId {
	id := strings.TrimSpace(taskID)
	if id == "" {
		id = "task"
	}
	return acp.ToolCallId(fmt.Sprintf("%s-e%d", id, eventID))
}

func toolSignature(ev sdk.Event) string {
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s", ev.Status, ev.Approval, ev.Summary, ev.Name, ev.Output)
	return fmt.Sprintf("%x:%d", h.Sum64(), len(ev.Output))
}

func eventToolName(ev sdk.Event) string {
	name := strings.TrimSpace(ev.Name)
	if name == "" {
		name = strings.TrimSpace(ev.Type)
	}
	if name == "" {
		name = "step"
	}
	return name
}

func eventTitle(ev sdk.Event) string {
	title := strings.TrimSpace(ev.Summary)
	if title == "" {
		title = strings.TrimSpace(ev.Name)
	}
	if title == "" {
		title = strings.TrimSpace(ev.Type)
	}
	if title == "" {
		title = "步骤"
	}
	title = strings.Join(strings.Fields(title), " ")
	return clipRunes(title, 200)
}

func toolKindFor(ev sdk.Event) acp.ToolKind {
	name := strings.ToLower(strings.TrimSpace(ev.Name))
	switch name {
	case "read", "ls", "lsp", "diagnose", "status", "diff", "log", "git_read", "branch_list", "worktree_list", "skill":
		return acp.ToolKindRead
	case "grep", "glob", "repomap", "codeindex":
		return acp.ToolKindSearch
	case "write", "edit", "apply_patch", "format", "generate_doc", "git_write":
		return acp.ToolKindEdit
	case "bash", "terminal", "remote":
		return acp.ToolKindExecute
	case "webfetch", "websearch":
		return acp.ToolKindFetch
	case "todowrite":
		return acp.ToolKindThink
	}
	return acp.ToolKindOther
}

func toolStatusFor(ev sdk.Event) acp.ToolCallStatus {
	if ev.Approval == "deny" {
		return acp.ToolCallStatusFailed
	}
	switch ev.Status {
	case "running":
		return acp.ToolCallStatusInProgress
	case "waiting":
		return acp.ToolCallStatusPending
	case "done":
		return acp.ToolCallStatusCompleted
	case "error", "denied", "cancelled":
		return acp.ToolCallStatusFailed
	default:
		return acp.ToolCallStatusPending
	}
}

// toolInput 把 Badseed 事件里的原始参数转换成 ACP rawInput，并尽量提取受影响路径。
func toolInput(ev sdk.Event) (json.RawMessage, string) {
	raw := strings.TrimSpace(ev.Input)
	if raw == "" {
		return nil, ""
	}
	var rawPath string
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) == nil {
		for _, key := range []string{"path", "file_path", "file"} {
			if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
				rawPath = strings.TrimSpace(v)
				break
			}
		}
	}
	if len(raw) <= 8192 && json.Valid([]byte(raw)) {
		return json.RawMessage(raw), rawPath
	}
	wrapped, _ := json.Marshal(map[string]any{
		"input":     clipRunes(raw, 4000),
		"truncated": len(raw) > 8192 || !json.Valid([]byte(raw)),
	})
	return wrapped, rawPath
}

func absToolPath(cwd, rawPath string) string {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return ""
	}
	if filepath.IsAbs(rawPath) {
		return filepath.Clean(rawPath)
	}
	cwd = strings.TrimSpace(cwd)
	if cwd != "" && filepath.IsAbs(cwd) {
		return filepath.Clean(filepath.Join(cwd, rawPath))
	}
	return ""
}

func toolLocations(ev sdk.Event, cwd string) []acp.ToolCallLocation {
	_, rawPath := toolInput(ev)
	path := absToolPath(cwd, rawPath)
	if path == "" {
		return nil
	}
	return []acp.ToolCallLocation{{Path: path}}
}

func toolRawOutput(ev sdk.Event) any {
	out := strings.TrimSpace(ev.Output)
	if out == "" {
		return nil
	}
	return map[string]any{
		"status": ev.Status,
		"output": clipRunes(out, 6000),
	}
}

func toolContents(ev sdk.Event) []acp.ToolCallContent {
	out := strings.TrimSpace(ev.Output)
	if out == "" {
		return nil
	}
	return []acp.ToolCallContent{acp.ToolContent(acp.TextBlock(clipRunes(out, 6000)))}
}

func startToolCallUpdate(callID acp.ToolCallId, ev sdk.Event, cwd string) acp.SessionUpdate {
	opts := []acp.ToolCallStartOpt{
		acp.WithStartKind(toolKindFor(ev)),
		acp.WithStartName(eventToolName(ev)),
		acp.WithStartStatus(toolStatusFor(ev)),
	}
	if raw, _ := toolInput(ev); len(raw) > 0 {
		opts = append(opts, acp.WithStartRawInput(raw))
	}
	if locs := toolLocations(ev, cwd); len(locs) > 0 {
		opts = append(opts, acp.WithStartLocations(locs))
	}
	if content := toolContents(ev); len(content) > 0 {
		opts = append(opts, acp.WithStartContent(content))
	}
	return acp.StartToolCall(callID, eventTitle(ev), opts...)
}

func toolCallUpdateForEvent(callID acp.ToolCallId, ev sdk.Event, cwd string) acp.SessionUpdate {
	opts := []acp.ToolCallUpdateOpt{
		acp.WithUpdateTitle(eventTitle(ev)),
		acp.WithUpdateName(eventToolName(ev)),
		acp.WithUpdateKind(toolKindFor(ev)),
		acp.WithUpdateStatus(toolStatusFor(ev)),
	}
	if raw, _ := toolInput(ev); len(raw) > 0 {
		opts = append(opts, acp.WithUpdateRawInput(raw))
	}
	if locs := toolLocations(ev, cwd); len(locs) > 0 {
		opts = append(opts, acp.WithUpdateLocations(locs))
	}
	if content := toolContents(ev); len(content) > 0 {
		opts = append(opts, acp.WithUpdateContent(content))
	}
	if rawOut := toolRawOutput(ev); rawOut != nil {
		opts = append(opts, acp.WithUpdateRawOutput(rawOut))
	}
	return acp.UpdateToolCall(callID, opts...)
}

// permissionToolCall 构造 session/request_permission 中引用的工具调用详情。
func permissionToolCall(callID acp.ToolCallId, ev sdk.Event, cwd string) acp.ToolCallUpdate {
	tc := acp.ToolCallUpdate{
		ToolCallId: callID,
		Title:      acp.PatchSet(eventTitle(ev)),
		Name:       acp.PatchSet(eventToolName(ev)),
		Kind:       acp.PatchSet(toolKindFor(ev)),
		Status:     acp.PatchSet(acp.ToolCallStatusPending),
	}
	if raw, _ := toolInput(ev); len(raw) > 0 {
		tc.RawInput = acp.PatchSet(raw)
	}
	if locs := toolLocations(ev, cwd); len(locs) > 0 {
		tc.Locations = acp.PatchSet(locs)
	}
	if content := toolContents(ev); len(content) > 0 {
		tc.Content = acp.PatchSet(content)
	}
	return tc
}
