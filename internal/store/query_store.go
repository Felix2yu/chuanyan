package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// Overview 是管理端概览统计。
type Overview struct {
	Topics            int64
	Messages          int64
	Unread            int64
	Pinned            int64
	Attachments       int64
	AttachmentBytes   int64
	Tokens            int64
	Rules             int64
	PendingDeliveries int64
	LastMessageAt     *int64
}

// TopicSummary 是主题配置与统计的合并视图。
type TopicSummary struct {
	Name             string
	DisplayName      string
	Description      string
	RetentionMode    string
	RetentionSeconds int64
	EffectiveSeconds int64
	CreatedAt        int64
	UpdatedAt        int64
	LastMessageAt    *int64
	MessageCount     int64
	UnreadCount      int64
	PinnedCount      int64
}

// MessageFilter 是管理端消息列表的筛选条件。
type MessageFilter struct {
	Topic    string
	Query    string
	Priority *int
	Tag      string
	Status   string
	Pinned   *bool
	Limit    int
	// Cursor 使用内部自增 seq 倒序翻页；0 表示从最新开始。
	Cursor int64
}

// MessageListItem 是管理端消息列表项。
type MessageListItem struct {
	Seq           int64
	Message       model.Message
	ReadAt        *int64
	Pinned        bool
	OriginTokenID *int64
	OriginName    string
}

// MessagePage 是一次游标分页结果。
type MessagePage struct {
	Items      []MessageListItem
	NextCursor int64
}

// MessageDetail 是消息详情，附带主题保留策略与桥接元数据。
type MessageDetail struct {
	MessageListItem
	RetentionMode      string
	RetentionSeconds   int64
	EffectiveRetention int64
	BridgeDepth        int
	BridgePath         []int64
	RootMessageID      string
}

