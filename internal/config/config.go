// Package config 负责从环境变量加载运行配置，并提供默认数据目录约定。
package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultAddr 默认只监听回环地址，避免个人服务无意暴露到局域网或公网。
	DefaultAddr                    = "127.0.0.1:8090"
	DefaultMaxMessageBytes         = 256 * 1024
	DefaultMaxAttachmentBytes      = 15 * 1024 * 1024
	DefaultMaxTotalAttachmentBytes = 1024 * 1024 * 1024
	DefaultRetentionSeconds        = 0
	DefaultCleanupInterval         = 15 * time.Minute
	DefaultHTTPTimeout             = 10 * time.Second
	DefaultShutdownTimeout         = 10 * time.Second
	DefaultIngressRate             = 2.0
	DefaultIngressBurst            = 40
)

// Config 是传言进程的全部运行时配置。
type Config struct {
	Addr                    string
	DataDir                 string
	AdminToken              string
	BaseURL                 string
	AppsRoot                string
	MaxMessageBytes         int64
	MaxAttachmentBytes      int64
	MaxTotalAttachmentBytes int64
	RetentionSeconds        int64
	CleanupInterval         time.Duration
	HTTPTimeout             time.Duration
	ShutdownTimeout         time.Duration
	IngressRate             float64
	IngressBurst            int
}

// Load 使用当前进程环境变量加载配置。
func Load() (Config, error) {
	return LoadFrom(os.Getenv)
}

// LoadFrom 便于测试注入环境变量读取函数。
func LoadFrom(getenv func(string) string) (Config, error) {
	dir, err := defaultDataDir()
	if err != nil {
		return Config{}, err
	}
	cfg := Config{
		Addr:                    DefaultAddr,
		DataDir:                 dir,
		AdminToken:              strings.TrimSpace(getenv("CHUANYAN_ADMIN_TOKEN")),
		BaseURL:                 strings.TrimSpace(getenv("CHUANYAN_BASE_URL")),
		MaxMessageBytes:         DefaultMaxMessageBytes,
		MaxAttachmentBytes:      DefaultMaxAttachmentBytes,
		MaxTotalAttachmentBytes: DefaultMaxTotalAttachmentBytes,
		RetentionSeconds:        DefaultRetentionSeconds,
		CleanupInterval:         DefaultCleanupInterval,
		HTTPTimeout:             DefaultHTTPTimeout,
		ShutdownTimeout:         DefaultShutdownTimeout,
		IngressRate:             DefaultIngressRate,
		IngressBurst:            DefaultIngressBurst,
	}
	if v := strings.TrimSpace(getenv("CHUANYAN_ADDR")); v != "" {
		cfg.Addr = v
	}
	if v := strings.TrimSpace(getenv("CHUANYAN_DATA_DIR")); v != "" {
		cfg.DataDir = v
	}
	if v := strings.TrimSpace(getenv("CHUANYAN_APPS_ROOT")); v != "" {
		cfg.AppsRoot = expandHome(v)
	}
	if err := intEnv(getenv, "CHUANYAN_MAX_MESSAGE_BYTES", &cfg.MaxMessageBytes, 1); err != nil {
		return Config{}, err
	}
	if err := intEnv(getenv, "CHUANYAN_MAX_ATTACHMENT_BYTES", &cfg.MaxAttachmentBytes, 1); err != nil {
		return Config{}, err
	}
	if err := intEnv(getenv, "CHUANYAN_MAX_TOTAL_ATTACHMENT_BYTES", &cfg.MaxTotalAttachmentBytes, 0); err != nil {
		return Config{}, err
	}
	if err := intEnv(getenv, "CHUANYAN_RETENTION_SECONDS", &cfg.RetentionSeconds, 0); err != nil {
		return Config{}, err
	}
	if err := durationEnv(getenv, "CHUANYAN_CLEANUP_INTERVAL", &cfg.CleanupInterval); err != nil {
		return Config{}, err
	}
	if err := durationEnv(getenv, "CHUANYAN_HTTP_TIMEOUT", &cfg.HTTPTimeout); err != nil {
		return Config{}, err
	}
	if err := durationEnv(getenv, "CHUANYAN_SHUTDOWN_TIMEOUT", &cfg.ShutdownTimeout); err != nil {
		return Config{}, err
	}
	if err := floatEnv(getenv, "CHUANYAN_INGRESS_RATE", &cfg.IngressRate); err != nil {
		return Config{}, err
	}
	burst := int64(cfg.IngressBurst)
	if err := intEnv(getenv, "CHUANYAN_INGRESS_BURST", &burst, 1); err != nil {
		return Config{}, err
	}
	cfg.IngressBurst = int(burst)
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// DBPath 返回 SQLite 数据库文件路径。
func (c Config) DBPath() string {
	return filepath.Join(c.DataDir, "chuanyan.db")
}

// AttachmentsDir 返回本地附件目录。
func (c Config) AttachmentsDir() string {
	return filepath.Join(c.DataDir, "attachments")
}

// EnsureDirs 创建数据目录与附件目录，权限仅限当前用户。
func (c Config) EnsureDirs() error {
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}
	if err := os.MkdirAll(c.AttachmentsDir(), 0o700); err != nil {
		return fmt.Errorf("创建附件目录失败: %w", err)
	}
	return nil
}

