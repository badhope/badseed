package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	SandboxNetworkAllow   = "allow"
	SandboxNetworkOffline = "offline"
	SandboxNetworkProxy   = "proxy"

	sandboxPolicyRel = ".badseed/sandbox.json"
)

// ErrSandboxPolicyInvalid 标识策略校验失败（API 层用于返回 400）。
var ErrSandboxPolicyInvalid = errors.New("沙箱策略不合法")

// SandboxPolicy 是工作区级沙箱策略，保存在 .badseed/sandbox.json，对后续命令/终端生效。
// 任务级断网开关只能收紧策略，不能把工作区的 offline 放宽。
type SandboxPolicy struct {
	Network           string   `json:"network"`             // allow | offline | proxy
	AllowHosts        []string `json:"allow_hosts"`         // proxy 模式白名单：域名、*.域名 或 域名:端口
	CPUCores          float64  `json:"cpu_cores"`           // 0=不限
	MemoryMB          int      `json:"memory_mb"`           // 0=不限
	Pids              int      `json:"pids"`                // 0=不限
	CommandTimeoutSec int      `json:"command_timeout_sec"` // 0=沿用入口超时；>0 作为全局上限
	DiskQuotaMB       int      `json:"disk_quota_mb"`       // 0=不限
}

// DefaultSandboxAllowHosts 是白名单模式预设的常见开发源，用户可在界面上增删。
func DefaultSandboxAllowHosts() []string {
	return []string{
		"registry.npmjs.org",
		"registry.npmmirror.com",
		"pypi.org",
		"files.pythonhosted.org",
		"pypi.tuna.tsinghua.edu.cn",
		"github.com",
		"codeload.github.com",
		"raw.githubusercontent.com",
		"proxy.golang.org",
		"sum.golang.org",
		"goproxy.cn",
	}
}

func DefaultSandboxPolicy() SandboxPolicy {
	p := SandboxPolicy{
		Network:    SandboxNetworkAllow,
		AllowHosts: DefaultSandboxAllowHosts(),
		MemoryMB:   1536, // 单命令/终端默认内存上限，避免单个失控进程吃光整机
		Pids:       512,  // 单命令/终端默认进程/线程上限，挡住 fork 炸弹
	}
	if SandboxNetworkIsolated() {
		p.Network = SandboxNetworkOffline
	}
	return p
}

func NormalizeSandboxPolicy(p SandboxPolicy) (SandboxPolicy, error) {
	p.Network = strings.ToLower(strings.TrimSpace(p.Network))
	if p.Network == "" {
		p.Network = SandboxNetworkAllow
	}
	if p.Network != SandboxNetworkAllow && p.Network != SandboxNetworkOffline && p.Network != SandboxNetworkProxy {
		return p, errors.New("网络模式只能是 allow（允许联网）、offline（断网严格模式）或 proxy（白名单代理）")
	}
	hosts, err := NormalizeAllowHosts(p.AllowHosts)
	if err != nil {
		return p, err
	}
	p.AllowHosts = hosts
	if math.IsNaN(p.CPUCores) || math.IsInf(p.CPUCores, 0) || p.CPUCores < 0 {
		return p, errors.New("CPU 限制不能为负数")
	}
	if p.CPUCores > 64 {
		return p, errors.New("CPU 限制不能超过 64 核")
	}
	if p.CPUCores > 0 {
		p.CPUCores = math.Round(p.CPUCores*100) / 100
		if p.CPUCores < 0.05 {
			return p, errors.New("CPU 限制至少 0.05 核，或填 0 表示不限")
		}
	}
	if p.MemoryMB < 0 || p.MemoryMB > 65536 {
		return p, errors.New("内存限制需在 0（不限）或 64–65536 MB 之间")
	}
	if p.MemoryMB > 0 && p.MemoryMB < 64 {
		return p, errors.New("内存限制至少 64 MB，或填 0 表示不限")
	}
	if p.Pids < 0 || p.Pids > 8192 {
		return p, errors.New("进程数限制需在 0（不限）或 32–8192 之间")
	}
	if p.Pids > 0 && p.Pids < 32 {
		return p, errors.New("进程数限制至少 32，或填 0 表示不限")
	}
	if p.CommandTimeoutSec < 0 || p.CommandTimeoutSec > 3600 {
		return p, errors.New("单命令时长上限需在 0（沿用默认）或 1–3600 秒之间")
	}
	if p.DiskQuotaMB < 0 || p.DiskQuotaMB > 102400 {
		return p, errors.New("工作区磁盘配额需在 0（不限）或 16–102400 MB 之间")
	}
	if p.DiskQuotaMB > 0 && p.DiskQuotaMB < 16 {
		return p, errors.New("工作区磁盘配额至少 16 MB，或填 0 表示不限")
	}
	return p, nil
}

// NormalizeAllowHosts 清洗、校验并去重白名单条目，保留用户输入顺序。
func NormalizeAllowHosts(list []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, raw := range list {
		entry, err := normalizeAllowHost(raw)
		if err != nil {
			return nil, err
		}
		if entry == "" || seen[entry] {
			continue
		}
		if len(out) >= 200 {
			return nil, errors.New("白名单最多 200 条")
		}
		seen[entry] = true
		out = append(out, entry)
	}
	return out, nil
}

