package api

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"badseed.local/internal/remote"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func (a *API) projectForAgentRoot(u store.User, root string) (store.Project, error) {
	if u.ID == 0 {
		return store.Project{}, errors.New("当前工作区没有登录用户的项目上下文")
	}
	mainRoot := workspace.Root(a.cfg.DataDir, u.ID)
	cleanRoot := filepath.Clean(root)
	ps, err := a.st.ListProjects(u.ID)
	if err != nil {
		return store.Project{}, err
	}
	for _, p := range ps {
		if filepath.Clean(projectDirRoot(mainRoot, p.Dir)) == cleanRoot {
			return p, nil
		}
	}
	return store.Project{}, errors.New("当前工作区未关联独立项目，无法确定远程工作区绑定；请在工作区选择或创建项目后再试")
}

func formatSyncResult(res remote.SyncResult) string {
	var b strings.Builder
	verb := "写入"
	if res.DryRun {
		verb = "计划写入"
	}
	if res.Direction == "pull" {
		fmt.Fprintf(&b, "拉取%s %d 个文件（跳过 %d 个，冲突 %d 个，共 %d 字节）", verb, res.Changed, res.Skipped, len(res.Conflicts), res.Bytes)
	} else {
		fmt.Fprintf(&b, "推送%s %d 个文件（跳过 %d 个，冲突 %d 个，共 %d 字节）", verb, res.Changed, res.Skipped, len(res.Conflicts), res.Bytes)
	}
	if len(res.Files) > 0 {
		b.WriteString("\n文件：\n")
		for i, f := range res.Files {
			if i >= 50 {
				fmt.Fprintf(&b, "…（另有 %d 个）\n", len(res.Files)-50)
				break
			}
			b.WriteString("- " + f + "\n")
		}
	}
	if len(res.Conflicts) > 0 {
		b.WriteString("冲突（未覆盖，请拉取/推送前先核对，force=true 可强制覆盖）：\n")
		for i, c := range res.Conflicts {
			if i >= 30 {
				fmt.Fprintf(&b, "…（另有 %d 个）\n", len(res.Conflicts)-30)
				break
			}
			fmt.Fprintf(&b, "- %s：%s\n", c.Path, c.Reason)
		}
	}
	if res.DryRun {
		b.WriteString("这是演练结果，未修改目标文件；确认后请以 dry_run=false 再调用一次。")
	}
	return strings.TrimSpace(b.String())
}