func (c Config) validate() error {
	if strings.TrimSpace(c.Addr) == "" {
		return fmt.Errorf("CHUANYAN_ADDR 不能为空")
	}
	if _, _, err := net.SplitHostPort(c.Addr); err != nil {
		return fmt.Errorf("CHUANYAN_ADDR 需要 host:port 形式: %w", err)
	}
	if strings.TrimSpace(c.DataDir) == "" {
		return fmt.Errorf("CHUANYAN_DATA_DIR 不能为空")
	}
	if c.BaseURL != "" {
		parsed, err := url.Parse(c.BaseURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("CHUANYAN_BASE_URL 需要 http(s) 绝对地址")
		}
	}
	if c.MaxMessageBytes <= 0 {
		return fmt.Errorf("CHUANYAN_MAX_MESSAGE_BYTES 必须大于 0")
	}
	if c.MaxAttachmentBytes <= 0 {
		return fmt.Errorf("CHUANYAN_MAX_ATTACHMENT_BYTES 必须大于 0")
	}
	if c.MaxTotalAttachmentBytes < 0 {
		return fmt.Errorf("CHUANYAN_MAX_TOTAL_ATTACHMENT_BYTES 不能小于 0")
	}
	if c.RetentionSeconds < 0 {
		return fmt.Errorf("CHUANYAN_RETENTION_SECONDS 不能小于 0")
	}
	if c.CleanupInterval <= 0 {
		return fmt.Errorf("CHUANYAN_CLEANUP_INTERVAL 必须大于 0")
	}
	if c.HTTPTimeout <= 0 {
		return fmt.Errorf("CHUANYAN_HTTP_TIMEOUT 必须大于 0")
	}
	if c.ShutdownTimeout <= 0 {
		return fmt.Errorf("CHUANYAN_SHUTDOWN_TIMEOUT 必须大于 0")
	}
	if c.IngressRate <= 0 {
		return fmt.Errorf("CHUANYAN_INGRESS_RATE 必须大于 0")
	}
	if c.IngressBurst <= 0 {
		return fmt.Errorf("CHUANYAN_INGRESS_BURST 必须大于 0")
	}
	return nil
}

// expandHome 展开 ~ 前缀，便于在配置中直接写本机开发目录。
func expandHome(path string) string {
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return path
	}
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

func defaultDataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("无法确定用户配置目录: %w", err)
	}
	return filepath.Join(base, "chuanyan"), nil
}

func intEnv(getenv func(string) string, key string, dst *int64, min int64) error {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return fmt.Errorf("%s 需要整数: %w", key, err)
	}
	if value < min {
		return fmt.Errorf("%s 不能小于 %d", key, min)
	}
	*dst = value
	return nil
}

func floatEnv(getenv func(string) string, key string, dst *float64) error {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fmt.Errorf("%s 需要数字: %w", key, err)
	}
	if value <= 0 {
		return fmt.Errorf("%s 必须大于 0", key)
	}
	*dst = value
	return nil
}

func durationEnv(getenv func(string) string, key string, dst *time.Duration) error {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("%s 需要 Go 时长格式（如 15m）: %w", key, err)
	}
	if value <= 0 {
		return fmt.Errorf("%s 必须大于 0", key)
	}
	*dst = value
	return nil
}
