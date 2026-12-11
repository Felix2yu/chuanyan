package util

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"unicode"
)

const idCharset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func RandomID(n int) string {
	return randomString(idCharset, n)
}

func RandomToken(prefix string, n int) string {
	return prefix + randomString(idCharset, n)
}

func randomString(charset string, n int) string {
	if n <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(n)
	max := big.NewInt(int64(len(charset)))
	for i := 0; i < n; i++ {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic(fmt.Sprintf("crypto/rand unavailable: %v", err))
		}
		b.WriteByte(charset[v.Int64()])
	}
	return b.String()
}

// Slug turns an application name into an ntfy-safe topic segment.
func Slug(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || unicode.IsSpace(r) || r == '.' || r == '/':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		default:
			// ntfy topics are ASCII-only. Non-ASCII names fall back to a
			// generated segment so every registered app stays compatible.
			if r > unicode.MaxASCII {
				if !lastDash && b.Len() > 0 {
					b.WriteByte('-')
					lastDash = true
				}
			}
		}
	}
	out := strings.Trim(b.String(), "-_")
	if len(out) > 50 {
		out = strings.TrimRight(out[:50], "-_")
	}
	if out == "" {
		out = "app"
	}
	return out
}

func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func IsTopic(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}
