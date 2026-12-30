package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GitFileStatus 是 git status --porcelain 的一行。
type GitFileStatus struct {
	Path     string `json:"path"`
	Index    string `json:"index"`
	Worktree string `json:"worktree"`
	Label    string `json:"label"`
}

type GitRepoState struct {
	IsRepo   bool            `json:"is_repo"`
	Branch   string          `json:"branch"`
	Upstream string          `json:"upstream,omitempty"`
	Ahead    int             `json:"ahead"`
	Behind   int             `json:"behind"`
	Files    []GitFileStatus `json:"files"`
	Clean    bool            `json:"clean"`
	GitOK    bool            `json:"git_ok"`
	Sandbox  bool            `json:"sandbox"`
}

type GitWorktree struct {
	Path     string `json:"path"`
	Branch   string `json:"branch"`
	Head     string `json:"head"`
	Main     bool   `json:"main"`
	Status   string `json:"status,omitempty"` // clean | dirty | detached | missing
	Changed  int    `json:"changed,omitempty"`
	Ahead    int    `json:"ahead,omitempty"`
	Behind   int    `json:"behind,omitempty"`
	HasTasks bool   `json:"has_tasks,omitempty"`
}

// GitGraphCommit 是提交图/历史中的一个提交节点（与 ZCode git-graph 能力对齐）。
type GitGraphCommit struct {
	Hash    string   `json:"hash"`
	Short   string   `json:"short"`
	Parents []string `json:"parents"`
	Refs    []string `json:"refs"`
	Author  string   `json:"author"`
	Date    string   `json:"date"`
	Subject string   `json:"subject"`
}

// GitGraph 分页读取提交图（包含所有分支引用），返回本页提交与是否还有更多。
func GitGraph(root string, limit, offset int) ([]GitGraphCommit, bool, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return nil, false, errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	args := []string{"log", "--all", "--topo-order", "--date=short",
		"--pretty=format:%H%x1f%P%x1f%an%x1f%ad%x1f%s%x1f%D%x1e",
		"--skip=" + strconv.Itoa(offset), "-n", strconv.Itoa(limit+1)}
	res := GitRun(context.Background(), root, 25*time.Second, args...)
	if res.ExitCode != 0 {
		out := strings.ToLower(res.Output)
		if strings.Contains(out, "does not have any commits") || strings.Contains(out, "unknown revision") || strings.Contains(out, "bad revision") {
			return []GitGraphCommit{}, false, nil
		}
		return nil, false, errors.New(strings.TrimSpace(res.Output))
	}
	records := strings.Split(res.Output, "\x1e")
	out := make([]GitGraphCommit, 0, limit)
	for _, rec := range records {
		rec = strings.Trim(rec, "\r\n ")
		if rec == "" {
			continue
		}
		parts := strings.Split(rec, "\x1f")
		if len(parts) < 5 {
			continue
		}
		hash := strings.TrimSpace(parts[0])
		short := hash
		if len(short) > 7 {
			short = short[:7]
		}
		commit := GitGraphCommit{Hash: hash, Short: short, Author: strings.TrimSpace(parts[2]), Date: strings.TrimSpace(parts[3]), Subject: strings.TrimSpace(parts[4])}
		for _, p := range strings.Fields(parts[1]) {
			commit.Parents = append(commit.Parents, p)
		}
		if len(parts) >= 6 && strings.TrimSpace(parts[5]) != "" {
			for _, dec := range strings.Split(parts[5], ",") {
				dec = strings.TrimSpace(dec)
				if dec != "" {
					commit.Refs = append(commit.Refs, dec)
				}
			}
		}
		out = append(out, commit)
	}
	hasMore := false
	if len(out) > limit {
		out = out[:limit]
		hasMore = true
	}
	return out, hasMore, nil
}

// GitBranchCurrent 返回当前分支名（detached 时返回 HEAD）。
func GitBranchCurrent(root string) string {
	res := GitRun(context.Background(), root, 10*time.Second, "rev-parse", "--abbrev-ref", "HEAD")
	if res.ExitCode != 0 {
		return ""
	}
	return strings.TrimSpace(res.Output)
}

