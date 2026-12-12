package retention

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/attachment"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
)

func newCleanerEnv(t *testing.T) (*store.Store, *attachment.Store, *Cleaner) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "chuanyan.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	attachments := attachment.New(filepath.Join(dir, "attachments"))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return st, attachments, New(st, attachments, time.Hour, logger)
}

func publishExpiredAttachment(t *testing.T, st *store.Store, attachments *attachment.Store, id string) string {
	t.Helper()
	stored, err := attachments.Save(id, "report.txt", strings.NewReader("hello"), 1<<20)
	if err != nil {
		t.Fatalf("保存附件失败: %v", err)
	}
	past := time.Now().Unix() - 60
	if err := st.PublishMessage(context.Background(), store.MessageRecord{
		ID: id, Topic: "cleanup", SequenceID: id, Event: model.EventMessage,
		Time: past, ExpiresAt: &past, Body: "expired",
		File: &store.AttachmentRecord{
			MessageID: id, StorageKey: stored.Key, Name: stored.Name,
			MIMEType: stored.MIMEType, Size: stored.Size, SHA256: stored.SHA256, CreatedAt: past,
		},
	}); err != nil {
		t.Fatalf("发布过期消息失败: %v", err)
	}
	return stored.Key
}

func TestRunOnceDeletesExpiredDataAndFiles(t *testing.T) {
	st, attachments, cleaner := newCleanerEnv(t)
	key := publishExpiredAttachment(t, st, attachments, "cleaner00001")

	cleaner.RunOnce(context.Background())

	if _, err := attachments.Open(key); !errors.Is(err, attachment.ErrNotFound) {
		t.Fatalf("附件文件应已删除，Open 错误 = %v", err)
	}
	var messages, records int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&messages); err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM attachments`).Scan(&records); err != nil {
		t.Fatalf("查询附件失败: %v", err)
	}
	if messages != 0 || records != 0 {
		t.Fatalf("清理后消息数 = %d，附件记录数 = %d，期望均为 0", messages, records)
	}
	stats, err := st.LastCleanup(context.Background())
	if err != nil {
		t.Fatalf("读取清理统计失败: %v", err)
	}
	if stats == nil || stats.At == 0 || stats.Projections != 1 || stats.Attachments != 1 {
		t.Fatalf("清理统计异常: %+v", stats)
	}
}

func TestRunCleansOnStartup(t *testing.T) {
	st, attachments, _ := newCleanerEnv(t)
	publishExpiredAttachment(t, st, attachments, "startup00001")
	// 使用较长间隔，验证启动时立即清理而非等待定时器。
	cleaner := New(st, attachments, time.Hour, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		cleaner.Run(ctx)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for {
		messages, err := st.CurrentMessages(context.Background(), "cleanup", 10)
		if err != nil {
			t.Fatalf("查询消息失败: %v", err)
		}
		if len(messages) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("启动清理未删除过期消息")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}

type recordingPublisher struct {
	events []model.Message
}

func (p *recordingPublisher) Publish(msg model.Message) {
	p.events = append(p.events, msg)
}

func TestRunOnceBroadcastsAndReclaimsOrphans(t *testing.T) {
	st, attachments, _ := newCleanerEnv(t)
	publisher := &recordingPublisher{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cleaner := New(st, attachments, time.Hour, logger, WithPublisher(publisher))

	key := publishExpiredAttachment(t, st, attachments, "cleaner00002")
	orphanPath := filepath.Join(attachments.Dir(), "orphan00001.txt")
	if err := os.WriteFile(orphanPath, []byte("orphan"), 0o644); err != nil {
		t.Fatal(err)
	}

	cleaner.RunOnce(context.Background())

	if len(publisher.events) != 1 || publisher.events[0].Topic != "cleanup" {
		t.Fatalf("清理广播 = %+v，期望一次 cleanup 事件", publisher.events)
	}
	if _, err := attachments.Open(key); !errors.Is(err, attachment.ErrNotFound) {
		t.Fatalf("过期附件应已删除: %v", err)
	}
	if _, err := os.Stat(orphanPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("孤儿文件应已回收: %v", err)
	}
}

func TestEmptyCleanupDoesNotOverwriteEffectiveStats(t *testing.T) {
	st, attachments, _ := newCleanerEnv(t)
	ctx := context.Background()
	if err := st.RecordCleanup(ctx, store.CleanupStats{At: 100, Projections: 7, Events: 3, Attachments: 2}); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	New(st, attachments, time.Hour, logger).RunOnce(ctx)

	last, err := st.LastCleanup(ctx)
	if err != nil || last == nil {
		t.Fatalf("读取统计失败: %v", err)
	}
	if last.Projections != 7 || last.Events != 3 || last.Attachments != 2 {
		t.Fatalf("空跑覆盖了有效统计: %+v", last)
	}
}

func TestFirstEmptyCleanupRecordsTimestamp(t *testing.T) {
	st, attachments, _ := newCleanerEnv(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	New(st, attachments, time.Hour, logger).RunOnce(context.Background())

	last, err := st.LastCleanup(context.Background())
	if err != nil || last == nil {
		t.Fatalf("首次空跑应记录时间戳: %v", err)
	}
}
