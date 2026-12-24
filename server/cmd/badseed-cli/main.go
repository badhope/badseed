// badseed-cli 是 Badseed 的轻量命令行客户端：无头运行智能体任务、查看会话/任务/文件与版本。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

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
  run "<任务描述>" [--model <id>] [--mode auto|confirm|plan] [--session <id>] [--callback-url <url>] [--no-wait]
                                    创建并等待任务完成，SSE 实时显示工具步骤与结果
  watch <id>                        SSE 实时订阅任务直到结束
  task <id>                         查看任务详情与事件
  cancel <id>                       取消运行中的任务
  approve <task-id> <event-id> [deny] 批准（或拒绝）等待确认的工具调用
  files                             列出工作区文件
  cat <路径>                        读取工作区文件内容
  write <路径> [内容]               写入工作区文件（不写内容则从标准输入读取）
  rm <路径>                         删除工作区文件
  upload <本地文件> [工作区路径]    上传文件到工作区（以 / 结尾表示目录）
  versions <task-id>                查看任务逐编辑版本历史
  restore <task-id> <版本号>        恢复工作区到某个版本（0 为任务开始前）
  version                           打印 CLI 版本

示例:
  BADSEED_TOKEN=bsk_xxx badseed-cli run "检查项目并写一份 README" --mode plan
  badseed-cli run "修复测试失败" --mode confirm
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

func parse(args []string) opts {
	o := opts{url: os.Getenv("BADSEED_URL"), token: os.Getenv("BADSEED_TOKEN"), flags: map[string]string{}, bools: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--json":
			o.jsonOut = true
		case "--no-wait":
			o.bools["no-wait"] = true
		case "--url", "--token", "--model", "--mode", "--session", "--limit", "--callback-url":
			if i+1 < len(args) {
				o.flags[strings.TrimPrefix(a, "--")] = args[i+1]
				i++
			}
		default:
			o.args = append(o.args, a)
		}
	}
	if o.flags["url"] != "" {
		o.url = o.flags["url"]
	}
	if o.flags["token"] != "" {
		o.token = o.flags["token"]
	}
	return o
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "错误:", err)
	return 1
}

