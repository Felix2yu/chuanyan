// Package app 负责应用生命周期：装配存储、HTTP 服务与优雅退出。
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Felix2yu/chuanyan/internal/attachment"
	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/bridge"
	"github.com/Felix2yu/chuanyan/internal/buildinfo"
	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/retention"
	"github.com/Felix2yu/chuanyan/internal/secret"
	"github.com/Felix2yu/chuanyan/internal/server"
	"github.com/Felix2yu/chuanyan/internal/store"
	"github.com/Felix2yu/chuanyan/internal/stream"
)

// App 是一个已装配的传言实例。
type App struct {
	cfg     config.Config
	log     *slog.Logger
	store   *store.Store
	auth    *auth.Service
	message *message.Service
	cleaner *retention.Cleaner
	bridge  *bridge.Engine
	handler http.Handler
}

// New 创建数据目录、初始化密钥与管理员令牌，并装配 HTTP 处理器。
func New(ctx context.Context, cfg config.Config, logger *slog.Logger) (*App, error) {
	if err := checkLegacyDataDir(cfg.DataDir); err != nil {
		return nil, err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}
	st, err := store.Open(ctx, cfg.DBPath())
	if err != nil {
		return nil, err
	}
	key, err := secret.Ensure(cfg.DataDir)
	if err != nil {
		st.Close()
		return nil, err
	}
	cipher, err := secret.NewCipher(key)
	if err != nil {
		st.Close()
		return nil, err
	}
	authService := auth.New(st, cfg.BaseURL)
	if err := authService.BootstrapAdmin(ctx, cfg.AdminToken, logger); err != nil {
		st.Close()
		return nil, err
	}
	hub := stream.NewHub(64)
	attachments := attachment.New(cfg.AttachmentsDir())
	messageService := message.New(st, cfg.RetentionSeconds, hub, message.WithAttachmentRemover(attachments))
	engine := bridge.New(st, cipher, messageService, logger, bridge.WithHTTPTimeout(cfg.HTTPTimeout))
	messageService.SetObserver(engine)
	return &App{
		cfg:     cfg,
		log:     logger,
		store:   st,
		auth:    authService,
		message: messageService,
		cleaner: retention.New(st, attachments, cfg.CleanupInterval, logger, retention.WithPublisher(hub)),
		bridge:  engine,
		handler: server.New(cfg, st, authService, messageService, attachments, hub, logger,
			server.WithCipher(cipher), server.WithRuleBridge(engine)).Handler(),
	}, nil
}

// 装配式镜像的数据目录；升级前旧版挂载在 /data，旧卷仍在时会以空库启动。
const containerDataDir = "/app/data"

var legacyDataDirs = []string{"/data"}

// checkLegacyDataDir 在容器默认路径下检测未迁移的旧数据卷，避免看起来像数据全丢。
func checkLegacyDataDir(dataDir string) error {
	if filepath.Clean(dataDir) != containerDataDir {
		return nil
	}
	legacy, found := detectLegacyDataDir(containerDataDir, legacyDataDirs)
	if !found {
		return nil
	}
	return fmt.Errorf("检测到旧版数据目录 %s，但当前数据目录 %s 为空；请先迁移 chuanyan.db、secret.key 与 attachments/，或移除旧卷后再启动", legacy, containerDataDir)
}

// detectLegacyDataDir 在 current 缺少数据库时，返回第一个存在数据库的旧目录。
func detectLegacyDataDir(current string, legacyDirs []string) (string, bool) {
	current = filepath.Clean(current)
	if _, err := os.Stat(filepath.Join(current, "chuanyan.db")); err == nil {
		return "", false
	}
	for _, legacy := range legacyDirs {
		legacy = filepath.Clean(legacy)
		if legacy == current {
			continue
		}
		info, err := os.Stat(filepath.Join(legacy, "chuanyan.db"))
		if err != nil || info.IsDir() {
			continue
		}
		return legacy, true
	}
	return "", false
}

// Run 启动 HTTP 服务，直到 ctx 取消或服务出错；返回前完成关闭与资源释放。
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.cfg.Addr)
	if err != nil {
		a.store.Close()
		return err
	}
	// SSE 等长连接通过 BaseContext 关联到可取消的上下文；关闭时先取消它，
	// 否则 Shutdown 只能等满超时。
	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	srv := &http.Server{
		Handler:           a.handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
	}
	serveErr := make(chan error, 1)
	cleanerCtx, stopCleaner := context.WithCancel(ctx)
	defer stopCleaner()
	cleanerDone := make(chan struct{})
	go func() {
		defer close(cleanerDone)
		a.cleaner.Run(cleanerCtx)
	}()
	bridgeDone := make(chan struct{})
	go func() {
		defer close(bridgeDone)
		a.bridge.Run(cleanerCtx)
	}()
	go func() {
		a.log.Info("传言已启动", "addr", ln.Addr().String(), "version", buildinfo.String())
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case <-ctx.Done():
		cancelBase()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), a.cfg.ShutdownTimeout)
		defer cancel()
		shutdownErr := srv.Shutdown(shutdownCtx)
		if shutdownErr != nil {
			_ = srv.Close()
		}
		<-serveErr
		stopCleaner()
		<-cleanerDone
		<-bridgeDone
		a.store.Close()
		if shutdownErr != nil {
			return shutdownErr
		}
		a.log.Info("传言已停止")
		return nil
	case err := <-serveErr:
		stopCleaner()
		<-cleanerDone
		<-bridgeDone
		a.store.Close()
		return err
	}
}
