// Package retention 负责启动与定时清理：删除到期事件、投影、附件记录和文件。
package retention

import (
	"context"
	"io"
	"log/slog"
	"time"

	"github.com/Felix2yu/chuanyan/internal/attachment"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// Cleaner 周期性清理过期数据，启动时立即执行一次。
type Cleaner struct {
	store       *store.Store
	attachments *attachment.Store
	interval    time.Duration
	logger      *slog.Logger
	now         func() time.Time
}

// New 创建清理器；interval 必须大于 0。
func New(st *store.Store, attachments *attachment.Store, interval time.Duration, logger *slog.Logger) *Cleaner {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if interval <= 0 {
		interval = time.Minute
	}
	return &Cleaner{store: st, attachments: attachments, interval: interval, logger: logger, now: time.Now}
}

// Run 启动时清理一次，随后按间隔运行，直到 ctx 取消。
func (c *Cleaner) Run(ctx context.Context) {
	c.RunOnce(ctx)
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			c.RunOnce(ctx)
		case <-ctx.Done():
			return
		}
	}
}

// RunOnce 执行一次清理并输出不含正文的计数日志。
func (c *Cleaner) RunOnce(ctx context.Context) {
	now := c.now().Unix()
	result, err := c.store.CleanupExpired(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			c.logger.Error("清理过期数据失败", "err", err)
		}
		return
	}
	for _, key := range result.StorageKeys {
		if err := c.attachments.Delete(key); err != nil {
			c.logger.Error("删除过期附件失败", "key", key, "err", err)
		}
	}
	if err := c.store.RecordCleanup(ctx, store.CleanupStats{
		At:            now,
		Projections:   result.Messages,
		ControlEvents: result.ControlEvents,
		Attachments:   result.Attachments,
	}); err != nil {
		c.logger.Error("记录清理统计失败", "err", err)
	}
	if result.Messages == 0 && result.ControlEvents == 0 && result.Attachments == 0 {
		return
	}
	c.logger.Info("清理过期数据完成",
		"projections", result.Messages,
		"events", result.ControlEvents,
		"attachments", result.Attachments)
}
