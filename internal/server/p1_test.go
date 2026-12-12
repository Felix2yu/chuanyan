package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/config"
)

func TestIngressRateLimit(t *testing.T) {
	handler, _ := newAuthHandlerWith(t, func(cfg *config.Config) {
		cfg.IngressRate = 0.001
		cfg.IngressBurst = 1
	})

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"topic":"jobs","message":"x"}`)))
	if first.Code != http.StatusUnauthorized {
		t.Fatalf("首次请求状态 = %d，期望 401（未带令牌）", first.Code)
	}

	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"topic":"jobs","message":"x"}`)))
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("超限状态 = %d，期望 429；body=%s", second.Code, second.Body.String())
	}
	if second.Header().Get("Retry-After") == "" {
		t.Fatal("429 应带 Retry-After")
	}

	// 管理 API 不占用投递限流。
	for index := 0; index < 3; index++ {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("管理 API 第 %d 次状态 = %d，期望 200", index+1, recorder.Code)
		}
	}
}

func TestUnsupportedNtfyEndpoints(t *testing.T) {
	handler := newTestHandler(t)
	cases := []struct {
		method string
		path   string
		code   int
	}{
		{http.MethodGet, "/jobs/json", http.StatusNotImplemented},
		{http.MethodGet, "/jobs/sse", http.StatusNotImplemented},
		{http.MethodPost, "/jobs/publish", http.StatusNotImplemented},
		{http.MethodPost, "/jobs/auth", http.StatusNotImplemented},
		{http.MethodPut, "/jobs", http.StatusNotImplemented},
		{http.MethodGet, "/inbox", http.StatusOK},
	}
	for _, tc := range cases {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, nil))
		if recorder.Code != tc.code {
			t.Fatalf("%s %s 状态 = %d，期望 %d；body=%s", tc.method, tc.path, recorder.Code, tc.code, recorder.Body.String())
		}
	}
}

func TestRotateAdminEndpoint(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)

	recorder, env := doJSON(t, handler, http.MethodPost, "/api/v1/auth/rotate-admin", "", cookie, "")
	var result struct {
		Token string `json:"token"`
	}
	decodeData(t, recorder, env, &result)
	if !strings.HasPrefix(result.Token, "tk_") {
		t.Fatalf("新令牌形态异常: %q", result.Token)
	}

	// 旧管理员令牌与旧会话都应立即失效。
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.Header.Set("Authorization", "Bearer "+testAdminToken)
	old := httptest.NewRecorder()
	handler.ServeHTTP(old, request)
	if old.Code != http.StatusUnauthorized {
		t.Fatalf("旧令牌状态 = %d，期望 401", old.Code)
	}

	session := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	session.AddCookie(cookie)
	sessionRecorder := httptest.NewRecorder()
	handler.ServeHTTP(sessionRecorder, session)
	if sessionRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("旧会话状态 = %d，期望 401", sessionRecorder.Code)
	}

	fresh := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	fresh.Header.Set("Authorization", "Bearer "+result.Token)
	freshRecorder := httptest.NewRecorder()
	handler.ServeHTTP(freshRecorder, fresh)
	if freshRecorder.Code != http.StatusOK {
		t.Fatalf("新令牌状态 = %d，期望 200；body=%s", freshRecorder.Code, freshRecorder.Body.String())
	}

	var me map[string]any
	if err := json.Unmarshal(freshRecorder.Body.Bytes(), &me); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
}

func TestCSRFRequiresOriginForSessionCookies(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)

	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	request.AddCookie(cookie)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("缺少来源信息的会话写请求状态 = %d，期望 403", recorder.Code)
	}

	browser := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	browser.AddCookie(cookie)
	browser.Header.Set("Origin", "http://example.com")
	browserRecorder := httptest.NewRecorder()
	handler.ServeHTTP(browserRecorder, browser)
	if browserRecorder.Code != http.StatusOK {
		t.Fatalf("带同源 Origin 的请求状态 = %d，期望 200", browserRecorder.Code)
	}
}

func TestDeleteMessageIsIdempotent(t *testing.T) {
	handler, _ := newAuthHandler(t)
	cookie := login(t, handler)

	createRecorder, createEnv := doJSON(t, handler, http.MethodPost, "/api/v1/tokens",
		`{"name":"del","permissions":["publish"],"topic_patterns":["jobs"]}`, cookie, "")
	var token struct {
		Token string `json:"token"`
	}
	decodeData(t, createRecorder, createEnv, &token)

	publish, err := http.NewRequest(http.MethodPost, "/", strings.NewReader(`{"topic":"jobs","message":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	publish.Header.Set("Authorization", "Bearer "+token.Token)
	publish.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, publish)
	if recorder.Code != http.StatusOK {
		t.Fatalf("投递失败: %d %s", recorder.Code, recorder.Body.String())
	}

	listRecorder, listEnv := doJSON(t, handler, http.MethodGet, "/api/v1/messages?topic=jobs", "", cookie, "")
	var page struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	decodeData(t, listRecorder, listEnv, &page)
	if len(page.Items) != 1 {
		t.Fatalf("消息数 = %d", len(page.Items))
	}
	id := page.Items[0].ID

	for attempt := 1; attempt <= 2; attempt++ {
		response, _ := doJSON(t, handler, http.MethodDelete, "/api/v1/messages/"+id, "", cookie, "")
		if response.Code != http.StatusOK {
			t.Fatalf("第 %d 次删除状态 = %d，期望 200；body=%s", attempt, response.Code, response.Body.String())
		}
	}
}
