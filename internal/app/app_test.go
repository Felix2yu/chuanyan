package app

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/config"
)

func TestRunShutsDownOnContextCancel(t *testing.T) {
	cfg, err := config.LoadFrom(func(key string) string {
		switch key {
		case "CHUANYAN_DATA_DIR":
			return t.TempDir()
		case "CHUANYAN_ADDR":
			return "127.0.0.1:0"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	application, err := New(context.Background(), cfg, logger)
	if err != nil {
		t.Fatalf("创建应用失败: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- application.Run(ctx) }()

	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("退出错误: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("上下文取消后未在限定时间内退出")
	}
}

func TestDetectLegacyDataDir(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "app")
	legacy := filepath.Join(root, "data")
	if err := os.MkdirAll(current, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checkLegacyDataDir(current); err != nil {
		t.Fatalf("非容器默认路径不应触发检测: %v", err)
	}
	if _, found := detectLegacyDataDir(current, []string{legacy}); found {
		t.Fatal("两侧都为空时不应报告旧目录")
	}

	if err := os.WriteFile(filepath.Join(legacy, "chuanyan.db"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	found, ok := detectLegacyDataDir(current, []string{legacy})
	if !ok || found != legacy {
		t.Fatalf("应检测到旧目录，得到 %q %v", found, ok)
	}

	if err := os.WriteFile(filepath.Join(current, "chuanyan.db"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, found := detectLegacyDataDir(current, []string{legacy}); found {
		t.Fatal("当前目录已有数据库时不应报告旧目录")
	}
}
