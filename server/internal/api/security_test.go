package api

import (
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestVerifyTOTPStandard(t *testing.T) {
	// pquerna/otp 使用标准无 padding Base32 密钥，验证码正确性必须与 totp.GenerateCode 一致。
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	code, err := totp.GenerateCode(secret, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if !verifyTOTP(secret, code) {
		t.Fatalf("当前验证码应通过：%s", code)
	}
	if verifyTOTP(secret, "000000") {
		t.Fatal("错误验证码不应通过")
	}
	if verifyTOTP("", code) || verifyTOTP(secret, "123") {
		t.Fatal("空密钥或短验证码不应通过")
	}
}
