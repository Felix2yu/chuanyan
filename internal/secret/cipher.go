package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// nonceBytes 是 AES-GCM 的标准随机数长度。
const nonceBytes = 12

// Cipher 使用本地密钥对敏感字段做 AES-256-GCM 加解密。
type Cipher struct {
	aead cipher.AEAD
}

// NewCipher 用 secret.key 的前 32 字节创建加密器。
func NewCipher(key []byte) (*Cipher, error) {
	if len(key) < keyBytes {
		return nil, fmt.Errorf("密钥长度不足: %d", len(key))
	}
	block, err := aes.NewCipher(key[:keyBytes])
	if err != nil {
		return nil, fmt.Errorf("创建 AES 加密块失败: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("创建 GCM 加密器失败: %w", err)
	}
	return &Cipher{aead: aead}, nil
}

// Encrypt 返回 base64(nonce || ciphertext)，每次调用使用新的随机 nonce。
func (c *Cipher) Encrypt(plaintext string) (string, error) {
	if c == nil || c.aead == nil {
		return "", errors.New("加密器未初始化")
	}
	nonce := make([]byte, nonceBytes)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("生成随机数失败: %w", err)
	}
	sealed := c.aead.Seal(nil, nonce, []byte(plaintext), nil)
	combined := make([]byte, 0, nonceBytes+len(sealed))
	combined = append(combined, nonce...)
	combined = append(combined, sealed...)
	return base64.StdEncoding.EncodeToString(combined), nil
}

// Decrypt 解码并验证 AES-GCM 密文。
func (c *Cipher) Decrypt(encoded string) (string, error) {
	if c == nil || c.aead == nil {
		return "", errors.New("加密器未初始化")
	}
	combined, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("解码密文失败: %w", err)
	}
	if len(combined) < nonceBytes {
		return "", errors.New("密文长度不足")
	}
	plaintext, err := c.aead.Open(nil, combined[:nonceBytes], combined[nonceBytes:], nil)
	if err != nil {
		return "", fmt.Errorf("解密失败: %w", err)
	}
	return string(plaintext), nil
}
