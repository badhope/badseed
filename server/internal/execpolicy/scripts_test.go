package execpolicy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePolicyScript(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScriptBodyDenyRules(t *testing.T) {
	root := t.TempDir()
	writePolicyScript(t, root, "scripts/danger.sh", "#!/usr/bin/env bash\nset -e\nrm -rf /\n")
	p, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{
		"bash scripts/danger.sh",
		"bash -x ./scripts/danger.sh",
		"sh -- scripts/danger.sh",
		"source scripts/danger.sh",
		". ./scripts/danger.sh",
	} {
		d := p.Evaluate(cmd)
		if d.Action != "deny" {
			t.Errorf("Evaluate(%q) = %+v, want deny from script body", cmd, d)
			continue
		}
		if !strings.Contains(d.Rule, "script:scripts/danger.sh") {
			t.Errorf("Evaluate(%q) rule = %q, want script path", cmd, d.Rule)
		}
	}
}

func TestScriptBodyAskAndSafeScript(t *testing.T) {
	root := t.TempDir()
	writePolicyScript(t, root, "scripts/ask.sh", "#!/bin/bash\nset -e\ngit push origin main\n")
	writePolicyScript(t, root, "scripts/safe.sh", "#!/bin/bash\necho hello\nls -la\n")
	p, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	d := p.Evaluate("bash scripts/ask.sh")
	if d.Action != "ask" || !strings.Contains(d.Rule, "script:scripts/ask.sh") {
		t.Fatalf("脚本内 git push 应升为 ask：%+v", d)
	}
	// 外层 bash 脚本调用原本就需要确认，但安全正文不能误判为 deny。
	if d := p.Evaluate("bash scripts/safe.sh"); d.Action != "ask" {
		t.Fatalf("安全脚本仍应遵循外层确认策略：%+v", d)
	}
	// 脚本内普通命令不应影响只读语法检查。
	if d := p.Evaluate("bash -n scripts/ask.sh"); d.Action == "deny" {
		t.Fatalf("bash -n 只做语法检查，不应读取正文拒绝：%+v", d)
	}
}

func TestNestedScriptInspection(t *testing.T) {
	root := t.TempDir()
	writePolicyScript(t, root, "scripts/wrapper.sh", "#!/bin/bash\nsource ./inner.sh\n")
	writePolicyScript(t, root, "scripts/inner.sh", "#!/bin/bash\nrm -rf ~\n")
	p, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	d := p.Evaluate("bash scripts/wrapper.sh")
	if d.Action != "deny" {
		t.Fatalf("嵌套脚本中的 deny 应被拒绝：%+v", d)
	}
	if !strings.Contains(d.Rule, "script:scripts/inner.sh") {
		t.Fatalf("应指出实际命中脚本：%+v", d)
	}
}

func TestScriptSyntaxErrorRequiresApproval(t *testing.T) {
	root := t.TempDir()
	writePolicyScript(t, root, "scripts/broken.sh", "if then\n")
	p, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	d := p.Evaluate("bash scripts/broken.sh")
	if d.Action != "ask" || d.Rule != "script-parse-error" {
		t.Fatalf("语法错误脚本应要求确认：%+v", d)
	}
}

func TestScriptInspectionAvoidsOutsideWorkspaceAndSymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.sh")
	if err := os.WriteFile(outside, []byte("#!/bin/bash\nrm -rf /\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writePolicyScript(t, root, "scripts/link.sh", "#!/bin/bash\necho hi\n")
	// 用相对路径越界，检查不会读取宿主机上的脚本正文。
	p, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if d := p.Evaluate("bash ../outside.sh"); d.Action != "ask" {
		t.Fatalf("工作区外脚本应由静态 ask 兜底，不应被读取为 deny：%+v", d)
	}
	// 工作区内符号链接也按非正规脚本处理，要求确认而不是跟随链接读取。
	link := filepath.Join(root, "scripts", "linked.sh")
	if err := os.Remove(filepath.Join(root, "scripts", "link.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前环境不支持符号链接：%v", err)
	}
	if d := p.Evaluate("bash scripts/linked.sh"); d.Action != "ask" || d.Rule != "script-non-regular" {
		t.Fatalf("符号链接脚本应要求确认：%+v", d)
	}
}

func TestScriptInvocationsParseOptions(t *testing.T) {
	cases := []struct {
		cmd  string
		want []string
	}{
		{"bash script.sh", []string{"script.sh"}},
		{"bash -x -o pipefail script.sh", []string{"script.sh"}},
		{"sh -c 'echo hi'", nil},
		{"bash -n script.sh", nil},
		{"source ./a.sh && . b.sh", []string{"./a.sh", "b.sh"}},
		{"bash \"$SCRIPT\"", nil},
	}
	for _, c := range cases {
		got := scriptInvocations(c.cmd)
		if len(got) != len(c.want) {
			t.Errorf("scriptInvocations(%q) = %v, want %v", c.cmd, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("scriptInvocations(%q) = %v, want %v", c.cmd, got, c.want)
			}
		}
	}
}
