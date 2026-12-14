// 传言：个人通知与消息桥梁。单一 Go 二进制，内嵌前端与 SQLite。
package main

import (
	"context"
	"encoding/json"
	"flag"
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
	"github.com/Felix2yu/chuanyan/internal/ntfyimport"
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

	// mcp 只在 stdio 上转发 JSON-RPC：不打开数据库、不启动 HTTP，始终以运行中的服务为准。
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		if code := runMCPCommand(ctx, os.Args[2:], logger); code != 0 {
			os.Exit(code)
		}
		return
	}

	// 历史迁移在装载应用前完成：直接写目标库，不启动 HTTP 服务。
	if len(os.Args) > 1 && os.Args[1] == "import" {
		if len(os.Args) < 3 || os.Args[2] != "ntfy" {
			logger.Error("用法：chuanyan import ntfy --cache <cache.db> [--attachments <dir>] [--data-dir <dir>] [--dry-run]")
			os.Exit(2)
		}
		flags := flag.NewFlagSet("import ntfy", flag.ContinueOnError)
		flags.SetOutput(os.Stderr)
		cachePath := flags.String("cache", "", "ntfy cache.db 副本路径（必填）")
		attachmentsDir := flags.String("attachments", "", "ntfy attachment-cache-dir 路径")
		dataDir := flags.String("data-dir", "", "传言数据目录，默认取 CHUANYAN_DATA_DIR")
		baseURL := flags.String("base-url", "", "附件下载地址前缀，默认取 CHUANYAN_BASE_URL")
		topics := flags.String("topics", "", "只导入这些主题，逗号分隔")
		markRead := flags.Bool("mark-read", false, "把导入的消息标记为已读")
		dryRun := flags.Bool("dry-run", false, "只统计，不写入任何数据")
		if err := flags.Parse(os.Args[3:]); err != nil {
			os.Exit(2)
		}
		if *dataDir != "" {
			cfg.DataDir = *dataDir
		}
		if *baseURL != "" {
			cfg.BaseURL = *baseURL
		}
		opts := ntfyimport.Options{
			CachePath:      *cachePath,
			AttachmentsDir: *attachmentsDir,
			DataDir:        cfg.DataDir,
			BaseURL:        cfg.BaseURL,
			Topics:         splitList(*topics),
			MarkRead:       *markRead,
			DryRun:         *dryRun,
			Progress:       os.Stderr,
		}
		report, err := ntfyimport.Run(ctx, opts)
		if err != nil {
			logger.Error("导入失败", "err", err)
			os.Exit(1)
		}
		fmt.Print(report.Summary())
		return
	}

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

// splitList 解析逗号分隔的参数，忽略空项与首尾空白。
func splitList(value string) []string {
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}
