package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Felix2yu/chuanyan/internal/auth"
	"github.com/Felix2yu/chuanyan/internal/message"
	"github.com/Felix2yu/chuanyan/internal/model"
	"github.com/Felix2yu/chuanyan/internal/secret"
	"github.com/Felix2yu/chuanyan/internal/store"
)

const (
	defaultWorkers       = 4
	defaultQueueSize     = 256
	defaultHTTPTimeout   = 10 * time.Second
	defaultBackoffBase   = 30 * time.Second
	defaultBackoffMax    = time.Hour
	defaultSweepInterval = 5 * time.Second
	defaultMaxAttempts   = 5
	errorSummaryLimit    = 512
)

// Publisher 是规则执行器调用内部发布用例的接口。
type Publisher interface {
	Publish(ctx context.Context, input message.PublishInput) (model.Message, error)
}

// TestResult 是一次规则目标测试的结果。
type TestResult struct {
	Success    bool
	StatusCode int
	Error      string
}

// Option 定制规则执行器。
type Option func(*Engine)

// WithHTTPTimeout 设置单次 Webhook 请求超时。
func WithHTTPTimeout(timeout time.Duration) Option {
	return func(e *Engine) {
		if timeout > 0 {
			e.timeout = timeout
		}
	}
}

// WithRetryBackoff 设置指数退避的起始与上限。
func WithRetryBackoff(base, max time.Duration) Option {
	return func(e *Engine) {
		if base > 0 {
			e.backoffBase = base
		}
		if max > 0 {
			e.backoffMax = max
		}
	}
}

// WithSweepInterval 设置到期投递扫描间隔。
func WithSweepInterval(interval time.Duration) Option {
	return func(e *Engine) {
		if interval > 0 {
			e.sweepInterval = interval
		}
	}
}

// WithWorkers 设置并发投递 worker 数量。
func WithWorkers(workers int) Option {
	return func(e *Engine) {
		if workers > 0 {
			e.workers = workers
		}
	}
}

// WithMaxAttempts 设置持久消息的最大尝试次数。
func WithMaxAttempts(attempts int) Option {
	return func(e *Engine) {
		if attempts > 0 {
			e.maxAttempts = attempts
		}
	}
}

// Engine 匹配规则并把投递任务交给有界 worker 池。
type Engine struct {
	store     *store.Store
	cipher    *secret.Cipher
	publisher Publisher
	logger    *slog.Logger

	client        *http.Client
	timeout       time.Duration
	backoffBase   time.Duration
	backoffMax    time.Duration
	sweepInterval time.Duration
	workers       int
	maxAttempts   int
	now           func() time.Time

	queue chan job

	mu     sync.Mutex
	active map[int64]bool
	wg     sync.WaitGroup
}

type job struct {
	deliveryID    int64
	rule          store.Rule
	msg           model.Message
	originTokenID int64
	originName    string
	depth         int
	path          []int64
	rootID        string
	attempts      int
	maxAttempts   int
	persistence   bool
	test          bool
}

type deliveryResult struct {
	success    bool
	statusCode int
	summary    string
}