// GitWorktreeStatus 计算工作树的干净/变更统计以及相对主分支的领先落后提交数。
func GitWorktreeStatus(root, dir, mainBranch string) (string, int, int, int) {
	if _, err := os.Stat(dir); err != nil {
		return "missing", 0, 0, 0
	}
	status, changes, ahead, behind := "clean", 0, 0, 0
	if st := GitStatus(dir); !st.Clean {
		status = "dirty"
		changes = len(st.Files)
	}
	if mainBranch != "" {
		res := GitRun(context.Background(), dir, 10*time.Second, "rev-list", "--left-right", "--count", mainBranch+"...HEAD")
		if res.ExitCode == 0 {
			if fields := strings.Fields(res.Output); len(fields) == 2 {
				behind, _ = strconv.Atoi(fields[0])
				ahead, _ = strconv.Atoi(fields[1])
			}
		}
	}
	return status, changes, ahead, behind
}

// GitWorktreeDiscard 丢弃工作树：强制移除目录并删除分支 wt/<name>（调用方需确认没有活跃任务）。
func GitWorktreeDiscard(root, name string) (string, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return "", errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	name = strings.TrimSpace(name)
	if !validWorktreeRe.MatchString(name) {
		return "", errors.New("工作树名称不合法")
	}
	dir := worktreePath(root, name)
	if _, err := os.Stat(dir); err == nil {
		if st, err := os.Stat(filepath.Join(dir, ".git")); err == nil && st.IsDir() {
			if err := os.RemoveAll(dir); err != nil {
				return "", err
			}
		} else {
			_ = GitRun(context.Background(), root, 20*time.Second, "worktree", "remove", "--force", dir)
			_ = os.RemoveAll(dir)
		}
	}
	_ = GitRun(context.Background(), root, 15*time.Second, "worktree", "prune")
	_ = GitRun(context.Background(), root, 15*time.Second, "branch", "-D", "wt/"+name)
	return "已丢弃工作树 " + name + " 及其改动", nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func gitQuoted(args []string) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = shellQuote(a)
	}
	return strings.Join(parts, " ")
}

func gitPrefix() string {
	return "git -c user.name=Badseed -c user.email=badseed@badseed.local -c core.quotepath=false -c color.ui=false --no-pager "
}

func GitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// GitRun 在工作区沙箱中执行一条 git 命令（参数经 shell 转义，不拼接用户原始 shell）。
func GitRun(ctx context.Context, root string, timeout time.Duration, args ...string) ExecResult {
	if !GitAvailable() {
		return ExecResult{ExitCode: 127, Output: "当前环境没有安装 git"}
	}
	if timeout <= 0 || timeout > 180*time.Second {
		timeout = 180 * time.Second
	}
	cmd := gitPrefix() + gitQuoted(args)
	extra := []string{"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_PAGER=cat"}
	return ExecEnv(ctx, root, cmd, timeout, extra)
}

func ensureGitRepo(root string) (bool, error) {
	res := GitRun(context.Background(), root, 10*time.Second, "rev-parse", "--is-inside-work-tree")
	return res.ExitCode == 0 && strings.TrimSpace(res.Output) == "true", nil
}

func ensureGitExclude(root string) {
	infoDir := filepath.Join(root, ".git", "info")
	if st, err := os.Stat(infoDir); err != nil || !st.IsDir() {
		return
	}
	p := filepath.Join(infoDir, "exclude")
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), ".badseed/") {
		return
	}
	s := string(b)
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	s += ".badseed/\n"
	_ = os.WriteFile(p, []byte(s), 0o644)
}

