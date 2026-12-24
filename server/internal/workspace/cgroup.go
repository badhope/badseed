package workspace

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/creack/pty"
)

const cgroupMount = "/sys/fs/cgroup"

type cgroupRuntime struct {
	once sync.Once
	root string
	err  error
}

var cgRuntime cgroupRuntime

// ResourceStatus 描述 CPU/内存/PID 限制的底层能力（cgroup v2 委派）是否就绪。
type ResourceStatus struct {
	Available bool   `json:"available"`
	Backend   string `json:"backend"` // cgroup-v2 | unavailable
	Reason    string `json:"reason,omitempty"`
}

// CgroupDiagnostic 返回 cgroup v2 委派状态，供 /api/health 与工作区设置页展示。
func CgroupStatus() ResourceStatus {
	root, err := ensureCgroupRuntime()
	if err == nil && root != "" {
		return ResourceStatus{Available: true, Backend: "cgroup-v2"}
	}
	reason := "当前主机未启用 cgroup v2 委派"
	if err != nil {
		reason = err.Error()
	}
	return ResourceStatus{Available: false, Backend: "unavailable", Reason: reason}
}

func ensureCgroupRuntime() (string, error) {
	cgRuntime.once.Do(func() {
		if strings.EqualFold(strings.TrimSpace(os.Getenv("BS_SANDBOX_CGROUP")), "off") {
			cgRuntime.err = errors.New("已通过 BS_SANDBOX_CGROUP=off 关闭")
			return
		}
		cgRuntime.root, cgRuntime.err = detectAndInitCgroupRoot()
	})
	return cgRuntime.root, cgRuntime.err
}

// detectAndInitCgroupRoot 找到 systemd 委派给当前进程的 cgroup v2 根目录并打开 cpu/memory/pids 控制器。
// 生产部署通过 systemd drop-in（Delegate=yes + DelegateSubgroup=app）把服务进程放进 app 子组，
// 父目录因此没有内部进程，可以安全启用 subtree_control 并创建同级任务 cgroup。
func detectAndInitCgroupRoot() (string, error) {
	if _, err := os.Stat(filepath.Join(cgroupMount, "cgroup.controllers")); err != nil {
		return "", errors.New("主机未挂载 cgroup v2")
	}
	current, err := currentCgroupV2Path()
	if err != nil {
		return "", err
	}
	candidates := []string{}
	if envRoot := strings.TrimSpace(os.Getenv("BS_SANDBOX_CGROUP_ROOT")); envRoot != "" {
		candidates = append(candidates, envRoot)
	}
	if filepath.Base(current) == "app" {
		candidates = append(candidates, filepath.Dir(current))
	}
	candidates = append(candidates, current)

	var reasons []string
	seen := map[string]bool{}
	for _, cand := range candidates {
		cand = filepath.Clean(cand)
		if !strings.HasPrefix(cand, cgroupMount+string(os.PathSeparator)) {
			reasons = append(reasons, cand+"：不在 /sys/fs/cgroup 下")
			continue
		}
		if seen[cand] {
			continue
		}
		seen[cand] = true
		if err := initDelegatedCgroupDir(cand); err != nil {
			reasons = append(reasons, cand+"："+err.Error())
			continue
		}
		return cand, nil
	}
	if len(reasons) == 0 {
		return "", errors.New("未找到可用的 cgroup v2 委派目录")
	}
	return "", errors.New(strings.Join(reasons, "；"))
}

func currentCgroupV2Path() (string, error) {
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "0::") {
			p := strings.TrimSpace(strings.TrimPrefix(line, "0::"))
			if p == "" {
				p = "/"
			}
			return filepath.Join(cgroupMount, filepath.FromSlash(p)), nil
		}
	}
	return "", errors.New("当前系统不是 cgroup v2（/proc/self/cgroup 无 0:: 项）")
}

