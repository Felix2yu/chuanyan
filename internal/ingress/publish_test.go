package ingress

import (
	"context"
	"encoding/json"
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

const testAdminToken = "tk_ingress_test_admin"

type testEnv struct {
	handler http.Handler
	files   http.Handler
	store   *store.Store
}

func newTestEnv(t *testing.T) *testEnv {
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
	mux := http.NewServeMux()
	hub := stream.NewHub(16)
	h := New(message.New(st, cfg.RetentionSeconds, hub), authService, st,
		attachment.New(cfg.AttachmentsDir()), cfg.MaxMessageBytes,
		cfg.MaxAttachmentBytes, cfg.MaxTotalAttachmentBytes, logger)
	h.Register(mux)
	return &testEnv{handler: mux, files: h.FileHandler(), store: st}
}

func (e *testEnv) do(method, path, body, token string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	e.handler.ServeHTTP(recorder, req)
	return recorder
}

func TestAppriseJSONPublish(t *testing.T) {
	env := newTestEnv(t)
	recorder := env.do(http.MethodPost, "/", `{"topic":"jobs","title":"构建完成","message":"#42 通过"}`, testAdminToken, map[string]string{
		"X-Priority": "high",
		"X-Tags":     "ci,build",
		"X-Click":    "https://example.com/builds/42",
		"X-Icon":     "https://example.com/icon.png",
		"X-Markdown": "yes",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布状态 = %d，期望 200；body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		OK string `json:"ok"`
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if response.OK != "true" || response.ID == "" {
		t.Fatalf("响应异常: %+v", response)
	}
	items, err := env.store.CurrentMessages(context.Background(), "jobs", 10)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("消息数 = %d，期望 1", len(items))
	}
	got := items[0].Message
	if got.Title != "构建完成" || got.Message != "#42 通过" || got.Topic != "jobs" {
		t.Fatalf("消息字段异常: %+v", got)
	}
	if got.Priority != 4 || strings.Join(got.Tags, ",") != "ci,build" {
		t.Fatalf("优先级/标签异常: %+v", got)
	}
	if got.Click != "https://example.com/builds/42" || got.Icon != "https://example.com/icon.png" {
		t.Fatalf("点击/图标异常: %+v", got)
	}
	if got.ContentType != "text/markdown" {
		t.Fatalf("content_type = %q，期望 text/markdown", got.ContentType)
	}
}

func TestAppriseRemoteAttachment(t *testing.T) {
	env := newTestEnv(t)
	recorder := env.do(http.MethodPost, "/", `{"topic":"files","title":"报告","message":"见附件","attach":"https://example.com/report.pdf","filename":"report.pdf"}`, testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布状态 = %d，期望 200；body=%s", recorder.Code, recorder.Body.String())
	}
	items, err := env.store.CurrentMessages(context.Background(), "files", 10)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if len(items) != 1 || items[0].Message.Attachment == nil {
		t.Fatalf("远程附件未落库: %+v", items)
	}
	attachment := items[0].Message.Attachment
	if attachment.Name != "report.pdf" || attachment.URL != "https://example.com/report.pdf" {
		t.Fatalf("附件字段异常: %+v", attachment)
	}
}

func TestAppriseLocalAttachmentUpload(t *testing.T) {
	env := newTestEnv(t)
	path := "/files?filename=note.txt&title=笔记&message=正文"
	recorder := env.do(http.MethodPost, path, "hello attachment", testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("上传状态 = %d，期望 200；body=%s", recorder.Code, recorder.Body.String())
	}
	items, err := env.store.CurrentMessages(context.Background(), "files", 10)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	if len(items) != 1 || items[0].Message.Attachment == nil {
		t.Fatalf("附件未落库: %+v", items)
	}
	got := items[0].Message
	if got.Title != "笔记" || got.Message != "正文" {
		t.Fatalf("消息字段异常: %+v", got)
	}
	if !strings.HasPrefix(got.Attachment.URL, "http://example.com/file/") {
		t.Fatalf("附件下载地址异常: %q", got.Attachment.URL)
	}
	downloadPath := strings.TrimPrefix(got.Attachment.URL, "http://example.com")
	req := httptest.NewRequest(http.MethodGet, downloadPath, nil)
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	download := httptest.NewRecorder()
	env.files.ServeHTTP(download, req)
	if download.Code != http.StatusOK || download.Body.String() != "hello attachment" {
		t.Fatalf("附件下载异常: status=%d body=%q", download.Code, download.Body.String())
	}
}

func TestPublishRejectsInvalidRequests(t *testing.T) {
	env := newTestEnv(t)
	tests := []struct {
		name   string
		method string
		path   string
		body   string
		token  string
		code   int
	}{
		{"未授权", http.MethodPost, "/", `{"topic":"jobs","message":"x"}`, "", http.StatusUnauthorized},
		{"主题非法", http.MethodPost, "/", `{"topic":"bad/topic","message":"x"}`, testAdminToken, http.StatusBadRequest},
		{"附件缺少文件名", http.MethodPost, "/jobs", "x", testAdminToken, http.StatusBadRequest},
		{"正文不是 JSON", http.MethodPost, "/", "not json", testAdminToken, http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			recorder := env.do(tc.method, tc.path, tc.body, tc.token, nil)
			if recorder.Code != tc.code {
				t.Fatalf("状态 = %d，期望 %d；body=%s", recorder.Code, tc.code, recorder.Body.String())
			}
		})
	}
}