// execRemoteAgentTool 处理智能体 remote 工具：围绕项目绑定的 SSH 工作区做读写、命令执行与同步。
func (a *API) execRemoteAgentTool(ctx context.Context, u store.User, root string, args map[string]any) agentToolOutcome {
	action := strings.ToLower(strings.TrimSpace(argStr(args, "action")))
	if action == "" {
		action = "status"
	}
	p, err := a.projectForAgentRoot(u, root)
	if err != nil {
		return agentToolOutcome{Summary: "远程工作区", Output: err.Error(), IsError: true}
	}
	if p.RemoteConnectionID == "" || p.RemoteRoot == "" {
		return agentToolOutcome{Summary: "远程工作区", Output: "当前项目还没有绑定远程连接与远程根目录；请先在「工具 → 远程工作区」完成绑定", IsError: true}
	}
	conn, err := a.st.GetRemoteConnection(u.ID, p.RemoteConnectionID)
	if err != nil {
		return agentToolOutcome{Summary: "远程工作区", Output: "项目绑定的远程连接不存在", IsError: true}
	}
	if action == "status" {
		syncAt := "尚未同步"
		if p.RemoteSyncAt > 0 {
			syncAt = time.Unix(p.RemoteSyncAt, 0).Format("2006-01-02 15:04:05")
		}
		out := fmt.Sprintf("项目：%s\n远程连接：%s（%s@%s:%d，%s）\n远程根目录：%s\n最近同步：%s\n本地镜像目录：项目独立工作区（同步清单 .badseed/remote-manifest.json）",
			p.Name, conn.Name, conn.Username, conn.Host, conn.Port, conn.AuthType, p.RemoteRoot, syncAt)
		return agentToolOutcome{Summary: "远程工作区状态", Output: out}
	}
	client, derr := a.remoteDial(ctx, conn)
	if derr != nil {
		return agentToolOutcome{Summary: "连接远程工作区", Output: "连接失败：" + derr.Error(), IsError: true}
	}
	defer client.Close()
	switch action {
	case "list":
		entries, cleanRel, truncated, err := client.ListDir(p.RemoteRoot, argStr(args, "path"))
		if err != nil {
			return agentToolOutcome{Summary: "列出远程目录", Output: err.Error(), IsError: true}
		}
		var b strings.Builder
		for _, e := range entries {
			name := e.Name
			if e.IsDir {
				name += "/"
			} else {
				name += fmt.Sprintf(" (%d bytes)", e.Size)
			}
			b.WriteString(name + "\n")
		}
		if len(entries) == 0 {
			b.WriteString("（空目录）")
		}
		if truncated {
			b.WriteString("\n…（条目过多已截断，仅显示前 500 项）")
		}
		label := "列出远程目录"
		if cleanRel != "" {
			label += " " + cleanRel
		}
		return agentToolOutcome{Summary: label, Output: strings.TrimRight(b.String(), "\n")}
	case "read":
		pathArg := strings.TrimSpace(argStr(args, "path"))
		if pathArg == "" {
			return agentToolOutcome{Summary: "读取远程文件", Output: "缺少 path", IsError: true}
		}
		data, cleanRel, err := client.ReadFile(p.RemoteRoot, pathArg, remote.MaxReadBytes)
		if err != nil {
			if errors.Is(err, remote.ErrTooLarge) {
				return agentToolOutcome{Summary: "读取远程文件 " + pathArg, Output: "远程文件超过 1MB；请先 pull 同步到本地工作区再读取", IsError: true}
			}
			return agentToolOutcome{Summary: "读取远程文件 " + pathArg, Output: err.Error(), IsError: true}
		}
		if !isMostlyText(data) {
			return agentToolOutcome{Summary: "读取远程文件 " + pathArg, Output: "远程文件是二进制内容，无法按文本读取；请先 pull 同步到本地工作区", IsError: true}
		}
		txt := string(data)
		if len(txt) > 30000 {
			txt = workspace.ClipUTF8(txt, 30000) + "\n…（内容已截断）"
		}
		return agentToolOutcome{Summary: "读取远程文件 " + cleanRel, Output: txt}
	case "write":
		pathArg := strings.TrimSpace(argStr(args, "path"))
		if pathArg == "" {
			return agentToolOutcome{Summary: "写入远程文件", Output: "缺少 path", IsError: true}
		}
		content := argRawStr(args, "content")
		if len(content) > remote.MaxWriteBytes {
			return agentToolOutcome{Summary: "写入远程文件 " + pathArg, Output: "内容超过 2MB，超过远程在线写入上限", IsError: true}
		}
		cleanRel, err := client.WriteFile(p.RemoteRoot, pathArg, []byte(content))
		if err != nil {
			return agentToolOutcome{Summary: "写入远程文件 " + pathArg, Output: err.Error(), IsError: true}
		}
		a.audit(u, "remote.agent_write", p.ID+":"+cleanRel, fmt.Sprintf("bytes=%d", len(content)))
		return agentToolOutcome{Summary: "写入远程文件 " + cleanRel, Output: fmt.Sprintf("已写入远程 %s，%d 字节", cleanRel, len(content))}
	case "exec":
		command := strings.TrimSpace(argStr(args, "command"))
		if command == "" {
			return agentToolOutcome{Summary: "执行远程命令", Output: "缺少 command", IsError: true}
		}
		secs := argInt(args, "timeout_seconds")
		if secs <= 0 {
			secs = 30
		}
		if secs > 60 {
			secs = 60
		}
		res, err := client.Exec(ctx, p.RemoteRoot, command, time.Duration(secs)*time.Second)
		if err != nil {
			return agentToolOutcome{Summary: "执行远程命令", Output: "远程命令执行失败：" + err.Error(), IsError: true}
		}
		a.audit(u, "remote.agent_exec", p.ID, fmt.Sprintf("exit=%d timed_out=%v duration_ms=%d", res.ExitCode, res.TimedOut, res.DurationMS))
		var b strings.Builder
		fmt.Fprintf(&b, "退出码：%d", res.ExitCode)
		if res.TimedOut {
			b.WriteString("（超时）")
		}
		if res.Truncated {
			b.WriteString("（输出已截断）")
		}
		if strings.TrimSpace(res.Stdout) != "" {
			b.WriteString("\nstdout：\n" + res.Stdout)
		}
		if strings.TrimSpace(res.Stderr) != "" {
			b.WriteString("\nstderr：\n" + res.Stderr)
		}
		if strings.TrimSpace(res.Stdout) == "" && strings.TrimSpace(res.Stderr) == "" {
			b.WriteString("\n（无输出）")
		}
		return agentToolOutcome{Summary: "远程命令 " + truncRunes(strings.ReplaceAll(command, "\n", " "), 40), Output: strings.TrimSpace(b.String()), IsError: res.ExitCode != 0 || res.TimedOut}
	case "pull":
		res, err := client.SyncPull(ctx, p.RemoteRoot, root, p.RemoteConnectionID, argBool(args, "dry_run"), argBool(args, "force"))
		if err != nil {
			return agentToolOutcome{Summary: "拉取远程文件", Output: err.Error(), IsError: true}
		}
		if !res.DryRun {
			_ = a.st.SetProjectRemoteSyncAt(u.ID, p.ID, time.Now().Unix())
			a.audit(u, "remote.agent_pull", p.ID, fmt.Sprintf("changed=%d skipped=%d conflicts=%d", res.Changed, res.Skipped, len(res.Conflicts)))
		}
		return agentToolOutcome{Summary: fmt.Sprintf("拉取远程文件（%d）", res.Changed), Output: formatSyncResult(res)}
	case "push":
		dryRun := true
		if v, ok := args["dry_run"].(bool); ok {
			dryRun = v
		}
		res, err := client.SyncPush(ctx, p.RemoteRoot, root, p.RemoteConnectionID, dryRun, argBool(args, "force"))
		if err != nil {
			return agentToolOutcome{Summary: "推送本地文件", Output: err.Error(), IsError: true}
		}
		if !res.DryRun {
			_ = a.st.SetProjectRemoteSyncAt(u.ID, p.ID, time.Now().Unix())
			a.audit(u, "remote.agent_push", p.ID, fmt.Sprintf("changed=%d skipped=%d conflicts=%d", res.Changed, res.Skipped, len(res.Conflicts)))
		}
		return agentToolOutcome{Summary: fmt.Sprintf("推送本地文件（%d）", res.Changed), Output: formatSyncResult(res)}
	default:
		return agentToolOutcome{Summary: "远程工作区", Output: "未知 action：" + action + "（可用 status / list / read / write / exec / pull / push）", IsError: true}
	}
}

// isMostlyText 粗略判定是否为可展示文本：拒绝 NUL 与控制字符比例过高的内容。
func isMostlyText(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	bad := 0
	for _, b := range data {
		if b == 0 {
			return false
		}
		if b < 7 || (b > 13 && b < 32) {
			bad++
		}
	}
	return bad*20 < len(data)
}
