package backup_test

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/backup"
)

func TestRestoreRoundTrip(t *testing.T) {
	source := initDataDir(t)
	attachmentDir := filepath.Join(source, "attachments")
	if err := os.MkdirAll(attachmentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attachmentDir, "note.txt"), []byte("restored"), 0o644); err != nil {
		t.Fatal(err)
	}

	var archive bytes.Buffer
	if err := backup.Run(source, &archive, io.Discard); err != nil {
		t.Fatalf("备份失败: %v", err)
	}

	target := t.TempDir()
	if err := backup.Restore(target, bytes.NewReader(archive.Bytes()), false, io.Discard); err != nil {
		t.Fatalf("恢复失败: %v", err)
	}

	db, err := os.ReadFile(filepath.Join(target, "chuanyan.db"))
	if err != nil || !bytes.HasPrefix(db, []byte("SQLite format 3")) {
		t.Fatalf("数据库未恢复或损坏: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "secret.key")); err != nil {
		t.Fatalf("密钥未恢复: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(target, "attachments", "note.txt"))
	if err != nil || string(content) != "restored" {
		t.Fatalf("附件未恢复: %v %q", err, content)
	}
}

func TestRestoreRefusesExistingDatabase(t *testing.T) {
	source := initDataDir(t)
	var archive bytes.Buffer
	if err := backup.Run(source, &archive, io.Discard); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "chuanyan.db"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := backup.Restore(target, bytes.NewReader(archive.Bytes()), false, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("已有数据库时应要求 force: %v", err)
	}
}

func TestRestoreRejectsUnsafePaths(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, _ := writer.Create("../evil.txt")
	_, _ = entry.Write([]byte("x"))
	db, _ := writer.Create("chuanyan.db")
	_, _ = db.Write([]byte("x"))
	secret, _ := writer.Create("secret.key")
	_, _ = secret.Write([]byte("x"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	err := backup.Restore(t.TempDir(), bytes.NewReader(archive.Bytes()), false, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "不允许的路径") {
		t.Fatalf("应拒绝路径穿越: %v", err)
	}
}

func TestRestoreRejectsChecksumMismatch(t *testing.T) {
	source := initDataDir(t)
	attachmentDir := filepath.Join(source, "attachments")
	if err := os.MkdirAll(attachmentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attachmentDir, "note.txt"), []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := backup.Run(source, &archive, io.Discard); err != nil {
		t.Fatal(err)
	}

	reader, err := zip.NewReader(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var tampered bytes.Buffer
	rewriter := zip.NewWriter(&tampered)
	for _, entry := range reader.File {
		target, _ := rewriter.Create(entry.Name)
		if entry.Name == "attachments/note.txt" {
			_, _ = target.Write([]byte("tampered"))
			continue
		}
		source, _ := entry.Open()
		_, _ = io.Copy(target, source)
		source.Close()
	}
	if err := rewriter.Close(); err != nil {
		t.Fatal(err)
	}

	err = backup.Restore(t.TempDir(), bytes.NewReader(tampered.Bytes()), false, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "校验和不匹配") {
		t.Fatalf("应拒绝被篡改的备份: %v", err)
	}
}