func run(raw []string) int {
	o := parse(raw)
	if len(o.args) == 0 || o.args[0] == "-h" || o.args[0] == "--help" || o.args[0] == "help" {
		fmt.Print(usage)
		return 0
	}
	if o.args[0] == "version" {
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
		if msg == "" {
			return fail(fmt.Errorf("用法: badseed-cli run \"任务描述\" [--model id] [--mode auto|confirm|plan]"))
		}
		mode := o.flags["mode"]
		if mode == "" {
			mode = "auto"
		}
		res, err := c.CreateTask(ctx, sdk.CreateTaskInput{SessionID: o.flags["session"], Message: msg, Model: o.flags["model"], PermissionMode: mode, CallbackURL: o.flags["callback-url"]})
		if err != nil {
			return fail(err)
		}
		if o.jsonOut {
			return printJSON(res)
		}
		fmt.Printf("任务 %s 已创建（会话 %s，模式 %s）\n", res.Task.ID, res.SessionID, mode)
		if res.CallbackSecret != "" {
			fmt.Printf("完成回调已设置（签名密钥只在创建时显示）：%s\n", res.CallbackSecret)
		}
		if o.bools["no-wait"] {
			return 0
		}
		seen := 0
		handle := func(t sdk.Task) {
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
				if ev.Status == "waiting" && ev.Approval == "" {
					fmt.Printf("  ⚠ 工具 %s 等待确认，可执行: badseed-cli approve %s %d\n", ev.Name, t.ID, ev.ID)
				}
			}
		}
		final, err := c.StreamTask(ctx, res.Task.ID, handle)
		if err != nil {
			// SSE 断线时退回轮询，保证任务结果不丢
			final, err = c.WaitTask(ctx, res.Task.ID, 2*time.Second, handle)
		}
		if err != nil {
			return fail(err)
		}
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
			return 1
		}
		return 0
	case "watch":
		if len(rest) == 0 {
			return fail(fmt.Errorf("用法: badseed-cli watch <id>"))
		}
		seen := 0
		final, err := c.StreamTask(ctx, rest[0], func(t sdk.Task) {
			if len(t.Events) > seen {
				for _, ev := range t.Events[seen:] {
					fmt.Printf("  [%s] %s %s\n", ev.Status, ev.Name, ev.Summary)
				}
				seen = len(t.Events)
			}
			if t.LiveText != "" {
				fmt.Printf("  … %s\n", truncate(strings.ReplaceAll(t.LiveText, "\n", " "), 120))
			}
			for _, ev := range t.Events {
				if ev.Status == "waiting" && ev.Approval == "" {
					fmt.Printf("  ⚠ 工具 %s 等待确认，可执行: badseed-cli approve %s %d\n", ev.Name, t.ID, ev.ID)
				}
			}
		})
		if err != nil {
			return fail(err)
		}
		fmt.Printf("\n状态: %s\n", final.Status)
		if final.Result != "" {
			fmt.Println(final.Result)
		}
		if final.Error != "" {
			fmt.Fprintln(os.Stderr, "任务错误:", final.Error)
			return 1
		}
		return 0
	case "write":
		if len(rest) == 0 {
			return fail(fmt.Errorf("用法: badseed-cli write <路径> [内容]（不写内容时从标准输入读取）"))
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
		fmt.Printf("已写入 %s（%d 字节）\n", rest[0], len(data))
		return 0
	case "rm":
		if len(rest) == 0 {
			return fail(fmt.Errorf("用法: badseed-cli rm <路径>"))
		}
		if err := c.DeleteFile(ctx, rest[0]); err != nil {
			return fail(err)
		}
		fmt.Printf("已删除 %s\n", rest[0])
		return 0
	case "upload":
		if len(rest) == 0 {
			return fail(fmt.Errorf("用法: badseed-cli upload <本地文件> [工作区路径]"))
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
		fmt.Printf("已上传 %s（%d 字节）\n", shown, len(data))
		return 0
	case "task":
		if len(rest) == 0 {
			return fail(fmt.Errorf("用法: badseed-cli task <id>"))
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
		return 0
	case "cancel":
		if len(rest) == 0 {
			return fail(fmt.Errorf("用法: badseed-cli cancel <id>"))
		}
		if err := c.CancelTask(ctx, rest[0]); err != nil {
			return fail(err)
		}
		fmt.Println("已请求取消")
		return 0
	case "approve":
		if len(rest) < 2 {
			return fail(fmt.Errorf("用法: badseed-cli approve <task-id> <event-id> [deny]"))
		}
		eid, err := strconv.ParseInt(rest[1], 10, 64)
		if err != nil {
			return fail(fmt.Errorf("事件 ID 必须是数字"))
		}
		allow := len(rest) < 3 || rest[2] != "deny"
		if err := c.Approve(ctx, rest[0], eid, allow); err != nil {
			return fail(err)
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
			return fail(fmt.Errorf("用法: badseed-cli cat <路径>"))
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
			return fail(fmt.Errorf("用法: badseed-cli versions <task-id>"))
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
			return fail(fmt.Errorf("用法: badseed-cli restore <task-id> <版本号>"))
		}
		seq, err := strconv.Atoi(rest[1])
		if err != nil {
			return fail(fmt.Errorf("版本号必须是数字"))
		}
		if err := c.RestoreVersion(ctx, rest[0], seq); err != nil {
			return fail(err)
		}
		fmt.Printf("已恢复到版本 %d\n", seq)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知命令 %q\n\n", cmd)
		fmt.Print(usage)
		return 2
	}
}

func printJSON(v any) int {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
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
