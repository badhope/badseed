package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

const (
	ptyRingMax       = 256 << 10 // 内存回放环上限，断线重连从这里补齐最近输出
	ptyReplayInitial = 64 << 10  // 首次连接回放最近 64KB，避免历史输出一次性塞满前端
	ptyLogDefaultMax = 8 << 20   // 每次终端日志上限，超过后滚动清理，防止无限占用磁盘
)

type ptySub struct {
	ch   chan TerminalPTYChunk
	done chan struct{}
}

type ptySession struct {
	ptmx    *os.File
	cmd     *exec.Cmd
	logPath string
	logFile *os.File
	logMax  int64
	pgid    int

	mu       sync.Mutex
	writeMu  sync.Mutex
	cols     int
	rows     int
	seq      int64
	ring     []byte
	subs     map[*ptySub]struct{}
	closed   bool
	exitCode int

	started      time.Time
	lastActivity time.Time
	idleTimeout  time.Duration
	maxLifetime  time.Duration
	lastDiskScan time.Time
	sbox         *sandboxRun
	root         string
	policy       SandboxPolicy
	startUsed    int64
	limitReason  string

	stopOnce sync.Once
	done     chan struct{}
	readDone chan struct{}
}

func envSeconds(key string, def time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	if n <= 0 {
		return 0 // 显式设为 0 表示关闭该类超时（供特殊部署或测试使用）
	}
	return time.Duration(n) * time.Second
}

func envBytes(key string, def int64) int64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return def
	}
	if n < 64<<10 {
		return 64 << 10
	}
	return n
}

func clampPTYSize(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 30
	}
	if cols < 20 {
		cols = 20
	}
	if cols > 300 {
		cols = 300
	}
	if rows < 5 {
		rows = 5
	}
	if rows > 120 {
		rows = 120
	}
	return cols, rows
}

// TerminalStartPTY 启动一个带真实 PTY 的交互式终端（bash / vim / top 等）。
// 仍走 bwrap 沙箱与最小环境，并对空闲时间、最长存活时间与日志体积做上限保护。
func TerminalStartPTY(root, command string, cols, rows int) (TerminalInfo, error) {
	return TerminalStartPTYCtx(context.Background(), root, command, cols, rows)
}

// TerminalStartPTYCtx 与 TerminalStartPTY 相同，额外继承任务上下文（例如任务级断网开关）。
func TerminalStartPTYCtx(ctx context.Context, root, command string, cols, rows int) (TerminalInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	command = strings.TrimSpace(command)
	if command == "" {
		command = "bash"
	}
	cols, rows = clampPTYSize(cols, rows)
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
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"BADSEED_TERMINAL=" + id,
		"BADSEED_SANDBOXED=" + sandboxedBool(SandboxAvailable() && !(strings.EqualFold(strings.TrimSpace(os.Getenv("BS_SANDBOX")), "off") && SandboxStrict())),
	}
	run, err := prepareSandboxRunWithPolicy(ctx, root, "/bin/bash", []string{"-c", command}, extraEnv, false, true, policy)
	if err != nil {
		return TerminalInfo{}, err
	}
	startUsed := int64(0)
	if policy.DiskQuotaMB > 0 {
		startUsed, _ = WorkspaceUsageBytes(root)
	}
	logPath := filepath.Join(terminalDir(root), id+".log")
	logFile, err := os.Create(logPath)
	if err != nil {
		run.Kill()
		return TerminalInfo{}, err
	}
	cmd := run.cmd
	cmd.Dir = root
	ptmx, err := run.StartPTY(cols, rows)
	if err != nil {
		_ = logFile.Close()
		_ = os.Remove(logPath)
		run.Kill()
		return TerminalInfo{}, fmt.Errorf("启动 PTY 终端失败：%w", err)
	}
	now := time.Now()
	sess := &ptySession{
		ptmx:         ptmx,
		cmd:          cmd,
		root:         root,
		sbox:         run,
		policy:       policy,
		startUsed:    startUsed,
		logPath:      logPath,
		logFile:      logFile,
		logMax:       envBytes("BS_TERMINAL_LOG_MAX_BYTES", ptyLogDefaultMax),
		pgid:         cmd.Process.Pid,
		cols:         cols,
		rows:         rows,
		subs:         map[*ptySub]struct{}{},
		started:      now,
		lastActivity: now,
		idleTimeout:  envSeconds("BS_TERMINAL_IDLE_TIMEOUT", 30*time.Minute),
		maxLifetime:  envSeconds("BS_TERMINAL_MAX_LIFETIME", 2*time.Hour),
		done:         make(chan struct{}),
		readDone:     make(chan struct{}),
	}
	info := TerminalInfo{
		ID:          id,
		Command:     command,
		PGID:        cmd.Process.Pid,
		Running:     true,
		Interactive: true,
		PTY:         true,
		Cols:        cols,
		Rows:        rows,
		StartedAt:   now.Unix(),
		Network:     policy.Network,
		Log:         logPath,
	}
	tp := &terminalProc{info: info, logPath: logPath, pty: sess, run: run}
	tr.list[id] = tp
	go sess.run(tp)
	go sess.lifecycle()
	return tp.snapshot(), nil
}

