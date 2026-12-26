package remote_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"badseed.local/internal/remote"
	"badseed.local/internal/remote/sshtest"
	"badseed.local/internal/workspace"
)

func TestSyncPullPushConflictsAndForce(t *testing.T) {
	remoteRoot := t.TempDir()
	mustWrite(t, filepath.Join(remoteRoot, "a.txt"), "remote-a")
	mustWrite(t, filepath.Join(remoteRoot, "dir", "b.txt"), "remote-b")
	mustWrite(t, filepath.Join(remoteRoot, ".git", "config"), "skip-git")
	mustWrite(t, filepath.Join(remoteRoot, "node_modules", "x.js"), "skip-node")
	srv := sshtest.Start(t, remoteRoot, "deploy", "pw")
	spec := remote.ConnSpec{Host: "127.0.0.1", Port: srv.Port, Username: "deploy", AuthType: "password", HostKey: srv.Fingerprint, HostKeyType: srv.KeyType}
	client, err := remote.Dial(context.Background(), spec, "pw", "", remote.DialOptions{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	localRoot := t.TempDir()

	// 演练不写本地
	res, err := client.SyncPull(context.Background(), remoteRoot, localRoot, "rc-test", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed != 2 || !res.DryRun {
		t.Fatalf("pull dry run = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(localRoot, "a.txt")); err == nil {
		t.Fatal("dry-run pull must not write local files")
	}

	// 实际拉取
	res, err = client.SyncPull(context.Background(), remoteRoot, localRoot, "rc-test", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed != 2 || len(res.Conflicts) != 0 {
		t.Fatalf("pull = %+v", res)
	}
	b, _ := os.ReadFile(filepath.Join(localRoot, "a.txt"))
	if string(b) != "remote-a" {
		t.Fatalf("pulled a = %q", b)
	}
	if _, err := os.Stat(filepath.Join(localRoot, ".git")); err == nil {
		t.Fatal("skipped directories must not be pulled")
	}
	if _, err := os.Stat(filepath.Join(localRoot, ".badseed", "remote-manifest.json")); err != nil {
		t.Fatalf("manifest missing: %v", err)
	}
	// 再拉一次无变化
	res, err = client.SyncPull(context.Background(), remoteRoot, localRoot, "rc-test", false, false)
	if err != nil || res.Changed != 0 {
		t.Fatalf("second pull = %+v %v", res, err)
	}

	// 本地修改 -> push 演练只计划，不修改远程
	mustWrite(t, filepath.Join(localRoot, "a.txt"), "local-a")
	res, err = client.SyncPush(context.Background(), remoteRoot, localRoot, "rc-test", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed != 1 || !res.DryRun || len(res.Files) != 1 || res.Files[0] != "a.txt" {
		t.Fatalf("push dry run = %+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(remoteRoot, "a.txt")); string(b) != "remote-a" {
		t.Fatalf("dry-run push modified remote: %q", b)
	}

	// 实际 push
	res, err = client.SyncPush(context.Background(), remoteRoot, localRoot, "rc-test", false, false)
	if err != nil || res.Changed != 1 {
		t.Fatalf("push = %+v %v", res, err)
	}
	if b, _ := os.ReadFile(filepath.Join(remoteRoot, "a.txt")); string(b) != "local-a" {
		t.Fatalf("remote a after push = %q", b)
	}

	// 双方都修改 -> push 冲突，force 才覆盖
	mustWrite(t, filepath.Join(localRoot, "a.txt"), "local-a2")
	mustWrite(t, filepath.Join(remoteRoot, "a.txt"), "remote-conflict")
	res, err = client.SyncPush(context.Background(), remoteRoot, localRoot, "rc-test", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Path != "a.txt" || res.Changed != 0 {
		t.Fatalf("push conflict = %+v", res)
	}
	res, err = client.SyncPush(context.Background(), remoteRoot, localRoot, "rc-test", false, true)
	if err != nil || res.Changed != 1 {
		t.Fatalf("force push = %+v %v", res, err)
	}
	if b, _ := os.ReadFile(filepath.Join(remoteRoot, "a.txt")); string(b) != "local-a2" {
		t.Fatalf("force push remote a = %q", b)
	}

	// 双方都修改 -> pull 冲突，force 才覆盖本地
	mustWrite(t, filepath.Join(localRoot, "a.txt"), "local-a3")
	mustWrite(t, filepath.Join(remoteRoot, "a.txt"), "remote-a3")
	res, err = client.SyncPull(context.Background(), remoteRoot, localRoot, "rc-test", false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Path != "a.txt" || res.Changed != 0 {
		t.Fatalf("pull conflict = %+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(localRoot, "a.txt")); string(b) != "local-a3" {
		t.Fatalf("non-forced pull overwrote local: %q", b)
	}
	res, err = client.SyncPull(context.Background(), remoteRoot, localRoot, "rc-test", false, true)
	if err != nil || res.Changed != 1 || len(res.Conflicts) != 0 {
		t.Fatalf("force pull = %+v %v", res, err)
	}
	if b, _ := os.ReadFile(filepath.Join(localRoot, "a.txt")); string(b) != "remote-a3" {
		t.Fatalf("force pull local a = %q", b)
	}

	// 新文件互通
	mustWrite(t, filepath.Join(remoteRoot, "c.txt"), "remote-c")
	res, err = client.SyncPull(context.Background(), remoteRoot, localRoot, "rc-test", false, false)
	if err != nil || res.Changed != 1 {
		t.Fatalf("pull new file = %+v %v", res, err)
	}
	mustWrite(t, filepath.Join(localRoot, "d.txt"), "local-d")
	// 自动种入的内置技能不应被推送；用户自建/修改过的技能文件仍可同步。
	if err := workspace.SeedBuiltinSkills(localRoot); err != nil {
		t.Fatal(err)
	}
	res, err = client.SyncPush(context.Background(), remoteRoot, localRoot, "rc-test", false, false)
	if err != nil || res.Changed != 1 {
		t.Fatalf("push new file = %+v %v", res, err)
	}
	if b, _ := os.ReadFile(filepath.Join(remoteRoot, "d.txt")); string(b) != "local-d" {
		t.Fatalf("remote d = %q", b)
	}
	if _, err := os.Stat(filepath.Join(remoteRoot, "skills")); err == nil {
		t.Fatal("builtin seeded skills must not be pushed to remote")
	}
}
