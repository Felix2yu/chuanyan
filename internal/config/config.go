package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var durationWithUnitsRegex = regexp.MustCompile(`(?i)^(\d+(?:\.\d+)?)\s*(s|secs?|seconds?|m|mins?|minutes?|h|hours?|d|days?)$`)

// Version 是运行版本号。它只能由 main 包在启动时用 -X 注入的值覆盖，
// 不要在其它地方赋值——版本号唯一来源是 git tag（见 docs/release.md）。
var Version = "dev"

type Config struct {
	Listen              string
	DataDir             string
	BaseURL             string
	AdminToken          string
	AppsRoot            string
	InstanceName        string
	AllowLocalAnonymous bool
	DefaultRetention    time.Duration
	AttachmentMaxBytes  int64
	MessageMaxBytes     int64
	TitleMaxBytes       int
	TagsMaxBytes        int
	Keepalive           time.Duration
	PruneInterval       time.Duration
	CORSOrigin          string
}

func FromEnv() (Config, error) {
	cfg := Config{
		Listen:              env("CHUANYAN_LISTEN", "127.0.0.1:8787"),
		DataDir:             env("CHUANYAN_DATA_DIR", "./data"),
		BaseURL:             env("CHUANYAN_BASE_URL", "http://127.0.0.1:8787"),
		AdminToken:          env("CHUANYAN_TOKEN", ""),
		AppsRoot:            env("CHUANYAN_APPS_ROOT", ""),
		InstanceName:        env("CHUANYAN_INSTANCE_NAME", "传言"),
		AllowLocalAnonymous: envBool("CHUANYAN_ALLOW_LOCAL_ANON", true),
		AttachmentMaxBytes:  envInt64("CHUANYAN_ATTACHMENT_MAX_MB", 25) << 20,
		MessageMaxBytes:     envInt64("CHUANYAN_MESSAGE_MAX_KB", 64) << 10,
		TitleMaxBytes:       1024,
		TagsMaxBytes:        512,
		CORSOrigin:          env("CHUANYAN_CORS_ORIGIN", "*"),
	}
	var err error
	cfg.DefaultRetention, err = ParseDuration(env("CHUANYAN_RETENTION", "720h"))
	if err != nil {
		return cfg, fmt.Errorf("CHUANYAN_RETENTION: %w", err)
	}
	cfg.Keepalive, err = ParseDuration(env("CHUANYAN_KEEPALIVE", "45s"))
	if err != nil {
		return cfg, fmt.Errorf("CHUANYAN_KEEPALIVE: %w", err)
	}
	cfg.PruneInterval, err = ParseDuration(env("CHUANYAN_PRUNE_INTERVAL", "30s"))
	if err != nil {
		return cfg, fmt.Errorf("CHUANYAN_PRUNE_INTERVAL: %w", err)
	}
	cfg.DataDir = expandHome(cfg.DataDir)
	cfg.AppsRoot = expandHome(cfg.AppsRoot)
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.DataDir == "" {
		cfg.DataDir = "./data"
	}
	return cfg, nil
}

// ParseDuration understands Go durations plus whole days, and the special
// values "forever", "never" and "0" (all meaning no expiry).
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "", "forever", "never", "infinite", "0":
		return 0, nil
	}
	if d, err := time.ParseDuration(s); err == nil {
		if d < 0 {
			return 0, fmt.Errorf("duration must not be negative")
		}
		return d, nil
	}
	if m := durationWithUnitsRegex.FindStringSubmatch(s); m != nil {
		n, err := strconv.ParseFloat(m[1], 64)
		if err == nil && n >= 0 {
			switch strings.ToLower(m[2])[0] {
			case 'd':
				return time.Duration(n * 24 * float64(time.Hour)), nil
			case 'h':
				return time.Duration(n * float64(time.Hour)), nil
			case 'm':
				return time.Duration(n * float64(time.Minute)), nil
			case 's':
				return time.Duration(n * float64(time.Second)), nil
			}
		}
	}
	return 0, fmt.Errorf("invalid duration %q", s)
}

func FormatDuration(d time.Duration) string {
	if d <= 0 {
		return "forever"
	}
	if d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return d.String()
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func envInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
	}
	return path
}