func sandboxActive() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("BS_SANDBOX")), "off") && SandboxStrict() {
		return false
	}
	if !SandboxAvailable() && SandboxStrict() {
		return false
	}
	return SandboxAvailable()
}

func (s *ptySession) writeLog(data []byte) {
	if s.logFile == nil || len(data) == 0 {
		return
	}
	if st, err := s.logFile.Stat(); err == nil && st.Size()+int64(len(data)) > s.logMax {
		_ = s.logFile.Truncate(0)
		_, _ = s.logFile.Seek(0, io.SeekStart)
		_, _ = s.logFile.WriteString("\r\n[badseed] 终端输出超过上限，较早内容已清理\r\n")
	}
	_, _ = s.logFile.Write(data)
}

func (s *ptySession) readLoop() {
	defer close(s.readDone)
	buf := make([]byte, 32<<10)
	for {
		n, err := s.ptmx.Read(buf)
		if n > 0 {
			data := append([]byte(nil), buf[:n]...)
			s.writeLog(data)
			s.record(data)
		}
		if err != nil {
			return
		}
	}
}

func (s *ptySession) record(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq += int64(len(data))
	s.lastActivity = time.Now()
	s.ring = append(s.ring, data...)
	if len(s.ring) > ptyRingMax {
		trim := len(s.ring) - ptyRingMax
		// 复制到新切片，避免底层数组随 append 无限增长
		s.ring = append([]byte(nil), s.ring[trim:]...)
	}
	chunk := TerminalPTYChunk{Seq: s.seq, Data: data}
	for sub := range s.subs {
		select {
		case sub.ch <- chunk:
		default:
			// 慢客户端不阻塞终端读取；断开后由前端带 since 重连补齐
			delete(s.subs, sub)
			close(sub.done)
		}
	}
}

func (s *ptySession) run(tp *terminalProc) {
	go s.readLoop()
	waitErr := s.cmd.Wait()
	exitCode := 1
	if s.cmd.ProcessState != nil {
		exitCode = NormalizedExitCode(s.cmd.ProcessState)
	} else if waitErr == nil {
		exitCode = 0
	}
	// 给读取协程一点时间把最后一段输出读干净；若仍有后台作业占着 pty slave，则清理整个终端会话。
	select {
	case <-s.readDone:
	case <-time.After(150 * time.Millisecond):
	}
	killTerminalSession(s.pgid, syscall.SIGHUP)
	select {
	case <-s.readDone:
	case <-time.After(150 * time.Millisecond):
		killTerminalSession(s.pgid, syscall.SIGKILL)
	}
	_ = s.ptmx.Close()
	select {
	case <-s.readDone:
	case <-time.After(500 * time.Millisecond):
	}
	report := ResourceReport{}
	if s.sbox != nil {
		report = s.sbox.Finish()
	}
	s.mu.Lock()
	reasons := []string{}
	if s.limitReason != "" {
		reasons = append(reasons, s.limitReason)
	}
	s.mu.Unlock()
	if report.Reason != "" {
		reasons = append(reasons, report.Reason)
	}
	if s.policy.DiskQuotaMB > 0 {
		limit := int64(s.policy.DiskQuotaMB) << 20
		if used, err := WorkspaceUsageBytes(s.root); err == nil && used > limit && used > s.startUsed {
			reasons = append(reasons, DiskQuotaExceededMessage(used, limit))
		}
	}
	reason := strings.Join(dedupeStrings(reasons), "；")
	if reason != "" {
		msg := []byte("\r\n[限制原因] " + reason + "\r\n")
		s.writeLog(msg)
		s.record(msg)
		if exitCode == 0 {
			exitCode = 137
		}
	}
	if s.logFile != nil {
		_ = s.logFile.Close()
	}
	tp.mu.Lock()
	tp.info.Running = false
	tp.info.ExitCode = exitCode
	if reason != "" {
		tp.info.LimitReason = reason
	}
	tp.mu.Unlock()
	s.mu.Lock()
	s.closed = true
	s.exitCode = exitCode
	chunk := TerminalPTYChunk{Seq: s.seq, Closed: true, ExitCode: exitCode}
	for sub := range s.subs {
		select {
		case sub.ch <- chunk:
		default:
			// 缓冲区已满的订阅者直接断开，让它带着 since 重连后再读到 closed 状态
			delete(s.subs, sub)
			close(sub.done)
		}
	}
	s.mu.Unlock()
	close(s.done)
}