func normalizeAllowHost(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || strings.HasPrefix(s, "#") {
		return "", nil
	}
	if strings.Contains(s, "://") {
		return "", fmt.Errorf("白名单只填域名（可带端口），不要带协议：%q", raw)
	}
	if strings.ContainsAny(s, " \t\r\n/\\@?#") {
		return "", fmt.Errorf("白名单条目格式不正确：%q", raw)
	}
	host, port := s, ""
	if h, p, err := net.SplitHostPort(s); err == nil {
		host, port = h, p
	} else if strings.Count(s, ":") == 1 {
		// 形如 example.com:443，但端口不合法；IPv6 字面量不要求端口。
		parts := strings.SplitN(s, ":", 2)
		host, port = parts[0], parts[1]
	}
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if host == "" {
		return "", fmt.Errorf("白名单条目缺少域名：%q", raw)
	}
	if strings.HasPrefix(host, "*.") {
		rest := strings.TrimPrefix(host, "*.")
		if rest == "" || strings.Contains(rest, "*") {
			return "", fmt.Errorf("通配符只能写成 *.example.com 的形式：%q", raw)
		}
		host = "*." + rest
	} else if strings.Contains(host, "*") {
		return "", fmt.Errorf("通配符只能放在最前面（*.example.com）：%q", raw)
	}
	check := strings.TrimPrefix(host, "*.")
	if check == "" {
		return "", fmt.Errorf("白名单条目格式不正确：%q", raw)
	}
	if net.ParseIP(check) == nil {
		for _, ch := range check {
			if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' && ch != '.' {
				return "", fmt.Errorf("白名单域名包含非法字符：%q", raw)
			}
		}
		if strings.Contains(check, "..") || strings.HasPrefix(check, ".") || strings.HasSuffix(check, ".") || strings.HasPrefix(check, "-") || strings.HasSuffix(check, "-") {
			return "", fmt.Errorf("白名单域名格式不正确：%q", raw)
		}
	}
	if port != "" {
		n := 0
		for _, ch := range port {
			if ch < '0' || ch > '9' {
				return "", fmt.Errorf("白名单端口不合法：%q", raw)
			}
			n = n*10 + int(ch-'0')
			if n > 65535 {
				return "", fmt.Errorf("白名单端口超出范围：%q", raw)
			}
		}
		if n <= 0 {
			return "", fmt.Errorf("白名单端口不合法：%q", raw)
		}
		port = fmt.Sprintf("%d", n)
	}
	if strings.Contains(host, ":") {
		// IPv6 字面量
		host = "[" + host + "]"
	}
	if port != "" {
		return host + ":" + port, nil
	}
	return host, nil
}

// LoadSandboxPolicy 读取工作区策略；文件不存在时返回默认策略。
func LoadSandboxPolicy(root string) (SandboxPolicy, error) {
	full := filepath.Join(root, filepath.FromSlash(sandboxPolicyRel))
	raw, err := os.ReadFile(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultSandboxPolicy(), nil
		}
		return SandboxPolicy{}, err
	}
	if len(raw) > 256<<10 {
		return SandboxPolicy{}, errors.New(".badseed/sandbox.json 过大")
	}
	var p SandboxPolicy
	if err := json.Unmarshal(raw, &p); err != nil {
		return SandboxPolicy{}, errors.New("沙箱策略文件损坏：" + err.Error())
	}
	// 旧文件缺省字段时沿用安全默认值（内存/PID），不把缺省字段静默当成不限。
	if p.Network == "" {
		p.Network = DefaultSandboxPolicy().Network
	}
	if p.AllowHosts == nil {
		p.AllowHosts = DefaultSandboxAllowHosts()
	}
	if p.MemoryMB == 0 && !jsonHasKey(raw, "memory_mb") {
		p.MemoryMB = DefaultSandboxPolicy().MemoryMB
	}
	if p.Pids == 0 && !jsonHasKey(raw, "pids") {
		p.Pids = DefaultSandboxPolicy().Pids
	}
	return NormalizeSandboxPolicy(p)
}

func jsonHasKey(raw []byte, key string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	_, ok := m[key]
	return ok
}

func SaveSandboxPolicy(root string, p SandboxPolicy) (SandboxPolicy, error) {
	norm, err := NormalizeSandboxPolicy(p)
	if err != nil {
		return p, fmt.Errorf("%w：%v", ErrSandboxPolicyInvalid, err)
	}
	if err := EnsureRoot(root); err != nil {
		return p, err
	}
	raw, _ := json.MarshalIndent(norm, "", "  ")
	if _, err := WriteInternal(root, sandboxPolicyRel, string(raw)+"\n"); err != nil {
		return p, err
	}
	return norm, nil
}

func (p SandboxPolicy) HasResourceLimits() bool {
	return p.CPUCores > 0 || p.MemoryMB > 0 || p.Pids > 0
}