// New 创建规则执行器。
func New(st *store.Store, cipher *secret.Cipher, publisher Publisher, logger *slog.Logger, options ...Option) *Engine {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	engine := &Engine{
		store:         st,
		cipher:        cipher,
		publisher:     publisher,
		logger:        logger,
		timeout:       defaultHTTPTimeout,
		backoffBase:   defaultBackoffBase,
		backoffMax:    defaultBackoffMax,
		sweepInterval: defaultSweepInterval,
		workers:       defaultWorkers,
		maxAttempts:   defaultMaxAttempts,
		now:           time.Now,
		queue:         make(chan job, defaultQueueSize),
		active:        make(map[int64]bool),
	}
	for _, option := range options {
		option(engine)
	}
	// 不跟随重定向：301/302 会把 body 丢掉并降低成一个 GET，签名与幂等键随之失效；
	// 同时避免管理员配置的 URL 被导向内网。与动作客户端保持一致。
	engine.client = &http.Client{
		Timeout: engine.timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return engine
}

// Published 实现 message.Observer：发布响应返回后异步匹配与投递。
func (e *Engine) Published(ctx context.Context, input message.PublishInput, msg model.Message) {
	rules, err := e.store.ListRules(ctx)
	if err != nil {
		e.logger.Error("查询规则失败", "err", err)
		return
	}
	if len(rules) == 0 {
		return
	}
	rootID := input.RootMessageID
	if rootID == "" {
		rootID = msg.ID
	}
	originName := ""
	if input.OriginTokenID > 0 {
		name, err := e.store.TokenName(ctx, input.OriginTokenID)
		if err == nil {
			originName = name
		}
	}
	now := e.now().Unix()
	for _, rule := range rules {
		if matched, _ := Matches(rule, Candidate{
			Topic:       msg.Topic,
			Priority:    msg.Priority,
			Tags:        msg.Tags,
			BridgeDepth: input.BridgeDepth,
			BridgePath:  input.BridgePath,
		}); !matched {
			continue
		}
		base := job{
			rule:          rule,
			msg:           msg,
			originTokenID: input.OriginTokenID,
			originName:    originName,
			depth:         input.BridgeDepth,
			path:          input.BridgePath,
			rootID:        rootID,
			attempts:      0,
			maxAttempts:   e.maxAttempts,
			persistence:   input.Cacheable,
		}
		if !input.Cacheable {
			base.maxAttempts = 1
			e.enqueue(base)
			continue
		}
		id, _, created, err := e.store.EnsureDelivery(ctx, rule.ID, msg.ID, e.maxAttempts,
			SessionKey(rule.ID, msg.ID), now)
		if err != nil {
			e.logger.Error("创建投递记录失败", "rule_id", rule.ID, "err", err)
			continue
		}
		if !created {
			continue
		}
		base.deliveryID = id
		if !e.enqueueActive(base) {
			e.logger.Warn("投递队列已满，等待定时扫描", "rule_id", rule.ID, "delivery_id", id)
		}
	}
}

// Run 启动 worker 池与重试扫描，直到 ctx 取消。
func (e *Engine) Run(ctx context.Context) {
	for i := 0; i < e.workers; i++ {
		e.wg.Add(1)
		go e.worker(ctx)
	}
	e.sweep(ctx)
	ticker := time.NewTicker(e.sweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			e.wg.Wait()
			return
		case <-ticker.C:
			e.sweep(ctx)
		}
	}
}

// RetryNow 重新加载一条人工重试的投递并立即入队。
func (e *Engine) RetryNow(ctx context.Context, deliveryID int64) error {
	delivery, err := e.store.DeliveryByID(ctx, deliveryID)
	if err != nil {
		return err
	}
	j, matched, reason, err := e.jobFromDelivery(ctx, *delivery)
	if err != nil {
		return err
	}
	if !matched {
		return fmt.Errorf("投递暂不可执行: %s", reason)
	}
	if !e.enqueueActive(j) {
		return errors.New("投递队列已满")
	}
	return nil
}

// TestTarget 同步执行一次目标测试，返回实际投递结果。
// webhook 会真实请求目标地址；topic 只做校验，不写入目标主题。
func (e *Engine) TestTarget(ctx context.Context, rule store.Rule) TestResult {
	msg := model.Message{
		ID:       model.NewID(),
		Time:     e.now().Unix(),
		Event:    model.EventMessage,
		Topic:    testTopic(rule),
		Title:    "传言规则测试",
		Message:  "这是一条来自传言的规则测试消息",
		Priority: 3,
	}
	j := job{
		rule:        rule,
		msg:         msg,
		depth:       0,
		path:        nil,
		rootID:      msg.ID,
		attempts:    0,
		maxAttempts: 1,
		test:        true,
	}
	attemptCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	result := e.deliver(attemptCtx, j)
	return TestResult{Success: result.success, StatusCode: result.statusCode, Error: result.summary}
}

func (e *Engine) worker(ctx context.Context) {
	defer e.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-e.queue:
			e.execute(ctx, j)
			if j.deliveryID > 0 {
				e.clearActive(j.deliveryID)
			}
		}
	}
}

