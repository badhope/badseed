package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

// WorkspacePlugin 是 .badseed/plugins/<name>.py 中的 Python 插件。
// 插件可定义 handle(event, ctx) 或事件函数 task_start(ctx) / tool_before(ctx) /
// tool_after(ctx) / task_complete(ctx)，返回 None、字符串或 {"block","message","output"}。
type WorkspacePlugin struct {
	Name   string   `json:"name"`
	Code   string   `json:"code,omitempty"`
	Events []string `json:"events"`
}

type loadedPlugin struct {
	Name   string
	Path   string
	Events []string
}

var pluginHandlerRe = regexp.MustCompile(`(?m)^\s*def\s+(handle|task_start|tool_before|tool_after|task_complete)\s*\(`)

func pluginEvents(code string) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(ev string) {
		if !seen[ev] {
			seen[ev] = true
			out = append(out, ev)
		}
	}
	for _, m := range pluginHandlerRe.FindAllStringSubmatch(code, -1) {
		switch m[1] {
		case "handle":
			add("task.start")
			add("tool.before")
			add("tool.after")
			add("task.complete")
		case "task_start":
			add("task.start")
		case "tool_before":
			add("tool.before")
		case "tool_after":
			add("tool.after")
		case "task_complete":
			add("task.complete")
		}
	}
	sort.Strings(out)
	return out
}

func pluginsDir(root string) string { return filepath.Join(root, ".badseed", "plugins") }

func loadWorkspacePlugins(root string) ([]loadedPlugin, error) {
	entries, err := os.ReadDir(pluginsDir(root))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := []loadedPlugin{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".py") || strings.HasPrefix(e.Name(), "_") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".py")
		path := filepath.Join(pluginsDir(root), e.Name())
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) > 64<<10 {
			continue
		}
		out = append(out, loadedPlugin{Name: name, Path: path, Events: pluginEvents(string(raw))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (a *API) handleListPlugins(w http.ResponseWriter, r *http.Request, u store.User) {
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	entries, _ := os.ReadDir(pluginsDir(root))
	out := []WorkspacePlugin{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".py") || strings.HasPrefix(e.Name(), "_") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".py")
		raw, err := os.ReadFile(filepath.Join(pluginsDir(root), e.Name()))
		if err != nil {
			continue
		}
		code := string(raw)
		out = append(out, WorkspacePlugin{Name: name, Code: code, Events: pluginEvents(code)})
	}
	writeJSON(w, 200, map[string]any{"plugins": out})
}

