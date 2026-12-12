// Package auth 实现单用户认证：管理员引导、应用令牌、会话与主题授权。
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Felix2yu/chuanyan/internal/store"
)

const (
	// PermissionPublish 允许发布消息。
	PermissionPublish = "publish"
	// PermissionSubscribe 允许订阅消息。
	PermissionSubscribe = "subscribe"

	// SessionCookieName 是管理员 Web 会话 Cookie。
	SessionCookieName = "chuanyan_session"
	// SessionDuration 是会话默认有效期。
	SessionDuration = 30 * 24 * time.Hour

	tokenPrefix   = "tk_"
	tokenByteSize = 32
)

var (
	// ErrUnauthorized 表示凭据缺失或无效。
	ErrUnauthorized = errors.New("unauthorized")
	// ErrForbidden 表示凭据有效但权限不足。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalidInput 表示令牌创建参数不合法。
	ErrInvalidInput = errors.New("invalid input")
)

var topicNamePattern = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

// Identity 是单次请求解析出的调用者。
type Identity struct {
	TokenID       int64
	Name          string
	IsAdmin       bool
	Permissions   []string
	TopicPatterns []string
}

// Can 判断是否拥有指定操作权限。
func (i *Identity) Can(permission string) bool {
	if i == nil {
		return false
	}
	for _, value := range i.Permissions {
		if value == permission {
			return true
		}
	}
	return false
}

// CanTopic 判断令牌主题范围是否覆盖指定主题。
func (i *Identity) CanTopic(topic string) bool {
	if i == nil {
		return false
	}
	for _, pattern := range i.TopicPatterns {
		if matchTopic(pattern, topic) {
			return true
		}
	}
	return false
}

// TopicMatches 判断主题是否落在任一模式内，供注册表等无身份场景使用。
func TopicMatches(patterns []string, topic string) bool {
	for _, pattern := range patterns {
		if matchTopic(pattern, topic) {
			return true
		}
	}
	return false
}

// Service 提供认证与令牌管理。
type Service struct {
	store   *store.Store
	baseURL string
	now     func() time.Time
}

// New 创建认证服务。
func New(st *store.Store, baseURL string) *Service {
	return &Service{store: st, baseURL: baseURL, now: time.Now}
}

// BootstrapAdmin 仅在首次启动时初始化管理员令牌；生成的令牌只在日志中显示一次。
func (s *Service) BootstrapAdmin(ctx context.Context, adminToken string, logger *slog.Logger) error {
	exists, err := s.store.AdminTokenExists(ctx)
	if err != nil {
		return err
	}
	if exists {
		if strings.TrimSpace(adminToken) != "" {
			logger.Warn("数据库中已存在管理员令牌，忽略 CHUANYAN_ADMIN_TOKEN")
		}
		return nil
	}
	raw := strings.TrimSpace(adminToken)
	generated := false
	if raw == "" {
		raw, err = GenerateToken()
		if err != nil {
			return err
		}
		generated = true
	} else if !validAdminToken(raw) {
		// 只接受与自动生成令牌同形态的高熵令牌；过短或缺少前缀的令牌会让登录永久失败。
		return fmt.Errorf("CHUANYAN_ADMIN_TOKEN 必须以 %s 开头且至少 16 个字符", tokenPrefix)
	}
	_, err = s.store.InsertToken(ctx, store.Token{
		Name:          "管理员",
		Prefix:        TokenPrefix(raw),
		TokenHash:     HashToken(raw),
		Permissions:   []string{PermissionPublish, PermissionSubscribe},
		TopicPatterns: []string{"*"},
		IsAdmin:       true,
		CreatedAt:     s.now().Unix(),
	})
	if err != nil {
		return err
	}
	if generated {
		logger.Info("已生成管理员令牌，仅显示一次，请立即保存", "token", raw)
	}
	return nil
}

// AuthenticateRequest 依次尝试 Authorization 头与管理员会话 Cookie。
func (s *Service) AuthenticateRequest(ctx context.Context, r *http.Request) (*Identity, error) {
	if r.Header.Get("Authorization") != "" {
		for _, raw := range extractTokenCandidates(r) {
			identity, err := s.identityByRawToken(ctx, raw)
			if err == nil {
				return identity, nil
			}
		}
		return nil, ErrUnauthorized
	}
	return s.sessionIdentity(ctx, r)
}

