package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// StoredMessage 是订阅回放用的当前投影消息及其内部自增序号。
type StoredMessage struct {
	Message model.Message
	Seq     int64
}

const subscriptionColumns = `
	m.seq, m.id, m.sequence_id, m.event, m.time, m.expires_at, m.title, m.body, m.priority,
	m.tags_json, m.click, m.icon, m.actions_json, m.content_type, m.attachment_json`

// SubscriptionMessages 返回主题中晚于 (sinceTime, sinceSeq) 的事件，按时间与序号升序。
// 普通消息只返回当前投影且未删除的版本；控制事件按事件日志返回，便于客户端同步已读/删除状态。
func (s *Store) SubscriptionMessages(ctx context.Context, topic string, sinceTime, sinceSeq int64, limit int) ([]StoredMessage, error) {
	if limit <= 0 {
		limit = 1024
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT`+subscriptionColumns+`
		FROM messages m
		JOIN topics t ON t.id = m.topic_id
		LEFT JOIN message_state ms ON ms.current_message_id = m.id
		WHERE t.name = ? AND (m.time > ? OR (m.time = ? AND m.seq > ?))
		  AND (
			m.event <> 'message'
			OR (ms.current_message_id IS NOT NULL AND ms.deleted_at IS NULL)
		  )
		ORDER BY m.time ASC, m.seq ASC
		LIMIT ?`, topic, sinceTime, sinceTime, sinceSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("查询订阅消息失败: %w", err)
	}
	defer rows.Close()
	result := make([]StoredMessage, 0, 8)
	for rows.Next() {
		msg, err := scanStoredMessage(rows, topic)
		if err != nil {
			return nil, err
		}
		result = append(result, *msg)
	}
	return result, rows.Err()
}

// LatestSubscriptionMessage 返回主题最新一条当前投影消息。
func (s *Store) LatestSubscriptionMessage(ctx context.Context, topic string) (*StoredMessage, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT`+subscriptionColumns+`
		FROM message_state ms
		JOIN messages m ON m.id = ms.current_message_id
		JOIN topics t ON t.id = ms.topic_id
		WHERE t.name = ? AND ms.deleted_at IS NULL
		ORDER BY m.time DESC, m.seq DESC
		LIMIT 1`, topic)
	msg, err := scanStoredMessage(row, topic)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return msg, nil
}

// MessageSeqByID 返回主题内指定消息 ID 的内部序号与时间。
func (s *Store) MessageSeqByID(ctx context.Context, topic, id string) (int64, int64, error) {
	var seq, when int64
	err := s.db.QueryRowContext(ctx, `
		SELECT m.seq, m.time
		FROM messages m
		JOIN topics t ON t.id = m.topic_id
		WHERE t.name = ? AND m.id = ?`, topic, id).Scan(&seq, &when)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrNotFound
	}
	if err != nil {
		return 0, 0, fmt.Errorf("查询消息序号失败: %w", err)
	}
	return seq, when, nil
}

func scanStoredMessage(row rowScanner, topic string) (*StoredMessage, error) {
	var (
		stored     StoredMessage
		expiresAt  sql.NullInt64
		tags       string
		click      sql.NullString
		icon       sql.NullString
		actions    string
		content    sql.NullString
		attachment sql.NullString
	)
	if err := row.Scan(
		&stored.Seq, &stored.Message.ID, &stored.Message.SequenceID, &stored.Message.Event,
		&stored.Message.Time, &expiresAt, &stored.Message.Title, &stored.Message.Message,
		&stored.Message.Priority, &tags, &click, &icon, &actions, &content, &attachment,
	); err != nil {
		return nil, err
	}
	stored.Message.Topic = topic
	if expiresAt.Valid {
		stored.Message.Expires = expiresAt.Int64
	}
	if err := json.Unmarshal([]byte(tags), &stored.Message.Tags); err != nil {
		return nil, fmt.Errorf("解析订阅标签失败: %w", err)
	}
	if err := json.Unmarshal([]byte(actions), &stored.Message.Actions); err != nil {
		return nil, fmt.Errorf("解析订阅动作失败: %w", err)
	}
	stored.Message.Click = click.String
	stored.Message.Icon = icon.String
	stored.Message.ContentType = content.String
	if attachment.Valid && attachment.String != "" {
		var value model.Attachment
		if err := json.Unmarshal([]byte(attachment.String), &value); err != nil {
			return nil, fmt.Errorf("解析订阅附件失败: %w", err)
		}
		stored.Message.Attachment = &value
	}
	return &stored, nil
}
