// Package attachment 负责本地附件落盘：大小限制、原子写入、哈希与 MIME 探测。
package attachment

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// 附件存储错误。
var (
	// ErrTooLarge 表示附件超过大小限制。
	ErrTooLarge = errors.New("attachment too large")
	// ErrInvalidKey 表示 message ID 或存储键不合法。
	ErrInvalidKey = errors.New("invalid attachment key")
	// ErrNotFound 表示附件文件不存在。
	ErrNotFound = errors.New("attachment not found")
)

var (
	storageKeyPattern = regexp.MustCompile(`^[A-Za-z0-9]+(\.[A-Za-z0-9]{1,10})?$`)
	extensionPattern  = regexp.MustCompile(`^\.[A-Za-z0-9]{1,10}$`)
)

const (
	defaultName  = "attachment"
	maxNameBytes = 255
	// tempUploadPrefix 与 Save 的 os.CreateTemp 模板一致。
	tempUploadPrefix = ".upload-"
)

// Stored 是一次成功落盘的附件元数据。
type Stored struct {
	Key       string
	Name      string
	MIMEType  string
	Size      int64
	SHA256    string
	CreatedAt int64
}

// Store 管理某个目录下的附件文件。
type Store struct {
	dir string
}

// New 创建附件存储并确保目录存在。
func New(dir string) *Store {
	_ = os.MkdirAll(dir, 0o700)
	return &Store{dir: dir}
}

// Dir 返回附件目录。
func (s *Store) Dir() string {
	return s.dir
}

// Save 流式写入附件：先写临时文件并计算哈希，成功后原子重命名，超限时不留下任何文件。
func (s *Store) Save(messageID, filename string, body io.Reader, limit int64) (*Stored, error) {
	if !model.ValidMessageID(messageID) {
		return nil, fmt.Errorf("%w: 消息 ID", ErrInvalidKey)
	}
	if limit <= 0 {
		return nil, errors.New("附件大小限制必须大于 0")
	}
	name, extension := normalizeName(filename)
	key := messageID + extension
	if !storageKeyPattern.MatchString(key) {
		return nil, fmt.Errorf("%w: 存储键", ErrInvalidKey)
	}
	temp, err := os.CreateTemp(s.dir, tempUploadPrefix+"*")
	if err != nil {
		return nil, fmt.Errorf("创建附件临时文件失败: %w", err)
	}
	tempPath := temp.Name()
	discard := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}
	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(temp, hasher), io.LimitReader(body, limit+1))
	if err != nil {
		discard()
		return nil, fmt.Errorf("写入附件失败: %w", err)
	}
	if written > limit {
		discard()
		return nil, ErrTooLarge
	}
	if err := temp.Sync(); err != nil {
		discard()
		return nil, fmt.Errorf("同步附件失败: %w", err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return nil, fmt.Errorf("关闭附件失败: %w", err)
	}
	finalPath := filepath.Join(s.dir, key)
	if err := os.Rename(tempPath, finalPath); err != nil {
		_ = os.Remove(tempPath)
		return nil, fmt.Errorf("保存附件失败: %w", err)
	}
	return &Stored{
		Key:       key,
		Name:      name,
		MIMEType:  detectMIMEType(name, finalPath),
		Size:      written,
		SHA256:    hex.EncodeToString(hasher.Sum(nil)),
		CreatedAt: time.Now().Unix(),
	}, nil
}

// Open 打开附件文件供下载，调用方负责关闭。
func (s *Store) Open(key string) (*os.File, error) {
	if !storageKeyPattern.MatchString(key) {
		return nil, ErrInvalidKey
	}
	file, err := os.Open(filepath.Join(s.dir, key))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("打开附件失败: %w", err)
	}
	return file, nil
}

// Delete 删除附件文件；文件不存在视为成功。
func (s *Store) Delete(key string) error {
	if !storageKeyPattern.MatchString(key) {
		return ErrInvalidKey
	}
	if err := os.Remove(filepath.Join(s.dir, key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除附件失败: %w", err)
	}
	return nil
}

// ReadText 读取文本附件正文用于全文检索；非 UTF-8、含 NUL 或超过 limit 时返回 false。
func (s *Store) ReadText(key string, limit int64) (string, bool, error) {
	if limit <= 0 {
		return "", false, nil
	}
	file, err := s.Open(key)
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return "", false, fmt.Errorf("读取附件失败: %w", err)
	}
	if int64(len(raw)) > limit || bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		return "", false, nil
	}
	return strings.TrimSpace(string(raw)), true, nil
}

// RemoveOrphans 删除附件目录里没有数据库记录的存储文件，以及早于 olderThan
// 的临时上传文件。目录中不符合存储键规则的文件一律不动。
func (s *Store) RemoveOrphans(known map[string]struct{}, olderThan time.Time) (int, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("读取附件目录失败: %w", err)
	}
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		switch {
		case strings.HasPrefix(name, tempUploadPrefix):
			info, err := entry.Info()
			if err != nil || !info.ModTime().Before(olderThan) {
				continue
			}
		case storageKeyPattern.MatchString(name):
			if _, ok := known[name]; ok {
				continue
			}
		default:
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, fmt.Errorf("删除孤儿附件失败: %w", err)
		}
		removed++
	}
	return removed, nil
}

// normalizeName 取安全的文件基名与扩展名，扩展名只保留字母数字，避免路径穿越。
func normalizeName(filename string) (string, string) {
	name := strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/")
	name = path.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == "/" || name == ".." {
		name = defaultName
	}
	if len(name) > maxNameBytes {
		extension := path.Ext(name)
		base := []rune(strings.TrimSuffix(name, extension))
		for len(string(base))+len(extension) > maxNameBytes && len(base) > 0 {
			base = base[:len(base)-1]
		}
		name = string(base) + extension
	}
	extension := strings.ToLower(path.Ext(name))
	if !extensionPattern.MatchString(extension) {
		extension = ""
	}
	return name, extension
}

// detectMIMEType 先按扩展名判断，无法确定时读取文件头探测。
func detectMIMEType(name, filePath string) string {
	if extension := strings.ToLower(path.Ext(name)); extension != "" {
		if value := mime.TypeByExtension(extension); value != "" {
			return mediaType(value)
		}
	}
	file, err := os.Open(filePath)
	if err != nil {
		return "application/octet-stream"
	}
	defer file.Close()
	buffer := make([]byte, 512)
	read, err := io.ReadFull(file, buffer)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "application/octet-stream"
	}
	return mediaType(http.DetectContentType(buffer[:read]))
}

func mediaType(value string) string {
	if parsed, _, err := mime.ParseMediaType(value); err == nil && parsed != "" {
		return parsed
	}
	return value
}
