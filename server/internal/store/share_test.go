package store

import (
	"strings"
	"testing"
)

func TestSharePasswordBcryptAndLegacyUpgrade(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	sh, err := s.CreateShare(7, "sess-1", 24, "s3cret-密码")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sh.Password, "$2") {
		t.Fatalf("新分享应保存 bcrypt 哈希，实际 %q", sh.Password)
	}
	if strings.Contains(sh.Password, "s3cret") {
		t.Fatalf("哈希不应包含明文")
	}
	if !s.VerifySharePassword(sh.ID, sh.Password, "s3cret-密码") || s.VerifySharePassword(sh.ID, sh.Password, "wrong") {
		t.Fatal("bcrypt 校验结果不正确")
	}

	// 模拟旧数据：直接写入旧版 SHA-256 哈希
	legacy := legacySharePasswordHash("old-pass")
	if _, err := s.db.Exec(`INSERT INTO shares(id, session_id, user_id, created_at, expires_at, password_hash) VALUES(?,?,?,?,?,?)`, "legacy1", "sess-2", 7, 1, 0, legacy); err != nil {
		t.Fatal(err)
	}
	if s.VerifySharePassword("legacy1", legacy, "bad") {
		t.Fatal("旧哈希错误密码不应通过")
	}
	if !s.VerifySharePassword("legacy1", legacy, "old-pass") {
		t.Fatal("旧哈希正确密码应通过")
	}
	upgraded, err := s.GetShare("legacy1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(upgraded.Password, "$2") {
		t.Fatalf("旧哈希应在登录后升级为 bcrypt，实际 %q", upgraded.Password)
	}
	if !s.VerifySharePassword("legacy1", upgraded.Password, "old-pass") || s.VerifySharePassword("legacy1", upgraded.Password, "bad") {
		t.Fatal("升级后的 bcrypt 校验结果不正确")
	}
}
