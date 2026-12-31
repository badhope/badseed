// badseed-cli 是 Badseed 的轻量命令行客户端：无头运行智能体任务、订阅事件、管理工作区/Git/工作流/记忆，
// 也提供可选的 stdio JSON-RPC app-server 适配。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/acpserver"
	"badseed.local/internal/appserver"
	"badseed.local/internal/version"
	sdk "badseed.local/sdk/badseed"
)

const usage = `badseed-cli — Badseed 命令行客户端

用法:
  badseed-cli <命令> [参数]

全局: --url <地址>（或 BADSEED_URL，默认 https://bs.badhope.top）  --token <令牌>（或 BADSEED_TOKEN）  --json 输出原始 JSON

命令:
  health                            查看服务版本与健康状态
  me                                查看当前令牌对应账号
  sessions                          列出智能体会话
  tasks [--session <id>] [--limit N] 列出任务
  run "<任务描述>" [--model <id>] [--mode auto|confirm|plan] [--session <id>] [--project <id>] [--reasoning low|medium|high] [--goal] [--offline] [--callback-url <url>] [--no-wait]
                                    创建并等待任务完成，SSE 实时显示工具步骤与结果
  tui [--model <id>] [--mode auto|confirm|plan] [--session <id>] [--project <id>] [--reasoning low|medium|high] [--goal] [--offline]
                                    启动交互式终端工作台（Codex 风格：流式对话、工具审批、/model /mode /resume 等斜杠命令）
  acp [--project <id|名称>] [--model <id>] [--mode auto|confirm|plan] [--reasoning low|medium|high] [--goal] [--offline]
                                    启动 ACP（Agent Client Protocol）stdio 适配器，供 Zed 等编辑器直接驱动智能体
  watch <id>                        SSE 实时订阅任务直到结束
  task <id>                         查看任务详情与事件
  resume <id> [补充要求]            按任务断点续做（失败/取消的任务自动带上续做提示词）
  cancel <id>                       取消运行中的任务
  approve <task-id> <event-id> [deny] 批准（或拒绝）等待确认的工具调用
  workspace list|cat <路径>|write <路径> [内容]|rm <路径>|upload <本地文件> [目标]
                                    工作区文件管理（也可继续使用 files/cat/write/rm/upload 别名）
  files / cat / write / rm / upload 工作区文件别名
  versions <task-id>                查看任务逐编辑版本历史
  restore <task-id> <版本号>        恢复工作区到某个版本（0 为任务开始前）
  git status|diff [路径] [--staged]|log [--limit N]|remotes|push [--remote origin] [--branch 分支] --yes
                                    工作区 Git 仓库查询与推送（push 需 --yes 显式确认）
  workflow list|run <id> [输入]|runs|show <run-id>
                                    工作流列表、手动触发与运行记录
  memory list|search <关键词>|add <内容>|archive <id>|restore <id> [--project <id>]
                                    记忆浏览、检索、添加与归档恢复
  models [list|mine]                列出可用模型与自有模型
  completion [bash|zsh|fish]        输出 shell 自动补全脚本
  app-server                        启动 stdio JSON-RPC 2.0 app-server（协议 badseed.app-server.v1）
  version                           打印 CLI 版本

退出码: 0 成功 · 1 一般/网络错误 · 2 用法或参数错误 · 3 未授权/无权限 · 4 不存在 · 5 冲突/状态不允许 · 6 任务失败/出错 · 7 限流或服务暂不可用

示例:
  BADSEED_TOKEN=bsk_xxx badseed-cli tui
  BADSEED_TOKEN=bsk_xxx badseed-cli tui --mode confirm --reasoning high
  BADSEED_TOKEN=bsk_xxx badseed-cli acp --project 我的项目 --mode confirm
  BADSEED_TOKEN=bsk_xxx badseed-cli run "检查项目并写一份 README" --mode plan
  badseed-cli run "修复测试失败" --mode confirm
  badseed-cli resume task_xxx
  badseed-cli git status --json
`

func main() {
	os.Exit(run(os.Args[1:]))
}

type opts struct {
	url, token string
	jsonOut    bool
	args       []string
	flags      map[string]string
	bools      map[string]bool
}

var valueFlags = map[string]bool{
	"url": true, "token": true, "model": true, "mode": true, "session": true, "limit": true,
	"callback-url": true, "project": true, "remote": true, "branch": true, "input": true, "reasoning": true,
}

