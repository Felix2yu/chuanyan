package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/secret"
	"github.com/Felix2yu/chuanyan/internal/store"
)

type fixture struct {
	st      *store.Store
	service *message.Service
	engine  *Engine
	cipher  *secret.Cipher
	logger  *slog.Logger
}

func newFixture(t *testing.T, options ...Option) *fixture {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "chuanyan.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	cipher, err := secret.NewCipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatalf("创建加密器失败: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	service := message.New(st, 0, nil)
	engine := New(st, cipher, service, logger, options...)
	service.SetObserver(engine)
	return &fixture{st: st, service: service, engine: engine, cipher: cipher, logger: logger}
}

func (f *fixture) start(t *testing.T, engine *Engine) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		engine.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func (f *fixture) createRule(t *testing.T, input store.RuleInput) store.Rule {
	t.Helper()
	id, err := f.st.CreateRule(context.Background(), input, time.Now().Unix())
	if err != nil {
		t.Fatalf("创建规则失败: %v", err)
	}
	rule, err := f.st.GetRule(context.Background(), id)
	if err != nil {
		t.Fatalf("读取规则失败: %v", err)
	}
	return *rule
}

func webhookRule(url string) store.RuleInput {
	return store.RuleInput{
		Name:          "webhook",
		Enabled:       true,
		SourcePattern: "alerts",
		MinPriority:   1,
		ActionType:    "webhook",
		WebhookURL:    url,
		Method:        http.MethodPost,
	}
}

func listDeliveries(t *testing.T, st *store.Store) []store.Delivery {
	t.Helper()
	deliveries, err := st.ListDeliveries(context.Background(), store.DeliveryFilter{Limit: 100})
	if err != nil {
		t.Fatalf("查询投递记录失败: %v", err)
	}
	return deliveries
}

func waitForDelivery(t *testing.T, st *store.Store, messageID string, match func(store.Delivery) bool) store.Delivery {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		for _, delivery := range listDeliveries(t, st) {
			if delivery.MessageID == messageID && match(delivery) {
				return delivery
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待消息 %s 的投递状态超时", messageID)
	return store.Delivery{}
}

func publishAlert(t *testing.T, f *fixture) model.Message {
	t.Helper()
	msg, err := f.service.Publish(context.Background(), message.PublishInput{
		Topic:     "alerts",
		Title:     "磁盘告警",
		Message:   "磁盘使用率 95%",
		Priority:  5,
		Tags:      []string{"critical", "disk"},
		Cacheable: true,
	})
	if err != nil {
		t.Fatalf("发布消息失败: %v", err)
	}
	return msg
}

func TestMatches(t *testing.T) {
	rule := store.Rule{
		ID:            7,
		Enabled:       true,
		SourcePattern: "build-*",
		MinPriority:   3,
		RequiredTags:  []string{"critical", "ci"},
	}
	if matched, reason := Matches(rule, Candidate{Topic: "build-42", Priority: 4, Tags: []string{"ci", "critical"}}); !matched {
		t.Fatalf("应匹配，原因: %s", reason)
	}
	cases := []struct {
		name      string
		candidate Candidate
	}{
		{"来源主题", Candidate{Topic: "deploy", Priority: 5, Tags: []string{"ci", "critical"}}},
		{"优先级", Candidate{Topic: "build-42", Priority: 2, Tags: []string{"ci", "critical"}}},
		{"标签", Candidate{Topic: "build-42", Priority: 5, Tags: []string{"ci"}}},
		{"深度", Candidate{Topic: "build-42", Priority: 5, Tags: []string{"ci", "critical"}, BridgeDepth: MaxDepth}},
		{"规则路径", Candidate{Topic: "build-42", Priority: 5, Tags: []string{"ci", "critical"}, BridgePath: []int64{7}}},
	}
	for _, testCase := range cases {
		if matched, _ := Matches(rule, testCase.candidate); matched {
			t.Fatalf("%s 条件不应匹配", testCase.name)
		}
	}
	disabled := rule
	disabled.Enabled = false
	if matched, _ := Matches(disabled, Candidate{Topic: "build-42", Priority: 5, Tags: []string{"ci", "critical"}}); matched {
		t.Fatal("停用规则不应匹配")
	}
}

func TestPublishDoesNotWaitForSlowWebhook(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t)
	f.start(t, f.engine)
	f.createRule(t, webhookRule(server.URL))

	started := time.Now()
	msg := publishAlert(t, f)
	elapsed := time.Since(started)
	if elapsed > 200*time.Millisecond {
		t.Fatalf("发布耗时 %v，不应等待 Webhook", elapsed)
	}
	delivery := waitForDelivery(t, f.st, msg.ID, func(d store.Delivery) bool { return d.Status == "success" })
	if delivery.Attempts != 1 || calls.Load() != 1 {
		t.Fatalf("投递结果异常: %+v，调用次数 %d", delivery, calls.Load())
	}
}

func TestRetryThenDead(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "upstream exploded")
	}))
	defer server.Close()

	f := newFixture(t,
		WithMaxAttempts(2),
		WithRetryBackoff(time.Second, time.Second),
		WithSweepInterval(20*time.Millisecond))
	f.start(t, f.engine)
	f.createRule(t, webhookRule(server.URL))

	msg := publishAlert(t, f)
	delivery := waitForDelivery(t, f.st, msg.ID, func(d store.Delivery) bool { return d.Status == "dead" })
	if delivery.Attempts != 2 || delivery.MaxAttempts != 2 {
		t.Fatalf("尝试次数异常: %+v", delivery)
	}
	if delivery.LastHTTPStatus == nil || *delivery.LastHTTPStatus != http.StatusBadGateway {
		t.Fatalf("最近状态码异常: %+v", delivery)
	}
	if !strings.Contains(delivery.LastError, "HTTP 502") {
		t.Fatalf("错误摘要 = %q", delivery.LastError)
	}
	if calls.Load() != 2 {
		t.Fatalf("Webhook 调用次数 = %d，期望 2", calls.Load())
	}
}

