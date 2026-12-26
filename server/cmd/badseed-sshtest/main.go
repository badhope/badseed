// badseed-sshtest 是本地开发/E2E 用的假 SSH/SFTP 服务器，仅监听 127.0.0.1，不要用于生产。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"badseed.local/internal/remote/sshtest"
)

func main() {
	root := flag.String("root", ".", "SFTP 文件根目录（绝对路径）")
	user := flag.String("user", "deploy", "SSH 用户名")
	password := flag.String("password", "badseed-test", "SSH 密码")
	flag.Parse()
	abs, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = abs
	srv, err := sshtest.NewServer(*root, *user, *password)
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动假 SSH 服务器失败:", err)
		os.Exit(1)
	}
	out, _ := json.Marshal(map[string]any{
		"host": "127.0.0.1", "port": srv.Port, "username": *user, "password": *password,
		"host_key_fingerprint": srv.Fingerprint, "host_key_type": srv.KeyType, "root": *root,
	})
	fmt.Println(string(out))
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	<-ch
	srv.Close()
}