// GitStatus 返回当前仓库状态；不是仓库时返回 IsRepo=false（不是错误）。
func GitStatus(root string) GitRepoState {
	st := GitRepoState{GitOK: GitAvailable(), Sandbox: SandboxAvailable(), Files: []GitFileStatus{}}
	if !st.GitOK {
		return st
	}
	repo, _ := ensureGitRepo(root)
	if !repo {
		return st
	}
	st.IsRepo = true
	res := GitRun(context.Background(), root, 15*time.Second, "status", "--porcelain=v1", "-b")
	out := strings.TrimRight(res.Output, "\n")
	lines := strings.Split(out, "\n")
	for i, ln := range lines {
		if i == 0 && strings.HasPrefix(ln, "## ") {
			head := strings.TrimPrefix(ln, "## ")
			// 形如 main...origin/main [ahead 1, behind 2] 或 No commits yet on main
			if strings.HasPrefix(head, "No commits yet on ") {
				st.Branch = strings.TrimPrefix(head, "No commits yet on ")
				continue
			}
			if idx := strings.Index(head, " ["); idx >= 0 {
				meta := head[idx+2:]
				meta = strings.TrimSuffix(meta, "]")
				head = head[:idx]
				for _, part := range strings.Split(meta, ",") {
					part = strings.TrimSpace(part)
					if strings.HasPrefix(part, "ahead ") {
						st.Ahead, _ = strconv.Atoi(strings.TrimPrefix(part, "ahead "))
					} else if strings.HasPrefix(part, "behind ") {
						st.Behind, _ = strconv.Atoi(strings.TrimPrefix(part, "behind "))
					}
				}
			}
			if dots := strings.Index(head, "..."); dots >= 0 {
				st.Branch = head[:dots]
				st.Upstream = head[dots+3:]
			} else if f := strings.Fields(head); len(f) > 0 {
				st.Branch = f[0]
			}
			continue
		}
		if len(ln) < 4 {
			continue
		}
		ix, wt := ln[0:1], ln[1:2]
		path := strings.TrimSpace(ln[3:])
		if strings.Contains(path, " -> ") {
			parts := strings.SplitN(path, " -> ", 2)
			path = parts[1]
		}
		st.Files = append(st.Files, GitFileStatus{Path: path, Index: ix, Worktree: wt, Label: gitStatusLabel(ix, wt)})
	}
	st.Clean = len(st.Files) == 0
	return st
}

func gitStatusLabel(ix, wt string) string {
	code := ix + wt
	switch {
	case strings.Contains(code, "?") || code == "??":
		return "未跟踪"
	case strings.Contains(code, "U") || code == "AA" || code == "DD":
		return "冲突"
	case strings.Contains(code, "A"):
		return "新增"
	case strings.Contains(code, "D"):
		return "删除"
	case strings.Contains(code, "R"):
		return "重命名"
	case strings.Contains(code, "M"):
		return "修改"
	}
	if ix != " " && ix != "?" {
		return "已暂存"
	}
	return "改动"
}

// GitDiff 返回工作区相对 HEAD 的差异；staged=true 看已暂存内容。path 可选，必须是工作区内相对路径。
func GitDiff(root, path string, staged bool) (string, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return "", errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	args := []string{"diff", "--no-ext-diff", "--no-color"}
	if staged {
		args = append(args, "--cached")
	}
	filterRel := ""
	if strings.TrimSpace(path) != "" {
		_, cleanRel, err := Resolve(root, path)
		if err != nil {
			return "", err
		}
		filterRel = filepath.ToSlash(cleanRel)
		args = append(args, "--", filterRel)
	}
	res := GitRun(context.Background(), root, 20*time.Second, args...)
	if res.ExitCode != 0 && strings.TrimSpace(res.Output) != "" {
		return "", errors.New(strings.TrimSpace(res.Output))
	}
	out := res.Output
	// git diff 默认不包含未跟踪文件；把未跟踪的新文件按 /dev/null 对比补进差异，方便预览与说明。
	if !staged {
		others := GitRun(context.Background(), root, 15*time.Second, "ls-files", "--others", "--exclude-standard")
		if others.ExitCode == 0 {
			shown := 0
			for _, rel := range strings.Split(strings.TrimSpace(others.Output), "\n") {
				rel = strings.TrimSpace(rel)
				if rel == "" {
					continue
				}
				if filterRel != "" && rel != filterRel {
					continue
				}
				if shown >= 20 || len(out) > 170<<10 {
					out += "\n…（更多未跟踪文件未展示）\n"
					break
				}
				shown++
				nd := GitRun(context.Background(), root, 15*time.Second, "diff", "--no-index", "--no-color", "--", "/dev/null", rel)
				if nd.ExitCode == 1 || strings.TrimSpace(nd.Output) != "" {
					out += nd.Output
				} else if nd.ExitCode != 0 {
					out += "\n[新文件] " + rel + "\n"
				}
			}
		}
	}
	if len(out) > 180<<10 {
		out = out[:180<<10] + "\n…（差异过长已截断）"
	}
	return out, nil
}

func GitLog(root string, limit int) (string, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return "", errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	if limit <= 0 || limit > 30 {
		limit = 10
	}
	res := GitRun(context.Background(), root, 15*time.Second, "log", "--oneline", "--decorate", "-n", strconv.Itoa(limit))
	if res.ExitCode != 0 {
		if strings.Contains(strings.ToLower(res.Output), "does not have any commits") || strings.Contains(strings.ToLower(res.Output), "unknown revision") || strings.Contains(strings.ToLower(res.Output), "bad revision") {
			return "", nil
		}
		return "", errors.New(strings.TrimSpace(res.Output))
	}
	return strings.TrimRight(res.Output, "\n"), nil
}

