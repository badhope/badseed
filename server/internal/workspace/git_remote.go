package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ---- 远程仓库与 provider 识别 ----

type GitRemote struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	PushURL     string `json:"push_url,omitempty"`
	Host        string `json:"host,omitempty"`
	Owner       string `json:"owner,omitempty"`
	Repo        string `json:"repo,omitempty"`
	ProjectPath string `json:"project_path,omitempty"`
	Provider    string `json:"provider"`
	WebURL      string `json:"web_url,omitempty"`
}

type GitProviderStatus struct {
	Provider         string `json:"provider"` // github | gitlab | gitee | gitcode | unknown | none
	Host             string `json:"host,omitempty"`
	Owner            string `json:"owner,omitempty"`
	Repo             string `json:"repo,omitempty"`
	ProjectPath      string `json:"project_path,omitempty"`
	Remote           string `json:"remote,omitempty"`
	RemoteURL        string `json:"remote_url,omitempty"`
	WebURL           string `json:"web_url,omitempty"`
	CLI              string `json:"cli,omitempty"`
	CLIInstalled     bool   `json:"cli_installed"`
	CLIAuthenticated bool   `json:"cli_authenticated"`
	TokenEnv         string `json:"token_env,omitempty"`
	Available        bool   `json:"available"`
	Method           string `json:"method,omitempty"` // cli | api
	Guidance         string `json:"guidance,omitempty"`
}

type GitRemoteResult struct {
	OK       bool   `json:"ok"`
	Action   string `json:"action"`
	Remote   string `json:"remote,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Message  string `json:"message"`
	Output   string `json:"output,omitempty"`
	UpToDate bool   `json:"up_to_date,omitempty"`
}

type GitCommitInfo struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
	Author  string `json:"author"`
	Date    string `json:"date"`
}

type GitFileDiffStat struct {
	Path      string `json:"path"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary,omitempty"`
}

type GitBranchCompare struct {
	Base           string            `json:"base"`
	Head           string            `json:"head"`
	BaseRef        string            `json:"base_ref"`
	HeadRef        string            `json:"head_ref"`
	MergeBase      string            `json:"merge_base,omitempty"`
	Ahead          int               `json:"ahead"`
	Behind         int               `json:"behind"`
	Commits        []GitCommitInfo   `json:"commits"`
	Files          []GitFileDiffStat `json:"files"`
	Additions      int               `json:"additions"`
	Deletions      int               `json:"deletions"`
	Diff           string            `json:"diff,omitempty"`
	DiffTruncated  bool              `json:"diff_truncated,omitempty"`
	FilesTruncated bool              `json:"files_truncated,omitempty"`
	Message        string            `json:"message,omitempty"`
}

type GitPRDraftOptions struct {
	Base   string `json:"base"`
	Head   string `json:"head"`
	Remote string `json:"remote"`
	Title  string `json:"title"`
	Body   string `json:"body"`
}

type GitPRDraft struct {
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Base     string            `json:"base"`
	Head     string            `json:"head"`
	Remote   string            `json:"remote,omitempty"`
	Provider GitProviderStatus `json:"provider"`
	Compare  GitBranchCompare  `json:"compare"`
}

type GitPRCreateResult struct {
	Created  bool   `json:"created"`
	Provider string `json:"provider"`
	Title    string `json:"title"`
	Base     string `json:"base"`
	Head     string `json:"head"`
	URL      string `json:"url,omitempty"`
	Number   int    `json:"number,omitempty"`
	Method   string `json:"method,omitempty"`
	Message  string `json:"message"`
}

const gitRemoteAuthGuide = "推荐在服务器上用 gh auth login（GitHub）或 glab auth login（GitLab）登录，或为服务配置环境变量令牌（GH_TOKEN / GITHUB_TOKEN、GITLAB_TOKEN / GLAB_TOKEN、GITEE_TOKEN、GITCODE_TOKEN），也可以改用 SSH 地址并配置 SSH Key；Badseed 不保存明文密码。"

// 测试可替换 provider API 基址，生产默认指向官方 API。
var (
	githubAPIBase    = "https://api.github.com"
	gitlabAPIBase    = "https://gitlab.com"
	giteeAPIBase     = "https://gitee.com"
	gitcodeAPIBase   = "https://api.gitcode.com"
	providerLookPath = exec.LookPath
)

func sanitizeRemoteURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if i := strings.Index(raw, "://"); i >= 0 {
		if u, err := url.Parse(raw); err == nil {
			u.User = nil
			return u.String()
		}
	}
	return raw
}

func parseRemoteLocation(raw string) (host, owner, repo, projectPath, provider, webURL string) {
	raw = sanitizeRemoteURL(raw)
	var p string
	if i := strings.Index(raw, "://"); i >= 0 {
		u, err := url.Parse(raw)
		if err != nil {
			return "", "", "", "", "unknown", ""
		}
		host = strings.ToLower(u.Hostname())
		p = strings.Trim(u.Path, "/")
	} else if at := strings.Index(raw, "@"); at >= 0 {
		rest := raw[at+1:]
		if colon := strings.Index(rest, ":"); colon > 0 {
			host = strings.ToLower(rest[:colon])
			p = strings.Trim(rest[colon+1:], "/")
		}
	} else if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, ".") || strings.HasPrefix(raw, "file://") {
		return "", "", "", "", "local", ""
	}
	if host == "" || p == "" {
		return host, "", "", "", "local", ""
	}
	p = strings.TrimSuffix(p, ".git")
	p = strings.Trim(p, "/")
	segs := make([]string, 0, 4)
	for _, s := range strings.Split(p, "/") {
		if s = strings.TrimSpace(s); s != "" {
			segs = append(segs, s)
		}
	}
	if len(segs) == 0 {
		return host, "", "", "", "local", ""
	}
	projectPath = strings.Join(segs, "/")
	repo = segs[len(segs)-1]
	switch {
	case host == "github.com" || host == "www.github.com":
		provider = "github"
		owner = segs[0]
		if len(segs) > 2 {
			owner = strings.Join(segs[:len(segs)-1], "/")
		}
	case host == "gitlab.com" || strings.Contains(host, "gitlab"):
		provider = "gitlab"
		if len(segs) >= 2 {
			owner = strings.Join(segs[:len(segs)-1], "/")
		}
	case host == "gitee.com" || strings.HasSuffix(host, ".gitee.com"):
		provider = "gitee"
		owner = segs[0]
	case host == "gitcode.com" || host == "api.gitcode.com" || host == "atomgit.com" || strings.HasSuffix(host, ".gitcode.com"):
		provider = "gitcode"
		owner = segs[0]
	default:
		provider = "unknown"
		if len(segs) >= 2 {
			owner = strings.Join(segs[:len(segs)-1], "/")
		}
	}
	if owner != "" && repo != "" {
		webURL = "https://" + host + "/" + owner + "/" + repo
	}
	return host, owner, repo, projectPath, provider, webURL
}

