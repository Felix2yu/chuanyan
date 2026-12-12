// Package retention 负责启动与定时清理：删除到期事件、投影、附件记录和文件。
package retention

import (
	"context"
	"io"
	"log/slog"
	"time"

	"github.com/Felix2yu/chuanyan/internal/attachment"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

// Publisher 接收清理后的变更通知，让在线页面感知消息过期消失。
type Publisher interface {
	Publish(model.Message)
}

// Option 定制清理器的可选依赖。
type Option func(*Cleaner)

// WithPublisher 注入实时广播能力。
func WithPublisher(publisher Publisher) Option {
	return func(c *Cleaner) {
		if publisher != nil {
			c.publisher = publisher
		}
	}
}

// Cleaner 周期性清理过期数据，启动时立即执行一次。
type Cleaner struct {
	store       *store.Store
	attachments *attachment.Store
	interval    time.Duration
	logger      *slog.Logger
	publisher   Publisher
	now         func() time.Time
}

// New 创建清理器；interval 必须大于 0。
func New(st *store.Store, attachments *attachment.Store, interval time.Duration, logger *slog.Logger, options ...Option) *Cleaner {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if interval <= 0 {
		interval = time.Minute
	}
	cleaner := &Cleaner{store: st, attachments: attachments, interval: interval, logger: logger, now: time.Now}
	for _, option := range options {
		option(cleaner)
	}
	return cleaner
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
	// 空跑不覆盖上一次有效统计，否则维护页会一直显示 0。
	if c.shouldRecord(result) {
		if err := c.store.RecordCleanup(ctx, store.CleanupStats{
			At:          now,
			Projections: result.Messages,
			Events:      result.Events,
			Attachments: result.Attachments,
		}); err != nil {
			c.logger.Error("记录清理统计失败", "err", err)
		}
	}
	c.reclaimOrphans(ctx)
	if len(result.Topics) > 0 && c.publisher != nil {
		for _, topic := range result.Topics {
			c.publisher.Publish(model.Message{
				ID:    model.NewID(),
				Event: model.EventClear,
				Topic: topic,
				Time:  now,
			})
		}
	}
	if result.Messages == 0 && result.Events == 0 && result.Attachments == 0 {
		return
	}
	c.logger.Info("清理过期数据完成",
		"projections", result.Messages,
		"events", result.Events,
		"attachments", result.Attachments)
}

// shouldRecord 判断本次清理是否值得写入统计：有删除就记录；
// 空跑只在从未记录过时写一次，保留上一次有效结果。
func (c *Cleaner) shouldRecord(result *store.CleanupResult) bool {
	if result.Messages > 0 || result.Events > 0 || result.Attachments > 0 {
		return true
	}
	last, err := c.store.LastCleanup(context.Background())
	if err != nil {
		c.logger.Error("读取清理统计失败", "err", err)
		return true
	}
	return last == nil
}

// reclaimOrphans 回收目录中已无数据库记录的附件与陈旧临时文件。
// 一小时内的文件不动：并发上传先落盘后写库，过早删除会抢走正在进行的附件。
func (c *Cleaner) reclaimOrphans(ctx context.Context) {
	keys, err := c.store.AllAttachmentKeys(ctx)
	if err != nil {
		if ctx.Err() == nil {
			c.logger.Error("读取附件清单失败", "err", err)
		}
		return
	}
	known := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		known[key] = struct{}{}
	}
	removed, err := c.attachments.RemoveOrphans(known, c.now().Add(-time.Hour))
	if err != nil {
		c.logger.Error("回收孤儿附件失败", "err", err)
		return
	}
	if removed > 0 {
		c.logger.Info("回收孤儿附件", "files", removed)
	}
}