// GitInit 初始化仓库（默认 main 分支），并把系统目录 .badseed/ 加入本地排除列表。
func GitInit(root string) (string, error) {
	if !GitAvailable() {
		return "", errors.New("当前环境没有安装 git")
	}
	if repo, _ := ensureGitRepo(root); repo {
		ensureGitExclude(root)
		return "当前工作区已经是 Git 仓库", nil
	}
	res := GitRun(context.Background(), root, 20*time.Second, "init", "-b", "main")
	if res.ExitCode != 0 {
		// 老版本 git 不支持 -b
		res = GitRun(context.Background(), root, 20*time.Second, "init")
		if res.ExitCode == 0 {
			GitRun(context.Background(), root, 10*time.Second, "symbolic-ref", "HEAD", "refs/heads/main")
		}
	}
	if res.ExitCode != 0 {
		return "", errors.New(strings.TrimSpace(res.Output))
	}
	ensureGitExclude(root)
	return "已初始化 Git 仓库（main 分支）", nil
}

func GitCommit(root, message string, addAll bool) (string, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return "", errors.New("提交说明不能为空")
	}
	if len([]rune(message)) > 2000 {
		return "", errors.New("提交说明最多 2000 字")
	}
	repo, _ := ensureGitRepo(root)
	if !repo {
		return "", errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	ensureGitExclude(root)
	if addAll {
		res := GitRun(context.Background(), root, 20*time.Second, "add", "-A")
		if res.ExitCode != 0 {
			return "", errors.New(strings.TrimSpace(res.Output))
		}
	}
	// 检查是否有可提交内容
	chk := GitRun(context.Background(), root, 15*time.Second, "diff", "--cached", "--quiet")
	if chk.ExitCode == 0 {
		return "", errors.New("没有可提交的改动（已全部提交或未暂存）")
	}
	res := GitRun(context.Background(), root, 30*time.Second, "commit", "-m", message)
	if res.ExitCode != 0 {
		out := strings.TrimSpace(res.Output)
		if len(out) > 800 {
			out = out[len(out)-800:]
		}
		return "", errors.New(out)
	}
	head := GitRun(context.Background(), root, 10*time.Second, "rev-parse", "--short", "HEAD")
	if head.ExitCode == 0 {
		return "已提交 " + strings.TrimSpace(head.Output), nil
	}
	return "已提交", nil
}

var validBranchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,80}$`)

func validBranchName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("分支名不能为空")
	}
	if !validBranchRe.MatchString(name) || strings.Contains(name, "..") || strings.HasSuffix(name, "/") {
		return errors.New("分支名不合法：只能包含字母、数字、点、下划线、横线和斜杠")
	}
	chk := GitRun(context.Background(), rootForCheck(), 10*time.Second, "check-ref-format", "--branch", name)
	if chk.ExitCode != 0 {
		return errors.New("分支名不合法：" + strings.TrimSpace(chk.Output))
	}
	return nil
}

func rootForCheck() string { return os.TempDir() }

func GitBranchList(root string) ([]string, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return nil, errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	res := GitRun(context.Background(), root, 10*time.Second, "branch", "--format=%(refname:short)")
	if res.ExitCode != 0 {
		return nil, errors.New(strings.TrimSpace(res.Output))
	}
	var out []string
	for _, ln := range strings.Split(strings.TrimSpace(res.Output), "\n") {
		if s := strings.TrimSpace(ln); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

func GitBranchCreate(root, name string) (string, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return "", errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	name = strings.TrimSpace(name)
	if err := validBranchName(name); err != nil {
		return "", err
	}
	res := GitRun(context.Background(), root, 15*time.Second, "branch", name)
	if res.ExitCode != 0 {
		return "", errors.New(strings.TrimSpace(res.Output))
	}
	return "已创建分支 " + name, nil
}

func GitBranchSwitch(root, name string, create bool) (string, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return "", errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	name = strings.TrimSpace(name)
	if err := validBranchName(name); err != nil {
		return "", err
	}
	args := []string{"switch", name}
	if create {
		args = []string{"switch", "-c", name}
	}
	res := GitRun(context.Background(), root, 20*time.Second, args...)
	if res.ExitCode != 0 {
		// 兼容老版本 git 没有 switch
		if create {
			res = GitRun(context.Background(), root, 20*time.Second, "checkout", "-b", name)
		} else {
			res = GitRun(context.Background(), root, 20*time.Second, "checkout", name)
		}
	}
	if res.ExitCode != 0 {
		return "", errors.New(strings.TrimSpace(res.Output))
	}
	return "已切换到分支 " + name, nil
}

var validWorktreeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)

func worktreePath(root, name string) string {
	return filepath.Join(root, ".badseed", "worktrees", name)
}

// GitWorktreeAdd 为当前提交新建独立工作树（分支 wt/<name>，目录 .badseed/worktrees/<name>）。
func GitWorktreeAdd(root, name string) (GitWorktree, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return GitWorktree{}, errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	name = strings.TrimSpace(name)
	if !validWorktreeRe.MatchString(name) {
		return GitWorktree{}, errors.New("工作树名称只能包含字母、数字、点、下划线和横线（1-40 字）")
	}
	dir := worktreePath(root, name)
	if _, err := os.Stat(dir); err == nil {
		return GitWorktree{}, errors.New("同名工作树已存在")
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return GitWorktree{}, err
	}
	// 没有提交时先确保 HEAD 存在：提示先提交
	head := GitRun(context.Background(), root, 10*time.Second, "rev-parse", "--verify", "HEAD")
	if head.ExitCode != 0 {
		return GitWorktree{}, errors.New("仓库还没有提交，先提交一次再创建工作树")
	}
	branch := "wt/" + name
	headOut := strings.TrimSpace(head.Output)
	res := GitRun(context.Background(), root, 30*time.Second, "worktree", "add", "-b", branch, dir, "HEAD")
	if res.ExitCode != 0 {
		return GitWorktree{}, errors.New(strings.TrimSpace(res.Output))
	}
	short := headOut
	if len(short) > 12 {
		short = short[:12]
	}
	return GitWorktree{Path: ".badseed/worktrees/" + name, Branch: branch, Head: short, Main: false}, nil
}

func GitWorktreeList(root string) ([]GitWorktree, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return nil, errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	res := GitRun(context.Background(), root, 15*time.Second, "worktree", "list", "--porcelain")
	if res.ExitCode != 0 {
		return nil, errors.New(strings.TrimSpace(res.Output))
	}
	var out []GitWorktree
	var cur *GitWorktree
	flush := func() {
		if cur != nil && cur.Path != "" {
			rel := cur.Path
			if r, err := filepath.Rel(root, cur.Path); err == nil && !strings.HasPrefix(r, "..") {
				rel = filepath.ToSlash(r)
			}
			cur.Path = rel
			out = append(out, *cur)
		}
		cur = nil
	}
	for _, ln := range strings.Split(res.Output, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			flush()
			continue
		}
		if strings.HasPrefix(ln, "worktree ") {
			flush()
			cur = &GitWorktree{Path: strings.TrimPrefix(ln, "worktree ")}
		} else if cur != nil && strings.HasPrefix(ln, "HEAD ") {
			cur.Head = strings.TrimPrefix(ln, "HEAD ")
			if len(cur.Head) > 12 {
				cur.Head = cur.Head[:12]
			}
		} else if cur != nil && strings.HasPrefix(ln, "branch ") {
			cur.Branch = strings.TrimPrefix(strings.TrimPrefix(ln, "branch "), "refs/heads/")
		}
	}
	flush()
	for i := range out {
		if out[i].Path == "." || out[i].Path == "" {
			out[i].Main = true
		}
	}
	mainBranch := GitBranchCurrent(root)
	for i := range out {
		if out[i].Main {
			continue
		}
		dir := filepath.Join(root, filepath.FromSlash(out[i].Path))
		st, changes, ahead, behind := GitWorktreeStatus(root, dir, mainBranch)
		out[i].Status, out[i].Changed, out[i].Ahead, out[i].Behind = st, changes, ahead, behind
	}
	// 并行任务的工作树是自包含克隆（沙箱内也能正常使用 git），不会出现在 git worktree list 里，这里补列出来。
	seen := map[string]bool{}
	for _, w := range out {
		seen[w.Path] = true
	}
	base := filepath.Join(root, ".badseed", "worktrees")
	if entries, err := os.ReadDir(base); err == nil {
		for _, e := range entries {
			if !e.IsDir() || !validWorktreeRe.MatchString(e.Name()) {
				continue
			}
			rel := ".badseed/worktrees/" + e.Name()
			if seen[rel] {
				continue
			}
			dir := filepath.Join(base, e.Name())
			if st, err := os.Stat(filepath.Join(dir, ".git")); err != nil || !st.IsDir() {
				continue
			}
			w := GitWorktree{Path: rel, Branch: "wt/" + e.Name(), Main: false}
			if br := GitRun(context.Background(), dir, 10*time.Second, "rev-parse", "--abbrev-ref", "HEAD"); br.ExitCode == 0 {
				w.Branch = strings.TrimSpace(br.Output)
			}
			if hd := GitRun(context.Background(), dir, 10*time.Second, "rev-parse", "--short=12", "HEAD"); hd.ExitCode == 0 {
				w.Head = strings.TrimSpace(hd.Output)
			}
			st, changes, ahead, behind := GitWorktreeStatus(root, dir, mainBranch)
			w.Status, w.Changed, w.Ahead, w.Behind = st, changes, ahead, behind
			out = append(out, w)
		}
	}
	return out, nil
}

func GitWorktreeRemove(root, name string) (string, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return "", errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	name = strings.TrimSpace(name)
	if !validWorktreeRe.MatchString(name) {
		return "", errors.New("工作树名称不合法")
	}
	dir := worktreePath(root, name)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		_ = GitRun(context.Background(), root, 15*time.Second, "branch", "-D", "wt/"+name)
		return "工作树已不存在", nil
	}
	if st, err := os.Stat(filepath.Join(dir, ".git")); err == nil && st.IsDir() {
		// 自包含克隆工作树：直接删除目录，并清理主仓库里的同名分支。
		if err := os.RemoveAll(dir); err != nil {
			return "", err
		}
		_ = GitRun(context.Background(), root, 15*time.Second, "branch", "-D", "wt/"+name)
		return "已移除工作树 " + name, nil
	}
	res := GitRun(context.Background(), root, 20*time.Second, "worktree", "remove", "--force", dir)
	if res.ExitCode != 0 {
		return "", errors.New(strings.TrimSpace(res.Output))
	}
	return "已移除工作树 " + name + "（分支 wt/" + name + " 保留）", nil
}

var _ = fmt.Sprintf

// EnsureParallelBase 为创建并行工作树准备一个可用的 HEAD：
// 没有仓库就先初始化；没有提交或主工作区有未提交改动时自动做一次基线提交，确保工作树包含当前内容。
func EnsureParallelBase(root string) error {
	if !GitAvailable() {
		return errors.New("当前环境没有安装 git，无法创建并行工作树")
	}
	if _, err := GitInit(root); err != nil {
		return err
	}
	ensureGitExclude(root)
	head := GitRun(context.Background(), root, 10*time.Second, "rev-parse", "--verify", "HEAD")
	if head.ExitCode != 0 {
		// 还没有任何提交：把当前工作区已有文件全部纳入基线，确保工作树拿到的是完整副本。
		if add := GitRun(context.Background(), root, 30*time.Second, "add", "-A"); add.ExitCode != 0 {
			return errors.New(strings.TrimSpace(add.Output))
		}
		res := GitRun(context.Background(), root, 30*time.Second, "commit", "--allow-empty", "-m", "初始化工作区基线")
		if res.ExitCode != 0 {
			return errors.New(strings.TrimSpace(res.Output))
		}
		return nil
	}
	st := GitStatus(root)
	if !st.Clean {
		if _, err := GitCommit(root, "并行任务前自动提交", true); err != nil {
			if !strings.Contains(err.Error(), "没有可提交") {
				return err
			}
		}
	}
	return nil
}

// GitWorktreeMerge 把工作树分支的结果提交并合并回主工作区当前分支。
// 主工作区有未提交改动时会先自动提交；发生冲突会自动中止合并并返回说明。
func GitWorktreeMerge(root, name string) (string, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return "", errors.New("当前工作区还不是 Git 仓库")
	}
	name = strings.TrimSpace(name)
	if !validWorktreeRe.MatchString(name) {
		return "", errors.New("工作树名称不合法")
	}
	dir := worktreePath(root, name)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", errors.New("工作树不存在或已被移除")
	}
	branch := "wt/" + name
	if br := GitRun(context.Background(), dir, 10*time.Second, "rev-parse", "--verify", branch); br.ExitCode != 0 {
		return "", errors.New("工作树分支不存在：" + branch)
	}
	// 工作树里的任务改动通常还没有提交，先提交它们，合并才会带上结果。
	if wtStatus := GitStatus(dir); !wtStatus.Clean {
		if _, err := GitCommit(dir, "完成并行任务："+name, true); err != nil && !strings.Contains(err.Error(), "没有可提交") {
			return "", err
		}
	}
	// 主工作区有未提交改动时先自动提交，避免 git merge 直接拒绝。
	if mainStatus := GitStatus(root); !mainStatus.Clean {
		if _, err := GitCommit(root, "合并工作树前自动提交", true); err != nil && !strings.Contains(err.Error(), "没有可提交") {
			return "", err
		}
	}
	// 并行工作树是自包含克隆：先把它的分支取回主仓库，再合并。
	fetch := GitRun(context.Background(), root, 90*time.Second, "fetch", "--force", dir, "+refs/heads/"+branch+":refs/heads/"+branch)
	if fetch.ExitCode != 0 {
		out := strings.TrimSpace(fetch.Output)
		if len(out) > 700 {
			out = out[len(out)-700:]
		}
		return "", errors.New("读取工作树分支失败：" + out)
	}
	res := GitRun(context.Background(), root, 60*time.Second, "merge", "--no-ff", "-m", "合并工作树 "+name, branch)
	out := strings.TrimSpace(res.Output)
	if res.ExitCode != 0 {
		_ = GitRun(context.Background(), root, 20*time.Second, "merge", "--abort")
		// 工作区可能处于冲突残留，尽量恢复到合并前
		if len(out) > 700 {
			out = out[len(out)-700:]
		}
		return "", errors.New("合并冲突或失败，已中止合并：" + out)
	}
	mergedMsg := "已合并工作树 " + name + " 到当前分支"
	if strings.Contains(strings.ToLower(out), "already up to date") || strings.Contains(strings.ToLower(out), "already up-to-date") {
		mergedMsg = "工作树没有需要合并的新改动"
	}
	// 合并完成后清理自包含克隆工作树，避免每个并行任务永久占用一份仓库副本；合并结果与快照已进主仓库。
	if st, err := os.Stat(filepath.Join(dir, ".git")); err == nil && st.IsDir() {
		if rerr := os.RemoveAll(dir); rerr == nil {
			_ = GitRun(context.Background(), root, 15*time.Second, "branch", "-D", branch)
			return mergedMsg + "，已清理工作树", nil
		}
	}
	return mergedMsg, nil
}

// GitParallelClone 为并行任务创建一个自包含的隔离工作树克隆：
// 位于 .badseed/worktrees/<name>，拥有自己的 .git，因此工作区沙箱内也能正常执行所有 git 命令。
func GitParallelClone(root, name string) (GitWorktree, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return GitWorktree{}, errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	name = strings.TrimSpace(name)
	if !validWorktreeRe.MatchString(name) {
		return GitWorktree{}, errors.New("工作树名称不合法")
	}
	if err := EnsureParallelBase(root); err != nil {
		return GitWorktree{}, err
	}
	dir := worktreePath(root, name)
	if _, err := os.Stat(dir); err == nil {
		return GitWorktree{}, errors.New("同名工作树已存在")
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return GitWorktree{}, err
	}
	res := GitRun(context.Background(), root, 120*time.Second, "clone", "--no-hardlinks", "--quiet", root, dir)
	if res.ExitCode != 0 {
		return GitWorktree{}, errors.New(strings.TrimSpace(res.Output))
	}
	ensureGitExclude(dir)
	branch := "wt/" + name
	if br := GitRun(context.Background(), dir, 20*time.Second, "checkout", "-b", branch); br.ExitCode != 0 {
		return GitWorktree{}, errors.New(strings.TrimSpace(br.Output))
	}
	head := ""
	if hd := GitRun(context.Background(), dir, 10*time.Second, "rev-parse", "--short=12", "HEAD"); hd.ExitCode == 0 {
		head = strings.TrimSpace(hd.Output)
	}
	return GitWorktree{Path: ".badseed/worktrees/" + name, Branch: branch, Head: head, Main: false}, nil
}
