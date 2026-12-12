package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/model"
)

func publishTestMessage(t *testing.T, st *Store, id, topic string, when int64, expiresAt *int64, file *AttachmentRecord) {
	t.Helper()
	err := st.PublishMessage(context.Background(), MessageRecord{
		ID:         id,
		Topic:      topic,
		SequenceID: id,
		Event:      model.EventMessage,
		Time:       when,
		ExpiresAt:  expiresAt,
		Body:       "body-" + id,
		Priority:   3,
		File:       file,
	})
	if err != nil {
		t.Fatalf("发布测试消息失败: %v", err)
	}
}

func messageExpiresAt(t *testing.T, st *Store, id string) sql.NullInt64 {
	t.Helper()
	var value sql.NullInt64
	if err := st.DB().QueryRow(`SELECT expires_at FROM messages WHERE id = ?`, id).Scan(&value); err != nil {
		t.Fatalf("查询到期时间失败: %v", err)
	}
	return value
}

func TestRetentionPolicyRecomputeAndPin(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	created := now - 1000
	publishTestMessage(t, st, "msg100000001", "alerts", created, nil, nil)

	if got := messageExpiresAt(t, st, "msg100000001"); got.Valid {
		t.Fatalf("默认永久保留不应有到期时间，得到 %d", got.Int64)
	}

	if _, err := st.SetGlobalRetention(ctx, 3600, now); err != nil {
		t.Fatalf("设置全局保留失败: %v", err)
	}
	if got := messageExpiresAt(t, st, "msg100000001"); !got.Valid || got.Int64 != created+3600 {
		t.Fatalf("继承全局后到期时间 = %+v，期望 %d", got, created+3600)
	}

	setTopicRetention(t, st, "alerts", model.RetentionForever, 0, now)
	if got := messageExpiresAt(t, st, "msg100000001"); got.Valid {
		t.Fatalf("主题永久后不应有到期时间，得到 %d", got.Int64)
	}

	setTopicRetention(t, st, "alerts", model.RetentionDuration, 60, now)
	if got := messageExpiresAt(t, st, "msg100000001"); !got.Valid || got.Int64 != created+60 {
		t.Fatalf("主题自定义后到期时间 = %+v，期望 %d", got, created+60)
	}

	setTopicRetention(t, st, "alerts", model.RetentionInherit, 0, now)
	if got := messageExpiresAt(t, st, "msg100000001"); !got.Valid || got.Int64 != created+3600 {
		t.Fatalf("恢复继承后到期时间 = %+v，期望 %d", got, created+3600)
	}

	// 钉住后改变全局策略不重算该消息。
	if err := st.SetPinned(ctx, "alerts", "msg100000001", true, now, 3600); err != nil {
		t.Fatalf("钉住消息失败: %v", err)
	}
	if _, err := st.SetGlobalRetention(ctx, 0, now); err != nil {
		t.Fatalf("设置全局永久失败: %v", err)
	}
	if got := messageExpiresAt(t, st, "msg100000001"); !got.Valid || got.Int64 != created+3600 {
		t.Fatalf("钉住消息不应被重算，得到 %+v", got)
	}

	// 取消钉住后按原时间与当前（永久）策略重算。
	if err := st.SetPinned(ctx, "alerts", "msg100000001", false, now, 0); err != nil {
		t.Fatalf("取消钉住失败: %v", err)
	}
	if got := messageExpiresAt(t, st, "msg100000001"); got.Valid {
		t.Fatalf("取消钉住后应永久保留，得到到期 %d", got.Int64)
	}

	// 再把全局改为有限时长，消息按原时间到期并可清理。
	if _, err := st.SetGlobalRetention(ctx, 60, now); err != nil {
		t.Fatalf("设置全局有限保留失败: %v", err)
	}
	if got := messageExpiresAt(t, st, "msg100000001"); !got.Valid || got.Int64 != created+60 {
		t.Fatalf("全局有限后到期时间 = %+v，期望 %d", got, created+60)
	}
	result, err := st.CleanupExpired(ctx, now)
	if err != nil {
		t.Fatalf("清理到期消息失败: %v", err)
	}
	if result.Messages != 1 {
		t.Fatalf("清理投影数 = %d，期望 1", result.Messages)
	}
	var remaining int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM messages WHERE id = ?`, "msg100000001").Scan(&remaining); err != nil {
		t.Fatalf("查询剩余消息失败: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("到期消息行应已删除，剩余 %d", remaining)
	}
}

func TestCleanupExpiredKeepsPinnedAndFutureMessages(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	past := now - 10
	future := now + 3600
	pastExpiry := past
	futureExpiry := future
	publishTestMessage(t, st, "expired00001", "alerts", past, &pastExpiry, &AttachmentRecord{
		MessageID: "expired00001", StorageKey: "expired00001.txt", Name: "a.txt",
		MIMEType: "text/plain", Size: 2, SHA256: "x", CreatedAt: past,
	})
	publishTestMessage(t, st, "pinned000001", "alerts", past, &pastExpiry, nil)
	publishTestMessage(t, st, "future000001", "alerts", now, &futureExpiry, nil)
	// 恰好等于当前时间的边界消息也应被清理。
	exactExpiry := now
	publishTestMessage(t, st, "boundary0001", "alerts", now, &exactExpiry, nil)
	if err := st.SetPinned(ctx, "alerts", "pinned000001", true, now, 3600); err != nil {
		t.Fatalf("钉住消息失败: %v", err)
	}

	result, err := st.CleanupExpired(ctx, now)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if result.Attachments != 1 || len(result.StorageKeys) != 1 || result.StorageKeys[0] != "expired00001.txt" {
		t.Fatalf("附件回收结果异常: %+v", result)
	}
	messages, err := st.CurrentMessages(ctx, "alerts", 10)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	ids := make(map[string]bool, len(messages))
	for _, message := range messages {
		ids[message.Message.ID] = true
	}
	if ids["expired00001"] {
		t.Fatal("到期未钉住消息不应保留")
	}
	if ids["boundary0001"] {
		t.Fatal("恰好到期的消息应被清理")
	}
	if !ids["pinned000001"] || !ids["future000001"] {
		t.Fatalf("钉住与未到期消息应保留，得到 %v", ids)
	}
	var attachmentCount int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM attachments`).Scan(&attachmentCount); err != nil {
		t.Fatalf("查询附件失败: %v", err)
	}
	if attachmentCount != 0 {
		t.Fatalf("附件记录数 = %d，期望 0", attachmentCount)
	}

	// 取消钉住后按原时间和当前策略（5 秒）到期并清理。
	if err := st.SetPinned(ctx, "alerts", "pinned000001", false, now, 5); err != nil {
		t.Fatalf("取消钉住失败: %v", err)
	}
	if _, err := st.CleanupExpired(ctx, now); err != nil {
		t.Fatalf("二次清理失败: %v", err)
	}
	messages, err = st.CurrentMessages(ctx, "alerts", 10)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	for _, message := range messages {
		if message.Message.ID == "pinned000001" {
			t.Fatal("取消钉住后到期消息应被清理")
		}
	}
}

