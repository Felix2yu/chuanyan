package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/attachment"
	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/bridge"
	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/secret"
	"github.com/Felix2yu/chuanyan/internal/store"
	"github.com/Felix2yu/chuanyan/internal/stream"
)

const testAdminToken = "tk_admin_http_test_value"

func newAuthHandler(t *testing.T) (http.Handler, *store.Store) {
	t.Helper()
	return newAuthHandlerWith(t, nil)
}

func newAuthHandlerWith(t *testing.T, mutate func(*config.Config)) (http.Handler, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.LoadFrom(func(key string) string {
		if key == "CHUANYAN_DATA_DIR" {
			return dir
		}
		return ""
	})
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	if mutate != nil {
		mutate(&cfg)
	}
	st, err := store.Open(context.Background(), cfg.DBPath())
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	authService := auth.New(st, cfg.BaseURL)
	if err := authService.BootstrapAdmin(context.Background(), testAdminToken, logger); err != nil {
		t.Fatalf("引导管理员失败: %v", err)
	}
	hub := stream.NewHub(16)
	key, err := secret.Ensure(cfg.DataDir)
	if err != nil {
		t.Fatalf("初始化密钥失败: %v", err)
	}
	cipher, err := secret.NewCipher(key)
	if err != nil {
		t.Fatalf("创建加密器失败: %v", err)
	}
	messageService := message.New(st, cfg.RetentionSeconds, hub)
	engine := bridge.New(st, cipher, messageService, logger,
		bridge.WithSweepInterval(time.Hour), bridge.WithHTTPTimeout(time.Second))
	messageService.SetObserver(engine)
	handler := New(cfg, st, authService, messageService, attachment.New(cfg.AttachmentsDir()), hub, logger,
		WithCipher(cipher), WithRuleBridge(engine)).Handler()
	return handler, st
}

