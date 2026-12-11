package ntfy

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
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/store"
	"github.com/Felix2yu/chuanyan/internal/stream"
)

const testAdminToken = "tk_ntfy_test_admin"

type testEnv struct {
	handler http.Handler
	files   http.Handler
	ntfy    *Handler
	store   *store.Store
	auth    *auth.Service
	hub     *stream.Hub
	cfg     config.Config
	logger  *slog.Logger
}

func newTestEnv(t *testing.T) *testEnv {
	return newTestEnvWith(t, nil)
}

func newTestEnvWith(t *testing.T, mutate func(*config.Config)) *testEnv {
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
	mux := http.NewServeMux()
	hub := stream.NewHub(16)
	handler := New(message.New(st, cfg.RetentionSeconds, hub), authService, st, attachment.New(cfg.AttachmentsDir()), hub, cfg.MaxMessageBytes, cfg.MaxAttachmentBytes, cfg.MaxTotalAttachmentBytes, logger)
	handler.Register(mux)
	return &testEnv{handler: mux, files: handler.FileHandler(), ntfy: handler, store: st, auth: authService, hub: hub, cfg: cfg, logger: logger}
}

type publishedMessage struct {
	ID          string            `json:"id"`
	SequenceID  string            `json:"sequence_id"`
	Time        int64             `json:"time"`
	Expires     int64             `json:"expires"`
	Event       string            `json:"event"`
	Topic       string            `json:"topic"`
	Title       string            `json:"title"`
	Message     string            `json:"message"`
	Priority    int               `json:"priority"`
	Tags        []string          `json:"tags"`
	Click       string            `json:"click"`
	Icon        string            `json:"icon"`
	Actions     []model.Action    `json:"actions"`
	Attachment  *model.Attachment `json:"attachment"`
	ContentType string            `json:"content_type"`
}

type ntfyErrorBody struct {
	Code  int    `json:"code"`
	Error string `json:"error"`
}

func (e *testEnv) do(t *testing.T, method, path, body, token string, headers map[string]string) (*httptest.ResponseRecorder, publishedMessage) {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	e.handler.ServeHTTP(recorder, request)
	var decoded publishedMessage
	_ = json.Unmarshal(recorder.Body.Bytes(), &decoded)
	return recorder, decoded
}

func (e *testEnv) doError(t *testing.T, method, path, body, token string, headers map[string]string) (*httptest.ResponseRecorder, ntfyErrorBody) {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	e.handler.ServeHTTP(recorder, request)
	var decoded ntfyErrorBody
	_ = json.Unmarshal(recorder.Body.Bytes(), &decoded)
	return recorder, decoded
}

func (e *testEnv) currentMessages(t *testing.T, topic string) []store.CurrentMessage {
	t.Helper()
	messages, err := e.store.CurrentMessages(context.Background(), topic, 100)
	if err != nil {
		t.Fatalf("查询消息失败: %v", err)
	}
	return messages
}

