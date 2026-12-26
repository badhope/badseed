package remote

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeExecState struct {
	running     bool
	exitCode    int
	tty         bool
	attachStdin bool
	script      string
}

type fakeDockerEngine struct {
	mu     sync.Mutex
	seq    int
	execs  map[string]*fakeExecState
	resize []string
	ln     net.Listener
	srv    *http.Server
}

func newFakeDockerEngine(t *testing.T, containerRunning bool) *fakeDockerEngine {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDockerEngine{execs: map[string]*fakeExecState{}, ln: ln}
	f.srv = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.serve(w, r, containerRunning) })}
	go func() { _ = f.srv.Serve(ln) }()
	t.Cleanup(func() { _ = f.srv.Close() })
	return f
}

func (f *fakeDockerEngine) addr() string { return "tcp://" + f.ln.Addr().String() }

func (f *fakeDockerEngine) getExec(id string) *fakeExecState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.execs[id]
}

func (f *fakeDockerEngine) serve(w http.ResponseWriter, r *http.Request, containerRunning bool) {
	writeJ := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch {
	case r.URL.Path == "/version":
		writeJ(200, map[string]any{"Version": "24.0.0", "ApiVersion": "1.43"})
		return
	case r.URL.Path == "/v1.43/containers/test/json":
		writeJ(200, map[string]any{"State": map[string]any{"Running": containerRunning}})
		return
	case r.URL.Path == "/v1.43/containers/test/exec" && r.Method == http.MethodPost:
		var in struct {
			Tty         bool
			AttachStdin bool
			Cmd         []string
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		script := ""
		if len(in.Cmd) >= 3 {
			script = in.Cmd[2]
		}
		f.mu.Lock()
		f.seq++
		id := fmt.Sprintf("ex%d", f.seq)
		f.execs[id] = &fakeExecState{running: true, tty: in.Tty, attachStdin: in.AttachStdin, script: script, exitCode: -1}
		f.mu.Unlock()
		writeJ(201, map[string]any{"Id": id})
		return
	case strings.HasPrefix(r.URL.Path, "/v1.43/exec/") && strings.HasSuffix(r.URL.Path, "/start"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1.43/exec/"), "/start")
		_, _ = io.ReadAll(r.Body)
		st := f.getExec(id)
		if st == nil {
			writeJ(404, map[string]any{"message": "no such exec"})
			return
		}
		f.runExec(w, r, id, st)
		return
	case strings.HasPrefix(r.URL.Path, "/v1.43/exec/") && strings.HasSuffix(r.URL.Path, "/json"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1.43/exec/"), "/json")
		f.mu.Lock()
		st := f.execs[id]
		var resp map[string]any
		if st == nil {
			f.mu.Unlock()
			writeJ(404, map[string]any{"message": "no such exec"})
			return
		}
		resp = map[string]any{"Running": st.running, "ExitCode": st.exitCode}
		f.mu.Unlock()
		writeJ(200, resp)
		return
	case strings.HasPrefix(r.URL.Path, "/v1.43/exec/") && strings.HasSuffix(r.URL.Path, "/resize"):
		f.mu.Lock()
		f.resize = append(f.resize, r.URL.RawQuery)
		f.mu.Unlock()
		w.WriteHeader(200)
		return
	default:
		writeJ(404, map[string]any{"message": "not found: " + r.URL.Path})
	}
}

func (f *fakeDockerEngine) runExec(w http.ResponseWriter, r *http.Request, id string, st *fakeExecState) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "no hijack", 500)
		return
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	_, _ = rw.WriteString("HTTP/1.1 101 UPGRADED\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
	_ = rw.Flush()
	cmd := exec.Command("sh", "-lc", st.script)
	var inR *os.File
	if st.tty || st.attachStdin {
		inR, inW, _ := os.Pipe()
		cmd.Stdin = inR
		go func() {
			_, _ = io.Copy(inW, rw.Reader)
			_ = inW.Close()
		}()
	}
	outR, outW, _ := os.Pipe()
	errR, errW, _ := os.Pipe()
	cmd.Stdout = outW
	if st.tty {
		cmd.Stderr = outW
	} else {
		cmd.Stderr = errW
	}
	if err := cmd.Start(); err != nil {
		f.finishExec(id, 126)
		_ = conn.Close()
		return
	}
	if inR != nil {
		_ = inR.Close()
	}
	_ = outW.Close()
	_ = errW.Close()
	var wmu sync.Mutex
	writeFrame := func(typ byte, p []byte) {
		var hdr [8]byte
		hdr[0] = typ
		binary.BigEndian.PutUint32(hdr[4:8], uint32(len(p)))
		wmu.Lock()
		_, _ = conn.Write(hdr[:])
		_, _ = conn.Write(p)
		wmu.Unlock()
	}
	var cg sync.WaitGroup
	if st.tty {
		cg.Add(1)
		go func() {
			defer cg.Done()
			buf := make([]byte, 32*1024)
			for {
				n, er := outR.Read(buf)
				if n > 0 {
					wmu.Lock()
					_, _ = conn.Write(buf[:n])
					wmu.Unlock()
				}
				if er != nil {
					return
				}
			}
		}()
		_ = errR.Close()
	} else {
		cg.Add(2)
		go func() {
			defer cg.Done()
			buf := make([]byte, 32*1024)
			for {
				n, er := outR.Read(buf)
				if n > 0 {
					writeFrame(1, buf[:n])
				}
				if er != nil {
					return
				}
			}
		}()
		go func() {
			defer cg.Done()
			buf := make([]byte, 32*1024)
			for {
				n, er := errR.Read(buf)
				if n > 0 {
					writeFrame(2, buf[:n])
				}
				if er != nil {
					return
				}
			}
		}()
	}
	err = cmd.Wait()
	cg.Wait()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		code = 1
	}
	f.finishExec(id, code)
	_ = conn.Close()
}

func (f *fakeDockerEngine) finishExec(id string, code int) {
	f.mu.Lock()
	if st := f.execs[id]; st != nil {
		st.running = false
		st.exitCode = code
	}
	f.mu.Unlock()
}

func makeFakeWSL(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "wsl.exe")
	script := "#!/bin/sh\n" +
		"if [ \"$4\" = \"true\" ]; then exit 0; fi\n" +
		"if [ \"$4\" = \"sh\" ] && [ \"$5\" = \"-lc\" ]; then exec sh -lc \"$6\"; fi\n" +
		"echo 'fake wsl: unsupported args' >&2\nexit 2\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func readAllString(t *testing.T, r io.Reader) string {
	t.Helper()
	type res struct {
		data []byte
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		b, err := io.ReadAll(r)
		ch <- res{b, err}
	}()
	select {
	case v := <-ch:
		return string(v.data)
	case <-time.After(5 * time.Second):
		t.Fatal("读取 PTY 输出超时")
		return ""
	}
}

