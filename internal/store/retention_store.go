package store

import (
	"context"
	"database/sql"
	"fmt"
)

// CleanupResult 汇总一次清理的计数与待删除附件文件。
type CleanupResult struct {
	Messages int64
	// Events 是本次删除的事件行数（含历史修订与控制事件）。
	Events      int64
	Attachments int64
	StorageKeys []string
	// Topics 是本次清理涉及的主题，用于清理后广播变更通知。
	Topics []string
}

// CleanupExpired 删除已到期且未钉住的当前投影、控制事件与孤立附件记录。
// 返回的存储键由调用方在事务提交后删除，确保数据库先落定再回收文件。
func (s *Store) CleanupExpired(ctx context.Context, now int64) (*CleanupResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result := &CleanupResult{}
	// 先记下受影响主题，提交后再由调用方广播；否则前端看到过期消息凭空消失。
	topicRows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT t.name
		FROM message_state ms
		JOIN topics t ON t.id = ms.topic_id
		JOIN messages m ON m.id = ms.current_message_id
		WHERE ms.pinned = 0 AND m.expires_at IS NOT NULL AND m.expires_at <= ?`, now)
	if err != nil {
		return nil, fmt.Errorf("查询到期主题失败: %w", err)
	}
	for topicRows.Next() {
		var name string
		if err := topicRows.Scan(&name); err != nil {
			topicRows.Close()
			return nil, fmt.Errorf("读取到期主题失败: %w", err)
		}
		result.Topics = append(result.Topics, name)
	}
	if err := topicRows.Err(); err != nil {
		topicRows.Close()
		return nil, fmt.Errorf("读取到期主题失败: %w", err)
	}
	topicRows.Close()

	// 1. 移除已到期的未钉住投影，使后续事件删除不再受“当前投影”保护。
	deletedStates, err := tx.ExecContext(ctx, `
		DELETE FROM message_state
		WHERE pinned = 0 AND EXISTS (
			SELECT 1 FROM messages m
			WHERE m.id = message_state.current_message_id
			  AND m.expires_at IS NOT NULL AND m.expires_at <= ?
		)`, now)
	if err != nil {
		return nil, fmt.Errorf("清理到期投影失败: %w", err)
	}
	count, err := deletedStates.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("读取清理投影计数失败: %w", err)
	}
	result.Messages = count

	// 2. 删除到期事件；钉住消息的全部事件与未到期当前投影继续保留。
	deletedEvents, err := tx.ExecContext(ctx, `
		DELETE FROM messages
		WHERE expires_at IS NOT NULL AND expires_at <= ?
		  AND NOT EXISTS (
			SELECT 1 FROM message_state ms
			WHERE ms.topic_id = messages.topic_id
			  AND ms.sequence_id = messages.sequence_id
			  AND (ms.pinned = 1 OR (ms.deleted_at IS NULL AND ms.current_message_id = messages.id))
		  )`, now)
	if err != nil {
		return nil, fmt.Errorf("清理到期事件失败: %w", err)
	}
	eventCount, err := deletedEvents.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("读取清理事件计数失败: %w", err)
	}
	result.Events = eventCount

	// 3. 回收没有事件引用的附件记录与文件，包括手动删除后已标记的记录。
	keys, err := orphanAttachmentKeysTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, attachment := range keys {
		if _, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, attachment.id); err != nil {
			return nil, fmt.Errorf("删除附件记录失败: %w", err)
		}
		result.StorageKeys = append(result.StorageKeys, attachment.key)
	}
	result.Attachments = int64(len(keys))

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交清理事务失败: %w", err)
	}
	return result, nil
}

// AllAttachmentKeys 返回全部附件存储键，供清理器识别目录中的孤儿文件。
func (s *Store) AllAttachmentKeys(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT storage_key FROM attachments`)
	if err != nil {
		return nil, fmt.Errorf("查询附件存储键失败: %w", err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("读取附件存储键失败: %w", err)
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

type orphanAttachment struct {
	id  int64
	key string
}

func orphanAttachmentKeysTx(ctx context.Context, tx *sql.Tx) ([]orphanAttachment, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT a.id, a.storage_key
		FROM attachments a
		WHERE a.deleted_at IS NOT NULL
		   OR NOT EXISTS (SELECT 1 FROM messages m WHERE m.id = a.message_id)`)
	if err != nil {
		return nil, fmt.Errorf("查询待回收附件失败: %w", err)
	}
	defer rows.Close()
	var result []orphanAttachment
	for rows.Next() {
		var item orphanAttachment
		if err := rows.Scan(&item.id, &item.key); err != nil {
			return nil, fmt.Errorf("解析待回收附件失败: %w", err)
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
