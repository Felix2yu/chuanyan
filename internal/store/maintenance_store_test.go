package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/model"
)

func TestCleanupStatsPersistAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "chuanyan.db")
	st, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	if stats, err := st.LastCleanup(ctx); err != nil || stats != nil {
		t.Fatalf("初始清理统计 = %+v, err = %v", stats, err)
	}
	if err := st.RecordCleanup(ctx, CleanupStats{At: 42, Projections: 3, ControlEvents: 2, Attachments: 1}); err != nil {
		t.Fatalf("写入清理统计失败: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("关闭数据库失败: %v", err)
	}
	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("重新打开数据库失败: %v", err)
	}
	defer reopened.Close()
	stats, err := reopened.LastCleanup(ctx)
	if err != nil {
		t.Fatalf("读取清理统计失败: %v", err)
	}
	if stats == nil || stats.At != 42 || stats.Projections != 3 ||
		stats.ControlEvents != 2 || stats.Attachments != 1 {
		t.Fatalf("清理统计未持久化: %+v", stats)
	}
}

func TestAttachmentUsageExcludesDeletedRows(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	if err := st.PublishMessage(ctx, MessageRecord{
		ID: "usageMessage1", Topic: "usage", SequenceID: "usageMessage1",
		Event: model.EventMessage, Time: 1, Body: "x",
		File: &AttachmentRecord{
			MessageID: "usageMessage1", StorageKey: "usage1.txt", Name: "a.txt",
			MIMEType: "text/plain", Size: 10, SHA256: "x", CreatedAt: 1,
		},
	}); err != nil {
		t.Fatalf("发布附件消息失败: %v", err)
	}
	count, bytes, err := st.AttachmentUsage(ctx)
	if err != nil || count != 1 || bytes != 10 {
		t.Fatalf("附件占用 = %d/%d, err = %v", count, bytes, err)
	}
	if _, err := st.DB().ExecContext(ctx, `UPDATE attachments SET deleted_at = 2 WHERE storage_key = 'usage1.txt'`); err != nil {
		t.Fatalf("标记附件删除失败: %v", err)
	}
	count, bytes, err = st.AttachmentUsage(ctx)
	if err != nil || count != 0 || bytes != 0 {
		t.Fatalf("删除后附件占用 = %d/%d, err = %v", count, bytes, err)
	}
}