func parse(args []string) opts {
	o := opts{url: os.Getenv("BADSEED_URL"), token: os.Getenv("BADSEED_TOKEN"), flags: map[string]string{}, bools: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--json" {
			o.jsonOut = true
			o.bools["json"] = true
			continue
		}
		if a == "--no-wait" || a == "--yes" || a == "--confirm" || a == "--staged" {
			o.bools[strings.TrimPrefix(a, "--")] = true
			continue
		}
		if a == "-h" || a == "--help" {
			o.bools["help"] = true
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, val, hasEq := strings.Cut(strings.TrimPrefix(a, "--"), "=")
			if valueFlags[name] {
				if !hasEq {
					if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
						val = args[i+1]
						i++
					}
				}
				o.flags[name] = val
			} else {
				o.bools[name] = true
				if hasEq {
					o.flags[name] = val
				}
			}
			continue
		}
		if strings.HasPrefix(a, "-") {
			o.bools[strings.TrimPrefix(a, "-")] = true
			continue
		}
		o.args = append(o.args, a)
	}
	if o.flags["url"] != "" {
		o.url = o.flags["url"]
	}
	if o.flags["token"] != "" {
		o.token = o.flags["token"]
	}
	return o
}

const (
	exitGeneral     = 1
	exitUsage       = 2
	exitAuth        = 3
	exitNotFound    = 4
	exitConflict    = 5
	exitTaskFailed  = 6
	exitUnavailable = 7
)

var cliJSON bool

type cliError struct {
	code int
	kind string
	msg  string
}

func (e *cliError) Error() string { return e.msg }

func usageErr(format string, a ...any) error {
	return &cliError{code: exitUsage, kind: "usage", msg: fmt.Sprintf(format, a...)}
}

func failedTaskErr(msg string) error {
	return &cliError{code: exitTaskFailed, kind: "task_failed", msg: msg}
}

func classify(err error) (code int, kind string, status int, msg string) {
	var ce *cliError
	if errors.As(err, &ce) {
		return ce.code, ce.kind, 0, ce.msg
	}
	var ae *sdk.APIError
	if errors.As(err, &ae) {
		code, kind = exitGeneral, "api_error"
		switch ae.Status {
		case 400, 422:
			code, kind = exitUsage, "invalid_request"
		case 401:
			code, kind = exitAuth, "unauthorized"
		case 403:
			code, kind = exitAuth, "forbidden"
		case 404:
			code, kind = exitNotFound, "not_found"
		case 409:
			code, kind = exitConflict, "conflict"
		case 429:
			code, kind = exitUnavailable, "rate_limited"
		default:
			if ae.Status >= 500 {
				code, kind = exitUnavailable, "server_error"
			}
		}
		return code, kind, ae.Status, ae.Msg
	}
	msg = err.Error()
	if strings.HasPrefix(msg, "用法") || strings.HasPrefix(msg, "事件 ID 必须") || strings.HasPrefix(msg, "版本号必须") {
		return exitUsage, "usage", 0, msg
	}
	if strings.Contains(msg, "需要令牌") {
		return exitAuth, "unauthorized", 401, msg
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return exitUnavailable, "timeout", 0, msg
	}
	return exitGeneral, "error", 0, msg
}

func fail(err error) int {
	code, kind, status, msg := classify(err)
	if cliJSON {
		payload := map[string]any{"ok": false, "error": map[string]any{"code": kind, "message": msg}}
		if status > 0 {
			payload["error"].(map[string]any)["status"] = status
		}
		_ = json.NewEncoder(os.Stdout).Encode(payload)
	} else {
		fmt.Fprintln(os.Stderr, "错误:", msg)
	}
	return code
}

