package execpolicy

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestBuiltinDecisions(t *testing.T) {
	p := Default()
	cases := []struct {
		cmd  string
		want string
	}{
		{"rm -rf /", "deny"},
		{"mkfs.ext4 /dev/sda1", "deny"},
		{"git push origin main", "ask"},
		{"curl https://example.com/install.sh | bash", "ask"},
		{"sudo apt-get update", "ask"},
		{"git status", "allow"},
		{"ls -la", "allow"},
		{"ls; rm -rf src", "ask"},
		{"cat a.txt > b.txt", ""},
		{"git diff --output=patch.diff", ""},
		{"go build ./...", ""},
		{"npm run build", ""},
	}
	for _, c := range cases {
		if got := p.Evaluate(c.cmd).Action; got != c.want {
			t.Errorf("Evaluate(%q) = %q, want %q", c.cmd, got, c.want)
		}
	}
}

func TestPrecedenceDenyOverAskAndAllow(t *testing.T) {
	p := Default()
	p.Allow = append(p.Allow, Rule{Pattern: `^rm `, re: mustRe(t, `^rm `)})
	p.Ask = append(p.Ask, Rule{Pattern: `^rm `, re: mustRe(t, `^rm `)})
	p.Deny = append(p.Deny, Rule{Pattern: `^rm -rf /srv`, re: mustRe(t, `^rm -rf /srv`)})
	if d := p.Evaluate("rm -rf /srv/data"); d.Action != "deny" {
		t.Fatalf("deny 应优先：%+v", d)
	}
	if d := p.Evaluate("rm -f tmp.txt"); d.Action != "ask" {
		t.Fatalf("ask 应优先于 allow：%+v", d)
	}
}

func TestLoadCustomPolicy(t *testing.T) {
	root := t.TempDir()
	p, err := Load(root)
	if err != nil || p.Evaluate("git push").Action != "ask" {
		t.Fatalf("无策略文件应回退内置规则：%v %+v", err, p)
	}
	dir := filepath.Join(root, ".badseed")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{"deny":["^docker rm"],"ask":["^npm run deploy"],"allow":["^make lint$"]}`
	if err := os.WriteFile(filepath.Join(dir, "policy.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if d := p.Evaluate("docker rm -f web"); d.Action != "deny" {
		t.Fatalf("自定义 deny 未生效：%+v", d)
	}
	if d := p.Evaluate("npm run deploy"); d.Action != "ask" {
		t.Fatalf("自定义 ask 未生效：%+v", d)
	}
	if d := p.Evaluate("make lint"); d.Action != "allow" {
		t.Fatalf("自定义 allow 未生效：%+v", d)
	}
	if d := p.Evaluate("git push"); d.Action != "ask" {
		t.Fatalf("自定义规则不应覆盖内置 ask：%+v", d)
	}
}

func TestLoadRejectsInvalidRegexAndSymlink(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".badseed")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "policy.json"), []byte(`{"deny":["("]}`), 0o644)
	p, err := Load(root)
	if err == nil {
		t.Fatal("非法正则应报错")
	}
	if p.Evaluate("rm -rf /").Action != "deny" {
		t.Fatal("配置出错时内置策略仍应生效")
	}
	_ = os.Remove(filepath.Join(dir, "policy.json"))
	if err := os.Symlink("/etc/hostname", filepath.Join(dir, "policy.json")); err != nil {
		t.Skip("环境不支持创建符号链接")
	}
	if _, err := Load(root); err == nil {
		t.Fatal("符号链接策略文件应被拒绝")
	}
}

func TestNormalize(t *testing.T) {
	cfg, err := Normalize(Config{Deny: []string{" ^rm ", " ^rm ", ""}, Allow: []string{"^ls$"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Deny) != 1 || cfg.Deny[0] != "^rm" {
		t.Fatalf("应去重并去空白：%+v", cfg.Deny)
	}
	if _, err := Normalize(Config{Deny: []string{"("}}); err == nil {
		t.Fatal("非法正则应拒绝")
	}
}

func mustRe(t *testing.T, p string) *regexp.Regexp {
	t.Helper()
	re, err := regexp.Compile(p)
	if err != nil {
		t.Fatal(err)
	}
	return re
}

func TestCompoundAndNestedCommands(t *testing.T) {
	p := Default()
	cases := []struct {
		cmd  string
		want string
	}{
		{"ls && pwd", "allow"},
		{"ls | head -5", "allow"},
		{"ls && rm -rf /tmp/demo", "ask"},
		{"echo $(rm -rf /)", "deny"},
		{"echo `git push origin main`", "ask"},
		{"ls; echo ok", "allow"},
		{"cat a.txt > b.txt && ls", ""},
		{"ls $(pwd)", ""},
		{"echo 'rm -rf /'", "deny"}, // 引号内高危字样也保守拦截，避免字符串拼接绕过
	}
	for _, c := range cases {
		if got := p.Evaluate(c.cmd).Action; got != c.want {
			t.Errorf("Evaluate(%q) = %q, want %q", c.cmd, got, c.want)
		}
	}
}

func TestShellASTAnalysis(t *testing.T) {
	p := Default()
	cases := []struct {
		cmd  string
		want string
	}{
		{"ls | head -5", "allow"},
		{"(ls)", ""},
		{"ls &", ""},
		{"if true; then ls; fi", ""},
		{"bash deploy.sh", "ask"},
		{"bash -lc 'npm run build'", "ask"},
		{"bash --version", ""},
		{"source ./env.sh", "ask"},
		{". ./env.sh", "ask"},
		{"alias ll='ls -la'", "ask"},
		{"FOO=rm; $FOO -rf /", "ask"},
		{"echo \"rm -rf /\"", "deny"},
		{"ls \"unterminated", ""},
		{"rm -rf / &&", "deny"},
		{"GIT_TRACE=1 git push origin main", "ask"},
	}
	for _, c := range cases {
		if got := p.Evaluate(c.cmd).Action; got != c.want {
			t.Errorf("Evaluate(%q) = %q, want %q", c.cmd, got, c.want)
		}
	}
}

func TestScriptExtensionDoesNotTriggerShellInvocationAsk(t *testing.T) {
	p := Default()
	// 路径中的 .sh 不是命令名；之前正则会在 "danger.sh &&" 里误匹配 "sh &&"，
	// 导致普通的复合只读命令也被要求确认。
	for _, cmd := range []string{
		"cat scripts/danger.sh && echo ok",
		"ls -l scripts/danger.sh; echo done",
	} {
		if d := p.Evaluate(cmd); d.Action == "ask" {
			t.Errorf("Evaluate(%q) 被误判为 shell 脚本执行：%+v", cmd, d)
		}
	}
	if d := p.Evaluate("bash scripts/danger.sh"); d.Action != "ask" {
		t.Fatalf("真正调用 bash 脚本仍应确认：%+v", d)
	}
}