// MatchesAllowHost 判断 host:port 是否在工作区网络白名单内。
func (p SandboxPolicy) MatchesAllowHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	h, port := host, ""
	if hh, pp, err := net.SplitHostPort(host); err == nil {
		h, port = hh, pp
	} else if strings.Count(host, ":") == 1 {
		parts := strings.SplitN(host, ":", 2)
		h, port = parts[0], parts[1]
	}
	h = strings.TrimSuffix(strings.Trim(h, "[]"), ".")
	if port == "" {
		port = "443"
	}
	for _, entry := range p.AllowHosts {
		eh, ep := entry, ""
		if hh, pp, err := net.SplitHostPort(entry); err == nil {
			eh, ep = hh, pp
		}
		eh = strings.ToLower(strings.TrimSuffix(strings.Trim(eh, "[]"), "."))
		if ep != "" && ep != port {
			continue
		}
		if ep == "" && port != "80" && port != "443" {
			continue
		}
		if strings.HasPrefix(eh, "*.") {
			suffix := strings.TrimPrefix(eh, "*.")
			if strings.HasSuffix(h, "."+suffix) && len(h) > len(suffix)+1 {
				return true
			}
			continue
		}
		if h == eh {
			return true
		}
	}
	return false
}

// ---- 任务级断网上下文 override ----

type sandboxOfflineKey struct{}

// WithSandboxOffline 为当前任务上下文强制开启断网严格模式（只收紧，不放宽工作区策略）。
func WithSandboxOffline(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, sandboxOfflineKey{}, true)
}

// SandboxOfflineActive 报告当前上下文是否处于任务级断网模式。
func SandboxOfflineActive(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(sandboxOfflineKey{}).(bool)
	return v
}

// EffectiveSandboxPolicy 读取工作区策略并按任务上下文收紧；策略文件损坏时返回错误而不是静默放行。
func EffectiveSandboxPolicy(ctx context.Context, root string) (SandboxPolicy, error) {
	p, err := LoadSandboxPolicy(root)
	if err != nil {
		return p, err
	}
	if SandboxOfflineActive(ctx) {
		p.Network = SandboxNetworkOffline
		p.AllowHosts = nil
	}
	return p, nil
}

// ---- 工作区磁盘配额 ----

// WorkspaceUsageBytes 统计用户工作区文件占用（不跟随符号链接，不计系统保留目录 .badseed）。
func WorkspaceUsageBytes(root string) (int64, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return 0, err
	}
	var total int64
	err = filepath.WalkDir(rootAbs, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return nil
		}
		if path == rootAbs {
			return nil
		}
		rel, rerr := filepath.Rel(rootAbs, path)
		if rerr == nil {
			first := strings.Split(filepath.ToSlash(rel), "/")[0]
			if first == ".badseed" {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return total, err
	}
	return total, nil
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func DiskQuotaExceededMessage(used, limit int64) string {
	return fmt.Sprintf("工作区磁盘用量 %s 已超过配额 %s（不含系统目录 .badseed）", humanBytes(used), humanBytes(limit))
}

// CheckDiskQuota 检查工作区磁盘是否还有空间；extraBytes 为即将新增的字节数（可为负表示覆盖/删除释放）。
func CheckDiskQuota(root string, policy SandboxPolicy, extraBytes int64) error {
	if policy.DiskQuotaMB <= 0 {
		return nil
	}
	used, err := WorkspaceUsageBytes(root)
	if err != nil {
		return fmt.Errorf("统计工作区磁盘用量失败：%w", err)
	}
	limit := int64(policy.DiskQuotaMB) << 20
	if extraBytes > 0 {
		used += extraBytes
	}
	if used > limit {
		return errors.New(DiskQuotaExceededMessage(used, limit))
	}
	return nil
}

// checkDiskQuotaForWrite 给 Write/Edit/ApplyPatch 等写文件入口使用；策略文件损坏时拒绝写入以免绕过限额。
func checkDiskQuotaForWrite(root string, extraBytes int64) error {
	p, err := LoadSandboxPolicy(root)
	if err != nil {
		return err
	}
	return CheckDiskQuota(root, p, extraBytes)
}

func checkDiskQuotaDelta(root, full string, newContentBytes int) error {
	oldSize := int64(0)
	if st, err := os.Stat(full); err == nil && st.Mode().IsRegular() {
		oldSize = st.Size()
	}
	delta := int64(newContentBytes) - oldSize
	if delta < 0 {
		delta = 0
	}
	return checkDiskQuotaForWrite(root, delta)
}

// CheckWriteQuota 供 API 直接写文件/上传前检查磁盘配额（按目标文件大小差值计算）。
func CheckWriteQuota(root, full string, newContentBytes int) error {
	if err := checkDiskQuotaDelta(root, full, newContentBytes); err != nil {
		return fmt.Errorf("磁盘配额不足：%w", err)
	}
	return nil
}

// SandboxAllowHostsPresets 返回用于界面提示的常用域名列表。
func SandboxAllowHostsPresets() []string {
	list := DefaultSandboxAllowHosts()
	sort.Strings(list)
	return list
}
