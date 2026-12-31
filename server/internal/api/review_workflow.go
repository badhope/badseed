package api

import (
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

type reviewDiffInput struct {
	Path   string
	Status string
	Diff   string
}

type reviewFinding struct {
	Path       string `json:"path"`
	Line       int    `json:"line,omitempty"`
	Severity   string `json:"severity"` // high | medium | low
	Code       string `json:"code"`
	Message    string `json:"message"`
	Evidence   string `json:"evidence,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
}

type reviewFile struct {
	Path             string          `json:"path"`
	Status           string          `json:"status"`
	Additions        int             `json:"additions"`
	Deletions        int             `json:"deletions"`
	Risk             string          `json:"risk"` // high | medium | low
	RiskLabel        string          `json:"risk_label"`
	Score            int             `json:"score"`
	Reasons          []string        `json:"reasons"`
	Findings         []reviewFinding `json:"findings"`
	PatchSuggestions []string        `json:"patch_suggestions"`
}

type reviewSummary struct {
	Files          int `json:"files"`
	High           int `json:"high"`
	Medium         int `json:"medium"`
	Low            int `json:"low"`
	Additions      int `json:"additions"`
	Deletions      int `json:"deletions"`
	FindingsHigh   int `json:"findings_high"`
	FindingsMedium int `json:"findings_medium"`
	FindingsLow    int `json:"findings_low"`
}

type reviewReport struct {
	GeneratedAt  string          `json:"generated_at"`
	Source       string          `json:"source"` // task | project
	TaskID       string          `json:"task_id,omitempty"`
	ProjectID    string          `json:"project_id,omitempty"`
	Risk         string          `json:"risk"`
	RiskLabel    string          `json:"risk_label"`
	Summary      reviewSummary   `json:"summary"`
	Files        []reviewFile    `json:"files"`
	Findings     []reviewFinding `json:"findings"`
	TestCommands []string        `json:"test_commands"`
	Notes        []string        `json:"notes"`
	// 审查只给建议和证据，不会自动修改、提交或合并代码；合并决定始终由人确认。
	RequiresHumanMerge bool `json:"requires_human_merge"`
}

type reviewLine struct {
	no   int
	text string
}

var reviewSensitivePath = regexp.MustCompile(`(?i)(^|/)(auth|security|login|session|password|passwd|secret|token|billing|pay|payment|sandbox|execpolicy|remote|permission|policy|crypto|migrations?|deploy)(/|\.|_|-|$)`)
var reviewConfigPath = regexp.MustCompile(`(?i)(package\.json|package-lock\.json|go\.mod|go\.sum|Dockerfile|docker-compose|\.ya?ml$|\.toml$|\.env|config\.|/config/)`)

type reviewRule struct {
	Code       string
	Re         *regexp.Regexp
	Severity   string
	Message    string
	Suggestion string
}

var reviewRules = []reviewRule{
	{"dynamic-eval", regexp.MustCompile(`\beval\s*\(|new\s+Function\s*\(`), "high", "新增动态代码执行，恶意或不可信输入可导致任意代码执行", "改用显式解析、固定命令映射或白名单，避免拼接后执行"},
	{"secret-log", regexp.MustCompile(`(?i)((log\.|fmt\.Print|console\.log|println).*(password|passwd|secret|token|api[_-]?key|authorization)|(password|passwd|secret|token|api[_-]?key|authorization).*(log\.|fmt\.Print|console\.log|println))`), "high", "疑似把凭据或令牌写入日志", "删除日志中的敏感字段，或只打印脱敏后的标识"},
	{"sql-concat", regexp.MustCompile(`(?i)(select|insert|update|delete).*(%s|%v|"\s*\+\s*|\+\s*")`), "high", "疑似 SQL 字符串拼接，存在注入风险", "改用参数化查询/预编译占位符，不拼接用户输入"},
	{"chmod-777", regexp.MustCompile(`chmod\s+0?777|0o777`), "high", "放宽到 0777 权限会扩大攻击面", "改为最小必要权限（如 0644/0755）并按需限定目录"},
	{"bulk-delete", regexp.MustCompile(`\b(RemoveAll|remove_all|rmtree)\s*\(`), "medium", "新增递归删除，路径错误时可能误删重要文件", "先校验目标必须位于允许根目录内，并补失败/边界测试"},
	{"subprocess", regexp.MustCompile(`\bexec\.Command\s*\(|child_process|subprocess\.(run|Popen|call)\s*\(`), "medium", "新增外部命令执行，需确认参数不可由不可信输入控制", "固定可执行文件与参数白名单，禁止 shell 拼接，并补超时与错误处理"},
	{"xss-sink", regexp.MustCompile(`\.innerHTML\s*=|dangerouslySetInnerHTML|v-html\s*=`), "medium", "直接写入 HTML 可能引入 XSS", "改用文本节点/受控渲染，必要时先做严格白名单消毒"},
	{"http-default-client", regexp.MustCompile(`\bhttp\.(Get|Post|Head)\s*\(`), "low", "使用默认 HTTP 客户端，缺少显式超时", "改用带 Timeout 的 http.Client，并处理非 2xx 与响应体关闭"},
	{"ignored-error", regexp.MustCompile(`^\s*_\s*=\s*\w+.*\(|catch\s*\([^)]*\)\s*\{\s*\}`), "low", "忽略了错误返回值或吞掉异常", "显式处理错误；确实可忽略时在行尾注释原因"},
	{"todo-marker", regexp.MustCompile(`(?i)\b(TODO|FIXME|HACK)\b`), "low", "遗留 TODO/FIXME/HACK 标记", "在合并前补实现、建跟踪项或移除标记"},
}

func reviewRiskLabel(risk string) string {
	switch risk {
	case "high":
		return "高风险"
	case "medium":
		return "中风险"
	default:
		return "低风险"
	}
}

func parseUnifiedAddedLines(diff string) (added []reviewLine, additions, deletions int) {
	lineNo := 0
	for _, ln := range strings.Split(diff, "\n") {
		if strings.HasPrefix(ln, "@@") {
			// @@ -old,count +new,count @@
			if i := strings.Index(ln, "+"); i >= 0 {
				rest := ln[i+1:]
				end := strings.IndexAny(rest, ", ")
				if end > 0 {
					rest = rest[:end]
				}
				if n, err := strconv.Atoi(rest); err == nil {
					lineNo = n
				}
			}
			continue
		}
		if strings.HasPrefix(ln, "+++") || strings.HasPrefix(ln, "---") {
			continue
		}
		switch {
		case strings.HasPrefix(ln, "+"):
			additions++
			added = append(added, reviewLine{no: lineNo, text: strings.TrimPrefix(ln, "+")})
			lineNo++
		case strings.HasPrefix(ln, "-"):
			deletions++
		case strings.HasPrefix(ln, " "):
			lineNo++
		}
	}
	return
}

func analyzeOneReviewFile(in reviewDiffInput) reviewFile {
	rf := reviewFile{Path: in.Path, Status: in.Status, Findings: []reviewFinding{}, Reasons: []string{}, PatchSuggestions: []string{}}
	added, additions, deletions := parseUnifiedAddedLines(in.Diff)
	rf.Additions, rf.Deletions = additions, deletions
	score := 0
	addReason := func(reason string) {
		for _, r := range rf.Reasons {
			if r == reason {
				return
			}
		}
		rf.Reasons = append(rf.Reasons, reason)
	}
	if reviewSensitivePath.MatchString(in.Path) {
		score += 40
		addReason("涉及鉴权/安全/计费/远程执行等敏感路径")
	} else if reviewConfigPath.MatchString(in.Path) {
		score += 15
		addReason("涉及依赖、配置或部署文件")
	}
	total := additions + deletions
	if total > 120 {
		score += 30
		addReason(fmt.Sprintf("改动较大（+%d/-%d 行）", additions, deletions))
	} else if total > 40 {
		score += 15
		addReason(fmt.Sprintf("改动中等（+%d/-%d 行）", additions, deletions))
	}
	seen := map[string]bool{}
	for _, al := range added {
		for _, rule := range reviewRules {
			if !rule.Re.MatchString(al.text) {
				continue
			}
			key := rule.Code + ":" + strconv.Itoa(al.no) + ":" + al.text
			if seen[key] {
				continue
			}
			seen[key] = true
			ev := strings.TrimSpace(al.text)
			if len([]rune(ev)) > 240 {
				ev = string([]rune(ev)[:240]) + "…"
			}
			rf.Findings = append(rf.Findings, reviewFinding{
				Path: in.Path, Line: al.no, Severity: rule.Severity, Code: rule.Code,
				Message: rule.Message, Evidence: ev, Suggestion: rule.Suggestion,
			})
			switch rule.Severity {
			case "high":
				score += 35
				addReason("命中高风险规则：" + rule.Code)
			case "medium":
				score += 15
				addReason("命中中风险规则：" + rule.Code)
			default:
				score += 4
			}
			rf.PatchSuggestions = append(rf.PatchSuggestions, fmt.Sprintf("%s:%d [%s] 当前：%s\n建议：%s", in.Path, al.no, rule.Code, ev, rule.Suggestion))
		}
	}
	isTest := strings.Contains(strings.ToLower(in.Path), "test") || strings.Contains(filepath.Base(in.Path), "_test.")
	if !isTest && total > 0 && !strings.HasSuffix(strings.ToLower(in.Path), ".md") {
		score += 5
		addReason("变更未包含测试文件，需确认已有测试覆盖")
	}
	if score >= 40 {
		rf.Risk = "high"
	} else if score >= 15 {
		rf.Risk = "medium"
	} else {
		rf.Risk = "low"
	}
	rf.RiskLabel = reviewRiskLabel(rf.Risk)
	rf.Score = score
	if len(rf.PatchSuggestions) > 6 {
		rf.PatchSuggestions = rf.PatchSuggestions[:6]
	}
	return rf
}

func reviewTestCommandsForFiles(files []reviewFile) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(cmd string) {
		if !seen[cmd] {
			seen[cmd] = true
			out = append(out, cmd)
		}
	}
	for _, f := range files {
		if len(f.Findings) == 0 && f.Additions == 0 && f.Deletions == 0 {
			continue
		}
		switch strings.ToLower(filepath.Ext(f.Path)) {
		case ".go":
			add("go test ./...")
			add("go vet ./...")
		case ".ts", ".tsx", ".js", ".jsx":
			add("npm run typecheck")
			add("npm test")
		case ".py":
			add("python -m pytest")
		case ".rs":
			add("cargo test")
		case ".java", ".kt":
			add("mvn test")
		}
	}
	return out
}

func analyzeReviewDiffs(source, id string, inputs []reviewDiffInput) reviewReport {
	rep := reviewReport{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339), Source: source,
		Files: []reviewFile{}, Findings: []reviewFinding{}, TestCommands: []string{}, Notes: []string{},
		RequiresHumanMerge: true,
	}
	if source == "task" {
		rep.TaskID = id
	} else {
		rep.ProjectID = id
	}
	for _, in := range inputs {
		rf := analyzeOneReviewFile(in)
		rep.Files = append(rep.Files, rf)
		rep.Findings = append(rep.Findings, rf.Findings...)
		rep.Summary.Additions += rf.Additions
		rep.Summary.Deletions += rf.Deletions
		switch rf.Risk {
		case "high":
			rep.Summary.High++
		case "medium":
			rep.Summary.Medium++
		default:
			rep.Summary.Low++
		}
	}
	rep.Summary.Files = len(rep.Files)
	for _, f := range rep.Findings {
		switch f.Severity {
		case "high":
			rep.Summary.FindingsHigh++
		case "medium":
			rep.Summary.FindingsMedium++
		default:
			rep.Summary.FindingsLow++
		}
	}
	if rep.Summary.FindingsHigh > 0 || rep.Summary.High > 0 {
		rep.Risk = "high"
	} else if rep.Summary.FindingsMedium > 0 || rep.Summary.Medium > 0 {
		rep.Risk = "medium"
	} else {
		rep.Risk = "low"
	}
	rep.RiskLabel = reviewRiskLabel(rep.Risk)
	rep.TestCommands = reviewTestCommandsForFiles(rep.Files)
	if len(rep.Files) == 0 {
		rep.Notes = append(rep.Notes, "没有可审查的改动")
	}
	rep.Notes = append(rep.Notes, "确定性预检只给风险分级、逐文件意见与建议，是否合并仍由人工确认。")
	sort.SliceStable(rep.Findings, func(i, j int) bool {
		rank := map[string]int{"high": 0, "medium": 1, "low": 2}
		if rank[rep.Findings[i].Severity] != rank[rep.Findings[j].Severity] {
			return rank[rep.Findings[i].Severity] < rank[rep.Findings[j].Severity]
		}
		if rep.Findings[i].Path != rep.Findings[j].Path {
			return rep.Findings[i].Path < rep.Findings[j].Path
		}
		return rep.Findings[i].Line < rep.Findings[j].Line
	})
	return rep
}

// handleProjectReviewAnalyze 对项目工作区未提交的 Git 差异做同样的确定性审查预检。
// 请求体要么带 project_id，要么走 /api/projects/{id}/review/analyze 路径参数。
func (a *API) handleProjectReviewAnalyze(w http.ResponseWriter, r *http.Request, u store.User) {
	if pid := strings.TrimSpace(r.PathValue("id")); pid != "" {
		a.analyzeProjectReview(w, u, pid)
		return
	}
	var in struct {
		ProjectID string `json:"project_id"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	pid := strings.TrimSpace(in.ProjectID)
	if pid == "" {
		writeErr(w, 400, "缺少 project_id")
		return
	}
	a.analyzeProjectReview(w, u, pid)
}

func (a *API) analyzeProjectReview(w http.ResponseWriter, u store.User, pid string) {
	proj, err := a.st.GetProject(u.ID, pid)
	if err != nil {
		writeErr(w, 404, "项目不存在")
		return
	}
	workdir := ""
	if proj.Dir != "" {
		workdir, _ = cleanProjectRelDir(proj.Dir)
	}
	root := projectDirRoot(workspace.Root(a.cfg.DataDir, u.ID), workdir)
	diff, err := workspace.GitDiff(root, "", false)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	inputs := splitGitDiffByFile(diff)
	rep := analyzeReviewDiffs("project", proj.ID, inputs)
	writeJSON(w, 200, rep)
}

func splitGitDiffByFile(diff string) []reviewDiffInput {
	diff = strings.ReplaceAll(diff, "\r\n", "\n")
	if strings.TrimSpace(diff) == "" {
		return nil
	}
	out := []reviewDiffInput{}
	chunks := strings.Split(diff, "diff --git ")
	for _, ch := range chunks[1:] {
		lines := strings.Split(ch, "\n")
		if len(lines) == 0 {
			continue
		}
		header := strings.TrimSpace(lines[0])
		fields := strings.Fields(header)
		path := ""
		status := "modified"
		if len(fields) >= 2 {
			path = strings.TrimPrefix(fields[1], "b/")
			if strings.TrimPrefix(fields[1], "b/") == "/dev/null" {
				path = strings.TrimPrefix(fields[0], "a/")
			}
		}
		for _, ln := range lines[1:] {
			if strings.HasPrefix(ln, "new file mode") {
				status = "added"
			} else if strings.HasPrefix(ln, "deleted file mode") {
				status = "deleted"
			} else if strings.HasPrefix(ln, "rename to ") {
				status = "renamed"
				path = strings.TrimSpace(strings.TrimPrefix(ln, "rename to "))
			}
		}
		if path == "" {
			continue
		}
		out = append(out, reviewDiffInput{Path: path, Status: status, Diff: "diff --git " + ch})
	}
	return out
}
