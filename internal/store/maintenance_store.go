package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// settingCleanupLastRun 是最近一次清理统计在 settings 表中的键。
const settingCleanupLastRun = "cleanup_last_run"

// CleanupStats 是一次清理的可观测结果。
type CleanupStats struct {
	At            int64 `json:"at"`
	Projections   int64 `json:"projections"`
	ControlEvents int64 `json:"control_events"`
	Attachments   int64 `json:"attachments"`
}

// RecordCleanup 覆盖写入最近一次清理统计。
func (s *Store) RecordCleanup(ctx context.Context, stats CleanupStats) error {
	encoded, err := json.Marshal(stats)
	if err != nil {
		return fmt.Errorf("序列化清理统计失败: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO settings (key, value_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at`,
		settingCleanupLastRun, string(encoded), stats.At)
	if err != nil {
		return fmt.Errorf("写入清理统计失败: %w", err)
	}
	return nil
}

// LastCleanup 返回最近一次清理统计；尚未执行过清理时返回 nil。
func (s *Store) LastCleanup(ctx context.Context) (*CleanupStats, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key = ?`, settingCleanupLastRun).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("查询清理统计失败: %w", err)
	}
	var stats CleanupStats
	if err := json.Unmarshal([]byte(raw), &stats); err != nil {
		return nil, fmt.Errorf("解析清理统计失败: %w", err)
	}
	return &stats, nil
}

// AttachmentUsage 返回当前有效附件的数量与总字节数。
func (s *Store) AttachmentUsage(ctx context.Context) (int64, int64, error) {
	var count, bytes int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(size), 0) FROM attachments WHERE deleted_at IS NULL`).
		Scan(&count, &bytes)
	if err != nil {
		return 0, 0, fmt.Errorf("统计附件占用失败: %w", err)
	}
	return count, bytes, nil
}
