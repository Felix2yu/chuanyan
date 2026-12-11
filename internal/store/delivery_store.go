package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Felix2yu/chuanyan/internal/model"
)

// Delivery 是一条规则投递记录。
type Delivery struct {
	ID             int64
	RuleID         int64
	RuleName       string
	MessageID      string
	Status         string
	Attempts       int
	MaxAttempts    int
	NextAttemptAt  *int64
	LastHTTPStatus *int64
	LastError      string
	CreatedAt      int64
	UpdatedAt      int64
	CompletedAt    *int64
}

// DeliveryFilter 是投递记录筛选条件。
type DeliveryFilter struct {
	Status string
	RuleID int64
	Limit  int
}

// ListDeliveries 返回投递记录，按创建时间倒序。
func (s *Store) ListDeliveries(ctx context.Context, filter DeliveryFilter) ([]Delivery, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	query := `
		SELECT d.id, d.rule_id, COALESCE(r.name, ''), d.message_id, d.status, d.attempts, d.max_attempts,
		       d.next_attempt_at, d.last_http_status, COALESCE(d.last_error, ''),
		       d.created_at, d.updated_at, d.completed_at
		FROM deliveries d
		LEFT JOIN rules r ON r.id = d.rule_id
		WHERE 1 = 1`
	args := make([]any, 0, 3)
	if filter.Status != "" {
		query += " AND d.status = ?"
		args = append(args, filter.Status)
	}
	if filter.RuleID > 0 {
		query += " AND d.rule_id = ?"
		args = append(args, filter.RuleID)
	}
	query += " ORDER BY d.created_at DESC, d.id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("查询投递记录失败: %w", err)
	}
	defer rows.Close()
	deliveries := make([]Delivery, 0, limit)
	for rows.Next() {
		delivery, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		deliveries = append(deliveries, *delivery)
	}
	return deliveries, rows.Err()
}

// DeliveryJob 是规则执行器需要的投递状态。
type DeliveryJob struct {
	ID          int64
	RuleID      int64
	MessageID   string
	Status      string
	Attempts    int
	MaxAttempts int
}

// DeliveryMessage 是投递时可重建的源消息及其桥接元数据。
type DeliveryMessage struct {
	Message       model.Message
	OriginTokenID int64
	OriginName    string
	BridgeDepth   int
	BridgePath    []int64
	RootMessageID string
}

