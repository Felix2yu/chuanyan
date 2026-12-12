package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// settingRetentionSeconds 是全局保留秒数在 settings 表中的键。
const settingRetentionSeconds = "retention_seconds"

// GlobalRetention 返回全局保留秒数；未设置时使用 fallback。0 表示永久保留。
func (s *Store) GlobalRetention(ctx context.Context, fallback int64) (int64, error) {
	seconds, ok, err := globalRetentionTx(ctx, s.db)
	if err != nil {
		return 0, err
	}
	if !ok {
		return maxInt64(fallback, 0), nil
	}
	return seconds, nil
}

// SetGlobalRetention 写入全局保留并重算所有未钉住消息的到期时间，返回更新的消息行数。
func (s *Store) SetGlobalRetention(ctx context.Context, seconds, now int64) (int64, error) {
	if seconds < 0 {
		return 0, fmt.Errorf("全局保留秒数不能为负数")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	encoded, err := json.Marshal(seconds)
	if err != nil {
		return 0, fmt.Errorf("序列化全局保留失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO settings (key, value_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at`,
		settingRetentionSeconds, string(encoded), now); err != nil {
		return 0, fmt.Errorf("写入全局保留失败: %w", err)
	}
	topics, err := topicRetentionTx(ctx, tx)
	if err != nil {
		return 0, err
	}
	var updated int64
	for _, topic := range topics {
		effective := model.ResolveRetention(topic.mode, topic.seconds, seconds)
		count, err := updateExpiryTx(ctx, tx, topic.id, effective)
		if err != nil {
			return 0, err
		}
		updated += count
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("提交全局保留事务失败: %w", err)
	}
	return updated, nil
}

// TopicRetention 返回主题的保留模式与自定义秒数；主题不存在时返回 ErrNotFound。
func (s *Store) TopicRetention(ctx context.Context, topic string) (string, int64, error) {
	var mode string
	var seconds int64
	err := s.db.QueryRowContext(ctx, `SELECT retention_mode, retention_seconds FROM topics WHERE name = ?`, topic).
		Scan(&mode, &seconds)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrNotFound
	}
	if err != nil {
		return "", 0, fmt.Errorf("查询主题保留策略失败: %w", err)
	}
	return mode, seconds, nil
}

// EffectiveRetention 计算主题当前生效的保留秒数；主题不存在时按继承全局处理。
func (s *Store) EffectiveRetention(ctx context.Context, topic string, fallback int64) (int64, error) {
	global, err := s.GlobalRetention(ctx, fallback)
	if err != nil {
		return 0, err
	}
	mode, seconds, err := s.TopicRetention(ctx, topic)
	if errors.Is(err, ErrNotFound) {
		return model.ResolveRetention(model.RetentionInherit, 0, global), nil
	}
	if err != nil {
		return 0, err
	}
	return model.ResolveRetention(mode, seconds, global), nil
}

type topicRetention struct {
	id      int64
	mode    string
	seconds int64
}

func topicRetentionTx(ctx context.Context, tx *sql.Tx) ([]topicRetention, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, retention_mode, retention_seconds FROM topics ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("查询主题保留策略失败: %w", err)
	}
	defer rows.Close()
	var topics []topicRetention
	for rows.Next() {
		var topic topicRetention
		if err := rows.Scan(&topic.id, &topic.mode, &topic.seconds); err != nil {
			return nil, fmt.Errorf("解析主题保留策略失败: %w", err)
		}
		topics = append(topics, topic)
	}
	return topics, rows.Err()
}

// globalRetentionTx 读取全局保留；第二个返回值表示设置是否存在。
func globalRetentionTx(ctx context.Context, q queryer) (int64, bool, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key = ?`, settingRetentionSeconds).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("查询全局保留设置失败: %w", err)
	}
	var seconds int64
	if err := json.Unmarshal([]byte(raw), &seconds); err != nil {
		return 0, false, fmt.Errorf("解析全局保留设置失败: %w", err)
	}
	if seconds < 0 {
		seconds = 0
	}
	return seconds, true, nil
}

// queryer 抽象 *sql.DB 与 *sql.Tx 的共同查询能力。
type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// updateExpiryTx 按保留秒数重算主题内未钉住消息的事件到期时间。
// 只有当前投影被钉住时才跳过整条逻辑消息，避免旧修订提前消失造成回放不完整。
func updateExpiryTx(ctx context.Context, tx *sql.Tx, topicID, retention int64) (int64, error) {
	// 只更新到期时间真正会变化的行，返回值才是“实际受影响”的消息数，
	// 而不是 SQLite 的 UPDATE 触及行数。
	var (
		result sql.Result
		err    error
	)
	if retention <= 0 {
		result, err = tx.ExecContext(ctx, `
			UPDATE messages SET expires_at = NULL
			WHERE topic_id = ? AND expires_at IS NOT NULL AND NOT EXISTS (
				SELECT 1 FROM message_state ms
				WHERE ms.topic_id = messages.topic_id
				  AND ms.sequence_id = messages.sequence_id
				  AND ms.pinned = 1
			)`, topicID)
	} else {
		result, err = tx.ExecContext(ctx, `
			UPDATE messages SET expires_at = time + ?
			WHERE topic_id = ? AND (expires_at IS NULL OR expires_at <> time + ?) AND NOT EXISTS (
				SELECT 1 FROM message_state ms
				WHERE ms.topic_id = messages.topic_id
				  AND ms.sequence_id = messages.sequence_id
				  AND ms.pinned = 1
			)`, retention, topicID, retention)
	}
	if err != nil {
		return 0, fmt.Errorf("重算消息到期时间失败: %w", err)
	}
	return result.RowsAffected()
}

// updateSequenceExpiryTx 只重算一条逻辑消息（含其全部修订）的到期时间。
// 取消钉住只影响该消息；按主题整体重算会把同主题其它按旧时限早已过期的消息一起删掉。
func updateSequenceExpiryTx(ctx context.Context, tx *sql.Tx, topicID int64, sequenceID string, retention int64) (int64, error) {
	var (
		result sql.Result
		err    error
	)
	if retention <= 0 {
		result, err = tx.ExecContext(ctx, `
			UPDATE messages SET expires_at = NULL
			WHERE topic_id = ? AND sequence_id = ? AND expires_at IS NOT NULL AND NOT EXISTS (
				SELECT 1 FROM message_state ms
				WHERE ms.topic_id = messages.topic_id
				  AND ms.sequence_id = messages.sequence_id
				  AND ms.pinned = 1
			)`, topicID, sequenceID)
	} else {
		result, err = tx.ExecContext(ctx, `
			UPDATE messages SET expires_at = time + ?
			WHERE topic_id = ? AND sequence_id = ?
			  AND (expires_at IS NULL OR expires_at <> time + ?) AND NOT EXISTS (
				SELECT 1 FROM message_state ms
				WHERE ms.topic_id = messages.topic_id
				  AND ms.sequence_id = messages.sequence_id
				  AND ms.pinned = 1
			)`, retention, topicID, sequenceID, retention)
	}
	if err != nil {
		return 0, fmt.Errorf("重算消息到期时间失败: %w", err)
	}
	return result.RowsAffected()
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
