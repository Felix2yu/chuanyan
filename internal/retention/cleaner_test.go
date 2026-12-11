package retention

import (
	"context"
	"errors"
	"io"
	"log/slog"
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
