package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// ControlRecord 描述一条已提交的已读/删除控制事件。
type ControlRecord struct {
	ID         string
	Topic      string
	SequenceID string
	Event      string
	Time       int64
}

// Message 转换成线协议消息；控制事件不携带正文。
func (c ControlRecord) Message() model.Message {
	return model.Message{
		ID:         c.ID,
		SequenceID: c.SequenceID,
		Time:       c.Time,
		Event:      c.Event,
		Topic:      c.Topic,
	}
}

// StateChange 是一次状态变更的结果：控制事件与需要删除的附件存储键。
type StateChange struct {
	Control     *ControlRecord
	StorageKeys []string
}

// ReadMessage 更新单条消息的已读状态；从未读变为已读时写入 message_clear 控制事件。
func (s *Store) ReadMessage(ctx context.Context, topic, sequenceID string, read bool, now, retention int64) (*ControlRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	state, err := loadStateTx(ctx, tx, topic, sequenceID)
	if err != nil {
		return nil, err
	}
	var current sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT read_at FROM message_state WHERE topic_id = ? AND sequence_id = ?`,
		state.topicID, sequenceID).Scan(&current); err != nil {
		return nil, fmt.Errorf("查询已读状态失败: %w", err)
	}
	var control *ControlRecord
	if read {
		if !current.Valid {
			if _, err := tx.ExecContext(ctx,
				`UPDATE message_state SET read_at = ?, updated_at = ? WHERE topic_id = ? AND sequence_id = ?`,
				now, now, state.topicID, sequenceID); err != nil {
				return nil, fmt.Errorf("更新已读状态失败: %w", err)
			}
			record, err := insertControlTx(ctx, tx, state.topicID, topic, sequenceID, model.EventClear, now, retention)
			if err != nil {
				return nil, err
			}
			control = record
		}
	} else if current.Valid {
		if _, err := tx.ExecContext(ctx,
			`UPDATE message_state SET read_at = NULL, updated_at = ? WHERE topic_id = ? AND sequence_id = ?`,
			now, state.topicID, sequenceID); err != nil {
			return nil, fmt.Errorf("更新未读状态失败: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交已读事务失败: %w", err)
	}
	return control, nil
}

// MarkTopicRead 把主题内所有未删除消息标记为已读，并为每条新已读消息写入控制事件。
func (s *Store) MarkTopicRead(ctx context.Context, topic string, now, retention int64) ([]ControlRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var topicID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM topics WHERE name = ?`, topic).Scan(&topicID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询主题失败: %w", err)
	}
	controls, err := markTopicReadTx(ctx, tx, topicID, topic, now, retention)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交全部已读事务失败: %w", err)
	}
	return controls, nil
}

