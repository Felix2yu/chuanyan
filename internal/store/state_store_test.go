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

func TestDeleteMessageState(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	publishTestMessage(t, st, "delMsg000001", "state", now, nil, &AttachmentRecord{
		MessageID: "delMsg000001", StorageKey: "delMsg000001.txt", Name: "a.txt",
		MIMEType: "text/plain", Size: 2, SHA256: "x", CreatedAt: now,
	})

	change, err := st.DeleteMessage(ctx, "state", "delMsg000001", now, 0)
	if err != nil {
		t.Fatalf("删除消息失败: %v", err)
	}
	if change.Control.Event != model.EventDelete || len(change.StorageKeys) != 1 {
		t.Fatalf("删除结果异常: %+v", change)
	}

	// 重复删除幂等：不报错，也不再产生控制事件。
	again, err := st.DeleteMessage(ctx, "state", "delMsg000001", now, 0)
	if err != nil {
		t.Fatalf("重复删除应幂等: %v", err)
	}
	if again != nil {
		t.Fatalf("重复删除不应产生变更: %+v", again)
	}
	if _, err := st.DeleteMessage(ctx, "state", "missing00001", now, 0); err != ErrNotFound {
		t.Fatalf("不存在的消息应返回 ErrNotFound，得到 %v", err)
	}
	if _, err := st.ReadMessage(ctx, "state", "delMsg000001", true, now, 0); err == nil {
		t.Fatal("已删除消息不应能标记已读")
	}
}

func TestMarkAllReadAcrossTopics(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	publishTestMessage(t, st, "allRead00001", "alpha", now, nil, nil)
	publishTestMessage(t, st, "allRead00002", "beta", now, nil, nil)

	controls, err := st.MarkAllRead(ctx, now, 0)
	if err != nil {
		t.Fatalf("全部已读失败: %v", err)
	}
	if len(controls) != 2 {
		t.Fatalf("控制事件 = %d，期望 2", len(controls))
	}
	for _, topic := range []string{"alpha", "beta"} {
		items, err := st.CurrentMessages(ctx, topic, 10)
		if err != nil || len(items) != 1 {
			t.Fatalf("查询 %s 失败: %v items=%d", topic, err, len(items))
		}
		if items[0].ReadAt == nil {
			t.Fatalf("%s 的消息未标记已读", topic)
		}
	}
}

func TestRepublishDoesNotResurrectDeletedMessage(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	publishTestMessage(t, st, "revive000001", "alerts", now, nil, nil)
	if _, err := st.DeleteMessage(ctx, "alerts", "revive000001", now, 0); err != nil {
		t.Fatalf("删除失败: %v", err)
	}

	// 同一 sequence 的新修订不应让已删除的消息重新出现在列表里。
	if err := st.PublishMessage(ctx, MessageRecord{
		ID: "revive000002", Topic: "alerts", SequenceID: "revive000001",
		Event: model.EventMessage, Time: now, Body: "again", Priority: 3,
	}); err != nil {
		t.Fatalf("重发失败: %v", err)
	}
	items, err := st.CurrentMessages(ctx, "alerts", 10)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("已删除消息被复活：%+v", items)
	}
}

func TestArchiveHidesFromDefaultList(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	publishTestMessage(t, st, "archiveMsg01", "alerts", now, nil, nil)
	publishTestMessage(t, st, "archiveMsg02", "alerts", now, nil, nil)

	if err := st.SetArchived(ctx, "alerts", "archiveMsg01", true, now); err != nil {
		t.Fatalf("归档失败: %v", err)
	}

	page, err := st.QueryMessages(ctx, MessageFilter{Topic: "alerts"})
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Message.ID != "archiveMsg02" {
		t.Fatalf("默认列表应排除归档: %+v", page.Items)
	}
	archived, err := st.QueryMessages(ctx, MessageFilter{Topic: "alerts", Status: "archived"})
	if err != nil {
		t.Fatalf("查询归档失败: %v", err)
	}
	if len(archived.Items) != 1 || !archived.Items[0].Archived {
		t.Fatalf("归档筛选异常: %+v", archived.Items)
	}

	if err := st.SetArchived(ctx, "alerts", "archiveMsg01", false, now); err != nil {
		t.Fatalf("取消归档失败: %v", err)
	}
	page, err = st.QueryMessages(ctx, MessageFilter{Topic: "alerts"})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("取消归档后应回到列表: err=%v items=%d", err, len(page.Items))
	}
}

func TestCreateAndDeleteTopic(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()

	if err := st.CreateTopic(ctx, "fresh", "新主题", "说明", now); err != nil {
		t.Fatalf("创建主题失败: %v", err)
	}
	if err := st.CreateTopic(ctx, "fresh", "", "", now); err != ErrExists {
		t.Fatalf("重复创建应返回 ErrExists，得到 %v", err)
	}

	publishTestMessage(t, st, "topicDel0001", "fresh", now, nil, &AttachmentRecord{
		MessageID: "topicDel0001", StorageKey: "topicDel0001.txt", Name: "a.txt",
		MIMEType: "text/plain", Size: 1, SHA256: "x", CreatedAt: now,
	})
	keys, count, err := st.DeleteTopic(ctx, "fresh")
	if err != nil {
		t.Fatalf("删除主题失败: %v", err)
	}
	if count != 1 || len(keys) != 1 || keys[0] != "topicDel0001.txt" {
		t.Fatalf("删除结果异常: count=%d keys=%v", count, keys)
	}
	if _, err := st.GetTopic(ctx, "fresh", 0); err != ErrNotFound {
		t.Fatalf("删除后主题应不存在: %v", err)
	}
	if page, err := st.QueryMessages(ctx, MessageFilter{Topic: "fresh"}); err != nil || len(page.Items) != 0 {
		t.Fatalf("删除后消息应清空: err=%v items=%d", err, len(page.Items))
	}
}
