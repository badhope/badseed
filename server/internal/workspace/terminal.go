package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// TerminalInfo 描述一个后台长任务（开发服务器、watch、构建等）。
type TerminalInfo struct {
	ID          string `json:"id"`
	Command     string `json:"command"`
	PGID        int    `json:"pgid"`
	Running     bool   `json:"running"`
	Interactive bool   `json:"interactive"`
	PTY         bool   `json:"pty,omitempty"`
	Cols        int    `json:"cols,omitempty"`
	Rows        int    `json:"rows,omitempty"`
	ExitCode    int    `json:"exit_code"`
	StartedAt   int64  `json:"started_at"`
	LogSize     int64  `json:"log_size"`
	PreviewPort int    `json:"preview_port,omitempty"`
	Network     string `json:"network,omitempty"`
	LimitReason string `json:"limit_reason,omitempty"`
	Log         string `json:"-"`
}

type terminalProc struct {
	info        TerminalInfo
	logPath     string
	stdin       io.WriteCloser
	pty         *ptySession
	run         *sandboxRun
	stopDisk    func()
	limitReason string
	mu          sync.Mutex
}

var terminalStore = struct {
	sync.Mutex
	byRoot map[string]*terminalRoot
}{byRoot: map[string]*terminalRoot{}}

type terminalRoot struct {
	mu   sync.Mutex
	seq  int
	list map[string]*terminalProc
}

func terminalDir(root string) string { return filepath.Join(root, ".badseed", "terminals") }

// ensureTerminalCapacityLocked 在达到上限时先回收最旧的已结束任务（并删除其日志），
// 只有 8 个都在运行时才拒绝新任务；调用方需持有 tr.mu。
func ensureTerminalCapacityLocked(tr *terminalRoot) error {
	for len(tr.list) >= 8 {
		var oldestID string
		var oldest *terminalProc
		var oldestAt int64
		for id, tp := range tr.list {
			tp.mu.Lock()
			running, started := tp.info.Running, tp.info.StartedAt
			tp.mu.Unlock()
			if running {
				continue
			}
			if oldest == nil || started < oldestAt || (started == oldestAt && id < oldestID) {
				oldest, oldestID, oldestAt = tp, id, started
			}
		}
		if oldest == nil {
			return errors.New("后台任务与终端最多同时运行 8 个，请先停止不再使用的任务")
		}
		delete(tr.list, oldestID)
		_ = os.Remove(oldest.logPath)
	}
	return nil
}

func terminalFor(root string) *terminalRoot {
	terminalStore.Lock()
	defer terminalStore.Unlock()
	tr := terminalStore.byRoot[root]
	if tr == nil {
		tr = &terminalRoot{list: map[string]*terminalProc{}}
		terminalStore.byRoot[root] = tr
	}
	return tr
}

// TerminalStart 在后台启动一个长任务，输出写到 .badseed/terminals/<id>.log；进程组可单独终止。
func TerminalStart(root, command string) (TerminalInfo, error) {
	return TerminalStartOpts(root, command, false)
}

// TerminalStartOpts 启动后台任务；interactive=true 时保留标准输入管道，可用 TerminalInput 逐行输入（适合 shell、REPL）。
func TerminalStartOpts(root, command string, interactive bool) (TerminalInfo, error) {
	return TerminalStartOptsCtx(context.Background(), root, command, interactive)
}

