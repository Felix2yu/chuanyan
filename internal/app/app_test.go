package app

import (
	"context"
	"io"
	"log/slog"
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
