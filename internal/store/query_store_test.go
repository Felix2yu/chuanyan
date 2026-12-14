package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/model"
)

func publishFilterMessage(t *testing.T, st *Store, id, topic, title, body string, priority int, tags []string) {
	t.Helper()
	now := time.Now().Unix()
	record := MessageRecord{
		ID:         id,
		Topic:      topic,
		SequenceID: id,
		Event:      model.EventMessage,
		Time:       now,
		Title:      title,
		Body:       body,
		Priority:   priority,
		Tags:       tags,
	}
	if err := st.PublishMessage(context.Background(), record); err != nil {
		t.Fatalf("发布测试消息失败: %v", err)
	}
}

func messageIDs(items []MessageListItem) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.Message.ID)
	}
	return ids
}

func TestQueryMessagesFiltersAndPagination(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	publishFilterMessage(t, st, "msgA1", "alerts", "数据库备份失败", "check disk", 5, []string{"warning", "db"})
	publishFilterMessage(t, st, "msgA2", "alerts", "部署完成", "release ok", 4, []string{"info"})
	publishFilterMessage(t, st, "msgA3", "alerts", "磁盘使用率", "warning disk", 4, []string{"warning"})
	publishFilterMessage(t, st, "msgB1", "build", "构建失败", "warning compile", 4, []string{"warning"})

	priority := 4
	page, err := st.QueryMessages(ctx, MessageFilter{Topic: "alerts", Tag: "warning", Priority: &priority})
	if err != nil {
		t.Fatalf("组合筛选失败: %v", err)
	}
	if ids := messageIDs(page.Items); len(ids) != 1 || ids[0] != "msgA3" {
		t.Fatalf("组合筛选结果 = %v，期望 [msgA3]", ids)
	}

	page, err = st.QueryMessages(ctx, MessageFilter{Query: "disk"})
	if err != nil {
		t.Fatalf("关键词搜索失败: %v", err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("关键词搜索结果 = %v，期望 2 条", messageIDs(page.Items))
	}

	if _, err := st.ReadMessage(ctx, "alerts", "msgA1", true, time.Now().Unix(), 0); err != nil {
		t.Fatalf("标记已读失败: %v", err)
	}
	if err := st.SetPinned(ctx, "alerts", "msgA3", true, time.Now().Unix(), 0); err != nil {
		t.Fatalf("设置钉住失败: %v", err)
	}

	page, err = st.QueryMessages(ctx, MessageFilter{Status: "read"})
	if err != nil {
		t.Fatalf("已读筛选失败: %v", err)
	}
	if ids := messageIDs(page.Items); len(ids) != 1 || ids[0] != "msgA1" {
		t.Fatalf("已读筛选结果 = %v，期望 [msgA1]", ids)
	}
	pinned := true
	page, err = st.QueryMessages(ctx, MessageFilter{Pinned: &pinned})
	if err != nil {
		t.Fatalf("钉住筛选失败: %v", err)
	}
	if ids := messageIDs(page.Items); len(ids) != 1 || ids[0] != "msgA3" {
		t.Fatalf("钉住筛选结果 = %v，期望 [msgA3]", ids)
	}

	seen := map[string]bool{}
	var cursor int64
	for {
		page, err := st.QueryMessages(ctx, MessageFilter{Limit: 3, Cursor: cursor})
		if err != nil {
			t.Fatalf("游标分页失败: %v", err)
		}
		if len(page.Items) == 0 {
			break
		}
		for _, item := range page.Items {
			if seen[item.Message.ID] {
				t.Fatalf("分页重复返回消息 %s", item.Message.ID)
			}
			seen[item.Message.ID] = true
		}
		if page.NextCursor == 0 {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != 4 {
		t.Fatalf("分页共返回 %d 条，期望 4 条", len(seen))
	}
}

func TestOverviewAndTopicSummary(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	publishFilterMessage(t, st, "msgC1", "alerts", "标题", "正文", 3, nil)
	publishFilterMessage(t, st, "msgC2", "alerts", "标题2", "正文2", 3, nil)
	publishFilterMessage(t, st, "msgC3", "build", "构建", "失败", 5, []string{"ci"})

	now := time.Now().Unix()
	attachRecord := MessageRecord{
		ID:         "msgC4",
		Topic:      "alerts",
		SequenceID: "msgC4",
		Event:      model.EventMessage,
		Time:       now,
		Body:       "附件消息",
		Priority:   3,
		Attachment: &model.Attachment{Name: "a.txt", Type: "text/plain", Size: 5, URL: "https://example.com/a.txt"},
		File: &AttachmentRecord{
			MessageID:  "msgC4",
			StorageKey: "msgC4.txt",
			Name:       "a.txt",
			MIMEType:   "text/plain",
			Size:       5,
			SHA256:     "sha",
			CreatedAt:  now,
		},
	}
	if err := st.PublishMessage(ctx, attachRecord); err != nil {
		t.Fatalf("发布带附件消息失败: %v", err)
	}
	if _, err := st.ReadMessage(ctx, "alerts", "msgC1", true, now, 0); err != nil {
		t.Fatalf("标记已读失败: %v", err)
	}

	overview, err := st.Overview(ctx)
	if err != nil {
		t.Fatalf("统计概览失败: %v", err)
	}
	if overview.Topics != 2 || overview.Messages != 4 || overview.Unread != 3 || overview.Pinned != 0 {
		t.Fatalf("概览消息统计异常: %+v", overview)
	}
	if overview.Attachments != 1 || overview.AttachmentBytes != 5 {
		t.Fatalf("概览附件统计异常: %+v", overview)
	}
	if overview.Tokens != 0 || overview.Rules != 0 || overview.PendingDeliveries != 0 {
		t.Fatalf("概览令牌/规则统计异常: %+v", overview)
	}
	if overview.LastMessageAt == nil {
		t.Fatal("概览应包含最近消息时间")
	}

	topics, err := st.ListTopics(ctx, 0)
	if err != nil {
		t.Fatalf("查询主题列表失败: %v", err)
	}
	if len(topics) != 2 {
		t.Fatalf("主题数量 = %d，期望 2", len(topics))
	}
	var alerts *TopicSummary
	for i := range topics {
		if topics[i].Name == "alerts" {
			alerts = &topics[i]
		}
	}
	if alerts == nil {
		t.Fatal("主题列表缺少 alerts")
	}
	if alerts.MessageCount != 3 || alerts.UnreadCount != 2 || alerts.PinnedCount != 0 {
		t.Fatalf("主题统计异常: %+v", alerts)
	}

	detail, err := st.MessageDetailByID(ctx, "msgC4", 0)
	if err != nil {
		t.Fatalf("查询消息详情失败: %v", err)
	}
	if detail.Message.Attachment == nil || detail.Message.Attachment.URL != "https://example.com/a.txt" {
		t.Fatalf("详情附件异常: %+v", detail.Message.Attachment)
	}
	if detail.RetentionMode != model.RetentionInherit || detail.EffectiveRetention != 0 {
		t.Fatalf("详情保留信息异常: %+v", detail)
	}

	topic, sequenceID, err := st.MessageTarget(ctx, "msgC4")
	if err != nil || topic != "alerts" || sequenceID != "msgC4" {
		t.Fatalf("解析消息目标失败: %s %s %v", topic, sequenceID, err)
	}
	if _, _, err := st.MessageTarget(ctx, "unknown"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未知消息应返回 ErrNotFound，得到 %v", err)
	}
}

func TestUpdateTopicRecomputesExpiry(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	publishFilterMessage(t, st, "msgD1", "alerts", "标题", "正文", 3, nil)

	display := "告警"
	desc := "系统告警主题"
	mode := model.RetentionDuration
	seconds := int64(3600)
	if err := st.UpdateTopic(ctx, "alerts", TopicUpdate{
		DisplayName:      &display,
		Description:      &desc,
		RetentionMode:    &mode,
		RetentionSeconds: &seconds,
	}, time.Now().Unix(), 0); err != nil {
		t.Fatalf("更新主题失败: %v", err)
	}
	topic, err := st.GetTopic(ctx, "alerts", 0)
	if err != nil {
		t.Fatalf("查询主题失败: %v", err)
	}
	if topic.DisplayName != "告警" || topic.Description != "系统告警主题" {
		t.Fatalf("主题显示信息未更新: %+v", topic)
	}
	if topic.RetentionMode != model.RetentionDuration || topic.EffectiveSeconds != 3600 {
		t.Fatalf("主题保留策略未更新: %+v", topic)
	}
	page, err := st.QueryMessages(ctx, MessageFilter{Topic: "alerts"})
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Message.Expires == 0 {
		t.Fatalf("主题保留策略变更后消息应重新计算到期时间: %+v", page.Items)
	}

	badMode := "sometimes"
	if err := st.UpdateTopic(ctx, "alerts", TopicUpdate{RetentionMode: &badMode}, time.Now().Unix(), 0); err == nil {
		t.Fatal("非法保留模式应返回错误")
	}
	zero := int64(0)
	if err := st.UpdateTopic(ctx, "alerts", TopicUpdate{RetentionMode: &mode, RetentionSeconds: &zero}, time.Now().Unix(), 0); err == nil {
		t.Fatal("自定义保留时长为 0 应返回错误")
	}
	if err := st.UpdateTopic(ctx, "missing", TopicUpdate{DisplayName: &display}, time.Now().Unix(), 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未知主题应返回 ErrNotFound，得到 %v", err)
	}
}

func TestRulesAndDeliveriesStore(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()

	id, err := st.CreateRule(ctx, RuleInput{
		Name:          "转发到运维",
		Enabled:       true,
		SourcePattern: "alerts*",
		MinPriority:   4,
		RequiredTags:  []string{"warning"},
		ActionType:    "topic",
		TargetTopic:   "ops",
	}, now)
	if err != nil {
		t.Fatalf("创建规则失败: %v", err)
	}
	rule, err := st.GetRule(ctx, id)
	if err != nil {
		t.Fatalf("查询规则失败: %v", err)
	}
	if !rule.Enabled || rule.SourcePattern != "alerts*" || rule.TargetTopic != "ops" || rule.HasHeaders {
		t.Fatalf("规则字段异常: %+v", rule)
	}
	if len(rule.RequiredTags) != 1 || rule.RequiredTags[0] != "warning" {
		t.Fatalf("规则标签异常: %+v", rule.RequiredTags)
	}

	if err := st.UpdateRule(ctx, id, RuleInput{
		Name:        "转发到 Webhook",
		Enabled:     false,
		ActionType:  "webhook",
		WebhookURL:  "https://example.com/hook",
		Method:      "POST",
		MinPriority: 1,
	}, now); err != nil {
		t.Fatalf("更新规则失败: %v", err)
	}
	rule, err = st.GetRule(ctx, id)
	if err != nil {
		t.Fatalf("查询规则失败: %v", err)
	}
	if rule.Enabled || rule.ActionType != "webhook" || rule.WebhookURL != "https://example.com/hook" || rule.TargetTopic != "" {
		t.Fatalf("规则更新异常: %+v", rule)
	}

	rules, err := st.ListRules(ctx)
	if err != nil || len(rules) != 1 {
		t.Fatalf("规则列表 = %v，err = %v", rules, err)
	}

	if _, err := st.DB().ExecContext(ctx, `
		INSERT INTO deliveries (rule_id, message_id, status, attempts, max_attempts, last_error, created_at, updated_at)
		VALUES (?, 'msgX', 'dead', 5, 5, 'timeout', ?, ?)`, id, now, now); err != nil {
		t.Fatalf("写入投递记录失败: %v", err)
	}
	deliveries, err := st.ListDeliveries(ctx, DeliveryFilter{Status: "dead"})
	if err != nil {
		t.Fatalf("查询投递记录失败: %v", err)
	}
	if len(deliveries) != 1 || deliveries[0].RuleName != rule.Name || deliveries[0].LastError != "timeout" {
		t.Fatalf("投递记录异常: %+v", deliveries)
	}
	if err := st.RetryDelivery(ctx, deliveries[0].ID, now); err != nil {
		t.Fatalf("重置投递记录失败: %v", err)
	}
	deliveries, err = st.ListDeliveries(ctx, DeliveryFilter{Status: "pending"})
	if err != nil || len(deliveries) != 1 || deliveries[0].Status != "pending" {
		t.Fatalf("待投递记录异常: %+v，err = %v", deliveries, err)
	}
	if err := st.RetryDelivery(ctx, 9999, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未知投递应返回 ErrNotFound，得到 %v", err)
	}

	if err := st.DeleteRule(ctx, id); err != nil {
		t.Fatalf("删除规则失败: %v", err)
	}
	if _, err := st.GetRule(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("删除后查询应返回 ErrNotFound，得到 %v", err)
	}
	if err := st.DeleteRule(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("重复删除应返回 ErrNotFound，得到 %v", err)
	}
}

func TestQueryMessagesUsesProjectionIndex(t *testing.T) {
	st := openTestStore(t)
	rows, err := st.DB().Query(`EXPLAIN QUERY PLAN `+messageSelect+`
		WHERE ms.deleted_at IS NULL AND m.event = ? ORDER BY m.seq DESC LIMIT ?`,
		model.EventMessage, 10)
	if err != nil {
		t.Fatalf("查询执行计划失败: %v", err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatalf("解析执行计划失败: %v", err)
		}
		plan.WriteString(detail)
		plan.WriteString("\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("读取执行计划失败: %v", err)
	}
	if !strings.Contains(plan.String(), "idx_message_state_current") {
		t.Fatalf("消息列表查询应使用投影索引，实际计划:\n%s", plan.String())
	}
}

func TestQueryMessagesSearchUsesFTSForLongQueries(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	publish := func(id, title, body string) {
		t.Helper()
		if err := st.PublishMessage(ctx, MessageRecord{
			ID: id, Topic: "search", SequenceID: id, Event: model.EventMessage,
			Time: now, Title: title, Body: body, Priority: 3,
		}); err != nil {
			t.Fatalf("发布消息失败: %v", err)
		}
	}
	publish("search000001", "构建完成", "全部通过")
	publish("search000002", "deploy", "hello world")

	// 3 个字符及以上走 FTS5 trigram 子串匹配。
	for _, query := range []string{"构建完", "构建完成", "ello"} {
		page, err := st.QueryMessages(ctx, MessageFilter{Query: query})
		if err != nil {
			t.Fatalf("搜索 %q 失败: %v", query, err)
		}
		if len(page.Items) != 1 {
			t.Fatalf("搜索 %q 命中 %d 条，期望 1", query, len(page.Items))
		}
	}

	// 不足 3 个字符回退 LIKE。
	page, err := st.QueryMessages(ctx, MessageFilter{Query: "构建"})
	if err != nil {
		t.Fatalf("短查询失败: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Message.ID != "search000001" {
		t.Fatalf("短查询结果异常: %+v", page.Items)
	}

	if page, err := st.QueryMessages(ctx, MessageFilter{Query: "不存在"}); err != nil || len(page.Items) != 0 {
		t.Fatalf("无结果查询异常: err=%v items=%d", err, len(page.Items))
	}
}

func TestSearchMigrationBackfillsExistingMessages(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "chuanyan.db")
	st, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("首次打开失败: %v", err)
	}
	now := time.Now().Unix()
	if err := st.PublishMessage(ctx, MessageRecord{
		ID: "backfill0001", Topic: "search", SequenceID: "backfill0001",
		Event: model.EventMessage, Time: now, Title: "构建完成", Body: "全部通过", Priority: 3,
	}); err != nil {
		t.Fatalf("发布失败: %v", err)
	}

	// 模拟从 v3 升级：移除 0004 创建的对象与版本记录。
	for _, statement := range []string{
		`DROP TRIGGER IF EXISTS message_fts_insert`,
		`DROP TRIGGER IF EXISTS message_fts_delete`,
		`DROP TRIGGER IF EXISTS message_fts_update`,
		`DROP TABLE IF EXISTS message_fts`,
		`DROP INDEX IF EXISTS idx_messages_topic_seq`,
		`DROP INDEX IF EXISTS idx_messages_expires`,
		`DROP INDEX IF EXISTS idx_deliveries_due`,
		`DELETE FROM schema_migrations WHERE version = 4`,
	} {
		if _, err := st.DB().Exec(statement); err != nil {
			t.Fatalf("降级执行 %q 失败: %v", statement, err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}

	upgraded, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("升级打开失败: %v", err)
	}
	defer upgraded.Close()
	page, err := upgraded.QueryMessages(ctx, MessageFilter{Query: "构建完"})
	if err != nil {
		t.Fatalf("搜索失败: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Message.ID != "backfill0001" {
		t.Fatalf("升级后回填检索失败: %+v", page.Items)
	}
}

func TestExportMessagesRespectsFilters(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	for index, id := range []string{"exportMsg001", "exportMsg002", "exportMsg003"} {
		if err := st.PublishMessage(ctx, MessageRecord{
			ID: id, Topic: "export", SequenceID: id, Event: model.EventMessage,
			Time: now + int64(index), Body: "body-" + id, Priority: 3,
		}); err != nil {
			t.Fatalf("发布失败: %v", err)
		}
	}
	items, err := st.ExportMessages(ctx, MessageFilter{Topic: "export"}, 100)
	if err != nil {
		t.Fatalf("导出失败: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("导出条数 = %d，期望 3", len(items))
	}
	if items[0].Message.ID != "exportMsg003" {
		t.Fatalf("导出应按最新优先，得到 %s", items[0].Message.ID)
	}
	limited, err := st.ExportMessages(ctx, MessageFilter{Topic: "export"}, 2)
	if err != nil || len(limited) != 2 {
		t.Fatalf("导出上限失效: err=%v len=%d", err, len(limited))
	}
}

// TestQueryMessagesOrdersByTimeAcrossTopics 验证「全部主题」按消息时间全局倒序，
// 而不是按插入顺序（seq）——ntfy 历史导入按主题分组写入时两者会不一致。
func TestQueryMessagesOrdersByTimeAcrossTopics(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	base := time.Now().Unix() - 100000

	// 插入顺序（seq）：A-old1, A-old2, A-old3, B-new, A-new。
	// 时间顺序：B-new(base+500) > A-new(base+400) > A-old3 > A-old2 > A-old1。
	records := []struct {
		id, topic string
		time      int64
	}{
		{"orderA1", "alpha", base + 100},
		{"orderA2", "alpha", base + 200},
		{"orderA3", "alpha", base + 300},
		{"orderB1", "beta", base + 500},
		{"orderA4", "alpha", base + 400},
	}
	for _, rec := range records {
		if err := st.PublishMessage(ctx, MessageRecord{
			ID: rec.id, Topic: rec.topic, SequenceID: rec.id, Event: model.EventMessage,
			Time: rec.time, Body: "x", Priority: 3,
		}); err != nil {
			t.Fatalf("发布 %s 失败: %v", rec.id, err)
		}
	}

	page, err := st.QueryMessages(ctx, MessageFilter{Limit: 50})
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	want := []string{"orderB1", "orderA4", "orderA3", "orderA2", "orderA1"}
	got := messageIDs(page.Items)
	if len(got) != len(want) {
		t.Fatalf("结果条数 = %d，期望 %d：%v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("按时间倒序结果 = %v，期望 %v", got, want)
		}
	}

	// 复合游标分页：每页 2 条，遍历应无重复、无遗漏，且保持时间倒序。
	seen := make([]string, 0, len(want))
	var cursor int64
	for {
		p, err := st.QueryMessages(ctx, MessageFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("分页查询失败: %v", err)
		}
		for _, item := range p.Items {
			seen = append(seen, item.Message.ID)
		}
		if p.NextCursor == 0 {
			break
		}
		cursor = p.NextCursor
	}
	if len(seen) != len(want) {
		t.Fatalf("分页共返回 %d 条，期望 %d：%v", len(seen), len(want), seen)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("分页顺序 = %v，期望 %v", seen, want)
		}
	}
}

// TestQueryMessagesSameSecondUsesSeq 验证同一秒内按 seq 倒序，游标不丢同秒消息。
func TestQueryMessagesSameSecondUsesSeq(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Now().Unix()
	for _, id := range []string{"secA", "secB", "secC"} {
		if err := st.PublishMessage(ctx, MessageRecord{
			ID: id, Topic: "same", SequenceID: id, Event: model.EventMessage,
			Time: now, Body: "x", Priority: 3,
		}); err != nil {
			t.Fatalf("发布 %s 失败: %v", id, err)
		}
	}
	seen := make([]string, 0, 3)
	var cursor int64
	for {
		p, err := st.QueryMessages(ctx, MessageFilter{Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatalf("分页查询失败: %v", err)
		}
		for _, item := range p.Items {
			seen = append(seen, item.Message.ID)
		}
		if p.NextCursor == 0 {
			break
		}
		cursor = p.NextCursor
	}
	want := []string{"secC", "secB", "secA"}
	if len(seen) != 3 {
		t.Fatalf("同秒分页条数 = %d，期望 3：%v", len(seen), seen)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("同秒倒序 = %v，期望 %v", seen, want)
		}
	}
}

func TestQueryMessagesFiltersByTopicSet(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	publishFilterMessage(t, st, "msgT1", "app-a", "A", "one", 3, nil)
	publishFilterMessage(t, st, "msgT2", "app-b", "B", "two", 3, nil)
	publishFilterMessage(t, st, "msgT3", "ops", "C", "three", 3, nil)

	page, err := st.QueryMessages(ctx, MessageFilter{Topics: []string{"app-a", "app-b"}})
	if err != nil {
		t.Fatalf("按主题集合查询失败: %v", err)
	}
	if ids := messageIDs(page.Items); len(ids) != 2 {
		t.Fatalf("主题集合结果 = %v，期望 2 条", ids)
	}

	empty, err := st.QueryMessages(ctx, MessageFilter{Topics: []string{}})
	if err != nil {
		t.Fatalf("空主题集合查询失败: %v", err)
	}
	if len(empty.Items) != 0 {
		t.Fatalf("空主题集合应返回空结果，实际 %d 条", len(empty.Items))
	}

	all, err := st.QueryMessages(ctx, MessageFilter{})
	if err != nil {
		t.Fatalf("无主题限制查询失败: %v", err)
	}
	if len(all.Items) != 3 {
		t.Fatalf("无限制结果 = %d，期望 3", len(all.Items))
	}
}