func TestTimeoutProducesRetry(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t,
		WithHTTPTimeout(50*time.Millisecond),
		WithRetryBackoff(time.Second, time.Second),
		WithSweepInterval(20*time.Millisecond))
	f.start(t, f.engine)
	f.createRule(t, webhookRule(server.URL))

	msg := publishAlert(t, f)
	delivery := waitForDelivery(t, f.st, msg.ID, func(d store.Delivery) bool { return d.Status == "retry" })
	if delivery.LastError != "请求超时" {
		t.Fatalf("错误摘要 = %q", delivery.LastError)
	}
}

func TestRestartRecoveryFromPendingDelivery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t)
	f.createRule(t, webhookRule(server.URL))
	msg := publishAlert(t, f)

	deliveries := listDeliveries(t, f.st)
	if len(deliveries) != 1 || deliveries[0].Status != "pending" {
		t.Fatalf("重启前投递状态异常: %+v", deliveries)
	}

	restarted := New(f.st, f.cipher, f.service, f.logger, WithSweepInterval(20*time.Millisecond))
	f.service.SetObserver(restarted)
	f.start(t, restarted)
	waitForDelivery(t, f.st, msg.ID, func(d store.Delivery) bool { return d.Status == "success" })
}

func TestManualRetryAfterDead(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t, WithMaxAttempts(1), WithSweepInterval(time.Hour))
	f.start(t, f.engine)
	f.createRule(t, webhookRule(server.URL))

	msg := publishAlert(t, f)
	dead := waitForDelivery(t, f.st, msg.ID, func(d store.Delivery) bool { return d.Status == "dead" })

	if err := f.st.RetryDelivery(context.Background(), dead.ID, time.Now().Unix()); err != nil {
		t.Fatalf("重置投递失败: %v", err)
	}
	if err := f.engine.RetryNow(context.Background(), dead.ID); err != nil {
		t.Fatalf("立即重试失败: %v", err)
	}
	waitForDelivery(t, f.st, msg.ID, func(d store.Delivery) bool { return d.Status == "success" })
	if calls.Load() != 2 {
		t.Fatalf("Webhook 调用次数 = %d，期望 2", calls.Load())
	}
}