func (e *Engine) execute(ctx context.Context, j job) {
	attemptCtx, cancel := context.WithTimeout(ctx, e.timeout)
	result := e.deliver(attemptCtx, j)
	cancel()

	if !j.persistence {
		if result.success {
			e.logger.Info("即时投递成功", "rule_id", j.rule.ID, "message_id", j.msg.ID)
		} else {
			e.logger.Warn("即时投递失败", "rule_id", j.rule.ID, "message_id", j.msg.ID, "reason", result.summary)
		}
		return
	}

	updateCtx, updateCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer updateCancel()
	now := e.now().Unix()
	attempts := j.attempts + 1
	var httpStatus *int64
	if result.statusCode > 0 {
		code := int64(result.statusCode)
		httpStatus = &code
	}
	switch {
	case result.success:
		if err := e.store.FinishDelivery(updateCtx, j.deliveryID, "success", attempts, httpStatus, "", nil, now); err != nil {
			e.logger.Error("记录投递成功失败", "delivery_id", j.deliveryID, "err", err)
			return
		}
		e.logger.Info("规则投递成功", "rule_id", j.rule.ID, "delivery_id", j.deliveryID, "attempts", attempts)
	case attempts >= j.maxAttempts:
		if err := e.store.FinishDelivery(updateCtx, j.deliveryID, "dead", attempts, httpStatus, result.summary, nil, now); err != nil {
			e.logger.Error("记录投递终止失败", "delivery_id", j.deliveryID, "err", err)
			return
		}
		e.logger.Warn("规则投递终止", "rule_id", j.rule.ID, "delivery_id", j.deliveryID, "attempts", attempts)
	default:
		next := now + e.backoffSeconds(attempts)
		if err := e.store.FinishDelivery(updateCtx, j.deliveryID, "retry", attempts, httpStatus, result.summary, &next, now); err != nil {
			e.logger.Error("记录投递重试失败", "delivery_id", j.deliveryID, "err", err)
			return
		}
		e.logger.Warn("规则投递失败，稍后重试", "rule_id", j.rule.ID, "delivery_id", j.deliveryID,
			"attempts", attempts, "reason", result.summary)
	}
}

func (e *Engine) sweep(ctx context.Context) {
	deliveries, err := e.store.DueDeliveries(ctx, e.now().Unix(), 100)
	if err != nil {
		e.logger.Error("扫描待投递记录失败", "err", err)
		return
	}
	for _, delivery := range deliveries {
		if e.isActive(delivery.ID) {
			continue
		}
		j, matched, reason, err := e.jobFromDelivery(ctx, delivery)
		if err != nil {
			e.logger.Error("加载投递任务失败", "delivery_id", delivery.ID, "err", err)
			continue
		}
		if !matched {
			e.finishDead(ctx, delivery.ID, delivery.Attempts, reason)
			continue
		}
		e.enqueueActive(j)
	}
}

// jobFromDelivery 从数据库重建可执行任务；规则或消息缺失时标记结束。
func (e *Engine) jobFromDelivery(ctx context.Context, delivery store.DeliveryJob) (job, bool, string, error) {
	rule, err := e.store.GetRule(ctx, delivery.RuleID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return job{}, false, "规则不存在", nil
		}
		return job{}, false, "", err
	}
	messageRecord, err := e.store.DeliveryMessageByID(ctx, delivery.MessageID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return job{}, false, "消息不存在", nil
		}
		return job{}, false, "", err
	}
	matched, reason := Matches(*rule, Candidate{
		Topic:       messageRecord.Message.Topic,
		Priority:    messageRecord.Message.Priority,
		Tags:        messageRecord.Message.Tags,
		BridgeDepth: messageRecord.BridgeDepth,
		BridgePath:  messageRecord.BridgePath,
	})
	maxAttempts := delivery.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = e.maxAttempts
	}
	return job{
		deliveryID:    delivery.ID,
		rule:          *rule,
		msg:           messageRecord.Message,
		originTokenID: messageRecord.OriginTokenID,
		originName:    messageRecord.OriginName,
		depth:         messageRecord.BridgeDepth,
		path:          messageRecord.BridgePath,
		rootID:        messageRecord.RootMessageID,
		attempts:      delivery.Attempts,
		maxAttempts:   maxAttempts,
		persistence:   true,
	}, matched, reason, nil
}