func initDelegatedCgroupDir(dir string) error {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return errors.New("目录不存在")
	}
	if st.Sys() != nil {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Geteuid() {
			return fmt.Errorf("目录不属于当前用户（uid=%d）", sys.Uid)
		}
	}
	controllersRaw, err := os.ReadFile(filepath.Join(dir, "cgroup.controllers"))
	if err != nil {
		return fmt.Errorf("读取 cgroup.controllers 失败：%w", err)
	}
	have := strings.Fields(string(controllersRaw))
	need := []string{"cpu", "memory", "pids"}
	for _, n := range need {
		if !containsString(have, n) {
			return fmt.Errorf("父 cgroup 未提供 %s 控制器", n)
		}
	}
	subRaw, _ := os.ReadFile(filepath.Join(dir, "cgroup.subtree_control"))
	enabled := strings.Fields(string(subRaw))
	var missing []string
	for _, n := range need {
		if !containsString(enabled, n) {
			missing = append(missing, "+"+n)
		}
	}
	if len(missing) > 0 {
		f, err := os.OpenFile(filepath.Join(dir, "cgroup.subtree_control"), os.O_WRONLY, 0)
		if err != nil {
			return fmt.Errorf("打开 cgroup.subtree_control 失败：%w", err)
		}
		_, werr := f.WriteString(strings.Join(missing, " "))
		_ = f.Close()
		if werr != nil {
			// 已有内部进程时会返回 EBUSY，说明 systemd 委派子组未配置好。
			return fmt.Errorf("启用控制器 %s 失败（%v），请确认 systemd 配置了 Delegate=yes 与 DelegateSubgroup=app", strings.Join(missing, " "), werr)
		}
	}
	// 探测能否真正创建/删除子 cgroup，避免健康检查误报。
	probe := filepath.Join(dir, fmt.Sprintf("bs-probe-%d", os.Getpid()))
	if err := os.Mkdir(probe, 0o755); err != nil {
		return fmt.Errorf("无法创建任务 cgroup：%w", err)
	}
	if err := os.Remove(probe); err != nil {
		return fmt.Errorf("无法清理探测 cgroup：%w", err)
	}
	return nil
}

func containsString(list []string, want string) bool {
	for _, x := range list {
		if x == want {
			return true
		}
	}
	return false
}

// Cgroup 是单个命令/终端独占的 cgroup v2 资源组；进程退出后必须调用 Finish 读事件并清理。
type Cgroup struct {
	dir    string
	killed atomic.Bool
}

var cgroupSeq atomic.Int64

func createCgroup(policy SandboxPolicy) (*Cgroup, error) {
	if !policy.HasResourceLimits() {
		return nil, nil
	}
	root, err := ensureCgroupRuntime()
	if err != nil {
		if SandboxStrict() {
			return nil, fmt.Errorf("当前主机无法执行已配置的 CPU/内存/PID 限制：%v", err)
		}
		return nil, nil
	}
	for attempt := 0; attempt < 3; attempt++ {
		name := fmt.Sprintf("bs-%d-%d", os.Getpid(), cgroupSeq.Add(1))
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			if SandboxStrict() {
				return nil, fmt.Errorf("创建任务 cgroup 失败：%w", err)
			}
			return nil, nil
		}
		cg := &Cgroup{dir: dir}
		if err := cg.applyLimits(policy); err != nil {
			cg.forceRemove()
			if SandboxStrict() {
				return nil, fmt.Errorf("设置资源限制失败：%w", err)
			}
			return nil, nil
		}
		return cg, nil
	}
	if SandboxStrict() {
		return nil, errors.New("创建任务 cgroup 失败：名称冲突")
	}
	return nil, nil
}

func (cg *Cgroup) applyLimits(policy SandboxPolicy) error {
	write := func(file, val string) error {
		return os.WriteFile(filepath.Join(cg.dir, file), []byte(val), 0o644)
	}
	if policy.CPUCores > 0 {
		period := 100000
		quota := int(math.Round(policy.CPUCores * float64(period)))
		if quota < 1000 {
			quota = 1000
		}
		if err := write("cpu.max", fmt.Sprintf("%d %d\n", quota, period)); err != nil {
			return fmt.Errorf("cpu.max: %w", err)
		}
	}
	if policy.MemoryMB > 0 {
		bytes := int64(policy.MemoryMB) << 20
		if err := write("memory.max", strconv.FormatInt(bytes, 10)+"\n"); err != nil {
			return fmt.Errorf("memory.max: %w", err)
		}
		// 禁止用 swap 绕过内存上限；内核不支持该文件时忽略。
		_ = write("memory.swap.max", "0\n")
		_ = write("memory.oom.group", "1\n")
	}
	if policy.Pids > 0 {
		if err := write("pids.max", strconv.Itoa(policy.Pids)+"\n"); err != nil {
			return fmt.Errorf("pids.max: %w", err)
		}
	}
	return nil
}

