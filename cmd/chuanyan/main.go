// 传言：个人通知与消息桥梁。单一 Go 二进制，内嵌前端与 SQLite。
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Felix2yu/chuanyan/internal/app"
	"github.com/Felix2yu/chuanyan/internal/buildinfo"
	"github.com/Felix2yu/chuanyan/internal/config"
)

func main() {
	// 版本查询不加载配置、不接触数据目录，便于容器与运维脚本探活。
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "-version", "--version", "version":
			fmt.Println(buildinfo.String())
			return
		}
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("加载配置失败", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	application, err := app.New(ctx, cfg, logger)
	if err != nil {
		logger.Error("启动失败", "err", err)
		os.Exit(1)
	}
	if err := application.Run(ctx); err != nil {
		logger.Error("运行失败", "err", err)
		os.Exit(1)
	}
}
