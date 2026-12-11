package secret

import (
	"strings"
	"testing"
)

func TestCipherRoundTrip(t *testing.T) {
	key := []byte(strings.Repeat("k", keyBytes))
	cipher, err := NewCipher(key)
	if err != nil {
		t.Fatalf("创建加密器失败: %v", err)
	}
	plaintext := `{"Authorization":"Bearer secret-token"}`
	first, err := cipher.Encrypt(plaintext)
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	second, err := cipher.Encrypt(plaintext)
	if err != nil {
		t.Fatalf("二次加密失败: %v", err)
	}
	if first == second {
		t.Fatal("相同明文应生成不同密文")
	}
	if strings.Contains(first, "secret-token") {
		t.Fatal("密文泄露了明文")
	}
	decoded, err := cipher.Decrypt(first)
	if err != nil {
		t.Fatalf("解密失败: %v", err)
	}
	if decoded != plaintext {
		t.Fatalf("解密结果 = %q", decoded)
	}
}

func TestCipherRejectsTamperedCiphertext(t *testing.T) {
	cipher, err := NewCipher([]byte(strings.Repeat("k", keyBytes)))
	if err != nil {
		t.Fatalf("创建加密器失败: %v", err)
	}
	encrypted, err := cipher.Encrypt("value")
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	tampered := encrypted[:len(encrypted)-2] + "AA"
	if _, err := cipher.Decrypt(tampered); err == nil {
		t.Fatal("篡改后的密文应解密失败")
	}
	if _, err := NewCipher([]byte("short")); err == nil {
		t.Fatal("过短的密钥应被拒绝")
	}
}