// GitRemotes 返回仓库远程列表（URL 中的账号密码/令牌会被移除，绝不回传凭据）。
func GitRemotes(root string) ([]GitRemote, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return nil, errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	res := GitRun(context.Background(), root, 15*time.Second, "remote", "-v")
	if res.ExitCode != 0 {
		return nil, errors.New(strings.TrimSpace(res.Output))
	}
	order := []string{}
	byName := map[string]*GitRemote{}
	for _, line := range strings.Split(res.Output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 3 {
			continue
		}
		name, rawURL, kind := fields[0], fields[1], strings.Trim(fields[2], "()")
		r, ok := byName[name]
		if !ok {
			r = &GitRemote{Name: name}
			byName[name] = r
			order = append(order, name)
		}
		if kind == "push" {
			r.PushURL = sanitizeRemoteURL(rawURL)
			continue
		}
		r.URL = sanitizeRemoteURL(rawURL)
		host, owner, repoName, projectPath, provider, webURL := parseRemoteLocation(rawURL)
		r.Host, r.Owner, r.Repo, r.ProjectPath, r.Provider, r.WebURL = host, owner, repoName, projectPath, provider, webURL
	}
	out := make([]GitRemote, 0, len(order))
	for _, name := range order {
		r := byName[name]
		if r.URL == "" && r.PushURL != "" {
			r.URL = r.PushURL
			host, owner, repoName, projectPath, provider, webURL := parseRemoteLocation(r.PushURL)
			r.Host, r.Owner, r.Repo, r.ProjectPath, r.Provider, r.WebURL = host, owner, repoName, projectPath, provider, webURL
		}
		out = append(out, *r)
	}
	return out, nil
}

func selectGitRemote(root, name string) (GitRemote, bool, error) {
	remotes, err := GitRemotes(root)
	if err != nil {
		return GitRemote{}, false, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		for _, r := range remotes {
			if r.Name == "origin" {
				return r, true, nil
			}
		}
		if len(remotes) > 0 {
			return remotes[0], true, nil
		}
		return GitRemote{}, false, nil
	}
	for _, r := range remotes {
		if r.Name == name {
			return r, true, nil
		}
	}
	return GitRemote{}, false, nil
}

func validRemoteName(name string) error {
	if name == "" {
		return errors.New("远程名称不能为空")
	}
	if len(name) > 64 || strings.HasPrefix(name, "-") {
		return errors.New("远程名称不合法")
	}
	for _, r := range name {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-') {
			return errors.New("远程名称只能包含字母、数字、点、下划线和横线")
		}
	}
	return nil
}

func clipGitOutput(out string, max int) string {
	out = strings.TrimSpace(out)
	if max <= 0 || len(out) <= max {
		return out
	}
	return ClipHeadTailUTF8(out, max)
}

func translateGitRemoteError(action, out string) error {
	raw := strings.TrimSpace(out)
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "could not resolve host") ||
		strings.Contains(low, "name or service not known") ||
		strings.Contains(low, "temporary failure in name resolution") ||
		strings.Contains(low, "network is unreachable") ||
		strings.Contains(low, "connection timed out") ||
		strings.Contains(low, "failed to connect"):
		return fmt.Errorf("%s失败：无法连接远程仓库（网络不可用或域名无法解析）。请检查远程地址与工作区网络策略（断网/白名单模式会拦截公网访问）。", action)
	case strings.Contains(low, "authentication failed") ||
		strings.Contains(low, "permission denied") ||
		strings.Contains(low, "publickey") ||
		strings.Contains(low, "could not read username") ||
		strings.Contains(low, "terminal prompts disabled") ||
		strings.Contains(low, "invalid username or token") ||
		strings.Contains(low, "repository not found") ||
		strings.Contains(low, "returned error: 401") ||
		strings.Contains(low, "returned error: 403"):
		return fmt.Errorf("%s失败：远程仓库认证失败或未配置凭据。%s", action, gitRemoteAuthGuide)
	case strings.Contains(low, "does not appear to be a git repository") || strings.Contains(low, "no such remote"):
		return fmt.Errorf("%s失败：远程仓库不存在或尚未配置。请先执行 git remote add origin <仓库地址>，再重试。", action)
	case strings.Contains(low, "diverged") || strings.Contains(low, "not possible to fast-forward") ||
		strings.Contains(low, "need to specify how to reconcile") || strings.Contains(low, "not possible to fast forward"):
		return fmt.Errorf("%s失败：本地分支与远程分支已分叉，未自动合并（拉取只允许快进）。请先查看分支差异，再手动合并或变基。", action)
	case strings.Contains(low, "conflict"):
		return fmt.Errorf("%s失败：合并出现冲突，请在工作区解决冲突后再提交。%s", action, clipGitOutput(raw, 500))
	}
	if raw == "" {
		return fmt.Errorf("%s失败", action)
	}
	return fmt.Errorf("%s失败：%s", action, clipGitOutput(raw, 800))
}