func (a *API) handleSavePlugin(w http.ResponseWriter, r *http.Request, u store.User) {
	name := strings.TrimSpace(r.PathValue("name"))
	if !skillNameRe.MatchString(name) {
		writeErr(w, 400, "插件名称只能用中英文、数字、下划线或短横线，最多 32 个字")
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		writeErr(w, 400, "插件代码不能为空")
		return
	}
	if len([]rune(code)) > 30000 {
		writeErr(w, 400, "插件代码最多 30000 个字")
		return
	}
	if len(pluginEvents(code)) == 0 {
		writeErr(w, 400, "插件需要定义 handle(event, ctx) 或 task_start / tool_before / tool_after / task_complete 中的一个函数")
		return
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	_ = workspace.EnsureRoot(root)
	existing, _ := loadWorkspacePlugins(root)
	if len(existing) >= 20 {
		found := false
		for _, p := range existing {
			if p.Name == name {
				found = true
				break
			}
		}
		if !found {
			writeErr(w, 400, "最多保存 20 个工作区插件")
			return
		}
	}
	if _, err := workspace.WriteInternal(root, ".badseed/plugins/"+name+".py", code+"\n"); err != nil {
		writeErr(w, 400, "保存插件失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "name": name, "events": pluginEvents(code)})
}

func (a *API) handleDeletePlugin(w http.ResponseWriter, r *http.Request, u store.User) {
	name := strings.TrimSpace(r.PathValue("name"))
	if !skillNameRe.MatchString(name) {
		writeErr(w, 400, "插件名称不合法")
		return
	}
	root := workspace.Root(a.cfg.DataDir, u.ID)
	path := filepath.Join(pluginsDir(root), name+".py")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		writeErr(w, 400, "删除插件失败："+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// pluginRunner 是内置的 Python 插件宿主：读取插件文件，把 ctx 传给处理函数，输出一行 JSON 结果。
const pluginRunner = `import sys, json, os, base64, traceback
plugin_path = sys.argv[1]
raw_payload = os.environ.get("BADSEED_PLUGIN_PAYLOAD", "")
payload = json.loads(base64.b64decode(raw_payload).decode("utf-8") or "{}")
try:
    with open(plugin_path, encoding="utf-8") as f:
        src = f.read()
    ns = {"__name__": "badseed_plugin", "__file__": plugin_path}
    exec(compile(src, plugin_path, "exec"), ns)
    ctx = payload.get("ctx", {})
    event = ctx.get("event", "")
    fn = ns.get(event.replace(".", "_"))
    handler = ns.get("handle")
    res = None
    if callable(handler):
        res = handler(event, ctx)
    elif callable(fn):
        res = fn(ctx)
    if res is None:
        res = {}
    elif isinstance(res, str):
        res = {"output": res}
    elif not isinstance(res, dict):
        res = {"output": str(res)}
    out = {
        "ok": True,
        "block": bool(res.get("block", False)),
        "message": str(res.get("message") or ""),
        "output": str(res.get("output") or ""),
    }
except Exception:
    out = {"ok": False, "error": traceback.format_exc(limit=4)[-1500:]}
print(json.dumps(out, ensure_ascii=False))
`

type pluginResult struct {
	OK      bool   `json:"ok"`
	Block   bool   `json:"block"`
	Message string `json:"message"`
	Output  string `json:"output"`
	Error   string `json:"error"`
}

// clipPluginValue 限制传给插件的数据体积，避免超出进程环境变量参数上限。
func clipPluginValue(v any) any {
	switch t := v.(type) {
	case string:
		return truncRunes(t, 4000)
	case map[string]any:
		out := make(map[string]any, len(t))
		n := 0
		for k, val := range t {
			if n >= 60 {
				break
			}
			out[k] = clipPluginValue(val)
			n++
		}
		return out
	case []any:
		if len(t) > 60 {
			t = t[:60]
		}
		out := make([]any, len(t))
		for i := range t {
			out[i] = clipPluginValue(t[i])
		}
		return out
	default:
		return v
	}
}

func runPythonPlugin(ctx context.Context, root, pluginPath string, payload map[string]any) pluginResult {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, _ := json.Marshal(clipPluginValue(payload))
	extra := []string{"BADSEED_PLUGIN_PAYLOAD=" + base64.StdEncoding.EncodeToString(body)}
	// 插件与工作区 bash 一样在 bwrap 沙箱里执行，且不继承服务端环境变量，不能读宿主机密钥或其他用户数据。
	cmd, _ := workspace.SandboxedCommand(cctx, root, "python3", []string{"-c", pluginRunner, pluginPath}, extra)
	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	runErr := cmd.Run()
	if cctx.Err() != nil {
		return pluginResult{OK: false, Error: "插件执行超时（15 秒）"}
	}
	lines := strings.Split(strings.TrimSpace(combined.String()), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var res pluginResult
		if json.Unmarshal([]byte(line), &res) == nil {
			return res
		}
	}
	if runErr != nil {
		msg := strings.TrimSpace(combined.String())
		if msg == "" {
			msg = runErr.Error()
		}
		return pluginResult{OK: false, Error: "插件执行失败：" + truncRunes(msg, 1200)}
	}
	return pluginResult{OK: false, Error: "插件没有返回合法 JSON 结果"}
}

// fireWorkspacePlugins 执行匹配事件的 Python 插件，返回是否阻止工具调用及阻止原因。
func (a *API) fireWorkspacePlugins(ctx context.Context, taskID, root string, plugins []loadedPlugin, event, toolName string, args map[string]any, result string) (blocked bool, blockMsg string) {
	if len(plugins) == 0 {
		return false, ""
	}
	for _, p := range plugins {
		matched := false
		for _, ev := range p.Events {
			if ev == event {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		label := "插件 · " + p.Name + " · " + event
		if toolName != "" {
			label += " · " + toolName
		}
		evID, _ := a.st.AddAgentEvent(taskID, "plugin", "plugin", label, truncRunes(p.Path, 500))
		payload := map[string]any{"ctx": map[string]any{
			"event": event, "tool": toolName, "args": args, "result": result,
			"task_id": taskID, "workspace": root,
		}}
		res := runPythonPlugin(ctx, root, p.Path, payload)
		status := "done"
		if !res.OK {
			status = "error"
		}
		var out string
		if res.OK {
			parts := []string{}
			if res.Output != "" {
				parts = append(parts, res.Output)
			}
			if res.Message != "" {
				parts = append(parts, res.Message)
			}
			if len(parts) == 0 {
				if res.Block {
					parts = append(parts, "已阻止这次工具调用")
				} else {
					parts = append(parts, "插件执行完成")
				}
			}
			out = strings.Join(parts, "\n")
		} else {
			out = res.Error
		}
		if evID > 0 {
			_ = a.st.FinishAgentEvent(evID, truncRunes(out, 8000), status)
		}
		if event == "tool.before" && res.OK && res.Block {
			msg := res.Message
			if msg == "" {
				msg = "插件 " + p.Name + " 阻止了这次操作"
			}
			return true, msg
		}
	}
	return false, ""
}
