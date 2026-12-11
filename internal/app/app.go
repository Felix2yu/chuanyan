// Package app 负责应用生命周期：装配存储、HTTP 服务与优雅退出。
package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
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
		cleaner: retention.New(st, attachments, cfg.CleanupInterval, logger),
		bridge:  engine,
		handler: server.New(cfg, st, authService, messageService, attachments, hub, logger,
			server.WithCipher(cipher), server.WithRuleBridge(engine)).Handler(),
	}, nil
}

// Run 启动 HTTP 服务，直到 ctx 取消或服务出错；返回前完成关闭与资源释放。
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.cfg.Addr)
	if err != nil {
		a.store.Close()
		return err
	}
	srv := &http.Server{
		Handler:           a.handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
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
