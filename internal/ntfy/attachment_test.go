package ntfy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/config"
)

func (e *testEnv) download(t *testing.T, key, token string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/file/"+key, nil)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	e.files.ServeHTTP(recorder, request)
	return recorder
}

func attachmentKey(t *testing.T, rawURL string) string {
	t.Helper()
	index := strings.Index(rawURL, "/file/")
	if index < 0 {
		t.Fatalf("附件 URL 缺少 /file/ 路径: %q", rawURL)
	}
	return rawURL[index+len("/file/"):]
}

func TestPublishAttachmentRoundTrip(t *testing.T) {
	env := newTestEnv(t)
	content := []byte("attachment-bytes-报告")
	recorder, msg := env.do(t, http.MethodPut, "/files", string(content), testAdminToken, map[string]string{
		"X-Filename": "note.txt",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("上传状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if msg.Attachment == nil {
		t.Fatal("上传响应缺少 attachment")
	}
	if msg.Attachment.Name != "note.txt" || msg.Attachment.Type != "text/plain" || msg.Attachment.Size != int64(len(content)) {
		t.Fatalf("附件元数据异常: %+v", msg.Attachment)
	}
	if msg.Message != "You received a file: note.txt" {
		t.Fatalf("空正文应生成文件提示，得到 %q", msg.Message)
	}
	key := attachmentKey(t, msg.Attachment.URL)
	if key != msg.ID+".txt" {
		t.Fatalf("存储键 = %q，期望 %q", key, msg.ID+".txt")
	}

	sum := sha256.Sum256(content)
	record, err := env.store.AttachmentByKey(context.Background(), key)
	if err != nil {
		t.Fatalf("查询附件记录失败: %v", err)
	}
	if record.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("持久化 SHA-256 = %q，期望 %q", record.SHA256, hex.EncodeToString(sum[:]))
	}
	if record.Topic != "files" {
		t.Fatalf("附件主题 = %q，期望 files", record.Topic)
	}

	download := env.download(t, key, testAdminToken, nil)
	if download.Code != http.StatusOK {
		t.Fatalf("下载状态码 = %d，响应 %s", download.Code, download.Body.String())
	}
	downloaded := download.Body.Bytes()
	if !bytes.Equal(downloaded, content) {
		t.Fatalf("下载字节不一致: %q", downloaded)
	}
	if got := download.Header().Get("Content-Type"); got != "text/plain" {
		t.Fatalf("Content-Type = %q，期望 text/plain", got)
	}
	disposition := download.Header().Get("Content-Disposition")
	if !strings.HasPrefix(disposition, "attachment;") || !strings.Contains(disposition, "filename*=UTF-8''note.txt") {
		t.Fatalf("Content-Disposition = %q", disposition)
	}
}

func TestAttachmentInlinePreviewIsRestricted(t *testing.T) {
	env := newTestEnv(t)
	tests := []struct {
		name        string
		filename    string
		body        string
		contentType string
		inline      bool
	}{
		{name: "SVG 需要下载", filename: "icon.svg", body: `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`, contentType: "image/svg+xml", inline: false},
		{name: "HTML 需要下载", filename: "page.html", body: `<script>alert(1)</script>`, contentType: "text/html", inline: false},
		{name: "PNG 可以预览", filename: "shot.png", body: "\x89PNG\r\n\x1a\n", contentType: "image/png", inline: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder, msg := env.do(t, http.MethodPut, "/files", test.body, testAdminToken, map[string]string{
				"X-Filename": test.filename,
			})
			if recorder.Code != http.StatusOK || msg.Attachment == nil {
				t.Fatalf("上传失败: %d %s", recorder.Code, recorder.Body.String())
			}
			download := env.download(t, attachmentKey(t, msg.Attachment.URL), testAdminToken, nil)
			if download.Code != http.StatusOK {
				t.Fatalf("下载状态码 = %d，响应 %s", download.Code, download.Body.String())
			}
			disposition := download.Header().Get("Content-Disposition")
			wantPrefix := "attachment;"
			if test.inline {
				wantPrefix = "inline;"
			}
			if !strings.HasPrefix(disposition, wantPrefix) {
				t.Fatalf("Content-Disposition = %q，期望前缀 %q", disposition, wantPrefix)
			}
			if got := download.Header().Get("Content-Type"); got != test.contentType {
				t.Fatalf("Content-Type = %q，期望 %q", got, test.contentType)
			}
			if got := download.Header().Get("Content-Security-Policy"); got != "default-src 'none'; sandbox" {
				t.Fatalf("附件缺少 CSP 沙箱，得到 %q", got)
			}
			if got := download.Header().Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
				t.Fatalf("附件缺少同源限制，得到 %q", got)
			}
		})
	}
}

