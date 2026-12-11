package secret

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureCreatesSecureKeyOnce(t *testing.T) {
	dir := t.TempDir()
	first, err := Ensure(dir)
	if err != nil {
		t.Fatalf("首次创建密钥失败: %v", err)
	}
	if len(first) < keyBytes {
		t.Fatalf("密钥长度 = %d", len(first))
	}
	path := filepath.Join(dir, "secret.key")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("读取密钥文件失败: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("密钥文件权限 = %o，期望 600", info.Mode().Perm())
	}

	second, err := Ensure(dir)
	if err != nil {
		t.Fatalf("二次读取密钥失败: %v", err)
	}
	if string(first) != string(second) {
		t.Fatal("二次读取应返回同一密钥")
	}
}