// Login 校验管理员令牌并创建会话 Cookie。
func (s *Service) Login(ctx context.Context, r *http.Request, rawToken string) (*http.Cookie, *Identity, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil, nil, ErrUnauthorized
	}
	identity, err := s.identityByRawToken(ctx, rawToken)
	if err != nil {
		return nil, nil, ErrUnauthorized
	}
	if !identity.IsAdmin {
		return nil, nil, ErrForbidden
	}

	rawSession, err := randomString(tokenByteSize)
	if err != nil {
		return nil, nil, err
	}
	now := s.now()
	expiresAt := now.Add(SessionDuration)
	hash := HashToken(rawSession)
	if err := s.store.InsertSession(ctx, hash, hash, now.Unix(), expiresAt.Unix()); err != nil {
		return nil, nil, err
	}
	_ = s.store.DeleteExpiredSessions(ctx, now.Unix())
	cookie := &http.Cookie{
		Name:     SessionCookieName,
		Value:    rawSession,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.Secure(r),
		SameSite: http.SameSiteStrictMode,
		Expires:  expiresAt,
		MaxAge:   int(SessionDuration.Seconds()),
	}
	return cookie, identity, nil
}

// RotateAdmin 生成新的管理员令牌、替换旧哈希并清空全部 Web 会话。
// 新令牌只在返回值中出现一次，调用方必须立即展示给用户保存。
func (s *Service) RotateAdmin(ctx context.Context) (string, error) {
	raw, err := GenerateToken()
	if err != nil {
		return "", err
	}
	if err := s.store.RotateAdminToken(ctx, HashToken(raw), TokenPrefix(raw)); err != nil {
		return "", err
	}
	if err := s.store.DeleteSessions(ctx); err != nil {
		return "", err
	}
	return raw, nil
}

// Logout 删除当前会话并返回用于清除 Cookie 的同名空 Cookie。
func (s *Service) Logout(ctx context.Context, r *http.Request) *http.Cookie {
	if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
		_ = s.store.DeleteSession(ctx, HashToken(cookie.Value))
	}
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.Secure(r),
		SameSite: http.SameSiteStrictMode,
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
	}
}

// CreateTokenInput 描述新建应用令牌的参数。
type CreateTokenInput struct {
	Name          string
	Permissions   []string
	TopicPatterns []string
}

// TokenMeta 是可安全返回给前端的令牌元数据。
type TokenMeta struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Prefix        string   `json:"prefix"`
	Permissions   []string `json:"permissions"`
	TopicPatterns []string `json:"topic_patterns"`
	IsAdmin       bool     `json:"is_admin"`
	CreatedAt     int64    `json:"created_at"`
	LastUsedAt    *int64   `json:"last_used_at"`
	RevokedAt     *int64   `json:"revoked_at"`
}

// MetaFrom 将存储模型转换为公开元数据。
func MetaFrom(token store.Token) TokenMeta {
	return TokenMeta{
		ID:            token.ID,
		Name:          token.Name,
		Prefix:        token.Prefix,
		Permissions:   token.Permissions,
		TopicPatterns: token.TopicPatterns,
		IsAdmin:       token.IsAdmin,
		CreatedAt:     token.CreatedAt,
		LastUsedAt:    token.LastUsedAt,
		RevokedAt:     token.RevokedAt,
	}
}

// CreateToken 创建应用令牌，返回只显示一次的原始令牌。
func (s *Service) CreateToken(ctx context.Context, input CreateTokenInput) (string, TokenMeta, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" || len([]rune(name)) > 64 {
		return "", TokenMeta{}, fmt.Errorf("%w: 名称长度需在 1-64 个字符之间", ErrInvalidInput)
	}
	permissions, err := normalizePermissions(input.Permissions)
	if err != nil {
		return "", TokenMeta{}, err
	}
	patterns, err := normalizePatterns(input.TopicPatterns)
	if err != nil {
		return "", TokenMeta{}, err
	}
	raw, err := GenerateToken()
	if err != nil {
		return "", TokenMeta{}, err
	}
	token := store.Token{
		Name:          name,
		Prefix:        TokenPrefix(raw),
		TokenHash:     HashToken(raw),
		Permissions:   permissions,
		TopicPatterns: patterns,
		CreatedAt:     s.now().Unix(),
	}
	id, err := s.store.InsertToken(ctx, token)
	if err != nil {
		return "", TokenMeta{}, err
	}
	token.ID = id
	return raw, MetaFrom(token), nil
}

// ListTokens 返回全部令牌元数据。
func (s *Service) ListTokens(ctx context.Context) ([]TokenMeta, error) {
	tokens, err := s.store.ListTokens(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]TokenMeta, 0, len(tokens))
	for _, token := range tokens {
		result = append(result, MetaFrom(token))
	}
	return result, nil
}

// RevokeToken 撤销非管理员令牌。
func (s *Service) RevokeToken(ctx context.Context, id int64) error {
	return s.store.RevokeToken(ctx, id, s.now().Unix())
}