// Overview 汇总管理端首页统计。
func (s *Store) Overview(ctx context.Context) (*Overview, error) {
	var result Overview
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM topics`).Scan(&result.Topics); err != nil {
		return nil, fmt.Errorf("统计主题数量失败: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN read_at IS NULL THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN pinned = 1 THEN 1 ELSE 0 END), 0)
		FROM message_state WHERE deleted_at IS NULL`).
		Scan(&result.Messages, &result.Unread, &result.Pinned); err != nil {
		return nil, fmt.Errorf("统计消息数量失败: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(size), 0) FROM attachments WHERE deleted_at IS NULL`).
		Scan(&result.Attachments, &result.AttachmentBytes); err != nil {
		return nil, fmt.Errorf("统计附件数量失败: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tokens WHERE revoked_at IS NULL`).Scan(&result.Tokens); err != nil {
		return nil, fmt.Errorf("统计令牌数量失败: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rules`).Scan(&result.Rules); err != nil {
		return nil, fmt.Errorf("统计规则数量失败: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM deliveries WHERE status IN ('pending', 'retry')`).
		Scan(&result.PendingDeliveries); err != nil {
		return nil, fmt.Errorf("统计待投递数量失败: %w", err)
	}
	var last sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(time) FROM messages WHERE event = ?`, model.EventMessage).
		Scan(&last); err != nil {
		return nil, fmt.Errorf("统计最近消息时间失败: %w", err)
	}
	if last.Valid {
		result.LastMessageAt = &last.Int64
	}
	return &result, nil
}

const topicSummarySelect = `
	SELECT t.name, t.display_name, t.description, t.retention_mode, t.retention_seconds,
	       t.created_at, t.updated_at, t.last_message_at,
	       COALESCE(SUM(CASE WHEN ms.deleted_at IS NULL THEN 1 ELSE 0 END), 0),
	       COALESCE(SUM(CASE WHEN ms.deleted_at IS NULL AND ms.read_at IS NULL THEN 1 ELSE 0 END), 0),
	       COALESCE(SUM(CASE WHEN ms.deleted_at IS NULL AND ms.pinned = 1 THEN 1 ELSE 0 END), 0)
	FROM topics t
	LEFT JOIN message_state ms ON ms.topic_id = t.id`

// ListTopics 返回全部主题及其消息统计，按最近消息时间倒序。
func (s *Store) ListTopics(ctx context.Context, globalFallback int64) ([]TopicSummary, error) {
	global, err := s.GlobalRetention(ctx, globalFallback)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, topicSummarySelect+`
		GROUP BY t.id
		ORDER BY COALESCE(t.last_message_at, 0) DESC, t.name ASC`)
	if err != nil {
		return nil, fmt.Errorf("查询主题列表失败: %w", err)
	}
	defer rows.Close()
	var topics []TopicSummary
	for rows.Next() {
		topic, err := scanTopicSummary(rows, global)
		if err != nil {
			return nil, err
		}
		topics = append(topics, *topic)
	}
	return topics, rows.Err()
}

// GetTopic 返回单个主题的配置与统计；不存在时返回 ErrNotFound。
func (s *Store) GetTopic(ctx context.Context, name string, globalFallback int64) (*TopicSummary, error) {
	global, err := s.GlobalRetention(ctx, globalFallback)
	if err != nil {
		return nil, err
	}
	row := s.db.QueryRowContext(ctx, topicSummarySelect+` WHERE t.name = ? GROUP BY t.id`, name)
	topic, err := scanTopicSummary(row, global)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return topic, nil
}

func scanTopicSummary(row rowScanner, global int64) (*TopicSummary, error) {
	var (
		topic TopicSummary
		last  sql.NullInt64
	)
	if err := row.Scan(&topic.Name, &topic.DisplayName, &topic.Description, &topic.RetentionMode,
		&topic.RetentionSeconds, &topic.CreatedAt, &topic.UpdatedAt, &last,
		&topic.MessageCount, &topic.UnreadCount, &topic.PinnedCount); err != nil {
		return nil, err
	}
	if last.Valid {
		topic.LastMessageAt = &last.Int64
	}
	topic.EffectiveSeconds = model.ResolveRetention(topic.RetentionMode, topic.RetentionSeconds, global)
	return &topic, nil
}

// TopicUpdate 是主题可修改字段；nil 表示保持不变。
type TopicUpdate struct {
	DisplayName      *string
	Description      *string
	RetentionMode    *string
	RetentionSeconds *int64
}

// UpdateTopic 在一个事务中更新主题显示信息与保留策略，必要时重算未钉住消息的到期时间。
func (s *Store) UpdateTopic(ctx context.Context, name string, update TopicUpdate, now, globalFallback int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		topicID int64
		display string
		desc    string
		mode    string
		seconds int64
	)
	err = tx.QueryRowContext(ctx, `
		SELECT id, display_name, description, retention_mode, retention_seconds
		FROM topics WHERE name = ?`, name).
		Scan(&topicID, &display, &desc, &mode, &seconds)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("查询主题失败: %w", err)
	}

	retentionChanged := false
	if update.DisplayName != nil {
		display = strings.TrimSpace(*update.DisplayName)
	}
	if update.Description != nil {
		desc = strings.TrimSpace(*update.Description)
	}
	if update.RetentionMode != nil {
		mode = *update.RetentionMode
		retentionChanged = true
	}
	if update.RetentionSeconds != nil {
		seconds = *update.RetentionSeconds
		retentionChanged = true
	}
	if !model.ValidRetentionMode(mode) {
		return fmt.Errorf("保留模式 %q 无效", mode)
	}
	if seconds < 0 {
		return fmt.Errorf("保留秒数不能为负数")
	}
	if retentionChanged && mode == model.RetentionDuration && seconds <= 0 {
		return fmt.Errorf("自定义保留时长必须大于 0")
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE topics SET display_name = ?, description = ?, retention_mode = ?, retention_seconds = ?, updated_at = ?
		WHERE id = ?`, display, desc, mode, seconds, now, topicID); err != nil {
		return fmt.Errorf("更新主题失败: %w", err)
	}
	if retentionChanged {
		global, ok, err := globalRetentionTx(ctx, tx)
		if err != nil {
			return err
		}
		if !ok {
			global = maxInt64(globalFallback, 0)
		}
		effective := model.ResolveRetention(mode, seconds, global)
		if _, err := updateExpiryTx(ctx, tx, topicID, effective); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交主题更新事务失败: %w", err)
	}
	return nil
}

// TopicNames 返回全部协议主题名。
func (s *Store) TopicNames(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM topics ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("查询主题名失败: %w", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("解析主题名失败: %w", err)
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// messageColumns 是列表与详情共用的列顺序，scanMessageItem 按此顺序解析。
const messageColumns = `
	m.seq, m.id, m.sequence_id, m.event, m.time, m.expires_at, m.title, m.body, m.priority,
	m.tags_json, m.click, m.icon, m.actions_json, m.content_type, m.attachment_json,
	ms.read_at, ms.pinned, m.origin_token_id, COALESCE(tk.name, ''), t.name`

const messageJoins = `
	FROM messages m
	JOIN message_state ms ON ms.current_message_id = m.id
	JOIN topics t ON t.id = m.topic_id
	LEFT JOIN tokens tk ON tk.id = m.origin_token_id`

const messageSelect = "SELECT " + messageColumns + messageJoins

// QueryMessages 按条件查询当前消息投影，使用内部 seq 倒序游标分页。
func (s *Store) QueryMessages(ctx context.Context, filter MessageFilter) (*MessagePage, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	var (
		clauses = []string{"ms.deleted_at IS NULL", "m.event = ?"}
		args    = []any{model.EventMessage}
	)
	if filter.Topic != "" {
		clauses = append(clauses, "t.name = ?")
		args = append(args, filter.Topic)
	}
	if filter.Query != "" {
		clauses = append(clauses, `(m.title LIKE ? ESCAPE '\' OR m.body LIKE ? ESCAPE '\')`)
		pattern := "%" + escapeLike(filter.Query) + "%"
		args = append(args, pattern, pattern)
	}
	if filter.Priority != nil {
		clauses = append(clauses, "m.priority = ?")
		args = append(args, *filter.Priority)
	}
	if filter.Tag != "" {
		clauses = append(clauses, "EXISTS (SELECT 1 FROM json_each(m.tags_json) WHERE value = ?)")
		args = append(args, filter.Tag)
	}
	switch filter.Status {
	case "unread":
		clauses = append(clauses, "ms.read_at IS NULL")
	case "read":
		clauses = append(clauses, "ms.read_at IS NOT NULL")
	}
	if filter.Pinned != nil {
		clauses = append(clauses, "ms.pinned = ?")
		args = append(args, boolInt(*filter.Pinned))
	}
	if filter.Cursor > 0 {
		clauses = append(clauses, "m.seq < ?")
		args = append(args, filter.Cursor)
	}
	query := messageSelect + "\n\tWHERE " + strings.Join(clauses, " AND ") + `
	ORDER BY m.seq DESC
	LIMIT ?`
	args = append(args, limit+1)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("查询消息列表失败: %w", err)
	}
	defer rows.Close()
	page := &MessagePage{Items: make([]MessageListItem, 0, limit)}
	for rows.Next() {
		item, err := scanMessageItem(rows)
		if err != nil {
			return nil, err
		}
		page.Items = append(page.Items, *item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		page.NextCursor = page.Items[limit-1].Seq
	}
	return page, nil
}

// MessageDetailByID 返回单条消息详情；不存在或已删除时返回 ErrNotFound。
func (s *Store) MessageDetailByID(ctx context.Context, id string, globalFallback int64) (*MessageDetail, error) {
	global, err := s.GlobalRetention(ctx, globalFallback)
	if err != nil {
		return nil, err
	}
	row := s.db.QueryRowContext(ctx, "SELECT "+messageColumns+
		`, t.retention_mode, t.retention_seconds, m.bridge_depth, m.bridge_path_json, COALESCE(m.root_message_id, '')`+
		messageJoins+`
	WHERE m.id = ? AND ms.deleted_at IS NULL`, id)
	var (
		detail     MessageDetail
		bridgePath sql.NullString
	)
	item, err := scanMessageItem(row, &detail.RetentionMode, &detail.RetentionSeconds,
		&detail.BridgeDepth, &bridgePath, &detail.RootMessageID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	detail.MessageListItem = *item
	if bridgePath.Valid && bridgePath.String != "" {
		if err := json.Unmarshal([]byte(bridgePath.String), &detail.BridgePath); err != nil {
			return nil, fmt.Errorf("解析桥接路径失败: %w", err)
		}
	}
	detail.EffectiveRetention = model.ResolveRetention(detail.RetentionMode, detail.RetentionSeconds, global)
	return &detail, nil
}

// MessageTarget 把当前消息 ID 解析为主题与 sequence，用于状态变更。
func (s *Store) MessageTarget(ctx context.Context, id string) (string, string, error) {
	var topic, sequenceID string
	err := s.db.QueryRowContext(ctx, `
		SELECT t.name, ms.sequence_id
		FROM message_state ms
		JOIN topics t ON t.id = ms.topic_id
		WHERE ms.current_message_id = ? AND ms.deleted_at IS NULL`, id).Scan(&topic, &sequenceID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("查询消息目标失败: %w", err)
	}
	return topic, sequenceID, nil
}

// scanMessageItem 解析 messageSelect 的列，extra 用于详情附加列。
func scanMessageItem(row rowScanner, extra ...any) (*MessageListItem, error) {
	var (
		item       MessageListItem
		expiresAt  sql.NullInt64
		tags       string
		click      sql.NullString
		icon       sql.NullString
		actions    string
		content    sql.NullString
		attachment sql.NullString
		readAt     sql.NullInt64
		pinned     int
		originID   sql.NullInt64
		origin     string
	)
	dest := []any{
		&item.Seq, &item.Message.ID, &item.Message.SequenceID, &item.Message.Event,
		&item.Message.Time, &expiresAt, &item.Message.Title, &item.Message.Message,
		&item.Message.Priority, &tags, &click, &icon, &actions, &content, &attachment,
		&readAt, &pinned, &originID, &origin, &item.Message.Topic,
	}
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	if expiresAt.Valid {
		item.Message.Expires = expiresAt.Int64
	}
	if err := json.Unmarshal([]byte(tags), &item.Message.Tags); err != nil {
		return nil, fmt.Errorf("解析消息标签失败: %w", err)
	}
	if err := json.Unmarshal([]byte(actions), &item.Message.Actions); err != nil {
		return nil, fmt.Errorf("解析消息动作失败: %w", err)
	}
	item.Message.Click = click.String
	item.Message.Icon = icon.String
	item.Message.ContentType = content.String
	if attachment.Valid && attachment.String != "" {
		var value model.Attachment
		if err := json.Unmarshal([]byte(attachment.String), &value); err != nil {
			return nil, fmt.Errorf("解析消息附件失败: %w", err)
		}
		item.Message.Attachment = &value
	}
	if readAt.Valid {
		item.ReadAt = &readAt.Int64
	}
	item.Pinned = pinned == 1
	if originID.Valid {
		item.OriginTokenID = &originID.Int64
		item.OriginName = origin
	}
	return &item, nil
}

// escapeLike 转义 LIKE 通配符，使关键词按字面量匹配。
func escapeLike(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, "%", `\%`)
	value = strings.ReplaceAll(value, "_", `\_`)
	return value
}
