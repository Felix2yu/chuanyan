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
	Kind     string
	Pinned   *bool
	Limit    int
	// Cursor 使用内部自增 seq 倒序翻页；0 表示从最新开始。
	Cursor int64
	// Topics 限定主题集合，用于按令牌主题范围收窄查询；nil 表示不限制，
	// 非 nil 且为空表示没有任何可见主题（结果必为空）。
	Topics []string
}

// MessageListItem 是管理端消息列表项。
type MessageListItem struct {
	Seq           int64
	Message       model.Message
	ReadAt        *int64
	Pinned        bool
	Archived      bool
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
	       COALESCE(SUM(CASE WHEN ms.deleted_at IS NULL AND ms.archived_at IS NULL AND ms.read_at IS NULL THEN 1 ELSE 0 END), 0),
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

// CreateTopic 创建主题；已存在时返回 ErrExists。
func (s *Store) CreateTopic(ctx context.Context, name, displayName, description string, now int64) error {
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO topics (name, display_name, description, retention_mode, retention_seconds, created_at, updated_at)
		VALUES (?, ?, ?, 'inherit', 0, ?, ?)
		ON CONFLICT(name) DO NOTHING`,
		name, displayName, description, now, now)
	if err != nil {
		return fmt.Errorf("创建主题失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取创建结果失败: %w", err)
	}
	if affected == 0 {
		return ErrExists
	}
	return nil
}

// DeleteTopic 删除主题及其消息、投影、附件记录与投递记录；返回待删除的附件文件键。
func (s *Store) DeleteTopic(ctx context.Context, name string) ([]string, int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var topicID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM topics WHERE name = ?`, name).Scan(&topicID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, fmt.Errorf("查询主题失败: %w", err)
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT storage_key FROM attachments
		WHERE message_id IN (SELECT id FROM messages WHERE topic_id = ?)`, topicID)
	if err != nil {
		return nil, 0, fmt.Errorf("查询主题附件失败: %w", err)
	}
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return nil, 0, fmt.Errorf("读取主题附件失败: %w", err)
		}
		keys = append(keys, key)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM deliveries WHERE message_id IN (SELECT id FROM messages WHERE topic_id = ?)`, topicID); err != nil {
		return nil, 0, fmt.Errorf("删除主题投递记录失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM attachments WHERE message_id IN (SELECT id FROM messages WHERE topic_id = ?)`, topicID); err != nil {
		return nil, 0, fmt.Errorf("删除主题附件记录失败: %w", err)
	}
	deleted, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE topic_id = ?`, topicID)
	if err != nil {
		return nil, 0, fmt.Errorf("删除主题消息失败: %w", err)
	}
	count, err := deleted.RowsAffected()
	if err != nil {
		return nil, 0, fmt.Errorf("读取删除消息计数失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM message_state WHERE topic_id = ?`, topicID); err != nil {
		return nil, 0, fmt.Errorf("删除主题投影失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM topics WHERE id = ?`, topicID); err != nil {
		return nil, 0, fmt.Errorf("删除主题失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, fmt.Errorf("提交删除主题事务失败: %w", err)
	}
	return keys, count, nil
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
	m.kind, COALESCE(m.correlation_id, ''),
	ms.read_at, ms.pinned, ms.archived_at IS NOT NULL, m.origin_token_id, COALESCE(tk.name, ''), t.name`

const messageJoins = `
	FROM messages m
	JOIN message_state ms ON ms.current_message_id = m.id
	JOIN topics t ON t.id = m.topic_id
	LEFT JOIN tokens tk ON tk.id = m.origin_token_id`

const messageSelect = "SELECT " + messageColumns + messageJoins

// messageFilterClauses 把过滤条件翻译成 SQL（不含游标与分页），列表与导出共用。
func messageFilterClauses(filter MessageFilter) ([]string, []any) {
	clauses := []string{"ms.deleted_at IS NULL", "m.event = ?"}
	args := []any{model.EventMessage}
	if filter.Status == "archived" {
		clauses = append(clauses, "ms.archived_at IS NOT NULL")
	} else {
		// 归档消息默认不出现在列表与未读统计里。
		clauses = append(clauses, "ms.archived_at IS NULL")
	}
	if filter.Topic != "" {
		clauses = append(clauses, "t.name = ?")
		args = append(args, filter.Topic)
	}
	if filter.Topics != nil {
		if len(filter.Topics) == 0 {
			// 显式的空集合表示调用者看不到任何主题，直接短路成空结果。
			clauses = append(clauses, "0")
		} else {
			placeholders := make([]string, len(filter.Topics))
			for index, topic := range filter.Topics {
				placeholders[index] = "?"
				args = append(args, topic)
			}
			clauses = append(clauses, "t.name IN ("+strings.Join(placeholders, ", ")+")")
		}
	}
	if filter.Query != "" {
		if len([]rune(filter.Query)) >= 3 {
			// trigram 索引做子串匹配；引号包裹避免把用户输入当成 FTS 语法。
			clauses = append(clauses, "m.id IN (SELECT message_id FROM message_fts WHERE message_fts MATCH ?)")
			args = append(args, `"`+strings.ReplaceAll(filter.Query, `"`, `""`)+`"`)
		} else {
			clauses = append(clauses, `(m.title LIKE ? ESCAPE '\' OR m.body LIKE ? ESCAPE '\')`)
			pattern := "%" + escapeLike(filter.Query) + "%"
			args = append(args, pattern, pattern)
		}
	}
	if filter.Priority != nil {
		clauses = append(clauses, "m.priority = ?")
		args = append(args, *filter.Priority)
	}
	if filter.Tag != "" {
		clauses = append(clauses, "EXISTS (SELECT 1 FROM json_each(m.tags_json) WHERE value = ?)")
		args = append(args, filter.Tag)
	}
	if filter.Kind != "" {
		clauses = append(clauses, "m.kind = ?")
		args = append(args, filter.Kind)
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
	return clauses, args
}

// encodeMessageCursor 把 (time, seq) 编码成单个 int64：高 32 位为秒级时间，低 32 位为自增序号。
// 秒级时间在 2038 年前不超过 2^31，左移 32 位后仍落在 int64 正数范围内。
// 采用复合键是为了让「全部主题」按消息时间全局倒序，同时在同一秒内用 seq 稳定排序。
func encodeMessageCursor(msgTime, seq int64) int64 {
	return (msgTime << 32) | (seq & 0xFFFFFFFF)
}

func decodeMessageCursor(cursor int64) (msgTime, seq int64) {
	return int64(uint64(cursor) >> 32), cursor & 0xFFFFFFFF
}

// QueryMessages 按条件查询当前消息投影，按消息时间全局倒序、同秒内按 seq 倒序游标分页。
func (s *Store) QueryMessages(ctx context.Context, filter MessageFilter) (*MessagePage, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	clauses, args := messageFilterClauses(filter)
	if filter.Cursor > 0 {
		cursorTime, cursorSeq := decodeMessageCursor(filter.Cursor)
		clauses = append(clauses, "(m.time < ? OR (m.time = ? AND m.seq < ?))")
		args = append(args, cursorTime, cursorTime, cursorSeq)
	}
	query := messageSelect + "\n\tWHERE " + strings.Join(clauses, " AND ") + `
	ORDER BY m.time DESC, m.seq DESC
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
		last := page.Items[limit-1]
		page.NextCursor = encodeMessageCursor(last.Message.Time, last.Seq)
	}
	return page, nil
}

// ExportMessages 按过滤条件导出消息（无游标），最多 maxRows 条。
func (s *Store) ExportMessages(ctx context.Context, filter MessageFilter, maxRows int) ([]MessageListItem, error) {
	if maxRows <= 0 {
		maxRows = 100000
	}
	clauses, args := messageFilterClauses(filter)
	query := messageSelect + "\n\tWHERE " + strings.Join(clauses, " AND ") + `
	ORDER BY m.time DESC, m.seq DESC
	LIMIT ?`
	args = append(args, maxRows)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("导出消息失败: %w", err)
	}
	defer rows.Close()
	items := make([]MessageListItem, 0, 256)
	for rows.Next() {
		item, err := scanMessageItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *item)
	}
	return items, rows.Err()
}

// HubMessages 返回某主题 seq > after 的消息（机器消费面），按 seq 升序。
// 归档与已读属于人看的收件箱语义，中枢读取忽略它们。
// HubMessages 返回 seq > after 且消息时间 >= sinceTime（>0 时生效）的消息，
// 按序号升序，用于消费端拉取、按时间窗口补拉与翻页。
func (s *Store) HubMessages(ctx context.Context, topic string, after, sinceTime int64, kind string, limit int) ([]MessageListItem, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	clauses := []string{"t.name = ?", "ms.deleted_at IS NULL", "m.event = ?", "m.seq > ?"}
	args := []any{topic, model.EventMessage, after}
	if sinceTime > 0 {
		clauses = append(clauses, "m.time >= ?")
		args = append(args, sinceTime)
	}
	if kind != "" {
		clauses = append(clauses, "m.kind = ?")
		args = append(args, kind)
	}
	query := messageSelect + "\n\tWHERE " + strings.Join(clauses, " AND ") + `
	ORDER BY m.seq ASC
	LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("查询中枢消息失败: %w", err)
	}
	defer rows.Close()
	items := make([]MessageListItem, 0, limit)
	for rows.Next() {
		item, err := scanMessageItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *item)
	}
	return items, rows.Err()
}

