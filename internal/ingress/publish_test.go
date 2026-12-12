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
	return newTestEnvWithToken(t, testAdminToken)
}

func newTestEnvWithToken(t *testing.T, adminToken string) *testEnv {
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
	if err := authService.BootstrapAdmin(context.Background(), adminToken, logger); err != nil {
		t.Fatalf("引导管理员失败: %v", err)
	}
	mux := http.NewServeMux()
	hub := stream.NewHub(16)
	h := New(message.New(st, cfg.RetentionSeconds, hub), authService, st,
		attachment.New(cfg.AttachmentsDir()), cfg.MaxMessageBytes,
		cfg.MaxAttachmentBytes, cfg.MaxTotalAttachmentBytes, cfg.BaseURL, logger)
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

func TestJSONBodyFields(t *testing.T) {
	env := newTestEnv(t)
	body := `{"topic":"jobs","title":"构建","message":"完成","priority":5,"tags":["a","b"],"click":"https://example.com/c","icon":"https://example.com/i.png","markdown":true,"actions":[{"action":"view","label":"打开","url":"https://example.com/run"}]}`
	recorder := env.do(http.MethodPost, "/", body, testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布状态 = %d，期望 200；body=%s", recorder.Code, recorder.Body.String())
	}
	items, err := env.store.CurrentMessages(context.Background(), "jobs", 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("查询消息失败: %v items=%d", err, len(items))
	}
	got := items[0].Message
	if got.Priority != 5 || strings.Join(got.Tags, ",") != "a,b" {
		t.Fatalf("优先级/标签异常: %+v", got)
	}
	if got.Click != "https://example.com/c" || got.Icon != "https://example.com/i.png" {
		t.Fatalf("点击/图标异常: %+v", got)
	}
	if got.ContentType != "text/markdown" {
		t.Fatalf("content_type = %q，期望 text/markdown", got.ContentType)
	}
	if len(got.Actions) != 1 || got.Actions[0].Action != "view" || got.Actions[0].Label != "打开" {
		t.Fatalf("动作解析异常: %+v", got.Actions)
	}
}

func TestJSONPriorityName(t *testing.T) {
	env := newTestEnv(t)
	recorder := env.do(http.MethodPost, "/", `{"topic":"jobs","message":"x","priority":"high"}`, testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布状态 = %d，期望 200；body=%s", recorder.Code, recorder.Body.String())
	}
	items, err := env.store.CurrentMessages(context.Background(), "jobs", 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("查询消息失败: %v items=%d", err, len(items))
	}
	if items[0].Message.Priority != 4 {
		t.Fatalf("priority = %d，期望 4", items[0].Message.Priority)
	}
}

func TestJSONHeaderPrecedence(t *testing.T) {
	env := newTestEnv(t)
	body := `{"topic":"jobs","message":"x","priority":5,"tags":["json"],"click":"https://example.com/json"}`
	recorder := env.do(http.MethodPost, "/", body, testAdminToken, map[string]string{
		"X-Priority": "low",
		"X-Tags":     "header",
		"X-Click":    "https://example.com/header",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布状态 = %d，期望 200；body=%s", recorder.Code, recorder.Body.String())
	}
	items, err := env.store.CurrentMessages(context.Background(), "jobs", 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("查询消息失败: %v items=%d", err, len(items))
	}
	got := items[0].Message
	if got.Priority != 2 || strings.Join(got.Tags, ",") != "header" || got.Click != "https://example.com/header" {
		t.Fatalf("请求头未优先: %+v", got)
	}
}

func TestJSONBatchPublish(t *testing.T) {
	env := newTestEnv(t)
	body := `{"topic":"jobs","message":"one"}` + "\n" + `{"topic":"jobs","message":"two"}`
	recorder := env.do(http.MethodPost, "/", body, testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布状态 = %d，期望 200；body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if len(response.IDs) != 2 {
		t.Fatalf("ids = %v，期望 2 条", response.IDs)
	}
	items, err := env.store.CurrentMessages(context.Background(), "jobs", 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("查询消息失败: %v items=%d", err, len(items))
	}
}

func TestJSONRejectsUnsupportedAndUnknownFields(t *testing.T) {
	env := newTestEnv(t)
	tests := []struct {
		name   string
		body   string
		header map[string]string
	}{
		{"未知字段", `{"topic":"jobs","message":"x","bogus":1}`, nil},
		{"JSON delay", `{"topic":"jobs","message":"x","delay":"30m"}`, nil},
		{"JSON email", `{"topic":"jobs","message":"x","email":"a@b.c"}`, nil},
		{"头部 delay", `{"topic":"jobs","message":"x"}`, map[string]string{"X-Delay": "30m"}},
		{"头部 email", `{"topic":"jobs","message":"x"}`, map[string]string{"X-Email": "a@b.c"}},
		{"非法优先级", `{"topic":"jobs","message":"x","priority":9}`, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			recorder := env.do(http.MethodPost, "/", tc.body, testAdminToken, tc.header)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("状态 = %d，期望 400；body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestAttachmentPublishRejectsDelay(t *testing.T) {
	env := newTestEnv(t)
	recorder := env.do(http.MethodPost, "/files?filename=a.txt", "data", testAdminToken, map[string]string{"X-Delay": "30m"})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("状态 = %d，期望 400；body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestContentDispositionEscapesSpecialCharacters(t *testing.T) {
	// attr-char 含 & 与 +，但不含 =；非 ASCII 只能出现在 filename* 里。
	got := contentDisposition("report=1&2+3 报告.txt", "text/plain")
	if !strings.Contains(got, `filename="report=1&2+3 __.txt"`) {
		t.Fatalf("ASCII 回退不正确: %q", got)
	}
	if !strings.Contains(got, "filename*=UTF-8''report%3D1&2+3%20%E6%8A%A5%E5%91%8A.txt") {
		t.Fatalf("RFC 5987 转义不正确: %q", got)
	}
}

func TestAbsoluteURLPrefersConfiguredBaseURL(t *testing.T) {
	handler := &Handler{baseURL: "https://notify.example.com"}
	request := httptest.NewRequest(http.MethodPost, "/", nil)
	request.Host = "evil.example.net"
	if got := handler.absoluteURL(request, "/file/abc"); got != "https://notify.example.com/file/abc" {
		t.Fatalf("absoluteURL = %q", got)
	}
}

func TestMessagePreservesWhitespace(t *testing.T) {
	env := newTestEnv(t)
	body := `{"topic":"jobs","message":"line1  \nline2 "}`
	recorder := env.do(http.MethodPost, "/", body, testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布状态 = %d；body=%s", recorder.Code, recorder.Body.String())
	}
	items, err := env.store.CurrentMessages(context.Background(), "jobs", 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("查询消息失败: %v items=%d", err, len(items))
	}
	if items[0].Message.Message != "line1  \nline2 " {
		t.Fatalf("正文被裁剪: %q", items[0].Message.Message)
	}
}

func TestAttachmentTextIsSearchable(t *testing.T) {
	env := newTestEnv(t)
	path := "/files?filename=secret.txt&title=笔记&message=正文"
	recorder := env.do(http.MethodPost, path, "里面藏着秘密口令四个字", testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("上传状态 = %d；body=%s", recorder.Code, recorder.Body.String())
	}
	page, err := env.store.QueryMessages(context.Background(), store.MessageFilter{Query: "秘密口令"})
	if err != nil {
		t.Fatalf("搜索失败: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("附件正文应可检索，命中 %d 条", len(page.Items))
	}
}

func TestIngressStatePayloadAndIdempotency(t *testing.T) {
	env := newTestEnv(t)
	body := `{"topic":"hub","kind":"state","key":"battery","payload":{"pct":80}}`
	recorder := env.do(http.MethodPost, "/", body, testAdminToken, map[string]string{"Idempotency-Key": "app-1"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("状态发布失败: %d %s", recorder.Code, recorder.Body.String())
	}
	var first struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}

	current, err := env.store.CurrentMessageBySequence(context.Background(), "hub", "battery")
	if err != nil {
		t.Fatalf("读取状态失败: %v", err)
	}
	if current.Message.Message != `{"pct":80}` || current.Message.ContentType != "application/json" || current.Message.Kind != "state" {
		t.Fatalf("状态字段异常: %+v", current.Message)
	}

	// 相同幂等键重放返回同一条消息。
	replay := env.do(http.MethodPost, "/", body, testAdminToken, map[string]string{"Idempotency-Key": "app-1"})
	var second struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(replay.Body.Bytes(), &second)
	if replay.Code != http.StatusOK || second.ID != first.ID {
		t.Fatalf("幂等重放异常: code=%d id=%s want=%s", replay.Code, second.ID, first.ID)
	}

	// 新状态值覆盖旧值。
	update := env.do(http.MethodPost, "/", `{"topic":"hub","kind":"state","key":"battery","payload":{"pct":70}}`, testAdminToken, nil)
	if update.Code != http.StatusOK {
		t.Fatalf("状态更新失败: %d", update.Code)
	}
	current, _ = env.store.CurrentMessageBySequence(context.Background(), "hub", "battery")
	if current.Message.Message != `{"pct":70}` {
		t.Fatalf("状态未覆盖: %s", current.Message.Message)
	}
}

func TestIngressRejectsPayloadWithMessageAndBadKind(t *testing.T) {
	env := newTestEnv(t)
	cases := []string{
		`{"topic":"hub","message":"x","payload":{"a":1}}`,
		`{"topic":"hub","kind":"bogus","message":"x"}`,
	}
	for _, body := range cases {
		recorder := env.do(http.MethodPost, "/", body, testAdminToken, nil)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("请求 %s 状态 = %d，期望 400", body, recorder.Code)
		}
	}
}
