package utils

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

// AESGCMKeySize 要求加密密钥为 32 字节（AES-256）。
const AESGCMKeySize = 32

// ErrAESGCMBadKey 表示密钥长度不是 32 字节（base64 解码后）。
var ErrAESGCMBadKey = errors.New("aes-gcm key must decode to 32 bytes")

// EncryptAESGCM 以 key（base64 编码的 32 字节）对 plaintext 做 AES-256-GCM 加密，
// 输出为 base64(std) 编码的 nonce||ciphertext。任何一步失败返回错误，调用方必须兜底处理。
func EncryptAESGCM(plaintext, key string) (string, error) {
	aead, err := newAESGCM(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("failed to read nonce: %w", err)
	}
	sealed := aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptAESGCM 解密 EncryptAESGCM 的输出；密文被篡改或密钥不匹配时报错。
func DecryptAESGCM(encrypted, key string) (string, error) {
	aead, err := newAESGCM(key)
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encrypted))
	if err != nil {
		return "", fmt.Errorf("failed to decode ciphertext: %w", err)
	}
	if len(raw) < aead.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	nonce, body := raw[:aead.NonceSize()], raw[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, body, nil)
	if err != nil {
		return "", fmt.Errorf("failed to decrypt: %w", err)
	}
	return string(plain), nil
}

// MaskToken 对敏感 token 做日志脱敏：保留前 4 后 4 位，中间以 *** 代替。
func MaskToken(token string) string {
	t := strings.TrimSpace(token)
	if t == "" {
		return ""
	}
	if len(t) <= 8 {
		return "***"
	}
	return t[:4] + "***" + t[len(t)-4:]
}

// GenerateAESKeyBase64 生成 base64 编码的 32 字节随机密钥（用于 config.yaml codehub_oauth.enc_key）。
func GenerateAESKeyBase64() (string, error) {
	raw := make([]byte, AESGCMKeySize)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("failed to read random key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

func newAESGCM(key string) (cipher.AEAD, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(key))
	if err != nil {
		return nil, fmt.Errorf("failed to decode aes-gcm key: %w", err)
	}
	if len(raw) != AESGCMKeySize {
		return nil, ErrAESGCMBadKey
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, fmt.Errorf("failed to create cipher: %w", err)
	}
	return cipher.NewGCM(block)
}