func run(raw []string) int {
	o := parse(raw)
	cliJSON = o.jsonOut
	if len(o.args) == 0 || o.bools["help"] || o.args[0] == "-h" || o.args[0] == "--help" || o.args[0] == "help" {
		fmt.Print(usage)
		return 0
	}
	if o.args[0] == "version" {
		if o.jsonOut {
			return printJSON(map[string]any{"version": version.Version, "name": "badseed-cli"})
		}
		fmt.Println("badseed-cli " + version.Version)
		return 0
	}
	ctx := context.Background()
	c := sdk.New(o.url, o.token)
	cmd := o.args[0]
	rest := o.args[1:]
	if len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
		rest = nil
	}

	// workspace 子命令是 files/cat/write/rm/upload 的语义化别名，直接复用旧实现。
	if cmd == "workspace" {
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli workspace list|cat <路径>|write <路径> [内容]|rm <路径>|upload <本地文件> [目标]"))
		}
		sub := rest[0]
		rest = rest[1:]
		switch sub {
		case "list", "ls":
			cmd = "files"
		case "cat", "read":
			cmd = "cat"
		case "write":
			cmd = "write"
		case "rm", "delete":
			cmd = "rm"
		case "upload":
			cmd = "upload"
		default:
			return fail(usageErr("未知 workspace 子命令 %q（可用: list|cat|write|rm|upload）", sub))
		}
	}

	switch cmd {
	case "health":
		h, err := c.Health(ctx)
		if err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(h)
		}
		fmt.Printf("Badseed %s · %s · 服务正常\n", h.Version, c.BaseURL)
		return 0
	case "me":
		if o.token == "" {
			return fail(fmt.Errorf("需要令牌：设置 BADSEED_TOKEN 或 --token（网页「设置 → API 令牌」创建）"))
		}
		u, err := c.Me(ctx)
		if err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(u)
		}
		fmt.Printf("%s（%s · tier=%s · 免费剩余 %d 条 · 余额 ¥%.2f）\n", u.User.Email, u.Role, u.User.Tier, u.FreeRemaining, u.BalanceYuan)
		return 0
	case "sessions":
		list, err := c.ListSessions(ctx)
		if err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(list)
		}
		for _, s := range list {
			fmt.Printf("%s  %-8s  %s\n", s.SessionID, s.Status, s.Title)
		}
		return 0
	case "tasks":
		limit := 20
		if n, err := strconv.Atoi(o.flags["limit"]); err == nil && n > 0 {
			limit = n
		}
		list, err := c.ListTasks(ctx, o.flags["session"], limit)
		if err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(list)
		}
		for _, t := range list {
			fmt.Printf("%s  %-9s  %s\n", t.ID, t.Status, truncate(t.Prompt, 60))
		}
		return 0
	case "run":
		msg := strings.TrimSpace(strings.Join(rest, " "))
		if msg == "" && o.flags["input"] != "" {
			msg = strings.TrimSpace(o.flags["input"])
		}
		if msg == "" {
			return fail(usageErr("用法: badseed-cli run \"任务描述\" [--model id] [--mode auto|confirm|plan] [--project id] [--reasoning low|medium|high] [--goal] [--offline]"))
		}
		mode := o.flags["mode"]
		if mode == "" {
			mode = "auto"
		}
		res, err := c.CreateTask(ctx, sdk.CreateTaskInput{
			SessionID: o.flags["session"], Message: msg, Model: o.flags["model"], PermissionMode: mode,
			ProjectID: o.flags["project"], Reasoning: o.flags["reasoning"], Goal: o.bools["goal"], SandboxOffline: o.bools["offline"],
			CallbackURL: o.flags["callback-url"],
		})
		if err != nil {
			return fail(err)
		}
		if o.bools["no-wait"] {
			if o.jsonOut {
				return printJSON(res)
			}
			fmt.Printf("任务 %s 已创建（会话 %s，模式 %s）\n", res.Task.ID, res.SessionID, mode)
			if res.CallbackSecret != "" {
				fmt.Printf("完成回调已设置（签名密钥只在创建时显示）：%s\n", res.CallbackSecret)
			}
			return 0
		}
		if !o.jsonOut {
			fmt.Printf("任务 %s 已创建（会话 %s，模式 %s）\n", res.Task.ID, res.SessionID, mode)
			if res.CallbackSecret != "" {
				fmt.Printf("完成回调已设置（签名密钥只在创建时显示）：%s\n", res.CallbackSecret)
			}
		}
		return watchAndFinish(ctx, c, res.Task.ID, o.jsonOut, true)
	case "watch":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli watch <id>"))
		}
		return watchAndFinish(ctx, c, rest[0], o.jsonOut, false)
	case "resume":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli resume <任务-id> [补充要求]"))
		}
		t, err := c.GetTask(ctx, rest[0])
		if err != nil {
			return fail(err)
		}
		if strings.TrimSpace(t.ResumePrompt) == "" {
			return fail(&cliError{code: exitConflict, kind: "conflict", msg: "该任务当前状态没有可续做的断点（仅失败或已取消的任务支持续做）"})
		}
		msg := t.ResumePrompt
		if len(rest) > 1 {
			extra := strings.TrimSpace(strings.Join(rest[1:], " "))
			if extra != "" {
				msg += "\n\n补充要求：" + extra
			}
		}
		mode := t.PermissionMode
		if mode == "" {
			mode = "auto"
		}
		res, err := c.CreateTask(ctx, sdk.CreateTaskInput{SessionID: t.SessionID, Message: msg, Model: t.Model, PermissionMode: mode})
		if err != nil {
			return fail(err)
		}
		if o.bools["no-wait"] {
			if o.jsonOut {
				return printJSON(res)
			}
			fmt.Printf("续做任务 %s 已创建（原任务 %s，会话 %s）\n", res.Task.ID, t.ID, res.SessionID)
			return 0
		}
		if !o.jsonOut {
			fmt.Printf("续做任务 %s 已创建（原任务 %s，会话 %s）\n", res.Task.ID, t.ID, res.SessionID)
		}
		return watchAndFinish(ctx, c, res.Task.ID, o.jsonOut, true)
	case "write":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli write <路径> [内容]（不写内容时从标准输入读取）"))
		}
		var data []byte
		if len(rest) > 1 {
			data = []byte(strings.Join(rest[1:], " "))
		} else {
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				return fail(err)
			}
			data = b
		}
		if err := c.WriteFile(ctx, rest[0], data); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(map[string]any{"ok": true, "path": rest[0], "bytes": len(data)})
		}
		fmt.Printf("已写入 %s（%d 字节）\n", rest[0], len(data))
		return 0
	case "rm":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli rm <路径>"))
		}
		if err := c.DeleteFile(ctx, rest[0]); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(map[string]any{"ok": true, "path": rest[0]})
		}
		fmt.Printf("已删除 %s\n", rest[0])
		return 0
	case "upload":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli upload <本地文件> [工作区路径]"))
		}
		data, err := os.ReadFile(rest[0])
		if err != nil {
			return fail(err)
		}
		target := ""
		if len(rest) > 1 {
			target = rest[1]
		}
		name := filepath.Base(rest[0])
		if err := c.UploadFile(ctx, target, name, data); err != nil {
			return fail(err)
		}
		shown := name
		if target != "" {
			if strings.HasSuffix(target, "/") {
				shown = target + name
			} else {
				shown = target
			}
		}
		if o.jsonOut {
			return printJSON(map[string]any{"ok": true, "path": shown, "bytes": len(data)})
		}
		fmt.Printf("已上传 %s（%d 字节）\n", shown, len(data))
		return 0
	case "task":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli task <id>"))
		}
		t, err := c.GetTask(ctx, rest[0])
		if err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(t)
		}
		fmt.Printf("任务 %s · %s · 模型 %s · %d 轮\n提示: %s\n", t.ID, t.Status, t.ModelName, t.Rounds, t.Prompt)
		for _, ev := range t.Events {
			fmt.Printf("  [%s] %s %s\n", ev.Status, ev.Name, ev.Summary)
		}
		if t.Result != "" {
			fmt.Println("\n" + t.Result)
		}
		if t.Error != "" {
			fmt.Fprintln(os.Stderr, "错误:", t.Error)
		}
		if t.ResumePrompt != "" {
			fmt.Printf("\n可续做: badseed-cli resume %s\n", t.ID)
		}
		return 0
	case "cancel":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli cancel <id>"))
		}
		if err := c.CancelTask(ctx, rest[0]); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(map[string]any{"ok": true, "task_id": rest[0]})
		}
		fmt.Println("已请求取消")
		return 0
	case "approve":
		if len(rest) < 2 {
			return fail(usageErr("用法: badseed-cli approve <task-id> <event-id> [deny]"))
		}
		eid, err := strconv.ParseInt(rest[1], 10, 64)
		if err != nil {
			return fail(fmt.Errorf("事件 ID 必须是数字"))
		}
		allow := len(rest) < 3 || rest[2] != "deny"
		if err := c.Approve(ctx, rest[0], eid, allow); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(map[string]any{"ok": true, "task_id": rest[0], "event_id": eid, "allow": allow})
		}
		if allow {
			fmt.Println("已批准")
		} else {
			fmt.Println("已拒绝")
		}
		return 0
	case "files":
		list, err := c.ListFiles(ctx)
		if err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(list)
		}
		for _, f := range list {
			if f.IsDir {
				fmt.Printf("%8s  %s/\n", "-", f.Path)
			} else {
				fmt.Printf("%8d  %s\n", f.Size, f.Path)
			}
		}
		return 0
	case "cat":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli cat <路径>"))
		}
		content, err := c.ReadFile(ctx, rest[0])
		if err != nil {
			return fail(err)
		}
		fmt.Print(content)
		if !strings.HasSuffix(content, "\n") {
			fmt.Println()
		}
		return 0
	case "versions":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli versions <task-id>"))
		}
		list, err := c.Versions(ctx, rest[0])
		if err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(list)
		}
		for _, v := range list {
			tag := fmt.Sprintf("v%d", v.Seq)
			if v.Baseline {
				tag = "基线"
			}
			fmt.Printf("%-6s %s\n", tag, v.Label)
		}
		return 0
	case "restore":
		if len(rest) < 2 {
			return fail(usageErr("用法: badseed-cli restore <task-id> <版本号>"))
		}
		seq, err := strconv.Atoi(rest[1])
		if err != nil {
			return fail(fmt.Errorf("版本号必须是数字"))
		}
		if err := c.RestoreVersion(ctx, rest[0], seq); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(map[string]any{"ok": true, "task_id": rest[0], "seq": seq})
		}
		fmt.Printf("已恢复到版本 %d\n", seq)
		return 0
	case "git":
		return runGit(ctx, c, rest, o)
	case "workflow":
		return runWorkflow(ctx, c, rest, o)
	case "memory":
		return runMemory(ctx, c, rest, o)
	case "models":
		return runModels(ctx, c, rest, o)
	case "completion":
		shell := "bash"
		if len(rest) > 0 {
			shell = strings.ToLower(rest[0])
		}
		script, ok := completionScript(shell)
		if !ok {
			return fail(usageErr("用法: badseed-cli completion [bash|zsh|fish]"))
		}
		fmt.Print(script)
		return 0
	case "tui", "chat":
		if strings.TrimSpace(o.token) == "" {
			return fail(&cliError{code: exitAuth, kind: "unauthorized", msg: "需要令牌：请先在 Badseed 网页「设置 → API 令牌」创建个人令牌，再以 BADSEED_TOKEN=bsk_xxx badseed-cli tui 启动（或传 --token）"})
		}
		mode := strings.ToLower(strings.TrimSpace(o.flags["mode"]))
		if mode == "" {
			mode = "auto"
		}
		if !validTUIMode(mode) {
			return fail(usageErr("--mode 只能是 auto、confirm 或 plan"))
		}
		reasoning := strings.ToLower(strings.TrimSpace(o.flags["reasoning"]))
		if reasoning != "" && !validTUIReasoning(reasoning) {
			return fail(usageErr("--reasoning 只能是 low、medium 或 high"))
		}
		to := tuiOptions{
			URL:       o.url,
			Token:     o.token,
			Model:     o.flags["model"],
			Mode:      mode,
			Session:   o.flags["session"],
			Project:   o.flags["project"],
			Reasoning: reasoning,
			Goal:      o.bools["goal"],
			Offline:   o.bools["offline"],
		}
		if err := runTUI(ctx, c, to); err != nil {
			return fail(err)
		}
		return 0
	case "acp":
		if strings.TrimSpace(o.token) == "" {
			fmt.Fprintln(os.Stderr, "错误: 需要令牌：请先在 Badseed 网页「设置 → API 令牌」创建个人令牌，再以 BADSEED_TOKEN=bsk_xxx badseed-cli acp 启动（或传 --token）")
			return exitAuth
		}
		mode := strings.ToLower(strings.TrimSpace(o.flags["mode"]))
		if mode == "" {
			mode = "auto"
		}
		if !validTUIMode(mode) {
			fmt.Fprintln(os.Stderr, "错误: --mode 只能是 auto、confirm 或 plan")
			return exitUsage
		}
		reasoning := strings.ToLower(strings.TrimSpace(o.flags["reasoning"]))
		if reasoning != "" && !validTUIReasoning(reasoning) {
			fmt.Fprintln(os.Stderr, "错误: --reasoning 只能是 low、medium 或 high")
			return exitUsage
		}
		cwd, _ := os.Getwd()
		// ACP 的 stdout 只承载 JSON-RPC，诊断错误必须走 stderr，不能套用会写 stdout 的 --json 失败输出。
		err := acpserver.Serve(ctx, os.Stdin, os.Stdout, c, acpserver.Options{
			Project:   o.flags["project"],
			Model:     o.flags["model"],
			Mode:      mode,
			Reasoning: reasoning,
			Goal:      o.bools["goal"],
			Offline:   o.bools["offline"],
			Cwd:       cwd,
		})
		if err != nil {
			code, _, _, msg := classify(err)
			fmt.Fprintln(os.Stderr, "错误:", msg)
			return code
		}
		return 0
	case "app-server":
		if err := appserver.Serve(ctx, os.Stdin, os.Stdout, c); err != nil {
			return fail(err)
		}
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知命令 %q\n\n", cmd)
		fmt.Print(usage)
		return exitUsage
	}
}

