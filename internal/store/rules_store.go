package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Rule 是转发规则的持久化表示；敏感请求头与签名密钥只保存加密结果，不参与读取。
type Rule struct {
	ID               int64
	Name             string
	Enabled          bool
	SourcePattern    string
	MinPriority      int
	RequiredTags     []string
	ActionType       string
	TargetTopic      string
	WebhookURL       string
	Method           string
	HasHeaders       bool
	HasSigningSecret bool
	CreatedAt        int64
	UpdatedAt        int64
}

// RuleInput 是创建或更新规则的字段集合。
type RuleInput struct {
	Name          string
	Enabled       bool
	SourcePattern string
	MinPriority   int
	RequiredTags  []string
	ActionType    string
	TargetTopic   string
	WebhookURL    string
	Method        string
	// HeadersEnc 是已加密的请求头 JSON；nil 表示更新时保持不变，空串表示清除。
	HeadersEnc *string
	// SigningSecretEnc 是已加密的 HMAC 签名密钥；nil 表示更新时保持不变，空串表示清除。
	SigningSecretEnc *string
}

const ruleSelectColumns = `
		id, name, enabled, source_pattern, min_priority, required_tags_json,
		action_type, COALESCE(target_topic, ''), COALESCE(webhook_url, ''), COALESCE(method, ''),
		headers_enc IS NOT NULL AND headers_enc <> '',
		signing_secret_enc IS NOT NULL AND signing_secret_enc <> '',
		created_at, updated_at`

// ListRules 返回全部转发规则，按 ID 升序。
func (s *Store) ListRules(ctx context.Context) ([]Rule, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT`+ruleSelectColumns+`
		FROM rules ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("查询规则列表失败: %w", err)
	}
	defer rows.Close()
	var rules []Rule
	for rows.Next() {
		rule, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, *rule)
	}
	return rules, rows.Err()
}

// GetRule 返回单条规则；不存在时返回 ErrNotFound。
func (s *Store) GetRule(ctx context.Context, id int64) (*Rule, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT`+ruleSelectColumns+`
		FROM rules WHERE id = ?`, id)
	rule, err := scanRule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return rule, nil
}

// CreateRule 写入一条规则并返回自增 ID。
func (s *Store) CreateRule(ctx context.Context, input RuleInput, now int64) (int64, error) {
	tags, err := json.Marshal(nonNilTags(input.RequiredTags))
	if err != nil {
		return 0, fmt.Errorf("序列化规则标签失败: %w", err)
	}
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO rules (name, enabled, source_pattern, min_priority, required_tags_json,
		                   action_type, target_topic, webhook_url, method, headers_enc,
		                   signing_secret_enc, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		input.Name, boolInt(input.Enabled), input.SourcePattern, input.MinPriority, string(tags),
		input.ActionType, nullableString(input.TargetTopic), nullableString(input.WebhookURL),
		nullableString(input.Method), headersValue(input.HeadersEnc), headersValue(input.SigningSecretEnc),
		now, now)
	if err != nil {
		return 0, fmt.Errorf("写入规则失败: %w", err)
	}
	return result.LastInsertId()
}

// UpdateRule 更新规则字段；规则不存在时返回 ErrNotFound。
func (s *Store) UpdateRule(ctx context.Context, id int64, input RuleInput, now int64) error {
	tags, err := json.Marshal(nonNilTags(input.RequiredTags))
	if err != nil {
		return fmt.Errorf("序列化规则标签失败: %w", err)
	}
	keepHeaders := input.HeadersEnc == nil
	keepSigningSecret := input.SigningSecretEnc == nil
	result, err := s.db.ExecContext(ctx, `
		UPDATE rules SET name = ?, enabled = ?, source_pattern = ?, min_priority = ?,
		       required_tags_json = ?, action_type = ?, target_topic = ?, webhook_url = ?, method = ?,
		       headers_enc = CASE WHEN ? THEN headers_enc ELSE ? END,
		       signing_secret_enc = CASE WHEN ? THEN signing_secret_enc ELSE ? END,
		       updated_at = ?
		WHERE id = ?`,
		input.Name, boolInt(input.Enabled), input.SourcePattern, input.MinPriority, string(tags),
		input.ActionType, nullableString(input.TargetTopic), nullableString(input.WebhookURL),
		nullableString(input.Method), boolInt(keepHeaders), headersValue(input.HeadersEnc),
		boolInt(keepSigningSecret), headersValue(input.SigningSecretEnc), now, id)
	if err != nil {
		return fmt.Errorf("更新规则失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取规则更新结果失败: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteRule 删除规则；规则不存在时返回 ErrNotFound。
func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM rules WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("删除规则失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取规则删除结果失败: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// RuleHeadersEnc 返回规则的加密请求头；未配置时返回空串。
func (s *Store) RuleHeadersEnc(ctx context.Context, id int64) (string, error) {
	return ruleEncryptedField(ctx, s.db, "headers_enc", id, "查询规则请求头失败")
}

// RuleHeadersEncMany 批量返回规则的加密请求头，避免列表页逐条查询。
func (s *Store) RuleHeadersEncMany(ctx context.Context, ids []int64) (map[int64]string, error) {
	result := make(map[int64]string, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for index, id := range ids {
		args[index] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(headers_enc, '') FROM rules WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("批量查询规则请求头失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var encoded string
		if err := rows.Scan(&id, &encoded); err != nil {
			return nil, fmt.Errorf("读取规则请求头失败: %w", err)
		}
		if encoded != "" {
			result[id] = encoded
		}
	}
	return result, rows.Err()
}

// RuleSigningSecretEnc 返回规则的加密签名密钥；未配置时返回空串。
func (s *Store) RuleSigningSecretEnc(ctx context.Context, id int64) (string, error) {
	return ruleEncryptedField(ctx, s.db, "signing_secret_enc", id, "查询规则签名密钥失败")
}

func ruleEncryptedField(ctx context.Context, db *sql.DB, column string, id int64, errPrefix string) (string, error) {
	var encoded sql.NullString
	err := db.QueryRowContext(ctx, `SELECT `+column+` FROM rules WHERE id = ?`, id).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", errPrefix, err)
	}
	if !encoded.Valid {
		return "", nil
	}
	return encoded.String, nil
}

func headersValue(headersEnc *string) any {
	if headersEnc == nil || *headersEnc == "" {
		return nil
	}
	return *headersEnc
}

func scanRule(row rowScanner) (*Rule, error) {
	var (
		rule       Rule
		tags       string
		enabled    int
		headers    bool
		signingKey bool
	)
	if err := row.Scan(&rule.ID, &rule.Name, &enabled, &rule.SourcePattern, &rule.MinPriority, &tags,
		&rule.ActionType, &rule.TargetTopic, &rule.WebhookURL, &rule.Method, &headers,
		&signingKey, &rule.CreatedAt, &rule.UpdatedAt); err != nil {
		return nil, err
	}
	rule.Enabled = enabled == 1
	rule.HasHeaders = headers
	rule.HasSigningSecret = signingKey
	if err := json.Unmarshal([]byte(tags), &rule.RequiredTags); err != nil {
		return nil, fmt.Errorf("解析规则标签失败: %w", err)
	}
	return &rule, nil
}
