package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Felix2yu/chuanyan/internal/attachments"
	"github.com/Felix2yu/chuanyan/internal/backup"
	"github.com/Felix2yu/chuanyan/internal/bridge"
	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/discovery"
	"github.com/Felix2yu/chuanyan/internal/realtime"
	"github.com/Felix2yu/chuanyan/internal/server"
	"github.com/Felix2yu/chuanyan/internal/store"
	"github.com/Felix2yu/chuanyan/internal/web"
)

func main() {
	// 全仓库只有这一个版本来源：git tag → -X main.version。
	config.Version = version
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "-version", "--version":
			fmt.Println(version)
			return
		case "token":
			os.Args = append(os.Args[:1], os.Args[2:]...)
			cfg := loadConfig()
			st, err := store.Open(cfg)
			if err != nil {
				fatal(err)
			}
			defer st.Close()
			fmt.Println(st.AdminToken())
			return
		case "backup":
			// 必须早于任何存储初始化：导出进程不该跑迁移、不该建目录、不该产空库。
			// 契约见 Felix2yu/.github/docs/backup.md（stdout 只有备份数据）。
			os.Args = append(os.Args[:1], os.Args[2:]...)
			cfg := loadConfig()
			if err := backup.Run(cfg.DataDir, os.Stdout, os.Stderr); err != nil {
				fatal(err)
			}
			return
		case "scan":
			cfg := loadConfig()
			root := cfg.AppsRoot
			if len(os.Args) > 2 {
				root = os.Args[2]
			}
			apps, err := discovery.Scan(root, nil)
			if err != nil {
				fatal(err)
			}
			b, _ := json.MarshalIndent(map[string]any{"root": root, "apps": apps}, "", "  ")
			fmt.Println(string(b))
			return
		case "serve":
			os.Args = append(os.Args[:1], os.Args[2:]...)
		case "help", "-h", "--help":
			usage()
			return
		default:
			if strings.HasPrefix(os.Args[1], "-") {
				break
			}
			usage()
			os.Exit(2)
		}
	}
	cfg := loadConfig()
	run(cfg)
}

func loadConfig() config.Config {
	cfg, err := config.FromEnv()
	if err != nil {
		fatal(err)
	}
	retention := config.FormatDuration(cfg.DefaultRetention)
	flag.StringVar(&cfg.Listen, "listen", cfg.Listen, "HTTP listen address")
	flag.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "data directory")
	flag.StringVar(&cfg.BaseURL, "base-url", cfg.BaseURL, "public base URL used in attachment links")
	flag.StringVar(&cfg.AdminToken, "token", cfg.AdminToken, "admin token (or CHUANYAN_TOKEN)")
	flag.StringVar(&cfg.AppsRoot, "apps-root", cfg.AppsRoot, "root containing personal apps, for discovery")
	flag.StringVar(&retention, "retention", retention, "default message retention, e.g. 720h, 30d, forever")
	flag.BoolVar(&cfg.AllowLocalAnonymous, "allow-local-anonymous", cfg.AllowLocalAnonymous, "allow loopback requests without a token")
	flag.Parse()
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	d, err := config.ParseDuration(retention)
	if err != nil {
		fatal(err)
	}
	cfg.DefaultRetention = d
	return cfg
}

func run(cfg config.Config) {
	level := slog.LevelInfo
	if strings.EqualFold(os.Getenv("CHUANYAN_LOG"), "debug") {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	st, err := store.Open(cfg)
	if err != nil {
		fatal(err)
	}
	defer st.Close()
	att, err := attachments.New(filepath.Join(cfg.DataDir, "attachments"), cfg.AttachmentMaxBytes)
	if err != nil {
		fatal(err)
	}
	hub := realtime.NewHub()
	disp := bridge.NewDispatcher(st, hub, log)
	srv := server.New(cfg, st, hub, att, disp, web.Dist(), log)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go srv.RunBackground(ctx)
	go disp.Run(ctx)
	httpServer := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		log.Info("chuanyan started",
			"version", version,
			"listen", cfg.Listen,
			"base_url", cfg.BaseURL,
			"data_dir", cfg.DataDir,
			"retention", config.FormatDuration(cfg.DefaultRetention),
			"token_file", filepath.Join(cfg.DataDir, "token"))
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("http server", "error", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
	log.Info("chuanyan stopped")
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "chuanyan:", err)
	os.Exit(1)
}

func usage() {
	fmt.Print(`chuanyan - personal notification hub with an ntfy-compatible edge

Usage:
  chuanyan [serve] [flags]   start the server
  chuanyan token             print the admin token
  chuanyan backup            export database + attachments as a zip to stdout
  chuanyan scan [root]       inspect local apps for notification wiring
  chuanyan version           print version

Environment:
  CHUANYAN_LISTEN, CHUANYAN_DATA_DIR, CHUANYAN_BASE_URL, CHUANYAN_TOKEN,
  CHUANYAN_RETENTION, CHUANYAN_APPS_ROOT, CHUANYAN_ALLOW_LOCAL_ANON,
  CHUANYAN_ATTACHMENT_MAX_MB, CHUANYAN_MESSAGE_MAX_KB, CHUANYAN_PRUNE_INTERVAL
`)
}