// MarkAllRead 在单个事务里标记所有主题的未读消息，跨主题原子。
func (s *Store) MarkAllRead(ctx context.Context, now, fallbackRetention int64) ([]ControlRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	global, ok, err := globalRetentionTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	if !ok {
		global = maxInt64(fallbackRetention, 0)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, name, retention_mode, retention_seconds FROM topics ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("查询主题失败: %w", err)
	}
	type topicInfo struct {
		id      int64
		name    string
		mode    string
		seconds int64
	}
	var topics []topicInfo
	for rows.Next() {
		var item topicInfo
		if err := rows.Scan(&item.id, &item.name, &item.mode, &item.seconds); err != nil {
			rows.Close()
			return nil, fmt.Errorf("解析主题失败: %w", err)
		}
		topics = append(topics, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var controls []ControlRecord
	for _, topic := range topics {
		retention := model.ResolveRetention(topic.mode, topic.seconds, global)
		records, err := markTopicReadTx(ctx, tx, topic.id, topic.name, now, retention)
		if err != nil {
			return nil, err
		}
		controls = append(controls, records...)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交全部已读事务失败: %w", err)
	}
	return controls, nil
}

func markTopicReadTx(ctx context.Context, tx *sql.Tx, topicID int64, topic string, now, retention int64) ([]ControlRecord, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT sequence_id FROM message_state
		WHERE topic_id = ? AND read_at IS NULL AND deleted_at IS NULL
		ORDER BY sequence_id`, topicID)
	if err != nil {
		return nil, fmt.Errorf("查询未读消息失败: %w", err)
	}
	var sequences []string
	for rows.Next() {
		var sequenceID string
		if err := rows.Scan(&sequenceID); err != nil {
			rows.Close()
			return nil, fmt.Errorf("解析未读消息失败: %w", err)
		}
		sequences = append(sequences, sequenceID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	controls := make([]ControlRecord, 0, len(sequences))
	for _, sequenceID := range sequences {
		if _, err := tx.ExecContext(ctx,
			`UPDATE message_state SET read_at = ?, updated_at = ? WHERE topic_id = ? AND sequence_id = ?`,
			now, now, topicID, sequenceID); err != nil {
			return nil, fmt.Errorf("更新已读状态失败: %w", err)
		}
		record, err := insertControlTx(ctx, tx, topicID, topic, sequenceID, model.EventClear, now, retention)
		if err != nil {
			return nil, err
		}
		controls = append(controls, *record)
	}
	return controls, nil
}

// SetArchived 设置归档状态；归档消息不出现在默认列表，也不计入未读。
func (s *Store) SetArchived(ctx context.Context, topic, sequenceID string, archived bool, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	state, err := loadStateTx(ctx, tx, topic, sequenceID)
	if err != nil {
		return err
	}
	var value any
	if archived {
		value = now
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE message_state SET archived_at = ?, updated_at = ? WHERE topic_id = ? AND sequence_id = ?`,
		value, now, state.topicID, sequenceID); err != nil {
		return fmt.Errorf("更新归档状态失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交归档事务失败: %w", err)
	}
	return nil
}

// SetPinned 设置钉住状态；取消钉住时按当前策略重新计算该消息的到期时间。
func (s *Store) SetPinned(ctx context.Context, topic, sequenceID string, pinned bool, now, globalRetention int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	state, err := loadStateTx(ctx, tx, topic, sequenceID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE message_state SET pinned = ?, updated_at = ? WHERE topic_id = ? AND sequence_id = ?`,
		boolInt(pinned), now, state.topicID, sequenceID); err != nil {
		return fmt.Errorf("更新钉住状态失败: %w", err)
	}
	if !pinned {
		var mode string
		var seconds int64
		if err := tx.QueryRowContext(ctx,
			`SELECT retention_mode, retention_seconds FROM topics WHERE id = ?`, state.topicID).
			Scan(&mode, &seconds); err != nil {
			return fmt.Errorf("查询主题保留策略失败: %w", err)
		}
		effective := model.ResolveRetention(mode, seconds, globalRetention)
		if _, err := updateSequenceExpiryTx(ctx, tx, state.topicID, sequenceID, effective); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交钉住事务失败: %w", err)
	}
	return nil
}

// DeleteMessage 软删除单条消息并回收附件。已经删除的消息视为成功（幂等），
// 仅当消息从未存在时返回 ErrNotFound。
func (s *Store) DeleteMessage(ctx context.Context, topic, sequenceID string, now, retention int64) (*StateChange, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	state, err := loadStateTx(ctx, tx, topic, sequenceID)
	if errors.Is(err, ErrNotFound) {
		var exists int
		checkErr := tx.QueryRowContext(ctx, `
			SELECT 1 FROM message_state ms
			JOIN topics t ON t.id = ms.topic_id
			WHERE t.name = ? AND ms.sequence_id = ?`, topic, sequenceID).Scan(&exists)
		if errors.Is(checkErr, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if checkErr != nil {
			return nil, fmt.Errorf("查询消息状态失败: %w", checkErr)
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	record, err := insertControlTx(ctx, tx, state.topicID, topic, sequenceID, model.EventDelete, now, retention)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE message_state SET deleted_at = ?, updated_at = ? WHERE topic_id = ? AND sequence_id = ?`,
		now, now, state.topicID, sequenceID); err != nil {
		return nil, fmt.Errorf("更新删除状态失败: %w", err)
	}
	ids, keys, err := sequenceAttachmentKeysTx(ctx, tx, state.topicID, sequenceID)
	if err != nil {
		return nil, err
	}
	if err := markAttachmentsDeletedTx(ctx, tx, ids, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交删除事务失败: %w", err)
	}
	return &StateChange{Control: record, StorageKeys: keys}, nil
}

// ClearTopic 软删除主题内全部当前消息，写入 message_delete 控制事件并回收附件。
func (s *Store) ClearTopic(ctx context.Context, topic string, now, retention int64) ([]ControlRecord, []string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var topicID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM topics WHERE name = ?`, topic).Scan(&topicID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("查询主题失败: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT sequence_id FROM message_state
		WHERE topic_id = ? AND deleted_at IS NULL
		ORDER BY sequence_id`, topicID)
	if err != nil {
		return nil, nil, fmt.Errorf("查询主题消息失败: %w", err)
	}
	var sequences []string
	for rows.Next() {
		var sequenceID string
		if err := rows.Scan(&sequenceID); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("解析主题消息失败: %w", err)
		}
		sequences = append(sequences, sequenceID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	controls := make([]ControlRecord, 0, len(sequences))
	for _, sequenceID := range sequences {
		record, err := insertControlTx(ctx, tx, topicID, topic, sequenceID, model.EventDelete, now, retention)
		if err != nil {
			return nil, nil, err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE message_state SET deleted_at = ?, updated_at = ? WHERE topic_id = ? AND sequence_id = ?`,
			now, now, topicID, sequenceID); err != nil {
			return nil, nil, fmt.Errorf("更新删除状态失败: %w", err)
		}
		controls = append(controls, *record)
	}
	ids, keys, err := topicAttachmentKeysTx(ctx, tx, topicID)
	if err != nil {
		return nil, nil, err
	}
	if err := markAttachmentsDeletedTx(ctx, tx, ids, now); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("提交清空主题事务失败: %w", err)
	}
	return controls, keys, nil
}

type stateRow struct {
	topicID   int64
	messageID string
	pinned    bool
}

// loadStateTx 读取未删除消息的投影；不存在或已删除时返回 ErrNotFound。
func loadStateTx(ctx context.Context, tx *sql.Tx, topic, sequenceID string) (*stateRow, error) {
	var state stateRow
	var pinned int
	var deletedAt sql.NullInt64
	err := tx.QueryRowContext(ctx, `
		SELECT ms.topic_id, ms.current_message_id, ms.pinned, ms.deleted_at
		FROM message_state ms
		JOIN topics t ON t.id = ms.topic_id
		WHERE t.name = ? AND ms.sequence_id = ?`, topic, sequenceID).
		Scan(&state.topicID, &state.messageID, &pinned, &deletedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询消息状态失败: %w", err)
	}
	if deletedAt.Valid {
		return nil, ErrNotFound
	}
	state.pinned = pinned == 1
	return &state, nil
}

// insertControlTx 写入一条控制事件，返回用于广播的记录。
func insertControlTx(ctx context.Context, tx *sql.Tx, topicID int64, topic, sequenceID, event string, now, retention int64) (*ControlRecord, error) {
	record := &ControlRecord{
		ID:         model.NewID(),
		Topic:      topic,
		SequenceID: sequenceID,
		Event:      event,
		Time:       now,
	}
	var expiresAt any
	if value := model.ExpiresAt(now, retention); value != nil {
		expiresAt = *value
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO messages (id, topic_id, sequence_id, event, time, expires_at, priority, created_at)
		VALUES (?, ?, ?, ?, ?, ?, 0, ?)`,
		record.ID, topicID, sequenceID, event, now, expiresAt, now); err != nil {
		return nil, fmt.Errorf("写入控制事件失败: %w", err)
	}
	return record, nil
}

func sequenceAttachmentKeysTx(ctx context.Context, tx *sql.Tx, topicID int64, sequenceID string) ([]int64, []string, error) {
	return queryAttachmentsTx(ctx, tx, `
		SELECT a.id, a.storage_key
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		WHERE m.topic_id = ? AND m.sequence_id = ? AND a.deleted_at IS NULL`,
		topicID, sequenceID)
}

func topicAttachmentKeysTx(ctx context.Context, tx *sql.Tx, topicID int64) ([]int64, []string, error) {
	return queryAttachmentsTx(ctx, tx, `
		SELECT a.id, a.storage_key
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		WHERE m.topic_id = ? AND a.deleted_at IS NULL`, topicID)
}

func queryAttachmentsTx(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]int64, []string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("查询附件失败: %w", err)
	}
	defer rows.Close()
	var ids []int64
	var keys []string
	for rows.Next() {
		var id int64
		var key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, nil, fmt.Errorf("解析附件失败: %w", err)
		}
		ids = append(ids, id)
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return ids, keys, nil
}

func markAttachmentsDeletedTx(ctx context.Context, tx *sql.Tx, ids []int64, now int64) error {
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE attachments SET deleted_at = ? WHERE id = ?`, now, id); err != nil {
			return fmt.Errorf("标记附件删除失败: %w", err)
		}
	}
	return nil
}
