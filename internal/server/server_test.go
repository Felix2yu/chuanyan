package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/attachment"
	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/config"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/store"
	"github.com/Felix2yu/chuanyan/internal/stream"
)

func newTestHandler(t *testing.T) http.Handler {
	t.Helper()
	return newTestHandlerWithConfig(t, nil)
}

func newTestHandlerWithConfig(t *testing.T, mutate func(*config.Config)) http.Handler {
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
	attachments := attachment.New(cfg.AttachmentsDir())
	hub := stream.NewHub(16)
	return New(cfg, st, authService, message.New(st, cfg.RetentionSeconds, hub), attachments, hub, logger).Handler()
}

func TestHealthz(t *testing.T) {
	handler := newTestHandler(t)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("响应体 = %q", body)
	}
	for _, leak := range []string{"/tmp", "SELECT", "chuanyan.db", "token", "schema"} {
		if strings.Contains(body, leak) {
			t.Fatalf("健康检查泄露内部信息 %q: %s", leak, body)
		}
	}
}

func TestHealthzRejectsOtherMethods(t *testing.T) {
	handler := newTestHandler(t)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/healthz", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("状态码 = %d，期望 405", rec.Code)
	}
}

func TestStaticServesHomepageAndSPAFallback(t *testing.T) {
	handler := newTestHandler(t)
	for _, path := range []string{"/", "/inbox"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 状态码 = %d，期望 200", path, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "<html") || !strings.Contains(body, "传言") {
			t.Fatalf("%s 未返回首页 HTML: %.120s", path, body)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s 缺少安全响应头，得到 %q", path, got)
		}
	}
}