type envelope struct {
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func doJSON(t *testing.T, handler http.Handler, method, path, body string, cookie *http.Cookie, bearer string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		request.AddCookie(cookie)
		// 浏览器发写请求时一定带来源信息；测试也按同样方式模拟。
		request.Header.Set("Origin", "http://example.com")
		request.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	var decoded envelope
	_ = json.Unmarshal(recorder.Body.Bytes(), &decoded)
	return recorder, decoded
}

func login(t *testing.T, handler http.Handler) *http.Cookie {
	t.Helper()
	recorder, _ := doJSON(t, handler, http.MethodPost, "/api/v1/auth/login", `{"token":"`+testAdminToken+`"}`, nil, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("登录状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == auth.SessionCookieName {
			return cookie
		}
	}
	t.Fatal("登录响应缺少会话 Cookie")
	return nil
}

func createToken(t *testing.T, handler http.Handler, cookie *http.Cookie, body string) (int64, string) {
	t.Helper()
	recorder, env := doJSON(t, handler, http.MethodPost, "/api/v1/tokens", body, cookie, "")
	if recorder.Code != http.StatusCreated {
		t.Fatalf("创建令牌状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	var created struct {
		ID    int64  `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(env.Data, &created); err != nil {
		t.Fatalf("解析创建响应失败: %v", err)
	}
	if created.Token == "" || created.ID == 0 {
		t.Fatalf("创建响应缺少令牌: %s", string(env.Data))
	}
	return created.ID, created.Token
}

func TestLoginMeAndCookieAttributes(t *testing.T) {
	handler, _ := newAuthHandler(t)

	recorder, _ := doJSON(t, handler, http.MethodPost, "/api/v1/auth/login", `{"token":"wrong"}`, nil, "")
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("错误令牌状态码 = %d，期望 401", recorder.Code)
	}

	cookie := login(t, handler)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Fatalf("Cookie 属性异常: %+v", cookie)
	}
	if strings.Contains(cookie.Value, testAdminToken) {
		t.Fatal("会话 Cookie 不应包含管理员令牌")
	}

	recorder, env := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", "", cookie, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("me 状态码 = %d", recorder.Code)
	}
	var me struct {
		Authenticated bool `json:"authenticated"`
		IsAdmin       bool `json:"is_admin"`
	}
	if err := json.Unmarshal(env.Data, &me); err != nil {
		t.Fatalf("解析 me 响应失败: %v", err)
	}
	if !me.Authenticated || !me.IsAdmin {
		t.Fatalf("me 响应异常: %s", string(env.Data))
	}

	recorder, _ = doJSON(t, handler, http.MethodPost, "/api/v1/auth/logout", "", cookie, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("退出状态码 = %d", recorder.Code)
	}
	recorder, _ = doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", "", cookie, "")
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("退出后 me 状态码 = %d，期望 401", recorder.Code)
	}
}

func TestTokenAPIRestrictedToAdmin(t *testing.T) {
	handler, st := newAuthHandler(t)
	cookie := login(t, handler)

	appID, appToken := createToken(t, handler, cookie, `{"name":"构建通知","permissions":["publish"],"topic_patterns":["alerts*"]}`)

	recorder, _ := doJSON(t, handler, http.MethodGet, "/api/v1/tokens", "", nil, appToken)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("应用令牌访问令牌列表状态码 = %d，期望 403", recorder.Code)
	}
	recorder, _ = doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", "", nil, appToken)
	if recorder.Code != http.StatusOK {
		t.Fatalf("应用令牌访问 me 状态码 = %d，期望 200", recorder.Code)
	}
	recorder, _ = doJSON(t, handler, http.MethodDelete, "/api/v1/tokens/"+strconv.FormatInt(appID, 10), "", nil, appToken)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("应用令牌撤销令牌状态码 = %d，期望 403", recorder.Code)
	}

	var hash string
	if err := st.DB().QueryRow(`SELECT token_hash FROM tokens WHERE id = ?`, appID).Scan(&hash); err != nil {
		t.Fatalf("查询令牌失败: %v", err)
	}
	if hash == appToken || hash != auth.HashToken(appToken) {
		t.Fatal("数据库应只保存令牌哈希")
	}

	recorder, _ = doJSON(t, handler, http.MethodDelete, "/api/v1/tokens/"+strconv.FormatInt(appID, 10), "", cookie, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("管理员撤销令牌状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	recorder, _ = doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", "", nil, appToken)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("撤销后应用令牌状态码 = %d，期望 401", recorder.Code)
	}
}

func TestCrossSiteWritesRejected(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)

	request := httptest.NewRequest(http.MethodPost, "/api/v1/tokens", strings.NewReader(`{"name":"x","permissions":["publish"],"topic_patterns":["*"]}`))
	request.AddCookie(cookie)
	request.Header.Set("Origin", "https://evil.example")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("跨站写状态码 = %d，期望 403", recorder.Code)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/tokens", strings.NewReader(`{"name":"同源","permissions":["publish"],"topic_patterns":["*"]}`))
	request.AddCookie(cookie)
	request.Header.Set("Origin", "http://"+request.Host)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("同源写状态码 = %d，期望 201，响应 %s", recorder.Code, recorder.Body.String())
	}
}

func TestBasicAuthTokenInUsername(t *testing.T) {
	handler, _ := newAuthHandler(t)
	_, appToken := createToken(t, handler, login(t, handler), `{"name":"Apprise","permissions":["publish"],"topic_patterns":["*"]}`)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.SetBasicAuth(appToken, "")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("token-in-username 状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
}

func TestInvalidTokenRequestRejected(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)
	cases := []string{
		`{}`,
		`{"name":"","permissions":["publish"],"topic_patterns":["*"]}`,
		`{"name":"x","permissions":["root"],"topic_patterns":["*"]}`,
		`{"name":"x","permissions":["publish"],"topic_patterns":["bad*pattern"]}`,
		`{"name":"x","permissions":["publish"],"topic_patterns":["*"],"extra":1}`,
	}
	for _, body := range cases {
		recorder, _ := doJSON(t, handler, http.MethodPost, "/api/v1/tokens", body, cookie, "")
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("请求 %s 状态码 = %d，期望 400", body, recorder.Code)
		}
	}
}
