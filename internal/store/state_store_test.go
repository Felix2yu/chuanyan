package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/model"
)

func TestMarkReadAndClearTopic(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	publishTestMessage(t, st, "stateMsg0001", "state", now, nil, &AttachmentRecord{
		MessageID: "stateMsg0001", StorageKey: "stateMsg0001.txt", Name: "a.txt",
		MIMEType: "text/plain", Size: 2, SHA256: "x", CreatedAt: now,
	})
	publishTestMessage(t, st, "stateMsg0002", "state", now, nil, nil)

	controls, err := st.MarkTopicRead(ctx, "state", now, 0)
	if err != nil {
		t.Fatalf("全部已读失败: %v", err)
	}
	if len(controls) != 2 {
		t.Fatalf("全部已读控制事件数 = %d，期望 2", len(controls))
	}
	for _, control := range controls {
		if control.Event != model.EventClear {
			t.Fatalf("全部已读事件类型 = %q，期望 %q", control.Event, model.EventClear)
		}
	}
	messages, err := st.CurrentMessages(ctx, "state", 10)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	for _, message := range messages {
		if message.ReadAt == nil {
			t.Fatalf("消息 %s 应已标记已读", message.Message.ID)
		}
	}

	controls, keys, err := st.ClearTopic(ctx, "state", now, 0)
	if err != nil {
		t.Fatalf("清空主题失败: %v", err)
	}
	if len(controls) != 2 || len(keys) != 1 || keys[0] != "stateMsg0001.txt" {
		t.Fatalf("清空主题结果异常: controls=%d keys=%v", len(controls), keys)
	}
	for _, control := range controls {
		if control.Event != model.EventDelete {
			t.Fatalf("清空主题事件类型 = %q，期望 %q", control.Event, model.EventDelete)
		}
	}
	messages, err = st.CurrentMessages(ctx, "state", 10)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if len(messages) != 0 {
		t.Fatalf("清空主题后列表应为空，得到 %d 条", len(messages))
	}

	// 附件记录先标记删除，由清理器回收记录与文件。
	var deletedAt sql.NullInt64
	if err := st.DB().QueryRow(`SELECT deleted_at FROM attachments WHERE storage_key = ?`, "stateMsg0001.txt").Scan(&deletedAt); err != nil {
		t.Fatalf("查询附件状态失败: %v", err)
	}
	if !deletedAt.Valid {
		t.Fatal("清空主题应标记附件删除")
	}
	result, err := st.CleanupExpired(ctx, now)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if result.Attachments != 1 || len(result.StorageKeys) != 1 {
		t.Fatalf("清理已标记附件结果异常: %+v", result)
	}
}

func TestDeleteAndDismissMessageState(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	for _, id := range []string{"delMsg000001", "dismissMsg01"} {
		publishTestMessage(t, st, id, "state", now, nil, &AttachmentRecord{
			MessageID: id, StorageKey: id + ".txt", Name: "a.txt",
			MIMEType: "text/plain", Size: 2, SHA256: "x", CreatedAt: now,
		})
	}

	change, err := st.DeleteMessage(ctx, "state", "delMsg000001", now, 0, false)
	if err != nil {
		t.Fatalf("删除消息失败: %v", err)
	}
	if change.Control.Event != model.EventDelete || len(change.StorageKeys) != 1 {
		t.Fatalf("删除结果异常: %+v", change)
	}

	change, err = st.DeleteMessage(ctx, "state", "dismissMsg01", now, 0, true)
	if err != nil {
		t.Fatalf("清除消息失败: %v", err)
	}
	if change.Control.Event != model.EventClear || len(change.StorageKeys) != 0 {
		t.Fatalf("清除结果异常: %+v", change)
	}

	// 删除后再次操作应返回 ErrNotFound。
	if _, err := st.DeleteMessage(ctx, "state", "delMsg000001", now, 0, false); err == nil {
		t.Fatal("重复删除应返回错误")
	}
	if _, err := st.ReadMessage(ctx, "state", "delMsg000001", true, now, 0); err == nil {
		t.Fatal("已删除消息不应能标记已读")
	}
}
