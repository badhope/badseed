package remote_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/remote"
	"badseed.local/internal/remote/sshtest"
)

func TestSecretEncryptRoundTripAndWrongKey(t *testing.T) {
	enc, err := remote.EncryptSecret("app-secret", "my-ssh-password")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(enc, "my-ssh-password") || !strings.HasPrefix(enc, "v1:") {
		t.Fatalf("ciphertext leaked or malformed: %q", enc)
	}
	got, err := remote.DecryptSecret("app-secret", enc)
	if err != nil || got != "my-ssh-password" {
		t.Fatalf("decrypt = %q, %v", got, err)
	}
	if _, err := remote.DecryptSecret("other-secret", enc); err == nil {
		t.Fatal("decrypt with wrong key should fail")
	}
	empty, err := remote.EncryptSecret("app-secret", "  ")
	if err != nil || empty != "" {
		t.Fatalf("empty secret should stay empty: %q %v", empty, err)
	}
}

func TestProbeHostKeyAndDialVerification(t *testing.T) {
	root := t.TempDir()
	srv := sshtest.Start(t, root, "deploy", "pw-secret")
	fp, kt, err := remote.ProbeHostKey(context.Background(), "127.0.0.1", srv.Port, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if fp != srv.Fingerprint || kt != srv.KeyType {
		t.Fatalf("probe = %s/%s, want %s/%s", fp, kt, srv.Fingerprint, srv.KeyType)
	}
	spec := remote.ConnSpec{Host: "127.0.0.1", Port: srv.Port, Username: "deploy", AuthType: "password", HostKey: fp, HostKeyType: kt}
	client, err := remote.Dial(context.Background(), spec, "pw-secret", "", remote.DialOptions{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	_ = client.Close()

	bad := spec
	bad.HostKey = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if _, err := remote.Dial(context.Background(), bad, "pw-secret", "", remote.DialOptions{Timeout: 3 * time.Second}); !errors.Is(err, remote.ErrHostKeyMismatch) {
		t.Fatalf("want host key mismatch, got %v", err)
	}
	if _, err := remote.Dial(context.Background(), spec, "wrong", "", remote.DialOptions{Timeout: 3 * time.Second}); err == nil {
		t.Fatal("wrong password should fail")
	}
	// 公钥认证
	privPEM, _ := sshtest.ClientKey(t)
	keySpec := spec
	keySpec.AuthType = "key"
	kc, err := remote.Dial(context.Background(), keySpec, privPEM, "", remote.DialOptions{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("key auth failed: %v", err)
	}
	_ = kc.Close()
}

func TestRemoteFilesExecAndPreview(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "hello.txt"), "hello remote")
	mustWrite(t, filepath.Join(root, "sub", "nested.txt"), "nested")
	mustWrite(t, filepath.Join(root, "big.bin"), strings.Repeat("x", 2048))
	srv := sshtest.Start(t, root, "deploy", "pw-secret")
	spec := remote.ConnSpec{Host: "127.0.0.1", Port: srv.Port, Username: "deploy", AuthType: "password", HostKey: srv.Fingerprint, HostKeyType: srv.KeyType}
	client, err := remote.Dial(context.Background(), spec, "pw-secret", "", remote.DialOptions{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// 路径穿越必须拒绝
	if _, _, err := remote.CleanRemotePath(root, "../outside"); !errors.Is(err, remote.ErrPathOutsideRoot) {
		t.Fatalf("traversal should fail, got %v", err)
	}
	if _, _, err := remote.CleanRemotePath(root, "sub/../../etc"); !errors.Is(err, remote.ErrPathOutsideRoot) {
		t.Fatalf("nested traversal should fail, got %v", err)
	}
	entries, _, _, err := client.ListDir(root, "")
	if err != nil {
		t.Fatal(err)
	}
	foundFile := false
	foundDir := false
	for _, e := range entries {
		if e.Name == "hello.txt" && !e.IsDir {
			foundFile = true
		}
		if e.Name == "sub" && e.IsDir {
			foundDir = true
		}
	}
	if !foundFile || !foundDir {
		t.Fatalf("list entries missing expected files: %+v", entries)
	}
	data, rel, err := client.ReadFile(root, "hello.txt", 1024)
	if err != nil || string(data) != "hello remote" || rel != "hello.txt" {
		t.Fatalf("read = %q %q %v", data, rel, err)
	}
	if _, _, err := client.ReadFile(root, "big.bin", 1024); !errors.Is(err, remote.ErrTooLarge) {
		t.Fatalf("want too large, got %v", err)
	}
	// 符号链接不能作为访问或写入通道逃出根目录
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "secret.txt"), "outside-secret")
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := client.ListDir(root, "escape"); err == nil {
		t.Fatal("listing through symlink should be rejected")
	}
	if _, _, err := client.ReadFile(root, "escape/secret.txt", 1024); err == nil {
		t.Fatal("reading through symlink should be rejected")
	}
	if _, err := client.WriteFile(root, "escape/new.txt", []byte("x")); err == nil {
		t.Fatal("writing through symlink should be rejected")
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); err == nil {
		t.Fatal("write escaped remote root via symlink")
	}
	if _, err := client.WriteFile(root, "new/dir/out.txt", []byte("written over sftp")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "new", "dir", "out.txt"))
	if err != nil || string(got) != "written over sftp" {
		t.Fatalf("written file = %q %v", got, err)
	}

	res, err := client.Exec(context.Background(), root, "printf hi; printf err >&2; exit 3", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "hi" || res.Stderr != "err" || res.ExitCode != 3 {
		t.Fatalf("exec result = %+v", res)
	}
	res, err = client.Exec(context.Background(), root, "sleep 2", 150*time.Millisecond)
	if err != nil || !res.TimedOut {
		t.Fatalf("timeout exec = %+v %v", res, err)
	}

	// 远程 HTTP 端口经由 SSH direct-tcpip 代理；请求不能带 Badseed Cookie，响应 Set-Cookie 不能透传
	var gotPath, gotQuery, gotCookie string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotCookie = r.URL.Path, r.URL.RawQuery, r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Set-Cookie", "remote=1; Path=/")
		_, _ = w.Write([]byte("preview-ok"))
	}))
	defer upstream.Close()
	port := upstream.Listener.Addr().(*net.TCPAddr).Port
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://badseed.local/api/projects/p1/remote/preview/"+strconv.Itoa(port)+"/hello?x=1", nil)
	req.Header.Set("Cookie", "bs_session=top-secret")
	req.Header.Set("Accept", "text/plain")
	prefix := "/api/projects/p1/remote/preview/" + strconv.Itoa(port)
	remote.ProxyRemoteHTTP(client, port, rec, req, prefix)
	if rec.Code != 200 || rec.Body.String() != "preview-ok" {
		t.Fatalf("preview response = %d %q", rec.Code, rec.Body.String())
	}
	if gotPath != "/hello" || gotQuery != "x=1" {
		t.Fatalf("upstream got path=%q query=%q", gotPath, gotQuery)
	}
	if gotCookie != "" {
		t.Fatalf("badseed cookie leaked to remote service: %q", gotCookie)
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("remote Set-Cookie must not leak into badseed origin: %q", rec.Header().Get("Set-Cookie"))
	}
}

func mustWrite(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
