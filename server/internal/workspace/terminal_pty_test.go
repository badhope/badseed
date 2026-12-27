package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func waitPTYOutput(t *testing.T, root, id, needle string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		_, out, _, err := TerminalOutput(root, id, -1)
		if err == nil {
			last = out
			if strings.Contains(out, needle) {
				return out
			}
		}
		time.Sleep(60 * time.Millisecond)
	}
	t.Fatalf("PTY output missing %q; last=%q", needle, last)
	return last
}

// waitPTYQuiet 等待终端输出连续 quiet 时间不再增长：固定 sleep 在 -race 或高负载下
// 可能早于提示符落盘，进而把重连前的旧输出误判成 since 之后的增量。
func waitPTYQuiet(t *testing.T, root, id string, quiet, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	lastLen := -1
	lastChange := time.Now()
	for time.Now().Before(deadline) {
		_, out, _, err := TerminalOutput(root, id, -1)
		if err == nil {
			if len(out) != lastLen {
				lastLen = len(out)
				lastChange = time.Now()
			} else if time.Since(lastChange) >= quiet {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("PTY output did not settle within %s", timeout)
}

func TestPTYTerminalInteractiveAndReplay(t *testing.T) {
	root := t.TempDir()
	info, err := TerminalStartPTY(root, "", 120, 40)
	if err != nil {
		t.Fatalf("start pty: %v", err)
	}
	defer TerminalStop(root, info.ID)
	if !info.PTY || !info.Running || info.Cols != 120 || info.Rows != 40 {
		t.Fatalf("unexpected pty info: %+v", info)
	}
	// 用 printf 生成“只出现在输出、不出现在输入回显里”的完成标记，
	// 避免把终端对命令文本的回显误当成命令已经执行完毕。
	if _, err := TerminalWrite(root, info.ID, "echo pty-ok-951; printf '\\nBSREADY-%s\\n' ok\n"); err != nil {
		t.Fatalf("write: %v", err)
	}
	waitPTYOutput(t, root, info.ID, "BSREADY-ok", 5*time.Second)

	// TerminalInput 对 PTY 保留逐行输入的兼容语义
	if _, err := TerminalInput(root, info.ID, "echo line-input-pt; printf '\\nBSREADY-%s\\n' line"); err != nil {
		t.Fatalf("TerminalInput on pty: %v", err)
	}
	waitPTYOutput(t, root, info.ID, "BSREADY-line", 5*time.Second)

	// resize 不报错并更新信息
	resized, err := TerminalResize(root, info.ID, 999, 1)
	if err != nil {
		t.Fatalf("resize: %v", err)
	}
	if resized.Cols != 300 || resized.Rows != 5 {
		t.Fatalf("resize clamp = %dx%d, want 300x5", resized.Cols, resized.Rows)
	}

	// 新连接回放最近输出
	stFresh, err := TerminalPTYSubscribe(root, info.ID, -1)
	if err != nil {
		t.Fatalf("subscribe fresh: %v", err)
	}
	defer stFresh.Close()
	var replay bytes.Buffer
	for _, ch := range stFresh.Replay {
		replay.Write(ch.Data)
	}
	if !strings.Contains(replay.String(), "pty-ok-951") {
		t.Fatalf("fresh replay missing prior output: %q", replay.String())
	}
	if stFresh.Closed || stFresh.C == nil {
		t.Fatalf("running terminal should return live subscription")
	}

	// 实时订阅能收到后续输出，且 seq 递增
	before := stFresh.Replay[len(stFresh.Replay)-1].Seq
	if _, err := TerminalWrite(root, info.ID, "echo pty-live-752; printf '\\nBSREADY-%s\\n' live\n"); err != nil {
		t.Fatalf("write live: %v", err)
	}
	deadline := time.After(4 * time.Second)
	var live bytes.Buffer
	var lastSeq int64
	for !strings.Contains(live.String(), "BSREADY-live") {
		select {
		case ch := <-stFresh.C:
			if ch.Closed {
				t.Fatalf("terminal closed unexpectedly during live test")
			}
			if ch.Seq <= lastSeq && lastSeq != 0 {
				t.Fatalf("seq not increasing: %d after %d", ch.Seq, lastSeq)
			}
			lastSeq = ch.Seq
			live.Write(ch.Data)
			if lastSeq <= before {
				t.Fatalf("live seq %d should be after replay seq %d", lastSeq, before)
			}
		case <-deadline:
			t.Fatalf("no live output, got %q", live.String())
		}
	}
	if !strings.Contains(live.String(), "pty-live-752") {
		t.Fatalf("live stream missing command output: %q", live.String())
	}

	// 断开后带 since 重连：只补发断线期间的新输出。
	// 先等上一条命令的提示符全部落盘，再取当前字节位置作为断点，避免把仍在途的输出误算成重复。
	stFresh.Close()
	waitPTYQuiet(t, root, info.ID, 150*time.Millisecond, 3*time.Second)
	syncStream, err := TerminalPTYSubscribe(root, info.ID, -1)
	if err != nil {
		t.Fatalf("sync subscribe: %v", err)
	}
	sinceSeq := int64(0)
	if n := len(syncStream.Replay); n > 0 {
		sinceSeq = syncStream.Replay[n-1].Seq
	}
	syncStream.Close()
	if _, err := TerminalWrite(root, info.ID, "echo pty-reconnect-863; printf '\\nBSREADY-%s\\n' reconnect\n"); err != nil {
		t.Fatalf("write reconnect: %v", err)
	}
	waitPTYOutput(t, root, info.ID, "BSREADY-reconnect", 5*time.Second)
	waitPTYQuiet(t, root, info.ID, 150*time.Millisecond, 3*time.Second)
	stRe, err := TerminalPTYSubscribe(root, info.ID, sinceSeq)
	if err != nil {
		t.Fatalf("resubscribe: %v", err)
	}
	defer stRe.Close()
	if stRe.Reset {
		t.Fatalf("recent since should not require reset")
	}
	var gap bytes.Buffer
	for _, ch := range stRe.Replay {
		gap.Write(ch.Data)
	}
	if !strings.Contains(gap.String(), "pty-reconnect-863") {
		t.Fatalf("reconnect replay missing gap output: %q", gap.String())
	}
	if strings.Contains(gap.String(), "pty-live-752") {
		t.Fatalf("reconnect replay duplicated output before since: %q", gap.String())
	}

	// 超前的 since 触发 reset，前端可清屏后重放
	stReset, err := TerminalPTYSubscribe(root, info.ID, 1<<40)
	if err != nil {
		t.Fatalf("subscribe reset: %v", err)
	}
	defer stReset.Close()
	if !stReset.Reset {
		t.Fatalf("future since should set Reset")
	}

	// 停止后所有进程（含作业控制子进程组）都应被清理，订阅返回 closed
	stopInfo, err := TerminalStop(root, info.ID)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if stopInfo.Running {
		t.Fatalf("terminal still running after stop: %+v", stopInfo)
	}
	stEnd, err := TerminalPTYSubscribe(root, info.ID, 1<<40)
	if err != nil {
		t.Fatalf("subscribe ended: %v", err)
	}
	defer stEnd.Close()
	if !stEnd.Closed {
		t.Fatalf("ended terminal subscription should be closed")
	}
}

func TestPTYTerminalStopKillsSessionProcesses(t *testing.T) {
	root := t.TempDir()
	info, err := TerminalStartPTY(root, "echo $$ > shell.pid; sleep 60", 80, 24)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	pidPath := filepath.Join(root, "shell.pid")
	deadline := time.Now().Add(4 * time.Second)
	var pid int
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(pidPath)
		if err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
			if pid > 0 {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatalf("shell pid not written")
	}
	if _, err := TerminalStop(root, info.ID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(60 * time.Millisecond)
	}
	t.Fatalf("session process %d still alive after stop", pid)
}

func TestPTYTerminalIdleTimeoutCleansUp(t *testing.T) {
	t.Setenv("BS_TERMINAL_IDLE_TIMEOUT", "1")
	t.Setenv("BS_TERMINAL_MAX_LIFETIME", "0")
	root := t.TempDir()
	info, err := TerminalStartPTY(root, "sleep 60", 80, 24)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, cur := range TerminalList(root) {
			if cur.ID == info.ID && !cur.Running {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("idle PTY terminal was not cleaned up")
}

func TestMinimalExecEnvOverride(t *testing.T) {
	env := minimalExecEnv("/tmp/ws", []string{"TERM=xterm-256color", "BADSEED_TERMINAL=t1", "TERM=xterm-256color"})
	count := 0
	for _, kv := range env {
		if strings.HasPrefix(kv, "TERM=") {
			count++
			if kv != "TERM=xterm-256color" {
				t.Fatalf("TERM override failed: %q", kv)
			}
		}
	}
	if count != 1 {
		t.Fatalf("TERM should appear once, got %d (%v)", count, env)
	}
}

func TestTerminalCapacityPrunesEnded(t *testing.T) {
	root := t.TempDir()
	var firstID string
	for i := 0; i < 8; i++ {
		info, err := TerminalStart(root, "true")
		if err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
		if i == 0 {
			firstID = info.ID
		}
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		done := true
		for _, cur := range TerminalList(root) {
			if cur.Running {
				done = false
				break
			}
		}
		if done {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	info, err := TerminalStartPTY(root, "sleep 5", 80, 24)
	if err != nil {
		t.Fatalf("start pty after ended tasks should prune: %v", err)
	}
	defer TerminalStop(root, info.ID)
	if _, err := os.Stat(filepath.Join(terminalDir(root), firstID+".log")); !os.IsNotExist(err) {
		t.Fatalf("oldest ended terminal log should be removed, stat err=%v", err)
	}
	if list := TerminalList(root); len(list) > 8 {
		t.Fatalf("terminal list should stay within 8, got %d", len(list))
	}
}
