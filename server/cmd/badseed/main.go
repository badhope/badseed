package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"badseed.local/internal/api"
	"badseed.local/internal/config"
	"badseed.local/internal/observability"
	"badseed.local/internal/store"
	"badseed.local/internal/version"
	"badseed.local/internal/workspace"
)

func main() {
	cfg := config.Load()
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// 用法：badseed magic <email>  —— 生成一次性登录链接（7 天有效），管理员忘记登录方式时用
	if len(os.Args) >= 3 && os.Args[1] == "magic" {
		email := os.Args[2]
		if _, err := st.UpsertUser(email); err != nil {
			log.Fatalf("magic: %v", err)
		}
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			log.Fatalf("rand: %v", err)
		}
		token := hex.EncodeToString(b)
		if err := st.SaveMagicToken(email, token, time.Now().Add(7*24*time.Hour).Unix()); err != nil {
			log.Fatalf("save token: %v", err)
		}
		base := os.Getenv("BS_PUBLIC_URL")
		if base == "" {
			base = "http://127.0.0.1:4400"
		}
		log.Printf("一次性登录链接（7 天内有效，用一次即失效）：\n%s/auth/magic?t=%s", base, token)
		return
	}

	// 用法：badseed invite <email>  —— 受邀制模式下把邮箱加入允许登录名单
	if len(os.Args) >= 3 && os.Args[1] == "invite" {
		u, err := st.UpsertUser(os.Args[2])
		if err != nil {
			log.Fatalf("invite: %v", err)
		}
		log.Printf("已加入受邀名单：%s (id=%d)", u.Email, u.ID)
		return
	}

	// 用法：badseed promote <email>  —— 把某个邮箱提为管理员（不存在则先建用户）
	if len(os.Args) >= 3 && os.Args[1] == "promote" {
		u, err := st.UpsertUser(os.Args[2])
		if err != nil {
			log.Fatalf("upsert user: %v", err)
		}
		if err := st.SetRole(u.ID, "admin"); err != nil {
			log.Fatalf("set role: %v", err)
		}
		log.Printf("已设为管理员：%s (id=%d)", u.Email, u.ID)
		return
	}

	// 用法：badseed decrypt <加密备份.enc> <口令> <输出.db.gz>  —— 解密异地加密备份
	if len(os.Args) >= 5 && os.Args[1] == "decrypt" {
		blob, err := os.ReadFile(os.Args[2])
		if err != nil {
			log.Fatalf("read: %v", err)
		}
		plain, err := store.DecryptBackup(blob, os.Args[3])
		if err != nil {
			log.Fatalf("decrypt: %v", err)
		}
		if err := os.WriteFile(os.Args[4], plain, 0o600); err != nil {
			log.Fatalf("write: %v", err)
		}
		log.Printf("已解密到 %s", os.Args[4])
		return
	}

	// 服务器模式才启用 JSON 结构化日志（带自动脱敏与滚动文件）；上面的 CLI 子命令仍输出人类可读文本。
	if logHandle, err := observability.InitLogging(observability.LogConfig{Dir: filepath.Join(cfg.DataDir, "logs"), MaxMB: 10, MaxFiles: 5}); err != nil {
		log.Printf("警告：JSON 日志文件初始化失败，仅输出终端：%v", err)
	} else {
		defer logHandle.Close()
	}
	if cfg.Secret == "" || cfg.Secret == "dev-secret-change-me" {
		if !cfg.Dev {
			log.Fatal("生产模式必须设置高强度的 BS_SECRET（当前仍是默认值）")
		}
		log.Printf("警告：正在使用默认 BS_SECRET，仅限本地开发；线上请设置 BS_SECRET")
	}
	if cfg.Dev && cfg.DevEcho {
		log.Printf("警告：BS_DEV_ECHO 已开启，登录验证码会回显到浏览器，仅限本地开发")
	}
	if err := workspace.StartSandboxProxy(cfg.DataDir); err != nil {
		log.Printf("警告：白名单代理启动失败（proxy 模式将不可用）：%v", err)
	}
	a := api.New(cfg, st)
	a.StartScheduler()
	srv := &http.Server{Addr: cfg.Addr, Handler: a.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 1 << 20}
	log.Printf("badseed listening on %s v%s (dev=%v, upstream=%q)", cfg.Addr, version.Version, cfg.Dev, cfg.UpstreamBase)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
	log.Printf("badseed 已优雅退出")
}
