package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAccessLogOmitsSensitiveQuery 验证访问日志不记录查询参数与令牌。
func TestAccessLogOmitsSensitiveQuery(t *testing.T) {
	var buffer bytes.Buffer
	server := &Server{logger: slog.New(slog.NewTextHandler(&buffer, nil))}
	handler := server.withAccessLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	request := httptest.NewRequest(http.MethodGet, "/alerts/json?auth=tk_super_secret&since=all", nil)
	handler.ServeHTTP(httptest.NewRecorder(), request)

	logged := buffer.String()
	if !strings.Contains(logged, "/alerts/json") {
		t.Fatalf("访问日志缺少路径: %s", logged)
	}
	for _, leak := range []string{"tk_super_secret", "auth=", "since=all"} {
		if strings.Contains(logged, leak) {
			t.Fatalf("访问日志泄露 %q: %s", leak, logged)
		}
	}
}

// TestNoPublicRegistration 确认不存在公开注册入口，未知管理 API 返回统一 JSON 错误。
func TestNoPublicRegistration(t *testing.T) {
	handler := newTestHandler(t)
	for _, path := range []string{"/api/v1/register", "/api/v1/auth/register", "/api/v1/signup", "/api/v1/auth/signup"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, nil))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("注册路径 %s 状态码 = %d，期望 404", path, recorder.Code)
		}
		if !strings.Contains(recorder.Body.String(), `"not_found"`) {
			t.Fatalf("注册路径 %s 未返回统一错误: %s", path, recorder.Body.String())
		}
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/nonexistent", nil))
	if recorder.Code != http.StatusNotFound || !strings.Contains(recorder.Body.String(), `"not_found"`) {
		t.Fatalf("未知管理 API 响应 = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestClientIPTrustsForwardedForOnlyFromLoopback(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		forwarded  string
		want       string
	}{
		{name: "公网地址忽略伪造头", remoteAddr: "203.0.113.9:5555", forwarded: "198.51.100.7", want: "203.0.113.9"},
		{name: "回环代理信任头", remoteAddr: "127.0.0.1:5555", forwarded: "198.51.100.7", want: "198.51.100.7"},
		{name: "IPv6 回环信任头", remoteAddr: "[::1]:5555", forwarded: "198.51.100.7, 10.0.0.1", want: "198.51.100.7"},
		{name: "无转发头回退远端地址", remoteAddr: "127.0.0.1:5555", want: "127.0.0.1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
			request.RemoteAddr = test.remoteAddr
			if test.forwarded != "" {
				request.Header.Set("X-Forwarded-For", test.forwarded)
			}
			if got := clientIP(request); got != test.want {
				t.Fatalf("clientIP = %q，期望 %q", got, test.want)
			}
		})
	}
}
