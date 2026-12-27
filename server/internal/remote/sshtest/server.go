// Package sshtest 提供仅用于测试的进程内 SSH/SFTP 服务器，支持密码/公钥认证、SFTP、exec 与 direct-tcpip。
package sshtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type Server struct {
	Root        string
	Addr        string
	Port        int
	Fingerprint string
	KeyType     string
	Password    string
	User        string
	// Env 会覆盖测试服务器执行命令/PTY 时的环境变量（例如 PATH 指向假 docker/wsl 包装脚本）。
	Env []string

	ln       net.Listener
	config   *ssh.ServerConfig
	closed   chan struct{}
	closeOne sync.Once
	wg       sync.WaitGroup
}

// Start 为测试启动一个进程内 SSH 服务器，并在测试结束时自动关闭。
func Start(t *testing.T, root, user, password string) *Server {
	t.Helper()
	s, err := NewServer(root, user, password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// NewServer 启动一个仅用于本地开发和测试的 SSH/SFTP 服务器（监听 127.0.0.1 随机端口）。
func NewServer(root, user, password string) (*Server, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, err
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == user && string(pass) == password {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("invalid credentials")
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == user {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("unknown user")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	addr := ln.Addr().(*net.TCPAddr)
	s := &Server{
		Root: root, Addr: ln.Addr().String(), Port: addr.Port, Password: password, User: user,
		Fingerprint: ssh.FingerprintSHA256(signer.PublicKey()), KeyType: signer.PublicKey().Type(),
		ln: ln, config: cfg, closed: make(chan struct{}),
	}
	go s.acceptLoop()
	return s, nil
}

func (s *Server) Close() {
	s.closeOne.Do(func() {
		close(s.closed)
		_ = s.ln.Close()
	})
}

func (s *Server) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleConn(conn)
		}()
	}
}

func (s *Server) handleConn(raw net.Conn) {
	defer raw.Close()
	sshConn, chans, reqs, err := ssh.NewServerConn(raw, s.config)
	if err != nil {
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		switch nc.ChannelType() {
		case "session":
			ch, requests, err := nc.Accept()
			if err != nil {
				continue
			}
			go s.handleSession(ch, requests)
		case "direct-tcpip":
			go s.handleDirectTCPIP(nc)
		default:
			_ = nc.Reject(ssh.UnknownChannelType, "unsupported")
		}
	}
}

func mergeTestEnv(base, over []string) []string {
	idx := map[string]int{}
	out := make([]string, 0, len(base)+len(over))
	for _, kv := range base {
		k := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			k = kv[:i]
		}
		idx[k] = len(out)
		out = append(out, kv)
	}
	for _, kv := range over {
		k := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			k = kv[:i]
		}
		if i, ok := idx[k]; ok {
			out[i] = kv
		} else {
			idx[k] = len(out)
			out = append(out, kv)
		}
	}
	return out
}

func (s *Server) commandEnv(extra ...string) []string {
	env := os.Environ()
	if len(s.Env) > 0 {
		env = mergeTestEnv(env, s.Env)
	}
	if len(extra) > 0 {
		env = mergeTestEnv(env, extra)
	}
	return env
}