// LatestSeq 返回主题当前最大消息序号；没有消息时为 0。
func (s *Store) LatestSeq(ctx context.Context, topic string) (int64, error) {
	var seq int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(MAX(m.seq), 0)
		FROM messages m JOIN topics t ON t.id = m.topic_id
		WHERE t.name = ? AND m.event = ?`, topic, model.EventMessage).Scan(&seq)
	if err != nil {
		return 0, fmt.Errorf("查询最新序号失败: %w", err)
	}
	return seq, nil
}

// PublishActivity 返回 since 之后每个主题的发布条数（含事件与状态）。
func (s *Store) PublishActivity(ctx context.Context, since int64) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.name, COUNT(*)
		FROM messages m JOIN topics t ON t.id = m.topic_id
		WHERE m.event = ? AND m.time >= ?
		GROUP BY t.name`, model.EventMessage, since)
	if err != nil {
		return nil, fmt.Errorf("统计发布活动失败: %w", err)
	}
	defer rows.Close()
	activity := make(map[string]int64)
	for rows.Next() {
		var name string
		var count int64
		if err := rows.Scan(&name, &count); err != nil {
			return nil, err
		}
		activity[name] = count
	}
	return activity, rows.Err()
}

// TokenActivity 返回每个来源令牌的发布条数与最近发布时间。
func (s *Store) TokenActivity(ctx context.Context) (map[int64]TokenPublishActivity, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT origin_token_id, COUNT(*), MAX(time)
		FROM messages
		WHERE event = ? AND origin_token_id IS NOT NULL
		GROUP BY origin_token_id`, model.EventMessage)
	if err != nil {
		return nil, fmt.Errorf("统计令牌活动失败: %w", err)
	}
	defer rows.Close()
	activity := make(map[int64]TokenPublishActivity)
	for rows.Next() {
		var id int64
		var item TokenPublishActivity
		if err := rows.Scan(&id, &item.Count, &item.LastAt); err != nil {
			return nil, err
		}
		activity[id] = item
	}
	return activity, rows.Err()
}

// TokenPublishActivity 是某个令牌的发布统计。
type TokenPublishActivity struct {
	Count  int64
	LastAt int64
}

// HubStates 返回主题下每个状态槽位的最新值（按槽位名稳定排序）。
func (s *Store) HubStates(ctx context.Context, topic string, limit int) ([]MessageListItem, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	query := messageSelect + `
	WHERE t.name = ? AND ms.deleted_at IS NULL AND m.event = ? AND m.kind = ?
	ORDER BY m.sequence_id ASC
	LIMIT ?`
	rows, err := s.db.QueryContext(ctx, query, topic, model.EventMessage, model.KindState, limit)
	if err != nil {
		return nil, fmt.Errorf("查询状态快照失败: %w", err)
	}
	defer rows.Close()
	items := make([]MessageListItem, 0, 16)
	for rows.Next() {
		item, err := scanMessageItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *item)
	}
	return items, rows.Err()
}

// MessageSeqByID 返回消息的内部序号，用于 SSE 断线续传。
func (s *Store) MessageSeqByID(ctx context.Context, id string) (int64, error) {
	var seq int64
	err := s.db.QueryRowContext(ctx, `SELECT seq FROM messages WHERE id = ?`, id).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("查询消息序号失败: %w", err)
	}
	return seq, nil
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
		bridgePath nullJSON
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
	if bridgePath.Valid && len(bridgePath.Raw) > 0 {
		if err := json.Unmarshal(bridgePath.Raw, &detail.BridgePath); err != nil {
			return nil, fmt.Errorf("解析桥接路径失败: %w", err)
		}
	}
	detail.EffectiveRetention = model.ResolveRetention(detail.RetentionMode, detail.RetentionSeconds, global)
	return &detail, nil
}

// MessageTarget 把当前消息 ID 解析为主题与 sequence，用于状态变更。
// 已删除的消息仍能解析，删除接口据此实现幂等；其余操作由服务层返回 ErrNotFound。
func (s *Store) MessageTarget(ctx context.Context, id string) (string, string, error) {
	var topic, sequenceID string
	err := s.db.QueryRowContext(ctx, `
		SELECT t.name, ms.sequence_id
		FROM message_state ms
		JOIN topics t ON t.id = ms.topic_id
		WHERE ms.current_message_id = ?`, id).Scan(&topic, &sequenceID)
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
		item        MessageListItem
		expiresAt   sql.NullInt64
		tags        []byte
		click       sql.NullString
		icon        sql.NullString
		actions     []byte
		content     sql.NullString
		attachment  nullJSON
		readAt      sql.NullInt64
		pinned      int
		archived    int
		kind        string
		correlation string
		originID    sql.NullInt64
		origin      string
	)
	dest := []any{
		&item.Seq, &item.Message.ID, &item.Message.SequenceID, &item.Message.Event,
		&item.Message.Time, &expiresAt, &item.Message.Title, &item.Message.Message,
		&item.Message.Priority, &tags, &click, &icon, &actions, &content, &attachment,
		&kind, &correlation,
		&readAt, &pinned, &archived, &originID, &origin, &item.Message.Topic,
	}
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	if expiresAt.Valid {
		item.Message.Expires = expiresAt.Int64
	}
	if err := json.Unmarshal(tags, &item.Message.Tags); err != nil {
		return nil, fmt.Errorf("解析消息标签失败: %w", err)
	}
	if err := json.Unmarshal(actions, &item.Message.Actions); err != nil {
		return nil, fmt.Errorf("解析消息动作失败: %w", err)
	}
	item.Message.Click = click.String
	item.Message.Icon = icon.String
	item.Message.ContentType = content.String
	item.Message.Kind = kind
	item.Message.CorrelationID = correlation
	if attachment.Valid && len(attachment.Raw) > 0 {
		var value model.Attachment
		if err := json.Unmarshal(attachment.Raw, &value); err != nil {
			return nil, fmt.Errorf("解析消息附件失败: %w", err)
		}
		item.Message.Attachment = &value
	}
	item.Archived = archived == 1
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
