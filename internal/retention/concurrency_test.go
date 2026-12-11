package retention

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
	"github.com/Felix2yu/chuanyan/internal/stream"
)

// TestConcurrentPublishAndCleanup 验证并发发布与清理不会死锁、丢消息或产生持续锁错误，
// 同时检查实时枢纽的订阅者数量在连接全部关闭后回到基线。
func TestConcurrentPublishAndCleanup(t *testing.T) {
	st, attachments, cleaner := newCleanerEnv(t)
	hub := stream.NewHub(16)
	service := message.New(st, 0, hub, message.WithAttachmentRemover(attachments))

	// 先写入一批已过期消息，让清理器有实际删除工作。
	past := time.Now().Unix() - 120
	for index := 0; index < 200; index++ {
		id := fmt.Sprintf("expired%04d", index)
		if err := st.PublishMessage(context.Background(), store.MessageRecord{
			ID: id, Topic: "cleanup", SequenceID: id, Event: model.EventMessage,
			Time: past, ExpiresAt: &past, Body: "expired",
		}); err != nil {
			t.Fatalf("写入过期消息失败: %v", err)
		}
	}

	// 建立多订阅者，用于观察订阅计数是否归零。
	baseline := hub.Count()
	subscribers := make([]*stream.Subscriber, 0, 32)
	for index := 0; index < 32; index++ {
		subscribers = append(subscribers, hub.Subscribe([]string{"live"}))
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var cleanupRuns atomic.Int64
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		for ctx.Err() == nil {
			cleaner.RunOnce(ctx)
			cleanupRuns.Add(1)
			time.Sleep(2 * time.Millisecond)
		}
	}()

	const writers = 20
	const perWriter = 25
	var (
		wg        sync.WaitGroup
		failures  atomic.Int64
		published atomic.Int64
	)
	start := time.Now()
	for writer := 0; writer < writers; writer++ {
		wg.Add(1)
		go func(writer int) {
			defer wg.Done()
			for index := 0; index < perWriter; index++ {
				_, err := service.Publish(context.Background(), message.PublishInput{
					Topic:     "live",
					Title:     fmt.Sprintf("并发 %d-%d", writer, index),
					Message:   "并发发布与清理",
					Priority:  index%5 + 1,
					Tags:      []string{"concurrency"},
					Cacheable: true,
				})
				if err != nil {
					failures.Add(1)
					t.Logf("并发发布失败: %v", err)
					continue
				}
				published.Add(1)
			}
		}(writer)
	}
	wg.Wait()
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Fatalf("并发发布耗时 %v，疑似锁等待", elapsed)
	}
	cancel()
	<-cleanupDone
	// 再执行一次，确保清理收尾。
	cleaner.RunOnce(context.Background())

	for _, sub := range subscribers {
		sub.Close()
	}
	if got := hub.Count(); got != baseline {
		t.Fatalf("订阅者数量 = %d，基线 = %d", got, baseline)
	}
	if failures.Load() != 0 {
		t.Fatalf("并发发布失败 %d 次", failures.Load())
	}
	if published.Load() != writers*perWriter {
		t.Fatalf("成功发布 = %d，期望 %d", published.Load(), writers*perWriter)
	}

	var live, expired, records int
	if err := st.DB().QueryRow(`
		SELECT COUNT(*) FROM message_state ms
		JOIN topics t ON t.id = ms.topic_id
		WHERE t.name = 'live' AND ms.deleted_at IS NULL`).Scan(&live); err != nil {
		t.Fatalf("统计实时消息失败: %v", err)
	}
	if live != writers*perWriter {
		t.Fatalf("实时消息数 = %d，期望 %d", live, writers*perWriter)
	}
	if err := st.DB().QueryRow(`
		SELECT COUNT(*) FROM message_state ms
		JOIN topics t ON t.id = ms.topic_id
		WHERE t.name = 'cleanup'`).Scan(&expired); err != nil {
		t.Fatalf("统计过期消息失败: %v", err)
	}
	if expired != 0 {
		t.Fatalf("过期投影仍有 %d 条", expired)
	}
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&records); err != nil {
		t.Fatalf("统计事件失败: %v", err)
	}
	if records != writers*perWriter {
		t.Fatalf("事件数 = %d，期望 %d", records, writers*perWriter)
	}
	if cleanupRuns.Load() == 0 {
		t.Fatal("清理器未在并发期间运行")
	}
}