func currentGitBranch(root string) string {
	res := GitRun(context.Background(), root, 10*time.Second, "rev-parse", "--abbrev-ref", "HEAD")
	if res.ExitCode != 0 {
		return ""
	}
	return strings.TrimSpace(res.Output)
}

func upstreamRemoteAndBranch(upstream string) (string, string) {
	upstream = strings.TrimSpace(upstream)
	if upstream == "" {
		return "", ""
	}
	if i := strings.Index(upstream, "/"); i > 0 {
		return upstream[:i], upstream[i+1:]
	}
	return upstream, ""
}

// GitFetch 从远程获取最新引用（--prune），不修改工作区文件。
func GitFetch(ctx context.Context, root, remote string) (GitRemoteResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if repo, _ := ensureGitRepo(root); !repo {
		return GitRemoteResult{}, errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	remotes, err := GitRemotes(root)
	if err != nil {
		return GitRemoteResult{}, err
	}
	if len(remotes) == 0 {
		return GitRemoteResult{}, errors.New("当前仓库还没有配置远程仓库。请先在终端执行 `git remote add origin <仓库地址>`（SSH 或 HTTPS），再重试。")
	}
	remote = strings.TrimSpace(remote)
	if remote == "" {
		remote = "origin"
		if _, ok := func() (GitRemote, bool) {
			for _, r := range remotes {
				if r.Name == "origin" {
					return r, true
				}
			}
			return GitRemote{}, false
		}(); !ok {
			remote = remotes[0].Name
		}
	}
	if err := validRemoteName(remote); err != nil {
		return GitRemoteResult{}, err
	}
	found := false
	for _, r := range remotes {
		if r.Name == remote {
			found = true
			break
		}
	}
	if !found {
		return GitRemoteResult{}, fmt.Errorf("未找到远程仓库 %q；可先在终端执行 git remote add %s <仓库地址>", remote, remote)
	}
	res := GitRun(ctx, root, 90*time.Second, "fetch", "--prune", remote)
	if res.ExitCode != 0 {
		return GitRemoteResult{}, translateGitRemoteError("获取远程更新", res.Output)
	}
	out := clipGitOutput(res.Output, 1500)
	msg := "已从 " + remote + " 获取最新引用"
	if out == "" {
		msg = "已从 " + remote + " 获取最新引用（没有新的远程变更）"
	}
	return GitRemoteResult{OK: true, Action: "fetch", Remote: remote, Message: msg, Output: out}, nil
}

// GitPull 只做快进拉取（--ff-only），避免意外产生合并提交或半冲突状态。
func GitPull(ctx context.Context, root, remote, branch string) (GitRemoteResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if repo, _ := ensureGitRepo(root); !repo {
		return GitRemoteResult{}, errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	st := GitStatus(root)
	remotes, err := GitRemotes(root)
	if err != nil {
		return GitRemoteResult{}, err
	}
	if len(remotes) == 0 {
		return GitRemoteResult{}, errors.New("当前仓库还没有配置远程仓库。请先在终端执行 `git remote add origin <仓库地址>` 后再拉取。")
	}
	remote = strings.TrimSpace(remote)
	branch = strings.TrimSpace(branch)
	upRemote, upBranch := upstreamRemoteAndBranch(st.Upstream)
	if remote == "" {
		remote = upRemote
	}
	if remote == "" {
		remote = "origin"
	}
	if err := validRemoteName(remote); err != nil {
		return GitRemoteResult{}, err
	}
	found := false
	for _, r := range remotes {
		if r.Name == remote {
			found = true
			break
		}
	}
	if !found {
		return GitRemoteResult{}, fmt.Errorf("未找到远程仓库 %q", remote)
	}
	args := []string{"pull", "--ff-only"}
	if branch == "" {
		if remote == upRemote && upBranch != "" {
			branch = upBranch
		} else {
			branch = currentGitBranch(root)
		}
	}
	if branch == "" || branch == "HEAD" {
		return GitRemoteResult{}, errors.New("当前处于分离 HEAD 状态或无法确定分支名，请指定要拉取的分支")
	}
	if err := validBranchName(branch); err != nil {
		return GitRemoteResult{}, err
	}
	args = append(args, remote, branch)
	res := GitRun(ctx, root, 90*time.Second, args...)
	if res.ExitCode != 0 {
		return GitRemoteResult{}, translateGitRemoteError("拉取远程更新", res.Output)
	}
	low := strings.ToLower(res.Output)
	upToDate := strings.Contains(low, "already up to date") || strings.Contains(low, "already up-to-date") || strings.Contains(res.Output, "已经是最新")
	msg := "已快进拉取 " + remote + "/" + branch
	if upToDate {
		msg = "本地分支已是最新（" + remote + "/" + branch + "）"
	}
	return GitRemoteResult{OK: true, Action: "pull", Remote: remote, Branch: branch, Message: msg, Output: clipGitOutput(res.Output, 1500), UpToDate: upToDate}, nil
}

// GitPush 执行普通推送（绝不使用 --force）。调用方必须先完成用户确认。
func GitPush(ctx context.Context, root, remote, branch string, setUpstream bool) (GitRemoteResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if repo, _ := ensureGitRepo(root); !repo {
		return GitRemoteResult{}, errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	st := GitStatus(root)
	remotes, err := GitRemotes(root)
	if err != nil {
		return GitRemoteResult{}, err
	}
	if len(remotes) == 0 {
		return GitRemoteResult{}, errors.New("当前仓库还没有配置远程仓库。请先在终端执行 `git remote add origin <仓库地址>` 后再推送。")
	}
	remote = strings.TrimSpace(remote)
	branch = strings.TrimSpace(branch)
	upRemote, upBranch := upstreamRemoteAndBranch(st.Upstream)
	if remote == "" {
		remote = upRemote
	}
	if remote == "" {
		remote = "origin"
	}
	if branch == "" {
		if upBranch != "" {
			branch = upBranch
		} else {
			branch = st.Branch
		}
	}
	if branch == "" || branch == "HEAD" {
		return GitRemoteResult{}, errors.New("当前处于分离 HEAD 状态，请先切换到要推送的分支")
	}
	if err := validRemoteName(remote); err != nil {
		return GitRemoteResult{}, err
	}
	if err := validBranchName(branch); err != nil {
		return GitRemoteResult{}, err
	}
	found := false
	for _, r := range remotes {
		if r.Name == remote {
			found = true
			break
		}
	}
	if !found {
		return GitRemoteResult{}, fmt.Errorf("未找到远程仓库 %q", remote)
	}
	args := []string{"push"}
	if setUpstream || st.Upstream == "" {
		args = append(args, "-u")
	}
	args = append(args, remote, branch)
	res := GitRun(ctx, root, 120*time.Second, args...)
	if res.ExitCode != 0 {
		return GitRemoteResult{}, translateGitRemoteError("推送分支", res.Output)
	}
	out := clipGitOutput(res.Output, 1500)
	msg := "已推送 " + branch + " 到 " + remote
	if strings.Contains(strings.ToLower(out), "everything up-to-date") || strings.Contains(strings.ToLower(out), "everything up to date") {
		msg = "远程 " + remote + "/" + branch + " 已是最新，无需推送新提交"
	}
	return GitRemoteResult{OK: true, Action: "push", Remote: remote, Branch: branch, Message: msg, Output: out, UpToDate: strings.Contains(strings.ToLower(out), "up-to-date")}, nil
}

// ---- 分支对比 ----

func gitRevParseCommit(root, ref string) (string, bool) {
	res := GitRun(context.Background(), root, 10*time.Second, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if res.ExitCode != 0 {
		return "", false
	}
	sha := strings.TrimSpace(res.Output)
	if len(sha) > 12 {
		sha = sha[:12]
	}
	return sha, true
}

func validCompareRef(ref string) bool {
	if ref == "HEAD" || ref == "@" {
		return true
	}
	if !validBranchRe.MatchString(ref) || strings.Contains(ref, "..") || strings.HasSuffix(ref, "/") {
		return false
	}
	return true
}

func resolveCompareRef(root, ref, remote string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || !validCompareRef(ref) {
		return "", false
	}
	if _, ok := gitRevParseCommit(root, ref); ok {
		return ref, true
	}
	if !strings.Contains(ref, "/") && remote != "" && validRemoteName(remote) == nil {
		candidate := remote + "/" + ref
		if _, ok := gitRevParseCommit(root, candidate); ok {
			return candidate, true
		}
	}
	return "", false
}

func detectBaseRef(root, remote string) string {
	candidates := []string{"main", "master"}
	if remote != "" && validRemoteName(remote) == nil {
		candidates = append([]string{remote + "/main", remote + "/master", remote + "/HEAD"}, candidates...)
	}
	for _, c := range candidates {
		if _, ok := gitRevParseCommit(root, c); ok {
			return c
		}
	}
	return ""
}

// GitCompareBranches 对比 base...head（三点，基于 merge-base）并返回提交、文件统计与差异文本。
func GitCompareBranches(root, base, head, remote string) (GitBranchCompare, error) {
	if repo, _ := ensureGitRepo(root); !repo {
		return GitBranchCompare{}, errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	remote = strings.TrimSpace(remote)
	if remote == "" {
		remote = "origin"
	}
	base = strings.TrimSpace(base)
	head = strings.TrimSpace(head)
	if head == "" {
		head = currentGitBranch(root)
		if head == "" {
			head = "HEAD"
		}
	}
	baseRef, ok := resolveCompareRef(root, base, remote)
	if base == "" {
		baseRef = detectBaseRef(root, remote)
		ok = baseRef != ""
	} else if !ok {
		return GitBranchCompare{}, fmt.Errorf("找不到基线分支 %q；请检查分支名，或先 fetch 远程分支", base)
	}
	if !ok {
		return GitBranchCompare{}, errors.New("无法确定基线分支，请指定 base（例如 main 或 origin/main）")
	}
	headRef, ok := resolveCompareRef(root, head, remote)
	if !ok {
		return GitBranchCompare{}, fmt.Errorf("找不到对比分支 %q；请检查分支名，或先 fetch 远程分支", head)
	}
	mb := GitRun(context.Background(), root, 15*time.Second, "merge-base", baseRef, headRef)
	if mb.ExitCode != 0 {
		return GitBranchCompare{}, fmt.Errorf("分支 %s 与 %s 没有共同提交历史，无法对比", baseRef, headRef)
	}
	out := GitBranchCompare{
		Base: baseRef, Head: headRef, BaseRef: baseRef, HeadRef: headRef,
		MergeBase: strings.TrimSpace(strings.Split(strings.TrimSpace(mb.Output), "\n")[0]),
		Commits:   []GitCommitInfo{}, Files: []GitFileDiffStat{},
	}
	cnt := GitRun(context.Background(), root, 15*time.Second, "rev-list", "--left-right", "--count", baseRef+"..."+headRef)
	if cnt.ExitCode == 0 {
		parts := strings.Fields(strings.TrimSpace(cnt.Output))
		if len(parts) >= 2 {
			out.Behind, _ = strconv.Atoi(parts[0])
			out.Ahead, _ = strconv.Atoi(parts[1])
		}
	}
	// 提交列表（最多 50 条）
	lg := GitRun(context.Background(), root, 15*time.Second, "log", "--format=%h%x1f%s%x1f%an%x1f%ad", "--date=short", "-n", "50", baseRef+".."+headRef)
	if lg.ExitCode == 0 {
		for _, line := range strings.Split(strings.TrimRight(lg.Output, "\n"), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			parts := strings.Split(line, "\x1f")
			if len(parts) < 4 {
				continue
			}
			out.Commits = append(out.Commits, GitCommitInfo{Hash: parts[0], Subject: parts[1], Author: parts[2], Date: parts[3]})
		}
	}
	// 文件统计（最多返回 300 个文件，但总量统计全部）
	ns := GitRun(context.Background(), root, 20*time.Second, "diff", "--numstat", "--no-renames", baseRef+"..."+headRef)
	if ns.ExitCode == 0 {
		for _, line := range strings.Split(strings.TrimRight(ns.Output, "\n"), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			parts := strings.SplitN(line, "\t", 3)
			if len(parts) < 3 {
				continue
			}
			f := GitFileDiffStat{Path: parts[2]}
			if parts[0] == "-" || parts[1] == "-" {
				f.Binary = true
			} else {
				f.Additions, _ = strconv.Atoi(parts[0])
				f.Deletions, _ = strconv.Atoi(parts[1])
				out.Additions += f.Additions
				out.Deletions += f.Deletions
			}
			if len(out.Files) < 300 {
				out.Files = append(out.Files, f)
			} else {
				out.FilesTruncated = true
			}
		}
	}
	sort.SliceStable(out.Files, func(i, j int) bool { return out.Files[i].Path < out.Files[j].Path })
	df := GitRun(context.Background(), root, 30*time.Second, "diff", "--no-color", "--no-ext-diff", "--no-renames", baseRef+"..."+headRef)
	if df.ExitCode == 0 {
		out.Diff = ClipUTF8(df.Output, 180<<10)
		if len(df.Output) > 180<<10 {
			out.DiffTruncated = true
		}
	}
	if out.Ahead == 0 {
		out.Message = fmt.Sprintf("%s 相对 %s 没有新提交", headRef, baseRef)
	} else {
		out.Message = fmt.Sprintf("%s 相对 %s 领先 %d 个提交、落后 %d 个提交，共 %d 个文件变更", headRef, baseRef, out.Ahead, out.Behind, len(out.Files))
	}
	return out, nil
}

// ---- Provider 连接器状态 ----

func providerGuidance(provider string) string {
	switch provider {
	case "github":
		return "在服务器上执行 `gh auth login`（推荐，凭据由 gh 管理），或设置环境变量 `GH_TOKEN` / `GITHUB_TOKEN`。创建前请先把分支推送到远程；Badseed 不保存明文密码。"
	case "gitlab":
		return "在服务器上执行 `glab auth login`（推荐），或设置环境变量 `GITLAB_TOKEN` / `GLAB_TOKEN`；也可配置 SSH Key 推送。Badseed 不保存明文密码。"
	case "gitee":
		return "设置环境变量 `GITEE_TOKEN`（或 `GITEE_ACCESS_TOKEN`）为 Gitee 个人访问令牌（需要仓库写权限）并重启服务；推送建议配置 SSH Key。Badseed 不保存明文密码。"
	case "gitcode":
		return "设置环境变量 `GITCODE_TOKEN`（或 `GITCODE_ACCESS_TOKEN`）为 GitCode 个人访问令牌并重启服务；推送建议配置 SSH Key。Badseed 不保存明文密码。"
	case "unknown", "local":
		return "当前远程不在内置 GitHub / GitLab / Gitee / GitCode 连接器范围内；仍可生成并复制 PR/MR 草稿，手动推送后在网页创建。"
	default:
		return "当前仓库还没有配置远程仓库。可先用 `git remote add origin <仓库地址>` 配置；仍可生成 PR/MR 草稿文本。"
	}
}

func providerTokenEnv(provider string) (string, string) {
	var names []string
	switch provider {
	case "github":
		names = []string{"GH_TOKEN", "GITHUB_TOKEN"}
	case "gitlab":
		names = []string{"GITLAB_TOKEN", "GLAB_TOKEN"}
	case "gitee":
		names = []string{"GITEE_TOKEN", "GITEE_ACCESS_TOKEN"}
	case "gitcode":
		names = []string{"GITCODE_TOKEN", "GITCODE_ACCESS_TOKEN"}
	default:
		return "", ""
	}
	for _, n := range names {
		if v := strings.TrimSpace(os.Getenv(n)); v != "" {
			return n, v
		}
	}
	return "", ""
}

func runHostCommand(ctx context.Context, root, name string, args []string, timeout time.Duration) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	if root != "" {
		cmd.Dir = root
	}
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if cctx.Err() == context.DeadlineExceeded {
		return text, errors.New("命令执行超时")
	}
	if err != nil {
		if text != "" {
			return text, errors.New(clipGitOutput(text, 600))
		}
		return text, err
	}
	return text, nil
}

func providerCLIState(ctx context.Context, root, provider string) (cli string, installed, authenticated bool) {
	switch provider {
	case "github":
		cli = "gh"
	case "gitlab":
		cli = "glab"
	default:
		return "", false, false
	}
	if _, err := providerLookPath(cli); err != nil {
		return cli, false, false
	}
	installed = true
	var args []string
	if cli == "gh" {
		args = []string{"auth", "status"}
	} else {
		args = []string{"auth", "status"}
	}
	if _, err := runHostCommand(ctx, root, cli, args, 8*time.Second); err == nil {
		authenticated = true
	}
	return cli, installed, authenticated
}

func providerStatusForRemote(ctx context.Context, root string, remote GitRemote, requestedName string) GitProviderStatus {
	st := GitProviderStatus{
		Provider: remote.Provider, Host: remote.Host, Owner: remote.Owner, Repo: remote.Repo,
		ProjectPath: remote.ProjectPath, Remote: remote.Name, RemoteURL: remote.URL, WebURL: remote.WebURL,
	}
	if st.Provider == "" {
		st.Provider = "unknown"
	}
	switch st.Provider {
	case "github", "gitlab":
		st.CLI, st.CLIInstalled, st.CLIAuthenticated = providerCLIState(ctx, root, st.Provider)
	}
	envName, token := providerTokenEnv(st.Provider)
	st.TokenEnv = envName
	if st.CLIAuthenticated {
		st.Available = true
		st.Method = "cli"
		st.Guidance = ""
		return st
	}
	if token != "" {
		st.Available = true
		st.Method = "api"
		st.Guidance = ""
		return st
	}
	st.Available = false
	st.Guidance = providerGuidance(st.Provider)
	_ = requestedName
	return st
}

// GitConnectorStatus 检测当前仓库远程与可用凭据（仅检查状态，不返回任何令牌内容）。
func GitConnectorStatus(root, remote string) (GitProviderStatus, error) {
	repo, _ := ensureGitRepo(root)
	if !repo {
		return GitProviderStatus{}, errors.New("当前工作区还不是 Git 仓库，请先初始化")
	}
	r, ok, err := selectGitRemote(root, remote)
	if err != nil {
		return GitProviderStatus{}, err
	}
	if !ok {
		st := GitProviderStatus{Provider: "none", Remote: strings.TrimSpace(remote), Guidance: providerGuidance("none")}
		return st, nil
	}
	return providerStatusForRemote(context.Background(), root, r, remote), nil
}

// ---- PR/MR 草稿生成 ----

func prDraftBody(cmp GitBranchCompare, base, head string) string {
	var b strings.Builder
	b.WriteString("## 变更摘要\n\n")
	if len(cmp.Commits) == 0 {
		b.WriteString("- 暂无新提交\n")
	} else {
		limit := len(cmp.Commits)
		if limit > 8 {
			limit = 8
		}
		for i := 0; i < limit; i++ {
			fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(cmp.Commits[i].Subject))
		}
		if len(cmp.Commits) > limit {
			fmt.Fprintf(&b, "- …等共 %d 个提交\n", len(cmp.Commits))
		}
	}
	b.WriteString("\n## 主要改动\n\n")
	if len(cmp.Files) == 0 {
		b.WriteString("- 没有文件差异\n")
	} else {
		limit := len(cmp.Files)
		if limit > 20 {
			limit = 20
		}
		for i := 0; i < limit; i++ {
			f := cmp.Files[i]
			if f.Binary {
				fmt.Fprintf(&b, "- `%s`（二进制文件）\n", f.Path)
			} else {
				fmt.Fprintf(&b, "- `%s`（+%d / -%d）\n", f.Path, f.Additions, f.Deletions)
			}
		}
		if len(cmp.Files) > limit {
			fmt.Fprintf(&b, "- …等共 %d 个文件\n", len(cmp.Files))
		}
		fmt.Fprintf(&b, "\n共 %d 个文件变更，新增 %d 行，删除 %d 行。\n", len(cmp.Files), cmp.Additions, cmp.Deletions)
	}
	b.WriteString("\n## 分支信息\n\n")
	fmt.Fprintf(&b, "- 基线：`%s`\n", base)
	fmt.Fprintf(&b, "- 分支：`%s`\n", head)
	fmt.Fprintf(&b, "- 领先 %d 个提交，落后 %d 个提交\n", cmp.Ahead, cmp.Behind)
	b.WriteString("\n## 验证建议\n\n")
	b.WriteString("- [ ] 本地构建与测试通过\n")
	b.WriteString("- [ ] 关键路径手工回归\n")
	return b.String()
}

// GeneratePRDraft 根据分支对比生成确定性的 PR/MR 草稿，同时返回 provider 凭据状态与指引。
func GeneratePRDraft(root string, opts GitPRDraftOptions) (GitPRDraft, error) {
	remote := strings.TrimSpace(opts.Remote)
	if remote == "" {
		remote = "origin"
	}
	cmp, err := GitCompareBranches(root, opts.Base, opts.Head, remote)
	if err != nil {
		return GitPRDraft{}, err
	}
	if cmp.Ahead == 0 {
		return GitPRDraft{}, fmt.Errorf("分支 %s 相对 %s 没有新提交，无法生成 PR/MR 草稿", cmp.HeadRef, cmp.BaseRef)
	}
	st, err := GitConnectorStatus(root, remote)
	if err != nil {
		return GitPRDraft{}, err
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		if len(cmp.Commits) > 0 && strings.TrimSpace(cmp.Commits[0].Subject) != "" {
			title = strings.TrimSpace(cmp.Commits[0].Subject)
		} else {
			title = cmp.HeadRef + " → " + cmp.BaseRef
		}
	}
	if runes := []rune(title); len(runes) > 120 {
		title = string(runes[:120])
	}
	body := strings.TrimSpace(opts.Body)
	if body == "" {
		body = prDraftBody(cmp, cmp.BaseRef, cmp.HeadRef)
	}
	return GitPRDraft{
		Title: title, Body: body, Base: cmp.BaseRef, Head: cmp.HeadRef, Remote: remote,
		Provider: st, Compare: cmp,
	}, nil
}

// ---- Provider API / CLI 创建草稿 PR/MR（不保存凭据） ----

func providerLabel(provider string) string {
	switch provider {
	case "github":
		return "GitHub"
	case "gitlab":
		return "GitLab"
	case "gitee":
		return "Gitee"
	case "gitcode":
		return "GitCode"
	default:
		return provider
	}
}

func providerHTTPError(provider string, status int, body map[string]any, raw []byte) error {
	msg := ""
	for _, k := range []string{"message", "error", "error_description", "errors"} {
		if v, ok := body[k]; ok && v != nil {
			switch t := v.(type) {
			case string:
				msg = t
			default:
				if b, err := json.Marshal(t); err == nil {
					msg = string(b)
				}
			}
			if msg != "" {
				break
			}
		}
	}
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	msg = strings.ReplaceAll(msg, "\n", " ")
	if len([]rune(msg)) > 400 {
		msg = string([]rune(msg)[:400])
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	return fmt.Errorf("%s API 返回 %d：%s", providerLabel(provider), status, msg)
}

func providerPostJSON(ctx context.Context, provider, endpoint string, headers map[string]string, payload any, timeout time.Duration) (map[string]any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("构造 %s 请求失败", providerLabel(provider))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		// 错误里可能带查询参数中的 access_token，绝不直接回显 URL。
		return nil, fmt.Errorf("构造 %s 请求失败", providerLabel(provider))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Badseed")
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s API 请求失败（网络不可用或超时）", providerLabel(provider))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerHTTPError(provider, resp.StatusCode, body, raw)
	}
	if body == nil {
		body = map[string]any{}
	}
	return body, nil
}

func extractPRResult(resp map[string]any, st GitProviderStatus, base, head string) (url string, number int) {
	for _, k := range []string{"html_url", "web_url", "url"} {
		if v, ok := resp[k].(string); ok && strings.HasPrefix(v, "http") {
			url = v
			break
		}
	}
	for _, k := range []string{"number", "iid"} {
		switch v := resp[k].(type) {
		case float64:
			number = int(v)
		case int:
			number = v
		case string:
			if n, err := strconv.Atoi(v); err == nil {
				number = n
			}
		}
		if number > 0 {
			break
		}
	}
	if url == "" && number > 0 && st.WebURL != "" {
		switch st.Provider {
		case "github":
			url = st.WebURL + "/pull/" + strconv.Itoa(number)
		case "gitlab":
			url = st.WebURL + "/-/merge_requests/" + strconv.Itoa(number)
		case "gitee":
			url = st.WebURL + "/pulls/" + strconv.Itoa(number)
		case "gitcode":
			url = st.WebURL + "/merge_requests/" + strconv.Itoa(number)
		}
	}
	return url, number
}

func extractFirstURL(text string) string {
	for _, field := range strings.Fields(text) {
		i := strings.Index(field, "http://")
		if i < 0 {
			i = strings.Index(field, "https://")
		}
		if i >= 0 {
			u := strings.TrimRight(field[i:], ".,;:)]}>\"'")
			return u
		}
	}
	return ""
}

func createPRViaCLI(ctx context.Context, root string, st GitProviderStatus, title, body, base, head string) (string, error) {
	switch st.Provider {
	case "github":
		args := []string{"pr", "create", "--draft", "--base", base, "--head", head, "--title", title, "--body", body}
		out, err := runHostCommand(ctx, root, "gh", args, 90*time.Second)
		if err != nil {
			return "", fmt.Errorf("通过 gh 创建草稿 PR 失败：%s", clipGitOutput(out+" "+err.Error(), 700))
		}
		return extractFirstURL(out), nil
	case "gitlab":
		args := []string{"mr", "create", "--draft", "--source-branch", head, "--target-branch", base, "--title", title, "--description", body, "--yes"}
		out, err := runHostCommand(ctx, root, "glab", args, 90*time.Second)
		if err != nil {
			return "", fmt.Errorf("通过 glab 创建草稿 MR 失败：%s", clipGitOutput(out+" "+err.Error(), 700))
		}
		return extractFirstURL(out), nil
	default:
		return "", fmt.Errorf("该平台不支持通过 CLI 创建")
	}
}

func createPRViaAPI(ctx context.Context, st GitProviderStatus, token, title, body, base, head string) (string, int, error) {
	provider := st.Provider
	switch provider {
	case "github":
		endpoint := strings.TrimRight(githubAPIBase, "/") + "/repos/" + url.PathEscape(st.Owner) + "/" + url.PathEscape(st.Repo) + "/pulls"
		headers := map[string]string{
			"Authorization":        "Bearer " + token,
			"Accept":               "application/vnd.github+json",
			"X-GitHub-Api-Version": "2022-11-28",
		}
		payload := map[string]any{"title": title, "head": head, "base": base, "body": body, "draft": true}
		resp, err := providerPostJSON(ctx, provider, endpoint, headers, payload, 30*time.Second)
		if err != nil {
			return "", 0, err
		}
		u, n := extractPRResult(resp, st, base, head)
		return u, n, nil
	case "gitlab":
		baseURL := strings.TrimRight(gitlabAPIBase, "/")
		if st.Host != "" && st.Host != "gitlab.com" && gitlabAPIBase == "https://gitlab.com" {
			baseURL = "https://" + st.Host
		}
		projectPath := st.ProjectPath
		if projectPath == "" {
			projectPath = strings.Trim(st.Owner+"/"+st.Repo, "/")
		}
		endpoint := baseURL + "/api/v4/projects/" + url.PathEscape(projectPath) + "/merge_requests"
		headers := map[string]string{"PRIVATE-TOKEN": token}
		mrTitle := title
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(title)), "draft:") && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(title)), "draft ") {
			mrTitle = "Draft: " + title
		}
		payload := map[string]any{
			"source_branch": head, "target_branch": base, "title": mrTitle,
			"description": body, "remove_source_branch": false,
		}
		resp, err := providerPostJSON(ctx, provider, endpoint, headers, payload, 30*time.Second)
		if err != nil {
			return "", 0, err
		}
		u, n := extractPRResult(resp, st, base, head)
		return u, n, nil
	case "gitee":
		endpoint := strings.TrimRight(giteeAPIBase, "/") + "/api/v5/repos/" + url.PathEscape(st.Owner) + "/" + url.PathEscape(st.Repo) + "/pulls"
		payload := map[string]any{"access_token": token, "title": title, "head": head, "base": base, "body": body, "draft": true}
		resp, err := providerPostJSON(ctx, provider, endpoint, nil, payload, 30*time.Second)
		if err != nil {
			return "", 0, err
		}
		u, n := extractPRResult(resp, st, base, head)
		return u, n, nil
	case "gitcode":
		endpoint := strings.TrimRight(gitcodeAPIBase, "/") + "/api/v5/repos/" + url.PathEscape(st.Owner) + "/" + url.PathEscape(st.Repo) + "/pulls?access_token=" + url.QueryEscape(token)
		payload := map[string]any{"title": title, "head": head, "base": base, "body": body, "draft": true}
		resp, err := providerPostJSON(ctx, provider, endpoint, nil, payload, 30*time.Second)
		if err != nil {
			return "", 0, err
		}
		u, n := extractPRResult(resp, st, base, head)
		return u, n, nil
	default:
		return "", 0, fmt.Errorf("暂不支持通过 %s 自动创建 PR/MR", providerLabel(provider))
	}
}