func TestLoopProtectionStopsAtRulePath(t *testing.T) {
	f := newFixture(t)
	f.start(t, f.engine)
	f.createRule(t, store.RuleInput{
		Name:          "a-to-b",
		Enabled:       true,
		SourcePattern: "a",
		MinPriority:   1,
		ActionType:    "topic",
		TargetTopic:   "b",
	})
	f.createRule(t, store.RuleInput{
		Name:          "b-to-a",
		Enabled:       true,
		SourcePattern: "b",
		MinPriority:   1,
		ActionType:    "topic",
		TargetTopic:   "a",
	})
	if _, err := f.service.Publish(context.Background(), message.PublishInput{
		Topic: "a", Message: "start", Priority: 3, Cacheable: true,
	}); err != nil {
		t.Fatalf("发布消息失败: %v", err)
	}

	// 静默窗口取 1s：并发跑全量测试时 worker 可能排队超过 300ms，
	// 窗口太短会提前判定“已收敛”，把在途转发算漏。
	var lastCount int
	lastChange := time.Now()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		var count, maxDepth int
		if err := f.st.DB().QueryRow(`SELECT COUNT(*), COALESCE(MAX(bridge_depth), 0) FROM messages`).
			Scan(&count, &maxDepth); err != nil {
			t.Fatalf("统计消息失败: %v", err)
		}
		if count != lastCount {
			lastCount = count
			lastChange = time.Now()
		} else if time.Since(lastChange) > time.Second {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	var count, maxDepth int
	if err := f.st.DB().QueryRow(`SELECT COUNT(*), COALESCE(MAX(bridge_depth), 0) FROM messages`).
		Scan(&count, &maxDepth); err != nil {
		t.Fatalf("统计消息失败: %v", err)
	}
	if count != 3 {
		t.Fatalf("消息数量 = %d，期望 3（原消息 + 两次转发）", count)
	}
	if maxDepth > MaxDepth {
		t.Fatalf("最大桥接深度 = %d", maxDepth)
	}
}

func TestTopicForwardingPreservesMetadata(t *testing.T) {
	f := newFixture(t)
	f.start(t, f.engine)
	rule := f.createRule(t, store.RuleInput{
		Name:          "forward",
		Enabled:       true,
		SourcePattern: "in",
		MinPriority:   1,
		ActionType:    "topic",
		TargetTopic:   "out",
	})
	attachment := &model.Attachment{Name: "report.txt", URL: "https://example.com/report.txt"}
	source, err := f.service.Publish(context.Background(), message.PublishInput{
		Topic:      "in",
		Title:      "周报",
		Message:    "见附件",
		Priority:   4,
		Tags:       []string{"report"},
		Attachment: attachment,
		Cacheable:  true,
	})
	if err != nil {
		t.Fatalf("发布消息失败: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	var forwarded *store.MessageListItem
	for time.Now().Before(deadline) {
		page, err := f.st.QueryMessages(context.Background(), store.MessageFilter{Topic: "out"})
		if err != nil {
			t.Fatalf("查询消息失败: %v", err)
		}
		if len(page.Items) > 0 {
			forwarded = &page.Items[0]
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if forwarded == nil {
		t.Fatal("未收到转发消息")
	}
	if forwarded.Message.Title != "周报" || forwarded.Message.Message != "见附件" ||
		forwarded.Message.Priority != 4 || len(forwarded.Message.Tags) != 1 ||
		forwarded.Message.Attachment == nil || forwarded.Message.Attachment.URL != attachment.URL {
		t.Fatalf("转发内容异常: %+v", forwarded.Message)
	}
	detail, err := f.st.MessageDetailByID(context.Background(), forwarded.Message.ID, 0)
	if err != nil {
		t.Fatalf("查询转发详情失败: %v", err)
	}
	if detail.BridgeDepth != 1 || len(detail.BridgePath) != 1 || detail.BridgePath[0] != rule.ID {
		t.Fatalf("桥接元数据异常: depth=%d path=%v", detail.BridgeDepth, detail.BridgePath)
	}
	if detail.RootMessageID != source.ID {
		t.Fatalf("根消息 = %q，期望 %q", detail.RootMessageID, source.ID)
	}
}

func TestIdempotentDelivery(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t)
	f.start(t, f.engine)
	f.createRule(t, webhookRule(server.URL))

	msg, err := f.service.Publish(context.Background(), message.PublishInput{
		ID:        "fixedmessageid",
		Topic:     "alerts",
		Message:   "只投递一次",
		Priority:  3,
		Cacheable: true,
	})
	if err != nil {
		t.Fatalf("发布消息失败: %v", err)
	}
	waitForDelivery(t, f.st, msg.ID, func(d store.Delivery) bool { return d.Status == "success" })
	f.engine.Published(context.Background(), message.PublishInput{Topic: "alerts", Cacheable: true}, msg)
	time.Sleep(100 * time.Millisecond)

	deliveries := listDeliveries(t, f.st)
	if len(deliveries) != 1 {
		t.Fatalf("投递记录数量 = %d，期望 1", len(deliveries))
	}
	if calls.Load() != 1 {
		t.Fatalf("Webhook 调用次数 = %d，期望 1", calls.Load())
	}
}

func TestCacheNoExecutesWithoutDeliveryRecord(t *testing.T) {
	called := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case called <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t)
	f.start(t, f.engine)
	f.createRule(t, webhookRule(server.URL))

	if _, err := f.service.Publish(context.Background(), message.PublishInput{
		Topic:     "alerts",
		Message:   "不缓存",
		Priority:  3,
		Cacheable: false,
	}); err != nil {
		t.Fatalf("发布消息失败: %v", err)
	}
	select {
	case <-called:
	case <-time.After(3 * time.Second):
		t.Fatal("未执行即时投递")
	}
	time.Sleep(100 * time.Millisecond)
	if deliveries := listDeliveries(t, f.st); len(deliveries) != 0 {
		t.Fatalf("cache=no 不应创建投递记录: %+v", deliveries)
	}
}

func TestEncryptedHeadersAreDecryptedAndNeverStoredInPlaintext(t *testing.T) {
	received := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t)
	f.start(t, f.engine)
	encrypted, err := f.cipher.Encrypt(`{"X-Secret":"s3cr3t","Authorization":"Bearer abc"}`)
	if err != nil {
		t.Fatalf("加密请求头失败: %v", err)
	}
	rule := f.createRule(t, store.RuleInput{
		Name:          "signed",
		Enabled:       true,
		SourcePattern: "alerts",
		MinPriority:   1,
		ActionType:    "webhook",
		WebhookURL:    server.URL,
		Method:        http.MethodPost,
		HeadersEnc:    &encrypted,
	})
	msg := publishAlert(t, f)
	waitForDelivery(t, f.st, msg.ID, func(d store.Delivery) bool { return d.Status == "success" })

	select {
	case headers := <-received:
		if headers.Get("X-Secret") != "s3cr3t" || headers.Get("Authorization") != "Bearer abc" {
			t.Fatalf("解密后的请求头异常: %v", headers)
		}
		if headers.Get("Idempotency-Key") != SessionKey(rule.ID, msg.ID) {
			t.Fatalf("幂等键 = %q", headers.Get("Idempotency-Key"))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Webhook 未收到请求")
	}

	var raw string
	if err := f.st.DB().QueryRow(`SELECT headers_enc FROM rules WHERE id = ?`, rule.ID).Scan(&raw); err != nil {
		t.Fatalf("读取请求头密文失败: %v", err)
	}
	if strings.Contains(raw, "s3cr3t") || strings.Contains(raw, "Bearer abc") || strings.Contains(raw, "X-Secret") {
		t.Fatalf("数据库保存了明文请求头: %q", raw)
	}
}

type capturedRequest struct {
	header http.Header
	body   []byte
}

func TestWebhookHMACSignatureEndToEnd(t *testing.T) {
	received := make(chan capturedRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- capturedRequest{header: r.Header.Clone(), body: body}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t)
	f.start(t, f.engine)
	secret := "signing-secret-with-32-characters"
	encrypted, err := f.cipher.Encrypt(secret)
	if err != nil {
		t.Fatalf("加密签名密钥失败: %v", err)
	}
	input := webhookRule(server.URL)
	input.SigningSecretEnc = &encrypted
	rule := f.createRule(t, input)
	msg := publishAlert(t, f)
	waitForDelivery(t, f.st, msg.ID, func(d store.Delivery) bool { return d.Status == "success" })

	select {
	case got := <-received:
		ts := got.header.Get(TimestampHeader)
		sig := got.header.Get(SignatureHeader)
		if err := VerifyWebhookSignature(secret, sig, ts, got.body, time.Now(), 0); err != nil {
			t.Fatalf("接收端验签失败: %v; ts=%s sig=%s", err, ts, sig)
		}
		if err := VerifyWebhookSignature("wrong-secret-with-32-characters!", sig, ts, got.body, time.Now(), 0); err == nil {
			t.Fatal("错误密钥竟然验签通过")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Webhook 未收到请求")
	}

	var raw string
	if err := f.st.DB().QueryRow(`SELECT signing_secret_enc FROM rules WHERE id = ?`, rule.ID).Scan(&raw); err != nil {
		t.Fatalf("读取签名密钥密文失败: %v", err)
	}
	if strings.Contains(raw, secret) {
		t.Fatalf("数据库保存了明文签名密钥: %q", raw)
	}
	if !f.mustGetRule(t, rule.ID).HasSigningSecret {
		t.Fatal("规则未标记已配置签名密钥")
	}
}

func (f *fixture) mustGetRule(t *testing.T, id int64) store.Rule {
	t.Helper()
	rule, err := f.st.GetRule(context.Background(), id)
	if err != nil {
		t.Fatalf("读取规则失败: %v", err)
	}
	return *rule
}

func TestWebhookWithoutSecretSendsNoSignatureHeaders(t *testing.T) {
	received := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t)
	f.start(t, f.engine)
	f.createRule(t, webhookRule(server.URL))
	msg := publishAlert(t, f)
	waitForDelivery(t, f.st, msg.ID, func(d store.Delivery) bool { return d.Status == "success" })

	select {
	case headers := <-received:
		if headers.Get(SignatureHeader) != "" || headers.Get(TimestampHeader) != "" {
			t.Fatalf("未配置密钥却发送了签名头: %v", headers)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Webhook 未收到请求")
	}
}

func TestWebhookSignatureCoversOnlySentBody(t *testing.T) {
	received := make(chan capturedRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- capturedRequest{header: r.Header.Clone(), body: body}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t)
	f.start(t, f.engine)
	secret := "get-method-signing-secret-key!"
	encrypted, err := f.cipher.Encrypt(secret)
	if err != nil {
		t.Fatalf("加密签名密钥失败: %v", err)
	}
	input := webhookRule(server.URL)
	input.Method = http.MethodGet
	input.SigningSecretEnc = &encrypted
	f.createRule(t, input)
	msg := publishAlert(t, f)
	waitForDelivery(t, f.st, msg.ID, func(d store.Delivery) bool { return d.Status == "success" })

	select {
	case got := <-received:
		if len(got.body) != 0 {
			t.Fatalf("GET 请求不应携带 body: %q", got.body)
		}
		if err := VerifyWebhookSignature(secret, got.header.Get(SignatureHeader), got.header.Get(TimestampHeader), nil, time.Now(), 0); err != nil {
			t.Fatalf("GET 空 body 验签失败: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Webhook 未收到请求")
	}
}

func TestWebhookWithMissingSecretFailsClosed(t *testing.T) {
	called := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t)
	f.createRule(t, webhookRule(server.URL))
	if _, err := f.st.DB().Exec(`UPDATE rules SET signing_secret_enc = ? WHERE id = 1`, "not-a-valid-ciphertext"); err != nil {
		t.Fatalf("写入损坏密文失败: %v", err)
	}
	// 直接调用投递路径，避免 worker 重试造成噪声。
	result := f.engine.deliver(context.Background(), job{rule: f.mustGetRule(t, 1)})
	if result.success || !strings.Contains(result.summary, "解密规则签名密钥失败") {
		t.Fatalf("损坏密钥未失败关闭: %+v", result)
	}
	select {
	case <-called:
		t.Fatal("密钥损坏时不应发出请求")
	default:
	}
}

func TestTestTargetTopicDoesNotPublish(t *testing.T) {
	f := newFixture(t)
	rule := f.createRule(t, store.RuleInput{
		Name:          "forward",
		Enabled:       true,
		SourcePattern: "alerts",
		MinPriority:   1,
		ActionType:    "topic",
		TargetTopic:   "digest",
	})

	result := f.engine.TestTarget(context.Background(), rule)
	if !result.Success {
		t.Fatalf("主题目标测试应成功: %+v", result)
	}
	items, err := f.st.CurrentMessages(context.Background(), "digest", 10)
	if err != nil {
		t.Fatalf("查询目标主题失败: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("测试目标不应写入目标主题，实际 %d 条", len(items))
	}
}

func TestWebhookDoesNotFollowRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/internal", http.StatusFound)
	}))
	defer target.Close()

	f := newFixture(t)
	rule := f.createRule(t, webhookRule(target.URL))
	result := f.engine.TestTarget(context.Background(), rule)
	if result.Success {
		t.Fatal("跟随重定向的请求不应被视为成功")
	}
	if result.StatusCode != http.StatusFound {
		t.Fatalf("状态码 = %d，期望 302（未跟随）", result.StatusCode)
	}
}

func TestAppriseDeliveryPayload(t *testing.T) {
	var captured []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	f := newFixture(t)
	rule := f.createRule(t, store.RuleInput{
		Name: "to-apprise", Enabled: true, SourcePattern: "alerts", MinPriority: 1,
		ActionType: "apprise", WebhookURL: server.URL,
	})
	result := f.engine.TestTarget(context.Background(), rule)
	if !result.Success {
		t.Fatalf("Apprise 投递应成功: %+v", result)
	}
	var payload map[string]any
	if err := json.Unmarshal(captured, &payload); err != nil {
		t.Fatalf("解析负载失败: %v", err)
	}
	if payload["title"] != "传言规则测试" || payload["body"] != "这是一条来自传言的规则测试消息" || payload["type"] != "info" {
		t.Fatalf("Apprise 负载异常: %+v", payload)
	}
}

func TestAppriseNotifyTypeMapping(t *testing.T) {
	cases := map[int]string{1: "info", 3: "info", 4: "warning", 5: "failure"}
	for priority, want := range cases {
		if got := appriseNotifyType(priority); got != want {
			t.Fatalf("priority %d → %s，期望 %s", priority, got, want)
		}
	}
}