func TestLocalDockerEngineExecFilesAndPTY(t *testing.T) {
	eng := newFakeDockerEngine(t, true)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "seed.txt"), []byte("seed-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Dial(context.Background(), ConnSpec{Protocol: "local", Runtime: "docker", RuntimeTarget: "test", LocalEndpoint: eng.addr()}, "", "", DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("连接本机 Docker Engine 失败：%v", err)
	}
	defer c.Close()

	entries, _, truncated, err := c.ListDir(root, "")
	if err != nil || truncated || len(entries) != 1 || entries[0].Name != "seed.txt" {
		t.Fatalf("ListDir 异常：%v %+v truncated=%v", err, entries, truncated)
	}
	data, _, err := c.ReadFile(root, "seed.txt", 1024)
	if err != nil || string(data) != "seed-data" {
		t.Fatalf("ReadFile 异常：%v %q", err, string(data))
	}
	if _, err := c.WriteFile(root, "sub/new.txt", []byte("hello-local-docker")); err != nil {
		t.Fatalf("WriteFile 异常：%v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, "sub", "new.txt"))
	if err != nil || string(got) != "hello-local-docker" {
		t.Fatalf("WriteFile 未落盘：%v %q", err, string(got))
	}
	res, err := c.Exec(context.Background(), root, "printf out-value; printf err-value >&2; exit 7", 10*time.Second)
	if err != nil {
		t.Fatalf("Exec 异常：%v", err)
	}
	if res.Stdout != "out-value" || res.Stderr != "err-value" || res.ExitCode != 7 {
		t.Fatalf("Exec 结果异常：%+v", res)
	}

	pty, err := c.StartPTY(root, "printf 'DOCKER_PTY_OK\\n'", 80, 24)
	if err != nil {
		t.Fatalf("StartPTY 异常：%v", err)
	}
	out := readAllString(t, pty)
	werr := pty.Wait()
	if !strings.Contains(out, "DOCKER_PTY_OK") {
		t.Fatalf("PTY 输出缺少标记：%q", out)
	}
	if code := pty.ExitCode(werr); code != 0 {
		t.Fatalf("PTY 退出码异常：%d (%v)", code, werr)
	}
	if err := pty.Resize(120, 40); err != nil {
		t.Fatalf("PTY Resize 异常：%v", err)
	}
	_ = pty.Close()
	eng.mu.Lock()
	resizeSeen := len(eng.resize)
	eng.mu.Unlock()
	if resizeSeen < 2 {
		t.Fatalf("应至少调用初始与手动 resize，实际 %d", resizeSeen)
	}

	// 容器不存在 / 停止时应明确拒绝
	if _, err := Dial(context.Background(), ConnSpec{Protocol: "local", Runtime: "docker", RuntimeTarget: "missing", LocalEndpoint: eng.addr()}, "", "", DialOptions{}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("不存在容器应报错：%v", err)
	}
	stopped := newFakeDockerEngine(t, false)
	if _, err := Dial(context.Background(), ConnSpec{Protocol: "local", Runtime: "docker", RuntimeTarget: "test", LocalEndpoint: stopped.addr()}, "", "", DialOptions{}); err == nil || !strings.Contains(err.Error(), "未运行") {
		t.Fatalf("停止容器应报错：%v", err)
	}
}

func TestLocalWSLExecFilesAndPTY(t *testing.T) {
	makeFakeWSL(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "w.txt"), []byte("wsl-file"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Dial(context.Background(), ConnSpec{Protocol: "local", Runtime: "wsl", RuntimeTarget: "Ubuntu-Test"}, "", "", DialOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("连接本机 WSL 失败：%v", err)
	}
	defer c.Close()
	data, _, err := c.ReadFile(root, "w.txt", 1024)
	if err != nil || string(data) != "wsl-file" {
		t.Fatalf("WSL ReadFile 异常：%v %q", err, string(data))
	}
	if _, err := c.WriteFile(root, "wsl-out/x.txt", []byte("written")); err != nil {
		t.Fatalf("WSL WriteFile 异常：%v", err)
	}
	res, err := c.Exec(context.Background(), root, "printf ok-wsl; exit 4", 10*time.Second)
	if err != nil || res.Stdout != "ok-wsl" || res.ExitCode != 4 {
		t.Fatalf("WSL Exec 异常：%v %+v", err, res)
	}
	pty, err := c.StartPTY(root, "printf 'WSL_PTY_OK\\n'", 80, 24)
	if err != nil {
		t.Fatalf("WSL StartPTY 异常：%v", err)
	}
	out := readAllString(t, pty)
	werr := pty.Wait()
	if !strings.Contains(out, "WSL_PTY_OK") {
		t.Fatalf("WSL PTY 输出缺少标记：%q", out)
	}
	if code := pty.ExitCode(werr); code != 0 {
		t.Fatalf("WSL PTY 退出码异常：%d (%v)", code, werr)
	}
	_ = pty.Close()
}

func TestNormalizeDockerEndpointAndLocalGuards(t *testing.T) {
	good := map[string]string{
		"":                            DefaultDockerEndpoint,
		"unix:///var/run/docker.sock": "unix:///var/run/docker.sock",
		"tcp://127.0.0.1:2375":        "tcp://127.0.0.1:2375",
		"tcp://localhost:2375":        "tcp://localhost:2375",
		"tcp://[::1]:2375":            "tcp://[::1]:2375",
	}
	for in, want := range good {
		got, err := NormalizeDockerEndpoint(in)
		if err != nil || got != want {
			t.Errorf("NormalizeDockerEndpoint(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"tcp://10.0.0.1:2375", "tcp://169.254.169.254:2375", "unix://host/sock", "http://127.0.0.1:2375", "unix:///", "tcp://127.0.0.1:99999"} {
		if got, err := NormalizeDockerEndpoint(bad); err == nil {
			t.Errorf("bad endpoint %q should fail, got %q", bad, got)
		}
	}
	if _, err := NormalizeRemoteRoot("relative/path"); err == nil {
		t.Fatal("相对路径应被拒绝")
	}
}