func (e *Engine) deliver(ctx context.Context, j job) deliveryResult {
	switch j.rule.ActionType {
	case "webhook":
		return e.postWebhook(ctx, j)
	case "topic":
		if j.test {
			return e.probeTopic(j.rule)
		}
		return e.forwardTopic(ctx, j)
	case "apprise":
		return e.postApprise(ctx, j)
	default:
		return deliveryResult{summary: "未知动作类型"}
	}
}

// probeTopic 只校验主题转发目标是否可用，不写入目标主题。
// 测试目标若有真实副作用（落库并触发下游规则），会把一次“测试”变成真实外发。
func (e *Engine) probeTopic(rule store.Rule) deliveryResult {
	if !model.ValidTopicName(rule.TargetTopic) {
		return deliveryResult{summary: "目标主题无效"}
	}
	if e.publisher == nil {
		return deliveryResult{summary: "内部发布服务不可用"}
	}
	return deliveryResult{success: true, summary: "目标主题可用（测试模式不写入）"}
}

func (e *Engine) forwardTopic(ctx context.Context, j job) deliveryResult {
	if containsInt64(j.path, j.rule.ID) || j.depth >= MaxDepth {
		return deliveryResult{summary: "已达到桥接最大深度"}
	}
	if e.publisher == nil {
		return deliveryResult{summary: "内部发布服务不可用"}
	}
	rootID := j.rootID
	if rootID == "" {
		rootID = j.msg.ID
	}
	if _, err := e.publisher.Publish(ctx, message.PublishInput{
		Topic:         j.rule.TargetTopic,
		Title:         j.msg.Title,
		Message:       j.msg.Message,
		Priority:      j.msg.Priority,
		Tags:          j.msg.Tags,
		Click:         j.msg.Click,
		Icon:          j.msg.Icon,
		Actions:       j.msg.Actions,
		Attachment:    j.msg.Attachment,
		ContentType:   j.msg.ContentType,
		Cacheable:     true,
		OriginTokenID: j.originTokenID,
		BridgeDepth:   j.depth + 1,
		BridgePath:    appendInt64(j.path, j.rule.ID),
		RootMessageID: rootID,
	}); err != nil {
		return deliveryResult{summary: summarize("转发失败: "+err.Error(), errorSummaryLimit)}
	}
	return deliveryResult{success: true}
}

type webhookSource struct {
	Topic         string `json:"topic"`
	OriginTokenID int64  `json:"origin_token_id,omitempty"`
	OriginName    string `json:"origin_name,omitempty"`
}

type webhookBridge struct {
	RuleID        int64   `json:"rule_id"`
	Depth         int     `json:"depth"`
	Path          []int64 `json:"path"`
	RootMessageID string  `json:"root_message_id,omitempty"`
	Test          bool    `json:"test,omitempty"`
}

type webhookPayload struct {
	ID          string            `json:"id"`
	SequenceID  string            `json:"sequence_id,omitempty"`
	Time        int64             `json:"time"`
	Expires     int64             `json:"expires,omitempty"`
	Event       string            `json:"event"`
	Topic       string            `json:"topic"`
	Title       string            `json:"title,omitempty"`
	Message     string            `json:"message,omitempty"`
	Priority    int               `json:"priority,omitempty"`
	Tags        []string          `json:"tags,omitempty"`
	Click       string            `json:"click,omitempty"`
	Icon        string            `json:"icon,omitempty"`
	Actions     []*model.Action   `json:"actions,omitempty"`
	Attachment  *model.Attachment `json:"attachment,omitempty"`
	ContentType string            `json:"content_type,omitempty"`
	Source      webhookSource     `json:"source"`
	Bridge      webhookBridge     `json:"bridge"`
}

