package attachment

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSaveOpenDelete(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	content := []byte("hello attachment")
	stored, err := store.Save("msg0001", "报告 v1.txt", bytes.NewReader(content), 1024)
	if err != nil {
		t.Fatalf("保存附件失败: %v", err)
	}
	if stored.Key != "msg0001.txt" {
		t.Fatalf("存储键 = %q，期望 msg0001.txt", stored.Key)
	}
	if stored.Name != "报告 v1.txt" {
		t.Fatalf("文件名 = %q", stored.Name)
	}
	if stored.MIMEType != "text/plain" {
		t.Fatalf("MIME = %q，期望 text/plain", stored.MIMEType)
	}
	if stored.Size != int64(len(content)) {
		t.Fatalf("大小 = %d，期望 %d", stored.Size, len(content))
	}
	sum := sha256.Sum256(content)
	if stored.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("SHA-256 不一致: %q", stored.SHA256)
	}

	file, err := store.Open(stored.Key)
	if err != nil {
		t.Fatalf("打开附件失败: %v", err)
	}
	got, err := io.ReadAll(file)
	file.Close()
	if err != nil {
		t.Fatalf("读取附件失败: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("下载字节不一致: %q", got)
	}

	if err := store.Delete(stored.Key); err != nil {
		t.Fatalf("删除附件失败: %v", err)
	}
	if _, err := store.Open(stored.Key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("删除后打开错误 = %v，期望 ErrNotFound", err)
	}
	// 重复删除保持幂等。
	if err := store.Delete(stored.Key); err != nil {
		t.Fatalf("重复删除失败: %v", err)
	}
}

func TestSaveTooLargeLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	_, err := store.Save("msg0002", "big.bin", bytes.NewReader(make([]byte, 2048)), 1024)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("错误 = %v，期望 ErrTooLarge", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取目录失败: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("超限上传不应残留文件，得到 %d 个", len(entries))
	}
}

func TestSaveRejectsInvalidMessageID(t *testing.T) {
	store := New(t.TempDir())
	for _, id := range []string{"", "../evil", "a/b", strings.Repeat("a", 65)} {
		if _, err := store.Save(id, "a.txt", strings.NewReader("x"), 16); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("message ID %q 错误 = %v，期望 ErrInvalidKey", id, err)
		}
	}
}

func TestSaveSanitizesFilename(t *testing.T) {
	store := New(t.TempDir())
	stored, err := store.Save("msg0003", "../../etc/passwd", strings.NewReader("x"), 16)
	if err != nil {
		t.Fatalf("保存附件失败: %v", err)
	}
	if stored.Key != "msg0003" || stored.Name != "passwd" {
		t.Fatalf("路径穿越未被清理: key=%q name=%q", stored.Key, stored.Name)
	}
	finalPath := filepath.Join(store.Dir(), stored.Key)
	if _, err := os.Stat(finalPath); err != nil {
		t.Fatalf("附件未落在目标目录: %v", err)
	}
}

func TestSaveDropsUnsafeExtension(t *testing.T) {
	store := New(t.TempDir())
	stored, err := store.Save("msg0004", "weird.sh-", strings.NewReader("x"), 16)
	if err != nil {
		t.Fatalf("保存附件失败: %v", err)
	}
	if stored.Key != "msg0004" {
		t.Fatalf("不安全扩展名应被丢弃，得到 %q", stored.Key)
	}
}

func TestOpenRejectsUnsafeKey(t *testing.T) {
	store := New(t.TempDir())
	for _, key := range []string{"../msg0001.txt", "a/b", ""} {
		if _, err := store.Open(key); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("键 %q 错误 = %v，期望 ErrInvalidKey", key, err)
		}
	}
}

func TestRemoveOrphans(t *testing.T) {
	dir := t.TempDir()
	st := New(dir)
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("abc123.txt")
	write("zzz999.txt")
	write(".upload-old")
	write(".upload-new")
	write("notes.md.bak")
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, ".upload-old"), old, old); err != nil {
		t.Fatal(err)
	}

	known := map[string]struct{}{"abc123.txt": {}}
	removed, err := st.RemoveOrphans(known, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("回收失败: %v", err)
	}
	if removed != 2 {
		t.Fatalf("回收数量 = %d，期望 2（孤儿 + 旧临时文件）", removed)
	}
	for name, want := range map[string]bool{
		"abc123.txt":   true,
		"zzz999.txt":   false,
		".upload-old":  false,
		".upload-new":  true,
		"notes.md.bak": true,
	} {
		_, err := os.Stat(filepath.Join(dir, name))
		if want && err != nil {
			t.Errorf("%s 不应被删除: %v", name, err)
		}
		if !want && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s 应被删除，stat err = %v", name, err)
		}
	}
}

func TestReadTextAttachment(t *testing.T) {
	dir := t.TempDir()
	st := New(dir)
	stored, err := st.Save("readText0001", "note.txt", strings.NewReader("构建完成\n全部通过"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	text, ok, err := st.ReadText(stored.Key, 64*1024)
	if err != nil || !ok || !strings.Contains(text, "全部通过") {
		t.Fatalf("读取文本附件失败: ok=%v err=%v text=%q", ok, err, text)
	}

	binary, err := st.Save("readText0002", "blob.bin", bytes.NewReader([]byte{0x00, 0x01, 0xff}), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.ReadText(binary.Key, 64*1024); err != nil || ok {
		t.Fatalf("二进制附件不应返回文本: ok=%v err=%v", ok, err)
	}
}