func TestAttachmentDownloadAuthorization(t *testing.T) {
	env := newTestEnv(t)
	_, msg := env.do(t, http.MethodPut, "/files", "secret", testAdminToken, map[string]string{"X-Filename": "a.txt"})
	key := attachmentKey(t, msg.Attachment.URL)

	if recorder := env.download(t, key, "", nil); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("无凭据下载状态码 = %d，期望 401", recorder.Code)
	}
	publishOnly, _, err := env.auth.CreateToken(context.Background(), auth.CreateTokenInput{
		Name: "只写", Permissions: []string{auth.PermissionPublish}, TopicPatterns: []string{"*"},
	})
	if err != nil {
		t.Fatalf("创建令牌失败: %v", err)
	}
	if recorder := env.download(t, key, publishOnly, nil); recorder.Code != http.StatusForbidden {
		t.Fatalf("缺少订阅权限状态码 = %d，期望 403", recorder.Code)
	}
	otherTopic, _, err := env.auth.CreateToken(context.Background(), auth.CreateTokenInput{
		Name: "其他主题", Permissions: []string{auth.PermissionSubscribe}, TopicPatterns: []string{"other*"},
	})
	if err != nil {
		t.Fatalf("创建令牌失败: %v", err)
	}
	if recorder := env.download(t, key, otherTopic, nil); recorder.Code != http.StatusForbidden {
		t.Fatalf("越权主题状态码 = %d，期望 403", recorder.Code)
	}
	scoped, _, err := env.auth.CreateToken(context.Background(), auth.CreateTokenInput{
		Name: "授权主题", Permissions: []string{auth.PermissionSubscribe}, TopicPatterns: []string{"files*"},
	})
	if err != nil {
		t.Fatalf("创建令牌失败: %v", err)
	}
	if recorder := env.download(t, key, scoped, nil); recorder.Code != http.StatusOK {
		t.Fatalf("授权主题状态码 = %d，期望 200，响应 %s", recorder.Code, recorder.Body.String())
	}
}

func TestAttachmentDownloadRangeAndImageInline(t *testing.T) {
	env := newTestEnv(t)
	content := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}
	_, msg := env.do(t, http.MethodPut, "/images", string(content), testAdminToken, map[string]string{
		"X-Filename": "pic.png",
	})
	if msg.Attachment == nil || msg.Attachment.Type != "image/png" {
		t.Fatalf("图片 MIME 异常: %+v", msg.Attachment)
	}
	key := attachmentKey(t, msg.Attachment.URL)

	full := env.download(t, key, testAdminToken, nil)
	if full.Code != http.StatusOK {
		t.Fatalf("完整下载状态码 = %d", full.Code)
	}
	if !strings.HasPrefix(full.Header().Get("Content-Disposition"), "inline;") {
		t.Fatalf("图片应内联预览，Content-Disposition = %q", full.Header().Get("Content-Disposition"))
	}
	if got := full.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q，期望 image/png", got)
	}

	partial := env.download(t, key, testAdminToken, map[string]string{"Range": "bytes=0-3"})
	if partial.Code != http.StatusPartialContent {
		t.Fatalf("Range 状态码 = %d，期望 206", partial.Code)
	}
	if !bytes.Equal(partial.Body.Bytes(), content[:4]) {
		t.Fatalf("Range 内容 = %v，期望 %v", partial.Body.Bytes(), content[:4])
	}
}

func TestAttachmentHTMLForcedDownload(t *testing.T) {
	env := newTestEnv(t)
	content := []byte("<script>alert(1)</script>")
	_, msg := env.do(t, http.MethodPut, "/html", string(content), testAdminToken, map[string]string{
		"X-Filename": "x.html",
	})
	key := attachmentKey(t, msg.Attachment.URL)
	download := env.download(t, key, testAdminToken, nil)
	if !strings.HasPrefix(download.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("HTML 附件必须强制下载，Content-Disposition = %q", download.Header().Get("Content-Disposition"))
	}
	if got := download.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Fatalf("Content-Type = %q，期望 text/html", got)
	}
}

func TestPublishAttachmentTooLargeLeavesNoFile(t *testing.T) {
	env := newTestEnvWith(t, func(cfg *config.Config) {
		cfg.MaxAttachmentBytes = 8
	})
	recorder, body := env.doError(t, http.MethodPut, "/files", strings.Repeat("x", 64), testAdminToken, map[string]string{
		"X-Filename": "big.txt",
	})
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限状态码 = %d，期望 413，响应 %s", recorder.Code, recorder.Body.String())
	}
	if body.Code != codeAttachmentTooLarge {
		t.Fatalf("错误码 = %d，期望 %d", body.Code, codeAttachmentTooLarge)
	}
	entries, err := os.ReadDir(env.cfg.AttachmentsDir())
	if err != nil {
		t.Fatalf("读取附件目录失败: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("超限上传不应残留文件，得到 %d 个", len(entries))
	}
	if messages := env.currentMessages(t, "files"); len(messages) != 0 {
		t.Fatalf("超限上传不应写消息，得到 %d 条", len(messages))
	}
}

func TestPublishLocalAttachmentRequiresCache(t *testing.T) {
	env := newTestEnv(t)
	recorder, body := env.doError(t, http.MethodPut, "/files", "x", testAdminToken, map[string]string{
		"X-Filename": "a.txt",
		"X-Cache":    "no",
	})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("cache=no 附件状态码 = %d，期望 400", recorder.Code)
	}
	if body.Code != codeInvalidRequest {
		t.Fatalf("错误码 = %d，期望 %d", body.Code, codeInvalidRequest)
	}
}