func setTopicRetention(t *testing.T, st *Store, topic, mode string, seconds, now int64) {
	t.Helper()
	m, s := mode, seconds
	if err := st.UpdateTopic(context.Background(), topic, TopicUpdate{RetentionMode: &m, RetentionSeconds: &s}, now, 0); err != nil {
		t.Fatalf("设置主题保留失败: %v", err)
	}
}

func TestUnpinRecomputesOnlyThatMessage(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	publishTestMessage(t, st, "unpinMsg0001", "alerts", now-1000, nil, nil)
	publishTestMessage(t, st, "unpinMsg0002", "alerts", now-10, nil, nil)

	setTopicRetention(t, st, "alerts", model.RetentionDuration, 60, now)
	// 把第二条改成与 time+retention 不同的到期时间，用来识别是否被连带重算。
	distinct := now + 9999
	if _, err := st.DB().Exec(`UPDATE messages SET expires_at = ? WHERE id = ?`, distinct, "unpinMsg0002"); err != nil {
		t.Fatalf("改写到期时间失败: %v", err)
	}

	if err := st.SetPinned(ctx, "alerts", "unpinMsg0001", true, now, 0); err != nil {
		t.Fatalf("钉住失败: %v", err)
	}
	if err := st.SetPinned(ctx, "alerts", "unpinMsg0001", false, now, 0); err != nil {
		t.Fatalf("取消钉住失败: %v", err)
	}

	if got := messageExpiresAt(t, st, "unpinMsg0001"); !got.Valid || got.Int64 != now-1000+60 {
		t.Fatalf("取消钉住后到期时间 = %+v，期望 %d", got, now-1000+60)
	}
	if got := messageExpiresAt(t, st, "unpinMsg0002"); !got.Valid || got.Int64 != distinct {
		t.Fatalf("同主题其它消息被连带重算: %+v，期望 %d", got, distinct)
	}
}

func TestCleanupReportsAffectedTopics(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	past := now - 10
	expired := past - 60
	publishTestMessage(t, st, "cleanAlpha01", "alpha", past, &expired, nil)
	publishTestMessage(t, st, "cleanBeta001", "beta", past, &expired, nil)

	result, err := st.CleanupExpired(ctx, now)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if len(result.Topics) != 2 {
		t.Fatalf("受影响主题 = %v，期望 2 个", result.Topics)
	}
	seen := map[string]bool{}
	for _, topic := range result.Topics {
		seen[topic] = true
	}
	if !seen["alpha"] || !seen["beta"] {
		t.Fatalf("受影响主题 = %v，期望 alpha 与 beta", result.Topics)
	}
}

func TestRetentionRecomputeCountsOnlyChanges(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	publishTestMessage(t, st, "countMsg0001", "alerts", now-10, nil, nil)

	first, err := st.SetGlobalRetention(ctx, 3600, now)
	if err != nil {
		t.Fatalf("设置全局保留失败: %v", err)
	}
	if first != 1 {
		t.Fatalf("首次重算 = %d，期望 1", first)
	}
	second, err := st.SetGlobalRetention(ctx, 3600, now)
	if err != nil {
		t.Fatalf("重复设置失败: %v", err)
	}
	if second != 0 {
		t.Fatalf("值未变化时不应计入受影响行数，得到 %d", second)
	}
}