// GitCreateDraftPR 在已配置凭据的 provider 上创建草稿 PR/MR；绝不保存密码/令牌，也不在响应中回显令牌。
func GitCreateDraftPR(ctx context.Context, root string, opts GitPRDraftOptions) (GitPRCreateResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	policy, err := EffectiveSandboxPolicy(ctx, root)
	if err != nil {
		return GitPRCreateResult{}, fmt.Errorf("读取工作区沙箱策略失败：%w", err)
	}
	if policy.Network != SandboxNetworkAllow {
		return GitPRCreateResult{}, fmt.Errorf("当前工作区网络策略为 %s，PR/MR 连接器需要允许联网（allow）模式；可在「助手 → 沙箱与资源限制」切换，或手动推送后到网页创建。", policy.Network)
	}
	draft, err := GeneratePRDraft(root, opts)
	if err != nil {
		return GitPRCreateResult{}, err
	}
	st := draft.Provider
	if st.Provider == "none" || st.Provider == "local" || st.Provider == "unknown" {
		return GitPRCreateResult{}, errors.New("无法自动创建 PR/MR：" + st.Guidance)
	}
	if !st.Available {
		return GitPRCreateResult{}, errors.New("未检测到 " + providerLabel(st.Provider) + " 凭据。" + st.Guidance)
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = draft.Title
	}
	body := strings.TrimSpace(opts.Body)
	if body == "" {
		body = draft.Body
	}
	base, head := draft.Base, draft.Head
	method := st.Method
	result := GitPRCreateResult{Provider: st.Provider, Title: title, Base: base, Head: head, Method: method}
	if method == "cli" {
		u, cerr := createPRViaCLI(ctx, root, st, title, body, base, head)
		if cerr == nil {
			result.Created, result.URL = true, u
			result.Message = "已通过 " + st.CLI + " 创建草稿 " + map[bool]string{true: "MR", false: "PR"}[st.Provider == "gitlab"]
			if u == "" {
				result.Message += "（未解析到链接，请到仓库页面查看）"
			}
			return result, nil
		}
		// CLI 失败时如果环境里还有令牌，自动回退 API；否则返回带配置指引的错误。
		if envName, token := providerTokenEnv(st.Provider); token != "" {
			u, n, aerr := createPRViaAPI(ctx, st, token, title, body, base, head)
			if aerr == nil {
				result.Method = "api"
				result.Created, result.URL, result.Number = true, u, n
				result.Message = "CLI 创建失败，已回退 " + envName + " API 创建草稿 PR/MR"
				if u == "" {
					result.Message += "（未解析到链接，请到仓库页面查看）"
				}
				return result, nil
			}
			return GitPRCreateResult{}, fmt.Errorf("%v；回退 API 也失败：%v", cerr, aerr)
		}
		return GitPRCreateResult{}, fmt.Errorf("%v。%s", cerr, providerGuidance(st.Provider))
	}
	envName, token := providerTokenEnv(st.Provider)
	if token == "" {
		return GitPRCreateResult{}, errors.New("未检测到 " + providerLabel(st.Provider) + " 凭据。" + st.Guidance)
	}
	u, n, err := createPRViaAPI(ctx, st, token, title, body, base, head)
	if err != nil {
		return GitPRCreateResult{}, fmt.Errorf("%v。%s", err, providerGuidance(st.Provider))
	}
	result.Created, result.URL, result.Number = true, u, n
	result.Message = "已通过 " + envName + " 环境变量创建草稿 PR/MR"
	if u == "" {
		result.Message += "（未解析到链接，请到仓库页面查看）"
	}
	return result, nil
}

