package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	cfg, err := LoadFrom(func(string) string { return "" })
	if err != nil {
		t.Fatalf("加载默认配置失败: %v", err)
	}
	if cfg.Addr != DefaultAddr {
		t.Fatalf("Addr = %q，期望 %q", cfg.Addr, DefaultAddr)
	}
	if cfg.DataDir == "" {
		t.Fatal("DataDir 不应为空")
	}
	if filepath.Base(cfg.DataDir) != "chuanyan" {
		t.Fatalf("DataDir = %q，期望以 chuanyan 结尾", cfg.DataDir)
	}
	if cfg.MaxMessageBytes != DefaultMaxMessageBytes {
		t.Fatalf("MaxMessageBytes = %d", cfg.MaxMessageBytes)
	}
	if cfg.MaxAttachmentBytes != DefaultMaxAttachmentBytes {
		t.Fatalf("MaxAttachmentBytes = %d", cfg.MaxAttachmentBytes)
	}
	if cfg.MaxTotalAttachmentBytes != DefaultMaxTotalAttachmentBytes {
		t.Fatalf("MaxTotalAttachmentBytes = %d", cfg.MaxTotalAttachmentBytes)
	}
	if cfg.RetentionSeconds != DefaultRetentionSeconds {
		t.Fatalf("RetentionSeconds = %d", cfg.RetentionSeconds)
	}
	if cfg.CleanupInterval != DefaultCleanupInterval {
		t.Fatalf("CleanupInterval = %s", cfg.CleanupInterval)
	}
	if filepath.Base(cfg.DBPath()) != "chuanyan.db" {
		t.Fatalf("DBPath = %q", cfg.DBPath())
	}
	if cfg.AttachmentsDir() != filepath.Join(cfg.DataDir, "attachments") {
		t.Fatalf("AttachmentsDir = %q", cfg.AttachmentsDir())
	}
}

func TestLoadFromEnvironment(t *testing.T) {
	env := map[string]string{
		"CHUANYAN_ADDR":                       "127.0.0.1:9999",
		"CHUANYAN_DATA_DIR":                   "/tmp/chuanyan-test",
		"CHUANYAN_ADMIN_TOKEN":                "tk_admin_example",
		"CHUANYAN_BASE_URL":                   "https://chuanyan.example.com",
		"CHUANYAN_MAX_MESSAGE_BYTES":          "8192",
		"CHUANYAN_MAX_ATTACHMENT_BYTES":       "1048576",
		"CHUANYAN_MAX_TOTAL_ATTACHMENT_BYTES": "2097152",
		"CHUANYAN_RETENTION_SECONDS":          "86400",
		"CHUANYAN_CLEANUP_INTERVAL":           "5m",
		"CHUANYAN_HTTP_TIMEOUT":               "3s",
		"CHUANYAN_SHUTDOWN_TIMEOUT":           "7s",
	}
	cfg, err := LoadFrom(func(key string) string { return env[key] })
	if err != nil {
		t.Fatalf("加载环境配置失败: %v", err)
	}
	if cfg.Addr != "127.0.0.1:9999" || cfg.DataDir != "/tmp/chuanyan-test" {
		t.Fatalf("基础配置未生效: %+v", cfg)
	}
	if cfg.AdminToken != "tk_admin_example" || cfg.BaseURL != "https://chuanyan.example.com" {
		t.Fatalf("令牌或 BaseURL 未生效: %+v", cfg)
	}
	if cfg.MaxMessageBytes != 8192 || cfg.MaxAttachmentBytes != 1048576 ||
		cfg.MaxTotalAttachmentBytes != 2097152 || cfg.RetentionSeconds != 86400 {
		t.Fatalf("数值配置未生效: %+v", cfg)
	}
	if cfg.CleanupInterval != 5*time.Minute || cfg.HTTPTimeout != 3*time.Second || cfg.ShutdownTimeout != 7*time.Second {
		t.Fatalf("时长配置未生效: %+v", cfg)
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	cases := []map[string]string{
		{"CHUANYAN_MAX_MESSAGE_BYTES": "0"},
		{"CHUANYAN_MAX_ATTACHMENT_BYTES": "-1"},
		{"CHUANYAN_MAX_TOTAL_ATTACHMENT_BYTES": "-1"},
		{"CHUANYAN_RETENTION_SECONDS": "-5"},
		{"CHUANYAN_CLEANUP_INTERVAL": "not-a-duration"},
		{"CHUANYAN_CLEANUP_INTERVAL": "0s"},
		{"CHUANYAN_HTTP_TIMEOUT": "-1s"},
		{"CHUANYAN_SHUTDOWN_TIMEOUT": "0s"},
	}
	for _, env := range cases {
		if _, err := LoadFrom(func(key string) string { return env[key] }); err == nil {
			t.Fatalf("环境变量 %v 应当被拒绝", env)
		}
	}
}

func TestValidateAddrAndBaseURL(t *testing.T) {
	cases := []map[string]string{
		{"CHUANYAN_ADDR": "127.0.0.1"},
		{"CHUANYAN_BASE_URL": "ftp://example.com"},
		{"CHUANYAN_BASE_URL": "https://"},
	}
	for _, env := range cases {
		_, err := LoadFrom(func(key string) string { return env[key] })
		if err == nil {
			t.Fatalf("%v 应被拒绝", env)
		}
	}
}
