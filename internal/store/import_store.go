// 历史导入专用的幂等写入：与实时投递共享表结构与投影规则，但不改写已存在的数据。
package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// ImportMessage 以幂等方式写入一条历史消息。
//
// 与 PublishMessage 的差异只有三点：同 ID 已存在时整条跳过（便于中断后续跑）、
// 到期时间由调用方决定（历史消息可传 nil 交给主题保留策略）、
// 已读状态可随消息一并写入。返回值表示本次是否真正写入。
func (s *Store) ImportMessage(ctx context.Context, record MessageRecord) (inserted bool, err error) {
	tags, err := json.Marshal(nonNilTags(record.Tags))
	if err != nil {
		return false, fmt.Errorf("序列化标签失败: %w", err)
	}
	actions, err := json.Marshal(nonNilActions(record.Actions))
	if err != nil {
		return false, fmt.Errorf("序列化动作失败: %w", err)
	}
	var attachment any
	if record.Attachment != nil {
		encoded, err := json.Marshal(record.Attachment)
		if err != nil {
			return false, fmt.Errorf("序列化附件失败: %w", err)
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
			return false, fmt.Errorf("序列化桥接路径失败: %w", err)
		}
		bridgePath = string(encoded)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	topicID, err := ensureTopicTx(ctx, tx, record.Topic, record.Time)
	if err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO messages (
			id, topic_id, sequence_id, event, time, expires_at, title, body, priority,
			tags_json, click, icon, actions_json, content_type, attachment_json, attachment_text,
			kind, correlation_id, idempotency_key,
			cacheable, origin_token_id, bridge_depth, bridge_path_json, root_message_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO NOTHING`,
		record.ID, topicID, record.SequenceID, record.Event, record.Time, record.ExpiresAt,
		record.Title, record.Body, record.Priority, string(tags), nullableString(record.Click),
		nullableString(record.Icon), string(actions), nullableString(record.ContentType),
		attachment, nullableString(record.AttachmentText),
		kind, nullableString(record.CorrelationID), nullableString(record.IdempotencyKey),
		nullableTokenID(record.OriginTokenID), record.BridgeDepth, bridgePath,
		nullableString(record.RootMessageID), record.Time)
	if err != nil {
		return false, fmt.Errorf("写入消息失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("读取写入结果失败: %w", err)
	}
	if affected == 0 {
		return false, tx.Commit()
	}
	if record.File != nil {
		file := record.File
		messageID := record.ID
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO attachments (message_id, storage_key, name, mime_type, size, sha256, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(storage_key) DO NOTHING`,
			messageID, file.StorageKey, file.Name, file.MIMEType, file.Size, file.SHA256, file.CreatedAt); err != nil {
			return false, fmt.Errorf("写入附件元数据失败: %w", err)
		}
	}
	// 历史导入按时间升序进行，因此同一 sequence 的后写覆盖前写即为正确投影；
	// updated_at 兜底比较可防止补导旧消息时把当前投影回退。
	if _, err = tx.ExecContext(ctx, `
		INSERT INTO message_state (topic_id, sequence_id, current_message_id, read_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(topic_id, sequence_id) DO UPDATE SET
			current_message_id = excluded.current_message_id,
			read_at = COALESCE(message_state.read_at, excluded.read_at),
			updated_at = excluded.updated_at
		WHERE excluded.updated_at >= message_state.updated_at`,
		topicID, record.SequenceID, record.ID, record.ReadAt, record.Time); err != nil {
		return false, fmt.Errorf("更新消息投影失败: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `
		UPDATE topics
		SET last_message_at = MAX(COALESCE(last_message_at, 0), ?),
		    updated_at = MAX(updated_at, ?)
		WHERE id = ?`, record.Time, record.Time, topicID); err != nil {
		return false, fmt.Errorf("更新主题时间失败: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return false, fmt.Errorf("提交消息事务失败: %w", err)
	}
	return true, nil
}