func (e *Engine) postWebhook(ctx context.Context, j job) deliveryResult {
	payload := webhookPayload{
		ID:          j.msg.ID,
		SequenceID:  j.msg.SequenceID,
		Time:        j.msg.Time,
		Expires:     j.msg.Expires,
		Event:       j.msg.Event,
		Topic:       j.msg.Topic,
		Title:       j.msg.Title,
		Message:     j.msg.Message,
		Priority:    j.msg.Priority,
		Tags:        j.msg.Tags,
		Click:       j.msg.Click,
		Icon:        j.msg.Icon,
		Actions:     j.msg.Actions,
		Attachment:  j.msg.Attachment,
		ContentType: j.msg.ContentType,
		Source: webhookSource{
			Topic:         j.msg.Topic,
			OriginTokenID: j.originTokenID,
			OriginName:    j.originName,
		},
		Bridge: webhookBridge{
			RuleID:        j.rule.ID,
			Depth:         j.depth + 1,
			Path:          appendInt64(j.path, j.rule.ID),
			RootMessageID: j.rootID,
			Test:          j.test,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return deliveryResult{summary: "序列化 Webhook 负载失败"}
	}
	headers, err := e.ruleHeaders(ctx, j.rule)
	if err != nil {
		return deliveryResult{summary: err.Error()}
	}
	method := strings.ToUpper(strings.TrimSpace(j.rule.Method))
	if method == "" {
		method = http.MethodPost
	}
	var reader io.Reader
	signedBody := body
	if method == http.MethodGet || method == http.MethodDelete {
		signedBody = nil
	} else {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, j.rule.WebhookURL, reader)
	if err != nil {
		return deliveryResult{summary: "构造 Webhook 请求失败"}
	}
	request.Header.Set("User-Agent", "chuanyan/bridge")
	request.Header.Set("Idempotency-Key", SessionKey(j.rule.ID, j.msg.ID))
	if reader != nil {
		request.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	if j.rule.HasSigningSecret {
		secretValue, err := e.ruleSigningSecret(ctx, j.rule.ID)
		if err != nil {
			return deliveryResult{summary: err.Error()}
		}
		timestamp := e.now().Unix()
		request.Header.Set(TimestampHeader, strconv.FormatInt(timestamp, 10))
		request.Header.Set(SignatureHeader, signBody(secretValue, timestamp, signedBody))
	}
	response, err := e.client.Do(request)
	if err != nil {
		return deliveryResult{summary: networkErrorSummary(err)}
	}
	defer response.Body.Close()
	responseBody, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return deliveryResult{success: true, statusCode: response.StatusCode}
	}
	summary := fmt.Sprintf("HTTP %d: %s", response.StatusCode, string(responseBody))
	return deliveryResult{statusCode: response.StatusCode, summary: summarize(summary, errorSummaryLimit)}
}

type apprisePayload struct {
	Title  string `json:"title,omitempty"`
	Body   string `json:"body"`
	Type   string `json:"type"`
	Format string `json:"format,omitempty"`
}

func appriseNotifyType(priority int) string {
	switch {
	case priority >= 5:
		return "failure"
	case priority == 4:
		return "warning"
	default:
		return "info"
	}
}

// postApprise 把消息投递到 Apprise API（POST /notify 形状）。
func (e *Engine) postApprise(ctx context.Context, j job) deliveryResult {
	payload := apprisePayload{
		Title: j.msg.Title,
		Body:  j.msg.Message,
		Type:  appriseNotifyType(j.msg.Priority),
	}
	if j.msg.ContentType == model.ContentTypeMarkdown {
		payload.Format = "markdown"
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return deliveryResult{summary: "序列化 Apprise 负载失败"}
	}
	headers, err := e.ruleHeaders(ctx, j.rule)
	if err != nil {
		return deliveryResult{summary: err.Error()}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, j.rule.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return deliveryResult{summary: "构造 Apprise 请求失败"}
	}
	request.Header.Set("User-Agent", "chuanyan/bridge")
	request.Header.Set("Idempotency-Key", SessionKey(j.rule.ID, j.msg.ID))
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := e.client.Do(request)
	if err != nil {
		return deliveryResult{summary: networkErrorSummary(err)}
	}
	defer response.Body.Close()
	responseBody, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return deliveryResult{success: true, statusCode: response.StatusCode}
	}
	summary := fmt.Sprintf("HTTP %d: %s", response.StatusCode, string(responseBody))
	return deliveryResult{statusCode: response.StatusCode, summary: summarize(summary, errorSummaryLimit)}
}

