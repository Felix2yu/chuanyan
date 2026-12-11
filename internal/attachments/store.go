package attachments

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var ErrTooLarge = errors.New("attachment too large")

type Store struct {
	root     string
	maxBytes int64
}

func New(root string, maxBytes int64) (*Store, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &Store{root: root, maxBytes: maxBytes}, nil
}

func (s *Store) MaxBytes() int64 { return s.maxBytes }

func (s *Store) Save(id, name string, data []byte) (path, contentType string, err error) {
	if int64(len(data)) > s.maxBytes {
		return "", "", ErrTooLarge
	}
	name = SafeName(name)
	sum := sha256.Sum256([]byte(id))
	dir := filepath.Join(s.root, hex.EncodeToString(sum[:1]))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	path = filepath.Join(dir, id+".bin")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", "", err
	}
	contentType = http.DetectContentType(data)
	if byExt := mime.TypeByExtension(filepath.Ext(name)); byExt != "" && (contentType == "application/octet-stream" || strings.HasPrefix(contentType, "text/plain")) {
		contentType = byExt
	}
	return path, contentType, nil
}

func (s *Store) Delete(path string) error {
	if path == "" {
		return nil
	}
	cleanRoot, err := filepath.Abs(s.root)
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(abs, cleanRoot+string(filepath.Separator)) {
		return fmt.Errorf("refusing to delete outside attachment root")
	}
	err = os.Remove(abs)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func SafeName(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	name = strings.ReplaceAll(name, "\x00", "")
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == "/" {
		return "attachment"
	}
	if len(name) > 180 {
		name = name[:180]
	}
	return name
}
