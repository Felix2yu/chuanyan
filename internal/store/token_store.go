package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// ErrNotFound 表示查询的记录不存在。
var ErrNotFound = errors.New("记录不存在")

// Token 是应用或管理员令牌的持久化表示，不含原始令牌。
type Token struct {
	ID            int64
	Name          string
	Prefix        string
	TokenHash     string
	Permissions   []string
	TopicPatterns []string
	IsAdmin       bool
	CreatedAt     int64
	LastUsedAt    *int64
	RevokedAt     *int64
}

// AdminTokenExists 判断是否已经初始化过管理员令牌。
func (s *Store) AdminTokenExists(ctx context.Context) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tokens WHERE is_admin = 1`).Scan(&count); err != nil {
		return false, fmt.Errorf("查询管理员令牌失败: %w", err)
	}
	return count > 0, nil
}

// InsertToken 写入令牌并返回自增 ID。
func (s *Store) InsertToken(ctx context.Context, token Token) (int64, error) {
	permissions, err := json.Marshal(token.Permissions)
	if err != nil {
		return 0, err
	}
	patterns, err := json.Marshal(token.TopicPatterns)
	if err != nil {
		return 0, err
	}
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO tokens (name, prefix, token_hash, permissions_json, topic_patterns_json, is_admin, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		token.Name, token.Prefix, token.TokenHash, string(permissions), string(patterns), boolInt(token.IsAdmin), token.CreatedAt)
	if err != nil {
		return 0, fmt.Errorf("写入令牌失败: %w", err)
	}
	return result.LastInsertId()
}

// TokenByHash 按哈希查询未撤销的令牌。
func (s *Store) TokenByHash(ctx context.Context, hash string) (*Token, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, prefix, token_hash, permissions_json, topic_patterns_json, is_admin, created_at, last_used_at, revoked_at
		FROM tokens WHERE token_hash = ? AND revoked_at IS NULL`, hash)
	token, err := scanToken(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询令牌失败: %w", err)
	}
	return token, nil
}

// TokenName 返回令牌名称，用于消息来源元数据；不存在时返回 ErrNotFound。
func (s *Store) TokenName(ctx context.Context, id int64) (string, error) {
	if id <= 0 {
		return "", ErrNotFound
	}
	var name string
	err := s.db.QueryRowContext(ctx, `SELECT name FROM tokens WHERE id = ?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("查询令牌名称失败: %w", err)
	}
	return name, nil
}

// ListTokens 返回全部令牌（含已撤销），按创建时间倒序。
func (s *Store) ListTokens(ctx context.Context) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, prefix, token_hash, permissions_json, topic_patterns_json, is_admin, created_at, last_used_at, revoked_at
		FROM tokens ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("查询令牌列表失败: %w", err)
	}
	defer rows.Close()
	var tokens []Token
	for rows.Next() {
		token, err := scanToken(rows)
		if err != nil {
			return nil, fmt.Errorf("读取令牌失败: %w", err)
		}
		tokens = append(tokens, *token)
	}
	return tokens, rows.Err()
}

// RotateAdminToken 替换管理员令牌的哈希与前缀；不存在时返回 ErrNotFound。
func (s *Store) RotateAdminToken(ctx context.Context, hash, prefix string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE tokens SET token_hash = ?, prefix = ? WHERE is_admin = 1`, hash, prefix)
	if err != nil {
		return fmt.Errorf("更新管理员令牌失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteSessions 清空全部 Web 会话，用于管理员令牌轮换后强制重新登录。
func (s *Store) DeleteSessions(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return fmt.Errorf("清理会话失败: %w", err)
	}
	return nil
}

// RevokeToken 撤销非管理员令牌；已撤销或不存在时返回 ErrNotFound。
func (s *Store) RevokeToken(ctx context.Context, id int64, now int64) error {
	result, err := s.db.ExecContext(ctx, `UPDATE tokens SET revoked_at = ? WHERE id = ? AND is_admin = 0 AND revoked_at IS NULL`, now, id)
	if err != nil {
		return fmt.Errorf("撤销令牌失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchToken 更新令牌最近使用时间。
func (s *Store) TouchToken(ctx context.Context, id int64, now int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tokens SET last_used_at = ? WHERE id = ?`, now, id)
	return err
}

// InsertSession 写入管理员登录会话。
func (s *Store) InsertSession(ctx context.Context, id, hash string, createdAt, expiresAt int64) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sessions (id, session_hash, expires_at, created_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?)`, id, hash, expiresAt, createdAt, createdAt)
	if err != nil {
		return fmt.Errorf("写入会话失败: %w", err)
	}
	return nil
}

// SessionExpiry 返回未过期会话的到期时间；不存在或已过期返回 ErrNotFound。
func (s *Store) SessionExpiry(ctx context.Context, hash string, now int64) (int64, error) {
	var expiresAt int64
	err := s.db.QueryRowContext(ctx, `SELECT expires_at FROM sessions WHERE session_hash = ? AND expires_at > ?`, hash, now).Scan(&expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("查询会话失败: %w", err)
	}
	return expiresAt, nil
}

// TouchSession 更新会话最近使用时间。
func (s *Store) TouchSession(ctx context.Context, hash string, now int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE session_hash = ?`, now, hash)
	return err
}

// DeleteSession 删除单个会话。
func (s *Store) DeleteSession(ctx context.Context, hash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE session_hash = ?`, hash)
	return err
}

// DeleteExpiredSessions 清理已过期会话。
func (s *Store) DeleteExpiredSessions(ctx context.Context, now int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now)
	return err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanToken(row rowScanner) (*Token, error) {
	var (
		token       Token
		permissions string
		patterns    string
		isAdmin     int
		lastUsed    sql.NullInt64
		revokedAt   sql.NullInt64
	)
	if err := row.Scan(&token.ID, &token.Name, &token.Prefix, &token.TokenHash, &permissions, &patterns, &isAdmin, &token.CreatedAt, &lastUsed, &revokedAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(permissions), &token.Permissions); err != nil {
		return nil, fmt.Errorf("解析令牌权限失败: %w", err)
	}
	if err := json.Unmarshal([]byte(patterns), &token.TopicPatterns); err != nil {
		return nil, fmt.Errorf("解析令牌主题范围失败: %w", err)
	}
	token.IsAdmin = isAdmin == 1
	if lastUsed.Valid {
		token.LastUsedAt = &lastUsed.Int64
	}
	if revokedAt.Valid {
		token.RevokedAt = &revokedAt.Int64
	}
	return &token, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