func (s *ptySession) lifecycle() {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case now := <-ticker.C:
			s.mu.Lock()
			last := s.lastActivity
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			if s.policy.DiskQuotaMB > 0 && now.Sub(s.started) >= time.Second && now.Sub(s.lastDiskScan) >= 2*time.Second {
				s.lastDiskScan = now
				limit := int64(s.policy.DiskQuotaMB) << 20
				threshold := limit
				if s.startUsed > threshold {
					threshold = s.startUsed
				}
				if used, err := WorkspaceUsageBytes(s.root); err == nil && used > threshold {
					s.setLimitReason(DiskQuotaExceededMessage(used, limit))
					s.terminate()
					return
				}
			}
			idleExpired := s.idleTimeout > 0 && now.Sub(last) >= s.idleTimeout
			lifeExpired := s.maxLifetime > 0 && now.Sub(s.started) >= s.maxLifetime
			if idleExpired || lifeExpired {
				s.terminate()
				return
			}
		}
	}
}

func (s *ptySession) write(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return errors.New("终端已经结束")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.ptmx.Write(data); err != nil {
		return err
	}
	s.mu.Lock()
	s.lastActivity = time.Now()
	s.mu.Unlock()
	return nil
}

func (s *ptySession) resize(cols, rows int) error {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return errors.New("终端已经结束")
	}
	if err := pty.Setsize(s.ptmx, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}); err != nil {
		return err
	}
	s.mu.Lock()
	s.cols, s.rows = cols, rows
	s.lastActivity = time.Now()
	s.mu.Unlock()
	return nil
}

// terminate 终止整个终端会话（含作业控制产生的子进程组），并等待读取协程收尾。
func (s *ptySession) setLimitReason(msg string) {
	if msg == "" {
		return
	}
	s.mu.Lock()
	if s.limitReason == "" {
		s.limitReason = msg
	}
	s.mu.Unlock()
}

func (s *ptySession) terminate() {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return
		}
		killTerminalSession(s.pgid, syscall.SIGHUP)
		killTerminalSession(s.pgid, syscall.SIGTERM)
		select {
		case <-s.done:
			return
		case <-time.After(600 * time.Millisecond):
		}
		killTerminalSession(s.pgid, syscall.SIGKILL)
		if s.sbox != nil {
			s.sbox.Kill()
		}
		select {
		case <-s.done:
		case <-time.After(500 * time.Millisecond):
		}
	})
}

// killTerminalSession 按 session id 找到终端会话里的全部进程组并发送信号。
// 交互式 shell 开启作业控制后，前台任务（vim/top 等）会拥有独立进程组，只杀 -pgid 会留下孤儿进程。
func killTerminalSession(sid int, sig syscall.Signal) {
	if sid <= 0 {
		return
	}
	selfPgrp := syscall.Getpgrp()
	killPgrp := func(pgrp int) {
		if pgrp > 0 && pgrp != selfPgrp {
			_ = syscall.Kill(-pgrp, sig)
		}
	}
	killPgrp(sid)
	for _, p := range terminalSessionProcesses(sid) {
		if p.pgrp > 0 && p.pgrp != selfPgrp {
			_ = syscall.Kill(-p.pgrp, sig)
		}
		_ = syscall.Kill(p.pid, sig)
	}
}

type procGroup struct {
	pid  int
	pgrp int
}