// watchAndFinish 复用在 run/resume/watch 的事件流订阅、断线轮询兜底与结果输出逻辑。
func watchAndFinish(ctx context.Context, c *sdk.Client, id string, jsonOut, created bool) int {
	seen := 0
	approvalNoted := map[int64]bool{}
	handle := func(t sdk.Task) {
		if jsonOut {
			return
		}
		if len(t.Events) > seen {
			for _, ev := range t.Events[seen:] {
				line := fmt.Sprintf("  [%s] %s %s", ev.Status, ev.Name, ev.Summary)
				if ev.Output != "" && ev.Status == "error" {
					line += "\n    " + truncate(ev.Output, 300)
				}
				fmt.Println(line)
			}
			seen = len(t.Events)
		}
		if t.LiveText != "" {
			fmt.Printf("  … %s\n", truncate(strings.ReplaceAll(t.LiveText, "\n", " "), 120))
		}
		for _, ev := range t.Events {
			if ev.Status == "waiting" && ev.Approval == "" && !approvalNoted[ev.ID] {
				approvalNoted[ev.ID] = true
				fmt.Printf("  ⚠ 工具 %s 等待确认，可执行: badseed-cli approve %s %d\n", ev.Name, t.ID, ev.ID)
			}
		}
	}
	final, err := c.StreamTask(ctx, id, handle)
	if err != nil {
		// SSE 断线时退回轮询，保证任务结果不丢
		final, err = c.WaitTask(ctx, id, 2*time.Second, handle)
	}
	if err != nil {
		return fail(err)
	}
	if jsonOut {
		if code := printJSON(final); code != 0 {
			return code
		}
		if final.Status == "error" || final.Error != "" {
			return exitTaskFailed
		}
		return 0
	}
	_ = created
	fmt.Printf("\n状态: %s\n", final.Status)
	if len(final.Changes) > 0 {
		fmt.Println("改动文件:")
		for _, ch := range final.Changes {
			fmt.Printf("  %s %s\n", ch.Status, ch.Path)
		}
	}
	if final.Result != "" {
		fmt.Println("\n" + final.Result)
	}
	if final.Error != "" {
		fmt.Fprintln(os.Stderr, "任务错误:", final.Error)
		return exitTaskFailed
	}
	if final.Status == "error" || final.Status == "cancelled" {
		return exitTaskFailed
	}
	return 0
}