// TerminalStartOptsCtx 与 TerminalStartOpts 相同，额外继承任务上下文（例如任务级断网开关）。
func TerminalStartOptsCtx(ctx context.Context, root, command string, interactive bool) (TerminalInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	command = strings.TrimSpace(command)
	if command == "" && interactive {
		command = "bash"
	}
	if command == "" {
		return TerminalInfo{}, errors.New("命令为空")
	}
	if BlockedCommand(command) {
		return TerminalInfo{}, errors.New("已拦截明显破坏宿主机的危险命令")
	}
	tr := terminalFor(root)
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if err := ensureTerminalCapacityLocked(tr); err != nil {
		return TerminalInfo{}, err
	}
	if err := os.MkdirAll(terminalDir(root), 0o755); err != nil {
		return TerminalInfo{}, err
	}
	tr.seq++
	id := fmt.Sprintf("t%d", tr.seq)
	// 防止服务重启后 seq 与已有日志重名
	for {
		if _, err := os.Stat(filepath.Join(terminalDir(root), id+".log")); err != nil {
			break
		}
		tr.seq++
		id = fmt.Sprintf("t%d", tr.seq)
	}
	policy, err := EffectiveSandboxPolicy(ctx, root)
	if err != nil {
		return TerminalInfo{}, fmt.Errorf("读取工作区沙箱策略失败：%w", err)
	}
	extraEnv := []string{
		"BADSEED_TERMINAL=" + id,
		"BADSEED_SANDBOXED=" + sandboxedBool(SandboxAvailable() && !(strings.EqualFold(strings.TrimSpace(os.Getenv("BS_SANDBOX")), "off") && SandboxStrict())),
	}
	run, err := prepareSandboxRunWithPolicy(ctx, root, "/bin/bash", []string{"-c", command}, extraEnv, true, true, policy)
	if err != nil {
		return TerminalInfo{}, err
	}
	startUsed := int64(0)
	if policy.DiskQuotaMB > 0 {
		startUsed, _ = WorkspaceUsageBytes(root)
	}
	logPath := filepath.Join(terminalDir(root), id+".log")
	f, err := os.Create(logPath)
	if err != nil {
		run.Kill()
		return TerminalInfo{}, err
	}
	cmd := run.cmd
	cmd.Dir = root
	cmd.Stdout = f
	cmd.Stderr = f
	var stdin io.WriteCloser
	if interactive {
		stdin, err = cmd.StdinPipe()
		if err != nil {
			_ = f.Close()
			_ = os.Remove(logPath)
			run.Kill()
			return TerminalInfo{}, errors.New("创建交互输入管道失败")
		}
	} else {
		cmd.Stdin = nil
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := run.Start(); err != nil {
		_ = f.Close()
		_ = os.Remove(logPath)
		if stdin != nil {
			_ = stdin.Close()
		}
		run.Kill()
		return TerminalInfo{}, err
	}
	info := TerminalInfo{ID: id, Command: command, PGID: cmd.Process.Pid, Running: true, Interactive: interactive, StartedAt: time.Now().Unix(), Network: policy.Network, Log: logPath}
	tp := &terminalProc{info: info, logPath: logPath, stdin: stdin, run: run}
	if policy.DiskQuotaMB > 0 {
		limit := int64(policy.DiskQuotaMB) << 20
		threshold := limit
		if startUsed > threshold {
			threshold = startUsed
		}
		monitorCtx, monitorCancel := context.WithCancel(context.Background())
		monitor := startDiskMonitor(monitorCtx, root, policy, threshold, func(used, lim int64) {
			msg := DiskQuotaExceededMessage(used, lim)
			tp.mu.Lock()
			tp.limitReason = msg
			tp.mu.Unlock()
			if cmd.Process != nil {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			run.Kill()
		})
		var once sync.Once
		tp.stopDisk = func() {
			once.Do(func() {
				monitor()
				monitorCancel()
			})
		}
	}
	tr.list[id] = tp
	go func() {
		waitErr := cmd.Wait()
		if tp.stopDisk != nil {
			tp.stopDisk()
		}
		_ = f.Close()
		report := run.Finish()
		var reasons []string
		tp.mu.Lock()
		if tp.limitReason != "" {
			reasons = append(reasons, tp.limitReason)
		}
		tp.mu.Unlock()
		if report.Reason != "" {
			reasons = append(reasons, report.Reason)
		}
		if policy.DiskQuotaMB > 0 {
			limit := int64(policy.DiskQuotaMB) << 20
			if used, err := WorkspaceUsageBytes(root); err == nil && used > limit && used > startUsed {
				reasons = append(reasons, DiskQuotaExceededMessage(used, limit))
			}
		}
		reason := strings.Join(dedupeStrings(reasons), "；")
		tp.mu.Lock()
		tp.info.Running = false
		if tp.stdin != nil {
			_ = tp.stdin.Close()
		}
		if cmd.ProcessState != nil {
			tp.info.ExitCode = NormalizedExitCode(cmd.ProcessState)
		} else if waitErr != nil {
			tp.info.ExitCode = 1
		}
		if reason != "" {
			tp.info.LimitReason = reason
			if tp.info.ExitCode == 0 {
				tp.info.ExitCode = 137
			}
		}
		tp.mu.Unlock()
		if reason != "" {
			if lf, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
				_, _ = fmt.Fprintf(lf, "\n[限制原因] %s\n", reason)
				_ = lf.Close()
			}
		}
	}()
	return tp.snapshot(), nil
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func sandboxedBool(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func (tp *terminalProc) snapshot() TerminalInfo {
	tp.mu.Lock()
	info := tp.info
	tp.mu.Unlock()
	if st, err := os.Stat(tp.logPath); err == nil {
		info.LogSize = st.Size()
	}
	if info.Network == SandboxNetworkOffline || info.Network == SandboxNetworkProxy {
		info.PreviewPort = 0
	} else {
		info.PreviewPort = detectTerminalPreviewPort(info.Command, tp.logPath)
	}
	return info
}

var (
	terminalLocalURLRe = regexp.MustCompile(`(?i)https?://(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\]):(\d{2,5})\b`)
	terminalPortFlagRe = regexp.MustCompile(`(?i)(?:--port(?:=|\s+)|\bPORT=)(\d{2,5})\b|http\.server\b[^\n]*?\s(\d{2,5})\b`)
)

// detectTerminalPreviewPort 从本工作区终端自己的输出和命令里识别本地预览端口；
// 只接受 1024-65535 且当前确实在 127.0.0.1 监听的端口，避免把任意内网服务暴露给预览代理。
func detectTerminalPreviewPort(command, logPath string) int {
	addCandidate := func(raw string) int {
		p, err := strconv.Atoi(raw)
		if err != nil || p < 1024 || p > 65535 {
			return 0
		}
		return p
	}
	probe := func(text string) int {
		last := 0
		for _, m := range terminalLocalURLRe.FindAllStringSubmatch(text, -1) {
			if p := addCandidate(m[1]); p > 0 {
				last = p
			}
		}
		if last > 0 {
			return last
		}
		for _, m := range terminalPortFlagRe.FindAllStringSubmatch(text, -1) {
			for i := 1; i < len(m); i++ {
				if p := addCandidate(m[i]); p > 0 {
					last = p
				}
			}
		}
		return last
	}
	if f, err := os.Open(logPath); err == nil {
		if st, e := f.Stat(); e == nil {
			start := st.Size() - 32768
			if start < 0 {
				start = 0
			}
			buf := make([]byte, st.Size()-start)
			if _, e := f.ReadAt(buf, start); e == nil || e == io.EOF {
				if p := probe(string(buf)); p > 0 {
					_ = f.Close()
					if localPortListening(p) {
						return p
					}
					return 0
				}
			}
		}
		_ = f.Close()
	}
	if p := probe(command); p > 0 && localPortListening(p) {
		return p
	}
	return 0
}

func localPortListening(port int) bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 150*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// TerminalInput 向交互模式的后台任务标准输入写入一行（没有换行会自动补上）。
func TerminalInput(root, id, text string) (TerminalInfo, error) {
	tr := terminalFor(root)
	tr.mu.Lock()
	tp := tr.list[id]
	tr.mu.Unlock()
	if tp == nil {
		return TerminalInfo{}, errors.New("后台任务不存在，可用 action=list 查看现有任务")
	}
	tp.mu.Lock()
	stdin := tp.stdin
	sess := tp.pty
	running := tp.info.Running
	interactive := tp.info.Interactive
	info := tp.info
	tp.mu.Unlock()
	if len([]rune(text)) > 2000 {
		text = string([]rune(text)[:2000])
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if sess != nil {
		if !running {
			return info, errors.New("任务已经结束，不能再输入")
		}
		if err := sess.write([]byte(text)); err != nil {
			return info, errors.New("写入终端失败：" + err.Error())
		}
		return tp.snapshot(), nil
	}
	if !interactive || stdin == nil {
		return TerminalInfo{}, errors.New("这个后台任务不是交互模式；请用「打开终端」启动交互式 PTY，或带 interactive 启动")
	}
	if !running {
		return TerminalInfo{}, errors.New("任务已经结束，不能再输入")
	}
	if _, err := io.WriteString(stdin, text); err != nil {
		return info, errors.New("写入交互输入失败：" + err.Error())
	}
	return tp.snapshot(), nil
}

// TerminalAllowsPreviewPort 判断该工作区的终端是否检测到并允许预览这个本地端口。
func TerminalAllowsPreviewPort(root string, port int) bool {
	if port < 1024 || port > 65535 {
		return false
	}
	for _, info := range TerminalList(root) {
		if info.PreviewPort == port {
			return true
		}
	}
	return false
}

// TerminalOutput 读取日志；offset<0 时返回末尾最多 16KB，否则从 offset 字节开始读并返回 next_offset。
func TerminalOutput(root, id string, offset int64) (TerminalInfo, string, int64, error) {
	tr := terminalFor(root)
	tr.mu.Lock()
	tp := tr.list[id]
	tr.mu.Unlock()
	if tp == nil {
		return TerminalInfo{}, "", offset, errors.New("后台任务不存在，可用 action=list 查看现有任务")
	}
	info := tp.snapshot()
	f, err := os.Open(tp.logPath)
	if err != nil {
		return info, "", offset, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return info, "", offset, err
	}
	size := st.Size()
	const cap = 16 << 10
	if offset < 0 {
		start := size - cap
		if start < 0 {
			start = 0
		}
		offset = start
	}
	if offset > size {
		offset = size
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return info, "", offset, err
	}
	buf := make([]byte, cap)
	n, _ := f.Read(buf)
	buf = buf[:n]
	next := offset + int64(n)
	// 从中间读时尽量从完整行开始，避免把中文/UTF-8 截断得七零八落
	if offset > 0 && n == cap {
		if idx := strings.IndexByte(string(buf), '\n'); idx >= 0 && idx < 2048 {
			buf = buf[idx+1:]
		}
	}
	return info, string(buf), next, nil
}

// TerminalStop 终止整个后台进程组。
func TerminalStop(root, id string) (TerminalInfo, error) {
	tr := terminalFor(root)
	tr.mu.Lock()
	tp := tr.list[id]
	tr.mu.Unlock()
	if tp == nil {
		return TerminalInfo{}, errors.New("后台任务不存在")
	}
	tp.mu.Lock()
	pgid, running, sess, run := tp.info.PGID, tp.info.Running, tp.pty, tp.run
	tp.mu.Unlock()
	if sess != nil {
		sess.terminate()
		return tp.snapshot(), nil
	}
	if running && pgid > 0 {
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		go func() {
			time.Sleep(800 * time.Millisecond)
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			if run != nil {
				run.Kill()
			}
		}()
	}
	time.Sleep(120 * time.Millisecond)
	return tp.snapshot(), nil
}

// TerminalList 列出该工作区的后台任务（按启动顺序）。
func TerminalList(root string) []TerminalInfo {
	tr := terminalFor(root)
	tr.mu.Lock()
	items := make([]*terminalProc, 0, len(tr.list))
	for _, tp := range tr.list {
		items = append(items, tp)
	}
	tr.mu.Unlock()
	out := make([]TerminalInfo, 0, len(items))
	for _, tp := range items {
		out = append(out, tp.snapshot())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt != out[j].StartedAt {
			return out[i].StartedAt < out[j].StartedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}
