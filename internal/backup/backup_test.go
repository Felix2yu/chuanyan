package backup_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/backup"
	"github.com/Felix2yu/chuanyan/internal/secret"
	"github.com/Felix2yu/chuanyan/internal/store"
)

func initDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "chuanyan.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	if _, err := secret.Ensure(dir); err != nil {
		t.Fatalf("ensure secret: %v", err)
	}
	return dir
}

func namesIn(t *testing.T, out *bytes.Buffer) map[string]*zip.File {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatalf("输出不是合法 zip: %v", err)
	}
	seen := map[string]*zip.File{}
	for _, f := range zr.File {
		seen[f.Name] = f
	}
	return seen
}

func TestRunExportsDatabaseSecretAndAttachments(t *testing.T) {
	dir := initDataDir(t)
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
	seen := namesIn(t, &out)
	for _, name := range []string{"chuanyan.db", "secret.key", "attachments/ab/abc.bin"} {
		if seen[name] == nil {
			t.Errorf("zip 缺少 %s，实际有 %v", name, seen)
		}
	}
	if strings.TrimSpace(log.String()) == "" {
		t.Error("进度日志应写到 stderr 侧")
	}

	rc, err := seen["chuanyan.db"].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	head := make([]byte, 15)
	if _, err := io.ReadFull(rc, head); err != nil {
		t.Fatalf("读快照头: %v", err)
	}
	if string(head) != "SQLite format 3" {
		t.Errorf("快照不是 SQLite 库：%q", head)
	}
}

func TestRunFailsWhenDatabaseMissing(t *testing.T) {
	dir := t.TempDir()
	var out, log bytes.Buffer
	err := backup.Run(dir, &out, &log)
	if err == nil || !strings.Contains(err.Error(), "找不到数据库") {
		t.Fatalf("错误不可定位: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("失败时不应向 stdout 写数据，写了 %d 字节", out.Len())
	}
	if _, statErr := os.Stat(filepath.Join(dir, "chuanyan.db")); !os.IsNotExist(statErr) {
		t.Error("失败路径不应静默创建空库")
	}
}

func TestRunFailsWhenSecretMissing(t *testing.T) {
	dir := initDataDir(t)
	if err := os.Remove(filepath.Join(dir, "secret.key")); err != nil {
		t.Fatal(err)
	}
	var out, log bytes.Buffer
	err := backup.Run(dir, &out, &log)
	if err == nil || !strings.Contains(err.Error(), "找不到密钥文件") {
		t.Fatalf("错误不可定位: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("失败时不应向 stdout 写数据，写了 %d 字节", out.Len())
	}
}

func TestRunSkipsTempFilesAndWritesManifest(t *testing.T) {
	dir := initDataDir(t)
	attDir := filepath.Join(dir, "attachments")
	if err := os.MkdirAll(attDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "abc.bin"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, ".upload-stale"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, log bytes.Buffer
	if err := backup.Run(dir, &out, &log); err != nil {
		t.Fatalf("run: %v", err)
	}
	seen := namesIn(t, &out)
	if seen["manifest.json"] == nil {
		t.Fatalf("备份缺少 manifest.json，实际有 %v", seen)
	}
	if seen["attachments/.upload-stale"] != nil {
		t.Fatal("临时上传文件不应被打进备份")
	}
	manifestFile := seen["manifest.json"]
	rc, err := manifestFile.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	var manifest struct {
		FormatVersion int `json:"format_version"`
		Files         []struct {
			Name   string `json:"name"`
			Size   int64  `json:"size"`
			SHA256 string `json:"sha256"`
		} `json:"files"`
	}
	if err := json.NewDecoder(rc).Decode(&manifest); err != nil {
		t.Fatalf("解析清单失败: %v", err)
	}
	if manifest.FormatVersion != 1 {
		t.Fatalf("清单版本 = %d", manifest.FormatVersion)
	}
	sum := sha256.Sum256([]byte("hello"))
	want := hex.EncodeToString(sum[:])
	found := false
	for _, file := range manifest.Files {
		if file.Name == "attachments/abc.bin" {
			found = true
			if file.Size != 5 || file.SHA256 != want {
				t.Fatalf("清单条目异常: %+v", file)
			}
		}
	}
	if !found {
		t.Fatalf("清单缺少附件条目: %+v", manifest.Files)
	}
}