// Secure 判断当前请求是否应给 Cookie 加 Secure。
func (s *Service) Secure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if strings.HasPrefix(strings.ToLower(s.baseURL), "https://") {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// SameOrigin 判断写请求是否来自同源；缺少 Origin 时参考 Sec-Fetch-Site。
func SameOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return !strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site")
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Host, r.Host)
}

// IsUnsafeMethod 判断请求方法是否会改变服务端状态。
func IsUnsafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

// GenerateToken 生成形如 tk_ 加随机串的高熵令牌。
func GenerateToken() (string, error) {
	body, err := randomString(tokenByteSize)
	if err != nil {
		return "", err
	}
	return tokenPrefix + body, nil
}

// validAdminToken 校验外部提交的管理员令牌形态，避免弱令牌或无法登录的配置。
func validAdminToken(raw string) bool {
	return strings.HasPrefix(raw, tokenPrefix) && len(raw) >= 16
}

// HashToken 返回令牌的 SHA-256 十六进制摘要。
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// TokenPrefix 返回用于界面展示的令牌前缀。
func TokenPrefix(raw string) string {
	const shown = 10
	if len(raw) <= shown {
		return raw
	}
	return raw[:shown]
}

// ValidTopicName 校验协议主题名。
func ValidTopicName(name string) bool {
	return topicNamePattern.MatchString(name)
}

// ValidTopicPattern 校验授权主题模式，支持精确名、末尾 * 前缀和单独的 *。
func ValidTopicPattern(pattern string) bool {
	if pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		base := strings.TrimSuffix(pattern, "*")
		return base != "" && topicNamePattern.MatchString(base)
	}
	return topicNamePattern.MatchString(pattern)
}

func (s *Service) identityByRawToken(ctx context.Context, raw string) (*Identity, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, tokenPrefix) {
		return nil, ErrUnauthorized
	}
	token, err := s.store.TokenByHash(ctx, HashToken(raw))
	if err != nil {
		return nil, ErrUnauthorized
	}
	now := s.now().Unix()
	if token.LastUsedAt == nil || now-*token.LastUsedAt >= 60 {
		_ = s.store.TouchToken(ctx, token.ID, now)
	}
	return &Identity{
		TokenID:       token.ID,
		Name:          token.Name,
		IsAdmin:       token.IsAdmin,
		Permissions:   token.Permissions,
		TopicPatterns: token.TopicPatterns,
	}, nil
}

func (s *Service) sessionIdentity(ctx context.Context, r *http.Request) (*Identity, error) {
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil, ErrUnauthorized
	}
	hash := HashToken(cookie.Value)
	if _, err := s.store.SessionExpiry(ctx, hash, s.now().Unix()); err != nil {
		return nil, ErrUnauthorized
	}
	return &Identity{
		Name:          "管理员",
		IsAdmin:       true,
		Permissions:   []string{PermissionPublish, PermissionSubscribe},
		TopicPatterns: []string{"*"},
	}, nil
}

func extractTokenCandidates(r *http.Request) []string {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	lower := strings.ToLower(header)
	switch {
	case strings.HasPrefix(lower, "bearer "):
		return []string{strings.TrimSpace(header[len("bearer "):])}
	case strings.HasPrefix(lower, "basic "):
		username, password, ok := r.BasicAuth()
		if !ok {
			return nil
		}
		var candidates []string
		if strings.HasPrefix(password, tokenPrefix) {
			candidates = append(candidates, password)
		}
		if strings.HasPrefix(username, tokenPrefix) {
			candidates = append(candidates, username)
		}
		return candidates
	default:
		return nil
	}
}

func randomString(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成随机串失败: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func normalizePermissions(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, fmt.Errorf("%w: 至少需要一个权限", ErrInvalidInput)
	}
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		switch value {
		case PermissionPublish, PermissionSubscribe:
		default:
			return nil, fmt.Errorf("%w: 未知权限 %q", ErrInvalidInput, value)
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result, nil
}

func normalizePatterns(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, fmt.Errorf("%w: 至少需要一个主题范围", ErrInvalidInput)
	}
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if !ValidTopicPattern(value) {
			return nil, fmt.Errorf("%w: 无效主题范围 %q", ErrInvalidInput, value)
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result, nil
}

// MatchTopic 判断主题是否落在授权或规则模式范围内。
func MatchTopic(pattern, topic string) bool {
	return matchTopic(pattern, topic)
}

func matchTopic(pattern, topic string) bool {
	if pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(topic, strings.TrimSuffix(pattern, "*"))
	}
	return pattern == topic
}
