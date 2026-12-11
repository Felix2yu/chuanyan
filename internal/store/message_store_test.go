package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/model"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(context.Background(), filepath.Join(t.TempDir(), "chuanyan.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestPublishMessageCreatesTopicAndProjection(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()

	record := MessageRecord{
		ID:         "msg000000001",
		Topic:      "alerts",
		SequenceID: "msg000000001",
		Event:      model.EventMessage,
		Time:       now,
		Title:      "标题",
		Body:       "正文",
		Priority:   4,
		Tags:       []string{"warning"},
		Click:      "https://example.com/x",
		Actions:    []*model.Action{{ID: "a1", Action: "view", Label: "打开", URL: "https://example.com/x"}},
	}
	if err := st.PublishMessage(ctx, record); err != nil {
		t.Fatalf("发布消息失败: %v", err)
	}

	messages, err := st.CurrentMessages(ctx, "alerts", 10)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if len(messages) != 1 {
		t.Fatalf("消息数量 = %d，期望 1", len(messages))
	}
	got := messages[0].Message
	if got.ID != record.ID || got.Topic != "alerts" || got.Title != "标题" || got.Message != "正文" {
		t.Fatalf("消息字段异常: %+v", got)
	}
	if got.Priority != 4 || len(got.Tags) != 1 || got.Tags[0] != "warning" {
		t.Fatalf("消息优先级/标签异常: %+v", got)
	}
	if len(got.Actions) != 1 || got.Actions[0].Label != "打开" {
		t.Fatalf("消息动作异常: %+v", got.Actions)
	}
	if got.Click != "https://example.com/x" {
		t.Fatalf("click = %q", got.Click)
	}
	if messages[0].Pinned || messages[0].ReadAt != nil {
		t.Fatalf("初始状态异常: %+v", messages[0])
	}

	var topicCount, stateCount int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM topics WHERE name = 'alerts'`).Scan(&topicCount); err != nil {
		t.Fatalf("查询主题失败: %v", err)
	}
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM message_state`).Scan(&stateCount); err != nil {
		t.Fatalf("查询投影失败: %v", err)
	}
	if topicCount != 1 || stateCount != 1 {
		t.Fatalf("主题数 = %d，投影数 = %d，期望均为 1", topicCount, stateCount)
	}
}

func TestPublishMessageSequenceUpdateKeepsSingleProjection(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()

	first := MessageRecord{ID: "first0000001", Topic: "jobs", SequenceID: "job-1", Event: model.EventMessage, Time: now, Body: "开始", Priority: 3}
	second := MessageRecord{ID: "second000001", Topic: "jobs", SequenceID: "job-1", Event: model.EventMessage, Time: now + 1, Body: "完成", Priority: 3}
	if err := st.PublishMessage(ctx, first); err != nil {
		t.Fatalf("首次发布失败: %v", err)
	}
	if err := st.PublishMessage(ctx, second); err != nil {
		t.Fatalf("更新发布失败: %v", err)
	}

	var messageCount, stateCount int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&messageCount); err != nil {
		t.Fatalf("查询消息数失败: %v", err)
	}
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM message_state`).Scan(&stateCount); err != nil {
		t.Fatalf("查询投影数失败: %v", err)
	}
	if messageCount != 2 {
		t.Fatalf("事件数 = %d，期望 2", messageCount)
	}
	if stateCount != 1 {
		t.Fatalf("投影数 = %d，期望 1", stateCount)
	}
	current, err := st.CurrentMessageBySequence(ctx, "jobs", "job-1")
	if err != nil {
		t.Fatalf("查询当前投影失败: %v", err)
	}
	if current.Message.ID != second.ID || current.Message.Message != "完成" {
		t.Fatalf("当前投影异常: %+v", current.Message)
	}
}

func TestPublishMessagePersistsAttachment(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	record := MessageRecord{
		ID: "attach000001", Topic: "files", SequenceID: "attach000001",
		Event: model.EventMessage, Time: now, Body: "带附件", Priority: 3,
		File: &AttachmentRecord{
			MessageID: "attach000001", StorageKey: "attach000001.png", Name: "shot.png",
			MIMEType: "image/png", Size: 12, SHA256: "abc123", CreatedAt: now,
		},
	}
	if err := st.PublishMessage(ctx, record); err != nil {
		t.Fatalf("发布带附件消息失败: %v", err)
	}
	got, err := st.AttachmentByKey(ctx, "attach000001.png")
	if err != nil {
		t.Fatalf("查询附件失败: %v", err)
	}
	if got.MessageID != record.ID || got.Name != "shot.png" || got.MIMEType != "image/png" ||
		got.Size != 12 || got.SHA256 != "abc123" || got.Topic != "files" {
		t.Fatalf("附件元数据异常: %+v", got)
	}
	if _, err := st.AttachmentByKey(ctx, "missing.png"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在的附件错误 = %v，期望 ErrNotFound", err)
	}
}

func TestPublishMessageCanceledContextLeavesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	st := openTestStore(t)

	err := st.PublishMessage(ctx, MessageRecord{
		ID: "canceled0001", Topic: "broken", SequenceID: "canceled0001",
		Event: model.EventMessage, Time: time.Now().Unix(), Body: "x", Priority: 3,
	})
	if err == nil {
		t.Fatal("取消上下文后期望事务失败")
	}
	var topics, messages, states int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM topics`).Scan(&topics); err != nil {
		t.Fatalf("查询主题失败: %v", err)
	}
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&messages); err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM message_state`).Scan(&states); err != nil {
		t.Fatalf("查询投影失败: %v", err)
	}
	if topics != 0 || messages != 0 || states != 0 {
		t.Fatalf("事务失败后残留数据: topics=%d messages=%d states=%d", topics, messages, states)
	}
}
