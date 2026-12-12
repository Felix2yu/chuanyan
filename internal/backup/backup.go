// Package backup 提供在线一致性自导出：数据库快照 + 密钥 + 附件打成一个 zip。
package backup

import (
	"archive/zip"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	dbFileName     = "chuanyan.db"
	secretFileName = "secret.key"
	attachmentsDir = "attachments"
	manifestName   = "manifest.json"
	tempPrefix     = ".upload-"
)

type manifestFile struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type manifest struct {
	FormatVersion int            `json:"format_version"`
	CreatedAt     string         `json:"created_at"`
	Files         []manifestFile `json:"files"`
}

// Run 把数据目录导出为 zip 写到 w。
//
// 契约：
//   - stdout/w 只承载备份数据，进度与错误一律写 log（stderr）
//   - 数据库不存在时报错，不静默创建空库
//   - 用 VACUUM INTO 取事务级一致快照，而不是复制 .db / -wal / -shm
//   - secret.key 必须一并备份：丢失后已保存的 Webhook 敏感头无法解密
//   - 附件必须一并备份：消息里的附件引用指向 attachments/ 下的文件
func Run(dataDir string, w io.Writer, log io.Writer) error {
	dbPath := filepath.Join(dataDir, dbFileName)
	if _, err := os.Stat(dbPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("找不到数据库 %s：先用 serve 启动过一次再备份", dbPath)
		}
		return err
	}
	secretPath := filepath.Join(dataDir, secretFileName)
	if _, err := os.Stat(secretPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("找不到密钥文件 %s：缺少它无法解密已保存的规则请求头", secretPath)
		}
		return err
	}

	tmpDir, err := os.MkdirTemp("", "chuanyan-backup-")
	if err != nil {
		return fmt.Errorf("创建临时目录: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	snapshot := filepath.Join(tmpDir, dbFileName)

	// mode=ro：导出进程绝不改 schema、不建目录、不产空库。
	dsn := "file:" + filepath.ToSlash(dbPath) + "?mode=ro&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("打开数据库: %w", err)
	}
	defer db.Close()
	if _, err := db.Exec(`VACUUM INTO ?`, snapshot); err != nil {
		return fmt.Errorf("导出快照: %w", err)
	}

	zw := zip.NewWriter(w)
	entries := make([]manifestFile, 0, 16)
	add := func(dst, src string, optional bool) error {
		f, err := os.Open(src)
		if err != nil {
			// 附件可能在清理器并行删除；单个文件消失不应让整次备份失败。
			if optional && errors.Is(err, fs.ErrNotExist) {
				fmt.Fprintf(log, "跳过已消失的附件 %s\n", dst)
				return nil
			}
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = dst
		hdr.Method = zip.Deflate
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		hasher := sha256.New()
		written, err := io.Copy(io.MultiWriter(fw, hasher), f)
		if err != nil {
			return err
		}
		entries = append(entries, manifestFile{Name: dst, Size: written, SHA256: hex.EncodeToString(hasher.Sum(nil))})
		return nil
	}

	if err := add(dbFileName, snapshot, false); err != nil {
		return fmt.Errorf("打包数据库: %w", err)
	}
	if err := add(secretFileName, secretPath, false); err != nil {
		return fmt.Errorf("打包密钥: %w", err)
	}

	root := filepath.Join(dataDir, attachmentsDir)
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // 没有附件目录是正常状态
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		// 上传中的临时文件不属于数据，打进去只会让恢复多出垃圾。
		if strings.HasPrefix(d.Name(), tempPrefix) {
			return nil
		}
		rel, err := filepath.Rel(dataDir, path)
		if err != nil {
			return err
		}
		return add(filepath.ToSlash(rel), path, true)
	}); err != nil {
		return fmt.Errorf("打包附件: %w", err)
	}

	manifestHeader := &zip.FileHeader{Name: manifestName, Method: zip.Deflate}
	manifestHeader.SetModTime(time.Now())
	manifestWriter, err := zw.CreateHeader(manifestHeader)
	if err != nil {
		return fmt.Errorf("写入清单: %w", err)
	}
	if err := json.NewEncoder(manifestWriter).Encode(manifest{
		FormatVersion: 1,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		Files:         entries,
	}); err != nil {
		return fmt.Errorf("写入清单: %w", err)
	}

	if err := zw.Close(); err != nil {
		return fmt.Errorf("写出备份: %w", err)
	}
	fmt.Fprintf(log, "已打包 %d 个文件（含 manifest.json）\n", len(entries))
	return nil
}
