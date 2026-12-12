package auth

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/store"
)

func newTestService(t *testing.T) (*Service, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "chuanyan.db")
	st, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st, ""), path
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func requestWithBearer(token string) *http.Request {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	return request
}

func TestGenerateTokenShape(t *testing.T) {
	first, err := GenerateToken()
	if err != nil {
		t.Fatalf("生成令牌失败: %v", err)
	}
	second, err := GenerateToken()
	if err != nil {
		t.Fatalf("生成令牌失败: %v", err)
	}
	if !strings.HasPrefix(first, "tk_") || len(first) < 30 {
		t.Fatalf("令牌形态异常: %q", first)
	}
	if first == second {
		t.Fatal("两次生成的令牌不应相同")
	}
	if HashToken(first) == first || len(HashToken(first)) != 64 {
		t.Fatalf("哈希异常: %q", HashToken(first))
	}
	if !strings.HasPrefix(first, TokenPrefix(first)) {
		t.Fatalf("前缀异常: %q", TokenPrefix(first))
	}
}

func TestBootstrapAdminRejectsWeakToken(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	for _, raw := range []string{"short", "mypassword_without_prefix", "tk_short"} {
		if err := service.BootstrapAdmin(ctx, raw, discardLogger()); err == nil {
			t.Fatalf("弱令牌 %q 应被拒绝", raw)
		}
	}
	exists, err := service.store.AdminTokenExists(ctx)
	if err != nil {
		t.Fatalf("查询管理员令牌失败: %v", err)
	}
	if exists {
		t.Fatal("弱令牌被拒绝后不应写入管理员令牌")
	}
}

func TestBootstrapAdminOnlyOnce(t *testing.T) {
	ctx := context.Background()
	service, path := newTestService(t)
	adminRaw := "tk_admin_fixed_value_for_tests"
	if err := service.BootstrapAdmin(ctx, adminRaw, discardLogger()); err != nil {
		t.Fatalf("引导管理员失败: %v", err)
	}
	identity, err := service.AuthenticateRequest(ctx, requestWithBearer(adminRaw))
	if err != nil {
		t.Fatalf("管理员认证失败: %v", err)
	}
	if !identity.IsAdmin || !identity.Can(PermissionPublish) || !identity.Can(PermissionSubscribe) || !identity.CanTopic("any-topic") {
		t.Fatalf("管理员权限异常: %+v", identity)
	}

	if err := service.BootstrapAdmin(ctx, "tk_different_admin_token", discardLogger()); err != nil {
		t.Fatalf("重复引导不应报错: %v", err)
	}
	if _, err := service.AuthenticateRequest(ctx, requestWithBearer("tk_different_admin_token")); err == nil {
		t.Fatal("重复引导不应替换已有管理员令牌")
	}

	st2, err := store.Open(ctx, path)
	if err != nil {
		t.Fatalf("重新打开数据库失败: %v", err)
	}
	defer st2.Close()
	service2 := New(st2, "")
	if _, err := service2.AuthenticateRequest(ctx, requestWithBearer(adminRaw)); err != nil {
		t.Fatalf("重启后管理员令牌应仍可用: %v", err)
	}
}

func TestCreateTokenPermissionsAndRevoke(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	adminRaw := "tk_admin_fixed_value_for_tests"
	if err := service.BootstrapAdmin(ctx, adminRaw, discardLogger()); err != nil {
		t.Fatalf("引导管理员失败: %v", err)
	}

	raw, meta, err := service.CreateToken(ctx, CreateTokenInput{
		Name:          "构建通知",
		Permissions:   []string{PermissionPublish},
		TopicPatterns: []string{"alerts", "build-*"},
	})
	if err != nil {
		t.Fatalf("创建令牌失败: %v", err)
	}
	if meta.ID == 0 || meta.IsAdmin || meta.Prefix != TokenPrefix(raw) {
		t.Fatalf("令牌元数据异常: %+v", meta)
	}

	identity, err := service.AuthenticateRequest(ctx, requestWithBearer(raw))
	if err != nil {
		t.Fatalf("应用令牌认证失败: %v", err)
	}
	if !identity.Can(PermissionPublish) || identity.Can(PermissionSubscribe) {
		t.Fatalf("权限不符合预期: %+v", identity)
	}
	if !identity.CanTopic("alerts") || !identity.CanTopic("build-123") || identity.CanTopic("other") {
		t.Fatalf("主题范围不符合预期: %+v", identity)
	}

	if err := service.RevokeToken(ctx, meta.ID); err != nil {
		t.Fatalf("撤销令牌失败: %v", err)
	}
	if _, err := service.AuthenticateRequest(ctx, requestWithBearer(raw)); err == nil {
		t.Fatal("撤销后的令牌不应再通过认证")
	}
	if err := service.RevokeToken(ctx, meta.ID); err == nil {
		t.Fatal("重复撤销应返回错误")
	}
}

