package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// AttachmentRecord 是本地附件的持久化元数据。
type AttachmentRecord struct {
	MessageID  string
	StorageKey string
	Name       string
	MIMEType   string
	Size       int64
	SHA256     string
	CreatedAt  int64
	// Topic 仅用于下载鉴权，查询 AttachmentByKey 时填充。
	Topic string
}

// MessageRecord 是一次待提交的消息事件，包含当前投影所需的全部字段。
type MessageRecord struct {
	ID          string
	Topic       string
	SequenceID  string
	Event       string
	Time        int64
	ExpiresAt   *int64
	Title       string
	Body        string
	Priority    int
	Tags        []string
	Click       string
	Icon        string
	Actions     []*model.Action
	ContentType string
	Attachment  *model.Attachment
	// AttachmentText 是文本附件的正文，仅用于全文检索，不对外返回。
	AttachmentText string
	File           *AttachmentRecord
	OriginTokenID  int64
	BridgeDepth    int
	BridgePath     []int64
	RootMessageID  string
	Kind           string
	CorrelationID  string
	IdempotencyKey string
	// ExpirePreviousAt 用于 state：把被覆盖的上一版设为该到期时间，保持历史可回收。
	ExpirePreviousAt *int64
	// ReadAt 仅用于历史导入：非空时把该消息标记为已读。
	ReadAt *int64
}

// CurrentMessage 是某个逻辑消息的当前投影及单用户状态。
type CurrentMessage struct {
	Message model.Message
	ReadAt  *int64
	Pinned  bool
}

// DuplicateMessageError 表示幂等键已存在；ID 是已落库的消息。
type DuplicateMessageError struct {
	ID string
}

func (e *DuplicateMessageError) Error() string { return "duplicate message" }