func terminalSessionProcesses(sid int) []procGroup {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	self := os.Getpid()
	var out []procGroup
	seen := map[int]bool{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self || seen[pid] {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		raw := string(b)
		// comm 字段可能包含空格和右括号，从最后一个 ') ' 之后开始解析
		i := strings.LastIndex(raw, ") ")
		if i < 0 || i+2 >= len(raw) {
			continue
		}
		fields := strings.Fields(raw[i+2:])
		if len(fields) < 4 {
			continue
		}
		pgrp, _ := strconv.Atoi(fields[2])
		session, _ := strconv.Atoi(fields[3])
		if session == sid {
			seen[pid] = true
			out = append(out, procGroup{pid: pid, pgrp: pgrp})
		}
	}
	return out
}

// TerminalWrite 向 PTY 终端写入原始按键/粘贴内容（不自动追加换行）。
func TerminalWrite(root, id, data string) (TerminalInfo, error) {
	tr := terminalFor(root)
	tr.mu.Lock()
	tp := tr.list[id]
	tr.mu.Unlock()
	if tp == nil {
		return TerminalInfo{}, errors.New("终端不存在，可能服务已重启或任务已被清理")
	}
	tp.mu.Lock()
	sess := tp.pty
	running := tp.info.Running
	tp.mu.Unlock()
	if sess == nil {
		return TerminalInfo{}, errors.New("只有交互式 PTY 终端支持实时按键输入")
	}
	if !running {
		return TerminalInfo{}, errors.New("终端已经结束，不能再输入")
	}
	if len(data) > 64<<10 {
		return TerminalInfo{}, errors.New("单次输入过长（上限 64KB）")
	}
	if err := sess.write([]byte(data)); err != nil {
		return TerminalInfo{}, err
	}
	return tp.snapshot(), nil
}

// TerminalResize 调整 PTY 终端窗口尺寸，让 vim/top 等全屏程序按前端宽度重排。
func TerminalResize(root, id string, cols, rows int) (TerminalInfo, error) {
	cols, rows = clampPTYSize(cols, rows)
	tr := terminalFor(root)
	tr.mu.Lock()
	tp := tr.list[id]
	tr.mu.Unlock()
	if tp == nil {
		return TerminalInfo{}, errors.New("终端不存在")
	}
	tp.mu.Lock()
	sess := tp.pty
	tp.mu.Unlock()
	if sess == nil {
		return TerminalInfo{}, errors.New("只有交互式 PTY 终端支持调整窗口尺寸")
	}
	if err := sess.resize(cols, rows); err != nil {
		return TerminalInfo{}, err
	}
	tp.mu.Lock()
	tp.info.Cols, tp.info.Rows = cols, rows
	tp.mu.Unlock()
	return tp.snapshot(), nil
}

// TerminalPTYChunk 是 SSE 推送的终端输出片段；Seq 为字节流累计位置，用于断线重连续传。
type TerminalPTYChunk struct {
	Seq      int64
	Data     []byte
	Closed   bool
	ExitCode int
}

// TerminalPTYStream 是一次实时订阅的句柄；Close 必须在请求结束时调用。
type TerminalPTYStream struct {
	Info     TerminalInfo
	Replay   []TerminalPTYChunk
	Reset    bool
	Closed   bool
	ExitCode int
	C        <-chan TerminalPTYChunk
	Done     <-chan struct{}
	sess     *ptySession
	sub      *ptySub
}

// Close 取消订阅。
func (st *TerminalPTYStream) Close() {
	if st == nil || st.sess == nil || st.sub == nil {
		return
	}
	st.sess.unsubscribe(st.sub)
}

func (s *ptySession) unsubscribe(sub *ptySub) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.subs[sub]; ok {
		delete(s.subs, sub)
		close(sub.done)
	}
}

// TerminalPTYSubscribe 订阅 PTY 实时输出。since<0 表示首次连接（回放最近 64KB）；
// since>=0 表示断线重连，从上次收到的字节位置继续；位置已超出回放环时 Reset=true，前端需清屏重放。
func TerminalPTYSubscribe(root, id string, since int64) (*TerminalPTYStream, error) {
	tr := terminalFor(root)
	tr.mu.Lock()
	tp := tr.list[id]
	tr.mu.Unlock()
	if tp == nil {
		return nil, errors.New("终端不存在，可能服务已重启或页面已过期；请重新打开终端")
	}
	tp.mu.Lock()
	sess := tp.pty
	tp.mu.Unlock()
	if sess == nil {
		return nil, errors.New("这个后台任务不是交互式 PTY，请用输出接口读取")
	}
	st := &TerminalPTYStream{sess: sess}
	st.Info = tp.snapshot()
	sess.mu.Lock()
	defer sess.mu.Unlock()
	ringStart := sess.seq - int64(len(sess.ring))
	from := since
	switch {
	case since < 0:
		from = sess.seq - ptyReplayInitial
		if from < ringStart {
			from = ringStart
		}
	case since < ringStart:
		st.Reset = true
		from = ringStart
	case since > sess.seq:
		st.Reset = true
		from = sess.seq
	}
	if from < ringStart {
		from = ringStart
	}
	if from < sess.seq {
		off := int(from - ringStart)
		data := append([]byte(nil), sess.ring[off:]...)
		pos := from
		for len(data) > 0 {
			n := len(data)
			if n > 32<<10 {
				n = 32 << 10
			}
			st.Replay = append(st.Replay, TerminalPTYChunk{Seq: pos + int64(n), Data: data[:n]})
			pos += int64(n)
			data = data[n:]
		}
	}
	if sess.closed {
		st.Closed = true
		st.ExitCode = sess.exitCode
		return st, nil
	}
	sub := &ptySub{ch: make(chan TerminalPTYChunk, 64), done: make(chan struct{})}
	sess.subs[sub] = struct{}{}
	st.sub = sub
	st.C = sub.ch
	st.Done = sub.done
	return st, nil
}
