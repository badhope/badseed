package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStrictSandboxBlocksWithoutBubblewrap(t *testing.T) {
	if SandboxAvailable() {
		t.Skip("当前环境有 bubblewrap，严格阻断路径不适用")
	}
	t.Setenv("BS_SANDBOX_STRICT", "1")
	t.Setenv("BS_SANDBOX", "")
	if got := SandboxMode(); got != "blocked-no-bwrap" {
		t.Fatalf("SandboxMode()=%q，期望 blocked-no-bwrap", got)
	}
	root := t.TempDir()
	marker := filepath.Join(root, "should-not-exist")
	cmd, sandboxed := SandboxedCommand(context.Background(), root, "/bin/sh", []string{"-c", "touch " + marker}, nil)
	if sandboxed {
		t.Fatal("无 bwrap 时不应标记为 sandboxed")
	}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "严格模式已拒绝执行") {
		t.Fatalf("严格模式应拒绝执行并给出说明：err=%v out=%q", err, out)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("严格模式下用户命令不应被执行")
	}
}

func TestSandboxedCommandStripsServerEnv(t *testing.T) {
	t.Setenv("BADSEED_SECRET_TOKEN", "must-not-leak")
	root := t.TempDir()
	cmd, _ := SandboxedCommand(context.Background(), root, "/usr/bin/env", nil, []string{"CUSTOM_FLAG=ok"})
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("env 执行失败：%v %s", err, out)
	}
	text := string(out)
	if strings.Contains(text, "BADSEED_SECRET_TOKEN") || strings.Contains(text, "must-not-leak") {
		t.Fatalf("子进程不应继承服务端环境变量：%s", text)
	}
	for _, want := range []string{"CUSTOM_FLAG=ok", "BADSEED_WORKSPACE=" + root, "PATH="} {
		if !strings.Contains(text, want) {
			t.Errorf("缺少预期环境变量 %q：%s", want, text)
		}
	}
}