// EnsureDelivery 幂等地创建投递记录；已存在时返回现有状态。
func (s *Store) EnsureDelivery(ctx context.Context, ruleID int64, messageID string, maxAttempts int, idempotencyKey string, now int64) (int64, string, bool, error) {
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO deliveries (rule_id, message_id, status, attempts, max_attempts, next_attempt_at,
		                        idempotency_key, created_at, updated_at)
		VALUES (?, ?, 'pending', 0, ?, ?, ?, ?, ?)
		ON CONFLICT(rule_id, message_id) DO NOTHING`,
		ruleID, messageID, maxAttempts, now, nullableString(idempotencyKey), now, now)
	if err != nil {
		return 0, "", false, fmt.Errorf("创建投递记录失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, "", false, fmt.Errorf("读取投递写入结果失败: %w", err)
	}
	if affected > 0 {
		id, err := result.LastInsertId()
		if err != nil {
			return 0, "", false, fmt.Errorf("读取投递 ID 失败: %w", err)
		}
		return id, "pending", true, nil
	}
	var (
		id     int64
		status string
	)
	if err := s.db.QueryRowContext(ctx, `
		SELECT id, status FROM deliveries WHERE rule_id = ? AND message_id = ?`,
		ruleID, messageID).Scan(&id, &status); err != nil {
		return 0, "", false, fmt.Errorf("查询已有投递记录失败: %w", err)
	}
	return id, status, false, nil
}

// DueDeliveries 返回到期待执行或待重试的投递，按计划时间升序。
func (s *Store) DueDeliveries(ctx context.Context, now int64, limit int) ([]DeliveryJob, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, rule_id, message_id, status, attempts, max_attempts
		FROM deliveries
		WHERE status IN ('pending', 'retry') AND (next_attempt_at IS NULL OR next_attempt_at <= ?)
		ORDER BY COALESCE(next_attempt_at, 0), id
		LIMIT ?`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("查询待投递记录失败: %w", err)
	}
	defer rows.Close()
	jobs := make([]DeliveryJob, 0, limit)
	for rows.Next() {
		var job DeliveryJob
		if err := rows.Scan(&job.ID, &job.RuleID, &job.MessageID, &job.Status, &job.Attempts, &job.MaxAttempts); err != nil {
			return nil, fmt.Errorf("解析投递记录失败: %w", err)
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

// DeliveryByID 返回单条投递的执行状态。
func (s *Store) DeliveryByID(ctx context.Context, id int64) (*DeliveryJob, error) {
	var job DeliveryJob
	err := s.db.QueryRowContext(ctx, `
		SELECT id, rule_id, message_id, status, attempts, max_attempts FROM deliveries WHERE id = ?`, id).
		Scan(&job.ID, &job.RuleID, &job.MessageID, &job.Status, &job.Attempts, &job.MaxAttempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询投递记录失败: %w", err)
	}
	return &job, nil
}

// FinishDelivery 写入一次投递尝试的结果。
func (s *Store) FinishDelivery(ctx context.Context, id int64, status string, attempts int, httpStatus *int64, lastError string, nextAttemptAt *int64, now int64) error {
	var completedAt any
	if status == "success" || status == "dead" {
		completedAt = now
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE deliveries
		SET status = ?, attempts = ?, last_http_status = ?, last_error = ?,
		    next_attempt_at = ?, completed_at = ?, updated_at = ?
		WHERE id = ?`,
		status, attempts, httpStatus, nullableString(lastError), nextAttemptAt, completedAt, now, id)
	if err != nil {
		return fmt.Errorf("更新投递状态失败: %w", err)
	}
	return nil
}

// DeliveryMessageByID 按消息 ID 读取投递所需的完整内容与桥接路径。
func (s *Store) DeliveryMessageByID(ctx context.Context, id string) (*DeliveryMessage, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT m.id, m.sequence_id, m.event, m.time, m.expires_at, m.title, m.body, m.priority,
		       m.tags_json, m.click, m.icon, m.actions_json, m.content_type, m.attachment_json,
		       COALESCE(m.origin_token_id, 0), COALESCE(tk.name, ''), t.name,
		       m.bridge_depth, m.bridge_path_json, COALESCE(m.root_message_id, '')
		FROM messages m
		JOIN topics t ON t.id = m.topic_id
		LEFT JOIN tokens tk ON tk.id = m.origin_token_id
		WHERE m.id = ?`, id)
	var (
		result     DeliveryMessage
		expiresAt  sql.NullInt64
		tags       string
		click      sql.NullString
		icon       sql.NullString
		actions    string
		content    sql.NullString
		attachment sql.NullString
		bridgePath sql.NullString
	)
	err := row.Scan(&result.Message.ID, &result.Message.SequenceID, &result.Message.Event,
		&result.Message.Time, &expiresAt, &result.Message.Title, &result.Message.Message,
		&result.Message.Priority, &tags, &click, &icon, &actions, &content, &attachment,
		&result.OriginTokenID, &result.OriginName, &result.Message.Topic,
		&result.BridgeDepth, &bridgePath, &result.RootMessageID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询投递消息失败: %w", err)
	}
	if expiresAt.Valid {
		result.Message.Expires = expiresAt.Int64
	}
	if err := json.Unmarshal([]byte(tags), &result.Message.Tags); err != nil {
		return nil, fmt.Errorf("解析消息标签失败: %w", err)
	}
	if err := json.Unmarshal([]byte(actions), &result.Message.Actions); err != nil {
		return nil, fmt.Errorf("解析消息动作失败: %w", err)
	}
	result.Message.Click = click.String
	result.Message.Icon = icon.String
	result.Message.ContentType = content.String
	if attachment.Valid && attachment.String != "" {
		var value model.Attachment
		if err := json.Unmarshal([]byte(attachment.String), &value); err != nil {
			return nil, fmt.Errorf("解析消息附件失败: %w", err)
		}
		result.Message.Attachment = &value
	}
	if bridgePath.Valid && bridgePath.String != "" {
		if err := json.Unmarshal([]byte(bridgePath.String), &result.BridgePath); err != nil {
			return nil, fmt.Errorf("解析桥接路径失败: %w", err)
		}
	}
	return &result, nil
}

// RetryDelivery 把投递记录重新标记为待执行，并给予新的尝试预算。
func (s *Store) RetryDelivery(ctx context.Context, id, now int64) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE deliveries
		SET status = 'pending', attempts = 0, last_error = NULL, last_http_status = NULL,
		    next_attempt_at = ?, updated_at = ?, completed_at = NULL
		WHERE id = ?`, now, now, id)
	if err != nil {
		return fmt.Errorf("重置投递记录失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取投递更新结果失败: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func scanDelivery(row rowScanner) (*Delivery, error) {
	var (
		delivery  Delivery
		next      sql.NullInt64
		httpCode  sql.NullInt64
		completed sql.NullInt64
	)
	if err := row.Scan(&delivery.ID, &delivery.RuleID, &delivery.RuleName, &delivery.MessageID,
		&delivery.Status, &delivery.Attempts, &delivery.MaxAttempts, &next, &httpCode,
		&delivery.LastError, &delivery.CreatedAt, &delivery.UpdatedAt, &completed); err != nil {
		return nil, err
	}
	if next.Valid {
		delivery.NextAttemptAt = &next.Int64
	}
	if httpCode.Valid {
		delivery.LastHTTPStatus = &httpCode.Int64
	}
	if completed.Valid {
		delivery.CompletedAt = &completed.Int64
	}
	return &delivery, nil
}