func TestPublishJSONFilenameWithoutAttachRejected(t *testing.T) {
	env := newTestEnv(t)
	recorder, body := env.doError(t, http.MethodPost, "/", `{"topic":"files","message":"x","filename":"a.png"}`, testAdminToken, map[string]string{
		"Content-Type": "application/json",
	})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("状态码 = %d，期望 400", recorder.Code)
	}
	if body.Code != codeAttachmentsUnsupported {
		t.Fatalf("错误码 = %d，期望 %d", body.Code, codeAttachmentsUnsupported)
	}
}

func TestPublishAttachmentRollsBackFileOnDatabaseFailure(t *testing.T) {
	env := newTestEnv(t)
	if _, err := env.store.DB().Exec(`CREATE TRIGGER fail_attachment BEFORE INSERT ON attachments BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatalf("创建失败触发器失败: %v", err)
	}
	recorder, _ := env.doError(t, http.MethodPut, "/files", "data", testAdminToken, map[string]string{
		"X-Filename": "a.txt",
	})
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("数据库失败状态码 = %d，期望 500，响应 %s", recorder.Code, recorder.Body.String())
	}
	entries, err := os.ReadDir(env.cfg.AttachmentsDir())
	if err != nil {
		t.Fatalf("读取附件目录失败: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("数据库失败后不应残留附件文件，得到 %d 个", len(entries))
	}
	if messages := env.currentMessages(t, "files"); len(messages) != 0 {
		t.Fatalf("数据库失败后不应写消息，得到 %d 条", len(messages))
	}
}

func TestPublishJSONActionsRoundTrip(t *testing.T) {
	env := newTestEnv(t)
	body := `{"topic":"actions","message":"x","actions":[{"action":"view","label":"打开","url":"https://example.com/x"},{"action":"copy","label":"复制","value":"abc"}]}`
	recorder, msg := env.do(t, http.MethodPost, "/", body, testAdminToken, map[string]string{
		"Content-Type": "application/json",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if len(msg.Actions) != 2 || msg.Actions[0].Label != "打开" || msg.Actions[1].Value != "abc" {
		t.Fatalf("JSON actions 响应异常: %+v", msg.Actions)
	}
	persisted := env.currentMessages(t, "actions")
	if len(persisted) != 1 || len(persisted[0].Message.Actions) != 2 || persisted[0].Message.Actions[1].Value != "abc" {
		t.Fatalf("JSON actions 未 round-trip: %+v", persisted)
	}
}

func TestPublishAttachmentTotalQuota(t *testing.T) {
	env := newTestEnvWith(t, func(cfg *config.Config) {
		cfg.MaxTotalAttachmentBytes = 10
	})
	recorder, first := env.do(t, http.MethodPut, "/files", "123456", testAdminToken, map[string]string{
		"X-Filename": "a.txt",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("首次上传状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	recorder, body := env.doError(t, http.MethodPut, "/files", "abcdef", testAdminToken, map[string]string{
		"X-Filename": "b.txt",
	})
	if recorder.Code != http.StatusRequestEntityTooLarge || body.Code != codeAttachmentQuotaExceeded {
		t.Fatalf("超配额响应 = %d/%d，期望 413/%d", recorder.Code, body.Code, codeAttachmentQuotaExceeded)
	}
	entries, err := os.ReadDir(env.cfg.AttachmentsDir())
	if err != nil {
		t.Fatalf("读取附件目录失败: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("超配额上传不应残留文件，得到 %d 个", len(entries))
	}
	if messages := env.currentMessages(t, "files"); len(messages) != 1 {
		t.Fatalf("超配额上传不应写消息，得到 %d 条", len(messages))
	}

	recorder, _ = env.do(t, http.MethodDelete, "/files/"+first.ID, "", testAdminToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("删除首条消息状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	recorder, _ = env.do(t, http.MethodPut, "/files", "654321", testAdminToken, map[string]string{
		"X-Filename": "c.txt",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("释放配额后上传状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
}

func TestPublishRemoteAttachmentRoundTrip(t *testing.T) {
	env := newTestEnv(t)
	recorder, msg := env.do(t, http.MethodPost, "/remote", "远程文件", testAdminToken, map[string]string{
		"X-Attach":   "https://example.com/pic.png",
		"X-Filename": "pic.png",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，响应 %s", recorder.Code, recorder.Body.String())
	}
	if msg.Attachment == nil || msg.Attachment.URL != "https://example.com/pic.png" || msg.Attachment.Name != "pic.png" {
		t.Fatalf("远程附件响应异常: %+v", msg.Attachment)
	}
	messages := env.currentMessages(t, "remote")
	if len(messages) != 1 || messages[0].Message.Attachment == nil || messages[0].Message.Attachment.URL != "https://example.com/pic.png" {
		t.Fatalf("远程附件未 round-trip: %+v", messages)
	}
}
