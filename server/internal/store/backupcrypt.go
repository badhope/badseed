package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
)

var backupMagic = []byte("BSBK1")

// EncryptBackup 用口令派生 AES-256-GCM 密钥加密备份（输出：魔数 + 12 字节随机 nonce + 密文）。
func EncryptBackup(data []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, errors.New("缺少备份加密口令")
	}
	key := sha256.Sum256([]byte(passphrase))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(backupMagic)+len(nonce)+len(data)+gcm.Overhead())
	out = append(out, backupMagic...)
	out = append(out, nonce...)
	out = gcm.Seal(out, nonce, data, nil)
	return out, nil
}

func DecryptBackup(blob []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, errors.New("缺少解密口令")
	}
	if len(blob) < len(backupMagic)+12 || string(blob[:len(backupMagic)]) != string(backupMagic) {
		return nil, errors.New("不是 Badseed 加密备份文件")
	}
	key := sha256.Sum256([]byte(passphrase))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(blob) < len(backupMagic)+ns {
		return nil, errors.New("备份文件不完整")
	}
	nonce := blob[len(backupMagic) : len(backupMagic)+ns]
	ct := blob[len(backupMagic)+ns:]
	return gcm.Open(nil, nonce, ct, nil)
}