func TestPublishAliasesAcrossTransports(t *testing.T) {
	env := newTestEnv(t)

	// header 形式与长短别名。
	recorder, msg := env.do(t, http.MethodPost, "/alerts", "构建失败", testAdminToken, map[string]string{
		"X-Title":    "部署通知",
		"X-Priority": "high",
		"X-Tags":     "warning, deploy",
		"X-Click":    "https://example.com/build/1",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("header 发布状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if msg.Title != "部署通知" || msg.Message != "构建失败" || msg.Priority != 4 || msg.Event != model.EventMessage || msg.Topic != "alerts" {
		t.Fatalf("header 发布响应异常: %+v", msg)
	}
	if strings.Join(msg.Tags, ",") != "warning,deploy" || msg.Click != "https://example.com/build/1" {
		t.Fatalf("header 标签/点击异常: %+v", msg)
	}
	if msg.SequenceID != "" {
		t.Fatalf("sequence_id 等于 id 时应省略，得到 %q", msg.SequenceID)
	}
	if msg.Expires != 0 {
		t.Fatalf("默认永久保留时不应返回 expires，得到 %d", msg.Expires)
	}

	// 短别名请求头。
	recorder, msg = env.do(t, http.MethodPut, "/alias", "正文", testAdminToken, map[string]string{
		"t":  "短标题",
		"p":  "min",
		"ta": "a",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("短别名发布状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if msg.Title != "短标题" || msg.Priority != 1 || len(msg.Tags) != 1 || msg.Tags[0] != "a" {
		t.Fatalf("短别名发布响应异常: %+v", msg)
	}

	// JSON 发布。
	recorder, msg = env.do(t, http.MethodPost, "/", `{"topic":"json-topic","title":"JSON 标题","message":"JSON 正文","priority":5,"tags":["x","y"],"icon":"https://example.com/i.png","markdown":true}`, testAdminToken, map[string]string{
		"Content-Type": "application/json",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("JSON 发布状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if msg.Topic != "json-topic" || msg.Title != "JSON 标题" || msg.Priority != 5 || msg.ContentType != model.ContentTypeMarkdown {
		t.Fatalf("JSON 发布响应异常: %+v", msg)
	}

	// GET 查询参数发布。
	recorder, msg = env.do(t, http.MethodGet, "/query-topic/publish?message=hello&title=Hi&priority=urgent&tags=one,two", "", testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("query 发布状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if msg.Topic != "query-topic" || msg.Message != "hello" || msg.Title != "Hi" || msg.Priority != 5 {
		t.Fatalf("query 发布响应异常: %+v", msg)
	}

	// 发布响应与持久化值一致。
	messages := env.currentMessages(t, "alerts")
	if len(messages) != 1 {
		t.Fatalf("alerts 消息数量 = %d，期望 1", len(messages))
	}
	persisted := messages[0].Message
	if persisted.Topic != "alerts" || persisted.Title != "部署通知" || persisted.Message != "构建失败" || persisted.Priority != 4 {
		t.Fatalf("alerts 持久化字段异常: %+v", persisted)
	}
	if strings.Join(persisted.Tags, ",") != "warning,deploy" || persisted.Click != "https://example.com/build/1" {
		t.Fatalf("alerts 持久化标签/点击异常: %+v", persisted)
	}
}

func TestPublishPersistsResponseFields(t *testing.T) {
	env := newTestEnv(t)
	recorder, msg := env.do(t, http.MethodPost, "/persist", "正文", testAdminToken, map[string]string{
		"X-Title":    "标题",
		"X-Priority": "low",
		"X-Tags":     "a,b",
		"X-Click":    "https://example.com/click",
		"X-Icon":     "https://example.com/icon.png",
		"X-Actions":  `view, 打开, https://example.com/open`,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("发布状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	messages := env.currentMessages(t, "persist")
	if len(messages) != 1 {
		t.Fatalf("消息数量 = %d，期望 1", len(messages))
	}
	got := messages[0].Message
	if got.ID != msg.ID || got.Title != "标题" || got.Message != "正文" || got.Priority != 2 {
		t.Fatalf("持久化字段异常: %+v", got)
	}
	if got.Click != "https://example.com/click" || got.Icon != "https://example.com/icon.png" {
		t.Fatalf("持久化链接异常: %+v", got)
	}
	if len(got.Actions) != 1 || got.Actions[0].Label != "打开" {
		t.Fatalf("持久化动作异常: %+v", got.Actions)
	}
}

func TestPublishSequenceUpdate(t *testing.T) {
	env := newTestEnv(t)
	recorder, first := env.do(t, http.MethodPost, "/jobs/job-1", "开始", testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("首次发布状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	recorder, second := env.do(t, http.MethodPut, "/jobs/job-1", "完成", testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("更新发布状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if second.SequenceID != "job-1" {
		t.Fatalf("sequence_id = %q，期望 job-1", second.SequenceID)
	}
	if first.ID == second.ID {
		t.Fatal("更新应产生新的消息 ID")
	}
	messages := env.currentMessages(t, "jobs")
	if len(messages) != 1 || messages[0].Message.ID != second.ID || messages[0].Message.Message != "完成" {
		t.Fatalf("当前投影异常: %+v", messages)
	}
	var eventCount int
	if err := env.store.DB().QueryRow(`SELECT COUNT(*) FROM messages WHERE sequence_id = 'job-1'`).Scan(&eventCount); err != nil {
		t.Fatalf("查询事件数失败: %v", err)
	}
	if eventCount != 2 {
		t.Fatalf("事件数 = %d，期望 2", eventCount)
	}
}

func TestPublishCacheNoSkipsPersistence(t *testing.T) {
	env := newTestEnv(t)
	recorder, msg := env.do(t, http.MethodPost, "/ephemeral", "瞬时", testAdminToken, map[string]string{
		"X-Cache": "no",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("cache=no 状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if msg.ID == "" || msg.Message != "瞬时" || msg.Event != model.EventMessage {
		t.Fatalf("cache=no 响应异常: %+v", msg)
	}
	if messages := env.currentMessages(t, "ephemeral"); len(messages) != 0 {
		t.Fatalf("cache=no 不应写入消息表，得到 %d 条", len(messages))
	}
	var count int
	if err := env.store.DB().QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&count); err != nil {
		t.Fatalf("查询消息数失败: %v", err)
	}
	if count != 0 {
		t.Fatalf("消息表记录数 = %d，期望 0", count)
	}
}

func TestJSONPublishMergesHeaderFields(t *testing.T) {
	env := newTestEnv(t)

	// Apprise 在 JSON 发布时把标题/正文放在 JSON，把优先级、标签、图标、Markdown 放在 X-* 头。
	recorder, msg := env.do(t, http.MethodPost, "/", `{"topic":"apprise","message":"正文"}`, testAdminToken, map[string]string{
		"Content-Type": "application/json",
		"X-Title":      "Apprise 标题",
		"X-Priority":   "high",
		"X-Tags":       "alpha,beta",
		"X-Click":      "https://example.com/click",
		"X-Icon":       "https://example.com/icon.png",
		"X-Markdown":   "yes",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("JSON 发布状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if msg.Title != "Apprise 标题" || msg.Message != "正文" || msg.Priority != 4 {
		t.Fatalf("header 合并后的字段异常: %+v", msg)
	}
	if strings.Join(msg.Tags, ",") != "alpha,beta" || msg.Click != "https://example.com/click" || msg.Icon != "https://example.com/icon.png" {
		t.Fatalf("header 合并后的标签/链接异常: %+v", msg)
	}
	if msg.ContentType != model.ContentTypeMarkdown {
		t.Fatalf("X-Markdown 未生效，content_type = %q", msg.ContentType)
	}
	persisted := env.currentMessages(t, "apprise")
	if len(persisted) != 1 {
		t.Fatalf("消息数量 = %d，期望 1", len(persisted))
	}
	if got := persisted[0].Message; got.Priority != 4 || len(got.Tags) != 2 || got.ContentType != model.ContentTypeMarkdown {
		t.Fatalf("持久化字段未包含 header 值: %+v", got)
	}

	// JSON 中显式出现的字段应覆盖同名 header。
	recorder, msg = env.do(t, http.MethodPost, "/", `{"topic":"apprise","message":"覆盖正文","title":"JSON 标题","priority":5,"tags":["z"],"click":"https://example.com/json"}`, testAdminToken, map[string]string{
		"Content-Type": "application/json",
		"X-Title":      "Header 标题",
		"X-Priority":   "min",
		"X-Tags":       "old",
		"X-Click":      "https://example.com/header",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("JSON 覆盖发布状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if msg.Title != "JSON 标题" || msg.Message != "覆盖正文" || msg.Priority != 5 || strings.Join(msg.Tags, ",") != "z" || msg.Click != "https://example.com/json" {
		t.Fatalf("JSON 未覆盖 header: %+v", msg)
	}

	// JSON 路径同样要拒绝不支持的 X-Delay。
	recorder, body := env.doError(t, http.MethodPost, "/", `{"topic":"apprise","message":"x"}`, testAdminToken, map[string]string{
		"Content-Type": "application/json",
		"X-Delay":      "30m",
	})
	if recorder.Code != http.StatusBadRequest || body.Code != codeDelayUnsupported {
		t.Fatalf("JSON + X-Delay 状态码 = %d，错误码 = %d", recorder.Code, body.Code)
	}
}

func TestJSONPublishKeepsRemoteAttachment(t *testing.T) {
	env := newTestEnv(t)
	recorder, msg := env.do(t, http.MethodPost, "/", `{"topic":"remote","message":"报表","attach":"https://example.com/files/report.pdf","filename":"报表.pdf"}`, testAdminToken, map[string]string{
		"Content-Type": "application/json",
		"X-Priority":   "low",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("远程附件发布状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if msg.Attachment == nil || msg.Attachment.URL != "https://example.com/files/report.pdf" || msg.Attachment.Name != "报表.pdf" {
		t.Fatalf("远程附件未正确合并: %+v", msg.Attachment)
	}
	if msg.Priority != 2 {
		t.Fatalf("优先级 = %d，期望 2", msg.Priority)
	}
}

func TestPublishRejectsInvalidInput(t *testing.T) {
	env := newTestEnv(t)
	tooManyActions := `[{"action":"view","label":"1","url":"https://a.example"},{"action":"view","label":"2","url":"https://b.example"},{"action":"view","label":"3","url":"https://c.example"},{"action":"view","label":"4","url":"https://d.example"}]`
	cases := []struct {
		name    string
		method  string
		path    string
		body    string
		headers map[string]string
		status  int
		code    int
	}{
		{name: "非法主题", method: http.MethodPost, path: "/bad.topic", body: "x", status: http.StatusBadRequest, code: codeTopicInvalid},
		{name: "标题超长", method: http.MethodPost, path: "/alerts", body: "x", headers: map[string]string{"X-Title": strings.Repeat("x", model.MaxTitleBytes+1)}, status: http.StatusBadRequest},
		{name: "优先级非法", method: http.MethodPost, path: "/alerts", body: "x", headers: map[string]string{"X-Priority": "critical"}, status: http.StatusBadRequest, code: codePriorityInvalid},
		{name: "标签超长", method: http.MethodPost, path: "/alerts", body: "x", headers: map[string]string{"X-Tags": strings.Repeat("t", model.MaxTagsBytes+1)}, status: http.StatusBadRequest, code: codeTagsTooLong},
		{name: "图标非法", method: http.MethodPost, path: "/alerts", body: "x", headers: map[string]string{"X-Icon": "ftp://example.com/i.png"}, status: http.StatusBadRequest, code: codeIconInvalid},
		{name: "动作过多", method: http.MethodPost, path: "/", body: `{"topic":"alerts","message":"x","actions":` + tooManyActions + `}`, headers: map[string]string{"Content-Type": "application/json"}, status: http.StatusBadRequest, code: codeActionsInvalid},
		{name: "动作广播", method: http.MethodPost, path: "/alerts", body: "x", headers: map[string]string{"X-Actions": "broadcast, 广播, intent=x"}, status: http.StatusBadRequest, code: codeActionsInvalid},
		{name: "延迟不支持", method: http.MethodPost, path: "/alerts?delay=30m", body: "x", status: http.StatusBadRequest, code: codeDelayUnsupported},
		{name: "邮件不支持", method: http.MethodPost, path: "/", body: `{"topic":"alerts","message":"x","email":"a@example.com"}`, headers: map[string]string{"Content-Type": "application/json"}, status: http.StatusBadRequest, code: codeEmailUnsupported},
		{name: "JSON 非法", method: http.MethodPost, path: "/", body: `{`, headers: map[string]string{"Content-Type": "application/json"}, status: http.StatusBadRequest, code: codeMessageJSONInvalid},
		{name: "JSON 主题缺失", method: http.MethodPost, path: "/", body: `{"message":"x"}`, headers: map[string]string{"Content-Type": "application/json"}, status: http.StatusBadRequest, code: codeTopicInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder, body := env.doError(t, tc.method, tc.path, tc.body, testAdminToken, tc.headers)
			if recorder.Code != tc.status {
				t.Fatalf("状态码 = %d，期望 %d，响应 %s", recorder.Code, tc.status, recorder.Body.String())
			}
			if tc.code != 0 && body.Code != tc.code {
				t.Fatalf("错误码 = %d，期望 %d", body.Code, tc.code)
			}
			if body.Error == "" {
				t.Fatal("错误响应缺少 error 字段")
			}
			if strings.Contains(body.Error, "SELECT") || strings.Contains(body.Error, "sql") {
				t.Fatalf("错误响应泄露内部信息: %s", body.Error)
			}
		})
	}
}

func TestPublishMessageTooLarge(t *testing.T) {
	env := newTestEnv(t)
	recorder, body := env.doError(t, http.MethodPost, "/big", strings.Repeat("x", int(env.cfg.MaxMessageBytes)+10), testAdminToken, nil)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("状态码 = %d，期望 413", recorder.Code)
	}
	if body.Code != codeMessageTooLarge {
		t.Fatalf("错误码 = %d，期望 %d", body.Code, codeMessageTooLarge)
	}
}

func TestPublishAuthorization(t *testing.T) {
	env := newTestEnv(t)

	recorder, _ := env.doError(t, http.MethodPost, "/alerts", "x", "", nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("无凭据状态码 = %d，期望 401", recorder.Code)
	}

	subscribeOnly, _, err := env.auth.CreateToken(context.Background(), auth.CreateTokenInput{
		Name:          "只读",
		Permissions:   []string{auth.PermissionSubscribe},
		TopicPatterns: []string{"*"},
	})
	if err != nil {
		t.Fatalf("创建令牌失败: %v", err)
	}
	recorder, _ = env.doError(t, http.MethodPost, "/alerts", "x", subscribeOnly, nil)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("缺少发布权限状态码 = %d，期望 403", recorder.Code)
	}

	scoped, _, err := env.auth.CreateToken(context.Background(), auth.CreateTokenInput{
		Name:          "限定主题",
		Permissions:   []string{auth.PermissionPublish},
		TopicPatterns: []string{"team*"},
	})
	if err != nil {
		t.Fatalf("创建令牌失败: %v", err)
	}
	recorder, _ = env.doError(t, http.MethodPost, "/other", "x", scoped, nil)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("越权主题状态码 = %d，期望 403", recorder.Code)
	}
	recorder, _ = env.do(t, http.MethodPost, "/team-a", "x", scoped, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("授权主题状态码 = %d，期望 200，响应 %s", recorder.Code, recorder.Body.String())
	}
}

func TestPublishEmptyMessageBecomesTriggered(t *testing.T) {
	env := newTestEnv(t)
	recorder, msg := env.do(t, http.MethodPost, "/empty", "", testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if msg.Message != "triggered" {
		t.Fatalf("空消息应归一为 triggered，得到 %q", msg.Message)
	}
}
