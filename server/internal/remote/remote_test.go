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

func TestRemotePTYInteractiveAndResize(t *testing.T) {
	root := t.TempDir()
	srv := sshtest.Start(t, root, "deploy", "pw")
	spec := remote.ConnSpec{Host: "127.0.0.1", Port: srv.Port, Username: "deploy", AuthType: "password", HostKey: srv.Fingerprint, HostKeyType: srv.KeyType}
	client, err := remote.Dial(context.Background(), spec, "pw", "", remote.DialOptions{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ps, err := client.StartPTY(root, "", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer ps.Close()
	out := make(chan string, 64)
	go func() {
		defer close(out)
		buf := make([]byte, 4096)
		for {
			n, er := ps.Read(buf)
			if n > 0 {
				out <- string(buf[:n])
			}
			if er != nil {
				return
			}
		}
	}()
	waitFor := func(want string) {
		t.Helper()
		var acc string
		deadline := time.After(6 * time.Second)
		for {
			if strings.Contains(acc, want) {
				return
			}
			select {
			case chunk, ok := <-out:
				if !ok {
					if strings.Contains(acc, want) {
						return
					}
					t.Fatalf("PTY closed before output %q; got %q", want, acc)
				}
				acc += chunk
			case <-deadline:
				t.Fatalf("timeout waiting for PTY output %q; got %q", want, acc)
			}
		}
	}
	if _, err := ps.Write([]byte("printf 'PTY_READY_7788\\n'\n")); err != nil {
		t.Fatal(err)
	}
	waitFor("PTY_READY_7788")
	if err := ps.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.Write([]byte("stty size\n")); err != nil {
		t.Fatal(err)
	}
	waitFor("30 100")
	if _, err := ps.Write([]byte("exit\n")); err != nil {
		t.Fatal(err)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- ps.Wait() }()
	select {
	case err := <-waitDone:
		if code := ps.ExitCode(err); code != 0 {
			t.Fatalf("PTY exit code = %d (err=%v)", code, err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("timeout waiting for PTY exit")
	}
}

func writeFakeRuntimeWrappers(t *testing.T) (binDir, logPath string) {
	t.Helper()
	binDir = t.TempDir()
	logPath = filepath.Join(t.TempDir(), "runtime.log")
	docker := `#!/bin/sh
printf 'docker %s\n' "$*" >> "$FAKE_RT_LOG"
if [ "$1" = "exec" ]; then shift; fi
while [ $# -gt 0 ]; do
  case "$1" in
    -i|-it|-t) shift ;;
    *) break ;;
  esac
done
[ $# -ge 1 ] || exit 127
shift
if [ "$1" = "sh" ] && [ "$2" = "-lc" ]; then shift 2; exec sh -lc "$1"; fi
if [ "$1" = "sh" ] && [ "$2" = "-c" ]; then shift 2; exec sh -c "$1"; fi
if [ "$1" = "sh" ]; then shift; exec sh "$@"; fi
echo "fake docker unsupported: $*" >&2; exit 127
`
	wsl := `#!/bin/sh
printf 'wsl.exe %s\n' "$*" >> "$FAKE_RT_LOG"
if [ "$1" = "-d" ]; then shift 2; fi
if [ "$1" = "--" ]; then shift; fi
if [ "$1" = "sh" ] && [ "$2" = "-lc" ]; then shift 2; exec sh -lc "$1"; fi
if [ "$1" = "sh" ] && [ "$2" = "-c" ]; then shift 2; exec sh -c "$1"; fi
echo "fake wsl unsupported: $*" >&2; exit 127
`
	if err := os.WriteFile(filepath.Join(binDir, "docker"), []byte(docker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "wsl.exe"), []byte(wsl), 0o755); err != nil {
		t.Fatal(err)
	}
	return binDir, logPath
}

func TestRuntimeDockerAndWSLExecTransport(t *testing.T) {
	binDir, logPath := writeFakeRuntimeWrappers(t)
	for _, tc := range []struct {
		name, runtime, target string
	}{
		{"docker", "docker", "demo-container"},
		{"wsl", "wsl", "Ubuntu-22.04"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			mustWrite(t, filepath.Join(root, "a.txt"), "runtime-a")
			mustWrite(t, filepath.Join(root, "dir", "b.txt"), "runtime-b")
			srv := sshtest.Start(t, root, "deploy", "pw")
			srv.Env = []string{"PATH=" + binDir + ":" + os.Getenv("PATH"), "FAKE_RT_LOG=" + logPath}
			spec := remote.ConnSpec{
				Host: "127.0.0.1", Port: srv.Port, Username: "deploy", AuthType: "password",
				HostKey: srv.Fingerprint, HostKeyType: srv.KeyType,
				Runtime: tc.runtime, RuntimeTarget: tc.target,
			}
			client, err := remote.Dial(context.Background(), spec, "pw", "", remote.DialOptions{Timeout: 3 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()

			// Exec 走运行时包装
			res, err := client.Exec(context.Background(), root, "printf 'rt-ok'", 5*time.Second)
			if err != nil || res.Stdout != "rt-ok" || res.ExitCode != 0 {
				t.Fatalf("runtime exec = %+v %v", res, err)
			}
			// 列目录/读/写
			entries, _, _, err := client.ListDir(root, "")
			if err != nil || len(entries) < 2 {
				t.Fatalf("runtime list = %+v %v", entries, err)
			}
			data, _, err := client.ReadFile(root, "a.txt", 1024)
			if err != nil || string(data) != "runtime-a" {
				t.Fatalf("runtime read = %q %v", data, err)
			}
			if _, err := client.WriteFile(root, "sub/new.txt", []byte("runtime-write")); err != nil {
				t.Fatalf("runtime write: %v", err)
			}
			if b, _ := os.ReadFile(filepath.Join(root, "sub", "new.txt")); string(b) != "runtime-write" {
				t.Fatalf("runtime write content = %q", b)
			}
			// 符号链接逃逸仍被拒绝
			outside := t.TempDir()
			mustWrite(t, filepath.Join(outside, "secret.txt"), "outside")
			if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := client.ListDir(root, "escape"); err == nil {
				t.Fatal("runtime list through symlink should fail")
			}
			if _, _, err := client.ReadFile(root, "escape/secret.txt", 1024); err == nil {
				t.Fatal("runtime read through symlink should fail")
			}
			if _, err := client.WriteFile(root, "escape/evil.txt", []byte("x")); err == nil {
				t.Fatal("runtime write through symlink should fail")
			}
			// 同步：拉取/推送 + 冲突保护沿用共享逻辑
			local := t.TempDir()
			pres, err := client.SyncPull(context.Background(), root, local, "rc-"+tc.name, false, false)
			if err != nil || pres.Changed < 2 {
				t.Fatalf("runtime pull = %+v %v", pres, err)
			}
			if b, _ := os.ReadFile(filepath.Join(local, "dir", "b.txt")); string(b) != "runtime-b" {
				t.Fatalf("runtime pulled b = %q", b)
			}
			mustWrite(t, filepath.Join(local, "a.txt"), "runtime-a-local")
			ppres, err := client.SyncPush(context.Background(), root, local, "rc-"+tc.name, true, false)
			if err != nil || ppres.Changed != 1 {
				t.Fatalf("runtime push dry = %+v %v", ppres, err)
			}
			if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "runtime-a" {
				t.Fatal("runtime push dry-run modified remote")
			}
			ppres, err = client.SyncPush(context.Background(), root, local, "rc-"+tc.name, false, false)
			if err != nil || ppres.Changed != 1 {
				t.Fatalf("runtime push = %+v %v", ppres, err)
			}
			if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "runtime-a-local" {
				t.Fatalf("runtime push content = %q", b)
			}
			// PTY 走运行时 -it / wsl 包装
			ps, err := client.StartPTY(root, "", 80, 24)
			if err != nil {
				t.Fatalf("runtime pty start: %v", err)
			}
			outCh := make(chan string, 16)
			go func() {
				defer close(outCh)
				buf := make([]byte, 4096)
				for {
					n, er := ps.Read(buf)
					if n > 0 {
						outCh <- string(buf[:n])
					}
					if er != nil {
						return
					}
				}
			}()
			_, _ = ps.Write([]byte("printf 'RT_PTY_OK_15\\n'\n"))
			var acc string
			deadline := time.After(5 * time.Second)
		waitPTY:
			for {
				select {
				case chunk, ok := <-outCh:
					if !ok {
						break waitPTY
					}
					acc += chunk
					if strings.Contains(acc, "RT_PTY_OK_15") {
						break waitPTY
					}
				case <-deadline:
					t.Fatalf("runtime pty output timeout: %q", acc)
				}
			}
			if !strings.Contains(acc, "RT_PTY_OK_15") {
				t.Fatalf("runtime pty missing output: %q", acc)
			}
			_, _ = ps.Write([]byte("exit\n"))
			_ = ps.Wait()
			_ = ps.Close()
			// 确认包装脚本确实被调用，且 PTY 使用 -it / 对应目标名
			logRaw, _ := os.ReadFile(logPath)
			logText := string(logRaw)
			wantTarget := tc.target
			if !strings.Contains(logText, wantTarget) {
				t.Fatalf("runtime wrapper not used for target %s: %q", wantTarget, logText)
			}
			if tc.runtime == "docker" && !strings.Contains(logText, "docker exec -it") {
				t.Fatalf("docker PTY should use -it: %q", logText)
			}
			if tc.runtime == "wsl" && !strings.Contains(logText, "wsl.exe -d") {
				t.Fatalf("wsl wrapper not used: %q", logText)
			}
		})
	}
}