func TestAdminTokenCannotBeRevoked(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	adminRaw := "tk_admin_fixed_value_for_tests"
	if err := service.BootstrapAdmin(ctx, adminRaw, discardLogger()); err != nil {
		t.Fatalf("引导管理员失败: %v", err)
	}
	tokens, err := service.ListTokens(ctx)
	if err != nil {
		t.Fatalf("查询令牌失败: %v", err)
	}
	if len(tokens) != 1 || !tokens[0].IsAdmin {
		t.Fatalf("令牌列表异常: %+v", tokens)
	}
	if err := service.RevokeToken(ctx, tokens[0].ID); err == nil {
		t.Fatal("管理员令牌不应允许撤销")
	}
}

func TestLoginSessionAndLogout(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	adminRaw := "tk_admin_fixed_value_for_tests"
	if err := service.BootstrapAdmin(ctx, adminRaw, discardLogger()); err != nil {
		t.Fatalf("引导管理员失败: %v", err)
	}

	cookie, identity, err := service.Login(ctx, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil), adminRaw)
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	if !identity.IsAdmin {
		t.Fatal("登录身份应为管理员")
	}
	if cookie.Name != SessionCookieName || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Fatalf("会话 Cookie 属性异常: %+v", cookie)
	}
	if cookie.Value == "" || strings.Contains(cookie.Value, adminRaw) {
		t.Fatal("会话值不应包含管理员令牌")
	}

	sessionRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	sessionRequest.AddCookie(cookie)
	sessionIdentity, err := service.AuthenticateRequest(ctx, sessionRequest)
	if err != nil || !sessionIdentity.IsAdmin {
		t.Fatalf("会话认证失败: %v", err)
	}

	clearCookie := service.Logout(ctx, sessionRequest)
	if clearCookie.MaxAge >= 0 || clearCookie.Value != "" {
		t.Fatalf("退出 Cookie 异常: %+v", clearCookie)
	}
	if _, err := service.AuthenticateRequest(ctx, sessionRequest); err == nil {
		t.Fatal("退出后会话应失效")
	}

	if _, _, err := service.Login(ctx, httptest.NewRequest(http.MethodPost, "/", nil), "tk_not_admin"); err == nil {
		t.Fatal("非管理员令牌不应允许 Web 登录")
	}
}

func TestTokenHashStoredInsteadOfRaw(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	adminRaw := "tk_admin_fixed_value_for_tests"
	if err := service.BootstrapAdmin(ctx, adminRaw, discardLogger()); err != nil {
		t.Fatalf("引导管理员失败: %v", err)
	}
	raw, _, err := service.CreateToken(ctx, CreateTokenInput{
		Name:          "测试",
		Permissions:   []string{PermissionSubscribe},
		TopicPatterns: []string{"*"},
	})
	if err != nil {
		t.Fatalf("创建令牌失败: %v", err)
	}

	db := service.store.DB()
	rows, err := db.Query(`SELECT token_hash FROM tokens`)
	if err != nil {
		t.Fatalf("查询令牌哈希失败: %v", err)
	}
	defer rows.Close()
	hashes := map[string]bool{}
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			t.Fatalf("读取哈希失败: %v", err)
		}
		hashes[hash] = true
	}
	if hashes[adminRaw] || hashes[raw] {
		t.Fatal("数据库不应保存原始令牌")
	}
	if !hashes[HashToken(adminRaw)] || !hashes[HashToken(raw)] {
		t.Fatal("数据库应保存令牌哈希")
	}
}

