package api

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"badseed.local/internal/config"
	"badseed.local/internal/store"
)

// fakeSMTP 提供最小明文 SMTP 会话，验证 go-mail 的真实协议收发（EHLO / MAIL / RCPT / DATA / QUIT）。
func fakeSMTP(t *testing.T) (port int, done <-chan string, closeFn func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = fmt.Fprint(conn, "220 localhost ESMTP\r\n")
		r := bufio.NewReader(conn)
		inData := false
		var data strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if inData {
				if strings.TrimRight(line, "\r\n") == "." {
					inData = false
					_, _ = fmt.Fprint(conn, "250 OK\r\n")
					ch <- data.String()
					continue
				}
				data.WriteString(line)
				continue
			}
			u := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(u, "EHLO"):
				_, _ = fmt.Fprint(conn, "250-localhost\r\n250 OK\r\n")
			case strings.HasPrefix(u, "HELO"), strings.HasPrefix(u, "MAIL FROM"), strings.HasPrefix(u, "RCPT TO"):
				_, _ = fmt.Fprint(conn, "250 OK\r\n")
			case u == "DATA":
				inData = true
				_, _ = fmt.Fprint(conn, "354 End data with <CR><LF>.<CR><LF>\r\n")
			case u == "QUIT":
				_, _ = fmt.Fprint(conn, "221 Bye\r\n")
				return
			default:
				_, _ = fmt.Fprint(conn, "250 OK\r\n")
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, ch, func() { _ = ln.Close() }
}

func TestAdminMailTestRealSMTPProtocol(t *testing.T) {
	port, done, closeFn := fakeSMTP(t)
	defer closeFn()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &API{cfg: config.Config{SMTPHost: "127.0.0.1", SMTPPort: strconv.Itoa(port), SMTPFrom: "badseed@example.com"}, st: st}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/mail-test", strings.NewReader(`{"to":"user@example.com"}`))
	a.handleAdminMailTest(rec, req, store.User{})
	if rec.Code != 200 {
		t.Fatalf("mail test: %d %s", rec.Code, rec.Body.String())
	}
	select {
	case data := <-done:
		if !strings.Contains(data, "badseed@example.com") || !strings.Contains(data, "user@example.com") {
			t.Fatalf("SMTP DATA 缺少发件人或收件人：%s", data)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("等待 SMTP DATA 超时")
	}

	missing := &API{cfg: config.Config{}, st: st}
	rec = httptest.NewRecorder()
	missing.handleAdminMailTest(rec, httptest.NewRequest(http.MethodPost, "/api/admin/mail-test", strings.NewReader(`{"to":"user@example.com"}`)), store.User{})
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "SMTP 还没配置") {
		t.Fatalf("未配置 SMTP 应返回 400：%d %s", rec.Code, rec.Body.String())
	}
}