// FormatBranchCompare 生成给智能体工具使用的可读分支对比摘要。
func FormatBranchCompare(cmp GitBranchCompare) string {
	var b strings.Builder
	fmt.Fprintf(&b, "分支对比：%s（基线）← %s（分支）\n", cmp.BaseRef, cmp.HeadRef)
	fmt.Fprintf(&b, "领先 %d 个提交，落后 %d 个提交；%d 个文件，+%d / -%d\n", cmp.Ahead, cmp.Behind, len(cmp.Files), cmp.Additions, cmp.Deletions)
	if len(cmp.Commits) > 0 {
		b.WriteString("\n提交：\n")
		for i, c := range cmp.Commits {
			if i >= 15 {
				fmt.Fprintf(&b, "…还有 %d 个提交\n", len(cmp.Commits)-i)
				break
			}
			fmt.Fprintf(&b, "- %s %s（%s，%s）\n", c.Hash, c.Subject, c.Author, c.Date)
		}
	}
	if len(cmp.Files) > 0 {
		b.WriteString("\n文件：\n")
		for i, f := range cmp.Files {
			if i >= 30 {
				fmt.Fprintf(&b, "…还有 %d 个文件\n", len(cmp.Files)-i)
				break
			}
			if f.Binary {
				fmt.Fprintf(&b, "- %s（二进制）\n", f.Path)
			} else {
				fmt.Fprintf(&b, "- %s（+%d / -%d）\n", f.Path, f.Additions, f.Deletions)
			}
		}
	}
	if strings.TrimSpace(cmp.Diff) != "" {
		b.WriteString("\n差异：\n")
		b.WriteString(ClipUTF8(cmp.Diff, 12000))
		if !strings.HasSuffix(cmp.Diff, "\n") {
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// 保留 utf8 导入检查，防止后续截断函数改动时忘记多字节处理。
var _ = utf8.RuneStart
