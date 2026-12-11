package backup_test

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/backup"
	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/store"
)

func tempStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(config.Config{
		DataDir:          dir,
		InstanceName:     "backup-test",
		DefaultRetention: 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	return dir
}

func TestRunExportsDatabaseAndAttachments(t *testing.T) {
	dir := tempStore(t)

	attDir := filepath.Join(dir, "attachments", "ab")
	if err := os.MkdirAll(attDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "abc.bin"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, log bytes.Buffer
	if err := backup.Run(dir, &out, &log); err != nil {
		t.Fatalf("run: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatalf("输出不是合法 zip: %v", err)
	}
	seen := map[string]bool{}
	for _, f := range zr.File {
		seen[f.Name] = true
	}
	if !seen["chuanyan.db"] {
		t.Errorf("zip 缺少 chuanyan.db，实际有 %v", seen)
	}
	if !seen["attachments/ab/abc.bin"] {
		t.Errorf("zip 缺少附件，实际有 %v", seen)
	}

	// stdout 只承载数据：日志写到了 stderr 侧。
	if strings.TrimSpace(log.String()) == "" {
		t.Error("stderr 没有进度日志")
	}

	// 快照必须是可打开的 SQLite 库（魔数 "SQLite format 3"）。
	for _, f := range zr.File {
		if f.Name != "chuanyan.db" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		head := make([]byte, 15)
		if _, err := io.ReadFull(rc, head); err != nil {
			t.Fatalf("读快照头: %v", err)
		}
		_ = rc.Close()
		if string(head) != "SQLite format 3" {
			t.Errorf("快照不是 SQLite 库：%q", head)
		}
	}
}

func TestRunFailsWhenDatabaseMissing(t *testing.T) {
	dir := t.TempDir() // 空目录：绝不能在这里创建空库
	var out, log bytes.Buffer
	err := backup.Run(dir, &out, &log)
	if err == nil {
		t.Fatal("数据库不存在时应当报错")
	}
	if !strings.Contains(err.Error(), "找不到数据库") {
		t.Errorf("错误信息不可定位：%v", err)
	}
	if out.Len() != 0 {
		t.Errorf("失败时不应向 stdout 写数据，写了 %d 字节", out.Len())
	}
	if _, statErr := os.Stat(filepath.Join(dir, "chuanyan.db")); !os.IsNotExist(statErr) {
		t.Error("失败路径不应静默创建空库")
	}
}
