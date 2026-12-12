// 传言：个人通知与消息桥梁。单一 Go 二进制，内嵌前端与 SQLite。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Felix2yu/chuanyan/internal/app"
	"github.com/Felix2yu/chuanyan/internal/backup"
	"github.com/Felix2yu/chuanyan/internal/buildinfo"
	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/discovery"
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

	// 恢复必须在装载应用前完成：先停止服务，再把备份写回数据目录。
	if len(os.Args) > 1 && os.Args[1] == "restore" {
		force := false
		for _, arg := range os.Args[2:] {
			switch arg {
			case "--force":
				force = true
			default:
				logger.Error("未知参数", "arg", arg)
				os.Exit(2)
			}
		}
		cfg, err := config.Load()
		if err != nil {
			logger.Error("加载配置失败", "err", err)
			os.Exit(1)
		}
		if err := backup.Restore(cfg.DataDir, os.Stdin, force, os.Stderr); err != nil {
			logger.Error("恢复失败", "err", err)
			os.Exit(1)
		}
		return
	}

	// 备份必须在装载应用前完成：导出进程不跑迁移、不建目录、不覆盖已有数据。
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		cfg, err := config.Load()
		if err != nil {
			logger.Error("加载配置失败", "err", err)
			os.Exit(1)
		}
		if err := backup.Run(cfg.DataDir, os.Stdout, os.Stderr); err != nil {
			logger.Error("备份失败", "err", err)
			os.Exit(1)
		}
		return
	}

	// scan 只读文件系统：不加载配置、不打开数据库、不写入任何文件。
	if len(os.Args) > 1 && os.Args[1] == "scan" {
		root := os.Getenv("CHUANYAN_APPS_ROOT")
		if len(os.Args) > 2 {
			root = os.Args[2]
		}
		if root == "" {
			logger.Error("请指定扫描目录：chuanyan scan <root> 或设置 CHUANYAN_APPS_ROOT")
			os.Exit(2)
		}
		if strings.HasPrefix(root, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				logger.Error("展开扫描目录失败", "err", err)
				os.Exit(1)
			}
			root = filepath.Join(home, root[2:])
		}
		apps, err := discovery.Scan(root, nil)
		if err != nil {
			logger.Error("扫描失败", "err", err)
			os.Exit(1)
		}
		payload, err := json.MarshalIndent(map[string]any{"root": root, "apps": apps}, "", "  ")
		if err != nil {
			logger.Error("序列化扫描结果失败", "err", err)
			os.Exit(1)
		}
		fmt.Println(string(payload))
		return
	}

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