func TestBasicAuthAcceptsTokenInUsernameOrPassword(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	adminRaw := "tk_admin_fixed_value_for_tests"
	if err := service.BootstrapAdmin(ctx, adminRaw, discardLogger()); err != nil {
		t.Fatalf("引导管理员失败: %v", err)
	}

	passwordRequest := httptest.NewRequest(http.MethodGet, "/", nil)
	passwordRequest.SetBasicAuth("", adminRaw)
	if _, err := service.AuthenticateRequest(ctx, passwordRequest); err != nil {
		t.Fatalf("密码承载令牌认证失败: %v", err)
	}

	usernameRequest := httptest.NewRequest(http.MethodGet, "/", nil)
	usernameRequest.SetBasicAuth(adminRaw, "")
	if _, err := service.AuthenticateRequest(ctx, usernameRequest); err != nil {
		t.Fatalf("用户名承载令牌认证失败: %v", err)
	}
}

func TestTopicPatterns(t *testing.T) {
	valid := []string{"*", "alerts", "build-*", "a_b-c"}
	for _, pattern := range valid {
		if !ValidTopicPattern(pattern) {
			t.Fatalf("模式 %q 应有效", pattern)
		}
	}
	invalid := []string{"", "bad*pattern", "two**", "空格 主题", strings.Repeat("a", 65), "bad!"}
	for _, pattern := range invalid {
		if ValidTopicPattern(pattern) {
			t.Fatalf("模式 %q 应无效", pattern)
		}
	}
	identity := &Identity{TopicPatterns: []string{"alerts", "build-*"}}
	if !identity.CanTopic("alerts") || !identity.CanTopic("build-1") || identity.CanTopic("other") {
		t.Fatal("主题匹配结果异常")
	}
	if !(&Identity{TopicPatterns: []string{"*"}}).CanTopic("anything") {
		t.Fatal("* 应匹配所有主题")
	}
}

func TestLoginCookieSecureWhenHTTPSConfigured(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "chuanyan.db")
	st, err := store.Open(ctx, path)
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()
	service := New(st, "https://chuanyan.example.com")
	adminRaw := "tk_admin_fixed_value_for_tests"
	if err := service.BootstrapAdmin(ctx, adminRaw, discardLogger()); err != nil {
		t.Fatalf("引导管理员失败: %v", err)
	}
	cookie, _, err := service.Login(ctx, httptest.NewRequest(http.MethodPost, "/", nil), adminRaw)
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	if !cookie.Secure {
		t.Fatal("配置 HTTPS 时会话 Cookie 应带 Secure")
	}
}

func TestSameOrigin(t *testing.T) {
	cases := []struct {
		origin string
		fetch  string
		want   bool
	}{
		{"", "", true},
		{"", "cross-site", false},
		{"http://example.com", "", true},
		{"https://example.com", "", true},
		{"https://evil.example", "", false},
		{"not a url", "", false},
	}
	for _, tc := range cases {
		request := httptest.NewRequest(http.MethodPost, "http://example.com/api/v1/tokens", nil)
		if tc.origin != "" {
			request.Header.Set("Origin", tc.origin)
		}
		if tc.fetch != "" {
			request.Header.Set("Sec-Fetch-Site", tc.fetch)
		}
		if got := SameOrigin(request); got != tc.want {
			t.Fatalf("Origin=%q Fetch=%q 得到 %v，期望 %v", tc.origin, tc.fetch, got, tc.want)
		}
	}
}

func TestCreateTokenRejectsManagePermission(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	_, _, err := service.CreateToken(ctx, CreateTokenInput{
		Name:          "legacy-manage",
		Permissions:   []string{PermissionPublish, "manage"},
		TopicPatterns: []string{"alerts"},
	})
	if err == nil {
		t.Fatal("manage 作用域已被移除，创建令牌应失败")
	}
}