// PublishMessage 在单个事务中自动创建主题、写入消息事件并更新当前投影。
func (s *Store) PublishMessage(ctx context.Context, record MessageRecord) (err error) {
	tags, err := json.Marshal(nonNilTags(record.Tags))
	if err != nil {
		return fmt.Errorf("序列化标签失败: %w", err)
	}
	actions, err := json.Marshal(nonNilActions(record.Actions))
	if err != nil {
		return fmt.Errorf("序列化动作失败: %w", err)
	}
	var attachment any
	if record.Attachment != nil {
		encoded, err := json.Marshal(record.Attachment)
		if err != nil {
			return fmt.Errorf("序列化附件失败: %w", err)
		}
		attachment = string(encoded)
	}
	kind := record.Kind
	if kind == "" {
		kind = model.KindEvent
	}
	var bridgePath any
	if len(record.BridgePath) > 0 {
		encoded, err := json.Marshal(record.BridgePath)
		if err != nil {
			return fmt.Errorf("序列化桥接路径失败: %w", err)
		}
		bridgePath = string(encoded)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	topicID, err := ensureTopicTx(ctx, tx, record.Topic, record.Time)
	if err != nil {
		return err
	}
	if record.IdempotencyKey != "" {
		var existing string
		lookupErr := tx.QueryRowContext(ctx,
			`SELECT id FROM messages WHERE topic_id = ? AND idempotency_key = ?`,
			topicID, record.IdempotencyKey).Scan(&existing)
		if lookupErr == nil {
			return &DuplicateMessageError{ID: existing}
		}
		if !errors.Is(lookupErr, sql.ErrNoRows) {
			return fmt.Errorf("查询幂等键失败: %w", lookupErr)
		}
	}
	if record.Kind == model.KindState && record.ExpirePreviousAt != nil {
		if _, err := tx.ExecContext(ctx, `
			UPDATE messages SET expires_at = ?
			WHERE id = (SELECT current_message_id FROM message_state WHERE topic_id = ? AND sequence_id = ?)
			  AND expires_at IS NULL`, *record.ExpirePreviousAt, topicID, record.SequenceID); err != nil {
			return fmt.Errorf("更新状态历史到期时间失败: %w", err)
		}
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO messages (
			id, topic_id, sequence_id, event, time, expires_at, title, body, priority,
			tags_json, click, icon, actions_json, content_type, attachment_json, attachment_text,
			kind, correlation_id, idempotency_key,
			cacheable, origin_token_id, bridge_depth, bridge_path_json, root_message_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?)`,
		record.ID, topicID, record.SequenceID, record.Event, record.Time, record.ExpiresAt,
		record.Title, record.Body, record.Priority, string(tags), nullableString(record.Click),
		nullableString(record.Icon), string(actions), nullableString(record.ContentType),
		attachment, nullableString(record.AttachmentText),
		kind, nullableString(record.CorrelationID), nullableString(record.IdempotencyKey),
		nullableTokenID(record.OriginTokenID), record.BridgeDepth, bridgePath,
		nullableString(record.RootMessageID), record.Time)
	if err != nil {
		return fmt.Errorf("写入消息失败: %w", err)
	}
	if record.File != nil {
		file := record.File
		messageID := file.MessageID
		if messageID == "" {
			messageID = record.ID
		}
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO attachments (message_id, storage_key, name, mime_type, size, sha256, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			messageID, file.StorageKey, file.Name, file.MIMEType, file.Size, file.SHA256, file.CreatedAt); err != nil {
			return fmt.Errorf("写入附件元数据失败: %w", err)
		}
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO message_state (topic_id, sequence_id, current_message_id, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(topic_id, sequence_id) DO UPDATE SET
			current_message_id = excluded.current_message_id,
			-- 已删除的消息保持删除：用户删掉的通知不应被同 sequence 的重发复活。
			updated_at = excluded.updated_at`,
		topicID, record.SequenceID, record.ID, record.Time)
	if err != nil {
		return fmt.Errorf("更新消息投影失败: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE topics SET last_message_at = ?, updated_at = ? WHERE id = ?`,
		record.Time, record.Time, topicID); err != nil {
		return fmt.Errorf("更新主题时间失败: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("提交消息事务失败: %w", err)
	}
	return nil
}

// CurrentMessages 返回指定主题当前的未删除消息，按时间与自增序号倒序。
func (s *Store) CurrentMessages(ctx context.Context, topic string, limit int) ([]CurrentMessage, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.id, m.sequence_id, m.event, m.time, m.expires_at, m.title, m.body, m.priority,
		       m.tags_json, m.click, m.icon, m.actions_json, m.content_type, m.attachment_json,
		       m.kind, COALESCE(m.correlation_id, ''),
		       ms.read_at, ms.pinned
		FROM message_state ms
		JOIN messages m ON m.id = ms.current_message_id
		JOIN topics t ON t.id = ms.topic_id
		WHERE t.name = ? AND ms.deleted_at IS NULL
		ORDER BY m.time DESC, m.seq DESC
		LIMIT ?`, topic, limit)
	if err != nil {
		return nil, fmt.Errorf("查询主题消息失败: %w", err)
	}
	defer rows.Close()
	var result []CurrentMessage
	for rows.Next() {
		current, err := scanCurrentMessage(rows, topic)
		if err != nil {
			return nil, err
		}
		result = append(result, *current)
	}
	return result, rows.Err()
}

// CurrentMessageBySequence 返回指定主题与 sequence 的当前投影，用于测试与后续管理查询。
func (s *Store) CurrentMessageBySequence(ctx context.Context, topic, sequenceID string) (*CurrentMessage, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT m.id, m.sequence_id, m.event, m.time, m.expires_at, m.title, m.body, m.priority,
		       m.tags_json, m.click, m.icon, m.actions_json, m.content_type, m.attachment_json,
		       m.kind, COALESCE(m.correlation_id, ''),
		       ms.read_at, ms.pinned
		FROM message_state ms
		JOIN messages m ON m.id = ms.current_message_id
		JOIN topics t ON t.id = ms.topic_id
		WHERE t.name = ? AND ms.sequence_id = ? AND ms.deleted_at IS NULL`, topic, sequenceID)
	current, err := scanCurrentMessage(row, topic)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return current, nil
}

// AttachmentByKey 返回可下载的附件元数据及所属主题。
func (s *Store) AttachmentByKey(ctx context.Context, storageKey string) (*AttachmentRecord, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT a.message_id, a.storage_key, a.name, a.mime_type, a.size, a.sha256, a.created_at, t.name
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		JOIN topics t ON t.id = m.topic_id
		WHERE a.storage_key = ? AND a.deleted_at IS NULL`, storageKey)
	var record AttachmentRecord
	err := row.Scan(&record.MessageID, &record.StorageKey, &record.Name, &record.MIMEType,
		&record.Size, &record.SHA256, &record.CreatedAt, &record.Topic)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询附件失败: %w", err)
	}
	return &record, nil
}

func scanCurrentMessage(row rowScanner, topic string) (*CurrentMessage, error) {
	var (
		current     CurrentMessage
		expiresAt   sql.NullInt64
		tags        string
		click       sql.NullString
		icon        sql.NullString
		actions     string
		content     sql.NullString
		attachment  sql.NullString
		readAt      sql.NullInt64
		pinned      int
		kind        string
		correlation string
	)
	if err := row.Scan(
		&current.Message.ID, &current.Message.SequenceID, &current.Message.Event,
		&current.Message.Time, &expiresAt, &current.Message.Title, &current.Message.Message,
		&current.Message.Priority, &tags, &click, &icon, &actions, &content, &attachment,
		&kind, &correlation, &readAt, &pinned,
	); err != nil {
		return nil, err
	}
	current.Message.Topic = topic
	if expiresAt.Valid {
		current.Message.Expires = expiresAt.Int64
	}
	if err := json.Unmarshal([]byte(tags), &current.Message.Tags); err != nil {
		return nil, fmt.Errorf("解析消息标签失败: %w", err)
	}
	if err := json.Unmarshal([]byte(actions), &current.Message.Actions); err != nil {
		return nil, fmt.Errorf("解析消息动作失败: %w", err)
	}
	current.Message.Click = click.String
	current.Message.Icon = icon.String
	current.Message.ContentType = content.String
	current.Message.Kind = kind
	current.Message.CorrelationID = correlation
	if attachment.Valid && attachment.String != "" {
		var value model.Attachment
		if err := json.Unmarshal([]byte(attachment.String), &value); err != nil {
			return nil, fmt.Errorf("解析消息附件失败: %w", err)
		}
		current.Message.Attachment = &value
	}
	if readAt.Valid {
		current.ReadAt = &readAt.Int64
	}
	current.Pinned = pinned == 1
	return &current, nil
}

func ensureTopicTx(ctx context.Context, tx *sql.Tx, name string, now int64) (int64, error) {
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO topics (name, created_at, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(name) DO NOTHING`, name, now, now); err != nil {
		return 0, fmt.Errorf("创建主题失败: %w", err)
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM topics WHERE name = ?`, name).Scan(&id); err != nil {
		return 0, fmt.Errorf("查询主题失败: %w", err)
	}
	return id, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableTokenID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func nonNilTags(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

func nonNilActions(actions []*model.Action) []*model.Action {
	if actions == nil {
		return []*model.Action{}
	}
	return actions
}
