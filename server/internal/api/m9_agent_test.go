package api

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/remote"
	"badseed.local/internal/remote/sshtest"
	"badseed.local/internal/store"
	"badseed.local/internal/workspace"
)

func setupBoundRemoteProject(t *testing.T) (*API, *store.Store, store.User, store.Project, *sshtest.Server, string) {
	t.Helper()
	a, st, u := newV99TestAPI(t)
	remoteRoot := t.TempDir()
	_ = os.WriteFile(filepath.Join(remoteRoot, "remote.txt"), []byte("remote-content"), 0o644)
	srv := sshtest.Start(t, remoteRoot, "deploy", "pw")
	cipher, err := remote.EncryptSecret(a.cfg.Secret, "pw")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := st.CreateRemoteConnection(store.RemoteConnection{
		UserID: u.ID, Name: "测试主机", Protocol: "ssh", Host: "127.0.0.1", Port: srv.Port, Username: "deploy",
		AuthType: "password", SecretCipher: cipher, HostKey: srv.Fingerprint, HostKeyType: srv.KeyType, DefaultRoot: remoteRoot,
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProject(u.ID, "远程智能体项目")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectRemote(u.ID, p.ID, conn.ID, remoteRoot); err != nil {
		t.Fatal(err)
	}
	p, _ = st.GetProject(u.ID, p.ID)
	localRoot := projectDirRoot(workspace.Root(a.cfg.DataDir, u.ID), p.Dir)
	if err := os.MkdirAll(localRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	return a, st, u, p, srv, localRoot
}

func TestM9RemoteAgentToolAndApproval(t *testing.T) {
	a, _, u, p, srv, localRoot := setupBoundRemoteProject(t)
	_ = p
	// 定义：可写模式包含 remote，只读模式不含 remote
	hasRemote := func(defs []agentToolDef) bool {
		for _, d := range defs {
			if d.Function["name"] == "remote" {
				return true
			}
		}
		return false
	}
	if !hasRemote(a.agentToolDefsFor(false, true)) {
		t.Fatal("writable agent defs should include remote")
	}
	if hasRemote(a.agentToolDefsFor(true, false)) {
		t.Fatal("read-only agent defs should not include remote")
	}
	// 审批：读操作不确认，写/执行/实际推送必须确认
	if toolNeedsApprovalForArgs("confirm", "remote", map[string]any{"action": "status"}) || toolNeedsApprovalForArgs("confirm", "remote", map[string]any{"action": "read"}) {
		t.Fatal("remote status/read should not require approval")
	}
	for _, action := range []string{"write", "exec", "pull", "push"} {
		if !toolNeedsApprovalForArgs("auto", "remote", map[string]any{"action": action}) {
			t.Fatalf("remote %s must always require approval", action)
		}
	}

	out := a.execAgentToolForUser(context.Background(), u, localRoot, "remote", map[string]any{"action": "status"}, "c1")
	if out.IsError || !strings.Contains(out.Output, "远程根目录") || !strings.Contains(out.Output, "127.0.0.1") {
		t.Fatalf("status = %+v", out)
	}
	out = a.execAgentToolForUser(context.Background(), u, localRoot, "remote", map[string]any{"action": "list"}, "c2")
	if out.IsError || !strings.Contains(out.Output, "remote.txt") {
		t.Fatalf("list = %+v", out)
	}
	out = a.execAgentToolForUser(context.Background(), u, localRoot, "remote", map[string]any{"action": "read", "path": "remote.txt"}, "c3")
	if out.IsError || out.Output != "remote-content" {
		t.Fatalf("read = %+v", out)
	}
	out = a.execAgentToolForUser(context.Background(), u, localRoot, "remote", map[string]any{"action": "exec", "command": "printf agent-remote"}, "c4")
	if out.IsError || !strings.Contains(out.Output, "agent-remote") || !strings.Contains(out.Output, "退出码：0") {
		t.Fatalf("exec = %+v", out)
	}
	out = a.execAgentToolForUser(context.Background(), u, localRoot, "remote", map[string]any{"action": "write", "path": "agent/w.txt", "content": "hello"}, "c5")
	if out.IsError {
		t.Fatalf("write = %+v", out)
	}
	if b, err := os.ReadFile(filepath.Join(srv.Root, "agent", "w.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("remote agent write not persisted: %q %v", b, err)
	}
	out = a.execAgentToolForUser(context.Background(), u, localRoot, "remote", map[string]any{"action": "pull"}, "c6")
	if out.IsError || !strings.Contains(out.Output, "拉取写入") && !strings.Contains(out.Output, "拉取计划写入") {
		t.Fatalf("pull = %+v", out)
	}
	if b, err := os.ReadFile(filepath.Join(localRoot, "remote.txt")); err != nil || string(b) != "remote-content" {
		t.Fatalf("pull did not write local: %q %v", b, err)
	}
	// 本地新增 -> push 默认只演练
	_ = os.WriteFile(filepath.Join(localRoot, "from-agent.txt"), []byte("agent-push"), 0o644)
	out = a.execAgentToolForUser(context.Background(), u, localRoot, "remote", map[string]any{"action": "push"}, "c7")
	if out.IsError || !strings.Contains(out.Output, "演练结果") {
		t.Fatalf("default push should dry-run = %+v", out)
	}
	if _, err := os.Stat(filepath.Join(srv.Root, "from-agent.txt")); err == nil {
		t.Fatal("default push wrote remote")
	}
	out = a.execAgentToolForUser(context.Background(), u, localRoot, "remote", map[string]any{"action": "push", "dry_run": false}, "c8")
	if out.IsError {
		t.Fatalf("push actual = %+v", out)
	}
	if b, err := os.ReadFile(filepath.Join(srv.Root, "from-agent.txt")); err != nil || string(b) != "agent-push" {
		t.Fatalf("push actual remote = %q %v", b, err)
	}
	// 未绑定远程的项目返回清晰错误
	plain, _ := a.st.CreateProject(u.ID, "本地项目")
	_ = workspace.EnsureRoot(projectDirRoot(workspace.Root(a.cfg.DataDir, u.ID), plain.Dir))
	plainRoot := projectDirRoot(workspace.Root(a.cfg.DataDir, u.ID), plain.Dir)
	out = a.execAgentToolForUser(context.Background(), u, plainRoot, "remote", map[string]any{"action": "status"}, "c9")
	if !out.IsError || !strings.Contains(out.Output, "没有绑定远程") {
		t.Fatalf("unbound project = %+v", out)
	}
	_ = time.Now()
	_ = fmt.Sprint()
}
