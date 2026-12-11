// Package secret 管理用于敏感字段加密的本地密钥文件。
package secret

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
)

const keyBytes = 32

// Ensure 读取或创建 dataDir/secret.key，权限始终收紧为 0600。
func Ensure(dataDir string) ([]byte, error) {
	path := filepath.Join(dataDir, "secret.key")
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) < keyBytes {
			return nil, fmt.Errorf("密钥文件长度不足: %s", path)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, fmt.Errorf("修正密钥文件权限失败: %w", err)
		}
		return key, nil
	}
	if !os.IsNotExist(err) {
		return nil, fmt.Errorf("读取密钥文件失败: %w", err)
	}

	key = make([]byte, keyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("生成密钥失败: %w", err)
	}
	tmp, err := os.CreateTemp(dataDir, "secret-*.key")
	if err != nil {
		return nil, fmt.Errorf("创建密钥临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return nil, fmt.Errorf("设置密钥临时文件权限失败: %w", err)
	}
	if _, err := tmp.Write(key); err != nil {
		tmp.Close()
		return nil, fmt.Errorf("写入密钥失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return nil, fmt.Errorf("同步密钥失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("关闭密钥文件失败: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return nil, fmt.Errorf("保存密钥失败: %w", err)
	}
	return key, nil
}
