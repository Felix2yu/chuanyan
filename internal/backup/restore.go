package backup

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Restore 从 zip 恢复数据目录。目标已有数据库时默认拒绝，需要 force 才覆盖。
// 调用方必须先停止正在运行的服务：恢复到正在写入的库会破坏一致性。
func Restore(dataDir string, source io.Reader, force bool, log io.Writer) error {
	dbPath := filepath.Join(dataDir, dbFileName)
	if !force {
		if _, err := os.Stat(dbPath); err == nil {
			return fmt.Errorf("目标目录已有 %s；确认覆盖请加 --force（请先停止服务）", dbPath)
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}

	archive, err := os.CreateTemp(dataDir, ".restore-*.zip")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	archivePath := archive.Name()
	defer os.Remove(archivePath)
	if _, err := io.Copy(archive, source); err != nil {
		archive.Close()
		return fmt.Errorf("读取备份数据失败: %w", err)
	}
	if err := archive.Close(); err != nil {
		return fmt.Errorf("写入临时文件失败: %w", err)
	}

	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("备份不是合法 zip: %w", err)
	}
	defer reader.Close()

	manifest, err := readManifest(reader.File)
	if err != nil {
		return err
	}
	if manifest == nil {
		fmt.Fprintln(log, "警告：备份缺少 manifest.json，跳过校验和验证")
	}

	staging, err := os.MkdirTemp(dataDir, ".restore-stage-")
	if err != nil {
		return fmt.Errorf("创建暂存目录失败: %w", err)
	}
	defer os.RemoveAll(staging)

	var files int
	for _, entry := range reader.File {
		name := entry.Name
		if name == manifestName {
			continue
		}
		clean := path.Clean(name)
		if !allowedRestorePath(clean) || strings.Contains(name, "\\") {
			return fmt.Errorf("备份包含不允许的路径 %q", name)
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		target := filepath.Join(staging, filepath.FromSlash(clean))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return fmt.Errorf("创建目录失败: %w", err)
		}
		if err := extractEntry(entry, target); err != nil {
			return err
		}
		files++
	}
	if manifest != nil {
		for _, file := range manifest.Files {
			if err := verifyPiece(file, staging); err != nil {
				return err
			}
		}
	}
	if _, err := os.Stat(filepath.Join(staging, dbFileName)); err != nil {
		return fmt.Errorf("备份缺少 %s", dbFileName)
	}
	if _, err := os.Stat(filepath.Join(staging, secretFileName)); err != nil {
		return fmt.Errorf("备份缺少 %s", secretFileName)
	}

	// 覆盖前清理旧库与其 WAL/SHM，避免旧日志作用到新库。
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("清理旧数据库失败: %w", err)
		}
	}
	if err := os.Rename(filepath.Join(staging, dbFileName), dbPath); err != nil {
		return fmt.Errorf("恢复数据库失败: %w", err)
	}
	if err := os.Rename(filepath.Join(staging, secretFileName), filepath.Join(dataDir, secretFileName)); err != nil {
		return fmt.Errorf("恢复密钥失败: %w", err)
	}
	attachmentsTarget := filepath.Join(dataDir, attachmentsDir)
	if _, err := os.Stat(filepath.Join(staging, attachmentsDir)); err == nil {
		if err := os.RemoveAll(attachmentsTarget); err != nil {
			return fmt.Errorf("清理旧附件目录失败: %w", err)
		}
		if err := os.Rename(filepath.Join(staging, attachmentsDir), attachmentsTarget); err != nil {
			return fmt.Errorf("恢复附件目录失败: %w", err)
		}
	}
	if err := os.Chmod(dbPath, 0o600); err != nil {
		return fmt.Errorf("设置数据库权限失败: %w", err)
	}
	fmt.Fprintf(log, "已恢复 %d 个文件到 %s\n", files, dataDir)
	return nil
}

func allowedRestorePath(name string) bool {
	if name == dbFileName || name == secretFileName {
		return true
	}
	if name == attachmentsDir {
		return true
	}
	if strings.HasPrefix(name, attachmentsDir+"/") {
		return !strings.HasPrefix(name, "../") && !path.IsAbs(name)
	}
	return false
}

func readManifest(entries []*zip.File) (*manifest, error) {
	for _, entry := range entries {
		if entry.Name != manifestName {
			continue
		}
		file, err := entry.Open()
		if err != nil {
			return nil, fmt.Errorf("读取清单失败: %w", err)
		}
		defer file.Close()
		var value manifest
		if err := json.NewDecoder(io.LimitReader(file, 16*1024*1024)).Decode(&value); err != nil {
			return nil, fmt.Errorf("解析清单失败: %w", err)
		}
		return &value, nil
	}
	return nil, nil
}

func extractEntry(entry *zip.File, target string) error {
	file, err := entry.Open()
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", entry.Name, err)
	}
	defer file.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("写入 %s 失败: %w", entry.Name, err)
	}
	defer out.Close()
	if _, err := io.Copy(out, io.LimitReader(file, 1<<31)); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", entry.Name, err)
	}
	return nil
}

func verifyPiece(file manifestFile, root string) error {
	handle, err := os.Open(filepath.Join(root, filepath.FromSlash(file.Name)))
	if err != nil {
		return fmt.Errorf("清单条目 %s 缺失: %w", file.Name, err)
	}
	defer handle.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, handle); err != nil {
		return fmt.Errorf("计算 %s 校验和失败: %w", file.Name, err)
	}
	got := hex.EncodeToString(hasher.Sum(nil))
	if got != file.SHA256 {
		return fmt.Errorf("%s 校验和不匹配", file.Name)
	}
	return nil
}