// ruleSigningSecret 解密规则的 HMAC 密钥；失败时中止投递而不发送未签名请求。
func (e *Engine) ruleSigningSecret(ctx context.Context, ruleID int64) (string, error) {
	if e.cipher == nil {
		return "", errors.New("当前实例未启用签名密钥加密")
	}
	encoded, err := e.store.RuleSigningSecretEnc(ctx, ruleID)
	if err != nil {
		return "", errors.New("读取规则签名密钥失败")
	}
	if encoded == "" {
		return "", errors.New("规则签名密钥缺失")
	}
	plaintext, err := e.cipher.Decrypt(encoded)
	if err != nil {
		return "", errors.New("解密规则签名密钥失败")
	}
	return plaintext, nil
}

// ruleHeaders 解密自定义请求头；失败时不回退到明文。
func (e *Engine) ruleHeaders(ctx context.Context, rule store.Rule) (map[string]string, error) {
	if !rule.HasHeaders || e.cipher == nil {
		return nil, nil
	}
	encoded, err := e.store.RuleHeadersEnc(ctx, rule.ID)
	if err != nil {
		return nil, errors.New("读取规则请求头失败")
	}
	if encoded == "" {
		return nil, nil
	}
	plaintext, err := e.cipher.Decrypt(encoded)
	if err != nil {
		return nil, errors.New("解密规则请求头失败")
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(plaintext), &headers); err != nil {
		return nil, errors.New("解析规则请求头失败")
	}
	return headers, nil
}

func (e *Engine) enqueue(j job) {
	select {
	case e.queue <- j:
	default:
		e.logger.Warn("投递队列已满，丢弃即时任务", "rule_id", j.rule.ID, "message_id", j.msg.ID)
	}
}

func (e *Engine) enqueueActive(j job) bool {
	e.mu.Lock()
	if e.active[j.deliveryID] {
		e.mu.Unlock()
		return false
	}
	e.active[j.deliveryID] = true
	e.mu.Unlock()
	select {
	case e.queue <- j:
		return true
	default:
		e.clearActive(j.deliveryID)
		return false
	}
}

func (e *Engine) clearActive(deliveryID int64) {
	e.mu.Lock()
	delete(e.active, deliveryID)
	e.mu.Unlock()
}

func (e *Engine) isActive(deliveryID int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.active[deliveryID]
}

func (e *Engine) finishDead(ctx context.Context, deliveryID int64, attempts int, reason string) {
	updateCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := e.now().Unix()
	if err := e.store.FinishDelivery(updateCtx, deliveryID, "dead", attempts, nil,
		summarize(reason, errorSummaryLimit), nil, now); err != nil {
		e.logger.Error("标记投递终止失败", "delivery_id", deliveryID, "err", err)
	}
}

func (e *Engine) backoffSeconds(attempts int) int64 {
	if attempts < 1 {
		attempts = 1
	}
	delay := e.backoffBase
	for i := 1; i < attempts && delay < e.backoffMax; i++ {
		delay *= 2
	}
	if delay > e.backoffMax {
		delay = e.backoffMax
	}
	seconds := int64(delay / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return seconds
}

func testTopic(rule store.Rule) string {
	if auth.ValidTopicName(rule.SourcePattern) {
		return rule.SourcePattern
	}
	return "chuanyan-test"
}

var urlPattern = regexp.MustCompile(`https?://[^\s]+`)

func networkErrorSummary(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "请求超时"
	case errors.Is(err, context.Canceled):
		return "请求已取消"
	default:
		return summarize("请求失败: "+urlPattern.ReplaceAllString(err.Error(), "[地址]"), errorSummaryLimit)
	}
}

// summarize 清理控制字符并按字符截断，避免错误摘要过长或携带正文。
func summarize(value string, limit int) string {
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	value = strings.TrimSpace(value)
	value = strings.ToValidUTF8(value, "")
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit]) + "…"
}
