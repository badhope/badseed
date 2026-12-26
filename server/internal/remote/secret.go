package remote

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"strings"
)

func deriveKey(appSecret string) []byte {
	sum := sha256.Sum256([]byte("badseed-remote-v1:" + appSecret))
	return sum[:]
}

// EncryptSecret 用服务端主密钥派生出的 AES-256-GCM 密钥加密远程密码/私钥/口令，空串原样返回。
func EncryptSecret(appSecret, plaintext string) (string, error) {
	plaintext = strings.TrimSpace(plaintext)
	if plaintext == "" {
		return "", nil
	}
	if strings.TrimSpace(appSecret) == "" {
		return "", errors.New("服务端密钥未配置，无法保存远程凭据")
	}
	block, err := aes.NewCipher(deriveKey(appSecret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return "v1:" + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// DecryptSecret 解密远程凭据；密文损坏或服务端主密钥变化时返回明确错误。
func DecryptSecret(appSecret, encoded string) (string, error) {
	encoded = strings.TrimSpace(encoded)
	if encoded == "" {
		return "", nil
	}
	if !strings.HasPrefix(encoded, "v1:") {
		return "", errors.New("远程凭据格式不受支持，请重新填写并保存")
	}
	if strings.TrimSpace(appSecret) == "" {
		return "", errors.New("服务端密钥未配置，无法读取远程凭据")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(encoded, "v1:"))
	if err != nil {
		return "", errors.New("远程凭据已损坏，请重新填写并保存")
	}
	block, err := aes.NewCipher(deriveKey(appSecret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("远程凭据已损坏，请重新填写并保存")
	}
	nonce, body := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, body, nil)
	if err != nil {
		return "", errors.New("远程凭据无法解密（服务端密钥可能已更换），请重新填写并保存")
	}
	return string(plain), nil
}
