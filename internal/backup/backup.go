package backup

import (
	"archive/zip"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const (
	// dbFileName 与 internal/store 里的落盘名保持一致。
	dbFileName = "chuanyan.db"
	// attachments 是附件目录名（相对数据目录）。
	attachments = "attachments"
)

// Run 把「数据库 + 附件」打成 zip 写到 w。
//
// 契约见 Felix2yu/.github/docs/backup.md：
//   - 只读打开数据库；文件不存在时报错，不静默创建空库
//   - 用 VACUUM INTO 取事务级一致的快照，而不是复制 .db / -wal / -shm
//     （活跃写入下直接复制会周期性产出损坏副本）
//   - stdout 只承载备份数据，进度与错误一律走 log（stderr）
//
// 附件一并打包是有意的：消息里的附件引用指向 attachments/ 下的文件，
// 只导出数据库会让恢复后的消息全部指向不存在的附件。
func Run(dataDir string, w io.Writer, log io.Writer) error {
	dbPath := filepath.Join(dataDir, dbFileName)
	if _, err := os.Stat(dbPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("找不到数据库 %s：先用 serve 启动过一次再备份", dbPath)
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
	files := 0
	add := func(dst, src string) error {
		info, err := os.Stat(src)
		if err != nil {
			return err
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
		f, err := os.Open(src)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := io.Copy(fw, f); err != nil {
			return err
		}
		files++
		return nil
	}

	if err := add(dbFileName, snapshot); err != nil {
		return fmt.Errorf("打包数据库: %w", err)
	}

	root := filepath.Join(dataDir, attachments)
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
		rel, err := filepath.Rel(dataDir, path)
		if err != nil {
			return err
		}
		return add(filepath.ToSlash(rel), path)
	}); err != nil {
		return fmt.Errorf("打包附件: %w", err)
	}

	if err := zw.Close(); err != nil {
		return fmt.Errorf("写出备份: %w", err)
	}
	fmt.Fprintf(log, "已打包 %d 个文件\n", files)
	return nil
}