func (s *Server) handleSession(ch ssh.Channel, requests <-chan *ssh.Request) {
	defer ch.Close()
	var state struct {
		mu        sync.Mutex
		ptyReq    bool
		term      string
		cols      uint32
		rows      uint32
		activePTY *os.File
		started   bool
	}
	state.cols, state.rows = 80, 24

	sendExit := func(code int) {
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)}))
	}
	runProcess := func(command string, withPTY bool) {
		state.mu.Lock()
		state.started = true
		ptmx := state.activePTY
		cols, rows, term := state.cols, state.rows, state.term
		state.mu.Unlock()
		_ = ptmx

		if withPTY {
			var cmd *exec.Cmd
			if strings.TrimSpace(command) == "" {
				cmd = exec.Command("sh", "-i")
			} else {
				cmd = exec.Command("sh", "-c", command)
			}
			cmd.Dir = s.Root
			env := []string{"TERM=" + term}
			if term == "" {
				env = []string{"TERM=xterm-256color"}
			}
			cmd.Env = s.commandEnv(env...)
			pt, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
			if err != nil {
				sendExit(127)
				_ = ch.Close()
				return
			}
			state.mu.Lock()
			state.activePTY = pt
			state.mu.Unlock()
			// 假 SSH 服务器的 PTY 关闭与 window-change 的 Setsize 必须互斥，
			// 否则测试客户端调整窗口时可能踩到正在关闭的 *os.File（-race 会报 Fd/Close 竞争）。
			closePTY := func(f *os.File) {
				state.mu.Lock()
				if state.activePTY == f {
					state.activePTY = nil
				}
				_ = f.Close()
				state.mu.Unlock()
			}
			go func() {
				_, _ = io.Copy(pt, ch)
				closePTY(pt)
			}()
			_, _ = io.Copy(ch, pt)
			code := 0
			if err := cmd.Wait(); err != nil {
				var ee *exec.ExitError
				if errors.As(err, &ee) {
					code = ee.ExitCode()
				} else {
					code = 127
				}
			}
			closePTY(pt)
			sendExit(code)
			_ = ch.Close()
			return
		}

		var cmd *exec.Cmd
		if strings.TrimSpace(command) == "" {
			cmd = exec.Command("sh")
		} else {
			cmd = exec.Command("sh", "-c", command)
		}
		cmd.Dir = s.Root
		cmd.Env = s.commandEnv()
		cmd.Stdin = ch
		cmd.Stdout = ch
		cmd.Stderr = ch.Stderr()
		err := cmd.Run()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			code = 127
		}
		sendExit(code)
		_ = ch.Close()
	}

	for req := range requests {
		switch req.Type {
		case "pty-req":
			var p struct {
				Term          string
				Columns       uint32
				Rows          uint32
				WidthPixels   uint32
				HeightPixels  uint32
				TerminalModes string
			}
			if err := ssh.Unmarshal(req.Payload, &p); err != nil {
				_ = req.Reply(false, nil)
				continue
			}
			state.mu.Lock()
			state.ptyReq = true
			state.term = p.Term
			if p.Columns > 0 {
				state.cols = p.Columns
			}
			if p.Rows > 0 {
				state.rows = p.Rows
			}
			state.mu.Unlock()
			_ = req.Reply(true, nil)
		case "window-change":
			var p struct {
				Columns      uint32
				Rows         uint32
				WidthPixels  uint32
				HeightPixels uint32
			}
			if err := ssh.Unmarshal(req.Payload, &p); err == nil {
				state.mu.Lock()
				if p.Columns > 0 {
					state.cols = p.Columns
				}
				if p.Rows > 0 {
					state.rows = p.Rows
				}
				if state.activePTY != nil {
					_ = pty.Setsize(state.activePTY, &pty.Winsize{Rows: uint16(state.rows), Cols: uint16(state.cols)})
				}
				state.mu.Unlock()
			}
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		case "env":
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		case "exec":
			var p struct{ Command string }
			if err := ssh.Unmarshal(req.Payload, &p); err != nil {
				_ = req.Reply(false, nil)
				continue
			}
			state.mu.Lock()
			withPTY := state.ptyReq
			state.mu.Unlock()
			_ = req.Reply(true, nil)
			go runProcess(p.Command, withPTY)
		case "shell":
			state.mu.Lock()
			withPTY := state.ptyReq
			state.mu.Unlock()
			_ = req.Reply(true, nil)
			go runProcess("", withPTY)
		case "subsystem":
			var p struct{ Name string }
			if err := ssh.Unmarshal(req.Payload, &p); err != nil || p.Name != "sftp" {
				_ = req.Reply(false, nil)
				continue
			}
			_ = req.Reply(true, nil)
			go func() {
				srv, err := sftp.NewServer(ch)
				if err != nil {
					_ = ch.Close()
					return
				}
				_ = srv.Serve()
				_ = srv.Close()
				_ = ch.Close()
			}()
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

func (s *Server) handleDirectTCPIP(nc ssh.NewChannel) {
	var p struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if err := ssh.Unmarshal(nc.ExtraData(), &p); err != nil {
		_ = nc.Reject(ssh.Prohibited, "bad payload")
		return
	}
	// 测试服务器只允许转发到本机回环地址。
	if p.Host != "127.0.0.1" && p.Host != "localhost" {
		_ = nc.Reject(ssh.Prohibited, "loopback only")
		return
	}
	target, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(p.Port))), 3*time.Second)
	if err != nil {
		_ = nc.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	ch, reqs, err := nc.Accept()
	if err != nil {
		_ = target.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(target, ch)
		if tc, ok := target.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() { defer wg.Done(); _, _ = io.Copy(ch, target); _ = ch.CloseWrite() }()
	wg.Wait()
	_ = ch.Close()
	_ = target.Close()
}

// ClientKey 生成一对测试用 ed25519 客户端密钥（OpenSSH 私钥 PEM 与授权公钥）。
func ClientKey(t *testing.T) (privatePEM string, authorized string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block)), string(ssh.MarshalAuthorizedKey(signer.PublicKey()))
}
