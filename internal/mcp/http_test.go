package mcp

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/auth"
)

const testAdminToken = "tk_0123456789abcdefghijklmnopqrstuvwxyz"

func TestHTTPRequiresToken(t *testing.T) {
	handler, _ := buildHTTPHandler(t)
	rec := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	request.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, request)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("状态码 = %d，期望 401", rec.Code)
	}
	if rec.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("缺少 WWW-Authenticate 头")
	}
}

func TestHTTPInitializeRoundTrip(t *testing.T) {
	handler, _ := buildHTTPHandler(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`
	rec := sendMCP(t, handler, body, nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200：%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("MCP-Protocol-Version"); got != "2025-11-25" {
		t.Fatalf("协议版本头 = %q", got)
	}
	var response Response
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if response.Error != nil {
		t.Fatalf("响应错误: %+v", response.Error)
	}
	if response.Result["protocolVersion"] != "2025-11-25" {
		t.Fatalf("协商版本 = %v", response.Result["protocolVersion"])
	}
}

func TestHTTPMethodsAndOrigin(t *testing.T) {
	handler, _ := buildHTTPHandler(t)

	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if get.Code != http.StatusMethodNotAllowed || get.Header().Get("Allow") != "POST" {
		t.Fatalf("GET 状态码 = %d，Allow = %q", get.Code, get.Header().Get("Allow"))
	}

	crossOrigin := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+testAdminToken)
	request.Header.Set("Origin", "https://evil.example")
	handler.ServeHTTP(crossOrigin, request)
	if crossOrigin.Code != http.StatusForbidden {
		t.Fatalf("跨站来源状态码 = %d，期望 403", crossOrigin.Code)
	}
}

func TestHTTPRejectsBadContentTypeAndVersion(t *testing.T) {
	handler, _ := buildHTTPHandler(t)

	wrongType := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	request.Header.Set("Content-Type", "text/plain")
	request.Header.Set("Authorization", "Bearer "+testAdminToken)
	handler.ServeHTTP(wrongType, request)
	if wrongType.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("Content-Type 状态码 = %d，期望 415", wrongType.Code)
	}

	wrongVersion := sendMCP(t, handler, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"MCP-Protocol-Version": "1900-01-01"})
	if wrongVersion.Code != http.StatusBadRequest {
		t.Fatalf("协议版本状态码 = %d，期望 400", wrongVersion.Code)
	}

	broken := sendMCP(t, handler, `{"jsonrpc":`, nil)
	if broken.Code != http.StatusBadRequest {
		t.Fatalf("非法 JSON 状态码 = %d，期望 400", broken.Code)
	}
}

func TestHTTPNotificationAccepted(t *testing.T) {
	handler, _ := buildHTTPHandler(t)
	rec := sendMCP(t, handler, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("通知状态码 = %d，期望 202", rec.Code)
	}
	if strings.TrimSpace(rec.Body.String()) != "" {
		t.Fatalf("通知不应有响应体：%q", rec.Body.String())
	}
}

func TestHTTPToolCall(t *testing.T) {
	handler, _ := buildHTTPHandler(t)
	body := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"whoami","arguments":{}}}`
	rec := sendMCP(t, handler, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	var response Response
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if response.Error != nil {
		t.Fatalf("响应错误: %+v", response.Error)
	}
	if isError, _ := response.Result["isError"].(bool); isError {
		t.Fatalf("工具调用不应为 isError：%+v", response.Result)
	}
}

func TestHTTPDiscoverCompat(t *testing.T) {
	handler, _ := buildHTTPHandler(t)
	// 旧版 2026-07-28 客户端只发协议版本头、不带 Mcp-Method 与完整 _meta。
	rec := sendMCP(t, handler, `{"jsonrpc":"2.0","id":8,"method":"server/discover"}`,
		map[string]string{"MCP-Protocol-Version": ProtocolLatest})
	if rec.Code != http.StatusOK {
		t.Fatalf("discover 状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	var response Response
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if response.Error != nil {
		t.Fatalf("discover 错误: %+v", response.Error)
	}
	versions, _ := response.Result["supportedVersions"].([]any)
	if len(versions) == 0 || versions[0] != ProtocolLatest {
		t.Fatalf("supportedVersions = %+v", response.Result["supportedVersions"])
	}
}

func TestHTTPUnknownMethod(t *testing.T) {
	handler, _ := buildHTTPHandler(t)
	rec := sendMCP(t, handler, `{"jsonrpc":"2.0","id":9,"method":"tool/unknown"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("未知方法状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	var response Response
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if response.Error == nil || response.Error.Code != codeMethodNotFound {
		t.Fatalf("未知方法错误 = %+v", response.Error)
	}
}

// sendMCP 发送一条带令牌的 JSON-RPC 消息。
func sendMCP(t *testing.T, handler http.Handler, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "http://chuanyan.local/mcp", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Authorization", "Bearer "+testAdminToken)
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	handler.ServeHTTP(rec, request)
	return rec
}

// buildHTTPHandler 装配带管理员令牌的 HTTP 处理器。
func buildHTTPHandler(t *testing.T) (http.Handler, *Server) {
	t.Helper()
	server, authService := newAuthServer(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewHTTPHandler(server, authService, logger), server
}

// newAuthServer 打开临时库并引导管理员令牌。
func newAuthServer(t *testing.T) (*Server, *auth.Service) {
	t.Helper()
	server := newTestServer(t)
	authService := auth.New(server.store, "")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := authService.BootstrapAdmin(context.Background(), testAdminToken, logger); err != nil {
		t.Fatalf("初始化管理员令牌失败: %v", err)
	}
	return server, authService
}