func (cg *Cgroup) openDir() (*os.File, error) {
	return os.OpenFile(cg.dir, os.O_RDONLY|syscall.O_DIRECTORY, 0)
}

func cgroupFDUnsupported(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES)
}

// attach 把已启动的 PID 移入任务 cgroup；仅在 UseCgroupFD 不被支持时作为兜底。
func (cg *Cgroup) attach(pid int) error {
	if pid <= 0 {
		return errors.New("无效 PID")
	}
	full := filepath.Join(cg.dir, "cgroup.procs")
	for i := 0; i < 20; i++ {
		if err := os.WriteFile(full, []byte(strconv.Itoa(pid)+"\n"), 0o644); err == nil {
			return nil
		} else if i == 19 {
			return fmt.Errorf("写入 cgroup.procs 失败：%w", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

// StartCommand 启动普通命令并让子进程从 fork 起就处于任务 cgroup；内核不支持 CLONE_INTO_CGROUP 时退回启动后迁移。
func (cg *Cgroup) StartCommand(cmd *exec.Cmd) error {
	if cg == nil {
		return cmd.Start()
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	f, err := cg.openDir()
	if err != nil {
		return fmt.Errorf("打开任务 cgroup 失败：%w", err)
	}
	cmd.SysProcAttr.UseCgroupFD = true
	cmd.SysProcAttr.CgroupFD = int(f.Fd())
	err = cmd.Start()
	_ = f.Close()
	if err == nil {
		return nil
	}
	if !cgroupFDUnsupported(err) {
		return err
	}
	cmd.SysProcAttr.UseCgroupFD = false
	cmd.SysProcAttr.CgroupFD = 0
	if err2 := cmd.Start(); err2 != nil {
		return err
	}
	if aerr := cg.attach(cmd.Process.Pid); aerr != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		return aerr
	}
	return nil
}

// StartPTY 启动带真实 PTY 的命令并进入任务 cgroup；保留调用方设置的 Setsid/Setctty。
func (cg *Cgroup) StartPTY(cmd *exec.Cmd, ws *pty.Winsize) (*os.File, error) {
	if cg == nil {
		return pty.StartWithSize(cmd, ws)
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	f, err := cg.openDir()
	if err != nil {
		return nil, fmt.Errorf("打开任务 cgroup 失败：%w", err)
	}
	cmd.SysProcAttr.UseCgroupFD = true
	cmd.SysProcAttr.CgroupFD = int(f.Fd())
	ptmx, err := pty.StartWithSize(cmd, ws)
	_ = f.Close()
	if err == nil {
		return ptmx, nil
	}
	if !cgroupFDUnsupported(err) {
		return nil, err
	}
	// pty.StartWithSize 失败时可能已把 stdio 指向旧的 tty；重置后再试，随后把 PID 迁入 cgroup。
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	cmd.SysProcAttr.UseCgroupFD = false
	cmd.SysProcAttr.CgroupFD = 0
	ptmx, err = pty.StartWithSize(cmd, ws)
	if err != nil {
		return nil, err
	}
	if aerr := cg.attach(cmd.Process.Pid); aerr != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Process.Kill()
		_ = ptmx.Close()
		return nil, aerr
	}
	return ptmx, nil
}

// ResourceReport 是进程结束（或超时/配额终止）后从 cgroup 读取到的资源事件。
type ResourceReport struct {
	OOMKilled       bool   `json:"oom_killed,omitempty"`
	PidsMaxHit      bool   `json:"pids_max_hit,omitempty"`
	MemoryPeakBytes int64  `json:"memory_peak_bytes,omitempty"`
	CPUNrThrottled  int64  `json:"cpu_nr_throttled,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

func parseCgroupEventFile(path string) map[string]int64 {
	out := map[string]int64{}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if n, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
			out[fields[0]] = n
		}
	}
	return out
}

// Finish 在进程结束后读取 OOM/PID 事件、清理 cgroup 中可能遗留的后台子进程并返回明确原因。
func (cg *Cgroup) Finish(policy SandboxPolicy) ResourceReport {
	if cg == nil {
		return ResourceReport{}
	}
	rep := ResourceReport{}
	memEvents := parseCgroupEventFile(filepath.Join(cg.dir, "memory.events"))
	pidEvents := parseCgroupEventFile(filepath.Join(cg.dir, "pids.events"))
	if memEvents["oom_kill"] > 0 {
		rep.OOMKilled = true
	}
	if pidEvents["max"] > 0 {
		rep.PidsMaxHit = true
	}
	if raw, err := os.ReadFile(filepath.Join(cg.dir, "memory.peak")); err == nil {
		rep.MemoryPeakBytes, _ = strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	}
	if raw, err := os.ReadFile(filepath.Join(cg.dir, "cpu.stat")); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && fields[0] == "nr_throttled" {
				rep.CPUNrThrottled, _ = strconv.ParseInt(fields[1], 10, 64)
			}
		}
	}
	var reasons []string
	if rep.OOMKilled {
		msg := "内存超过限制，进程已被系统终止"
		if policy.MemoryMB > 0 {
			msg = fmt.Sprintf("内存超过限制（%d MB），进程已被系统终止", policy.MemoryMB)
		}
		reasons = append(reasons, msg)
	}
	if rep.PidsMaxHit {
		msg := "进程/线程数超过限制，部分创建请求被系统拒绝"
		if policy.Pids > 0 {
			msg = fmt.Sprintf("进程/线程数超过限制（%d），部分创建请求被系统拒绝", policy.Pids)
		}
		reasons = append(reasons, msg)
	}
	if len(reasons) > 0 {
		rep.Reason = strings.Join(reasons, "；")
	}
	cg.killAndRemove()
	return rep
}

func (cg *Cgroup) readProcs() []int {
	raw, err := os.ReadFile(filepath.Join(cg.dir, "cgroup.procs"))
	if err != nil {
		return nil
	}
	var out []int
	for _, f := range strings.Fields(string(raw)) {
		if pid, err := strconv.Atoi(f); err == nil && pid > 0 && pid != os.Getpid() {
			out = append(out, pid)
		}
	}
	return out
}

// Kill 立即终止 cgroup 内全部进程（包括脱离原进程组的子进程）。
func (cg *Cgroup) Kill() {
	if cg == nil || cg.killed.Swap(true) {
		return
	}
	_ = os.WriteFile(filepath.Join(cg.dir, "cgroup.kill"), []byte("1\n"), 0o644)
}

func (cg *Cgroup) killAndRemove() {
	cg.Kill()
	for i := 0; i < 60; i++ {
		procs := cg.readProcs()
		if len(procs) == 0 {
			break
		}
		for _, pid := range procs {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// 给内核一点时间回收僵尸，然后重试 rmdir。
	for i := 0; i < 30; i++ {
		if err := os.Remove(cg.dir); err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (cg *Cgroup) forceRemove() {
	if cg == nil {
		return
	}
	cg.Kill()
	_ = os.Remove(cg.dir)
}

// ---- 磁盘配额监控 ----

// startDiskMonitor 在长命令运行期间周期检查工作区占用；超过 threshold（默认配额上限）时调用 onExceed。
// 当命令启动时工作区已超配额（例如下调了配额），调用方传入 startUsed 作为 threshold，允许清理命令降低占用，
// 同时禁止继续增长。返回的 stop 必须由调用方在命令结束时关闭。
func startDiskMonitor(ctx context.Context, root string, policy SandboxPolicy, threshold int64, onExceed func(used, limit int64)) (stop func()) {
	if policy.DiskQuotaMB <= 0 {
		return func() {}
	}
	done := make(chan struct{})
	var once sync.Once
	stop = func() {
		once.Do(func() { close(done) })
	}
	limit := int64(policy.DiskQuotaMB) << 20
	if threshold <= 0 || threshold < limit {
		threshold = limit
	}
	go func() {
		// 快速命令不额外扫描；运行超过 1 秒后才开始周期检查，并立即做一次完成后的复核。
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		for {
			if used, err := WorkspaceUsageBytes(root); err == nil && used > threshold {
				onExceed(used, limit)
				return
			}
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
	return stop
}

// checkDiskQuotaAfterRun 检查运行结束后的占用，用于捕获瞬时写满后立即退出的命令。
func checkDiskQuotaAfterRun(root string, policy SandboxPolicy) (used, limit int64, exceeded bool) {
	if policy.DiskQuotaMB <= 0 {
		return 0, 0, false
	}
	used, err := WorkspaceUsageBytes(root)
	if err != nil {
		return 0, 0, false
	}
	limit = int64(policy.DiskQuotaMB) << 20
	return used, limit, used > limit
}