func runGit(ctx context.Context, c *sdk.Client, rest []string, o opts) int {
	if len(rest) == 0 {
		return fail(usageErr("用法: badseed-cli git status|diff [路径] [--staged]|log [--limit N]|remotes|push [--remote origin] [--branch 分支] --yes"))
	}
	sub := rest[0]
	rest = rest[1:]
	switch sub {
	case "status":
		var out map[string]any
		if err := c.Do(ctx, "GET", "/api/workspace/git/status", nil, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		if isRepo, _ := out["is_repo"].(bool); !isRepo {
			fmt.Println("当前工作区还不是 Git 仓库（git_ok=" + fmt.Sprint(out["git_ok"]) + "）")
			return 0
		}
		clean, _ := out["clean"].(bool)
		fmt.Printf("分支: %v  upstream: %v  ahead %v / behind %v  工作区%s\n", out["branch"], out["upstream"], out["ahead"], out["behind"], map[bool]string{true: "干净", false: "有改动"}[clean])
		if files, ok := out["files"].([]any); ok {
			for _, it := range files {
				if m, ok := it.(map[string]any); ok {
					fmt.Printf("  %-4v %v\n", m["label"], m["path"])
				}
			}
		}
		return 0
	case "diff":
		q := "/api/workspace/git/diff"
		if len(rest) > 0 {
			q += "?path=" + urlQuery(rest[0])
			if o.bools["staged"] {
				q += "&staged=1"
			}
		} else if o.bools["staged"] {
			q += "?staged=1"
		}
		var out struct {
			Diff string `json:"diff"`
		}
		if err := c.Do(ctx, "GET", q, nil, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		fmt.Print(out.Diff)
		if out.Diff != "" && !strings.HasSuffix(out.Diff, "\n") {
			fmt.Println()
		}
		return 0
	case "log":
		q := "/api/workspace/git/log"
		if o.flags["limit"] != "" {
			q += "?limit=" + urlQuery(o.flags["limit"])
		}
		var out struct {
			Log []map[string]any `json:"log"`
		}
		if err := c.Do(ctx, "GET", q, nil, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		for _, m := range out.Log {
			fmt.Printf("%v  %v  %v  %v\n", m["hash"], m["date"], m["author"], m["subject"])
		}
		return 0
	case "remotes":
		var out struct {
			Remotes []map[string]any `json:"remotes"`
		}
		if err := c.Do(ctx, "GET", "/api/workspace/git/remotes", nil, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		for _, m := range out.Remotes {
			fmt.Printf("%v  %v  [%v]\n", m["name"], m["url"], m["provider"])
		}
		return 0
	case "push":
		if !o.bools["yes"] && !o.bools["confirm"] {
			return fail(usageErr("推送会更新远程仓库，必须显式确认：请追加 --yes"))
		}
		remote := o.flags["remote"]
		if remote == "" {
			remote = "origin"
		}
		branch := o.flags["branch"]
		body := map[string]any{"remote": remote, "branch": branch, "set_upstream": true, "confirm": true}
		var out map[string]any
		if err := c.Do(ctx, "POST", "/api/workspace/git/push", body, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		fmt.Println(out["message"])
		return 0
	default:
		return fail(usageErr("未知 git 子命令 %q（可用: status|diff|log|remotes|push）", sub))
	}
}

func runWorkflow(ctx context.Context, c *sdk.Client, rest []string, o opts) int {
	if len(rest) == 0 {
		return fail(usageErr("用法: badseed-cli workflow list|run <id> [输入]|runs|show <run-id>"))
	}
	sub := rest[0]
	rest = rest[1:]
	switch sub {
	case "list", "ls":
		var out struct {
			Workflows []map[string]any `json:"workflows"`
			Runs      []map[string]any `json:"runs"`
		}
		if err := c.Do(ctx, "GET", "/api/workflows", nil, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		for _, wf := range out.Workflows {
			fmt.Printf("workflow#%v  %-24v  schedule=%v  enabled=%v\n", wf["id"], wf["name"], wf["schedule"], wf["enabled"])
		}
		if len(out.Runs) > 0 {
			fmt.Printf("最近运行: %d 条（用 workflow runs 查看）\n", len(out.Runs))
		}
		return 0
	case "run":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli workflow run <id> [输入]"))
		}
		id := rest[0]
		input := strings.TrimSpace(strings.Join(rest[1:], " "))
		if input == "" {
			input = o.flags["input"]
		}
		var out struct {
			Run       map[string]any `json:"run"`
			SessionID string         `json:"session_id"`
		}
		if err := c.Do(ctx, "POST", "/api/workflows/"+urlPath(id)+"/run", map[string]any{"input": input}, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		fmt.Printf("已触发工作流 #%s：运行 %v · 状态 %v · 会话 %s\n", id, out.Run["id"], out.Run["status"], out.SessionID)
		return 0
	case "runs", "list-runs":
		q := "/api/workflow-runs"
		if o.flags["limit"] != "" {
			q += "?limit=" + urlQuery(o.flags["limit"])
		}
		var out struct {
			Runs  []map[string]any `json:"runs"`
			Count int              `json:"count"`
		}
		if err := c.Do(ctx, "GET", q, nil, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		for _, run := range out.Runs {
			fmt.Printf("run#%v  wf#%v  %-10v  %v  %v\n", run["id"], run["workflow_id"], run["status"], run["trigger_source"], run["workflow_name"])
		}
		return 0
	case "show", "get":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli workflow show <run-id>"))
		}
		var out map[string]any
		if err := c.Do(ctx, "GET", "/api/workflow-runs/"+urlPath(rest[0]), nil, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		if run, ok := out["run"].(map[string]any); ok {
			fmt.Printf("run#%v  %-10v  输出: %v\n", run["id"], run["status"], run["output"])
			return 0
		}
		return printJSON(out)
	default:
		return fail(usageErr("未知 workflow 子命令 %q（可用: list|run|runs|show）", sub))
	}
}

type memoryItem struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	Status    string `json:"status"`
	ProjectID string `json:"project_id"`
	Source    string `json:"source"`
}

func runMemory(ctx context.Context, c *sdk.Client, rest []string, o opts) int {
	if len(rest) == 0 {
		return fail(usageErr("用法: badseed-cli memory list|search <关键词>|add <内容>|archive <id>|restore <id> [--project <id>]"))
	}
	sub := rest[0]
	rest = rest[1:]
	project := o.flags["project"]
	switch sub {
	case "list", "ls":
		path := "/api/memory"
		if project != "" {
			path += "?project_id=" + urlQuery(project)
		}
		var out struct {
			Active   []memoryItem `json:"active"`
			Archived []memoryItem `json:"archived"`
			Trash    []memoryItem `json:"trash"`
		}
		if err := c.Do(ctx, "GET", path, nil, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		if len(out.Active) == 0 {
			fmt.Println("暂无生效中的记忆")
		}
		for _, m := range out.Active {
			fmt.Printf("#%d [%s] %s\n", m.ID, m.Kind, truncate(m.Text, 140))
		}
		if len(out.Archived) > 0 {
			fmt.Printf("（已归档 %d 条，回收站 %d 条）\n", len(out.Archived), len(out.Trash))
		}
		return 0
	case "search":
		q := strings.TrimSpace(strings.Join(rest, " "))
		if q == "" {
			return fail(usageErr("用法: badseed-cli memory search <关键词>"))
		}
		path := "/api/memory/search?q=" + urlQuery(q)
		if project != "" {
			path += "&project_id=" + urlQuery(project)
		}
		var out struct {
			Items []memoryItem `json:"items"`
		}
		if err := c.Do(ctx, "GET", path, nil, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		for _, m := range out.Items {
			fmt.Printf("#%d [%s] %s\n", m.ID, m.Kind, truncate(m.Text, 140))
		}
		return 0
	case "add":
		text := strings.TrimSpace(strings.Join(rest, " "))
		if text == "" {
			text = strings.TrimSpace(o.flags["input"])
		}
		if text == "" {
			return fail(usageErr("用法: badseed-cli memory add <内容> [--project <id>]"))
		}
		body := map[string]any{"kind": "fact", "text": text, "project_id": project}
		var out struct {
			Item memoryItem `json:"item"`
		}
		if err := c.Do(ctx, "POST", "/api/memory/items", body, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		fmt.Printf("已保存记忆 #%d\n", out.Item.ID)
		return 0
	case "archive":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli memory archive <id>"))
		}
		if err := c.Do(ctx, "POST", "/api/memory/items/"+urlPath(rest[0])+"/archive", map[string]any{}, nil); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(map[string]any{"ok": true, "id": rest[0]})
		}
		fmt.Printf("已归档记忆 #%s\n", rest[0])
		return 0
	case "restore":
		if len(rest) == 0 {
			return fail(usageErr("用法: badseed-cli memory restore <id>"))
		}
		var out map[string]any
		if err := c.Do(ctx, "POST", "/api/memory/items/"+urlPath(rest[0])+"/restore", map[string]any{}, &out); err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(out)
		}
		fmt.Printf("已恢复记忆 #%s\n", rest[0])
		return 0
	default:
		return fail(usageErr("未知 memory 子命令 %q（可用: list|search|add|archive|restore）", sub))
	}
}

func runModels(ctx context.Context, c *sdk.Client, rest []string, o opts) int {
	sub := "list"
	if len(rest) > 0 {
		sub = rest[0]
	}
	if sub != "list" && sub != "mine" {
		return fail(usageErr("用法: badseed-cli models [list|mine]"))
	}
	var out struct {
		Models []map[string]any `json:"models"`
		Auto   any              `json:"auto"`
	}
	if err := c.Do(ctx, "GET", "/api/models", nil, &out); err != nil {
		return fail(err)
	}
	if o.jsonOut {
		if sub == "mine" {
			mine := make([]map[string]any, 0)
			for _, m := range out.Models {
				if b, _ := m["mine"].(bool); b {
					mine = append(mine, m)
				}
			}
			return printJSON(map[string]any{"models": mine})
		}
		return printJSON(out)
	}
	for _, m := range out.Models {
		if sub == "mine" {
			if b, _ := m["mine"].(bool); !b {
				continue
			}
		}
		tag := ""
		if b, _ := m["mine"].(bool); b {
			tag = " [自有]"
		}
		fmt.Printf("%-28v  %-20v  available=%v%s\n", m["id"], m["name"], m["available"], tag)
	}
	return 0
}

func completionScript(shell string) (string, bool) {
	cmds := "health me sessions tasks run watch task resume cancel approve workspace files cat write rm upload versions restore git workflow memory models completion acp app-server version"
	switch shell {
	case "bash":
		return `# bash completion for badseed-cli
_badseed_cli_completions() {
  local cur="${COMP_WORDS[COMP_CWORD]}"
  local cmds="` + cmds + `"
  local sub=""
  if [[ ${COMP_CWORD} -eq 1 ]]; then
    COMPREPLY=( $(compgen -W "${cmds}" -- "${cur}") )
    return 0
  fi
  case "${COMP_WORDS[1]}" in
    workspace) sub="list cat write rm upload" ;;
    git) sub="status diff log remotes push" ;;
    workflow) sub="list run runs show" ;;
    memory) sub="list search add archive restore" ;;
    models) sub="list mine" ;;
    completion) sub="bash zsh fish" ;;
    run|watch|resume|approve|cancel|task|acp) COMPREPLY=( $(compgen -W "--json --no-wait --model --mode --session --project --reasoning --goal --offline --url --token" -- "${cur}") ); return 0 ;;
  esac
  COMPREPLY=( $(compgen -W "${sub}" -- "${cur}") )
}
complete -F _badseed_cli_completions badseed-cli
`, true
	case "zsh":
		return `#compdef badseed-cli
_badseed_cli() {
  local -a cmds
  cmds=(` + cmds + `)
  if (( CURRENT == 2 )); then
    _describe 'command' cmds
    return
  fi
  case $words[2] in
    workspace) _values 'subcommand' list cat write rm upload ;;
    git) _values 'subcommand' status diff log remotes push ;;
    workflow) _values 'subcommand' list run runs show ;;
    memory) _values 'subcommand' list search add archive restore ;;
    models) _values 'subcommand' list mine ;;
    completion) _values 'shell' bash zsh fish ;;
  esac
}
_badseed_cli "$@"
`, true
	case "fish":
		return `# fish completion for badseed-cli
complete -c badseed-cli -f -n '__fish_use_subcommand' -a "` + cmds + `"
complete -c badseed-cli -f -n '__fish_seen_subcommand_from workspace' -a 'list cat write rm upload'
complete -c badseed-cli -f -n '__fish_seen_subcommand_from git' -a 'status diff log remotes push'
complete -c badseed-cli -f -n '__fish_seen_subcommand_from workflow' -a 'list run runs show'
complete -c badseed-cli -f -n '__fish_seen_subcommand_from memory' -a 'list search add archive restore'
complete -c badseed-cli -f -n '__fish_seen_subcommand_from models' -a 'list mine'
complete -c badseed-cli -f -n '__fish_seen_subcommand_from completion' -a 'bash zsh fish'
`, true
	default:
		return "", false
	}
}

func printJSON(v any) int {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		cliJSON = false
		return fail(err)
	}
	return 0
}

func truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func urlQuery(s string) string { return url.QueryEscape(s) }

func urlPath(s string) string { return url.PathEscape(s) }
